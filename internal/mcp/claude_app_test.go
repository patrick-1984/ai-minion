package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// The plugin of the Claude desktop app has exactly ten tools: its status, its
// connect and the session work. No session_create (the Hub does not route it on a
// Worker's call stream), no pipe, no files, no Worker administration.
func TestClaudeAppToolList(t *testing.T) {
	cfg := Config{Backend: newFake(), Ops: ClaudeAppOps(), AllowWrites: true,
		Status:  func(context.Context, string) (any, error) { return map[string]string{}, nil },
		Connect: func(context.Context, string, ConnectArgs) (any, error) { return map[string]string{}, nil }}
	srv, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{StatusTool, ConnectTool, ops.OpAnswer, ops.OpSendKeys, ops.OpSendText, ops.OpSessionCapture, ops.OpSessionSnapshot,
		ops.OpSessionsList, ops.OpSetTask, ops.OpWorkersList}
	if got := srv.ToolNames(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("tools %v, want %v", got, want)
	}
	cs := connect(t, cfg)
	listed := toolNames(listTools(t, cs))
	if len(listed) != len(want) {
		t.Fatalf("listed %v", listed)
	}
	for _, tl := range listTools(t, cs) {
		if tl.Name == StatusTool && (tl.Annotations == nil || !tl.Annotations.ReadOnlyHint) {
			t.Error("minion_status is not read-only")
		}
	}
	// Without write permission only the reads remain, and no minion_connect.
	cfg.AllowWrites = false
	srv, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(srv.ToolNames(), ","); got != strings.Join([]string{StatusTool, ops.OpSessionCapture, ops.OpSessionSnapshot, ops.OpSessionsList, ops.OpWorkersList}, ",") {
		t.Fatalf("read-only tools %s", got)
	}
}

// minion_status answers for the calling client, without the backend.
func TestStatusToolNamesTheClient(t *testing.T) {
	fb := newFake()
	var got string
	cs := connect(t, Config{Backend: fb, Ops: ClaudeAppOps(), Status: func(_ context.Context, client string) (any, error) {
		got = client
		return map[string]string{"state": "connected"}, nil
	}})
	res := callTool(t, cs, StatusTool, map[string]any{})
	if res.IsError || !strings.Contains(text(res), `"state":"connected"`) || got != "test 1" {
		t.Fatalf("status %s for client %q", text(res), got)
	}
	if fb.callCount() != 0 {
		t.Fatal("minion_status called the backend")
	}
	cs = connect(t, Config{Backend: fb, Ops: ClaudeAppOps(), Status: func(context.Context, string) (any, error) {
		return nil, errors.New("the Worker does not answer")
	}})
	if res := callTool(t, cs, StatusTool, map[string]any{}); !res.IsError || !strings.Contains(text(res), "does not answer") {
		t.Fatalf("failed status %s", text(res))
	}
}

// minion_connect hands its arguments to Connect, without the backend, also
// while Ready refuses.
func TestConnectToolTakesTheHubAddress(t *testing.T) {
	fb := newFake()
	var got ConnectArgs
	cs := connect(t, Config{Backend: fb, Ops: ClaudeAppOps(), AllowWrites: true, Ready: func(context.Context) error { return errors.New("no Hub") },
		Connect: func(_ context.Context, _ string, a ConnectArgs) (any, error) {
			got = a
			return map[string]string{"state": "sign_in"}, nil
		}})
	res := callTool(t, cs, ConnectTool, map[string]any{"hub_url": "https://hub.example", "hub_fingerprint": "six words"})
	if res.IsError || !strings.Contains(text(res), `"state":"sign_in"`) || got.HubURL != "https://hub.example" || got.HubFingerprint != "six words" {
		t.Fatalf("connect %s with %+v", text(res), got)
	}
	if fb.callCount() != 0 {
		t.Fatal("minion_connect called the backend")
	}
}

// While Ready refuses, no tool call reaches the backend, and the model gets
// the reason; the server's own instructions replace the default ones.
func TestReadyRefusesBeforeAnythingIsSent(t *testing.T) {
	fb := newFake()
	fb.results[ops.OpWorkersList] = json.RawMessage(`{"workers":[]}`)
	ready := errors.New("Minion is waiting to be admitted: compare the words in the Hub")
	cfg := Config{Backend: fb, Ops: ClaudeAppOps(), AllowWrites: true, Instructions: "Claude app instructions",
		Ready: func(context.Context) error { return ready }}
	cs := connect(t, cfg)
	if got := cs.InitializeResult().Instructions; got != "Claude app instructions" {
		t.Fatalf("instructions %q", got)
	}
	res := callTool(t, cs, ops.OpWorkersList, map[string]any{})
	if !res.IsError || !strings.Contains(text(res), "waiting to be admitted") || fb.callCount() != 0 {
		t.Fatalf("refused call %s, %d backend calls", text(res), fb.callCount())
	}
	res = callTool(t, cs, ops.OpSendText, map[string]any{"target": map[string]any{"session_name": "s"}, "text": "x"})
	if !res.IsError || fb.callCount() != 0 {
		t.Fatalf("refused write %s, %d backend calls", text(res), fb.callCount())
	}
	ready = nil
	if res := callTool(t, cs, ops.OpWorkersList, map[string]any{}); res.IsError || fb.callCount() != 1 {
		t.Fatalf("ready call %s", text(res))
	}
}

// The extension's sessions_list takes a required worker_id (the extension
// has no --hub-worker): the app finds a Worker with workers_list and lists it.
// A name is refused before anything is sent; the catalog's sessions_list of
// every other server keeps its schema.
func TestClaudeAppSessionsListTakesAWorkerID(t *testing.T) {
	fb := newFake()
	fb.results[ops.OpSessionsList] = json.RawMessage(`{"sessions":[]}`)
	cs := connect(t, Config{Backend: fb, Ops: ClaudeAppOps()})
	worker := ops.NewUUIDv7()
	if res := callTool(t, cs, ops.OpSessionsList, map[string]any{"worker_id": worker}); res.IsError {
		t.Fatalf("sessions_list of another Worker: %s", text(res))
	}
	if got := fb.last(t); got.op != ops.OpSessionsList || !strings.Contains(string(got.args), `"worker_id":"`+worker+`"`) {
		t.Fatalf("backend call %s %s", got.op, got.args)
	}
	n := fb.callCount()
	// Without a worker_id nothing is listed: the app's own connections are
	// not listed to its tools (drift v3 item 3).
	for _, bad := range []any{"box-1", 7, ""} {
		if res := callTool(t, cs, ops.OpSessionsList, map[string]any{"worker_id": bad}); !res.IsError {
			t.Fatalf("worker_id %v accepted", bad)
		}
	}
	if fb.callCount() != n {
		t.Fatal("a refused worker_id reached the backend")
	}
	plain := connect(t, Config{Backend: newFake()})
	if res := callTool(t, plain, ops.OpSessionsList, map[string]any{"worker_id": worker}); !res.IsError {
		t.Fatal("the catalog's sessions_list took a worker_id")
	}
}

// AND-40: a read-only server says that this client, not the Hub, leaves out
// the write tools; with writes allowed it does not.
func TestReadOnlyInstructionsNameTheClientLayer(t *testing.T) {
	ro := connect(t, Config{Backend: newFake()}).InitializeResult().Instructions
	if !strings.Contains(ro, "read-only") || !strings.Contains(ro, "--allow-writes") || !strings.Contains(ro, "the Hub would still decide") {
		t.Fatalf("read-only instructions %q", ro)
	}
	if rw := connect(t, Config{Backend: newFake(), AllowWrites: true}).InitializeResult().Instructions; strings.Contains(rw, "read-only") {
		t.Fatalf("writable instructions %q", rw)
	}
}
