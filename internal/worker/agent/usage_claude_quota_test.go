package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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
			a, err := claudeQuotaExchange(s, s, account, nativeAccount{AccountID: "original", OrgID: "expected"})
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
			if err := (ops.UsageReport{Version: ops.UsageVersion, ObservedAt: a.ObservedAt, Accounts: []ops.UsageAccount{a}}).Check(time.Now()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestClaudeQuotaProtocolRefusesExcessAndOtherRequests(t *testing.T) {
	for _, s := range []string{
		`{"type":"control_request","request":{"subtype":"can_use_tool"}}`,
		`{"type":"assistant"}`, strings.Repeat("x", 550<<10), strings.Repeat("{\"type\":\"system\"}\n", 33),
	} {
		var sent bytes.Buffer
		if _, err := claudeQuotaExchange(&sent, strings.NewReader(s), ops.UsageAccount{}, nativeAccount{}); err == nil ||
			strings.Contains(sent.String(), "get_usage") || strings.Contains(fmt.Sprint(err), "can_use_tool") {
			t.Fatal("unexpected response admitted")
		}
	}
}
