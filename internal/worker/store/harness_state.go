package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
)

// HarnessEvent contains only projected, grant-scoped identifiers. A non-nil
// Registry replaces the observed runtime task set, including an empty snapshot.
type HarnessEvent struct {
	ProcessPID                                     int
	ProcessBirth                                   string
	Session, Pane, Harness, NativeID, Kind, Entity string
	Created                                        int64
	At                                             time.Time
	Registry                                       map[string]string
	SchedulesKnown, PendingSchedules               bool
}

type HarnessState struct {
	RuntimeKnown          bool   // local-only completeness of the Claude runtime registry
	SchedulesKnown        bool   // local-only, known from the latest schedule projection
	PendingSchedules      bool   // local-only presence, without ids or schedule contents
	ProcessPID            int    // local-only foreground correlation
	ProcessBirth          string // local-only process generation
	NativeID              string // grant-scoped conversation digest, local only
	State, Reason, Source string
	SessionStarted        time.Time // local-only native launch or resume evidence
	// TurnSeen is local-only: this conversation generation has a turn in the
	// replayed window. With SessionStarted it shows a conversation that has
	// had no turn since it started.
	TurnSeen bool
	// StartedByClear is local-only: the latest start of this conversation
	// was reported by the harness as the result of its clear command.
	StartedByClear bool
	LastEvent      time.Time
	LastHeartbeat  time.Time // local-only proof that the status line is exporting
}

var harnessSchedulesKey = ops.UsageID("harness-monitor-schedules")

// HarnessClearStart is the entity of a session_start that the harness
// reported as the result of its own clear command. Other starts (launch,
// resume) carry no entity.
var HarnessClearStart = ops.UsageID("harness-session-start", "clear")

const (
	harnessSilence   = 15 * time.Minute
	harnessMaxAge    = 30 * time.Minute
	maxHarnessEvents = 1024
)

// UsageMonitorStateAge bounds historical evidence used alongside a fresh
// composer check. An idle Claude status line can be silent for over 15 minutes
// without having stopped exporting or changed state.
const UsageMonitorStateAge = time.Hour

func harnessDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func (s *Store) RecordHarnessEvent(ctx context.Context, grant string, e HarnessEvent) error {
	if grant == "" || e.ProcessPID <= 0 || e.ProcessBirth == "" || len(e.ProcessBirth) > 128 || !ops.ValidSessionName(e.Session) || len(e.Pane) > 16 || e.Pane == "" || e.Created <= 0 || e.At.Unix() < e.Created || e.At.After(time.Now()) ||
		(e.Harness != "codex" && e.Harness != "claude") || !harnessDigest(e.NativeID) || (e.Entity != "" && !harnessDigest(e.Entity)) || len(e.Registry) > 256 {
		return errors.New("invalid harness event binding")
	}
	switch e.Kind {
	case "task_start", "task_end", "subagent_start", "subagent_end":
		if e.Entity == "" {
			return errors.New("missing harness entity")
		}
	case "session_start", "session_end", "turn_start", "turn_end", "wait_permission", "wait_input", "resume", "batch_end", "idle", "heartbeat":
	case "turn_succeeded", "turn_auth_failed":
		if e.Harness != "claude" {
			return errors.New("unexpected Claude hook evidence on another harness")
		}
	default:
		return errors.New("unknown harness event")
	}
	for id, kind := range e.Registry {
		if !harnessDigest(id) || !slices.Contains([]string{"shell", "workflow", "subagent", "background task"}, kind) {
			return errors.New("invalid runtime task")
		}
	}
	registry, err := encodeHarnessRegistry(e)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Fence changes of ownership or monitoring consent inside the writer transaction.
	change, err := tx.ExecContext(ctx, `INSERT INTO harness_events(session,pane,created,pid,birth,harness,native,kind,entity,registry,at)
 SELECT ?,?,?,?,?,?,?,?,?,?,? FROM effective_usage_enrollment WHERE id=1 AND grant_id=?`, e.Session, e.Pane, e.Created, e.ProcessPID, e.ProcessBirth, e.Harness, e.NativeID, e.Kind, e.Entity, string(registry), e.At.UnixNano(), grant)
	if err != nil {
		return err
	}
	if n, _ := change.RowsAffected(); n != 1 {
		return errors.New("harness monitoring grant expired")
	}
	// Compact liveness independently so a rapidly redrawn status line cannot
	// crowd lifecycle observations out of the bounded replay window.
	if e.Kind == "heartbeat" {
		if _, err = tx.ExecContext(ctx, `DELETE FROM harness_events WHERE session=? AND pane=? AND created=? AND harness=? AND native=? AND kind='heartbeat' AND seq<>(SELECT seq FROM harness_events WHERE session=? AND pane=? AND created=? AND harness=? AND native=? AND kind='heartbeat' ORDER BY at DESC,seq DESC LIMIT 1)`, e.Session, e.Pane, e.Created, e.Harness, e.NativeID, e.Session, e.Pane, e.Created, e.Harness, e.NativeID); err != nil {
			return err
		}
	}
	// Preserve the last unresolved error for the bound process until a
	// later Stop or replacement failure. An aged event must never be
	// mistaken for recovery merely because local credentials are configured.
	//
	// Preserve open work the same way: a wake-up still to come, or work that
	// runs in the background, is not over because its report is old and
	// nothing on the screen shows it. It ends with a later report about the
	// same, with the conversation, or with the process in this pane. An open
	// turn, dialog or planning item is not kept: those end without a report
	// (Escape), and the screen shows them.
	//
	// Preserve the last start of the process in this pane and the last turn
	// of its conversation too, at most one event each: whether a conversation
	// was ever used is a fact, however long it has been silent.
	if _, err = tx.ExecContext(ctx, `DELETE FROM harness_events WHERE seq IN (
 SELECT old.seq FROM harness_events old WHERE old.at<?1 AND (old.kind<>'turn_auth_failed' OR EXISTS (
  SELECT 1 FROM harness_events newer
  WHERE newer.session=old.session AND newer.pane=old.pane AND newer.created=old.created AND newer.harness=old.harness
	    AND newer.pid=old.pid AND newer.birth=old.birth AND (newer.at,newer.seq)>(old.at,old.seq)
	    AND newer.kind IN ('turn_succeeded','turn_auth_failed')))
  AND (old.kind='heartbeat' OR old.registry IN ('null','{}') OR EXISTS (
   SELECT 1 FROM harness_events newer
   WHERE newer.session=old.session AND (newer.at,newer.seq)>(old.at,old.seq) AND (newer.created<>old.created OR
     newer.pane=old.pane AND (newer.pid<>old.pid OR newer.birth<>old.birth OR newer.kind='session_start' OR
       newer.kind='session_end' AND newer.native=old.native)))
  OR NOT (coalesce(json_extract(old.registry,?2),'') LIKE 'pending%' AND NOT EXISTS (
   SELECT 1 FROM harness_events newer
   WHERE newer.session=old.session AND newer.pane=old.pane AND newer.created=old.created AND newer.harness=old.harness
     AND newer.native=old.native AND (newer.at,newer.seq)>(old.at,old.seq) AND newer.kind<>'heartbeat'
     AND json_extract(newer.registry,?2) IS NOT NULL)
   OR EXISTS (SELECT 1 FROM json_each(old.registry) WHERE key<>?3) AND NOT EXISTS (
   SELECT 1 FROM harness_events newer
   WHERE newer.session=old.session AND newer.pane=old.pane AND newer.created=old.created AND newer.harness=old.harness
     AND newer.native=old.native AND (newer.at,newer.seq)>(old.at,old.seq) AND newer.kind<>'heartbeat'
     AND newer.registry<>'null' AND coalesce(json_extract(newer.registry,?2),'') NOT LIKE '%_partial')))
  AND NOT (old.kind IN `+harnessUseKinds+` AND NOT EXISTS (
   SELECT 1 FROM harness_events newer
   WHERE newer.session=old.session AND (newer.at,newer.seq)>(old.at,old.seq) AND (newer.created<>old.created OR
     newer.pane=old.pane AND (newer.pid<>old.pid OR newer.birth<>old.birth OR newer.kind='session_start' OR
       newer.native=old.native AND (newer.kind='session_end' OR old.kind<>'session_start' AND newer.kind IN `+harnessUseKinds+`)))))
 ORDER BY old.at,old.seq LIMIT 128)`, time.Now().Add(-harnessRetained).UnixNano(), `$."`+harnessSchedulesKey+`"`, harnessSchedulesKey); err != nil {
		return err
	}
	return tx.Commit()
}

func encodeHarnessRegistry(e HarnessEvent) ([]byte, error) {
	registry := e.Registry
	if e.SchedulesKnown {
		if e.Harness != "claude" || (e.Kind != "turn_succeeded" && e.Kind != "subagent_end") {
			return nil, errors.New("invalid schedule observation")
		}
		value := "clear"
		if e.PendingSchedules {
			value = "pending"
		}
		if registry == nil {
			registry = make(map[string]string, 1)
			value += "_partial"
		} else {
			registry = maps.Clone(registry)
		}
		registry[harnessSchedulesKey] = value
	}
	return json.Marshal(registry)
}

func decodeHarnessRegistry(raw string, e *HarnessEvent) error {
	if err := json.Unmarshal([]byte(raw), &e.Registry); err != nil {
		return err
	}
	value := e.Registry[harnessSchedulesKey]
	delete(e.Registry, harnessSchedulesKey)
	if strings.HasSuffix(value, "_partial") {
		e.Registry = nil
		value = strings.TrimSuffix(value, "_partial")
	}
	e.SchedulesKnown = value == "clear" || value == "pending"
	e.PendingSchedules = value == "pending"
	return nil
}

// MonitorAuthEvidence reads the last typed authentication result of the exact
// Claude process and its latest native conversation generation. A different
// conversation with an unresolved failure yields "pending" until this one
// reports a subsequent successful Stop. A failure up to loginSince (zero for
// none) belongs to an earlier login: the caller proved the login the profile
// has had since then.
func (s *Store) MonitorAuthEvidence(ctx context.Context, session, pane string, created int64, pid int, birth string, now, loginSince time.Time) (string, error) {
	if birth == "" || agentdetect.ProcessBirth(pid) != birth {
		return "", errors.New("the monitored Claude process changed")
	}
	var kind string
	var since int64
	if !loginSince.IsZero() {
		since = loginSince.UnixNano()
	}
	err := s.db.QueryRowContext(ctx, `WITH bound AS (
 SELECT native,kind,at,seq FROM harness_events
 WHERE session=?1 AND pane=?2 AND created=?3 AND harness='claude' AND pid=?4 AND birth=?5 AND at<=?6
   AND (kind<>'turn_auth_failed' OR at>?8)
   AND EXISTS(SELECT 1 FROM effective_usage_enrollment WHERE id=1)
 ), generation AS (
 SELECT native,at,seq FROM bound WHERE kind='session_start' ORDER BY at DESC,seq DESC LIMIT 1
 ), latest AS (
 SELECT native FROM bound ORDER BY at DESC,seq DESC LIMIT 1
 ), authentication AS (
 SELECT b.kind,b.native,b.at,b.seq FROM bound b LEFT JOIN generation g ON TRUE JOIN latest l ON TRUE
 WHERE b.kind IN ('turn_succeeded','turn_auth_failed')
   AND b.native=coalesce(g.native,l.native) AND (g.at IS NULL OR (b.at,b.seq)>=(g.at,g.seq))
 ORDER BY b.at DESC,b.seq DESC LIMIT 1
 ), unresolved AS (
 SELECT f.at,f.seq FROM bound f
 WHERE f.kind='turn_auth_failed' AND NOT EXISTS (
   SELECT 1 FROM bound success WHERE success.kind='turn_succeeded' AND success.native=f.native AND (success.at,success.seq)>(f.at,f.seq))
 ORDER BY f.at DESC,f.seq DESC LIMIT 1
 )
 SELECT CASE
   WHEN a.kind='turn_auth_failed' THEN CASE WHEN EXISTS(
     SELECT 1 FROM bound evidence WHERE evidence.native=a.native AND evidence.at>=?7
   ) THEN 'failed' ELSE 'pending' END
   WHEN u.at IS NOT NULL AND (a.at IS NULL OR (u.at,u.seq)>(a.at,a.seq)) THEN 'pending'
   ELSE '' END
 FROM (SELECT 1) LEFT JOIN authentication a ON TRUE LEFT JOIN unresolved u ON TRUE`, session, pane, created, pid, birth, now.UnixNano(), now.Add(-UsageMonitorStateAge).UnixNano(), since).Scan(&kind)
	return kind, err
}

// NativeHarnessState reads one pane generation. Overflow falls back unless
// replay reaches a session start that makes the truncated prefix immaterial.
func (s *Store) NativeHarnessState(ctx context.Context, session, pane, harness string, created int64, now time.Time) (HarnessState, bool, error) {
	return s.harnessStateWithin(ctx, session, pane, harness, created, now, harnessMaxAge, harnessSilence)
}

// MonitorHarnessState gives the subscription monitor the longer history it
// needs to corroborate a freshly inspected composer. It does not change the
// freshness of any state displayed or used outside that Worker operation.
func (s *Store) MonitorHarnessState(ctx context.Context, session, pane, harness string, created int64, now time.Time) (HarnessState, bool, error) {
	return s.harnessStateWithin(ctx, session, pane, harness, created, now, UsageMonitorStateAge, UsageMonitorStateAge)
}

// MonitorHarnessQuiet reports that the pane's harness recorded no lifecycle
// event at all since the given time: a session left alone, which says
// nothing about its state and nothing against it either. A heartbeat is the
// Claude Code status line repainting (also on a timer, with nobody there)
// and is not a lifecycle event.
func (s *Store) MonitorHarnessQuiet(ctx context.Context, session, pane, harness string, created int64, since time.Time) (bool, error) {
	var events int
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM harness_events WHERE session=? AND pane=? AND created=? AND harness=? AND at>=? AND kind<>'heartbeat')`,
		session, pane, created, harness, since.UnixNano()).Scan(&events)
	return err == nil && events == 0, err
}

// harnessRetained is how long lifecycle events are kept. Open work is kept
// for longer, until it is over (RecordHarnessEvent).
const harnessRetained = 24 * time.Hour

// harnessUseKinds are the events that tell whether a conversation was used: its
// start and its turns.
const harnessUseKinds = `('session_start','turn_start','turn_end','turn_succeeded','turn_auth_failed')`

// harnessKept, as an age limit, stands for every event still kept.
const harnessKept = time.Duration(math.MaxInt64)

// MonitorHarnessStateRetained projects the pane's state from every
// lifecycle event still kept. It never shows that a session is at rest now;
// it shows work that an older event left open (a pending schedule, a dialog,
// a turn that did not end). What the harness last reported about schedules
// (PendingSchedules) and background work (Reason) counts however old it is,
// and so do the last start (SessionStarted) and turn (TurnSeen) of the
// conversation. State is empty when only a pending schedule is known.
func (s *Store) MonitorHarnessStateRetained(ctx context.Context, session, pane, harness string, created int64, now time.Time) (HarnessState, bool, error) {
	return s.harnessStateWithin(ctx, session, pane, harness, created, now, harnessKept, harnessKept)
}

func (s *Store) harnessStateWithin(ctx context.Context, session, pane, harness string, created int64, now time.Time, maxAge, silence time.Duration) (HarnessState, bool, error) {
	// An old turn in a long-lived pane cannot displace newer observations
	// from the bounded replay. A session-start fence remains effective even
	// when its own state has aged out. Read both from one SQLite snapshot.
	kept := maxAge == harnessKept
	since := now.Add(-maxAge)
	if kept {
		since = now.Add(-harnessRetained)
	}
	rows, err := s.db.QueryContext(ctx, `WITH latest AS (
      SELECT native,pid,birth FROM harness_events WHERE session=?1 AND pane=?2 AND created=?3 AND harness=?4
        AND at<=?5 ORDER BY at DESC,seq DESC LIMIT 1
    ), generation AS (
      SELECT e.native,e.at,e.seq FROM harness_events e JOIN latest l USING(pid,birth)
      WHERE session=?1 AND pane=?2 AND created=?3 AND harness=?4 AND kind='session_start' AND at<=?5
      ORDER BY at DESC,seq DESC LIMIT 1
    )
    SELECT e.native,e.kind,e.entity,e.registry,e.at,e.pid,e.birth FROM harness_events e
      JOIN latest l USING(pid,birth) LEFT JOIN generation g ON TRUE
      WHERE session=?1 AND pane=?2 AND created=?3 AND harness=?4 AND e.at<=?5
        AND (e.at>=?6 OR ?8 AND e.kind<>'heartbeat' AND (e.registry<>'null' OR e.kind IN `+harnessUseKinds+`))
        AND e.native=coalesce(g.native,l.native) AND (g.at IS NULL OR (e.at,e.seq)>=(g.at,g.seq))
        AND EXISTS(SELECT 1 FROM effective_usage_enrollment WHERE id=1)
	      ORDER BY e.at DESC,e.seq DESC LIMIT CASE WHEN ?8 THEN -1 ELSE ?7 END`, session, pane, created, harness, now.UnixNano(), since.UnixNano(), maxHarnessEvents+1, kept)
	if err != nil {
		return HarnessState{}, false, err
	}
	defer func() { _ = rows.Close() }()
	var events []HarnessEvent
	complete := false
	for rows.Next() {
		var e HarnessEvent
		var registry string
		var at int64
		if err := rows.Scan(&e.NativeID, &e.Kind, &e.Entity, &registry, &at, &e.ProcessPID, &e.ProcessBirth); err != nil {
			return HarnessState{}, false, err
		}
		if err := decodeHarnessRegistry(registry, &e); err != nil {
			return HarnessState{}, false, err
		}
		e.At = time.Unix(0, at)
		events = append(events, e)
		if e.Kind == "session_start" {
			complete = true
			break
		}
	}
	if err := rows.Err(); err != nil {
		return HarnessState{}, false, err
	}
	// A replay cut short says nothing: what it left out may still be open.
	// The kept events are read in full, also those of a very busy day.
	if len(events) == 0 || (len(events) > maxHarnessEvents && !complete && !kept) {
		return HarnessState{}, false, nil
	}
	latest := events[0]
	if agentdetect.ProcessBirth(latest.ProcessPID) != latest.ProcessBirth {
		return HarnessState{}, false, nil
	}
	slices.Reverse(events)
	state, ok := projectHarnessWithin(events, harness, now, maxAge, silence)
	state.ProcessPID = latest.ProcessPID
	state.ProcessBirth = latest.ProcessBirth
	return state, ok, nil
}

type harnessFact struct {
	kind string
	at   time.Time
}

func projectHarness(events []HarnessEvent, harness string, now time.Time) (HarnessState, bool) {
	return projectHarnessWithin(events, harness, now, harnessMaxAge, harnessSilence)
}

func projectHarnessWithin(events []HarnessEvent, harness string, now time.Time, maxAge, silence time.Duration) (HarnessState, bool) {
	var out HarnessState
	out.Source = harness + "-hooks"
	native := events[0].NativeID
	out.NativeID = native
	foreground, turn := "", ""
	var fgAt, lastSeen time.Time
	ended := false
	var registryAt time.Time
	tasks := make(map[string]harnessFact)
	agents := make(map[string]harnessFact)
	waits := make(map[string]harnessFact)
	runtimeTasks := make(map[string]harnessFact)
	for _, e := range events {
		if e.NativeID != native || ended {
			continue
		}
		lastSeen = e.At
		if e.Kind == "session_start" {
			out.SessionStarted = e.At
			out.StartedByClear = e.Entity == HarnessClearStart
		}
		switch e.Kind {
		case "turn_start", "turn_end", "turn_succeeded", "turn_auth_failed":
			out.TurnSeen = true
		}
		if e.Kind == "heartbeat" {
			out.LastHeartbeat = e.At
			continue
		}
		endTurn := e.Kind == "turn_end" || e.Kind == "turn_succeeded" || e.Kind == "turn_auth_failed"
		if endTurn && e.Entity != "" && turn != "" && e.Entity != turn {
			continue
		}
		if e.Kind == "turn_succeeded" || e.Kind == "subagent_end" {
			out.SchedulesKnown = e.SchedulesKnown
			if e.SchedulesKnown {
				out.PendingSchedules = e.PendingSchedules
			}
		}
		if e.Registry != nil {
			registryAt = e.At
			clear(runtimeTasks)
			clear(agents)
			// A full parent registry supersedes earlier detached work.
			for id, k := range e.Registry {
				runtimeTasks[id] = harnessFact{k, e.At}
			}
		}
		switch e.Kind {
		case "session_start", "idle":
			foreground, turn, fgAt = ops.PaneStateStable, "", e.At
			delete(waits, "")
		case "session_end":
			ended = true
		case "turn_start":
			foreground, turn, fgAt = ops.PaneStateBusy, e.Entity, e.At
			if now.Sub(e.At) > harnessRetained {
				// Kept only as a turn that was: Escape ends one without
				// a report.
				foreground, turn = ops.PaneStateStable, ""
			}
			delete(waits, "")
		case "turn_end", "turn_succeeded", "turn_auth_failed":
			foreground, turn, fgAt = ops.PaneStateStable, "", e.At
			delete(waits, "")
		case "wait_permission", "wait_input":
			waits[e.Entity] = harnessFact{e.Kind, e.At}
		case "batch_end", "resume":
			_, waiting := waits[e.Entity]
			activeBatch := e.Kind == "batch_end" && e.Entity == "" && foreground == ops.PaneStateBusy
			if !waiting && !activeBatch {
				continue
			}
			delete(waits, e.Entity)
			if e.Entity == "" {
				foreground, fgAt = ops.PaneStateBusy, e.At
			}
		case "task_start":
			tasks[e.Entity] = harnessFact{"open task", e.At}
		case "task_end":
			delete(tasks, e.Entity)
		case "subagent_start":
			agents[e.Entity] = harnessFact{"subagent", e.At}
		case "subagent_end":
			delete(waits, e.Entity)
			delete(agents, e.Entity)
			delete(runtimeTasks, e.Entity)
		}
		out.LastEvent = e.At
	}
	if ended || now.Sub(lastSeen) > silence || out.LastEvent.IsZero() || now.Sub(out.LastEvent) > maxAge {
		return HarnessState{}, false
	}
	out.RuntimeKnown = !registryAt.IsZero() && now.Sub(registryAt) <= maxAge
	// A parent may finish its foreground turn while a background agent
	// still has a permission dialog. Give permission deterministic priority.
	for _, kind := range []string{"wait_permission", "wait_input"} {
		for _, f := range waits {
			if f.kind == kind && now.Sub(f.at) <= maxAge {
				out.State, out.Reason = ops.PaneStateDialog, "Input requested"
				if kind == "wait_permission" {
					out.Reason = "Permission requested"
				}
				return out, true
			}
		}
	}
	counts := map[string]int{}
	for _, set := range []map[string]harnessFact{runtimeTasks, tasks} {
		for _, f := range set {
			if now.Sub(f.at) <= maxAge {
				counts[f.kind]++
			}
		}
	}
	for id, f := range agents {
		if _, ok := runtimeTasks[id]; !ok && now.Sub(f.at) <= maxAge {
			counts["subagent"]++
		}
	}
	var reasons []string
	for _, k := range []string{"shell", "workflow", "subagent", "background task", "open task"} {
		if n := counts[k]; n > 0 {
			label := k
			if n > 1 {
				label += "s"
			}
			reasons = append(reasons, fmt.Sprintf("%d %s", n, label))
		}
	}
	out.Reason = strings.Join(reasons, ", ")
	// An explicit runtime registry distinguishes pending planning items from actual execution.
	plannerOnly := len(counts) == 1 && counts["open task"] > 0 && out.RuntimeKnown
	if len(reasons) > 0 && !plannerOnly {
		out.State = ops.PaneStateBusy
		return out, true
	}
	if now.Sub(fgAt) > maxAge || foreground == "" {
		if maxAge == harnessKept && out.PendingSchedules {
			return out, true
		}
		return HarnessState{}, false
	}
	out.State = foreground
	return out, true
}
