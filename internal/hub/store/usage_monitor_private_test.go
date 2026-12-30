package store

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func privatePromptFixture(t *testing.T, s *Store, now time.Time, scenario string) monitorFixture {
	t.Helper()
	f := seedMonitor(t, s, "private-prompt-owner", 1, now.Add(-time.Second))
	report := f.newer(now)
	a := &report.Accounts[0]
	a.Source, a.SourceSessionID, a.NativeLabel = "claude-account", "", "private@example.invalid"
	a.ObservedAt, a.Windows = now.UnixMilli(), nil
	row := &report.Sessions[0]
	switch scenario {
	case "no binding":
		row.MonitorBinding = ""
	case "no account":
		row.AccountID = ""
	case "unverified label":
		a.NativeLabel = ""
	case "custom endpoint":
		row.AuthMode, row.CustomEndpoint = "api", true
	case "another provider":
		row.Provider = "Other"
	case "Codex":
		row.Harness, row.Provider = "codex", "OpenAI"
		a.Provider, a.Source = "OpenAI", "codex-account"
	}
	f.session = *row
	f.report = report
	if err := s.SaveUsage(t.Context(), f.workerID, f.owner, report, now); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestUsageMonitorPrivatePromptSelection(t *testing.T) {
	for _, scenario := range []string{"new choice", "legacy form", "previous selection", "no binding", "no account", "unverified label", "custom endpoint", "another provider", "Codex", "stale snapshot"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Millisecond)
			s := openTest(t)
			f := privatePromptFixture(t, s, now, scenario)
			args := f.args()
			args.PrivatePrompt = scenario != "legacy form"
			if scenario == "previous selection" {
				markMonitor(t, s, f, now)
			}
			if scenario == "stale snapshot" {
				now = now.Add(11 * time.Minute)
			}
			err := s.SetUsageMonitor(ctx, f.owner, args, now)
			if scenario == "new choice" || scenario == "legacy form" {
				if err != nil {
					t.Fatal(err)
				}
				m := getMonitor(t, s, f)
				if m.PrivatePrompt != args.PrivatePrompt || m.AutoUpdate || claimMonitor(t, s, now).PrivatePrompt != args.PrivatePrompt {
					t.Fatal("private prompt authority was not bound to the exact new choice")
				}
			} else {
				if err == nil {
					t.Fatal("unverified or earlier selection acquired private authority")
				}
				if scenario == "previous selection" && getMonitor(t, s, f).PrivatePrompt {
					t.Fatal("old designation was silently upgraded")
				}
			}
		})
	}
}

func TestUsageMonitorPrivatePromptLifecycle(t *testing.T) {
	for _, scenario := range []string{"resume with choice", "resume without choice", "restore"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Millisecond)
			s := openTest(t)
			f := privatePromptFixture(t, s, now, "")
			args := f.args()
			args.PrivatePrompt = true
			if err := s.SetUsageMonitor(ctx, f.owner, args, now); err != nil {
				t.Fatal(err)
			}
			for _, enabled := range []bool{true, false} {
				a := f.args()
				a.AutoUpdate = &enabled
				a.Revision = getMonitor(t, s, f).Revision
				if err := s.SetUsageMonitor(ctx, f.owner, a, now); err != nil {
					t.Fatal(err)
				}
				if m := getMonitor(t, s, f); m.AutoUpdate != enabled || !m.PrivatePrompt {
					t.Fatal("maintenance edit changed prompt authority")
				}
			}
			old := getMonitor(t, s, f)
			if scenario == "restore" {
				if err := suspendRestoredUsageMonitors(ctx, s.db); err != nil {
					t.Fatal(err)
				}
			} else {
				job := claimMonitor(t, s, now)
				if err := s.FinishUsageMonitor(ctx, job, "changed", now); err != nil {
					t.Fatal(err)
				}
			}
			if m := getMonitor(t, s, f); m.PrivatePrompt || m.NextCheck != 0 {
				t.Fatal("retirement retained real private authority")
			}
			if scenario == "restore" {
				return
			}
			args.Revision = old.Revision
			args.PrivatePrompt = scenario == "resume with choice"
			if err := s.SetUsageMonitor(ctx, f.owner, args, now, func(Execer) error { return errors.New("audit unavailable") }); err == nil || getMonitor(t, s, f).PrivatePrompt {
				t.Fatal("failed audit altered authority")
			}
			if err := s.SetUsageMonitor(ctx, f.owner, args, now); err != nil {
				t.Fatal(err)
			}
			m := getMonitor(t, s, f)
			if m.PrivatePrompt != args.PrivatePrompt || m.AutoUpdate || m.Revision == old.Revision {
				t.Fatal("new choice inherited the old private grant")
			}
		})
	}
}

func TestUsageMonitorPrivatePromptMigration(t *testing.T) {
	dir := t.TempDir()
	old := openBefore(t, dir, "0069")
	now := time.Now().UTC().Truncate(time.Millisecond)
	// Today's code writes the fixture; its later columns are only there for it.
	later := func(change string) {
		for _, column := range []string{"monitor_seat", "monitor_conversation"} {
			if _, err := old.db.ExecContext(t.Context(), fmt.Sprintf(change, column)); err != nil {
				t.Fatal(err)
			}
		}
	}
	later(`ALTER TABLE usage_sessions ADD COLUMN %s TEXT NOT NULL DEFAULT ''`)
	f := privatePromptFixture(t, old, now, "")
	later(`ALTER TABLE usage_sessions DROP COLUMN %s`)
	a := f.args()
	revision := NewID()
	_, err := old.db.ExecContext(t.Context(), `INSERT INTO usage_monitors
		(session_id,owner_id,worker_id,name,account_id,provider,harness,auth_mode,binding,revision,status,next_check,auto_update)
		VALUES (?,?,?,?,?,'Anthropic','claude','subscription',?,?,'pending',?,1)`,
		a.SessionID, f.owner, f.workerID, f.session.Name, a.AccountID, a.Binding, revision, now.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	m := getMonitor(t, s, f)
	if m.PrivatePrompt || !m.AutoUpdate || m.Revision != revision || m.NextCheck != now.UnixMilli() || m.Binding != a.Binding {
		t.Fatal("migration changed existing consent or granted private prompts")
	}
	if claimMonitor(t, s, now).PrivatePrompt {
		t.Fatal("migration authorized a private prompt")
	}
}

func TestUsageMonitorAllowPrivateRefreshOnActiveSelection(t *testing.T) {
	for _, scenario := range []string{"allow refresh", "updates off", "old form", "previous grant", "stale revision", "other process", "other status", "login warning", "checking monitor", "checking maintenance", "audit failed"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			s := openTest(t)
			now := time.Now().UTC().Truncate(time.Millisecond)
			f := privatePromptFixture(t, s, now, "")
			args := f.args()
			args.PrivatePrompt = scenario == "previous grant"
			if err := s.SetUsageMonitor(ctx, f.owner, args, now); err != nil {
				t.Fatal(err)
			}
			args.PrivatePrompt = false
			if scenario != "updates off" {
				choice := args
				choice.AutoUpdate = new(true)
				choice.Revision = getMonitor(t, s, f).Revision
				if err := s.SetUsageMonitor(ctx, f.owner, choice, now); err != nil {
					t.Fatal(err)
				}
			}
			job := claimMonitor(t, s, now)
			status := "not_shared"
			if scenario == "other status" {
				status = "busy"
			}
			if scenario != "checking monitor" {
				if err := s.FinishUsageMonitor(ctx, job, status, now); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "checking maintenance" {
				j := claimMaintenance(t, s, now)
				if ok, err := s.DispatchMaintenance(ctx, j, now); err != nil || !ok {
					t.Fatal("missing dispatched test maintenance")
				}
			}
			if scenario == "other process" {
				args.Binding = ops.UsageID("new-process")
				saveMonitorIdentityObservation(t, s, f, now.Add(time.Second), func(r *ops.UsageSession) { r.MonitorBinding = args.Binding })
			}
			if scenario == "login warning" {
				if _, err := s.db.ExecContext(ctx, "UPDATE usage_monitors SET login_required=1 WHERE session_id=?", args.SessionID); err != nil {
					t.Fatal(err)
				}
			}
			old := getMonitor(t, s, f)
			args.PrivatePrompt = scenario != "old form"
			args.Revision = old.Revision
			if scenario == "stale revision" {
				args.Revision = NewID()
			}
			hold := NewID()
			if _, err := s.db.ExecContext(ctx, `INSERT INTO usage_monitor_prompts(account_id,owner_id,session_id,attempt_id,reserved_at,held) VALUES(?,?,?,?,?,1)`, args.AccountID, f.owner, args.SessionID, hold, now.UnixMilli()); err != nil {
				t.Fatal(err)
			}
			at := now.Add(2 * time.Second)
			audited := 0
			err := s.SetUsageMonitor(ctx, f.owner, args, at, func(Execer) error {
				audited++
				if scenario == "audit failed" {
					return errors.New("audit unavailable")
				}
				return nil
			})
			if scenario != "allow refresh" && scenario != "updates off" {
				if err == nil || getMonitor(t, s, f) != old {
					t.Fatal("unreviewed or in-flight private refresh choice changed state")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := getMonitor(t, s, f)
			want := old
			want.Revision, want.PrivatePrompt, want.Status, want.NextCheck = got.Revision, true, "pending", at.UnixMilli()
			if got != want || got.Revision == old.Revision || audited != 1 {
				t.Fatal("private refresh should change only revision, prompt authority, and scheduling")
			}
			var held bool
			if err := s.db.QueryRowContext(ctx, "SELECT held FROM usage_monitor_prompts WHERE account_id=? AND attempt_id=? AND reserved_at=?", args.AccountID, hold, now.UnixMilli()).Scan(&held); err != nil || !held {
				t.Fatal("private refresh choice cleared a prompt hold")
			}
			if err := s.SetUsageMonitor(ctx, f.owner, args, at); !errors.Is(err, ErrMonitorConflict) {
				t.Fatal("stale choice accepted")
			}
		})
	}
}
