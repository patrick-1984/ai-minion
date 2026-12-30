package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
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
	columns := func(changes ...string) {
		for _, change := range changes {
			if _, err := old.db.ExecContext(t.Context(), `ALTER TABLE `+change); err != nil {
				t.Fatal(err)
			}
		}
	}
	columns(`usage_sessions ADD COLUMN monitor_seat TEXT NOT NULL DEFAULT ''`, `usage_sessions ADD COLUMN monitor_conversation TEXT NOT NULL DEFAULT ''`,
		`usage_monitor_readings ADD COLUMN windows TEXT NOT NULL DEFAULT '[]'`, `usage_monitor_readings ADD COLUMN dated_at INTEGER NOT NULL DEFAULT 0`,
		`usage_monitor_readings DROP COLUMN exhausted_until`)
	if _, err := old.db.ExecContext(t.Context(), `CREATE TABLE usage_native_checks(worker_id,account_id,plan,windows)`); err != nil {
		t.Fatal(err)
	}
	f := privatePromptFixture(t, old, now, "")
	if _, err := old.db.ExecContext(t.Context(), `DROP TABLE usage_native_checks`); err != nil {
		t.Fatal(err)
	}
	columns(`usage_sessions DROP COLUMN monitor_seat`, `usage_sessions DROP COLUMN monitor_conversation`,
		`usage_monitor_readings DROP COLUMN windows`, `usage_monitor_readings DROP COLUMN dated_at`,
		`usage_monitor_readings ADD COLUMN exhausted_until INTEGER NOT NULL DEFAULT 0`)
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

// What an earlier Hub knew keeps suppressing work after the upgrade: the
// allowance that is used up and the clear that may have run.
func TestUsageMonitorUpgradeKeepsItsGuards(t *testing.T) {
	for name, shown := range map[string]ops.UsageAccount{
		"shown": {Source: "claude-statusline", Windows: []ops.UsageWindow{{UsedPercent: new(100.0)}}},
		// Another Worker is the chosen source: this reading was never shown.
		"hidden": {Source: "native-account"},
		// Its reset was not known: the next reading says more.
		"no reset": {Source: "native-account"},
	} {
		t.Run(name, func(t *testing.T) { testMonitorUpgradeGuards(t, shown, name == "no reset") })
	}
}

func testMonitorUpgradeGuards(t *testing.T, shown ops.UsageAccount, unknownReset bool) {
	dir, ctx := t.TempDir(), t.Context()
	old := openBefore(t, dir, "0077")
	now := time.Now().UTC().Truncate(time.Millisecond)
	owner, account := "monitor-upgrade", ops.UsageID("upgrade-account")
	workerID := monitorWorker(t, old, owner, 1)
	shown.ID, shown.Provider, shown.AuthMode, shown.ObservedAt = account, "Anthropic", "subscription", now.UnixMilli()
	for i, w := range shown.Windows {
		shown.Windows[i] = insightReportWindow("general", 5*time.Hour, now.Add(4*time.Hour), *w.UsedPercent)
	}
	body, err := json.Marshal(shown)
	if err != nil {
		t.Fatal(err)
	}
	until := now.Add(4 * time.Hour).UnixMilli()
	if unknownReset {
		until = math.MaxInt64
	}
	for _, insert := range []struct {
		statement string
		args      []any
	}{
		{`INSERT INTO usage_accounts(worker_id,account_id,observed_at,body) VALUES(?,?,?,?)`, []any{workerID, account, now.UnixMilli(), string(body)}},
		{`INSERT INTO usage_monitor_readings(worker_id,account_id,provider,observed_at,valid_until,exhausted_until,measured_at) VALUES(?,?,'Anthropic',?,?,?,?)`,
			[]any{workerID, account, now.UnixMilli(), until, until, now.UnixMilli()}},
		{`INSERT INTO usage_monitors(session_id,owner_id,worker_id,name,account_id,provider,harness,auth_mode,binding,revision,status,next_check,clear_status,last_clear_check)
			VALUES('session',?,?,'name',?,'Anthropic','claude','subscription','binding','revision','pending',?,'uncertain',?)`,
			[]any{owner, workerID, account, now.UnixMilli(), now.UnixMilli()}},
	} {
		if _, err := old.db.ExecContext(ctx, insert.statement, insert.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	job := MonitorJob{UsageMonitor: ops.UsageMonitor{WorkerID: workerID, AccountID: account, Provider: "Anthropic"}, OwnerID: owner}
	for after, exhausted := range map[time.Duration]bool{time.Hour: true, 4*time.Hour + time.Minute: unknownReset} {
		evidence, err := readUsageMonitorEvidence(ctx, s.db, job, now.Add(after))
		if err != nil || evidence.exhausted != exhausted || evidence.measured == 0 || evidence.dated != 0 {
			t.Fatalf("after %v: %+v, %v", after, evidence, err)
		}
	}
	var sent int64
	if err := s.db.QueryRowContext(ctx, `SELECT clear_sent_at FROM usage_monitors`).Scan(&sent); err != nil || sent != now.UnixMilli() {
		t.Fatalf("the unconfirmed clear was forgotten: %d, %v", sent, err)
	}
	if !unknownReset {
		return
	}
	later := now.Add(5 * time.Hour)
	shown.Source, shown.ObservedAt = "claude-usage", later.UnixMilli()
	shown.Windows = []ops.UsageWindow{insightReportWindow("general", 5*time.Hour, later.Add(4*time.Hour), 7)}
	if err := s.Tx(ctx, func(tx *sql.Tx) error { return saveMonitorReading(ctx, tx, workerID, shown, false) }); err != nil {
		t.Fatal(err)
	}
	if evidence, err := readUsageMonitorEvidence(ctx, s.db, job, later); err != nil || evidence.exhausted {
		t.Fatalf("used up for good: %+v, %v", evidence, err)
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
