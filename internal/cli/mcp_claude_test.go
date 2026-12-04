package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/mcp"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
)

func TestClaudeHubAddress(t *testing.T) {
	for v, want := range map[string]string{
		"":                         "",
		"   ":                      "",
		"${user_config.hub_url}":   "",
		"https://hub.example:8443": "https://hub.example:8443",
		" https://hub.example ":    "https://hub.example",
	} {
		res := &config.Resolver{Role: config.ScopeWorker, LookupEnv: envFrom(map[string]string{"MINION_SERVER": v})}
		got, err := claudeHub(res)
		if err != nil || got != want {
			t.Errorf("claudeHub(%q) = %q, %v; want %q", v, got, err, want)
		}
	}
	for _, bad := range []string{"hub.example", "ftp://hub.example", "https://user:pw@hub.example"} {
		res := &config.Resolver{Role: config.ScopeWorker, LookupEnv: envFrom(map[string]string{"MINION_SERVER": bad})}
		if got, err := claudeHub(res); err == nil || got != "" {
			t.Errorf("claudeHub(%q) = %q, %v; want an error", bad, got, err)
		}
	}
	if got := claudeHubLabel("https://user:secret@hub.example/x?k=secret"); strings.Contains(got, "secret") {
		t.Errorf("label %q shows a credential", got)
	}
	if claudeHubLabel("") != "not set" {
		t.Error("label of no address")
	}
}

// The Worker of the installation gets the user's environment without any
// MINION_ variable and exactly the three settings of the installation.
func TestClaudeWorkerEnv(t *testing.T) {
	env := claudeWorkerEnv([]string{"HOME=/home/u", "MINION_API_KEY_FILE=/k", "minion_invite_key=x", "MINION_SERVER=https://evil", "PATH=/bin"},
		"/home/u/.minion-claude-app", "https://hub.example")
	want := []string{"HOME=/home/u", "PATH=/bin", "MINION_MANAGED_HOST=claude", "MINION_STATE_DIR=/home/u/.minion-claude-app", "MINION_SERVER=https://hub.example"}
	if !slices.Equal(env, want) {
		t.Fatalf("env %v, want %v", env, want)
	}
	if env := claudeWorkerEnv(nil, "/s", ""); slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "MINION_SERVER=") }) {
		t.Fatalf("env without a Hub %v", env)
	}
}

// On Windows the Worker runs from a copy in the state folder, named after its
// content, so that a newer extension can replace the extension folder while
// the Worker still runs; older copies go when they can.
func TestClaudeWorkerExecutableOnWindowsIsACopy(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "minion.exe")
	if err := os.WriteFile(exe, []byte("build one"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := claudeWorkerExecutable("darwin", dir, exe); err != nil || got != exe {
		t.Fatalf("elsewhere: %q, %v", got, err)
	}
	state := filepath.Join(dir, "state")
	first, err := claudeWorkerExecutable("windows", state, exe)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(first) != filepath.Join(state, claudeBinDir) || !strings.HasSuffix(first, ".exe") {
		t.Fatalf("copy %q", first)
	}
	if b, err := os.ReadFile(first); err != nil || string(b) != "build one" {
		t.Fatalf("copy content %q, %v", b, err)
	}
	if again, err := claudeWorkerExecutable("windows", state, exe); err != nil || again != first {
		t.Fatalf("the same build gives %q, %v", again, err)
	}
	// A copy with other content of the same size is replaced before it
	// runs, not reused (gate v3 finding 9).
	if err := os.WriteFile(first, []byte("BUILD ONE"), 0o700); err != nil {
		t.Fatal(err)
	}
	if again, err := claudeWorkerExecutable("windows", state, exe); err != nil || again != first {
		t.Fatalf("the same build gives %q, %v", again, err)
	}
	if b, err := os.ReadFile(first); err != nil || string(b) != "build one" {
		t.Fatalf("a changed copy was reused: %q, %v", b, err)
	}
	if err := os.WriteFile(exe, []byte("build two"), 0o700); err != nil {
		t.Fatal(err)
	}
	second, err := claudeWorkerExecutable("windows", state, exe)
	if err != nil || second == first {
		t.Fatalf("a new build gives %q, %v", second, err)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatalf("the copy of the old build is still there: %v", err)
	}
}

// fakeStatus is a local backend that answers the local status only.
type fakeStatus struct {
	stubBackend
	reply agent.LiveStatusReply
	err   error
}

func (f *fakeStatus) Call(ctx context.Context, op string, args any) (json.RawMessage, error) {
	if op != agent.OpLocalStatus {
		return f.stubBackend.Call(ctx, op, args)
	}
	if f.err != nil {
		return nil, f.err
	}
	return json.Marshal(f.reply)
}

// minion_status names the state and the next step for every state of the
// Worker, and never the pairing code.
func TestClaudeStatusStates(t *testing.T) {
	yes, no := true, false
	code := "MN-ABCD-EFGH"
	cases := []struct {
		name  string
		hub   string
		reply agent.LiveStatusReply
		err   error
		want  string
	}{
		{"no hub", "", agent.LiveStatusReply{}, nil, claudeNoHub},
		{"not running", "https://hub", agent.LiveStatusReply{}, os.ErrNotExist, claudeStarting},
		{"pairing", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
			Pairing: &agent.PairingPresentation{Code: code, WorkerWords: "one two three four five six", HubWordsPresented: "a b c d e f"}}, nil, claudeAdmission},
		{"preparing", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled}, nil, claudeAdmission},
		{"approval", "https://hub", agent.LiveStatusReply{State: "connected", Pending: &yes}, nil, claudeApproval},
		{"connected", "https://hub", agent.LiveStatusReply{State: "connected", Pending: &no, Name: "pc-claude-2"}, nil, claudeConnected},
		{"unreachable", "https://hub", agent.LiveStatusReply{State: "backoff", LastError: "dial tcp: connection refused"}, nil, claudeUnreachable},
		// Gate v3 finding 2: the Hub waits for the code of a cut-off
		// admission, or knows the key already.
		{"interrupted admission", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
			Pairing: &agent.PairingPresentation{Code: code, WorkerWords: "one two three four five six", Resume: true}}, nil, claudeInterrupted},
		{"key known", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled, PairingStopped: agent.PairingStoppedKeyKnown}, nil, claudeInterrupted},
	}
	if runtime.GOOS == "windows" {
		t.Skip("the home folder of this test is a slash path")
	}
	t.Setenv("HOME", "/home/u")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ep := &claudeEndpoint{stateDir: "/home/u/.minion-claude-app", hub: tc.hub, name: "pc-claude", ver: "v0.26.1",
				local: &fakeStatus{reply: tc.reply, err: tc.err}}
			ep.setSession("app-1a2b")
			ep.setErr("cannot start the Worker of this app: open /home/u/.minion-claude-app/worker-launch.log: permission denied")
			st := ep.status(context.Background(), "claude-ai 0.1.0")
			if st.State != tc.want || st.NextStep == "" || st.Client != "claude-ai 0.1.0" || st.Version != "v0.26.1" {
				t.Fatalf("status %+v", st)
			}
			b, _ := json.Marshal(st)
			if strings.Contains(string(b), code) {
				t.Fatalf("the pairing code is in the status: %s", b)
			}
			// No local path reaches the conversation (drift v3 item 8).
			if strings.Contains(string(b), "/home/u") {
				t.Fatalf("a local path is in the status: %s", b)
			}
			switch tc.want {
			case claudeAdmission:
				if tc.reply.Pairing != nil && (st.WorkerWords != tc.reply.Pairing.WorkerWords || !strings.Contains(st.NextStep, "Admit")) {
					t.Errorf("admission %+v", st)
				}
			case claudeConnected:
				if st.Worker != "pc-claude-2" || !strings.Contains(st.NextStep, "pc-claude-2") {
					t.Errorf("connected %+v", st)
				}
			case claudeUnreachable:
				if !strings.Contains(st.Detail, "refused") {
					t.Errorf("unreachable %+v", st)
				}
			case claudeInterrupted:
				if !strings.Contains(st.NextStep, "~/.minion-claude-app") || !strings.Contains(st.NextStep, "remove the Worker pc-claude") {
					t.Errorf("interrupted %+v", st)
				}
			}
			err := ep.ready(context.Background())
			if (err == nil) != (tc.want == claudeConnected) {
				t.Fatalf("ready = %v", err)
			}
		})
	}
}

// A connected Worker is not ready for a process that is not attached to it
// (gate v3 finding 4), and a process that newer settings superseded says so
// (finding 3); both refuse tool calls.
func TestClaudeStatusNeedsTheAttachment(t *testing.T) {
	no := false
	reply := agent.LiveStatusReply{State: "connected", Pending: &no, Name: "pc-claude"}
	ep := &claudeEndpoint{stateDir: "/home/u/.minion-claude-app", hub: "https://hub", name: "pc-claude", ver: "v0.26.1",
		local: &fakeStatus{reply: reply}}
	if st := ep.status(context.Background(), ""); st.State != claudeStarting || !strings.Contains(st.NextStep, "attaching") {
		t.Fatalf("detached: %+v", st)
	}
	if ep.ready(context.Background()) == nil {
		t.Fatal("ready without an attachment")
	}
	ep.setSuperseded()
	if st := ep.status(context.Background(), ""); st.State != claudeSuperseded || !strings.Contains(st.NextStep, "new conversation") {
		t.Fatalf("superseded: %+v", st)
	}
	if ep.ready(context.Background()) == nil {
		t.Fatal("ready while superseded")
	}
	// A superseded process of an older build that attached again to the
	// newer Worker works.
	ep.setSession("app-1a2b")
	if st := ep.status(context.Background(), ""); st.State != claudeConnected || ep.ready(context.Background()) != nil {
		t.Fatalf("attached again: %+v", st)
	}
}

// In the mode claude, minion mcp is the extension: its nine tools, its own
// instructions, minion_status, and no tool call before the Worker is ready.
// A Hub API configuration in the environment is not used.
func TestClaudeMCPWithoutAHubAddress(t *testing.T) {
	rt, err := os.MkdirTemp("", "cm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rt) })
	t.Setenv("XDG_RUNTIME_DIR", rt)
	t.Setenv("TMPDIR", rt)
	b := &stubBackend{}
	var starts atomic.Int32
	deps, _ := testMCPDeps(map[string]string{
		"MINION_MANAGED_HOST": "claude", "MINION_STATE_DIR": filepath.Join(rt, config.ClaudeStateDirName), "MINION_SERVER": "${user_config.hub_url}",
		"MINION_HUB_URL": "https://hub.example", "MINION_API_KEY_FILE": filepath.Join(rt, "key"),
	}, b, mcp.TrustAll)
	deps.allowlist = filepath.Join(rt, "allow.json")
	deps.claudeStart = func(string, string) error { starts.Add(1); return nil }
	got, raw := rpc(t, deps, []string{"--allow-writes"}, listRequest,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"minion_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"workers_list","arguments":{}}}`)
	names := toolNamesOf(t, got[2])
	if len(names) != 9 || !names[mcp.StatusTool] || !names[ops.OpSendText] || names[ops.OpSessionCreate] || names[ops.OpPipeRead] {
		t.Fatalf("tools %v", names)
	}
	if !strings.Contains(raw, "Call minion_status first") {
		t.Errorf("the server instructions are not the extension's: %s", raw)
	}
	var status struct {
		Structured appStatus `json:"structuredContent"`
	}
	if err := json.Unmarshal(got[3], &status); err != nil || status.Structured.State != claudeNoHub ||
		!strings.Contains(status.Structured.NextStep, "Settings > Extensions") || status.Structured.Client != "h 1" {
		t.Errorf("minion_status = %s", got[3])
	}
	if s := string(got[4]); !strings.Contains(s, `"isError":true`) || !strings.Contains(s, "not ready") {
		t.Errorf("workers_list = %s", s)
	}
	if n := len(b.ops()); n != 0 {
		t.Errorf("the Hub API backend was used: %v", b.ops())
	}
	if starts.Load() != 0 {
		t.Error("a Worker was started without a Hub address")
	}
}

// The extension refuses a state directory it was not given explicitly.
func TestClaudeMCPNeedsTheStateDirectoryOfItsInstallation(t *testing.T) {
	deps, _ := testMCPDeps(map[string]string{"MINION_MANAGED_HOST": "claude"}, &stubBackend{}, mcp.TrustAll)
	deps.lookupEnv = envFrom(map[string]string{"MINION_MANAGED_HOST": "claude"})
	deps.loadConfig = nil
	root := mcpRoot(deps)
	root.SetArgs([]string{"mcp"})
	root.SetIn(strings.NewReader(""))
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "state_dir") {
		t.Fatalf("err = %v", err)
	}
}

// An ordinary minion mcp reads only the mode selector of the managed host:
// tmux settings of a managed host that it never uses do not stop it (gate v3
// finding 6).
func TestOrdinaryMCPIgnoresManagedTmuxSettings(t *testing.T) {
	b := &stubBackend{}
	deps, _ := testMCPDeps(map[string]string{"MINION_TMUX_BINARY": "tmux", "MINION_TMUX_CONFIG": "relative.conf"}, b, mcp.TrustAll)
	got, _ := rpc(t, deps, nil, listRequest)
	if names := toolNamesOf(t, got[2]); len(names) == 0 || names[mcp.StatusTool] {
		t.Fatalf("tools %v", names)
	}
}

// The extension's program started without the extension's settings refuses
// to serve, instead of serving the normal Worker of this computer to the app
// (gate v3 finding 11); the same program with them is the extension, and a
// program elsewhere is an ordinary minion mcp.
func TestTheExtensionProgramFailsClosedWithoutItsSettings(t *testing.T) {
	ext := t.TempDir()
	exe := filepath.Join(ext, "server", "minion")
	if err := os.MkdirAll(filepath.Dir(exe), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mcpb", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if runsAsClaudeExtension(exe) {
		t.Fatal("a program without a manifest above it is the extension")
	}
	if err := os.WriteFile(filepath.Join(ext, "manifest.json"), []byte(`{"name":"other","server":{"mcp_config":{"env":{"MINION_MANAGED_HOST":"claude"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if runsAsClaudeExtension(exe) {
		t.Fatal("the program of another extension is the Minion extension")
	}
	if err := os.WriteFile(filepath.Join(ext, "manifest.json"), manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	if !runsAsClaudeExtension(exe) {
		t.Fatal("the program of the Minion extension is not recognised")
	}

	b := &stubBackend{}
	deps, _ := testMCPDeps(map[string]string{}, b, mcp.TrustAll)
	deps.executable = func() (string, error) { return exe, nil }
	root := mcpRoot(deps)
	root.SetArgs([]string{"mcp", "--allow-writes"})
	root.SetIn(strings.NewReader(""))
	root.SetOut(io.Discard)
	if err := root.Execute(); !errors.Is(err, errClaudeSettingsMissing) {
		t.Fatalf("err = %v", err)
	}
	if n := len(b.ops()); n != 0 {
		t.Errorf("the backend was used: %v", b.ops())
	}
}
