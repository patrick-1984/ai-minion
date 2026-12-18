package ops

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestUsageMonitorStrictShapeAndFeature(t *testing.T) {
	now := time.Now()
	worker := NewUUIDv7()
	m := UsageMonitorTarget{
		SessionID: UsageID("session"), Name: "research", Binding: UsageID("bound"),
		Harness: "claude", Provider: "Anthropic", AuthMode: "subscription", AccountID: UsageID("account"),
		ExpiresAt: now.Add(30 * time.Second).UnixMilli(),
	}
	if !m.Live(now) || m.Live(now.Add(time.Minute)) || m.Live(now.Add(-time.Minute)) {
		t.Fatal("invalid freshness boundary")
	}
	write := SendTextArgs{WriteArgs: WriteArgs{RequestID: NewUUIDv7()}, Target: Target{WorkerID: worker, SessionName: m.Name},
		Text: UsageMonitorPrompt, AgentOnly: true, Submit: true, Monitor: &m}
	read := WorkerUsageArgs{WorkerID: worker, Monitor: &m}
	if write.Validate() != nil || read.Validate() != nil {
		t.Fatal("fixed guarded prompt or bounded probe refused")
	}
	for op, value := range map[string]any{OpWorkerUsage: read, OpSendText: write} {
		raw, _ := json.Marshal(value)
		got := RequiredFeatures(op, raw)
		if !HiddenMember(op, "monitor") || !slices.Contains(got, proto.FeatureUsageMonitorV1) {
			t.Fatalf("%s exposed its private selector or did not require the capability: %v", op, got)
		}
	}
	for name, alter := range map[string]func(*SendTextArgs){
		"text":     func(a *SendTextArgs) { a.Text = "another prompt" },
		"shell":    func(a *SendTextArgs) { a.Shell = true },
		"force":    func(a *SendTextArgs) { a.Force = true },
		"agent":    func(a *SendTextArgs) { a.AgentOnly = false },
		"submit":   func(a *SendTextArgs) { a.Submit = false },
		"pane":     func(a *SendTextArgs) { a.Target.Pane = "0.1" },
		"session":  func(a *SendTextArgs) { a.Target.SessionName = "another" },
		"binding":  func(a *SendTextArgs) { a.Monitor.Binding = "" },
		"account":  func(a *SendTextArgs) { a.Monitor.AccountID = "" },
		"auth":     func(a *SendTextArgs) { a.Monitor.AuthMode = "api" },
		"provider": func(a *SendTextArgs) { a.Monitor.Provider = "other" },
		"harness":  func(a *SendTextArgs) { a.Monitor.Harness = "codex" },
	} {
		candidate, target := write, m
		candidate.Monitor = &target
		alter(&candidate)
		if candidate.Validate() == nil {
			t.Errorf("%s changed the fixed write", name)
		}
	}
	for _, altered := range []WorkerUsageArgs{
		{WorkerID: worker, Monitor: &m, Inventory: true}, {WorkerID: worker, Monitor: &m, Fresh: true},
		{WorkerID: worker, Monitor: &m, AccountID: m.AccountID}, {WorkerID: worker, Monitor: &m, AfterEvent: 1},
	} {
		if altered.Validate() == nil {
			t.Fatal("monitor mixed with ordinary inventory")
		}
	}
}

func TestUsageMonitorReportIsClosed(t *testing.T) {
	now := time.Now()
	r := UsageReport{Version: UsageVersion, ObservedAt: now.UnixMilli(), MonitorStatus: "ready", MonitorVerified: true}
	if err := r.Check(now); err != nil {
		t.Fatal(err)
	}
	for _, alter := range []func(*UsageReport){
		func(r *UsageReport) { r.MonitorStatus = "provider text" },
		func(r *UsageReport) { r.MonitorStatus = "signed_out" },
		func(r *UsageReport) { r.MonitorStatus = "changed" },
		func(r *UsageReport) { r.MonitorStatus = "" },
		func(r *UsageReport) { r.MonitorVerified = false },
		func(r *UsageReport) { r.Complete = true },
		func(r *UsageReport) { r.Probe = &UsageProbe{Status: "ready"} },
		func(r *UsageReport) { r.Sessions = []UsageSession{{}} },
	} {
		bad := r
		alter(&bad)
		if bad.Check(now) == nil {
			t.Error("accepted a conflicting or mixed return value")
		}
	}
}

func TestPrivateMonitorScope(t *testing.T) {
	worker := NewUUIDv7()
	m := UsageMonitorTarget{SessionID: UsageID("id"), Name: "test", AccountID: UsageID("profile"), Provider: "Anthropic",
		Harness: "claude", AuthMode: "subscription", Binding: UsageID("binding"), ExpiresAt: time.Now().Add(20 * time.Second).UnixMilli(), PrivatePrompt: true}
	write := SendTextArgs{WriteArgs: WriteArgs{RequestID: NewUUIDv7()}, Target: Target{WorkerID: worker, SessionName: m.Name}, Monitor: &m, Text: UsageMonitorPrompt, AgentOnly: true, Submit: true}
	read := WorkerUsageArgs{WorkerID: worker, Monitor: &m}
	for op, value := range map[string]any{OpWorkerUsage: read, OpSendText: write} {
		raw, _ := json.Marshal(value)
		if !slices.Contains(RequiredFeatures(op, raw), proto.FeatureUsagePrivateMonitorV1) {
			t.Fatalf("%s allowed downgrade", op)
		}
	}
	if write.Validate() != nil || read.Validate() != nil {
		t.Fatal("refused a guarded quota check")
	}
	for _, text := range []string{"", "/exit", "other text"} {
		write.Text = text
		if write.Validate() == nil {
			t.Fatal("custom monitor text accepted")
		}
	}
	if (UsageMaintenanceArgs{Monitor: m, Target: write.Target, Revision: NewUUIDv7(), AttemptID: NewUUIDv7()}).Validate() == nil {
		t.Fatal("combined monitoring and maintenance")
	}
	m.Provider = "OpenAI"
	m.Harness = "codex"
	if read.Validate() == nil {
		t.Fatal("accepted private input to a different harness")
	}
	set := UsageMonitorSetArgs{Enabled: true, WorkerID: worker, SessionID: m.SessionID, AccountID: m.AccountID, Binding: m.Binding, PrivatePrompt: true}
	if set.Validate() != nil {
		t.Fatal("refused owner selection")
	}
	set.AutoUpdate = new(true)
	set.Revision = NewUUIDv7()
	if set.Validate() == nil {
		t.Fatal("maintenance granted input")
	}
	set.AutoUpdate = nil
	set.Enabled = false
	if set.Validate() == nil {
		t.Fatal("removal granted input")
	}
}

func TestSavedUsageMonitorStrictChoices(t *testing.T) {
	base := UsageMonitorSetArgs{Enabled: true, WorkerID: NewUUIDv7(), SessionID: UsageID("saved-session"),
		AccountID: UsageID("verified-account"), Binding: UsageID("displayed-binding"), Revision: NewUUIDv7()}
	for _, tt := range []struct {
		action  string
		updates *bool
		want    bool
	}{
		{"resume", nil, true},
		{"resume", new(true), false},
		{"updates_on", new(true), true},
		{"updates_on", nil, false},
		{"updates_on", new(false), false},
		{"resume_and_update", new(true), true},
		{"resume_and_update", nil, false},
		{"resume_and_update", new(false), false},
		{"updates_off", new(false), false},
		{"start", nil, false},
	} {
		a := base
		a.SavedAction, a.AutoUpdate = tt.action, tt.updates
		if err := a.Validate(); (err == nil) != tt.want {
			t.Errorf("%s with updates %v: %v, want valid=%t", tt.action, tt.updates, err, tt.want)
		}
	}
	for name, alter := range map[string]func(*UsageMonitorSetArgs){
		"enable required":    func(a *UsageMonitorSetArgs) { a.Enabled = false },
		"existing revision":  func(a *UsageMonitorSetArgs) { a.Revision = "" },
		"displayed binding":  func(a *UsageMonitorSetArgs) { a.Binding = "" },
		"verified account":   func(a *UsageMonitorSetArgs) { a.AccountID = "" },
		"no prompt approval": func(a *UsageMonitorSetArgs) { a.PrivatePrompt = true },
	} {
		a := base
		a.SavedAction, a.AutoUpdate = "resume_and_update", new(true)
		alter(&a)
		if a.Validate() == nil {
			t.Errorf("accepted saved action without %s", name)
		}
	}
}
