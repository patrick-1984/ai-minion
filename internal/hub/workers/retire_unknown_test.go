package workers

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
)

// retireDial connects with key, announcing features, and returns the
// Hub's answer (a revoke is verified).
func (h *testHub) retireDial(t *testing.T, key *identity.Key, features ...string) map[string]json.RawMessage {
	t.Helper()
	cfg := h.workerConfig(key)
	cfg.Features = features
	res, err := h.dial(cfg)
	if err != nil {
		t.Fatal(err)
	}
	m := readControl(t, res)
	if frameType(t, m) == proto.TypeRevoke {
		var f RevokeFrame
		raw, _ := json.Marshal(m)
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatal(err)
		}
		if err := VerifyRevoke(res.OpPub, res.TranscriptHash[:], f); err != nil {
			t.Fatalf("revoke signature: %v", err)
		}
	}
	expectClosed(t, res)
	return m
}

func withdrawalLines(t *testing.T, st *store.Store, pub []byte) int {
	t.Helper()
	list, err := store.ReadWithdrawals(st.Dir())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, w := range list {
		if w.Kind == store.WithdrawalWorkerRemoved && string(w.WorkerPub) == string(pub) {
			n++
		}
	}
	return n
}

// A2-10: a Hub restored from a backup made before an enrollment does not
// know the key that the Worker retires. It records the key as removed
// (tombstone and withdrawal list) and answers with its signed revoke, so that
// a later restore that holds the enrollment removes the Worker again.
func TestRetirementOfAnUnknownKeyIsRecordedAndSurvivesARestore(t *testing.T) {
	h := newTestHub(t, nil)
	ctx := context.Background()
	key := newKey(t)
	pub := key.Public()
	m := h.retireDial(t, key, proto.FeatureWorkerRetireV1)
	if got := frameType(t, m); got != proto.TypeRevoke {
		t.Fatalf("frame type = %q, want revoke", got)
	}
	ts, err := h.st.TombstoneByPub(ctx, pub)
	if err != nil {
		t.Fatalf("no tombstone for the retired key: %v", err)
	}
	if ts.RemovedBy != store.RetiredUnknownKeyBy || ts.WorkerID == "" {
		t.Errorf("tombstone = %+v", ts)
	}
	if n := withdrawalLines(t, h.st, pub); n != 1 {
		t.Fatalf("withdrawal lines for the key = %d, want 1", n)
	}

	// A retirement repeated (its answer was lost) gets the revoke again and
	// writes nothing more.
	if got := frameType(t, h.retireDial(t, key, proto.FeatureWorkerRetireV1)); got != proto.TypeRevoke {
		t.Fatalf("repeated retirement: frame type = %q, want revoke", got)
	}
	if n := withdrawalLines(t, h.st, pub); n != 1 {
		t.Fatalf("withdrawal lines after a repeated retirement = %d, want 1", n)
	}

	// A later restore of a backup that holds the enrollment: the database
	// has the Worker and no tombstone; the withdrawal list survives.
	if _, err := h.st.DB().Exec(`DELETE FROM worker_tombstones WHERE worker_pub = ?`, pub); err != nil {
		t.Fatal(err)
	}
	w := store.WorkerRow{ID: store.NewID(), Pub: pub, Name: "pi", OwnerID: "owner-1", Kind: store.WorkerKindPrivate, CreatedAt: 1}
	if err := h.st.InsertWorker(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.ApplyWithdrawals(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.WorkerByID(ctx, w.ID); !errors.Is(err, store.ErrWorkerNotFound) {
		t.Fatalf("the restored enrollment of a retired key is still there: %v", err)
	}
	if ts, err := h.st.TombstoneByPub(ctx, pub); err != nil || ts.WorkerID != w.ID {
		t.Fatalf("tombstone after the restore = %+v, %v; want Worker %s", ts, err, w.ID)
	}
}

// A connect without the feature (a Worker that is not retiring, or an older
// one) keeps the non-destructive not_enrolled and the Hub stores nothing.
func TestUnknownKeyWithoutTheRetireFeatureStaysNotEnrolled(t *testing.T) {
	h := newTestHub(t, nil)
	key := newKey(t)
	pub := key.Public()
	m := h.retireDial(t, key)
	if got := frameType(t, m); got != proto.TypeNotEnrolled {
		t.Fatalf("frame type = %q, want not_enrolled", got)
	}
	if _, err := h.st.TombstoneByPub(context.Background(), pub); !errors.Is(err, store.ErrWorkerNotFound) {
		t.Errorf("tombstone for an unknown key: %v", err)
	}
}

// retireLimiter refuses only the retirement of unknown keys.
type retireLimiter struct{}

func (retireLimiter) Allow(p ratelimit.Policy, _ netip.Addr, _ string) (bool, time.Duration) {
	return p != ratelimit.PolicyRetireUnknown, time.Minute
}

// The retirement of an unknown key is rate limited: a refused one is an
// error (the Worker repeats it later), never not_enrolled, and stores nothing.
func TestRetirementOfAnUnknownKeyIsRateLimited(t *testing.T) {
	h := newTestHub(t, func(o *ServiceOptions) { o.Limiter = retireLimiter{} })
	key := newKey(t)
	pub := key.Public()
	m := h.retireDial(t, key, proto.FeatureWorkerRetireV1)
	if got := frameType(t, m); got != proto.TypeError {
		t.Fatalf("frame type = %q, want error", got)
	}
	if _, err := h.st.TombstoneByPub(context.Background(), pub); !errors.Is(err, store.ErrWorkerNotFound) {
		t.Errorf("tombstone after a refused retirement: %v", err)
	}
}
