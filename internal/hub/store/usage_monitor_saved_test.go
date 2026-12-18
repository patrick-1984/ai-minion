package store

import (
	"errors"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestSetSavedUsageMonitorResumeAndUpdate(t *testing.T) {
	for _, action := range []string{"resume", "resume_and_update"} {
		t.Run(action, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			now := time.Now().Truncate(time.Millisecond)
			f := privatePromptFixture(t, s, now, "")
			mark := f.args()
			mark.PrivatePrompt = true
			if err := s.SetUsageMonitor(ctx, f.owner, mark, now); err != nil {
				t.Fatal(err)
			}
			at := now.Add(time.Second)
			replacement := ops.UsageID("displayed-replacement")
			saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) {
				row.MonitorBinding = replacement
			})
			if j, err := s.ClaimUsageMonitor(ctx, at); err != nil || j.Status != "reselect" || j.AttemptID != "" {
				t.Fatalf("the old binding was not retired: %+v, %v", j, err)
			}
			saved := getMonitor(t, s, f)
			if saved.Binding == replacement || saved.NextCheck != 0 || saved.PrivatePrompt || saved.AutoUpdate {
				t.Fatalf("unexpected retired state: %+v", saved)
			}
			const reservation = "earlier-prompt"
			if _, err := s.db.ExecContext(ctx, `INSERT INTO usage_monitor_prompts(account_id,owner_id,session_id,attempt_id,reserved_at,held)
				VALUES(?,?,?,?,?,1)`, saved.AccountID, f.owner, saved.SessionID, reservation, now.UnixMilli()); err != nil {
				t.Fatal(err)
			}
			a := f.args()
			a.SavedAction, a.Revision, a.Binding = action, saved.Revision, replacement
			withUpdates := action == "resume_and_update"
			if withUpdates {
				a.AutoUpdate = new(true)
			}
			fail := errors.New("audit unavailable")
			if err := s.SetSavedUsageMonitor(ctx, f.owner, a, true, at, func(Execer) error { return fail }); !errors.Is(err, fail) {
				t.Fatalf("expected audit failure: %v", err)
			}
			if got := getMonitor(t, s, f); got != saved {
				t.Fatalf("failed audit committed a change: %+v", got)
			}
			if err := s.SetSavedUsageMonitor(ctx, f.owner, a, true, at); err != nil {
				t.Fatal(err)
			}
			got := getMonitor(t, s, f)
			if got.Revision == saved.Revision || got.Binding != replacement || got.AccountID != saved.AccountID ||
				got.AutoUpdate != withUpdates || got.PrivatePrompt || got.NextCheck != at.UnixMilli() {
				t.Fatalf("unexpected resumed state: %+v", got)
			}
			if err := s.SetSavedUsageMonitor(ctx, f.owner, a, true, at.Add(time.Second)); !errors.Is(err, ErrMonitorConflict) ||
				getMonitor(t, s, f) != got {
				t.Fatalf("stale replay changed the selection: %v", err)
			}
			var attempt string
			var reserved int64
			var held bool
			err := s.db.QueryRowContext(ctx, `SELECT attempt_id,reserved_at,held FROM usage_monitor_prompts WHERE account_id=?`,
				saved.AccountID).Scan(&attempt, &reserved, &held)
			if err != nil || attempt != reservation || reserved != now.UnixMilli() || !held {
				t.Fatalf("resume altered the previous account cooldown or hold: %v", err)
			}
			update, err := s.ClaimUsageMaintenance(ctx, at)
			if err != nil || (update.AttemptID != "") != withUpdates || update.PrivatePrompt {
				t.Fatalf("unexpected maintenance authority: %+v, %v", update, err)
			}
		})
	}
}

func TestSetSavedUsageMonitorFencesTargetsAndPermissions(t *testing.T) {
	for _, scenario := range []string{
		"active update", "wrong owner", "stale revision", "stale inventory", "unseen replacement", "unseen retired replacement", "new account", "first account",
		"paused restore", "explicit stop", "never selected", "api account", "private prompt", "combined on active",
	} {
		t.Run(scenario, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			now := time.Now().Truncate(time.Millisecond)
			f := privatePromptFixture(t, s, now, "")
			mark := f.args()
			mark.PrivatePrompt = true
			at, owner, resume := now.Add(time.Second), f.owner, false
			if scenario == "api account" {
				saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) { row.AuthMode = "api" })
				mark.PrivatePrompt = false
			}
			if scenario == "first account" {
				saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) { row.AccountID = "" })
				mark.AccountID, mark.PrivatePrompt = "", false
			}
			a := f.args()
			a.SavedAction, a.AutoUpdate, a.Revision = "updates_on", new(true), NewID()
			if scenario != "never selected" {
				if err := s.SetUsageMonitor(ctx, f.owner, mark, at); err != nil {
					t.Fatal(err)
				}
				a.Revision = getMonitor(t, s, f).Revision
			}
			switch scenario {
			case "wrong owner":
				owner = "another-owner"
			case "stale revision":
				a.Revision = NewID()
			case "stale inventory":
				at = now.Add(11 * time.Minute)
			case "unseen replacement":
				saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) {
					row.MonitorBinding = ops.UsageID("unseen-process")
				})
			case "unseen retired replacement":
				a.SavedAction, a.AutoUpdate, resume = "resume", nil, true
				a.Binding = ops.UsageID("previously displayed")
				saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) {
					row.MonitorBinding = a.Binding
				})
				if j, err := s.ClaimUsageMonitor(ctx, at); err != nil || j.Status != "reselect" || j.AttemptID != "" {
					t.Fatalf("the old binding was not retired: %+v, %v", j, err)
				}
				at = at.Add(time.Second)
				saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) {
					row.MonitorBinding = ops.UsageID("unseen successor")
				})
			case "new account":
				a.AccountID = ops.UsageID("new-account")
				saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) {
					row.AccountID = a.AccountID
				})
			case "first account":
				a.SavedAction, a.AutoUpdate, resume = "resume", nil, true
				j := claimMonitor(t, s, at)
				if err := s.FinishUsageMonitor(ctx, j, "reselect", at); err != nil {
					t.Fatal(err)
				}
				at = at.Add(time.Second)
				saveMonitorIdentityObservation(t, s, f, at, nil)
			case "paused restore":
				if err := suspendRestoredUsageMonitors(ctx, s.db); err != nil {
					t.Fatal(err)
				}
				a.SavedAction, a.AutoUpdate, resume = "resume", nil, true
			case "explicit stop":
				stop := ops.UsageMonitorSetArgs{WorkerID: a.WorkerID, SessionID: a.SessionID, Revision: a.Revision}
				if err := s.SetUsageMonitor(ctx, f.owner, stop, at); err != nil {
					t.Fatal(err)
				}
				a.SavedAction, a.AutoUpdate, resume = "resume", nil, true
			case "private prompt":
				a.PrivatePrompt = true
			case "combined on active":
				a.SavedAction, resume = "resume_and_update", true
			}
			before, err := s.UsageMonitors(ctx, f.owner, f.workerID)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetSavedUsageMonitor(ctx, owner, a, resume, at); scenario == "active update" {
				if err != nil {
					t.Fatal(err)
				}
				m := getMonitor(t, s, f)
				if !m.PrivatePrompt || !m.AutoUpdate || m.Binding != a.Binding || m.NextCheck != before[0].NextCheck {
					t.Fatalf("active update changed unrelated settings: %+v", m)
				}
				a.Revision = m.Revision
				if err := s.SetSavedUsageMonitor(ctx, owner, a, resume, at.Add(time.Second)); err != nil || getMonitor(t, s, f) != m {
					t.Fatalf("repeated update reset an already active preference: %v", err)
				}
				return
			} else if err == nil {
				t.Fatal("ineligible choice was accepted")
			}
			after, err := s.UsageMonitors(ctx, f.owner, f.workerID)
			if err != nil || len(before) != len(after) || len(before) > 0 && before[0] != after[0] {
				t.Fatalf("refusal changed the saved selection: %+v, %v", after, err)
			}
		})
	}
}
