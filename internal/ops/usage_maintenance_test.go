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
