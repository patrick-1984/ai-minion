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
	// A genuine post-send reading unlocks a future fallback only after
	// the reading itself has aged out.
	at = now.Add(3 * usageMonitorCooldown)
	report = f.newer(at)
	report.Accounts[0].ObservedAt = at.UnixMilli()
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
		{"exhausted", "exhausted"}, {"remaining zero", "exhausted"}, {"no prior reading", "no_reading"},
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
			case "no prior reading":
				if _, err := s.db.ExecContext(ctx, "DELETE FROM usage_monitor_readings"); err != nil {
					t.Fatal(err)
				}
				a.Windows = nil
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
