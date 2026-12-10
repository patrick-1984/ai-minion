package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// accessFleet is a small fleet with a master by name, a bound master, an
// acceptance with boxes and a pipe grant row.
func accessFleet(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cvUser(t, s, "root", "admin", true)
	cvWorker(t, s, 1, "w1", "root", true)
	cvWorker(t, s, 2, "w2", "root", true)
	cvMaster(t, s, "w1", "boss", nil)
	cvAccept(t, s, "w2", "w1", nil)
	cvExec(t, s, `UPDATE control_accept SET files_pull = 1, apps_install = 1`)
	cvBound(t, s, 1, "w1", "root", "lead", true, "")
	return s, dir
}

// markConverted writes the marker as the conversion does and opens the
// database again, as a Hub start does.
func markConverted(t *testing.T, s *Store, dir string) *Store {
	t.Helper()
	cvExec(t, s, `INSERT INTO access_conversion (id, converted_at, summary) VALUES (1, 1, '{}')`)
	_ = s.Close()
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s2.Close() })
	return s2
}

// A converted database reads no nomination, acceptance or bound nomination
// in any decision (the old tables stay); one on the old rules reads them as
// in v0.33, and has no pipe grant that counts.
func TestAccessModelTwoStates(t *testing.T) {
	ctx := context.Background()
	s, dir := accessFleet(t)
	if s.AccessConverted() {
		t.Fatal("a fresh database is converted before the conversion")
	}
	if _, err := s.SessionControl(ctx, "w1", "boss"); err != nil {
		t.Fatalf("old rules: session control %v", err)
	}
	if rows, err := s.FileAcceptances(ctx, "w1"); err != nil || len(rows) != 1 {
		t.Fatalf("old rules: file acceptances %+v, %v", rows, err)
	}
	if rows, err := s.ListBoundMasters(ctx, ""); err != nil || len(rows) != 1 {
		t.Fatalf("old rules: bound masters %+v, %v", rows, err)
	}
	f, err := s.AccessMapFacts(ctx)
	if err != nil || len(f.Nominations) != 2 || len(f.Accepts) != 1 {
		t.Fatalf("old rules: map facts %+v, %v", f, err)
	}
	if rows, err := s.PipeGrantsFor(ctx, "w1", "boss"); err != nil || rows != nil {
		t.Fatalf("old rules: pipe grants %+v, %v", rows, err)
	}

	s = markConverted(t, s, dir)
	if !s.AccessConverted() {
		t.Fatal("the marker was not read")
	}
	if _, err := s.SessionControl(ctx, "w1", "boss"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("converted: session control %v", err)
	}
	if rows, err := s.FileAcceptances(ctx, "w1"); err != nil || rows != nil {
		t.Fatalf("converted: file acceptances %+v, %v", rows, err)
	}
	if rows, err := s.ListBoundMasters(ctx, ""); err != nil || rows != nil {
		t.Fatalf("converted: bound masters %+v, %v", rows, err)
	}
	if _, err := s.BoundMasterTargets(ctx, BoundMasterRow{WorkerID: "w1", SessionName: "lead"}, nil); !errors.Is(err, ErrMasterRevision) {
		t.Fatalf("converted: bound targets %v", err)
	}
	f, err = s.AccessMapFacts(ctx)
	if err != nil || len(f.Nominations) != 0 || len(f.Accepts) != 0 || len(f.Workers) != 2 {
		t.Fatalf("converted: map facts %+v, %v", f, err)
	}
	snap, err := s.AccessSnapshot(ctx)
	if err != nil || len(snap.Masters) != 0 || len(snap.Bound) != 0 || len(snap.Accepts) != 0 {
		t.Fatalf("converted: snapshot %+v, %v", snap, err)
	}
	// The old tables are kept, unread.
	var n int
	if err := s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM master_session`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("master_session rows = %d, %v", n, err)
	}
	g := SessionGrantRow{ID: NewID(), SourceScope: GrantSourceSession, SourceWorkerID: "w1", SourceSession: "boss",
		TargetWorkerID: "w2", Level: 3, Authority: GrantAuthorityOwner, GrantedBy: "root", SourceOwnerID: "root", TargetOwnerID: "root", Pipe: true}
	if err := s.Tx(ctx, func(tx *sql.Tx) error { return insertSessionGrant(ctx, tx, g, 1, 1) }); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.PipeGrantsFor(ctx, "w1", "boss"); err != nil || len(rows) != 1 || rows[0].ID != g.ID {
		t.Fatalf("converted: pipe grants %+v, %v", rows, err)
	}
	if rows, _ := s.PipeGrantsFor(ctx, "w1", "other"); len(rows) != 0 {
		t.Fatalf("pipe grants of another session: %+v", rows)
	}
}

// A database on the old rules skips the pairs whose converted grant is on the
// withdrawal list: a reach revoked as a grant does not come back by running a
// restored backup on the old rules.
func TestAccessOldRulesSkipWithdrawnPairs(t *testing.T) {
	ctx := context.Background()
	s, _ := accessFleet(t)
	cvWorker(t, s, 3, "w3", "root", true)
	cvAccept(t, s, "w3", "w1", nil)
	row, err := s.SessionControl(ctx, "w1", "boss")
	if err != nil {
		t.Fatal(err)
	}
	if row.TargetsJSON != `[{"kind":"worker","worker_id":"w2"},{"kind":"worker","worker_id":"w3"}]` {
		t.Fatalf("targets = %s", row.TargetsJSON)
	}
	s.SetAccessOldRules("deferred", ConvertWithdrawn{IDs: map[string]bool{ConvertedGrantID("w1", "boss", "", "w2", ""): true}})
	row, err = s.SessionControl(ctx, "w1", "boss")
	if err != nil || row.TargetsJSON != `[{"kind":"worker","worker_id":"w3"}]` {
		t.Fatalf("targets after the withdrawal = %s, %v", row.TargetsJSON, err)
	}
	f, err := s.AccessMapFacts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, nom := range f.Nominations {
		for _, tg := range nom.Targets {
			if nom.WorkerID == "w1" && nom.SessionName == "boss" && tg.WorkerID == "w2" {
				t.Fatalf("the map still carries the withdrawn pair: %+v", nom)
			}
		}
	}
	if s.AccessOldRulesReason() != "deferred" {
		t.Fatalf("reason = %q", s.AccessOldRulesReason())
	}
}

func TestConvertedGrantIDIsStableAndAUUIDv7(t *testing.T) {
	a := ConvertedGrantID("w1", "boss", "", "w2", "")
	if a != ConvertedGrantID("w1", "boss", "", "w2", "") {
		t.Fatal("not stable")
	}
	if ParseID(a) != nil || !ops.ValidUUIDv7(a) {
		t.Fatalf("%s is not a UUIDv7", a)
	}
	for _, other := range []string{ConvertedGrantID("w1", "boss", "i", "w2", ""), ConvertedGrantID("w1", "boss", "", "w2", "x"),
		ConvertedGrantID("w1", "bos", "", "sw2", ""), ConvertedGrantID("w2", "boss", "", "w1", "")} {
		if other == a {
			t.Fatal("two pairs share an id")
		}
	}
}
