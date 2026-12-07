package cli

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
)

// restoreOnly backs up src and restores the archive into a new directory with
// store.Restore alone: no step of the CLI after it (which opens the restored
// database through the migrating store) runs, as when the command is
// interrupted right after the install. It returns the restored directory and
// a read-only handle on its database that migrates nothing.
func restoreOnly(t *testing.T, src string) (string, *sql.DB) {
	t.Helper()
	ctx := context.Background()
	archive := filepath.Join(t.TempDir(), "hub.tar.gz")
	if err := runHubBackup(ctx, &bytes.Buffer{}, hubBackupDeps{}, src, archive, plainBackup); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "restored")
	if _, err := store.Restore(ctx, archive, dst, false); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dst, store.DBFile))+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return dst, db
}

// v030 gate #4: an interrupted restore must not install the offline age of
// the backup. The installed database already gives every Worker a fresh
// offline interval, before the CLI step that does it again.
func TestRestoreInstallsFreshOfflineTimeBeforeTheCLIStep(t *testing.T) {
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "hub")
	s, err := store.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	pub := bytes.Repeat([]byte{9}, 32)
	if _, err := s.DB().ExecContext(ctx, `INSERT INTO workers (id, worker_pub, name, owner_id, kind, created_at, last_seen_at) VALUES ('w1', ?, 'pi', 'u1', 'private', 1000, 2000)`, pub); err != nil {
		t.Fatal(err)
	}
	if err := s.StampAlive(ctx, nil, nil, 3000); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	before := time.Now().UnixMilli()
	_, db := restoreOnly(t, src)
	after := time.Now().UnixMilli()
	var seen int64
	if err := db.QueryRowContext(ctx, `SELECT last_seen_at FROM workers WHERE id = 'w1'`).Scan(&seen); err != nil || seen < before || seen > after {
		t.Fatalf("installed last_seen_at = %d, %v; want the time of the restore (%d to %d)", seen, err, before, after)
	}
	var alive int64
	if err := db.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM settings WHERE key = ?`, store.LastAliveAtKey).Scan(&alive); err != nil || alive < before || alive > after {
		t.Fatalf("installed last_alive_at = %d, %v; want the time of the restore", alive, err)
	}
}

// v031 gate #7: the restore itself installs schema 51 and its revision row,
// seen in the installed database before anything opens it through the
// migrating store.
func TestRestoreOfASchema50ArchiveInstallsMigration0051(t *testing.T) {
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "hub")
	s, err := store.Open(src, store.WithMigrations(migrationsBelow(t, "0051"), "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	_, db := restoreOnly(t, src)
	var applied int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 51`).Scan(&applied); err != nil || applied != 1 {
		t.Fatalf("migration 51 in the installed database: %d, %v", applied, err)
	}
	var rev string
	if err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, store.PolicyRevisionKey).Scan(&rev); err != nil || rev != "1" {
		t.Fatalf("policy revision row in the installed database = %q, %v; want 1", rev, err)
	}
}
