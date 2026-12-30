package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// seatedMonitor is a managed selection with updates on whose Worker reports
// where the process runs and which conversation it holds; one check has
// recorded both.
func seatedMonitor(t *testing.T, s *Store, now time.Time) (monitorFixture, ops.UsageMonitor) {
	t.Helper()
	f := enableMaintenance(t, s, now)
	started := now.Add(-time.Hour).UnixMilli()
	f.report.Sessions[0].StartedAt = &started
	f.report.Sessions[0].MonitorSeat = ops.UsageID("seat")
	f.report.Sessions[0].MonitorConversation = ops.UsageID("conversation")
	f.session = f.report.Sessions[0]
	at := now.Add(time.Second)
	saveMonitorIdentityObservation(t, s, f, at, nil)
	job := claimMonitor(t, s, at)
	if job.Followed || job.Seat != f.session.MonitorSeat || job.Conversation != f.session.MonitorConversation {
		t.Fatalf("the seat of the selected process was not recorded: %+v", job)
	}
	if err := s.FinishUsageMonitor(t.Context(), job, "native", at); err != nil {
		t.Fatal(err)
	}
	return f, getMonitor(t, s, f)
}

func restarted(row *ops.UsageSession) {
	row.MonitorBinding = ops.UsageID("restarted-process")
}

func due(m ops.UsageMonitor) time.Time { return time.UnixMilli(m.NextCheck) }

func TestUsageMonitorFollowsARestartInItsPane(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
	at := due(before)
	saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) {
		restarted(row)
		row.MonitorConversation = ops.UsageID("another-conversation")
	})
	// Until the claim moved it, the new process has no authority.
	if job, err := s.ClaimUsageMaintenance(ctx, at); err != nil || job.AttemptID != "" {
		t.Fatalf("an update went to a process the selection does not name: %+v, %v", job, err)
	}
	job, err := s.ClaimUsageMonitor(ctx, at)
	if err != nil || job.AttemptID == "" || !job.Followed || job.AccountVerified {
		t.Fatalf("the restarted session was not taken up for a new check: %+v, %v", job, err)
	}
	after := getMonitor(t, s, f)
	if after.Binding != ops.UsageID("restarted-process") || after.Revision == before.Revision ||
		!after.AutoUpdate || !after.KeepSmall || after.UpdateStatus != "pending" || after.NextUpdate != at.UnixMilli() {
		t.Fatalf("the choices of the owner did not follow: %+v", after)
	}
	if err := s.FinishUsageMonitor(ctx, job, "native", at); err != nil {
		t.Fatal(err)
	}
	update := claimMaintenance(t, s, at)
	if update.Binding != after.Binding {
		t.Fatalf("the update is for another process: %+v", update)
	}
	// Restarted again while that update is under way: it stays the update of
	// the process it was sent for, and the selection moves on afterwards.
	third := func(row *ops.UsageSession) { row.MonitorBinding = ops.UsageID("third-process") }
	at = at.Add(time.Second)
	saveMonitorIdentityObservation(t, s, f, at, third)
	if ok, err := s.DispatchMaintenance(ctx, update, at); err != nil || ok {
		t.Fatalf("an update was sent for a process that is gone: %t, %v", ok, err)
	}
	if err := s.FinishUsageMaintenance(ctx, update, ops.UsageMaintenanceResult{Status: "unavailable"}, at); err != nil {
		t.Fatal(err)
	}
	at = due(getMonitor(t, s, f))
	saveMonitorIdentityObservation(t, s, f, at, third)
	if job, err := s.ClaimUsageMonitor(ctx, at); err != nil || !job.Followed || job.Binding != ops.UsageID("third-process") || !job.AutoUpdate {
		t.Fatalf("the second restart was not followed: %+v, %v", job, err)
	}
}

// The restart of an update ends the harness's own session for a moment. A
// report from just then does not turn the verified result into a refusal.
func TestUsageMaintenanceResumedWhileTheSessionReportsItsEnd(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
	at := due(before)
	update := claimMaintenance(t, s, at)
	if ok, err := s.DispatchMaintenance(ctx, update, at); err != nil || !ok {
		t.Fatalf("dispatch: %t, %v", ok, err)
	}
	saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) { row.StoppedAt = new(row.ObservedAt) })
	next := ops.UsageID("restarted-process")
	if err := s.FinishUsageMaintenance(ctx, update, ops.UsageMaintenanceResult{Status: "resumed", Binding: next,
		RunningVersion: "2.1.353", AvailableVersion: "2.1.353"}, at); err != nil {
		t.Fatal(err)
	}
	if m := getMonitor(t, s, f); m.UpdateStatus != "resumed" || m.Binding != next || !m.AutoUpdate {
		t.Fatalf("a verified restart was refused: %+v", m)
	}
	// Reported only after the hand-over ran out.
	at = at.Add(usageHandoffGrace + time.Minute)
	saveMonitorIdentityObservation(t, s, f, at, restarted)
	if job, err := s.ClaimUsageMonitor(ctx, at); err != nil || job.AttemptID == "" || job.Followed || job.Binding != next {
		t.Fatalf("the verified process was not checked: %+v, %v", job, err)
	}
}

func TestUsageMonitorWaitsForTheAccountOfARestart(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
	at := due(before)
	for _, change := range []func(*ops.UsageSession){
		func(row *ops.UsageSession) { restarted(row); row.AccountID, row.AuthMode = "", "unknown" },
		func(row *ops.UsageSession) {
			// The harness was left; only the shell runs.
			row.Harness, row.Provider, row.AccountID, row.AuthMode = "", "", "", "unknown"
			row.MonitorBinding, row.MonitorSeat, row.MonitorConversation = "", "", ""
		},
		func(row *ops.UsageSession) {
			// Claude Code reported the end of its session.
			ended := row.ObservedAt
			row.StoppedAt = &ended
		},
	} {
		saveMonitorIdentityObservation(t, s, f, at, change)
		if job, err := s.ClaimUsageMonitor(ctx, at); err != nil || job.AttemptID != "" {
			t.Fatalf("a check went out without a verified process: %+v, %v", job, err)
		}
		m := getMonitor(t, s, f)
		if m.Status != "unavailable" || !m.AutoUpdate || m.NextCheck <= at.UnixMilli() || m.Revision != before.Revision {
			t.Fatalf("the selection did not wait: %+v", m)
		}
		at = due(m)
	}
	saveMonitorIdentityObservation(t, s, f, at, restarted)
	if job, err := s.ClaimUsageMonitor(ctx, at); err != nil || !job.Followed {
		t.Fatalf("the returned session was not followed: %+v, %v", job, err)
	}
}

func TestUsageMonitorWorkerReportOfAnotherProcessDoesNotEndASeatedSelection(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
	at := due(before)
	if err := s.FinishUsageMonitor(ctx, claimMonitor(t, s, at), "changed", at); err != nil {
		t.Fatal(err)
	}
	m := getMonitor(t, s, f)
	if m.Status != "unavailable" || m.NextCheck == 0 || !m.AutoUpdate {
		t.Fatalf("the Worker was ahead of its report and the selection ended: %+v", m)
	}
	saveMonitorIdentityObservation(t, s, f, due(m), restarted)
	if job, err := s.ClaimUsageMonitor(ctx, due(m)); err != nil || !job.Followed {
		t.Fatalf("not followed: %+v, %v", job, err)
	}
}

func TestUsageMonitorDoesNotFollowAnotherPlaceOrAccount(t *testing.T) {
	for name, change := range map[string]func(*ops.UsageSession){
		"another pane or profile": func(row *ops.UsageSession) { restarted(row); row.MonitorSeat = ops.UsageID("another-seat") },
		"no seat":                 func(row *ops.UsageSession) { restarted(row); row.MonitorSeat = "" },
		"another account":         func(row *ops.UsageSession) { restarted(row); row.AccountID = ops.UsageID("another-account") },
		"api key":                 func(row *ops.UsageSession) { restarted(row); row.AuthMode, row.AccountID = "api", "" },
		"gateway":                 func(row *ops.UsageSession) { restarted(row); row.CustomEndpoint = true },
		"another harness":         func(row *ops.UsageSession) { restarted(row); row.Harness, row.Provider = "codex", "OpenAI" },
	} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
			at := due(before)
			saveMonitorIdentityObservation(t, s, f, at, change)
			job, err := s.ClaimUsageMonitor(t.Context(), at)
			if err != nil || job.AttemptID != "" || job.Followed {
				t.Fatalf("followed: %+v, %v", job, err)
			}
			if m := getMonitor(t, s, f); m.Status != "reselect" || m.NextCheck != 0 || m.AutoUpdate || m.Binding != before.Binding {
				t.Fatalf("the selection was not ended: %+v", m)
			}
		})
	}
}

func TestUsageMonitorDoesNotFollowWithoutAuthority(t *testing.T) {
	for name, withdraw := range map[string]func(*testing.T, *Store, monitorFixture){
		"owner without a role": func(t *testing.T, s *Store, f monitorFixture) {
			if _, err := s.db.ExecContext(t.Context(), `DELETE FROM user_roles WHERE user_id=?`, f.owner); err != nil {
				t.Fatal(err)
			}
		},
		"worker not approved": func(t *testing.T, s *Store, f monitorFixture) {
			if _, err := s.db.ExecContext(t.Context(), `UPDATE workers SET approval='pending' WHERE id=?`, f.workerID); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
			at := due(before)
			saveMonitorIdentityObservation(t, s, f, at, restarted)
			withdraw(t, s, f)
			if job, err := s.ClaimUsageMonitor(t.Context(), at); err != nil || job.AttemptID != "" || job.Followed {
				t.Fatalf("followed without authority: %+v, %v", job, err)
			}
		})
	}
}

func TestUsageMonitorRestoredBackupFollowsNothing(t *testing.T) {
	s := newIDHub(t, IdentityStateNone).s
	ctx := t.Context()
	f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
	archive, target := filepath.Join(t.TempDir(), "monitor.tar.gz"), filepath.Join(t.TempDir(), "restored")
	if _, err := Backup(ctx, s.Dir(), archive, "dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(ctx, archive, target, false); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = restored.Close() }()
	saveMonitorIdentityObservation(t, restored, f, due(before), restarted)
	if job, err := restored.ClaimUsageMonitor(ctx, due(before)); err != nil || job.SessionID != "" {
		t.Fatalf("a restored selection was followed: %+v, %v", job, err)
	}
}

// hostRestarted reports the Worker after its host came back: the old
// terminal is gone and sessions stand in new ones.
func hostRestarted(t *testing.T, s *Store, f monitorFixture, at time.Time, sessions ...func(*ops.UsageSession)) []string {
	t.Helper()
	report := f.newer(at)
	report.Accounts, report.Sessions = nil, nil
	var ids []string
	for i, change := range sessions {
		row := f.session
		started := at.Add(-time.Minute).UnixMilli()
		row.ID = ops.UsageID("new-terminal", string(rune('a'+i)))
		row.StartedAt, row.ObservedAt = &started, at.UnixMilli()
		row.MonitorBinding = ops.UsageID("new-terminal-process", string(rune('a'+i)))
		row.MonitorSeat = ops.UsageID("new-terminal-seat", string(rune('a'+i)))
		if change != nil {
			change(&row)
		}
		report.Sessions = append(report.Sessions, row)
		ids = append(ids, ops.UsageID("hub-session", f.workerID, row.ID))
	}
	if err := s.SaveUsage(t.Context(), f.workerID, f.owner, report, at); err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestUsageMonitorFollowsItsConversationAfterAHostRestart(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
	at := due(before)
	hostRestarted(t, s, f, at)
	if job, err := s.ClaimUsageMonitor(ctx, at); err != nil || job.AttemptID != "" {
		t.Fatalf("a check of a session that is gone: %+v, %v", job, err)
	}
	waiting := getMonitor(t, s, f)
	if waiting.Status != "unavailable" || !waiting.AutoUpdate || waiting.NextCheck == 0 {
		t.Fatalf("the selection did not wait for its conversation: %+v", waiting)
	}
	at = due(waiting).Add(2 * usageMonitorInterval)
	ids := hostRestarted(t, s, f, at, nil)
	job, err := s.ClaimUsageMonitor(ctx, at)
	if err != nil || !job.Followed || job.AttemptID == "" || job.SessionID != ids[0] {
		t.Fatalf("the resumed conversation was not followed: %+v, %v", job, err)
	}
	after := getMonitor(t, s, f)
	if after.SessionID != ids[0] || after.Revision == before.Revision || !after.AutoUpdate || !after.KeepSmall || after.Name != before.Name {
		t.Fatalf("the choices of the owner did not follow: %+v", after)
	}
}

func TestUsageMonitorDoesNotFollowANameAfterAHostRestart(t *testing.T) {
	same := func(*ops.UsageSession) {}
	for name, sessions := range map[string][]func(*ops.UsageSession){
		"another conversation": {func(row *ops.UsageSession) { row.MonitorConversation = ops.UsageID("another-conversation") }},
		"unknown conversation": {func(row *ops.UsageSession) { row.MonitorConversation = "" }},
		"another name":         {func(row *ops.UsageSession) { row.Name = "another-name" }},
		"another account":      {func(row *ops.UsageSession) { row.AccountID = ops.UsageID("another-account") }},
		"older terminal": {func(row *ops.UsageSession) {
			older := *row.StartedAt - int64(24*time.Hour/time.Millisecond)
			row.StartedAt = &older
		}},
		"two terminals": {same, same},
	} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
			at := due(before)
			hostRestarted(t, s, f, at, sessions...)
			if job, err := s.ClaimUsageMonitor(ctx, at); err != nil || job.AttemptID != "" || job.Followed {
				t.Fatalf("followed: %+v, %v", job, err)
			}
			// It ends when nothing came back for a day.
			at = at.Add(usageFollowWindow + time.Minute)
			if job, err := s.ClaimUsageMonitor(ctx, at); err != nil || job.AttemptID != "" {
				t.Fatalf("a check of a session that is gone: %+v, %v", job, err)
			}
			if m := getMonitor(t, s, f); m.NextCheck != 0 || m.AutoUpdate || m.SessionID != before.SessionID {
				t.Fatalf("the selection never ended: %+v", m)
			}
		})
	}
}

// The evidence is for the monitor only and never part of a usage list.
func TestUsageMonitorEvidenceIsNotListed(t *testing.T) {
	s := openTest(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	f, _ := seatedMonitor(t, s, now)
	var bodies int
	if err := s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM usage_sessions WHERE instr(body,?)>0 OR instr(body,?)>0`,
		f.session.MonitorSeat, f.session.MonitorConversation).Scan(&bodies); err != nil || bodies != 0 {
		t.Fatalf("%d session bodies carry monitor evidence: %v", bodies, err)
	}
}

// The first reading of an account needs a message when nothing else gives
// one: exactly one, until something was measured.
func TestUsageMonitorSendsOneMessageForAFirstReading(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := seedMonitor(t, s, "monitor-first", 1, now)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM usage_monitor_readings`); err != nil {
		t.Fatal(err)
	}
	markMonitor(t, s, f, now)
	job := claimMonitor(t, s, now)
	if ok, err := s.ReserveUsagePrompt(ctx, job, now); err != nil || !ok {
		t.Fatalf("no message for an account without any reading: %t, %v (%s)", ok, err, getMonitor(t, s, f).Status)
	}
	if ok, err := s.MonitorCurrent(ctx, job, now); err != nil || !ok {
		t.Fatalf("the reserved message was withdrawn: %t, %v", ok, err)
	}
	if err := s.FinishUsageMonitor(ctx, job, "awaiting", now); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		now = now.Add(usageMonitorCooldown + time.Minute)
		if ok, err := s.ReserveUsagePrompt(ctx, claimMonitor(t, s, now), now); err != nil || ok {
			t.Fatalf("a second message without a reading: %t, %v", ok, err)
		}
	}
}
