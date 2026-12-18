//go:build unix

package agent

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"golang.org/x/sys/unix"
)

// workerUID is the user the Worker runs as (tests replace it).
var workerUID = os.Getuid

// procRoot is where process directories live (tests replace it).
var procRoot = "/proc"

func openOwnedProc(pid int) *os.File {
	dir, err := os.Open(procRoot + "/" + strconv.Itoa(pid))
	if err != nil {
		return nil
	}
	if info, err := dir.Stat(); err == nil && info.IsDir() {
		if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) == workerUID() {
			return dir
		}
	}
	_ = dir.Close()
	return nil
}

func readProcFile(dir *os.File, name string, limit int64) ([]byte, bool) {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	return raw, err == nil && int64(len(raw)) <= limit
}

func procCommandArgs(dir *os.File) []string {
	raw, ok := readProcFile(dir, "cmdline", 64<<10)
	if !ok || len(raw) == 0 {
		return nil
	}
	return strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
}

// platformProcessAccess reports whether this platform can read the access
// evidence of a session's own process (its environment and settings).
func platformProcessAccess() bool { return true }

// Open environment and argv relative to the UID-checked directory so the
// access evidence cannot mix two processes when a PID is reused.
func readProcAccess(pid int, claude bool) ([]byte, usageProcessSettings, bool) {
	dir := openOwnedProc(pid)
	if dir == nil {
		return nil, usageProcessSettings{}, false
	}
	defer func() { _ = dir.Close() }()
	raw, ok := readProcFile(dir, "environ", processEnvLimit)
	var src usageProcessSettings
	if ok {
		if claude {
			src, _ = procClaudeSrc(dir)
		} else if args := procCommandArgs(dir); agentdetect.ProcessHarness(args) == "codex" {
			src.CodexOverride = codexProcessOverride(args)
		}
	}
	return raw, src, ok
}

// procClaudeSrc reads the --settings argument and working directory of the
// Claude process behind dir. A relative settings file is resolved in that
// working directory; an inline JSON argument is returned as is (it is only
// reduced to presence flags by the caller).
func procClaudeSrc(dir *os.File) (usageProcessSettings, bool) {
	args := procCommandArgs(dir)
	if agentdetect.ProcessHarness(args) != "claude" {
		return usageProcessSettings{}, false
	}
	var src usageProcessSettings
	var cwd [4096]byte
	if n, err := unix.Readlinkat(int(dir.Fd()), "cwd", cwd[:]); err == nil && n < len(cwd) && filepath.IsAbs(string(cwd[:n])) {
		src.Cwd = string(cwd[:n])
	}
	var file string
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if v, ok := strings.CutPrefix(arg, "--settings="); ok {
			file = v
		} else if arg == "--settings" && i+1 < len(args) {
			i++
			file = args[i]
		}
	}
	switch {
	case file == "" || strings.HasPrefix(file, "-"):
	case strings.HasPrefix(strings.TrimSpace(file), "{"), filepath.IsAbs(file):
		src.Settings = file
	case src.Cwd != "":
		src.Settings = filepath.Join(src.Cwd, file)
	}
	return src, true
}

func parentClaudeSrc() usageProcessSettings {
	src := claudeAncestorSrc(os.Getppid())
	if src.Cwd == "" {
		src.Cwd, _ = os.Getwd()
	}
	return src
}

// Exporters may be launched through a shell. Look for the closest Claude
// process in a bounded chain of same-user ancestors.
func claudeAncestorSrc(pid int) usageProcessSettings {
	for range 8 {
		if pid <= 1 {
			break
		}
		dir := openOwnedProc(pid)
		if dir == nil {
			break
		}
		src, claude := procClaudeSrc(dir)
		if claude {
			_ = dir.Close()
			return src
		}
		raw, ok := readProcFile(dir, "stat", 4096)
		_ = dir.Close()
		s := string(raw)
		i := strings.LastIndexByte(s, ')')
		if !ok || i < 0 {
			break
		}
		fields := strings.Fields(s[i+1:])
		if len(fields) < 2 {
			break
		}
		pid, _ = strconv.Atoi(fields[1])
	}
	return usageProcessSettings{}
}

// openNonBlocking opens a file without waiting for a writer, so that a named
// pipe cannot stall the caller.
func openNonBlocking(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

// codexProcessOverride identifies invocation choices that an independent
// profile account probe does not replay.
func codexProcessOverride(args []string) bool {
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		name, value, inline := strings.Cut(arg, "=")
		if runtime.GOOS == "linux" && (name == "--config" || name == "-c") {
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
			}
			if codexNonRoutingPreference(value) {
				continue
			}
			return true
		}
		if name == "--oss" || name == "--profile" || name == "--config" || strings.HasPrefix(name, "-c") || strings.HasPrefix(name, "-p") ||
			runtime.GOOS == "linux" && (name == "--remote" || name == "--remote-auth-token" || name == "--local-provider") {
			return true
		}
	}
	return false
}

// These scalar CLI preferences neither select a profile nor route its auth.
// Keep the Linux foreground inventory and maintenance eligibility in sync.
func codexNonRoutingPreference(assignment string) bool {
	key, value, ok := strings.Cut(assignment, "=")
	if !ok {
		return false
	}
	value = strings.TrimSpace(value)
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		value = value[1 : len(value)-1]
	}
	switch strings.TrimSpace(key) {
	case "sandbox_mode":
		return value == "danger-full-access" || value == "read-only" || value == "workspace-write"
	case "model_reasoning_effort":
		switch value {
		case "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
			return true
		}
	case "model_verbosity":
		return value == "low" || value == "medium" || value == "high"
	case "approval_policy":
		return value == "on-request" || value == "never" || value == "on-failure"
	case "model":
		if len(value) == 0 || len(value) > 128 || value == "true" || value == "false" || value == "inf" || value == "nan" {
			return false
		}
		for i, c := range value {
			if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || i > 0 && (c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
				continue
			}
			return false
		}
		return true
	}
	return false
}
