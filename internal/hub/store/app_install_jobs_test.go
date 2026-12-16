package store

import (
	"context"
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
