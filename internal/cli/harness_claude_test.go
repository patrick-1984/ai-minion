package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

func TestClaudeStopProjectsNativeRegistry(t *testing.T) {
	raw := []byte(`{"session_id":"private-id","prompt_id":"private-turn","hook_event_name":"Stop","last_assistant_message":"private message","background_tasks":[{"id":"private-shell","type":"shell","command":"private command"},{"id":"private-workflow","type":"workflow","name":"private name"},{"id":"private-monitor","type":"monitor","server":"private server"}],"session_crons":[{"prompt":"private schedule"}]}`)
	event, ok := parseClaudeHarnessEvent("Stop", raw, "grant", time.Now())
	if !ok || event.Kind != "turn_succeeded" || !event.SchedulesKnown || !event.PendingSchedules || len(event.Entity) != 64 || len(event.Registry) != 3 {
		t.Fatalf("registry: %+v", event)
	}
	seen := map[string]int{}
	for _, kind := range event.Registry {
		seen[kind]++
	}
	if seen["shell"] != 1 || seen["workflow"] != 1 || seen["background task"] != 1 {
		t.Fatalf("types: %v", seen)
	}
	projected, _ := json.Marshal(event)
	if strings.Contains(string(projected), "private") {
		t.Fatal("unprojected input retained")
	}
	for _, tc := range []struct {
		raw    string
		absent bool
	}{
		{`{"session_id":"x","hook_event_name":"Stop","background_tasks":[]}`, false},
		{`{"session_id":"x","hook_event_name":"Stop"}`, true},
	} {
		event, ok := parseClaudeHarnessEvent("Stop", []byte(tc.raw), "grant", time.Now())
		if !ok || (event.Registry == nil) != tc.absent {
			t.Fatalf("absent/empty lost: %+v", event)
		}
	}
	if _, ok := parseClaudeHarnessEvent("SubagentStop", raw, "grant", time.Now()); ok {
		t.Fatal("wrong hook accepted")
	}
}

func TestClaudeStopFailureProjectsOnlyTypedAuthentication(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{`"authentication_failed"`, "turn_auth_failed"},
		{`"rate_limit"`, "turn_end"},
		{`"oauth_org_not_allowed"`, "turn_end"},
		{`"billing_error"`, "turn_end"},
		{`"server_error"`, "turn_end"},
		{`null`, "turn_end"},
		{`{"authentication_failed":true}`, "turn_end"},
	} {
		raw := []byte(`{"session_id":"fake","prompt_id":"fake-prompt","hook_event_name":"StopFailure","error":` + tc.input + `,"error_details":"private details","last_assistant_message":"private message"}`)
		e, ok := parseClaudeHarnessEvent("StopFailure", raw, "fake-grant", time.Now())
		data, _ := json.Marshal(e)
		if !ok || e.Kind != tc.want || e.Entity == "" || strings.Contains(string(data), "private") {
			t.Fatalf("error %s projected as %s, want %s", tc.input, data, tc.want)
		}
	}
}

func TestClaudeScheduleEvidenceRequiresAnExplicitArray(t *testing.T) {
	for _, tc := range []struct {
		input          string
		known, pending bool
	}{
		{`[]`, true, false},
		{`[{"id":"private-id","schedule":"private schedule","prompt":"private prompt"}]`, true, true},
		{`null`, false, false},
		{`["malformed"]`, false, false},
		{`{"id":"private id"}`, false, false},
	} {
		raw := []byte(`{"session_id":"fake","agent_id":"fake-agent","hook_event_name":"SubagentStop","background_tasks":[],"session_crons":` + tc.input + `}`)
		e, ok := parseClaudeHarnessEvent("SubagentStop", raw, "fake-grant", time.Now())
		data, _ := json.Marshal(e)
		if !ok || e.SchedulesKnown != tc.known || e.PendingSchedules != tc.pending || strings.Contains(string(data), "private") {
			t.Fatalf("schedule %s projected as %s", tc.input, data)
		}
	}
}

func TestClaudeNativeWaitEvents(t *testing.T) {
	for notification, kind := range map[string]string{"permission_prompt": "wait_permission", "idle_prompt": "idle", "elicitation_dialog": "wait_input", "elicitation_response": "resume", "auth_success": ""} {
		raw := []byte(`{"hook_event_name":"Notification","session_id":"s","notification_type":"` + notification + `","message":"never read this"}`)
		e, ok := parseClaudeHarnessEvent("Notification", raw, "grant", time.Now())
		if ok != (kind != "") || e.Kind != kind {
			t.Fatalf("%s: %+v (%t)", notification, e, ok)
		}
	}
}

func TestClaudeSessionStartMarksOnlyAClear(t *testing.T) {
	for _, tc := range []struct {
		source string
		clear  bool
	}{{"clear", true}, {"startup", false}, {"resume", false}, {"", false}} {
		raw := []byte(`{"session_id":"fake","hook_event_name":"SessionStart","source":"` + tc.source + `"}`)
		e, ok := parseClaudeHarnessEvent("SessionStart", raw, "fake-grant", time.Now())
		if !ok || e.Kind != "session_start" || (e.Entity == store.HarnessClearStart) != tc.clear || !tc.clear && e.Entity != "" {
			t.Fatalf("source %q projected as %+v", tc.source, e)
		}
	}
}
