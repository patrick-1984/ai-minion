//go:build linux && !android

package agent

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

const (
	claudeMonitorModel      = "claude-haiku-5-5"
	claudeMonitorMinVersion = "2.1.349"
	// Safe mode still loads vendor-bundled plugins. This list was checked
	// on the oldest supported build. Recheck the active inventory each time.
	claudeMonitorSettings = `{"disableAllHooks":true,"disableAllMonitors":true,"disableClaudeAiConnectors":true,"syncClaudeAiSkills":false,"syncClaudeAiPlugins":false,"fallbackModel":[],"includeGitInstructions":false,"enabledPlugins":{"cc-plugin-agents-md@builtin":false,"cc-plugin-privacy@builtin":false,"cc-plugin-plugin-authoring@builtin":false,"cc-plugin-flag-gate@builtin":false,"cc-plugin-flag@builtin":false,"cc-plugin-verbs@builtin":false}}`
)

// Start one fresh CLI from the monitor's own native installation. The
// runtime receives none of the interactive command line, shell environment
// or project directory. Keep the executable open across preflight and send.
// recheck repeats every guard of the selection; authorized is the quick last
// look at the authority to send.
func runClaudeMonitor(ctx context.Context, p monitorProcess, target ops.UsageMonitorTarget, recheck, authorized func() string) (ops.Outcome, string) {
	refuse := ops.OutcomeFailedNotSent
	if claudeOrganizationSettings(p.profile) {
		return refuse, "organization_settings"
	}
	dataHome, ok := claudeMonitorDataHome(p)
	if !ok {
		return refuse, "model_unavailable"
	}
	layout := claudeMaintenanceProcess{
		home: p.processHome, profile: p.profile, explicitProfile: p.home == "", dataHome: dataHome,
		bin: filepath.Join(p.processHome, ".local", "bin", "claude"),
	}
	if dataHome == "" {
		dataHome = filepath.Join(layout.home, ".local", "share")
	}
	layout.versions = filepath.Join(dataHome, "claude", "versions")
	// A workbench profile runs the installation of its common home.
	layout.useSharedInstall()
	if p.home != "" && p.home != p.processHome || !ownedMaintenanceDir(layout.home) ||
		!ownedMaintenanceDir(layout.profile) || !ownedMaintenanceDir(filepath.Dir(layout.bin)) {
		return refuse, "model_unavailable"
	}
	binary, info, release, ok := layout.installedBinary()
	if !ok {
		return refuse, "model_unavailable"
	}
	defer func() { _ = binary.Close() }()
	if compareHarnessVersions(release, claudeMonitorMinVersion) < 0 {
		return refuse, "model_unavailable"
	}
	dir, err := os.MkdirTemp("/tmp", "minion-monitor-")
	if err != nil {
		return refuse, "unavailable"
	}
	defer func() { _ = os.RemoveAll(dir) }()

	profile := usageAccountProfile{"claude", p.profile}
	evidence := profileFiles(profile, p.home)
	login, account, reason := claudeMonitorLogin(ctx, layout, binary, dir, target)
	if reason != "" {
		return refuse, reason
	}
	// The detached reader can update CLI bookkeeping. Require the exact
	// credential generation and independently recheck the selected account.
	sameCredentials := func() bool {
		fresh := profileFiles(profile, p.home)
		return evidence.first != nil && (profileIdentityFiles{first: evidence.first, valid: evidence.valid}).
			matches(profileIdentityFiles{first: fresh.first, valid: fresh.valid})
	}
	// An Enterprise plan can bill every message by use, so it gets none.
	if !sameCredentials() || account.NativeLabel == "" || !slices.Contains([]string{"pro", "max", "ultra", "team"}, claudePlanKey(account.Plan)) {
		return refuse, "model_unavailable"
	}
	if reason := recheck(); reason != "" {
		return refuse, reason
	}
	stillCurrent := func() string {
		if !sameCredentials() {
			return "unavailable"
		}
		currentLogin, _, reason := claudeMonitorLogin(ctx, layout, binary, dir, target)
		if reason != "" {
			return reason
		}
		if !strings.EqualFold(nativeEmail(currentLogin.Email), account.NativeLabel) || currentLogin.OrgID != login.OrgID ||
			currentLogin.AccountID != login.AccountID || currentLogin.PlanTier != login.PlanTier ||
			currentLogin.claudeQuotaPlan(currentLogin.SubscriptionType) != login.claudeQuotaPlan(login.SubscriptionType) {
			return "changed"
		}
		currentIdentity := profileFiles(profile, p.home)
		if reason := recheck(); reason != "" {
			return reason
		}
		f, updated, v, ok := layout.installedBinary()
		if !ok {
			return "model_unavailable"
		}
		_ = f.Close()
		if claudeOrganizationSettings(p.profile) {
			return "organization_settings"
		}
		currentDataHome, safe := claudeMonitorDataHome(p)
		if !safe || currentDataHome != layout.dataHome || v != release || !os.SameFile(info, updated) ||
			info.Size() != updated.Size() || !info.ModTime().Equal(updated.ModTime()) {
			return "model_unavailable"
		}
		if !sameCredentials() || !currentIdentity.matches(profileFiles(profile, p.home)) {
			return "unavailable"
		}
		return ""
	}
	return runClaudeMonitorCommand(ctx, layout, binary, dir, release, account, login, stillCurrent, authorized)
}

// loginWritten is when the profile's stored login was last written, zero
// when that is unknown.
func (p monitorProcess) loginWritten() time.Time {
	if files := credentialGeneration(p); files.valid && files.first != nil {
		return files.first.ModTime()
	}
	return time.Time{}
}

// claudeOrganizationSettings reports settings that an administrator of this
// host or of the account's organization made. They remain active even with
// safe/restricted modes, so no message is sent beside them. Every Team and
// Enterprise profile has remote-settings.json, the copy of what the
// organization set: an empty object when that is nothing.
func claudeOrganizationSettings(profile string) bool {
	for _, path := range []string{
		"/etc/claude-code/managed-settings.json", "/etc/claude-code/managed-settings.d",
		"/etc/claude-code/policies.json", "/etc/claude-code/managed-mcp.json",
	} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	f, err := os.OpenFile(filepath.Join(profile, "remote-settings.json"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	defer func() { _ = f.Close() }()
	const empty = 64
	raw, err := io.ReadAll(io.LimitReader(f, empty+1))
	var settings map[string]json.RawMessage
	return err != nil || len(raw) > empty || json.Unmarshal(raw, &settings) != nil || settings == nil || len(settings) > 0
}

// Never launch this adapter when it would bypass a network policy.
func claudeMonitorDataHome(p monitorProcess) (string, bool) {
	dir := openOwnedProc(p.pid)
	if dir == nil {
		return "", false
	}
	defer func() { _ = dir.Close() }()
	env, ok := readProcFile(dir, "environ", processEnvLimit)
	if !ok || procEnvValue(env, "HOME") != p.processHome || hasMonitorEnv(env,
		"WSL_DISTRO_NAME", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
		"http_proxy", "https_proxy", "all_proxy", "no_proxy", "CLAUDE_CODE_HTTP_PROXY", "CLAUDE_CODE_HTTPS_PROXY",
		"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "CLAUDE_CODE_CERT_STORE",
		"XDG_CONFIG_HOME", "XDG_BIN_HOME", "LD_PRELOAD", "LD_LIBRARY_PATH") {
		return "", false
	}
	return claudeMaintenanceDataHome(env, p.processHome, p.profile)
}

func claudeMonitorLogin(ctx context.Context, layout claudeMaintenanceProcess, binary *os.File, dir string, target ops.UsageMonitorTarget) (nativeAccount, ops.UsageAccount, string) {
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := layout.command(probe, binary, dir, "--safe-mode", "--restricted", "auth", "status")
	cmd.Env = append(cmd.Env, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "CLAUDE_CODE_SKIP_PROMPT_HISTORY=1")
	var output usageOutput
	cmd.Stdout = &output
	err := cmd.Run()
	endProbeGroup(cmd)
	var login nativeAccount
	var exit *exec.ExitError
	if probe.Err() != nil || err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) ||
		!decodeClaudeStatus(output, &login) || login.LoggedIn == nil {
		return login, ops.UsageAccount{}, "unavailable"
	}
	if login.AuthMethod == "none" && !*login.LoggedIn {
		return login, ops.UsageAccount{}, "signed_out"
	}
	if login.AuthMethod != "claude.ai" || !*login.LoggedIn || login.APIProvider != "firstParty" ||
		login.APIKeySource != "" && login.APIKeySource != "none" ||
		login.Endpoint != "" && login.Endpoint != "https://api.anthropic.com" {
		return login, ops.UsageAccount{}, "model_unavailable"
	}
	account, ok := subscriptionAccount("Anthropic", login, time.Now().UnixMilli())
	if !ok {
		return login, account, "unavailable"
	}
	if account.ID != target.AccountID || account.Provider != target.Provider {
		return login, account, "changed"
	}
	return login, account, ""
}

func runClaudeMonitorCommand(ctx context.Context, layout claudeMaintenanceProcess, binary *os.File, dir, release string,
	expected ops.UsageAccount, login nativeAccount, stillCurrent, authorized func() string,
) (ops.Outcome, string) {
	run, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	cmd := layout.command(run, binary, dir, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--no-session-persistence", "--system-prompt-snapshot", "off", "--safe-mode", "--restricted", "--setting-sources", "",
		"--settings", claudeMonitorSettings, "--disable-slash-commands", "--tools", "", "--disallowed-tools", "*",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--no-chrome", "--permission-mode", "dontAsk",
		"--permission-prompts", "none", "--max-turns", "1", "--max-budget-usd", "0.005", "--prompt-suggestions", "false",
		"--system-prompt", "Reply OK.", "--model", claudeMonitorModel, "--effort", "low")
	cmd.Env = append(cmd.Env, "TMPDIR="+dir, "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_SKIP_PROMPT_HISTORY=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "CLAUDE_CODE_DISABLE_OFFICIAL_MARKETPLACE_AUTOINSTALL=1",
		"CLAUDE_CODE_DISABLE_MODEL_ACCESS_FALLBACK=1", "CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK=1",
		"CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1", "CLAUDE_CODE_DISABLE_AGENT_PROGRESS_SUMMARIES=1",
		"CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1", "CLAUDE_CODE_DISABLE_CLAUDE_MDS=1", "CLAUDE_AGENT_SDK_DISABLE_BUILTIN_AGENTS=1",
		"DISABLE_COMPACT=1", "CLAUDE_CODE_MAX_RETRIES=0", "CLAUDE_CODE_NONSTREAMING_TIMEOUT_RETRIES=0", "CLAUDE_CODE_MAX_OUTPUT_TOKENS=16")
	in, err := cmd.StdinPipe()
	if err != nil {
		return ops.OutcomeFailedNotSent, "unavailable"
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return ops.OutcomeFailedNotSent, "unavailable"
	}
	if err := cmd.Start(); err != nil {
		_ = in.Close()
		_ = out.Close()
		return ops.OutcomeFailedNotSent, "unavailable"
	}
	closeOnCancel := context.AfterFunc(run, func() {
		_ = in.Close()
		_ = out.Close()
	})
	defer closeOnCancel()
	outcome, reason := claudeMonitorExchange(run, in, out, dir, release, expected, login, stillCurrent, authorized)
	_ = in.Close()
	if outcome == ops.OutcomeUnknown {
		stop()
	}
	cleanup := time.AfterFunc(time.Second, stop)
	waitErr := cmd.Wait()
	cleanup.Stop()
	endProbeGroup(cmd)
	if outcome == ops.OutcomeDelivered && (run.Err() != nil || waitErr != nil) {
		return ops.OutcomeUnknown, "unavailable"
	}
	return outcome, reason
}

type claudeMonitorInit struct {
	Capabilities []string             `json:"capabilities"`
	Account      claudeControlAccount `json:"account"`
	Version      string               `json:"claude_code_version"`
	Permission   string               `json:"current_permission_mode"`
	State        string               `json:"session_state"`
	FastMode     string               `json:"fast_mode_state"`
	Deferred     bool                 `json:"resumes_deferred_tool"`
	HooksApplied bool                 `json:"hooks_applied"`
	Work         *struct {
		Busy       bool `json:"busy"`
		Background int  `json:"background_tasks"`
		Schedules  int  `json:"session_crons"`
	} `json:"work_in_flight"`
	Models []struct {
		Value    string   `json:"value"`
		Resolved string   `json:"resolvedModel"`
		Effort   []string `json:"supportedEffortLevels"`
	} `json:"models"`
}

func (init claudeMonitorInit) supportsModel() bool {
	found := false
	for _, model := range init.Models {
		if model.Value != "haiku" {
			continue
		}
		if found || model.Resolved != claudeMonitorModel || !slices.Contains(model.Effort, "low") {
			return false
		}
		found = true
	}
	return found
}

// claudeMonitorModelActive reports that the turn would use the fixed model and
// nothing but the settings Minion passed. A Team or Enterprise account asks
// for the settings of its organization first ("pending"). Then the answer is
// applied ("ok") or, without one, the saved copy ("stale_cache"), which
// claudeOrganizationSettings has read; an empty one adds no source.
func claudeMonitorModelActive(ctx context.Context, pipe claudeControl) bool {
	for range 15 {
		active, pending := claudeMonitorSettingsActive(pipe)
		if !pending {
			return active
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(200 * time.Millisecond):
		}
	}
	return false
}

func claudeMonitorSettingsActive(pipe claudeControl) (active, pending bool) {
	var settings struct {
		Effective map[string]any `json:"effective"`
		Sources   []struct {
			Name string `json:"source"`
		} `json:"sources"`
		Managed string `json:"served_settings_state"`
		Applied struct {
			Model     string  `json:"model"`
			Provider  string  `json:"apiProvider"`
			Effort    string  `json:"effort"`
			Advisor   *string `json:"advisor"`
			Ultracode bool    `json:"ultracode"`
		} `json:"applied"`
	}
	if pipe.call(map[string]any{"subtype": "get_settings"}, &settings) != nil {
		return false, false
	}
	if settings.Managed == "pending" {
		return false, true
	}
	if !slices.Contains([]string{"ineligible", "ok", "stale_cache"}, settings.Managed) || len(settings.Sources) != 1 || settings.Sources[0].Name != "flagSettings" ||
		settings.Applied.Model != claudeMonitorModel || settings.Applied.Provider != "firstParty" ||
		settings.Applied.Effort != "low" || settings.Applied.Advisor != nil || settings.Applied.Ultracode {
		return false, false
	}
	var expected map[string]any
	return json.Unmarshal([]byte(claudeMonitorSettings), &expected) == nil && reflect.DeepEqual(settings.Effective, expected), false
}

func claudeMonitorExchange(ctx context.Context, in io.Writer, out io.Reader, dir, release string, expected ops.UsageAccount,
	login nativeAccount, stillCurrent, authorized func() string,
) (ops.Outcome, string) {
	refuse := ops.OutcomeFailedNotSent
	pipe := newClaudeControl(in, out)
	var init claudeMonitorInit
	if err := pipe.call(map[string]any{"subtype": "initialize", "sdkMcpServers": []string{}}, &init); err != nil {
		return refuse, "model_unavailable"
	}
	if err := init.Account.verify(expected, login); errors.Is(err, claudeQueryChanged) {
		return refuse, "changed"
	} else if err != nil || init.Account.SubscriptionType == "" {
		return refuse, "unavailable"
	}
	if init.Version != release || init.Permission != "dontAsk" || init.State != "idle" || init.FastMode != "off" ||
		init.Deferred || init.HooksApplied || init.Work == nil || init.Work.Busy || init.Work.Background != 0 || init.Work.Schedules != 0 ||
		!slices.Contains(init.Capabilities, "get_usage_detached_v1") {
		return refuse, "model_unavailable"
	}
	var mcp struct {
		Servers []json.RawMessage `json:"mcpServers"`
	}
	if pipe.call(map[string]any{"subtype": "mcp_status"}, &mcp) != nil || !claudeEmptyList(mcp.Servers) {
		return refuse, "model_unavailable"
	}

	var raw json.RawMessage
	var snapshot struct {
		Subscription string          `json:"subscription_type"`
		Available    bool            `json:"rate_limits_available"`
		Limits       json.RawMessage `json:"rate_limits"`
	}
	if pipe.call(map[string]any{"subtype": "get_usage", "skip_behaviors": true}, &raw) != nil ||
		jsonv2.Unmarshal(raw, &snapshot) != nil || !snapshot.Available ||
		strings.TrimSpace(snapshot.Subscription) == "" || snapshot.Limits == nil {
		return refuse, "unavailable"
	}
	if login.claudeQuotaPlan(snapshot.Subscription) != claudePlanKey(expected.Plan) {
		return refuse, "changed"
	}
	quota := claudePlanUsage{Available: true}
	if json.Unmarshal(snapshot.Limits, &quota.Limits) != nil {
		return refuse, "unavailable"
	}
	now := time.Now()
	if len(claudePlanWindows(quota, now)) > 0 {
		if reason := stillCurrent(); reason != "" {
			return refuse, reason
		}
		return refuse, "native"
	}
	if !claudeMonitorQuotaUnmeasured(snapshot.Limits, now) {
		return refuse, "unavailable"
	}
	// Only a message needs the model and its settings, not the reading above.
	if !init.supportsModel() {
		return refuse, "model_unavailable"
	}
	// Safe mode excludes disk and managed customizations before startup.
	// This local inventory also catches new bundled extensions after an
	// upgrade. Pass no paths or extensions and decline a held reload.
	var plugins struct {
		Commands []json.RawMessage `json:"commands"`
		Agents   []json.RawMessage `json:"agents"`
		Plugins  []json.RawMessage `json:"plugins"`
		MCP      []json.RawMessage `json:"mcpServers"`
		Errors   *int              `json:"error_count"`
		Held     *bool             `json:"held"`
	}
	if pipe.call(map[string]any{"subtype": "reload_plugins", "hold_on_cache_impact": true}, &plugins) != nil ||
		!claudeEmptyList(plugins.Commands) || !claudeEmptyList(plugins.Agents) ||
		!claudeEmptyList(plugins.Plugins) || !claudeEmptyList(plugins.MCP) ||
		plugins.Errors == nil || *plugins.Errors != 0 || plugins.Held == nil || *plugins.Held ||
		!claudeMonitorModelActive(ctx, pipe) {
		return refuse, "model_unavailable"
	}
	if reason := stillCurrent(); reason != "" {
		return refuse, reason
	}
	if ctx.Err() != nil {
		return refuse, "unavailable"
	}
	if reason := authorized(); reason != "" {
		return refuse, reason
	}

	// There is only one possible user frame. Once it is attempted, a
	// broken pipe or lost reply cannot establish that inference did not run.
	request := map[string]any{"type": "user", "session_id": "", "parent_tool_use_id": nil,
		"message": map[string]string{"role": "user", "content": ops.UsageMonitorPrompt}}
	if pipe.input.Encode(request) != nil || !claudeMonitorResponse(pipe, dir, release) {
		return ops.OutcomeUnknown, "unavailable"
	}
	return ops.OutcomeDelivered, ""
}

// claudeMonitorQuotaUnmeasured reports that the account has no running quota
// window, the one state a message can change. The display reader drops what it
// cannot read, so its empty answer is not enough: a window Minion knows must
// be absent, empty or over, and one it cannot read refuses. The CLI adds
// members with every other release; they do not refuse, but one that
// describes a running window or a used share counts as a measurement.
func claudeMonitorQuotaUnmeasured(raw json.RawMessage, now time.Time) bool {
	var limits claudePlanLimits
	if jsonv2.Unmarshal(raw, &limits) != nil {
		return false
	}
	atRest := func(w *claudePlanWindow) bool {
		if w.Utilization == nil || w.Reset == nil {
			return w.Utilization == nil && w.Reset == nil
		}
		if *w.Utilization < 0 || *w.Utilization > 100 {
			return false
		}
		reset, err := time.Parse(time.RFC3339Nano, *w.Reset)
		return err == nil && reset.UnixMilli() > 0 && reset.UnixMilli() <= now.UnixMilli()
	}
	for _, window := range []*claudePlanWindow{limits.Five, limits.Week, limits.Apps, limits.Opus, limits.Sonnet} {
		if window != nil && !atRest(window) {
			return false
		}
	}
	for _, window := range limits.Models {
		if window.Title == "" || ops.UsageLabel(window.Title, 64) != window.Title || !atRest(&window) {
			return false
		}
	}
	var all any
	return json.Unmarshal(raw, &all) == nil && !claudeRunningWindow(all, now, false, 0)
}

// claudeRunningWindow reports whether a decoded value holds, at any depth, a
// reset that is still to come or that cannot be read, or a used percentage
// above zero that nothing says is over: a limit under any name that may be
// running is a reason not to spend. over: the value belongs to a window whose
// reset has passed. What was paid for on top this month (extra_usage, spend)
// is no window of the subscription.
func claudeRunningWindow(value any, now time.Time, over bool, depth int) bool {
	if depth > 8 {
		return true
	}
	switch value := value.(type) {
	case []any:
		return slices.ContainsFunc(value, func(v any) bool { return claudeRunningWindow(v, now, over, depth+1) })
	case map[string]any:
		running, passed := claudeResets(value, now)
		if running {
			return true
		}
		over = over || passed
		for name, v := range value {
			if used, ok := v.(float64); ok && used > 0 && !over && claudeUsedShare(name) {
				return true
			}
			within := over || depth == 0 && (name == "extra_usage" || name == "spend")
			if window, ok := value[strings.TrimSuffix(name, "_breakdown")].(map[string]any); ok {
				// seven_day_breakdown splits the usage of seven_day.
				_, passed := claudeResets(window, now)
				within = within || passed
			}
			if claudeRunningWindow(v, now, within, depth+1) {
				return true
			}
		}
	}
	return false
}

// claudeResets reads the times an object itself names: a reset that is still
// to come or cannot be read (running), or one that has passed. What an answer
// said more than a week ago is over too, no window lasts longer.
func claudeResets(value map[string]any, now time.Time) (running, passed bool) {
	for name, v := range value {
		name = strings.ToLower(name)
		switch v := v.(type) {
		case string:
			at, err := time.Parse(time.RFC3339Nano, v)
			if strings.Contains(name, "reset") {
				running = running || err != nil || at.UnixMilli() > now.UnixMilli()
				passed = true
			} else if name == "as_of" && err == nil && now.Sub(at) > 7*24*time.Hour {
				passed = true
			}
		case float64:
			running = running || strings.Contains(name, "reset") && v != 0
		}
	}
	return running, passed
}

// claudeUsedShare: the member is a used percentage by its name.
func claudeUsedShare(name string) bool {
	switch strings.ReplaceAll(strings.ToLower(name), "_", "") {
	case "percent", "percentage", "usedpercent", "usedpercentage", "percentused", "utilization", "utilizationprecise":
		return true
	}
	return false
}

func claudeEmptyList[T any](items []T) bool { return items != nil && len(items) == 0 }

func claudeMonitorResponse(pipe claudeControl, dir, release string) bool {
	var session string
	answered := false
	for range 64 {
		if !pipe.output.Scan() {
			return false
		}
		var msg struct {
			Type       string            `json:"type"`
			Subtype    string            `json:"subtype"`
			Session    string            `json:"session_id"`
			CWD        string            `json:"cwd"`
			Model      string            `json:"model"`
			Version    string            `json:"claude_code_version"`
			Permission string            `json:"permissionMode"`
			KeySource  string            `json:"apiKeySource"`
			Tools      []string          `json:"tools"`
			MCP        []json.RawMessage `json:"mcp_servers"`
			Skills     []string          `json:"skills"`
			Plugins    []json.RawMessage `json:"plugins"`
			ParentTool *string           `json:"parent_tool_use_id"`
			Message    struct {
				Model   string `json:"model"`
				Content []struct {
					Type string `json:"type"`
				} `json:"content"`
			} `json:"message"`
			Error      bool                       `json:"is_error"`
			Turns      int                        `json:"num_turns"`
			ModelUsage map[string]json.RawMessage `json:"modelUsage"`
		}
		if json.Unmarshal(pipe.output.Bytes(), &msg) != nil {
			return false
		}
		switch msg.Type {
		case "system":
			switch msg.Subtype {
			case "ui_invalidate", "thinking_tokens", "session_state_changed":
				continue
			case "init":
				if session != "" || !nativeConversationID(msg.Session) || msg.Model != claudeMonitorModel || msg.CWD != dir ||
					msg.Version != release || msg.Permission != "dontAsk" || msg.KeySource != "none" ||
					!claudeEmptyList(msg.Tools) || !claudeEmptyList(msg.MCP) ||
					!claudeEmptyList(msg.Skills) || !claudeEmptyList(msg.Plugins) {
					return false
				}
				session = msg.Session
			default:
				return false
			}
		case "assistant":
			if session == "" || msg.Session != session || msg.ParentTool != nil || msg.Message.Model != claudeMonitorModel {
				return false
			}
			for _, block := range msg.Message.Content {
				switch block.Type {
				case "text":
					answered = true
				case "thinking", "redacted_thinking":
				default:
					return false
				}
			}
		case "rate_limit_event":
			if session == "" || msg.Session != session {
				return false
			}
		case "result":
			return session != "" && answered && msg.Session == session && msg.Subtype == "success" && !msg.Error &&
				msg.Turns == 1 && len(msg.ModelUsage) == 1 && msg.ModelUsage[claudeMonitorModel] != nil
		default:
			return false
		}
	}
	return false
}
