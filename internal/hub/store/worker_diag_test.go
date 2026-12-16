package store

import (
	"context"
	"testing"
	"time"
)

// AND-08, C2: the last device status and disconnect are kept for the owner
// they were recorded under; a reassignment drops them.
func TestWorkerDiagOwnerBound(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cvUser(t, s, "usr-a", "user", true)
	wid := "0190a0a0-0000-7000-8000-0000000000aa"
	cvWorker(t, s, 1, wid, "usr-a", true)
	w := struct{ ID, OwnerID string }{wid, "usr-a"}
	at := time.UnixMilli(1_700_000_000_000)
	if err := s.SaveWorkerDeviceStatus(ctx, w.ID, w.OwnerID, []byte(`{"schema":1}`), at); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveWorkerDisconnect(ctx, w.ID, w.OwnerID, []byte(`{"observed":"eof"}`)); err != nil {
		t.Fatal(err)
	}
	row, err := s.WorkerDiag(ctx, w.ID, w.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	if string(row.DeviceStatus) != `{"schema":1}` || !row.DeviceStatusAt.Equal(at) || string(row.LastDisconnect) != `{"observed":"eof"}` {
		t.Fatalf("row = %+v", row)
	}
	if err := s.SaveWorkerEarlierDisconnects(ctx, w.ID, w.OwnerID, []byte(`[{"conn":"c0"}]`)); err != nil {
		t.Fatal(err)
	}
	if row, _ := s.WorkerDiag(ctx, w.ID, w.OwnerID); string(row.EarlierDisconnects) != `[{"conn":"c0"}]` || string(row.LastDisconnect) != `{"observed":"eof"}` {
		t.Fatalf("earlier ends = %+v", row)
	}
	// A save under another owner is dropped; a read for another owner is empty.
	if err := s.SaveWorkerDisconnect(ctx, w.ID, "someone-else", []byte(`{"observed":"closed"}`)); err != nil {
		t.Fatal(err)
	}
	if row, _ := s.WorkerDiag(ctx, w.ID, "someone-else"); row.LastDisconnect != nil || row.DeviceStatus != nil {
		t.Fatalf("another owner read %+v", row)
	}
	if row, _ := s.WorkerDiag(ctx, w.ID, w.OwnerID); string(row.LastDisconnect) != `{"observed":"eof"}` {
		t.Fatalf("a save under another owner changed the row: %+v", row)
	}
	// The reassignment cleanup deletes the row.
	if _, err := s.DeleteSessionControlOfWorker(ctx, nil, w.ID); err != nil {
		t.Fatal(err)
	}
	if row, _ := s.WorkerDiag(ctx, w.ID, w.OwnerID); row.LastDisconnect != nil || row.DeviceStatus != nil {
		t.Fatalf("the reassignment kept %+v", row)
	}
	// An unknown Worker is no error.
	if err := s.SaveWorkerDisconnect(ctx, "0190a0a0-0000-7000-8000-000000000000", "x", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
}
