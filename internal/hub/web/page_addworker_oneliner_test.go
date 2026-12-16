package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/updates"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/version"
)

const (
	testInstallerDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	testChecksumsDigest = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
)

// withInstaller makes this Hub a release v1.2.3 whose signed manifest lists the
// installer digest sha.
func withInstaller(t *testing.T, sha string) {
	t.Helper()
	old := hubVersion
	hubVersion = func() string { return "v1.2.3" }
	t.Cleanup(func() { hubVersion = old })
	t.Cleanup(SetInstallerSource(func(_ context.Context, tag string) (version.InstallerInfo, error) {
		if tag != "v1.2.3" {
			return version.InstallerInfo{}, errors.New("unexpected tag " + tag)
		}
		return version.InstallerInfo{InstallerSHA256: sha, ChecksumsSHA256: testChecksumsDigest}, nil
	}))
	warmInstaller()
	for i := 0; i < 200; i++ {
		installerMu.Lock()
		done := installerState.ok || !installerState.failedAt.IsZero()
		installerMu.Unlock()
		if done {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the installer lookup did not finish")
}

var preRE = regexp.MustCompile(`(?s)<pre class="copy-value" id="([a-z-]+)">(.*?)</pre>`)

// pres returns the texts of the <pre> blocks of an answer by id, unescaped.
func pres(body string) map[string]string {
	out := map[string]string{}
	for _, m := range preRE.FindAllStringSubmatch(body, -1) {
		out[m[1]] = html.UnescapeString(m[2])
	}
	return out
}

// newCodeFixture is a Hub whose invitation_create answers with codeShort and
// the one line with it.
func newCodeFixture(t *testing.T) *fakeOps {
	t.Helper()
	hour := ops.Timestamp(onbNow.Add(3600e9))
	f := newFakeOps().reply(ops.OpInvitationCreate, ops.InvitationCodeCreateResult{ID: codeUnused, PairingID: codeShort[3:7], Code: codeShort,
		ExpiresAt: &hour, Kind: ops.KindPrivate, MaxUses: 1, Command: "minion worker up --server " + codeHub + " --code " + codeShort})
	connect(t, f)
	SetPublicURL(func(*http.Request) string { return codeHub })
	t.Cleanup(func() { SetPublicURL(nil) })
	return f
}

func codePost(t *testing.T, s *Server, form url.Values) string {
	t.Helper()
	rec := onbPost(t, s, pathAddWorkerCode, form)
	if rec.Code != 200 {
		t.Fatalf("POST = %d\n%s", rec.Code, rec.Body)
	}
	return rec.Body.String()
}

func TestAddWorkerShowsTheVerifiedOneLinerAtTheTop(t *testing.T) {
	newCodeFixture(t)
	withInstaller(t, testInstallerDigest)
	body := codePost(t, onbUser(t), url.Values{"name": {"build-1"}})
	p := pres(body)
	for id, parts := range map[string][]string{
		"code-oneliner":        {"install.sh) && case", "sh -s -- --server " + codeHub + " --code " + codeShort + " --name build-1 --accept-usage"},
		"code-masked":          {"sh -s -- --server " + codeHub + " --name build-1 --accept-usage"},
		"code-service-install": {"--code " + codeShort + " --service --name build-1 --accept-usage"},
		"code-root-install":    {"--code " + codeShort + " --root --name build-1 --accept-usage"},
		"code-compose-install": {"sh -s -- --server " + codeHub + " --code " + codeShort + " --compose --name build-1 --accept-usage"},
	} {
		for _, part := range parts {
			if !strings.Contains(p[id], part) || strings.Contains(p[id], "\n") {
				t.Errorf("%s lacks %q or is not one line", id, part)
			}
		}
	}
	mustHave(t, body, "<details data-code-verified><summary>Verified variant (checks the installer's SHA-256 from the signed release first)")
	line := p["code-verified"]
	for _, want := range []string{
		"curl -fsSL https://github.com/patrick-1984/ai-minion/releases/download/v1.2.3/install.sh -o \"$f\"",
		`[ -s "$f" ]`, "grep -q '^" + testInstallerDigest + " '",
		"MINION_VERSION=v1.2.3 MINION_CHECKSUMS_SHA256=" + testChecksumsDigest + " sh \"$f\" --server " + codeHub + " --code " + codeShort +
			" --name build-1 --accept-usage; s=$?; rm -f \"$f\"; exit $s)",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("one-liner lacks %q:\n%s", want, line)
		}
	}
	if strings.Contains(line, "\n") {
		t.Errorf("the one-liner is not one line:\n%s", line)
	}
	masked := p["code-verified-masked"]
	if !strings.Contains(masked, testInstallerDigest) || !strings.Contains(masked, `sh "$f" --server `+codeHub+` --name build-1 --accept-usage;`) ||
		strings.Contains(masked, codeShort) || strings.Contains(masked, "\n") {
		t.Errorf("masked variant:\n%s", masked)
	}
	// The code comes first, then the one line, then the installer commands.
	if strings.Index(body, `id="code-value"`) > strings.Index(body, `id="code-command"`) ||
		strings.Index(body, `id="code-command"`) > strings.Index(body, `id="code-oneliner"`) {
		t.Error("the code and its line must come above the installer commands")
	}
	mustHave(t, body, "shares all tmux sessions", "--share none", "data-join-usage", "no permission to read or control terminals")
	mustNotHave(t, body, "MINION_JOIN", "--join", "mnj1-", "-AcceptUsage")
	if strings.Index(body, "data-join-usage") > strings.Index(body, `id="code-oneliner"`) {
		t.Fatal("the usage disclosure must appear before commands that accept it")
	}
}

func TestAddWorkerWithoutAKnownInstallerShowsTheManualCommands(t *testing.T) {
	newCodeFixture(t)
	old := hubVersion
	hubVersion = func() string { return "dev" }
	t.Cleanup(func() { hubVersion = old })
	t.Cleanup(SetInstallerSource(func(context.Context, string) (version.InstallerInfo, error) {
		return version.InstallerInfo{InstallerSHA256: testInstallerDigest, ChecksumsSHA256: testChecksumsDigest}, nil
	}))
	body := codePost(t, onbUser(t), url.Values{})
	mustHave(t, body, `id="code-command"`)
	mustNotHave(t, body, "data-code-oneline", `id="code-oneliner"`, `id="code-masked"`, testInstallerDigest)

	// A release whose installer digest cannot be verified still gets the
	// simple commands, without the verified variant.
	withInstaller(t, "not-a-digest")
	b := codePost(t, onbUser(t), url.Values{})
	mustHave(t, b, `id="code-oneliner"`)
	mustNotHave(t, b, "data-code-verified", `id="code-verified"`)
}

func TestInvitationShowsUsageDisclosureBeforeInstallerCommands(t *testing.T) {
	newCodeFixture(t)
	withInstaller(t, testInstallerDigest)
	body := codePost(t, onbUser(t), url.Values{})
	disclosure := strings.Index(body, `<div class="notice notice-info" data-join-usage>`)
	hosted := strings.Index(body, `<div data-code-oneline>`)
	if disclosure < 0 || hosted <= disclosure {
		t.Fatal("the invitation must show the usage disclosure before its installer commands")
	}
	mustHave(t, body[disclosure:hosted], "<code>--accept-usage</code>", ops.UsageDisclosure, "no permission to read or control terminals")

	commands := pres(body)
	for _, id := range []string{"code-oneliner", "code-masked", "code-service-install", "code-root-install", "code-compose-install", "code-verified", "code-verified-masked"} {
		mustHave(t, commands[id], "--accept-usage")
	}
}

func TestAddWorkerFoldsLongCommandsAndKeepsCopyVisible(t *testing.T) {
	newCodeFixture(t)
	withInstaller(t, testInstallerDigest)
	body := codePost(t, onbUser(t), url.Values{})
	// Every command has its copy button beside it, pointing at its full text.
	re := regexp.MustCompile(`<pre class="copy-value" id="(code-[a-z-]+)">[^<]*</pre><button type="button" class="copy-btn" data-copy="#(code-[a-z-]+)" data-copy-target="#(code-[a-z-]+)"`)
	m := re.FindAllStringSubmatch(body, -1)
	if len(m) < 5 {
		t.Fatalf("commands with a copy button: %d", len(m))
	}
	for _, x := range m {
		if x[1] != x[2] || x[2] != x[3] {
			t.Errorf("copy target %q/%q of %q", x[2], x[3], x[1])
		}
	}
	// A long block shows its first 3 lines only, with the copy button beside
	// the fold; the full text is in the pre.
	comp := foldBlock("x", "y", "a\nb\nc\nd\n")
	if !comp.Folded || comp.Preview != "a\nb\nc" || comp.Lines != 4 {
		t.Errorf("fold = %+v", comp)
	}
	if short := foldBlock("x", "y", "a\nb\nc\n"); short.Folded {
		t.Error("a three-line block is folded")
	}
	mustHave(t, body, `id="code-value-`, `">`+codeShort+`</code>`)
}

// The verified one-liner really runs: it verifies the download, passes the
// Hub address and the code on, and runs nothing when the download is wrong.
func TestOneLinerVerifiesBeforeRunning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell")
	}
	installer := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$OUT/argv\"\nprintf '%s\\n' \"$MINION_VERSION\" > \"$OUT/ver\"\n"
	sum := sha256.Sum256([]byte(installer))
	offer := InstallerOffer{Tag: "v1.2.3", URL: releaseDownloadBase + "v1.2.3/install.sh", SHA256: hex.EncodeToString(sum[:]), ChecksumsSHA256: testChecksumsDigest}

	run := func(served string) (out string, ran bool) {
		bin, dir := t.TempDir(), t.TempDir()
		src := filepath.Join(dir, "served")
		if err := os.WriteFile(src, []byte(served), 0o644); err != nil {
			t.Fatal(err)
		}
		curl := "#!/bin/sh\nwhile [ $# -gt 0 ]; do [ \"$1\" = -o ] && dest=$2; shift; done\ncp \"$SERVED\" \"$dest\"\n"
		if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(curl), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", "-c", verifiedLine(offer, "", codeArgs(codeHub, codeShort)))
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "OUT="+dir, "SERVED="+src, "TMPDIR="+dir)
		_ = cmd.Run()
		_, err := os.Stat(filepath.Join(dir, "argv"))
		leftovers, _ := filepath.Glob(filepath.Join(dir, "minion-install.*"))
		if len(leftovers) != 0 {
			t.Errorf("the staging file was not removed: %v", leftovers)
		}
		return dir, err == nil
	}
	dir, ran := run(installer)
	if !ran {
		t.Fatal("the verified installer did not run")
	}
	argv, _ := os.ReadFile(filepath.Join(dir, "argv"))
	ver, _ := os.ReadFile(filepath.Join(dir, "ver"))
	if strings.TrimSpace(string(argv)) != "--server\n"+codeHub+"\n--code\n"+codeShort+"\n--accept-usage" || strings.TrimSpace(string(ver)) != "v1.2.3" {
		t.Errorf("argv %q ver %q", argv, ver)
	}
	for name, served := range map[string]string{"tampered": installer + "# evil\n", "truncated": installer[:20], "empty": ""} {
		if _, ran := run(served); ran {
			t.Errorf("%s download was run", name)
		}
	}
}

// A release older than the first one whose installer is offered, and a
// development build, get no installer command.
func TestAddWorkerOneLinersNeedAKnownInstaller(t *testing.T) {
	newCodeFixture(t)
	for _, v := range []string{"v0.16.0", "v0.16.9", "dev", "v0.0.0-20260101-abc"} {
		old := hubVersion
		hubVersion = func() string { return v }
		body := codePost(t, onbUser(t), url.Values{})
		hubVersion = old
		mustNotHave(t, body, "data-code-oneline", `id="code-oneliner"`)
	}
	old := hubVersion
	hubVersion = func() string { return "v0.17.0-rc.1" }
	t.Cleanup(func() { hubVersion = old })
	body := codePost(t, onbUser(t), url.Values{})
	mustHave(t, body, `id="code-oneliner"`)
	p := pres(body)
	for _, id := range []string{"code-oneliner", "code-service-install", "code-root-install"} {
		mustNotHave(t, p[id], "--accept-usage")
	}
}

// The request never waits for the lookup, runs at most one at a time, and a
// failure or a canceled request never erases a good result.
func TestInstallerLookupIsSingleFlightAndNeverBlocksOrDowngrades(t *testing.T) {
	newCodeFixture(t)
	old := hubVersion
	hubVersion = func() string { return "v1.2.3" }
	t.Cleanup(func() { hubVersion = old })
	release := make(chan struct{})
	var calls atomic.Int32
	t.Cleanup(SetInstallerSource(func(ctx context.Context, tag string) (version.InstallerInfo, error) {
		calls.Add(1)
		<-release
		return version.InstallerInfo{InstallerSHA256: testInstallerDigest, ChecksumsSHA256: testChecksumsDigest}, nil
	}))
	start := time.Now()
	for i := 0; i < 3; i++ {
		body := codePost(t, onbUser(t), url.Values{})
		mustHave(t, body, `id="code-oneliner"`)
		mustNotHave(t, body, "data-code-verified")
	}
	if time.Since(start) > 2*time.Second {
		t.Error("the page waited for the lookup")
	}
	close(release)
	for i := 0; i < 200 && func() bool { _, ok := cachedInstaller(); return !ok }(); i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("lookups = %d, want 1", n)
	}
	mustHave(t, codePost(t, onbUser(t), url.Values{}), `id="code-verified"`)
}

func TestInstallerFailureDoesNotEraseAGoodResult(t *testing.T) {
	newCodeFixture(t)
	withInstaller(t, testInstallerDigest)
	installerMu.Lock()
	installerState.failedAt = time.Now() // a later failure must not matter
	installerMu.Unlock()
	if _, ok := cachedInstaller(); !ok {
		t.Fatal("a good cached digest was lost")
	}
}

func TestSimpleOneLinerNeedsACompleteDownload(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell")
	}
	dir := t.TempDir()
	curl := "#!/bin/sh\ncat \"$SERVED\"\nexit \"${CURL_STATUS:-0}\"\n"
	if err := os.WriteFile(filepath.Join(dir, "curl"), []byte(curl), 0o755); err != nil {
		t.Fatal(err)
	}
	const script = "{ [ \"$1 $2 $3 $4\" = \"--server https://hub.example --code MN-ABCD-EFGH\" ] && [ \"$5\" = \"--service\" ] && [ \"$6\" = \"--accept-usage\" ] && touch \"$RAN\"; } # minion installer complete"
	for _, tt := range []struct {
		name, served, curlStatus string
		runs                     bool
	}{
		{"complete", script, "0", true},
		{"empty", "", "0", false},
		{"truncated", strings.Split(script, " #")[0], "0", false},
		{"failed transfer", script, "18", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dest := t.TempDir()
			scriptFile := filepath.Join(dest, "served")
			marker := filepath.Join(dest, "ran")
			if err := os.WriteFile(scriptFile, []byte(tt.served), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "-c", codeInstallerLine("v1.2.3", "https://hub.example", "MN-ABCD-EFGH", "", "--service"))
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "SERVED="+scriptFile, "RAN="+marker, "CURL_STATUS="+tt.curlStatus)
			out, err := cmd.CombinedOutput()
			_, markerErr := os.Stat(marker)
			if (err == nil) != tt.runs || (markerErr == nil) != tt.runs {
				t.Errorf("installer status = %v, marker = %v, output length = %d", err, markerErr, len(out))
			}
		})
	}
}

// Add worker offers the newest verified Android build of the catalog: a
// full release through its own android.sh, checked against the signed
// digest; an APK-only release (no script) through its direct APK link,
// checked against the APK's signed digest. Without a verified candidate
// the Hub's own release stays.
func TestAddWorkerServesTheVerifiedAndroidCandidate(t *testing.T) {
	apk := strings.Repeat("c", 64)
	full := updates.AndroidCandidate{Tag: "v0.35.4", Build: "v0.35.4", Asset: "minion-android-0.35.4.apk", SHA256: apk,
		InstallerSHA256: testInstallerDigest, ChecksumsSHA256: testChecksumsDigest}
	cand := full
	withAndroidCatalog(t, func(installed string) updates.AndroidTarget {
		if installed != "" {
			t.Errorf("Add worker asked for an installed build %q", installed)
		}
		return updates.AndroidTarget{Tag: cand.Tag, Build: cand.Build, Verified: true, Candidate: cand}
	}, updates.AndroidStatus{})
	connect(t, newFakeOps())
	line := pres(onbGet(t, onbUser(t), pathAddWorker).Body.String())["android-install"]
	for _, want := range []string{
		"curl -fsSL https://github.com/patrick-1984/ai-minion/releases/download/v0.35.4/android.sh -o \"$f\"",
		"grep -q '^" + testInstallerDigest + " '",
		"MINION_CHECKSUMS_SHA256=" + testChecksumsDigest + " sh \"$f\" --version v0.35.4;",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("full release line lacks %q:\n%s", want, line)
		}
	}

	body := onbGet(t, onbUser(t), pathAddWorker).Body.String()
	mustNotHave(t, body, "data-android-apk")

	cand = updates.AndroidCandidate{Tag: "android-v0.35.5", Build: "v0.35.5", Asset: "minion-android-0.35.5.apk", SHA256: apk, APKOnly: true}
	served := []byte("verified apk bytes")
	var asked updates.AndroidCandidate
	SetAndroidAPKSource(func(_ context.Context, c updates.AndroidCandidate) (*os.File, error) {
		asked = c
		p := filepath.Join(t.TempDir(), "a.apk")
		if err := os.WriteFile(p, served, 0o600); err != nil {
			return nil, err
		}
		return os.Open(p)
	})
	t.Cleanup(func() { SetAndroidAPKSource(nil) })
	body = onbGet(t, onbUser(t), pathAddWorker).Body.String()
	// Gate B #24: the verified APK is offered directly on the device; ADB
	// stays as an optional way.
	mustHave(t, body, `data-android-apk`,
		`href="/workers/add/android-apk"`,
		"verified Minion app v0.35.5", apk, "<details data-android-adb><summary>Or install from a computer with ADB</summary>")
	// Re-check residual 24: the link is this Hub's, for a signed-in person
	// only, and streams the verified bytes.
	rec := onbGet(t, onbUser(t), pathAndroidAPK)
	if rec.Code != 200 || rec.Body.String() != string(served) || asked.SHA256 != apk ||
		rec.Header().Get("Content-Type") != "application/vnd.android.package-archive" ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), "minion-android-0.35.5.apk") {
		t.Fatalf("APK download = %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	anon := httptest.NewRecorder()
	handleAndroidAPK(anon, httptest.NewRequest(http.MethodGet, pathAndroidAPK, nil))
	if anon.Code != http.StatusNotFound || anon.Body.Len() > 200 {
		t.Fatalf("anonymous download = %d", anon.Code)
	}
	line = pres(body)["android-install"]
	for _, want := range []string{
		"curl -fsSL https://github.com/patrick-1984/ai-minion/releases/download/android-v0.35.5/minion-android-0.35.5.apk -o \"$d/m.apk\"",
		"grep -q '^" + apk + " '", `adb install -r "$d/m.apk"`,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("APK-only line lacks %q:\n%s", want, line)
		}
	}
	if strings.Contains(line, "android.sh") || strings.Contains(line, "\n") {
		t.Errorf("APK-only line:\n%s", line)
	}

	// Discovery off: the Hub's own release, as before.
	withAndroidCatalog(t, func(string) updates.AndroidTarget {
		return updates.AndroidTarget{Tag: "v1.2.3", Build: "v1.2.3", Reason: "release discovery is off"}
	}, updates.AndroidStatus{Off: true})
	old := hubVersion
	hubVersion = func() string { return "v1.2.3" }
	t.Cleanup(func() { hubVersion = old })
	line = pres(onbGet(t, onbUser(t), pathAddWorker).Body.String())["android-install"]
	if !strings.Contains(line, "releases/download/v1.2.3/android.sh") || !strings.Contains(line, "--version v1.2.3") {
		t.Errorf("discovery off line:\n%s", line)
	}
}
