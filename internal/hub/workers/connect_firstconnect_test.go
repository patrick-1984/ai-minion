package workers

import (
	"context"
	"errors"
	"testing"
	"time"
)

// markRepo wraps the repository of the handler so that a test can inject the
// persistence of the first connect.
type markRepo struct {
	Repository
	mark func(ctx context.Context, workerID string, at int64) (bool, error)
}

func (m markRepo) MarkFirstConnected(ctx context.Context, workerID string, at int64) (bool, error) {
	return m.mark(ctx, workerID, at)
}

// The first connect is persisted as part of the admission: when the write
// fails the connection is closed and the Worker is never published.
func TestAFailedFirstConnectRecordClosesTheConnectionAndNeverPublishesTheWorker(t *testing.T) {
	h := newTestHub(t, nil)
	key := newKey(t)
	w := h.enrol(key, "o", "pi")
	h.svc.handler.cfg.Repository = markRepo{Repository: h.svc.handler.cfg.Repository,
		mark: func(context.Context, string, int64) (bool, error) { return false, errors.New("disk full") }}
	_, s := connectWelcomed(t, h, key)
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the connection stayed open without a recorded first connect")
	}
	if h.svc.Registry().IsOnline(w.ID) {
		t.Error("the Worker was published although the first connect was not recorded")
	}
	cur, _ := h.st.WorkerByID(context.Background(), w.ID)
	if cur.FirstConnectedAt != 0 {
		t.Errorf("first_connected_at = %d", cur.FirstConnectedAt)
	}
}

// The Worker is not online until the first connect is persisted.
func TestTheWorkerIsPublishedOnlyAfterTheFirstConnectIsPersisted(t *testing.T) {
	h := newTestHub(t, nil)
	key := newKey(t)
	w := h.enrol(key, "o", "pi")
	st := h.st
	entered, release := make(chan struct{}), make(chan struct{})
	h.svc.handler.cfg.Repository = markRepo{Repository: h.svc.handler.cfg.Repository,
		mark: func(ctx context.Context, id string, at int64) (bool, error) {
			close(entered)
			<-release
			return st.MarkFirstConnected(ctx, id, at)
		}}
	connectWelcomed(t, h, key)
	<-entered
	if h.svc.Registry().IsOnline(w.ID) {
		t.Fatal("the Worker was online before its first connect was persisted")
	}
	close(release)
	eventually(t, "the Worker to be online", func() bool { return h.svc.Registry().IsOnline(w.ID) })
	cur, _ := st.WorkerByID(context.Background(), w.ID)
	if cur.FirstConnectedAt == 0 {
		t.Fatal("online without a recorded first connect")
	}
}
