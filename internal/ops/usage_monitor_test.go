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
