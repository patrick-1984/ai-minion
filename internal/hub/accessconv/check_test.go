package accessconv_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/accessconv"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// fleet is a Hub database seeded with the old settings.
type fleet struct {
	t   *testing.T
	st  *store.Store
	dir string
	n   int
}

func newFleet(t *testing.T) *fleet {
	t.Helper()
	dir := t.TempDir()
	// The tables of Minion control are filled first: migration 0054 waits.
	st, err := store.Open(dir, store.WithAccessRemovalHeld())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &fleet{t: t, st: st, dir: dir}
}

func (f *fleet) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.st.DB().ExecContext(context.Background(), q, args...); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
}

// user adds a user; role is "admin", "user" or "" (no role).
func (f *fleet) user(id, role string, active bool) {
	f.exec(`INSERT INTO users(id,username,active,created_at,updated_at) VALUES(?,?,?,1,1)`, id, id, active)
	if role != "" {
		f.exec(`INSERT INTO user_roles(user_id,role,source) VALUES(?,?,'local')`, id, role)
	}
}

func pubOf(i int) []byte { return bytes.Repeat([]byte{byte(i + 1)}, 32) }

func (f *fleet) worker(id, owner string, approved bool) {
	f.n++
	approval := "pending"
	if approved {
		approval = "approved"
	}
	f.exec(`INSERT INTO workers(id,worker_pub,name,owner_id,kind,created_at,approval) VALUES(?,?,?,?,'private',1,?)`,
		id, pubOf(f.n), id, owner, approval)
}

func (f *fleet) master(worker, session string, legacy any, at int64) {
	f.exec(`INSERT INTO master_session(worker_id,session_name,legacy_targets_json,created_by,created_at) VALUES(?,?,?,'root',?)`,
		worker, session, legacy, at)
}

// accept adds an acceptance; sessions nil is the whole Worker.
func (f *fleet) accept(target, source string, sessions []string, at int64, pull, push, apps bool) {
	var sess any
	if sessions != nil {
		b, _ := json.Marshal(sessions)
		sess = string(b)
	}
	f.exec(`INSERT INTO control_accept(target_worker_id,source_worker_id,sessions_json,created_by,created_at,files_pull,files_push,apps_install)
		VALUES(?,?,?,'root',?,?,?,?)`, target, source, sess, at, pull, push, apps)
}

func (f *fleet) acceptAll(worker string) {
	f.exec(`INSERT INTO worker_control(worker_id,user_managed,accept_all) VALUES(?,1,1)`, worker)
}

func (f *fleet) bound(worker, owner, session string, active bool, legacy string) string {
	var pub []byte
	if err := f.st.DB().QueryRow(`SELECT worker_pub FROM workers WHERE id = ?`, worker).Scan(&pub); err != nil {
		f.t.Fatal(err)
	}
	inc := "inc-" + worker + "-" + session
	f.exec(`INSERT INTO bound_master_session(worker_id,owner_id,session_name,incarnation_id,worker_pub,generation,active,legacy_targets_json,changed_at)
		VALUES(?,?,?,?,?,1,?,?,5)`, worker, owner, session, inc, pub, active, legacy)
	return inc
}

func (f *fleet) convert() store.ConvertSummary {
	f.t.Helper()
	sum, err := f.st.ConvertAccess(context.Background(), store.ConvertOptions{Now: 1000, Check: accessconv.Check})
	if err != nil {
		f.t.Fatalf("convert: %v", err)
	}
	return sum
}

func (f *fleet) grants() map[string]store.SessionGrantRow {
	f.t.Helper()
	rows, err := f.st.ListSessionGrants(context.Background(), store.SessionGrantFilter{})
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]store.SessionGrantRow{}
	for _, g := range rows {
		key := g.SourceWorkerID + ":" + g.SourceSession + "->" + g.TargetWorkerID + ":" + g.TargetSession
		if g.ConvertedFrom == "" {
			key = "plain " + key
		}
		out[key] = g
	}
	return out
}

// The shapes of a real Hub, one by one.
func TestConversionOfRealShapes(t *testing.T) {
	f := newFleet(t)
	f.user("root", "admin", true)
	f.user("alice", "user", true)
	f.user("bob", "user", true)
	f.user("carol", "", true) // active, no role
	for _, w := range []struct {
		id, owner string
		approved  bool
	}{{"a1", "alice", true}, {"a2", "alice", true}, {"a3", "alice", true}, {"b1", "bob", true}, {"r1", "root", true},
		{"r2", "root", true}, {"c1", "carol", true}, {"pend", "alice", false}} {
		f.worker(w.id, w.owner, w.approved)
	}
	// alice's boss: whole a2 with every box, limited a3, pending Worker, and
	// bob's b1 (cross owner, alice is no administrator: suspended).
	f.master("a1", "boss", nil, 100)
	f.accept("a2", "a1", nil, 50, true, true, true)
	f.accept("a3", "a1", []string{"build", "logs"}, 70, true, false, true)
	f.accept("pend", "a1", nil, 50, false, false, false)
	f.accept("b1", "a1", nil, 50, false, false, false)
	// root's lead: accept-all of b1 and r2 (no boxes), an explicit empty row
	// of a2 wins over nothing (a2 does not accept all), v0.8 limit with its
	// own Worker.
	f.master("r1", "lead", `[{"kind":"worker","worker_id":"r1"},{"kind":"worker","worker_id":"b1"},{"kind":"session","worker_id":"r2","session_name":"web"}]`, 200)
	f.acceptAll("b1")
	f.acceptAll("r2")
	f.accept("r2", "r1", nil, 10, false, false, true) // explicit row wins over accept-all: its app box counts
	// A v0.8 limit to one session of a whole-Worker acceptance with the app
	// box: no app install today, none after (E19).
	f.master("r1", "narrow", `[{"kind":"session","worker_id":"a2","session_name":"x"}]`, 300)
	f.accept("a2", "r1", nil, 10, false, false, true)
	// carol has no role: her master gives nothing today.
	f.master("c1", "idle", nil, 400)
	f.accept("a1", "c1", nil, 10, false, false, false)
	// root's bound master on r2, limited acceptance of a1 with the app box.
	inc := f.bound("r2", "root", "sup", true, "")
	f.accept("a1", "r2", []string{"main"}, 10, false, true, true)
	f.bound("r1", "root", "gone", false, "") // inactive: dropped
	// An ordinary grant for the same pair as a converted one.
	if _, err := f.st.PutSessionGrant(context.Background(), store.SessionGrantRow{SourceWorkerID: "a1", SourceSession: "boss",
		TargetWorkerID: "a2", Level: 1, Authority: store.GrantAuthorityOwner, SourceOwnerID: "alice", TargetOwnerID: "alice"}, 0,
		store.GrantWrite{ActorID: "alice"}); err != nil {
		t.Fatal(err)
	}

	// A grant tied to the bound master's terminal (a pinned grant) exists
	// already for one of its pairs.
	if _, err := f.st.PutSessionGrant(context.Background(), store.SessionGrantRow{SourceWorkerID: "r2", SourceSession: "sup",
		SourceIncarnation: inc, TargetWorkerID: "a1", TargetSession: "main", Level: 2, Authority: store.GrantAuthorityAdmin,
		SourceOwnerID: "root", TargetOwnerID: "alice"}, 0, store.GrantWrite{ActorID: "root"}); err != nil {
		t.Fatal(err)
	}

	sum := f.convert()
	g := f.grants()
	want := map[string]func(store.SessionGrantRow) string{
		"a1:boss->a2:": func(g store.SessionGrantRow) string {
			return check(g.Authority == store.GrantAuthorityOwner && g.Pipe && g.FilesPull && g.FilesPush && g.AppsInstall &&
				g.SuspendedAt == nil && g.CreatedAt == 100 && g.GrantedBy == "alice" && !g.Tied())
		},
		"a1:boss->a3:build": func(g store.SessionGrantRow) string {
			// A named session: the earlier of nomination and acceptance; no
			// app box for a master by name on a named session.
			return check(g.FilesPull && !g.FilesPush && !g.AppsInstall && g.CreatedAt == 70 && g.Pipe)
		},
		"a1:boss->a3:logs": func(g store.SessionGrantRow) string { return check(g.CreatedAt == 70) },
		"a1:boss->pend:":   func(g store.SessionGrantRow) string { return check(g.SuspendedAt == nil) },
		"a1:boss->b1:": func(g store.SessionGrantRow) string {
			return check(g.SuspendedAt != nil && g.SuspendCause == store.SuspendCauseConvertedOwnerRule && g.Authority == store.GrantAuthorityAdmin)
		},
		"r1:lead->b1:": func(g store.SessionGrantRow) string {
			return check(g.Authority == store.GrantAuthorityAdmin && g.GrantedBy == "root" && g.SuspendedAt == nil && !g.AppsInstall)
		},
		"r1:lead->r2:web": func(g store.SessionGrantRow) string {
			return check(g.Authority == store.GrantAuthorityOwner && !g.AppsInstall)
		},
		"r1:narrow->a2:x": func(g store.SessionGrantRow) string {
			return check(!g.AppsInstall && g.Authority == store.GrantAuthorityAdmin)
		},
		"c1:idle->a1:": func(g store.SessionGrantRow) string {
			return check(g.SuspendedAt != nil && g.Authority == store.GrantAuthorityAdmin)
		},
		"r2:sup->a1:main": func(g store.SessionGrantRow) string {
			return check(g.SourceIncarnation == inc && !g.Pipe && g.FilesPush && g.AppsInstall && g.CreatedAt == 1000)
		},
		// "All Workers" reaches every master that exists, without boxes.
		"r2:sup->b1:": func(g store.SessionGrantRow) string {
			return check(g.Tied() && !g.Pipe && g.SuspendedAt == nil && !g.AppsInstall)
		},
		"a1:boss->r2:":          func(g store.SessionGrantRow) string { return check(g.SuspendedAt != nil) },
		"c1:idle->b1:":          func(g store.SessionGrantRow) string { return check(g.SuspendedAt != nil) },
		"c1:idle->r2:":          func(g store.SessionGrantRow) string { return check(g.SuspendedAt != nil) },
		"plain a1:boss->a2:":    func(g store.SessionGrantRow) string { return check(g.Level == 1 && g.ConvertedFrom == "") },
		"plain r2:sup->a1:main": func(g store.SessionGrantRow) string { return check(g.Level == 2 && g.SourceIncarnation == inc) },
	}
	for key, ok := range want {
		row, found := g[key]
		if !found {
			t.Errorf("missing %s", key)
			continue
		}
		if msg := ok(row); msg != "" {
			t.Errorf("%s = %+v", key, row)
		}
		if row.ConvertedFrom != "" && row.ID != store.ConvertedGrantID(row.SourceWorkerID, row.SourceSession, row.SourceIncarnation, row.TargetWorkerID, row.TargetSession) {
			t.Errorf("%s: id %s is not the stable id", key, row.ID)
		}
	}
	if len(g) != len(want) {
		for k := range g {
			if _, ok := want[k]; !ok {
				t.Errorf("unexpected grant %s", k)
			}
		}
	}
	if sum.Grants != len(want)-2 || sum.Dropped[store.ConvertDropOwnWorker] != 1 || sum.Dropped[store.ConvertDropBoundInactive] != 1 ||
		sum.Tied != 2 || sum.Suspended != 5 || sum.AcceptAll != 2 || sum.LegacyLimits != 2 || sum.PendingEndpoints != 1 {
		t.Errorf("summary = %+v", sum)
	}
	if !f.st.AccessConverted() {
		t.Fatal("not converted")
	}
	// The pending Worker is approved: its converted grant counts from then on
	// (it is kept; approval changes no owner).
	f.exec(`UPDATE workers SET approval = 'approved' WHERE id = 'pend'`)
	if _, err := f.st.SessionGrant(context.Background(), g["a1:boss->pend:"].ID); err != nil {
		t.Fatalf("the grant of the approved Worker: %v", err)
	}
	// A second conversion converts nothing.
	if _, err := f.st.ConvertAccess(context.Background(), store.ConvertOptions{Check: accessconv.Check}); !errors.Is(err, store.ErrAccessConverted) {
		t.Fatalf("second conversion: %v", err)
	}
	var creates, summary, drops int
	if err := f.st.DB().QueryRow(`SELECT
		(SELECT COUNT(*) FROM audit_events WHERE action = 'grant.create' AND actor = 'system' AND detail LIKE 'converted_from=master %'),
		(SELECT COUNT(*) FROM audit_events WHERE action = 'access.convert'),
		(SELECT COUNT(*) FROM audit_events WHERE action = 'access.convert_drop')`).Scan(&creates, &summary, &drops); err != nil {
		t.Fatal(err)
	}
	if creates != sum.Grants || summary != 1 || drops < 2 {
		t.Errorf("audit: %d creates, %d summaries, %d drops", creates, summary, drops)
	}
}

func check(ok bool) string {
	if ok {
		return ""
	}
	return "wrong"
}

// A planted difference, or an access map that would not fit, rolls the
// conversion back: no grant, no marker, the old tables stay.
func TestConversionCheckFailureLeavesTheOldTables(t *testing.T) {
	seed := func(t *testing.T) *fleet {
		f := newFleet(t)
		f.user("root", "admin", true)
		f.worker("w1", "root", true)
		f.worker("w2", "root", true)
		f.master("w1", "boss", nil, 1)
		f.accept("w2", "w1", nil, 1, true, false, false)
		return f
	}
	f := seed(t)
	planted := func(c store.AccessConversion) error {
		c.Grants = append([]store.SessionGrantRow(nil), c.Grants...)
		c.Grants[0].FilesPull = false // the writer would lose a box
		return accessconv.Check(c)
	}
	_, err := f.st.ConvertAccess(context.Background(), store.ConvertOptions{Check: planted})
	var ce *accessconv.CheckError
	if !errors.As(err, &ce) || len(ce.Differences) == 0 {
		t.Fatalf("planted difference: %v", err)
	}
	assertNotConverted(t, f)

	// An access map over its limit: a master with thousands of named
	// sessions of one Worker gets two rules per session.
	f = seed(t)
	names := make([]string, 2600)
	for i := range names {
		names[i] = fmt.Sprintf("%s-%04d", strings.Repeat("s", 50), i)
	}
	f.exec(`DELETE FROM control_accept`)
	f.accept("w2", "w1", names, 1, true, false, false)
	_, err = f.st.ConvertAccess(context.Background(), store.ConvertOptions{Check: accessconv.Check})
	if !errors.As(err, &ce) || len(ce.Oversized) != 1 || ce.Oversized[0] != "w2" {
		t.Fatalf("oversized map: %v", err)
	}
	assertNotConverted(t, f)
}

func assertNotConverted(t *testing.T, f *fleet) {
	t.Helper()
	if f.st.AccessConverted() {
		t.Fatal("converted after a failed check")
	}
	if _, ok, err := f.st.AccessConversion(context.Background()); ok || err != nil {
		t.Fatalf("marker after a failed check: %v", err)
	}
	if rows, _ := f.st.ListSessionGrants(context.Background(), store.SessionGrantFilter{}); len(rows) != 0 {
		t.Fatalf("grants after a failed check: %d", len(rows))
	}
	var n int
	if err := f.st.DB().QueryRow(`SELECT COUNT(*) FROM master_session`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the master session after a failed check: %d, %v", n, err)
	}
}

// Two masters share one acceptance; one converted grant is revoked; the
// backup from before the conversion is restored and converted again: the
// revoked grant stays revoked (stable id and withdrawal list), the other one
// comes back with the same id, also when the conversion runs without the
// list (the list applied after it deletes the revoked grant again).
func TestConversionRestoreKeepsARevokeFinal(t *testing.T) {
	ctx := context.Background()
	f := newFleet(t)
	f.user("root", "admin", true)
	f.worker("w1", "root", true)
	f.worker("w2", "root", true)
	f.master("w1", "boss1", nil, 1)
	f.master("w1", "boss2", nil, 1)
	f.accept("w2", "w1", nil, 1, false, false, false)
	archive := filepath.Join(t.TempDir(), "before.tar.gz")
	if _, err := store.Backup(ctx, f.dir, archive, "test"); err != nil {
		t.Fatal(err)
	}
	f.convert()
	id1, id2 := store.ConvertedGrantID("w1", "boss1", "", "w2", ""), store.ConvertedGrantID("w1", "boss2", "", "w2", "")
	g1, err := f.st.SessionGrant(ctx, id1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.RevokeSessionGrant(ctx, id1, g1.Revision, store.GrantWrite{ActorID: "root"}); err != nil {
		t.Fatal(err)
	}
	_ = f.st.Close()
	if _, err := store.Restore(ctx, archive, f.dir, true); err != nil {
		t.Fatal(err)
	}
	for _, withList := range []bool{true, false} {
		st, err := store.Open(f.dir)
		if err != nil {
			t.Fatal(err)
		}
		if st.AccessConverted() {
			t.Fatal("the restored database is converted")
		}
		list, err := store.ReadWithdrawals(f.dir)
		if err != nil {
			t.Fatal(err)
		}
		withdrawn := store.ConvertWithdrawnFrom(list)
		if !withdrawn.IDs[id1] || len(withdrawn.Pairs) != 1 || withdrawn.Pairs[0].SourceSession != "boss1" {
			t.Fatalf("the revoke is not on the withdrawal list with its pair: %+v", withdrawn)
		}
		if !withList {
			// Converted without the list: the withdrawal list applied after
			// the conversion deletes it again.
			withdrawn = store.ConvertWithdrawn{}
		}
		if _, err := st.ConvertAccess(ctx, store.ConvertOptions{Withdrawn: withdrawn, Check: accessconv.Check}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.ApplyWithdrawals(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SessionGrant(ctx, id1); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("the revoked grant came back (list given %t): %v", withList, err)
		}
		if _, err := st.SessionGrant(ctx, id2); err != nil {
			t.Fatalf("the other grant: %v", err)
		}
		_ = st.Close()
		if withList {
			if _, err := store.Restore(ctx, archive, f.dir, true); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A backup from before the conversion may hold settings that reach the same
// sessions under another pair: the acceptance named one session then and was
// broadened to the whole Worker before the conversion. The revoke of the
// converted whole-Worker grant also keeps the session grant of the restored
// settings out when the restored database is converted again.
func TestConversionRestoreAcrossAnAcceptanceChange(t *testing.T) {
	ctx := context.Background()
	f := newFleet(t)
	f.user("root", "admin", true)
	f.worker("w1", "root", true)
	f.worker("w2", "root", true)
	f.master("w1", "boss", nil, 1)
	f.accept("w2", "w1", []string{"x"}, 1, false, false, false)
	archive := filepath.Join(t.TempDir(), "named.tar.gz")
	if _, err := store.Backup(ctx, f.dir, archive, "test"); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE control_accept SET sessions_json = NULL`)
	f.convert()
	whole := store.ConvertedGrantID("w1", "boss", "", "w2", "")
	g, err := f.st.SessionGrant(ctx, whole)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.RevokeSessionGrant(ctx, whole, g.Revision, store.GrantWrite{ActorID: "root"}); err != nil {
		t.Fatal(err)
	}
	_ = f.st.Close()
	if _, err := store.Restore(ctx, archive, f.dir, true); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	list, err := store.ReadWithdrawals(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	withdrawn := store.ConvertWithdrawnFrom(list)
	sum, err := st.ConvertAccess(ctx, store.ConvertOptions{Withdrawn: withdrawn, Check: accessconv.Check})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SessionGrant(ctx, store.ConvertedGrantID("w1", "boss", "", "w2", "x")); !errors.Is(err, store.ErrNotFound) || sum.Grants != 0 ||
		sum.Dropped[store.ConvertDropWithdrawn] != 1 {
		t.Fatalf("the named grant came back: %v, %+v", err, sum)
	}
}

var _ = ops.KeyResourceWorker

// Start converts and then drops the tables of Minion control; a conversion
// that fails its check is an error (the Hub does not start) and leaves the
// database at schema 53; a deferred conversion of a database that is not
// converted is refused, and has no effect on a converted one.
func TestStartConvertsThenRemovesOrStops(t *testing.T) {
	ctx := context.Background()
	f := newFleet(t)
	f.user("root", "admin", true)
	f.worker("w1", "root", true)
	f.worker("w2", "root", true)
	f.master("w1", "boss", nil, 1)
	f.accept("w2", "w1", nil, 1, false, false, false)
	if _, err := accessconv.Start(ctx, f.st, true); !errors.Is(err, accessconv.ErrDeferred) {
		t.Fatalf("deferred: %v", err)
	}
	// A failing check: planted by an access map over its limit.
	names := make([]string, 2600)
	for i := range names {
		names[i] = fmt.Sprintf("%s-%04d", strings.Repeat("s", 50), i)
	}
	f.exec(`DELETE FROM control_accept`)
	f.accept("w2", "w1", names, 1, false, false, false)
	if _, err := accessconv.Start(ctx, f.st, false); err == nil {
		t.Fatal("a failed check started the Hub")
	}
	assertNotConverted(t, f)
	if pending, err := f.st.AccessRemovalPending(ctx); err != nil || !pending {
		t.Fatalf("pending after a failed check = %v, %v", pending, err)
	}
	f.exec(`DELETE FROM control_accept`)
	f.accept("w2", "w1", nil, 1, false, false, false)
	res, err := accessconv.Start(ctx, f.st, false)
	if err != nil || !res.Converted || !res.Removed || res.Summary.Grants != 1 {
		t.Fatalf("start = %+v, %v", res, err)
	}
	if pending, err := f.st.AccessRemovalPending(ctx); err != nil || pending {
		t.Fatalf("pending after the start = %v, %v", pending, err)
	}
	var n int
	if err := f.st.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('master_session','control_accept','bound_master_session','bound_master_request')`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("old tables left: %d, %v", n, err)
	}
	if res, err := accessconv.Start(ctx, f.st, true); err != nil || res.Converted || res.Removed {
		t.Fatalf("a second start = %+v, %v", res, err)
	}
}
