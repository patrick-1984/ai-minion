//go:build linux && !android

package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/version"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"golang.org/x/sys/unix"
)

const claudeReleaseOrigin = "https://storage.googleapis.com/claude-code-dist-86c565f3-f756-42ad-8dfa-d59b1c096819/claude-code-releases/"

const claudeBinaryLimit = 512 << 20

var maintenanceReleaseClient = &http.Client{
	Timeout:       4 * time.Second,
	Transport:     &http.Transport{DisableCompression: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// A maintenance release is always a plain, stable version. The version
// string is used as a single manifest path component and installer argument.
func stableHarnessVersion(s string) (version.SemVer, bool) {
	v, err := version.ParseVersion(s)
	return v, err == nil && !v.IsPrerelease() && len(s) <= 26 && v.String() == "v"+s &&
		v.Major < 100000000 && v.Minor < 100000000 && v.Patch < 100000000
}

func compareHarnessVersions(left, right string) int {
	l, _ := stableHarnessVersion(left)
	r, _ := stableHarnessVersion(right)
	return l.Compare(r)
}

func readClaudeRelease(ctx context.Context, suffix string, limit int64) []byte {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, claudeReleaseOrigin+suffix, nil)
	if err != nil {
		return nil
	}
	out, err := maintenanceReleaseClient.Do(req)
	if err != nil {
		return nil
	}
	defer func() { _ = out.Body.Close() }()
	if out.StatusCode != http.StatusOK {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(out.Body, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return nil
	}
	return raw
}

func claudeReleaseChannel(ctx context.Context, channel string) string {
	if channel != "latest" && channel != "stable" {
		return ""
	}
	v := strings.TrimSpace(string(readClaudeRelease(ctx, channel, 64)))
	if _, ok := stableHarnessVersion(v); ok {
		return v
	}
	return ""
}

type claudeReleaseAsset struct{ platform, hash string }

func claudeReleaseAssets(ctx context.Context, release string) []claudeReleaseAsset {
	if _, ok := stableHarnessVersion(release); !ok {
		return nil
	}
	var platform string
	switch runtime.GOARCH {
	case "amd64":
		platform = "linux-x64"
	case "arm64":
		platform = "linux-arm64"
	default:
		return nil
	}
	var manifest struct {
		Version   string `json:"version"`
		Platforms map[string]struct {
			Checksum string `json:"checksum"`
		} `json:"platforms"`
	}
	raw := readClaudeRelease(ctx, release+"/manifest.json", 32<<10)
	if json.Unmarshal(raw, &manifest) != nil || manifest.Version != release {
		return nil
	}
	var assets []claudeReleaseAsset
	for _, key := range []string{platform, platform + "-musl"} {
		h := manifest.Platforms[key].Checksum
		b, err := hex.DecodeString(h)
		if err == nil && len(b) == sha256.Size && strings.ToLower(h) == h {
			assets = append(assets, claudeReleaseAsset{platform: key, hash: h})
		}
	}
	return assets
}

func claudeReleaseHashes(ctx context.Context, release string) []string {
	var hashes []string
	for _, asset := range claudeReleaseAssets(ctx, release) {
		hashes = append(hashes, asset.hash)
	}
	return hashes
}

type claudeMaintenanceProcess struct {
	home, profile, cwd, channel, policy string
	dataHome                            string
	startupSettings                     string
	explicitProfile                     bool
	bin, versions, running              string
	profileLauncher, workbenchLauncher  string
	binary                              os.FileInfo
	launch                              claudeMaintenanceArgs
}

// Do not run a direct installer in a stripped environment when the
// monitored process has an explicit update or network policy. A proxy,
// CA or managed registry can be required by the operator.
func maintenancePolicyRestricted(raw []byte) bool {
	return maintenanceEnvironmentBlocked(raw, false)
}

func maintenanceEnvironmentBlocked(raw []byte, claude bool) bool {
	for entry := range bytes.SplitSeq(raw, []byte{0}) {
		key, value, ok := bytes.Cut(entry, []byte{'='})
		if !ok || len(value) == 0 {
			continue
		}
		name := strings.ToUpper(string(key))
		switch name {
		case "DISABLE_UPDATES", "DISABLE_AUTOUPDATER", "DISABLE_NONESSENTIAL_TRAFFIC":
			if !claude || string(key) != name || !maintenanceExplicitFalse(string(value)) {
				return true
			}
		case "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "CLAUDE_CODE_SKIP_UPDATE_CHECK", "CLAUDE_CODE_DISABLE_AUTOUPDATES",
			"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS",
			"NPM_CONFIG_PROXY", "NPM_CONFIG_HTTPS_PROXY", "NPM_CONFIG_CAFILE", "NPM_CONFIG_CA", "NPM_CONFIG_REGISTRY",
			"NPM_CONFIG_USERCONFIG", "NPM_CONFIG_GLOBALCONFIG", "NPM_CONFIG_OFFLINE":
			return true
		}
	}
	return false
}

func maintenanceExplicitFalse(s string) bool { return s == "0" || strings.EqualFold(s, "false") }

// Read ownership, runtime policy and native layout from the same foreground
// process. A waiting shell is supported only when tmux itself can still
// distinguish its foreground Claude job from the shell in the key queue.
func readClaudeMaintenance(ctx context.Context, current monitorSession) (claudeMaintenanceProcess, string) {
	p := current.process
	if os.Geteuid() == 0 || os.Geteuid() != os.Getuid() {
		return claudeMaintenanceProcess{}, maintenanceProtected
	}
	if p.birth == "" || agentdetect.ProcessBirth(p.pid) != p.birth {
		return claudeMaintenanceProcess{}, maintenanceLaunchConfig
	}
	dir := openOwnedProc(p.pid)
	if dir == nil {
		return claudeMaintenanceProcess{}, maintenanceLaunchConfig
	}
	defer func() { _ = dir.Close() }()
	raw, ok := readProcFile(dir, "environ", processEnvLimit)
	src, sourceOK := procClaudeSrc(dir)
	launch, argsOK := parseClaudeMaintenanceArgs(procCommandArgs(dir))
	if !ok || !sourceOK || src.Cwd == "" || !argsOK {
		return claudeMaintenanceProcess{}, maintenanceLaunchConfig
	}
	if !usageProcHasWorkerUID(dir) || protectedOrdinaryHarnessProcess(ctx, current, dir, raw) {
		return claudeMaintenanceProcess{}, maintenanceProtected
	}
	if maintenanceEnvironmentBlocked(raw, true) {
		return claudeMaintenanceProcess{}, maintenanceManaged
	}
	m, ok := claudeMaintenanceProfile(p, raw, src, launch)
	if !ok {
		return claudeMaintenanceProcess{}, maintenanceLaunchConfig
	}
	if !m.maintenanceForeground(ctx, current) {
		return claudeMaintenanceProcess{}, maintenanceLaunchConfig
	}
	if !ownedMaintenanceDir(filepath.Dir(m.bin)) || !ownedMaintenanceDir(m.versions) {
		return claudeMaintenanceProcess{}, maintenanceInstallerLayout
	}
	if !m.readPolicy(raw) {
		return claudeMaintenanceProcess{}, maintenanceManaged
	}
	file, info, release, ok := m.runningBinary(dir)
	if !ok {
		return claudeMaintenanceProcess{}, maintenanceInstallerLayout
	}
	_ = file.Close()
	m.binary, m.running = info, release
	if !m.maintenanceForeground(ctx, current) {
		return claudeMaintenanceProcess{}, maintenanceLaunchConfig
	}
	return m, ""
}

func claudeMaintenanceProfile(p monitorProcess, raw []byte, src usageProcessSettings, launch claudeMaintenanceArgs) (claudeMaintenanceProcess, bool) {
	home := procEnvValue(raw, "HOME")
	if home != p.processHome || p.home != "" && home != p.home ||
		!ownedMaintenanceDir(home) || !ownedMaintenanceDir(p.profile) ||
		hasMonitorEnv(raw, "XDG_CONFIG_HOME", "XDG_BIN_HOME", "LD_PRELOAD", "LD_LIBRARY_PATH") ||
		launch.settings != src.Settings {
		return claudeMaintenanceProcess{}, false
	}
	dataHome, ok := claudeMaintenanceDataHome(raw, home, p.profile)
	if !ok {
		return claudeMaintenanceProcess{}, false
	}
	settings, ok := claudeStartupSettings(launch.settings)
	if !ok {
		return claudeMaintenanceProcess{}, false
	}
	m := claudeMaintenanceProcess{home: home, profile: p.profile, cwd: src.Cwd, channel: "latest",
		dataHome: dataHome, explicitProfile: p.home == "", launch: launch, startupSettings: settings}
	m.bin = filepath.Join(home, ".local", "bin", "claude")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	m.versions = filepath.Join(dataHome, "claude", "versions")
	m.useSharedInstall()
	return m, true
}

func (m *claudeMaintenanceProcess) useSharedInstall() {
	common, err := os.UserHomeDir()
	if err != nil || filepath.Dir(m.home) != filepath.Join(common, ".local", "share", "homes") || !ownedMaintenanceDir(common) {
		return
	}
	bin := filepath.Join(common, ".local", "bin", "claude")
	versions := filepath.Join(common, ".local", "share", "claude", "versions")
	if target, ok := ownedMaintenanceLink(m.bin); !ok || target != bin || !ownedMaintenanceDir(versions) {
		return
	}
	m.profileLauncher, m.bin, m.versions = m.bin, bin, versions
	m.workbenchLauncher = filepath.Join(common, ".local", "share", "ai-workbench", "bin", "claude")
}

// Keep only a single explicit data directory contained by the attested home
// or profile. An empty XDG override can have different installer semantics
// from an absent variable.
func claudeMaintenanceDataHome(raw []byte, home, profile string) (string, bool) {
	var dataHome string
	for entry := range bytes.SplitSeq(raw, []byte{0}) {
		value, found := bytes.CutPrefix(entry, []byte("XDG_DATA_HOME="))
		if !found {
			continue
		}
		path := string(value)
		if dataHome != "" || strings.IndexFunc(path, unicode.IsControl) >= 0 ||
			!ownedMaintenanceDir(path) || !pathBelow(path, home) && !pathBelow(path, profile) {
			return "", false
		}
		dataHome = path
	}
	return dataHome, true
}

// claudeWrappedPane accepts a Claude Code started by its pane's own start
// command (a system shell -c script) that resumes exactly this
// conversation once, in the terminal's foreground group, below the pane
// process through system shells only: tmux can start it again.
func claudeWrappedPane(ctx context.Context, current monitorSession) (paneRespawn, bool) {
	dir := openOwnedProc(current.process.pid)
	if dir == nil {
		return paneRespawn{}, false
	}
	args := procCommandArgs(dir)
	_ = dir.Close()
	launch, ok := parseClaudeMaintenanceArgs(args)
	if !ok || launch.resume == "" {
		return paneRespawn{}, false
	}
	pane, reason := wrappedPane(ctx, current, "claude", launch.resume, claudeResumeOf)
	if reason == "" {
		return pane, true
	}
	// The start command may name another conversation than the process's
	// own arguments: Claude Code restarted in place into the conversation
	// its clear command had started. The pane has the same shape when Claude
	// Code's registry tells which conversation this very process holds; a
	// respawn then names that one (paneRespawn.resuming). Without the
	// registry entry the launch stays unsupported.
	if _, known := claudeRegistered(current.process); !known || current.starts == nil {
		return paneRespawn{}, false
	}
	start, _, ok := current.starts.UsageMonitorStart(ctx, current.pane)
	if !ok {
		return paneRespawn{}, false
	}
	script := start
	if words, split := shellWords(start); split && len(words) == 1 {
		script = words[0]
	} else if split && len(words) == 3 && words[1] == "-c" {
		script = words[2]
	}
	named, ok := startResumeID(script, "claude", claudeResumeOf)
	if !ok || named == launch.resume {
		return paneRespawn{}, false
	}
	// Every check of the shape again, now for the conversation the start
	// command names, including that this command started the pane process.
	pane, reason = wrappedPane(ctx, current, "claude", named, claudeResumeOf)
	return pane, reason == ""
}

func claudeForegroundCommand(lineage []agentdetect.Proc, current monitorSession) bool {
	if len(lineage) == 0 || len(lineage) > 4 {
		return false
	}
	if len(lineage) == 1 {
		return true
	}
	if lineage[0].PGRP != current.process.pid || agentdetect.ProcessHarness([]string{current.pane.Command}) != "claude" {
		return false
	}
	for _, shell := range lineage[1:] {
		if shell.Foreground() || !maintenanceSystemShell(shell.PID) {
			return false
		}
	}
	return true
}

func (m claudeMaintenanceProcess) maintenanceForeground(ctx context.Context, current monitorSession) bool {
	if m.maintenanceForegroundJob(ctx, current) {
		return true
	}
	_, wrapped := claudeWrappedPane(ctx, current)
	return wrapped
}

func (m claudeMaintenanceProcess) maintenanceForegroundJob(ctx context.Context, current monitorSession) bool {
	lineage := maintenanceForegroundLineage(ctx, current)
	if claudeForegroundCommand(lineage, current) {
		return true
	}
	if m.profileLauncher == "" || len(lineage) < 2 || len(lineage) > 4 {
		return false
	}
	wrapper := lineage[1]
	// The public workbench launcher waits for the native child in its
	// own foreground group so it can restore terminal settings on exit.
	if !wrapper.Foreground() || wrapper.PID != wrapper.PGRP || !maintenanceSystemShell(wrapper.PID) ||
		len(wrapper.Args) < 2 || wrapper.Args[1] != m.workbenchLauncher || !ownedMaintenanceDir(filepath.Dir(m.workbenchLauncher)) {
		return false
	}
	info, err := os.Lstat(m.workbenchLauncher)
	if err != nil || !ownedNativeBinary(info) {
		return false
	}
	for _, shell := range lineage[2:] {
		if shell.Foreground() || !maintenanceSystemShell(shell.PID) {
			return false
		}
	}
	return true
}

func maintenanceSystemShell(pid int) bool {
	parent := openOwnedProc(pid)
	if parent == nil {
		return false
	}
	defer func() { _ = parent.Close() }()
	var resolved [4096]byte
	n, err := unix.Readlinkat(int(parent.Fd()), "exe", resolved[:])
	if err != nil || n >= len(resolved) || !usageProcHasWorkerUID(parent) {
		return false
	}
	switch string(resolved[:n]) {
	case "/bin/sh", "/bin/bash", "/usr/bin/bash", "/bin/dash", "/usr/bin/dash", "/bin/zsh", "/usr/bin/zsh":
		return true
	default:
		return false
	}
}

// Match the selected live process to the exact active pane, including all
// intervening processes on that pane's controlling terminal.
func maintenanceForegroundLineage(ctx context.Context, current monitorSession) []agentdetect.Proc {
	p, pane := current.process, current.pane
	active, ok := current.session.ActivePane()
	if ctx.Err() != nil || !ok || !active.Ref.Same(pane) || pane.ID == "" || pane.PID <= 1 ||
		current.session.HostID == "" || current.session.Instance == "" ||
		p.birth == "" || agentdetect.ProcessBirth(p.pid) != p.birth {
		return nil
	}
	lineage, err := (agentdetect.ProcSource{Root: procRoot}).Ancestors(ctx, p.pid, pane.PID)
	if err != nil || len(lineage) == 0 || lineage[len(lineage)-1].PID != pane.PID {
		return nil
	}
	selected := lineage[0]
	if !selected.Foreground() || selected.TTY == "" {
		return nil
	}
	for _, proc := range lineage {
		if !proc.Running() || proc.TTY != selected.TTY || proc.TPGID != selected.TPGID {
			return nil
		}
		dir := openOwnedProc(proc.PID)
		if dir == nil {
			return nil
		}
		owned := usageProcHasWorkerUID(dir)
		_ = dir.Close()
		if !owned {
			return nil
		}
	}
	if ctx.Err() != nil || agentdetect.ProcessBirth(p.pid) != p.birth {
		return nil
	}
	return lineage
}

type claudeMaintenanceArgs struct {
	model, effort, resume, settings string
	// permissionMode is the mode the process was started in. Claude Code's
	// own /restart adds it (with --model and --effort) when it starts itself
	// again. It says nothing about the mode now: the person changes that in
	// the session, and every restart reads it from the screen.
	permissionMode string
	continueRecent bool
}

// claudeLaunchPermissionModes are the start modes a maintained launch may
// name. The CLI also knows bypassPermissions, dontAsk and plan: a launch
// that names one of those stays unsupported, as the screen check
// (claudePermissionMode) refuses a session in one of them. A start command
// that named one would put a respawned session back into it, whatever the
// person had chosen since.
var claudeLaunchPermissionModes = []string{"default", "manual", "acceptEdits", "auto"}

// claudeLaunchArgsLimit is the program and each of the five value options
// once: --model, --effort, --resume, --settings, --permission-mode.
const claudeLaunchArgsLimit = 11

// claudeLaunchEfforts are the effort levels a maintained launch may name.
var claudeLaunchEfforts = []string{"auto", "low", "medium", "high", "xhigh", "max", "ultracode"}

var claudeMaintenanceModel = regexp.MustCompile(`^(?:default|opus|sonnet|haiku|fable|opusplan|claude-(?:opus|sonnet|haiku|fable)-[0-9]+(?:[.-][0-9]+){0,3})(?:\[1m\])?$`)

func parseClaudeMaintenanceArgs(args []string) (claudeMaintenanceArgs, bool) {
	var launch claudeMaintenanceArgs
	if len(args) > claudeLaunchArgsLimit || agentdetect.ProcessHarness(args) != "claude" {
		return launch, false
	}
	for i := 1; i < len(args); i++ {
		flag, value, inline := strings.Cut(args[i], "=")
		if flag == "--continue" || flag == "-c" {
			// This selects the initial conversation. Any maintenance restart
			// still has to resume the observed conversation by its exact ID.
			if inline || launch.continueRecent || launch.resume != "" {
				return launch, false
			}
			launch.continueRecent = true
			continue
		}
		if !inline && i+1 < len(args) {
			i++
			value = args[i]
		}
		switch flag {
		case "--model":
			if launch.model != "" || len(value) > 64 || !claudeMaintenanceModel.MatchString(value) {
				return launch, false
			}
			launch.model = value
		case "--effort":
			if launch.effort != "" || !slices.Contains(claudeLaunchEfforts, value) {
				return launch, false
			}
			launch.effort = value
		case "--resume", "-r":
			if launch.resume != "" || launch.continueRecent || !nativeConversationID(value) {
				return launch, false
			}
			launch.resume = value
		case "--settings":
			if launch.settings != "" || value == "" {
				return launch, false
			}
			launch.settings = value
		case "--permission-mode":
			if launch.permissionMode != "" || !slices.Contains(claudeLaunchPermissionModes, value) {
				return launch, false
			}
			launch.permissionMode = value
		default:
			return launch, false
		}
	}
	return launch, true
}

func claudeStartupSettings(value string) (string, bool) {
	if value == "" {
		return "", true
	}
	if strings.HasPrefix(strings.TrimSpace(value), "{") {
		return value, claudeStartupSettingsAllowed([]byte(value), false)
	}
	// Packaged hook settings may be read from a trusted system directory.
	// Keep user-controlled settings files and all symlink hops out of this path.
	if filepath.Clean(value) != value || !pathBelow(value, "/opt") || filepath.Base(value) != "claude-settings.json" {
		return "", false
	}
	for dir := filepath.Dir(value); dir != "/"; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || !rootOwnedReadOnly(info) {
			return "", false
		}
	}
	fd, err := unix.Open(value, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return "", false
	}
	f := os.NewFile(uintptr(fd), value)
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	const limit = 1 << 20
	if err != nil || !info.Mode().IsRegular() || !rootOwnedReadOnly(info) || info.Size() > limit {
		return "", false
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	return string(raw), err == nil && len(raw) <= limit && claudeStartupSettingsAllowed(raw, true)
}

func rootOwnedReadOnly(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0 && info.Mode().Perm()&0o022 == 0
}

func claudeStartupSettingsAllowed(raw []byte, packaged bool) bool {
	if !json.Valid(raw) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if first, _ := dec.Token(); first != json.Delim('{') {
		return false
	}
	var ultracode, hooks, skipPrompt bool
	for dec.More() {
		name, _ := dec.Token()
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return false
		}
		switch name {
		case "ultracode":
			if ultracode || !bytes.Equal(value, []byte("true")) {
				return false
			}
			ultracode = true
		case "hooks":
			if hooks || !packaged || len(value) == 0 || value[0] != '{' {
				return false
			}
			hooks = true
		case "skipDangerousModePermissionPrompt":
			// Only the confirmation before a bypass mode the session would
			// have to choose itself; a restart in that mode is refused by
			// the permission-mode check anyway.
			if skipPrompt || !packaged || !bytes.Equal(value, []byte("true")) && !bytes.Equal(value, []byte("false")) {
				return false
			}
			skipPrompt = true
		default:
			return false
		}
	}
	return ultracode || hooks
}

func nativeConversationID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, c := range id {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdef", c) {
				return false
			}
		}
	}
	return true
}

// Read the group of the already verified process. Keep this separate
// from the policy so private tmux fixtures can model a real service.
var maintenanceProcessGroup = func(dir *os.File) (string, bool) {
	raw, ok := readProcFile(dir, "cgroup", 16<<10)
	return strings.TrimSuffix(string(raw), "\n"), ok
}

// The distributed minion-worker@.service runs as its Unix user. A tmux
// server started by that Worker and its panes inherit the same unit.
// Only accept this exact unit on a unified hierarchy, never a sibling,
// a nested service or a different instance with a similar name.
func sameWorkerService(target, worker string) bool {
	const prefix = "0::/system.slice/"
	if target != worker || !strings.HasPrefix(target, prefix) {
		return false
	}
	unit := strings.TrimPrefix(target, prefix)
	unit = strings.TrimPrefix(unit, `system-minion\x2dworker.slice/`)
	instance, ok := strings.CutPrefix(unit, "minion-worker@")
	if !ok {
		return false
	}
	instance, ok = strings.CutSuffix(instance, ".service")
	if !ok || instance == "" || instance == "." || instance == ".." {
		return false
	}
	for _, r := range instance {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func protectedHarnessProcess(dir *os.File, env []byte) bool {
	return harnessProcessProtected(dir, env, nil)
}

func protectedOrdinaryHarnessProcess(ctx context.Context, current monitorSession, dir *os.File, env []byte) bool {
	return harnessProcessProtected(dir, env, func() bool {
		if os.Geteuid() == 0 || os.Geteuid() != os.Getuid() || !usageProcHasWorkerUID(dir) {
			return false
		}
		lineage := maintenanceForegroundLineage(ctx, current)
		if len(lineage) == 0 {
			return false
		}
		for i, ancestor := range lineage[1:] {
			harness := agentdetect.ProcessHarness(ancestor.Args)
			if harness == "" {
				continue
			}
			// The detector already verifies the foreground npm launcher and
			// its native Codex child as one harness during pane selection.
			if i != 0 || harness != "codex" || !ancestor.Foreground() || agentdetect.ProcessHarness(lineage[0].Args) != "codex" {
				return false
			}
		}
		return true
	})
}

func harnessProcessProtected(dir *os.File, env []byte, ordinaryPane func() bool) bool {
	workspace := false
	for entry := range bytes.SplitSeq(env, []byte{0}) {
		k, _, _ := bytes.Cut(entry, []byte{'='})
		workspace = workspace || bytes.HasPrefix(k, []byte("CODER_")) || bytes.Equal(k, []byte("AI_WORKBENCH_SESSION"))
		if bytes.HasPrefix(k, []byte("CODE_SERVER_")) ||
			bytes.HasPrefix(k, []byte("CLAUDE_CODE_ENTRYPOINT")) && !bytes.Equal(entry, []byte("CLAUDE_CODE_ENTRYPOINT=cli")) ||
			bytes.Equal(k, []byte("WSL_DISTRO_NAME")) || bytes.Equal(k, []byte("CODEX_THREAD_ID")) {
			return true
		}
	}
	cgroup, ok := maintenanceProcessGroup(dir)
	if !ok || cgroup == "" {
		return true
	}
	name := strings.ToLower(cgroup)
	switch name {
	case "0::/coder", "0::/workbench":
		workspace = true
	default:
		if strings.Contains(name, "coder") || strings.Contains(name, "workbench") {
			return true
		}
	}
	for _, protect := range []string{"inference", "litellm", "ollama", "vllm", "llama-server", "claude-app", "code-server"} {
		if strings.Contains(name, protect) {
			return true
		}
	}
	if strings.Contains(name, "/system.slice/") {
		if os.Geteuid() == 0 || os.Geteuid() != os.Getuid() || !usageProcHasWorkerUID(dir) {
			return true
		}
		self := openOwnedProc(os.Getpid())
		if self == nil {
			return true
		}
		own, found := maintenanceProcessGroup(self)
		_ = self.Close()
		if !found || !sameWorkerService(cgroup, own) {
			return true
		}
	}
	osRelease, err := os.ReadFile(filepath.Join(procRoot, "sys/kernel/osrelease"))
	if err != nil || strings.Contains(strings.ToLower(string(osRelease)), "microsoft") {
		return true
	}
	return workspace && (ordinaryPane == nil || !ordinaryPane())
}

func ownedMaintenanceDir(p string) bool {
	if !filepath.IsAbs(p) || p == "/" || filepath.Clean(p) != p {
		return false
	}
	var fs unix.Statfs_t
	if unix.Statfs(p, &fs) != nil {
		return false
	}
	// Known local filesystems. In particular, a network mount or a
	// user-space package mount is outside one Worker's update scope.
	switch uint32(fs.Type) {
	case unix.EXT4_SUPER_MAGIC, unix.XFS_SUPER_MAGIC, unix.BTRFS_SUPER_MAGIC, unix.TMPFS_MAGIC, unix.OVERLAYFS_SUPER_MAGIC:
	default:
		return false
	}
	for path := p; path != "/"; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return false
		}
		owner, ok := info.Sys().(*syscall.Stat_t)
		if !ok || path == p && int(owner.Uid) != os.Geteuid() || owner.Uid != 0 && int(owner.Uid) != os.Geteuid() {
			return false
		}
		if info.Mode().Perm()&0o022 != 0 && (owner.Uid != 0 || info.Mode()&os.ModeSticky == 0) {
			return false
		}
	}
	return true
}

func ownedNativeBinary(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid() && st.Nlink <= 1 && info.Mode().IsRegular() &&
		info.Mode().Perm()&0o122 == 0o100 && info.Mode()&(os.ModeSetuid|os.ModeSetgid) == 0 &&
		info.Size() > 0 && info.Size() <= claudeBinaryLimit
}

func ownedMaintenanceLink(path string) (string, bool) {
	if !ownedMaintenanceDir(filepath.Dir(path)) {
		return "", false
	}
	launcher, err := os.Lstat(path)
	if err != nil || launcher.Mode()&os.ModeSymlink == 0 {
		return "", false
	}
	st, ok := launcher.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() {
		return "", false
	}
	target, err := os.Readlink(path)
	if err != nil || filepath.Clean(target) != target {
		return "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return target, true
}

func (m claudeMaintenanceProcess) installedBinary() (*os.File, os.FileInfo, string, bool) {
	if m.profileLauncher != "" {
		if target, ok := ownedMaintenanceLink(m.profileLauncher); !ok || target != m.bin {
			return nil, nil, "", false
		}
	}
	target, ok := ownedMaintenanceLink(m.bin)
	if !ok || filepath.Dir(target) != m.versions || !ownedMaintenanceDir(m.versions) {
		return nil, nil, "", false
	}
	fd, err := unix.Open(target, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, nil, "", false
	}
	return nativeVersionFile(os.NewFile(uintptr(fd), target), filepath.Base(target))
}

func (m claudeMaintenanceProcess) runningBinary(dir *os.File) (*os.File, os.FileInfo, string, bool) {
	var resolved [4096]byte
	n, err := unix.Readlinkat(int(dir.Fd()), "exe", resolved[:])
	if err != nil || n >= len(resolved) {
		return nil, nil, "", false
	}
	path := strings.TrimSuffix(string(resolved[:n]), " (deleted)")
	if filepath.Dir(path) != m.versions {
		return nil, nil, "", false
	}
	fd, err := unix.Openat(int(dir.Fd()), "exe", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, "", false
	}
	return nativeVersionFile(os.NewFile(uintptr(fd), path), filepath.Base(path))
}

func nativeVersionFile(f *os.File, release string) (*os.File, os.FileInfo, string, bool) {
	info, err := f.Stat()
	_, stable := stableHarnessVersion(release)
	if !stable || err != nil || !ownedNativeBinary(info) {
		_ = f.Close()
		return nil, nil, "", false
	}
	return f, info, release, true
}

func matchMaintenanceBinary(ctx context.Context, f *os.File, hashes []string) bool {
	if len(hashes) == 0 {
		return false
	}
	hash := maintenanceBinaryHash(ctx, f)
	return hash != "" && slices.Contains(hashes, hash)
}

func maintenanceBinaryHash(ctx context.Context, r io.Reader) string {
	if ctx.Err() != nil {
		return ""
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(r, claudeBinaryLimit+1))
	if err != nil || ctx.Err() != nil || n <= 0 || n > claudeBinaryLimit {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (m claudeMaintenanceProcess) lock() (func(), bool) {
	// Lock the installation's parent inode rather than replacing files in
	// the vendor's versions directory or trying to share its internal lock.
	return lockMaintenanceDirectory(filepath.Dir(m.versions))
}

func (m claudeMaintenanceProcess) installID() string {
	if m.dataHome == "" && m.profileLauncher == "" {
		return ops.UsageID("maintenance-install", m.bin)
	}
	return ops.UsageID("maintenance-install", m.bin, m.versions)
}

func lockMaintenanceDirectory(path string) (func(), bool) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	if unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		_ = unix.Close(fd)
		return nil, false
	}
	return func() { _ = unix.Close(fd) }, true
}

// claudeRestartVariable names what Claude Code's own /restart sets for the
// process that takes its place (measured with 2.1.358). It is not the
// operator's configuration and differs after every restart.
func claudeRestartVariable(name string) bool {
	switch name {
	case "CLAUDE_CODE_OWN_RESTART", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_PERSONS_COREDUMP_FILTER":
		return true
	}
	return strings.HasPrefix(name, "CLAUDE_CODE_RELAUNCH_") || strings.HasPrefix(name, "CLAUDE_RELAUNCH_")
}

// readPolicy collects the configuration a restart must not change. PATH is
// not part of it: a launcher puts its own directory first for the process it
// starts, and the program that runs is verified by its content.
func (m *claudeMaintenanceProcess) readPolicy(raw []byte) bool {
	// Managed policy may come from several sources. Treat a managed host as
	// outside the direct native install adapter.
	for _, path := range []string{"/etc/claude-code/managed-settings.json", "/etc/claude-code/managed-settings.d", "/etc/claude-code/policies.json"} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	paths := []string{filepath.Join(m.profile, "settings.json"), filepath.Join(m.profile, "settings.local.json")}
	for _, project := range claudeProjectDirs(m.cwd) {
		paths = append(paths, filepath.Join(project, ".claude", "settings.json"), filepath.Join(project, ".claude", "settings.local.json"))
	}
	policy := []string{m.home, m.profile, m.cwd, procEnvValue(raw, "CLAUDE_CONFIG_DIR")}
	if m.dataHome != "" {
		policy = append(policy, "XDG_DATA_HOME="+m.dataHome)
	}
	for entry := range bytes.SplitSeq(raw, []byte{0}) {
		k, _, _ := bytes.Cut(entry, []byte{'='})
		if claudeRestartVariable(string(k)) {
			continue
		}
		if bytes.HasPrefix(k, []byte("CLAUDE_")) || bytes.HasPrefix(k, []byte("ANTHROPIC_")) || bytes.HasPrefix(k, []byte("DISABLE_")) ||
			bytes.Equal(k, []byte("SHELL")) {
			policy = append(policy, string(entry))
		}
	}
	slices.Sort(policy[4:])
	for _, path := range paths {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			continue
		}
		data, ok := readProfileFile(path)
		if !ok || !m.checkSettings(data, path == paths[0]) {
			return false
		}
		policy = append(policy, path, string(data))
	}
	global := filepath.Join(m.home, ".claude.json")
	if procEnvValue(raw, "CLAUDE_CONFIG_DIR") != "" {
		global = filepath.Join(m.profile, ".claude.json")
	}
	if _, err := os.Lstat(global); !errors.Is(err, os.ErrNotExist) {
		data, ok := readProfileFile(global)
		if !ok || !m.checkSettings(data, false) {
			return false
		}
	}
	// The model, the effort and the start permission mode are not part of
	// the policy: Claude Code's own /restart adds them to its command line
	// (with the values of the session, which the person may have changed),
	// so they differ before and after a restart that changed nothing else.
	// Everything a settings file or the environment decides stays above.
	if m.launch.settings != "" {
		policy = append(policy, m.launch.settings, m.startupSettings)
	}
	m.policy = ops.UsageID("maintenance-claude-policy", policy...)
	return true
}

func (m *claudeMaintenanceProcess) checkSettings(data []byte, channelAllowed bool) bool {
	var settings struct {
		Channel               string            `json:"autoUpdatesChannel"`
		MinimumVersion        string            `json:"minimumVersion"`
		AutoUpdates           *bool             `json:"autoUpdates"`
		ProtectedForNative    bool              `json:"autoUpdatesProtectedForNative"`
		DisableAutoUpdater    bool              `json:"disableAutoUpdater"`
		DisableAutoUpdates    bool              `json:"disableAutoUpdates"`
		AllowManagedOverrides *bool             `json:"allowManagedPermissionRulesOnly"`
		Env                   map[string]string `json:"env"`
	}
	// Claude Code keeps a native installation current although an older
	// "autoUpdates": false is left in the file, and marks that with
	// autoUpdatesProtectedForNative; only an unmarked false is a choice.
	if json.Unmarshal(data, &settings) != nil || settings.AutoUpdates != nil && !*settings.AutoUpdates && !settings.ProtectedForNative ||
		settings.DisableAutoUpdater || settings.DisableAutoUpdates || settings.MinimumVersion != "" || settings.AllowManagedOverrides != nil {
		return false
	}
	for k, value := range settings.Env {
		name := strings.ToUpper(k)
		switch k {
		case "DISABLE_UPDATES", "DISABLE_AUTOUPDATER", "DISABLE_NONESSENTIAL_TRAFFIC":
			if maintenanceExplicitFalse(value) {
				continue
			}
		}
		if strings.Contains(name, "UPDATE") || strings.HasSuffix(name, "_PROXY") || name == "DISABLE_NONESSENTIAL_TRAFFIC" ||
			name == "HOME" || name == "PATH" || strings.HasPrefix(name, "XDG_") || strings.HasPrefix(name, "LD_") ||
			strings.HasPrefix(name, "NODE_") || strings.HasPrefix(name, "SSL_") {
			return false
		}
	}
	if settings.Channel != "" {
		if !channelAllowed || settings.Channel != "stable" && settings.Channel != "latest" {
			return false
		}
		m.channel = settings.Channel
	}
	return true
}

func (m claudeMaintenanceProcess) command(ctx context.Context, f *os.File, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "/proc/self/fd/3", args...)
	cmd.Args[0] = f.Name()
	cmd.ExtraFiles = []*os.File{f}
	cmd.Dir = dir
	// No Worker's ambient provider credentials, dynamic-loader override or
	// shell init can change the identity or installer being checked.
	cmd.Env = []string{"HOME=" + m.home, "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "TERM=dumb"}
	if m.dataHome != "" {
		cmd.Env = append(cmd.Env, "XDG_DATA_HOME="+m.dataHome)
	}
	if m.explicitProfile {
		cmd.Env = append(cmd.Env, "CLAUDE_CONFIG_DIR="+m.profile)
	}
	cmd.WaitDelay = 200 * time.Millisecond
	probeInGroup(cmd)
	return cmd
}

func (m claudeMaintenanceProcess) confirmAccount(ctx context.Context, f *os.File, target ops.UsageMonitorTarget) string {
	probe, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	cmd := m.command(probe, f, m.home, "auth", "status")
	var output usageOutput
	cmd.Stdout = &output
	err := cmd.Run()
	endProbeGroup(cmd)
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return "unavailable"
	}
	var n nativeAccount
	if !decodeClaudeStatus(output, &n) || n.LoggedIn == nil {
		return "unavailable"
	}
	if n.AuthMethod == "none" && !*n.LoggedIn {
		return "signed_out"
	}
	if n.AuthMethod != "claude.ai" || !*n.LoggedIn || n.APIProvider != "" && n.APIProvider != "firstParty" {
		return "unsupported"
	}
	a, ok := subscriptionAccount("Anthropic", n, time.Now().UnixMilli())
	if !ok || a.ID != target.AccountID || a.Provider != target.Provider {
		return "changed"
	}
	return ""
}

func (m claudeMaintenanceProcess) install(ctx context.Context, f *os.File, target string) bool {
	if _, ok := stableHarnessVersion(target); !ok || compareHarnessVersions(target, m.running) <= 0 {
		return false
	}
	installCtx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	cmd := m.command(installCtx, f, m.home, "install", target)
	err := cmd.Run()
	endProbeGroup(cmd)
	return err == nil
}

// Store only the matching release asset beside the current image. Claude's
// installer can prune a shared installation, including another pane's image.
func (m claudeMaintenanceProcess) stageSharedVersion(ctx context.Context, running *os.File, desired string) string {
	currentHash := maintenanceBinaryHash(ctx, io.NewSectionReader(running, 0, claudeBinaryLimit+1))
	var platform string
	for _, asset := range claudeReleaseAssets(ctx, m.running) {
		if asset.hash == currentHash {
			if platform != "" {
				return ""
			}
			platform = asset.platform
		}
	}
	for _, asset := range claudeReleaseAssets(ctx, desired) {
		if asset.platform == platform && m.storeSharedVersion(ctx, desired, asset) {
			return asset.hash
		}
	}
	return ""
}

func (m claudeMaintenanceProcess) storeSharedVersion(ctx context.Context, desired string, asset claudeReleaseAsset) bool {
	if !ownedMaintenanceDir(m.versions) {
		return false
	}
	target := filepath.Join(m.versions, desired)
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		return m.sharedVersionVerified(ctx, desired, target, asset.hash)
	}
	f, err := os.CreateTemp(m.versions, ".minion-claude-")
	if err != nil {
		return false
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}()
	b, err := hex.DecodeString(asset.hash)
	if err != nil || len(b) != sha256.Size {
		return false
	}
	client := *maintenanceReleaseClient
	client.Timeout = 30 * time.Second
	if !fetchMaintenanceAsset(ctx, &client, claudeReleaseOrigin+desired+"/"+asset.platform+"/claude", m.versions, f, claudeBinaryLimit, [sha256.Size]byte(b)) ||
		f.Chmod(0o700) != nil || f.Sync() != nil || f.Close() != nil || ctx.Err() != nil {
		return false
	}
	err = unix.Renameat2(unix.AT_FDCWD, f.Name(), unix.AT_FDCWD, target, unix.RENAME_NOREPLACE)
	return (err == nil || errors.Is(err, os.ErrExist)) && syncMaintenanceDir(m.versions) &&
		m.sharedVersionVerified(ctx, desired, target, asset.hash)
}

func (m claudeMaintenanceProcess) sharedVersionVerified(ctx context.Context, release, target, hash string) bool {
	fd, err := unix.Open(target, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	f, _, _, ok := nativeVersionFile(os.NewFile(uintptr(fd), target), release)
	if !ok {
		return false
	}
	defer func() { _ = f.Close() }()
	return matchMaintenanceBinary(ctx, f, []string{hash})
}

func (m claudeMaintenanceProcess) activateSharedVersion(ctx context.Context, desired, hash string, guard func() bool) bool {
	binDir := filepath.Dir(m.bin)
	if !ownedMaintenanceDir(binDir) {
		return false
	}
	tmp, err := os.MkdirTemp(binDir, ".minion-claude-")
	if err != nil {
		return false
	}
	defer func() { _ = os.Remove(tmp) }()
	link := filepath.Join(tmp, "claude")
	target := filepath.Join(m.versions, desired)
	if os.Symlink(target, link) != nil {
		return false
	}
	defer func() { _ = os.Remove(link) }()
	return m.sharedVersionVerified(ctx, desired, target, hash) && guard() && os.Rename(link, m.bin) == nil && syncMaintenanceDir(binDir)
}

func syncMaintenanceDir(path string) bool {
	dir, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	return dir.Sync() == nil
}

// No running sibling may be using this installation. Compare the executable
// path even if a process changes argv or has lost its installation link.
func (m claudeMaintenanceProcess) exclusive(ctx context.Context, pid int) bool {
	return exclusiveMaintenanceUse(ctx, pid, func(path string) bool { return filepath.Dir(path) == m.versions })
}

// Every readable live consumer of the common release directory can constrain
// its launcher. The selected session's channel alone cannot move that link.
func (m claudeMaintenanceProcess) sharedPeersAllow(ctx context.Context, selected int) bool {
	entries, err := os.ReadDir(procRoot)
	if err != nil || len(entries) > 32768 {
		return false
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return false
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 1 || pid == selected {
			continue
		}
		exe, err := os.Readlink(filepath.Join(procRoot, entry.Name(), "exe"))
		if err == nil && filepath.Dir(strings.TrimSuffix(exe, " (deleted)")) == m.versions && !m.sharedPeerAllows(pid) {
			return false
		}
	}
	return ctx.Err() == nil
}

func (m claudeMaintenanceProcess) sharedPeerAllows(pid int) bool {
	p, reason := readMonitorProcess("claude", pid)
	if reason != "" {
		return false
	}
	dir := openOwnedProc(pid)
	if dir == nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	raw, ok := readProcFile(dir, "environ", processEnvLimit)
	src, sourceOK := procClaudeSrc(dir)
	launch, argsOK := parseClaudeMaintenanceArgs(procCommandArgs(dir))
	if !ok || !sourceOK || src.Cwd == "" || !argsOK || maintenanceEnvironmentBlocked(raw, true) ||
		harnessProcessProtected(dir, raw, func() bool { return true }) {
		return false
	}
	peer, ok := claudeMaintenanceProfile(p, raw, src, launch)
	return ok && peer.bin == m.bin && peer.versions == m.versions && peer.readPolicy(raw) &&
		peer.channel == m.channel && agentdetect.ProcessBirth(pid) == p.birth
}

func exclusiveMaintenanceUse(ctx context.Context, pid int, uses func(string) bool) bool {
	entries, err := os.ReadDir(procRoot)
	if err != nil || len(entries) > 32768 {
		return false
	}
	for _, e := range entries {
		p, err := strconv.Atoi(e.Name())
		if ctx.Err() != nil {
			return false
		}
		if err != nil || p <= 1 || p == pid {
			continue
		}
		path, err := os.Readlink(filepath.Join(procRoot, e.Name(), "exe"))
		if err == nil && uses(strings.TrimSuffix(path, " (deleted)")) {
			return false
		}
	}
	return true
}
