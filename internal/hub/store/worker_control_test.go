package store

// The switch People and API keys (worker_control.user_managed), all that is
// left of Minion control since v0.34.1.

import (
	"context"
	"errors"
	"testing"
)

func TestWorkerControlDefaults(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	c, err := s.WorkerControl(ctx, "w1")
	if err != nil || !c.UserManaged {
		t.Fatalf("defaults = %+v %v; want user-managed", c, err)
	}
	off := false
	if err := s.SetWorkerControl(ctx, "w1", &off); err != nil {
		t.Fatal(err)
	}
	if c, _ = s.WorkerControl(ctx, "w1"); c.UserManaged {
		t.Fatalf("after set = %+v", c)
	}
	if err := s.SetWorkerControl(ctx, "w1", nil); err != nil {
		t.Fatal(err)
	}
	if c, _ = s.WorkerControl(ctx, "w1"); c.UserManaged {
		t.Fatalf("nil changed the switch: %+v", c)
	}
	if rows, err := s.ListWorkerControl(ctx); err != nil || len(rows) != 1 || rows["w1"].UserManaged {
		t.Fatalf("list = %+v, %v", rows, err)
	}
}

// A change states what the caller saw and is stored only under the owner it
// was decided for.
func TestWorkerControlChangeChecksWhatTheCallerSaw(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.InsertWorker(ctx, nil, worker("wA", 4, "alice", "a")); err != nil {
		t.Fatal(err)
	}
	off, on := false, true
	if err := s.SetWorkerControlIfSeen(ctx, "wA", "alice", &off, &off); !errors.Is(err, ErrControlChanged) {
		t.Fatalf("seen off, stored on: %v", err)
	}
	if err := s.SetWorkerControlIfSeen(ctx, "wA", "alice", &off, &on); err != nil {
		t.Fatal(err)
	}
	if err := s.SetWorkerControlIfOwner(ctx, "wA", "bob", &on); !errors.Is(err, ErrWorkerOwnerChanged) {
		t.Fatalf("another owner: %v", err)
	}
	if c, _ := s.WorkerControl(ctx, "wA"); c.UserManaged {
		t.Fatalf("switch = %+v", c)
	}
}

// A reassignment deletes the switch of the Worker (it was the old owner's).
func TestWorkerControlIsDeletedOnReassignment(t *testing.T) {
	f := newKindFixture(t)
	ctx := context.Background()
	w := f.worker(t, 1, f.u1, "pi", WorkerKindInfrastructure)
	off := false
	if err := f.s.SetWorkerControl(ctx, w.ID, &off); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.ReassignWorker(ctx, ReassignParams{WorkerID: w.ID, NewOwnerID: f.u2, AtMS: 5000}); err != nil {
		t.Fatal(err)
	}
	if c, err := f.s.WorkerControl(ctx, w.ID); err != nil || !c.UserManaged {
		t.Errorf("switch after reassignment = %+v, %v", c, err)
	}
	if n, err := f.s.DeleteSessionControlOfWorker(ctx, nil, w.ID); err != nil || n != 0 {
		t.Errorf("deleted %d, %v; want nothing left", n, err)
	}
}

func TestWorkerContentManagedNeedsTheWorker(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	on := true
	_ = s.SetWorkerControl(ctx, "gone", &on)
	for _, id := range []string{"gone", "never-existed"} {
		if ok, err := s.WorkerContentManaged(ctx, id); ok || err != nil {
			t.Fatalf("%s = %v, %v", id, ok, err)
		}
	}
}
