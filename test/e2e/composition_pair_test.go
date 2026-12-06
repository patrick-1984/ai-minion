//go:build e2e

package e2e

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	wagent "github.com/patrick-1984/ai-minion/internal/worker/agent"
	wstore "github.com/patrick-1984/ai-minion/internal/worker/store"
)

// The Worker state of the composition cases: a state directory on disk that
// the production connector runs on. The composition cases of the pairing code
// (Story 9.4) went with the pairing code (epic E6).

// compWorkerState is one Worker state directory that can be closed and opened
// again, as a process restart does.
type compWorkerState struct {
	t   *testing.T
	dir string
	st  *wstore.Store
	enr *wagent.Enrollments
}

func newCompWorkerState(t *testing.T) *compWorkerState {
	t.Helper()
	w := &compWorkerState{t: t, dir: t.TempDir()}
	w.open()
	t.Cleanup(w.close)
	return w
}

func (w *compWorkerState) open() {
	w.t.Helper()
	st, err := wstore.Open(w.dir)
	if err != nil {
		w.t.Fatal(err)
	}
	w.st, w.enr = st, wagent.NewEnrollments(st, w.dir)
}

func (w *compWorkerState) close() {
	if w.st != nil {
		_ = w.st.Close()
		w.st = nil
	}
}

func fastBackoff() *transport.Backoff {
	return &transport.Backoff{Initial: 5 * time.Millisecond, Max: 40 * time.Millisecond}
}

// connect runs the production connector on the state with the given protocol
// range (zero: the build's) and returns it with its stop function.
func (w *compWorkerState) connect(h *connHub, protocols proto.Range) (*wagent.Connector, *syncLog, func()) {
	w.t.Helper()
	logs := &syncLog{}
	conn, err := wagent.NewConnector(wagent.ConnectorConfig{
		HubURL: h.url(), Name: "pi", Ops: func() []string { return []string{"sessions_list"} },
		Key: w.enr.LoadKey, Enrollment: w.enr, Policy: wagent.NewPolicy(w.st), Dialer: wagent.NewHubDialer(),
		Backoff: fastBackoff(), IdlePoll: 20 * time.Millisecond, Protocols: protocols,
		Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		w.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); conn.Run(ctx) }()
	var once atomic.Bool
	stop := func() {
		if once.Swap(true) {
			return
		}
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			w.t.Error("the connector did not stop")
		}
	}
	w.t.Cleanup(stop)
	return conn, logs, stop
}
