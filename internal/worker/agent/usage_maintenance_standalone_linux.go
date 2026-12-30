//go:build linux && !android

package agent

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/version"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"golang.org/x/sys/unix"
)

const codexStandaloneOrigin = "https://releases.openai.com/codex"
const codexRekorOrigin = "https://rekor.sigstore.dev/api/v1/log/entries?logIndex="
const codexArchiveLimit = 384 << 20
const codexExpandedLimit = 896 << 20
const codexProofLimit = 128 << 10
const codexInstallLock = "install.lock"
const codexLegacyLock = "install.lock.d"
const codexUpdateMarker = "auto-update-version"

var codexStandaloneDownloadClient = &http.Client{
	Timeout:       40 * time.Second,
	Transport:     &http.Transport{DisableCompression: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var verifyCodexStandaloneAsset = verifyCodexStandaloneReleaseAsset

func standaloneCodexInstall(p monitorProcess, env []byte) (codexMaintenanceInstall, bool) {
	return resolveStandaloneCodexInstall(p, env, false)
}

func ordinaryStandaloneCodexInstall(p monitorProcess, env []byte) (codexMaintenanceInstall, bool) {
	return resolveStandaloneCodexInstall(p, env, true)
}

func resolveStandaloneCodexInstall(p monitorProcess, env []byte, allowShared bool) (codexMaintenanceInstall, bool) {
	if procEnvValue(env, "HOME") != p.processHome || sessionUsageProfile("codex", filterProcessEnv(env)) != p.profile ||
		!ownedMaintenanceDir(p.profile) || !ownedMaintenanceDir(p.processHome) || maintenancePolicyRestricted(env) || !usageCodexDedicatedEnv(env) ||
		hasMonitorEnv(env, "CODEX_RELEASE", "CODEX_INSTALL_DAEMON_ONLY", "CODEX_INSTALL_DEFER_SELECTION", "CODEX_INSTALLER_USE_RELEASES_OPENAI_COM",
			"CODEX_REFRESH_TOKEN_URL_OVERRIDE", "CODEX_REVOKE_TOKEN_URL_OVERRIDE", "CODEX_APP_SERVER_LOGIN_ISSUER", "CODEX_APP_SERVER_LOGIN_CLIENT_ID",
			"OPENAI_IDENTITY_TOKEN_FILE", "OPENAI_FEDERATION_RULE_ID", "OPENAI_WORKLOAD_IDENTITY_CONTEXT") {
		return codexMaintenanceInstall{}, false
	}
	launcherDir := procEnvValue(env, "CODEX_INSTALL_DIR")
	if launcherDir == "" {
		launcherDir = filepath.Join(p.processHome, ".local", "bin")
	}
	if !ownedMaintenanceDir(launcherDir) || !pathBelow(launcherDir, p.processHome) && !pathBelow(launcherDir, p.profile) {
		return codexMaintenanceInstall{}, false
	}
	c := codexMaintenanceInstall{home: p.processHome, packageDir: filepath.Join(p.profile, "packages", "standalone"),
		standaloneLauncher: filepath.Join(launcherDir, "codex")}
	if !standaloneDaemonInactive(p.profile) {
		return codexMaintenanceInstall{}, false
	}
	switch runtime.GOARCH {
	case "amd64":
		c.triple = "x86_64-unknown-linux-musl"
	case "arm64":
		c.triple = "aarch64-unknown-linux-musl"
	default:
		return codexMaintenanceInstall{}, false
	}
	if _, _, ok := c.standaloneSelection(); ok {
		return c, true
	}
	if !allowShared || launcherDir != filepath.Join(p.processHome, ".local", "bin") {
		return codexMaintenanceInstall{}, false
	}
	commonLauncher, ok := ownedStandaloneLink(c.standaloneLauncher)
	if !ok {
		return codexMaintenanceInstall{}, false
	}
	commonHome := filepath.Dir(filepath.Dir(filepath.Dir(commonLauncher)))
	commonProfile := filepath.Join(commonHome, ".codex")
	if commonLauncher != filepath.Join(commonHome, ".local", "bin", "codex") ||
		!pathBelow(p.processHome, commonHome) || !pathBelow(p.profile, commonHome) ||
		p.profile == commonProfile || pathBelow(p.profile, commonProfile) || !standaloneDaemonInactive(commonProfile) {
		return codexMaintenanceInstall{}, false
	}
	// Follow only the two known launcher links. Account checks still use
	// this process's HOME and CODEX_HOME, never the common installation home.
	c.commonLauncher, c.standaloneProfile = commonLauncher, p.profile
	c.packageDir = filepath.Join(commonProfile, "packages", "standalone")
	_, _, ok = c.standaloneSelection()
	return c, ok
}

func standaloneDaemonInactive(profile string) bool {
	for _, name := range []string{"app-server-updater.pid", "daemon-updater.pid"} {
		path := filepath.Join(profile, "app-server-daemon", name)
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if !staleCodexDaemonPID(path) {
			return false
		}
	}
	return true
}

// staleCodexDaemonPID reports whether a Codex daemon pid file names a
// process of an earlier boot or one that no longer runs. A file that
// cannot be read or understood counts as a running daemon.
func staleCodexDaemonPID(path string) bool {
	raw, ok := readPrivateCodexDaemonPID(path)
	if !ok {
		return false
	}
	var pid struct {
		PID      int `json:"pid"`
		Identity struct {
			BootID string `json:"bootId"`
		} `json:"processIdentity"`
	}
	if json.Unmarshal(raw, &pid) != nil || pid.PID <= 1 {
		return false
	}
	if boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id"); err == nil && pid.Identity.BootID != "" &&
		strings.TrimSpace(string(boot)) != pid.Identity.BootID {
		return true
	}
	_, err := os.Stat(filepath.Join(procRoot, strconv.Itoa(pid.PID)))
	return errors.Is(err, os.ErrNotExist)
}

func readPrivateCodexDaemonPID(path string) ([]byte, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, false
	}
	raw, err := os.ReadFile(path)
	return raw, err == nil
}

func pathBelow(path, root string) bool {
	return strings.HasPrefix(path, root+string(filepath.Separator))
}

func (c codexMaintenanceInstall) standaloneLaunchMatches(arg0 string, env []byte) bool {
	if arg0 == c.standaloneLauncher || c.commonLauncher != "" && arg0 == c.commonLauncher {
		return true
	}
	if arg0 != "codex" {
		return false
	}
	for _, directory := range filepath.SplitList(procEnvValue(env, "PATH")) {
		if !filepath.IsAbs(directory) {
			return false
		}
		candidate := filepath.Join(directory, "codex")
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return candidate == c.standaloneLauncher || candidate == c.commonLauncher
		}
	}
	return false
}

func standaloneCodexLauncher(link string) bool {
	return strings.HasSuffix(link, "/packages/standalone/current/bin/codex") ||
		strings.HasSuffix(link, "/packages/standalone/current/codex")
}

func ownedStandaloneLink(path string) (string, bool) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink == 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return "", false
	}
	link, err := os.Readlink(path)
	if err != nil || filepath.Clean(link) != link {
		return "", false
	}
	if !filepath.IsAbs(link) {
		link = filepath.Join(filepath.Dir(path), link)
	}
	return link, true
}

func (c codexMaintenanceInstall) standaloneSelection() (string, string, bool) {
	releases := filepath.Join(c.packageDir, "releases")
	if !ownedMaintenanceDir(releases) || !ownedMaintenanceDir(filepath.Dir(c.standaloneLauncher)) {
		return "", "", false
	}
	selector := filepath.Join(c.packageDir, "current")
	launcher, ok := ownedStandaloneLink(c.standaloneLauncher)
	if c.commonLauncher != "" {
		if !ok || launcher != c.commonLauncher || !ownedMaintenanceDir(filepath.Dir(c.commonLauncher)) {
			return "", "", false
		}
		launcher, ok = ownedStandaloneLink(c.commonLauncher)
	}
	if !ok || launcher != filepath.Join(selector, "bin", "codex") && launcher != filepath.Join(selector, "codex") {
		return "", "", false
	}
	selected, ok := ownedStandaloneLink(selector)
	if !ok || filepath.Dir(selected) != releases {
		return "", "", false
	}
	release, ok := strings.CutSuffix(filepath.Base(selected), "-"+c.triple)
	if _, stable := stableHarnessVersion(release); !ok || !stable {
		return "", "", false
	}
	if launcher == filepath.Join(selector, "codex") {
		alias, ok := ownedStandaloneLink(filepath.Join(selected, "codex"))
		if !ok || alias != filepath.Join(selected, "bin", "codex") {
			return "", "", false
		}
	}
	return selected, release, ownedMaintenanceDir(selected)
}

func (c codexMaintenanceInstall) standaloneInstalledBinary(dir string) (*os.File, string, bool) {
	var selectedRelease string
	if dir == c.packageDir {
		selected, release, ok := c.standaloneSelection()
		if !ok {
			return nil, "", false
		}
		dir, selectedRelease = selected, release
	}
	if !ownedMaintenanceDir(dir) || !ownedMaintenanceDir(filepath.Join(dir, "bin")) || !ownedMaintenanceDir(filepath.Join(dir, "codex-path")) ||
		!ownedMaintenanceDir(filepath.Join(dir, "codex-resources")) {
		return nil, "", false
	}
	var manifest struct {
		LayoutVersion int
		Version       string
		Target        string
		Variant       string
		Entrypoint    string
		ResourcesDir  string
		PathDir       string
		ExecServer    string
	}
	raw, ok := readPrivateCodexMetadata(filepath.Join(dir, "codex-package.json"))
	if !ok || json.Unmarshal(raw, &manifest) != nil || manifest.LayoutVersion != 1 || manifest.Target != c.triple || manifest.Variant != "codex" ||
		manifest.Entrypoint != "bin/codex" || manifest.ResourcesDir != "codex-resources" || manifest.PathDir != "codex-path" ||
		manifest.ExecServer != "" && manifest.ExecServer != "bin/codex-exec-server" || selectedRelease != "" && selectedRelease != manifest.Version {
		return nil, "", false
	}
	if _, ok := stableHarnessVersion(manifest.Version); !ok {
		return nil, "", false
	}
	for _, required := range []string{"bin/codex-code-mode-host", "codex-path/rg", "codex-resources/bwrap", manifest.ExecServer} {
		if required == "" {
			continue
		}
		info, err := os.Lstat(filepath.Join(dir, required))
		if err != nil || !ownedNativeBinary(info) {
			return nil, "", false
		}
	}
	path := filepath.Join(dir, "bin", "codex")
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, "", false
	}
	file := os.NewFile(uintptr(fd), path)
	if info, err := file.Stat(); err != nil || !ownedNativeBinary(info) {
		_ = file.Close()
		return nil, "", false
	}
	return file, manifest.Version, true
}

func (c codexMaintenanceInstall) standaloneRunningVersion(ctx context.Context, exe *os.File) (string, bool) {
	path := exe.Name()
	releaseDir := filepath.Dir(filepath.Dir(path))
	if filepath.Dir(releaseDir) != filepath.Join(c.packageDir, "releases") || path != filepath.Join(releaseDir, "bin", "codex") {
		return "", false
	}
	selected, _, ok := c.standaloneSelection()
	info, err := exe.Stat()
	if !ok || err != nil {
		return "", false
	}
	file, release, ok := c.standaloneInstalledBinary(releaseDir)
	if !ok {
		return "", false
	}
	defer func() { _ = file.Close() }()
	onDisk, err := file.Stat()
	if err != nil || !os.SameFile(info, onDisk) || filepath.Base(releaseDir) != release+"-"+c.triple ||
		!c.verifyStandaloneExecutable(ctx, exe, release) {
		return "", false
	}
	return release, selected == releaseDir
}

func (c codexMaintenanceInstall) verifyStandaloneExecutable(ctx context.Context, file *os.File, release string) bool {
	return verifyCodexStandaloneAsset(ctx, release, "codex-"+c.triple, [sha256.Size]byte{}, file)
}

func (c codexMaintenanceInstall) installID() string {
	return ops.UsageID("maintenance-install", c.packageDir)
}

const codexWorkerLockOwner = "minion-owner-v1"

type codexStandaloneLockOwner struct {
	Root, Directory, Birth, Namespace string
	PID                               int
}

// Standalone uses both Linux vendor lock forms. A fallback directory left
// by a dead Worker can be rebound without removing a vendor-created lock.
func lockStandaloneCodex(dir string) (func(), bool) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, false
	}
	file, err := root.OpenFile(codexInstallLock, os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	if err != nil {
		_ = root.Close()
		return nil, false
	}
	unlock := func() { _ = file.Close(); _ = root.Close() }
	info, err := file.Stat()
	if err != nil || !privateCodexMetadata(info) || unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		unlock()
		return nil, false
	}
	owner := acquireCodexFallbackLock(root, file)
	if owner == nil {
		unlock()
		return nil, false
	}
	return func() {
		if lock, err := root.Lstat(codexLegacyLock); err == nil && os.SameFile(owner, lock) {
			retired := fmt.Sprintf(".minion-codex-unlock-%d-%d", os.Getpid(), time.Now().UnixNano())
			if root.Rename(codexLegacyLock, retired) == nil {
				_ = root.RemoveAll(retired)
				_ = syncCodexDirectory(root, ".")
			}
		}
		unlock()
	}, true
}

func acquireCodexFallbackLock(root *os.Root, locked *os.File) os.FileInfo {
	directory, err := root.Open(".")
	if err != nil {
		return nil
	}
	defer func() { _ = directory.Close() }()
	rootInfo, err := directory.Stat()
	if err != nil {
		return nil
	}
	lock, err := root.Lstat(codexInstallLock)
	pinned, statErr := locked.Stat()
	if err != nil || statErr != nil || !os.SameFile(lock, pinned) {
		return nil
	}
	pid := os.Getpid()
	birth := agentdetect.ProcessBirth(pid)
	namespace, err := os.Readlink("/proc/self/ns/pid")
	if err != nil || birth == "" {
		return nil
	}
	identity := codexStandaloneLockOwner{Root: standaloneReleaseIdentity(rootInfo), Birth: birth, PID: pid, Namespace: namespace}
	if old, err := root.Lstat(codexLegacyLock); err == nil {
		return rebindCodexFallbackLock(root, old, identity)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	stage, err := os.MkdirTemp(root.Name(), ".minion-codex-lock-")
	if err != nil {
		return nil
	}
	stageName := filepath.Base(stage)
	staged, err := root.OpenRoot(stageName)
	if err != nil {
		_ = root.RemoveAll(stageName)
		return nil
	}
	defer func() { _ = staged.Close() }()
	owner, err := staged.Stat(".")
	if err != nil || !recordCodexFallbackLock(staged, owner, identity) ||
		unix.Renameat2(int(directory.Fd()), stageName, int(directory.Fd()), codexLegacyLock, unix.RENAME_NOREPLACE) != nil {
		_ = root.RemoveAll(stageName)
		return nil
	}
	if directory.Sync() != nil {
		return nil // An authenticated lock remains for later reconciliation.
	}
	return owner
}

func recordCodexFallbackLock(lock *os.Root, info os.FileInfo, owner codexStandaloneLockOwner) bool {
	owner.Directory = standaloneReleaseIdentity(info)
	marker, err := json.Marshal(owner)
	if err != nil {
		return false
	}
	fields := []struct{ name, value string }{
		{"pid", strconv.Itoa(owner.PID) + "\n"},
		{"started_at", strconv.FormatInt(time.Now().Unix(), 10) + "\n"},
		{codexWorkerLockOwner, string(marker)},
	}
	for _, field := range fields {
		temp := fmt.Sprintf(".minion-%d-%d-%s", owner.PID, time.Now().UnixNano(), field.name)
		if writeSyncedCodexFile(lock, temp, []byte(field.value)) != nil || lock.Rename(temp, field.name) != nil {
			_ = lock.Remove(temp)
			return false
		}
	}
	return syncCodexDirectory(lock, ".") == nil
}

func rebindCodexFallbackLock(root *os.Root, previous os.FileInfo, owner codexStandaloneLockOwner) os.FileInfo {
	if !previous.IsDir() || previous.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || previous.Mode().Perm()&0o077 != 0 {
		return nil
	}
	lock, err := root.OpenRoot(codexLegacyLock)
	if err != nil {
		return nil
	}
	defer func() { _ = lock.Close() }()
	info, err := lock.Stat(".")
	if err != nil || !os.SameFile(info, previous) {
		return nil
	}
	file, err := lock.OpenFile(codexWorkerLockOwner, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = file.Close() }()
	markerInfo, err := file.Stat()
	var old codexStandaloneLockOwner
	if err != nil || !privateCodexMetadata(markerInfo) || markerInfo.Size() > 1024 || json.NewDecoder(io.LimitReader(file, 1024)).Decode(&old) != nil ||
		old.Root != owner.Root || old.Directory != standaloneReleaseIdentity(info) || !codexLockOwnerGone(old, owner) {
		return nil
	}
	if !recordCodexFallbackLock(lock, info, owner) {
		return nil
	}
	current, err := root.Lstat(codexLegacyLock)
	if err != nil || !os.SameFile(info, current) {
		return nil
	}
	return current
}

func codexLockOwnerGone(old, current codexStandaloneLockOwner) bool {
	if old.PID <= 1 || old.Birth == "" || old.Namespace == "" || old.Birth == current.Birth {
		return false
	}
	oldFields, fields := strings.Split(old.Birth, ":"), strings.Split(current.Birth, ":")
	if len(oldFields) != 3 || len(fields) != 3 || oldFields[0] != strconv.Itoa(old.PID) || len(oldFields[1]) != 36 {
		return false
	}
	if oldFields[1] != fields[1] {
		return true // The previous boot's process cannot still own this local lock.
	}
	if old.Namespace != current.Namespace {
		return false
	}
	if live := agentdetect.ProcessBirth(old.PID); live != "" {
		return live != old.Birth
	}
	_, err := os.Stat(filepath.Join("/proc", strconv.Itoa(old.PID)))
	return errors.Is(err, os.ErrNotExist)
}

func syncCodexDirectory(root *os.Root, path string) error {
	file, err := root.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

func writeSyncedCodexFile(root *os.Root, path string, data []byte) error {
	file, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return errors.Join(err, file.Sync(), file.Close())
}

func privateCodexMetadata(info os.FileInfo) bool {
	st := info.Sys().(*syscall.Stat_t)
	return info.Mode().IsRegular() && info.Mode().Perm()&0o022 == 0 && st.Nlink == 1 && st.Uid == uint32(os.Geteuid())
}

func readPrivateCodexMetadata(path string) ([]byte, bool) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, false
	}
	file := os.NewFile(uintptr(fd), path)
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !privateCodexMetadata(info) || info.Size() > codexProofLimit {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(file, codexProofLimit+1))
	return data, err == nil && len(data) <= codexProofLimit
}

func (c codexMaintenanceInstall) standaloneLatest(ctx context.Context) string {
	release, _ := codexStandaloneMetadata(ctx, "/channels/latest", "codex-package-"+c.triple+".tar.gz")
	return release
}

func codexStandaloneMetadata(ctx context.Context, path, asset string) (string, [sha256.Size]byte) {
	var digest [sha256.Size]byte
	var metadata struct {
		Tag    string `json:"tag_name"`
		Assets []struct{ Name, Digest string }
	}
	raw := readCodexPublic(ctx, codexStandaloneOrigin+path, 128<<10)
	if json.Unmarshal(raw, &metadata) != nil {
		return "", digest
	}
	release, ok := strings.CutPrefix(metadata.Tag, "rust-v")
	if _, stable := stableHarnessVersion(release); !ok || !stable {
		return "", digest
	}
	for _, a := range metadata.Assets {
		if a.Name != asset {
			continue
		}
		sum, ok := strings.CutPrefix(a.Digest, "sha256:")
		decoded, err := hex.DecodeString(sum)
		if !ok || err != nil || len(decoded) != len(digest) {
			return "", digest
		}
		copy(digest[:], decoded)
		return release, digest
	}
	return "", digest
}

func readCodexPublic(ctx context.Context, url string, limit int64) []byte {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	res, err := maintenanceReleaseClient.Do(req)
	if err != nil {
		return nil
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil
	}
	return b
}

func verifyCodexStandaloneReleaseAsset(ctx context.Context, release, asset string, digest [sha256.Size]byte, file *os.File) bool {
	info, err := file.Stat()
	if err != nil || info.Size() <= 0 || info.Size() > claudeBinaryLimit {
		return false
	}
	if digest == [sha256.Size]byte{} {
		h := sha256.New()
		_, err := io.Copy(h, io.NewSectionReader(file, 0, info.Size()))
		if err != nil || ctx.Err() != nil {
			return false
		}
		copy(digest[:], h.Sum(nil))
	}
	signature := readCodexPublic(ctx, codexStandaloneOrigin+"/releases/"+release+"/"+asset+".sigstore", codexProofLimit)
	index, err := version.CodexReleaseLogIndex(signature)
	if err != nil {
		return false
	}
	proof := readCodexPublic(ctx, codexRekorOrigin+strconv.FormatInt(index, 10), codexProofLimit)
	if len(proof) == 0 {
		return false
	}
	cache, err := os.MkdirTemp("", "minion-codex-signature-")
	if err != nil {
		return false
	}
	defer func() { _ = os.RemoveAll(cache) }()
	return version.VerifyCodexRelease(ctx, cache, release, digest, io.NewSectionReader(file, 0, info.Size()), signature, proof) == nil
}

func (c codexMaintenanceInstall) stageStandalone(ctx context.Context, desired string) (string, func(), bool) {
	asset := "codex-package-" + c.triple + ".tar.gz"
	version, digest := codexStandaloneMetadata(ctx, "/releases/"+desired+"/release.json", asset)
	if version != desired || digest == [sha256.Size]byte{} {
		return "", nil, false
	}
	stage, err := os.MkdirTemp(filepath.Join(c.packageDir, "releases"), ".minion-codex-")
	if err != nil {
		return "", nil, false
	}
	cleanup := func() { _ = os.RemoveAll(stage) }
	candidate := filepath.Join(stage, "release")
	file, err := os.CreateTemp(stage, "package-*.tar.gz")
	if err != nil {
		cleanup()
		return "", nil, false
	}
	defer func() { _ = file.Close() }()
	if !fetchMaintenanceAsset(ctx, codexStandaloneDownloadClient, codexStandaloneOrigin+"/releases/"+desired+"/"+asset, c.packageDir, file, codexArchiveLimit, digest) ||
		!verifyCodexStandaloneAsset(ctx, desired, asset, digest, file) || os.Mkdir(candidate, 0o700) != nil {
		cleanup()
		return "", nil, false
	}
	info, err := file.Stat()
	if err != nil || unpackCodexStandalone(ctx, candidate, io.NewSectionReader(file, 0, info.Size())) != nil {
		cleanup()
		return "", nil, false
	}
	bin, installed, ok := c.standaloneInstalledBinary(candidate)
	if !ok {
		cleanup()
		return "", nil, false
	}
	verified := installed == desired && c.version(ctx, bin) == desired
	_ = bin.Close()
	if !verified {
		cleanup()
		return "", nil, false
	}
	return candidate, cleanup, true
}

func unpackCodexStandalone(ctx context.Context, dest string, archive io.Reader) error {
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	gzipReader, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	defer func() { _ = gzipReader.Close() }()
	total := &io.LimitedReader{R: gzipReader, N: codexExpandedLimit + 1}
	entries := tar.NewReader(total)
	for count := 0; count < 4096; count++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := entries.Next()
		if errors.Is(err, io.EOF) && total.N > 0 {
			if _, err := io.Copy(io.Discard, total); err != nil || total.N == 0 {
				return errors.New("invalid or oversized Codex standalone archive")
			}
			if err := root.Symlink("bin/codex", "codex"); err != nil {
				return err
			}
			return fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() {
					return syncCodexDirectory(root, path)
				}
				return nil
			})
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(hdr.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsRune(name, '\\') || hdr.Size > claudeBinaryLimit || hdr.Mode&0o7000 != 0 {
			return errors.New("unsupported entry in Codex standalone archive")
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := root.Mkdir(name, 0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, hdr.FileInfo().Mode().Perm()&0o700)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(file, entries)
			err = errors.Join(copyErr, file.Sync(), file.Close())
			if err != nil {
				return err
			}
		default:
			return errors.New("unsupported entry type in Codex standalone archive")
		}
	}
	return errors.New("too many entries in Codex standalone archive")
}

func standaloneReleaseIdentity(info os.FileInfo) string {
	st := info.Sys().(*syscall.Stat_t)
	return ops.UsageID("maintenance-standalone-release", strconv.FormatUint(uint64(st.Dev), 10), strconv.FormatUint(uint64(st.Ino), 10))
}

func (c codexMaintenanceInstall) standaloneMarker() string {
	data, ok := readPrivateCodexMetadata(filepath.Join(c.packageDir, codexUpdateMarker))
	if !ok {
		return ""
	}
	return strings.TrimSuffix(string(data), "\n")
}

func (c codexMaintenanceInstall) standaloneMetadata(root *os.Root, stage, previous, release string) bool {
	info, err := root.Lstat("current")
	if err != nil {
		return false
	}
	st := info.Sys().(*syscall.Stat_t)
	history := fmt.Sprintf("%s\n%s\n%d %d %d.%09d\n", release, previous, st.Dev, st.Ino, st.Ctim.Sec, st.Ctim.Nsec)
	if err := writeSyncedCodexFile(root, filepath.Join(stage, "selection-history"), []byte(history)); err != nil {
		return false
	}
	if err := writeSyncedCodexFile(root, filepath.Join(stage, codexUpdateMarker), []byte(release+"\n")); err != nil {
		return false
	}
	return syncCodexDirectory(root, stage) == nil &&
		root.Rename(filepath.Join(stage, "selection-history"), "selection-history") == nil &&
		root.Rename(filepath.Join(stage, codexUpdateMarker), codexUpdateMarker) == nil &&
		syncCodexDirectory(root, ".") == nil
}

func (c codexMaintenanceInstall) exclusiveStandalone(ctx context.Context, pid int) bool {
	processes, err := os.ReadDir(procRoot)
	running, statErr := os.Stat(filepath.Join(procRoot, strconv.Itoa(pid), "exe"))
	if err != nil || len(processes) > 32768 || statErr != nil {
		return false
	}
	for _, process := range processes {
		other, err := strconv.Atoi(process.Name())
		if ctx.Err() != nil {
			return false
		}
		if err != nil || other <= 1 || other == pid {
			continue
		}
		dir := filepath.Join(procRoot, process.Name())
		exe := filepath.Join(dir, "exe")
		if path, err := os.Readlink(exe); err == nil {
			if pathBelow(strings.TrimSuffix(path, " (deleted)"), c.packageDir) {
				if c.commonLauncher != "" && c.sharedStandalonePeer(ctx, other, path, running) {
					continue
				}
				return false
			}
			if info, err := os.Stat(exe); err == nil && os.SameFile(info, running) {
				return false
			}
		} else if info, err := os.Stat(dir); err == nil && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid()) {
			if processEnded(other) {
				continue
			}
			comm, err := os.ReadFile(filepath.Join(dir, "comm"))
			name := strings.TrimSpace(string(comm))
			if err == nil && (strings.HasPrefix(name, "codex") || name == "rg" || name == "bwrap") {
				return false
			}
		}
	}
	return true
}

// processEnded: the process has ended and is only kept until its parent asks
// for its exit status (a zombie). It has no executable any more and uses no
// installation, and it can stay for as long as its parent runs.
func processEnded(pid int) bool {
	procs, err := (agentdetect.ProcSource{Root: procRoot}).Ancestors(context.Background(), pid, pid)
	return err == nil && len(procs) == 1 && (procs[0].State == "Z" || procs[0].State == "X")
}

func (c codexMaintenanceInstall) sharedStandalonePeer(ctx context.Context, pid int, image string, running os.FileInfo) bool {
	birth := agentdetect.ProcessBirth(pid)
	if birth == "" {
		return false
	}
	proc := openOwnedProc(pid)
	if proc == nil {
		return false
	}
	defer func() { _ = proc.Close() }()
	if !usageProcHasWorkerUID(proc) {
		return false
	}
	peer, err := (agentdetect.ProcSource{Root: procRoot}).Ancestors(ctx, pid, pid)
	if err != nil || len(peer) != 1 || !peer[0].Running() || !peer[0].Foreground() || peer[0].TTY == "" || !ordinaryCodexArguments(peer[0].Args) {
		return false
	}
	raw, ok := readProcFile(proc, "environ", processEnvLimit)
	if !ok {
		return false
	}
	home := procEnvValue(raw, "HOME")
	profile := sessionUsageProfile("codex", filterProcessEnv(raw))
	if home == c.home || profile == c.standaloneProfile {
		return false
	}
	peerInstall, ok := ordinaryStandaloneCodexInstall(monitorProcess{processHome: home, profile: profile}, raw)
	if !ok || peerInstall.commonLauncher != c.commonLauncher || peerInstall.packageDir != c.packageDir ||
		!peerInstall.standaloneLaunchMatches(peer[0].Args[0], raw) {
		return false
	}
	if policy := standaloneOrdinaryPolicy(profile, proc, peer[0].Args); policy.identity == "" {
		return false
	}
	if harnessProcessProtected(proc, raw, func() bool { return peer[0].Foreground() && peer[0].TTY != "" }) {
		return false
	}
	releaseDir := filepath.Dir(filepath.Dir(image))
	if filepath.Dir(releaseDir) != filepath.Join(c.packageDir, "releases") || image != filepath.Join(releaseDir, "bin", "codex") {
		return false
	}
	file, version, ok := c.standaloneInstalledBinary(releaseDir)
	if !ok {
		return false
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	actual, actualErr := os.Stat(filepath.Join(proc.Name(), "exe"))
	// An already verified running inode may have been used by both panes.
	// A different retained release needs its own signature verification.
	return err == nil && actualErr == nil && os.SameFile(info, actual) && filepath.Base(releaseDir) == version+"-"+c.triple &&
		(os.SameFile(info, running) || c.verifyStandaloneExecutable(ctx, file, version)) && agentdetect.ProcessBirth(pid) == birth
}

func (m *usageMaintenanceRun) standaloneHold(c codexMaintenanceInstall) string {
	if m.sameSelection() && m.receipt.Install == c.installID() && m.receipt.Phase == "installing" {
		return "uncertain"
	}
	return "unsupported"
}

func (m *usageMaintenanceRun) standaloneTracking(ctx context.Context, c codexMaintenanceInstall, installed string, guard func(context.Context) bool) bool {
	selected, _, ok := c.standaloneSelection()
	if !ok || !c.standaloneHistoryOwned() {
		return false
	}
	marker := c.standaloneMarker()
	selectedName := filepath.Base(selected)
	// The previous attempt can have selected a verified release immediately
	// before interruption. Resume the metadata writes only for that inode.
	r := m.receipt
	if !m.sameSelection() || r.Install != c.installID() || r.Phase != "installing" {
		return marker == selectedName
	}
	if r.Available != installed || marker == "" || marker != r.Conversation && marker != selectedName || !guard(ctx) {
		return false
	}
	info, err := os.Stat(selected)
	if err != nil || r.Policy != standaloneReleaseIdentity(info) {
		return false
	}
	r.Phase = "installed"
	if marker == selectedName {
		return m.save(ctx, r)
	}
	root, err := os.OpenRoot(c.packageDir)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	temp, err := os.MkdirTemp(c.packageDir, ".minion-codex-recover-")
	if err != nil {
		return false
	}
	defer func() { _ = root.RemoveAll(filepath.Base(temp)) }()
	if m.check(ctx) != "" || !c.standaloneMetadata(root, filepath.Base(temp), marker, selectedName) {
		return false
	}
	return m.save(ctx, r)
}

func (c codexMaintenanceInstall) standaloneHistoryOwned() bool {
	info, err := os.Lstat(filepath.Join(c.packageDir, "selection-history"))
	return errors.Is(err, os.ErrNotExist) || err == nil && privateCodexMetadata(info)
}

func (m *usageMaintenanceRun) promoteStandaloneCodex(ctx context.Context, c codexMaintenanceInstall, candidate string,
	result ops.UsageMaintenanceResult, executable string, guard func(context.Context) bool) string {
	selected, _, ok := c.standaloneSelection()
	selector := filepath.Join(c.packageDir, "current")
	before, statErr := os.Lstat(selector)
	candidateInfo, err := os.Stat(candidate)
	if !ok || err != nil || statErr != nil || c.standaloneMarker() != filepath.Base(selected) || !c.standaloneHistoryOwned() {
		return "busy"
	}
	root, err := os.OpenRoot(c.packageDir)
	if err != nil {
		return "unavailable"
	}
	defer func() { _ = root.Close() }()
	stage := filepath.Join("releases", filepath.Base(filepath.Dir(candidate)))
	stagedRelease := filepath.Join(stage, "release")
	releaseName := result.AvailableVersion + "-" + c.triple
	newPath := filepath.Join("releases", releaseName)
	newLink := filepath.Join(stage, "current")
	if err := root.Symlink(filepath.Join(c.packageDir, newPath), newLink); err != nil || syncCodexDirectory(root, stage) != nil {
		return "unavailable"
	}
	fd, err := root.Open(".")
	if err != nil {
		return "unavailable"
	}
	defer func() { _ = fd.Close() }()
	next := store.UsageMaintenanceReceipt{Revision: m.args.Revision, Attempt: m.args.AttemptID, Phase: "installing", OldBinding: m.args.Monitor.Binding,
		Running: result.RunningVersion, Available: result.AvailableVersion, Install: c.installID(), Executable: executable,
		Conversation: filepath.Base(selected), Policy: standaloneReleaseIdentity(candidateInfo), StartedAt: time.Now().UnixNano(), Rearmed: m.rearmed()}
	if !m.save(ctx, next) {
		return "unavailable"
	}
	stillSelected := func() bool {
		current, err := root.Lstat("current")
		return err == nil && os.SameFile(before, current) && c.standaloneMarker() == next.Conversation && c.standaloneHistoryOwned()
	}
	if !guard(ctx) || !stillSelected() || m.check(ctx) != "" {
		next.Phase = "deferred"
		if m.save(ctx, next) {
			return "busy"
		}
		return "uncertain"
	}
	if unix.Renameat2(int(fd.Fd()), stagedRelease, int(fd.Fd()), newPath, unix.RENAME_NOREPLACE) != nil {
		next.Phase = "deferred"
		if m.save(ctx, next) {
			return "failed"
		}
		return "uncertain"
	}
	if syncCodexDirectory(root, "releases") != nil || syncCodexDirectory(root, stage) != nil || !stillSelected() ||
		m.check(ctx) != "" || root.Rename(newLink, "current") != nil || fd.Sync() != nil ||
		!c.standaloneMetadata(root, stage, next.Conversation, releaseName) {
		return "uncertain"
	}
	installedPath, release, ok := c.standaloneSelection()
	installed, err := os.Stat(installedPath)
	if !ok || err != nil || release != result.AvailableVersion || !os.SameFile(candidateInfo, installed) || c.standaloneMarker() != releaseName {
		return "uncertain"
	}
	next.Phase = "installed"
	if !m.save(ctx, next) {
		return "uncertain"
	}
	return "installed"
}

type standaloneProbePolicy struct {
	identity   string
	mcpServers string
	configured bool
}

// Attest the interactive configuration without forwarding its launch options
// to the metadata-only process.
func standaloneOrdinaryLaunchOptions(args []string) bool {
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return true
		}
		if !strings.HasPrefix(arg, "-") || arg == "--no-alt-screen" {
			continue
		}
		flag, value, inline := strings.Cut(arg, "=")
		switch flag {
		case "-c", "--config", "-s", "--sandbox", "-m", "--model", "-a", "--ask-for-approval":
		default:
			return false
		}
		if !inline {
			i++
			if i >= len(args) {
				return false
			}
			value = args[i]
		}
		if value == "" || strings.HasPrefix(value, "-") {
			return false
		}
		switch flag {
		case "-c", "--config":
			if !codexNonRoutingPreference(value) {
				return false
			}
		case "-s", "--sandbox":
			if !codexNonRoutingPreference("sandbox_mode=" + value) {
				return false
			}
		}
	}
	return true
}

func standaloneOrdinaryPolicy(profile string, process *os.File, args []string) standaloneProbePolicy {
	if !standaloneOrdinaryLaunchOptions(args) {
		return standaloneProbePolicy{}
	}
	var work [4096]byte
	n, err := unix.Readlinkat(int(process.Fd()), "cwd", work[:])
	if err != nil || n >= len(work) {
		return standaloneProbePolicy{}
	}
	cwd := string(work[:n])
	if !filepath.IsAbs(cwd) || filepath.Clean(cwd) != cwd || strings.HasSuffix(cwd, " (deleted)") {
		return standaloneProbePolicy{}
	}
	for candidate := cwd; ; candidate = filepath.Dir(candidate) {
		path := filepath.Join(candidate, ".codex", "config.toml")
		if path != filepath.Join(profile, "config.toml") {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				return standaloneProbePolicy{}
			}
		}
		if marker, err := os.Lstat(filepath.Join(candidate, ".git")); err == nil && (marker.IsDir() || marker.Mode().IsRegular()) {
			break
		}
		if candidate == "/" {
			break
		}
	}
	for _, path := range []string{filepath.Join(profile, "requirements.toml"), "/etc/codex", "/etc/.codex", "/.codex/config.toml"} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return standaloneProbePolicy{}
		}
	}
	var config []byte
	var servers string
	path := filepath.Join(profile, "config.toml")
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		var ok bool
		config, ok = readPrivateCodexMetadata(path)
		if !ok {
			return standaloneProbePolicy{}
		}
		servers, ok = standaloneCodexPreferences(config)
		if !ok {
			return standaloneProbePolicy{}
		}
	}
	hooks := ""
	if info, err := os.Lstat(filepath.Join(profile, "hooks.json")); !errors.Is(err, os.ErrNotExist) {
		if err != nil || !privateCodexMetadata(info) {
			return standaloneProbePolicy{}
		}
		st := info.Sys().(*syscall.Stat_t)
		hooks = fmt.Sprintf("%d %d %d %d", st.Dev, st.Ino, st.Ctim.Sec, st.Ctim.Nsec)
	}
	return standaloneProbePolicy{identity: ops.UsageID("standalone-codex-preferences", cwd, string(config), hooks),
		mcpServers: servers, configured: config != nil || hooks != ""}
}

// Accept only recognized preference tables and bounded, single-line
// extension declarations. MCP identities must be safe dotted-override keys.
func standaloneCodexPreferences(config []byte) (string, bool) {
	section := ""
	servers := map[string]bool{}
	for line := range strings.SplitSeq(string(config), "\n") {
		line = strings.TrimSpace(codexPreferenceWithoutComment(line))
		if line == "" {
			continue
		}
		if heading, ok := strings.CutPrefix(line, "["); ok {
			heading, ok = strings.CutSuffix(heading, "]")
			if !ok {
				return "", false
			}
			switch heading {
			case "features", "sandbox_workspace_write", "tui":
				section = heading
			case "tui.model_availability_nux":
				// Codex records here how often it announced a model.
				section = "counters"
			default:
				kind, name, _ := strings.Cut(heading, ".")
				switch kind {
				case "projects":
					path, valid := codexPreferenceString(name)
					if !valid || !filepath.IsAbs(path) {
						return "", false
					}
					section = "project"
				case "mcp_servers":
					server, subtable, _ := strings.Cut(name, ".")
					if parsed, quoted := codexPreferenceString(server); quoted {
						server = parsed
					}
					// Codex writes a table for each tool whose approval the person chose.
					if tool, perTool := strings.CutPrefix(subtable, "tools."); perTool {
						// The tool name is one key segment and is never passed on. A
						// quoted name may hold the dots an MCP tool name can have.
						if _, quoted := codexPreferenceString(tool); !quoted && !codexPreferenceBareKey(tool) {
							return "", false
						}
						if !codexPreferenceBareKey(server) {
							return "", false
						}
						servers[server] = true
						section = "tool"
						break
					}
					if !codexPreferenceBareKey(server) || subtable != "" && subtable != "env" && subtable != "http_headers" && subtable != "env_http_headers" {
						return "", false
					}
					servers[server] = true
					section = "extension"
				case "hooks":
					// Only the trust record Codex keeps for hooks.json entries.
					// A hook defined in the configuration itself stays refused.
					state, entry, nested := strings.Cut(name, ".")
					if _, quoted := codexPreferenceString(entry); state != "state" || nested && !quoted {
						return "", false
					}
					section = "hook-state"
				case "marketplaces", "plugins":
					if _, quoted := codexPreferenceString(name); !quoted && !codexPreferenceBareKey(name) {
						return "", false
					}
					section = "extension"
				default:
					return "", false
				}
			}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || !standaloneCodexPreference(section, strings.TrimSpace(key), strings.TrimSpace(value)) {
			return "", false
		}
	}
	if len(servers) > 32 {
		return "", false
	}
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	slices.Sort(names)
	return strings.Join(names, " "), true
}

func codexPreferenceWithoutComment(line string) string {
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if quote == '"' && c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		} else if c == '#' {
			return line[:i]
		} else if c == '"' || c == '\'' {
			quote = c
		}
	}
	return line
}

func codexPreferenceBareKey(key string) bool {
	if len(key) == 0 || len(key) > 64 {
		return false
	}
	for _, c := range key {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func codexPreferenceString(value string) (string, bool) {
	if len(value) < 2 || len(value) > 4096 {
		return "", false
	}
	if value[0] == '\'' && value[len(value)-1] == '\'' {
		literal := value[1 : len(value)-1]
		return literal, !strings.ContainsRune(literal, '\'')
	}
	if value[0] != '"' {
		return "", false
	}
	text, err := strconv.Unquote(value)
	return text, err == nil
}

func standaloneCodexPreference(section, key, value string) bool {
	text, stringValue := codexPreferenceString(value)
	boolean := value == "true" || value == "false"
	stringsOnly := func() bool {
		var list []string
		return strings.HasPrefix(value, "[") && json.Unmarshal([]byte(value), &list) == nil
	}
	positiveCount := func() bool {
		n, err := strconv.ParseUint(strings.ReplaceAll(value, "_", ""), 10, 63)
		return err == nil && n > 0 && !strings.HasPrefix(value, "_") && !strings.HasSuffix(value, "_")
	}
	switch section {
	case "":
		switch key {
		case "model", "model_reasoning_effort", "model_reasoning_summary", "model_verbosity", "personality", "approval_policy":
			return stringValue
		case "sandbox_mode":
			return stringValue && (text == "workspace-write" || text == "read-only" || text == "danger-full-access")
		case "cli_auth_credentials_store":
			return stringValue && (text == "file" || text == "keyring" || text == "auto")
		case "model_provider":
			return stringValue && text == "openai"
		case "check_for_update_on_startup":
			return value == "true"
		case "suppress_unstable_features_warning", "hide_agent_reasoning", "show_raw_agent_reasoning":
			return boolean
		case "model_context_window", "model_auto_compact_token_limit":
			return positiveCount()
		case "service_tier":
			return stringValue
		}
	case "tool":
		return key == "approval_mode" && stringValue
	case "hook-state":
		return key == "trusted_hash" && stringValue || key == "enabled" && boolean
	case "counters":
		_, quotedKey := codexPreferenceString(key)
		return (quotedKey || codexPreferenceBareKey(key)) && (positiveCount() || value == "0")
	case "extension":
		_, quotedKey := codexPreferenceString(key)
		_, numberErr := strconv.ParseFloat(value, 64)
		return (quotedKey || codexPreferenceBareKey(key)) && (stringValue || boolean || numberErr == nil || stringsOnly())
	case "project":
		return key == "trust_level" && stringValue && (text == "trusted" || text == "untrusted")
	case "features":
		switch key {
		case "hooks", "codex_hooks", "unified_exec", "shell_tool":
			return boolean
		case "apps", "plugins":
			return boolean
		}
	case "sandbox_workspace_write":
		switch key {
		case "network_access", "exclude_tmpdir_env_var", "exclude_slash_tmp":
			return boolean
		case "writable_roots":
			return stringsOnly()
		}
	case "tui":
		switch key {
		case "status_line", "terminal_title":
			return stringsOnly()
		case "notifications":
			return boolean || stringsOnly()
		case "animations", "show_tooltips", "screen_reader_detection_done":
			return boolean
		case "theme", "notification_method":
			return stringValue
		}
	}
	return false
}
