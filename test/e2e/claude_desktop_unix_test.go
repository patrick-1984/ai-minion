//go:build e2e && unix

package e2e

// A136: the Minion app plugin of the Claude desktop app, end to end. The real
// binary runs "minion mcp --allow-writes" with the environment the
// extension's manifest gives it (MINION_MANAGED_HOST=claude, the state folder
// of the installation, the Hub address); it starts the app's Worker ("minion
// worker run", detached) by itself, against a real Hub. The MCP client speaks
// for the Claude app.

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/localapi"
	wstore "github.com/patrick-1984/ai-minion/internal/worker/store"
)

// appInstall is one installation of the extension: its state folder and the
// environment the app gives its server.
type appInstall struct {
	t     *testing.T
	state string
	rt    string
	env   []string
}

func newAppInstall(t *testing.T, ph *shareHub) *appInstall {
	t.Helper()
	rt, err := os.MkdirTemp("", "ca") // short: unix socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rt) })
	return newAppInstallIn(t, ph, rt, filepath.Join(rt, "home"))
}

// newAppInstallIn is an installation of the OS user whose runtime directory
// is rt and whose home is home.
func newAppInstallIn(t *testing.T, ph *shareHub, rt, home string) *appInstall {
	t.Helper()
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	a := &appInstall{t: t, rt: rt, state: filepath.Join(home, ".minion-claude-app")}
	a.env = []string{"PATH=" + workerPath(t), "HOME=" + home, "XDG_RUNTIME_DIR=" + rt, "TMPDIR=" + rt,
		"XDG_STATE_HOME=" + filepath.Join(home, "state"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"),
		"MINION_MANAGED_HOST=claude", "MINION_STATE_DIR=" + a.state, "MINION_SERVER=https://" + ph.addr}
	// The detached Worker outlives the server processes by a minute: stop it.
	t.Cleanup(func() { a.stopWorker() })
	return a
}

// socket is the control socket of the installation.
func (a *appInstall) socket() string {
	env := config.SystemPathEnv()
	env.Getenv = func(k string) string {
		if k == "XDG_RUNTIME_DIR" {
			return a.rt
		}
		return ""
	}
	env.TempDir = func() string { return a.rt }
	p, err := localapi.EndpointSocketPath(env, a.state)
	if err != nil {
		a.t.Fatal(err)
	}
	return p
}

func (a *appInstall) stopWorker() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = client.Local(client.WithSocketPath(a.socket())).Call(ctx, agent.OpLocalStop, nil)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(a.socket()); os.IsNotExist(err) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// enroll writes the pairing of an already admitted app Worker (named name,
// owned by ownerID) into the state folder, as a finished pairing leaves it.
func (a *appInstall) enroll(ph *shareHub, ownerID, name string) string {
	a.t.Helper()
	st, err := wstore.Open(a.state)
	if err != nil {
		a.t.Fatal(err)
	}
	enr := agent.NewEnrollments(st, a.state)
	key, err := enr.LoadOrCreateKey()
	if err != nil {
		a.t.Fatal(err)
	}
	if err := enr.Commit(context.Background(), agent.Enrollment{Pin: identity.Pin{Pub: ph.wsv.Identity().Public()}}); err != nil {
		a.t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		a.t.Fatal(err)
	}
	wid := store.NewID()
	if err := ph.st.InsertWorker(context.Background(), nil, store.WorkerRow{ID: wid, Pub: key.Public(), Name: name, OwnerID: ownerID,
		Kind: store.WorkerKindPrivate, CreatedAt: time.Now().UnixMilli()}); err != nil {
		a.t.Fatal(err)
	}
	return wid
}

// appServer is one server process of the extension, as the Claude app runs
// it, with an MCP client that keeps its input open.
type appServer struct {
	t      *testing.T
	cmd    *exec.Cmd
	in     io.WriteCloser
	stderr lockedBuf
	mu     sync.Mutex
	got    map[int]json.RawMessage
	next   int
}

// toolResult is the result of a tools/call.
type toolResult struct {
	IsError    bool            `json:"isError"`
	Structured json.RawMessage `json:"structuredContent"`
	Content    []struct {
		Text string `json:"text"`
	} `json:"content"`
}

func (r toolResult) text() string {
	var b strings.Builder
	for _, c := range r.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

func (a *appInstall) server() *appServer {
	a.t.Helper()
	s := &appServer{t: a.t, got: map[int]json.RawMessage{}, next: 10}
	s.cmd = exec.Command(minionBinary(a.t), "mcp", "--allow-writes")
	s.cmd.Env = a.env
	s.cmd.Stderr = &s.stderr
	var err error
	if s.in, err = s.cmd.StdinPipe(); err != nil {
		a.t.Fatal(err)
	}
	out, err := s.cmd.StdoutPipe()
	if err != nil {
		a.t.Fatal(err)
	}
	if err := s.cmd.Start(); err != nil {
		a.t.Fatal(err)
	}
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 1<<20), 4<<20)
		for sc.Scan() {
			var msg struct {
				ID     *int            `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if json.Unmarshal(sc.Bytes(), &msg) != nil || msg.ID == nil {
				continue
			}
			s.mu.Lock()
			if msg.Result == nil {
				msg.Result = msg.Error
			}
			s.got[*msg.ID] = msg.Result
			s.mu.Unlock()
		}
	}()
	a.t.Cleanup(s.close)
	s.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"claude-ai","version":"0.1.0"}}}`)
	s.wait(1)
	s.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return s
}

func (s *appServer) send(line string) {
	if _, err := io.WriteString(s.in, line+"\n"); err != nil {
		s.t.Fatalf("write to minion mcp: %v\n%s", err, s.stderr.String())
	}
}

func (s *appServer) wait(id int) json.RawMessage {
	s.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		r, ok := s.got[id]
		s.mu.Unlock()
		if ok {
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.t.Fatalf("minion mcp gave no answer to request %d:\n%s", id, s.stderr.String())
	return nil
}

func (s *appServer) call(tool string, args any) toolResult {
	s.t.Helper()
	s.mu.Lock()
	s.next++
	id := s.next
	s.mu.Unlock()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	s.send(string(b))
	var r toolResult
	if err := json.Unmarshal(s.wait(id), &r); err != nil {
		s.t.Fatal(err)
	}
	return r
}

// status is the answer of minion_status.
func (s *appServer) status() map[string]string {
	s.t.Helper()
	r := s.call("minion_status", map[string]any{})
	var st map[string]string
	if r.IsError || json.Unmarshal(r.Structured, &st) != nil {
		s.t.Fatalf("minion_status: %s", r.text())
	}
	return st
}

// waitState waits until minion_status reports state.
func (s *appServer) waitState(state string) map[string]string {
	s.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	var st map[string]string
	for time.Now().Before(deadline) {
		if st = s.status(); st["state"] == state {
			return st
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.t.Fatalf("minion_status stays %v, want %s\n%s", st, state, s.stderr.String())
	return nil
}

func (s *appServer) close() {
	_ = s.in.Close()
	done := make(chan struct{})
	go func() { _ = s.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = s.cmd.Process.Kill()
		<-done
	}
}

func targetOf(wid, session string) map[string]any {
	return map[string]any{"worker_id": wid, "session_name": session}
}

func TestClaudeDesktopAppGrantsAndSessions(t *testing.T) {
	ph := startShareHub(t)
	e := &shareE2E{t: t, ph: ph}
	ownerID, owner := e.user("olivia")
	w2 := startCallPeer(t, ph, ownerID, "w2", "", "x")
	w2.tmux.SendKeys("=x:", "SCREEN-OF-W2-X", "Enter")
	w2.tmux.WaitFor("=x:", "SCREEN-OF-W2-X", 5*time.Second)

	app := newAppInstall(t, ph)
	appID := app.enroll(ph, ownerID, "pc-claude")
	srv := app.server()
	st := srv.waitState("connected")
	if !strings.HasPrefix(st["session"], "app-") || st["worker"] != "pc-claude" || st["client"] != "claude-ai 0.1.0" ||
		!strings.Contains(st["identity"], "this Claude app installation") {
		t.Fatalf("status %v", st)
	}
	if !ph.wsv.Registry().IsOnline(appID) {
		t.Fatal("the app's Worker is not online")
	}
	session := st["session"]
	waitFor(t, "the app's session in the Hub", func() bool {
		ws, ok := ph.events.Sessions(appID)
		return ok && len(ws.Sessions) == 1 && ws.Sessions[0].Name == session
	})

	// It announces its listing, the status card of its sessions and its share
	// rule only: no write, no usage report (so the Hub asks it for no usage
	// acceptance).
	code, body := e.rest(owner, ops.OpWorkersList, map[string]any{})
	var wl ops.WorkersListResult
	if code != http.StatusOK || json.Unmarshal([]byte(body), &wl) != nil {
		t.Fatalf("workers_list: %d %s", code, body)
	}
	for _, w := range wl.Workers {
		want := []string{ops.OpSessionCapture, ops.OpSessionSnapshot, ops.OpSessionsList, ops.OpShareGet, ops.OpShareSet}
		if got := slices.Sorted(slices.Values(w.Ops)); w.ID == appID && !slices.Equal(got, want) {
			t.Fatalf("the app's Worker announces %v", w.Ops)
		}
	}

	// No grant: nothing of another Worker is listed or reachable, and nothing
	// is typed.
	if r := srv.call(ops.OpWorkersList, map[string]any{}); !r.IsError || !strings.Contains(r.text(), "forbidden") {
		t.Fatalf("workers_list without a grant: %s", r.text())
	}
	if r := srv.call(ops.OpSessionSnapshot, map[string]any{"target": targetOf(w2.wid, "x")}); !r.IsError {
		t.Fatalf("snapshot without a grant: %s", r.text())
	}
	if r := srv.call(ops.OpSendText, map[string]any{"target": targetOf(w2.wid, "x"), "text": "BEFORE-GRANT"}); !r.IsError {
		t.Fatalf("send_text without a grant: %s", r.text())
	}

	// A Worker-wide grant at View: reading works, typing does not.
	code, body = ph.do("POST", "/api/v1/ops/"+ops.OpGrantSet, ops.GrantSetArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()},
		SourceScope: ops.GrantSourceWorker, SourceWorkerID: appID, TargetWorkerID: w2.wid, Level: ops.GrantLevelView}, owner)
	var g ops.GrantSetResult
	if code != http.StatusOK || json.Unmarshal([]byte(body), &g) != nil || g.Grant.ID == "" {
		t.Fatalf("grant_set: %d %s", code, body)
	}
	if r := srv.call(ops.OpWorkersList, map[string]any{}); r.IsError || !strings.Contains(r.text(), w2.wid) {
		t.Fatalf("workers_list with a grant: %s", r.text())
	}
	if r := srv.call(ops.OpSessionsList, map[string]any{"worker_id": w2.wid}); r.IsError || !strings.Contains(r.text(), `"x"`) {
		t.Fatalf("sessions_list of W2: %s", r.text())
	}
	if r := srv.call(ops.OpSessionSnapshot, map[string]any{"target": targetOf(w2.wid, "x")}); r.IsError || !strings.Contains(r.text(), "SCREEN-OF-W2-X") {
		t.Fatalf("snapshot at View: %s", r.text())
	}
	if r := srv.call(ops.OpSendText, map[string]any{"target": targetOf(w2.wid, "x"), "text": "AT-VIEW"}); !r.IsError {
		t.Fatalf("send_text at View: %s", r.text())
	}

	// Message: a prompt to the agent in x is sent.
	code, body = ph.do("POST", "/api/v1/ops/"+ops.OpGrantSet, ops.GrantSetArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()},
		ID: g.Grant.ID, IfRevision: g.Grant.Revision, SourceScope: ops.GrantSourceWorker, SourceWorkerID: appID, TargetWorkerID: w2.wid,
		Level: ops.GrantLevelMessage}, owner)
	if code != http.StatusOK || json.Unmarshal([]byte(body), &g) != nil {
		t.Fatalf("grant_set message: %d %s", code, body)
	}
	if r := srv.call(ops.OpSendText, map[string]any{"target": targetOf(w2.wid, "x"), "text": "TYPED-BY-THE-APP"}); r.IsError {
		t.Fatalf("send_text at Message: %s", r.text())
	}
	waitFor(t, "the text in W2:x", func() bool { return strings.Contains(w2.tmux.Capture("=x:"), "TYPED-BY-THE-APP") })
	// A submitted multi-line prompt needs features of the target, which the
	// Hub checks; the app's Worker sends it on (gate v3 finding 1).
	if r := srv.call(ops.OpSendText, map[string]any{"target": targetOf(w2.wid, "x"), "text": "FIRST-LINE\nSECOND-LINE", "submit": true}); r.IsError {
		t.Fatalf("a submitted multi-line send_text at Message: %s", r.text())
	}
	waitFor(t, "the multi-line text in W2:x", func() bool { return strings.Contains(w2.tmux.Capture("=x:"), "SECOND-LINE") })
	for _, text := range []string{"BEFORE-GRANT", "AT-VIEW"} {
		if strings.Contains(w2.tmux.Capture("=x:"), text) {
			t.Fatalf("a refused text %q reached W2:x", text)
		}
	}

	// A second app surface is a second session; it ends with its process.
	other := app.server()
	if st := other.waitState("connected"); st["session"] == session || st["session"] == "" {
		t.Fatalf("second connection %v", st)
	}
	waitFor(t, "two app sessions in the Hub", func() bool {
		ws, ok := ph.events.Sessions(appID)
		return ok && len(ws.Sessions) == 2
	})
	// Its own tools do not list or read the app's connections: that would
	// skip the Hub's grant decision (drift v3 item 3).
	if r := srv.call(ops.OpSessionsList, map[string]any{"worker_id": appID}); !r.IsError || strings.Contains(r.text(), other.status()["session"]) {
		t.Fatalf("sessions_list of the app's own connections: %s", r.text())
	}
	if r := srv.call(ops.OpSessionSnapshot, map[string]any{"target": targetOf(appID, other.status()["session"])}); !r.IsError {
		t.Fatalf("snapshot of a sibling connection: %s", r.text())
	}
	other.close()
	waitFor(t, "one app session in the Hub", func() bool {
		ws, ok := ph.events.Sessions(appID)
		return ok && len(ws.Sessions) == 1
	})

	// As a target the app's Worker lists its sessions, shows a status card
	// for a read of one (the Hub's session page opens with a snapshot, gate
	// v3 finding 7) and takes no input.
	if code, body := e.rest(owner, ops.OpSessionsList, map[string]any{"worker_id": appID}); code != http.StatusOK || !strings.Contains(body, session) {
		t.Fatalf("sessions_list of the app: %d %s", code, body)
	}
	for _, op := range []string{ops.OpSessionSnapshot, ops.OpSessionCapture} {
		code, body := e.rest(owner, op, map[string]any{"target": targetOf(appID, session)})
		if code != http.StatusOK || !strings.Contains(body, "Claude desktop app connection "+session) || strings.Contains(body, "TYPED-BY-THE-APP") {
			t.Fatalf("%s of an app session: %d %s", op, code, body)
		}
	}
	if code, body := e.rest(owner, ops.OpSendText, map[string]any{"request_id": ops.NewUUIDv7(), "target": targetOf(appID, session), "text": "INTO-THE-APP"}); code == http.StatusOK {
		t.Fatalf("send_text into an app session: %d %s", code, body)
	}

	// Removing the grant ends access on the next call.
	code, body = ph.do("POST", "/api/v1/ops/"+ops.OpGrantRevoke, ops.GrantRevokeArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()},
		ID: g.Grant.ID, IfRevision: g.Grant.Revision}, owner)
	if code != http.StatusOK {
		t.Fatalf("grant_revoke: %d %s", code, body)
	}
	if r := srv.call(ops.OpSessionSnapshot, map[string]any{"target": targetOf(w2.wid, "x")}); !r.IsError {
		t.Fatalf("snapshot after the revoke: %s", r.text())
	}
}

// The app's Worker joins like every Worker of this release without an
// invitation (epic E2): the person tells the Hub address in the conversation
// (minion_connect, with the Hub's fingerprint when this computer cannot verify
// the Hub's certificate), signs in at the address and with the code that
// minion_status shows, and an approver approves the registration request; a
// second installation gets the next free name; a Worker removed in the Hub
// says how to start over.
func TestClaudeDesktopAppRegistersBySignIn(t *testing.T) {
	idp := newE2IdP(t)
	h := startE2Hub(t, idp)
	install := func() (*appInstall, *appServer) {
		t.Helper()
		rt, err := os.MkdirTemp("", "ca") // short: unix socket paths are limited
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(rt) })
		a := newAppInstallIn(t, &shareHub{addr: h.addr}, rt, filepath.Join(rt, "home"))
		// The plugin's option is not set: Cowork never asks for it.
		a.env = slices.DeleteFunc(a.env, func(kv string) bool { return strings.HasPrefix(kv, "MINION_SERVER=") })
		return a, a.server()
	}
	approve := func() {
		t.Helper()
		var list ops.RegistrationRequestListResult
		waitFor(t, "the registration request", func() bool {
			code, body := h.op(t, ops.OpRegistrationRequestList, map[string]any{})
			return code == http.StatusOK && json.Unmarshal(body, &list) == nil && len(list.Requests) == 1
		})
		r := list.Requests[0]
		if code, body := h.op(t, ops.OpRegistrationRequestApprove, ops.RegistrationRequestApproveArgs{ID: r.ID, WorkerFingerprint: r.WorkerFingerprint}); code != http.StatusOK {
			t.Fatalf("registration_request_approve = %d %s", code, body)
		}
	}
	connect := func(srv *appServer, args map[string]any) map[string]string {
		t.Helper()
		r := srv.call("minion_connect", args)
		var st map[string]string
		if r.IsError || json.Unmarshal(r.Structured, &st) != nil {
			t.Fatalf("minion_connect: %s\n%s", r.text(), srv.stderr.String())
		}
		return st
	}

	first, srv1 := install()
	if st := srv1.status(); st["state"] != "no_hub_address" || !strings.Contains(st["next_step"], "minion_connect") {
		t.Fatalf("before minion_connect: %v", st)
	}
	// The test Hub's certificate is self-signed: without the fingerprint the
	// Worker sends nothing and says what is missing.
	connect(srv1, map[string]any{"hub_url": h.url()})
	srv1.waitState("hub_not_verified")
	st := connect(srv1, map[string]any{"hub_url": h.url(), "hub_fingerprint": h.fpr.String()})
	signIn := st["state"] == "sign_in" && st["sign_in_code"] == e2UserCode && strings.HasPrefix(st["sign_in_address"], idp.url()+"/activate")
	var wait map[string]string
	waitFor(t, "the request that waits for approval", func() bool {
		wait = srv1.status()
		if wait["state"] == "sign_in" {
			signIn = signIn || (wait["sign_in_code"] == e2UserCode && strings.Contains(wait["next_step"], wait["sign_in_address"]))
		}
		return wait["state"] == "waiting_for_approval"
	})
	if !signIn {
		t.Error("the sign-in address and code were never shown")
	}
	if wait["account"] != "alice@example.com" || wait["confirmation_code"] == "" || !strings.Contains(wait["next_step"], "Registration requests") {
		t.Fatalf("waiting for approval: %v", wait)
	}
	cfg, err := config.LoadFile(filepath.Join(first.state, config.WorkerConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	if v, _, _ := cfg.Lookup(config.KeyServer); v != h.url() {
		t.Fatalf("server in the config file: %q", v)
	}
	approve()
	st1 := srv1.waitState("connected")
	if !strings.HasSuffix(st1["worker"], config.ClaudeNameSuffix) {
		t.Fatalf("first app Worker named %q", st1["worker"])
	}

	_, srv2 := install()
	connect(srv2, map[string]any{"hub_url": h.url(), "hub_fingerprint": h.fpr.String()})
	srv2.waitState("waiting_for_approval")
	approve()
	if st2 := srv2.waitState("connected"); st2["worker"] != st1["worker"]+"-2" {
		t.Fatalf("second app Worker named %q, first %q", st2["worker"], st1["worker"])
	}

	// Removed in the Hub: the Worker never registers again with its key, and
	// minion_status says how to start over, without a local path.
	code, body := h.op(t, ops.OpWorkersList, map[string]any{})
	var wl ops.WorkersListResult
	if code != http.StatusOK || json.Unmarshal(body, &wl) != nil {
		t.Fatalf("workers_list = %d %s", code, body)
	}
	var wid string
	for _, w := range wl.Workers {
		if w.Name == st1["worker"] {
			wid = w.ID
		}
	}
	if wid == "" {
		t.Fatalf("no Worker %s in the Hub: %s", st1["worker"], body)
	}
	if code, body := h.op(t, ops.OpWorkerRemove, ops.WorkerRemoveArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, WorkerID: wid}); code != http.StatusOK {
		t.Fatalf("worker_remove = %d %s", code, body)
	}
	waitFor(t, "the recovery of the removed Worker", func() bool {
		st := srv1.status()
		return st["state"] == "worker_removed" && strings.Contains(st["next_step"], config.ClaudeStateDirName) &&
			!strings.Contains(st["next_step"], first.state)
	})
}
