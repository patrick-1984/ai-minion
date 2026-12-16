package workers

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/hubid"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/logx"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

const (
	// controlTimeout bounds each read or write of a control frame after the
	// handshake.
	controlTimeout = 10 * time.Second
)

// Policy is the Hub-side restriction delivered in welcome (AD-12). The Worker
// combines it with its local policy and its local restrictions always win.
// Story 6.6 fills it from the Worker row.
type Policy struct {
	PreviewOnly bool `json:"preview_only"`
	// Unattended is the Unattended preset an administrator assigned to this
	// Android Worker (contract C1). The Worker keeps the last value for the
	// app; an older Worker ignores the member.
	Unattended bool `json:"unattended,omitempty"`
	// MigrateAsk: the Hub mapped the device's legacy Ask to Hub Manual
	// (AND-38); the app switches its own setting to Automatic once.
	MigrateAsk bool `json:"migrate_ask,omitempty"`
	// FilesSend and FilesReceive are the Hub's side of file transfer for this
	// Worker (gate finding 24, ops.HubFileRule values), for the app's status.
	FilesSend    string `json:"files_send,omitempty"`
	FilesReceive string `json:"files_receive,omitempty"`
}

// Welcome is the frame the Hub sends to an admitted Worker. proto_min and
// proto_max are the Hub's supported protocol range (current minor and N-1
// minor), which "minion update" checks for overlap (AD-4, A-10).
type Welcome struct {
	MasterSessionV1 bool `json:"master_session_v1,omitempty"`
	// LocalAuditV1 tells the Worker that this Hub records its local-write
	// reports (proto.OpLocalAuditV1); an older Hub omits it and the Worker
	// does not report.
	LocalAuditV1 bool `json:"local_audit_v1,omitempty"`
	// FilesV1 tells the Worker that this connection carries data legs
	// (stream kind fx, files.v1): set only when the Worker announced
	// proto.FeatureFilesV1, and then both sessions enable them
	// (transport.SessionOptions.Files). An older Hub omits it.
	FilesV1 bool `json:"files_v1,omitempty"`
	// AppInstallV1 tells the Worker that this Hub routes app_install and
	// app_install_status of a session on the master lane (v0.25.0), decided
	// on the apps_install flag of the verified grants and acceptances. Set
	// with MasterSessionV1; an older Hub omits it and the Worker sends the
	// ops on an ordinary call stream.
	AppInstallV1 bool   `json:"app_install_v1,omitempty"`
	UsagePolicy  int    `json:"usage_policy,omitempty"`
	Type         string `json:"type"`
	WorkerID     string `json:"worker_id"`
	Name         string `json:"name"`
	Owner        string `json:"owner"`
	// OwnerID is the stable id of the Worker's owner (protocol 2.0); Owner is
	// the display name. The Worker uses OwnerID for pipe_accept_from.
	OwnerID string `json:"owner_id"`
	Kind    string `json:"kind"`
	// Pending (F-02) tells the Worker that it is enrolled but not approved
	// yet: the Hub sends it no operations and refuses its calls (except
	// retiring itself) until its owner or an admin approves it. Approval ends
	// the connection, and the reconnect is welcomed without it.
	Pending bool   `json:"pending,omitempty"`
	Policy  Policy `json:"policy"`
	// Enforcement states the enforcement model of this connection to a
	// Worker that announced proto.FeaturePolicyMap (epic E4):
	// proto.EnforcementMap, to a pending Worker too. Absent means the legacy
	// model; a Worker ends the connection on any other value
	// (proto.ParseEnforcement).
	Enforcement string `json:"enforcement,omitempty"`
	// CallSignV1 states to a Worker that announced proto.FeatureCallSign
	// that this Hub relays signed calls (epic E5): the Worker signs its calls
	// that can reach a Worker (proto.CallerProof) and resolves a target given
	// as text first. An older Hub omits it, and the Worker then calls without
	// a proof.
	CallSignV1 bool `json:"call_sign_v1,omitempty"`
	// HubTLS states how the request of this connection reached the Hub
	// (v0.11.0, design 4.6): on the Hub's own TLS listener, with the key of
	// the certificate served on that connection, or not. The Worker compares
	// the key with the one it saw; it is information, never a verdict.
	HubTLS *HubTLS `json:"hub_tls,omitempty"`
	// DiagReportV1 tells a Worker that announced proto.FeatureDiagReportV1
	// that this Hub takes its diagnostics reports (proto.OpDiagReportV1):
	// close notices, the replayed journal tail and the device status.
	DiagReportV1 bool `json:"diag_report_v1,omitempty"`
	// AppJobV1 tells an Android Worker with install jobs that this Hub takes
	// app_job_v1: it re-decides a job's authority before a dispatch or a
	// recreation and records its final outcomes (AND-06).
	AppJobV1 bool `json:"app_job_v1,omitempty"`
	// ControllerV1 tells an Android Worker that announced
	// proto.FeatureAndroidControllerV1 that this Hub's app_job_v1 also
	// enrolls its Android controller and authorizes managed installs, and
	// that it routes device_packages (proto/controller.go). An older Hub
	// omits it: the Worker then never relays to the controller.
	ControllerV1 bool `json:"controller_v1,omitempty"`
	// UsageRestrictedV1 tells a Worker that announced
	// proto.FeatureUsageRestrictedV1 that it may stay connected in the
	// restricted state while its usage registration is unresolved (AND-29).
	UsageRestrictedV1 bool `json:"usage_restricted_v1,omitempty"`
	proto.Range
}

// The modes of [HubTLS].
const (
	// HubTLSOwn: the request arrived on the Hub's own TLS listener.
	HubTLSOwn = "own"
	// HubTLSOff: the request arrived as plain HTTP (TLS, if any, ended
	// before the Hub).
	HubTLSOff = "off"
)

// HubTLS is the hub_tls member of the welcome.
type HubTLS struct {
	Mode string `json:"mode"`
	// KeyHash is the SHA-256 of the SubjectPublicKeyInfo of the certificate
	// the Hub served on this connection (mode own).
	KeyHash identity.B64 `json:"key_sha256,omitempty"`
}

type servedTLSKeyCtx struct{}

// WithServedTLSKey returns ctx carrying key, which returns the SPKI hash of
// the certificate the Hub's TLS listener served on this connection, or nil
// when it is not known. The Hub's HTTP server sets it per connection.
func WithServedTLSKey(ctx context.Context, key func() []byte) context.Context {
	return context.WithValue(ctx, servedTLSKeyCtx{}, key)
}

// HubTLSOf decides once per request what the welcome states: own, with the
// key of the certificate served on this connection, when the request came
// over TLS to the Hub itself, else off.
func HubTLSOf(r *http.Request) *HubTLS {
	if r.TLS == nil {
		return &HubTLS{Mode: HubTLSOff}
	}
	out := &HubTLS{Mode: HubTLSOwn}
	// A resumed session chose no certificate in this handshake: no key is
	// stated (the Worker reports "unknown", never "keys differ").
	if key, ok := r.Context().Value(servedTLSKeyCtx{}).(func() []byte); ok && key != nil && !r.TLS.DidResume {
		out.KeyHash = key()
	}
	return out
}

// RevokeFrame is the signed revocation (AD-9, design 12.4). Sig is an Ed25519
// signature by the OPERATIONAL key whose certificate the connection presented,
// with purpose "revoke", over the transcript_hash of the handshake it answers,
// so it cannot be replayed on another connection.
type RevokeFrame struct {
	Type string       `json:"type"`
	Sig  identity.B64 `json:"sig"`
}

// SignRevoke signs a revocation for the handshake with the given
// transcript hash.
func SignRevoke(op *identity.Key, transcriptHash []byte) (RevokeFrame, error) {
	sig, err := op.Sign(identity.PurposeRevoke, transcriptHash)
	if err != nil {
		return RevokeFrame{}, err
	}
	return RevokeFrame{Type: proto.TypeRevoke, Sig: sig}, nil
}

// VerifyRevoke checks a revocation against the operational key of the
// connection's certificate and the current transcript hash.
func VerifyRevoke(hubPub ed25519.PublicKey, transcriptHash []byte, f RevokeFrame) error {
	return identity.Verify(hubPub, identity.PurposeRevoke, transcriptHash, f.Sig)
}

// Repository is the read side of the workers tables that the endpoint needs;
// *store.Store implements it.
type Repository interface {
	WorkerByPub(ctx context.Context, pub []byte) (store.WorkerRow, error)
	TombstoneByPub(ctx context.Context, pub []byte) (store.TombstoneRow, error)
}

// Limiter is the shared rate limiter (internal/ratelimit); *ratelimit.Limiter
// implements it.
type Limiter interface {
	Allow(policy ratelimit.Policy, ip netip.Addr, target string) (allowed bool, retryAfter time.Duration)
}

// Auditor records security-relevant events (AD-20); *audit.Log implements it.
type Auditor interface {
	Record(ctx context.Context, ev audit.Event) error
}

// ModeHandler serves a handshake mode other than connect after the handshake
// succeeded: enroll_invite (Story 4.5), enroll_code (epic E1) and register
// (epic E2). It
// answers the Worker through the [Conn] (Welcome, Reject) and returns when it
// is done; an error is logged and the connection closed.
type ModeHandler interface {
	Handle(ctx context.Context, c *Conn) error
}

// Config configures a [Handler]. Identity, Repository and Registry are
// required.
type Config struct {
	// Identity is the Hub identity (root, operational key, certificate).
	Identity   *Identity
	Repository Repository
	Registry   *Registry
	// Limiter, when set, applies the connect policy by client IP before the
	// handshake. The Service always sets one.
	Limiter Limiter
	// ClientIP resolves the client address of a request (trusted proxy
	// headers included). The default is the peer address of the connection.
	ClientIP func(*http.Request) netip.Addr
	// Auditor, when set, records revocations that were delivered.
	Auditor Auditor
	// Chain returns the transition chain sent in connect mode (Story 4.9).
	Chain func(ctx context.Context) ([]identity.Transition, error)
	// Policy returns the Hub-side policy of a Worker; the default is no
	// restriction.
	Policy func(ctx context.Context, w store.WorkerRow) (Policy, error)
	// OwnerName returns the display name sent as welcome.owner; the default
	// is the owner id. The auth module wires the user name.
	OwnerName func(ctx context.Context, ownerID string) string
	// RemoveWorker removes a Worker's enrollment and leaves a tombstone. It
	// serves the worker_retire call (Story 4.7); without it the Hub answers
	// that call with unsupported_op. The Service sets it from the store; the
	// Hub module replaces it with the full removal through
	// [Service.SetRemoveWorker].
	RemoveWorker RemoveWorkerFunc
	// Current is the Hub's protocol version; the zero value means
	// proto.Current.
	Current proto.Version
	// Session tunes the yamux session (tests inject a clock).
	Session transport.SessionOptions
	// HandshakeTimeout bounds the AD-6 handshake; zero means the transport
	// default.
	HandshakeTimeout time.Duration
	// Now is the wall clock of the certificate expiry check inside the
	// handshake; nil means time.Now.
	Now func() time.Time
	// Streams bounds the inbound streams of the Workers' sessions, per Worker
	// and for the whole Hub; a zero member selects its default (admission.go).
	Streams StreamLimits
	// AccessMaps reads the facts of the access maps and their change marks
	// (epic E4, policy_push.go); nil: the Hub states no enforcement and sends
	// no map.
	AccessMaps AccessMapStore
	Logger     *slog.Logger
}

// Handler serves GET /api/v1/worker/connect.
type Handler struct {
	// controllerV1 says that app_job_v1 serves the Android controller kinds
	// (Service.SetControllerV1).
	controllerV1 atomic.Bool
	cfg          Config
	telemetry    telemetryBox
	log          *slog.Logger
	mu           sync.RWMutex
	modes        map[transport.Mode]ModeHandler
	codes        *Enroller      // claims the invitation codes of enroll_code (epic E1)
	regs         *Registrations // the limits of the register mode before key work (epic E2)
	// policy delivers the access maps (epic E4); nil without AccessMaps.
	policy *policyPush
	done   chan struct{}
	once   sync.Once

	// afterRecheck, when set by a test before the first connect, is called
	// when the post-registration admission recheck of a connection has
	// finished (whatever its outcome), so that a test can order its own
	// changes after it deterministically.
	afterRecheck func()

	// beforeRegister, when set by a test before the first connect, is called
	// after the welcome was sent and before the connection is admitted to the
	// registry: the point where a handshake that stalled can meet an activation.
	beforeRegister func()

	// removeMu guards remove and removeAudited, which [Handler.SetRemoveWorker]
	// may replace while connections are served.
	removeMu      sync.RWMutex
	remove        RemoveWorkerFunc
	removeAudited bool

	// diag records the connections and their ends (AND-08); nil records
	// nothing.
	diag atomic.Pointer[Diag]

	// callMu guards callOps, the ops that later stories serve on the call
	// streams ([Handler.HandleCallOp]).
	callMu  sync.RWMutex
	callOps map[string]CallOp

	// admOnce creates adm, the stream counters of all Workers.
	admOnce sync.Once
	adm     *streamAdmission

	// connMu guards live and stopped. Every accepted connection is in live
	// from the upgrade until its handler returns, so that Shutdown reaches
	// the ones that are still in the handshake; wg counts the running
	// handlers for [Handler.Wait].
	connMu  sync.Mutex
	live    map[net.Conn]context.CancelFunc
	stopped bool
	wg      sync.WaitGroup
}

// NewHandler validates cfg and returns the endpoint handler.
func NewHandler(cfg Config) (*Handler, error) {
	switch {
	case cfg.Identity == nil:
		return nil, errors.New("workers: the connect handler needs the Hub identity")
	case cfg.Repository == nil:
		return nil, errors.New("workers: the connect handler needs a repository")
	case cfg.Registry == nil:
		return nil, errors.New("workers: the connect handler needs a registry")
	}
	if cfg.Current == (proto.Version{}) {
		cfg.Current = proto.Current
	}
	if cfg.ClientIP == nil {
		cfg.ClientIP = peerIP
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	h := &Handler{cfg: cfg, log: log, modes: map[transport.Mode]ModeHandler{}, done: make(chan struct{}),
		live: map[net.Conn]context.CancelFunc{}, remove: cfg.RemoveWorker}
	if cfg.AccessMaps != nil {
		h.policy = newPolicyPush(cfg.AccessMaps, log)
	}
	return h, nil
}

// SetRemoveWorker replaces the function that serves the worker_retire call. A
// removal that writes the audit record itself, inside its own transaction,
// passes audited true, so that the call does not write a second, best-effort
// record. A nil f makes the Hub answer worker_retire with unsupported_op. Safe
// to call before and while the Handler serves.
func (h *Handler) SetRemoveWorker(f RemoveWorkerFunc, audited bool) {
	h.removeMu.Lock()
	defer h.removeMu.Unlock()
	h.remove, h.removeAudited = f, audited && f != nil
}

func (h *Handler) removal() (f RemoveWorkerFunc, audited bool) {
	h.removeMu.RLock()
	defer h.removeMu.RUnlock()
	return h.remove, h.removeAudited
}

// Handle registers the handler of an additional handshake mode. connect is
// served by the Handler itself and cannot be replaced.
func (h *Handler) Handle(mode transport.Mode, m ModeHandler) error {
	if mode == transport.ModeConnect || !mode.Valid() || m == nil {
		return fmt.Errorf("workers: cannot register a handler for mode %q", mode)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, dup := h.modes[mode]; dup {
		return fmt.Errorf("workers: mode %q already has a handler", mode)
	}
	h.modes[mode] = m
	return nil
}

// setCodes installs the enroller that claims the invitation code of an
// enroll_code connection before the Hub answers (epic E1).
func (h *Handler) setCodes(e *Enroller) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.codes = e
}

func (h *Handler) codeEnroller() *Enroller {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.codes
}

// setRegistrations installs the registrations service, which applies the
// limits of the register mode after the hello and before any key work (epic
// E2).
func (h *Handler) setRegistrations(r *Registrations) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.regs = r
}

func (h *Handler) registrations() *Registrations {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.regs
}

// watchConn is a net.Conn that can watch the connection while nothing else
// reads it. watch starts one background read of a single byte; the next Read
// of the owner of the connection receives that read's result (the byte or the
// error) before it reads the connection itself, so the stream the handshake
// sees is unchanged. Deadlines, Close and everything else pass through.
type watchConn struct {
	net.Conn

	mu      sync.Mutex
	pending chan watchResult // the outstanding background read, nil when none
}

type watchResult struct {
	b   byte
	err error
}

func newWatchConn(c net.Conn) *watchConn { return &watchConn{Conn: c} }

// watch starts the background read. onBreak is called when the read fails
// (the peer is gone) or returns data (the Worker spoke out of turn).
func (c *watchConn) watch(onBreak func()) {
	ch := make(chan watchResult, 1)
	c.mu.Lock()
	if c.pending != nil {
		c.mu.Unlock()
		return // one background read at a time
	}
	c.pending = ch
	c.mu.Unlock()
	go func() {
		var b [1]byte
		for {
			n, err := c.Conn.Read(b[:])
			if n > 0 {
				ch <- watchResult{b: b[0]}
				onBreak()
				return
			}
			if err != nil {
				ch <- watchResult{err: err}
				onBreak()
				return
			}
		}
	}()
}

// Read hands the result of the background read to the first Read after it,
// then reads the connection.
func (c *watchConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.mu.Lock()
	ch := c.pending
	c.pending = nil
	c.mu.Unlock()
	if ch == nil {
		return c.Conn.Read(p)
	}
	r := <-ch
	if r.err != nil {
		return 0, r.err
	}
	p[0] = r.b
	return 1, nil
}

func (h *Handler) modeHandler(mode transport.Mode) ModeHandler {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.modes[mode]
}

// Shutdown makes the handler refuse new connections and ends the ones that
// are still being authenticated: their context is cancelled and their
// connection closed. Online Workers end through h.done; the caller also
// closes the registry's sessions. Use [Handler.Wait] to drain the handlers.
func (h *Handler) Shutdown() {
	h.once.Do(func() {
		h.connMu.Lock()
		h.stopped = true
		close(h.done)
		conns := h.live
		h.live = map[net.Conn]context.CancelFunc{}
		h.connMu.Unlock()
		for c, cancel := range conns {
			cancel()
			_ = c.Close()
		}
	})
}

// Wait blocks until every running connection handler has returned or ctx is
// done. Call it after [Handler.Shutdown], before the services the handlers
// use (store, audit log) are stopped.
func (h *Handler) Wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// begin registers a running handler; it reports false after Shutdown.
func (h *Handler) begin() bool {
	h.connMu.Lock()
	defer h.connMu.Unlock()
	if h.stopped {
		return false
	}
	h.wg.Add(1)
	return true
}

// track adds an accepted connection to the live set; it reports false (and
// the caller closes the connection) when Shutdown already ran.
func (h *Handler) track(c net.Conn, cancel context.CancelFunc) bool {
	h.connMu.Lock()
	defer h.connMu.Unlock()
	if h.stopped {
		return false
	}
	h.live[c] = cancel
	return true
}

func (h *Handler) untrack(c net.Conn) {
	h.connMu.Lock()
	delete(h.live, c)
	h.connMu.Unlock()
}

// ServeHTTP implements http.Handler. It blocks while the Worker is connected:
// the HTTP connection is the Worker's WebSocket.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.begin() {
		writeHTTPError(w, proto.NewError(proto.CodeWorkerOffline, "the Hub is shutting down"), time.Second)
		return
	}
	defer h.wg.Done()
	ip := h.cfg.ClientIP(r)
	if h.cfg.Limiter != nil {
		// Before the upgrade and the handshake: a flood costs one cheap
		// refusal, never a key agreement (AD-19).
		if ok, wait := h.cfg.Limiter.Allow(ratelimit.PolicyConnect, ip, ""); !ok {
			writeHTTPError(w, proto.NewError(proto.CodeRateLimited, "too many connection attempts; retry later"), wait)
			return
		}
	}

	// The snapshot (operational key, certificate, root, generation) is taken
	// ONCE, together, before the upgrade (design 9.6). A Hub without a serving
	// certificate refuses the connection here: no certificate yet (B0 to B2) or
	// an expired one.
	snap, err := h.cfg.Identity.Snapshot()
	if err != nil {
		h.refuseNotServing(w, err)
		return
	}
	// The chain is read before the upgrade, so that a failure is an ordinary
	// HTTP error and no WebSocket has to be closed (Story 4.9: the chain is
	// read from the database, per connection, so a rotation is visible at
	// once). The chain is cut at the root of the snapshot: a Worker applies
	// the whole chain it receives and requires the result to be the root it
	// meets.
	chain, err := h.chain(r.Context())
	if err != nil {
		h.log.Error("worker connect: cannot read the transition chain", "error", err)
		writeHTTPError(w, proto.NewError(proto.CodeInternal, ""), 0)
		return
	}
	chain = chainUpTo(chain, snap.RootPub)
	hubTLS := HubTLSOf(r)
	if h.registrations() != nil {
		// The check before a key renewal can rely on the refusal of admit.
		w.Header().Set(transport.HeaderRegisterCheck, "1")
	}
	conn, err := transport.Accept(w, r)
	if err != nil {
		return // Accept has answered the request
	}
	// Layer L1 of the traffic metrics: the payload bytes of this WebSocket,
	// from the upgrade to the close, the handshake included.
	var ct ConnTelemetry
	handshakeOK := false
	if t := h.telemetry.get(); t != nil {
		conn, ct = t.Conn(conn)
		defer func() { ct.Closed(handshakeOK) }()
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if !h.track(conn, cancel) {
		_ = conn.Close() // Shutdown ran between begin and the upgrade
		return
	}
	defer h.untrack(conn)
	hc := transport.HubConfig{
		Key:     snap.OpKey,
		Cert:    snap.Cert,
		Now:     h.cfg.Now,
		Current: h.cfg.Current,
		Chain:   chain,
		Admit: func(wh transport.WorkerHello) error {
			return h.admit(wh, ip)
		},
		Timeout: h.cfg.HandshakeTimeout,
	}
	hsConn := conn
	// The connection is watched while the Hub holds it waiting: for a
	// registration that waits for a sign-in or an approval.
	var wc *watchConn
	if h.registrations() != nil {
		wc = newWatchConn(conn)
		hsConn = wc
	}
	// enroll_code: the code is claimed for this connection before the Hub
	// answers, and the claim carries the identity generation of the snapshot.
	var codeClaim *CodeClaim
	if e := h.codeEnroller(); e != nil {
		hc.EnrollCode = func(wh transport.WorkerHello) ([]byte, error) {
			cl, err := e.claimCode(ctx, wh, ip, snap.RootPub, func() bool { return h.cfg.Identity.Admit(snap.Generation) })
			if err != nil {
				return nil, err
			}
			codeClaim = cl
			return cl.password, nil
		}
	}
	res, err := transport.HubHandshake(hsConn, hc)
	if codeClaim != nil {
		codeClaim.wipe()
		// Every end of the connection ends the claim; handshakeFailed and
		// the mode handler end it earlier.
		defer codeClaim.release()
	}
	if err != nil {
		if codeClaim != nil {
			codeClaim.handshakeFailed(err)
		}
		// HubHandshake closed conn and told the Worker what it may know.
		logx.BestEffort(h.log, slog.LevelInfo, "worker connect: handshake failed", "client_ip", ip.String(), "code", string(transport.ErrorCode(err)))
		return
	}
	handshakeOK = true
	c := &Conn{h: h, res: res, ip: ip, code: codeClaim, snap: snap, hubTLS: hubTLS, tel: ct, watch: wc, req: r}
	defer c.finish()

	if res.Worker.Mode == transport.ModeConnect {
		err = h.serveConnect(ctx, c)
	} else if m := h.modeHandler(res.Worker.Mode); m != nil {
		err = m.Handle(ctx, c)
	} else {
		err = c.Reject(proto.NewError(proto.CodeInvalidArgument, "this Hub does not accept the "+string(res.Worker.Mode)+" mode"))
	}
	if err != nil {
		logx.BestEffort(h.log, slog.LevelInfo, "worker connect: ended", "client_ip", ip.String(), "error", err.Error())
	}
}

// admit runs after the Worker hello was read and validated, before the Hub
// sends anything.
func (h *Handler) admit(wh transport.WorkerHello, ip netip.Addr) error {
	if wh.Mode != transport.ModeConnect && h.modeHandler(wh.Mode) == nil {
		return proto.NewError(proto.CodeInvalidArgument, "this Hub does not accept the "+string(wh.Mode)+" mode")
	}
	if r := h.registrations(); r != nil && wh.Mode == transport.ModeRegister {
		return r.admit(wh, ip)
	}
	return nil
}

// refuseNotServing answers a connect before the upgrade when the Hub has no
// serving certificate: 503 hub_cert_expired with Retry-After once the
// certificate expired, otherwise 503 worker_offline (no certificate yet).
func (h *Handler) refuseNotServing(w http.ResponseWriter, err error) {
	if errors.Is(err, identity.ErrCertExpired) {
		writeHTTPError(w, proto.NewError(proto.CodeHubCertExpired,
			"the Hub certificate has expired; the Hub owner must re-issue it"), notServingRetry)
		return
	}
	writeHTTPError(w, proto.NewError(proto.CodeWorkerOffline,
		"the Hub is not set up to serve Workers yet (no certificate)"), notServingRetry)
}

// notServingRetry is the Retry-After of a refusal because the Hub does not
// serve; a re-issue ends it, and a Worker retries with its backoff anyway.
const notServingRetry = 30 * time.Second

// markFirstConnected records the first connect handshake that is about to
// register the Worker (design 12.3: it ends the Worker's eligibility for an
// enrollment re-issue). It is part of the admission: it runs before the Worker
// is published to the registry, so no connection is ever online without the
// record. A failure refuses the admission.
func (h *Handler) markFirstConnected(ctx context.Context, w store.WorkerRow) error {
	m, ok := h.cfg.Repository.(interface {
		MarkFirstConnected(ctx context.Context, workerID string, at int64) (bool, error)
	})
	if !ok || w.FirstConnectedAt != 0 {
		return nil
	}
	if _, err := m.MarkFirstConnected(context.WithoutCancel(ctx), w.ID, time.Now().UnixMilli()); err != nil {
		return fmt.Errorf("record the first connect of worker %s: %w", w.ID, err)
	}
	return nil
}

// recordHubCheck keeps the hub_check of the Worker's signed hello with the
// Worker, so that the approval page shows it also while the Worker is
// offline. A failure is logged; it does not refuse the connection.
func (h *Handler) recordHubCheck(ctx context.Context, w store.WorkerRow, check string) {
	m, ok := h.cfg.Repository.(interface {
		SetWorkerHubCheck(ctx context.Context, workerID, check string) error
	})
	if !ok || w.HubCheck == check {
		return
	}
	if err := m.SetWorkerHubCheck(context.WithoutCancel(ctx), w.ID, check); err != nil {
		h.log.Warn("worker connect: cannot record how the Worker checked this Hub", "worker_id", w.ID, "error", err.Error())
	}
}

// lastSeenTimeout bounds the write of a Worker's last_seen_at.
const lastSeenTimeout = 5 * time.Second

// lastSeenRetry is the wait between two writes of the last_seen_at of a
// registered connection whose first write failed (nanoseconds; atomic, so
// that a test can shorten it while connections of earlier tests still wait).
var lastSeenRetry atomic.Int64

func init() { lastSeenRetry.Store(int64(10 * time.Second)) }

// recordLastSeen writes the present time into the Worker's last_seen_at
// (epic E9: automatic removal of offline Workers) when its connection is about
// to be registered and when it ends, and reports whether the write succeeded.
// A failure is logged; it does not refuse or end the connection.
func (h *Handler) recordLastSeen(ctx context.Context, workerID string) bool {
	err := h.writeLastSeen(ctx, workerID)
	if err != nil {
		logx.BestEffort(h.log, slog.LevelWarn, "worker connect: cannot record when the Worker was last seen", "worker_id", workerID, "error", err.Error())
	}
	return err == nil
}

func (h *Handler) writeLastSeen(ctx context.Context, workerID string) error {
	m, ok := h.cfg.Repository.(interface {
		SetWorkerLastSeen(ctx context.Context, workerID string, at int64) error
	})
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lastSeenTimeout)
	defer cancel()
	return m.SetWorkerLastSeen(ctx, workerID, time.Now().UnixMilli())
}

// retryLastSeen writes last_seen_at of a registered connection whose write at
// the registration failed again until a write succeeds or the connection
// ends, so that a Hub that stops without notice soon after still has durable
// evidence that the Worker was seen (the hourly stamp may come too late).
func (h *Handler) retryLastSeen(ctx context.Context, sess interface{ Done() <-chan struct{} }, workerID string) {
	for {
		select {
		case <-sess.Done():
			return
		case <-time.After(time.Duration(lastSeenRetry.Load())):
		}
		if h.writeLastSeen(ctx, workerID) == nil {
			return
		}
	}
}

func (h *Handler) chain(ctx context.Context) ([]identity.Transition, error) {
	if h.cfg.Chain == nil {
		return nil, nil
	}
	return h.cfg.Chain(ctx)
}

// serveConnect decides what a connect from an authenticated key means
// (AD-6, AD-9): a tombstoned key gets a signed revoke, an unknown key a
// non-destructive not_enrolled and an enrolled Worker its welcome.
func (h *Handler) serveConnect(ctx context.Context, c *Conn) error {
	pub := []byte(c.res.WorkerPub)
	if t, err := h.cfg.Repository.TombstoneByPub(ctx, pub); err == nil {
		return c.revoke(ctx, t)
	} else if !errors.Is(err, store.ErrWorkerNotFound) {
		_ = c.Reject(proto.NewError(proto.CodeInternal, ""))
		return fmt.Errorf("read tombstone: %w", err)
	}
	w, err := h.cfg.Repository.WorkerByPub(ctx, pub)
	switch {
	case errors.Is(err, store.ErrWorkerNotFound) && slices.Contains(c.res.Worker.Features, proto.FeatureWorkerRetireV1):
		return h.retireUnknown(ctx, c)
	case errors.Is(err, store.ErrWorkerNotFound):
		h.log.Info("worker connect: unknown key", "fingerprint", c.fingerprint(), "client_ip", c.ip.String())
		return c.NotEnrolled()
	case err != nil:
		_ = c.Reject(proto.NewError(proto.CodeInternal, ""))
		return fmt.Errorf("read worker: %w", err)
	}
	return c.Welcome(ctx, w)
}

// retireUnknownTarget is the target of every retirement of an unknown key in
// the rate limiter: one shared bucket for the whole Hub, beside the bucket of
// the client address (an empty target would skip the shared one).
const retireUnknownTarget = "hub"

// unknownKeyWithdrawer records the retirement of a key the Hub does not
// know; *store.Store implements it.
type unknownKeyWithdrawer interface {
	WithdrawUnknownKey(ctx context.Context, pub []byte, label string, at int64) (store.TombstoneRow, error)
}

// retireUnknown answers the retirement connection (proto.FeatureWorkerRetireV1)
// of a key the Hub does not know (A2-10): a database restored from a backup
// made before the key's enrollment. Answering not_enrolled would end the
// Worker's pending revocation, and a later restore that holds the enrollment
// would bring the key back. The Hub records the key as removed (tombstone and
// withdrawal list) and answers with its signed revoke, which ends the
// revocation only now that the removal is durable. Any key can ask, so the
// retirement of an unknown key is rate limited; a refused one is repeated by
// the Worker later. A key enrolled meanwhile is welcomed, and the Worker
// retires it with its call.
func (h *Handler) retireUnknown(ctx context.Context, c *Conn) error {
	ws, ok := h.cfg.Repository.(unknownKeyWithdrawer)
	if !ok {
		return c.NotEnrolled()
	}
	if h.cfg.Limiter != nil {
		if ok, _ := h.cfg.Limiter.Allow(ratelimit.PolicyRetireUnknown, c.ip, retireUnknownTarget); !ok {
			return c.Reject(proto.NewError(proto.CodeRateLimited, "too many retirements of unknown Worker keys; retry later"))
		}
	}
	pub := []byte(c.res.WorkerPub)
	t, err := ws.WithdrawUnknownKey(ctx, pub, c.fingerprint(), time.Now().UnixMilli())
	if errors.Is(err, store.ErrWorkerExists) {
		w, err := h.cfg.Repository.WorkerByPub(ctx, pub)
		if err != nil {
			_ = c.Reject(proto.NewError(proto.CodeInternal, ""))
			return fmt.Errorf("read worker: %w", err)
		}
		return c.Welcome(ctx, w)
	}
	if err != nil {
		_ = c.Reject(proto.NewError(proto.CodeInternal, ""))
		return fmt.Errorf("record the retirement of an unknown key: %w", err)
	}
	h.log.Info("worker connect: recorded the retirement of a key this Hub does not know", "fingerprint", c.fingerprint(), "client_ip", c.ip.String())
	return c.revoke(ctx, t)
}

// Conn is an authenticated Worker connection after the handshake and before
// yamux: the Hub answers on it with exactly one of [Conn.Welcome],
// [Conn.NotEnrolled] and [Conn.Reject]. Mode handlers get it from the
// [Handler]. It is not safe for concurrent use.
type Conn struct {
	h    *Handler
	snap hubid.Snapshot // the identity this connection's handshake used
	res  *transport.HubResult
	ip   netip.Addr
	sent bool
	sess *transport.Session
	// code is the invitation code an enroll_code connection claimed (nil
	// otherwise).
	code *CodeClaim
	// hubTLS is what the welcome states about the path of this request.
	hubTLS *HubTLS
	// tel follows the connection for the traffic metrics; nil: none.
	tel ConnTelemetry
	// watch is the connection below the handshake when the Hub may hold it
	// waiting (registration), nil otherwise.
	watch *watchConn
	// req is the request of the WebSocket upgrade: a registration builds the
	// Hub addresses it sends from it.
	req *http.Request
}

// Worker returns the validated Worker hello.
func (c *Conn) Worker() transport.WorkerHello { return c.res.Worker }

// WorkerPub returns the authenticated public key of the Worker.
func (c *Conn) WorkerPub() ed25519.PublicKey { return c.res.WorkerPub }

// ClientIP returns the client address of the connection.
func (c *Conn) ClientIP() netip.Addr { return c.ip }

// ReadFrame reads one control frame the Worker sent inside the channel (for
// example invite.secret). It must be called before the Hub's answer.
func (c *Conn) ReadFrame() (json.RawMessage, error) {
	_ = c.res.Channel.SetReadDeadline(time.Now().Add(controlTimeout))
	defer func() { _ = c.res.Channel.SetReadDeadline(time.Time{}) }()
	return proto.ReadFrame(c.res.Channel, proto.StreamFrameLimit)
}

func (c *Conn) fingerprint() string {
	f, _ := identity.FingerprintOf(c.res.WorkerPub)
	return f.String()
}

func (c *Conn) write(v any) error {
	if c.sent {
		return errors.New("workers: the connection was already answered")
	}
	c.sent = true
	_ = c.res.Channel.SetWriteDeadline(time.Now().Add(controlTimeout))
	defer func() { _ = c.res.Channel.SetWriteDeadline(time.Time{}) }()
	return proto.WriteFrame(c.res.Channel, proto.StreamFrameLimit, v)
}

// sendPending writes a register.pending frame (epic E2). Unlike the answer
// (welcome, revoke, not_enrolled or an error), it may be sent several times
// while a registration waits for a sign-in or an approval.
func (c *Conn) sendPending(f proto.RegisterPending) error {
	if c.sent {
		return errors.New("workers: the connection was already answered")
	}
	_ = c.res.Channel.SetWriteDeadline(time.Now().Add(controlTimeout))
	defer func() { _ = c.res.Channel.SetWriteDeadline(time.Time{}) }()
	return proto.WriteFrame(c.res.Channel, proto.StreamFrameLimit, f)
}

// NotEnrolled answers an unknown key with the non-destructive not_enrolled
// frame (AD-9): the Worker keeps its state and retries. The connection is
// closed afterwards.
func (c *Conn) NotEnrolled() error {
	return c.write(map[string]string{"type": proto.TypeNotEnrolled})
}

// Reject answers with an error frame and closes the connection.
func (c *Conn) Reject(e *proto.Error) error { return c.write(e.Frame()) }

// revoke sends the signed revoke to a tombstoned key and records it.
func (c *Conn) revoke(ctx context.Context, t store.TombstoneRow) error {
	f, err := SignRevoke(c.snap.OpKey, c.res.TranscriptHash[:])
	if err != nil {
		_ = c.Reject(proto.NewError(proto.CodeInternal, ""))
		return err
	}
	if err := c.write(f); err != nil {
		return err
	}
	c.h.log.Info("worker connect: revoked a removed Worker", "worker_id", t.WorkerID, "client_ip", c.ip.String())
	if a := c.h.cfg.Auditor; a != nil {
		if err := a.Record(ctx, audit.Event{
			Actor: "worker:" + t.WorkerID, Action: "worker.connect", Target: t.WorkerID, Outcome: "revoked",
		}); err != nil {
			c.h.log.Warn("worker connect: cannot audit the revoke", "worker_id", t.WorkerID, "error", err.Error())
		}
	}
	return nil
}

// Welcome admits the Worker: it sends welcome, starts the yamux session,
// registers the Worker online and blocks until the session ends. The ops the
// Worker announced and the protocol version negotiated by the handshake are
// recorded in the registry.
func (c *Conn) Welcome(ctx context.Context, w store.WorkerRow) error {
	h := c.h
	pol := Policy{}
	if h.cfg.Policy != nil {
		p, err := h.cfg.Policy(ctx, w)
		if err != nil {
			_ = c.Reject(proto.NewError(proto.CodeInternal, ""))
			return fmt.Errorf("read policy: %w", err)
		}
		pol = p
	}
	owner := w.OwnerID
	if h.cfg.OwnerName != nil {
		owner = h.cfg.OwnerName(ctx, w.OwnerID)
	}
	// The key and the Worker row are checked: the bytes of the welcome
	// belong to this Worker's series, not to the unauthenticated ones.
	if c.tel != nil {
		c.tel.Authenticated(w.ID)
	}
	usagePolicy := 0
	if slices.Contains(c.res.Worker.Ops, ops.OpWorkerUsage) {
		usagePolicy = ops.UsageVersion
	}
	masterV1 := !w.Pending && slices.Contains(c.res.Worker.Features, proto.FeatureMasterSessionV1) && h.callOp(proto.OpMasterCallV1) != nil
	link := masterConnection{enabled: masterV1, transcript: append([]byte(nil), c.res.TranscriptHash[:]...)}
	// Data legs (files.v1) only when the Worker announced the feature: an
	// older Worker resets an unknown stream kind.
	filesV1 := !w.Pending && slices.Contains(c.res.Worker.Features, proto.FeatureFilesV1)
	// Map enforcement (epic E4) for a Worker that announced it, pending or
	// approved; only an approved one gets a map.
	enforcement := ""
	if h.policy != nil && slices.Contains(c.res.Worker.Features, proto.FeaturePolicyMap) {
		enforcement = proto.EnforcementMap
	}
	// Signed calls (epic E5) for a Worker that announced them. The maps of
	// the other Workers list an approved one with this value once the
	// registry admitted the connection (call_sign.go).
	callSign := callSigns(c.res.Worker.Features)
	var signsMark func(context.Context) error
	if err := c.write(Welcome{
		MasterSessionV1: masterV1,
		FilesV1:         filesV1,
		AppInstallV1:    masterV1,
		LocalAuditV1:    !w.Pending && h.callOp(proto.OpLocalAuditV1) != nil,
		UsagePolicy:     usagePolicy,
		Type:            proto.TypeWelcome,
		WorkerID:        w.ID,
		Name:            w.Name,
		Owner:           owner,
		OwnerID:         w.OwnerID,
		Kind:            w.Kind,
		Pending:         w.Pending,
		Policy:          pol,
		Enforcement:     enforcement,
		CallSignV1:      callSign,
		HubTLS:          c.hubTLS,
		Range:           proto.SupportedRange(h.cfg.Current),
		DiagReportV1: slices.Contains(c.res.Worker.Features, proto.FeatureDiagReportV1) &&
			h.callOp(proto.OpDiagReportV1) != nil,
		UsageRestrictedV1: slices.Contains(c.res.Worker.Features, proto.FeatureUsageRestrictedV1),
		AppJobV1: !w.Pending && slices.Contains(c.res.Worker.Features, proto.FeatureAppInstallJobsV1) &&
			h.callOp(proto.OpAppJobV1) != nil,
		ControllerV1: !w.Pending && slices.Contains(c.res.Worker.Features, proto.FeatureAndroidControllerV1) &&
			h.callOp(proto.OpAppJobV1) != nil && h.controllerV1.Load(),
	}); err != nil {
		return fmt.Errorf("send welcome: %w", err)
	}
	// The stream admission of this Worker is the session's budget: it is
	// consulted for every stream before its kind is read, so it must exist
	// before the accept loop of the session starts.
	adm := h.streamAdmission().attach(w.ID)
	sopts := h.cfg.Session
	sopts.Budget = adm
	sopts.Files = filesV1
	if t := h.telemetry.get(); t != nil {
		sopts.FrameTap = t.FrameTap(w.ID, w.Name)
	}
	sess, err := transport.NewSession(c.res.Channel, transport.RoleHub, sopts)
	if err != nil {
		adm.detach()
		return fmt.Errorf("start session: %w", err)
	}
	c.sess = sess
	// The session has one reader of its inbound streams: the accept loop of
	// the host below. The call streams are served by the handler's own
	// callStreams, registered before the Worker is online so that no hook of
	// the registry can take the kind; modules (the event ingest) join the host
	// from their Registry.OnAdd hook.
	host := newHostedSession(sess, adm, h.log)
	host.tel = h.telemetry.get()
	calls := newCallStreams(h, w, sess)
	calls.master = link
	host.Handle(transport.KindCall, calls)
	if h.beforeRegister != nil {
		h.beforeRegister()
	}
	if c.res.Worker.Mode == transport.ModeConnect {
		if err := h.markFirstConnected(ctx, w); err != nil {
			h.log.Error("worker connect: cannot record the first connect; the connection is closed", "worker_id", w.ID, "error", err.Error())
			_ = sess.Close()
			adm.detach()
			return err
		}
	}
	facts := CleanFacts(c.res.Worker.WorkerFacts)
	h.recordHubCheck(ctx, w, facts.HubCheck)
	// last_seen_at is written before the connection is registered, so that the
	// automatic removal never finds a Worker that was registered, however
	// briefly, with an older time. A connection that the activation fence
	// (below) refuses already is not counted as seen.
	admit := func() bool { return h.cfg.Identity.Admit(c.snap.Generation) }
	if !admit() {
		h.log.Info("worker connect: the Hub identity changed during the handshake; the connection is closed", "worker_id", w.ID)
		_ = sess.Close()
		adm.detach()
		return errors.New("workers: the Hub identity changed during the handshake")
	}
	stamped := h.recordLastSeen(ctx, w.ID)
	// An approved Worker in map enforcement is registered for change marks
	// before the facts of its first map are read; the registry opens no op
	// stream towards it until it acknowledged a current map.
	var maps *policyLink
	if enforcement != "" && !w.Pending {
		maps = h.policy.register(w.ID, host, c.snap.OpKey, c.snap.Cert.Serial)
	}
	admitted := h.cfg.Registry.addMapped(Online{
		WorkerID: w.ID,
		Name:     w.Name,
		OwnerID:  w.OwnerID,
		Kind:     w.Kind,
		Version:  c.res.Version,
		Ops:      c.res.Worker.Ops,
		// The hello is covered by the transcript hash that both peers signed
		// (AD-6): these are what the authenticated Worker announced.
		Features: c.res.Worker.Features,
		Facts:    facts,
		Pending:  w.Pending,

		TranscriptHash:  link.transcript,
		MasterSessionV1: masterV1,
		EnrollmentKey:   [32]byte(w.Pub),
		HubRoot:         bytes.Clone(c.snap.RootPub),
	}, host, c.snap.OpKey, func() bool {
		if !admit() {
			return false
		}
		if h.policy != nil && !w.Pending {
			// signs_calls follows the order in which the registry admits
			// the connections of the Worker (call_sign.go).
			signsMark = h.policy.admitSigns(w.ID, callSign)
		}
		return true
	}, maps)
	if !admitted {
		if maps != nil {
			h.policy.unregister(maps)
		}
		// The activation fence (design 9.6): the Hub identity changed while this
		// handshake was in progress, so this connection would sign with a
		// superseded key. It is closed and the Worker reconnects with backoff.
		h.log.Info("worker connect: the Hub identity changed during the handshake; the connection is closed", "worker_id", w.ID)
		_ = sess.Close()
		adm.detach()
		return errors.New("workers: the Hub identity changed during the handshake")
	}
	if !stamped {
		go h.retryLastSeen(ctx, sess, w.ID)
	}
	if signsMark != nil {
		if err := signsMark(ctx); err != nil {
			// The other Workers' maps may list the previous signs_calls: the
			// connection ends, and the next connection marks them.
			logx.BestEffort(h.log, slog.LevelWarn, "worker connect: cannot mark the access maps after a change of signs_calls; the connection is ended", "worker_id", w.ID, "error", err.Error())
			_ = sess.Close()
		}
	}
	var dconn *DiagConn
	if d := h.diag.Load(); d != nil {
		dconn = d.Connected(w, facts, c.res.Worker.Features)
	}
	// Registration is observable by the peer before this line. A local log
	// sink may stall at that instant; it must not pin the handler through Close.
	logx.BestEffort(h.log, slog.LevelInfo, "worker online", "worker_id", w.ID, "name", w.Name, "protocol", c.res.Version.String())
	h.recheckAdmitted(ctx, c, w, pol)
	if h.afterRecheck != nil {
		h.afterRecheck()
	}

	streams := make(chan struct{})
	go func() {
		defer close(streams)
		host.serve(ctx)
	}()
	if maps != nil {
		go maps.run(ctx)
	}
	stopping := false
	select {
	case <-sess.Done():
	case <-h.done:
		stopping = true
		_ = sess.Close()
	}
	<-streams
	h.recordLastSeen(ctx, w.ID)
	if d := h.diag.Load(); d != nil {
		d.Disconnected(dconn, sess.Err(), stopping)
	}
	logx.BestEffort(h.log, slog.LevelInfo, "worker offline", "worker_id", w.ID, "reason", causeText(sess.Err()))
	return nil
}

// recheckAdmitted closes the windows between reading the Worker row and the
// policy and registering the Worker online. A change that committed in between
// found the Worker offline and could not end a connection that did not exist
// yet; the Worker is registered now, so a change committing after this check
// finds it online and ends it, and one that committed before it is seen here.
// Either way the connection ends and the Worker's reconnect reads the new
// state:
//
//   - a removal: the reconnect gets the signed revoke of the tombstone (AD-9);
//   - a Hub-side policy change (Story 6.6): the reconnect gets the new policy
//     in its welcome. Without this check a Worker that connected while
//     preview_only was switched on would keep the policy it was welcomed with
//     for as long as it stays online, and repeating the restriction changes
//     nothing and ends nothing.
//
// A failed check ends the connection too (fail closed): the reconnect decides.
//
// Only this connection's own session is closed, never whatever the registry
// holds for the Worker: a late recheck of a superseded connection must not
// close the newer, correctly welcomed connection of the same Worker.
func (h *Handler) recheckAdmitted(ctx context.Context, c *Conn, w store.WorkerRow, welcomed Policy) {
	_, err := h.cfg.Repository.TombstoneByPub(ctx, []byte(c.res.WorkerPub))
	// Shutdown can cancel a recheck while the log output is stalled. Stop
	// waiting for these diagnostics when the connection is canceled.
	switch {
	case err == nil:
		logx.BestEffortUntil(ctx, h.log, slog.LevelInfo, "worker was removed while it connected; the connection is ended", "worker_id", w.ID)
	case !errors.Is(err, store.ErrWorkerNotFound):
		logx.BestEffortUntil(ctx, h.log, slog.LevelWarn, "worker connect: the removal check failed; the connection is ended", "worker_id", w.ID, "error", err.Error())
	default:
		// The row is read again now that the Worker is registered. An approval
		// that committed between the read of the row and the registration found
		// the Worker offline and could not end a connection that did not exist
		// yet; the same holds for a reassignment: it found no registered
		// session, so this connection would keep the welcome built for the
		// previous owner (and the read-back delivery of the new one would never
		// start). From here on a change finds the Worker online.
		row, rerr := h.cfg.Repository.WorkerByPub(ctx, []byte(c.res.WorkerPub))
		switch {
		case rerr != nil && !w.Pending:
			// The row cannot be read to compare: fail closed.
			logx.BestEffortUntil(ctx, h.log, slog.LevelWarn, "worker connect: the owner check failed; the connection is ended", "worker_id", w.ID, "error", rerr.Error())
		case w.Pending && (rerr != nil || !row.Pending):
			logx.BestEffortUntil(ctx, h.log, slog.LevelInfo, "worker was approved while it connected; the connection is ended to start it approved", "worker_id", w.ID)
		case rerr == nil && row.OwnerID != w.OwnerID:
			logx.BestEffortUntil(ctx, h.log, slog.LevelInfo, "worker was reassigned while it connected; the connection is ended to start with its new owner", "worker_id", w.ID)
		default:
			if h.cfg.Policy == nil {
				return
			}
			cur, perr := h.cfg.Policy(ctx, w)
			switch {
			case perr != nil:
				logx.BestEffortUntil(ctx, h.log, slog.LevelWarn, "worker connect: the policy check failed; the connection is ended", "worker_id", w.ID, "error", perr.Error())
			case cur != welcomed:
				logx.BestEffortUntil(ctx, h.log, slog.LevelInfo, "worker policy changed while it connected; the connection is ended", "worker_id", w.ID)
			default:
				return
			}
		}
	}
	_ = c.sess.Close()
}

// finish ends the connection. After a refusal frame the WebSocket close
// handshake delivers the frame before the Worker sees the close.
func (c *Conn) finish() {
	if c.sess != nil {
		_ = c.sess.Close()
		return
	}
	_ = c.res.Channel.Close()
}

func causeText(err error) string {
	if err == nil {
		return "closed"
	}
	return err.Error()
}

// peerIP is the default client address: the peer of the connection.
func peerIP(r *http.Request) netip.Addr {
	ip, err := ratelimit.ParseRemote(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return ip
}

// writeHTTPError answers a request that is refused before the WebSocket
// upgrade, in the AD-18 error shape.
func writeHTTPError(w http.ResponseWriter, e *proto.Error, retryAfter time.Duration) {
	if retryAfter > 0 {
		secs := int((retryAfter + time.Second - 1) / time.Second)
		w.Header().Set("Retry-After", strconv.Itoa(secs))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(proto.HTTPStatus(e.Code))
	body, _ := json.Marshal(map[string]any{"error": map[string]any{"code": e.Code, "message": e.Message}})
	_, _ = w.Write(body)
}

// Store is everything the [Service] needs from the database; *store.Store
// implements it.
type Store interface {
	Repository
	WorkerOwner(ctx context.Context, workerID string) (string, error)
}

// ServiceOptions configures [NewService].
type ServiceOptions struct {
	// Identity is the Hub identity service (required): the Worker side never
	// creates or reads a key file itself.
	Identity IdentitySource
	Store    Store
	// Limiter limits connects by IP; the default is a new limiter with the
	// built-in "connect" policy.
	Limiter Limiter
	// ClientIP, Auditor, Chain, Policy, Current, Session, HandshakeTimeout
	// and Logger are passed to the [Handler] ([Config]).
	ClientIP         func(*http.Request) netip.Addr
	Auditor          Auditor
	Chain            func(ctx context.Context) ([]identity.Transition, error)
	Policy           func(ctx context.Context, w store.WorkerRow) (Policy, error)
	Current          proto.Version
	Session          transport.SessionOptions
	HandshakeTimeout time.Duration
	// Now is the clock of the certificate expiry check; nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger
	// RemoveWorker replaces the default removal (tombstone of the Worker
	// row, [store.Store.TombstoneWorker]). The Hub module installs the full
	// removal of Story 4.10 (bound keys, trust rows, audit record in one
	// transaction) later with [Service.SetRemoveWorker].
	RemoveWorker RemoveWorkerFunc
}

// Service is the Worker side of the Hub: identity, registry and the connect
// handler, wired once. The Hub module provides it to the other modules.
type Service struct {
	identity *Identity
	registry *Registry
	handler  *Handler
	store    Store
	limiter  Limiter

	mu            sync.RWMutex
	ownerNames    func(ctx context.Context, ownerID string) string
	registrations *Registrations
}

// NewService builds the registry and the connect handler on a Hub identity
// service. It registers the closing of all sessions with the identity service,
// so that every activation (first certificate, re-issue, rotation) and the
// expiry of the certificate end all Worker sessions (design 9.1 D7, 9.6).
func NewService(_ context.Context, o ServiceOptions) (*Service, error) {
	if o.Store == nil {
		return nil, errors.New("workers: the service needs a store")
	}
	if o.Identity == nil {
		return nil, errors.New("workers: the service needs the Hub identity service")
	}
	id := NewIdentity(o.Identity)
	limiter := o.Limiter
	if limiter == nil {
		l, err := ratelimit.New(ratelimit.Config{})
		if err != nil {
			return nil, err
		}
		limiter = l
	}
	s := &Service{identity: id, registry: NewRegistry(), store: o.Store, limiter: limiter}
	if ts, ok := o.Store.(interface {
		TombstoneWorker(ctx context.Context, id, removedBy string, removedAt int64) error
	}); ok && o.RemoveWorker == nil {
		o.RemoveWorker = func(ctx context.Context, id, removedBy, _ string, removedAt int64) error {
			return ts.TombstoneWorker(ctx, id, removedBy, removedAt)
		}
	}
	chain := o.Chain
	if rs, ok := o.Store.(interface {
		Transitions(ctx context.Context) ([]store.TransitionRow, error)
	}); ok && chain == nil {
		// The Hub rotates its root (design 9.4): the stored chain is sent in
		// connect mode unless the caller supplies its own source.
		chain = ChainSource(rs)
	}
	// The access maps (epic E4) need a store that reads their facts.
	maps, _ := o.Store.(AccessMapStore)
	h, err := NewHandler(Config{
		AccessMaps:       maps,
		Identity:         id,
		Repository:       o.Store,
		Registry:         s.registry,
		Limiter:          limiter,
		ClientIP:         o.ClientIP,
		Auditor:          o.Auditor,
		Chain:            chain,
		Policy:           o.Policy,
		RemoveWorker:     o.RemoveWorker,
		OwnerName:        s.ownerName,
		Current:          o.Current,
		Session:          o.Session,
		HandshakeTimeout: o.HandshakeTimeout,
		Now:              o.Now,
		Logger:           o.Logger,
	})
	if err != nil {
		return nil, err
	}
	s.handler = h
	o.Identity.SetSessionCloser(s.registry.CloseAll)
	return s, nil
}

// Identity returns the Hub identity.
func (s *Service) Identity() *Identity { return s.identity }

// Registry returns the registry of online Workers.
func (s *Service) Registry() *Registry { return s.registry }

// Handler returns the connect endpoint handler (mount it at
// transport.ConnectPath).
func (s *Service) Handler() *Handler { return s.handler }

// SetRemoveWorker replaces the removal that serves the worker_retire call of a
// Worker (Story 4.7, amendment A-16): the Hub module passes the removal of
// Story 4.10 (revoke the bound API keys, delete the trust rows, tombstone and
// write the audit record in one transaction), because the default is the bare
// tombstone. audited says that f writes that audit record itself. It is safe to
// call before and while the service serves.
func (s *Service) SetRemoveWorker(f RemoveWorkerFunc, audited bool) {
	s.handler.SetRemoveWorker(f, audited)
}

// HandleCallOp registers the serving of an op on the Workers' call streams
// ([Handler.HandleCallOp]): the extension point of Story 7.4. There is no
// second accept loop to add: the call streams of a session are read by the one
// loop of the connect handler.
func (s *Service) HandleCallOp(op string, fn CallOp) bool { return s.handler.HandleCallOp(op, fn) }

// SetControllerV1 says whether app_job_v1 serves the Android controller
// kinds (the welcome's controller_v1).
func (s *Service) SetControllerV1(on bool) { s.handler.controllerV1.Store(on) }

// SetOwnerNames sets how welcome.owner is rendered: the auth module passes
// the user name lookup. Without it the owner id is sent.
func (s *Service) SetOwnerNames(f func(ctx context.Context, ownerID string) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ownerNames = f
}

func (s *Service) ownerName(ctx context.Context, ownerID string) string {
	s.mu.RLock()
	f := s.ownerNames
	s.mu.RUnlock()
	if f == nil {
		return ownerID
	}
	return f(ctx, ownerID)
}

// OwnerLookup returns the authz port that resolves a Worker's owner from the
// database on every call, with no cache (AD-11).
func (s *Service) OwnerLookup() authz.WorkerLookup { return ownerLookup{s.store} }

// shutdownWait bounds how long [Service.Close] waits for connection handlers.
const shutdownWait = 5 * time.Second

// Close stops accepting connections, ends the connections that are still in
// the handshake, closes every online session and waits for the connection
// handlers to return, so that nothing touches the store or the audit log
// after Close.
func (s *Service) Close() {
	s.handler.Shutdown()
	if r := s.Registrations(); r != nil {
		r.Close()
	}
	s.registry.CloseAll()
	ctx, cancel := context.WithTimeout(context.Background(), shutdownWait)
	defer cancel()
	if err := s.handler.Wait(ctx); err != nil {
		logx.BestEffort(s.handler.log, slog.LevelWarn, "workers: connection handlers did not stop in time", "error", err.Error())
	}
}

type ownerLookup struct{ st Store }

func (l ownerLookup) WorkerOwner(ctx context.Context, workerID string) (string, error) {
	owner, err := l.st.WorkerOwner(ctx, workerID)
	if errors.Is(err, store.ErrWorkerNotFound) {
		return "", authz.ErrNotFound
	}
	return owner, err
}

// streamAdmission returns the stream counters shared by the sessions of all
// Workers of this handler.
func (h *Handler) streamAdmission() *streamAdmission {
	h.admOnce.Do(func() { h.adm = newStreamAdmission(h.cfg.Streams, transport.ReleaseBound) })
	return h.adm
}
