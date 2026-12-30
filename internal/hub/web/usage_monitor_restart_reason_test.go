package web

import (
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Each restart reason of a newer Worker has one plain sentence in the
// monitor details, naming an option at most; an older Worker (no reason)
// or a code this Hub does not know keeps the generic sentence.
func TestMonitorNamesTheManualRestartReason(t *testing.T) {
	const generic = "Update installed. Started by a command Minion cannot repeat; it updates at its next start."
	view := func(harness, reason string) usageMonitorView {
		return usageMonitorView{UsageMonitor: ops.UsageMonitor{Harness: harness, AutoUpdate: true, UpdateStatus: "installed_manual", UpdateReason: reason}}
	}
	seen := map[string]string{}
	for _, code := range ops.UsageMaintenanceRestartReasons {
		reason := code
		switch code {
		case "option":
			reason = "option:--profile"
		case "value":
			reason = "value:-c"
		}
		label := view("codex", reason).MaintenanceLabel()
		if label == generic || !strings.HasPrefix(label, "Update installed. Not restarted: ") || !strings.HasSuffix(label, ". It updates at its next start.") {
			t.Errorf("%s: %q", reason, label)
		}
		if other, dup := seen[label]; dup {
			t.Errorf("%s and %s share %q", reason, other, label)
		}
		seen[label] = reason
		for _, leak := range []string{"/", "=", "danger", codexTestConversation} {
			if strings.Contains(label, leak) {
				t.Errorf("%s label carries %q: %s", reason, leak, label)
			}
		}
	}
	if got := view("codex", "value:-c").MaintenanceLabel(); got != "Update installed. Not restarted: Codex was started with an option Minion cannot type again (-c). It updates at its next start." {
		t.Fatalf("value label = %q", got)
	}
	for _, reason := range []string{"", "newer_code", "value:sandbox_mode=x", "option", "option:-CSomeDir"} {
		if got := view("codex", reason).MaintenanceLabel(); got != generic {
			t.Errorf("reason %q = %q, want the generic sentence", reason, got)
		}
	}

	// Rendered in the monitor details in place of the generic sentence.
	now := time.Now().UnixMilli()
	w := ops.WorkerInfo{ID: onbWorkerID, OwnerID: onbUserID, Online: true, Ops: []string{ops.OpWorkerUsage, ops.OpUsageMaintenance},
		Features: proto.NormaliseFeatures([]string{proto.FeatureUsageMonitorV1, proto.FeatureUsageMaintenanceV1})}
	r := ops.UsageSessionRow{WorkerID: w.ID, LastSeen: now, NativeLabel: "reader@example.invalid", UsageSession: ops.UsageSession{
		ID: ops.UsageID("codex"), Name: "code", Harness: "codex", Provider: "OpenAI", AuthMode: "subscription", StartedAt: &now, AccountID: ops.UsageID("subscriber"), MonitorBinding: ops.UsageID("native")}}
	m := ops.UsageMonitor{WorkerID: w.ID, SessionID: r.ID, Revision: onbInviteID, Name: r.Name, AccountID: r.AccountID, NativeLabel: r.NativeLabel,
		Harness: r.Harness, Provider: r.Provider, AuthMode: r.AuthMode, Status: "native", Binding: r.MonitorBinding, NextCheck: now,
		AutoUpdate: true, UpdateStatus: "installed_manual", UpdateReason: "value:-c", RunningVersion: "0.178.1", AvailableVersion: "0.179.1"}
	f := usagePageFixtures().reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w}}).
		reply(ops.OpUsageList, ops.UsageListResult{AsOf: now, Monitors: []ops.UsageMonitor{m}, Sessions: []ops.UsageSessionRow{r}})
	connect(t, f)
	body := onbGet(t, onbUser(t), "/usage?view=monitors").Body.String()
	mustHave(t, body, "Not restarted: Codex was started with an option Minion cannot type again (-c). It updates at its next start.")
	mustNotHave(t, body, "Started by a command Minion cannot repeat")
}

const codexTestConversation = "f1643221-937d-4479-a6c5-ec9f3a5cc00b"

// An installed update whose restart waits says what it waits for: each
// waiting reason has its own sentence, and a restart reason or an unknown
// code on a plain installed state keeps the general one.
func TestMonitorNamesWhatTheRestartWaitsFor(t *testing.T) {
	view := func(reason string) usageMonitorView {
		return usageMonitorView{UsageMonitor: ops.UsageMonitor{Harness: "codex", AutoUpdate: true, UpdateStatus: "installed", UpdateReason: reason}}
	}
	general := view("").MaintenanceLabel()
	seen := map[string]bool{}
	for _, code := range ops.UsageMaintenanceWaitReasons {
		label := view(code).MaintenanceLabel()
		if label == general || seen[label] || !strings.HasPrefix(label, "Update installed; restarts by itself. Waiting: ") {
			t.Fatalf("%s: %q", code, label)
		}
		seen[label] = true
	}
	claude := view("wait_start_shape")
	claude.Harness = "claude"
	if label := claude.MaintenanceLabel(); !strings.Contains(label, "then leaves a login shell") {
		t.Fatalf("Claude Code: %q", label)
	}
	// What a pane without the restart offer waits for is told apart.
	for code, part := range map[string]string{
		"wait_terminal":      "terminal host cannot make it leave",
		"wait_start_mode":    "another permission mode than the one shown",
		"wait_status_row":    "status row cannot be read",
		"wait_start_model":   "another model or effort",
		"wait_start_command": "cannot be extended safely",
		"wait_start_shape":   "neither bash nor zsh",
		"wait_unused":        "no conversation to resume yet",
	} {
		if label := view(code).MaintenanceLabel(); !strings.Contains(label, part) {
			t.Fatalf("%s: %q", code, label)
		}
	}
	for _, code := range []string{"lineage", "wait_newer"} {
		if got := view(code).MaintenanceLabel(); got != general {
			t.Fatalf("%s: %q", code, got)
		}
	}
}
