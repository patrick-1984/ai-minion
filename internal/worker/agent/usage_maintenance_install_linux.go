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

func claudeReleaseHashes(ctx context.Context, release string) []string {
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
	var hashes []string
	for _, key := range []string{platform, platform + "-musl"} {
		h := manifest.Platforms[key].Checksum
		b, err := hex.DecodeString(h)
		if err == nil && len(b) == sha256.Size && strings.ToLower(h) == h {
			hashes = append(hashes, h)
		}
	}
	return hashes
}

type claudeMaintenanceProcess struct {
	home, profile, cwd, channel, policy string
	dataHome                            string
	explicitProfile                     bool
	bin, versions, running              string
	binary                              os.FileInfo
	launch                              claudeMaintenanceArgs
}

// Do not run a direct installer in a stripped environment when the
// monitored process has an explicit update or network policy. A proxy,
// CA or managed registry can be required by the operator.
func maintenancePolicyRestricted(raw []byte) bool {
	for entry := range bytes.SplitSeq(raw, []byte{0}) {
		key, value, ok := bytes.Cut(entry, []byte{'='})
		if !ok || len(value) == 0 {
			continue
		}
		name := strings.ToUpper(string(key))
		switch name {
		case "DISABLE_UPDATES", "DISABLE_AUTOUPDATER", "DISABLE_NONESSENTIAL_TRAFFIC",
			"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "CLAUDE_CODE_SKIP_UPDATE_CHECK", "CLAUDE_CODE_DISABLE_AUTOUPDATES",
			"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS",
			"NPM_CONFIG_PROXY", "NPM_CONFIG_HTTPS_PROXY", "NPM_CONFIG_CAFILE", "NPM_CONFIG_CA", "NPM_CONFIG_REGISTRY",
			"NPM_CONFIG_USERCONFIG", "NPM_CONFIG_GLOBALCONFIG", "NPM_CONFIG_OFFLINE":
			return true
		}
	}
	return false
}

// Read ownership, runtime policy and native layout from the same foreground
// process. A waiting shell is supported only when tmux itself can still
// distinguish its foreground Claude job from the shell in the key queue.
func readClaudeMaintenance(ctx context.Context, current monitorSession) (claudeMaintenanceProcess, string) {
	p := current.process
	if os.Geteuid() == 0 || os.Geteuid() != os.Getuid() {
		return claudeMaintenanceProcess{}, maintenanceProtected
	}
	if !claudeMaintenanceForeground(ctx, current) || agentdetect.ProcessBirth(p.pid) != p.birth {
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
	if !ok || !sourceOK || src.Cwd == "" || src.Settings != "" || !argsOK {
		return claudeMaintenanceProcess{}, maintenanceLaunchConfig
	}
	if !usageProcHasWorkerUID(dir) || protectedHarnessProcess(dir, raw) {
		return claudeMaintenanceProcess{}, maintenanceProtected
	}
	if maintenancePolicyRestricted(raw) {
		return claudeMaintenanceProcess{}, maintenanceManaged
	}
	home := procEnvValue(raw, "HOME")
	if home != p.processHome || p.home != "" && home != p.home ||
		!ownedMaintenanceDir(home) || !ownedMaintenanceDir(p.profile) ||
		hasMonitorEnv(raw, "XDG_CONFIG_HOME", "XDG_BIN_HOME", "LD_PRELOAD", "LD_LIBRARY_PATH") {
		return claudeMaintenanceProcess{}, maintenanceLaunchConfig
	}
	dataHome, ok := claudeMaintenanceDataHome(raw, home, p.profile)
	if !ok {
		return claudeMaintenanceProcess{}, maintenanceLaunchConfig
	}
	m := claudeMaintenanceProcess{home: home, profile: p.profile, cwd: src.Cwd, channel: "latest",
		dataHome: dataHome, explicitProfile: p.home == "", launch: launch}
	m.bin = filepath.Join(home, ".local", "bin", "claude")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	m.versions = filepath.Join(dataHome, "claude", "versions")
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
	if agentdetect.ProcessBirth(p.pid) != p.birth || !claudeMaintenanceForeground(ctx, current) {
		return claudeMaintenanceProcess{}, maintenanceLaunchConfig
	}
	return m, ""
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

func claudeMaintenanceForeground(ctx context.Context, current monitorSession) bool {
	if ctx.Err() != nil {
		return false
	}
	pid, pane := current.process.pid, current.pane
	if pid == pane.PID {
		return true
	}
	if agentdetect.ProcessHarness([]string{pane.Command}) != "claude" {
		return false
	}
	tree, err := (agentdetect.ProcSource{Root: procRoot}).Ancestors(ctx, pid, pane.PID)
	if err != nil || len(tree) != 2 || tree[1].PID != pane.PID {
		return false
	}
	child, shell := tree[0], tree[1]
	if !child.Running() || !shell.Running() || child.PGRP != pid || !child.Foreground() || shell.Foreground() ||
		child.TTY == "" || child.TTY != shell.TTY || child.TPGID != shell.TPGID {
		return false
	}
	parent := openOwnedProc(shell.PID)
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

type claudeMaintenanceArgs struct {
	model, effort, resume string
}

var claudeMaintenanceModel = regexp.MustCompile(`^(?:default|opus|sonnet|haiku|fable|opusplan|claude-(?:opus|sonnet|haiku|fable)-[0-9]+(?:[.-][0-9]+){0,3})(?:\[1m\])?$`)

func parseClaudeMaintenanceArgs(args []string) (claudeMaintenanceArgs, bool) {
	var launch claudeMaintenanceArgs
	if len(args) > 7 || agentdetect.ProcessHarness(args) != "claude" {
		return launch, false
	}
	for i := 1; i < len(args); i++ {
		flag, value, inline := strings.Cut(args[i], "=")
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
			if launch.effort != "" || !slices.Contains([]string{"auto", "low", "medium", "high", "xhigh", "max"}, value) {
				return launch, false
			}
			launch.effort = value
		case "--resume", "-r":
			if launch.resume != "" || !nativeConversationID(value) {
				return launch, false
			}
			launch.resume = value
		default:
			return launch, false
		}
	}
	return launch, true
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
	for entry := range bytes.SplitSeq(env, []byte{0}) {
		k, _, _ := bytes.Cut(entry, []byte{'='})
		if bytes.HasPrefix(k, []byte("CODER_")) || bytes.HasPrefix(k, []byte("CODE_SERVER_")) ||
			bytes.HasPrefix(k, []byte("CLAUDE_CODE_ENTRYPOINT")) && !bytes.Equal(entry, []byte("CLAUDE_CODE_ENTRYPOINT=cli")) ||
			bytes.Equal(k, []byte("WSL_DISTRO_NAME")) || bytes.Equal(k, []byte("CODEX_THREAD_ID")) ||
			bytes.Equal(k, []byte("AI_WORKBENCH_SESSION")) {
			return true
		}
	}
	cgroup, ok := maintenanceProcessGroup(dir)
	if !ok || cgroup == "" {
		return true
	}
	name := strings.ToLower(cgroup)
	for _, protect := range []string{"coder", "inference", "litellm", "ollama", "vllm", "llama-server", "claude-app", "code-server", "workbench"} {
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
	return false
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

func (m claudeMaintenanceProcess) installedBinary() (*os.File, os.FileInfo, string, bool) {
	if !ownedMaintenanceDir(filepath.Dir(m.bin)) {
		return nil, nil, "", false
	}
	launcher, err := os.Lstat(m.bin)
	if err != nil || launcher.Mode()&os.ModeSymlink == 0 {
		return nil, nil, "", false
	}
	st, ok := launcher.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() {
		return nil, nil, "", false
	}
	target, err := os.Readlink(m.bin)
	if err != nil || filepath.Clean(target) != target {
		return nil, nil, "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(m.bin), target)
	}
	if filepath.Dir(target) != m.versions || !ownedMaintenanceDir(m.versions) {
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
	if len(hashes) == 0 || ctx.Err() != nil {
		return false
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, claudeBinaryLimit+1))
	return err == nil && ctx.Err() == nil && n <= claudeBinaryLimit && slices.Contains(hashes, hex.EncodeToString(h.Sum(nil)))
}

func (m claudeMaintenanceProcess) lock() (func(), bool) {
	// Lock the installation's parent inode rather than replacing files in
	// the vendor's versions directory or trying to share its internal lock.
	return lockMaintenanceDirectory(filepath.Dir(m.versions))
}

func (m claudeMaintenanceProcess) installID() string {
	if m.dataHome == "" {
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
		if bytes.HasPrefix(k, []byte("CLAUDE_")) || bytes.HasPrefix(k, []byte("ANTHROPIC_")) || bytes.HasPrefix(k, []byte("DISABLE_")) ||
			bytes.Equal(k, []byte("PATH")) || bytes.Equal(k, []byte("SHELL")) {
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
	if m.launch.model != "" || m.launch.effort != "" {
		policy = append(policy, "model="+m.launch.model, "effort="+m.launch.effort)
	}
	m.policy = ops.UsageID("maintenance-claude-policy", policy...)
	return true
}

func (m *claudeMaintenanceProcess) checkSettings(data []byte, channelAllowed bool) bool {
	var settings struct {
		Channel               string            `json:"autoUpdatesChannel"`
		MinimumVersion        string            `json:"minimumVersion"`
		AutoUpdates           *bool             `json:"autoUpdates"`
		DisableAutoUpdater    bool              `json:"disableAutoUpdater"`
		DisableAutoUpdates    bool              `json:"disableAutoUpdates"`
		AllowManagedOverrides *bool             `json:"allowManagedPermissionRulesOnly"`
		Env                   map[string]string `json:"env"`
	}
	if json.Unmarshal(data, &settings) != nil || settings.AutoUpdates != nil && !*settings.AutoUpdates ||
		settings.DisableAutoUpdater || settings.DisableAutoUpdates || settings.MinimumVersion != "" || settings.AllowManagedOverrides != nil {
		return false
	}
	for k := range settings.Env {
		name := strings.ToUpper(k)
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

// No running sibling may be using this installation. Compare the executable
// path even if a process changes argv or has lost its installation link.
func (m claudeMaintenanceProcess) exclusive(ctx context.Context, pid int) bool {
	return exclusiveMaintenanceUse(ctx, pid, func(path string) bool { return filepath.Dir(path) == m.versions })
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
