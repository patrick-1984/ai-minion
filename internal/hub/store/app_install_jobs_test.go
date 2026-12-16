package store

import (
	"context"
	"strings"
	"testing"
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
