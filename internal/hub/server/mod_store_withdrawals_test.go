package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubstore"
)

// The Hub applies the withdrawal list when it starts, before any endpoint
// opens: a list that a restore with an older command left unapplied removes
// the Worker it names, whose row the restored database still has.
func TestWithdrawalsApplyAtHubStart(t *testing.T) {
	ctx := context.Background()
	dir := hubstore.Dir(t)
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	w := store.WorkerRow{ID: store.NewID(), Pub: bytes.Repeat([]byte{7}, 32), Name: "pi", OwnerID: "u1", Kind: store.WorkerKindPrivate, CreatedAt: 1}
	if err := s.InsertWorker(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	line, err := json.Marshal(store.Withdrawal{Kind: store.WithdrawalWorkerRemoved, ID: w.ID, WorkerPub: w.Pub, At: ops.Timestamp(time.UnixMilli(5000))})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, store.WithdrawalsFile), append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	var st *store.Store
	reg := registryWith(t, true, nil)
	err = reg.Register("grab", 60, func(_ context.Context, env *Env) error {
		var err error
		st, err = Require[*store.Store](env)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	h := startHub(t, &Config{DataDir: dir, TLSOff: true, PublicURL: "http://hub.example"}, reg)
	if _, err := st.WorkerByID(ctx, w.ID); !errors.Is(err, store.ErrWorkerNotFound) {
		t.Errorf("the removed Worker has a row: %v", err)
	}
	if ts, err := st.TombstoneByPub(ctx, w.Pub); err != nil || ts.RemovedAt != 5000 {
		t.Errorf("tombstone = %+v, %v", ts, err)
	}
	if !strings.Contains(h.logs.String(), "withdrawal list applied") {
		t.Errorf("the start did not log the list:\n%s", h.logs)
	}
}
