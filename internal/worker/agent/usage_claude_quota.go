package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// A structured Claude usage query is a protocol control exchange. No user
// message is written, even for an old or incompatible CLI. The probe reads
// neither credentials nor transcripts. It accepts only the native account
// already observed for a live profile in this enrollment.
const (
	claudeQueryUnavailable = nativeQueryError("unavailable")
	claudeQueryUnsupported = nativeQueryError("unsupported")
	claudeQueryChanged     = nativeQueryError("account_changed")
)

type nativeQueryError string

func (e nativeQueryError) Error() string { return string(e) }

// Advertise only live subscription profiles. An ambient daemon login by
// itself cannot authorize an account query.
func markClaudeReaders(accounts []ops.UsageAccount, profiles usageAccountProfiles, now time.Time) {
	if runtime.GOOS != "linux" {
		return
	}
	available := map[string]bool{}
	for key, b := range profiles {
		if key.harness == "claude" && b.account.AuthMode == "subscription" && b.account.Provider == "Anthropic" &&
			b.account.NativeLabel != "" && b.current(key, now) {
			available[b.account.ID] = true
		}
	}
	for i, a := range accounts {
		if a.Provider == "Anthropic" && a.AuthMode == "subscription" && a.Source == "native-account" && available[a.ID] {
			accounts[i].Source = "claude-account"
		}
	}
}

func (c *usageInventoryCache) claudeLimits(ctx context.Context, grant, accountID string) (ops.UsageAccount, error) {
	empty := ops.UsageAccount{}
	if runtime.GOOS != "linux" || c.activeProfiles == nil {
		return empty, nativeFailure{"unsupported", 0}
	}
	profiles := c.profileAccounts(grant)
	active, _ := c.activeProfiles(ctx)
	for _, p := range active {
		key := usageAccountProfile{"claude", p.Dir}
		b, ok := profiles[key]
		if !ok || b.account.ID != accountID || b.account.Provider != "Anthropic" || b.account.AuthMode != "subscription" ||
			b.home != p.Home || b.processHome != p.processHome || p.Ambiguous || !b.current(key, time.Now()) {
			continue
		}
		a, err := probeClaudeLimits(ctx, p, b.account)
		if err != nil {
			var code nativeQueryError
			if errors.As(err, &code) {
				return empty, nativeFailure{string(code), 0}
			}
			return empty, nativeFailure{"unavailable", 0}
		}
		// The profile can be switched, the pane closed or the inventory
		// replaced while the CLI was waiting for its account data.
		current, _ := c.activeProfiles(ctx)
		after, ok := c.profileAccounts(grant)[key]
		if ctx.Err() != nil || !ok || after.account.ID != accountID || after.home != b.home || after.processHome != b.processHome ||
			!strings.EqualFold(b.account.NativeLabel, after.account.NativeLabel) || claudePlanKey(after.account.Plan) != claudePlanKey(b.account.Plan) ||
			!slices.Contains(current, p) || !claudeQuotaGeneration(key, b, after, time.Now()) {
			return empty, nativeFailure{"account_changed", 0}
		}
		return a, nil
	}
	return empty, nativeFailure{"account_changed", 0}
}

// A CLI can update its own bookkeeping in .claude.json during startup.
// The independent login checks around the read verify its selected account.
// Do not carry data across a replaced credential or a stale inventory.
func claudeQuotaGeneration(key usageAccountProfile, before, after usageProfileAccount, now time.Time) bool {
	evidence := profileFiles(key, before.home)
	matches := func(b usageProfileAccount) bool {
		if !evidence.valid || !b.files.valid || b.ambient || b.account.ObservedAt <= 0 || b.account.ObservedAt > now.UnixMilli() ||
			now.Sub(time.UnixMilli(b.account.ObservedAt)) >= usageProfileMaxAge {
			return false
		}
		expected := b.files
		if expected.first != nil {
			// The login digest, profile, plan and native email were
			// rechecked. Only the CLI metadata file may have changed.
			expected.second = evidence.second
		}
		return expected.matches(evidence)
	}
	return matches(before) && matches(after)
}

// Initialization can use a display title such as "Claude Max" while
// auth status and get_usage return "max". Only fold known plan names.
// In particular, an arbitrary suffix must not mask a change of tier.
func claudePlanKey(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	switch name {
	case "claude pro", "claude max", "claude team", "claude enterprise":
		return strings.TrimPrefix(name, "claude ")
	}
	return name
}

func claudeQuotaLogin(ctx context.Context, p ClaudeUsageProfile, expected ops.UsageAccount) (nativeAccount, error) {
	if p.Ambiguous || !filepath.IsAbs(p.Dir) || expected.NativeLabel == "" || expected.Provider != "Anthropic" || expected.AuthMode != "subscription" {
		return nativeAccount{}, claudeQueryUnsupported
	}
	n, ok := readClaudeAuth(ctx, p.Dir, &p)
	if !ok || n.LoggedIn == nil {
		return nativeAccount{}, claudeQueryUnavailable
	}
	if !*n.LoggedIn || n.AuthMethod != "claude.ai" || n.APIProvider != "" && n.APIProvider != "firstParty" {
		return nativeAccount{}, claudeQueryChanged
	}
	a, ok := subscriptionAccount("Anthropic", n, time.Now().UnixMilli())
	if !ok || a.ID != expected.ID || !strings.EqualFold(a.NativeLabel, expected.NativeLabel) || claudePlanKey(a.Plan) != claudePlanKey(expected.Plan) {
		return nativeAccount{}, claudeQueryChanged
	}
	return n, nil
}

func probeClaudeLimits(ctx context.Context, p ClaudeUsageProfile, expected ops.UsageAccount) (ops.UsageAccount, error) {
	var empty ops.UsageAccount
	home := p.processHome
	if p.Home != "" {
		home = p.Home
	}
	if !filepath.IsAbs(home) {
		return empty, claudeQueryUnsupported
	}
	login, err := claudeQuotaLogin(ctx, p, expected)
	if err != nil {
		return empty, err
	}
	child, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd, err := nativeCommand(child, "claude", "-p", "--input-format", "stream-json", "--output-format", "stream-json",
		"--verbose", "--no-session-persistence", "--setting-sources", "", "--settings", `{"disableAllHooks":true,"disableAllMonitors":true}`,
		"--tools", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`)
	if err != nil {
		return empty, claudeQueryUnavailable
	}
	dir, err := os.MkdirTemp("", "minion-usage-")
	if err != nil {
		return empty, claudeQueryUnavailable
	}
	defer func() { _ = os.RemoveAll(dir) }()
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "DISABLE_AUTOUPDATER=1",
		"CLAUDE_CODE_SKIP_PROMPT_HISTORY=1", "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1"}
	if p.Home == "" {
		cmd.Env = append(cmd.Env, "CLAUDE_CONFIG_DIR="+p.Dir)
	}
	probeInGroup(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return empty, claudeQueryUnavailable
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return empty, claudeQueryUnavailable
	}
	if err := cmd.Start(); err != nil {
		return empty, claudeQueryUnavailable
	}
	a, err := claudeQuotaExchange(in, out, expected, login)
	_ = in.Close()
	// EOF normally terminates the native reader. Bound a failed cleanup
	// to this command and its helper processes.
	cleanup := time.AfterFunc(time.Second, cancel)
	waitErr := cmd.Wait()
	cleanup.Stop()
	endProbeGroup(cmd)
	if err != nil {
		return empty, err
	}
	if child.Err() != nil || waitErr != nil {
		return empty, claudeQueryUnavailable
	}
	if _, err := claudeQuotaLogin(ctx, p, expected); err != nil {
		return empty, err
	}
	return a, nil
}

// The CLI emits notifications interleaved with control responses. Refuse
// requests for work instead of answering them. Only decode the projected
// fields used for the identity and quota checks, with a total input bound.
func claudeQuotaExchange(in io.Writer, out io.Reader, expected ops.UsageAccount, login nativeAccount) (ops.UsageAccount, error) {
	var empty ops.UsageAccount
	scan := bufio.NewScanner(io.LimitReader(out, 1<<20))
	scan.Buffer(make([]byte, 16<<10), 512<<10)
	write := json.NewEncoder(in)
	call := func(request map[string]any, response any) error {
		id := ops.NewUUIDv7()
		if err := write.Encode(map[string]any{"type": "control_request", "request_id": id, "request": request}); err != nil {
			return claudeQueryUnavailable
		}
		for range 32 {
			if !scan.Scan() {
				return claudeQueryUnavailable
			}
			var msg struct {
				Type     string `json:"type"`
				Response struct {
					ID      string          `json:"request_id"`
					Subtype string          `json:"subtype"`
					Result  json.RawMessage `json:"response"`
				} `json:"response"`
			}
			if err := json.Unmarshal(scan.Bytes(), &msg); err != nil {
				return claudeQueryUnavailable
			}
			if msg.Type == "system" {
				continue
			}
			if msg.Type != "control_response" || msg.Response.ID != id || msg.Response.Subtype != "success" ||
				json.Unmarshal(msg.Response.Result, response) != nil {
				return claudeQueryUnavailable
			}
			return nil
		}
		return claudeQueryUnavailable
	}
	var init struct {
		Capabilities []string `json:"capabilities"`
		Account      struct {
			nativeAccount
			TokenSource string `json:"tokenSource"`
		} `json:"account"`
		Deferred bool `json:"resumes_deferred_tool"`
	}
	if err := call(map[string]any{"subtype": "initialize", "hooks": map[string]any{}, "sdkMcpServers": []string{}}, &init); err != nil {
		return empty, err
	}
	if !slices.Contains(init.Capabilities, "get_usage_detached_v1") || init.Deferred {
		return empty, claudeQueryUnsupported
	}
	if init.Account.APIProvider != "firstParty" || init.Account.Email == "" ||
		!strings.EqualFold(nativeEmail(init.Account.Email), expected.NativeLabel) ||
		init.Account.APIKeySource != "" && init.Account.APIKeySource != "none" ||
		init.Account.AuthMethod != "" && init.Account.AuthMethod != "claude.ai" ||
		init.Account.LoggedIn != nil && !*init.Account.LoggedIn ||
		init.Account.TokenSource != "" && init.Account.TokenSource != "claude.ai" && init.Account.TokenSource != "oauth" ||
		init.Account.Endpoint != "" && init.Account.Endpoint != "https://api.anthropic.com" ||
		init.Account.AccountID != "" && init.Account.AccountID != login.AccountID ||
		init.Account.OrgID != "" && init.Account.OrgID != login.OrgID ||
		init.Account.SubscriptionType != "" && expected.Plan != "" && claudePlanKey(init.Account.SubscriptionType) != claudePlanKey(expected.Plan) {
		return empty, claudeQueryChanged
	}
	var data claudePlanUsage
	if err := call(map[string]any{"subtype": "get_usage", "skip_behaviors": true}, &data); err != nil {
		return empty, err
	}
	if !data.Available || strings.TrimSpace(data.Subscription) == "" {
		return empty, claudeQueryUnavailable
	}
	if expected.Plan != "" && claudePlanKey(data.Subscription) != claudePlanKey(expected.Plan) ||
		init.Account.SubscriptionType != "" && claudePlanKey(init.Account.SubscriptionType) != claudePlanKey(data.Subscription) {
		return empty, claudeQueryChanged
	}
	now := time.Now()
	expected.Windows = claudePlanWindows(data, now)
	if len(expected.Windows) == 0 {
		return empty, claudeQueryUnavailable
	}
	expected.ObservedAt = now.UnixMilli()
	expected.Source = "claude-usage"
	expected.SourceSessionID = ""
	expected.TimeSource = "worker_measured"
	return expected, nil
}

type claudePlanWindow struct {
	Utilization *float64 `json:"utilization"`
	Reset       *string  `json:"resets_at"`
	Title       string   `json:"display_name"`
}

type claudePlanUsage struct {
	Subscription string `json:"subscription_type"`
	Available    bool   `json:"rate_limits_available"`
	Limits       struct {
		Five   *claudePlanWindow  `json:"five_hour"`
		Week   *claudePlanWindow  `json:"seven_day"`
		Apps   *claudePlanWindow  `json:"seven_day_oauth_apps"`
		Opus   *claudePlanWindow  `json:"seven_day_opus"`
		Sonnet *claudePlanWindow  `json:"seven_day_sonnet"`
		Models []claudePlanWindow `json:"model_scoped"`
	} `json:"rate_limits"`
}

func claudePlanWindows(data claudePlanUsage, now time.Time) []ops.UsageWindow {
	if !data.Available {
		return nil
	}
	var result []ops.UsageWindow
	appendWindow := func(label string, hours int, w *claudePlanWindow) {
		if w == nil || w.Utilization == nil || *w.Utilization < 0 || *w.Utilization > 100 || len(result) >= 32 {
			return
		}
		row := ops.UsageWindow{Scope: label, Period: "rolling", UsedPercent: w.Utilization}
		if w.Reset != nil {
			reset, err := time.Parse(time.RFC3339Nano, *w.Reset)
			if err != nil || reset.UnixMilli() <= now.UnixMilli() {
				return
			}
			row.ResetsAt = new(reset.UnixMilli())
		}
		if hours > 0 {
			row.DurationMS = new((time.Duration(hours) * time.Hour).Milliseconds())
		}
		result = append(result, row)
	}
	v := data.Limits
	appendWindow("general", 5, v.Five)
	appendWindow("general", 168, v.Week)
	appendWindow("seven_day_oauth_apps", 168, v.Apps)
	appendWindow("seven_day_opus", 168, v.Opus)
	appendWindow("seven_day_sonnet", 168, v.Sonnet)
	for i := range v.Models {
		name := v.Models[i].Title
		if name == "" || ops.UsageLabel(name, 64) != name {
			continue
		}
		appendWindow("model "+name, 168, &v.Models[i])
	}
	return ops.MergeUsageWindows(now, result)
}
