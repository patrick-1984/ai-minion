package workers

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// TestAccessViewHub: who can access a Worker, as the Hub shows it: the map
// it would send the Worker now, with names, equal to the map a connection of
// that Worker receives, and the serial the connection acknowledged; no map for
// a Worker that is not approved.
func TestAccessViewHub(t *testing.T) {
	f := newMapFixture(t, 0)
	h := f.h
	f.grant(t, store.SessionGrantRow{SourceSession: "main"})

	res, err := h.svc.WorkerAccess(t.Context(), f.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Map == nil || res.AckedSerial != nil {
		t.Fatalf("offline Worker = %+v", res)
	}
	// The owner comes from the read the map was built from.
	if _, owner, err := h.svc.WorkerAccessOwned(t.Context(), f.a.ID); err != nil || owner != f.owner {
		t.Fatalf("owner of the map = %q (%v), want %q", owner, err, f.owner)
	}
	v := res.Map
	rev, err := h.st.PolicyRevision(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if v.Serial != rev || v.WorkerID != f.a.ID || len(v.Peers) != 1 || v.Peers[0].WorkerID != f.b.ID || v.Peers[0].Name != "alice-b" ||
		len(v.Peers[0].Rules) != 1 || v.Peers[0].Rules[0].SourceSession != "main" {
		t.Fatalf("map = %+v", v)
	}
	names := map[string]string{}
	for _, u := range v.Users {
		names[u.UserID] = u.Name
	}
	if names[f.owner] != "alice" || names[f.admin] != "root" {
		t.Fatalf("users = %+v", v.Users)
	}

	// Connected in map enforcement: the serial the Worker acknowledged, and
	// the same lists as the map it received.
	w := h.dialMapped(t, f.aKey, proto.FeaturePolicyMap)
	m, st := w.nextMap()
	eventually(t, "the Worker to be online", func() bool { return h.svc.Registry().IsOnline(f.a.ID) })
	if res, err := h.svc.WorkerAccess(t.Context(), f.a.ID); err != nil || res.AckedSerial != nil {
		t.Fatalf("before the acknowledgement: %+v (%v)", res, err)
	}
	w.ack(st, m.Serial)
	eventually(t, "the acknowledgement", func() bool { _, ok := h.svc.Registry().AckedMap(f.a.ID); return ok })
	res, err = h.svc.WorkerAccess(t.Context(), f.a.ID)
	if err != nil || res.AckedSerial == nil || *res.AckedSerial != m.Serial {
		t.Fatalf("after the acknowledgement: %+v (%v)", res, err)
	}
	received := m.View()
	got := *res.Map
	received.IssuedAt = got.IssuedAt // the time of building differs
	a, _ := json.Marshal(received)
	b, _ := json.Marshal(got)
	if string(a) != string(b) {
		t.Fatalf("the Hub shows\n%s\nthe Worker holds\n%s", b, a)
	}

	// A pending Worker: no map.
	pending := store.WorkerRow{ID: store.NewID(), Pub: newKey(t).Public(), Name: "alice-p", OwnerID: f.owner,
		Kind: store.WorkerKindPrivate, CreatedAt: time.Now().UnixMilli(), Pending: true}
	if err := h.st.InsertWorker(t.Context(), nil, pending); err != nil {
		t.Fatal(err)
	}
	if res, err := h.svc.WorkerAccess(t.Context(), pending.ID); err != nil || res.Map != nil || res.AckedSerial != nil {
		t.Fatalf("pending Worker = %+v (%v)", res, err)
	}
	if _, ok := h.svc.Registry().AckedMap(pending.ID); ok {
		t.Fatal("a Worker that is not connected has an acknowledged map")
	}
}
