package agent

// The Worker of one Claude desktop app installation (managed_host claude,
// A136). The Claude desktop app starts the local server of the Minion app plugin
// ("minion mcp" in the mode claude) once per surface; every such process
// attaches to this Worker over the installation's control socket, and each
// attachment is one session of the Worker (term/claude). The Worker is an
// ordinary Worker on the wire: it pairs, is approved, granted and removed like
// any other, and the Hub decides every call it forwards. It differs in what
// runs: no terminal, no keep list, no master lane, no device control, no pipe,
// no presence record, no usage exporters, no file transfer and no self-update
// ([NewClaudeRegistry]); it serves only its session listing, the status card
// of a session and its share rule ([ClaudeAppOps]); its pairing code stays in
// the private status of its socket while Admit by words stays possible; and
// it stops [ClaudeIdleStop] after the last connection detached.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/version"
	"github.com/patrick-1984/ai-minion/internal/worker/localapi"
	"github.com/patrick-1984/ai-minion/internal/worker/term/claude"
)

// ClaudeAppOps are the only catalog ops the Worker of a Claude app serves to
// the Hub: the listing of its sessions (the app's connections), the status
// card of a session (session_snapshot, session_capture: a session of the app
// has no screen, term/claude) and its share rule. A session of the app takes
// no input.
func ClaudeAppOps() []string {
	return []string{ops.OpSessionsList, ops.OpSessionSnapshot, ops.OpSessionCapture, ops.OpShareGet, ops.OpShareSet}
}

// claudeLocalOps are the ops the local socket of the Worker of a Claude app
// serves besides [OpLocalAttach]: its status, stop and reconnect, who can
// access it (read only, for minion worker status), and the
// session work of the extension's tools, which the Worker forwards to the Hub
// when it names another Worker (local_forward.go).
var claudeLocalOps = map[string]bool{
	OpLocalStatus: true, OpLocalStop: true, OpLocalReconnect: true, OpLocalAccess: true,
	ops.OpWorkersList: true, ops.OpSessionsList: true, ops.OpSessionSnapshot: true, ops.OpSessionCapture: true,
	ops.OpSendText: true, ops.OpSendKeys: true, ops.OpAnswer: true, ops.OpSetTask: true,
}

// claudeOwnOps are the ops of [claudeLocalOps] the Worker of a Claude app
// answers itself; every other one is session work, served only when it names
// another Worker and so goes to the Hub, which decides it by the grants.
var claudeOwnOps = map[string]bool{OpLocalStatus: true, OpLocalStop: true, OpLocalReconnect: true, OpLocalAccess: true}

// claudeForwardFeatures are the features a request of the extension may rely
// on when it names another Worker: the Worker of a Claude app forwards it to
// the Hub as it is, and the Hub routes it only to a target Worker that
// announces them (ops.RequiredFeatures). They are no features of the app
// Worker as a target, which serves no write.
var claudeForwardFeatures = []string{proto.FeatureAnswerReviewed, proto.FeatureSendTextSubmit, proto.FeatureTextVerbatim}

// OpLocalAttach is the op of the local socket of the Worker of a Claude app
// that attaches one process of the extension (one connection of the app). It
// is local only, never a catalog op. Args: [AttachArgs]. The Worker answers
// with one progress element ([AttachReply]) and then holds the request open:
// the connection is attached until the process closes it or the Worker
// stops.
const OpLocalAttach = "claude_attach"

// AttachArgs are the arguments of [OpLocalAttach].
type AttachArgs struct {
	// Token is the random token of the process (claude.TokenLength
	// lower-case hex digits). The process sends it as the pane of its later
	// requests, which maps them to its session.
	Token string `json:"token"`
	// Version is the Minion build of the process.
	Version string `json:"version"`
	// Hub is the Hub address the process was given ("" when none).
	Hub string `json:"hub"`
	// Started is when the process started (Unix nanoseconds): the app hands
	// its current settings to every process it starts, so the latest start
	// carries the settings that apply ([claudeTakeover]). 0 is a process that
	// was told that newer settings apply: it never restarts the Worker.
	Started int64 `json:"started,omitempty"`
}

// AttachReply is a progress element of [OpLocalAttach]: the session of the
// connection, or Restart when the Worker stops so that the process starts it
// again with its own build or Hub address (Reason says which), or Superseded
// when a process started later with another Hub address or a newer build
// took the Worker over (or does so later, as a further element on the held
// request): the process then never starts or restarts the Worker again.
type AttachReply struct {
	Session    string `json:"session,omitempty"`
	Restart    bool   `json:"restart,omitempty"`
	Superseded bool   `json:"superseded,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// claudeTakeover orders the processes of one installation that attach with
// another Hub address (gate v3 finding 3): a process that still runs with
// the old address after the person changed it, and one the app started with
// the new address, would otherwise make the Worker restart for each other in
// turn. The process that started last wins; an older one is told that newer
// settings apply (Superseded) and stops starting or restarting the Worker.
// A newer build always wins, as before, and the older processes are told so
// too. The Worker keeps this for its lifetime only.
type claudeTakeover struct {
	mu sync.Mutex
	// newest is the latest start of a process that attached, at least the
	// start of the process that started this Worker ([ClaudeLaunchedEnv]):
	// a process that started before that one has no newer settings than the
	// ones the Worker runs with, also when it attaches first.
	newest int64
	// over is closed when a process takes the Worker over.
	over chan struct{}
	// held counts the attachments that hold a request of the local socket
	// open ([claudeMaxAttached]).
	held int
}

// claudeMaxAttached bounds the attachments held at once: each holds one of
// the local socket's connections (localapi.DefaultMaxConns), and the ones
// left over keep status, stop and the session work of the attached
// processes answering.
const claudeMaxAttached = localapi.DefaultMaxConns - 16

// hold counts one more held attachment; false when [claudeMaxAttached] are
// held. release ends it.
func (t *claudeTakeover) hold() (release func(), ok bool) {
	if t == nil {
		return func() {}, true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.held >= claudeMaxAttached {
		return nil, false
	}
	t.held++
	var once sync.Once
	return func() {
		once.Do(func() {
			t.mu.Lock()
			t.held--
			t.mu.Unlock()
		})
	}, true
}

func newClaudeTakeover(launcherStarted int64) *claudeTakeover {
	return &claudeTakeover{newest: launcherStarted, over: make(chan struct{})}
}

// ClaudeLaunchedEnv is the variable through which the process that starts
// the Worker of a Claude app installation hands it when it started (Unix
// nanoseconds), so that the Worker orders the processes that attach against
// it from its first attachment on. Only that process sets it, for its own
// child.
const ClaudeLaunchedEnv = "MINION_CLAUDE_LAUNCHED"

// claudeLaunchStarted reads [ClaudeLaunchedEnv]; 0 when it is missing or not
// a number.
func claudeLaunchStarted() int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(os.Getenv(ClaudeLaunchedEnv)), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// attached records the start of a process that attached and returns the
// channel that is closed when another process takes the Worker over.
func (t *claudeTakeover) attached(started int64) <-chan struct{} {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.newest = max(t.newest, started)
	return t.over
}

// takeOver reports whether a process that started at started may make the
// Worker restart for its settings: always for a newer build, for another Hub
// address only when it started after every process that attached. On true
// every attached process is told.
func (t *claudeTakeover) takeOver(started int64, always bool) bool {
	if t == nil {
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !always && started <= t.newest {
		return false
	}
	select {
	case <-t.over:
	default:
		close(t.over)
	}
	return true
}

// claudeHubOf is the Hub address a Worker of a Claude app started with: the
// value of the setting server, as the extension handed it over.
func claudeHubOf(s Settings) string {
	if !s.Managed.Claude || s.Resolver == nil {
		return ""
	}
	r, err := s.Resolver.Resolve(config.KeyServer)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(r.Value)
}

// attach serves [OpLocalAttach].
func (l localExecutor) attach(ctx context.Context, raw json.RawMessage, progress func(json.RawMessage)) (json.RawMessage, error) {
	var a AttachArgs
	if err := json.Unmarshal(raw, &a); err != nil || !claude.ValidToken(a.Token) {
		return nil, apiErr(proto.CodeInvalidArgument, "", "the attach takes {\"token\": <32 lower-case hex digits>, \"version\": ..., \"hub\": ...}")
	}
	if reason := attachRestart(a, l.appHub, version.Version); reason != "" {
		// An older build never restarts this Worker: it would start it again
		// with its own older program. A newer build always may, also with
		// another Hub address.
		order := attachBuildOrder(a.Version, version.Version)
		if order < 0 || !l.takeover.takeOver(a.Started, order > 0) {
			l.log.Info("an extension process of an older build or that started before the attached ones asked for another Hub address: it is told that newer settings apply")
			b, _ := json.Marshal(AttachReply{Superseded: true, Reason: reason})
			progress(b)
			return json.RawMessage(`{}`), nil
		}
		l.log.Info("an extension process with another "+reason+" attached: the Worker stops so that it starts again with it", "reason", reason)
		b, _ := json.Marshal(AttachReply{Restart: true, Reason: reason})
		progress(b)
		if l.stop == nil {
			return nil, apiErr(proto.CodeUnsupportedOp, "", "this Worker cannot be stopped over its control socket")
		}
		// Reply first: the stop closes this socket.
		go func() { time.Sleep(200 * time.Millisecond); l.stop() }()
		return json.RawMessage(`{}`), nil
	}
	release, ok := l.takeover.hold()
	if !ok {
		return nil, apiErr(proto.CodeBusy, "", "too many connections of this Claude app are attached at once; close a conversation and try again")
	}
	defer release()
	over := l.takeover.attached(a.Started)
	name, detach, err := l.app.Attach(a.Token)
	if err != nil {
		return nil, apiErr(proto.CodeInvalidArgument, "", err.Error())
	}
	defer detach()
	b, err := json.Marshal(AttachReply{Session: name})
	if err != nil {
		return nil, internalErr("encode the attach", err)
	}
	progress(b)
	l.log.Debug("a Claude app connection attached", "session", name)
	select {
	case <-ctx.Done():
	case <-over:
		// A process with newer settings takes the Worker over: this one
		// must not start the Worker again with its own.
		b, _ := json.Marshal(AttachReply{Superseded: true})
		progress(b)
		<-ctx.Done()
	}
	l.log.Debug("a Claude app connection detached", "session", name)
	return nil, ctx.Err()
}

// attachRestart says why the Worker (running build own, started with the Hub
// address hub) must start again for the attaching process a: another Hub
// address, or a build that is not older than its own. "" keeps it running.
// A process of an older build attaches to the newer Worker as it is, so two
// builds of an extension that is being updated never stop each other in turn.
func attachRestart(a AttachArgs, hub, own string) string {
	if strings.TrimSpace(a.Hub) != hub {
		return "Hub address"
	}
	if attachBuildOrder(a.Version, own) > 0 {
		return "build"
	}
	return ""
}

// attachBuildOrder compares the build theirs of an attaching process with
// the Worker's own build: -1 older, 0 the same (or not said), 1 newer (also a
// build that is not a release, such as a development build).
func attachBuildOrder(theirs, own string) int {
	if theirs == "" || theirs == own {
		return 0
	}
	t, err1 := version.ParseVersion(theirs)
	o, err2 := version.ParseVersion(own)
	if err1 == nil && err2 == nil && t.Compare(o) < 0 {
		return -1
	}
	return 1
}

// claudeRevoked is the connector's OnRevoked of the Worker of a Claude app:
// removed in the Hub, it stops, and the plugin starts it again; its
// registration then shows that the Hub removed its key
// ([ClaudeRegistrationCause]). nil for every other Worker.
func claudeRevoked(s Settings, log interface{ Info(string, ...any) }, stop func()) func() {
	if !s.Managed.Claude {
		return nil
	}
	return func() {
		log.Info("removed by the Hub: the Worker of this Claude app stops; the plugin starts it again")
		stop()
	}
}

// Module of the idle stop of the Worker of a Claude app: it starts after the
// local socket and the connector, and the Worker stops [ClaudeIdleStop] after
// its last connection detached (or after the start, when none attaches).
const (
	ModuleClaudeIdle = "claude_idle"
	OrderClaudeIdle  = 230
	// ClaudeIdleStop is how long the Worker of a Claude app runs without an
	// attached connection: the app is closed, so the Worker goes offline in
	// the Hub, like a laptop that is switched off.
	ClaudeIdleStop = 60 * time.Second
)

// claudeIdleDeps are the seams of the idle stop that tests replace.
type claudeIdleDeps struct {
	after     time.Duration
	afterFunc func(time.Duration, func()) func() bool
}

func (d claudeIdleDeps) start(_ context.Context, env *Env) (StopFunc, error) {
	app, err := Require[*claude.Host](env)
	if err != nil {
		return nil, err
	}
	af := d.afterFunc
	if af == nil {
		af = realAfterFunc
	}
	log := env.Settings().logger()
	i := &idleStop{after: d.after, afterFunc: af, still: func() bool { return app.Attached() == 0 }, stop: func() {
		log.Info(fmt.Sprintf("no Claude app connection for %s: the Worker stops", d.after))
		env.RequestStop()
	}}
	app.SetOnChange(i.set)
	i.set(app.Attached())
	return func(context.Context) error {
		app.SetOnChange(nil)
		i.end()
		return nil
	}, nil
}

// end cancels a pending stop.
func (i *idleStop) end() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.disarmLocked()
}

// idleStop runs stop once the count of attached connections has been zero
// for after.
type idleStop struct {
	after     time.Duration
	afterFunc func(time.Duration, func()) func() bool
	// still reports whether no connection is attached now.
	still func() bool
	stop  func()

	mu     sync.Mutex
	cancel func() bool
	// gen numbers the armed timer: a timer of an earlier generation that
	// fires late does nothing.
	gen uint64
}

// set is told of every attach and detach. The count it is given may be
// stale: two connections that detach at once can report in the other order
// (gate v3 finding 5), so the current count decides, read under the lock of
// the idle state.
func (i *idleStop) set(int) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.still() {
		i.disarmLocked()
		return
	}
	if i.cancel == nil {
		i.gen++
		gen := i.gen
		i.cancel = i.afterFunc(i.after, func() { i.fire(gen) })
	}
}

// disarmLocked cancels the pending stop, and a timer of it that fires late.
func (i *idleStop) disarmLocked() {
	if i.cancel != nil {
		i.cancel()
		i.cancel = nil
	}
	i.gen++
}

func (i *idleStop) fire(gen uint64) {
	i.mu.Lock()
	if gen != i.gen || i.cancel == nil {
		i.mu.Unlock()
		return
	}
	i.cancel = nil
	i.mu.Unlock()
	if i.still() {
		i.stop()
	}
}

// NewClaudeRegistry returns the registry of `minion worker run` in the
// managed mode claude: the lifecycle lock, the core (with the app's session
// host), the log sinks, the Hub connector, the local socket of the
// installation, the op server and event stream, the Hub call client and the
// idle stop. Nothing else of [DefaultRegistry] runs, and no pre-start hook.
func NewClaudeRegistry() *Registry {
	r := NewRegistry()
	for _, err := range []error{
		RegisterLifecycle(r),
		RegisterCore(r),
		RegisterLocalAPI(r),
		r.Register(ModuleLogSinks, OrderLogSinks, startLogSinks),
		r.Register(ModuleConnector, OrderConnector, startConnector),
		r.Register(ModuleOpServer, OrderOpServer, startOpServer),
		r.Register(ModuleHubPipe, OrderHubPipe, startHubPipe),
		r.Register(ModuleClaudeIdle, OrderClaudeIdle, claudeIdleDeps{after: ClaudeIdleStop}.start),
	} {
		if err != nil {
			panic(err)
		}
	}
	return r
}

// Causes of a stopped registration that the tools of a Claude app name
// ([ClaudeRegistrationCause]).
const (
	// ClaudeCauseHubUnverified: the Hub's certificate cannot be verified from
	// this computer and no hub_fingerprint is set.
	ClaudeCauseHubUnverified = "hub_unverified"
	// ClaudeCauseKeyRevoked: the Hub removed this Worker's key; it never
	// registers again with it.
	ClaudeCauseKeyRevoked = "key_revoked"
)

// ClaudeRegistrationCause names why the registration v stopped when the app
// has a step for it: [ClaudeCauseHubUnverified] or [ClaudeCauseKeyRevoked];
// "" otherwise.
func ClaudeRegistrationCause(v RegistrationView) string {
	if v.State != RegistrationStopped {
		return ""
	}
	switch {
	case strings.HasPrefix(v.Error, ErrRegisterHubUnverified.Error()):
		return ClaudeCauseHubUnverified
	case strings.HasPrefix(v.Error, errRegisterKeyRevoked.Error()):
		return ClaudeCauseKeyRevoked
	}
	return ""
}
