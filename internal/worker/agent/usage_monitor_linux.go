//go:build linux && !android

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

type monitorProcess struct {
	processHome          string
	pid                  int
	birth, profile, home string
}

func (p monitorProcess) binding(s term.Session, pane term.PaneRef, harness string) string {
	if p.pid <= 0 || p.birth == "" || p.profile == "" || s.Instance == "" || s.HostID == "" || pane.ID == "" {
		return ""
	}
	return ops.UsageID("usage-monitor", s.Instance, pane.ID, strconv.Itoa(pane.PID), harness, p.birth, p.profile, p.home)
}

// seat is the binding without the process: the terminal (its instance ends
// with the tmux server and the boot), the pane, the harness and the profile
// it uses. A harness that was left and started again in its pane has a new
// binding and the same seat.
func (p monitorProcess) seat(s term.Session, pane term.PaneRef, harness string) string {
	if p.binding(s, pane, harness) == "" {
		return ""
	}
	return ops.UsageID("usage-monitor-seat", s.Instance, s.HostID, pane.ID, harness, p.profile, p.home)
}

// conversation is a digest of the conversation this process holds by its own
// record: Claude Code's session registry entry of the process, or the one
// rollout file Codex holds open. Empty when neither names one.
func (p monitorProcess) conversation(harness string) string {
	id := ""
	switch harness {
	case "claude":
		if registered, ok := claudeRegistered(p); ok {
			id = registered.SessionID
		}
	case "codex":
		id = codexOpenConversation(p.pid, p.profile)
	}
	if id == "" || agentdetect.ProcessBirth(p.pid) != p.birth {
		return ""
	}
	return ops.UsageID("usage-monitor-conversation", harness, id)
}

// readMonitorProcess verifies a same-user process and takes profile and access
// evidence from its own environment. The profile remains identifiable after a
// login is removed. None of the underlying environment leaves the Worker.
func readMonitorProcess(harness string, pid int) (monitorProcess, string) {
	birth := agentdetect.ProcessBirth(pid)
	dir := openOwnedProc(pid)
	if birth == "" || dir == nil {
		if dir != nil {
			_ = dir.Close()
		}
		return monitorProcess{}, "unavailable"
	}
	defer func() { _ = dir.Close() }()
	args := procCommandArgs(dir)
	if agentdetect.ProcessHarness(args) != harness || !usageProcHasWorkerUID(dir) {
		return monitorProcess{}, "changed"
	}
	raw, ok := readProcFile(dir, "environ", processEnvLimit)
	if !ok || agentdetect.ProcessBirth(pid) != birth {
		return monitorProcess{}, "unavailable"
	}
	override, _, _ := usageProfileConfig(harness)
	env := filterProcessEnv(raw)
	profile := sessionUsageProfile(harness, env)
	if profile == "" {
		return monitorProcess{}, "unavailable"
	}
	p := monitorProcess{pid: pid, birth: birth, profile: profile}
	if home := envLookup(env, "HOME"); filepath.IsAbs(home) {
		p.processHome = filepath.Clean(home)
	}
	if harness == "claude" {
		if envLookup(env, override) == "" {
			p.home = filepath.Dir(profile)
		}
		src, _ := procClaudeSrc(dir)
		key, custom, routed := claudeAccessConfig(env, profile, src)
		if src.Cwd == "" || key || custom || routed || hasMonitorEnv(raw, claudeProviderEnv...) {
			return monitorProcess{}, "unsupported"
		}
	} else {
		if !usageCodexDedicatedEnv(raw) || codexMonitorOverride(profile, args, dir) {
			return monitorProcess{}, "unsupported"
		}
		if p.processHome == "" {
			return monitorProcess{}, "unavailable"
		}
	}
	return p, ""
}

func hasMonitorEnv(raw []byte, names ...string) bool {
	for _, name := range names {
		if procEnvValue(raw, name) != "" {
			return true
		}
	}
	return false
}

func monitorExporterEnabled(p monitorProcess) bool {
	if claudeExporterStateIn(p.profile) != ops.UsageExporterInstalled {
		return false
	}
	dir := openOwnedProc(p.pid)
	if dir == nil {
		return false
	}
	src, ok := procClaudeSrc(dir)
	_ = dir.Close()
	if !ok || src.Cwd == "" || agentdetect.ProcessBirth(p.pid) != p.birth {
		return false
	}
	allows := func(raw []byte) bool {
		var cfg struct {
			StatusLine      json.RawMessage `json:"statusLine"`
			DisableAllHooks bool            `json:"disableAllHooks"`
		}
		if json.Unmarshal(raw, &cfg) != nil || cfg.DisableAllHooks {
			return false
		}
		if len(cfg.StatusLine) == 0 {
			return true
		}
		var line struct {
			Command string `json:"command"`
		}
		return json.Unmarshal(cfg.StatusLine, &line) == nil && strings.Contains(line.Command, "_claude-export")
	}
	allowsFile := func(path string) bool {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return true
		}
		raw, ok := readProfileFile(path)
		return ok && allows(raw)
	}
	if !allowsFile(filepath.Join(p.profile, "settings.local.json")) {
		return false
	}
	for _, project := range claudeProjectDirs(src.Cwd) {
		for _, name := range []string{"settings.json", "settings.local.json"} {
			if !allowsFile(filepath.Join(project, ".claude", name)) {
				return false
			}
		}
	}
	if inline := strings.TrimSpace(src.Settings); strings.HasPrefix(inline, "{") {
		return allows([]byte(inline))
	}
	return src.Settings == "" || allowsFile(src.Settings)
}

// Codex command-line config or a custom provider can override the native
// login for model calls. Leave those configurations passive.
func codexMonitorOverride(profile string, args []string, process *os.File) bool {
	if codexProcessOverride(args) {
		return true
	}
	path := filepath.Join(profile, "config.toml")
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return false
	}
	raw, ok := readProfileFile(path)
	if !ok {
		return true
	}
	explicitOpenAI := false
	for line := range strings.SplitSeq(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		switch strings.Trim(strings.TrimSpace(key), `"'`) {
		case "model_provider":
			provider, ok := codexPreferenceString(strings.TrimSpace(codexPreferenceWithoutComment(value)))
			if !ok || provider != "openai" {
				return true
			}
			explicitOpenAI = true
		case "base_url", "openai_base_url", "chatgpt_base_url", "api_key", "auth_token",
			"forced_login_method", "forced_chatgpt_workspace_id", "experimental_realtime_ws_base_url", "profile":
			return true
		}
	}
	if explicitOpenAI {
		// An explicit default can be attributed only when the rest of the
		// config and its project and system layers retain that same route.
		return process == nil || standaloneOrdinaryPolicy(profile, process, args).identity == ""
	}
	return false
}

func nativeMonitorStatus(ctx context.Context, target ops.UsageMonitorTarget, p monitorProcess) string {
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var account ops.UsageAccount
	var ok bool
	switch target.Harness {
	case "claude":
		n, read := readClaudeAuth(probe, p.profile, &ClaudeUsageProfile{Dir: p.profile, Home: p.home, processHome: p.processHome})
		if !read || n.LoggedIn == nil {
			return "unavailable"
		}
		if n.APIProvider != "" && n.APIProvider != "firstParty" {
			return "unsupported"
		}
		if n.AuthMethod == "none" && !*n.LoggedIn {
			return "signed_out"
		}
		if n.AuthMethod != "claude.ai" || !*n.LoggedIn {
			return "unsupported"
		}
		account, ok = subscriptionAccount("Anthropic", n, time.Now().UnixMilli())
	case "codex":
		var err error
		account, err = codexAccountWith(probe, p.profile, p.processHome, func(pipe codexStatusPipe) (ops.UsageAccount, error) {
			return readCodexAccountStatus(pipe, "", time.Now(), true)
		})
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
		ok = true
	}
	if !ok {
		return "unavailable"
	}
	if account.ID != target.AccountID || account.Provider != target.Provider {
		return "changed"
	}
	if target.Harness == "codex" {
		return "native"
	}
	return "ready"
}
