package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/accessconv"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
)

// restoreFixture is a Hub data directory with one Worker and one reusable
// invitation key, opened with opts.
func restoreFixture(t *testing.T, opts ...store.Option) (dir string, w store.WorkerRow, inv store.InvitationRow) {
	t.Helper()
	ctx := context.Background()
	dir = filepath.Join(t.TempDir(), "hub")
	s, err := store.Open(dir, opts...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	w = store.WorkerRow{ID: store.NewID(), Pub: bytes.Repeat([]byte{1}, 32), Name: "pi", OwnerID: "u1", Kind: store.WorkerKindPrivate, CreatedAt: 1}
	if err := s.InsertWorker(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	inv = store.InvitationRow{ID: store.NewID(), SecretHash: bytes.Repeat([]byte{2}, 32), Mode: store.InvitationReusable,
		Kind: store.WorkerKindPrivate, TTL: "1h", CreatorID: "u1", CreatedAt: 1}
	if err := s.InsertInvitation(ctx, inv); err != nil {
		t.Fatal(err)
	}
	return dir, w, inv
}

func backupOf(t *testing.T, dir string) string {
	t.Helper()
	archive := filepath.Join(t.TempDir(), "hub.tar.gz")
	if err := runHubBackup(context.Background(), &bytes.Buffer{}, hubBackupDeps{}, dir, archive, plainBackup); err != nil {
		t.Fatal(err)
	}
	return archive
}

func withStore(t *testing.T, dir string, fn func(*store.Store), opts ...store.Option) {
	t.Helper()
	s, err := store.Open(dir, opts...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	fn(s)
}

func restoreInto(t *testing.T, dir, archive string, force bool) string {
	t.Helper()
	hostOnly := hubBackupDeps{containerDir: func(string) containerKind { return notContainer }}
	var out bytes.Buffer
	if err := runHubRestore(context.Background(), &out, hostOnly, dir, archive, force, "", 0); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// The restore of a backup into the Hub's data directory ends by applying the
// withdrawal list, which the restore leaves as it is: a Worker removed while
// offline and an invitation revoked after the backup stay withdrawn, and the
// output names them. A restore into a new data directory builds the list from
// the restored database.
func TestWithdrawalsApplyAtRestore(t *testing.T) {
	ctx := context.Background()
	dir, w, inv := restoreFixture(t)
	archive := backupOf(t, dir)
	withStore(t, dir, func(s *store.Store) {
		if err := s.TombstoneWorker(ctx, w.ID, "u1", 5000); err != nil {
			t.Fatal(err)
		}
		if err := s.RevokeInvitation(ctx, inv.ID, 5100); err != nil {
			t.Fatal(err)
		}
	})
	list, err := os.ReadFile(filepath.Join(dir, store.WithdrawalsFile))
	if err != nil {
		t.Fatal(err)
	}

	out := restoreInto(t, dir, archive, true)
	want := "Withdrawal list (withdrawals.log): 2 applied again (invitation_key_revoked 1, worker_removed 1), 0 added from the restored database.\n" +
		"Start the Hub with \"minion hub serve\"."
	if !strings.Contains(out, want) {
		t.Fatalf("output = %q, want %q", out, want)
	}
	if after, err := os.ReadFile(filepath.Join(dir, store.WithdrawalsFile)); err != nil || !bytes.Equal(after, list) {
		t.Errorf("the restore changed the list: %q, %v", after, err)
	}
	withStore(t, dir, func(s *store.Store) {
		if _, err := s.WorkerByID(ctx, w.ID); !errors.Is(err, store.ErrWorkerNotFound) {
			t.Errorf("the removed Worker is back: %v", err)
		}
		if _, err := s.TombstoneByPub(ctx, w.Pub); err != nil {
			t.Errorf("no tombstone: %v", err)
		}
		if got, err := s.InvitationByID(ctx, inv.ID); err != nil || !got.Revoked {
			t.Errorf("invitation = %+v, %v", got, err)
		}
	})

	// A backup made now holds both withdrawals; a new data directory has no
	// list until the restore builds it.
	fresh := filepath.Join(t.TempDir(), "new")
	out = restoreInto(t, fresh, backupOf(t, dir), false)
	if !strings.Contains(out, "Withdrawal list (withdrawals.log): 0 applied again, 2 added from the restored database.") {
		t.Fatalf("output = %q", out)
	}
	ws, err := store.ReadWithdrawals(fresh)
	if err != nil || len(ws) != 2 {
		t.Fatalf("built list = %+v, %v", ws, err)
	}
}

// A v0.26.0 archive (schema 45, before the list existed) restored into the
// data directory of the updated Hub: the Worker that Hub removed after the
// backup stays removed, also when the removal is only in the database that
// the restore replaces (a v0.26.0 Hub kept no list).
func TestWithdrawalsApplyAtRestoreOfAV0260Archive(t *testing.T) {
	ctx := context.Background()
	dir, w, _ := restoreFixture(t, store.WithMigrations(migrationsBelow(t, "0046"), "migrations"))
	archive := backupOf(t, dir)
	withStore(t, dir, func(s *store.Store) {
		if err := s.TombstoneWorker(ctx, w.ID, "u1", 5000); err != nil {
			t.Fatal(err)
		}
	})
	if err := os.Remove(filepath.Join(dir, store.WithdrawalsFile)); err != nil {
		t.Fatal(err)
	}
	out := restoreInto(t, dir, archive, true)
	if !strings.Contains(out, "archive schema 45") || !strings.Contains(out, "1 applied again (worker_removed 1)") {
		t.Fatalf("output = %q", out)
	}
	withStore(t, dir, func(s *store.Store) {
		if _, err := s.WorkerByID(ctx, w.ID); !errors.Is(err, store.ErrWorkerNotFound) {
			t.Errorf("the removed Worker is back: %v", err)
		}
		if _, err := s.TombstoneByPub(ctx, w.Pub); err != nil {
			t.Errorf("no tombstone: %v", err)
		}
	})
}

// The withdrawals that only the database being replaced holds are kept with
// a relative --data-dir too; an archive that does not pass leaves the data
// directory as it was (no list written); and a database whose withdrawals
// cannot be read is not replaced.
func TestWithdrawalsKeptBeforeTheReplace(t *testing.T) {
	ctx := context.Background()
	dir, w, _ := restoreFixture(t, store.WithMigrations(migrationsBelow(t, "0046"), "migrations"))
	archive := backupOf(t, dir)
	withStore(t, dir, func(s *store.Store) {
		if err := s.TombstoneWorker(ctx, w.ID, "u1", 5000); err != nil {
			t.Fatal(err)
		}
	})
	list := filepath.Join(dir, store.WithdrawalsFile)
	if err := os.Remove(list); err != nil {
		t.Fatal(err)
	}

	// A wrong passphrase changes nothing in the data directory.
	pf := writePassphraseFile(t, "not the passphrase\n")
	enc := filepath.Join(t.TempDir(), "hub.tar.gz.age")
	if err := runHubBackup(ctx, &bytes.Buffer{}, hubBackupDeps{}, dir, enc, hubBackupOpts{passphraseFile: writePassphraseFile(t, "right passphrase\n")}); err != nil {
		t.Fatal(err)
	}
	if err := runHubRestore(ctx, &bytes.Buffer{}, hubBackupDeps{}, dir, enc, true, pf, 0); err == nil {
		t.Fatal("a wrong passphrase restored")
	}
	if _, err := os.Stat(list); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a rejected archive wrote the list: %v", err)
	}

	// A relative --data-dir.
	t.Chdir(filepath.Dir(dir))
	hostOnly := hubBackupDeps{containerDir: func(string) containerKind { return notContainer }}
	var out bytes.Buffer
	if err := runHubRestore(ctx, &out, hostOnly, filepath.Base(dir), archive, true, "", 0); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "1 applied again (worker_removed 1)") {
		t.Fatalf("output = %q", out.String())
	}
	withStore(t, dir, func(s *store.Store) {
		if _, err := s.WorkerByID(ctx, w.ID); !errors.Is(err, store.ErrWorkerNotFound) {
			t.Errorf("the removed Worker is back: %v", err)
		}
	})

	// A database that cannot be read is replaced when a withdrawal list
	// exists (the removal is on it), and not replaced when there is none.
	db := filepath.Join(dir, store.DBFile)
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(db + suffix)
	}
	junk := []byte("this is not a database, and it holds a removal")
	if err := os.WriteFile(db, junk, 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runHubRestore(ctx, &out, hostOnly, dir, archive, true, "", 0); err != nil {
		t.Fatalf("restore over an unreadable database with a list: %v", err)
	}
	if !strings.Contains(out.String(), "could not be read") || !strings.Contains(out.String(), "1 applied again (worker_removed 1)") {
		t.Fatalf("output = %q", out.String())
	}
	withStore(t, dir, func(s *store.Store) {
		if _, err := s.WorkerByID(ctx, w.ID); !errors.Is(err, store.ErrWorkerNotFound) {
			t.Errorf("the removed Worker is back: %v", err)
		}
	})
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(db + suffix)
	}
	if err := os.WriteFile(db, junk, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(list); err != nil {
		t.Fatal(err)
	}
	err := runHubRestore(ctx, &bytes.Buffer{}, hostOnly, dir, archive, true, "", 0)
	if err == nil || !strings.Contains(err.Error(), "nothing was replaced") {
		t.Fatalf("restore over an unreadable database: %v", err)
	}
	if b, _ := os.ReadFile(db); !bytes.Equal(b, junk) {
		t.Error("the unreadable database was replaced")
	}
}

// A Hub that never withdrew anything has its list after its first start, so
// that a restore over its database, once that cannot be read, carries on.
func TestWithdrawalsRestoreOverAnUnreadableDatabaseOfAHubWithoutWithdrawals(t *testing.T) {
	ctx := context.Background()
	dir, _, _ := restoreFixture(t)
	list := filepath.Join(dir, store.WithdrawalsFile)
	_ = os.Remove(list)
	withStore(t, dir, func(s *store.Store) {
		if _, err := s.ApplyWithdrawals(ctx); err != nil { // the Hub start
			t.Fatal(err)
		}
	})
	if st, err := os.Stat(list); err != nil || st.Size() != 0 {
		t.Fatalf("list after the start = %v, %v", st, err)
	}
	archive := backupOf(t, dir)
	db := filepath.Join(dir, store.DBFile)
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(db + suffix)
	}
	if err := os.WriteFile(db, []byte("this is not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := restoreInto(t, dir, archive, true); !strings.Contains(out, "could not be read") {
		t.Fatalf("output = %q", out)
	}
}

// A withdrawal list that cannot be read or written is no list to carry on
// with: a restore over a database that holds a removal the list lacks replaces
// nothing, and the removal stays.
func TestWithdrawalsRestoreRefusedWhenTheListCannotBeWritten(t *testing.T) {
	ctx := context.Background()
	dir, w, _ := restoreFixture(t, store.WithMigrations(migrationsBelow(t, "0046"), "migrations"))
	archive := backupOf(t, dir)
	withStore(t, dir, func(s *store.Store) {
		if err := s.TombstoneWorker(ctx, w.ID, "u1", 5000); err != nil {
			t.Fatal(err)
		}
	})
	list := filepath.Join(dir, store.WithdrawalsFile)
	if err := os.Remove(list); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(list, 0o700); err != nil { // a directory takes its name
		t.Fatal(err)
	}
	hostOnly := hubBackupDeps{containerDir: func(string) containerKind { return notContainer }}
	err := runHubRestore(ctx, &bytes.Buffer{}, hostOnly, dir, archive, true, "", 0)
	if err == nil || !strings.Contains(err.Error(), "nothing was replaced") {
		t.Fatalf("restore with a list that cannot be written: %v", err)
	}
	withStore(t, dir, func(s *store.Store) {
		if _, err := s.TombstoneByPub(ctx, w.Pub); err != nil {
			t.Errorf("the removal is gone: %v", err)
		}
	})
}

// A restored database does not know the connections after its backup: every
// Worker starts a fresh offline interval at the restore, so that the
// automatic removal does not count the archived age (epic E9).
func TestRestoreStartsAFreshOfflineInterval(t *testing.T) {
	ctx := context.Background()
	dir, w, _ := restoreFixture(t)
	withStore(t, dir, func(s *store.Store) {
		if err := s.SetWorkerLastSeen(ctx, w.ID, 1000); err != nil {
			t.Fatal(err)
		}
		if err := s.StampAlive(ctx, nil, nil, 2000); err != nil {
			t.Fatal(err)
		}
	})
	archive := backupOf(t, dir)
	before := store.NowMS()
	restoreInto(t, dir, archive, true)
	withStore(t, dir, func(s *store.Store) {
		var seen int64
		if err := s.DB().QueryRowContext(ctx, `SELECT last_seen_at FROM workers WHERE id = ?`, w.ID).Scan(&seen); err != nil {
			t.Fatal(err)
		}
		if seen < before {
			t.Fatalf("last_seen_at after the restore = %d, want at least %d", seen, before)
		}
	})
}

// v027 follow-up, sol gate round 1 #3 / round 2 #2: a database that cannot be
// read fails before the withdrawal list is read; a list that cannot be read
// either (a directory takes its name) must still stop the restore before any
// file is replaced.
func TestWithdrawalsRestoreRefusedOverAnUnreadableDatabaseAndList(t *testing.T) {
	ctx := context.Background()
	dir, _, _ := restoreFixture(t)
	archive := backupOf(t, dir)
	db := filepath.Join(dir, store.DBFile)
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(db + suffix)
	}
	damaged := []byte("this is not a database")
	if err := os.WriteFile(db, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	list := filepath.Join(dir, store.WithdrawalsFile)
	if err := os.RemoveAll(list); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(list, 0o700); err != nil {
		t.Fatal(err)
	}
	hostOnly := hubBackupDeps{containerDir: func(string) containerKind { return notContainer }}
	err := runHubRestore(ctx, &bytes.Buffer{}, hostOnly, dir, archive, true, "", 0)
	if err == nil || !strings.Contains(err.Error(), "nothing was replaced") {
		t.Fatalf("restore with an unreadable database and list: %v", err)
	}
	if b, err := os.ReadFile(db); err != nil || !bytes.Equal(b, damaged) {
		t.Errorf("the database was replaced: %q, %v", b, err)
	}
}

// A backup from before v0.34.0 is restored as it is and converted by the next
// Hub start (accessconv.Start, after the roles are reconciled), before the
// withdrawal list is applied again: a converted grant revoked after the
// backup stays revoked (v0.34.0).
func TestRestoreThenStartKeepsAConvertedRevoke(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "hub")
	withStore(t, dir, func(s *store.Store) {
		for _, q := range []string{
			`INSERT INTO users(id,username,active,created_at,updated_at) VALUES('root','root',1,1,1)`,
			`INSERT INTO user_roles(user_id,role,source) VALUES('root','admin','local')`,
			`INSERT INTO workers(id,worker_pub,name,owner_id,kind,created_at,approval) VALUES('w1',zeroblob(32),'w1','root','private',1,'approved')`,
			`INSERT INTO workers(id,worker_pub,name,owner_id,kind,created_at,approval) VALUES('w2',randomblob(32),'w2','root','private',1,'approved')`,
			`INSERT INTO master_session(worker_id,session_name,legacy_targets_json,created_by,created_at) VALUES('w1','boss1',NULL,'root',1)`,
			`INSERT INTO master_session(worker_id,session_name,legacy_targets_json,created_by,created_at) VALUES('w1','boss2',NULL,'root',1)`,
			`INSERT INTO control_accept(target_worker_id,source_worker_id,sessions_json,created_by,created_at) VALUES('w2','w1',NULL,'root',1)`,
		} {
			if _, err := s.DB().ExecContext(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
	}, store.WithAccessRemovalHeld())
	archive := backupOf(t, dir)
	id1, id2 := store.ConvertedGrantID("w1", "boss1", "", "w2", ""), store.ConvertedGrantID("w1", "boss2", "", "w2", "")
	withStore(t, dir, func(s *store.Store) {
		if _, err := s.ConvertAccess(ctx, store.ConvertOptions{}); err != nil {
			t.Fatal(err)
		}
		g, err := s.SessionGrant(ctx, id1)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.RevokeSessionGrant(ctx, id1, g.Revision, store.GrantWrite{ActorID: "root"}); err != nil {
			t.Fatal(err)
		}
	})
	restoreInto(t, dir, archive, true)
	withStore(t, dir, func(s *store.Store) {
		if s.AccessConverted() {
			t.Fatal("the restore converted the restored database before the Hub start")
		}
		// The Hub start: convert, then apply the withdrawal list.
		if _, err := accessconv.Start(ctx, s, false); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ApplyWithdrawals(ctx); err != nil {
			t.Fatal(err)
		}
		if !s.AccessConverted() {
			t.Fatal("the start did not convert the restored database")
		}
		if _, err := s.SessionGrant(ctx, id1); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("the revoked grant came back: %v", err)
		}
		if _, err := s.SessionGrant(ctx, id2); err != nil {
			t.Fatalf("the other grant: %v", err)
		}
	})
}
