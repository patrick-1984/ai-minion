//go:build e2e

package e2e

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	wagent "github.com/patrick-1984/ai-minion/internal/worker/agent"
	wstore "github.com/patrick-1984/ai-minion/internal/worker/store"
)

// TestCompatE4 holds the rows of the compatibility table for epic E4 (access
// map; G11), against the real Hub endpoint and the real Worker connector and
// op server of this release:
//
//   - a Worker of this release at a Hub of this release gets the signed map
//     after its welcome, is routed to once it acknowledged it, and decides by
//     it beside the Hub: a request for a person its map does not list is
//     refused by the Worker;
//   - a v0.26.0 Worker (a hello without policy.map, as the thin clients send
//     it too) gets a welcome without the member enforcement and no map, and
//     the Hub routes to it at once: the Hub alone decides;
//   - a Worker of this release at a Hub older than E4 is in the legacy model;
//     after the Hub's upgrade it is in map enforcement, and after the Hub was
//     rolled back it is in the legacy model again and holds no map;
//   - at a later Hub that states an enforcement value other than map, the
//     Worker ends every connection with an error that names the value and
//     takes no work.
func TestCompatE4(t *testing.T) {
	ctx := context.Background()

	t.Run("a Worker of this release at a Hub of this release decides by the signed map", func(t *testing.T) {
		h := newConnHub(t)
		seedOwner(t, h)
		w := startE4Worker(t, h.url(), h.pin(), proto.FeaturePolicyMap)
		row := h.enrol(w.key.Public(), "build-box")
		serial := w.waitMap(t, h, row.ID)
		if typ, code := hubAsk(t, h.service(), row.ID, "owner-1"); typ != proto.TypeOpResult {
			t.Fatalf("the owner's request: %s %s", typ, code)
		}
		ran := w.ran.Load()
		if typ, code := hubAsk(t, h.service(), row.ID, "mallory"); typ != proto.TypeError || code != proto.CodeForbidden || w.ran.Load() != ran {
			t.Fatalf("a request for a person the map does not list: %s %s (executed %d)", typ, code, w.ran.Load()-ran)
		}
		snap, err := h.service().Identity().Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		rows, err := w.st.ListPolicyLog(ctx, 0)
		if err != nil || len(rows) == 0 {
			t.Fatalf("policy log: %v, %v", rows, err)
		}
		if r := rows[0]; r.Verdict != wstore.PolicyApplied || r.Serial != serial || r.CertSerial != snap.Cert.Serial || len(r.Sig) == 0 {
			t.Fatalf("newest log row = %+v, want the applied map %d signed under certificate %d", r, serial, snap.Cert.Serial)
		}
	})

	t.Run("a write routed by the production Router reaches a Worker in map enforcement", func(t *testing.T) {
		h := newConnHub(t)
		seedOwner(t, h)
		w := startE4Worker(t, h.url(), h.pin(), proto.FeaturePolicyMap)
		row := h.enrol(w.key.Public(), "build-box")
		w.waitMap(t, h, row.ID)
		dir := storeDirectory{workers.StoreDirectory{Store: h.st}}
		rt, err := workers.NewRouter(workers.RouterConfig{
			Backend: workers.RegistryBackend(h.service().Registry()), Directory: dir, Authz: authz.New(userLookup{}, dir),
		})
		if err != nil {
			t.Fatal(err)
		}
		ran := w.ran.Load()
		res, err := rt.Call(ctx, workers.CallRequest{Principal: authz.NewSessionPrincipal("owner-1"), Op: ops.OpSendText,
			WorkerID: row.ID, Session: "work", Args: ops.SendTextArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()},
				Target: ops.Target{WorkerID: row.ID, SessionName: "work"}, Text: "hi"}})
		if err != nil {
			t.Fatalf("send_text through the Router: %v", err)
		}
		if wr, ok := res.(ops.WriteResult); !ok || wr.Outcome != ops.OutcomeDelivered || w.ran.Load() != ran+1 {
			t.Fatalf("send_text: %#v, executed %d", res, w.ran.Load()-ran)
		}
		if mode, m := w.conn.AccessMap(); mode != wagent.AccessMapEnforced || m == nil {
			t.Fatalf("the Worker decided without a map: %s", mode)
		}
	})

	t.Run("a v0.26.0 Worker at a Hub of this release gets no map and the Hub alone decides", func(t *testing.T) {
		h := newConnHub(t)
		seedOwner(t, h)
		wk := newWorkerKey(t)
		row := h.enrol(wk.Public(), "old")
		dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		conn, err := transport.Dial(dctx, h.url())
		if err != nil {
			t.Fatal(err)
		}
		res, err := transport.WorkerHandshake(conn, transport.WorkerConfig{
			Key: wk, Name: "old", Mode: transport.ModeConnect, Pin: h.pin(), Ops: []string{ops.OpSessionsList}, Timeout: 10 * time.Second,
		})
		if err != nil {
			t.Fatalf("connect handshake: %v", err)
		}
		typ, body := readFrame(t, res.Channel)
		var members map[string]json.RawMessage
		if err := json.Unmarshal(body, &members); err != nil || typ != proto.TypeWelcome {
			t.Fatalf("connect answer = %s %s", typ, body)
		}
		if _, ok := members["enforcement"]; ok {
			t.Fatalf("the welcome of a Worker without policy.map states an enforcement model: %s", body)
		}
		sess, err := transport.NewSession(res.Channel, transport.RoleWorker, transport.SessionOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sess.Close() })
		eventually(t, "the old Worker to be online", func() bool { return h.service().Registry().IsOnline(row.ID) })

		// The Hub routes at once: no map is sent, none is waited for.
		st, err := h.service().Registry().OpenOp(dctx, row.ID, ops.OpSessionsList)
		if err != nil {
			t.Fatalf("an op to the old Worker: %v", err)
		}
		defer st.Reset()
		if err := st.WriteFrame(opRequestOf("owner-1")); err != nil {
			t.Fatal(err)
		}
		for {
			in, err := sess.Accept(dctx)
			if err != nil {
				t.Fatalf("no request reached the old Worker: %v", err)
			}
			_ = in.SetReadDeadline(time.Now().Add(10 * time.Second))
			first, err := in.ReadFrame()
			in.Reset()
			if err != nil {
				t.Fatal(err)
			}
			kind, _ := proto.FrameType(first)
			if kind == proto.TypePolicyMap {
				t.Fatalf("the old Worker got a map: %s", first)
			}
			if kind == proto.TypeOpRequest {
				break
			}
		}
		if _, ok := h.service().Registry().AckedMap(row.ID); ok {
			t.Fatal("the Hub records an acknowledged map of the old Worker")
		}
	})

	t.Run("a Worker of this release at a Hub older than E4, after its upgrade and after its rollback", func(t *testing.T) {
		h := newConnHub(t)
		seedOwner(t, h)
		h.restartAs(true)
		w := startE4Worker(t, h.url(), h.pin(), proto.FeaturePolicyMap)
		row := h.enrol(w.key.Public(), "build-box")
		legacy := func(what string) {
			t.Helper()
			eventually(t, what, func() bool {
				mode, m := w.conn.AccessMap()
				return mode == wagent.AccessLegacy && m == nil && h.service().Registry().IsOnline(row.ID)
			})
			// The Hub decides alone: the Worker serves what it relays, also
			// for a person no map lists.
			for _, user := range []string{"owner-1", "mallory"} {
				if typ, code := hubAsk(t, h.service(), row.ID, user); typ != proto.TypeOpResult {
					t.Fatalf("%s: the request of %s: %s %s", what, user, typ, code)
				}
			}
			if _, ok := h.service().Registry().AckedMap(row.ID); ok {
				t.Fatalf("%s: the Hub records an acknowledged map", what)
			}
		}
		legacy("the legacy model at a Hub older than E4")

		h.restartAs(false)
		w.waitMap(t, h, row.ID)
		if typ, code := hubAsk(t, h.service(), row.ID, "mallory"); typ != proto.TypeError || code != proto.CodeForbidden {
			t.Fatalf("after the upgrade, a request for a person the map does not list: %s %s", typ, code)
		}

		h.restartAs(true)
		legacy("the legacy model after the Hub was rolled back")
	})

	t.Run("at a later Hub that states another enforcement value the Worker takes no work", func(t *testing.T) {
		h := newConnHub(t)
		w := startE4Worker(t, startLaterHub(t, h, "signed_calls"), h.pin(), proto.FeaturePolicyMap)
		eventually(t, "the Worker to end the connections and name the value", func() bool {
			st := w.conn.Status()
			return st.Attempts >= 2 && strings.Contains(st.LastError, `"signed_calls"`)
		})
		if st := w.conn.Status(); st.State == wagent.ConnConnected || w.links.Load() != 0 {
			t.Fatalf("state %s, connections served %d", st.State, w.links.Load())
		}
		if e, ok, err := w.enr.Load(ctx); err != nil || !ok || e.WorkerID != "" {
			t.Fatalf("the welcome was applied: %+v %v %v", e, ok, err)
		}
	})
}

// seedOwner adds owner-1, the owner that connHub.enrol gives a Worker, as an
// active user.
func seedOwner(t *testing.T, h *connHub) {
	t.Helper()
	for _, q := range []string{
		`INSERT INTO users (id, username, active, created_at, updated_at) VALUES ('owner-1', 'alice', 1, 1, 1)`,
		`INSERT INTO user_roles (user_id, role, source) VALUES ('owner-1', 'user', 'local')`,
	} {
		if _, err := h.st.DB().ExecContext(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
}

// restartAs restarts the Hub on its address and data directory, as a Hub
// older than E4 or as one of this release.
func (h *connHub) restartAs(beforeE4 bool) {
	h.t.Helper()
	h.stop()
	h.mu.Lock()
	addr := h.addr
	h.mu.Unlock()
	h.beforeE4 = beforeE4
	h.start(addr)
}

// e4Worker is a Worker of this release as its connector and op server
// modules wire it: the connector announces the given features, applies the
// Hub's access maps that the op server hands it and logs them in the Worker
// store, and the op server decides the Hub's requests by them. Its executor
// answers sessions_list with no session.
type e4Worker struct {
	conn  *wagent.Connector
	enr   *wagent.Enrollments
	st    *wstore.Store
	key   *identity.Key
	links atomic.Int32 // connections that were served
	ran   atomic.Int32 // requests the executor ran
}

func startE4Worker(t *testing.T, hubURL string, pin identity.Pin, features ...string) *e4Worker {
	t.Helper()
	dir := t.TempDir()
	st, err := wstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	w := &e4Worker{st: st, enr: wagent.NewEnrollments(st, dir)}
	if w.key, err = w.enr.LoadOrCreateKey(); err != nil {
		t.Fatal(err)
	}
	if err := w.enr.Commit(context.Background(), wagent.Enrollment{Pin: pin}); err != nil {
		t.Fatal(err)
	}
	policy := wagent.NewPolicy(st)
	w.conn, err = wagent.NewConnector(wagent.ConnectorConfig{
		HubURL:     hubURL,
		Name:       "build-box",
		Ops:        func() []string { return []string{ops.OpSessionsList, ops.OpSendText} },
		Features:   func() []string { return slices.Clone(features) },
		Key:        w.enr.LoadKey,
		Enrollment: w.enr,
		Policy:     policy,
		PolicyLog:  st,
		Dialer:     wagent.NewHubDialer(),
		Backoff:    &transport.Backoff{Initial: 5 * time.Millisecond, Max: 40 * time.Millisecond},
		IdlePoll:   20 * time.Millisecond,
		Logger:     slog.New(slog.NewTextHandler(&syncLog{}, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := wagent.NewOpServer(wagent.OpServerConfig{Executor: w, Policy: policy, Maps: w.conn})
	if err != nil {
		t.Fatal(err)
	}
	w.conn.OnLink("op-server", srv.Serve)
	w.conn.OnLink("count", func(*wagent.Link) { w.links.Add(1) })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); w.conn.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("the connector did not stop")
		}
		if err := srv.Stop(context.Background()); err != nil {
			t.Errorf("stop the op server: %v", err)
		}
	})
	return w
}

// Execute answers sessions_list with no session and send_text as delivered.
// (The op server decides each request by the access map before it.)
func (w *e4Worker) Execute(_ context.Context, rq wagent.Request) (json.RawMessage, error) {
	w.ran.Add(1)
	if rq.Op == ops.OpSendText {
		return json.Marshal(ops.WriteResult{Outcome: ops.OutcomeDelivered})
	}
	return json.Marshal(ops.SessionsListResult{Sessions: []ops.SessionInfo{}})
}

// waitMap waits until the Worker holds the access map that its connection
// acknowledged at the Hub, and returns its serial.
func (w *e4Worker) waitMap(t *testing.T, h *connHub, workerID string) uint64 {
	t.Helper()
	var serial uint64
	eventually(t, "the Worker to hold the map it acknowledged", func() bool {
		acked, ok := h.service().Registry().AckedMap(workerID)
		mode, m := w.conn.AccessMap()
		if !ok || mode != wagent.AccessMapEnforced || m == nil || m.Serial != acked {
			return false
		}
		serial = acked
		return slices.ContainsFunc(m.Users, func(u policymap.User) bool { return u.UserID == "owner-1" })
	})
	return serial
}

// opRequestOf is sessions_list with read, as the Hub relays it for the person
// userID.
func opRequestOf(userID string) map[string]any {
	return map[string]any{"type": proto.TypeOpRequest, "op": ops.OpSessionsList, "actions": []ops.Action{ops.ActionRead},
		"origin": proto.Origin{Kind: proto.OriginUser, UserID: userID}}
}

// hubAsk sends sessions_list for the person userID on an op stream of the Hub
// and returns the type of the answer and, for an error, its code. A person who
// is not in the Worker's map plays a Hub that relays what its own rules do not
// allow.
func hubAsk(t *testing.T, svc *workers.Service, workerID, userID string) (string, proto.Code) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	st, err := svc.Registry().OpenOp(ctx, workerID, ops.OpSessionsList)
	if err != nil {
		t.Fatalf("open an op stream: %v", err)
	}
	defer func() { _ = st.Close() }()
	if err := st.WriteFrame(opRequestOf(userID)); err != nil {
		t.Fatal(err)
	}
	_ = st.SetReadDeadline(time.Now().Add(10 * time.Second))
	body, err := st.ReadFrame()
	if err != nil {
		t.Fatalf("reading the answer: %v", err)
	}
	typ, _ := proto.FrameType(body)
	if typ != proto.TypeError {
		return typ, ""
	}
	var e proto.ErrorFrame
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatal(err)
	}
	return typ, e.Code
}

// startLaterHub serves the connect endpoint of a Hub later than this release,
// which states an enforcement model this release does not know: the real
// handshake with the identity of the e2e Hub h, then the welcome of this
// release with the member enforcement set to value. It returns its address.
func startLaterHub(t *testing.T, h *connHub, value string) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+transport.ConnectPath, func(rw http.ResponseWriter, r *http.Request) {
		snap, err := h.service().Identity().Snapshot()
		if err != nil {
			http.Error(rw, err.Error(), http.StatusServiceUnavailable)
			return
		}
		conn, err := transport.Accept(rw, r)
		if err != nil {
			return
		}
		res, err := transport.HubHandshake(conn, transport.HubConfig{Key: snap.OpKey, Cert: snap.Cert, Timeout: 10 * time.Second})
		if err != nil {
			return
		}
		defer func() { _ = res.Channel.Close() }()
		if err := proto.WriteFrame(res.Channel, proto.StreamFrameLimit, workers.Welcome{
			Type: proto.TypeWelcome, WorkerID: store.NewID(), Name: res.Worker.Name, Owner: "alice", OwnerID: "owner-1",
			Kind: store.WorkerKindPrivate, Enforcement: value, Range: proto.SupportedRange(proto.Current),
		}); err != nil {
			return
		}
		// Hold the connection until the Worker ends it.
		_ = res.Channel.SetReadDeadline(time.Now().Add(30 * time.Second))
		_, _ = proto.ReadFrame(res.Channel, proto.StreamFrameLimit)
	})
	srv := httptest.NewUnstartedServer(mux)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{h.cert}, MinVersion: tls.VersionTLS13}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.URL
}
