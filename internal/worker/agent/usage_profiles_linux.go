//go:build linux && !android

package agent

import (
	"bytes"
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"golang.org/x/sys/unix"
)

// ActiveUsageProfiles returns safe local profiles for Claude and
// Codex processes verified in this Worker's terminal host. Only terminal
// metadata and the profile-related entries of those processes are used.
func (e *Executor) ActiveUsageProfiles(ctx context.Context) ([]ClaudeUsageProfile, []string) {
	claude, activeCodex := e.activeUsageProfiles(ctx)
	var codex []string
	for _, profile := range activeCodex {
		if !profile.ambiguous {
			codex = append(codex, profile.dir)
		}
	}
	return claude, codex
}

func (e *Executor) activeUsageProfiles(ctx context.Context) (claude []ClaudeUsageProfile, codex []codexUsageProfile) {
	host, ok := e.host.(usageProfileHost)
	if !ok {
		return nil, nil
	}
	sessions, err := host.ListUsageSessions(ctx)
	if err != nil {
		return nil, nil
	}
	detector := usageDetector.Snapshot(usageProcTimeout)
	claudeDirs, codexDirs := map[string]ClaudeUsageProfile{}, map[string]codexUsageProfile{}
	for _, session := range sessions {
		for _, pane := range session.Panes {
			if ctx.Err() != nil {
				return nil, nil
			}
			c, pid := detector.Locate(ctx, agentdetect.Input{Command: pane.Ref.Command, PID: pane.Ref.PID})
			harness := c.ShownAgent()
			if dir, home, processHome := procUsageProfile(harness, pid); dir != "" {
				switch harness {
				case "claude":
					profile := ClaudeUsageProfile{Dir: dir, Home: home, processHome: processHome}
					if prior, ok := claudeDirs[dir]; ok && (prior.Ambiguous || prior.Home != home || prior.processHome != processHome) {
						profile = ClaudeUsageProfile{Dir: dir, Ambiguous: true}
					}
					claudeDirs[dir] = profile
				case "codex":
					profile := codexUsageProfile{dir: dir, home: processHome}
					if prior, ok := codexDirs[dir]; ok && (prior.ambiguous || prior.home != processHome) {
						profile = codexUsageProfile{dir: dir, ambiguous: true}
					}
					codexDirs[dir] = profile
				}
			}
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(claudeDirs)) {
		claude = append(claude, claudeDirs[dir])
	}
	for _, dir := range slices.Sorted(maps.Keys(codexDirs)) {
		codex = append(codex, codexDirs[dir])
	}
	return claude, codex
}

func usageProfileConfig(harness string) (override, base, configFile string) {
	switch harness {
	case "claude":
		return "CLAUDE_CONFIG_DIR", ".claude", "settings.json"
	case "codex":
		return "CODEX_HOME", ".codex", "hooks.json"
	default:
		return "", "", ""
	}
}

func procUsageProfile(harness string, pid int) (dirPath, home, processHome string) {
	override, base, configFile := usageProfileConfig(harness)
	if pid <= 0 || override == "" {
		return "", "", ""
	}
	dir := openOwnedProc(pid)
	if dir == nil {
		return "", "", ""
	}
	defer func() { _ = dir.Close() }()
	// An exit, PID reuse or exec can invalidate the process-table snapshot.
	// Read the harness and its environment through the same checked descriptor.
	if agentdetect.ProcessHarness(procCommandArgs(dir)) != harness || !usageProcHasWorkerUID(dir) {
		return "", "", ""
	}
	raw, ok := readProcFile(dir, "environ", processEnvLimit)
	if !ok {
		return "", "", ""
	}
	profile := procEnvValue(raw, override)
	envHome := procEnvValue(raw, "HOME")
	path := processProfilePath(profile, envHome, base)
	dirPath = safeUsageProfile(path, configFile)
	if dirPath != "" {
		if harness == "claude" && profile == "" {
			home = filepath.Dir(dirPath)
		}
		if filepath.IsAbs(envHome) {
			processHome = filepath.Clean(envHome)
		}
	}
	return dirPath, home, processHome
}

// Linux may report a nondumpable process directory as owned by root even
// when the process belongs to a different user. Check the actual UIDs too.
func usageProcHasWorkerUID(dir *os.File) bool {
	raw, ok := readProcFile(dir, "status", 64<<10)
	if !ok {
		return false
	}
	for line := range bytes.SplitSeq(raw, []byte{'\n'}) {
		if values, ok := bytes.CutPrefix(line, []byte("Uid:")); ok {
			ids := strings.Fields(string(values))
			uid := strconv.Itoa(workerUID())
			return len(ids) == 4 && ids[0] == uid && ids[1] == uid
		}
	}
	return false
}

func procEnvValue(raw []byte, name string) string {
	prefix := []byte(name + "=")
	for entry := range bytes.SplitSeq(raw, []byte{0}) {
		if v, ok := bytes.CutPrefix(entry, prefix); ok {
			return string(v)
		}
	}
	return ""
}

func sessionUsageProfile(harness string, env []string) string {
	override, base, configFile := usageProfileConfig(harness)
	if override == "" {
		return ""
	}
	path := processProfilePath(envLookup(env, override), envLookup(env, "HOME"), base)
	return safeUsageProfile(path, configFile)
}

// safeUsageProfile walks the absolute path without following symlinks. It
// rejects project directories, untrusted parents and unsafe integration files.
// A trusted sticky parent such as /tmp protects its owned child from renames.
func safeUsageProfile(path, configFile string) string {
	if !filepath.IsAbs(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 || slices.Contains(strings.Split(path, "/"), "..") {
		return ""
	}
	path = filepath.Clean(path)
	if path == "/" {
		return ""
	}
	const flags = unix.O_PATH | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Open("/", flags, 0)
	if err != nil {
		return ""
	}
	defer func() { _ = unix.Close(fd) }()
	var info unix.Stat_t
	uid := uint32(workerUID())
	for name := range strings.SplitSeq(path[1:], "/") {
		next, err := unix.Openat(fd, name, flags, 0)
		if err != nil {
			return ""
		}
		_ = unix.Close(fd)
		fd = next
		if unix.Fstat(fd, &info) != nil || info.Uid != 0 && info.Uid != uid || info.Mode&0o022 != 0 && info.Mode&unix.S_ISVTX == 0 {
			return ""
		}
		if err := unix.Fstatat(fd, ".git", &unix.Stat_t{}, unix.AT_SYMLINK_NOFOLLOW); err != unix.ENOENT {
			return ""
		}
	}
	if info.Uid != uid || info.Mode&0o022 != 0 {
		return ""
	}
	err = unix.Fstatat(fd, configFile, &info, unix.AT_SYMLINK_NOFOLLOW)
	if err == unix.ENOENT || err == nil && info.Mode&unix.S_IFMT == unix.S_IFREG && info.Uid == uid && info.Mode&0o022 == 0 && info.Nlink == 1 {
		return path
	}
	return ""
}

// ClaudeQuotaScope proves that a status-line callback came from the selected
// Claude profile and pane. The digest stays in the Worker store.
func ClaudeQuotaScope(pid int, birth, profile, pane string, created int64) string {
	if pid <= 0 || birth == "" || !filepath.IsAbs(profile) {
		return ""
	}
	process, reason := readMonitorProcess("claude", pid)
	if reason != "" || process.birth != birth || process.profile != filepath.Clean(profile) {
		return ""
	}
	return process.claudeQuotaScope(pane, created)
}

func (p monitorProcess) claudeQuotaScope(pane string, created int64) string {
	if pane == "" || created <= 0 || p.pid <= 0 || p.birth == "" || p.profile == "" {
		return ""
	}
	files := profileFiles(usageAccountProfile{"claude", p.profile}, p.home)
	if !files.valid || files.first == nil {
		return ""
	}
	credentials := files.first
	stat, ok := credentials.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}

	// Ordinary profile metadata writes leave the credential identity intact.
	// Account attribution is independently checked before any limits are sent.
	return ops.UsageID("claude-quota-scope", pane, strconv.FormatInt(created, 10),
		strconv.Itoa(p.pid), p.birth, p.profile, p.home, p.processHome,
		strconv.FormatUint(uint64(stat.Dev), 10), strconv.FormatUint(uint64(stat.Ino), 10),
		strconv.FormatInt(credentials.Size(), 10), strconv.FormatInt(credentials.ModTime().UnixNano(), 10),
		strconv.FormatInt(stat.Ctim.Nano(), 10))
}
