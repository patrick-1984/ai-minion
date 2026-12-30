package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// A scripted duplex stream checks the precise two control requests before
// it replies. There is deliberately no command to generate a model turn.
type quotaTestStream struct {
	bytes.Buffer
	init, usage any
	calls       int
	wrongID     bool
}

func (s *quotaTestStream) Write(p []byte) (int, error) {
	var msg struct {
		Type    string         `json:"type"`
		ID      string         `json:"request_id"`
		Payload map[string]any `json:"request"`
	}
	if json.Unmarshal(p, &msg) != nil || msg.Type != "control_request" || !ops.ValidUUIDv7(msg.ID) {
		return 0, errors.New("unexpected input")
	}
	var data any
	switch s.calls {
	case 0:
		if msg.Payload["subtype"] != "initialize" || len(msg.Payload) != 3 {
			return 0, errors.New("invalid initialization")
		}
		data = s.init
	case 1:
		if msg.Payload["subtype"] != "get_usage" || msg.Payload["skip_behaviors"] != true || len(msg.Payload) != 2 {
			return 0, errors.New("not a quota-only request")
		}
		data = s.usage
	default:
		return 0, errors.New("too many requests")
	}
	s.calls++
	if s.wrongID {
		msg.ID = "wrong"
	}
	s.WriteString("{\"type\":\"system\",\"unused\":\"opaque-marker\"}\n")
	res := map[string]any{"type": "control_response", "response": map[string]any{"request_id": msg.ID, "subtype": "success", "response": data}}
	if err := json.NewEncoder(&s.Buffer).Encode(res); err != nil {
		return 0, err
	}
	return len(p), nil
}

func TestClaudeQuotaMatchesNativePlanNames(t *testing.T) {
	for _, plan := range []string{"Pro", "Max", "Team", "Enterprise"} {
		if claudePlanKey("Claude "+plan) != strings.ToLower(plan) || claudePlanKey(plan) != strings.ToLower(plan) {
			t.Errorf("different plan spelling for %s", plan)
		}
	}
	for _, name := range []string{"Claude Pro", "Claude Max Trial", "ClaudeMax", "Max Team", "Claude Claude Max", "Claude API"} {
		if claudePlanKey(name) == "max" {
			t.Errorf("plan %q was confused with Max", name)
		}
	}
}

func TestClaudeQuotaControlExchange(t *testing.T) {
	const email = "sample@example.invalid"
	account := ops.UsageAccount{Provider: "Anthropic", NativeLabel: email, ID: ops.UsageID("account"), AuthMode: "subscription", Plan: "max"}
	for _, mode := range []string{"normal", "display-plan", "wrong-display-plan", "unknown-display-plan", "org-changed", "id-changed", "plan-changed", "null-plan", "wrong-token", "other-account", "no-capability", "api", "wrong-response", "unavailable", "no-limit", "deferred", "expired"} {
		t.Run(mode, func(t *testing.T) {
			identity := map[string]any{"email": email, "apiProvider": "firstParty", "subscriptionType": "max", "tokenSource": "claude.ai"}
			init := map[string]any{"capabilities": []string{"get_usage_detached_v1"}, "account": identity, "metadata": "opaque-marker"}
			future := time.Now().Add(37 * time.Hour)
			limits := map[string]any{
				"five_hour":        map[string]any{"utilization": 0, "resets_at": nil},
				"seven_day":        map[string]any{"utilization": 100, "utilization_precise": 98.99, "resets_at": future.UTC().Format(time.RFC3339Nano)},
				"seven_day_opus":   map[string]any{"utilization": 54.1, "resets_at": nil},
				"seven_day_sonnet": map[string]any{"utilization": nil, "resets_at": nil},
				"extra_usage":      map[string]any{"is_enabled": true, "utilization": 14, "currency": "opaque-marker"},
				"model_scoped":     []map[string]any{{"display_name": "Example", "utilization": 15, "resets_at": nil}, {"display_name": "Bad\nname", "utilization": 91}},
			}
			usage := map[string]any{"rate_limits_available": true, "subscription_type": "max", "rate_limits": limits, "behaviors": nil,
				"session": map[string]any{"unknown": "opaque-marker"}}
			want := 2
			var cause error
			switch mode {
			case "display-plan":
				identity["subscriptionType"] = "Claude Max"
				identity["apiKeySource"] = "none"
				delete(identity, "tokenSource")
			case "wrong-display-plan":
				identity["subscriptionType"] = "Claude Pro"
				cause, want = claudeQueryChanged, 1
			case "unknown-display-plan":
				identity["subscriptionType"] = "Claude Max Trial"
				cause, want = claudeQueryChanged, 1
			case "org-changed":
				identity["orgId"] = "other"
				cause, want = claudeQueryChanged, 1
			case "id-changed":
				identity["accountId"] = "other"
				cause, want = claudeQueryChanged, 1
			case "wrong-token":
				identity["tokenSource"] = "none"
				cause, want = claudeQueryChanged, 1
			case "plan-changed":
				usage["subscription_type"] = "pro"
				cause = claudeQueryChanged
			case "null-plan":
				usage["subscription_type"] = nil
				cause = claudeQueryUnavailable
			case "other-account":
				identity["email"] = "different@example.invalid"
				cause = claudeQueryChanged
				want = 1
			case "no-capability":
				init["capabilities"] = []string{}
				cause = claudeQueryUnsupported
				want = 1
			case "api":
				identity["apiProvider"] = "gateway"
				cause = claudeQueryChanged
				want = 1
			case "deferred":
				init["resumes_deferred_tool"] = true
				cause = claudeQueryUnsupported
				want = 1
			case "wrong-response":
				cause = claudeQueryUnavailable
				want = 1
			case "unavailable":
				usage["rate_limits_available"] = false
				cause = claudeQueryUnavailable
			case "no-limit":
				usage["rate_limits"] = nil
				cause = claudeQueryUnavailable
			case "expired":
				usage["rate_limits"] = map[string]any{"five_hour": map[string]any{"utilization": 22, "resets_at": "2020-01-01T10:00:00Z"},
					"seven_day": map[string]any{"utilization": 0, "resets_at": "invalid"}}
				cause = claudeQueryUnavailable
			}
			s := &quotaTestStream{init: init, usage: usage, wrongID: mode == "wrong-response"}
			a, err := claudeQuotaExchange(s, s, account, nativeAccount{AccountID: "original", OrgID: "expected"}, nil)
			if !errors.Is(err, cause) || s.calls != want {
				t.Fatalf("calls=%d, error=%v", s.calls, err)
			}
			if cause != nil {
				if a.ID != "" || len(a.Windows) != 0 {
					t.Fatal("unverified account produced a reading")
				}
				return
			}
			body, _ := json.Marshal(a)
			if a.ID != account.ID || a.Source != "claude-usage" || len(a.Windows) != 4 || strings.Contains(string(body), "opaque-marker") {
				t.Fatalf("unexpected projection %d, source %q", len(a.Windows), a.Source)
			}
			model := a.Windows[2]
			if model.Scope != "model Example" || model.DurationMS == nil || *model.DurationMS != (7*24*time.Hour).Milliseconds() {
				t.Fatal("model-scoped usage lost its weekly window")
			}
			first, second := a.Windows[0], a.Windows[1]
			if first.UsedPercent == nil || *first.UsedPercent != 0 || first.ResetsAt != nil || first.Pace(time.Now()) != "unknown" ||
				second.UsedPercent == nil || *second.UsedPercent != 100 || second.ResetsAt == nil || *second.ResetsAt != future.UnixMilli() {
				t.Fatal("lost real zero, unknown reset or hard exhaustion")
			}
			for _, w := range a.Windows {
				if w.MeasuredAt != 0 {
					t.Fatalf("a reply without a date was dated: %+v", w)
				}
			}
			if err := (ops.UsageReport{Version: ops.UsageVersion, ObservedAt: a.ObservedAt, Accounts: []ops.UsageAccount{a}}).Check(time.Now()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Claude Code answers from a copy of up to about a minute. The provider's own
// date tells how old the amounts are, whichever clock the Worker has.
func TestClaudeQuotaCarriesTheProviderDate(t *testing.T) {
	now := time.UnixMilli(1798650000000)
	reset := now.Add(time.Hour).UTC().Format(time.RFC3339Nano)
	for name, c := range map[string]struct {
		asOf string
		want int64
	}{
		"fresh":                  {now.Add(-60 * time.Millisecond).UTC().Format(time.RFC3339Nano), now.UnixMilli() - 60},
		"from the reader's copy": {now.Add(-55 * time.Second).UTC().Format(time.RFC3339Nano), now.UnixMilli() - 55000},
		"hours old":              {now.Add(-3 * time.Hour).UTC().Format(time.RFC3339Nano), now.UnixMilli() - 3*time.Hour.Milliseconds()},
		"Worker clock behind":    {now.Add(4 * time.Second).UTC().Format(time.RFC3339Nano), now.Add(-claudeAnswerKept).UnixMilli()},
		"clocks disagree":        {now.Add(5 * time.Minute).UTC().Format(time.RFC3339Nano), now.Add(-claudeAnswerKept).UnixMilli()},
		"no date":                {"", 0},
		"unreadable":             {"yesterday", now.Add(-claudeAnswerKept).UnixMilli()},
	} {
		t.Run(name, func(t *testing.T) {
			var data claudePlanUsage
			raw := `{"subscription_type":"max","rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":3,"resets_at":"` + reset +
				`"},"seven_day":{"utilization":21,"resets_at":"` + reset + `"},"seven_day_breakdown":{"as_of":"` + c.asOf + `"}}}`
			if err := json.Unmarshal([]byte(raw), &data); err != nil {
				t.Fatal(err)
			}
			windows := claudePlanWindows(data, now)
			if len(windows) != 2 || windows[0].MeasuredAt != c.want || windows[1].MeasuredAt != c.want {
				t.Fatalf("want %d: %+v", c.want, windows)
			}
		})
	}
}

// The date is that of one answer. A window whose cycle began after it cannot
// have been measured by that answer.
func TestClaudeQuotaDatesOnlyWindowsOfARunningCycle(t *testing.T) {
	now := time.UnixMilli(1798650000000)
	asOf := now.Add(-3 * time.Hour)
	at := func(d time.Duration) *string { return new(now.Add(d).UTC().Format(time.RFC3339Nano)) }
	data := claudePlanUsage{Available: true, Limits: claudePlanLimits{
		Five: &claudePlanWindow{Utilization: new(3.0), Reset: at(4 * time.Hour)},
		Week: &claudePlanWindow{Utilization: new(21.0), Reset: at(100 * time.Hour)},
		Opus: &claudePlanWindow{Utilization: new(0.0)},
	}}
	data.Limits.Breakdown = &struct {
		AsOf string `json:"as_of"`
	}{asOf.UTC().Format(time.RFC3339Nano)}
	windows := claudePlanWindows(data, now)
	if len(windows) != 3 {
		t.Fatalf("windows = %+v", windows)
	}
	for _, w := range windows {
		want := asOf.UnixMilli()
		if *w.DurationMS == (5 * time.Hour).Milliseconds() {
			want = now.Add(-claudeAnswerKept).UnixMilli() // began an hour ago
		}
		if w.MeasuredAt != want {
			t.Errorf("%s %d ms dated %d, want %d", w.Scope, *w.DurationMS, w.MeasuredAt, want)
		}
	}
}

// An answer whose date cannot be right is not newer than what another reading
// with a good date said a minute ago, however often its copy is read.
func TestClaudeQuotaWrongDateReplacesNoNewerReading(t *testing.T) {
	now := time.UnixMilli(1798650000000)
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	for name, asOf := range map[string]string{"still to come": at(45 * time.Second), "before the cycle": at(-3 * time.Hour), "unreadable": "soon"} {
		data := claudePlanUsage{Available: true, Limits: claudePlanLimits{Five: &claudePlanWindow{Utilization: new(31.0), Reset: new(at(4 * time.Hour))}}}
		data.Limits.Breakdown = &struct {
			AsOf string `json:"as_of"`
		}{asOf}
		prior := ops.UsageAccount{ID: ops.UsageID("acct"), Provider: "Anthropic", AuthMode: "subscription", Source: "claude-usage",
			ObservedAt: now.Add(-time.Minute).UnixMilli(), Windows: claudePlanWindows(data, now)}
		prior.Windows[0].MeasuredAt, prior.Windows[0].Basis, prior.Windows[0].UsedPercent = prior.ObservedAt, ops.UsageBasisAccount, new(21.0)
		for _, later := range []time.Duration{0, 20 * time.Second} {
			when := now.Add(later)
			a := prior
			a.ObservedAt, a.Windows = when.UnixMilli(), claudePlanWindows(data, when)
			ops.DateClaudeWindows(&a, &prior, true)
			if got := ops.MergeUsageWindows(when, prior.DatedWindows(), a.DatedWindows()); len(got) != 1 || *got[0].UsedPercent != 21 {
				t.Fatalf("%s, read after %v: %+v; want the 21%% measured a minute before", name, later, got)
			}
		}
	}
}

func TestClaudeQuotaProtocolRefusesExcessAndOtherRequests(t *testing.T) {
	for _, s := range []string{
		`{"type":"control_request","request":{"subtype":"can_use_tool"}}`,
		`{"type":"assistant"}`, strings.Repeat("x", 550<<10), strings.Repeat("{\"type\":\"system\"}\n", 33),
	} {
		var sent bytes.Buffer
		if _, err := claudeQuotaExchange(&sent, strings.NewReader(s), ops.UsageAccount{}, nativeAccount{}, nil); err == nil ||
			strings.Contains(sent.String(), "get_usage") || strings.Contains(fmt.Sprint(err), "can_use_tool") {
			t.Fatal("unexpected response admitted")
		}
	}
}

func TestClaudeUltraQuotaBoundary(t *testing.T) {
	const label = "subscriber@example.invalid"
	for _, tc := range []struct {
		name, tier, title, quota, loginPlan, status string
		steps                                       int
	}{
		{"ultra", "max_20x", "Claude Ultra", "max", "ultra", "ok", 2},
		{"older title", "max_20x", "Claude Max", "max", "ultra", "ok", 2},
		{"family title", "max_20x", "max", "max", "ultra", "ok", 2},
		{"ordinary max", "max_5x", "Claude Max", "max", "max", "ok", 2},
		{"legacy max", "", "Claude Max", "max", "max", "ok", 2},
		{"different tier", "max_5x", "Claude Ultra", "max", "max", "changed", 1},
		{"unknown tier", "", "Claude Ultra", "max", "max", "changed", 1},
		{"unknown suffix", "max_20x", "Claude Ultra Trial", "max", "ultra", "changed", 1},
		{"different login", "max_20x", "Claude Ultra", "max", "ultra", "changed", 1},
		{"different org", "max_20x", "Claude Ultra", "max", "ultra", "changed", 1},
		{"contradictory tier", "max_20x", "Claude Ultra", "max", "ultra", "changed", 1},
		{"different plan", "max_20x", "Claude Pro", "max", "ultra", "changed", 1},
		{"different usage", "max_20x", "Claude Ultra", "team", "ultra", "changed", 2},
		{"missing usage plan", "max_20x", "Claude Ultra", "", "ultra", "missing", 2},
		{"missing email", "max_20x", "Claude Ultra", "max", "ultra", "missing", 1},
		{"unconfirmed provider", "max_20x", "Claude Ultra", "max", "ultra", "missing", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var login nativeAccount
			record := fmt.Sprintf(`{"email":%q,"subscriptionType":"max","planTier":%q,"authMethod":"claude.ai","loggedIn":true,"apiProvider":"firstParty","accountId":"fixture","orgId":"example"}`, label, tc.tier)
			if err := json.Unmarshal([]byte(record), &login); err != nil {
				t.Fatal(err)
			}
			a, ok := subscriptionAccount("Anthropic", login, time.Now().UnixMilli())
			if !ok || a.Plan != tc.loginPlan || a.ID != ops.UsageID("subscription", "Anthropic", "fixture", "example") {
				t.Fatalf("plan %q, want %q without changing account ID", a.Plan, tc.loginPlan)
			}
			id := map[string]any{"email": label, "apiProvider": "firstParty", "subscriptionType": tc.title}
			switch tc.name {
			case "different login":
				id["email"] = "different@example.invalid"
			case "different org":
				id["orgId"] = "other"
			case "contradictory tier":
				id["planTier"] = "max_5x"
			case "missing email":
				delete(id, "email")
			case "unconfirmed provider":
				delete(id, "apiProvider")
			}
			s := &quotaTestStream{
				init:  map[string]any{"account": id, "capabilities": []string{"get_usage_detached_v1"}},
				usage: map[string]any{"subscription_type": tc.quota, "rate_limits_available": true, "rate_limits": map[string]any{"seven_day": map[string]any{"utilization": 24.0, "resets_at": nil}}},
			}
			got, err := claudeQuotaExchange(s, s, a, login, nil)
			if s.calls != tc.steps {
				t.Fatalf("calls=%d, want %d", s.calls, tc.steps)
			}
			switch tc.status {
			case "ok":
				if err != nil || got.ID != a.ID || got.Plan != tc.loginPlan || len(got.Windows) != 1 || got.Windows[0].DurationMS == nil || *got.Windows[0].DurationMS != (7*24*time.Hour).Milliseconds() || got.Windows[0].UsedPercent == nil || *got.Windows[0].UsedPercent != 24 {
					t.Fatalf("weekly projection failed: %v", err)
				}
			default:
				want := claudeQueryChanged
				if tc.status == "missing" {
					want = claudeQueryUnavailable
				}
				if !errors.Is(err, want) || len(got.Windows) != 0 || got.ID != "" {
					t.Fatalf("got %v, want %v without an account", err, want)
				}
			}
		})
	}
}

func TestClaudeQuotaEvidenceGap(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux native reader")
	}
	for _, test := range []string{"not observed", "ambiguous", "expired", "cancelled", "different enrollment"} {
		t.Run(test, func(t *testing.T) {
			dir := t.TempDir()
			a := ops.UsageAccount{ID: ops.UsageID("fixture"), Provider: "Anthropic", NativeLabel: "test@example.invalid", AuthMode: "subscription", Plan: "max", ObservedAt: time.Now().UnixMilli()}
			p := ClaudeUsageProfile{Dir: dir, processHome: dir}
			k := usageAccountProfile{"claude", dir}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if test == "ambiguous" {
				p.Ambiguous = true
			}
			if test == "expired" {
				a.ObservedAt = time.Now().Add(-usageProfileMaxAge).UnixMilli()
			}
			if test == "cancelled" {
				cancel()
			}
			g := "enrolled"
			if test == "different enrollment" {
				g = "previous"
			}
			c := usageInventoryCache{grant: g, profiles: usageAccountProfiles{k: {account: a, processHome: dir, files: profileFiles(k, "")}},
				activeProfiles: func(context.Context) ([]ClaudeUsageProfile, []codexUsageProfile) {
					if test == "not observed" || test == "cancelled" {
						return nil, nil
					}
					return []ClaudeUsageProfile{p}, nil
				}}
			t.Setenv("PATH", dir)
			got, err := c.claudeLimits(ctx, "enrolled", a.ID)
			var f nativeFailure
			if !errors.As(err, &f) || f.status != "unavailable" || got.ID != "" || len(got.Windows) != 0 {
				t.Fatalf("indeterminate lookup claimed a switch or returned quota: %v", err)
			}
		})
	}
}

func TestClaudeQuotaBookkeepingGuard(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux native reader")
	}
	for _, test := range []string{"metadata", "credential", "unanchored", "both"} {
		t.Run(test, func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, ".claude")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			write := func(path, value string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(value), 0700); err != nil {
					t.Fatal(err)
				}
			}
			auth, metadata := filepath.Join(dir, ".credentials.json"), filepath.Join(home, ".claude.json")
			if test != "unanchored" {
				write(auth, "{}")
			}
			write(metadata, "{}")
			// A locally rechecked signed-out login stops before any detached
			// read. The sentinel proves which profiles permit that recheck.
			write(filepath.Join(home, "claude"), "#!/bin/sh\n[ \"$*\" = 'auth status' ] || exit 3\necho checked > \"$HOME/checked\"\necho '{\"loggedIn\":false,\"authMethod\":\"none\"}'\nexit 1\n")
			t.Setenv("PATH", home)
			k := usageAccountProfile{"claude", dir}
			p := ClaudeUsageProfile{Dir: dir, Home: home, processHome: home}
			a := ops.UsageAccount{ID: ops.UsageID("fixture"), Provider: "Anthropic", NativeLabel: "test@example.invalid", AuthMode: "subscription", Plan: "max", ObservedAt: time.Now().UnixMilli()}
			b := usageProfileAccount{account: a, home: home, processHome: home, files: profileFiles(k, home)}
			c := usageInventoryCache{grant: "enrolled", profiles: usageAccountProfiles{k: b}, activeProfiles: func(context.Context) ([]ClaudeUsageProfile, []codexUsageProfile) { return []ClaudeUsageProfile{p}, nil }}
			if test != "credential" {
				write(metadata, `{"startup":1}`)
			}
			if test == "credential" || test == "both" {
				write(auth, `{"fixture":true}`)
			}
			if b.current(k, time.Now()) {
				t.Fatal("passive account attribution accepted a stale snapshot")
			}
			got, err := c.claudeLimits(t.Context(), "enrolled", a.ID)
			_, checked := os.Stat(filepath.Join(home, "checked"))
			var f nativeFailure
			want := "unavailable"
			if test != "unanchored" {
				want = "account_changed"
			}
			if !errors.As(err, &f) || f.status != want || got.ID != "" || len(got.Windows) != 0 || (checked == nil) != (test != "unanchored") {
				t.Fatalf("recheck=%t, status=%v", checked == nil, err)
			}
		})
	}
}
