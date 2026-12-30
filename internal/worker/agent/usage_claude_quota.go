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
	readers := slices.DeleteFunc(slices.Clone(active), func(p ClaudeUsageProfile) bool {
		return profiles[usageAccountProfile{"claude", p.Dir}].account.ID != accountID
	})
	// Several profiles can hold the same account. One whose login expired or
	// that cannot be read now does not hide the others. One that hangs can
	// still take most of a lease: the next lease begins with the reader that
	// answered, or else with the one after this lease's first.
	c.mu.Lock()
	first := c.claudeReader[accountID]
	c.mu.Unlock()
	start := max(0, slices.IndexFunc(readers, func(p ClaudeUsageProfile) bool { return p.Dir == first }))
	beginWith := func(i int) {
		if len(readers) < 2 {
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.claudeReader == nil {
			c.claudeReader = map[string]string{}
		}
		c.claudeReader[accountID] = readers[i%len(readers)].Dir
	}
	var failed error
	for i := range readers {
		p := readers[(start+i)%len(readers)]
		a, tried, err := c.claudeProfileLimits(ctx, grant, accountID, p, profiles, i+1 < len(readers))
		if !tried {
			continue
		}
		if err == nil {
			beginWith(start + i)
			return a, nil
		}
		var failure nativeFailure
		if failed == nil || ctx.Err() != nil || errors.As(err, &failure) && failure.status == "unavailable" {
			failed = err
		}
		if ctx.Err() != nil {
			break
		}
	}
	beginWith(start + 1)
	if failed != nil {
		return empty, failed
	}
	// A scan can temporarily miss a pane or return an expired binding.
	// Neither identifies a replacement account.
	return empty, nativeFailure{"unavailable", 0}
}

// claudeLoginShare bounds the first login check of a profile while another
// one waits for its turn in the same lease (eight seconds). The check reads
// local files; one that takes longer hangs.
const claudeLoginShare = 3 * time.Second

// claudeProfileLimits reads the limits through one profile. tried is false
// when the profile is not verified as one of this account. othersWait: more
// profiles of the account can be tried after this one.
func (c *usageInventoryCache) claudeProfileLimits(ctx context.Context, grant, accountID string, p ClaudeUsageProfile,
	profiles usageAccountProfiles, othersWait bool) (account ops.UsageAccount, tried bool, err error) {
	empty := ops.UsageAccount{}
	fail := func(status string) (ops.UsageAccount, bool, error) { return empty, true, nativeFailure{status, 0} }
	key := usageAccountProfile{"claude", p.Dir}
	b, ok := profiles[key]
	if !ok || b.account.ID != accountID || b.account.Provider != "Anthropic" || b.account.AuthMode != "subscription" ||
		b.home != p.Home || b.processHome != p.processHome || p.Ambiguous {
		return empty, false, nil
	}
	home := p.processHome
	if p.Home != "" {
		home = p.Home
	}
	if !filepath.IsAbs(home) {
		return fail("unsupported")
	}
	evidence := profileFiles(key, b.home)
	// A later lease can prove the new generation of a known exact
	// profile. Keep the new proof local to this query until a normal
	// inventory scan can independently attribute it to the session.
	if b.files.first != nil && evidence.first != nil {
		b.files.first = evidence.first
	}
	if ctx.Err() != nil || !b.claudeQuotaEvidence(evidence, time.Now()) {
		return empty, false, nil
	}
	stillCurrent := func() bool {
		return ctx.Err() == nil && b.claudeQuotaEvidence(profileFiles(key, b.home), time.Now())
	}
	share, done := ctx, func() {}
	if othersWait {
		share, done = context.WithTimeout(ctx, claudeLoginShare)
	}
	login, err := claudeQuotaLogin(share, p, b.account)
	done()
	if !stillCurrent() {
		return fail("unavailable")
	}
	if err != nil {
		return empty, true, claudeQuotaFailure(err)
	}
	a, err := probeClaudeLimits(ctx, p, home, b.account, login, stillCurrent)
	if !stillCurrent() {
		return fail("unavailable")
	}
	if err != nil {
		return empty, true, claudeQuotaFailure(err)
	}
	_, err = claudeQuotaLogin(ctx, p, b.account)
	if !stillCurrent() {
		return fail("unavailable")
	}
	if err != nil {
		return empty, true, claudeQuotaFailure(err)
	}
	// The profile can be switched, the pane closed or the inventory
	// replaced while the CLI was waiting for its account data.
	current, _ := c.activeProfiles(ctx)
	after, ok := c.profileAccounts(grant)[key]
	if ctx.Err() != nil || !ok || !slices.Contains(current, p) {
		return fail("unavailable")
	}
	if after.account.ID != accountID || after.home != b.home || after.processHome != b.processHome ||
		!strings.EqualFold(b.account.NativeLabel, after.account.NativeLabel) || claudePlanKey(after.account.Plan) != claudePlanKey(b.account.Plan) {
		return fail("account_changed")
	}
	if !stillCurrent() {
		return fail("unavailable")
	}
	return a, true, nil
}

func claudeQuotaFailure(err error) nativeFailure {
	var code nativeQueryError
	if errors.As(err, &code) {
		return nativeFailure{string(code), 0}
	}
	return nativeFailure{"unavailable", 0}
}

// Only the detached reader verifies the native login both before and after
// the query. If the credential generation is pinned, it can tolerate startup
// bookkeeping in .claude.json. Ordinary session attribution remains strict.
func (b usageProfileAccount) claudeQuotaEvidence(evidence profileIdentityFiles, now time.Time) bool {
	if !evidence.valid || !b.files.valid || b.ambient || b.account.ObservedAt <= 0 ||
		b.account.ObservedAt > now.UnixMilli() || now.Sub(time.UnixMilli(b.account.ObservedAt)) >= usageProfileMaxAge {
		return false
	}
	expected := b.files
	if expected.first != nil {
		expected.second = evidence.second
	}
	return expected.matches(evidence)
}

// Initialization can use a display title such as "Claude Max" while
// auth status and get_usage return "max". Only fold known plan names.
// In particular, an arbitrary suffix must not mask a change of tier.
func claudePlanKey(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	switch name {
	case "claude pro", "claude max", "claude team", "claude enterprise", "claude ultra":
		return strings.TrimPrefix(name, "claude ")
	}
	return name
}

// Claude Code calls Max 20x "Claude Ultra" during initialization but
// returns "max" from auth status and get_usage. Only a verified native
// Max 20x login can interpret a generic Max response as Ultra.
func (n nativeAccount) claudeQuotaPlan(value string) string {
	key := claudePlanKey(value)
	if key == "max" && n.PlanTier == "max_20x" && claudePlanKey(n.SubscriptionType) == "max" {
		return "ultra"
	}
	return key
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
	if !ok || a.NativeLabel == "" || expected.Plan != "" && a.Plan == "" {
		return nativeAccount{}, claudeQueryUnavailable
	}
	if a.ID != expected.ID || !strings.EqualFold(a.NativeLabel, expected.NativeLabel) || claudePlanKey(a.Plan) != claudePlanKey(expected.Plan) {
		return nativeAccount{}, claudeQueryChanged
	}
	return n, nil
}

func probeClaudeLimits(ctx context.Context, p ClaudeUsageProfile, home string, expected ops.UsageAccount, login nativeAccount, stillCurrent func() bool) (ops.UsageAccount, error) {
	var empty ops.UsageAccount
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
	a, err := claudeQuotaExchange(in, out, expected, login, stillCurrent)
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
	return a, nil
}

// Claude interleaves UI notifications with control responses. The caller
// bounds and projects every exchange and never answers tool requests.
type claudeControl struct {
	input  *json.Encoder
	output *bufio.Scanner
}

func newClaudeControl(in io.Writer, out io.Reader) claudeControl {
	scan := bufio.NewScanner(io.LimitReader(out, 1<<20))
	scan.Buffer(make([]byte, 16<<10), 512<<10)
	return claudeControl{json.NewEncoder(in), scan}
}

func (p claudeControl) call(request map[string]any, response any) error {
	id := ops.NewUUIDv7()
	if err := p.input.Encode(map[string]any{"type": "control_request", "request_id": id, "request": request}); err != nil {
		return claudeQueryUnavailable
	}
	for range 32 {
		if !p.output.Scan() {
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
		if err := json.Unmarshal(p.output.Bytes(), &msg); err != nil {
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

type claudeControlAccount struct {
	nativeAccount
	TokenSource string `json:"tokenSource"`
}

func (a claudeControlAccount) verify(expected ops.UsageAccount, login nativeAccount) error {
	if a.APIProvider == "" || nativeEmail(a.Email) == "" {
		return claudeQueryUnavailable
	}
	if a.APIProvider != "firstParty" || !strings.EqualFold(nativeEmail(a.Email), expected.NativeLabel) ||
		a.APIKeySource != "" && a.APIKeySource != "none" ||
		a.AuthMethod != "" && a.AuthMethod != "claude.ai" ||
		a.LoggedIn != nil && !*a.LoggedIn ||
		a.TokenSource != "" && a.TokenSource != "claude.ai" && a.TokenSource != "oauth" ||
		a.Endpoint != "" && a.Endpoint != "https://api.anthropic.com" ||
		a.AccountID != "" && a.AccountID != login.AccountID ||
		a.OrgID != "" && a.OrgID != login.OrgID ||
		a.PlanTier != "" && a.PlanTier != login.PlanTier ||
		a.SubscriptionType != "" && expected.Plan != "" && login.claudeQuotaPlan(a.SubscriptionType) != claudePlanKey(expected.Plan) {
		return claudeQueryChanged
	}
	return nil
}

func claudeQuotaExchange(in io.Writer, out io.Reader, expected ops.UsageAccount, login nativeAccount, stillCurrent func() bool) (ops.UsageAccount, error) {
	var empty ops.UsageAccount
	call := newClaudeControl(in, out).call
	var init struct {
		Capabilities []string             `json:"capabilities"`
		Account      claudeControlAccount `json:"account"`
		Deferred     bool                 `json:"resumes_deferred_tool"`
	}
	if err := call(map[string]any{"subtype": "initialize", "hooks": map[string]any{}, "sdkMcpServers": []string{}}, &init); err != nil {
		return empty, err
	}
	if !slices.Contains(init.Capabilities, "get_usage_detached_v1") || init.Deferred {
		return empty, claudeQueryUnsupported
	}
	if err := init.Account.verify(expected, login); err != nil {
		return empty, err
	}
	titlePlan := login.claudeQuotaPlan(init.Account.SubscriptionType)
	if stillCurrent != nil && !stillCurrent() {
		return empty, claudeQueryUnavailable
	}
	var data claudePlanUsage
	if err := call(map[string]any{"subtype": "get_usage", "skip_behaviors": true}, &data); err != nil {
		return empty, err
	}
	if !data.Available || strings.TrimSpace(data.Subscription) == "" {
		return empty, claudeQueryUnavailable
	}
	quotaPlan := login.claudeQuotaPlan(data.Subscription)
	if expected.Plan != "" && quotaPlan != claudePlanKey(expected.Plan) ||
		init.Account.SubscriptionType != "" && titlePlan != quotaPlan {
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

type claudePlanLimits struct {
	Five   *claudePlanWindow  `json:"five_hour"`
	Week   *claudePlanWindow  `json:"seven_day"`
	Apps   *claudePlanWindow  `json:"seven_day_oauth_apps"`
	Opus   *claudePlanWindow  `json:"seven_day_opus"`
	Sonnet *claudePlanWindow  `json:"seven_day_sonnet"`
	Models []claudePlanWindow `json:"model_scoped"`
	// Breakdown carries the time of the provider's answer. Claude Code keeps
	// one whole answer for about a minute and returns it again.
	Breakdown *struct {
		AsOf string `json:"as_of"`
	} `json:"seven_day_breakdown"`
}

// claudeAnswerKept is longer than Claude Code returns its copy of an answer
// (about a minute).
const claudeAnswerKept = 2 * time.Minute

// measuredAt is when the provider answered, zero when the reply does not say
// so. A date that cannot be right (still to come: the clocks disagree) is
// replaced by the earliest time the answer can be from, never by now: that
// would make an old copy look newer than a reading with a good date.
func (l claudePlanLimits) measuredAt(now time.Time) int64 {
	if l.Breakdown == nil || l.Breakdown.AsOf == "" {
		return 0
	}
	at, err := time.Parse(time.RFC3339Nano, l.Breakdown.AsOf)
	if err != nil || at.UnixMilli() <= 0 || at.After(now) {
		return now.Add(-claudeAnswerKept).UnixMilli()
	}
	return at.UnixMilli()
}

type claudePlanUsage struct {
	Subscription string           `json:"subscription_type"`
	Available    bool             `json:"rate_limits_available"`
	Limits       claudePlanLimits `json:"rate_limits"`
}

func claudePlanWindows(data claudePlanUsage, now time.Time) []ops.UsageWindow {
	if !data.Available {
		return nil
	}
	var result []ops.UsageWindow
	measured := data.Limits.measuredAt(now)
	appendWindow := func(label string, hours int, w *claudePlanWindow) {
		if w == nil || w.Utilization == nil || *w.Utilization < 0 || *w.Utilization > 100 || len(result) >= 32 {
			return
		}
		row := ops.UsageWindow{Scope: label, Period: "rolling", UsedPercent: w.Utilization, MeasuredAt: measured}
		if w.Reset != nil {
			reset, err := time.Parse(time.RFC3339Nano, *w.Reset)
			if err != nil || reset.UnixMilli() <= now.UnixMilli() {
				return
			}
			row.ResetsAt = new(reset.UnixMilli())
		}
		if hours > 0 {
			row.DurationMS = new((time.Duration(hours) * time.Hour).Milliseconds())
			if row.ResetsAt != nil && measured > 0 {
				if began := *row.ResetsAt - *row.DurationMS; began > measured {
					// The date belongs to an earlier cycle: like one that
					// cannot be right.
					row.MeasuredAt = max(min(began, now.UnixMilli()), now.Add(-claudeAnswerKept).UnixMilli())
				}
			}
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
