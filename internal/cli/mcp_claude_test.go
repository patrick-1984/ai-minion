package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/mcp"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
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
	// Where the app had no value for the plugin's option, the setting server
	// of the installation's config file applies; an empty option is unset.
	file := config.MapSource{config.KeyServer: "https://hub.file.example"}
	for v, want := range map[string]string{
		"":                       "https://hub.file.example",
		"${user_config.hub_url}": "https://hub.file.example",
		"https://hub.example":    "https://hub.example",
	} {
		env := map[string]string{}
		if v != "" {
			env["MINION_SERVER"] = v
		}
		res := &config.Resolver{Role: config.ScopeWorker, LookupEnv: envFrom(env), File: file}
		if got, err := claudeHub(res); err != nil || got != want {
			t.Errorf("claudeHub(%q, file) = %q, %v; want %q", v, got, err, want)
		}
	}
	res := &config.Resolver{Role: config.ScopeWorker, LookupEnv: envFrom(map[string]string{"MINION_SERVER": "${user_config.hub_url}"}),
		File: config.MapSource{config.KeyServer: "${user_config.hub_url}"}}
	if got, err := claudeHub(res); err != nil || got != "" {
		t.Errorf("a placeholder in the file = %q, %v", got, err)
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
	env := claudeWorkerEnv([]string{"HOME=/home/u", "MINION_API_KEY_FILE=/k", "minion_invite_key=x", "MINION_SERVER=https://evil", "PATH=/bin",
		agent.ClaudeLaunchedEnv + "=7"}, "/home/u/.minion-claude-app", "https://hub.example", 42)
	want := []string{"HOME=/home/u", "PATH=/bin", "MINION_MANAGED_HOST=claude", "MINION_STATE_DIR=/home/u/.minion-claude-app", "MINION_SERVER=https://hub.example",
		agent.ClaudeLaunchedEnv + "=42"}
	if !slices.Equal(env, want) {
		t.Fatalf("env %v, want %v", env, want)
	}
	if env := claudeWorkerEnv(nil, "/s", "", 0); slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "MINION_SERVER=") }) {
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
	// A copy others may change is replaced by a private one, also with the
	// right content (gate on v0.28.0).
	if runtime.GOOS != "windows" {
		if err := os.Chmod(first, 0o777); err != nil {
			t.Fatal(err)
		}
		if again, err := claudeWorkerExecutable("windows", state, exe); err != nil || again != first {
			t.Fatalf("the same build gives %q, %v", again, err)
		}
		if info, err := os.Stat(first); err != nil || info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("a copy others may change was reused: %v %v", info.Mode(), err)
		}
	}
	if err := os.WriteFile(exe, []byte("build two"), 0o700); err != nil {
		t.Fatal(err)
	}
	second, err := claudeWorkerExecutable("windows", state, exe)
	if err != nil || second == first {
		t.Fatalf("a new build gives %q, %v", second, err)
	}
	// The other build's copy was staged just now: a process of that build
	// may be about to start it.
	if _, err := os.Stat(first); err != nil {
		t.Fatalf("a copy staged just now was removed: %v", err)
	}
	old := time.Now().Add(-2 * claudeCopyKeep)
	if err := os.Chtimes(first, old, old); err != nil {
		t.Fatal(err)
	}
	if again, err := claudeWorkerExecutable("windows", state, exe); err != nil || again != second {
		t.Fatalf("the new build gives %q, %v", again, err)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatalf("the old copy of the old build is still there: %v", err)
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
// Worker, with the sign-in and the approval of its registration (E2).
func TestClaudeStatusStates(t *testing.T) {
	yes, no := true, false
	code := "MN-ABCD-EFGH"
	device := &agent.RegistrationView{State: proto.RegisterAwaitingLogin, Method: proto.SignInDevice, Address: "https://idp.example/device",
		AddressComplete: "https://idp.example/device?code=WDJB-MJHT", SignInCode: "WDJB-MJHT", SignInExpiresAt: "2026-12-06T10:00:00Z"}
	approval := &agent.RegistrationView{State: proto.RegisterAwaitingApproval, Account: "alice@example.com", ConfirmationCode: "482-107",
		ApproveURL: "https://hub/register/8f3k2m"}
	cases := []struct {
		name  string
		hub   string
		reply agent.LiveStatusReply
		err   error
		want  string
	}{
		{"no hub", "", agent.LiveStatusReply{}, nil, claudeNoHub},
		{"not running", "https://hub", agent.LiveStatusReply{}, os.ErrNotExist, claudeStarting},
		{"sign-in", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled, Registration: device}, nil, claudeSignIn},
		{"sign-in at the Hub page", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
			Registration: &agent.RegistrationView{State: proto.RegisterAwaitingLogin, Method: proto.SignInPage, Address: "https://hub/register/8f3k2m"}}, nil, claudeSignIn},
		{"provider choice", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
			Registration: &agent.RegistrationView{State: proto.RegisterAwaitingLogin, Providers: []proto.RegisterProvider{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}}}, nil, claudeSignIn},
		{"provider choice on the Hub page", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
			Registration: &agent.RegistrationView{State: proto.RegisterAwaitingLogin, Method: proto.SignInPage, Address: "https://hub/register/1",
				Providers: []proto.RegisterProvider{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}}}, nil, claudeSignIn},
		{"registration approval", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled, Registration: approval}, nil, claudeApproval},
		{"preparing", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled}, nil, claudeStarting},
		{"hub not verified", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
			Registration: &agent.RegistrationView{State: agent.RegistrationStopped, Error: agent.ErrRegisterHubUnverified.Error()}}, nil, claudeHubUnverified},
		{"rejected", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
			Registration: &agent.RegistrationView{State: agent.RegistrationRejected, Error: "rejected at https://user:secret-token@hub/x?token=secret-token"}}, nil, claudeRegStopped},
		{"expired", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
			Registration: &agent.RegistrationView{State: agent.RegistrationExpired, Error: "registration_expired: the registration request expired"}}, nil, claudeRegStopped},
		{"registration disabled", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
			Registration: &agent.RegistrationView{State: agent.RegistrationStopped, Error: "registration_disabled: Self-registration is not enabled on this Hub. Ask for an invitation code."}}, nil, claudeRegStopped},
		{"stopped, the code only named in the text", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
			Registration: &agent.RegistrationView{State: agent.RegistrationStopped, Error: "client_update_required: not registration_disabled: update the Worker"}}, nil, claudeRegStopped},
		{"stopped on this side", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
			Registration: &agent.RegistrationView{State: agent.RegistrationStopped, Error: "registration: the Hub's identity changed since the registration began"}}, nil, claudeRegStopped},
		{"approval page without HTTPS", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
			Registration: &agent.RegistrationView{State: proto.RegisterAwaitingApproval, Account: "alice@example.com", ConfirmationCode: "1",
				ApproveURL: "http://hub/register/1"}}, nil, claudeApproval},
		{"approval", "https://hub", agent.LiveStatusReply{State: "connected", Pending: &yes}, nil, claudeApproval},
		{"connected", "https://hub", agent.LiveStatusReply{State: "connected", Pending: &no, Name: "pc-claude-2"}, nil, claudeConnected},
		{"connected, the Hub knows the session", "https://hub", agent.LiveStatusReply{State: "connected", Pending: &no, Name: "pc-claude-2",
			HubSessionsKnown: true, HubSessions: []string{"app-0000", "app-1a2b"}}, nil, claudeConnected},
		{"connected, the Hub does not know the session yet", "https://hub", agent.LiveStatusReply{State: "connected", Pending: &no,
			HubSessionsKnown: true, HubSessions: []string{"app-0000"}}, nil, claudeStarting},
		{"unreachable", "https://hub", agent.LiveStatusReply{State: "backoff", LastError: "dial tcp: connection refused"}, nil, claudeUnreachable},
		{"key removed", "https://hub", agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
			Registration: &agent.RegistrationView{State: agent.RegistrationStopped, Error: "the Hub has removed this Worker's identity; it cannot register again with this key pair (run minion worker reset to start over with a new identity)"}}, nil, claudeRemoved},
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
			case claudeSignIn:
				if r := tc.reply.Registration; r.Address != "" && (st.SignInAddress == "" || !strings.Contains(st.NextStep, st.SignInAddress) ||
					st.SignInCode != r.SignInCode) {
					t.Errorf("sign-in %+v", st)
				}
				if r := tc.reply.Registration; r.SignInCode != "" && (st.SignInAddress != r.AddressComplete || !strings.Contains(st.NextStep, r.SignInCode)) {
					t.Errorf("device sign-in %+v", st)
				}
				if len(tc.reply.Registration.Providers) > 0 && !strings.Contains(st.NextStep, "A, B") {
					t.Errorf("providers %+v", st)
				}
				// A Hub page has no code; it needs a browser that reaches the Hub.
				if r := tc.reply.Registration; r.Address != "" && r.SignInCode == "" && !strings.Contains(st.NextStep, "reaches the Hub and trusts its certificate") {
					t.Errorf("Hub page sign-in %+v", st)
				}
			case claudeRegStopped:
				if strings.Contains(st.Detail, "secret-token") {
					t.Errorf("a credential reached the status: %+v", st)
				}
				// The next step fits the cause: a rejection is repeated for
				// 15 minutes, only a disabled registration needs the Hub's
				// policy, and other stops name no remedy of their own.
				want := map[string]string{agent.RegistrationRejected: "15 minutes", agent.RegistrationExpired: "expired",
					agent.RegistrationStopped: "reason in detail"}[tc.reply.Registration.State]
				if strings.HasPrefix(tc.reply.Registration.Error, "registration_disabled:") {
					want = "administrator enables it"
				}
				if !strings.Contains(st.NextStep, want) || (want != "administrator enables it" && strings.Contains(st.NextStep, "administrator")) {
					t.Errorf("stopped: next step %q, want %q", st.NextStep, want)
				}
			case claudeApproval:
				if r := tc.reply.Registration; r != nil && (st.Account != r.Account || st.ConfirmationCode != r.ConfirmationCode ||
					!strings.Contains(st.NextStep, "Registration requests")) {
					t.Errorf("approval %+v", st)
				}
				// Self-approval needs a Hub user linked to the sign-in.
				if r := tc.reply.Registration; r != nil && strings.HasPrefix(r.ApproveURL, "https://") && !strings.Contains(st.NextStep, "linked to this sign-in") {
					t.Errorf("approval without the linked-account rule %+v", st)
				}
				if r := tc.reply.Registration; r != nil && strings.HasPrefix(r.ApproveURL, "http://") && !strings.Contains(st.NextStep, "not an HTTPS address") {
					t.Errorf("no warning for a page without HTTPS: %+v", st)
				}
			case claudeHubUnverified:
				if !strings.Contains(st.NextStep, "hub_fingerprint") {
					t.Errorf("hub not verified %+v", st)
				}
			case claudeConnected:
				if st.Worker != "pc-claude-2" || !strings.Contains(st.NextStep, "pc-claude-2") {
					t.Errorf("connected %+v", st)
				}
			case claudeUnreachable:
				if !strings.Contains(st.Detail, "refused") {
					t.Errorf("unreachable %+v", st)
				}
			case claudeRemoved:
				if !strings.Contains(st.NextStep, "~/.minion-claude-app") || !strings.Contains(st.NextStep, "except config.json") {
					t.Errorf("removed %+v", st)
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

// In the mode claude, minion mcp is the extension: its ten tools, its own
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
	deps.claudeStart = func(string, string, int64) error { starts.Add(1); return nil }
	got, raw := rpc(t, deps, []string{"--allow-writes"}, listRequest,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"minion_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"workers_list","arguments":{}}}`)
	names := toolNamesOf(t, got[2])
	if len(names) != 10 || !names[mcp.StatusTool] || !names[mcp.ConnectTool] || !names[ops.OpSendText] || names[ops.OpSessionCreate] || names[ops.OpPipeRead] {
		t.Fatalf("tools %v", names)
	}
	if !strings.Contains(raw, "Call minion_status first") {
		t.Errorf("the server instructions are not the extension's: %s", raw)
	}
	var status struct {
		Structured appStatus `json:"structuredContent"`
	}
	if err := json.Unmarshal(got[3], &status); err != nil || status.Structured.State != claudeNoHub ||
		!strings.Contains(status.Structured.NextStep, "hub_url") || !strings.Contains(status.Structured.NextStep, "config.json") || status.Structured.Client != "h 1" {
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

// The status shows the six words of the Worker's fingerprint, which the Hub's
// registration request shows too, from the first answer on, and asks to
// compare them while the registration runs; never the key itself.
func TestClaudeStatusShowsTheWorkerFingerprint(t *testing.T) {
	state := filepath.Join(t.TempDir(), config.ClaudeStateDirName)
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	ep := &claudeEndpoint{stateDir: state, hub: "https://hub", name: "pc-claude", ver: "v0.33.2",
		local: &fakeStatus{reply: agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled}}}
	ep.setSession("app-1a2b")
	if st := ep.status(context.Background(), ""); st.WorkerFingerprint != "" {
		t.Fatalf("a fingerprint before the key exists: %+v", st)
	}
	key, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.SaveKey(filepath.Join(state, agent.WorkerKeyFile), key); err != nil {
		t.Fatal(err)
	}
	words := key.Fingerprint().Words()
	st := ep.status(context.Background(), "")
	if st.WorkerFingerprint != words || st.State != claudeStarting {
		t.Fatalf("starting: %+v, want the words %s", st, words)
	}
	for _, reg := range []*agent.RegistrationView{
		{State: proto.RegisterAwaitingLogin, Method: proto.SignInPage, Address: "https://hub/register/8f3k2m"},
		{State: proto.RegisterAwaitingApproval, Account: "alice@example.com", ConfirmationCode: "934-703", ApproveURL: "https://hub/register/8f3k2m"},
	} {
		ep.local = &fakeStatus{reply: agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled, Registration: reg}}
		st := ep.status(context.Background(), "")
		if st.WorkerFingerprint != words || !strings.Contains(st.NextStep, "Compare with the Worker fingerprint on the Hub") ||
			!strings.Contains(st.NextStep, words) {
			t.Errorf("%s: %+v", reg.State, st)
		}
		if reg.State == proto.RegisterAwaitingLogin && !strings.Contains(st.NextStep, "it shows the confirmation code") {
			t.Errorf("sign-in does not say where the confirmation code comes: %+v", st)
		}
		b, _ := json.Marshal(st)
		if strings.Contains(string(b), key.Fingerprint().String()) {
			t.Errorf("the full fingerprint is in the status: %s", b)
		}
	}
}

// Each installation of the plugin is a Worker of its own (Astra list item
// 4): the first one keeps the launcher's folder, a second one of the same
// user is given its own folder; an ordinary minion mcp and an app that names
// no data folder of this plugin are not changed.
func TestClaudeMCPStateDirOfItsInstallation(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, config.ClaudeStateDirName)
	dataA := filepath.Join(home, "a", "minion-app-patrick-1984")
	dataB := filepath.Join(home, "b", "minion-app-patrick-1984")
	stateOf := func(env map[string]string) string {
		t.Helper()
		lookup, err := claudeInstallationEnv(envFrom(env))
		if err != nil {
			t.Fatal(err)
		}
		v, _ := lookup("MINION_STATE_DIR")
		return v
	}
	claude := func(data string) map[string]string {
		return map[string]string{"MINION_MANAGED_HOST": "claude", "MINION_STATE_DIR": base, claudePluginDataEnv: data}
	}
	if got := stateOf(map[string]string{"MINION_STATE_DIR": base, claudePluginDataEnv: dataB}); got != base {
		t.Fatalf("an ordinary minion mcp: %q", got)
	}
	if got := stateOf(claude(dataA)); got != base {
		t.Fatalf("first installation: %q", got)
	}
	// An app without a data folder (Claude Desktop) is another installation.
	if got := stateOf(claude("")); got != base+"-unidentified" {
		t.Fatalf("no data folder: %q", got)
	}
	b := stateOf(claude(dataB))
	if b == base || !config.IsClaudeStateDir(b) || filepath.Dir(b) != home {
		t.Fatalf("second installation: %q", b)
	}
	if got := stateOf(claude(dataB)); got != b {
		t.Fatalf("second installation again: %q", got)
	}
	// The second installation's folder passes the settings of the mode.
	res := &config.Resolver{Role: config.ScopeWorker, LookupEnv: func(name string) (string, bool) {
		if name == "MINION_STATE_DIR" {
			return b, true
		}
		return envFrom(claude(dataB))(name)
	}}
	if core, err := config.ResolveWorkerCore(res); err != nil || core.StateDir != b {
		t.Fatalf("core %+v, %v", core, err)
	}
}
