package store

import (
	"os"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
)

func TestHarnessEventReplay(t *testing.T) {
	t0 := time.Now().Add(-time.Hour)
	var events []HarnessEvent
	add := func(kind, entity string, registry map[string]string) {
		events = append(events, HarnessEvent{Kind: kind, Entity: entity, Registry: registry, NativeID: "a", At: t0.Add(time.Duration(len(events)) * time.Second)})
	}
	check := func(state, reason string) {
		t.Helper()
		latest := events[len(events)-1].At
		got, ok := projectHarness(events, "claude", latest)
		if !ok || got.State != state || got.Reason != reason || got.Source != "claude-hooks" || got.LastEvent != latest {
			t.Fatalf("after %s: %+v (%t), want %s %q", events[len(events)-1].Kind, got, ok, state, reason)
		}
	}
	add("session_start", "", nil)
	add("turn_start", "p", nil)
	add("task_start", "task", nil)
	add("task_start", "task", nil)
	add("turn_end", "p", nil)
	check("busy", "1 open task")
	add("task_end", "task", nil)
	check("stable", "")
	add("turn_start", "next", nil)
	add("subagent_start", "a", nil)
	add("subagent_start", "b", nil)
	add("turn_end", "next", nil)
	check("busy", "2 subagents")
	add("subagent_end", "b", nil)
	check("busy", "1 subagent")
	add("wait_permission", "", nil)
	check("dialog", "Permission requested")
	add("resume", "", nil)
	check("busy", "1 subagent")
	add("turn_end", "", map[string]string{"a": "subagent", "s": "shell", "w": "workflow", "m": "background task"})
	check("busy", "1 shell, 1 workflow, 1 subagent, 1 background task")
	add("subagent_end", "a", nil)
	check("busy", "1 shell, 1 workflow, 1 background task")
	add("turn_end", "", map[string]string{})
	check("stable", "")
	add("session_end", "", nil)
	add("turn_start", "future", nil)
	if _, ok := projectHarness(events, "claude", events[len(events)-1].At); ok {
		t.Fatal("late event reopened ended session")
	}
}

func TestHarnessActivityExpiresEvenWithHeartbeats(t *testing.T) {
	start := time.Now()
	events := []HarnessEvent{{Kind: "turn_start", NativeID: "n", At: start}}
	if _, ok := projectHarness(events, "codex", start.Add(harnessSilence+time.Second)); ok {
		t.Fatal("silent harness remained active")
	}
	events = append(events, HarnessEvent{Kind: "heartbeat", NativeID: "n", At: start.Add(14 * time.Minute)})
	got, ok := projectHarness(events, "codex", start.Add(20*time.Minute))
	if !ok || got.State != "busy" || got.LastEvent != start {
		t.Fatalf("heartbeat changed semantic state: %+v", got)
	}
	events = append(events, HarnessEvent{Kind: "heartbeat", NativeID: "n", At: start.Add(28 * time.Minute)})
	if _, ok := projectHarness(events, "codex", start.Add(31*time.Minute)); ok {
		t.Fatal("heartbeat kept stale foreground busy")
	}
	if _, ok := projectHarness(events[1:], "codex", start.Add(28*time.Minute)); ok {
		t.Fatal("liveness alone identified idle")
	}
}

func TestUsageMonitorCanCorroborateAnIdleSessionAfterQuotaAgesOut(t *testing.T) {
	ctx := t.Context()
	st := openStore(t, t.TempDir())
	enrollment := Enrollment{HubPub: pubKey(1), WorkerID: "work", Owner: "owner", OwnerID: "owner-id"}
	if err := st.SaveEnrollment(ctx, enrollment); err != nil {
		t.Fatal(err)
	}
	storeApprovedUsageWelcome(t, st, enrollment)
	grant, err := st.UsageMonitorGrantID(ctx, enrollment.WorkerID, enrollment.OwnerID)
	if err != nil || grant == "" {
		t.Fatalf("no approved monitor grant: %v", err)
	}
	now := time.Now()
	start := now.Add(-21 * time.Minute)
	settled := now.Add(-20 * time.Minute)
	e := HarnessEvent{Session: "idle", Pane: "%1", Created: start.Unix(), Harness: "claude", ProcessPID: os.Getpid(),
		ProcessBirth: agentdetect.ProcessBirth(os.Getpid()), NativeID: ops.UsageID("fake monitor"), At: start, Kind: "session_start"}
	if e.ProcessBirth == "" {
		t.Skip("process lifetime unavailable on this platform")
	}
	add := func(at time.Time, kind string, registry map[string]string) {
		t.Helper()
		e.At, e.Kind, e.Registry = at, kind, registry
		if err := st.RecordHarnessEvent(ctx, grant, e); err != nil {
			t.Fatal(err)
		}
	}
	add(start, "session_start", nil)
	add(settled, "turn_end", map[string]string{})
	add(settled.Add(time.Second), "heartbeat", nil)
	if _, ok, err := st.NativeHarnessState(ctx, e.Session, e.Pane, e.Harness, e.Created, now); err != nil || ok {
		t.Fatalf("ordinary display state must expire after idle silence: %t, %v", ok, err)
	}
	got, ok, err := st.MonitorHarnessState(ctx, e.Session, e.Pane, e.Harness, e.Created, now)
	if err != nil || !ok || got.State != ops.PaneStateStable || !got.RuntimeKnown || got.LastHeartbeat.IsZero() {
		t.Fatalf("monitor lost an idle session's bounded local evidence: %+v, %t, %v", got, ok, err)
	}
	if _, ok, err := st.MonitorHarnessState(ctx, e.Session, e.Pane, e.Harness, e.Created, now.Add(UsageMonitorStateAge)); err != nil || ok {
		t.Fatalf("monitor accepted aged-out evidence: %t, %v", ok, err)
	}
	add(now.Add(-time.Minute), "turn_start", nil)
	got, ok, err = st.MonitorHarnessState(ctx, e.Session, e.Pane, e.Harness, e.Created, now)
	if err != nil || !ok || got.State != ops.PaneStateBusy {
		t.Fatalf("monitor lost a more recent turn: %+v, %t, %v", got, ok, err)
	}
}

func TestUsageMonitorAuthenticationEvidenceSurvivesOnlyUntilSuccess(t *testing.T) {
	ctx := t.Context()
	st := openStore(t, t.TempDir())
	enrollment := Enrollment{HubPub: pubKey(1), WorkerID: "work", Owner: "owner", OwnerID: "owner-id"}
	if err := st.SaveEnrollment(ctx, enrollment); err != nil {
		t.Fatal(err)
	}
	storeApprovedUsageWelcome(t, st, enrollment)
	grant, err := st.UsageMonitorGrantID(ctx, enrollment.WorkerID, enrollment.OwnerID)
	if err != nil || grant == "" {
		t.Fatalf("no approved monitor grant: %v", err)
	}
	now := time.Now()
	start := now.Add(-26 * time.Hour)
	e := HarnessEvent{Session: "idle", Pane: "%1", Created: start.Unix(), Harness: "claude", ProcessPID: os.Getpid(),
		ProcessBirth: agentdetect.ProcessBirth(os.Getpid()), NativeID: ops.UsageID("fake monitor")}
	if e.ProcessBirth == "" {
		t.Skip("process lifetime unavailable on this platform")
	}
	add := func(at time.Time, kind string) {
		t.Helper()
		e.At, e.Kind = at, kind
		if err := st.RecordHarnessEvent(ctx, grant, e); err != nil {
			t.Fatal(err)
		}
	}
	check := func(pane, want string) {
		t.Helper()
		got, err := st.MonitorAuthEvidence(ctx, e.Session, pane, e.Created, e.ProcessPID, e.ProcessBirth, now, time.Time{})
		if err != nil || got != want {
			t.Fatalf("auth evidence in %s = %q, %v; want %q", pane, got, err, want)
		}
	}
	add(start, "session_start")
	add(start.Add(time.Second), "turn_auth_failed")
	check(e.Pane, "pending")
	add(now.Add(-4*time.Minute), "turn_end")
	add(now.Add(-3*time.Minute), "heartbeat")
	check(e.Pane, "failed")
	check("%2", "")
	// A login proven since then ends the failure, an older one does not,
	// and a failure after the proven login counts again.
	for _, c := range []struct {
		since time.Time
		want  string
	}{{start, "failed"}, {start.Add(2 * time.Second), ""}, {now.Add(-time.Minute), ""}} {
		if got, err := st.MonitorAuthEvidence(ctx, e.Session, e.Pane, e.Created, e.ProcessPID, e.ProcessBirth, now, c.since); err != nil || got != c.want {
			t.Fatalf("auth evidence with a login proven since %s = %q, %v; want %q", c.since, got, err, c.want)
		}
	}
	e.NativeID = ops.UsageID("new conversation")
	add(now.Add(-2*time.Minute), "session_start")
	check(e.Pane, "pending")
	add(now.Add(-time.Minute), "turn_succeeded")
	check(e.Pane, "")
}

func TestUsageMonitorSchedulesDoNotChangeOrdinaryState(t *testing.T) {
	now := time.Now()
	makeEvent := func(kind string, offset time.Duration, known, pending bool, registry map[string]string) HarnessEvent {
		t.Helper()
		e := HarnessEvent{Kind: kind, NativeID: "fixture", Harness: "claude", At: now.Add(offset), Registry: registry, SchedulesKnown: known, PendingSchedules: pending}
		raw, err := encodeHarnessRegistry(e)
		if err != nil {
			t.Fatal(err)
		}
		var replay HarnessEvent
		if err := decodeHarnessRegistry(string(raw), &replay); err != nil {
			t.Fatal(err)
		}
		e.SchedulesKnown, e.PendingSchedules, e.Registry = replay.SchedulesKnown, replay.PendingSchedules, replay.Registry
		return e
	}
	first := makeEvent("turn_succeeded", -time.Minute, true, true, nil)
	if first.Registry != nil {
		t.Fatal("schedule-only evidence claimed knowledge of the task registry")
	}
	events := []HarnessEvent{first}
	check := func(known, pending bool) {
		t.Helper()
		state, ok := projectHarness(events, "claude", now)
		if !ok || state.State != ops.PaneStateStable || state.Reason != "" || state.SchedulesKnown != known || state.PendingSchedules != pending {
			t.Fatalf("schedule projection = %+v, want stable, known=%t pending=%t", state, known, pending)
		}
	}
	check(true, true)
	events = append(events, makeEvent("subagent_end", -30*time.Second, false, false, map[string]string{}))
	check(false, true)
	events = append(events, makeEvent("subagent_end", -time.Second, true, false, map[string]string{}))
	check(true, false)
}

// Lifecycle events are kept for a day. A wake-up or running background work
// that the last report of a conversation named is kept until a later report
// says otherwise, or another conversation or process takes the pane.
func TestHarnessOpenWorkOutlivesTheJournal(t *testing.T) {
	birth := agentdetect.ProcessBirth(os.Getpid())
	if birth == "" {
		t.Skip("process lifetime unavailable on this platform")
	}
	shell := map[string]string{ops.UsageID("entity", "shell"): "shell"}
	type report struct {
		ago            time.Duration
		kind           string
		registry       map[string]string
		known, pending bool
		native, birth  string
		pane, entity   string
	}
	hour := time.Hour
	for _, tc := range []struct {
		name            string
		events          []report
		pending, active bool
		// Kept beyond the day: what is open, and the last turn.
		kept int
	}{
		{"wake-up", []report{{ago: 72 * hour, kind: "turn_succeeded", registry: map[string]string{}, known: true, pending: true}}, true, false, 1},
		{"wake-up of a subagent", []report{{ago: 72 * hour, kind: "turn_start"}, {ago: 71 * hour, kind: "subagent_end", entity: ops.UsageID("entity", "agent"), known: true, pending: true}}, true, false, 2},
		{"wake-up, then a report without schedules", []report{{ago: 72 * hour, kind: "turn_succeeded", known: true, pending: true},
			{ago: 48 * hour, kind: "turn_succeeded", registry: map[string]string{}}}, true, false, 2},
		{"background shell", []report{{ago: 72 * hour, kind: "turn_succeeded", registry: shell, known: true}}, false, true, 1},
		{"resolved", []report{{ago: 72 * hour, kind: "turn_succeeded", registry: shell, known: true, pending: true},
			{ago: 48 * hour, kind: "turn_succeeded", registry: map[string]string{}, known: true}}, false, false, 1},
		{"at rest", []report{{ago: 72 * hour, kind: "turn_succeeded", registry: map[string]string{}, known: true}}, false, false, 1},
		// Escape ends a turn without a report and a planning list has no
		// end: neither may hold a session for good.
		{"open turn and planning item", []report{{ago: 72 * hour, kind: "task_start", entity: ops.UsageID("entity", "plan")}, {ago: 71 * hour, kind: "turn_start"}}, false, false, 1},
		{"another conversation", []report{{ago: 72 * hour, kind: "turn_succeeded", registry: shell, known: true, pending: true, native: "left"},
			{ago: 48 * hour, kind: "session_start"}}, false, false, 1},
		{"ended", []report{{ago: 72 * hour, kind: "turn_succeeded", registry: shell, known: true, pending: true}, {ago: 48 * hour, kind: "session_end"}}, false, false, 0},
		{"another process", []report{{ago: 72 * hour, kind: "turn_succeeded", registry: shell, known: true, pending: true, birth: "gone"}}, false, false, 0},
		{"another pane", []report{{ago: 72 * hour, kind: "turn_succeeded", registry: shell, known: true, pending: true, pane: "%2"}}, false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			st, en := limitsStore(t)
			grant, err := st.UsageGrantID(ctx, en.WorkerID)
			if err != nil || grant == "" {
				t.Fatalf("no usage grant: %v", err)
			}
			now := time.Now()
			created := now.Add(-96 * hour).Unix()
			record := func(r report) {
				t.Helper()
				e := HarnessEvent{Session: "alone", Pane: "%1", Created: created, Harness: "claude", ProcessPID: os.Getpid(), ProcessBirth: birth,
					NativeID: ops.UsageID("native"), At: now.Add(-r.ago), Kind: r.kind, Entity: r.entity, Registry: r.registry,
					SchedulesKnown: r.known, PendingSchedules: r.pending}
				if r.native != "" {
					e.NativeID = ops.UsageID(r.native)
				}
				if r.birth != "" {
					e.ProcessBirth = r.birth
				}
				if r.pane != "" {
					e.Pane = r.pane
				}
				if err := st.RecordHarnessEvent(ctx, grant, e); err != nil {
					t.Fatal(err)
				}
			}
			for _, r := range tc.events {
				record(r)
			}
			// The status line goes on repainting with nobody there.
			for range 3 {
				record(report{kind: "heartbeat"})
			}
			got, _, err := st.MonitorHarnessStateRetained(ctx, "alone", "%1", "claude", created, now)
			if err != nil || got.PendingSchedules != tc.pending || (got.State == ops.PaneStateBusy) != tc.active || tc.active && got.Reason != "1 shell" {
				t.Fatalf("retained state = %+v, %v; want pending=%t active=%t", got, err, tc.pending, tc.active)
			}
			if _, ok, err := st.MonitorHarnessState(ctx, "alone", "%1", "claude", created, now); err != nil || ok {
				t.Fatalf("old evidence was taken for the current state: %t, %v", ok, err)
			}
			var kept int
			if err := st.db.QueryRowContext(ctx, "SELECT count(*) FROM harness_events WHERE pane='%1' AND kind<>'heartbeat'").Scan(&kept); err != nil {
				t.Fatal(err)
			}
			if kept != tc.kept {
				t.Fatalf("%d old events were kept, want %d", kept, tc.kept)
			}
		})
	}
}

// Whether a conversation was ever used stays known after days of silence: a
// used one without a transcript is not taken for a new one.
func TestHarnessUseOfAConversationOutlivesTheJournal(t *testing.T) {
	birth := agentdetect.ProcessBirth(os.Getpid())
	if birth == "" {
		t.Skip("process lifetime unavailable on this platform")
	}
	const hour = time.Hour
	for _, tc := range []struct {
		name          string
		kinds         []string // two hours apart, the last one 26 hours ago
		started, used bool
	}{
		{"a start and no turn", []string{"session_start"}, true, false},
		{"a start and turns", []string{"session_start", "turn_start", "turn_end", "turn_start", "turn_succeeded"}, true, true},
		{"a turn without a start", []string{"turn_succeeded"}, false, true},
		{"a turn left with Escape", []string{"session_start", "turn_start"}, true, true},
		{"a failed turn", []string{"session_start", "turn_start", "turn_auth_failed"}, true, true},
		{"turns before the last start", []string{"session_start", "turn_start", "turn_end", "session_start"}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			st, en := limitsStore(t)
			grant, err := st.UsageGrantID(ctx, en.WorkerID)
			if err != nil || grant == "" {
				t.Fatalf("no usage grant: %v", err)
			}
			now := time.Now()
			e := HarnessEvent{Session: "used", Pane: "%1", Created: now.Add(-96 * hour).Unix(), Harness: "claude", ProcessPID: os.Getpid(),
				ProcessBirth: birth, NativeID: ops.UsageID("native")}
			for i, kind := range tc.kinds {
				e.Kind, e.At = kind, now.Add(-26*hour-time.Duration(len(tc.kinds)-1-i)*2*hour)
				if err := st.RecordHarnessEvent(ctx, grant, e); err != nil {
					t.Fatal(err)
				}
			}
			e.Kind, e.At = "heartbeat", now
			if err := st.RecordHarnessEvent(ctx, grant, e); err != nil {
				t.Fatal(err)
			}
			got, ok, err := st.MonitorHarnessStateRetained(ctx, e.Session, e.Pane, e.Harness, e.Created, now)
			if err != nil || !ok || got.State != ops.PaneStateStable || !got.SessionStarted.IsZero() != tc.started || got.TurnSeen != tc.used {
				t.Fatalf("retained state = %+v, %t, %v; want started=%t used=%t at rest", got, ok, err, tc.started, tc.used)
			}
			if _, ok, err := st.MonitorHarnessState(ctx, e.Session, e.Pane, e.Harness, e.Created, now); err != nil || ok {
				t.Fatalf("old evidence was taken for the current state: %t, %v", ok, err)
			}
			var kept int
			if err := st.db.QueryRowContext(ctx, "SELECT count(*) FROM harness_events WHERE kind<>'heartbeat'").Scan(&kept); err != nil || kept > 2 {
				t.Fatalf("%d old events were kept, %v", kept, err)
			}
		})
	}
}

// A busy day holds more events than one replay reads. What the newest report
// left open must show all the same.
func TestHarnessOpenWorkShowsAfterABusyDay(t *testing.T) {
	ctx := t.Context()
	st, en := limitsStore(t)
	grant, err := st.UsageGrantID(ctx, en.WorkerID)
	if err != nil || grant == "" {
		t.Fatalf("no usage grant: %v", err)
	}
	now := time.Now()
	e := HarnessEvent{Session: "busy", Pane: "%1", Created: now.Add(-20 * time.Hour).Unix(), Harness: "claude", ProcessPID: os.Getpid(),
		ProcessBirth: agentdetect.ProcessBirth(os.Getpid()), NativeID: ops.UsageID("native"), At: now.Add(-10 * time.Hour), Kind: "batch_end"}
	if e.ProcessBirth == "" {
		t.Skip("process lifetime unavailable on this platform")
	}
	if err := st.RecordHarnessEvent(ctx, grant, e); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
 INSERT INTO harness_events(session,pane,created,pid,birth,harness,native,kind,entity,registry,at)
 SELECT session,pane,created,pid,birth,harness,native,kind,entity,registry,at+i FROM harness_events,n`, maxHarnessEvents+100); err != nil {
		t.Fatal(err)
	}
	e.At, e.Kind, e.SchedulesKnown, e.PendingSchedules = now.Add(-2*time.Hour), "turn_succeeded", true, true
	if err := st.RecordHarnessEvent(ctx, grant, e); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := st.MonitorHarnessStateRetained(ctx, e.Session, e.Pane, e.Harness, e.Created, now); err != nil || !ok || !got.PendingSchedules {
		t.Fatalf("retained state = %+v, %t, %v; want the pending wake-up", got, ok, err)
	}
	// Neither does it matter how much was recorded after that report.
	if _, err := st.db.ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
 INSERT INTO harness_events(session,pane,created,pid,birth,harness,native,kind,entity,registry,at)
 SELECT session,pane,created,pid,birth,harness,native,'batch_end',entity,'null',at+i FROM harness_events,n WHERE kind='turn_succeeded'`, maxHarnessEvents+100); err != nil {
		t.Fatal(err)
	}
	e.At, e.Kind, e.SchedulesKnown, e.PendingSchedules = now.Add(-time.Hour), "turn_end", false, false
	if err := st.RecordHarnessEvent(ctx, grant, e); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := st.MonitorHarnessStateRetained(ctx, e.Session, e.Pane, e.Harness, e.Created, now); err != nil || !ok || !got.PendingSchedules {
		t.Fatalf("retained state = %+v, %t, %v; want the wake-up before %d newer events", got, ok, err, maxHarnessEvents+100)
	}
}

func TestHarnessJournalConsentRestartAndPaneGeneration(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s := openStore(t, dir)
	en := Enrollment{HubPub: pubKey(1), WorkerID: "work", Owner: "owner"}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	storeApprovedUsageWelcome(t, s, en)
	grant, err := s.UsageGrantID(ctx, en.WorkerID)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().Add(-time.Minute)
	e := HarnessEvent{Session: "from-pane", Pane: "%7", Created: base.Unix(), Harness: "claude", ProcessPID: os.Getpid(), ProcessBirth: agentdetect.ProcessBirth(os.Getpid()), NativeID: ops.UsageID("test", "old"), At: base, Kind: "session_start"}
	if e.ProcessBirth == "" {
		t.Skip("process lifetime unavailable on this platform")
	}
	add := func(offset int, kind string) {
		t.Helper()
		e.At = base.Add(time.Duration(offset) * time.Second)
		e.Kind = kind
		if err := s.RecordHarnessEvent(ctx, grant, e); err != nil {
			t.Fatal(err)
		}
	}
	add(0, "session_start")
	id := ops.UsageID("test", "shell")
	e.Registry = map[string]string{id: "shell"}
	add(4, "turn_end")
	e.Registry = nil
	add(1, "turn_start") // async hook committed out of order
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openStore(t, dir)
	read := func(pane string, created int64) (HarnessState, bool) {
		t.Helper()
		got, ok, err := s.NativeHarnessState(ctx, e.Session, pane, e.Harness, created, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return got, ok
	}
	if got, ok := read("%7", e.Created); !ok || got.Reason != "1 shell" {
		t.Fatalf("reopened journal: %+v", got)
	}
	if _, ok := read("%8", e.Created); ok {
		t.Fatal("different pane")
	}
	if _, ok := read("%7", e.Created+1); ok {
		t.Fatal("reused session name")
	}
	oldID := e.NativeID
	e.NativeID = ops.UsageID("test", "new")
	add(5, "session_start")
	e.NativeID = oldID
	add(6, "turn_start")
	if got, ok := read("%7", e.Created); !ok || got.State != "stable" {
		t.Fatalf("late old session: %+v", got)
	}
	e.NativeID = ops.UsageID("test", "new")
	e.ProcessBirth = "obsolete"
	add(7, "turn_start")
	if _, ok := read("%7", e.Created); ok {
		t.Fatal("expired process accepted")
	}
	if _, err := s.db.Exec("UPDATE hub_enrollment SET usage_baseline_policy=0 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordHarnessEvent(ctx, grant, e); err == nil {
		t.Fatal("revoked grant wrote events")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM harness_events").Scan(&count); err != nil || count != 0 {
		t.Fatalf("revocation left %d events: %v", count, err)
	}
}

func TestChildWaitSurvivesParentStopUntilChildResumes(t *testing.T) {
	start := time.Now().Add(-time.Minute)
	events := []HarnessEvent{
		{Kind: "turn_start", At: start},
		{Kind: "subagent_start", Entity: "a", At: start.Add(time.Second)},
		{Kind: "wait_permission", Entity: "a", At: start.Add(2 * time.Second)},
		{Kind: "resume", Entity: "b", At: start.Add(3 * time.Second)},
		{Kind: "turn_end", At: start.Add(4 * time.Second)},
	}
	got, ok := projectHarness(events, "claude", time.Now())
	if !ok || got.State != "dialog" {
		t.Fatalf("parent released child wait: %+v", got)
	}
	events = append(events, HarnessEvent{Kind: "resume", Entity: "a", At: start.Add(5 * time.Second)})
	got, ok = projectHarness(events, "claude", time.Now())
	if !ok || got.State != "busy" || got.Reason != "1 subagent" {
		t.Fatalf("child did not resume: %+v", got)
	}
}

func TestEmptyRegistryDistinguishesPlannerFromRuntime(t *testing.T) {
	now := time.Now()
	events := []HarnessEvent{
		{Kind: "task_start", Entity: "planner", At: now},
		{Kind: "turn_end", Registry: map[string]string{}, At: now},
	}
	got, ok := projectHarness(events, "claude", now)
	if !ok || got.State != "stable" || got.Reason != "1 open task" || !got.RuntimeKnown {
		t.Fatalf("pending planner task treated as a running process: %+v", got)
	}
}
