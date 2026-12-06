package agent

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/term/claude"
)

// The Worker of a Claude app runs only what it needs: no terminal, keep,
// master, device control, pipe, presence, exporters or files, and no
// pre-start hook (an invitation enrollment).
func TestClaudeRegistryModules(t *testing.T) {
	r := NewClaudeRegistry()
	want := []string{ModuleLifecycle, ModuleCore, ModuleLogSinks, ModuleConnector, ModuleLocalAPI, ModuleOpServer, ModuleHubPipe, ModuleClaudeIdle}
	if got := r.Names(); !reflect.DeepEqual(got, want) {
		t.Fatalf("modules %v, want %v", got, want)
	}
	if hooks := r.PreStartNames(); len(hooks) != 0 {
		t.Fatalf("pre-start hooks %v", hooks)
	}
	// Every module but the idle stop is the normal Worker's own.
	for _, name := range want[:len(want)-1] {
		if !DefaultRegistry.has(name) {
			t.Errorf("module %s is not a module of the normal Worker", name)
		}
	}
	if DefaultRegistry.has(ModuleClaudeIdle) {
		t.Error("the normal Worker runs the idle stop of a Claude app")
	}
}

// A restricted executor serves (and announces) the listed ops only, also
// after a later module registers more, and announces no safeguard of an op
// it does not serve.
func TestRestrictedExecutorServesTheListOnly(t *testing.T) {
	e := newEnv(t)
	normal := e.ex.Features()
	for _, f := range []string{proto.FeatureAnswerReviewed, proto.FeaturePipeCausal, proto.FeatureSendTextSubmit, proto.FeatureSendTextAgentOnly} {
		if !slices.Contains(normal, f) {
			t.Fatalf("the normal executor lost the feature %s: %v", f, normal)
		}
	}
	e.ex.Restrict(ClaudeAppOps()...)
	e.ex.Handle(ops.OpWorkerUsage, func(context.Context, Request) (any, error) { return nil, nil })
	want := append([]string(nil), ClaudeAppOps()...)
	slices.Sort(want)
	if got := e.ex.Ops(); !reflect.DeepEqual(got, want) {
		t.Fatalf("ops %v, want %v", got, want)
	}
	for _, f := range e.ex.Features() {
		if slices.Contains([]string{proto.FeatureAnswerReviewed, proto.FeaturePipeCausal, proto.FeatureSendTextSubmit, proto.FeatureSendTextAgentOnly}, f) {
			t.Errorf("the restricted executor announces %s", f)
		}
	}
	if _, err := e.call(ops.OpSendText, allActions, map[string]any{"request_id": ops.NewUUIDv7(), "target": map[string]any{"session_name": "s"}, "text": "x"}); err == nil {
		t.Fatal("send_text ran on the restricted executor")
	}
}

// The calling session of a local request on the Worker of a Claude app is
// the session of the attach token the request names as its pane.
func TestSourceSessionOfAnAppConnection(t *testing.T) {
	app := claude.New()
	e := newEnv(t, func(c *Config) { c.Host = app })
	tok := strings.Repeat("b", claude.TokenLength)
	name, end, err := app.Attach(tok)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if got := e.ex.sourceSession(ctx, callerPane{Pane: tok}); got != name {
		t.Fatalf("source session %q, want %q", got, name)
	}
	// A pane id, a session name or an unknown token names nobody.
	for _, pane := range []string{"%1", name, strings.Repeat("c", claude.TokenLength)} {
		if got := e.ex.sourceSession(ctx, callerPane{Pane: pane, Socket: "/tmp/x"}); got != "" {
			t.Errorf("pane %q names %q", pane, got)
		}
	}
	end()
	if got := e.ex.sourceSession(ctx, callerPane{Pane: tok}); got != "" {
		t.Fatalf("a detached token still names %q", got)
	}
}

func TestAttachRestart(t *testing.T) {
	const own = "v0.26.1"
	cases := []struct {
		args AttachArgs
		hub  string
		want string
	}{
		{AttachArgs{Version: own, Hub: "https://hub"}, "https://hub", ""},
		{AttachArgs{Version: own, Hub: " https://hub "}, "https://hub", ""},
		{AttachArgs{Version: own, Hub: "https://other"}, "https://hub", "Hub address"},
		{AttachArgs{Version: own, Hub: ""}, "https://hub", "Hub address"},
		{AttachArgs{Version: "v0.26.2", Hub: "https://hub"}, "https://hub", "build"},
		{AttachArgs{Version: "v0.26.0", Hub: "https://hub"}, "https://hub", ""},
		{AttachArgs{Version: "dev", Hub: "https://hub"}, "https://hub", "build"},
		{AttachArgs{Version: "", Hub: "https://hub"}, "https://hub", ""},
	}
	for _, tc := range cases {
		if got := attachRestart(tc.args, tc.hub, own); got != tc.want {
			t.Errorf("attachRestart(%+v, %q) = %q, want %q", tc.args, tc.hub, got, tc.want)
		}
	}
	if got := attachRestart(AttachArgs{Version: "v0.26.1"}, "", "dev"); got != "build" {
		t.Errorf("a release attaching to a development build: %q", got)
	}
}

// The Worker stops ClaudeIdleStop after the last connection detached, not
// while one is attached, and a new attachment cancels a pending stop.
func TestClaudeIdleStop(t *testing.T) {
	var (
		mu      sync.Mutex
		pending []func()
		stopped int
		count   int
	)
	af := func(d time.Duration, f func()) func() bool {
		if d != time.Minute {
			t.Errorf("idle stop after %s", d)
		}
		mu.Lock()
		defer mu.Unlock()
		i := len(pending)
		pending = append(pending, f)
		return func() bool { mu.Lock(); defer mu.Unlock(); pending[i] = nil; return true }
	}
	fire := func() { // every pending timer fires once
		mu.Lock()
		fs := slices.Clone(pending)
		clear(pending)
		mu.Unlock()
		for _, f := range fs {
			if f != nil {
				f()
			}
		}
	}
	i := &idleStop{after: time.Minute, afterFunc: af, still: func() bool { return count == 0 }, stop: func() { stopped++ }}
	i.set(0) // started without a connection
	count = 1
	i.set(1) // one attaches: the stop is cancelled
	fire()
	if stopped != 0 {
		t.Fatal("stopped while a connection was attached")
	}
	count = 0
	i.set(0)
	i.set(0) // a second report does not start a second timer
	fire()
	if stopped != 1 {
		t.Fatalf("stopped %d times after the last detach", stopped)
	}
	// A timer that fires just after a new attachment does not stop.
	i.set(0)
	count = 1
	fire()
	if stopped != 1 {
		t.Fatal("stopped although a connection attached in the meantime")
	}
	// Ending the module after the timer fired, or with one pending, is safe.
	i.end()
	count = 0
	i.set(0)
	i.end()
	fire()
	if stopped != 1 {
		t.Fatal("a stop fired after the module ended")
	}
}

// Two connections that detach at once may report their counts in the other
// order: the late report of the first (one left) must not cancel the stop
// that the last detach armed. A timer that fired before it was cancelled
// and runs late does not stop the Worker early (gate v3 finding 5).
func TestClaudeIdleStopOrdersReports(t *testing.T) {
	var (
		timers  []func()
		stopped int
		count   int
		late    bool // a cancel comes too late: the timer fired already
	)
	af := func(_ time.Duration, f func()) func() bool {
		n := len(timers)
		timers = append(timers, f)
		return func() bool {
			if late {
				return false
			}
			timers[n] = func() {}
			return true
		}
	}
	i := &idleStop{after: time.Minute, afterFunc: af, still: func() bool { return count == 0 }, stop: func() { stopped++ }}
	count = 0
	i.set(0) // the last detach
	i.set(1) // the late report of the first detach
	for _, f := range timers {
		f()
	}
	if stopped != 1 {
		t.Fatal("a stale report kept the Worker running without a connection")
	}

	// A timer that fired while a connection attached and detached again
	// runs late: it belongs to an earlier idle period and does nothing; the
	// timer of the new idle period stops the Worker.
	stopped, timers, late = 0, nil, true
	i.set(0)
	count = 1
	i.set(1)
	count = 0
	i.set(0)
	if len(timers) != 2 {
		t.Fatalf("%d timers", len(timers))
	}
	timers[0]()
	if stopped != 0 {
		t.Fatal("a timer of an earlier idle period stopped the Worker")
	}
	timers[1]()
	if stopped != 1 {
		t.Fatal("the timer of the current idle period did not stop the Worker")
	}
}

func TestClaudeUpdateBlock(t *testing.T) {
	b := ManagedUpdateBlock(config.ManagedHost{Claude: true})
	if !strings.Contains(b, "Minion plugin of the Claude app") || len(b) > 160 {
		t.Fatalf("block %q", b)
	}
}

// Removed in the Hub, the Worker of a Claude app stops, so that the
// extension starts it again and it asks to be admitted; a normal Worker keeps
// running as before.
func TestClaudeWorkerStopsWhenRemoved(t *testing.T) {
	log := &logBuf{}
	l := slog.New(slog.NewTextHandler(log, nil))
	if f := claudeRevoked(Settings{}, l, func() { t.Fatal("a normal Worker stopped") }); f != nil {
		t.Fatal("a normal Worker has a revoke hook")
	}
	stopped := false
	f := claudeRevoked(Settings{WorkerCore: config.WorkerCore{Managed: config.ManagedHost{Claude: true}}}, l, func() { stopped = true })
	f()
	if !stopped || !strings.Contains(log.String(), "removed by the Hub") {
		t.Fatalf("stopped %v, log %s", stopped, log.String())
	}
}

// The app's tools name the two stops they have a step for: a Hub this
// computer cannot verify, and a key the Hub removed.
func TestClaudeRegistrationCause(t *testing.T) {
	for _, c := range []struct {
		v    RegistrationView
		want string
	}{
		{RegistrationView{State: RegistrationStopped, Error: ErrRegisterHubUnverified.Error()}, ClaudeCauseHubUnverified},
		{RegistrationView{State: RegistrationStopped, Error: errRegisterKeyRevoked.Error()}, ClaudeCauseKeyRevoked},
		{RegistrationView{State: RegistrationStopped, Error: "something else"}, ""},
		{RegistrationView{State: RegistrationRejected, Error: errRegisterKeyRevoked.Error()}, ""},
		{RegistrationView{State: proto.RegisterAwaitingLogin}, ""},
	} {
		if got := ClaudeRegistrationCause(c.v); got != c.want {
			t.Errorf("%+v: %q, want %q", c.v, got, c.want)
		}
	}
}

// The Worker of a Claude app leaves the provider choice to the Hub's
// registration page: it asks nothing, shows the page's address with the
// providers, and goes on with the Hub's next frame.
func TestClaudeRegisterProviderChoiceOnTheHubPage(t *testing.T) {
	h := newStubRegHub(t)
	w := newCodeWorker(t, "")
	r := w.registerer(t, h.url(), expecting(h.expect()), func(c *RegisterConfig) { c.PageChoice = true })
	done, cancel := startRegister(r)
	defer cancel()
	c := h.next(t)
	provs := []proto.RegisterProvider{{ID: "default", Name: "Example ID"}, {ID: "corp", Name: "Corp ID"}}
	c.pending(proto.RegisterPending{RequestID: "req-1", RequestNonce: regNonceText, State: proto.RegisterAwaitingLogin, Providers: provs})
	v := waitView(t, r.Status(), func(v RegistrationView) bool { return len(v.Providers) > 0 })
	if v.Method != proto.SignInPage || v.Address != registrationPageAddress(h.url(), "req-1") || !strings.HasSuffix(v.Address, "/register/req-1") ||
		!strings.HasPrefix(v.Address, "http") {
		t.Fatalf("view %+v", v)
	}
	if err := r.Status().Choose("corp"); !errors.Is(err, ErrNoProviderChoice) {
		t.Fatalf("the Worker asked for a choice: %v", err)
	}
	c.pending(approvalFrame("req-1"))
	waitView(t, r.Status(), inState(proto.RegisterAwaitingApproval))
	c.welcome()
	if out := waitRun(t, done); out.err != nil {
		t.Fatal(out.err)
	}
	for in, want := range map[string]string{"wss://hub.example/": "https://hub.example/register/r", "https://u:p@hub.example/base?x=1": "https://hub.example/base/register/r"} {
		if got := registrationPageAddress(in, "r"); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
