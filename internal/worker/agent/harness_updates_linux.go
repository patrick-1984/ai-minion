//go:build linux && !android

package agent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// harnessUpdateVersionTimeout bounds one --version probe.
const harnessUpdateVersionTimeout = 15 * time.Second

// harnessUpdatesSupported: the scheduled vendor updates run on a Linux
// Worker of an ordinary user (not root, no changed identity).
func harnessUpdatesSupported() bool {
	return os.Geteuid() != 0 && os.Geteuid() == os.Getuid() && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64")
}

// harnessUpdateEntry is one row of the harness table: a harness whose
// vendor ships an updater that runs unattended and installs beside running
// processes. Adding a harness is adding a row with its finder.
type harnessUpdateEntry struct {
	name string
	find func(ctx context.Context, home string, env []byte) harnessInstallation
}

// harnessUpdateTable lists the harnesses the Worker keeps current.
// Antigravity (agy) is not listed: its documentation describes no
// non-interactive update command that is safe to run unattended.
var harnessUpdateTable = []harnessUpdateEntry{
	{name: "claude", find: findClaudeHarnessInstallation},
	{name: "codex", find: findCodexHarnessInstallation},
}

// harnessUpdateHome is the seam through which tests choose the home and the
// environment the identification reads.
var harnessUpdateHome = func() (string, []byte) {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return home, []byte(strings.Join(os.Environ(), "\x00"))
}

func findHarnessInstallations(ctx context.Context) []harnessInstallation {
	home, env := harnessUpdateHome()
	var out []harnessInstallation
	for _, h := range harnessUpdateTable {
		if ctx.Err() != nil {
			return out
		}
		inst := h.find(ctx, home, env)
		inst.Name = h.name
		out = append(out, inst)
	}
	return out
}

// harnessUpdateEnv is the minimal environment of an updater: the home, the
// profile variables the installation has, a fixed PATH with the launcher's
// own directory and a dumb terminal. No proxy, token or session variable of
// the Worker is passed on.
func harnessUpdateEnv(home, launcher string, extra ...string) []string {
	path := "/usr/local/bin:/usr/bin:/bin"
	if dir := filepath.Dir(launcher); dir != "/usr/local/bin" && dir != "/usr/bin" && dir != "/bin" {
		path = dir + ":" + path
	}
	env := []string{"HOME=" + home, "PATH=" + path, "TERM=dumb", "NO_COLOR=1", "LANG=C.UTF-8"}
	for _, e := range extra {
		if k, v, ok := strings.Cut(e, "="); ok && k != "" && v != "" {
			env = append(env, e)
		}
	}
	return env
}

func ownedEnvDir(env []byte, key string) (string, bool) {
	v := procEnvValue(env, key)
	if v == "" {
		return "", true
	}
	return v, ownedMaintenanceDir(v)
}

func codexArchTriple() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64-unknown-linux-musl"
	case "arm64":
		return "aarch64-unknown-linux-musl"
	}
	return ""
}

// findCodexHarnessInstallation identifies the Codex installation of the
// Worker's own user with the checks of the monitor maintenance: the
// standalone layout below the profile with its launcher in ~/.local/bin, or
// an npm installation below ~/.local or ~/.npm-global.
func findCodexHarnessInstallation(ctx context.Context, home string, env []byte) harnessInstallation {
	inst := harnessInstallation{Name: "codex"}
	launcher := filepath.Join(home, ".local", "bin", "codex")
	npmGlobal := filepath.Join(home, ".npm-global", "bin", "codex")
	_, errLocal := os.Lstat(launcher)
	_, errGlobal := os.Lstat(npmGlobal)
	if home == "" || errors.Is(errLocal, os.ErrNotExist) && errors.Is(errGlobal, os.ErrNotExist) {
		inst.Missing = true
		return inst
	}
	if !harnessUpdatesSupported() || !ownedMaintenanceDir(home) {
		inst.Skip = ops.HarnessUpdateDetailProtected
		return inst
	}
	if maintenancePolicyRestricted(env) {
		inst.Skip = ops.HarnessUpdateDetailManaged
		return inst
	}
	profile, ok := ownedEnvDir(env, "CODEX_HOME")
	if !ok {
		inst.Skip = ops.HarnessUpdateDetailLayout
		return inst
	}
	if profile == "" {
		profile = filepath.Join(home, ".codex")
	}
	c := codexMaintenanceInstall{home: home, packageDir: filepath.Join(profile, "packages", "standalone"),
		standaloneLauncher: launcher, triple: codexArchTriple()}
	if c.triple != "" && ownedMaintenanceDir(profile) {
		if _, _, ok := c.standaloneSelection(); ok {
			return codexHarnessInstallation(c, profile)
		}
	}
	for _, candidate := range codexMaintenanceCandidates(home) {
		if !ownedMaintenanceDir(candidate.packageDir) || !ownedMaintenanceDir(filepath.Join(candidate.prefix, "bin")) || !candidate.launcherOK() {
			continue
		}
		if !candidate.supportsNPMConfig(env) {
			inst.Skip = ops.HarnessUpdateDetailManaged
			return inst
		}
		return codexHarnessInstallation(candidate, "")
	}
	inst.Skip = ops.HarnessUpdateDetailLayout
	return inst
}

// codexHarnessInstallation is the vendor updater of one verified Codex
// installation, used by the schedule and by a monitor's maintenance.
func codexHarnessInstallation(c codexMaintenanceInstall, profile string) harnessInstallation {
	inst := harnessInstallation{Name: "codex", Key: c.installID()}
	if !c.standalone() {
		inst.Kind, inst.Launcher, inst.Dir = "npm", filepath.Join(c.prefix, "bin", "codex"), c.home
		// The npm prefix the eligibility check validated, also when it
		// came from the environment rather than ~/.npmrc.
		inst.Env = harnessUpdateEnv(c.home, inst.Launcher, "NO_UPDATE_NOTIFIER=1", "NPM_CONFIG_PREFIX="+c.prefix)
		inst.Verify = func(ctx context.Context, version string) bool {
			f, installed, ok := c.installedBinary(c.packageDir)
			if !ok {
				return false
			}
			defer func() { _ = f.Close() }()
			return installed == version && c.version(ctx, f) == version
		}
		return inst
	}
	home, launcher := c.home, c.standaloneLauncher
	if c.commonLauncher != "" {
		// A profile home that follows the common launcher: update the
		// common installation with its own home and profile.
		launcher = c.commonLauncher
		home = filepath.Dir(filepath.Dir(filepath.Dir(launcher)))
	}
	if profile == "" || c.commonLauncher != "" {
		profile = filepath.Dir(filepath.Dir(c.packageDir))
	}
	inst.Kind, inst.Launcher, inst.Dir = "standalone", launcher, home
	if c.standaloneMarker() == "" {
		// Without the vendor's auto-update marker the release is pinned.
		inst.Skip = ops.HarnessUpdateDetailPinned
		return inst
	}
	if !standaloneDaemonInactive(profile) {
		// codex update would restart the managed background server and
		// could interrupt its queued work.
		inst.Skip = ops.HarnessUpdateDetailServer
		return inst
	}
	var extra []string
	if profile != filepath.Join(home, ".codex") {
		extra = append(extra, "CODEX_HOME="+profile)
	}
	if dir := filepath.Dir(launcher); dir != filepath.Join(home, ".local", "bin") {
		extra = append(extra, "CODEX_INSTALL_DIR="+dir)
	}
	inst.Env = harnessUpdateEnv(home, launcher, extra...)
	inst.Verify = func(ctx context.Context, version string) bool {
		f, installed, ok := c.standaloneInstalledBinary(c.packageDir)
		if !ok {
			return false
		}
		defer func() { _ = f.Close() }()
		return installed == version && c.verifyStandaloneExecutable(ctx, f, version)
	}
	return inst
}

// findClaudeHarnessInstallation identifies the native Claude Code
// installation of the Worker's own user (~/.local/bin/claude linked into
// the versions directory) with the policy checks of the monitor maintenance.
// A package-manager installation is not updated by the Worker.
func findClaudeHarnessInstallation(ctx context.Context, home string, env []byte) harnessInstallation {
	inst := harnessInstallation{Name: "claude"}
	bin := filepath.Join(home, ".local", "bin", "claude")
	if _, err := os.Lstat(bin); home == "" || errors.Is(err, os.ErrNotExist) {
		inst.Missing = true
		return inst
	}
	if !harnessUpdatesSupported() || !ownedMaintenanceDir(home) {
		inst.Skip = ops.HarnessUpdateDetailProtected
		return inst
	}
	if maintenanceEnvironmentBlocked(env, true) {
		inst.Skip = ops.HarnessUpdateDetailManaged
		return inst
	}
	profile, ok := ownedEnvDir(env, "CLAUDE_CONFIG_DIR")
	if !ok {
		inst.Skip = ops.HarnessUpdateDetailLayout
		return inst
	}
	if profile == "" {
		profile = filepath.Join(home, ".claude")
	}
	dataHome, ok := claudeMaintenanceDataHome(env, home, profile)
	if !ok || hasMonitorEnv(env, "XDG_BIN_HOME", "XDG_CONFIG_HOME") {
		inst.Skip = ops.HarnessUpdateDetailLayout
		return inst
	}
	versionsHome := dataHome
	if versionsHome == "" {
		versionsHome = filepath.Join(home, ".local", "share")
	}
	m := claudeMaintenanceProcess{home: home, profile: profile, cwd: home, channel: "latest", dataHome: dataHome,
		bin: bin, versions: filepath.Join(versionsHome, "claude", "versions")}
	if f, _, _, ok := m.installedBinary(); ok {
		_ = f.Close()
	} else {
		inst.Skip = ops.HarnessUpdateDetailLayout
		return inst
	}
	if !m.readPolicy(env) {
		inst.Skip = ops.HarnessUpdateDetailManaged
		return inst
	}
	var extra []string
	if procEnvValue(env, "CLAUDE_CONFIG_DIR") != "" {
		extra = append(extra, "CLAUDE_CONFIG_DIR="+profile)
	}
	if dataHome != "" {
		extra = append(extra, "XDG_DATA_HOME="+dataHome)
	}
	inst.Kind, inst.Key, inst.Launcher, inst.Dir = "native", ops.UsageID("maintenance-install", m.versions), bin, home
	inst.Env = harnessUpdateEnv(home, bin, extra...)
	inst.Verify = func(ctx context.Context, version string) bool {
		f, _, installed, ok := m.installedBinary()
		if !ok {
			return false
		}
		defer func() { _ = f.Close() }()
		return installed == version && matchMaintenanceBinary(ctx, f, claudeReleaseHashes(ctx, version))
	}
	return inst
}

// harnessUpdateOutput counts the updater's output and keeps none of it.
type harnessUpdateOutput struct{ n int64 }

func (o *harnessUpdateOutput) Write(p []byte) (int, error) {
	o.n += int64(len(p))
	return len(p), nil
}

// harnessUpdaterDeadline is harnessUpdateTimeout; tests shorten it.
var harnessUpdaterDeadline = harnessUpdateTimeout

// runHarnessUpdater runs "<launcher> update" with the minimal environment,
// input closed and a deadline. Only the exit status and the output length
// are kept.
func runHarnessUpdater(ctx context.Context, inst harnessInstallation) harnessUpdaterRun {
	if !filepath.IsAbs(inst.Launcher) || filepath.Clean(inst.Launcher) != inst.Launcher {
		return harnessUpdaterRun{}
	}
	run, cancel := context.WithTimeout(ctx, harnessUpdaterDeadline)
	defer cancel()
	cmd := exec.CommandContext(run, inst.Launcher, "update")
	cmd.Env = inst.Env
	cmd.Dir = inst.Dir
	cmd.Stdin = nil // /dev/null: an updater that asks gets end of input
	var out harnessUpdateOutput
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = 2 * time.Second
	probeInGroup(cmd)
	err := cmd.Run()
	endProbeGroup(cmd)
	r := harnessUpdaterRun{OutputBytes: out.n, Started: cmd.Process != nil}
	switch {
	case ctx.Err() != nil:
		r.Canceled = true
		return r
	case errors.Is(run.Err(), context.DeadlineExceeded):
		r.TimedOut = true
		return r
	case !r.Started:
		return r
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		r.Exit = exit.ExitCode()
		if r.Exit <= 0 {
			r.Exit = 1
		}
	default:
		// The updater started but its end could not be read: no status.
		r.Exit = 255
	}
	return r
}

// harnessLauncherVersion reads "<launcher> --version" with the same
// environment and returns the first stable version it prints.
func harnessLauncherVersion(ctx context.Context, inst harnessInstallation) string {
	if !filepath.IsAbs(inst.Launcher) {
		return ""
	}
	probe, cancel := context.WithTimeout(ctx, harnessUpdateVersionTimeout)
	defer cancel()
	cmd := exec.CommandContext(probe, inst.Launcher, "--version")
	cmd.Env, cmd.Dir = inst.Env, inst.Dir
	var out usageOutput
	cmd.Stdout = &out
	cmd.WaitDelay = time.Second
	probeInGroup(cmd)
	err := cmd.Run()
	endProbeGroup(cmd)
	if err != nil {
		return ""
	}
	for _, field := range strings.Fields(string(bytes.TrimSpace(out))) {
		field = strings.TrimPrefix(field, "v")
		if _, ok := stableHarnessVersion(field); ok {
			return field
		}
	}
	return ""
}

// harnessUpdaterFor returns the Worker's updater, or a private one for an
// executor without the module (it records nothing and has no switch).
func (e *Executor) harnessUpdaterFor() *harnessUpdater {
	if u := e.harnessUpdates.Load(); u != nil {
		return u
	}
	u := newHarnessUpdater(nil, e.log, func() bool { return true })
	if e.harnessUpdates.CompareAndSwap(nil, u) {
		return u
	}
	return e.harnessUpdates.Load()
}

// idle reports whether no requested run of the installation is in progress.
func (u *harnessUpdater) idle(key string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return !u.running[key]
}
