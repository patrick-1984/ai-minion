package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/mcp"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// minion_connect keeps the Hub address (and the fingerprint) in the private
// config file of the installation, wakes the attachment loop and answers
// with the status; it refuses what it cannot use.
func TestClaudeConnect(t *testing.T) {
	old := claudeConnectWait
	claudeConnectWait = 100 * time.Millisecond
	t.Cleanup(func() { claudeConnectWait = old })
	newEP := func(local *fakeStatus) *claudeEndpoint {
		return &claudeEndpoint{stateDir: filepath.Join(t.TempDir(), config.ClaudeStateDirName), name: "pc-claude", ver: "v0.28.0",
			hubSet: make(chan struct{}, 1), local: local, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	}
	ctx := context.Background()
	var fp string

	ep := newEP(&fakeStatus{err: os.ErrNotExist})
	for _, a := range []mcp.ConnectArgs{{}, {HubURL: "hub.example"}, {HubURL: "https://user:pw@hub.example"},
		{HubURL: "https://hub.example", HubFingerprint: "not a fingerprint"}} {
		if _, err := ep.connect(ctx, "", a); err == nil {
			t.Errorf("connect(%+v) was accepted", a)
		}
	}
	if _, err := os.Stat(filepath.Join(ep.stateDir, config.WorkerConfigFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a refused call wrote the config file")
	}
	key, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	fp = key.Fingerprint().String()
	before := ep.started
	v, err := ep.connect(ctx, "claude-ai 1", mcp.ConnectArgs{HubURL: " https://hub.example ", HubFingerprint: fp})
	if err != nil {
		t.Fatal(err)
	}
	if st, ok := v.(appStatus); !ok || st.Hub != "https://hub.example" || st.State != claudeStarting {
		t.Fatalf("answer %+v", v)
	}
	if hub, started := ep.settings(); hub != "https://hub.example" || started <= before {
		t.Fatalf("settings %q %d", hub, started)
	}
	select {
	case <-ep.hubSet:
	default:
		t.Fatal("the attachment loop was not woken")
	}
	path := filepath.Join(ep.stateDir, config.WorkerConfigFile)
	f, err := config.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := f.Lookup(config.KeyServer); !ok || v != "https://hub.example" {
		t.Fatalf("server %q", v)
	}
	if v, _, _ := f.Lookup(config.KeyHubFingerprint); v != fp {
		t.Fatalf("hub_fingerprint %q, want %q", v, fp)
	}
	if runtime.GOOS != "windows" {
		for p, want := range map[string]os.FileMode{path: 0o600, ep.stateDir: 0o700} {
			if info, err := os.Stat(p); err != nil || info.Mode().Perm() != want {
				t.Fatalf("%s: %v %v", p, info.Mode(), err)
			}
		}
	}

	// Equivalent addresses keep the fingerprint; another Hub drops it.
	if _, err := ep.connect(ctx, "", mcp.ConnectArgs{HubURL: "wss://hub.example"}); err != nil {
		t.Fatal(err)
	}
	if st := ep.storedHubSettings(); st.fp != fp {
		t.Fatalf("an equivalent address dropped the fingerprint: %+v", st)
	}
	if _, err := ep.connect(ctx, "", mcp.ConnectArgs{HubURL: "https://other.example"}); err != nil {
		t.Fatal(err)
	}
	if st := ep.storedHubSettings(); st.fp != "" || st.hub != "https://other.example" {
		t.Fatalf("another Hub kept the old fingerprint: %+v", st)
	}

	// The plugin's option wins: another address is refused.
	opt := newEP(&fakeStatus{err: os.ErrNotExist})
	opt.hub, opt.fromOption = "https://option.example", true
	if _, err := opt.connect(ctx, "", mcp.ConnectArgs{HubURL: "https://hub.example"}); err == nil || !strings.Contains(err.Error(), "option") {
		t.Fatalf("option: %v", err)
	}
	// Another spelling of the option's address, with its path, is that
	// address (fingerprint recovery from the status's advice); the
	// configured spelling stays in effect. The origin alone is another Hub.
	pre := newEP(&fakeStatus{err: os.ErrNotExist})
	pre.hub, pre.fromOption = "https://hub.example/minion/", true
	for _, a := range []mcp.ConnectArgs{{HubURL: "https://hub.example/minion", HubFingerprint: fp}, {HubURL: "wss://hub.example/minion/"}} {
		if _, err := pre.connect(ctx, "", a); err != nil {
			t.Fatalf("option, same address %+v: %v", a, err)
		}
		if hub, _ := pre.settings(); hub != "https://hub.example/minion/" {
			t.Fatalf("option, same address %+v: the address in effect is %q", a, hub)
		}
	}
	if st := pre.storedHubSettings(); st.fp != fp {
		t.Fatalf("option, same address: the fingerprint was not kept: %+v", st)
	}
	if _, err := pre.connect(ctx, "", mcp.ConnectArgs{HubURL: "https://hub.example", HubFingerprint: fp}); err == nil ||
		!strings.Contains(err.Error(), "path after the host") {
		t.Fatalf("option, origin only: %v", err)
	}
	// A Worker connected to its Hub does not move to another one.
	no := false
	conn := newEP(&fakeStatus{reply: agent.LiveStatusReply{State: string(agent.ConnConnected), Pending: &no}})
	conn.hub = "https://first.example"
	if _, err := conn.connect(ctx, "", mcp.ConnectArgs{HubURL: "https://hub.example"}); err == nil || !strings.Contains(err.Error(), "joined") {
		t.Fatalf("connected: %v", err)
	}
	if err := conn.saveHubSettings("https://first.example", fp); err != nil {
		t.Fatal(err)
	}
	// The same call again (a lost answer) answers with the status.
	for _, a := range []mcp.ConnectArgs{{HubURL: "https://first.example"}, {HubURL: "https://first.example/", HubFingerprint: fp}} {
		if v, err := conn.connect(ctx, "", a); err != nil || v.(appStatus).Hub != "https://first.example" {
			t.Fatalf("same Hub %+v: %v %v", a, v, err)
		}
	}
	// A registration that waits keeps its Hub too.
	wait := newEP(&fakeStatus{reply: agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
		Registration: &agent.RegistrationView{State: "awaiting_login", Address: "https://idp.example/device"}}})
	wait.hub = "https://first.example"
	if err := wait.saveHubSettings("https://first.example", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := wait.connect(ctx, "", mcp.ConnectArgs{HubURL: "https://hub.example"}); err == nil || !strings.Contains(err.Error(), "waits") {
		t.Fatalf("waiting: %v", err)
	}
}

// Another conversation's minion_connect that changes the address ends this
// process's attachment to the Worker of the old address.
func TestClaudeReloadEndsTheAttachmentOfAnotherHub(t *testing.T) {
	ep := &claudeEndpoint{stateDir: filepath.Join(t.TempDir(), config.ClaudeStateDirName), hub: "https://old.example", hubSet: make(chan struct{}, 1),
		log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := ep.saveHubSettings("https://new.example", ""); err != nil {
		t.Fatal(err)
	}
	ended := false
	ep.cancelAttach = func() { ended = true }
	ep.reloadHub()
	if hub, _ := ep.settings(); hub != "https://new.example" || !ended {
		t.Fatalf("hub %q, attachment ended %v", hub, ended)
	}
}

// claudeStoreWith writes the state database of an installation with an
// enrollment pinned to hubPub, or with a registration record for recordHub.
func claudeStoreWith(t *testing.T, stateDir string, hubPub []byte, recordHub string) {
	t.Helper()
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()
	if recordHub == "" {
		if err := s.SaveEnrollment(ctx, store.Enrollment{HubPub: hubPub, WorkerID: "w1", Name: "pc-claude"}); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := s.SaveRegisterResume(ctx, store.RegisterResume{HubURL: recordHub, RootPub: hubPub, Serial: 1, CertSHA256: make([]byte, 32),
		Basis: store.RegisterBasisTLS, RequestID: "r1", Nonce: make([]byte, 32), State: store.RegisterAwaitingLogin}); err != nil {
		t.Fatal(err)
	}
}

// The fingerprint given to minion_connect is compared as a fingerprint with
// the Hub the Worker is bound to, not as text: other letter case or
// separators, or a Hub that was trusted by its certificate (no fingerprint
// text kept), give the ordinary status, not the advice to delete the Worker
// (v0.28.1 final review finding 8).
func TestClaudeConnectComparesFingerprintsAsIdentities(t *testing.T) {
	ctx := context.Background()
	key, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	words := key.Fingerprint().Words()
	other, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	no := false
	newEP := func() *claudeEndpoint {
		ep := &claudeEndpoint{stateDir: filepath.Join(t.TempDir(), config.ClaudeStateDirName), name: "pc-claude", ver: "v0.28.0",
			hubSet: make(chan struct{}, 1), hub: "https://hub.example", log: slog.New(slog.NewTextHandler(io.Discard, nil)),
			local: &fakeStatus{reply: agent.LiveStatusReply{State: string(agent.ConnConnected), Pending: &no}}}
		return ep
	}
	// Stored text in another spelling, no stored identity.
	ep := newEP()
	if err := ep.saveHubSettings("https://hub.example", words); err != nil {
		t.Fatal(err)
	}
	spelled := strings.ToUpper(strings.ReplaceAll(words, "-", " "))
	if _, err := ep.connect(ctx, "", mcp.ConnectArgs{HubURL: "https://hub.example", HubFingerprint: spelled}); err != nil {
		t.Fatalf("the same words in capitals: %v", err)
	}
	// No stored text, but an enrollment pinned to the Hub's key.
	ep = newEP()
	if err := ep.saveHubSettings("https://hub.example", ""); err != nil {
		t.Fatal(err)
	}
	claudeStoreWith(t, ep.stateDir, key.Public(), "")
	if _, err := ep.connect(ctx, "", mcp.ConnectArgs{HubURL: "https://hub.example", HubFingerprint: spelled}); err != nil {
		t.Fatalf("the enrolled Hub's own fingerprint: %v", err)
	}
	if _, err := ep.connect(ctx, "", mcp.ConnectArgs{HubURL: "https://hub.example", HubFingerprint: other.Fingerprint().String()}); err == nil {
		t.Fatal("another Hub's fingerprint was taken as the enrolled Hub")
	}
}

// A registration that stopped keeps its record, which binds the
// installation to its Hub: minion_connect refuses another Hub before it
// changes the config file (v0.28.1 final review finding 4).
func TestClaudeConnectKeepsTheHubOfAStoppedRegistration(t *testing.T) {
	ctx := context.Background()
	key, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	ep := &claudeEndpoint{stateDir: filepath.Join(t.TempDir(), config.ClaudeStateDirName), name: "pc-claude", ver: "v0.28.0",
		hubSet: make(chan struct{}, 1), hub: "https://b.example", log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		local: &fakeStatus{reply: agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled,
			Registration: &agent.RegistrationView{State: agent.RegistrationStopped, Error: "several providers"}}}}
	if err := ep.saveHubSettings("https://b.example", ""); err != nil {
		t.Fatal(err)
	}
	claudeStoreWith(t, ep.stateDir, key.Public(), "https://a.example")
	for _, hub := range []string{"https://b.example", "https://c.example"} {
		if _, err := ep.connect(ctx, "", mcp.ConnectArgs{HubURL: hub}); err == nil || !strings.Contains(err.Error(), "keeps a registration") {
			t.Fatalf("connect %s: %v", hub, err)
		}
	}
	if st := ep.storedHubSettings(); st.hub != "https://b.example" {
		t.Fatalf("the config file changed: %+v", st)
	}
}

// attachFake is a Worker whose attach stream runs during before it answers
// with session.
type attachFake struct {
	fakeStatus
	during  func()
	session string
}

func (f *attachFake) Stream(ctx context.Context, op string, args any, on func(json.RawMessage) error) (json.RawMessage, error) {
	if op != agent.OpLocalAttach {
		return f.fakeStatus.Stream(ctx, op, args, on)
	}
	f.during()
	b, _ := json.Marshal(agent.AttachReply{Session: f.session})
	return nil, on(b)
}

// Readiness and the sign-in belong to the attachment of the current Hub
// address: after another conversation set another address, the session of
// the old Worker no longer counts, the old Worker's sign-in is not shown,
// and a session the old attachment hands over late is not taken (v0.28.1
// final review finding 1).
func TestClaudeStatusBindsToTheAttachmentOfTheCurrentHub(t *testing.T) {
	signIn := &agent.RegistrationView{State: proto.RegisterAwaitingLogin, Method: proto.SignInDevice, Address: "https://idp.a.example/device",
		SignInCode: "WDJB-MJHT"}
	ep := &claudeEndpoint{stateDir: filepath.Join(t.TempDir(), config.ClaudeStateDirName), name: "pc-claude", ver: "v0.28.0",
		hubSet: make(chan struct{}, 1), hub: "https://a.example", log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		local: &fakeStatus{reply: agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled, Registration: signIn}}}
	ep.setSession("app-1a2b")
	if st := ep.status(context.Background(), ""); st.State != claudeSignIn {
		t.Fatalf("before the change: %+v", st)
	}
	if err := ep.saveHubSettings("https://b.example", ""); err != nil {
		t.Fatal(err)
	}
	st := ep.status(context.Background(), "")
	if st.State != claudeStarting || st.SignInAddress != "" || st.SignInCode != "" || st.Hub != "https://b.example" {
		t.Fatalf("after another conversation set Hub B: %+v", st)
	}
	if ep.ready(context.Background()) == nil {
		t.Fatal("ready with the session of the old Hub's Worker")
	}

	// A session handed over by an attachment of the old address is not taken.
	fake := &attachFake{session: "app-1a2b"}
	late := &claudeEndpoint{stateDir: filepath.Join(t.TempDir(), config.ClaudeStateDirName), name: "pc-claude", ver: "v0.28.0",
		hubSet: make(chan struct{}, 1), hub: "https://a.example", log: slog.New(slog.NewTextHandler(io.Discard, nil)), local: fake}
	fake.during = func() {
		late.mu.Lock()
		late.setHubLocked("https://b.example")
		late.mu.Unlock()
	}
	if _, attached, _ := late.attachOnce(context.Background()); attached {
		t.Fatal("a session of the old Hub's attachment was taken")
	}
}

// minion_connect stops only the Worker it inspected: a replacement that
// another conversation started meanwhile is not stopped (v0.28.1 final
// review finding 3, the part of the stop).
func TestClaudeConnectStopsOnlyTheInspectedWorker(t *testing.T) {
	old := claudeConnectWait
	claudeConnectWait = 50 * time.Millisecond
	t.Cleanup(func() { claudeConnectWait = old })
	local := &fakeStatus{reply: agent.LiveStatusReply{State: "idle", Reason: agent.ReasonNotEnrolled, Instance: "inst-1"}}
	dir := t.TempDir()
	ep := &claudeEndpoint{stateDir: filepath.Join(dir, config.ClaudeStateDirName), socket: filepath.Join(dir, "none.sock"), name: "pc-claude",
		ver: "v0.28.0", hubSet: make(chan struct{}, 1), log: slog.New(slog.NewTextHandler(io.Discard, nil)), local: local}
	if _, err := ep.connect(context.Background(), "", mcp.ConnectArgs{HubURL: "https://hub.example"}); err != nil {
		t.Fatal(err)
	}
	if got := local.argsOf(agent.OpLocalStop); !strings.Contains(got, `"instance":"inst-1"`) {
		t.Fatalf("stop args %s", got)
	}
}

// After a verified rotation of the Hub's key, the fingerprint the Worker was
// checked with still names its Hub, as at the Worker's own start: given to
// minion_connect it answers with the status (v0.33.1 gate finding 13).
func TestClaudeConnectTakesTheFingerprintOfARotatedHub(t *testing.T) {
	ctx := context.Background()
	oldKey, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	newKey, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	oldFP := oldKey.Fingerprint().String()
	no := false
	for _, savedFP := range []string{oldFP, ""} {
		ep := &claudeEndpoint{stateDir: filepath.Join(t.TempDir(), config.ClaudeStateDirName), name: "pc-claude", ver: "v0.28.0",
			hubSet: make(chan struct{}, 1), hub: "https://hub.example", log: slog.New(slog.NewTextHandler(io.Discard, nil)),
			local: &fakeStatus{reply: agent.LiveStatusReply{State: string(agent.ConnConnected), Pending: &no}}}
		if err := ep.saveHubSettings("https://hub.example", savedFP); err != nil {
			t.Fatal(err)
		}
		s, err := store.Open(ep.stateDir)
		if err != nil {
			t.Fatal(err)
		}
		err = s.SaveEnrollment(ctx, store.Enrollment{HubPub: newKey.Public(), WorkerID: "w1", Name: "pc-claude",
			HubCheck: store.HubCheckFingerprint, HubCheckAnchor: oldFP})
		_ = s.Close()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ep.connect(ctx, "", mcp.ConnectArgs{HubURL: "https://hub.example", HubFingerprint: oldFP}); err != nil {
			t.Fatalf("saved %q: the fingerprint the Hub was checked with: %v", savedFP, err)
		}
	}
}

// A retained registration bound to Hub A while config.json names Hub B:
// minion_connect with A repairs config.json, the way out its refusal of B
// names (v0.33.1 gate finding 12).
func TestClaudeConnectRepairsTheAddressOfARetainedRegistration(t *testing.T) {
	old := claudeConnectWait
	claudeConnectWait = 50 * time.Millisecond
	t.Cleanup(func() { claudeConnectWait = old })
	ctx := context.Background()
	key, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ep := &claudeEndpoint{stateDir: filepath.Join(dir, config.ClaudeStateDirName), socket: filepath.Join(dir, "none.sock"), name: "pc-claude",
		ver: "v0.28.0", hubSet: make(chan struct{}, 1), hub: "https://b.example", log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		local: &fakeStatus{err: os.ErrNotExist}}
	if err := ep.saveHubSettings("https://b.example", ""); err != nil {
		t.Fatal(err)
	}
	claudeStoreWith(t, ep.stateDir, key.Public(), "https://a.example")
	if _, err := ep.connect(ctx, "", mcp.ConnectArgs{HubURL: "https://b.example"}); err == nil {
		t.Fatal("Hub B was taken over the registration bound to A")
	}
	if _, err := ep.connect(ctx, "", mcp.ConnectArgs{HubURL: "https://a.example", HubFingerprint: key.Fingerprint().String()}); err != nil {
		t.Fatalf("Hub A of the registration: %v", err)
	}
	if st := ep.storedHubSettings(); st.hub != "https://a.example" {
		t.Fatalf("config.json was not repaired: %+v", st)
	}
	other, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := ep.saveHubSettings("https://b.example", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := ep.connect(ctx, "", mcp.ConnectArgs{HubURL: "https://a.example", HubFingerprint: other.Fingerprint().String()}); err == nil {
		t.Fatal("another Hub's fingerprint repaired the address")
	}
}
