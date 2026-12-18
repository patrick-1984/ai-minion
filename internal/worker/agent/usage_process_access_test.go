package agent

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// attributedUsageSession runs worker_usage for one Claude session whose
// process access cannot be read, after an explicitly attributed subscription
// observation was recorded for it, and returns the session and accounts the
// Worker reports. The process access adapter itself is the platform's.
func attributedUsageSession(t *testing.T) (ops.UsageSession, []ops.UsageAccount, string) {
	t.Helper()
	e := newEnv(t)
	e.policy.SetWorkerID(selfWorker)
	e.ex.registerUsage(e.st)
	ctx := context.Background()
	en := store.Enrollment{HubPub: make([]byte, 32), WorkerID: selfWorker, Owner: "synthetic-owner"}
	en.HubPub[0] = 7
	if err := e.st.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	if err := e.st.UpdateWelcome(ctx, store.WelcomeInfo{WorkerID: en.WorkerID, Owner: en.Owner, UsagePolicy: ops.UsageVersion}); err != nil {
		t.Fatal(err)
	}
	pane := e.host.addSession("tty", "claude")
	old := usageDetector
	t.Cleanup(func() { usageDetector = old })
	usageDetector = agentdetect.New(agentdetect.WithProcessSource(usageProcs{
		{PID: pane.PID, PPID: 1, PGRP: pane.PID, TPGID: 9100, TTY: "pts/1", Args: []string{"-bash"}},
		{PID: 9100, PPID: pane.PID, PGRP: 9100, TPGID: 9100, TTY: "pts/1", Args: []string{"claude"}},
	}))
	account := ops.UsageID("operator-subscription-profile", "synthetic-hub", "Anthropic", "work")
	opts := NativeUsageOptions{Format: "claude-statusline", Session: "tty", Provider: "Anthropic",
		Account: &ops.UsageAccount{ID: account, Provider: "Anthropic", Label: "work", AuthMode: "subscription", Source: "local-attribution"}}
	now := time.Now().Add(-time.Second)
	r, err := ParseNativeUsage([]byte(`{"session_id":"synthetic-run","model":{"id":"claude-test"}}`), opts, now)
	if err != nil {
		t.Fatal(err)
	}
	// --account is the operator's selection, as worker_usage_record saves it.
	if err := e.st.SaveNativeUsageWith(ctx, en, r, now, store.NativeUsageSave{Explicit: true}); err != nil {
		t.Fatal(err)
	}
	raw, err := e.call(ops.OpWorkerUsage, allActions, ops.WorkerUsageArgs{WorkerID: selfWorker})
	if err != nil {
		t.Fatal(err)
	}
	var report ops.UsageReport
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Sessions) != 1 || report.Sessions[0].Harness != "claude" {
		t.Fatalf("the Claude session was not reported: %+v", report.Sessions)
	}
	return report.Sessions[0], report.Accounts, account
}

func hasUsageAccount(accounts []ops.UsageAccount, id string) bool {
	for _, a := range accounts {
		if a.ID == id {
			return true
		}
	}
	return false
}

// The capability decides, not the failed read of one process: with process
// access (Linux) an unreadable session still drops the attribution; on a
// platform without it (Windows) the explicit attribution stays, as in v0.35.15.
func TestWorkerUsageAttributionFollowsTheProcessAccessCapability(t *testing.T) {
	for _, readable := range []bool{true, false} {
		t.Run(map[bool]string{true: "process access", false: "no process access"}[readable], func(t *testing.T) {
			oldAccess, oldReadable := processAccess, processAccessReadable
			t.Cleanup(func() { processAccess, processAccessReadable = oldAccess, oldReadable })
			processAccess = func(int, bool) ([]string, usageProcessSettings, bool) { return nil, usageProcessSettings{}, false }
			processAccessReadable = func() bool { return readable }
			session, accounts, account := attributedUsageSession(t)
			if readable {
				if session.AccountID != "" || hasUsageAccount(accounts, account) {
					t.Fatalf("an unverified session kept the attribution: %+v %+v", session, accounts)
				}
				return
			}
			if session.AccountID != account || session.AuthMode != "subscription" || !hasUsageAccount(accounts, account) {
				t.Fatalf("the explicit attribution was lost: %+v %+v", session, accounts)
			}
		})
	}
}
