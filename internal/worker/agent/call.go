package agent

// Story 7.4: the call client (AD-3, AD-11, AD-22).
//
// In Hub mode a command that runs on a Worker host but acts on another
// Worker's session, for example `mn pipe_send` inside a session, does not
// reach the target through a local socket: the Worker forwards it to the Hub
// on a "ca" (call) stream and the Hub routes it. [CallClient] is that
// forwarder. It serves every welcomed [Link] like the op server does
// ([Connector.OnLink]) and remembers the current one, so a caller (the local
// socket handler, the MCP server on a Worker host) only calls [CallClient.Do]
// or [CallClient.Stream]; with no Hub connection both fail at once with
// worker_offline and nothing is queued.
//
// One call is one stream: the client opens it, writes exactly one op.request,
// then reads op.progress frames and one op.result or error frame. The client
// keeps the stream open until it has the answer, because the Hub reads the
// end of the stream as "the caller is gone". With an API key (usually a
// Worker-bound key read from the key file, [CallConfig.Key]) the request
// carries it as api_key and the Hub authenticates that key, which must be
// bound to this Worker; without one the Hub speaks for the Worker identity of
// the connection. The key is never logged and never part of an error.
//
// A write is never retried here (AD-15). If the connection is lost after the
// request was sent, the error is a [*CallLostError] (code worker_offline): the
// Hub may or may not have applied the write, and the caller must not repeat
// it blindly.
//
// Signed calls (epic E5, change map item A7). On a connection whose welcome
// states call_sign_v1 the Worker signs every call that can reach a Worker,
// also a call to itself, on the call stream and on the master lane, with the
// identity key of the connection and the purpose call-proof
// (proto.CallProofData): the proof binds this Worker as the sender, the target
// Worker, the operation, the calling session and the exact bytes of the
// arguments in the call frame, with a nonce that is new for every attempt. A
// retry of a write is a new call with the same request id and the same
// arguments, so it gets a new proof. A target given as text is resolved with
// target_resolve first, which the Hub answers itself, and the call names the
// target it resolved to; a retry of a write keeps the target of its first
// attempt (call_pin.go). A call of an operation the Hub always answers itself
// (the caller inventory) carries no proof. The nonce of a signed call stays
// in the open calls of the connection, with the target Worker it was signed
// for, until the call ends. On a connection without call_sign_v1 the Worker
// calls as before: no proof and no target_resolve.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// DefaultCallTimeout bounds a unary call from the first byte to the answer.
// A streaming call is bounded by its caller's context. It is longer than the
// two minutes the Hub's router waits for a Worker's answer to a write, so that
// a Hub that answers "unknown" at its own deadline is still heard; if this
// timer does fire after the request was sent, the outcome of a write is
// unknown, like a lost connection (see [CallLostError]).
const DefaultCallTimeout = 2*time.Minute + 30*time.Second

// CallConfig configures a [CallClient].
type CallConfig struct {
	// Key returns the API key to present, or "" to speak as the Worker
	// identity. It is called for every call, so a rotated key file takes
	// effect at once. Nil means no key.
	Key func() (string, error)
	// Timeout bounds a unary call; the default is [DefaultCallTimeout].
	Timeout time.Duration
	// WriteTimeout bounds one frame write; the default is [DefaultWriteTimeout].
	WriteTimeout time.Duration
}

// CallClient forwards ops to the Hub on call streams.
type CallClient struct {
	cfg CallConfig

	mu  sync.Mutex
	cur *Link

	// pins are the targets of signed writes that their first attempt
	// resolved (call_pin.go).
	pins writePins
}

// NewCallClient returns a call client. Register [CallClient.Serve] with
// [Connector.OnLink] to give it the connection.
func NewCallClient(cfg CallConfig) *CallClient {
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultCallTimeout
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = DefaultWriteTimeout
	}
	return &CallClient{cfg: cfg}
}

// Serve is the [LinkHandler] of the client: it makes l the current link until
// l ends.
func (c *CallClient) Serve(l *Link) {
	c.mu.Lock()
	c.cur = l
	c.mu.Unlock()
	<-l.Context().Done()
	c.mu.Lock()
	if c.cur == l {
		c.cur = nil
	}
	c.mu.Unlock()
}

// Connected reports whether a Hub connection is up.
func (c *CallClient) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur != nil
}

// Welcome returns the welcome of the current Hub connection; false when
// there is none.
func (c *CallClient) Welcome() (HubWelcome, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cur == nil || c.cur.Context().Err() != nil {
		return HubWelcome{}, false
	}
	return c.cur.Welcome, true
}

type noCallKey struct{}

// withoutCallKey marks a call that speaks as the Worker identity of the
// connection only: no API key is read or sent (the Worker's own reports).
func withoutCallKey(ctx context.Context) context.Context {
	return context.WithValue(ctx, noCallKey{}, true)
}

func (c *CallClient) link() (*Link, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cur == nil || c.cur.Context().Err() != nil {
		return nil, proto.NewError(proto.CodeWorkerOffline, "this Worker is not connected to a Hub")
	}
	return c.cur, nil
}

// CallLostError says that the call ended after the request was sent and before
// the answer came: the Hub may have applied it. It is returned for every way a
// write ends there: the connection was lost, the Hub's answer was unreadable,
// the call's own timeout ran out, or the caller's context ended (the cause says
// which, and errors.Is finds it). A failure before the request was written is
// never a CallLostError: nothing was sent and the request may be made again.
type CallLostError struct{ Cause error }

// Error implements error.
func (e *CallLostError) Error() string {
	return "the connection to the Hub ended before it answered; the request may have been applied"
}

// Unwrap returns the cause.
func (e *CallLostError) Unwrap() error { return e.Cause }

// Is matches any *proto.Error with the code worker_offline, which is the code
// of this error.
func (e *CallLostError) Is(target error) bool {
	var t *proto.Error
	return errors.As(target, &t) && t != nil && t.Code == proto.CodeWorkerOffline
}

// As lets errors.As and proto.CodeOf see the *proto.Error behind it.
func (e *CallLostError) As(target any) bool {
	if t, ok := target.(**proto.Error); ok {
		*t = proto.NewError(proto.CodeWorkerOffline, e.Error())
		return true
	}
	return false
}

// callFrame is the op.request frame of a call stream. SourceSession is the
// session on this Worker that made the call, when it is known
// ([WithSourceSession]); the Hub looks up its session-control grant.
type callFrame struct {
	Type          string          `json:"type"`
	Op            string          `json:"op"`
	RequestID     string          `json:"request_id"`
	Args          json.RawMessage `json:"args"`
	APIKey        string          `json:"api_key,omitempty"`
	SourceSession string          `json:"source_session,omitempty"`
	// ClientRule is the client rule of the local request this call forwards
	// ([WithClientRule]): an audit label for the Hub, never authorization.
	ClientRule string `json:"client_rule,omitempty"`
	// Caller is the proof of this attempt (epic E5), over the bytes of Args:
	// on a connection whose welcome states call_sign_v1, for a call that can
	// reach a Worker.
	Caller *proto.CallerProof `json:"caller,omitempty"`
}

type sourceSessionKey struct{}

type clientRuleKey struct{}

// WithClientRule returns a context whose calls name id as their client_rule
// (proto.ClientRuleHeader). An id that is not a valid client rule names none.
func WithClientRule(ctx context.Context, id string) context.Context {
	if !proto.ValidClientRule(id) {
		return ctx
	}
	return context.WithValue(ctx, clientRuleKey{}, id)
}

// clientRule returns the id of [WithClientRule], or "".
func clientRule(ctx context.Context) string {
	id, _ := ctx.Value(clientRuleKey{}).(string)
	return id
}

// WithSourceSession returns a context whose calls ([CallClient.Do],
// [CallClient.Stream]) name session as their source_session. An empty session
// names none.
func WithSourceSession(ctx context.Context, session string) context.Context {
	if session == "" {
		return ctx
	}
	return context.WithValue(ctx, sourceSessionKey{}, session)
}

// sourceSession returns the session of [WithSourceSession], or "".
func sourceSession(ctx context.Context) string {
	s, _ := ctx.Value(sourceSessionKey{}).(string)
	return s
}

// Do runs op on the Hub and decodes the result into out (a pointer; nil
// discards it). args is the op's argument struct or map. A Hub error frame is
// returned as a *proto.Error.
func (c *CallClient) Do(ctx context.Context, op string, args, out any) error {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	var raw json.RawMessage
	err := c.run(ctx, op, args, nil, func(body json.RawMessage) { raw = body })
	if err != nil {
		return err
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return proto.NewError(proto.CodeInternal, "the Hub sent a result this Worker cannot read")
	}
	return nil
}

// Stream runs a streaming op on the Hub. onElement gets the data of every
// op.progress frame in order; an error from it abandons the call and is
// returned. The call ends with the Hub's closing op.result, an error frame or
// ctx.
func (c *CallClient) Stream(ctx context.Context, op string, args any, onElement func(json.RawMessage) error) error {
	return c.run(ctx, op, args, onElement, func(json.RawMessage) {})
}

func (c *CallClient) run(ctx context.Context, op string, args any, onElement func(json.RawMessage) error, onResult func(json.RawMessage)) error {
	l, err := c.link()
	if err != nil {
		return err
	}
	req, err := c.request(ctx, op, args)
	if err != nil {
		return err
	}
	release, err := c.sign(ctx, l, &req)
	if err != nil {
		return err
	}
	defer release()
	if req.Caller == nil {
		return c.runRequest(ctx, l, req, isWriteOp(op), onElement, onResult)
	}
	var body json.RawMessage
	if err := c.runRequest(ctx, l, req, isWriteOp(op), onElement, func(b json.RawMessage) { body = b }); err != nil {
		return err
	}
	if err := l.checkOwnEnd(op, req.SourceSession, req.Caller, body); err != nil {
		return err
	}
	onResult(body)
	return nil
}

// checkOwnEnd runs the whole check of design 3.5 at the caller's end of a
// call with two ends (a file transfer) that this Worker signed on l, over
// the result of its call, while the call is still open: the result carries
// the proof the Hub relays to this end; its nonce is the nonce of this call
// (own, the proof this Worker sent), which is open, and it verifies with this Worker's own key over itself as
// the sender, the target Worker it signed that call for, op, the calling
// session and the digest of the relayed argument bytes. Any other operation
// passes. A proof that is missing is caller_proof_required, one that does
// not check out caller_proof_invalid; nothing of the transfer is started.
func (l *Link) checkOwnEnd(op, session string, own *proto.CallerProof, result json.RawMessage) error {
	if row, _ := ops.LookupCallers(op); !row.TwoEnds {
		return nil
	}
	var r struct {
		Caller *proto.RelayedCallerProof `json:"caller"`
	}
	if json.Unmarshal(result, &r) != nil || r.Caller == nil {
		return proto.NewError(proto.CodeCallerProofRequired, "the Hub's admission of this transfer carries no proof of this Worker's call")
	}
	nonce, sig, args, err := r.Caller.Decode()
	if err != nil {
		return err
	}
	invalid := proto.NewError(proto.CodeCallerProofInvalid, "the Hub's admission of this transfer carries no proof of a call this Worker has open")
	target, open := l.open.target(nonce)
	if own == nil || r.Caller.Nonce != own.Nonce || !open || l.key == nil {
		return invalid
	}
	data, err := proto.CallProofData(l.Welcome.WorkerID, target, op, session, args, nonce)
	if err != nil || identity.Verify(l.key.Public(), identity.PurposeCallProof, data, sig) != nil {
		return invalid
	}
	return nil
}

// runRequest writes a request on exactly the supplied link. The master broker
// builds its own strict envelope without using the normal credential builder.
func (c *CallClient) runRequest(ctx context.Context, l *Link, req any, write bool, onElement func(json.RawMessage) error, onResult func(json.RawMessage)) error {
	// Whatever can be wrong with the frame itself (it does not encode, it is too
	// large) is found here, before a stream is opened and before a byte is
	// written: that is the only kind of failure that proves nothing was sent. An
	// error of the write below is a failure of the connection, which may come
	// after the whole frame has reached the Hub.
	if err := proto.WriteFrame(io.Discard, proto.StreamFrameLimit, req); err != nil {
		var pe *proto.Error
		if errors.As(err, &pe) {
			return pe
		}
		return proto.NewError(proto.CodeInvalidArgument, "the call cannot be encoded")
	}
	st, err := l.Session.OpenCall(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return proto.NewError(proto.CodeWorkerOffline, "the connection to the Hub could not take a new call")
	}
	// A context that ends abandons the stream, which ends the blocked read.
	stop := context.AfterFunc(ctx, st.Reset)
	defer stop()

	_ = st.SetWriteDeadline(time.Now().Add(c.cfg.WriteTimeout))
	if err := st.WriteFrame(req); err != nil {
		st.Reset()
		if write {
			// The write of the frame failed on the connection: its bytes may
			// all have reached the Hub before the error (a write that completes
			// late, a deadline of the connection, a reset after the last byte).
			// The request may have been applied, so the outcome is unknown and
			// the caller must not send it again under another id.
			return &CallLostError{Cause: err}
		}
		return proto.NewError(proto.CodeWorkerOffline, "the call could not be sent to the Hub")
	}
	_ = st.SetWriteDeadline(time.Time{})
	// From here on the request is out. For a write, whatever ends the call
	// before its answer, the caller's cancellation and the call's own deadline
	// included, leaves the outcome unknown; for a read the context error is the
	// plain answer it always was.
	lost := func(cause error) error {
		st.Reset()
		if ctx.Err() != nil {
			if !write {
				return ctx.Err()
			}
			cause = ctx.Err()
		}
		return &CallLostError{Cause: cause}
	}
	for {
		body, err := readFrameCtx(ctx, st)
		if err != nil {
			return lost(err)
		}
		typ, err := proto.FrameType(body)
		if err != nil {
			return lost(err)
		}
		switch typ {
		case proto.TypeOpProgress:
			if onElement == nil {
				continue
			}
			var f struct {
				Data json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(body, &f); err != nil {
				return lost(err)
			}
			if err := onElement(f.Data); err != nil {
				st.Reset()
				return err
			}
		case proto.TypeOpResult:
			var f struct {
				Result json.RawMessage `json:"result"`
			}
			if err := json.Unmarshal(body, &f); err != nil {
				return lost(err)
			}
			_ = st.Close()
			onResult(f.Result)
			return nil
		case proto.TypeError:
			var f proto.ErrorFrame
			if err := json.Unmarshal(body, &f); err != nil {
				return lost(err)
			}
			_ = st.Close()
			return f.Err()
		}
		// Any other frame type is ignored: minor protocol changes are additive.
	}
}

// isWriteOp reports whether op changes state (a catalog write or an op that
// mutates), whose outcome is unknown when
// the call ends after the request was sent.
func isWriteOp(op string) bool {
	o, ok := ops.Lookup(op)
	return ok && o.ChangesState()
}

// request builds the op.request frame, including the API key if one is set and
// the source session of ctx if there is one.
func (c *CallClient) request(ctx context.Context, op string, args any) (callFrame, error) {
	if op == "" {
		return callFrame{}, proto.NewError(proto.CodeInvalidArgument, "an operation name is required")
	}
	body := json.RawMessage("{}")
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return callFrame{}, proto.NewError(proto.CodeInvalidArgument, "the arguments cannot be encoded")
		}
		body = b
	}
	f := callFrame{Type: proto.TypeOpRequest, Op: op, RequestID: ops.NewUUIDv7(), Args: body, SourceSession: sourceSession(ctx), ClientRule: clientRule(ctx)}
	if ops.RDPClientOp(op) {
		// The desktop grant belongs to the identity of this link.
		f.SourceSession, f.ClientRule = "", ""
		return f, nil
	}
	if skip, _ := ctx.Value(noCallKey{}).(bool); skip {
		f.SourceSession = ""
	} else if c.cfg.Key != nil {
		k, err := c.cfg.Key()
		if err != nil {
			// The error of a key source can quote a path, never the key.
			return callFrame{}, proto.NewError(proto.CodeUnauthenticated, fmt.Sprintf("the API key cannot be read: %v", err))
		}
		f.APIKey = k
	}
	return f, nil
}

// signsCalls reports whether the calls on l are signed: its welcome states
// call_sign_v1.
func (l *Link) signsCalls() bool { return l.Welcome.CallSignV1 }

// signedOp reports whether a call of op can reach a Worker, so that it
// carries a proof on a connection that signs: the caller inventory has a row
// for op that the Hub does not always answer itself. The envelope of the
// master lane is not signed; [Link.signMaster] signs the operation it carries.
func signedOp(op string) bool {
	r, ok := ops.LookupCallers(op)
	return ok && !r.HubAnswers && r.Target != ops.TargetFromInner
}

// sign gives the call frame f on l its proof when l signs and the call can
// reach a Worker: a target given as text is resolved first, and the frame
// then carries the arguments in the form the proof signs. release ends the
// open call; it is called when the call has its answer or failed. Nothing is
// sent of the call when sign fails.
func (c *CallClient) sign(ctx context.Context, l *Link, f *callFrame) (release func(), err error) {
	if !l.signsCalls() || !signedOp(f.Op) {
		return func() {}, nil
	}
	if bytes.Equal(bytes.TrimSpace(f.Args), []byte("null")) {
		f.Args = json.RawMessage("{}") // the Hub reads null arguments as none
	}
	if f.Args, err = c.resolveTarget(ctx, l, *f); err != nil {
		return nil, err
	}
	args, err := proto.CallArgsBytes(f.Args)
	if err != nil {
		return nil, err
	}
	target, err := signedTarget(f.Op, args, l.Welcome.WorkerID, true)
	if err != nil {
		return nil, err
	}
	proof, release, err := l.prove(f.Op, target, f.SourceSession, args)
	if err != nil {
		return nil, err
	}
	f.Args, f.Caller = args, &proof
	return release, nil
}

// resolveTarget returns the arguments of the call f with a target given as
// text replaced by the target that target_resolve returns for it, and other
// arguments unchanged. The resolution runs on l with the API key, the calling
// session and the operation of f, so that the Hub resolves the target for the
// caller that makes the call, as it would resolve it inside the call. Nothing
// of the call is sent before it: a resolution that ends with the connection
// is worker_offline, never an outcome that is unknown. A write with a request
// id that this client resolved before reuses that target (call_pin.go).
func (c *CallClient) resolveTarget(ctx context.Context, l *Link, f callFrame) (json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(f.Args, &obj) != nil {
		return f.Args, nil // not an object: the proof refuses it
	}
	var text string
	if t, ok := obj["target"]; !ok || json.Unmarshal(t, &text) != nil {
		return f.Args, nil
	}
	// A retry of a write goes to the target its first attempt resolved to
	// (call_pin.go).
	id := pinKey(f.Op, obj)
	if id != "" {
		t, ok, bind, err := c.pins.acquire(ctx, id, f.Op, f.SourceSession, sha256.Sum256(f.Args))
		if err != nil {
			return nil, err
		}
		if ok {
			return withTarget(obj, t)
		}
		// This attempt makes the first binding; a concurrent attempt of the
		// same write waits for it.
		var bound *ops.Target
		defer func() { bind(bound) }()
		b, t, err := c.resolveText(ctx, l, f, obj)
		if err == nil {
			bound = &t
		}
		return b, err
	}
	b, _, err := c.resolveText(ctx, l, f, obj)
	return b, err
}

// resolveText resolves the target given as text in obj with target_resolve
// and returns the arguments with the resolved target and that target.
func (c *CallClient) resolveText(ctx context.Context, l *Link, f callFrame, obj map[string]json.RawMessage) (json.RawMessage, ops.Target, error) {
	rf := callFrame{Type: proto.TypeOpRequest, Op: ops.OpTargetResolve, RequestID: ops.NewUUIDv7(),
		APIKey: f.APIKey, SourceSession: f.SourceSession}
	var err error
	op, _ := json.Marshal(f.Op)
	if rf.Args, err = json.Marshal(map[string]json.RawMessage{"target": obj["target"], "op": op}); err != nil {
		return nil, ops.Target{}, proto.NewError(proto.CodeInvalidArgument, "the target cannot be encoded")
	}
	var raw json.RawMessage
	if err := c.runRequest(ctx, l, rf, false, nil, func(body json.RawMessage) { raw = body }); err != nil {
		if lost := (*CallLostError)(nil); errors.As(err, &lost) {
			return nil, ops.Target{}, proto.NewError(proto.CodeWorkerOffline, "the connection to the Hub ended before it resolved the target; nothing of the call was sent")
		}
		return nil, ops.Target{}, err
	}
	var t ops.Target
	if json.Unmarshal(raw, &t) != nil || t.WorkerID == "" || t.Validate() != nil {
		return nil, ops.Target{}, proto.NewError(proto.CodeInternal, "the Hub resolved the target into a target this Worker cannot read")
	}
	b, err := withTarget(obj, t)
	if err != nil {
		return nil, ops.Target{}, err
	}
	return b, t, nil
}

// withTarget returns the arguments obj with the member target set to t.
func withTarget(obj map[string]json.RawMessage, t ops.Target) (json.RawMessage, error) {
	tb, err := json.Marshal(t)
	if err != nil {
		return nil, proto.NewError(proto.CodeInternal, "the resolved target cannot be encoded")
	}
	out := make(map[string]json.RawMessage, len(obj))
	for k, v := range obj {
		out[k] = v
	}
	out["target"] = tb
	b, err := json.Marshal(out)
	if err != nil {
		return nil, proto.NewError(proto.CodeInvalidArgument, "the arguments cannot be encoded")
	}
	return b, nil
}

// signedTarget returns the Worker that a call of op with the arguments args
// addresses, from the member the Hub routes op by (the caller inventory):
// target.worker_id of the arguments, or their member worker_id, or self when
// they name no Worker. The call server reads worker_id of sessions_list by
// its exact name, while JSON names match here without regard to case: a
// sessions_list on the call stream (callStream) that names worker_id in
// another spelling is invalid_argument, so that the two cannot read
// different Workers.
func signedTarget(op string, args []byte, self string, callStream bool) (string, error) {
	if callStream && op == ops.OpSessionsList {
		var obj map[string]json.RawMessage
		_ = json.Unmarshal(args, &obj)
		for name := range obj {
			if name != "worker_id" && strings.EqualFold(name, "worker_id") {
				return "", proto.NewError(proto.CodeInvalidArgument, fmt.Sprintf("the member %q of the arguments must be written \"worker_id\"", name))
			}
		}
	}
	var a struct {
		Target   json.RawMessage `json:"target"`
		WorkerID json.RawMessage `json:"worker_id"`
	}
	_ = json.Unmarshal(args, &a)
	row, _ := ops.LookupCallers(op)
	switch row.Target {
	case ops.TargetFromTarget:
		var t struct {
			WorkerID string `json:"worker_id"`
		}
		if json.Unmarshal(a.Target, &t) == nil && t.WorkerID != "" {
			return t.WorkerID, nil
		}
	case ops.TargetFromWorkerID, ops.TargetFromRequest:
		var id string
		if json.Unmarshal(a.WorkerID, &id) == nil && id != "" {
			return id, nil
		}
	}
	return self, nil
}

// signMaster gives the master call req of the calling session session its
// proof when l signs and the operation the call carries can reach a Worker:
// the proof covers that operation and the bytes of its arguments, which the
// frame then carries in the form the proof signs. The arguments of the master
// lane name their target as an object. release ends the open call.
func (l *Link) signMaster(req *proto.MasterCallRequest, session string) (release func(), err error) {
	if !l.signsCalls() || !signedOp(req.Args.Operation) {
		return func() {}, nil
	}
	args, err := proto.CallArgsBytes(req.Args.Arguments)
	if err != nil {
		return nil, err
	}
	target, err := signedTarget(req.Args.Operation, args, l.Welcome.WorkerID, false)
	if err != nil {
		return nil, err
	}
	proof, release, err := l.prove(req.Args.Operation, target, session, args)
	if err != nil {
		return nil, err
	}
	req.Args.Arguments, req.Caller = args, &proof
	return release, nil
}

// prove returns the proof of a call of op for the Worker target from the
// calling session source with the argument bytes args, signed with the key of
// l under a new nonce, and records the nonce in the open calls of l until
// release is called.
func (l *Link) prove(op, target, source string, args []byte) (proof proto.CallerProof, release func(), err error) {
	if l.key == nil {
		return proto.CallerProof{}, nil, proto.NewError(proto.CodeInternal, "the connection has no identity key to sign the call")
	}
	nonce := make([]byte, proto.CallProofNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return proto.CallerProof{}, nil, proto.NewError(proto.CodeInternal, "no nonce for the call proof")
	}
	data, err := proto.CallProofData(l.Welcome.WorkerID, target, op, source, args, nonce)
	if err != nil {
		return proto.CallerProof{}, nil, err
	}
	sig, err := l.key.Sign(identity.PurposeCallProof, data)
	if err != nil {
		return proto.CallerProof{}, nil, proto.NewError(proto.CodeInternal, "the call cannot be signed")
	}
	if proof, err = proto.NewCallerProof(nonce, sig); err != nil {
		return proto.CallerProof{}, nil, err
	}
	return proof, l.open.add(nonce, target), nil
}

// openCalls are the nonces of the signed calls of a connection that are
// open, each with the target Worker the call was signed for (epic E5): the
// caller's end of a call with two ends accepts a proof only with the nonce of
// a call it made itself, for that target. The zero value is empty.
type openCalls struct {
	mu sync.Mutex
	m  map[string]string
}

// add records nonce with target until release is called.
func (o *openCalls) add(nonce []byte, target string) (release func()) {
	k := string(nonce)
	o.mu.Lock()
	if o.m == nil {
		o.m = map[string]string{}
	}
	o.m[k] = target
	o.mu.Unlock()
	return func() {
		o.mu.Lock()
		delete(o.m, k)
		o.mu.Unlock()
	}
}

// target returns the target Worker of the open call whose proof has nonce;
// false when no open call has it.
func (o *openCalls) target(nonce []byte) (string, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	t, ok := o.m[string(nonce)]
	return t, ok
}

// readFrameCtx reads one frame and gives up when ctx ends. Resetting a
// transport stream half-closes it and drains the rest, so a read in flight can
// stay blocked on a silent Hub for the stream close timeout; the caller must
// not wait for it. The read still ends once the stream is gone.
func readFrameCtx(ctx context.Context, st *transport.Stream) (json.RawMessage, error) {
	type result struct {
		body json.RawMessage
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		body, err := st.ReadFrame()
		ch <- result{body, err}
	}()
	select {
	case r := <-ch:
		return r.body, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
