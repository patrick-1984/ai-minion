package store

import (
	"fmt"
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

// The conversation a selection follows is the last one its process was seen
// with, not the one of the last scheduled check.
func TestUsageMonitorDoesNotFollowAFormerConversation(t *testing.T) {
	another := ops.UsageID("another-conversation")
	for name, before := range map[string]func(*testing.T, *Store, monitorFixture, time.Time) time.Time{
		"changed between two checks": func(t *testing.T, s *Store, f monitorFixture, at time.Time) time.Time {
			saveMonitorIdentityObservation(t, s, f, at.Add(-3*time.Minute), func(row *ops.UsageSession) { row.MonitorConversation = another })
			return at
		},
		"changed beside older metrics": func(t *testing.T, s *Store, f monitorFixture, at time.Time) time.Time {
			saveMonitorIdentityObservation(t, s, f, at.Add(-3*time.Minute), func(row *ops.UsageSession) {
				row.MonitorConversation, row.ObservedAt = another, row.ObservedAt-int64(time.Hour/time.Millisecond)
			})
			return at
		},
		"followed process without proof": func(t *testing.T, s *Store, f monitorFixture, at time.Time) time.Time {
			saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) { restarted(row); row.MonitorConversation = "" })
			job := claimMonitor(t, s, at)
			if !job.Followed || job.Conversation != "" {
				t.Fatalf("the restarted process was not followed, or inherited a conversation: %+v", job)
			}
			if err := s.FinishUsageMonitor(t.Context(), job, "native", at); err != nil {
				t.Fatal(err)
			}
			return due(getMonitor(t, s, f))
		},
		"replaced process not followed yet": func(t *testing.T, s *Store, f monitorFixture, at time.Time) time.Time {
			saveMonitorIdentityObservation(t, s, f, at.Add(-time.Minute), func(row *ops.UsageSession) { restarted(row); row.MonitorConversation = another })
			return at
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			f, m := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
			at := before(t, s, f, due(m))
			// A new terminal opens the former conversation under the same name.
			hostRestarted(t, s, f, at, nil)
			if job, err := s.ClaimUsageMonitor(ctx, at); err != nil || job.AttemptID != "" || job.Followed {
				t.Fatalf("followed a conversation the process had left: %+v, %v", job, err)
			}
			if m = getMonitor(t, s, f); m.Status != "unavailable" || !m.AutoUpdate || m.NextCheck <= at.UnixMilli() {
				t.Fatalf("the selection does not wait: %+v", m)
			}
			if name == "followed process without proof" {
				return
			}
			// The conversation it really held comes back.
			at = due(m)
			ids := hostRestarted(t, s, f, at, func(row *ops.UsageSession) { row.MonitorConversation = another })
			if job, err := s.ClaimUsageMonitor(ctx, at); err != nil || !job.Followed || job.SessionID != ids[0] {
				t.Fatalf("the last conversation was not followed: %+v, %v", job, err)
			}
		})
	}
}

// A selection of an earlier release has no seat. The first report that shows
// its process records it: a restart before the next check is followed, also
// when a check claimed without the seat ends in between.
func TestUsageMonitorFollowsTheFirstRestartAfterAnUpgrade(t *testing.T) {
	for _, during := range []bool{false, true} {
		s := openTest(t)
		ctx := t.Context()
		now := time.Now().UTC().Truncate(time.Millisecond)
		f := enableMaintenance(t, s, now)
		var check MonitorJob
		if during {
			check = claimMonitor(t, s, now)
		}
		attested := func(row *ops.UsageSession) {
			row.MonitorSeat, row.MonitorConversation = ops.UsageID("seat"), ops.UsageID("conversation")
		}
		saveMonitorIdentityObservation(t, s, f, now.Add(time.Second), attested)
		saveMonitorIdentityObservation(t, s, f, now.Add(2*time.Second), func(row *ops.UsageSession) { attested(row); restarted(row) })
		at := now.Add(3 * time.Second)
		if during {
			if err := s.FinishUsageMonitor(ctx, check, "changed", at); err != nil {
				t.Fatal(err)
			}
			at = due(getMonitor(t, s, f))
		}
		job, err := s.ClaimUsageMonitor(ctx, at)
		if err != nil || !job.Followed || !job.AutoUpdate || job.Binding != ops.UsageID("restarted-process") {
			t.Fatalf("during a check %t: the attested selection ended: %+v, %v", during, getMonitor(t, s, f), err)
		}
	}
}

// Only the selected process itself says where it runs and what it holds.
func TestUsageMonitorEvidenceIsOfTheSelectedProcess(t *testing.T) {
	for name, change := range map[string]func(*ops.UsageSession){
		"another process": restarted,
		"another account": func(row *ops.UsageSession) { row.AccountID = ops.UsageID("another-account") },
		"no process":      func(row *ops.UsageSession) { row.MonitorBinding = "" },
	} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			f, _ := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
			saveMonitorIdentityObservation(t, s, f, time.UnixMilli(f.report.ObservedAt).Add(time.Minute), func(row *ops.UsageSession) {
				change(row)
				row.MonitorSeat, row.MonitorConversation = ops.UsageID("other-seat"), ops.UsageID("other-conversation")
			})
			var seat, conversation string
			if err := s.db.QueryRowContext(t.Context(), `SELECT seat,conversation FROM usage_monitors`).Scan(&seat, &conversation); err != nil ||
				seat != f.session.MonitorSeat || conversation != f.session.MonitorConversation {
				t.Fatalf("evidence of another process was recorded: %v", err)
			}
		})
	}
}

// A scan can omit the verified process of a restart until the hand-over ran
// out. The selection then waits like any other whose session is gone, and
// its row does not hold up the checks of the others.
func TestUsageMonitorOmittedSuccessorDoesNotHoldUpOthers(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
	at := due(before)
	update := claimMaintenance(t, s, at)
	if ok, err := s.DispatchMaintenance(ctx, update, at); err != nil || !ok {
		t.Fatalf("dispatch: %t, %v", ok, err)
	}
	next := ops.UsageID("restarted-process")
	if err := s.FinishUsageMaintenance(ctx, update, ops.UsageMaintenanceResult{Status: "resumed", Binding: next,
		RunningVersion: "2.1.354", AvailableVersion: "2.1.354"}, at); err != nil {
		t.Fatal(err)
	}
	saveMonitorIdentityObservation(t, s, f, at.Add(10*time.Second), restarted)
	hostRestarted(t, s, f, at.Add(25*time.Second))
	late := at.Add(usageHandoffGrace + 2*time.Minute)
	other := seedMonitor(t, s, "later", 2, late.Add(-time.Minute))
	markMonitor(t, s, other, late.Add(-time.Minute))
	if job, err := s.ClaimUsageMonitor(ctx, late); err != nil || job.AttemptID != "" || job.Status != "unavailable" {
		t.Fatalf("the omitted session does not wait: %+v, %v", job, err)
	}
	if m := getMonitor(t, s, f); m.NextCheck <= late.UnixMilli() || !m.AutoUpdate || m.Binding != next {
		t.Fatalf("the omitted session is due again at once: %+v", m)
	}
	if job, err := s.ClaimUsageMonitor(ctx, late); err != nil || job.SessionID != other.args().SessionID || job.AttemptID == "" {
		t.Fatalf("the other selection was not checked: %+v, %v", job, err)
	}
	at = due(getMonitor(t, s, f))
	saveMonitorIdentityObservation(t, s, f, at, restarted)
	for range 2 {
		job, err := s.ClaimUsageMonitor(ctx, at)
		if err != nil {
			t.Fatal(err)
		}
		if job.SessionID == before.SessionID && job.AttemptID != "" && job.Binding == next && !job.Followed {
			return
		}
	}
	t.Fatalf("the verified process was not checked when it came back: %+v", getMonitor(t, s, f))
}

// A scan omitted the session for a moment. Its next reports carry the last
// response of the harness, which is older than that moment.
func TestUsageMonitorReturnsWithOlderMetrics(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	f, m := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
	at := due(m)
	hostRestarted(t, s, f, at)
	report := func(at time.Time, change func(*ops.UsageSession)) {
		saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) {
			row.ObservedAt = due(m).Add(-time.Minute).UnixMilli()
			if change != nil {
				change(row)
			}
		})
	}
	// Another terminal that reuses the identity is not the same session.
	report(at.Add(time.Second), func(row *ops.UsageSession) { row.StartedAt = new(*row.StartedAt + 1) })
	if job, err := s.ClaimUsageMonitor(ctx, at.Add(time.Second)); err != nil || job.AttemptID != "" {
		t.Fatalf("an ended session was opened again by another one: %+v, %v", job, err)
	}
	at = due(getMonitor(t, s, f))
	report(at, nil)
	if job, err := s.ClaimUsageMonitor(ctx, at); err != nil || job.AttemptID == "" || job.Followed || job.Binding != m.Binding {
		t.Fatalf("the live session is still marked as ended: %+v, %v", job, err)
	}
	var observed int64
	if err := s.db.QueryRowContext(ctx, `SELECT observed_at FROM usage_sessions WHERE id=?`, m.SessionID).Scan(&observed); err != nil ||
		observed != due(m).Add(-time.Minute).UnixMilli() {
		t.Fatalf("the time of the metrics is %d: %v", observed, err)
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
		if m := getMonitor(t, s, f); m.Status != "uncertain" {
			t.Fatalf("the row does not say why no message is sent: %q", m.Status)
		}
	}
}

// A message that was certainly not sent holds nothing back, also when the
// report of the replaced process arrived before the Worker's refusal.
func TestUsageMonitorRetriesAFirstMessageThatWasNotSent(t *testing.T) {
	for status, again := range map[string]bool{"changed": true, "uncertain": false, "awaiting": false} {
		t.Run(status, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			f, m := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
			if _, err := s.db.ExecContext(ctx, `DELETE FROM usage_monitor_readings`); err != nil {
				t.Fatal(err)
			}
			at := due(m)
			job := claimMonitor(t, s, at)
			if ok, err := s.ReserveUsagePrompt(ctx, job, at); err != nil || !ok {
				t.Fatalf("reserve: %t, %v", ok, err)
			}
			if ok, err := s.MonitorCurrent(ctx, job, at); err != nil || !ok {
				t.Fatalf("admission: %t, %v", ok, err)
			}
			saveMonitorIdentityObservation(t, s, f, at.Add(time.Second), restarted)
			if err := s.FinishUsageMonitor(ctx, job, status, at.Add(2*time.Second)); err != nil {
				t.Fatal(err)
			}
			early := due(getMonitor(t, s, f))
			if ok, err := s.ReserveUsagePrompt(ctx, claimMonitor(t, s, early), early); err != nil || ok {
				t.Fatalf("the cooldown of the account was skipped: %t, %v", ok, err)
			}
			later := at.Add(usageMonitorCooldown + usageMonitorInterval)
			if ok, err := s.ReserveUsagePrompt(ctx, claimMonitor(t, s, later), later); err != nil || ok != again {
				t.Fatalf("another message = %t, want %t: %v (%s)", ok, again, err, getMonitor(t, s, f).Status)
			}
		})
	}
}

// shellAgain is a snapshot between two harnesses: the pane shows its shell.
func shellAgain(row *ops.UsageSession) {
	clearMonitorObservedIdentity(row)
	row.MonitorSeat, row.MonitorConversation = "", ""
}

// The account of a restarted harness is known a moment after its process, and
// its metrics can still be from before it.
func TestUsageMonitorFollowsARestartWhoseAccountCameLater(t *testing.T) {
	s := openTest(t)
	f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
	at := due(before)
	saveMonitorIdentityObservation(t, s, f, at.Add(-3*time.Minute), func(row *ops.UsageSession) { restarted(row); row.AccountID = "" })
	saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) {
		restarted(row)
		row.Source, row.ObservedAt = "claude-statusline", at.Add(-4*time.Minute).UnixMilli()
	})
	if job, err := s.ClaimUsageMonitor(t.Context(), at); err != nil || job.AttemptID == "" || !job.Followed {
		t.Fatalf("the restarted session was not taken up: %+v, %v", job, err)
	}
}

// The metrics of a restarted harness can be from before the shell that a
// snapshot saw in between. The process itself is what the newest report saw.
func TestUsageMonitorFollowsARestartSeenBehindAShell(t *testing.T) {
	for name, back := range map[string]func(*ops.UsageSession){"another process": restarted, "the same process": func(*ops.UsageSession) {}} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
			at := due(before)
			saveMonitorIdentityObservation(t, s, f, at.Add(-3*time.Minute), shellAgain)
			measured := at.Add(-4 * time.Minute).UnixMilli()
			saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) {
				back(row)
				row.Source, row.ObservedAt = "claude-statusline", measured
			})
			job, err := s.ClaimUsageMonitor(t.Context(), at)
			if err != nil || job.AttemptID == "" || job.Followed != (name == "another process") {
				t.Fatalf("the live session was not taken up: %+v, %v", job, err)
			}
			var observed int64
			if err := s.db.QueryRow(`SELECT observed_at FROM usage_sessions WHERE id=?`, job.SessionID).Scan(&observed); err != nil || observed != measured {
				t.Fatalf("the metrics lost their own time: %d, want %d, %v", observed, measured, err)
			}
		})
	}
}

// What another process held counts from its first report on, also when only
// its shell is left before the next check: the conversation of the process
// before it is no longer the selected one.
func TestUsageMonitorForgetsAConversationThatWasReplaced(t *testing.T) {
	const omitted = "another conversation, then none"
	for name, change := range map[string]func(*ops.UsageSession){
		"another conversation": func(row *ops.UsageSession) { row.MonitorConversation = ops.UsageID("another-conversation") },
		omitted:                func(row *ops.UsageSession) { row.MonitorConversation = ops.UsageID("another-conversation") },
		"unknown conversation": func(row *ops.UsageSession) { row.MonitorConversation = "" },
		"another account":      func(row *ops.UsageSession) { row.AccountID = ops.UsageID("another-account") },
	} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
			at := due(before)
			saveMonitorIdentityObservation(t, s, f, at.Add(-4*time.Minute), func(row *ops.UsageSession) { restarted(row); change(row) })
			if name == omitted {
				saveMonitorIdentityObservation(t, s, f, at.Add(-3*time.Minute), func(row *ops.UsageSession) { restarted(row); row.MonitorConversation = "" })
			}
			saveMonitorIdentityObservation(t, s, f, at.Add(-2*time.Minute), shellAgain)
			former := hostRestarted(t, s, f, at, nil)
			if job, err := s.ClaimUsageMonitor(t.Context(), at); err != nil || job.Followed || job.SessionID == former[0] {
				t.Fatalf("the selection moved to a conversation it had left: %+v, %v", job, err)
			}
			if name != "another conversation" && name != omitted {
				return
			}
			at = at.Add(2 * usageMonitorInterval)
			ids := hostRestarted(t, s, f, at, change)
			if job, err := s.ClaimUsageMonitor(t.Context(), at); err != nil || !job.Followed || job.SessionID != ids[0] {
				t.Fatalf("the conversation it held last was not followed: %+v, %v", job, err)
			}
		})
	}
}

// A process that named another account holds nothing for the selection until
// it names the selected one: leaving the account out proves nothing.
func TestUsageMonitorReplacementWithAnotherAccountMustProveItsOwn(t *testing.T) {
	for _, shell := range []bool{false, true} {
		for _, proved := range []bool{false, true} {
			t.Run(fmt.Sprintf("shell %t, proved %t", shell, proved), func(t *testing.T) {
				s := openTest(t)
				f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
				at := due(before)
				save := func(ago time.Duration, account string) {
					saveMonitorIdentityObservation(t, s, f, at.Add(-ago), func(row *ops.UsageSession) {
						restarted(row)
						row.MonitorConversation, row.AccountID = ops.UsageID("another-conversation"), account
					})
				}
				save(4*time.Minute, ops.UsageID("another-account"))
				save(3*time.Minute, "")
				if proved {
					save(150*time.Second, f.session.AccountID)
					save(140*time.Second, "")
				}
				if shell {
					saveMonitorIdentityObservation(t, s, f, at.Add(-2*time.Minute), shellAgain)
				}
				hostRestarted(t, s, f, at, func(row *ops.UsageSession) { row.MonitorConversation = ops.UsageID("another-conversation") })
				if job, err := s.ClaimUsageMonitor(t.Context(), at); err != nil || job.Followed != proved {
					t.Fatalf("followed = %t: %+v, %v", job.Followed, job, err)
				}
			})
		}
	}
}

// A replacement names its account and its conversation in any order, and a
// report can leave either out again. What it proved goes with the selection
// when that follows it, in its pane or by a verified restart, and still finds
// it after the host restarted.
func TestUsageMonitorKeepsWhatAReplacementProved(t *testing.T) {
	conversation := ops.UsageID("replacement-conversation")
	for name, prove := range map[string]func(*testing.T, *Store, monitorFixture, time.Time, func(time.Time, string, string)) time.Time{
		"account first": func(t *testing.T, s *Store, f monitorFixture, at time.Time, save func(time.Time, string, string)) time.Time {
			save(at.Add(-4*time.Minute), f.session.AccountID, "")
			save(at.Add(-3*time.Minute), "", conversation)
			saveMonitorIdentityObservation(t, s, f, at.Add(-2*time.Minute), shellAgain)
			return at
		},
		"followed in its pane": func(t *testing.T, s *Store, f monitorFixture, at time.Time, save func(time.Time, string, string)) time.Time {
			save(at.Add(-4*time.Minute), f.session.AccountID, conversation)
			save(at.Add(-3*time.Minute), f.session.AccountID, "")
			job, err := s.ClaimUsageMonitor(t.Context(), at)
			if err != nil || !job.Followed {
				t.Fatalf("the replacement was not followed: %+v, %v", job, err)
			}
			if err := s.FinishUsageMonitor(t.Context(), job, "native", at); err != nil {
				t.Fatal(err)
			}
			return due(getMonitor(t, s, f))
		},
		"verified restart": func(t *testing.T, s *Store, f monitorFixture, at time.Time, save func(time.Time, string, string)) time.Time {
			job := claimMaintenance(t, s, at)
			if ok, err := s.DispatchMaintenance(t.Context(), job, at); err != nil || !ok {
				t.Fatalf("not dispatched: %v, %v", ok, err)
			}
			save(at.Add(time.Second), f.session.AccountID, conversation)
			if err := s.FinishUsageMaintenance(t.Context(), job, ops.UsageMaintenanceResult{Status: "resumed", Binding: ops.UsageID("restarted-process"),
				RunningVersion: "2.1.353", AvailableVersion: "2.1.353"}, at.Add(2*time.Second)); err != nil {
				t.Fatal(err)
			}
			save(at.Add(3*time.Second), f.session.AccountID, "")
			return due(getMonitor(t, s, f))
		},
		"restart reported late": func(t *testing.T, s *Store, f monitorFixture, at time.Time, save func(time.Time, string, string)) time.Time {
			job := claimMaintenance(t, s, at)
			if ok, err := s.DispatchMaintenance(t.Context(), job, at); err != nil || !ok {
				t.Fatalf("not dispatched: %v, %v", ok, err)
			}
			if err := s.FinishUsageMaintenance(t.Context(), job, ops.UsageMaintenanceResult{Status: "resumed", Binding: ops.UsageID("restarted-process"),
				RunningVersion: "2.1.353", AvailableVersion: "2.1.353"}, at.Add(2*time.Second)); err != nil {
				t.Fatal(err)
			}
			// The scan was made before the restart, right after the person
			// had changed the conversation.
			saveMonitorIdentityObservation(t, s, f, at.Add(3*time.Second), func(row *ops.UsageSession) { row.MonitorConversation = conversation })
			save(at.Add(4*time.Second), f.session.AccountID, "")
			return at.Add(2 * usageHandoffGrace)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
			at := prove(t, s, f, due(before), func(at time.Time, account, conversation string) {
				saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) {
					restarted(row)
					row.AccountID, row.MonitorConversation = account, conversation
				})
			})
			ids := hostRestarted(t, s, f, at, func(row *ops.UsageSession) { row.MonitorConversation = conversation })
			if job, err := s.ClaimUsageMonitor(t.Context(), at); err != nil || !job.Followed || job.SessionID != ids[0] {
				t.Fatalf("the conversation was not found again: %+v, %v", job, err)
			}
		})
	}
}

// While the account of the process is not known for a moment, the report shows
// the metrics of an earlier process in the same terminal, with the API access
// that one used. That does not end the selection, also not when the person
// just began another conversation or restarted the harness.
func TestUsageMonitorKeepsItsProcessBesideMetricsOfAnEarlierOne(t *testing.T) {
	for name, change := range map[string]func(*ops.UsageSession){
		"same":              func(*ops.UsageSession) {},
		"next conversation": func(row *ops.UsageSession) { row.MonitorConversation = ops.UsageID("next-conversation") },
		"restarted":         restarted,
	} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			f, before := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
			at := due(before)
			saveMonitorIdentityObservation(t, s, f, at, func(row *ops.UsageSession) {
				change(row)
				row.ObservedAt = at.Add(-time.Hour).Add(time.Second).UnixMilli()
				row.Source, row.AuthMode, row.AccountID = "claude-statusline", "api", ops.UsageID("earlier-api-access")
			})
			if _, err := s.ClaimUsageMonitor(t.Context(), at); err != nil {
				t.Fatal(err)
			}
			if m := getMonitor(t, s, f); m.NextCheck == 0 || !m.AutoUpdate {
				t.Fatalf("the selection ended: %+v", m)
			}
		})
	}
}
