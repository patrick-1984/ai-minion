package store

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/sqlmigrate"
)

// v03515Migrations are the Worker migrations of v0.35.15 (0001 to 0020).
func v03515Migrations(t *testing.T) fstest.MapFS {
	t.Helper()
	out := fstest.MapFS{}
	entries, err := fs.ReadDir(workerMigrations, migrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || e.Name() >= "0021_" {
			continue
		}
		path := migrationsDir + "/" + e.Name()
		body, err := fs.ReadFile(workerMigrations, path)
		if err != nil {
			t.Fatal(err)
		}
		out[path] = &fstest.MapFile{Data: body}
	}
	if len(out) != 20 {
		t.Fatalf("v0.35.15 had 20 Worker migrations, found %d", len(out))
	}
	return out
}

// A populated Worker store of v0.35.15 (enrollment, saved sharing, usage
// policy, an explicitly attributed native observation) is upgraded by the
// current binary: migration 0021 applies after a private backup, the data and
// the attribution survive, the old binary refuses the newer schema, and the
// pre-migration backup restores the old store. Platform-neutral, so it runs
// on the Windows runner too.
func TestPopulatedV03515StoreUpgradesAndRollsBack(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	old := v03515Migrations(t)
	now := time.Now()
	en := Enrollment{HubPub: pubKey(21), WorkerID: "worker", Owner: "synthetic-owner", OwnerID: "owner-1"}
	share := ShareSelection{Mode: ShareSelect, Sessions: []string{"build", "notes"}}
	account := ops.UsageID("operator-subscription-profile", "synthetic-hub", "Anthropic", "work")
	native := ops.UsageID("native", "upgrade-run")
	then := now.Add(-time.Minute).UnixMilli()

	prior := openStore(t, dir, WithMigrations(old, migrationsDir))
	if err := prior.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	if err := prior.SaveShare(share); err != nil {
		t.Fatal(err)
	}
	storeApprovedUsageWelcome(t, prior, en)
	sample := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: then, Sessions: []ops.UsageSession{{ID: native, NativeID: native,
		Name: "build", Harness: "claude", Provider: "Anthropic", AccountID: account, AuthMode: "subscription",
		Source: "claude-statusline", ObservedAt: then}},
		Accounts: []ops.UsageAccount{{ID: account, Provider: "Anthropic", Label: "work", AuthMode: "subscription",
			Source: "local-attribution", ObservedAt: then}}}
	if err := prior.SaveNativeUsage(ctx, en, sample, now); err != nil {
		t.Fatal(err)
	}
	if got := versions(t, prior.db); len(got) != 20 || got[19] != 20 {
		t.Fatalf("v0.35.15 schema versions = %v", got)
	}
	if err := prior.Close(); err != nil {
		t.Fatal(err)
	}

	// Upgrade with the current binary.
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	all := embeddedVersions(t)
	if got := versions(t, s.db); !slices.Equal(got, all) || !slices.Contains(got, 21) {
		t.Fatalf("schema versions after the upgrade = %v, want %v", got, all)
	}
	var table string
	if err := s.db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name='usage_maintenance_receipts'`).Scan(&table); err != nil {
		t.Fatalf("migration 0021 did not create its table: %v", err)
	}
	backupsFound, err := filepath.Glob(filepath.Join(dir, backupDirName, "worker-*.db"))
	if err != nil || len(backupsFound) != 1 {
		t.Fatalf("pre-migration backups = %v, %v; want exactly one", backupsFound, err)
	}
	backup := backupsFound[0]
	if err := identity.CheckPrivate(backup); err != nil {
		t.Fatalf("the backup is not private: %v", err)
	}
	if err := identity.CheckPrivateDir(filepath.Join(dir, backupDirName)); err != nil {
		t.Fatalf("the backup directory is not private: %v", err)
	}
	checkData := func(s *Store) {
		t.Helper()
		got, err := s.LoadEnrollment(ctx)
		if err != nil || !bytes.Equal(got.HubPub, en.HubPub) || got.WorkerID != en.WorkerID || got.Owner != en.Owner || got.OwnerID != en.OwnerID {
			t.Fatalf("enrollment = %+v, %v", got, err)
		}
		sel, err := s.LoadShare()
		if err != nil || sel.Mode != share.Mode || !slices.Equal(sel.Sessions, share.Sessions) {
			t.Fatalf("share = %+v, %v", sel, err)
		}
		if enabled, err := s.UsageEnabled(ctx, en.WorkerID); err != nil || !enabled {
			t.Fatalf("usage policy lost: %t, %v", enabled, err)
		}
		started := now.Add(-time.Hour).UnixMilli()
		report := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{{
			ID: ops.UsageID("host", "build"), Name: "build", StartedAt: &started, Harness: "claude", Provider: "Anthropic",
			AuthMode: "unknown", Source: "session-host", ObservedAt: now.UnixMilli()}}}
		if err := s.NativeUsageWith(ctx, &report, 0, NativeUsageRead{NoProcessAccess: true}); err != nil {
			t.Fatal(err)
		}
		// A row stored before the provenance existed is ambiguous: without
		// process access it is not attributed; the stored row is unchanged.
		if got := report.Sessions[0]; got.AccountID != "" || len(report.Accounts) != 0 {
			t.Fatalf("a legacy row without provenance was attributed: %+v %+v", got, report.Accounts)
		}
		var stored string
		if err := s.db.QueryRowContext(ctx, `SELECT account FROM usage_native WHERE native_id=?`, native).Scan(&stored); err != nil ||
			!strings.Contains(stored, account) {
			t.Fatalf("the stored attribution did not survive: %q, %v", stored, err)
		}
	}
	checkData(s)
	// The next operator-attributed observation is attributed again.
	again := sample
	again.ObservedAt = now.Add(-30 * time.Second).UnixMilli()
	again.Sessions = []ops.UsageSession{sample.Sessions[0]}
	again.Sessions[0].ObservedAt = again.ObservedAt
	if err := s.SaveNativeUsageWith(ctx, en, again, now, NativeUsageSave{Explicit: true}); err != nil {
		t.Fatal(err)
	}
	started := now.Add(-time.Hour).UnixMilli()
	live := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{{
		ID: ops.UsageID("host", "build"), Name: "build", StartedAt: &started, Harness: "claude", Provider: "Anthropic",
		AuthMode: "unknown", Source: "session-host", ObservedAt: now.UnixMilli()}}}
	if err := s.NativeUsageWith(ctx, &live, 0, NativeUsageRead{NoProcessAccess: true}); err != nil {
		t.Fatal(err)
	}
	if got := live.Sessions[0]; got.AccountID != account || len(live.Accounts) != 1 || live.Accounts[0].ID != account {
		t.Fatalf("an explicit attribution after the upgrade was lost: %+v %+v", got, live.Accounts)
	}
	// The new table works on the upgraded store.
	grant, err := s.UsageMonitorGrantID(ctx, en.WorkerID, en.OwnerID)
	if err != nil || grant == "" {
		t.Fatalf("usage grant = %q, %v", grant, err)
	}
	receipt := UsageMaintenanceReceipt{Revision: ops.NewUUIDv7(), Attempt: ops.NewUUIDv7(), Phase: "restarting"}
	if ok, err := s.AdvanceUsageMaintenance(ctx, grant, ops.UsageID("build"), UsageMaintenanceReceipt{}, receipt); err != nil || !ok {
		t.Fatalf("maintenance receipt on the upgraded store: %t, %v", ok, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Rollback without the backup: the v0.35.15 binary refuses the newer
	// schema with the existing error and writes nothing.
	_, err = Open(dir, WithMigrations(old, migrationsDir))
	if !errors.Is(err, sqlmigrate.ErrSchemaTooNew) || !strings.Contains(err.Error(), "schema_too_new") {
		t.Fatalf("old binary on the upgraded store: %v, want schema_too_new", err)
	}
	if again, _ := filepath.Glob(filepath.Join(dir, backupDirName, "worker-*.db")); len(again) != 1 {
		t.Fatalf("the refused open changed the backups: %v", again)
	}

	// Rollback with the backup, as the Worker's update recovery restores it
	// (WAL and shared memory removed, the backup copied over worker.db).
	db := filepath.Join(dir, DBFile)
	for _, sfx := range []string{"-wal", "-shm"} {
		_ = os.Remove(db + sfx)
	}
	body, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db+".restore", body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(db+".restore", db); err != nil {
		t.Fatal(err)
	}
	restored := openStore(t, dir, WithMigrations(old, migrationsDir))
	if got := versions(t, restored.db); len(got) != 20 {
		t.Fatalf("restored schema versions = %v, want 0001 to 0020", got)
	}
	checkData(restored)
	var n int
	err = restored.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name='usage_maintenance_receipts'`).Scan(&n)
	if err != nil || n != 0 {
		t.Fatalf("the restored store has the 0021 table: %d, %v", n, err)
	}
}
