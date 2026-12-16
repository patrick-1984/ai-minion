package store

import (
	"context"
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestUsageBaselineMigrationWaitsForAuthenticatedWelcome(t *testing.T) {
	oldMigrations := fstest.MapFS{}
	entries, err := fs.ReadDir(workerMigrations, migrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() >= "0020_" {
			continue
		}
		path := migrationsDir + "/" + entry.Name()
		bytes, err := fs.ReadFile(workerMigrations, path)
		if err != nil {
			t.Fatal(err)
		}
		oldMigrations[path] = &fstest.MapFile{Data: bytes}
	}
	for _, tc := range []struct {
		name, source string
		explicit     bool
	}{
		{name: "previously pending", source: "default_on"},
		{name: "previously accepted", source: "accepted", explicit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			dir := t.TempDir()
			e := Enrollment{HubPub: pubKey(1), WorkerID: "worker", Owner: "name", OwnerID: "owner-1"}
			old := openStore(t, dir, WithMigrations(oldMigrations, migrationsDir))
			if err := old.SaveEnrollment(ctx, e); err != nil {
				t.Fatal(err)
			}
			if _, err := old.db.ExecContext(ctx, `UPDATE hub_enrollment SET usage_hub_policy=?, usage_policy=?`, ops.UsageVersion, tc.explicit); err != nil {
				t.Fatal(err)
			}
			if err := old.Close(); err != nil {
				t.Fatal(err)
			}
			s := openStore(t, dir)
			if enabled, err := s.UsageEnabled(ctx, e.WorkerID); err != nil || enabled {
				t.Fatalf("migration enabled usage before an authenticated welcome: %t, %v", enabled, err)
			}
			storeApprovedUsageWelcome(t, s, e)
			if source, err := s.UsageSource(ctx, e.WorkerID); err != nil || source != tc.source {
				t.Fatalf("source after the welcome = %q, %v; want %q", source, err, tc.source)
			}
			if accepted, err := s.UsageRegistration(ctx, e.WorkerID); err != nil || accepted != tc.explicit {
				t.Fatalf("the welcome changed explicit acceptance: %t, %v", accepted, err)
			}
		})
	}
}

func TestUsageMigrationGrandfathersExistingEnrollmentAndFencesChanges(t *testing.T) {
	legacy := fstest.MapFS{}
	entries, err := fs.ReadDir(workerMigrations, migrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range entries {
		if file.IsDir() || file.Name() >= "0012_" {
			continue
		}
		path := migrationsDir + "/" + file.Name()
		body, err := fs.ReadFile(workerMigrations, path)
		if err != nil {
			t.Fatal(err)
		}
		legacy[path] = &fstest.MapFile{Data: body}
	}

	for _, state := range []struct {
		name, workerID, owner string
	}{
		{"prior enrollment", "grandfathered-worker", "original-owner"},
		{"previous pin without a welcome", "", ""},
	} {
		t.Run(state.name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			prior := Enrollment{HubPub: pubKey(1), WorkerID: state.workerID, Owner: state.owner}
			old := openStore(t, dir, WithMigrations(legacy, migrationsDir))
			// The schema before 0012 (and before owner_id): the row as that
			// release stored it.
			if _, err := old.db.ExecContext(ctx, `INSERT INTO hub_enrollment (id, hub_pub, pin_seq, worker_id, worker_name, owner, kind, preview_only, enrolled_at, updated_at)
 VALUES (1, ?, 0, ?, '', ?, '', 0, 1, 1)`, []byte(prior.HubPub), prior.WorkerID, prior.Owner); err != nil {
				t.Fatal(err)
			}
			if err := old.Close(); err != nil {
				t.Fatal(err)
			}
			s := openStore(t, dir)
			check := func(worker string, allowed, consented bool) {
				t.Helper()
				gotAllowed, err := s.UsageConnectionAllowed(ctx, worker)
				if err != nil || gotAllowed != allowed {
					t.Fatalf("link admission for %s = %t, %v, want %t", worker, gotAllowed, err, allowed)
				}
				gotConsent, err := s.UsageRegistration(ctx, worker)
				if err != nil || gotConsent != consented {
					t.Fatalf("telemetry consent for %s = %t, %v, want %t", worker, gotConsent, err, consented)
				}
			}
			welcome := WelcomeInfo{WorkerID: prior.WorkerID, Owner: prior.Owner, Name: "workstation", Kind: "private"}
			if prior.WorkerID == "" {
				welcome.WorkerID, welcome.Owner = "new-worker", "new-owner"
			}
			if err := s.UpdateWelcome(ctx, welcome); err != nil {
				t.Fatal(err)
			}
			check(welcome.WorkerID, prior.WorkerID != "", false)
			accept := func(owner string) {
				t.Helper()
				en, err := s.LoadEnrollment(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.AcceptUsageRegistration(ctx, en.HubPub, en.WorkerID, owner); err != nil {
					t.Fatal(err)
				}
				check(en.WorkerID, true, true)
			}
			accept(welcome.Owner)

			former := welcome.Owner
			welcome.Owner = "different-owner"
			if err := s.UpdateWelcome(ctx, welcome); err != nil {
				t.Fatal(err)
			}
			check(welcome.WorkerID, false, false)
			if err := s.AcceptUsageRegistration(ctx, prior.HubPub, welcome.WorkerID, former); !errors.Is(err, ErrNotEnrolled) {
				t.Fatalf("old owner accepted current policy: %v", err)
			}
			accept(welcome.Owner)

			if err := s.UpdatePin(ctx, pubKey(2), 1); err != nil {
				t.Fatal(err)
			}
			check(welcome.WorkerID, false, false)
			if err := s.AcceptUsageRegistration(ctx, prior.HubPub, welcome.WorkerID, welcome.Owner); !errors.Is(err, ErrNotEnrolled) {
				t.Fatalf("old Hub identity accepted current policy: %v", err)
			}
			accept(welcome.Owner)
		})
	}
}
