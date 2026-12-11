package server

// Verification of "a lost session loses its permission" (owner question,
// v0.22.0), on the session purge module; since v0.23.0 (A115) the instance
// of a session tells a recreated name from the terminal it replaced.

import (
	"context"
	"database/sql"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// Removing a Worker ends every permission held by or given to its sessions:
// its people switch (DeleteSessionControlOfWorker in the removal
// transaction) and the session grants as source and as target (ON DELETE
// CASCADE on workers). A Worker enrolled again gets a new id and starts with
// nothing.
func TestVerifyLossWorkerRemovalDropsEveryPermissionOfItsSessions(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	db := st.DB()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users(id,username,created_at,updated_at) VALUES('alice','alice',1,1)`)
	exec(`INSERT INTO user_roles(user_id,role,source) VALUES('alice','user','local')`)
	wa, wb := ops.NewUUIDv7(), ops.NewUUIDv7()
	for i, id := range []string{wa, wb} {
		w := store.WorkerRow{ID: id, Pub: []byte{byte(i + 1), 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32},
			Name: string(rune('a' + i)), OwnerID: "alice", Kind: store.WorkerKindPrivate, CreatedAt: 1000}
		if err := st.InsertWorker(ctx, nil, w); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE workers SET approval='approved'`)
	put := func(src, srcSess, dst, dstSess string) {
		t.Helper()
		if _, err := st.PutSessionGrant(ctx, store.SessionGrantRow{SourceWorkerID: src, SourceSession: srcSess, TargetWorkerID: dst,
			TargetSession: dstSess, Level: 3, Authority: store.GrantAuthorityOwner, SourceOwnerID: "alice", TargetOwnerID: "alice",
			UpdatedAt: 100}, 0, store.GrantWrite{ActorID: "alice"}); err != nil {
			t.Fatal(err)
		}
	}
	put(wa, "boss", wb, "build") // wa as grant source
	put(wb, "ci", wa, "boss")    // wa as grant target
	off := false
	if err := st.SetWorkerControl(ctx, wa, &off); err != nil {
		t.Fatal(err)
	}

	if err := st.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := st.DeleteSessionControlOfWorker(ctx, tx, wa); err != nil {
			return err
		}
		return st.TombstoneWorkerTx(ctx, tx, wa, "alice", 2)
	}); err != nil {
		t.Fatal(err)
	}
	count := func(q string) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, q, wa).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for q, what := range map[string]string{
		`SELECT COUNT(*) FROM session_grant WHERE source_worker_id=?1 OR target_worker_id=?1`: "session grants",
		`SELECT COUNT(*) FROM worker_control WHERE worker_id=?1`:                              "people switches",
	} {
		if n := count(q); n != 0 {
			t.Errorf("%d %s survive the removal of their Worker", n, what)
		}
	}
}
