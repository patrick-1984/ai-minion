package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// AND-06 (D3, D4): a routed job keeps its first authority record; the
// audited outcome revision only grows; the rows go with the Worker.
func TestAppInstallJobs(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cvUser(t, s, "usr-a", "user", true)
	wid := "0190a0a0-0000-7000-8000-0000000000ab"
	cvWorker(t, s, 1, wid, "usr-a", true)
	row := AppInstallJobRow{WorkerID: wid, JobID: "j1", OwnerID: "usr-a", Actor: "worker:src", Source: "src:boss",
		PrincipalKind: "worker", GrantIDs: []string{"g1", "g2"}, SHA256: "AB", SubmissionID: "sub"}
	if err := s.PutAppInstallJob(ctx, row); err != nil {
		t.Fatal(err)
	}
	second := row
	second.Actor = "user:someone"
	if err := s.PutAppInstallJob(ctx, second); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.AppInstallJob(ctx, wid, "j1")
	if err != nil || !ok || got.Actor != "worker:src" || len(got.GrantIDs) != 2 || got.SHA256 != "ab" || got.SubmissionID != "sub" {
		t.Fatalf("row = %+v, %v, %v", got, ok, err)
	}
	wrote := 0
	record := func(Execer) error { wrote++; return nil }
	if got, err := s.RecordAppInstallOutcome(ctx, wid, "j1", 2, "installed", "installed", record); err != nil || got != 2 {
		t.Fatalf("revision 2 = %d, %v", got, err)
	}
	if got, err := s.RecordAppInstallOutcome(ctx, wid, "j1", 1, "failed", "expired", record); err != nil || got != 2 || wrote != 1 {
		t.Fatalf("revision 1 after 2 = %d, %v (records %d)", got, err, wrote)
	}
	// A failing record commits nothing.
	if _, err := s.RecordAppInstallOutcome(ctx, wid, "j1", 3, "x", "y", func(Execer) error { return context.Canceled }); err == nil {
		t.Fatal("a failed record was committed")
	}
	if got, _, _ = s.AppInstallJob(ctx, wid, "j1"); got.OutcomeRev != 2 || got.Phase != "installed" {
		t.Fatalf("outcome = %+v", got)
	}
	if _, ok, _ := s.AppInstallJob(ctx, wid, "missing"); ok {
		t.Fatal("a missing job was found")
	}
}

func TestManagedWorkerUpdateMigrationKeepsExistingJobsAndAttempts(t *testing.T) {
	ctx := t.Context()
	entries, err := hubMigrations.ReadDir(migrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	migrations := map[string]string{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") || name >= "0064" {
			continue
		}
		sql, err := hubMigrations.ReadFile(migrationsDir + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		migrations[name] = string(sql)
	}
	dir := t.TempDir()
	old, err := Open(dir, testMigrations(migrations))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = old.Close() })
	if schema := dbSchemaVersion(t, old); schema != 63 {
		t.Fatalf("old schema: %d", schema)
	}
	cvUser(t, old, "usr-a", "admin", true)
	worker := "0190a0a0-0000-7000-8000-0000000000af"
	cvWorker(t, old, 1, worker, "usr-a", true)
	if err := old.PutAppInstallJob(ctx, AppInstallJobRow{WorkerID: worker, JobID: "job", OwnerID: "usr-a",
		Actor: "user:usr-a", PrincipalKind: "browser_session", SubmissionID: "old-submission"}); err != nil {
		t.Fatal(err)
	}
	if _, err := old.db.ExecContext(ctx, `INSERT INTO android_update_attempt
		(worker_id, build, tag, sha256, state, tries, generation, request_id, started_at, sent_at, reason, actor, updated_at)
		VALUES (?, 'v0.35.8', 'v0.35.8', 'old-digest', 'attention', 1, 2, 'old-request', 1, 1, 'old reason', 'usr-a', 1)`, worker); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	cur, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cur.Close() })
	if schema := dbSchemaVersion(t, cur); schema < 65 {
		t.Fatalf("upgraded schema: %d", schema)
	}
	row, ok, err := cur.AppInstallJob(ctx, worker, "job")
	if err != nil || !ok || row.SubmissionID != "old-submission" || row.ControllerOp != "" ||
		row.ControllerGeneration != 0 || row.ControllerVersionCode != 0 {
		t.Fatalf("upgraded app job: %+v %t %v", row, ok, err)
	}
	all, err := cur.ListAndroidUpdateAttempts(ctx)
	a := all[worker]
	if err != nil || a.RequestID != "old-request" || a.Generation != 2 || a.RecoveryID != "" || a.RecoveryTries != 0 {
		t.Fatalf("upgraded attempt: %+v %v", a, err)
	}
}

func TestManagedWorkerUpdateProofBinding(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cvUser(t, s, "usr-a", "admin", true)
	worker := "0190a0a0-0000-7000-8000-0000000000ae"
	cvWorker(t, s, 1, worker, "usr-a", true)
	now := time.Now()
	if err := s.CreateControllerBinding(ctx, ControllerBindingRow{ID: "binding", SecretHash: "secret", OwnerID: "usr-a", CreatedBy: "usr-a",
		CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	ctl, _, err := s.ClaimControllerBinding(ctx, "secret", "usr-a", now, AndroidControllerRow{WorkerID: worker,
		KeySPKI: []byte("controller"), KeyID: "key", VersionCode: 1, HubRoot: make([]byte, 32)}, ControllerPreset{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("a", 64)
	if err := s.PutPendingAppInstallJob(ctx, AppInstallJobRow{WorkerID: worker, OwnerID: "usr-a", Actor: "user:usr-a", UserID: "usr-a",
		PrincipalKind: "browser_session", SubmissionID: "recovery", SHA256: digest, Controller: AppInstallControllerRequired}); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.BindAppInstallJob(ctx, worker, "recovery", "job", digest); err != nil || !ok {
		t.Fatalf("bind job: %t %v", ok, err)
	}
	mark := func(controller AndroidControllerRow, generation int, want bool) {
		t.Helper()
		if ok, err := s.MarkManagedWorkerUpdate(ctx, worker, "job", controller, generation, 3509999); err != nil || ok != want {
			t.Fatalf("mark generation %d: %t %v", generation, ok, err)
		}
	}
	mark(ctl, 2, false)
	a, err := s.PutAndroidUpdateAttempt(ctx, AndroidUpdateAttempt{WorkerID: worker, Build: "v0.35.9", Tag: "android-v0.35.9",
		State: AndroidAttemptAttention, SHA256: digest, Actor: "usr-a", RecoveryID: "recovery", StartedAt: now, SentAt: now})
	if err != nil {
		t.Fatal(err)
	}
	other := ctl
	other.BindingID = "other"
	mark(other, 2, false)
	mark(ctl, 2, true)
	mark(ctl, 1, false)
	row, ok, err := s.AppInstallJob(ctx, worker, "job")
	if err != nil || !ok || row.ControllerOp != proto.ControllerOpWorkerUpdate || row.ControllerGeneration != 2 || row.ControllerVersionCode != 3509999 {
		t.Fatalf("stored proof binding: %+v %t %v", row, ok, err)
	}
	a.RecoveryID = "superseded"
	if _, err := s.PutAndroidUpdateAttempt(ctx, a); err != nil {
		t.Fatal(err)
	}
	mark(ctl, 3, false)
}

// Release A re-check finding 2: a retry of a submission replaces the pending
// record of an attempt that was not forwarded with its own authority;
// retiring removes only a pending record, never a bound one.
func TestPendingAppInstallJobs(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cvUser(t, s, "usr-a", "user", true)
	wid := "0190a0a0-0000-7000-8000-0000000000ac"
	cvWorker(t, s, 1, wid, "usr-a", true)
	first := AppInstallJobRow{WorkerID: wid, OwnerID: "usr-a", Actor: "worker:src", PrincipalKind: "worker",
		GrantIDs: []string{"g-old"}, SubmissionID: "sub"}
	if err := s.PutPendingAppInstallJob(ctx, first); err != nil {
		t.Fatal(err)
	}
	retry := first
	retry.GrantIDs = []string{"g-new"}
	if err := s.PutPendingAppInstallJob(ctx, retry); err != nil {
		t.Fatal(err)
	}
	row, ok, _ := s.AppInstallJob(ctx, wid, AppInstallPendingPrefix+"sub")
	if !ok || len(row.GrantIDs) != 1 || row.GrantIDs[0] != "g-new" {
		t.Fatalf("pending after the retry = %+v, %v", row, ok)
	}
	if err := s.RetireAppInstallPending(ctx, wid, "sub"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.AppInstallJob(ctx, wid, AppInstallPendingPrefix+"sub"); ok {
		t.Fatal("a retired pending record is still there")
	}
	// A bound record is not retired.
	if err := s.PutPendingAppInstallJob(ctx, retry); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.BindAppInstallJob(ctx, wid, "sub", "j9", "ab"); err != nil || !ok {
		t.Fatalf("bind = %v, %v", ok, err)
	}
	_ = s.RetireAppInstallPending(ctx, wid, "sub")
	if _, ok, _ := s.AppInstallJob(ctx, wid, "j9"); !ok {
		t.Fatal("retiring removed a bound record")
	}
}

// Recheck residual 03: a managed job's digest is the one bound at
// submission; the Worker's first report never fills it in. An ordinary job
// still takes it.
func TestManagedJobKeepsTheBoundDigest(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cvUser(t, s, "usr-a", "user", true)
	wid := "0190a0a0-0000-7000-8000-0000000000ad"
	cvWorker(t, s, 1, wid, "usr-a", true)
	reported := strings.Repeat("cd", 32)
	for _, c := range []struct{ sub, controller, want string }{
		{"s-exp", AppInstallControllerExpected, ""}, {"s-req", AppInstallControllerRequired, ""}, {"s-ord", "", reported},
	} {
		if err := s.PutPendingAppInstallJob(ctx, AppInstallJobRow{WorkerID: wid, OwnerID: "usr-a", Actor: "user:usr-a",
			PrincipalKind: "user", SubmissionID: c.sub, Controller: c.controller}); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.BindAppInstallJob(ctx, wid, c.sub, "job-"+c.sub, reported); err != nil || !ok {
			t.Fatalf("%s: bind = %v, %v", c.sub, ok, err)
		}
		row, _, _ := s.AppInstallJob(ctx, wid, "job-"+c.sub)
		if row.SHA256 != c.want || row.Controller != c.controller {
			t.Fatalf("%s: row = %+v", c.sub, row)
		}
	}
	if err := s.MarkAppInstallManaged(ctx, wid, "job-s-exp"); err != nil {
		t.Fatal(err)
	}
	if row, _, _ := s.AppInstallJob(ctx, wid, "job-s-exp"); row.Controller != AppInstallControllerAuthorized {
		t.Fatalf("expected -> authorized: %+v", row)
	}
}
