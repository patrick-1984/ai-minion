package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// Limits and timeouts of the op server.
const (
	// DefaultMaxOps bounds the op streams served at the same time. A stream
	// beyond it is refused with rate_limited, so a flood of requests cannot
	// exhaust the Worker.
	DefaultMaxOps = 64
	// DefaultRequestTimeout bounds the wait for the op.request frame after the
	// Hub opened a stream.
	DefaultRequestTimeout = 30 * time.Second
	// DefaultWriteTimeout bounds one frame write to the Hub.
	DefaultWriteTimeout = 30 * time.Second
	// DefaultExecTimeout bounds one op. The longest op is pipe_wait with its
	// ten minutes (ops.MaxPipeWaitMS); this leaves room for the rest.
	DefaultExecTimeout = 15 * time.Minute
	// DefaultMaxRefused bounds the refused streams that are still being
	// drained. A refusal ends only when the Hub completes its side of the
	// stream (or the drain timeout), so without a bound a Hub that never
	// does could pile up streams outside every other budget. When it is
	// exhausted the link is closed.
	DefaultMaxRefused = 16
	// DefaultRefuseDrain bounds the drain of one refused stream. It matches
	// the life of a closed transport stream (30 s close timeout and 5 s
	// grace), so the slot is held for as long as the stream can linger.
	DefaultRefuseDrain = 35 * time.Second
)

// OpExecutor is the executor as the op server uses it: the same one that the
// local socket and the pipe call (AD-12). *Executor implements it; tests use a
// fake.
type OpExecutor interface {
	Execute(ctx context.Context, rq Request) (json.RawMessage, error)
}

var _ OpExecutor = (*Executor)(nil)

// OpRequestFrame is the "op.request" frame the Hub sends on an op stream
// (AD-3, AD-12). Actions is the caller's effective set computed by the Hub
// for the resolved target. RequestID is optional redundancy for a write: the
// request id is part of the arguments (ops.WriteArgs), and a top-level value
// that the arguments lack is added to them. A signed call (epic E5) has no
// Args: Caller carries the caller's arguments and HubArgs the Hub's own
// members, and its request id is the one of the caller's arguments.
type OpRequestFrame struct {
	Type      string          `json:"type"`
	Op        string          `json:"op"`
	RequestID string          `json:"request_id,omitempty"`
	Actions   []ops.Action    `json:"actions"`
	Args      json.RawMessage `json:"args,omitempty"`
	// Origin is the Hub-derived provenance of the request (protocol 2.0). A
	// message-class op without a valid one is refused; see [OpServer.parse].
	// It is kept raw so that one of the wrong JSON type is refused as a
	// malformed origin, not as an unreadable frame.
	Origin json.RawMessage `json:"origin,omitempty"`
	// TargetWorkerID is the Worker the Hub authorized the request for and
	// routed it to; optional (an older Hub sends none). It is outside the
	// arguments and feeds only the target-Worker check of the session
	// operations ([Executor.requireTargetWorker]).
	TargetWorkerID string `json:"target_worker_id,omitempty"`
	// Caller is the proof of a calling Worker that signs its calls, with the
	// bytes of its arguments (epic E5, call_verify.go,
	// proto.RelayedCallerProof); empty for a request without one. It is kept
	// raw so that a proof of the wrong JSON type is refused after the origin
	// checks, as an invalid proof, not as an unreadable frame.
	Caller json.RawMessage `json:"caller,omitempty"`
	// HubArgs are the members of the arguments that are the Hub's own
	// (ops.HubOwnedMembers) on a request with Caller.
	HubArgs json.RawMessage `json:"hub_args,omitempty"`
}

// OpProgressFrame is an "op.progress" frame: a short status of a long op.
// Message is English text and never terminal content.
type OpProgressFrame struct {
	Type    string          `json:"type"`
	Message string          `json:"message,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// OpResultFrame is the "op.result" frame, the one successful end of an op
// stream. Result is the JSON of the op's result type (ops catalog).
type OpResultFrame struct {
	Type   string          `json:"type"`
	Result json.RawMessage `json:"result"`
}

// ErrorDetailReason is the key in the details of an "error" frame that holds
// the more specific reason code (for example preview_only under forbidden).
const ErrorDetailReason = "reason"

// OpStream is one accepted op stream as the server uses it. *transport.Stream
// implements it; tests use a fake.
type OpStream interface {
	ReadFrame() (json.RawMessage, error)
	WriteFrame(v any) error
	Close() error
	Reset()
	SetReadDeadline(t time.Time) error
	SetWriteDeadline(t time.Time) error
}

var _ OpStream = (*transport.Stream)(nil)

// Revoker verifies and applies a signed live revoke; *Connector implements it.
type Revoker interface {
	HandleRevoke(l *Link, raw json.RawMessage, confirm func()) error
}

var _ Revoker = (*Connector)(nil)

// OpServerConfig configures an [OpServer]. Executor is required.
type OpServerConfig struct {
	Executor OpExecutor
	// Policy is the local policy that the request's actions are intersected
	// with. Nil leaves the actions as the Hub sent them (apart from dropping
	// unknown ones); the executor enforces the policy again either way.
	Policy *Policy
	// MaxOps, MaxRefused, RequestTimeout, WriteTimeout, ExecTimeout and
	// RefuseDrain override the defaults when positive.
	MaxOps         int
	MaxRefused     int
	RequestTimeout time.Duration
	WriteTimeout   time.Duration
	ExecTimeout    time.Duration
	RefuseDrain    time.Duration
	// Readback receives the Hub's private read-back control frame. Nil
	// refuses it (a Worker that cannot publish a usage document).
	Readback ReadbackSink
	// HubPolicy receives the Hub's private hub.policy control frame (D10).
	// Nil refuses it (a Worker that does not keep a device policy).
	HubPolicy HubPolicySink
	// Revoker handles the Hub's signed live revoke, the first frame of an op
	// stream that is not an op.request. Nil refuses it (the next handshake
	// still delivers the revoke).
	Revoker Revoker
	// Maps applies the Hub's signed access map (epic E4), the first frame of
	// an op stream that is not an op.request. Nil refuses it.
	Maps PolicyMapReceiver
	// WorkPaused reports whether work is paused (AND-09): the link stays and
	// requests that are new work are refused (workPauseAdmits). Nil never
	// pauses.
	WorkPaused func() bool
	// Logger receives operational messages: never terminal content, message
	// bodies or secrets (AD-20). Nil discards them.
	Logger *slog.Logger
}

// OpServer serves the op streams of Hub links through the executor (AD-3,
// AD-12): per stream it reads one op.request, executes it with the actions of
// the request intersected with the local policy, writes op.progress frames
// the op reports, then exactly one op.result or one error frame, and closes
// the stream. Every rule of the action contract is enforced by the executor;
// the server adds none and removes none.
//
// Writes are never abandoned when the link is lost or the Hub resets the
// stream: a write that already started finishes and its result stays in the
// result cache (AD-15), so that the Hub's duplicate after the reconnect is
// answered from it. Reads end with the link and when the Hub abandons the op
// stream (reset, close or any frame after the request), so an abandoned long
// read does not hold one of the [OpServerConfig.MaxOps] slots. In both cases
// the Hub sees the lost stream as outcome unknown.
//
// On a connection in map enforcement (epic E4) every new access map decides
// the running requests of the Hub again (change map item A18): a read, a
// stream among them, that the new map no longer allows is cancelled and ends
// with forbidden, reason access_withdrawn. A write is decided again by the map
// in force at its second policy check, before it reserves its request id, and
// is refused there; once past it, it finishes.
//
// The admission budget belongs to the server, not to a link: a write that
// outlives its link keeps its slot, so a reconnect does not grant a fresh
// allowance on top of it. [OpServer.Stop] ends admission and waits for the
// operations in flight, so that the store is not closed under a write.
type OpServer struct {
	cfg OpServerConfig
	log *slog.Logger

	sem       chan struct{} // MaxOps slots, held until an op ends
	refuseSem chan struct{} // MaxRefused slots, held until a refused stream is gone
	// replay holds the nonces of the caller proofs accepted lately (epic E5,
	// call_verify.go); it outlives the links and ends with the process.
	replay *replayWindow
	// acceptUnsignedForTest is a test seam, set only by tests of this
	// package and never by a configuration, a setting or another code path:
	// when true, a request that names a calling Worker and carries no proof
	// passes checkCaller as it did before epic E5/2, so that the tests of the
	// legacy model whose subject is not the proof (pipe_accept_from, the
	// origin audit, origin.grant) can send a peer's request, which no key of
	// the legacy model could verify. It is false in every OpServer that
	// NewOpServer returns.
	acceptUnsignedForTest bool

	stopCtx    context.Context // ends with Stop; cancels reads
	stopCancel context.CancelFunc

	mu       sync.Mutex
	stopped  bool
	inflight sync.WaitGroup
}

// NewOpServer validates cfg and returns an op server.
func NewOpServer(cfg OpServerConfig) (*OpServer, error) {
	if cfg.Executor == nil {
		return nil, errors.New("agent: the op server needs an executor")
	}
	if cfg.MaxOps <= 0 {
		cfg.MaxOps = DefaultMaxOps
	}
	if cfg.MaxRefused <= 0 {
		cfg.MaxRefused = DefaultMaxRefused
	}
	if cfg.RefuseDrain <= 0 {
		cfg.RefuseDrain = DefaultRefuseDrain
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = DefaultRequestTimeout
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = DefaultWriteTimeout
	}
	if cfg.ExecTimeout <= 0 {
		cfg.ExecTimeout = DefaultExecTimeout
	}
	s := &OpServer{
		cfg: cfg, log: cfg.Logger,
		sem: make(chan struct{}, cfg.MaxOps), refuseSem: make(chan struct{}, cfg.MaxRefused),
		replay: newReplayWindow(),
	}
	s.stopCtx, s.stopCancel = context.WithCancel(context.Background())
	if s.log == nil {
		s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return s, nil
}

// Serve accepts the op streams of one link until the link ends and returns
// when every stream of this link is done. It is a [LinkHandler].
func (s *OpServer) Serve(l *Link) {
	ctx := withLink(l.Context(), l)
	if s.cfg.Readback != nil {
		s.cfg.Readback.LinkAdmitted(l)
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	if fx := s.files(); fx != nil {
		// Transfers prepared on this connection can never open their leg
		// once it is gone.
		defer fx.DropConn(l)
	}
	for {
		st, err := l.Session.Accept(ctx)
		if err != nil {
			return
		}
		if st.Kind() == transport.KindFiles {
			// A data leg of a file transfer (files.v1): the session accepts
			// the kind only when both ends announced the feature.
			if fx := s.files(); l.Restricted == "" && fx != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					fx.ServeLeg(ctx, l, st)
				}()
				continue
			}
			st.Reset()
			continue
		}
		if st.Kind() != transport.KindOp {
			// The session only delivers kinds the Hub may open; anything else
			// is a protocol breach that is not served.
			st.Reset()
			continue
		}
		if why := s.admit(); why != nil {
			s.log.Warn("refused an op stream", "limit", s.cfg.MaxOps, "reason", why.Message)
			select {
			case s.refuseSem <- struct{}{}:
				go func() {
					defer func() { <-s.refuseSem }()
					s.refuseBusy(ctx, st, why)
				}()
			default:
				// The Hub keeps opening streams that it does not finish:
				// that is abuse, not load. End the connection; the
				// connector reconnects.
				s.log.Warn("too many refused op streams are still open; closing the link", "limit", s.cfg.MaxRefused)
				st.Reset()
				_ = l.Session.Close()
				return
			}
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer s.release()
			s.ServeStream(ctx, st)
		}()
	}
}

// admit takes one op slot. It returns nil on success (the caller must call
// release) and the error to answer with when the server is full or stopped.
func (s *OpServer) admit() *proto.Error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return proto.NewError(proto.CodeRateLimited, "the Worker is shutting down")
	}
	select {
	case s.sem <- struct{}{}:
		s.inflight.Add(1)
		return nil
	default:
		return proto.NewError(proto.CodeRateLimited, "the Worker serves too many operations at once")
	}
}

// files returns the file transfer end of the executor, or nil.
func (s *OpServer) files() *Files {
	if ex, ok := s.cfg.Executor.(*Executor); ok {
		return ex.Files()
	}
	return nil
}

func (s *OpServer) release() {
	<-s.sem
	s.inflight.Done()
}

// Stop ends the admission of new op streams, cancels the reads in flight and
// waits for the writes in flight (they are never cut off, AD-15) until ctx
// ends. It is idempotent. The module calls it before the host and the store
// close, so that an accepted write finishes against an open store.
func (s *OpServer) Stop(ctx context.Context) error {
	s.mu.Lock()
	s.stopped = true
	s.mu.Unlock()
	s.stopCancel()
	done := make(chan struct{})
	go func() { s.inflight.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("op streams still running: %w", ctx.Err())
	}
}

// refuse answers a stream that is not served with an error frame and holds
// the caller's refusal slot until the stream is gone: the Hub completes its
// side, or the drain timeout ends and the stream is reset.
func (s *OpServer) refuse(st OpStream, e *proto.Error) {
	_ = st.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout))
	if st.WriteFrame(e.Frame()) == nil {
		_ = st.Close()
		_ = st.SetReadDeadline(time.Now().Add(s.cfg.RefuseDrain))
		for {
			if _, err := st.ReadFrame(); err != nil {
				break
			}
		}
	}
	st.Reset()
}

// refuseBusy answers a stream that found no op slot. A policy map of the Hub
// is still applied (a full op queue must not refuse the access map that
// decides it); it is counted as in flight, so that Stop waits for it, and a
// server that is stopping applies none. Anything else is refused with why.
func (s *OpServer) refuseBusy(linkCtx context.Context, st OpStream, why *proto.Error) {
	_ = st.SetReadDeadline(time.Now().Add(s.cfg.RequestTimeout))
	body, err := st.ReadFrame()
	if err != nil {
		st.Reset()
		return
	}
	if typ, _ := proto.FrameType(body); typ == proto.TypePolicyMap && s.enterPolicy() {
		defer s.inflight.Done()
		_ = st.SetReadDeadline(time.Time{})
		s.servePolicyMap(linkCtx, &opOutput{st: st, timeout: s.cfg.WriteTimeout, sent: make(chan struct{})}, body)
		return
	}
	s.refuse(st, why)
}

// enterPolicy counts a policy map that is served outside the op slots as in
// flight; it reports false once the server stops.
func (s *OpServer) enterPolicy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return false
	}
	s.inflight.Add(1)
	return true
}

// ServeStream serves one op stream: the frame order is op.request in, then
// op.progress*, then exactly one op.result or error out, then the stream is
// closed. linkCtx is the context of the link; it ends when the connection is
// lost.
func (s *OpServer) ServeStream(linkCtx context.Context, st OpStream) {
	_ = st.SetReadDeadline(time.Now().Add(s.cfg.RequestTimeout))
	body, err := st.ReadFrame()
	if err != nil {
		// A malformed or oversized frame has reset the stream already; a
		// stream that ended or stalled before a request has nobody to answer.
		s.log.Debug("op stream ended before a request", "error", err.Error())
		st.Reset()
		return
	}
	_ = st.SetReadDeadline(time.Time{})

	out := &opOutput{st: st, timeout: s.cfg.WriteTimeout, sent: make(chan struct{})}
	l := linkFrom(linkCtx)
	if typ, _ := proto.FrameType(body); typ == proto.TypeShareProbe {
		if l != nil && l.Restricted != "" {
			out.fail(proto.NewError(proto.CodeForbidden, RestrictedText(l.Restricted)))
			return
		}
		if s.expired(linkCtx) {
			st.Reset()
			return
		}
		s.serveShareProbe(linkCtx, out, body)
		return
	}
	if IsRevokeFrame(body) {
		s.serveRevoke(linkCtx, out, body)
		return
	}
	if typ, _ := proto.FrameType(body); typ == proto.TypeReadbackApply {
		s.serveReadback(linkCtx, out, body)
		return
	}
	if typ, _ := proto.FrameType(body); typ == proto.TypeHubPolicyApply {
		s.serveHubPolicy(linkCtx, out, body)
		return
	}
	if typ, _ := proto.FrameType(body); typ == proto.TypePolicyMap {
		s.servePolicyMap(linkCtx, out, body)
		return
	}
	// A connection in map enforcement takes no request of the Hub before its
	// first access map (epic E4), and decides every request by it.
	// The map is read once: a request of a connection in map enforcement
	// never falls back to the legacy model, whatever a concurrent map does.
	m := l.accessMap()
	if m == nil && l != nil && l.maps != nil {
		out.fail(errNotReady())
		return
	}
	rq, held, mrq, perr := s.parse(l, body, m)
	if perr != nil {
		out.fail(perr)
		return
	}
	if l != nil && l.Restricted != "" && !servedWhileRestricted(rq.Op) {
		out.fail(proto.NewError(proto.CodeForbidden, RestrictedText(l.Restricted)))
		return
	}
	// Op admission recheck (section 11.3): the request was decoded before the
	// Hub certificate's not_after, but it is admitted only if both clocks are
	// still before it. The stream is reset; the Hub sees the outcome as unknown
	// and nothing was started.
	if s.expired(linkCtx) {
		st.Reset()
		return
	}
	// Pause work (AND-09): the link and its heartbeats stay, status reads,
	// diagnostics, cancellations and Resume work are answered, new work is
	// refused before it starts.
	if s.cfg.WorkPaused != nil && s.cfg.WorkPaused() && !workPauseAdmits(rq.Op) {
		out.fail(s.errorOf(rq, held, workPausedRefusal()))
		return
	}

	write := false
	if op, ok := ops.Lookup(rq.Op); ok && op.Scope == ops.ScopeWorker {
		// A change of state that is not a Write op (share_set) is not cut off by
		// the loss of the link either: it is committed or it is not, and the
		// Hub learns the rule in force from the event stream on reconnect.
		write = op.ChangesState()
	}
	// The monitor's active selection is valid only on its live stream.
	// Ordinary writes keep their independent lifetime and durable receipt.
	var monitorArgs ops.SendTextArgs
	monitorWrite := rq.Op == ops.OpSendText && json.Unmarshal(rq.Args, &monitorArgs) == nil &&
		monitorArgs.Monitor != nil
	base := linkCtx
	if write && !monitorWrite {
		base = context.WithoutCancel(linkCtx)
	}
	ctx, cancel := context.WithTimeout(base, s.cfg.ExecTimeout)
	defer cancel()
	if monitorWrite && l != nil && !l.Welcome.Pending &&
		l.Welcome.WorkerID == s.cfg.Policy.WorkerID() && l.Welcome.OwnerID == s.cfg.Policy.OwnerID() &&
		rq.Origin != nil && rq.Origin.Kind == proto.OriginUser && rq.Origin.ActorID == "" &&
		rq.Origin.UserID == l.Welcome.OwnerID {
		ctx = context.WithValue(ctx, usageMonitorLinkKey{}, usageMonitorLink{
			ctx: linkCtx, owner: l.Welcome.OwnerID, worker: l.Welcome.WorkerID, paused: s.cfg.WorkPaused,
		})
	}
	maintenance := rq.Op == ops.OpUsageMaintenance || rq.Op == ops.OpUsageContextClear || rq.Op == ops.OpHarnessUpdates
	if maintenance {
		if l == nil || l.Welcome.Pending || l.Welcome.WorkerID != s.cfg.Policy.WorkerID() || l.Welcome.OwnerID != rq.Origin.UserID {
			out.fail(proto.NewError(proto.CodeForbidden, "harness maintenance requires the current authenticated Worker enrollment"))
			return
		}
		ctx = context.WithValue(ctx, usageMaintenanceLinkKey{}, usageMaintenanceLink{ctx: linkCtx, paused: s.cfg.WorkPaused})
	}
	if !write || monitorWrite {
		// Reads and scheduled refreshes end when the server stops.
		defer context.AfterFunc(s.stopCtx, cancel)()
	}
	// The Hub resets the stream when its caller goes away and sends nothing
	// after the request, so any read result before the final frame means the
	// op is abandoned. Reads and scheduled effects are cancelled. Ordinary
	// writes keep their independent lifetime (AD-15). out.end stops the watcher. It
	// is set before a new map can withdraw the request (its withdrawal ends
	// the output from another goroutine).
	var ended, abandoned atomic.Bool
	out.end = func() {
		ended.Store(true)
		_ = st.SetReadDeadline(time.Now())
	}
	go func() {
		_, _ = st.ReadFrame()
		if ended.Load() {
			return
		}
		abandoned.Store(true)
		if maintenance || monitorWrite {
			cancel()
		}
		if !write {
			s.log.Debug("the Hub abandoned a read; cancelled it", "op", rq.Op)
			cancel()
		}
	}()
	defer out.end()

	// A request the access map decided is decided again by every later map
	// of its connection (change map item A18): a read is tracked and
	// cancelled when a new map no longer allows it; a write is decided again
	// at its second policy check ([decideWriteAgain]).
	//
	// A file_pull changes state by its API classification, but its
	// preparation only reads the source: it is decided again as a running
	// read, so that a withdrawal ends it before its result reaches the Hub.
	//
	// worker_logs is classified as changing state too, but it only copies the
	// Worker's log: it is decided again as a running read as well.
	readLike := !write || rq.Op == ops.OpFilePull || rq.Op == ops.OpWorkerLogs
	progress := out.progress
	var call *mapCall
	if mrq != nil {
		call = &mapCall{maps: l.maps, rq: *mrq, link: linkCtx}
		if rq.Map != nil {
			call.shellOK, call.actions = rq.Map.ShellOK, rq.Map.Actions
		}
		if l.Session != nil {
			call.done = l.Session.Done()
		}
		ctx = context.WithValue(ctx, mapCallKey{}, call)
		if readLike {
			call.cancel = cancel
			withdrawn := s.errorOf(rq, held, errAccessWithdrawn())
			// The output refuses a result or progress frame once the read is
			// withdrawn (checked under its lock), before the call is
			// published to the maps.
			out.withdrawn, out.withdrawnFrame = call.withdrawn.Load, withdrawn.Frame()
			call.withdraw = func() { go out.withdraw(withdrawn.Frame()) }
			defer l.maps.track(call, m)()
			if call.withdrawn.Load() {
				out.failWithdrawn(withdrawn)
				return
			}
			progress = func(data json.RawMessage) {
				// Nothing more of a withdrawn read reaches the Hub.
				if !call.withdrawn.Load() {
					out.progress(data)
				}
			}
		}
	}
	ctx = WithProgress(ctx, progress)
	ctx = context.WithValue(ctx, replySentKey{}, (<-chan struct{})(out.sent))

	raw, err := s.cfg.Executor.Execute(ctx, rq)
	if readLike && call != nil && call.withdrawn.Load() {
		// A new access map withdrew the read: it ends with the withdrawal,
		// whatever it produced, and what it prepared is released.
		if call.release != nil {
			call.release()
		}
		s.log.Info("ended a running read: the access map no longer allows it", "op", rq.Op)
		out.failWithdrawn(s.errorOf(rq, held, errAccessWithdrawn()))
		return
	}
	if err != nil {
		if linkCtx.Err() != nil || (abandoned.Load() && !write) {
			// The Hub is gone and sees the stream as lost (outcome unknown).
			s.log.Debug("op ended with the link or the stream", "op", rq.Op)
			out.end()
			st.Reset()
			return
		}
		out.fail(s.errorOf(rq, held, err))
		return
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage("null")
	}
	out.result(raw)
}

// expired reads both clocks of the link's certificate and reports whether the
// connection is over (closing it the first time).
func (s *OpServer) expired(linkCtx context.Context) bool {
	if guardFrom(linkCtx).check() {
		s.log.Info("an operation was not admitted: the Hub certificate reached its not_after")
		return true
	}
	return false
}

// serveShareProbe answers the Hub's internal share probe on this stream: one
// op.result with the rule in force and the barrier (see ops.ShareProbe). It is
// not an op and needs no action; only the Hub's own connection reaches it. An
// executor that cannot answer it refuses it, and the Hub then treats the share
// rule of this connection as not confirmed.
func (s *OpServer) serveShareProbe(linkCtx context.Context, out *opOutput, body json.RawMessage) {
	pr, ok := s.cfg.Executor.(ShareProber)
	if !ok {
		out.fail(proto.NewError(proto.CodeUnsupportedOp, "the Worker does not answer the share probe"))
		return
	}
	var f ops.ShareProbeRequest
	if err := proto.DecodeFrame(body, &f); err != nil {
		out.fail(errorAsProto(err))
		return
	}
	ctx, cancel := context.WithTimeout(linkCtx, s.cfg.RequestTimeout)
	defer cancel()
	res, err := pr.ShareProbe(ctx, f.OpBarrier)
	if err != nil {
		out.fail(s.errorOf(Request{Op: "share_probe"}, nil, err))
		return
	}
	raw, err := json.Marshal(res)
	if err != nil {
		out.fail(proto.NewError(proto.CodeInternal, "the operation failed"))
		return
	}
	out.result(raw)
}

// serveRevoke hands the Hub's signed revoke to the connection-bound
// verification and wipe of the connector (the same path as the revoke that
// answers a connect): the enrollment is wiped and the usage document cleared at
// once, without waiting for a reconnect. Anything that does not verify is
// refused and nothing is deleted.
func (s *OpServer) serveRevoke(linkCtx context.Context, out *opOutput, body json.RawMessage) {
	l := linkFrom(linkCtx)
	if s.cfg.Revoker == nil || l == nil {
		out.fail(proto.NewError(proto.CodeUnsupportedOp, "the Worker does not accept a live revoke"))
		return
	}
	answered := false
	err := s.cfg.Revoker.HandleRevoke(l, body, func() {
		answered = out.write(RevokeAck()) == nil
	})
	switch {
	case err != nil && !answered:
		out.fail(proto.NewError(proto.CodeForbidden, "the revoke is not valid for this connection"))
	default:
		_ = out.st.Close()
	}
}

// serveReadback handles the Hub's private read-back control frame: it
// publishes the usage document if the frame is bound to this very connection
// and answers with the revision, after the local publication succeeded. It is
// not an op: it needs no action, passes no executor and is never reached from
// anything but a Hub-opened op stream of a served link.
func (s *OpServer) serveReadback(linkCtx context.Context, out *opOutput, body json.RawMessage) {
	l := linkFrom(linkCtx)
	if s.cfg.Readback == nil || l == nil {
		out.fail(proto.NewError(proto.CodeUnsupportedOp, "the Worker does not accept a usage read-back"))
		return
	}
	if s.expired(linkCtx) {
		out.st.Reset()
		return
	}
	var f proto.ReadbackApply
	if err := proto.DecodeFrame(body, &f); err != nil {
		out.fail(errorAsProto(err))
		return
	}
	ack, perr := s.cfg.Readback.Apply(l, f)
	if perr != nil {
		out.fail(perr)
		return
	}
	raw, err := json.Marshal(ack)
	if err != nil {
		out.fail(proto.NewError(proto.CodeInternal, "the operation failed"))
		return
	}
	out.result(raw)
}

// HubPolicySink stores the Hub's private hub.policy control frame (D10);
// *HubPolicyReceiver implements it.
type HubPolicySink interface {
	ApplyHubPolicy(f proto.HubPolicyApply) (proto.HubPolicyAck, *proto.Error)
}

// serveHubPolicy handles the Hub's private hub.policy control frame: the
// policy is stored first, then acknowledged. It is not an op: it needs no
// action and passes no executor.
func (s *OpServer) serveHubPolicy(linkCtx context.Context, out *opOutput, body json.RawMessage) {
	if s.cfg.HubPolicy == nil || linkFrom(linkCtx) == nil {
		out.fail(proto.NewError(proto.CodeUnsupportedOp, "the Worker does not keep a Hub policy"))
		return
	}
	if s.expired(linkCtx) {
		out.st.Reset()
		return
	}
	var f proto.HubPolicyApply
	if err := proto.DecodeFrame(body, &f); err != nil {
		out.fail(errorAsProto(err))
		return
	}
	ack, perr := s.cfg.HubPolicy.ApplyHubPolicy(f)
	if perr != nil {
		out.fail(perr)
		return
	}
	raw, err := json.Marshal(ack)
	if err != nil {
		out.fail(proto.NewError(proto.CodeInternal, "the operation failed"))
		return
	}
	out.result(raw)
}

// servePolicyMap hands the Hub's signed access map to the connector, which
// verifies and applies it for this very connection and answers it. It is not
// an op: it needs no action and passes no executor.
func (s *OpServer) servePolicyMap(linkCtx context.Context, out *opOutput, body json.RawMessage) {
	l := linkFrom(linkCtx)
	if s.cfg.Maps == nil || l == nil {
		out.fail(proto.NewError(proto.CodeUnsupportedOp, "the Worker does not accept an access map"))
		return
	}
	if s.expired(linkCtx) {
		out.st.Reset()
		return
	}
	s.cfg.Maps.HandlePolicyMap(l, body, out.finish)
}

// parse reads the op.request frame and decides the actions of the request. m
// is the access map of a connection in map enforcement (epic E4), nil in the
// legacy model. In map enforcement the request is decided by the map first
// (design 3.4: the device and the authority by the caller class of the
// operation, intersected with the request's actions; policymap.Evaluate), and a
// request the map does not allow is refused with forbidden before anything
// else; the local policy is applied to what the map allows, as a separate
// step. mrq is then what the decision was made on, nil in the legacy model. In
// the legacy model the local policy is applied to the request's actions.
// Before the map decides, the calling Worker of the request is checked on the
// connection l (epic E5, [OpServer.checkCaller]): a signed request runs with
// the caller's arguments and the Hub's own members only.
func (s *OpServer) parse(l *Link, body json.RawMessage, m *policymap.Map) (rq Request, held []ops.Action, mrq *policymap.Request, _ *proto.Error) {
	if typ, _ := proto.FrameType(body); typ != proto.TypeOpRequest {
		return Request{}, nil, nil, proto.NewError(proto.CodeInvalidArgument, "the first frame of an op stream must be op.request")
	}
	var f OpRequestFrame
	if err := proto.DecodeFrame(body, &f); err != nil {
		return Request{}, nil, nil, errorAsProto(err)
	}
	if f.Op == "" {
		return Request{}, nil, nil, proto.NewError(proto.CodeInvalidArgument, "op.request has no op")
	}
	op, known := ops.Lookup(f.Op)
	if known && op.Scope != ops.ScopeWorker {
		known = false
	}
	args := f.Args
	if known && op.Write && f.RequestID != "" && !hasProof(f) {
		var err error
		if args, err = withRequestID(args, f.RequestID); err != nil {
			return Request{}, nil, nil, errorAsProto(err)
		}
	}
	origin, perr := s.checkOrigin(f)
	if perr != nil {
		return Request{}, nil, nil, perr
	}
	if (f.Op == ops.OpUsageMaintenance || f.Op == ops.OpUsageContextClear || f.Op == ops.OpHarnessUpdates) && (hasProof(f) || origin.Kind != proto.OriginUser || origin.ActorID != "" ||
		origin.UserID != s.cfg.Policy.OwnerID()) {
		return Request{}, nil, nil, proto.NewError(proto.CodeForbidden, "only the current Worker owner's usage scheduler can request maintenance")
	}
	var sc *signedRequest
	if hasProof(f) {
		if unlistedCaller(l, m, origin) {
			// The device decides before the proof is read (design 3.5,
			// step 2): a Worker the map does not list is refused as such,
			// whatever its proof holds.
			perr := proto.NewError(proto.CodeForbidden, "this Worker's access list does not allow it")
			if known && op.Write {
				return Request{}, nil, nil, s.refuseOrigin(f, "access_map", origin, perr)
			}
			return Request{}, nil, nil, perr
		}
		if sc, perr = readProof(f); perr != nil {
			return Request{}, nil, nil, perr
		}
	}
	if perr := s.checkCaller(l, m, f.Op, origin, sc); perr != nil {
		if known && op.Write && perr.Code == proto.CodeForbidden {
			// A signed write from a Worker the map does not list leaves its
			// local audit row, as the map's own refusal does.
			w := f
			if sc != nil {
				w.Args = sc.callerArgs
			}
			return Request{}, nil, nil, s.refuseOrigin(w, "access_map", origin, perr)
		}
		return Request{}, nil, nil, perr
	}
	// The arguments of a verified signed request: the caller's, with the
	// Hub's own members (call_verify.go).
	var prompt json.RawMessage
	if sc != nil {
		if args, prompt, perr = signedArgs(f.Op, sc.callerArgs, f.HubArgs); perr != nil {
			return Request{}, nil, nil, perr
		}
		if m == nil && prompt != nil {
			args = prompt // the legacy model: the Hub decides the prompt
		}
		f.Args = args
	}
	actions, granted := f.Actions, origin.Grant
	var decision *policymap.Decision
	if m != nil {
		// The map replaces origin.grant and origin.shell_ok: the Worker reads
		// the rule from its map and not the Hub's flag.
		mrq = &policymap.Request{Op: f.Op, Origin: *origin, Session: targetSession(args), Actions: f.Actions,
			PromptOnly: promptArgs(f.Op, args), WorkerScope: ops.IsWorkerScopedFileOp(f.Op, args)}
		d, err := policymap.Evaluate(m, *mrq)
		if err == nil && prompt != nil {
			// The Hub admitted the send_text only as a submitted prompt (a
			// Message grant), while the map allows it as the caller signed
			// it, without submit (a rule the Hub did not apply): the Worker
			// neither adds an Enter the map does not require nor pastes a
			// prompt the Hub allows only submitted.
			return Request{}, nil, nil, proto.NewError(proto.CodeForbidden,
				"the caller may only send submitted prompts to this session; send the text with submit")
		}
		if err != nil && prompt != nil {
			// The Hub submits the signed send_text of a Message grant as a
			// prompt (caller inventory, finding 3): it runs as one when the
			// map allows the prompt and not the text as the caller signed it.
			p := *mrq
			p.PromptOnly = promptArgs(f.Op, prompt)
			if pd, perr := policymap.Evaluate(m, p); perr == nil {
				d, err, args, mrq = pd, nil, prompt, &p
				f.Args = args
			}
		}
		if err != nil {
			if known && op.Write && proto.CodeOf(err) == proto.CodeForbidden {
				// A write the map refuses leaves its local audit row, as a
				// write refused for its actions does (AD-20).
				w := f
				w.Args = args
				return Request{}, nil, nil, s.refuseOrigin(w, "access_map", origin, err)
			}
			return Request{}, nil, nil, errorAsProto(err)
		}
		decision, actions, granted = &d, d.Actions, d.Granted
	}
	if perr := s.checkSource(f, origin, granted); perr != nil {
		return Request{}, nil, nil, perr
	}
	held = IntersectActions(actions, nil)
	eff := IntersectActions(actions, s.cfg.Policy)
	if previewExempt(f.Op) {
		// Preview-only restricts input to sessions; the diagnostics ops
		// touch no session, so the owner keeps them (the Hub still admits
		// only the owner or an administrator, and the Worker its opt-in).
		eff = held
	}
	return Request{Op: f.Op, Actions: eff, Args: args, Origin: origin, TargetWorkerID: f.TargetWorkerID, Map: decision,
		FrameRequestID: f.RequestID}, held, mrq, nil
}

// mapCall is one request of the Hub in flight on a connection in map
// enforcement (epic E4, change map item A18): what its map decision was made
// on, so that a later map of the connection decides it again.
type mapCall struct {
	maps *linkMap
	rq   policymap.Request
	// cancel ends a read; nil for a write, which is never cut off (AD-15).
	cancel context.CancelFunc
	// link is the context of the connection the request came on and done
	// the Done channel of its transport: its map ends with either. shellOK is
	// the command shell rule of the first decision
	// (policymap.Decision.ShellOK), which let the write skip the shell guard.
	link    context.Context
	done    <-chan struct{}
	shellOK bool
	// actions are the actions of the first decision, which the executor
	// checks the request with.
	actions []ops.Action
	// withdraw, when set, answers a withdrawn read at once; it must not
	// block (the map that withdrew it waits for decideAgain).
	withdraw func()
	// release undoes what the request prepared when its result is not
	// answered (a withdrawn file_pull drops its prepared transfer); nil for
	// most requests. It is set and called on the request's goroutine.
	release func()
	// withdrawn is set once a later map no longer allows the request.
	withdrawn atomic.Bool
}

type mapCallKey struct{}

// mapCallOf returns the request of ctx that the access map decided; nil in
// the legacy model and for a local caller.
func mapCallOf(ctx context.Context) *mapCall {
	c, _ := ctx.Value(mapCallKey{}).(*mapCall)
	return c
}

// errAccessWithdrawn is the end of a request that a later access map of its
// connection no longer allows: forbidden, reason access_withdrawn.
func errAccessWithdrawn() *APIError {
	return apiErr(proto.CodeForbidden, proto.CodeAccessWithdrawn, "access withdrawn: this Worker's access list no longer allows it")
}

// track adds the read c, decided on the map on, to the running reads of the
// connection and returns the function that removes it. When the map of the
// connection changed since the decision, c is decided again at once by the
// map in force, so a read is never missed by a swap that came between its
// decision and its tracking.
func (lm *linkMap) track(c *mapCall, on *policymap.Map) (untrack func()) {
	lm.runMu.Lock()
	defer lm.runMu.Unlock()
	if lm.running == nil {
		lm.running = map[*mapCall]struct{}{}
	}
	lm.running[c] = struct{}{}
	if m := lm.cur.Load(); m != on {
		c.decideAgain(m)
	}
	return func() {
		lm.runMu.Lock()
		defer lm.runMu.Unlock()
		delete(lm.running, c)
	}
}

// decideRunning decides every running read of the connection again by the
// map in force and cancels those it no longer allows. The connector calls it
// after every swap, before it acknowledges the map.
func (lm *linkMap) decideRunning() {
	lm.runMu.Lock()
	defer lm.runMu.Unlock()
	m := lm.cur.Load()
	for c := range lm.running {
		c.decideAgain(m)
	}
}

// decideAgain decides the read c again by the map m and cancels it when m no
// longer allows it.
func (c *mapCall) decideAgain(m *policymap.Map) {
	if _, err := policymap.Evaluate(m, c.rq); err != nil && !c.withdrawn.Swap(true) {
		c.cancel()
		if c.withdraw != nil {
			c.withdraw()
		}
	}
}

// decideWriteAgain decides the write of ctx again by the access map in force
// on its connection (change map item A18). The write path calls it at its
// second policy check, before it reserves the request id; a write the map no
// longer allows is refused with forbidden, reason access_withdrawn. So is a
// write whose connection has ended (its map ended with it), and one that the
// first decision let skip the shell guard (ShellOK) while the map in force no
// longer has that command shell rule, or whose actions the map in force no
// longer all gives (the executor checks the write with the actions of the
// first decision). It returns nil for a request of the
// legacy model and for a local caller.
func decideWriteAgain(ctx context.Context) error {
	c := mapCallOf(ctx)
	if c != nil && (c.link != nil && c.link.Err() != nil || closed(c.done)) {
		c.withdrawn.Store(true)
		return errAccessWithdrawn()
	}
	return decideWriteByLastMap(ctx)
}

// decideWriteByLastMap is decideWriteAgain by the last access map of the
// connection, also when the connection has ended. It is only for the last
// steps of a restart that already made a harness leave
// (usageMaintenanceRun.finishing).
func decideWriteByLastMap(ctx context.Context) error {
	c := mapCallOf(ctx)
	if c == nil {
		return nil
	}
	d, err := policymap.Evaluate(c.maps.cur.Load(), c.rq)
	if err != nil || c.shellOK && !d.ShellOK || !holdsAll(d.Actions, c.actions) {
		c.withdrawn.Store(true)
		return errAccessWithdrawn()
	}
	return nil
}

// holdsAll reports whether have contains every action of want.
func holdsAll(have, want []ops.Action) bool {
	for _, a := range want {
		if !slices.Contains(have, a) {
			return false
		}
	}
	return true
}

// closed reports whether ch is closed; a nil ch never is.
func closed(ch <-chan struct{}) bool {
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// promptArgs reports whether the arguments of op make a prompt: a send_text
// that is agent-only, submitted and not forced (policymap.Request.PromptOnly),
// decoded as the executor decodes them.
func promptArgs(op string, args json.RawMessage) bool {
	var a ops.SendTextArgs
	return op == ops.OpSendText && json.Unmarshal(args, &a) == nil && a.AgentOnly && a.Submit && !a.Force
}

// targetSession returns the target session that the arguments name
// (target.session_name), decoded as the executor decodes them, or "" when they
// name none.
func targetSession(args json.RawMessage) string {
	var a struct {
		Target ops.Target `json:"target"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return ""
	}
	return a.Target.SessionName
}

// OriginRefusalAuditor is the executor as the op server uses it to leave the
// local audit row of a request refused for its origin. *Executor implements it.
type OriginRefusalAuditor interface {
	AuditOriginRefusal(ctx context.Context, op string, args json.RawMessage, origin *proto.Origin, reason string)
}

// checkOrigin enforces the origin rule of protocol 2.0 (AD-12, F-01): every
// Hub op.request needs a well formed origin, whatever the op. A refusal is
// audited and answered pipe_origin_refused; nothing reaches a pane. The args
// of the request never take part: the origin is a member of the frame that
// only the Hub's op.request carries.
func (s *OpServer) checkOrigin(f OpRequestFrame) (*proto.Origin, *proto.Error) {
	var origin *proto.Origin
	if t := bytes.TrimSpace(f.Origin); len(t) > 0 && string(t) != "null" {
		var o proto.Origin
		dec := json.NewDecoder(bytes.NewReader(t))
		if err := dec.Decode(&o); err != nil || dec.More() {
			return nil, s.refuseOrigin(f, "malformed_origin", nil, proto.NewError(proto.CodePipeOriginRefused, "malformed origin"))
		}
		if err := o.Validate(); err != nil {
			return nil, s.refuseOrigin(f, "malformed_origin", nil, err)
		}
		origin = &o
	}
	if origin == nil {
		return nil, s.refuseOrigin(f, "missing_origin", nil, proto.NewError(proto.CodePipeOriginRefused, "the request carries no origin; the Worker refuses a Hub request without one"))
	}
	return origin, nil
}

// checkSource applies the local pipe_accept_from policy to a message-class op
// (ops.IsMessageClass) that names a source Worker other than this Worker,
// unless granted: a rule of the source Worker authorizes the op by itself
// (origin.grant in the legacy model, the decision of the access map in map
// enforcement). A refusal is audited with the origin and answered
// pipe_origin_refused; nothing reaches a pane.
func (s *OpServer) checkSource(f OpRequestFrame, origin *proto.Origin, granted bool) *proto.Error {
	if !ops.IsMessageClass(f.Op) {
		// pipe_accept_from governs messages only.
		return nil
	}
	if err := s.cfg.Policy.checkSource(*origin, granted); err != nil {
		return s.refuseOrigin(f, "not_accepted", origin, err)
	}
	return nil
}

// refuseOrigin leaves the local audit row of a request refused for its origin
// and returns the refusal: err when it is a protocol error, else
// pipe_origin_refused with reason.
func (s *OpServer) refuseOrigin(f OpRequestFrame, reason string, origin *proto.Origin, err error) *proto.Error {
	if len(f.Args) == 0 && hasProof(f) {
		// A signed request carries the caller's arguments in its proof: the
		// row names what they name, when the proof can be read.
		if sc, perr := readProof(f); perr == nil {
			f.Args = sc.callerArgs
		}
	}
	if a, ok := s.cfg.Executor.(OriginRefusalAuditor); ok {
		a.AuditOriginRefusal(context.WithoutCancel(s.stopCtx), f.Op, f.Args, origin, reason)
	}
	var pe *proto.Error
	if errors.As(err, &pe) {
		return pe
	}
	return proto.NewError(proto.CodePipeOriginRefused, reason)
}

// previewExempt reports whether an op stays open on a preview-only Worker
// although it needs operate: worker_debug and worker_logs switch the Worker's
// own log and read it, and reach no session (allow_debug_remote guards them).
// harness_updates carries the Hub's switch of the scheduled harness updates
// and reaches no session either, so a preview-only Worker still gets Off.
func previewExempt(op string) bool {
	return op == ops.OpWorkerDebug || op == ops.OpWorkerLogs || op == ops.OpHarnessUpdates
}

// IntersectActions intersects the actions a caller holds with the local
// policy (AD-12: the local policy wins whatever the Hub sends). Unknown
// actions are dropped; with a preview-only policy the actions operate,
// message and app_install are dropped too, because a preview-only Worker
// takes no input.
func IntersectActions(held []ops.Action, p *Policy) []ops.Action {
	previewOnly := p != nil && p.PreviewOnly()
	out := make([]ops.Action, 0, len(held))
	for _, a := range held {
		if !a.Valid() {
			continue
		}
		if previewOnly && (a == ops.ActionOperate || a == ops.ActionMessage || a == ops.ActionAppInstall) {
			continue
		}
		out = append(out, a)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// withRequestID adds the top-level request id to the arguments of a write.
// An id that the arguments carry as well must be the same.
func withRequestID(args json.RawMessage, id string) (json.RawMessage, error) {
	m := map[string]json.RawMessage{}
	if t := bytes.TrimSpace(args); len(t) > 0 && string(t) != "null" {
		if err := json.Unmarshal(t, &m); err != nil || m == nil {
			return nil, proto.NewError(proto.CodeInvalidArgument, "the arguments must be a JSON object")
		}
	}
	want, _ := json.Marshal(id)
	if have, ok := m["request_id"]; ok {
		if !bytes.Equal(bytes.TrimSpace(have), want) {
			return nil, proto.NewError(proto.CodeInvalidArgument, "request_id differs from the request id in the arguments")
		}
		return args, nil
	}
	m["request_id"] = want
	b, err := json.Marshal(m)
	if err != nil {
		return nil, proto.NewError(proto.CodeInvalidArgument, "the arguments cannot be encoded")
	}
	return b, nil
}

// errorOf maps an executor error to the error frame. Only an *APIError and
// its code, reason and message reach the Hub; the cause stays in the log.
// held is what the Hub's request granted before the local policy was applied.
func (s *OpServer) errorOf(rq Request, held []ops.Action, err error) *proto.Error {
	if ae, ok := AsAPIError(err); ok {
		e := &proto.Error{Code: ae.Code, Message: ae.Message}
		reason := ae.Reason
		if ae.Code == proto.CodeForbidden && reason == "" && s.restrictedByPolicy(rq.Op, held) {
			// The request's own actions would have sufficed: say that the
			// local policy took them away instead of "needs the action".
			reason, e.Message = proto.CodePreviewOnly, "the Worker is preview-only"
		}
		if reason != "" {
			e.Details, _ = json.Marshal(map[string]string{ErrorDetailReason: reason.String()})
		}
		if ae.Code == proto.CodeInternal {
			s.log.Error("op failed", "op", rq.Op, "error", ae.Error())
		}
		return e
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return proto.NewError(proto.CodeInternal, "the operation timed out")
	}
	s.log.Error("op failed", "op", rq.Op, "error", err.Error())
	return proto.NewError(proto.CodeInternal, "the operation failed")
}

// restrictedByPolicy reports whether a preview-only Worker is why a caller
// that held the actions held may not run op.
func (s *OpServer) restrictedByPolicy(op string, held []ops.Action) bool {
	if s.cfg.Policy == nil || !s.cfg.Policy.PreviewOnly() {
		return false
	}
	o, ok := ops.Lookup(op)
	return ok && o.Actions.Permits(held...)
}

// errorAsProto turns an error from the frame helpers into a *proto.Error.
func errorAsProto(err error) *proto.Error {
	var pe *proto.Error
	if errors.As(err, &pe) {
		return pe
	}
	return proto.NewError(proto.CodeInvalidArgument, "the request cannot be read")
}

// opOutput writes the frames of one op stream and guarantees the shape: any
// number of progress frames, then exactly one final frame, then nothing.
type opOutput struct {
	st      OpStream
	timeout time.Duration
	// end, when set, runs before the final frame (ServeStream stops the
	// stream watcher with it).
	end func()
	// sent is closed once the final frame has been written (or has failed
	// and the stream was reset); a handler can wait on it through
	// [ReplySent] before an action that ends the process.
	sent chan struct{}

	// withdrawing is set before the final frame of a withdrawn request is
	// written by its own goroutine: [opOutput.withdraw] then leaves the
	// stream to that write.
	withdrawing atomic.Bool
	// withdrawn, when set, reports that a new access map withdrew the
	// request: no result or progress frame is written from then on, and the
	// final frame is withdrawnFrame. Both are set before the request can be
	// withdrawn.
	withdrawn      func() bool
	withdrawnFrame any

	mu   sync.Mutex
	done bool
}

func (o *opOutput) write(v any) error {
	_ = o.st.SetWriteDeadline(time.Now().Add(o.timeout))
	return o.st.WriteFrame(v)
}

// progress sends an op.progress frame carrying one element of a streaming
// handler (see [EmitProgress]). It is dropped after the final frame and when
// the stream fails: progress is best effort and never decides the outcome.
func (o *opOutput) progress(data json.RawMessage) {
	f := OpProgressFrame{Type: proto.TypeOpProgress, Data: data}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done || o.isWithdrawn() {
		return
	}
	_ = o.write(f)
}

func (o *opOutput) result(raw json.RawMessage) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.isWithdrawn() {
		// Withdrawn after the handler's check: the withdrawal is the answer.
		o.withdrawing.Store(true)
		o.finishLocked(o.withdrawnFrame)
		return
	}
	o.finishLocked(OpResultFrame{Type: proto.TypeOpResult, Result: raw})
}

func (o *opOutput) isWithdrawn() bool { return o.withdrawn != nil && o.withdrawn() }

func (o *opOutput) fail(e *proto.Error) { o.finish(e.Frame()) }

// failWithdrawn ends a withdrawn request with e.
func (o *opOutput) failWithdrawn(e *proto.Error) {
	o.withdrawing.Store(true)
	o.fail(e)
}

// finish writes the one final frame and closes the stream. A final frame that
// cannot be written (too large, a dead stream) resets the stream: the Hub then
// sees a lost stream, never a second answer.
func (o *opOutput) finish(v any) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.finishLocked(v)
}

// withdraw ends the stream of a read that a new access map withdrew, without
// waiting for the handler or for a frame being written: with no write in
// flight, v is the final frame; while a result or progress frame is being
// written (the Hub does not take it), the stream is reset, so that the frame
// never completes. Nothing is written after it.
func (o *opOutput) withdraw(v any) {
	if !o.mu.TryLock() {
		if !o.withdrawing.Load() {
			o.st.Reset()
		}
		return
	}
	defer o.mu.Unlock()
	o.finishLocked(v)
}

func (o *opOutput) finishLocked(v any) {
	if o.done {
		return
	}
	o.done = true
	if o.sent != nil {
		defer close(o.sent)
	}
	if o.end != nil {
		o.end()
	}
	if err := o.write(v); err != nil {
		var pe *proto.Error
		if errors.As(err, &pe) && pe.Code == proto.CodeFrameTooLarge {
			// Tell the Hub why, in a frame that always fits.
			if o.write(proto.NewError(proto.CodeFrameTooLarge, "the result is larger than a frame").Frame()) == nil {
				_ = o.st.Close()
				return
			}
		}
		o.st.Reset()
		return
	}
	_ = o.st.Close()
}

type replySentKey struct{}

// ReplySent returns a channel that is closed when the answer of the op in ctx
// has been written to the Hub, or nil when ctx belongs to no op stream.
func ReplySent(ctx context.Context) <-chan struct{} {
	c, _ := ctx.Value(replySentKey{}).(<-chan struct{})
	return c
}
