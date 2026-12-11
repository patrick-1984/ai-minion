package store

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// accessFleet is a small fleet with a master by name, a bound master and an
// acceptance with boxes, on a database whose removal is held (schema 53).
func accessFleet(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir, WithAccessRemovalHeld())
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

func tableExists(t *testing.T, s *Store, name string) bool {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func columnExists(t *testing.T, s *Store, table, column string) bool {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func oldTablesGone(t *testing.T, s *Store) bool {
	t.Helper()
	for _, tb := range []string{"master_session", "control_accept", "bound_master_session", "bound_master_request"} {
		if tableExists(t, s, tb) {
			return false
		}
	}
	return !columnExists(t, s, "worker_control", "accept_all")
}

// Migration 0054 waits for the conversion marker. A database with settings
// of Minion control and no marker stays at schema 53 when it opens (also
// after a reopen); ApplyAccessRemoval refuses it; once the conversion
// committed the removal drops the old tables, and a pipe grant decides.
func TestAccessRemovalWaitsForTheMarker(t *testing.T) {
	ctx := context.Background()
	s, dir := accessFleet(t)
	_ = s.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if s.AccessConverted() {
		t.Fatal("converted before the conversion")
	}
	if pending, err := s.AccessRemovalPending(ctx); err != nil || !pending {
		t.Fatalf("pending = %v, %v", pending, err)
	}
	if oldTablesGone(t, s) || !tableExists(t, s, "master_session") {
		t.Fatal("the old tables were dropped before the conversion")
	}
	if err := s.ApplyAccessRemoval(ctx); !errors.Is(err, ErrAccessNotConverted) {
		t.Fatalf("removal without the marker: %v", err)
	}
	if _, err := s.ConvertAccess(ctx, ConvertOptions{Check: func(AccessConversion) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	if !s.AccessConverted() {
		t.Fatal("the conversion did not mark the database")
	}
	if err := s.ApplyAccessRemoval(ctx); err != nil {
		t.Fatal(err)
	}
	if pending, err := s.AccessRemovalPending(ctx); err != nil || pending || !oldTablesGone(t, s) {
		t.Fatalf("after the removal: pending %v, %v; old tables gone %v", pending, err, oldTablesGone(t, s))
	}
	// The switch People and API keys stays.
	no := false
	if err := s.SetWorkerControl(ctx, "w1", &no); err != nil {
		t.Fatal(err)
	}
	if c, err := s.WorkerControl(ctx, "w1"); err != nil || c.UserManaged {
		t.Fatalf("switch = %+v, %v", c, err)
	}
	g := SessionGrantRow{ID: NewID(), SourceScope: GrantSourceSession, SourceWorkerID: "w1", SourceSession: "boss",
		TargetWorkerID: "w2", Level: 3, Authority: GrantAuthorityOwner, GrantedBy: "root", SourceOwnerID: "root", TargetOwnerID: "root", Pipe: true}
	if err := s.Tx(ctx, func(tx *sql.Tx) error { return insertSessionGrant(ctx, tx, g, 1, 1) }); err != nil {
		t.Fatal(err)
	}
	rows, err := s.PipeGrantsFor(ctx, "w1", "boss")
	ids := map[string]bool{}
	for _, r := range rows {
		ids[r.ID] = true
	}
	// The grant above and the one converted from the master by name.
	if err != nil || len(rows) != 2 || !ids[g.ID] || !ids[ConvertedGrantID("w1", "boss", "", "w2", "")] {
		t.Fatalf("pipe grants %+v, %v", rows, err)
	}
	f, err := s.AccessMapFacts(ctx)
	if err != nil || len(f.Workers) != 2 {
		t.Fatalf("map facts %+v, %v", f, err)
	}
}

// A new database is converted (an empty conversion) and loses the old tables
// when it opens. An existing database that is not converted waits for the
// conversion of the Hub start, also when its old tables hold nothing.
func TestAccessRemovalOfAnEmptyOldModelAtOpen(t *testing.T) {
	s := openTest(t)
	if !s.AccessConverted() || !oldTablesGone(t, s) {
		t.Fatalf("new database: converted %v, old tables gone %v", s.AccessConverted(), oldTablesGone(t, s))
	}
	dir := t.TempDir()
	s2, err := Open(dir, WithAccessRemovalHeld())
	if err != nil {
		t.Fatal(err)
	}
	cvUser(t, s2, "root", "admin", true)
	cvWorker(t, s2, 1, "w1", "root", true)
	cvExec(t, s2, `INSERT INTO worker_control(worker_id,user_managed,accept_all) VALUES('w1',0,0)`)
	_ = s2.Close()
	s2, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s2.Close() })
	ctx := context.Background()
	if pending, err := s2.AccessRemovalPending(ctx); s2.AccessConverted() || err != nil || !pending || oldTablesGone(t, s2) {
		t.Fatalf("existing database: converted %v, pending %v (%v), old tables gone %v", s2.AccessConverted(), pending, err, oldTablesGone(t, s2))
	}
	if _, err := s2.ConvertAccess(ctx, ConvertOptions{Check: func(AccessConversion) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	if err := s2.ApplyAccessRemoval(ctx); err != nil || !oldTablesGone(t, s2) {
		t.Fatalf("removal: %v, old tables gone %v", err, oldTablesGone(t, s2))
	}
	if c, err := s2.WorkerControl(ctx, "w1"); err != nil || c.UserManaged {
		t.Fatalf("the switch did not survive the removal: %+v, %v", c, err)
	}
}

// A database that v0.34.0 converted (the marker at schema 53) loses the old
// tables when it opens.
func TestAccessRemovalOfAConvertedDatabaseAtOpen(t *testing.T) {
	s, dir := accessFleet(t)
	cvExec(t, s, `INSERT INTO access_conversion (id, converted_at, summary) VALUES (1, 1, '{}')`)
	_ = s.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if !s.AccessConverted() || !oldTablesGone(t, s) {
		t.Fatalf("converted %v, old tables gone %v", s.AccessConverted(), oldTablesGone(t, s))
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

// A revoked converted grant (with its pair on the withdrawal list) ends, when
// the list is applied, every converted grant that reaches the same sessions
// under another pair, tied or not; an ordinary grant of the pair stays. The
// list rebuilt from the audit log keeps the pair.
func TestWithdrawnConvertedPairEndsOverlappingConvertedGrants(t *testing.T) {
	ctx := context.Background()
	s, _ := accessFleet(t)
	mk := func(id, incarnation, target string, converted bool) SessionGrantRow {
		g := SessionGrantRow{ID: id, SourceScope: GrantSourceSession, SourceWorkerID: "w1", SourceSession: "boss",
			SourceIncarnation: incarnation, TargetWorkerID: "w2", TargetSession: target, Level: 3, Authority: GrantAuthorityOwner,
			GrantedBy: "root", SourceOwnerID: "root", TargetOwnerID: "root"}
		if converted {
			g.ConvertedFrom = GrantConvertedFromMaster
		}
		if err := s.Tx(ctx, func(tx *sql.Tx) error { return insertSessionGrant(ctx, tx, g, 1, 1) }); err != nil {
			t.Fatal(err)
		}
		return g
	}
	whole := mk(ConvertedGrantID("w1", "boss", "", "w2", ""), "", "", true)
	named := mk(ConvertedGrantID("w1", "boss", "", "w2", "x"), "", "x", true)
	plain := mk(NewID(), "", "x", false)
	// The whole-Worker grant was tied and then revoked: its pair names the
	// terminal; the untied named grant of another conversion is ended too.
	if err := s.appendWithdrawals(Withdrawal{Kind: WithdrawalGrantRevoked, ID: whole.ID, At: withdrawalAt(NowMS()),
		Pair: &GrantPair{SourceWorkerID: "w1", SourceSession: "boss", SourceIncarnation: "inc-9", TargetWorkerID: "w2"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyWithdrawals(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{whole.ID, named.ID} {
		if _, err := s.SessionGrant(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("converted grant %s survived: %v", id, err)
		}
	}
	if _, err := s.SessionGrant(ctx, plain.ID); err != nil {
		t.Fatalf("the ordinary grant: %v", err)
	}
	w := ConvertWithdrawn{Pairs: []GrantPair{{SourceWorkerID: "w1", SourceSession: "boss", SourceIncarnation: "inc-9", TargetWorkerID: "w2", TargetSession: "x"}}}
	if !w.Covers("w1", "boss", "", "w2", "") || !w.Covers("w1", "boss", "inc-1", "w2", "x") || w.Covers("w1", "boss", "", "w2", "y") || w.Covers("w1", "other", "", "w2", "x") {
		t.Fatal("Covers")
	}

	// The list rebuilt from the audit log of a revoke keeps the pair, also
	// when the list already names the grant without one.
	if err := s.InsertAudit(ctx, nil, AuditRow{ID: NewID(), TS: 5, Actor: "user:root", Action: AuditActionGrantRevoke, Target: "w2:*",
		Outcome: "success", Source: "w1:lead", GrantID: "g-lead", Detail: "level=control authority=owner rev=1 converted_from=master source_scope=session target_scope=worker"}); err != nil {
		t.Fatal(err)
	}
	if err := s.appendWithdrawals(Withdrawal{Kind: WithdrawalGrantRevoked, ID: "g-lead", At: withdrawalAt(5)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyWithdrawals(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := ReadWithdrawals(s.Dir())
	if err != nil {
		t.Fatal(err)
	}
	got := ConvertWithdrawnFrom(list)
	found := false
	for _, p := range got.Pairs {
		if p.SourceSession == "lead" && p.TargetWorkerID == "w2" && p.TargetSession == "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the pair of the revoke was not rebuilt from the audit log: %+v", got.Pairs)
	}
}

// A session may be named "*": the pair of a revoke is read with the scopes
// the audit row names, not from the text alone.
func TestAuditGrantPairReadsTheScopes(t *testing.T) {
	for _, c := range []struct {
		source, target, detail string
		want                   *GrantPair
	}{
		{"w1:*", "w2:x", "converted_from=master source_scope=session target_scope=session",
			&GrantPair{SourceWorkerID: "w1", SourceSession: "*", TargetWorkerID: "w2", TargetSession: "x"}},
		{"w1:a", "w2:*", "converted_from=master source_scope=session target_scope=session",
			&GrantPair{SourceWorkerID: "w1", SourceSession: "a", TargetWorkerID: "w2", TargetSession: "*"}},
		{"w1:a", "w2:*", "converted_from=master source_scope=session target_scope=worker",
			&GrantPair{SourceWorkerID: "w1", SourceSession: "a", TargetWorkerID: "w2"}},
		{"w1:a", "w2:*", "converted_from=master", nil},
		{"w1:*", "w2:x", "converted_from=master source_scope=worker target_scope=session", nil},
	} {
		got := auditGrantPair(c.source, c.target, c.detail)
		if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%s %s %q = %+v, want %+v", c.source, c.target, c.detail, got, c.want)
		}
	}
}

// Once 0054 is applied nothing is held: a later migration runs when the
// database opens.
func TestAMigrationAfterTheRemovalRunsAtOpen(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	files := fstest.MapFS{}
	entries, err := fs.ReadDir(hubMigrations, migrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := fs.ReadFile(hubMigrations, migrationsDir+"/"+e.Name())
		if err != nil {
			t.Fatal(err)
		}
		files["m/"+e.Name()] = &fstest.MapFile{Data: b}
	}
	files["m/9999_after_removal.sql"] = &fstest.MapFile{Data: []byte(`CREATE TABLE after_removal (id INTEGER PRIMARY KEY);`)}
	s, err = Open(dir, WithMigrations(files, "m"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if !tableExists(t, s, "after_removal") {
		t.Fatal("the migration after 0054 was held")
	}
}

// A backup of a database that v0.34.0 converted (schema 53 with the marker)
// loses the tables of Minion control in the staged copy, before the restore
// installs it: nothing is migrated in the data directory afterwards.
func TestRestoreOfAConvertedArchiveDropsTheOldTablesInTheStagedCopy(t *testing.T) {
	ctx := context.Background()
	s, dir := accessFleet(t)
	cvExec(t, s, `INSERT INTO access_conversion (id, converted_at, summary) VALUES (1, 1, '{}')`)
	_ = s.Close()
	archive := filepath.Join(t.TempDir(), "converted.tar.gz")
	if _, err := Backup(ctx, dir, archive, "test"); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if _, err := Restore(ctx, archive, dest, true); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dsn(filepath.Join(dest, DBFile)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('master_session','control_accept','bound_master_session','bound_master_request')`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("old tables in the restored copy: %d, %v", n, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, accessRemovalVersion).Scan(&n); err != nil || n != 1 {
		t.Fatalf("0054 in the restored copy: %d, %v", n, err)
	}
}
