//go:build unix

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/version"
	"github.com/patrick-1984/ai-minion/internal/worker/localapi"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
	"github.com/patrick-1984/ai-minion/internal/worker/term/claude"
)

// localConn is one request on a local socket, read frame by frame.
type localConn struct {
	t    *testing.T
	conn net.Conn
}

func localRequest(t *testing.T, socket string, f localapi.RequestFrame) *localConn {
	t.Helper()
	conn, err := net.DialTimeout("unix", socket, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	f.Type = proto.TypeOpRequest
	if err := proto.WriteFrame(conn, proto.StreamFrameLimit, f); err != nil {
		t.Fatal(err)
	}
	return &localConn{t: t, conn: conn}
}

// next reads the next frame: its type and its data (progress), result or
// error code.
func (c *localConn) next() (string, json.RawMessage) {
	c.t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	raw, err := proto.ReadFrame(c.conn, proto.StreamFrameLimit)
	if err != nil {
		c.t.Fatal(err)
	}
	typ, _ := proto.FrameType(raw)
	switch typ {
	case proto.TypeOpProgress:
		var f localapi.ProgressFrame
		_ = json.Unmarshal(raw, &f)
		return typ, f.Data
	case proto.TypeOpResult:
		var f localapi.ResultFrame
		_ = json.Unmarshal(raw, &f)
		return typ, f.Result
	}
	var f proto.ErrorFrame
	_ = json.Unmarshal(raw, &f)
	return typ, json.RawMessage(`"` + string(f.Err().Code) + `"`)
}

// startClaudeWorker runs the registry of the Worker of a Claude app on a
// fresh state directory, without a Hub, and returns the runtime and the
// socket of the installation.
func startClaudeWorker(t *testing.T) (*Runtime, string) {
	t.Helper()
	return startClaudeWorkerLaunched(t, 0)
}

// startClaudeWorkerLaunched starts it as a process that started at launched
// does (ClaudeLaunchedEnv); 0 sets nothing.
func startClaudeWorkerLaunched(t *testing.T, launched int64) (*Runtime, string) {
	t.Helper()
	rt0, err := os.MkdirTemp("", "cw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rt0) })
	t.Setenv("XDG_RUNTIME_DIR", rt0)
	t.Setenv("TMPDIR", rt0)
	dir := filepath.Join(rt0, "state")
	if launched != 0 {
		t.Setenv(ClaudeLaunchedEnv, strconv.FormatInt(launched, 10))
	}
	rt := NewRuntime(NewClaudeRegistry(), Options{})
	s := Settings{
		WorkerCore: config.WorkerCore{StateDir: dir, Name: "pc-claude", Managed: config.ManagedHost{Claude: true}},
		Resolver:   &config.Resolver{Role: config.ScopeWorker, LookupEnv: func(string) (string, bool) { return "", false }},
		Logger:     slog.New(slog.NewTextHandler(&logBuf{}, nil)),
	}
	if err := rt.Start(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Stop(context.Background()) })
	sock, err := localapi.EndpointSocketPath(config.SystemPathEnv(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return rt, sock
}

func TestClaudeWorkerServesItsInstallationSocket(t *testing.T) {
	rt, sock := startClaudeWorker(t)
	if err := localapi.VerifySocket(sock); err != nil {
		t.Fatalf("installation socket: %v", err)
	}
	user, _ := localapi.SocketPath(config.SystemPathEnv())
	if _, err := os.Stat(user); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the per-user socket %s exists: %v", user, err)
	}
	ex, _ := Lookup[*Executor](rt)
	want := slices.Clone(ClaudeAppOps())
	slices.Sort(want)
	if got := ex.Ops(); !reflect.DeepEqual(got, want) {
		t.Fatalf("announced ops %v, want %v", got, want)
	}
	if _, ok := Lookup[term.SessionHost](rt); !ok {
		t.Fatal("no session host")
	}
	if h, _ := Lookup[term.SessionHost](rt); reflect.TypeOf(h) != reflect.TypeOf(&claude.Host{}) {
		t.Fatalf("session host %T", h)
	}
	st, _ := Lookup[*store.Store](rt)
	if sel, err := st.LoadShareContext(context.Background()); err != nil || !sel.Configured || sel.Mode != store.ShareAll {
		t.Fatalf("share selection %+v, %v: the connections must be shared", sel, err)
	}

	// Attach one connection: its session is listed while it stays attached.
	tok := strings.Repeat("d", claude.TokenLength)
	att := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalAttach, Args: mustJSON(t, AttachArgs{Token: tok, Version: version.Version})})
	typ, data := att.next()
	var reply AttachReply
	if typ != proto.TypeOpProgress || json.Unmarshal(data, &reply) != nil || !strings.HasPrefix(reply.Session, claude.SessionPrefix) || reply.Restart {
		t.Fatalf("attach: %s %s", typ, data)
	}
	raw, err := ex.Execute(context.Background(), Request{Op: ops.OpSessionsList, Actions: allActions, Args: json.RawMessage(`{}`)})
	var list ops.SessionsListResult
	if err != nil || json.Unmarshal(raw, &list) != nil || len(list.Sessions) != 1 || list.Sessions[0].Name != reply.Session ||
		list.Sessions[0].Pane == nil || list.Sessions[0].Pane.Kind != claude.Kind {
		t.Fatalf("sessions_list (as the Hub asks it): %s, %v", raw, err)
	}
	// Its own tools cannot list or read the app's connections: that would
	// skip the Hub's grant decision (drift v3 item 3).
	self := ex.policy.WorkerID()
	for _, rq := range []struct{ op, args string }{
		{ops.OpSessionsList, `{}`},
		{ops.OpSessionsList, `{"worker_id":"` + self + `"}`},
		{ops.OpSessionSnapshot, `{"target":{"session_name":"` + reply.Session + `"}}`},
		{ops.OpSessionCapture, `{"target":{"worker_id":"` + self + `","session_name":"` + reply.Session + `"}}`},
	} {
		if typ, data := localRequest(t, sock, localapi.RequestFrame{Op: rq.op, Args: json.RawMessage(rq.args), Pane: tok}).next(); typ != proto.TypeError || string(data) != `"`+string(proto.CodeUnsupportedOp)+`"` {
			t.Errorf("%s %s of the app's own connections: %s %s", rq.op, rq.args, typ, data)
		}
	}
	// The status names the Worker, and no other operation is served.
	typ, data = localRequest(t, sock, localapi.RequestFrame{Op: OpLocalStatus}).next()
	var status LiveStatusReply
	if typ != proto.TypeOpResult || json.Unmarshal(data, &status) != nil || status.Name != "pc-claude" {
		t.Fatalf("status: %s %s", typ, data)
	}
	for _, op := range []string{ops.OpPipeRead, ops.OpFileList, ops.OpSessionCreate, OpLocalPause, ops.OpShareSet} {
		if typ, data := localRequest(t, sock, localapi.RequestFrame{Op: op, Args: json.RawMessage(`{}`)}).next(); typ != proto.TypeError || string(data) != `"`+string(proto.CodeUnsupportedOp)+`"` {
			t.Errorf("%s: %s %s", op, typ, data)
		}
	}
	// Another Worker can only be reached through the Hub, which this one
	// does not have.
	if typ, data := localRequest(t, sock, localapi.RequestFrame{Op: ops.OpWorkersList, Args: json.RawMessage(`{}`), Pane: tok}).next(); typ != proto.TypeError || string(data) != `"`+string(proto.CodeWorkerOffline)+`"` {
		t.Errorf("workers_list without a Hub: %s %s", typ, data)
	}
	// A reviewed answer and a submitted multi-line prompt to another Worker
	// pass the feature check of the socket (the Hub checks them against the
	// target) and reach the forward, although the app Worker serves no write
	// itself (gate v3 finding 1). For its own sessions they stay refused.
	other := ops.NewUUIDv7()
	for _, rq := range []struct{ op, args string }{
		{ops.OpAnswer, `{"request_id":"` + ops.NewUUIDv7() + `","target":{"worker_id":"` + other + `","session_name":"x"},"choice":"1"}`},
		{ops.OpSendText, `{"request_id":"` + ops.NewUUIDv7() + `","target":{"worker_id":"` + other + `","session_name":"x"},"text":"a\nb","submit":true}`},
	} {
		wire := localapi.QualifiedOp(rq.op, ops.LocalRequiredFeatures(rq.op, json.RawMessage(rq.args)))
		if wire == rq.op {
			t.Fatalf("%s needs no feature", rq.op)
		}
		if typ, data := localRequest(t, sock, localapi.RequestFrame{Op: wire, Args: json.RawMessage(rq.args), Pane: tok}).next(); typ != proto.TypeError || string(data) != `"`+string(proto.CodeWorkerOffline)+`"` {
			t.Errorf("%s to another Worker: %s %s", wire, typ, data)
		}
		own := strings.Replace(rq.args, `"worker_id":"`+other+`",`, "", 1)
		wire = localapi.QualifiedOp(rq.op, ops.LocalRequiredFeatures(rq.op, json.RawMessage(own)))
		if typ, data := localRequest(t, sock, localapi.RequestFrame{Op: wire, Args: json.RawMessage(own), Pane: tok}).next(); typ != proto.TypeError || string(data) != `"`+string(proto.CodeUnsupportedOp)+`"` {
			t.Errorf("%s to its own session: %s %s", wire, typ, data)
		}
	}

	// The session ends with the connection.
	_ = att.conn.Close()
	app, _ := Lookup[*claude.Host](rt)
	eventually(t, func() bool { return app.Attached() == 0 })
}

// A process with another Hub address makes the Worker stop, so that the
// process starts it again with its address.
func TestClaudeWorkerStopsForAnotherHubAddress(t *testing.T) {
	rt, sock := startClaudeWorker(t)
	c := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalAttach, Args: mustJSON(t, AttachArgs{
		Token: strings.Repeat("e", claude.TokenLength), Version: version.Version, Hub: "https://hub.example", Started: 1,
	})})
	typ, data := c.next()
	var reply AttachReply
	if typ != proto.TypeOpProgress || json.Unmarshal(data, &reply) != nil || !reply.Restart || reply.Reason != "Hub address" {
		t.Fatalf("attach with another Hub: %s %s", typ, data)
	}
	select {
	case <-rt.stopReq:
	case <-time.After(5 * time.Second):
		t.Fatal("the Worker did not ask to stop")
	}
}

// Processes with different Hub addresses do not restart the Worker for each
// other in turn: one that started before the attached ones is told that
// newer settings apply and the Worker keeps running; one that started after
// them takes the Worker over, and the attached ones are told (gate v3
// finding 3).
func TestClaudeWorkerTakeoverByTheLatestProcess(t *testing.T) {
	rt, sock := startClaudeWorker(t)
	attached := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalAttach, Args: mustJSON(t, AttachArgs{
		Token: strings.Repeat("a", claude.TokenLength), Version: version.Version, Started: 100,
	})})
	var reply AttachReply
	if typ, data := attached.next(); typ != proto.TypeOpProgress || json.Unmarshal(data, &reply) != nil || reply.Session == "" {
		t.Fatalf("attach: %s %s", typ, data)
	}
	for _, started := range []int64{0, 50, 100} {
		old := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalAttach, Args: mustJSON(t, AttachArgs{
			Token: strings.Repeat("b", claude.TokenLength), Version: version.Version, Hub: "https://old.example", Started: started,
		})})
		reply = AttachReply{}
		if typ, data := old.next(); typ != proto.TypeOpProgress || json.Unmarshal(data, &reply) != nil || !reply.Superseded || reply.Restart {
			t.Fatalf("an older process (started %d) with another Hub: %s %s", started, typ, data)
		}
	}
	select {
	case <-rt.stopReq:
		t.Fatal("an older process made the Worker stop")
	case <-time.After(300 * time.Millisecond):
	}
	newer := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalAttach, Args: mustJSON(t, AttachArgs{
		Token: strings.Repeat("c", claude.TokenLength), Version: version.Version, Hub: "https://new.example", Started: 200,
	})})
	reply = AttachReply{}
	if typ, data := newer.next(); typ != proto.TypeOpProgress || json.Unmarshal(data, &reply) != nil || !reply.Restart {
		t.Fatalf("a newer process with another Hub: %s %s", typ, data)
	}
	reply = AttachReply{}
	if typ, data := attached.next(); typ != proto.TypeOpProgress || json.Unmarshal(data, &reply) != nil || !reply.Superseded {
		t.Fatalf("the attached process was not told: %s %s", typ, data)
	}
	select {
	case <-rt.stopReq:
	case <-time.After(5 * time.Second):
		t.Fatal("the Worker did not ask to stop")
	}
}

// The Worker of a Claude app with a Hub address registers (epic E2) instead
// of pairing, also without the record of a registration that waits: it never
// shows a pairing code, and its registration is in the local status.
func TestClaudeWorkerRegistersInsteadOfPairing(t *testing.T) {
	dir, err := os.MkdirTemp("", "cp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	r := NewRegistry()
	if err := r.Register(ModuleCore, OrderCore, defaultCoreDeps().start); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(ModuleConnector, OrderConnector, connectorDeps{dialer: &scriptDialer{}}.start); err != nil {
		t.Fatal(err)
	}
	deps := defaultLocalAPIDeps()
	sock := filepath.Join(dir, "ep.sock")
	deps.endpointPath = func(string) (string, error) { return sock, nil }
	if err := r.Register(ModuleLocalAPI, OrderLocalAPI, deps.start); err != nil {
		t.Fatal(err)
	}
	out, logs := &syncBuf{}, &logBuf{}
	env := map[string]string{"MINION_SERVER": "https://127.0.0.1:9"}
	rt := NewRuntime(r, Options{})
	if err := rt.Start(context.Background(), Settings{
		WorkerCore: config.WorkerCore{StateDir: filepath.Join(dir, "state"), Name: "pc-claude", Managed: config.ManagedHost{Claude: true}},
		Resolver:   &config.Resolver{Role: config.ScopeWorker, LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }},
		Out:        out,
		Logger:     slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Stop(context.Background()) })

	eventually(t, func() bool { return strings.Contains(logs.String(), "waits for its registration") })
	if _, ok := Lookup[*RegistrationStatus](rt); !ok {
		t.Fatal("no registration status")
	}
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(out.String(), "pairing code") || strings.Contains(logs.String(), "pairing code") {
		t.Fatal("a pairing code was shown")
	}
	typ, data := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalStatus}).next()
	var status LiveStatusReply
	if typ != proto.TypeOpResult || json.Unmarshal(data, &status) != nil {
		t.Fatalf("status: %s %s", typ, data)
	}
}

// A process that started before the one that started the Worker, with
// another Hub address, is told that newer settings apply even when it is the
// first to attach; one that started later takes the Worker over.
func TestClaudeWorkerTakeoverAgainstItsLauncher(t *testing.T) {
	rt, sock := startClaudeWorkerLaunched(t, 1000)
	old := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalAttach, Args: mustJSON(t, AttachArgs{
		Token: strings.Repeat("b", claude.TokenLength), Version: version.Version, Hub: "https://old.example", Started: 999,
	})})
	var reply AttachReply
	if typ, data := old.next(); typ != proto.TypeOpProgress || json.Unmarshal(data, &reply) != nil || !reply.Superseded || reply.Restart {
		t.Fatalf("an older process attaching first: %s %s", typ, data)
	}
	select {
	case <-rt.stopReq:
		t.Fatal("an older process made the Worker stop")
	case <-time.After(300 * time.Millisecond):
	}
	newer := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalAttach, Args: mustJSON(t, AttachArgs{
		Token: strings.Repeat("c", claude.TokenLength), Version: version.Version, Hub: "https://new.example", Started: 1001,
	})})
	reply = AttachReply{}
	if typ, data := newer.next(); typ != proto.TypeOpProgress || json.Unmarshal(data, &reply) != nil || !reply.Restart {
		t.Fatalf("a newer process: %s %s", typ, data)
	}
}

// An older build never restarts a newer Worker, also when it started later
// with another Hub address: it would start the Worker again with its older
// program. It still attaches with the same Hub address. A newer build with
// another Hub address takes the Worker over also when it started earlier
// (v0.28.1 final review finding 5).
func TestClaudeWorkerTakeoverOrdersBuildsFirst(t *testing.T) {
	old := version.Version
	version.Version = "v0.33.0"
	t.Cleanup(func() { version.Version = old })
	rt, sock := startClaudeWorkerLaunched(t, 1000)
	same := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalAttach, Args: mustJSON(t, AttachArgs{
		Token: strings.Repeat("a", claude.TokenLength), Version: "v0.32.0", Started: 900,
	})})
	var reply AttachReply
	if typ, data := same.next(); typ != proto.TypeOpProgress || json.Unmarshal(data, &reply) != nil || reply.Session == "" {
		t.Fatalf("an older build with the same Hub: %s %s", typ, data)
	}
	older := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalAttach, Args: mustJSON(t, AttachArgs{
		Token: strings.Repeat("b", claude.TokenLength), Version: "v0.32.0", Hub: "https://other.example", Started: 5000,
	})})
	reply = AttachReply{}
	if typ, data := older.next(); typ != proto.TypeOpProgress || json.Unmarshal(data, &reply) != nil || !reply.Superseded || reply.Restart {
		t.Fatalf("an older build that started later with another Hub: %s %s", typ, data)
	}
	select {
	case <-rt.stopReq:
		t.Fatal("an older build made the Worker stop")
	case <-time.After(300 * time.Millisecond):
	}
	newer := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalAttach, Args: mustJSON(t, AttachArgs{
		Token: strings.Repeat("c", claude.TokenLength), Version: "v0.34.0", Hub: "https://new.example", Started: 10,
	})})
	reply = AttachReply{}
	if typ, data := newer.next(); typ != proto.TypeOpProgress || json.Unmarshal(data, &reply) != nil || !reply.Restart {
		t.Fatalf("a newer build that started earlier with another Hub: %s %s", typ, data)
	}
}

// The Worker of a Claude app shows who can access it on its installation's
// socket (read only), as every Worker does on its own (v031 gate
// integration finding 5).
func TestClaudeWorkerServesItsAccessMap(t *testing.T) {
	_, sock := startClaudeWorker(t)
	typ, data := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalAccess}).next()
	var reply AccessReply
	if typ != proto.TypeOpResult || json.Unmarshal(data, &reply) != nil || reply.StateDir == "" {
		t.Fatalf("access: %s %s", typ, data)
	}
}

// Attachments never take every connection of the local socket: past
// claudeMaxAttached one more is refused, and status still answers (v0.28.1
// final review finding 7).
func TestClaudeWorkerKeepsSocketConnectionsForRequests(t *testing.T) {
	_, sock := startClaudeWorker(t)
	for i := range claudeMaxAttached {
		c := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalAttach, Args: mustJSON(t, AttachArgs{
			Token: fmt.Sprintf("%032x", i+1), Version: version.Version,
		})})
		if typ, data := c.next(); typ != proto.TypeOpProgress {
			t.Fatalf("attach %d: %s %s", i, typ, data)
		}
	}
	extra := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalAttach, Args: mustJSON(t, AttachArgs{
		Token: strings.Repeat("f", claude.TokenLength), Version: version.Version,
	})})
	if typ, data := extra.next(); typ == proto.TypeOpProgress || !strings.Contains(string(data), string(proto.CodeBusy)) {
		t.Fatalf("an attachment past the limit: %s %s", typ, data)
	}
	if typ, data := localRequest(t, sock, localapi.RequestFrame{Op: OpLocalStatus}).next(); typ != proto.TypeOpResult {
		t.Fatalf("status at the limit: %s %s", typ, data)
	}
}
