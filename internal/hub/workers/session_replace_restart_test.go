package workers

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubstore"
)

// A Hub restart between the reconnect snapshot that reports a replaced
// terminal and the purge of the old terminal's grants must not bring the
// grants back (v0.34.0): the new instance is stored in the same transaction
// that ends the grants made for the old terminal, so a Hub that stops right
// after the snapshot (and so never runs the asynchronous purge) restarts
// without them. Before the fix the restart saw the new instance as known,
// first seen 0, and accepted the old grant again.
func TestReplacedSessionGrantDoesNotComeBackAfterARestart(t *testing.T) {
	ctx := context.Background()
	st, err := hubstore.Open(t, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for _, q := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO users(id,username,active,created_at,updated_at) VALUES('alice','alice',1,1,1)`, nil},
		{`INSERT INTO user_roles(user_id,role,source) VALUES('alice','user','local')`, nil},
		{`INSERT INTO workers(id,worker_pub,name,owner_id,kind,created_at,approval) VALUES(?,?,'pi-1','alice','private',1,'approved')`, []any{wAlicePi1.ID, bytes.Repeat([]byte{1}, 32)}},
		{`INSERT INTO workers(id,worker_pub,name,owner_id,kind,created_at,approval) VALUES(?,?,'pi-2','alice','private',1,'approved')`, []any{wAlicePi2.ID, bytes.Repeat([]byte{2}, 32)}},
	} {
		if _, err := st.DB().ExecContext(ctx, q.q, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	nowMS := int64(10_000)
	clock := func() time.Time { return time.UnixMilli(nowMS) }
	snap := func(h *EventHub, s ...SessionState) *Link {
		t.Helper()
		l := h.Connect(wAlicePi2.ID, "pi-2")
		f, err := l.NewFeed()
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Snapshot(0, s); err != nil {
			t.Fatal(err)
		}
		return l
	}
	before := NewEventHub(EventHubOptions{Now: clock, Instances: st})
	snap(before)
	nowMS = 10_700
	l := snap(before, SessionState{Name: "build", InstanceID: "b1"})
	g, err := st.PutSessionGrant(ctx, store.SessionGrantRow{SourceWorkerID: wAlicePi1.ID, SourceSession: "agent",
		TargetWorkerID: wAlicePi2.ID, TargetSession: "build", Level: 3, Authority: store.GrantAuthorityOwner,
		SourceOwnerID: "alice", TargetOwnerID: "alice", UpdatedAt: 11_000, CreatedAt: 11_000}, 0, store.GrantWrite{ActorID: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	// The terminal "build" is replaced while pi-2 is offline; the reconnect
	// snapshot reports the new instance. No purger runs: the Hub stops right
	// after the snapshot.
	l.Disconnect()
	nowMS = 20_000
	snap(before, SessionState{Name: "build", InstanceID: "b2"})
	if _, err := st.SessionGrant(ctx, g.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the old terminal's grant survived the write of the new instance: %v", err)
	}
	var n int
	if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE action = 'grant.end' AND grant_id = ?`, g.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit rows of the end = %d, %v", n, err)
	}
	// The Hub restarts: the stored instance is the new one, first seen 0 in
	// the first snapshot of the process; the grant does not come back.
	nowMS = 30_000
	after := NewEventHub(EventHubOptions{Now: clock, Instances: st})
	snap(after, SessionState{Name: "build", InstanceID: "b2"})
	if at, ok := after.FirstSeen(wAlicePi2.ID, "build"); !ok || at != 0 {
		t.Fatalf("first seen after the restart = %d, %t", at, ok)
	}
	rows, err := st.ListSessionGrants(ctx, store.SessionGrantFilter{})
	if err != nil || len(rows) != 0 {
		t.Fatalf("grants after the restart = %+v, %v", rows, err)
	}
	// A grant made for the new terminal is untouched by a later reconnect
	// with the same instance.
	g2, err := st.PutSessionGrant(ctx, store.SessionGrantRow{SourceWorkerID: wAlicePi1.ID, SourceSession: "agent",
		TargetWorkerID: wAlicePi2.ID, TargetSession: "build", Level: 1, Authority: store.GrantAuthorityOwner,
		SourceOwnerID: "alice", TargetOwnerID: "alice", UpdatedAt: 31_000, CreatedAt: 31_000}, 0, store.GrantWrite{ActorID: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	nowMS = 40_000
	snap(after, SessionState{Name: "build", InstanceID: "b2"})
	if _, err := st.SessionGrant(ctx, g2.ID); err != nil {
		t.Fatalf("the new terminal's grant: %v", err)
	}
}

// failingReplacer is an instance store whose replacing write fails until it
// is told otherwise.
type failingReplacer struct {
	memInstances
	fail     bool
	replaced []map[string]int64
}

func (f *failingReplacer) SaveSessionInstancesReplacing(ctx context.Context, workerID string, in map[string]string, replaced map[string]int64) error {
	f.replaced = append(f.replaced, replaced)
	if f.fail {
		return errors.New("disk full")
	}
	return f.SaveSessionInstances(ctx, workerID, in)
}

// A replacement whose write failed stays pending: every later write of the
// Worker's instances (also one for another name) writes the replacement with
// the purge again, with the first-seen time of the new terminal as the
// cutoff, so a grant made for the new terminal in between survives.
func TestFailedReplacementIsRetried(t *testing.T) {
	inst := &failingReplacer{}
	nowMS := int64(10_000)
	h := NewEventHub(EventHubOptions{Now: func() time.Time { return time.UnixMilli(nowMS) }, Instances: inst})
	snap := func(s ...SessionState) *Link {
		t.Helper()
		l := h.Connect(wAlicePi2.ID, "pi-2")
		f, err := l.NewFeed()
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Snapshot(0, s); err != nil {
			t.Fatal(err)
		}
		return l
	}
	snap()
	nowMS = 10_700
	l := snap(SessionState{Name: "build", InstanceID: "b1"})
	l.Disconnect()
	inst.fail = true
	nowMS = 20_000
	l = snap(SessionState{Name: "build", InstanceID: "b2"})
	if len(inst.replaced) != 1 || inst.replaced[0]["build"] != 20_000 {
		t.Fatalf("replacing writes = %+v", inst.replaced)
	}
	inst.fail = false
	// An update of another name writes the pending replacement with it.
	nowMS = 25_000
	f, err := l.NewFeed()
	if err == nil {
		err = f.Snapshot(0, []SessionState{{Name: "build", InstanceID: "b2"}})
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Apply(Change{Seq: 1, Event: EventSessionAdded, Session: SessionState{Name: "other", InstanceID: "o1"}}); err != nil {
		t.Fatal(err)
	}
	last := inst.replaced[len(inst.replaced)-1]
	if len(inst.replaced) < 2 || last["build"] != 20_000 {
		t.Fatalf("the pending replacement was not written with its first cutoff: %+v", inst.replaced)
	}
	if inst.rows[wAlicePi2.ID]["build"] != "b2" {
		t.Fatalf("stored instance = %+v", inst.rows)
	}
	// Committed: a later write carries it no more.
	n := len(inst.replaced)
	nowMS = 26_000
	if err := f.Apply(Change{Seq: 2, Event: EventSessionAdded, Session: SessionState{Name: "third", InstanceID: "t1"}}); err != nil {
		t.Fatal(err)
	}
	if len(inst.replaced) != n {
		t.Fatalf("a committed replacement was written again: %+v", inst.replaced)
	}
}

// A report without an instance between two terminals of one name does not
// hide the replacement: the event is compared with the last known instance.
func TestReplacementAfterAReportWithoutInstance(t *testing.T) {
	nowMS := int64(10_000)
	h := NewEventHub(EventHubOptions{Now: func() time.Time { return time.UnixMilli(nowMS) }})
	l := h.Connect(wAlicePi2.ID, "pi-2")
	f, err := l.NewFeed()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Snapshot(0, nil); err != nil {
		t.Fatal(err)
	}
	nowMS = 10_700
	if err := f.Apply(Change{Seq: 1, Event: EventSessionAdded, Session: SessionState{Name: "build", InstanceID: "b1"}}); err != nil {
		t.Fatal(err)
	}
	nowMS = 11_000
	if err := f.Apply(Change{Seq: 2, Event: EventStateChanged, Session: SessionState{Name: "build", State: "busy"}}); err != nil {
		t.Fatal(err)
	}
	nowMS = 12_000
	if err := f.Apply(Change{Seq: 3, Event: EventStateChanged, Session: SessionState{Name: "build", InstanceID: "b2", State: "idle"}}); err != nil {
		t.Fatal(err)
	}
	if at, _ := h.FirstSeen(wAlicePi2.ID, "build"); at != 12_000 {
		t.Fatalf("first seen after the replacement = %d, want 12000", at)
	}
}

// Two replacements in a row after a failed write: the write of the last
// terminal carries its own first-seen time as the cutoff, so what was made
// for the terminal in between is ended too.
func TestSecondReplacementTakesItsOwnCutoff(t *testing.T) {
	inst := &failingReplacer{}
	nowMS := int64(10_000)
	h := NewEventHub(EventHubOptions{Now: func() time.Time { return time.UnixMilli(nowMS) }, Instances: inst})
	snap := func(s ...SessionState) {
		t.Helper()
		l := h.Connect(wAlicePi2.ID, "pi-2")
		f, err := l.NewFeed()
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Snapshot(0, s); err != nil {
			t.Fatal(err)
		}
	}
	snap()
	nowMS = 10_700
	snap(SessionState{Name: "build", InstanceID: "a"})
	inst.fail = true
	nowMS = 20_000
	snap(SessionState{Name: "build", InstanceID: "b"})
	inst.fail = false
	nowMS = 30_000
	snap(SessionState{Name: "build", InstanceID: "c"})
	last := inst.replaced[len(inst.replaced)-1]
	if last["build"] != 30_000 || inst.rows[wAlicePi2.ID]["build"] != "c" {
		t.Fatalf("writes = %+v, stored %+v", inst.replaced, inst.rows)
	}
}
