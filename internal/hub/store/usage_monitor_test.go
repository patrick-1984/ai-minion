package store

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

type monitorFixture struct {
	workerID string
	owner    string
	session  ops.UsageSession
	report   ops.UsageReport
}

func monitorWorker(t *testing.T, s *Store, owner string, key byte) string {
	t.Helper()
	ctx := t.Context()
	workerID := NewID()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO users(id,username,created_at,updated_at) VALUES (?,?,1,1)`, owner, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO user_roles(user_id,role,source) VALUES (?,'user','local')`, owner); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertWorker(ctx, nil, worker(workerID, key, owner, "worker-"+owner)); err != nil {
		t.Fatal(err)
	}
	return workerID
}

func seedMonitor(t *testing.T, s *Store, owner string, key byte, now time.Time) monitorFixture {
	t.Helper()
	ctx := t.Context()
	workerID := monitorWorker(t, s, owner, key)
	account := ops.UsageID("subscription", "Anthropic", "fixture-account")
	session := ops.UsageSession{
		ID: ops.UsageID("fixture-session", owner), Name: "fixture-" + owner, Provider: "Anthropic",
		Harness: "claude", AuthMode: "subscription", AccountID: account,
		MonitorBinding: ops.UsageID("fixture-binding", owner),
		ObservedAt:     now.UnixMilli(), Source: "session-host",
	}
	used := 20.0
	reset := now.Add(time.Hour).UnixMilli()
	report := ops.UsageReport{
		Version: ops.UsageVersion, Complete: true, ObservedAt: now.UnixMilli(),
		Sessions: []ops.UsageSession{session}, Accounts: []ops.UsageAccount{{
			ID: account, SourceSessionID: session.ID, Provider: "Anthropic", AuthMode: "subscription", Source: "claude-statusline",
			ObservedAt: now.Add(-20 * time.Minute).UnixMilli(),
			Windows:    []ops.UsageWindow{{Scope: "fixture", Period: "rolling", UsedPercent: &used, ResetsAt: &reset}},
		}},
	}
	if err := s.SaveUsage(ctx, workerID, owner, report, now); err != nil {
		t.Fatal(err)
	}
	return monitorFixture{workerID, owner, session, report}
}

func (f monitorFixture) args() ops.UsageMonitorSetArgs {
	return ops.UsageMonitorSetArgs{WorkerID: f.workerID, SessionID: ops.UsageID("hub-session", f.workerID, f.session.ID),
		AccountID: f.session.AccountID, Binding: f.session.MonitorBinding, Enabled: true}
}

func (f monitorFixture) newer(now time.Time) ops.UsageReport {
	r := f.report
	r.ObservedAt = now.UnixMilli()
	r.Sessions = append([]ops.UsageSession(nil), r.Sessions...)
	r.Sessions[0].ObservedAt = r.ObservedAt
	r.Accounts = append([]ops.UsageAccount(nil), r.Accounts...)
	return r
}

func markMonitor(t *testing.T, s *Store, f monitorFixture, now time.Time) {
	t.Helper()
	if err := s.SetUsageMonitor(t.Context(), f.owner, f.args(), now); err != nil {
		t.Fatal(err)
	}
}

func getMonitor(t *testing.T, s *Store, f monitorFixture) ops.UsageMonitor {
	t.Helper()
	rows, err := s.UsageMonitors(t.Context(), f.owner, f.workerID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("monitor count %d, error %v", len(rows), err)
	}
	return rows[0]
}

func claimMonitor(t *testing.T, s *Store, now time.Time) MonitorJob {
	t.Helper()
	job, err := s.ClaimUsageMonitor(t.Context(), now)
	if err != nil || job.AttemptID == "" {
		t.Fatalf("want a claim, got status %q, err %v", job.Status, err)
	}
	job.AccountVerified = true // The synthetic Worker confirmed this exact profile.
	return job
}

func TestUsageMonitorOwnerAndRevisionFence(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := seedMonitor(t, s, "monitor-owner", 1, now)
	args := f.args()
	if err := s.SetUsageMonitor(ctx, "somebody-else", args, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-owner enable: %v", err)
	}
	moved := args
	moved.Binding = ops.UsageID("another fixture")
	if err := s.SetUsageMonitor(ctx, f.owner, moved, now); !errors.Is(err, ErrMonitorConflict) {
		t.Fatalf("stale binding: %v", err)
	}

	action := "usage.monitor.test"
	record := func(ex Execer) error {
		return s.InsertAudit(ctx, ex, AuditRow{ID: NewID(), TS: now.UnixMilli(), Actor: f.owner,
			Action: action, Target: args.SessionID, Outcome: "success"})
	}
	wantRollback := errors.New("audit unavailable")
	if err := s.SetUsageMonitor(ctx, f.owner, args, now, func(ex Execer) error {
		if err := record(ex); err != nil {
			return err
		}
		return wantRollback
	}); !errors.Is(err, wantRollback) {
		t.Fatalf("audit rollback: %v", err)
	}
	mons, err := s.UsageMonitors(ctx, f.owner, "")
	if err != nil || len(mons) != 0 {
		t.Fatalf("rolled-back monitor: %d, %v", len(mons), err)
	}
	for range 2 {
		if err := s.SetUsageMonitor(ctx, f.owner, args, now, record); err != nil {
			t.Fatal(err)
		}
	}
	m := getMonitor(t, s, f)
	audits, err := s.ListAudit(ctx, AuditQuery{Action: action, Limit: 10})
	if err != nil || len(audits) != 1 {
		t.Fatalf("idempotent audit count: %d, %v", len(audits), err)
	}

	ended := f.newer(now.Add(time.Second))
	ended.Sessions = nil
	if err := s.SaveUsage(ctx, f.workerID, f.owner, ended, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := getMonitor(t, s, f); got.Status != "ended" || got.Revision != m.Revision {
		t.Fatalf("ended monitor: %+v", got)
	}
	remove := ops.UsageMonitorSetArgs{WorkerID: f.workerID, SessionID: args.SessionID, Revision: NewID()}
	if err := s.SetUsageMonitor(ctx, f.owner, remove, now, record); !errors.Is(err, ErrMonitorConflict) {
		t.Fatalf("removed monitor using another revision: %v", err)
	}
	remove.Revision = m.Revision
	if err := s.SetUsageMonitor(ctx, f.owner, remove, now, record); err != nil {
		t.Fatal(err)
	}
	audits, err = s.ListAudit(ctx, AuditQuery{Action: action, Limit: 10})
	if err != nil || len(audits) != 2 {
		t.Fatalf("state-change audit count: %d, %v", len(audits), err)
	}
}

func TestUsageMonitorConcurrentReservationsAndUncertainAcrossRestart(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	now := time.Now().UTC().Truncate(time.Millisecond)
	a, b := seedMonitor(t, s, "monitor-a", 1, now), seedMonitor(t, s, "monitor-b", 2, now)
	markMonitor(t, s, a, now)
	markMonitor(t, s, b, now)
	type claim struct {
		job MonitorJob
		err error
	}
	var wg sync.WaitGroup
	gate := make(chan struct{})
	claims := make(chan claim, 2)
	for range 2 {
		wg.Go(func() {
			<-gate
			job, err := s.ClaimUsageMonitor(ctx, now)
			claims <- claim{job, err}
		})
	}
	close(gate)
	wg.Wait()
	close(claims)
	var jobs []MonitorJob
	for c := range claims {
		if c.err != nil || c.job.AttemptID == "" {
			t.Fatalf("concurrent claim: %v, %v", c.job.AttemptID != "", c.err)
		}
		c.job.AccountVerified = true
		jobs = append(jobs, c.job)
	}
	if jobs[0].SessionID == jobs[1].SessionID || jobs[0].AccountID != jobs[1].AccountID {
		t.Fatal("wanted distinct sessions for the same account")
	}
	type reservation struct {
		job MonitorJob
		ok  bool
		err error
	}
	gate = make(chan struct{})
	reservations := make(chan reservation, len(jobs))
	for _, job := range jobs {
		wg.Go(func() {
			<-gate
			ok, err := s.ReserveUsagePrompt(ctx, job, now)
			reservations <- reservation{job, ok, err}
		})
	}
	close(gate)
	wg.Wait()
	close(reservations)
	var winner MonitorJob
	var count int
	for r := range reservations {
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.ok {
			winner = r.job
			count++
		}
	}
	if count != 1 {
		t.Fatalf("account reservations = %d, want one", count)
	}
	if ok, err := s.MonitorCurrent(ctx, winner, now); err != nil || !ok {
		t.Fatalf("winner fenced: %t, %v", ok, err)
	}
	if ok, err := s.ReserveUsagePrompt(ctx, winner, now); err != nil || ok {
		t.Fatalf("repeat reservation: %t, %v", ok, err)
	}
	// Fail between the committed reservation and the outcome. A restart
	// cannot distinguish this case from a delivered prompt with a lost reply.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	later := now.Add(30 * time.Minute)
	for range 2 {
		job := claimMonitor(t, s, later)
		if ok, err := s.ReserveUsagePrompt(ctx, job, later); err != nil || ok {
			t.Fatalf("uncertain reservation restarted: %t, %v", ok, err)
		}
	}
	for _, f := range []monitorFixture{a, b} {
		m := getMonitor(t, s, f)
		if m.Status != "uncertain" {
			t.Fatalf("restart status = %q", m.Status)
		}
	}
	if err := s.FinishUsageMonitor(ctx, winner, "failed", later); err != nil {
		t.Fatal(err)
	}
	job := claimMonitor(t, s, later.Add(usageMonitorInterval))
	if ok, err := s.ReserveUsagePrompt(ctx, job, later.Add(usageMonitorInterval)); err != nil || ok {
		t.Fatalf("late stale completion lifted the hold: %t, %v", ok, err)
	}
}

func TestUsageMonitorFreshnessAndLateEvidence(t *testing.T) {
	for _, tc := range []struct {
		name      string
		late      bool
		activity  string
		unrelated bool
		want      string
	}{
		{name: "fresh account on another Worker", want: "fresh"},
		{name: "late evidence fences reserved prompt", late: true, want: "fresh"},
		{name: "recent native account turn", activity: "turn_finished", want: "recent"},
		{name: "another session just started a turn", activity: "turn_started", want: "recent"},
		{name: "another session has subagent work", activity: "subagent_started", want: "recent"},
		{name: "unrelated account is not proof", unrelated: true, want: "checking"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s := openTest(t)
			now := time.Now().UTC().Truncate(time.Millisecond)
			a, b := seedMonitor(t, s, "monitor-a", 1, now), seedMonitor(t, s, "monitor-b", 2, now)
			markMonitor(t, s, a, now)
			job := claimMonitor(t, s, now)
			if tc.late {
				if ok, err := s.ReserveUsagePrompt(ctx, job, now); err != nil || !ok {
					t.Fatalf("initial stale reservation: %t, %v", ok, err)
				}
			}
			after := now.Add(time.Second)
			report := b.newer(after)
			if tc.activity != "" {
				report.Events = []ops.UsageEvent{{ID: ops.UsageID("fixture-turn"), SessionID: b.session.ID,
					AccountID: b.session.AccountID, Seq: 1, Kind: tc.activity, Source: "claude-hook", ObservedAt: after.UnixMilli()}}
			} else {
				report.Accounts[0].ObservedAt = after.UnixMilli()
				if tc.unrelated {
					report.Accounts[0].ID = ops.UsageID("other-account")
					report.Sessions[0].AccountID = report.Accounts[0].ID
				}
			}
			if err := s.SaveUsage(ctx, b.workerID, b.owner, report, after); err != nil {
				t.Fatal(err)
			}
			if tc.late {
				if ok, err := s.MonitorCurrent(ctx, job, after); err != nil || ok {
					t.Fatalf("late observation failed to fence send: %t, %v", ok, err)
				}
			} else if ok, err := s.ReserveUsagePrompt(ctx, job, after); err != nil || ok != tc.unrelated {
				t.Fatalf("qualification result = %t, err %v", ok, err)
			}
			m := getMonitor(t, s, a)
			if m.Status != tc.want || m.LastEvidence != a.report.Accounts[0].ObservedAt {
				t.Fatalf("status/provenance = %q/%d, expected %q/%d", m.Status, m.LastEvidence, tc.want, a.report.Accounts[0].ObservedAt)
			}
		})
	}
}

func TestUsageMonitorSignOutSurvivesBlankAccountAndUnavailableCheck(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := seedMonitor(t, s, "monitor-signed-out", 1, now)
	markMonitor(t, s, f, now)
	// The profile can stop reporting an account but still identify the exact
	// same foreground process and terminal.
	next := now.Add(time.Second)
	report := f.newer(next)
	report.Sessions[0].AccountID = ""
	report.Sessions[0].AuthMode = "unknown"
	report.Accounts = nil
	if err := s.SaveUsage(ctx, f.workerID, f.owner, report, next); err != nil {
		t.Fatal(err)
	}
	job := claimMonitor(t, s, next)
	if job.AccountID != f.session.AccountID {
		t.Fatal("selected account silently changed to blank")
	}
	if ok, err := s.MonitorCurrent(ctx, job, next); err != nil || !ok {
		t.Fatalf("same binding cannot check sign-out: %t, %v", ok, err)
	}
	if err := s.FinishUsageMonitor(ctx, job, "signed_out", next); err != nil {
		t.Fatal(err)
	}
	next = next.Add(usageMonitorInterval)
	job = claimMonitor(t, s, next)
	job.AccountVerified = false
	if err := s.FinishUsageMonitor(ctx, job, "unavailable", next); err != nil {
		t.Fatal(err)
	}
	if got := getMonitor(t, s, f); !got.LoginRequired || got.Status != "unavailable" {
		t.Fatalf("lost confirmed sign-out on missing evidence: %+v", got)
	}
	next = next.Add(usageMonitorInterval)
	job = claimMonitor(t, s, next)
	if err := s.FinishUsageMonitor(ctx, job, "busy", next); err != nil {
		t.Fatal(err)
	}
	if got := getMonitor(t, s, f); got.LoginRequired || got.Status != "busy" {
		t.Fatalf("affirmative matching check did not clear the alert: %+v", got)
	}
}

func TestUsageMonitorUnknownDesignationDoesNotUpgrade(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := seedMonitor(t, s, "monitor-unknown", 1, now)
	blank := f.newer(now.Add(time.Second))
	blank.Sessions[0].AccountID, blank.Sessions[0].AuthMode = "", "unknown"
	blank.Accounts = nil
	if err := s.SaveUsage(ctx, f.workerID, f.owner, blank, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	args := f.args()
	args.AccountID = ""
	if err := s.SetUsageMonitor(ctx, f.owner, args, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	if err := s.SaveUsage(ctx, f.workerID, f.owner, f.newer(now), now); err != nil {
		t.Fatal(err)
	}
	job, err := s.ClaimUsageMonitor(ctx, now)
	if err != nil || job.AttemptID != "" || job.SessionID != args.SessionID || job.Status != "reselect" {
		t.Fatalf("unknown designation upgraded: %+v, %v", job, err)
	}
	if m := getMonitor(t, s, f); m.AccountID != "" || m.NextCheck != 0 {
		t.Fatalf("persisted an implicit upgrade: %+v", m)
	}
}

func TestUsageMonitorReassignmentFencesCurrentAttempt(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	a, b := seedMonitor(t, s, "monitor-a", 1, now), seedMonitor(t, s, "monitor-b", 2, now)
	markMonitor(t, s, a, now)
	job := claimMonitor(t, s, now)
	if _, err := s.db.ExecContext(ctx, `UPDATE workers SET owner_id=? WHERE id=?`, b.owner, a.workerID); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.MonitorCurrent(ctx, job, now); err != nil || ok {
		t.Fatalf("reassigned Worker current: %t, %v", ok, err)
	}
	for _, owner := range []string{a.owner, b.owner} {
		rows, err := s.UsageMonitors(ctx, owner, a.workerID)
		if err != nil || len(rows) != 0 {
			t.Fatalf("designation crossed reassignment: %d, %v", len(rows), err)
		}
	}
}

func TestUsageMonitorRestoreSuspendsActiveSelection(t *testing.T) {
	h := newIDHub(t, IdentityStateNone)
	s := h.s
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := seedMonitor(t, s, "monitor-restore", 1, now)
	markMonitor(t, s, f, now)
	job := claimMonitor(t, s, now)
	if ok, err := s.ReserveUsagePrompt(ctx, job, now); err != nil || !ok {
		t.Fatalf("test reservation: %t, %v", ok, err)
	}
	archive := filepath.Join(t.TempDir(), "monitor.tar.gz")
	if _, err := Backup(ctx, s.Dir(), archive, "dev"); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "restored")
	if _, err := Restore(ctx, archive, target, false); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = restored.Close() }()
	later := now.Add(time.Hour)
	m := getMonitor(t, restored, f)
	if m.Status != "paused" || m.NextCheck != 0 || m.Revision != job.Revision {
		t.Fatalf("restored selection not safely held: %+v", m)
	}
	if got, err := restored.ClaimUsageMonitor(ctx, later); err != nil || got.SessionID != "" {
		t.Fatalf("restored selection scheduled: %+v, %v", got, err)
	}
	if ok, err := restored.MonitorCurrent(ctx, job, later); err != nil || ok {
		t.Fatalf("restored reservation remained current: %t, %v", ok, err)
	}
	if err := restored.SetUsageMonitor(ctx, f.owner, ops.UsageMonitorSetArgs{
		WorkerID: f.workerID, SessionID: m.SessionID, Revision: m.Revision,
	}, later); err != nil {
		t.Fatal(err)
	}
	markMonitor(t, restored, f, later)
	if fresh := claimMonitor(t, restored, later); fresh.Revision == m.Revision || fresh.AttemptID == job.AttemptID {
		t.Fatal("fresh opt-in after restore reused old authority")
	}
}

func TestUsageMonitorWorkPauseAndOwnerRoleWithdrawal(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := seedMonitor(t, s, "monitor-paused", 1, now)
	markMonitor(t, s, f, now)
	job := claimMonitor(t, s, now)
	if err := s.FinishUsageMonitor(ctx, job, "paused", now); err != nil {
		t.Fatal(err)
	}
	if got := getMonitor(t, s, f); got.Status != "paused" || got.NextCheck != now.Add(usageMonitorInterval).UnixMilli() {
		t.Fatalf("work pause did not defer the monitor: %+v", got)
	}
	later := now.Add(usageMonitorInterval)
	job = claimMonitor(t, s, later)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM user_roles WHERE user_id=?`, f.owner); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.MonitorCurrent(ctx, job, later); err != nil || ok {
		t.Fatalf("withdrawn authority remained current: %t, %v", ok, err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO user_roles(user_id,role,source) VALUES (?,'user','local')`, f.owner); err != nil {
		t.Fatal(err)
	}
	got := getMonitor(t, s, f)
	if got.Status != "forbidden" || got.NextCheck != 0 {
		t.Fatalf("returning role silently rearmed a monitor: %+v", got)
	}
}

func TestUsageMonitorLegacyRestoreDoesNotCreateDesignations(t *testing.T) {
	oldMigrations := fstest.MapFS{}
	entries, err := hubMigrations.ReadDir(migrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() >= "0066" {
			continue
		}
		path := migrationsDir + "/" + entry.Name()
		data, err := hubMigrations.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		oldMigrations[path] = &fstest.MapFile{Data: data}
	}
	ctx := t.Context()
	legacy := WithMigrations(oldMigrations, migrationsDir)
	source, err := Open(t.TempDir(), legacy)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = source.Close() }()
	now := time.Now().UTC().Truncate(time.Millisecond)
	// Use the original account schema, never the latest collector on an old store.
	f := monitorFixture{owner: "monitor-legacy"}
	f.workerID = monitorWorker(t, source, f.owner, 1)
	f.session.AccountID = ops.UsageID("legacy")
	body, err := json.Marshal(ops.UsageAccount{ID: f.session.AccountID, Provider: "Anthropic",
		AuthMode: "subscription", Source: "claude-statusline", ObservedAt: now.UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.db.ExecContext(ctx, `INSERT INTO usage_accounts(worker_id,account_id,observed_at,body) VALUES(?,?,?,?)`, f.workerID, f.session.AccountID, now.UnixMilli(), string(body)); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "legacy.tar.gz")
	m, err := Backup(ctx, source.Dir(), archive, "dev", legacy)
	if err != nil || m.SchemaVersion != 65 {
		t.Fatalf("legacy backup schema: %d, %v", m.SchemaVersion, err)
	}
	target := filepath.Join(t.TempDir(), "restored")
	if _, err := Restore(ctx, archive, target, false); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = restored.Close() }()
	if got, err := restored.ClaimUsageMonitor(ctx, now); err != nil || got.SessionID != "" {
		t.Fatalf("legacy observation became a monitor: %+v, %v", got, err)
	}
	usage, err := restored.ReadUsage(ctx, []ops.WorkerInfo{{ID: f.workerID, OwnerID: f.owner}},
		f.owner, ops.UsageListArgs{Section: "accounts"}, now)
	if err != nil || len(usage.Accounts) != 1 || usage.Accounts[0].ID != f.session.AccountID {
		t.Fatalf("legacy quota observation was lost: %+v, %v", usage.Accounts, err)
	}
}

func TestUsageMonitorPassiveDesignationsCannotReserve(t *testing.T) {
	for _, tc := range []struct {
		name, authMode, binding, want string
		custom                        bool
	}{
		{name: "older Worker", authMode: "subscription", want: "worker_update"},
		{name: "API key", authMode: "api", binding: ops.UsageID("API fixture binding"), want: "unsupported"},
		{name: "custom endpoint", authMode: "api", binding: ops.UsageID("endpoint fixture binding"), custom: true, want: "unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s := openTest(t)
			now := time.Now().UTC().Truncate(time.Millisecond)
			f := seedMonitor(t, s, "monitor-passive", 1, now)
			next := now.Add(time.Second)
			report := f.newer(next)
			report.Sessions[0].AuthMode = tc.authMode
			report.Sessions[0].MonitorBinding = tc.binding
			report.Sessions[0].CustomEndpoint = tc.custom
			f.session = report.Sessions[0]
			if err := s.SaveUsage(ctx, f.workerID, f.owner, report, next); err != nil {
				t.Fatal(err)
			}
			markMonitor(t, s, f, next)
			initial := getMonitor(t, s, f)
			if initial.Status != tc.want {
				t.Fatalf("passive designation status = %q, want %q", initial.Status, tc.want)
			}
			job := claimMonitor(t, s, next)
			if ok, err := s.ReserveUsagePrompt(ctx, job, next); err != nil || ok {
				t.Fatalf("passive designation authorized a prompt: %t, %v", ok, err)
			}
			if m := getMonitor(t, s, f); m.Status != tc.want || m.LastPrompt != 0 {
				t.Fatalf("passive result = %+v", m)
			}
		})
	}
}

func TestUsageMonitorKnownRefusalKeepsCooldownWithoutUncertainty(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := seedMonitor(t, s, "monitor-refusal", 1, now)
	markMonitor(t, s, f, now)
	job := claimMonitor(t, s, now)
	if ok, err := s.ReserveUsagePrompt(ctx, job, now); err != nil || !ok {
		t.Fatalf("initial reservation: %t, %v", ok, err)
	}
	if err := s.FinishUsageMonitor(ctx, job, "busy", now); err != nil {
		t.Fatal(err)
	}
	later := now.Add(usageMonitorInterval)
	job = claimMonitor(t, s, later)
	if ok, err := s.ReserveUsagePrompt(ctx, job, later); err != nil || ok {
		t.Fatalf("duplicate within cooldown: %t, %v", ok, err)
	}
	if got := getMonitor(t, s, f); got.Status != "cooldown" {
		t.Fatalf("known no-send did not leave the plain cooldown: %+v", got)
	}
	later = now.Add(usageMonitorCooldown)
	job = claimMonitor(t, s, later)
	if ok, err := s.ReserveUsagePrompt(ctx, job, later); err != nil || !ok {
		t.Fatalf("known no-send permanently blocked retry: %t, %v", ok, err)
	}
}

func TestUsageMonitorCodexEvidenceRequiresTheSelectedWorker(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	a, b := seedMonitor(t, s, "monitor-a", 1, now), seedMonitor(t, s, "monitor-b", 2, now)
	// Give both Workers the same owner and the same attested subscription.
	// Only the Worker selected on the monitor can supply its displayed evidence.
	if _, err := s.db.ExecContext(ctx, `UPDATE workers SET owner_id=? WHERE id=?`, a.owner, b.workerID); err != nil {
		t.Fatal(err)
	}
	b.owner = a.owner
	account := ops.UsageID("subscription", "OpenAI", "fixture-codex")
	prepare := func(f *monitorFixture) {
		report := f.newer(now.Add(time.Second))
		row := &report.Sessions[0]
		row.Provider, row.Harness, row.AccountID = "OpenAI", "codex", account
		reading := &report.Accounts[0]
		reading.Provider, reading.Source, reading.ID = "OpenAI", "codex-account", account
		f.session = *row
		if err := s.SaveUsage(ctx, f.workerID, f.owner, report, now.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	prepare(&a)
	prepare(&b)
	markMonitor(t, s, a, now.Add(time.Second))
	record := func(f monitorFixture, at time.Time, windows []ops.UsageWindow) {
		lease, err := s.ClaimUsagePoll(ctx, f.workerID, f.owner, at)
		if err != nil || lease.AccountID != account {
			t.Fatalf("native lease: %+v, %v", lease, err)
		}
		reading := ops.UsageAccount{ID: account, Provider: "OpenAI", AuthMode: "subscription",
			Source: "codex-app-server", ObservedAt: at.UnixMilli(), Windows: windows}
		if err := s.CompleteUsagePoll(ctx, lease, &reading, "ready", 0, at); err != nil {
			t.Fatal(err)
		}
	}
	windows := a.report.Accounts[0].Windows
	record(b, now.Add(2*time.Second), windows)
	if m := getMonitor(t, s, a); m.LastEvidence != 0 {
		t.Fatalf("another Worker supplied the selected monitor's evidence: %+v", m)
	}
	record(a, now.Add(6*time.Minute), nil)
	if m := getMonitor(t, s, a); m.LastEvidence != 0 {
		t.Fatalf("native discovery without usable limits qualified: %+v", m)
	}
	at := now.Add(12 * time.Minute)
	record(a, at, windows)
	if m := getMonitor(t, s, a); m.LastEvidence != at.UnixMilli() {
		t.Fatalf("successful native limit observation not shown: %+v", m)
	}
}

func TestUsageMonitorTurnCannotReleaseAnUnmeasuredPrompt(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := seedMonitor(t, s, "monitor-receipt", 1, now)
	markMonitor(t, s, f, now)
	job := claimMonitor(t, s, now)
	if ok, err := s.ReserveUsagePrompt(ctx, job, now); err != nil || !ok {
		t.Fatalf("reserve = %t, %v", ok, err)
	}
	if err := s.FinishUsageMonitor(ctx, job, "awaiting", now); err != nil {
		t.Fatal(err)
	}
	// The monitor's own turn has a hook. The exporter then reports no
	// windows. Neither one proves the account limit has been measured.
	at := now.Add(time.Second)
	report := f.newer(at)
	report.Events = []ops.UsageEvent{{ID: ops.UsageID("monitor-hook"), SessionID: f.session.ID,
		AccountID: f.session.AccountID, Seq: 1, Kind: "turn_finished", Source: "claude-hook", ObservedAt: at.UnixMilli()}}
	report.Accounts[0].ObservedAt, report.Accounts[0].Windows = at.UnixMilli(), nil
	if err := s.SaveUsage(ctx, f.workerID, f.owner, report, at); err != nil {
		t.Fatal(err)
	}
	for _, later := range []time.Time{now.Add(usageMonitorInterval), now.Add(2 * usageMonitorCooldown)} {
		job = claimMonitor(t, s, later)
		if ok, err := s.ReserveUsagePrompt(ctx, job, later); err != nil || ok {
			t.Fatalf("a turn without a quota reading released the hold at %v: %t, %v", later, ok, err)
		}
		if m := getMonitor(t, s, f); m.LastEvidence != f.report.Accounts[0].ObservedAt {
			t.Fatalf("windowless sample advanced quota time to %v", m.LastEvidence)
		}
	}
	// A genuine post-send measurement unlocks a future fallback only after
	// the reading itself has aged out.
	at = now.Add(3 * usageMonitorCooldown)
	report = f.newer(at)
	report.Accounts[0].ObservedAt = at.UnixMilli()
	measured := report.Accounts[0].Windows[0]
	measured.Basis, measured.MeasuredAt = ops.UsageBasisSession, at.UnixMilli()
	report.Accounts[0].Windows = []ops.UsageWindow{measured}
	if err := s.SaveUsage(ctx, f.workerID, f.owner, report, at); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ReserveUsagePrompt(ctx, claimMonitor(t, s, at), at); err != nil || ok || getMonitor(t, s, f).Status != "fresh" {
		t.Fatalf("new reading not recognized: %t, %v", ok, err)
	}
	later := at.Add(usageMonitorCooldown + time.Second)
	if ok, err := s.ReserveUsagePrompt(ctx, claimMonitor(t, s, later), later); err != nil || !ok {
		t.Fatalf("later refresh not possible: %t, %v", ok, err)
	}
}

func TestUsageMonitorPreferredDisplayDoesNotDiscardOtherActivity(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	a, b := seedMonitor(t, s, "preferred", 1, now), seedMonitor(t, s, "parallel", 2, now)
	markMonitor(t, s, a, now)
	if _, err := s.db.ExecContext(ctx, "UPDATE usage_collectors SET preferred_worker=? WHERE account_id=?", a.workerID, a.session.AccountID); err != nil {
		t.Fatal(err)
	}
	at := now.Add(time.Second)
	report := b.newer(at)
	report.Accounts[0].ObservedAt = at.UnixMilli()
	if err := s.SaveUsage(ctx, b.workerID, b.owner, report, at); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ReserveUsagePrompt(ctx, claimMonitor(t, s, at), at); err != nil || ok {
		t.Fatalf("preferred display caused needless paid input: %t, %v", ok, err)
	}
	if got := getMonitor(t, s, a); got.Status != "fresh" || got.LastEvidence != a.report.Accounts[0].ObservedAt {
		t.Fatalf("status or private provenance: %+v", got)
	}
}

func TestUsageMonitorChangedProfileRequiresNewDesignation(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := seedMonitor(t, s, "monitor-changed", 1, now)
	markMonitor(t, s, f, now)
	if err := s.FinishUsageMonitor(ctx, claimMonitor(t, s, now), "changed", now); err != nil {
		t.Fatal(err)
	}
	if job, err := s.ClaimUsageMonitor(ctx, now.Add(2*usageMonitorInterval)); err != nil || job.SessionID != "" {
		t.Fatalf("a replaced account inherited monitoring #%s: %v", job.AttemptID, err)
	}
}

// Report another observation of the same live terminal session, without a new
// quota measurement that could independently prevent a prompt.
func saveMonitorIdentityObservation(t *testing.T, s *Store, f monitorFixture, at time.Time, change func(*ops.UsageSession)) {
	t.Helper()
	report := f.newer(at)
	report.Accounts = nil
	if change != nil {
		change(&report.Sessions[0])
	}
	if err := s.SaveUsage(t.Context(), f.workerID, f.owner, report, at); err != nil {
		t.Fatal(err)
	}
}

func clearMonitorObservedIdentity(row *ops.UsageSession) {
	row.Harness, row.Provider, row.AccountID, row.MonitorBinding = "", "", "", ""
	row.AuthMode = "unknown"
}

func TestUsageMonitorDefersMissingHarness(t *testing.T) {
	for _, when := range []string{"before-claim", "before-prompt-reservation"} {
		t.Run(when, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Millisecond)
			f := seedMonitor(t, s, "monitor-transient-harness", 1, now)
			markMonitor(t, s, f, now)
			selected := getMonitor(t, s, f)
			at := now.Add(time.Second)
			var verified MonitorJob
			if when == "before-prompt-reservation" {
				verified = claimMonitor(t, s, now)
			}
			saveMonitorIdentityObservation(t, s, f, at, clearMonitorObservedIdentity)
			if when == "before-claim" {
				if got, err := s.ClaimUsageMonitor(ctx, at); err != nil || got.SessionID != selected.SessionID || got.AttemptID != "" {
					t.Fatalf("unknown harness opened an inspection attempt: status=%q err=%v", got.Status, err)
				}
			} else if reserved, err := s.ReserveUsagePrompt(ctx, verified, at); err != nil || reserved {
				t.Fatalf("previous verification authorized a prompt after identity became unknown: reserved=%t err=%v", reserved, err)
			}
			deferred := getMonitor(t, s, f)
			if deferred.Status != "unavailable" || deferred.NextCheck <= at.UnixMilli() {
				t.Fatalf("unknown harness must defer without retiring: status=%q next_check=%d", deferred.Status, deferred.NextCheck)
			}
			if deferred.Revision != selected.Revision || deferred.AccountID != selected.AccountID ||
				deferred.Binding != selected.Binding || deferred.Harness != selected.Harness || deferred.LastPrompt != 0 {
				t.Fatal("deferral changed the saved selection or recorded a prompt")
			}

			// Restoring the same attested terminal does not authorize input
			// until the next attempt also receives current Worker verification.
			restored := at.Add(time.Second)
			saveMonitorIdentityObservation(t, s, f, restored, nil)
			due := time.UnixMilli(deferred.NextCheck)
			job, err := s.ClaimUsageMonitor(ctx, due)
			if err != nil || job.AttemptID == "" || job.AccountVerified ||
				job.Revision != selected.Revision || job.AccountID != selected.AccountID || job.Binding != selected.Binding {
				t.Fatalf("matching session did not resume with fresh verification required: status=%q err=%v", job.Status, err)
			}
			if reserved, err := s.ReserveUsagePrompt(ctx, job, due); err != nil || reserved {
				t.Fatalf("the restored report alone authorized a prompt: reserved=%t err=%v", reserved, err)
			}
			due = time.UnixMilli(getMonitor(t, s, f).NextCheck)
			verified = claimMonitor(t, s, due)
			if reserved, err := s.ReserveUsagePrompt(ctx, verified, due); err != nil || !reserved {
				t.Fatalf("the same selection could not resume after exact verification: reserved=%t err=%v", reserved, err)
			}
		})
	}
}

func TestUsageMonitorStillRetiresConfirmedReplacement(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ops.UsageSession)
	}{
		{"harness", func(row *ops.UsageSession) { row.Harness = "codex" }},
		{"provider", func(row *ops.UsageSession) { row.Provider = "OpenAI" }},
		{"profile-or-process-binding", func(row *ops.UsageSession) { row.MonitorBinding = ops.UsageID("new-process") }},
		{"account", func(row *ops.UsageSession) { row.AccountID = ops.UsageID("another-account") }},
		{"missing-harness-with-confirmed-account-change", func(row *ops.UsageSession) {
			row.Harness = ""
			row.AccountID = ops.UsageID("another-account")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Millisecond)
			f := seedMonitor(t, s, "monitor-identity-replacement", 1, now)
			markMonitor(t, s, f, now)
			at := now.Add(time.Second)
			saveMonitorIdentityObservation(t, s, f, at, tc.change)
			got, err := s.ClaimUsageMonitor(ctx, at)
			if err != nil || got.Status != "reselect" || got.AttemptID != "" {
				t.Fatalf("confirmed replacement did not retire the old selection: status=%q err=%v", got.Status, err)
			}
			saved := getMonitor(t, s, f)
			if saved.NextCheck != 0 || saved.AccountID != f.session.AccountID || saved.Binding != f.session.MonitorBinding || saved.LastPrompt != 0 {
				t.Fatal("confirmed replacement changed authorization or remained scheduled")
			}
		})
	}
}

func TestUsageMaintenancePreservesOptInWhenHarnessIsMissing(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := enableMaintenance(t, s, now)
	selected := getMonitor(t, s, f)
	at := now.Add(time.Second)
	saveMonitorIdentityObservation(t, s, f, at, clearMonitorObservedIdentity)
	if got, err := s.ClaimUsageMaintenance(ctx, at); err != nil || got.AttemptID != "" {
		t.Fatalf("unknown harness authorized maintenance: status=%q err=%v", got.UpdateStatus, err)
	}
	if got, err := s.ClaimUsageMonitor(ctx, at); err != nil || got.AttemptID != "" {
		t.Fatalf("unknown harness opened an inspection attempt: status=%q err=%v", got.Status, err)
	}
	deferred := getMonitor(t, s, f)
	if !deferred.AutoUpdate || deferred.Revision != selected.Revision ||
		deferred.Status != "unavailable" || deferred.UpdateStatus != "unavailable" || deferred.NextCheck <= at.UnixMilli() {
		t.Fatalf("unknown harness must preserve both authorizations for later checks: monitor=%q maintenance=%q opted_in=%t next_check=%d",
			deferred.Status, deferred.UpdateStatus, deferred.AutoUpdate, deferred.NextCheck)
	}
	saveMonitorIdentityObservation(t, s, f, at.Add(time.Second), nil)
	due := at.Add(usageMonitorInterval)
	job := claimMaintenance(t, s, due)
	if job.Revision != selected.Revision || job.AccountID != selected.AccountID || job.Binding != selected.Binding {
		t.Fatal("maintenance did not resume for the same verified selection")
	}
	if ok, err := s.DispatchMaintenance(ctx, job, due); err != nil || !ok {
		t.Fatalf("the restored selection could not resume maintenance: admitted=%t err=%v", ok, err)
	}
}

func TestUsageMonitorRearmPreservesAccountCooldown(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := seedMonitor(t, s, "monitor-rearm", 1, now)
	markMonitor(t, s, f, now)
	job := claimMonitor(t, s, now)
	if ok, err := s.ReserveUsagePrompt(ctx, job, now); err != nil || !ok {
		t.Fatalf("reserve = %t, %v", ok, err)
	}
	if err := s.FinishUsageMonitor(ctx, job, "uncertain", now); err != nil {
		t.Fatal(err)
	}
	remove := ops.UsageMonitorSetArgs{WorkerID: f.workerID, SessionID: job.SessionID, Revision: job.Revision}
	if err := s.SetUsageMonitor(ctx, f.owner, remove, now); err != nil {
		t.Fatal(err)
	}
	immediate := now.Add(time.Second)
	markMonitor(t, s, f, immediate)
	if err := s.SetUsageMonitor(ctx, f.owner, remove, immediate); !errors.Is(err, ErrMonitorConflict) {
		t.Fatalf("an old tab withdrew a replacement: %v", err)
	}
	if ok, err := s.ReserveUsagePrompt(ctx, claimMonitor(t, s, immediate), immediate); err != nil || ok || getMonitor(t, s, f).Status != "cooldown" {
		t.Fatalf("rearming bypassed cooldown = %t, %v", ok, err)
	}
	later := now.Add(usageMonitorCooldown)
	if ok, err := s.ReserveUsagePrompt(ctx, claimMonitor(t, s, later), later); err != nil || !ok {
		t.Fatalf("owner could not rearm the monitor = %t, %v", ok, err)
	}
	if ok, err := s.MonitorCurrent(ctx, job, later); err != nil || ok {
		t.Fatalf("an obsolete monitor became current = %t, %v", ok, err)
	}
}

func TestUsageMonitorMeasurementBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"exhausted", "exhausted"}, {"remaining zero", "exhausted"},
		{"clock skew", "unavailable"}, {"recent at boundary", "fresh"}, {"unverified", "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Millisecond)
			f := seedMonitor(t, s, "source", 1, now)
			at := now.Add(2 * time.Minute)
			report := f.newer(at)
			a := &report.Accounts[0]
			a.ObservedAt = at.Add(-usageMonitorCooldown - time.Second).UnixMilli()
			switch tc.name {
			case "exhausted":
				a.Windows[0].UsedPercent = new(100.0)
			case "remaining zero":
				a.Windows[0].UsedPercent = nil
				a.Windows[0].Limit = new(15.0)
				a.Windows[0].Remaining = new(0.0)
			case "clock skew":
				report.ObservedAt = at.Add(time.Minute).UnixMilli()
				a.ObservedAt = report.ObservedAt
			case "recent at boundary":
				a.ObservedAt = at.Add(-usageMonitorCooldown).UnixMilli()
			}
			if err := s.SaveUsage(ctx, f.workerID, f.owner, report, at); err != nil {
				t.Fatal(err)
			}
			markMonitor(t, s, f, at)
			job := claimMonitor(t, s, at)
			job.AccountVerified = tc.name != "unverified"
			if ok, err := s.ReserveUsagePrompt(ctx, job, at); err != nil || ok {
				t.Fatalf("unexpected reservation: %t, %v", ok, err)
			}
			if m := getMonitor(t, s, f); m.Status != tc.want || m.LastPrompt != 0 {
				t.Fatalf("want %s, got %+v", tc.want, m)
			}
		})
	}
}

func TestUsageMonitorLegacyRedrawCannotAuthorizeInput(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := seedMonitor(t, s, "new-source", 1, now)
	old := seedMonitor(t, s, "older-source", 2, now)
	markMonitor(t, s, f, now)
	job := claimMonitor(t, s, now)
	if ok, err := s.ReserveUsagePrompt(ctx, job, now); err != nil || !ok {
		t.Fatalf("first reservation = %t, %v", ok, err)
	}
	if err := s.FinishUsageMonitor(ctx, job, "awaiting", now); err != nil {
		t.Fatal(err)
	}
	// Simulate an older Worker carrying the last window forward with the
	// time of a redraw. It has no matching process-bound source in this report.
	at := now.Add(time.Minute)
	r := old.newer(at)
	r.Sessions[0].MonitorBinding = ""
	r.Accounts[0].ObservedAt = at.UnixMilli()
	if err := s.SaveUsage(ctx, old.workerID, old.owner, r, at); err != nil {
		t.Fatal(err)
	}
	for _, when := range []time.Time{now.Add(usageMonitorInterval), now.Add(2 * usageMonitorCooldown)} {
		if ok, err := s.ReserveUsagePrompt(ctx, claimMonitor(t, s, when), when); err != nil || ok {
			t.Fatalf("older Worker redraw released a paid hold: %t, %v", ok, err)
		}
	}
	if m := getMonitor(t, s, f); m.Status != "uncertain" {
		t.Fatalf("expected hold, got %q", m.Status)
	}
}

// A status line of a verified process can repeat a reading of unknown age.
// It suppresses a message while it looks fresh. Only a reading with a proven
// time after the message allows another one.
func TestUsageMonitorUndatedRedrawKeepsThePaidHold(t *testing.T) {
	for name, tc := range map[string]struct {
		first bool
		basis string
		age   time.Duration
		again bool
	}{
		"first reading, redraw":         {first: true},
		"stale reading, redraw":         {},
		"measured before the message":   {basis: ops.UsageBasisSession, age: 2 * time.Minute},
		"measured after the message":    {basis: ops.UsageBasisSession, again: true},
		"first reading, measured after": {first: true, basis: ops.UsageBasisSession, again: true},
		"a time without a basis":        {age: time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Millisecond)
			f, peer := seedMonitor(t, s, "monitor-selected", 1, now), seedMonitor(t, s, "monitor-peer", 2, now)
			if tc.first {
				if _, err := s.db.ExecContext(ctx, `DELETE FROM usage_monitor_readings`); err != nil {
					t.Fatal(err)
				}
			}
			markMonitor(t, s, f, now)
			job := claimMonitor(t, s, now)
			if ok, err := s.ReserveUsagePrompt(ctx, job, now); err != nil || !ok {
				t.Fatalf("first reservation: %t, %v", ok, err)
			}
			if err := s.FinishUsageMonitor(ctx, job, "uncertain", now); err != nil {
				t.Fatal(err)
			}
			at := now.Add(time.Minute)
			report := peer.newer(at)
			report.Accounts[0].ObservedAt = at.UnixMilli()
			w := report.Accounts[0].Windows[0]
			w.Basis = tc.basis
			if tc.basis != "" || tc.age != 0 {
				w.MeasuredAt = at.Add(-tc.age).UnixMilli()
			}
			report.Accounts[0].Windows = []ops.UsageWindow{w}
			if err := s.SaveUsage(ctx, peer.workerID, peer.owner, report, at); err != nil {
				t.Fatal(err)
			}
			at = now.Add(usageMonitorInterval)
			if ok, err := s.ReserveUsagePrompt(ctx, claimMonitor(t, s, at), at); err != nil || ok || getMonitor(t, s, f).Status != "fresh" {
				t.Fatalf("the reading did not suppress a message: %t, %v", ok, err)
			}
			at = now.Add(2 * usageMonitorCooldown)
			if ok, err := s.ReserveUsagePrompt(ctx, claimMonitor(t, s, at), at); err != nil || ok != tc.again {
				t.Fatalf("second message = %t, want %t: %v", ok, tc.again, err)
			}
			if m := getMonitor(t, s, f); !tc.again && m.Status != "uncertain" {
				t.Fatalf("the row does not name the hold: %q", m.Status)
			}
		})
	}
}

// An exhausted allowance stays exhausted until its reset or a later reading
// of the same allowance, whatever other allowances are reported meanwhile.
func TestUsageMonitorExhaustionIsPerAllowance(t *testing.T) {
	const five, week = 5 * time.Hour, 7 * 24 * time.Hour
	for _, elsewhere := range []bool{false, true} {
		s := openTest(t)
		ctx := t.Context()
		now := time.Now().UTC().Truncate(time.Millisecond)
		f := seedMonitor(t, s, "exhausted", 1, now)
		source := f
		if elsewhere {
			source = seedMonitor(t, s, "another-source", 2, now)
		}
		markMonitor(t, s, f, now)
		save := func(f monitorFixture, at time.Time, basis string, w ops.UsageWindow) {
			t.Helper()
			if w.Basis = basis; basis != "" {
				w.MeasuredAt = at.UnixMilli()
			}
			report := f.newer(at)
			report.Accounts[0].ObservedAt = at.UnixMilli()
			report.Accounts[0].Windows = []ops.UsageWindow{w}
			if err := s.SaveUsage(ctx, f.workerID, f.owner, report, at); err != nil {
				t.Fatal(err)
			}
		}
		reserve := func(at time.Time, want string) {
			t.Helper()
			ok, err := s.ReserveUsagePrompt(ctx, claimMonitor(t, s, at), at)
			if m := getMonitor(t, s, f); err != nil || ok != (want == "checking") || m.Status != want {
				t.Fatalf("from another Worker %t: reserved %t with status %q, want %q: %v", elsewhere, ok, m.Status, want, err)
			}
		}
		reset := now.Add(4 * time.Hour)
		save(f, now.Add(time.Minute), ops.UsageBasisSession, insightReportWindow("general", five, reset, 40))
		// A used-up allowance counts whatever its age.
		save(source, now.Add(20*time.Minute), "", insightReportWindow("general", five, reset, 100))
		at := now.Add(40 * time.Minute)
		reserve(at, "exhausted")
		save(f, at.Add(time.Minute), ops.UsageBasisSession, insightReportWindow("general", five, reset, 100))
		save(source, at.Add(2*time.Minute), ops.UsageBasisSession, insightReportWindow("general", week, now.Add(90*time.Hour), 9))
		at = at.Add(20 * time.Minute)
		reserve(at, "exhausted")
		// A lower value of unknown age does not refill the allowance.
		save(source, at.Add(time.Minute), "", insightReportWindow("general", five, reset, 40))
		at = at.Add(20 * time.Minute)
		reserve(at, "exhausted")
		if elsewhere {
			// A later measurement does.
			save(source, at.Add(time.Minute), ops.UsageBasisSession, insightReportWindow("general", five, reset, 40))
			at = at.Add(20 * time.Minute)
		} else {
			at = reset.Add(time.Minute)
		}
		reserve(at, "checking")
	}
}

// Real use of the account, or a new reading of it, that arrives while the
// Worker still prepares the message withdraws it. The hold stays: the
// message may have left already.
func TestUsageMonitorLateActivityWithdrawsAPendingMessage(t *testing.T) {
	for _, late := range []string{"turn", "reading", "nothing"} {
		t.Run(late, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Millisecond)
			f, peer := seedMonitor(t, s, "pending", 1, now), seedMonitor(t, s, "active", 2, now)
			markMonitor(t, s, f, now)
			job := claimMonitor(t, s, now)
			if ok, err := s.ReserveUsagePrompt(ctx, job, now); err != nil || !ok {
				t.Fatalf("reserve: %t, %v", ok, err)
			}
			if ok, err := s.MonitorCurrent(ctx, job, now); err != nil || !ok {
				t.Fatalf("admission: %t, %v", ok, err)
			}
			at := now.Add(time.Second)
			report := peer.newer(at)
			switch late {
			case "turn":
				report.Events = []ops.UsageEvent{{ID: ops.UsageID("person"), SessionID: peer.session.ID, AccountID: peer.session.AccountID,
					Seq: 1, Kind: "turn_started", Source: "claude-hook", ObservedAt: at.UnixMilli()}}
			case "reading":
				report.Accounts[0].ObservedAt = at.UnixMilli()
			}
			if err := s.SaveUsage(ctx, peer.workerID, peer.owner, report, at); err != nil {
				t.Fatal(err)
			}
			if ok, err := s.MonitorPromptCurrent(ctx, job, at.Add(time.Second)); err != nil || ok != (late == "nothing") {
				t.Fatalf("the pending message is current: %t, %v", ok, err)
			}
			var held bool
			if err := s.db.QueryRowContext(ctx, `SELECT held FROM usage_monitor_prompts WHERE account_id=?`, job.AccountID).Scan(&held); err != nil || !held {
				t.Fatalf("the withdrawal released the hold: %t, %v", held, err)
			}
		})
	}
}

// Resume must not turn a transient gap into a second permission grant.
// An owner can explicitly bind the current process of the same account
// while preserving the original cooldown and every uncertain prompt hold.
func TestUsageMonitorResumeFencesSelection(t *testing.T) {
	for _, scenario := range []string{"same binding", "new process", "legacy ended exact process", "legacy ended new process", "legacy ended unknown start", "other account", "other provider", "unverified", "stale binding", "stale revision", "signed out", "restore", "ended", "still active"} {
		t.Run(scenario, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Millisecond)
			f := enableMaintenance(t, s, now)
			a := f.args()
			old := getMonitor(t, s, f)
			a.Revision = old.Revision
			at := now.Add(time.Second)
			current := f.newer(at)
			current.Accounts[0].Source = "claude-account"
			current.Accounts[0].SourceSessionID = ""
			current.Accounts[0].NativeLabel = "account@example.invalid"
			current.Accounts[0].Label = current.Accounts[0].NativeLabel
			current.Accounts[0].ObservedAt = at.UnixMilli()
			current.Accounts[0].Windows = nil
			if scenario != "same binding" && scenario != "still active" && scenario != "restore" && scenario != "legacy ended exact process" && scenario != "legacy ended unknown start" {
				a.Binding = ops.UsageID("new-process")
				current.Sessions[0].MonitorBinding = a.Binding
			}
			switch scenario {
			case "other account":
				a.AccountID = ops.UsageID("replacement")
				current.Sessions[0].AccountID = a.AccountID
				current.Accounts[0].ID = a.AccountID
			case "other provider":
				current.Sessions[0].Provider = "OpenAI"
			case "unverified":
				current.Sessions[0].AccountID = ""
			case "stale binding":
				a.Binding = ops.UsageID("stale")
			case "stale revision":
				a.Revision = NewID()
			case "legacy ended exact process", "legacy ended new process":
				current.Sessions[0].StartedAt = new(now.Add(-time.Hour).UnixMilli())
			case "ended":
				current.Sessions = nil
			}
			if err := s.SaveUsage(ctx, f.workerID, f.owner, current, at); err != nil {
				t.Fatal(err)
			}
			if scenario == "legacy ended exact process" || scenario == "legacy ended new process" || scenario == "legacy ended unknown start" {
				// A pre-upgrade scheduler retired this enrollment while a complete
				// report omitted it. The next report reopened its host session.
				if _, err := s.db.ExecContext(ctx, `UPDATE usage_monitors SET status='ended',next_check=0 WHERE session_id=?`, a.SessionID); err != nil {
					t.Fatal(err)
				}
			} else if scenario == "restore" {
				if err := suspendRestoredUsageMonitors(ctx, s.db); err != nil {
					t.Fatal(err)
				}
			} else if scenario != "still active" {
				if scenario == "same binding" {
					job := claimMonitor(t, s, at)
					if err := s.FinishUsageMonitor(ctx, job, "changed", at); err != nil {
						t.Fatal(err)
					}
				} else if _, err := s.ClaimUsageMonitor(ctx, at); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "signed out" {
				if _, err := s.db.ExecContext(ctx, "UPDATE usage_monitors SET login_required=1 WHERE session_id=?", a.SessionID); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.db.ExecContext(ctx, `INSERT INTO usage_monitor_prompts(account_id,owner_id,session_id,attempt_id,reserved_at,held) VALUES(?,?,?,?,?,1)`, old.AccountID, f.owner, a.SessionID, NewID(), now.UnixMilli()); err != nil {
				t.Fatal(err)
			}
			prior := getMonitor(t, s, f)
			if err := s.SetUsageMonitor(ctx, "another", a, at); err == nil {
				t.Fatal("another user resumed monitoring")
			}
			if scenario != "new process" && scenario != "same binding" && scenario != "legacy ended exact process" {
				if err := s.SetUsageMonitor(ctx, f.owner, a, at); err == nil {
					t.Fatal("unverified reactivation")
				}
				if got := getMonitor(t, s, f); got != prior {
					t.Fatal("refusal changed the saved selection")
				}
				return
			}
			if prior.NextCheck != 0 || prior.AutoUpdate || prior.NativeLabel == "" {
				t.Fatal("test needs a stopped known account")
			}
			auditFailed := errors.New("audit unavailable")
			if err := s.SetUsageMonitor(ctx, f.owner, a, at, func(Execer) error { return auditFailed }); !errors.Is(err, auditFailed) {
				t.Fatalf("expected transactional audit failure: %v", err)
			}
			if got := getMonitor(t, s, f); got != prior {
				t.Fatal("failed audit changed monitor")
			}
			writes := 0
			if err := s.SetUsageMonitor(ctx, f.owner, a, at, func(Execer) error { writes++; return nil }); err != nil {
				t.Fatal(err)
			}
			got := getMonitor(t, s, f)
			if writes != 1 || got.Status != "pending" || got.Revision == old.Revision || got.AccountID != old.AccountID || got.Binding != a.Binding || got.AutoUpdate || got.NextCheck != at.UnixMilli() {
				t.Fatal("explicit reactivation did not select the current matching process")
			}
			if err := s.SetUsageMonitor(ctx, f.owner, a, at); !errors.Is(err, ErrMonitorConflict) {
				t.Fatalf("old revision reused: %v", err)
			}
			var held bool
			var stamp int64
			if err := s.db.QueryRowContext(ctx, "SELECT held,reserved_at FROM usage_monitor_prompts WHERE account_id=?", got.AccountID).Scan(&held, &stamp); err != nil || !held || stamp != now.UnixMilli() {
				t.Fatalf("a resume released a pending prompt hold: %v", err)
			}
			if j, err := s.ClaimUsageMaintenance(ctx, at); err != nil || j.AttemptID != "" {
				t.Fatal("maintenance restarted without opt-in")
			}
			if j := claimMonitor(t, s, at); j.Binding != a.Binding || j.Revision != got.Revision {
				t.Fatal("old binding survived resume")
			}
		})
	}
}

// An npm-launched Codex profile can report its subscription before the Worker
// can bind the interactive process. Recovery still needs the same identified
// account, a fresh explicit owner action and the currently displayed binding.
func TestUsageMonitorResumeFirstBinding(t *testing.T) {
	for _, scenario := range []string{"same subscription", "unknown saved account", "different subscription", "absent current binding", "stale binding", "unverified label"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			s := openTest(t)
			now := time.Now().UTC().Truncate(time.Millisecond)
			f := seedMonitor(t, s, "unbound-codex", 1, now)
			at := now.Add(time.Second)
			report := f.newer(at)
			account := ops.UsageID("subscription", "OpenAI", "verified-profile")
			row := &report.Sessions[0]
			row.Harness, row.Provider, row.AccountID, row.MonitorBinding = "codex", "OpenAI", account, ""
			a := &report.Accounts[0]
			a.ID, a.Provider, a.Source, a.SourceSessionID, a.NativeLabel = account, "OpenAI", "codex-app-server", "", "codex@example.invalid"
			a.ObservedAt = at.UnixMilli()
			if scenario == "unknown saved account" {
				row.AccountID = ""
			}
			if scenario == "unverified label" {
				a.NativeLabel = ""
			}
			f.session = *row
			if err := s.SaveUsage(ctx, f.workerID, f.owner, report, at); err != nil {
				t.Fatal(err)
			}
			markMonitor(t, s, f, at)
			old := getMonitor(t, s, f)
			at = at.Add(time.Second)
			report.ObservedAt, row.ObservedAt = at.UnixMilli(), at.UnixMilli()
			row.AccountID, row.MonitorBinding = account, ops.UsageID("first-verified-process")
			if scenario == "different subscription" {
				row.AccountID = ops.UsageID("another-profile")
			}
			if scenario == "absent current binding" {
				row.MonitorBinding = ""
			}
			if err := s.SaveUsage(ctx, f.workerID, f.owner, report, at); err != nil {
				t.Fatal(err)
			}
			// A new observation by itself cannot upgrade a passive designation.
			job, err := s.ClaimUsageMonitor(ctx, at)
			if err != nil {
				t.Fatal(err)
			}
			if job.AttemptID != "" {
				if scenario != "absent current binding" {
					t.Fatal("account or binding was adopted without the owner")
				}
				if err := s.FinishUsageMonitor(ctx, job, "reselect", at); err != nil {
					t.Fatal(err)
				}
			}
			prior := getMonitor(t, s, f)
			if prior.NextCheck != 0 || prior.Binding != "" || prior.AccountID != old.AccountID || prior.Revision != old.Revision {
				t.Fatal("worker observation changed a passive designation")
			}
			args := f.args()
			args.AccountID, args.Binding, args.Revision = row.AccountID, row.MonitorBinding, old.Revision
			if scenario == "unknown saved account" {
				args.AccountID = old.AccountID
			}
			if scenario == "stale binding" {
				args.Binding = ops.UsageID("earlier-process")
			}
			err = s.SetUsageMonitor(ctx, f.owner, args, at)
			if scenario != "same subscription" {
				if err == nil || getMonitor(t, s, f) != prior {
					t.Fatal("a mismatched or unverified selection acquired authority")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := getMonitor(t, s, f)
			if got.AccountID != account || got.Binding != row.MonitorBinding || got.Revision == old.Revision || got.NextCheck != at.UnixMilli() || got.AutoUpdate {
				t.Fatal("the explicit selection did not resume the verified subscription")
			}
		})
	}
}

func TestUsageMonitorInferredSessionAbsence(t *testing.T) {
	for _, scenario := range []string{"returns", "stays absent", "same name new incarnation", "native stop"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			s := openTest(t)
			now := time.Now().UTC().Truncate(time.Millisecond)
			f := enableMaintenance(t, s, now)
			selected := getMonitor(t, s, f)
			at := now.Add(time.Second)
			report := f.newer(at)
			start := now.Add(-time.Hour).UnixMilli()
			report.Sessions[0].StartedAt = &start
			if err := s.SaveUsage(ctx, f.workerID, f.owner, report, at); err != nil {
				t.Fatal(err)
			}
			absent := f.newer(at.Add(time.Second))
			absent.Sessions = nil
			if scenario == "native stop" {
				absent.Sessions = append([]ops.UsageSession(nil), report.Sessions...)
				absent.Sessions[0].ObservedAt = absent.ObservedAt
				absent.Sessions[0].StoppedAt = &absent.ObservedAt
			}
			at = time.UnixMilli(absent.ObservedAt)
			if err := s.SaveUsage(ctx, f.workerID, f.owner, absent, at); err != nil {
				t.Fatal(err)
			}
			if j, err := s.ClaimUsageMaintenance(ctx, at); err != nil || j.AttemptID != "" {
				t.Fatalf("maintenance authorized while absent: %q, %v", j.UpdateStatus, err)
			}
			if j, err := s.ClaimUsageMonitor(ctx, at); err != nil || j.AttemptID != "" {
				t.Fatalf("monitor attempted work while absent: %q, %v", j.Status, err)
			}
			pending := getMonitor(t, s, f)
			if scenario == "native stop" {
				if pending.Status != "ended" || pending.NextCheck != 0 || pending.AutoUpdate {
					t.Fatal("explicit end retained authority")
				}
				return
			}
			if pending.Status != "unavailable" || pending.NextCheck <= at.UnixMilli() || !pending.AutoUpdate || pending.Revision != selected.Revision {
				t.Fatalf("one missing observation retired the selection: status=%q scheduled=%t updates=%t", pending.Status, pending.NextCheck > 0, pending.AutoUpdate)
			}
			next := time.UnixMilli(pending.NextCheck)
			if scenario == "returns" {
				report.ObservedAt, report.Sessions[0].ObservedAt = next.UnixMilli(), next.UnixMilli()
				if err := s.SaveUsage(ctx, f.workerID, f.owner, report, next); err != nil {
					t.Fatal(err)
				}
				j, err := s.ClaimUsageMonitor(ctx, next)
				if err != nil || j.AttemptID == "" || j.Revision != selected.Revision || j.Binding != selected.Binding || j.AccountVerified {
					t.Fatal("the exact original selection could not retry with fresh verification")
				}
				return
			}
			if scenario == "same name new incarnation" {
				report.Sessions[0].ID = ops.UsageID("another-incarnation")
				report.Sessions[0].StartedAt = new(next.UnixMilli())
				report.Sessions[0].MonitorBinding = ops.UsageID("another-binding")
				report.ObservedAt, report.Sessions[0].ObservedAt = next.UnixMilli(), next.UnixMilli()
				if err := s.SaveUsage(ctx, f.workerID, f.owner, report, next); err != nil {
					t.Fatal(err)
				}
			}
			if j, err := s.ClaimUsageMonitor(ctx, next); err != nil || j.AttemptID != "" {
				t.Fatal("missing or replaced selection granted access")
			}
			if j, err := s.ClaimUsageMonitor(ctx, next.Add(usageMonitorInterval)); err != nil || j.AttemptID != "" {
				t.Fatal("persistent absence granted access")
			}
			ended := getMonitor(t, s, f)
			if ended.Status != "ended" || ended.NextCheck != 0 || ended.AutoUpdate || ended.Revision != selected.Revision {
				t.Fatal("persistent absence still has authority")
			}
		})
	}
}

func TestUsageMonitorWaitsForCurrentBinding(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := enableMaintenance(t, s, now)
	original := getMonitor(t, s, f)
	at := now.Add(time.Second)
	saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) {
		row.MonitorBinding = ""
		row.AccountID = ""
		row.AuthMode = "unknown"
	})
	for range 2 {
		if j, err := s.ClaimUsageMonitor(ctx, at); err != nil || j.AttemptID != "" || j.Status != "unavailable" {
			t.Fatalf("transient process evidence should wait: status=%q err=%v", j.Status, err)
		}
		if j, err := s.ClaimUsageMaintenance(ctx, at); err != nil || j.AttemptID != "" {
			t.Fatal("no current binding can authorize maintenance")
		}
		m := getMonitor(t, s, f)
		if m.Revision != original.Revision || m.AccountID != original.AccountID || m.Binding != original.Binding || !m.AutoUpdate || m.LoginRequired || m.LastPrompt != 0 {
			t.Fatal("missing data altered the original selection or produced a sign-in warning")
		}
		at = time.UnixMilli(m.NextCheck)
	}
	saveMonitorIdentityObservation(t, s, f, at, nil)
	j, err := s.ClaimUsageMonitor(ctx, at)
	if err != nil || j.AttemptID == "" || j.AccountVerified || j.Binding != original.Binding || j.Revision != original.Revision {
		t.Fatal("original process could not retry with fresh verification")
	}
}

func TestUsageMonitorSelectFirstVerifiedAccount(t *testing.T) {
	for _, scenario := range []string{"explicit choice", "ordinary resume", "stale snapshot", "changed known process", "stale revision", "stale account", "stale binding", "identified selection", "wrong provider", "API selection", "held login warning", "restore", "unknown current label", "unbound session", "foreign owner", "absent session"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			s := openTest(t)
			now := time.Now().UTC().Truncate(time.Millisecond)
			f := seedMonitor(t, s, "first-codex-account", 1, now)
			at := now.Add(time.Second)
			report := f.newer(at)
			row := &report.Sessions[0]
			account := ops.UsageID("subscription", "OpenAI", "newly-verified")
			row.Harness, row.Provider, row.AuthMode, row.AccountID, row.MonitorBinding = "codex", "", "unknown", "", ""
			switch scenario {
			case "changed known process":
				row.MonitorBinding = ops.UsageID("old-process")
			case "identified selection":
				row.AccountID, row.AuthMode, row.Provider = ops.UsageID("old-account"), "subscription", "OpenAI"
			case "API selection":
				row.AuthMode = "api"
			case "wrong provider":
				row.Provider = "Custom"
			}
			f.session = *row
			a := &report.Accounts[0]
			a.ID, a.Provider, a.Source, a.SourceSessionID, a.NativeLabel = account, "OpenAI", "codex-app-server", "", "verified@example.invalid"
			a.ObservedAt = at.UnixMilli()
			if scenario == "unknown current label" {
				a.NativeLabel = ""
			}
			if err := s.SaveUsage(ctx, f.workerID, f.owner, report, at); err != nil {
				t.Fatal(err)
			}
			markMonitor(t, s, f, at)
			old := getMonitor(t, s, f)
			at = at.Add(time.Second)
			row.Harness, row.Provider, row.AuthMode, row.AccountID, row.MonitorBinding = "codex", "OpenAI", "subscription", account, ops.UsageID("current-process")
			if scenario == "unbound session" {
				row.MonitorBinding = ""
			}
			report.ObservedAt, row.ObservedAt = at.UnixMilli(), at.UnixMilli()
			if scenario == "absent session" {
				report.Sessions = nil
			}
			if scenario == "restore" {
				if err := suspendRestoredUsageMonitors(ctx, s.db); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.SaveUsage(ctx, f.workerID, f.owner, report, at); err != nil {
				t.Fatal(err)
			}
			if j, err := s.ClaimUsageMonitor(ctx, at); err != nil || j.AttemptID != "" {
				t.Fatal("account adopted before explicit selection")
			}
			if scenario == "held login warning" {
				if _, err := s.db.ExecContext(ctx, "UPDATE usage_monitors SET login_required=1 WHERE session_id=?", old.SessionID); err != nil {
					t.Fatal(err)
				}
			}
			prior := getMonitor(t, s, f)
			args := f.args()
			args.AccountID, args.Binding, args.Revision = row.AccountID, row.MonitorBinding, old.Revision
			if scenario == "ordinary resume" {
				// A form made from the old anonymous selection cannot choose
				// the newly observed subscription or its current process.
				args.AccountID, args.Binding = f.session.AccountID, f.session.MonitorBinding
			}
			owner := f.owner
			switch scenario {
			case "stale snapshot":
				at = at.Add(2*usageMonitorInterval + time.Second)
			case "stale revision":
				args.Revision = NewID()
			case "stale account":
				args.AccountID = ops.UsageID("wrong-account")
			case "stale binding":
				args.Binding = ops.UsageID("wrong-process")
			case "foreign owner":
				owner = "another-owner"
			}
			hold := NewID()
			if _, err := s.db.ExecContext(ctx, `INSERT INTO usage_monitor_prompts(account_id,owner_id,session_id,attempt_id,reserved_at,held) VALUES(?,?,?,?,?,1)`, account, f.owner, old.SessionID, hold, now.UnixMilli()); err != nil {
				t.Fatal(err)
			}
			err := s.SetUsageMonitor(ctx, owner, args, at)
			if scenario != "explicit choice" {
				if err == nil || getMonitor(t, s, f) != prior {
					t.Fatal("unverified account choice changed the saved designation")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := getMonitor(t, s, f)
			if got.AccountID != account || got.Harness != "codex" || got.Provider != "OpenAI" || got.AuthMode != "subscription" || got.Binding != row.MonitorBinding || got.Status != "pending" || got.NextCheck != at.UnixMilli() || got.NativeLabel != a.NativeLabel || got.AutoUpdate || got.Revision == old.Revision {
				t.Fatal("first explicit subscription choice was not recorded")
			}
			var held bool
			if err := s.db.QueryRowContext(ctx, "SELECT held FROM usage_monitor_prompts WHERE account_id=? AND attempt_id=? AND reserved_at=?", account, hold, now.UnixMilli()).Scan(&held); err != nil || !held {
				t.Fatal("first explicit selection changed a prompt hold")
			}
			if err := s.SetUsageMonitor(ctx, f.owner, args, at); !errors.Is(err, ErrMonitorConflict) {
				t.Fatal("old choice replay accepted")
			}
		})
	}
}

// monitorQuota reports one allowance of the fixture's account as the provider's
// own answer or as what its session shows, measured at at.
func monitorQuota(t *testing.T, s *Store, f monitorFixture, at time.Time, provider bool, w ops.UsageWindow) {
	t.Helper()
	account := f.report.Accounts[0]
	account.Plan, w.MeasuredAt, w.Basis = "max", at.UnixMilli(), ops.UsageBasisSession
	if provider {
		account.Source, account.SourceSessionID, w.Basis = "claude-usage", "", ops.UsageBasisAccount
	}
	account.Windows = []ops.UsageWindow{w}
	saveInsightReport(t, s, ops.WorkerInfo{ID: f.workerID, OwnerID: f.owner}, at, []ops.UsageSession{f.session}, account)
}

func monitorDisposition(t *testing.T, s *Store, f monitorFixture, at time.Time) string {
	t.Helper()
	evidence, err := readUsageMonitorEvidence(t.Context(), s.db, MonitorJob{UsageMonitor: getMonitor(t, s, f), OwnerID: f.owner}, at)
	if err != nil {
		t.Fatal(err)
	}
	return evidence.disposition()
}

// A session shows the used-up allowance first: the provider's own older
// answer, which the account view prefers for a while, does not hide it. Only a
// later answer refills it.
func TestUsageMonitorKeepsANewerExhaustion(t *testing.T) {
	for _, after := range []time.Duration{time.Minute, 10 * time.Minute, 31 * time.Minute} {
		s := openTest(t)
		now := time.Now().UTC().Truncate(time.Millisecond)
		f := seedMonitor(t, s, "monitor-exhausted", 1, now)
		markMonitor(t, s, f, now)
		quota := func(used float64) ops.UsageWindow {
			return insightReportWindow("general", 5*time.Hour, now.Add(4*time.Hour), used)
		}
		at := now.Add(time.Minute)
		monitorQuota(t, s, f, at, true, quota(99))
		at = at.Add(after)
		monitorQuota(t, s, f, at, false, quota(100))
		if got := monitorDisposition(t, s, f, at.Add(40*time.Minute)); got != "exhausted" {
			t.Errorf("used up %s after the answer: %q", after, got)
		}
		at = at.Add(time.Minute)
		monitorQuota(t, s, f, at, true, quota(5))
		if got := monitorDisposition(t, s, f, at.Add(time.Minute)); got != "fresh" {
			t.Errorf("refilled by a later answer: %q", got)
		}
	}
}

// The reset of a short allowance does not age the reading of another one.
func TestUsageMonitorCountsEachAllowance(t *testing.T) {
	s := openTest(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := seedMonitor(t, s, "monitor-allowances", 1, now)
	markMonitor(t, s, f, now)
	weekly := now.Add(time.Minute)
	monitorQuota(t, s, f, weekly, true, insightReportWindow("general", 7*24*time.Hour, now.Add(90*time.Hour), 21))
	monitorQuota(t, s, f, now.Add(7*time.Minute), true, insightReportWindow("general", 5*time.Hour, now.Add(8*time.Minute), 22))
	if got := monitorDisposition(t, s, f, now.Add(10*time.Minute)); got != "fresh" {
		t.Errorf("the weekly reading is %s old: %q", 9*time.Minute, got)
	}
	if got := monitorDisposition(t, s, f, weekly.Add(ops.UsageMeterMaxAge+time.Minute)); got != "" {
		t.Errorf("every reading is old: %q", got)
	}
}
