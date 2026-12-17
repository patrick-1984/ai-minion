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
	"unicode"

	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
	"golang.org/x/sys/unix"
)

// ActiveUsageProfiles returns safe local profiles for Claude and
// Codex processes verified in this Worker's terminal host. Only terminal
// metadata and the profile-related entries of those processes are used.
func (e *Executor) ActiveUsageProfiles(ctx context.Context) (claude []ClaudeUsageProfile, codex []string) {
	host, ok := e.host.(interface {
		ListUsageSessions(context.Context) ([]term.Session, error)
	})
	if !ok {
		return nil, nil
	}
	sessions, err := host.ListUsageSessions(ctx)
	if err != nil {
		return nil, nil
	}
	detector := usageDetector.Snapshot(usageProcTimeout)
	claudeDirs, codexDirs := map[string]ClaudeUsageProfile{}, map[string]struct{}{}
	for _, session := range sessions {
		for _, pane := range session.Panes {
			if ctx.Err() != nil {
				return nil, nil
			}
			c, pid := detector.Locate(ctx, agentdetect.Input{Command: pane.Ref.Command, PID: pane.Ref.PID})
			harness := c.ShownAgent()
			if dir, home := procUsageProfile(harness, pid); dir != "" {
				switch harness {
				case "claude":
					profile := ClaudeUsageProfile{Dir: dir, Home: home}
					if prior, ok := claudeDirs[dir]; ok && (prior.Ambiguous || prior.Home != home) {
						profile = ClaudeUsageProfile{Dir: dir, Ambiguous: true}
					}
					claudeDirs[dir] = profile
				case "codex":
					codexDirs[dir] = struct{}{}
				}
			}
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(claudeDirs)) {
		claude = append(claude, claudeDirs[dir])
	}
	return claude, slices.Sorted(maps.Keys(codexDirs))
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

func procUsageProfile(harness string, pid int) (dirPath, home string) {
	override, base, configFile := usageProfileConfig(harness)
	if pid <= 0 || override == "" {
		return "", ""
	}
	dir := openOwnedProc(pid)
	if dir == nil {
		return "", ""
	}
	defer func() { _ = dir.Close() }()
	// An exit, PID reuse or exec can invalidate the process-table snapshot.
	// Read the harness and its environment through the same checked descriptor.
	if agentdetect.ProcessHarness(procCommandArgs(dir)) != harness || !usageProcHasWorkerUID(dir) {
		return "", ""
	}
	raw, ok := readProcFile(dir, "environ", processEnvLimit)
	if !ok {
		return "", ""
	}
	profile := procEnvValue(raw, override)
	path := processProfilePath(profile, procEnvValue(raw, "HOME"), base)
	dirPath = safeUsageProfile(path, configFile)
	if harness == "claude" && dirPath != "" && profile == "" {
		home = filepath.Dir(dirPath)
	}
	return dirPath, home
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
