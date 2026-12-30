//go:build linux && !android

package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
	"golang.org/x/sys/unix"
)

const codexNPMRegistry = "https://registry.npmjs.org"

const codexMaintenanceNPM = "/usr/bin/npm"

var runCodexNPM = runCodexNPMInstall

// Native npm installs have a stable launcher in bin and an architecture
// package beneath the official package directory. The old process continues
// executing its existing inode when the package directory is exchanged.
type codexMaintenanceInstall struct {
	home, prefix, packageDir, platform, triple string
	standaloneLauncher                         string
	commonLauncher, standaloneProfile          string
	standalonePolicy                           standaloneProbePolicy
}

func (c codexMaintenanceInstall) standalone() bool { return c.standaloneLauncher != "" }

func readCodexMaintenance(ctx context.Context, current monitorSession, receipt store.UsageMaintenanceReceipt) (codexMaintenanceInstall, string) {
	p := current.process
	if os.Geteuid() == 0 || os.Geteuid() != os.Getuid() {
		return codexMaintenanceInstall{}, maintenanceProtected
	}
	if agentdetect.ProcessBirth(p.pid) != p.birth {
		return codexMaintenanceInstall{}, maintenanceLaunchConfig
	}
	dir := openOwnedProc(p.pid)
	if dir == nil {
		return codexMaintenanceInstall{}, maintenanceLaunchConfig
	}
	defer func() { _ = dir.Close() }()
	raw, ok := readProcFile(dir, "environ", processEnvLimit)
	if !ok {
		return codexMaintenanceInstall{}, maintenanceLaunchConfig
	}
	if !usageProcHasWorkerUID(dir) || protectedOrdinaryHarnessProcess(ctx, current, dir, raw) {
		return codexMaintenanceInstall{}, maintenanceProtected
	}
	if maintenancePolicyRestricted(raw) {
		return codexMaintenanceInstall{}, maintenanceManaged
	}
	args := procCommandArgs(dir)
	if !ordinaryCodexArguments(args) {
		return codexMaintenanceInstall{}, maintenanceLaunchConfig
	}
	home := procEnvValue(raw, "HOME")
	if !ownedMaintenanceDir(home) || !ownedMaintenanceDir(p.profile) ||
		hasMonitorEnv(raw, "LD_PRELOAD", "LD_LIBRARY_PATH") {
		return codexMaintenanceInstall{}, maintenanceLaunchConfig
	}
	if c, ok := ordinaryStandaloneCodexInstall(p, raw); ok && c.standaloneLaunchMatches(args[0], raw) {
		c.standalonePolicy = standaloneOrdinaryPolicy(p.profile, dir, args)
		if c.standalonePolicy.identity == "" {
			return codexMaintenanceInstall{}, maintenanceLaunchConfig
		}
		if file, match := c.runningBinary(current, receipt); match {
			_ = file.Close()
			return c, ""
		}
	}
	detail := maintenanceInstallerLayout
	for _, c := range codexMaintenanceCandidates(home) {
		if !ownedMaintenanceDir(c.packageDir) || !ownedMaintenanceDir(filepath.Join(c.prefix, "bin")) || !c.launcherOK() {
			continue
		}
		file, ok := c.runningBinary(current, receipt)
		if !ok {
			continue
		}
		_ = file.Close()
		if c.supportsNPMConfig(raw) {
			return c, ""
		}
		detail = maintenanceManaged
	}
	return codexMaintenanceInstall{}, detail
}

func ordinaryCodexArguments(args []string) bool {
	if agentdetect.ProcessHarness(args) != "codex" {
		return false
	}
	for _, arg := range args[1:] {
		if arg == "app-server" || arg == "exec" || arg == "mcp-server" || strings.HasPrefix(arg, "--remote") {
			return false
		}
	}
	return true
}

func codexMaintenanceCandidates(home string) []codexMaintenanceInstall {
	var platform, triple string
	switch runtime.GOARCH {
	case "amd64":
		platform, triple = "linux-x64", "x86_64-unknown-linux-musl"
	case "arm64":
		platform, triple = "linux-arm64", "aarch64-unknown-linux-musl"
	default:
		return nil
	}
	var candidates []codexMaintenanceInstall
	for _, name := range []string{".local", ".npm-global"} {
		prefix := filepath.Join(home, name)
		candidates = append(candidates, codexMaintenanceInstall{home: home, prefix: prefix, packageDir: codexNPMPackage(prefix), platform: platform, triple: triple})
	}
	return candidates
}

func (c codexMaintenanceInstall) supportsNPMConfig(env []byte) bool {
	if maintenancePolicyRestricted(env) {
		return false
	}
	for _, key := range []string{"NPM_CONFIG_PREFIX", "npm_config_prefix"} {
		if prefix := procEnvValue(env, key); prefix != "" && prefix != c.prefix {
			return false
		}
	}
	for _, config := range []string{filepath.Join(c.home, ".npmrc"), "/etc/npmrc", filepath.Join(c.prefix, "etc", "npmrc")} {
		if _, err := os.Lstat(config); errors.Is(err, os.ErrNotExist) {
			continue
		}
		raw, ok := readProfileFile(config)
		if !ok {
			return false
		}
		for line := range strings.SplitSeq(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
				continue
			}
			key, value, ok := strings.Cut(line, "=")
			if !ok || strings.TrimSpace(key) != "prefix" || strings.TrimSpace(value) != c.prefix {
				return false
			}
		}
	}
	return true
}

func codexNPMPackage(prefix string) string {
	return filepath.Join(prefix, "lib", "node_modules", "@openai", "codex")
}

func (c codexMaintenanceInstall) launcherOK() bool {
	if c.standalone() {
		_, _, ok := c.standaloneSelection()
		return ok
	}
	launcher := filepath.Join(c.prefix, "bin", "codex")
	info, err := os.Lstat(launcher)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return false
	}
	owner := info.Sys().(*syscall.Stat_t)
	if int(owner.Uid) != os.Geteuid() {
		return false
	}
	link, err := os.Readlink(launcher)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(link) {
		link = filepath.Join(filepath.Dir(launcher), link)
	}
	want := filepath.Join(c.packageDir, "bin", "codex.js")
	if link != want || !ownedMaintenanceDir(filepath.Dir(want)) {
		return false
	}
	info, err = os.Lstat(want)
	return err == nil && ownedNativeBinary(info)
}

func (c codexMaintenanceInstall) binaryPaths(dir string) []string {
	vendor := filepath.Join(dir, "node_modules", "@openai", "codex-"+c.platform, "vendor", c.triple)
	return []string{filepath.Join(vendor, "codex", "codex"), filepath.Join(vendor, "bin", "codex")}
}

func (c codexMaintenanceInstall) runningBinary(current monitorSession, receipt store.UsageMaintenanceReceipt) (*os.File, bool) {
	dir := openOwnedProc(current.process.pid)
	if dir == nil {
		return nil, false
	}
	defer func() { _ = dir.Close() }()
	var resolved [4096]byte
	n, err := unix.Readlinkat(int(dir.Fd()), "exe", resolved[:])
	if err != nil || n >= len(resolved) {
		return nil, false
	}
	path := strings.TrimSuffix(string(resolved[:n]), " (deleted)")
	fd, err := unix.Openat(int(dir.Fd()), "exe", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil || !ownedNativeBinary(info) || agentdetect.ProcessBirth(current.process.pid) != current.process.birth {
		_ = f.Close()
		return nil, false
	}
	if c.standalone() {
		release := filepath.Dir(filepath.Dir(path))
		if filepath.Dir(release) == filepath.Join(c.packageDir, "releases") && path == filepath.Join(release, "bin", "codex") {
			return f, true
		}
		_ = f.Close()
		return nil, false
	}
	for _, want := range c.binaryPaths(c.packageDir) {
		if path == want {
			return f, true
		}
	}
	// An exchange moves the old executable beneath its private staging root.
	// Only the exact previously recorded running inode can establish this
	// after the path has moved or the old package has been removed.
	if receipt.Executable != "" && receipt.Install == ops.UsageID("maintenance-install", c.packageDir) &&
		receipt.Executable == codexRunningIdentity(current, info) &&
		strings.HasPrefix(path, filepath.Join(filepath.Dir(c.packageDir), ".minion-codex-")) {
		return f, true
	}
	_ = f.Close()
	return nil, false
}

func codexRunningIdentity(current monitorSession, info os.FileInfo) string {
	st := info.Sys().(*syscall.Stat_t)
	return ops.UsageID("maintenance-executable", current.process.birth, strconv.FormatUint(uint64(st.Dev), 10), strconv.FormatUint(st.Ino, 10))
}

func (c codexMaintenanceInstall) installedBinary(dir string) (*os.File, string, bool) {
	if c.standalone() {
		return c.standaloneInstalledBinary(dir)
	}
	if !ownedMaintenanceDir(dir) {
		return nil, "", false
	}
	var pkg struct {
		Name    string            `json:"name"`
		Version string            `json:"version"`
		Bin     map[string]string `json:"bin"`
	}
	data, ok := readProfileFile(filepath.Join(dir, "package.json"))
	if !ok || json.Unmarshal(data, &pkg) != nil || pkg.Name != "@openai/codex" ||
		strings.TrimPrefix(pkg.Bin["codex"], "./") != "bin/codex.js" {
		return nil, "", false
	}
	if _, ok := stableHarnessVersion(pkg.Version); !ok {
		return nil, "", false
	}
	for _, path := range c.binaryPaths(dir) {
		if !ownedMaintenanceDir(filepath.Dir(path)) {
			continue
		}
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		if err != nil {
			continue
		}
		f := os.NewFile(uintptr(fd), path)
		info, err := f.Stat()
		if err == nil && ownedNativeBinary(info) {
			return f, pkg.Version, true
		}
		_ = f.Close()
	}
	return nil, "", false
}

func (c codexMaintenanceInstall) version(ctx context.Context, exe *os.File) string {
	s, ok := newCodexScratch()
	if !ok {
		return ""
	}
	defer s.clean()
	probe, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	cmd := exec.CommandContext(probe, "/proc/self/fd/3", "--version")
	cmd.Args[0] = exe.Name()
	cmd.ExtraFiles = []*os.File{exe}
	cmd.Env = []string{"HOME=" + s.home, "CODEX_HOME=" + s.profile, "TMPDIR=" + s.tmp, "PATH=/usr/bin:/bin", "TERM=dumb"}
	cmd.Dir = s.home
	cmd.WaitDelay = 200 * time.Millisecond
	var out usageOutput
	cmd.Stdout = &out
	probeInGroup(cmd)
	err := cmd.Run()
	endProbeGroup(cmd)
	if err != nil {
		return ""
	}
	version, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "codex-cli ")
	if _, valid := stableHarnessVersion(version); ok && valid {
		return version
	}
	return ""
}

func (c codexMaintenanceInstall) confirmAccount(ctx context.Context, exe *os.File, profile string, target ops.UsageMonitorTarget) string {
	probe, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	args := []string{"app-server", "--listen", "stdio://"}
	if c.standalonePolicy.configured {
		args = []string{"--disable", "hooks", "--disable", "plugins", "--disable", "apps"}
		for _, server := range strings.Fields(c.standalonePolicy.mcpServers) {
			args = append(args, "-c", "mcp_servers."+server+".enabled=false")
		}
		args = append(args, "app-server", "--listen", "stdio://", "--strict-config")
	}
	cmd := exec.CommandContext(probe, "/proc/self/fd/3", args...)
	cmd.Args[0] = exe.Name()
	cmd.ExtraFiles = []*os.File{exe}
	cmd.Env = []string{"HOME=" + c.home, "CODEX_HOME=" + profile, "PATH=/usr/bin:/bin", "TERM=dumb", codexRemoteControlOff + "=1"}
	cmd.Dir = "/"
	cmd.WaitDelay = 200 * time.Millisecond
	a, err := readCodexAccountCommand(cmd, func(p codexStatusPipe) (ops.UsageAccount, error) {
		return readCodexAccountStatus(p, "", time.Now(), true)
	})
	if probe.Err() != nil {
		return "unavailable"
	}
	if err != nil {
		var status nativeAuthStatus
		if errors.As(err, &status) {
			if status.status == "signed_out" {
				return "signed_out"
			}
			return "unsupported"
		}
		return "unavailable"
	}
	if a.ID != target.AccountID || a.Provider != target.Provider {
		return "changed"
	}
	return ""
}

func codexLatestNPMRelease(ctx context.Context) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, codexNPMRegistry+"/@openai%2Fcodex/latest", nil)
	if err != nil {
		return ""
	}
	resp, err := maintenanceReleaseClient.Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var pkg struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Dist    struct {
			Tarball, Integrity string
		} `json:"dist"`
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	if err != nil || json.Unmarshal(raw, &pkg) != nil || pkg.Name != "@openai/codex" ||
		pkg.Dist.Tarball != codexNPMRegistry+"/@openai/codex/-/codex-"+pkg.Version+".tgz" ||
		!strings.HasPrefix(pkg.Dist.Integrity, "sha512-") {
		return ""
	}
	sum, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(pkg.Dist.Integrity, "sha512-"))
	if err != nil || len(sum) != 64 {
		return ""
	}
	if _, ok := stableHarnessVersion(pkg.Version); ok {
		return pkg.Version
	}
	return ""
}

func trustedCodexNPM() bool {
	resolved, err := filepath.EvalSymlinks(codexMaintenanceNPM)
	if err != nil || !strings.HasPrefix(resolved, "/usr/") {
		return false
	}
	for path := resolved; path != "/"; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if err != nil || info.Mode().Perm()&0o022 != 0 || info.Sys().(*syscall.Stat_t).Uid != 0 {
			return false
		}
		if path == resolved && (!info.Mode().IsRegular() || info.Mode().Perm()&0o100 == 0) || path != resolved && !info.IsDir() {
			return false
		}
	}
	return true
}

func (c codexMaintenanceInstall) stage(ctx context.Context, desired string) (string, func(), bool) {
	if _, ok := stableHarnessVersion(desired); !ok {
		return "", nil, false
	}
	if c.standalone() {
		return c.stageStandalone(ctx, desired)
	}
	// Use a private prefix on the same filesystem. npm never writes to the
	// live prefix, a global lockfile, a shell profile or a shared npm cache.
	stage, err := os.MkdirTemp(filepath.Dir(c.packageDir), ".minion-codex-")
	if err != nil {
		return "", nil, false
	}
	cleanup := func() { _ = os.RemoveAll(stage) }
	if !runCodexNPM(ctx, c.home, stage, desired) {
		cleanup()
		return "", nil, false
	}
	candidate := codexNPMPackage(stage)
	f, version, ok := c.installedBinary(candidate)
	if !ok {
		cleanup()
		return "", nil, false
	}
	verified := version == desired && c.version(ctx, f) == desired
	_ = f.Close()
	if !verified {
		cleanup()
		return "", nil, false
	}
	return candidate, cleanup, true
}

func runCodexNPMInstall(ctx context.Context, home, stage, desired string) bool {
	if !trustedCodexNPM() {
		return false
	}
	install, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	cmd := exec.CommandContext(install, codexMaintenanceNPM, "install", "--global", "--prefix", stage,
		"--cache", filepath.Join(stage, "cache"), "--userconfig", "/dev/null", "--globalconfig", "/dev/null",
		"--ignore-scripts", "--no-audit", "--no-fund", "--loglevel", "silent", "--registry", codexNPMRegistry, "@openai/codex@"+desired)
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "TERM=dumb", "NO_UPDATE_NOTIFIER=1"}
	cmd.Dir = stage
	cmd.WaitDelay = 200 * time.Millisecond
	probeInGroup(cmd)
	err := cmd.Run()
	endProbeGroup(cmd)
	return err == nil
}

func (c codexMaintenanceInstall) exclusive(ctx context.Context, pid int) bool {
	if c.standalone() {
		return c.exclusiveStandalone(ctx, pid)
	}
	return exclusiveMaintenanceUse(ctx, pid, func(path string) bool {
		return strings.HasPrefix(path, c.packageDir+string(filepath.Separator))
	})
}

func (c codexMaintenanceInstall) lock() (func(), bool) {
	if c.standalone() {
		return lockStandaloneCodex(c.packageDir)
	}
	return lockMaintenanceDirectory(filepath.Dir(c.packageDir))
}

func (c codexMaintenanceInstall) latest(ctx context.Context) string {
	if c.standalone() {
		return c.standaloneLatest(ctx)
	}
	return codexLatestNPMRelease(ctx)
}

func (m *usageMaintenanceRun) runCodex(ctx context.Context) ops.UsageMaintenanceResult {
	if lease, current, status := m.executor.dedicatedMonitorTarget(ctx, m.args.Target.WorkerID, m.args.Monitor); lease != nil {
		if status != "" {
			return maintenanceResult(status, maintenanceLaunchConfig)
		}
		return m.runDedicatedCodex(ctx, lease, current)
	}
	// A restart that may have been typed is never repeated blindly.
	if m.sameSelection() && m.receipt.Phase == "restarting" {
		// A later attempt looks what became of a restart that is old
		// enough, without typing: see lateCodexResume.
		if m.receipt.Attempt == m.args.AttemptID || !m.receiptStale() {
			return ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: m.receipt.Running, AvailableVersion: m.receipt.Available}
		}
		if result, settled := m.lateCodexResume(ctx); settled {
			return result
		}
		// Codex never left and the receipt says "installed" again: the
		// ordinary flow below decides anew.
	}
	if m.sameSelection() && m.receipt.Phase == "resumed" && m.receipt.Attempt == m.args.AttemptID && m.receipt.NewBinding != "" {
		return ops.UsageMaintenanceResult{Status: "resumed", Binding: m.receipt.NewBinding, RunningVersion: m.receipt.Available, AvailableVersion: m.receipt.Available}
	}
	if m.sameSelection() && m.receipt.Phase == "resumed" && m.receipt.NewBinding != "" {
		// Confirmed earlier, the answer did not arrive, and the Hub asks
		// again for the old process: see storedCodexResume.
		if result, ok := m.storedCodexResume(ctx); ok {
			return result
		}
	}
	current, status := m.locate(ctx, true)
	if status != "" {
		return maintenanceResult(status, maintenanceLaunchConfig)
	}
	c, detail := readCodexMaintenance(ctx, current, m.receipt)
	if detail != "" {
		return maintenanceResult("unsupported", detail)
	}
	result := ops.UsageMaintenanceResult{Status: "unavailable"}
	running, ok := c.runningBinary(current, m.receipt)
	if !ok {
		return result
	}
	defer func() { _ = running.Close() }()
	if c.standalone() {
		result.RunningVersion, _ = c.standaloneRunningVersion(ctx, running)
	} else {
		result.RunningVersion = c.version(ctx, running)
	}
	if result.RunningVersion == "" {
		return result
	}
	if c.standalonePolicy.configured && compareHarnessVersions(result.RunningVersion, "0.178.0") < 0 {
		result.Status, result.Detail = "unsupported", maintenanceLaunchConfig
		return result
	}
	confirm := func(ctx context.Context) string {
		fresh, detail := readCodexMaintenance(ctx, current, m.receipt)
		if detail != "" || fresh != c {
			return "busy"
		}
		return c.confirmAccount(ctx, running, current.process.profile, m.args.Monitor)
	}
	if reason := confirm(ctx); reason != "" {
		result.Status = reason
		if reason == "unsupported" {
			result.Detail = maintenanceLaunchConfig
		}
		return result
	}
	installed := c.installedVersion(ctx)
	if installed == "" {
		result.Status, result.Detail = "unsupported", maintenanceInstallerLayout
		return result
	}
	latest := c.latest(ctx)
	inst := codexHarnessInstallation(c, "")
	updater := m.executor.harnessUpdaterFor()
	if latest != "" && compareHarnessVersions(latest, installed) > 0 {
		// The vendor's own updater installs beside the running processes.
		// An attached client, another process of the same installation or
		// a busy session never holds the installation back. It runs in the
		// background with its own bound; a later pass restarts.
		if inst.Skip != "" {
			result.Status, result.Detail = "unsupported", maintenanceManaged
			return result
		}
		if status := m.check(ctx); status != "" {
			result.Status = status
			return result
		}
		// The version probe before the updater takes time, and this request
		// has its answer by then. Everything that allowed the request is
		// asked again right before the updater starts: the Hub's lease on
		// the selected monitor and its connection, the pause, preview-only,
		// the sharing, the access map and the enrollment.
		check, request := m.check, context.WithoutCancel(ctx)
		allowed := func(ctx context.Context) bool { return ctx.Err() == nil && check(request) == "" }
		if updater.Request(inst, workerCodexInstallation(ctx, inst.Key), allowed) {
			result.Status, result.AvailableVersion = "busy", latest
			return result
		}
	}
	if !updater.idle(inst.Key) {
		// The updater is still installing: look again on a later pass.
		result.Status, result.AvailableVersion = "busy", latest
		return result
	}
	if installed != "" && compareHarnessVersions(installed, result.RunningVersion) > 0 {
		result.Status, result.AvailableVersion = "installed", installed
		return m.restartCodex(ctx, current, c, result)
	}
	if latest == "" {
		return result
	}
	result.AvailableVersion = latest
	if compareHarnessVersions(latest, result.RunningVersion) <= 0 {
		result.Status = "current"
	}
	return result
}

// installedVersion is the version of the selected installation on disk,
// read from its verified layout. A standalone release is the selected one;
// an npm package must also answer --version with the same version.
func (c codexMaintenanceInstall) installedVersion(ctx context.Context) string {
	bin, installed, ok := c.installedBinary(c.packageDir)
	if !ok {
		return ""
	}
	defer func() { _ = bin.Close() }()
	if !c.standalone() && c.version(ctx, bin) != installed {
		return ""
	}
	return installed
}

// workerCodexInstallation reports whether key is the Codex installation of
// the Worker's own user, whose check is the Worker-wide record.
func workerCodexInstallation(ctx context.Context, key string) bool {
	home, env := harnessUpdateHome()
	own := findCodexHarnessInstallation(ctx, home, env)
	return own.Skip == "" && !own.Missing && own.Key == key
}

func (m *usageMaintenanceRun) stageCodexPackage(ctx context.Context, c codexMaintenanceInstall, result ops.UsageMaintenanceResult,
	executable string, guard func(context.Context) bool) string {
	if !guard(ctx) {
		return "busy"
	}
	candidate, cleanup, ok := c.stage(ctx, result.AvailableVersion)
	if !ok {
		return "failed"
	}
	defer cleanup()
	if !guard(ctx) {
		return "busy"
	}
	if c.standalone() {
		return m.promoteStandaloneCodex(ctx, c, candidate, result, executable, guard)
	}
	before, err := os.Stat(c.packageDir)
	if err != nil {
		return "unavailable"
	}
	next := store.UsageMaintenanceReceipt{Revision: m.args.Revision, Attempt: m.args.AttemptID, Phase: "installing", OldBinding: m.args.Monitor.Binding,
		Running: result.RunningVersion, Available: result.AvailableVersion, Install: ops.UsageID("maintenance-install", c.packageDir),
		Executable: executable, StartedAt: time.Now().UnixNano(), Rearmed: m.rearmed()}
	if !m.save(ctx, next) {
		return "unavailable"
	}
	fresh, err := os.Stat(c.packageDir)
	if err != nil || !os.SameFile(before, fresh) || !guard(ctx) || m.check(ctx) != "" {
		next.Phase = "deferred"
		if m.save(ctx, next) {
			return "busy"
		}
		return "uncertain"
	}
	if unix.Renameat2(unix.AT_FDCWD, candidate, unix.AT_FDCWD, c.packageDir, unix.RENAME_EXCHANGE) != nil {
		next.Phase = "deferred"
		if m.save(ctx, next) {
			return "failed"
		}
		return "uncertain"
	}
	bin, installed, ok := c.installedBinary(c.packageDir)
	if !ok {
		return "uncertain"
	}
	defer func() { _ = bin.Close() }()
	if c.launcherOK() && installed == result.AvailableVersion && c.version(ctx, bin) == installed {
		next.Phase = "installed"
		if m.save(ctx, next) {
			return "installed"
		}
	}
	return "uncertain"
}

type codexMaintenancePaneHost interface {
	UsageMonitorDetached(context.Context, term.PaneRef, string) bool
}

func (m *usageMaintenanceRun) runDedicatedCodex(ctx context.Context, monitor *codexOwnedMonitor, current monitorSession) ops.UsageMaintenanceResult {
	linked, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(monitor.ctx, cancel)()
	ctx = linked
	if !monitor.mu.TryLock() {
		return ops.UsageMaintenanceResult{Status: "busy"}
	}
	defer monitor.mu.Unlock()
	if m.sameSelection() && (m.receipt.Phase == "restarting" || m.receipt.Phase == "resumed" && m.receipt.Attempt == m.args.AttemptID) {
		result := m.confirmDedicatedCodex(ctx, monitor)
		if result.Status == "resumed" || m.receipt.Attempt == m.args.AttemptID {
			return result
		}
		// The caller of an earlier attempt went away during its handoff,
		// and the reader is not the successor that receipt describes: the
		// handoff never began, or the reader was started again since.
		// Nothing was typed and no handoff is in progress (monitor.mu), so
		// the ordinary flow decides anew under all its checks.
	}
	if !monitor.child.live() {
		return ops.UsageMaintenanceResult{Status: "unavailable"}
	}
	c := monitor.pkg
	result := ops.UsageMaintenanceResult{Status: "unavailable", RunningVersion: monitor.child.version}
	unlock, ok := c.lock()
	if !ok {
		result.Status = "busy"
		return result
	}
	defer unlock()
	account, err := monitor.child.account(ctx, "", false)
	if err != nil {
		monitor.summary.Store(nil)
		result.Status = dedicatedCodexAccountStatus(err)
		if result.Status == "unsupported" {
			result.Detail = maintenanceLaunchConfig
		}
		return result
	}
	if account.ID != m.args.Monitor.AccountID || account.ID != monitor.account.ID || account.Provider != m.args.Monitor.Provider {
		result.Status = "changed"
		return result
	}
	monitor.publishAccount(account)
	binary, installed, ok := c.installedBinary(c.packageDir)
	if ok {
		defer func() { _ = binary.Close() }()
	}
	if m.sameSelection() && m.receipt.Phase == "installing" && (!ok || installed != m.receipt.Available) {
		return ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: m.receipt.Running, AvailableVersion: m.receipt.Available}
	}
	if !ok || compareHarnessVersions(installed, result.RunningVersion) < 0 {
		return result
	}
	guard := func(ctx context.Context) bool { return m.dedicatedCodexReady(ctx, monitor, current) }
	if c.standalone() {
		if !c.verifyStandaloneExecutable(ctx, binary, installed) || !m.standaloneTracking(ctx, c, installed, guard) {
			result.Status = m.standaloneHold(c)
			if result.Status == "unsupported" {
				result.Detail = maintenanceInstallerLayout
			}
			return result
		}
	} else if c.version(ctx, binary) != installed {
		return result
	}
	result.AvailableVersion = c.latest(ctx)
	if result.AvailableVersion == "" {
		return result
	}
	if compareHarnessVersions(result.AvailableVersion, result.RunningVersion) <= 0 {
		result.Status = "current"
		return result
	}
	if compareHarnessVersions(installed, result.AvailableVersion) > 0 {
		result.Status, result.Detail = "unsupported", maintenanceManaged
		return result
	}
	if installed != result.AvailableVersion {
		result.Status = m.stageCodexPackage(ctx, c, result, ops.UsageID("dedicated-codex-child", monitor.child.birth), guard)
		if result.Status != "installed" {
			return result
		}
	} else {
		result.Status = "installed"
	}
	newBinary, newInfo, release, ok := monitor.dedicatedExecutable(ctx, result.AvailableVersion)
	if !ok {
		return result
	}
	defer func() { _ = newBinary.Close() }()
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) < 5*time.Second {
		return result
	}
	paneUnlock, err := m.executor.locks.Lock(ctx, PaneKey(current.pane.ID), 0)
	if err != nil {
		return result
	}
	defer paneUnlock()
	if !guard(ctx) {
		return result
	}
	receipt := store.UsageMaintenanceReceipt{Revision: m.args.Revision, Attempt: m.args.AttemptID, Phase: "restarting", OldBinding: m.args.Monitor.Binding,
		Running: result.RunningVersion, Available: result.AvailableVersion, Install: ops.UsageID("maintenance-install", c.packageDir), Pane: maintenancePane(current),
		Executable: ops.UsageID("dedicated-codex-child", monitor.child.birth), StartedAt: time.Now().UnixNano(), Rearmed: m.rearmed()}
	if !m.save(ctx, receipt) {
		return result
	}
	if !guard(ctx) {
		receipt.Phase = "installed"
		if !m.save(ctx, receipt) {
			result.Status = "uncertain"
		}
		return result
	}
	// Close only the dedicated child's RPC input. It has never accepted a
	// thread, prompt, remote connection or user input, and no signal is sent.
	monitor.handoff.Store(true)
	defer monitor.handoff.Store(false)
	// Closing stdin commits this handoff. A lost Hub response must not
	// strand the foreground command. Finish only the already verified,
	// account-bound replacement under the separate local reader lease.
	result.Status = "uncertain"
	if !m.finishReaderHandoff(monitor, newBinary, newInfo, release) || ctx.Err() != nil {
		return result
	}
	return m.confirmDedicatedCodex(ctx, monitor)
}

// finishReaderHandoff ends the old reader and starts the new one. When that
// fails, for a missed answer or a slow exit, the lease stays: its next
// heartbeat checks the enrollment and starts the reader again (restore), and
// a later attempt confirms it. Only a reader of another account ends the
// lease here.
func (m *usageMaintenanceRun) finishReaderHandoff(monitor *codexOwnedMonitor, binary *os.File, info os.FileInfo, release string) bool {
	stop, done := context.WithTimeout(monitor.ctx, 3*time.Second)
	exited := monitor.child.stop(stop)
	done()
	if !exited {
		// Its input is closed: it answers nothing any more.
		monitor.summary.Store(nil)
		monitor.child.failed = true
		return false
	}
	monitor.child = nil
	resume, cancel := context.WithTimeout(monitor.ctx, 4*time.Second)
	defer cancel()
	status := "unavailable"
	if m.executor.validCodexLease(resume, monitor) {
		status = monitor.launchVerified(resume, binary, info, release, m.args.Monitor.AccountID)
	}
	switch {
	case status == "":
		return true
	case status == "changed":
		monitor.readerStopped()
	case monitor.child != nil:
		// It could not be verified and did not leave at once.
		monitor.child.failed = true
	}
	monitor.summary.Store(nil)
	return false
}

func (m *usageMaintenanceRun) dedicatedCodexReady(ctx context.Context, monitor *codexOwnedMonitor, original monitorSession) bool {
	lease, now, status := m.executor.dedicatedMonitorTarget(ctx, m.args.Target.WorkerID, m.args.Monitor)
	host, ok := m.host.(codexMaintenancePaneHost)
	return ok && lease == monitor && status == "" && m.executor.monitorUnattended(ctx, now) && now.pane.Same(original.pane) &&
		monitor.child.live() && monitor.pkg.exclusive(ctx, monitor.child.process.Pid) && m.check(ctx) == "" &&
		host.UsageMonitorDetached(ctx, now.pane, now.session.HostID) && monitor.standaloneLeaseInstallCurrent(now)
}

// confirmDedicatedCodex confirms the reader that a handoff of this selection
// started, from the receipt and the live reader alone: a later attempt does
// it as well as the one that made the handoff, because its caller may have
// gone away before the answer (finishReaderHandoff completes without it).
func (m *usageMaintenanceRun) confirmDedicatedCodex(ctx context.Context, monitor *codexOwnedMonitor) ops.UsageMaintenanceResult {
	r := m.receipt
	result := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: r.Running, AvailableVersion: r.Available}
	if !m.sameSelection() || r.Install != ops.UsageID("maintenance-install", monitor.pkg.packageDir) ||
		!monitor.child.live() || monitor.child.version != r.Available || ops.UsageID("dedicated-codex-child", monitor.child.birth) == r.Executable || monitor.child.started.UnixNano() < r.StartedAt ||
		m.check(ctx) != "" {
		return result
	}
	account, err := monitor.child.account(ctx, "", false)
	if err != nil || account.ID != m.args.Monitor.AccountID || account.ID != monitor.account.ID || account.Provider != m.args.Monitor.Provider {
		return result
	}
	lease, current, status := m.executor.dedicatedMonitorTarget(ctx, m.args.Target.WorkerID, m.args.Monitor)
	if lease != monitor || status != "" || maintenancePane(current) != r.Pane || m.check(ctx) != "" {
		return result
	}
	monitor.publishAccount(account)
	r.Phase, r.NewBinding, r.Attempt = "resumed", current.process.binding(current.session, current.pane, "codex"), m.args.AttemptID
	if !m.save(ctx, r) {
		return result
	}
	return ops.UsageMaintenanceResult{Status: "resumed", RunningVersion: r.Available, AvailableVersion: r.Available, Binding: r.NewBinding}
}
