package store

import (
	"context"
	"testing"
)

// D10: every change of the Unattended preset is a new revision to deliver;
// only the acknowledgement of the current revision marks it applied; a
// reassignment drops the delivery state; the platform of the signed hello is
// kept per Worker.
func TestWorkerPolicyDeliveryRevisions(t *testing.T) {
	f := newKindFixture(t)
	ctx := context.Background()
	w := f.worker(t, 1, f.u1, "tablet", WorkerKindPrivate)
	if _, ok, err := f.s.WorkerPolicyDelivery(ctx, w.ID); err != nil || ok {
		t.Fatalf("before = %v, %v", ok, err)
	}
	if _, _, err := f.s.SetWorkerUnattended(ctx, w.ID, true, false, f.admin); err != nil {
		t.Fatal(err)
	}
	if d, ok, _ := f.s.WorkerPolicyDelivery(ctx, w.ID); !ok || d.Revision != 1 || !d.Pending() {
		t.Fatalf("after assign = %+v %v", d, ok)
	}
	// The same value again is no change and no new revision.
	if _, _, err := f.s.SetWorkerUnattended(ctx, w.ID, true, false, f.admin); err != nil {
		t.Fatal(err)
	}
	if err := f.s.MarkWorkerPolicyApplied(ctx, w.ID, 1); err != nil {
		t.Fatal(err)
	}
	if d, _, _ := f.s.WorkerPolicyDelivery(ctx, w.ID); d.Revision != 1 || d.Pending() {
		t.Fatalf("after ack = %+v", d)
	}
	if _, _, err := f.s.SetWorkerUnattended(ctx, w.ID, false, false, f.admin); err != nil {
		t.Fatal(err)
	}
	// A late acknowledgement of revision 1 does not mark revision 2.
	if err := f.s.MarkWorkerPolicyApplied(ctx, w.ID, 1); err != nil {
		t.Fatal(err)
	}
	if d, _, _ := f.s.WorkerPolicyDelivery(ctx, w.ID); d.Revision != 2 || d.Applied != 1 || !d.Pending() {
		t.Fatalf("after removal = %+v", d)
	}
	if all, err := f.s.ListPolicyDeliveries(ctx); err != nil || all[w.ID].Revision != 2 {
		t.Fatalf("list = %+v %v", all, err)
	}
	if _, err := f.s.DeleteSessionControlOfWorker(ctx, nil, w.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := f.s.WorkerPolicyDelivery(ctx, w.ID); ok {
		t.Fatal("the delivery state survived a reassignment cleanup")
	}
	// Platform.
	if os, err := f.s.WorkerPlatform(ctx, w.ID); err != nil || os != "" {
		t.Fatalf("platform before = %q %v", os, err)
	}
	if err := f.s.SetWorkerPlatform(ctx, w.ID, "android"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SetWorkerPlatform(ctx, NewID(), "android"); err != nil {
		t.Fatal(err)
	}
	if os, _ := f.s.WorkerPlatform(ctx, w.ID); os != "android" {
		t.Fatalf("platform = %q", os)
	}
}

// Gate finding 24: a change of the Hub-wide file policy is a new revision for
// every approved Android Worker, and none for others.
func TestBumpAndroidPolicyRevisions(t *testing.T) {
	f := newKindFixture(t)
	ctx := context.Background()
	tablet := f.worker(t, 1, f.u1, "tablet", WorkerKindPrivate)
	laptop := f.worker(t, 2, f.u1, "laptop", WorkerKindPrivate)
	if err := f.s.SetWorkerPlatform(ctx, tablet.ID, "android"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SetWorkerPlatform(ctx, laptop.ID, "linux"); err != nil {
		t.Fatal(err)
	}
	for want := uint64(1); want <= 2; want++ {
		if err := f.s.BumpAndroidPolicyRevisions(ctx); err != nil {
			t.Fatal(err)
		}
		if d, ok, _ := f.s.WorkerPolicyDelivery(ctx, tablet.ID); !ok || d.Revision != want || !d.Pending() {
			t.Fatalf("tablet = %+v %v", d, ok)
		}
	}
	if _, ok, _ := f.s.WorkerPolicyDelivery(ctx, laptop.ID); ok {
		t.Fatal("a desktop Worker got a device policy revision")
	}
}
