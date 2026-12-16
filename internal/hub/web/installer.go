package web

// The hosted installer of a Hub's own release (deploy/install.sh with --server
// and --code for an invitation code). The answer of a new code on the Add
// worker page shows one command that downloads install.sh of the release
// this Hub runs to a private file, checks its SHA-256 against the digest in the
// signed release manifest of that exact tag, and only then runs it. The Hub
// learns the digest from the signed manifest (version.Updater.VerifiedInstaller,
// wired in by the server); a development build, or a release that cannot be
// verified, has none and the page shows the manual commands instead.

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/updates"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// releaseDownloadBase is where the assets of a release are served.
const releaseDownloadBase = "https://github.com/patrick-1984/ai-minion/releases/download/"

// installerJoinSince is the first release whose install.sh has --join. A
// Hub that runs an older version, or a development build, does not offer the
// one-line commands: its release's installer cannot join.
const installerJoinSince = "v0.17.0"

// InstallerOffer is the installer of this Hub's release.
type InstallerOffer struct {
	// Tag is the release (vX.Y.Z), URL the installer of that release,
	// SHA256 its lower-case hex digest and ChecksumsSHA256 the digest of the
	// release's checksums.txt, both from the signed manifest and checksums.
	Tag, URL, SHA256, ChecksumsSHA256 string
}

var installerSource atomic.Pointer[func(ctx context.Context, tag string) (version.InstallerInfo, error)]

// SetInstallerSource sets how the Hub learns the verified digests of the
// install script of an exact release tag. The function must not contact
// anything while the Hub's update check is off. nil removes it. The returned
// function removes this source again while it is still the current one.
func SetInstallerSource(f func(ctx context.Context, tag string) (version.InstallerInfo, error)) (release func()) {
	installerMu.Lock()
	installerState = installerEntry{}
	installerMu.Unlock()
	if f == nil {
		installerSource.Store(nil)
		return func() {}
	}
	p := &f
	installerSource.Store(p)
	return func() { installerSource.CompareAndSwap(p, nil) }
}

type installerEntry struct {
	info     version.InstallerInfo
	ok       bool
	failedAt time.Time
	inflight bool
}

var (
	installerMu    sync.Mutex
	installerState installerEntry
)

// installerRetry is how long a failed lookup is not repeated.
const installerRetry = time.Minute

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// hubVersion is the version of this Hub; tests replace it.
var hubVersion = func() string { return version.Version }

// installerTag returns the release tag of this Hub, or "" when the Hub has no
// release whose installer can join (a development build, or a release older
// than installerJoinSince).
func installerTag() string {
	v, err := version.ParseVersion(hubVersion())
	if err != nil {
		return ""
	}
	min, _ := version.ParseVersion(installerJoinSince)
	core := v
	core.Pre = ""
	if core.Compare(min) < 0 {
		return ""
	}
	return v.String()
}

// usageInstallerArgs only selects a flag understood by the packaged Worker
// and installer. The enrollment handshake decides which policy applies.
func usageInstallerArgs(tag, flag string) string {
	const since = "v0.18.0"
	v, err := version.ParseVersion(tag)
	if err != nil {
		return ""
	}
	v.Pre = ""
	min, _ := version.ParseVersion(since)
	if v.Compare(min) < 0 {
		return ""
	}
	return " " + flag
}

// cachedInstaller returns the verified installer of this Hub's release if the
// warmer has found it. It never waits and never does I/O.
func cachedInstaller() (InstallerOffer, bool) {
	tag := installerTag()
	if tag == "" || installerSource.Load() == nil {
		return InstallerOffer{}, false
	}
	installerMu.Lock()
	defer installerMu.Unlock()
	if !installerState.ok {
		return InstallerOffer{}, false
	}
	return InstallerOffer{Tag: tag, URL: releaseDownloadBase + tag + "/install.sh",
		SHA256: installerState.info.InstallerSHA256, ChecksumsSHA256: installerState.info.ChecksumsSHA256}, true
}

// warmInstaller starts the lookup in the background, once at a time (a lookup
// in flight is never started again, and one that failed waits a minute). Its
// context is its own, so a canceled request cannot spoil it, and a good
// cached result is never replaced by a later failure.
func warmInstaller() {
	tag := installerTag()
	src := installerSource.Load()
	if tag == "" || src == nil {
		return
	}
	installerMu.Lock()
	e := installerState
	if e.ok || e.inflight || (!e.failedAt.IsZero() && time.Since(e.failedAt) < installerRetry) {
		installerMu.Unlock()
		return
	}
	installerState.inflight = true
	installerMu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		info, err := (*src)(ctx, tag)
		installerMu.Lock()
		defer installerMu.Unlock()
		// A source that was replaced meanwhile owns the state now.
		if installerSource.Load() != src {
			return
		}
		installerState.inflight = false
		if installerState.ok {
			return
		}
		if err != nil || !sha256Hex.MatchString(info.InstallerSHA256) || !sha256Hex.MatchString(info.ChecksumsSHA256) {
			installerState.failedAt = time.Now()
			return
		}
		installerState.info, installerState.ok = info, true
	}()
}

// nameArg is " --name <name>" for a named Worker, else "".
func nameArg(name string) string {
	if name == "" {
		return ""
	}
	return " --name " + shellArg(name)
}

// verifiedLine is the one-line command that downloads the installer of the
// release to a private file, requires it to be non-empty, checks its SHA-256
// against the signed digest and runs it with env (assignments that end in a
// space, or "") before it and args after it. The installer is also told the
// SHA-256 of the signed checksums.txt, so it authenticates the archive it
// installs, not only itself. The file is removed afterwards and the status of
// the installer is the status of the command.
func verifiedLine(o InstallerOffer, env, args string) string {
	var b strings.Builder
	b.WriteString(`(f=$(mktemp "${TMPDIR:-/tmp}/minion-install.XXXXXX") && curl -fsSL ` + shellArg(o.URL) + ` -o "$f" && [ -s "$f" ] && `)
	b.WriteString(`{ sha256sum "$f" 2>/dev/null || shasum -a 256 "$f"; } | grep -q '^` + o.SHA256 + ` ' && `)
	b.WriteString("MINION_VERSION=" + o.Tag + " MINION_CHECKSUMS_SHA256=" + o.ChecksumsSHA256 + " " + env)
	b.WriteString(`sh "$f"` + args + usageInstallerArgs(o.Tag, "--accept-usage") + `; s=$?; rm -f "$f"; exit $s)`)
	return b.String()
}

// hostedCode holds the hosted installer commands for an invitation code
// (epic E1, item W3). The installer of this Hub's release installs minion,
// then runs "minion worker up --server <Hub>" and passes --code on; without
// --code the Worker asks for the code on the terminal. No command sets
// MINION_JOIN. OneLiner, Service, Root, Compose and Verified carry the code,
// Masked and VerifiedMasked do not. Compose creates a Docker Compose project
// (installer option --compose), whose container has no terminal to ask for
// the code on.
type hostedCode struct {
	OneLiner, Masked, Service, Root, Compose, Verified, VerifiedMasked FoldBlock
	HasInstaller, HasVerified                                          bool
}

// hostedCodeCommands renders the installer commands for code and the Hub at
// server; name is the optional Worker name. Without a release installer it
// returns none.
func hostedCodeCommands(server, code, name string) hostedCode {
	var out hostedCode
	tag := installerTag()
	if tag == "" {
		return out
	}
	out.HasInstaller = true
	out.OneLiner = foldBlock("code-oneliner", "Copy the command", codeInstallerLine(tag, server, code, name, ""))
	out.Masked = foldBlock("code-masked", "Copy the command", codeInstallerLine(tag, server, "", name, ""))
	out.Service = foldBlock("code-service-install", "Copy the command", codeInstallerLine(tag, server, code, name, "--service"))
	out.Root = foldBlock("code-root-install", "Copy the command", codeInstallerLine(tag, server, code, name, "--root"))
	out.Compose = foldBlock("code-compose-install", "Copy the command", codeInstallerLine(tag, server, code, name, "--compose"))
	warmInstaller()
	if offer, ok := cachedInstaller(); ok {
		out.HasVerified = true
		out.Verified = foldBlock("code-verified", "Copy the command", verifiedLine(offer, "", codeArgs(server, code)+nameArg(name)))
		out.VerifiedMasked = foldBlock("code-verified-masked", "Copy the command", verifiedLine(offer, "", codeArgs(server, "")+nameArg(name)))
	}
	return out
}

// codeArgs are the installer arguments that set up a Worker of the Hub at
// server: --server and, when code is not empty, --code with the code.
func codeArgs(server, code string) string {
	args := " --server " + shellArg(server)
	if code != "" {
		args += " --code " + shellArg(code)
	}
	return args
}

// codeInstallerLine is the piped installer of [installerModeLine] for a code:
// mode is "", --service, --root or --compose.
func codeInstallerLine(tag, server, code, name, mode string) string {
	if mode != "" {
		mode = " " + mode
	}
	return downloadedInstallerLine(tag, "install.sh", "MINION_VERSION="+tag+" sh -s --"+codeArgs(server, code)+mode+nameArg(name)+usageInstallerArgs(tag, "--accept-usage"))
}

func androidInstallerLine(tag string) string {
	return deviceInstallerLine(tag, "android.sh", "--version "+tag)
}

// androidCandidateLine installs a verified Android candidate over ADB. A
// full release with its android.sh runs that script after checking its
// SHA-256 against the signed manifest, and tells it the digest of the signed
// checksums.txt, which authenticates the APK. An APK-only release has no
// script: the command downloads the APK straight from the release, checks
// its signed SHA-256 and only then installs it.
func androidCandidateLine(c updates.AndroidCandidate) string {
	if c.InstallerSHA256 != "" && !c.APKOnly && sha256Hex.MatchString(c.InstallerSHA256) && sha256Hex.MatchString(c.ChecksumsSHA256) {
		var b strings.Builder
		b.WriteString(`(f=$(mktemp "${TMPDIR:-/tmp}/minion-android.XXXXXX") && curl -fsSL ` + shellArg(releaseDownloadBase+c.Tag+"/"+version.AndroidInstallerAsset) + ` -o "$f" && [ -s "$f" ] && `)
		b.WriteString(`{ sha256sum "$f" 2>/dev/null || shasum -a 256 "$f"; } | grep -q '^` + c.InstallerSHA256 + ` ' && `)
		b.WriteString("MINION_CHECKSUMS_SHA256=" + c.ChecksumsSHA256 + ` sh "$f" --version ` + c.Tag + `; s=$?; rm -f "$f"; exit $s)`)
		return b.String()
	}
	return androidAPKLine(c)
}

// androidAPKLine downloads the APK of a candidate from its release, checks
// the SHA-256 that the signed checksums list, installs it with adb and opens
// the app.
func androidAPKLine(c updates.AndroidCandidate) string {
	url := releaseDownloadBase + c.Tag + "/" + c.Asset
	return `(d=$(mktemp -d "${TMPDIR:-/tmp}/minion-android.XXXXXX") && curl -fsSL ` + shellArg(url) + ` -o "$d/m.apk" && ` +
		`{ sha256sum "$d/m.apk" 2>/dev/null || shasum -a 256 "$d/m.apk"; } | grep -q '^` + c.SHA256 + ` ' && ` +
		`adb install -r "$d/m.apk" && adb shell am start -n cc.nasz.minion/.MainActivity; s=$?; rm -rf "$d"; exit $s)`
}

func deviceInstallerLine(tag, asset, args string) string {
	return downloadedInstallerLine(tag, asset, "sh -s -- "+args)
}

// The suffix detects an empty or incomplete script even when curl succeeds.
// The token is assigned only to the shell that executes the complete script.
func downloadedInstallerLine(tag, asset, run string) string {
	return `(s=$(curl -fsSL ` + shellArg(releaseDownloadBase+tag+"/"+asset) + `) && case "$s" in *'# minion installer complete') printf '%s\n' "$s" | ` + run + `;; *) echo "Incomplete Minion installer" >&2; exit 1;; esac)`
}
