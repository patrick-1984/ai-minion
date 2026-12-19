package ops

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestUsageMaintenanceIsPrivateAndTyped(t *testing.T) {
	op, ok := Lookup(OpUsageMaintenance)
	if !ok || !op.SchedulerOnly || op.Scope != ScopeWorker || !op.ChangesState() || !StrictArgs(op.Name) {
		t.Fatal("public or ambiguous maintenance op")
	}
	a := UsageMaintenanceArgs{Target: Target{WorkerID: NewUUIDv7(), SessionName: "automation"}, Monitor: UsageMonitorTarget{Name: "automation", Harness: "codex",
		AccountID: UsageID("account"), Provider: "OpenAI", SessionID: UsageID("session"), Binding: UsageID("binding"), AuthMode: "subscription", ExpiresAt: time.Now().Add(45 * time.Second).UnixMilli()}, Revision: NewUUIDv7(), AttemptID: NewUUIDv7()}
	data, _ := json.Marshal(a)
	if a.Validate() != nil || !slices.Contains(RequiredFeatures(op.Name, data), proto.FeatureUsageMaintenanceV1) {
		t.Fatal("valid guarded check not supported")
	}
	for field, change := range map[string]func(*UsageMaintenanceArgs){
		"missing bound account": func(v *UsageMaintenanceArgs) { v.Monitor.AccountID = "" },
		"wrong provider":        func(v *UsageMaintenanceArgs) { v.Monitor.Provider = "Anthropic" },
		"revision":              func(v *UsageMaintenanceArgs) { v.Revision = "" },
		"wrong session":         func(v *UsageMaintenanceArgs) { v.Target.SessionName = "other" },
		"arbitrary pane":        func(v *UsageMaintenanceArgs) { v.Target.Pane = "1.1" },
		"API credential":        func(v *UsageMaintenanceArgs) { v.Monitor.AuthMode = "api" },
	} {
		v := a
		change(&v)
		if v.Validate() == nil {
			t.Errorf("accepted %s", field)
		}
	}
	for _, bad := range []UsageMaintenanceResult{
		{Status: "resumed"}, {Status: "resumed", RunningVersion: "1.2.3", AvailableVersion: "2.3.4", Binding: a.Monitor.Binding},
		{Status: "installed", Binding: a.Monitor.Binding}, {Status: "paste arbitrary text"}, {Status: "busy", RunningVersion: "1.2.3\nsecret"},
	} {
		if bad.Validate() == nil {
			t.Errorf("accepted malformed %s result", bad.Status)
		}
	}
}

func TestUsageMaintenanceDetailIsClosed(t *testing.T) {
	for _, detail := range []string{"", "managed", "protected", "launch_config", "installer_layout"} {
		if err := (UsageMaintenanceResult{Status: "unsupported", Detail: detail}).Validate(); err != nil {
			t.Errorf("refused unsupported detail %q: %v", detail, err)
		}
	}
	for _, result := range []UsageMaintenanceResult{
		{Status: "unsupported", Detail: "open /private/profile to see the settings"},
		{Status: "unsupported", Detail: "managed\ncredential"},
		{Status: "installed", Detail: "installer_layout"},
		{Status: "current", Detail: "protected"},
	} {
		if result.Validate() == nil {
			t.Errorf("accepted unsupported detail in %+v", result)
		}
	}
}

// A restart reason is a closed code, an option name at most, and travels
// only with an installed update whose restart is left to the owner. An
// older Hub decodes the newer result without it (unknown fields are
// ignored) and keeps the generic manual-restart detail.
func TestUsageMaintenanceRestartReasonIsClosed(t *testing.T) {
	manual := UsageMaintenanceResult{Status: "installed", Detail: UsageMaintenanceRestartManual}
	for _, reason := range append(slices.Clone(UsageMaintenanceRestartReasons), "option:--profile", "value:-c", "value:--config") {
		if reason == "option" || reason == "value" {
			continue
		}
		r := manual
		r.Reason = reason
		if err := r.Validate(); err != nil {
			t.Errorf("refused reason %q: %v", reason, err)
		}
	}
	for _, r := range []UsageMaintenanceResult{
		{Status: "installed", Detail: UsageMaintenanceRestartManual, Reason: "option"},
		{Status: "installed", Detail: UsageMaintenanceRestartManual, Reason: "value"},
		{Status: "installed", Detail: UsageMaintenanceRestartManual, Reason: "value:sandbox_mode=danger-full-access"},
		{Status: "installed", Detail: UsageMaintenanceRestartManual, Reason: "option:/opt/example/bin"},
		{Status: "installed", Detail: UsageMaintenanceRestartManual, Reason: "option:-CSomeDir"},
		{Status: "installed", Detail: UsageMaintenanceRestartManual, Reason: "value:--unknown-flag"},
		{Status: "installed", Detail: UsageMaintenanceRestartManual, Reason: "prompt:fix"},
		{Status: "installed", Detail: UsageMaintenanceRestartManual, Reason: "something else"},
		{Status: "installed", Reason: "prompt"},
		{Status: "unsupported", Detail: "launch_config", Reason: "prompt"},
		{Status: "resumed", Reason: "prompt"},
	} {
		if r.Validate() == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	data, _ := json.Marshal(UsageMaintenanceResult{Status: "installed", Detail: UsageMaintenanceRestartManual, Reason: "value:-c",
		RunningVersion: "0.178.1", AvailableVersion: "0.179.1"})
	var older struct {
		Detail           string `json:"detail,omitempty"`
		Status           string `json:"status"`
		RunningVersion   string `json:"running_version,omitempty"`
		AvailableVersion string `json:"available_version,omitempty"`
		Binding          string `json:"binding,omitempty"`
	}
	if err := json.Unmarshal(data, &older); err != nil || older.Status != "installed" || older.Detail != UsageMaintenanceRestartManual {
		t.Fatalf("an older Hub reads %+v (%v)", older, err)
	}
	// The Hub drops a reason it does not know before validating, so a
	// newer Worker's code never makes the result invalid.
	for _, r := range []UsageMaintenanceResult{
		{Status: "installed", Detail: UsageMaintenanceRestartManual, Reason: "newer_code"},
		{Status: "installed", Reason: "prompt"},
	} {
		if got := r.WithKnownReason(); got.Reason != "" || got.Validate() != nil {
			t.Errorf("%+v kept as %+v (%v)", r, got, got.Validate())
		}
	}
	if got := (UsageMaintenanceResult{Status: "installed", Detail: UsageMaintenanceRestartManual, Reason: "no_shell"}).WithKnownReason(); got.Reason != "no_shell" {
		t.Errorf("a known reason was dropped: %+v", got)
	}
	var newer UsageMaintenanceResult
	if err := json.Unmarshal([]byte(`{"status":"installed","detail":"restart_manual"}`), &newer); err != nil || newer.Reason != "" || newer.Validate() != nil {
		t.Fatalf("an older Worker's result reads %+v (%v)", newer, err)
	}
}
