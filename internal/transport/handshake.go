package transport

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/mlkem"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/pake"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Mode is the handshake mode a Worker announces in its hello (AD-6).
type Mode string

// The handshake modes. They differ only in how the Worker decides to trust the
// Hub's public key; the frame order and the key schedule are shared.
const (
	// ModeConnect is the reconnect of an enrolled Worker: the Hub key is
	// checked against the Worker's pin, after applying a transition chain.
	ModeConnect Mode = "connect"
	// ModeEnrollInvite enrolls with an invitation key: the Hub key is
	// checked against the fingerprint in the invitation. The invitation
	// secret itself is sent later, inside the channel.
	ModeEnrollInvite Mode = "enroll_invite"
	// ModePairCode pairs with a pairing code: the Hub is authenticated by
	// CPace key confirmation (AD-8).
	ModePairCode Mode = "pair_code"
	// ModeEnrollCode enrolls with an invitation code that the Hub made and a
	// person typed into the Worker (epic E1): the exchange of pair_code, with
	// the code as the CPace password, except that the Hub holds the code
	// already. It claims the code before it sends anything and answers at
	// once instead of waiting for a person; there is no pair.admit.
	ModeEnrollCode Mode = "enroll_code"
	// ModeRegister registers a Worker that has no invitation (epic E2): no
	// code and no CPace. At first contact the Worker accepts the Hub's root
	// only on a dial that was verified TLS straight to the configured host
	// (WorkerConfig.DirectVerified) or when it matches the fingerprint the
	// person supplied (ExpectHub); a Worker whose registration waits for
	// approval reconnects in this mode and accepts only the root of its
	// resume record (Ratchet.Root). The registration itself (register.pending,
	// welcome) follows inside the channel.
	ModeRegister Mode = "register"
)

// Valid reports whether m is one of the handshake modes.
func (m Mode) Valid() bool {
	return m == ModeConnect || m == ModeEnrollInvite || m == ModePairCode || m == ModeEnrollCode || m == ModeRegister
}

// usesCode reports whether m authenticates the Hub by CPace with a code and
// carries the code's public pairing id in the hello: pair_code (the pairing
// code the Worker shows) and enroll_code (an invitation code).
func (m Mode) usesCode() bool { return m == ModePairCode || m == ModeEnrollCode }

const (
	// NonceSize is the size of the random nonce in each hello.
	NonceSize = 32
	// DefaultHandshakeTimeout bounds the whole handshake when the config
	// sets no timeout.
	DefaultHandshakeTimeout = 30 * time.Second

	maxNameLen      = 255
	maxPairingIDLen = 32
)

// Errors of the handshake. Wrap-aware: use errors.Is. ErrorCode maps them to
// the wire codes of internal/proto.
var (
	// ErrPinMismatch: the Hub key, after applying the chain, is not the pin.
	ErrPinMismatch = errors.New("transport: hub key does not match the pinned key")
	// ErrChainInvalid: the transition chain of the Hub hello does not verify.
	ErrChainInvalid = errors.New("transport: hub transition chain is invalid")
	// ErrUnexpectedChain: a chain in a hello outside connect mode.
	ErrUnexpectedChain = errors.New("transport: transition chain is only allowed in connect mode")
	// ErrFingerprintMismatch: the Hub key is not the one the invitation names.
	ErrFingerprintMismatch = errors.New("transport: hub key does not match the invitation fingerprint")
	// ErrExpectedHubMismatch: in pair_code, enroll_code or enroll_invite mode
	// the Hub root is not the one the operator said to expect
	// (WorkerConfig.ExpectHub).
	ErrExpectedHubMismatch = errors.New("transport: hub key does not match the expected fingerprint")
	// ErrBadSignature: a handshake or pake-confirm signature did not verify.
	ErrBadSignature = errors.New("transport: handshake signature does not verify")
	// ErrPairingConfirm: the CPace confirmation failed, usually a wrong code.
	ErrPairingConfirm = errors.New("transport: pairing confirmation failed")
	// ErrProtocol: a malformed, unexpected or out-of-order handshake frame.
	ErrProtocol = errors.New("transport: handshake protocol violation")
	// ErrConfig: an unusable handshake configuration.
	ErrConfig = errors.New("transport: invalid handshake configuration")
	// ErrClosedBeforeHello: the Hub closed the connection after the
	// Worker's hello, before its own (a Hub that refuses the mode of the
	// hello without an error frame, as v0.26.0 does with enroll_code, or a
	// network failure). The error also matches the read error (io.EOF).
	ErrClosedBeforeHello = errors.New("transport: the Hub closed the connection before its hello")
	// ErrExpiredBeforeSigWorker is returned when the Hub certificate reached
	// its not_after (either clock) after the window check and before sig_worker
	// was sent: the handshake ends without sig_worker. It wraps
	// identity.ErrCertExpired.
	ErrExpiredBeforeSigWorker = fmt.Errorf("transport: the Hub certificate reached its not_after before sig_worker: %w", identity.ErrCertExpired)
)

// ErrorCode maps a handshake or channel error to the wire code a peer sees.
// An error carrying a *proto.Error keeps its code.
func ErrorCode(err error) proto.Code {
	var pe *proto.Error
	switch {
	case err == nil:
		return ""
	case errors.As(err, &pe):
		return pe.Code
	case errors.Is(err, ErrCertMissing), errors.Is(err, identity.ErrCertMalformed):
		return proto.CodeInvalidArgument
	case errors.Is(err, ErrCertSerialTooLow), errors.Is(err, ErrCertSerialConflict),
		errors.Is(err, ErrResumeRootMismatch), errors.Is(err, ErrHubSigInvalid),
		errors.Is(err, identity.ErrCertRootMismatch), errors.Is(err, identity.ErrCertBadSignature),
		errors.Is(err, identity.ErrCertNotYetValid), errors.Is(err, identity.ErrCertExpired):
		return proto.CodeUnauthenticated
	case errors.Is(err, ErrPinMismatch), errors.Is(err, ErrFingerprintMismatch), errors.Is(err, ErrExpectedHubMismatch),
		errors.Is(err, ErrChainInvalid), errors.Is(err, ErrBadSignature):
		return proto.CodeUnauthenticated
	case errors.Is(err, ErrPairingConfirm):
		return proto.CodePairingCodeInvalid
	case errors.Is(err, ErrProtocol), errors.Is(err, ErrUnexpectedChain), errors.Is(err, ErrConfig):
		return proto.CodeInvalidArgument
	}
	return proto.CodeInternal
}

// HubKeyError is a refusal of the Hub's root key at step b of the Worker
// handshake. It carries the key the peer presented, so that the Worker can
// show which Hub answered. Unwrap gives the cause (ErrExpectedHubMismatch,
// ErrPinMismatch or ErrChainInvalid), so errors.Is keeps working.
type HubKeyError struct {
	// Presented is the root key the peer sent in its hello.
	Presented ed25519.PublicKey
	// Err is the cause.
	Err error
}

func (e *HubKeyError) Error() string { return e.Err.Error() }

// Unwrap returns the cause.
func (e *HubKeyError) Unwrap() error { return e.Err }

// WorkerHello is the first handshake frame, sent by the Worker.
type WorkerHello struct {
	Type string `json:"type"`
	proto.Range
	Ops []string `json:"ops"`
	// Features are the behaviours the Worker implements that its op names do
	// not show (proto.Feature*). They are part of the hello, so the transcript
	// hash and both handshake signatures cover them. An older Worker omits them.
	Features []string `json:"features,omitempty"`
	// WorkerFacts are display and update-eligibility facts (v0.9.0): the
	// build, the platform and why the Worker cannot update itself; since
	// v0.10.0 also the session host and whether its sessions are hidden. They
	// never grant anything: the only decision they feed is the refusal of a
	// hidden new session (hidden_sessions), a convenience for the person,
	// not a security boundary. An older Worker omits them and an older Hub
	// ignores them; thin Workers omit them.
	WorkerFacts
	WorkerPub identity.B64 `json:"worker_pub"`
	EphW      identity.B64 `json:"eph_w"`
	// KemW is the Worker's ephemeral ML-KEM-1024 encapsulation key (1568
	// bytes) of the hybrid key exchange. It is part of the signed hello, so it
	// cannot be removed on the way without failing both signatures. An older
	// Worker omits it and an older Hub ignores it: the handshake then stays
	// classical (X25519 only).
	KemW      identity.B64 `json:"kem_w,omitempty"`
	Nonce     identity.B64 `json:"nonce"`
	Mode      Mode         `json:"mode"`
	Name      string       `json:"name"`
	PairingID string       `json:"pairing_id,omitempty"`
}

// Session hosts a Worker reports in [WorkerFacts.SessionHost].
const (
	SessionHostTmux   = "tmux"
	SessionHostPsmux  = "psmux"
	SessionHostConPTY = "conpty"
)

// WorkerFacts are the optional members of the Worker hello. They are display
// facts, except SessionsHidden, which the Hub's hidden_sessions policy reads
// to refuse a session_create that would make a hidden session.
type WorkerFacts struct {
	UsageConsent string `json:"usage_consent,omitempty"` // display-only registration coverage
	// Build is the release version of the Worker binary ("v0.9.0" or "dev").
	Build string `json:"build,omitempty"`
	// OS and Arch are runtime.GOOS and runtime.GOARCH of the Worker.
	OS   string `json:"os,omitempty"`
	Arch string `json:"arch,omitempty"`
	// UpdateBlock is why the Worker cannot update itself from the Hub
	// ("installed by a package", "runs in a container", ...); empty when it can.
	UpdateBlock string `json:"update_block,omitempty"`
	// SessionHost is what hosts the Worker's sessions: "tmux", "psmux" or
	// "conpty" (v0.10.0). Empty means unknown (an older Worker).
	SessionHost string `json:"session_host,omitempty"`
	// HubCheck is how this Worker checked the Hub it connects to (v0.11.0):
	// "none" (not verified), "fingerprint" or "invite". It is part of the
	// signed hello, so the Hub can show it on the approval page. Empty means
	// unknown (an older Worker).
	HubCheck string `json:"hub_check,omitempty"`
	// SessionsHidden is true when a new session would be hidden from the
	// person: they could not see or join it from their own terminal (ConPTY
	// inside the Worker, or a tmux/psmux server that is not their default
	// one). Meaningful only when SessionHost is set.
	SessionsHidden bool `json:"sessions_hidden,omitempty"`
	// SessionHostReasonCode is why the host was chosen and why its sessions
	// are visible or hidden (HostReason*); SessionHostReason is the fixed
	// text of that code (HostReasonText), never a path or a user name.
	SessionHostReasonCode string `json:"session_host_reason_code,omitempty"`
	SessionHostReason     string `json:"session_host_reason,omitempty"`
	// SessionsListErrorCode is why the Worker's latest look at its sessions
	// failed, at the time of the hello (ListFailed*); empty when it
	// succeeded. SessionsListError is its fixed text (ListErrorText), never
	// the output of a program. The Hub shows it when the Worker lists no
	// session.
	SessionsListErrorCode string `json:"sessions_list_error_code,omitempty"`
	SessionsListError     string `json:"sessions_list_error,omitempty"`
	// DebugRemote is true when the Worker allows its owner and the Hub's
	// administrators to switch debug logging on and read its recent log
	// (allow_debug_remote, v0.10.0).
	DebugRemote bool `json:"debug_remote,omitempty"`
	// LoginStartupOutdated is true when a shell startup file of the Worker's
	// user still holds the login block of v0.20.5 or earlier, which prints
	// shell job lines (v0.20.6); "minion worker up" on the host replaces it.
	LoginStartupOutdated bool `json:"login_startup_outdated,omitempty"`
}

// HubHello is the Hub's reply. Chain is present in connect mode only.
//
// Protocol 3.0: HubPub is the ROOT public key and must equal the root of
// HubCert; HubCert is the 153-byte certificate of the operational key, mandatory
// in every mode. The certificate is part of the hello, so the transcript hash
// binds it before any CPace message and any signature.
type HubHello struct {
	Type    string        `json:"type"`
	Version proto.Version `json:"version"`
	HubPub  identity.B64  `json:"hub_pub"`
	HubCert identity.B64  `json:"hub_cert"`
	EphH    identity.B64  `json:"eph_h"`
	// KemCT is the ML-KEM-1024 ciphertext (1568 bytes) to the Worker's KemW.
	// The Hub sends it exactly when the Worker hello carried KemW.
	KemCT identity.B64          `json:"kem_ct,omitempty"`
	Nonce identity.B64          `json:"nonce"`
	Chain []identity.Transition `json:"chain,omitempty"`
}

type sigFrame struct {
	Type string       `json:"type"`
	Sig  identity.B64 `json:"sig"`
}

type pakeMsgFrame struct {
	Type string       `json:"type"`
	Msg  identity.B64 `json:"msg"`
}

// pakeConfirmFrame carries the CPace confirmation tag and the signer's
// pake-confirm signature over transcript_hash || tag (amendment A-1).
type pakeConfirmFrame struct {
	Type string       `json:"type"`
	Tag  identity.B64 `json:"tag"`
	Sig  identity.B64 `json:"sig"`
}

// ---------------------------------------------------------------- Worker

// WorkerConfig configures WorkerHandshake.
type WorkerConfig struct {
	// Key is the Worker's identity key.
	Key *identity.Key
	// Name is the display name sent in the hello.
	Name string
	// Ops are the operations this Worker implements (AD-4).
	Ops []string
	// Features are the proto.Feature* names this Worker implements. It sends
	// the normalised list in its hello; nil announces none.
	Features []string
	// Facts are the optional display facts of the hello.
	Facts WorkerFacts
	// Protocols is the supported protocol range. The zero value means only
	// proto.Current.
	Protocols proto.Range
	// Mode selects the trust rule; the fields below that the mode names are
	// used.
	Mode Mode
	// Pin is the remembered Hub key and chain position (connect).
	Pin identity.Pin
	// HubFingerprint is the fingerprint from the invitation key
	// (enroll_invite).
	HubFingerprint identity.Fingerprint
	// ExpectHub is the Hub fingerprint the operator expects (pair_code,
	// enroll_code, enroll_invite and register): when set, the Hub root must
	// match it before the first CPace message and before anything is
	// accepted. It is ignored in connect mode, where the pin decides.
	ExpectHub identity.FingerprintMatcher
	// DirectVerified is DialFacts.DirectVerified of the dial this handshake
	// runs on (register): the WebSocket upgrade was answered on a TLS
	// connection to the configured host itself whose certificate verified
	// for that host, with no redirect and no proxy. A first registration
	// needs it or ExpectHub (decision D9).
	DirectVerified bool
	// PairingCode is the code shown by this Worker (pair_code).
	PairingCode identity.PairingCode
	// InvitationCode is the invitation code the person typed (enroll_code).
	// It is the CPace password; only its public pairing id is sent. The
	// handshake keeps it in memory and writes it nowhere.
	InvitationCode identity.PairingCode
	// Ratchet is the stored certificate memory: in connect mode the
	// enrollment's max_serial and cert_sha256 (its Root defaults to Pin.Pub);
	// in pair_code mode the pair_resume record (candidate root, serial and
	// hash), whose non-empty Root also binds the Hub's root (section 11.2 4b);
	// in enroll_code mode the enrolment resume record of an earlier exchange
	// with the same code, whose non-empty Root is the only root accepted; in
	// register mode the root of the register_resume record, or of the
	// enrolment resume record of a code exchange that led to a registration
	// request, again the only root accepted. Empty in enroll_invite mode and
	// for a first pairing, enrolment or registration.
	Ratchet Ratchet
	// Clock supplies the wall clock and the monotonic clock of the window
	// check; nil means SystemWallMono.
	Clock WallMono
	// BeforeSigWorker, when set, runs after the Hub is authenticated and no
	// serial refusal is pending, and before sig_worker is sent. A pair_code
	// Worker writes its pair_resume record here, durably, and an enroll_code
	// Worker its enrolment resume record; an error aborts the handshake and
	// sig_worker is never sent (section 12.2).
	BeforeSigWorker func(HubAuth) error
	// OnHubHello, when set, is called in pair_code mode with the root key of
	// the Hub hello once its certificate verified under that root, before the
	// first CPace message. It is display information only: the key is not
	// authenticated yet (the CPace confirmation, or an admitted request and
	// sig_hub, authenticate it later, and the transcript binds it).
	// An error aborts the handshake before any CPace message is sent.
	OnHubHello func(root ed25519.PublicKey) error
	// AllowAdmit lets a pair_code handshake accept the Hub's pair.admit in
	// place of its pake.msg (an administrator admitted this Worker's pairing
	// request). The caller sets it only when it announces
	// proto.FeaturePairAdmit, which it does only when the Hub root is checked
	// some other way than by the code (see agent.PairParams.AllowAdmit). An
	// enroll_code handshake never accepts pair.admit.
	AllowAdmit bool
	// AdmitAllowed, when set, is asked after OnHubHello: false refuses an
	// admission on this connection although AllowAdmit is set (the code
	// still pairs).
	AdmitAllowed func() bool
	// Timeout bounds the whole handshake; zero means
	// DefaultHandshakeTimeout.
	Timeout time.Duration
	// classical leaves out kem_w, as a Worker before the hybrid key exchange
	// did (tests only).
	classical bool
}

// WorkerResult is the outcome of a successful Worker handshake.
type WorkerResult struct {
	// hybrid is true when the keys came from X25519 and ML-KEM-1024.
	hybrid bool
	// Channel is the encrypted channel over the same connection.
	Channel *Channel
	// HubPub is the authenticated Hub identity key.
	HubPub ed25519.PublicKey
	// Version is the protocol version the Hub chose.
	Version proto.Version
	// TranscriptHash identifies this handshake (AD-6).
	TranscriptHash [TranscriptHashSize]byte
	// Pin is the pin the Worker must store: in connect mode the pin after
	// applying the Hub's chain, otherwise the Hub key with Seq 0.
	Pin identity.Pin
	// PinChanged is true when Pin differs from the configured pin (connect)
	// or is new (other modes); the caller rewrites its stored pin atomically
	// before relying on the connection.
	PinChanged bool
	// PinPassed are the keys the verified transition chain went through
	// between the configured pin and Pin, neither end included (connect).
	PinPassed []ed25519.PublicKey
	// Cert is the Hub certificate validated in this handshake and OpPub its
	// operational key: the key that signs a revoke on this connection and
	// that was verified for sig_hub. CertSHA256 is the hash of its 153 bytes.
	Cert       *identity.HubCert
	OpPub      ed25519.PublicKey
	CertSHA256 [32]byte
	// Ratchet is the certificate memory to commit with the pin (step 8), scoped
	// to Pin.Pub; RatchetChanged is true when it differs from the configured
	// one (a commit is needed also when only the serial rose).
	Ratchet        Ratchet
	RatchetChanged bool
	// Expiry is the end of this connection (section 11.3).
	Expiry Expiry
	// Admitted is true for a pair_code handshake that the Hub completed with
	// pair.admit instead of CPace: the Hub was authenticated by sig_hub
	// against the root of its hello, not by the pairing code.
	Admitted bool
}

func (cfg *WorkerConfig) validate() error {
	if cfg.Key == nil {
		return fmt.Errorf("%w: no identity key", ErrConfig)
	}
	if len(cfg.Name) > maxNameLen {
		return fmt.Errorf("%w: name longer than %d bytes", ErrConfig, maxNameLen)
	}
	switch cfg.Mode {
	case ModeConnect:
		if len(cfg.Pin.Pub) != ed25519.PublicKeySize {
			return fmt.Errorf("%w: connect mode needs a pinned Hub key", ErrConfig)
		}
	case ModeEnrollInvite:
		if cfg.HubFingerprint == "" {
			return fmt.Errorf("%w: enroll_invite mode needs the invitation fingerprint", ErrConfig)
		}
	case ModePairCode:
		if cfg.PairingCode.PairingID() == "" {
			return fmt.Errorf("%w: pair_code mode needs a pairing code", ErrConfig)
		}
	case ModeEnrollCode:
		if cfg.InvitationCode.PairingID() == "" {
			return fmt.Errorf("%w: enroll_code mode needs an invitation code", ErrConfig)
		}
	case ModeRegister:
		// Nothing is sent unless the Hub's root can be authenticated: verified
		// TLS to the configured host or the fingerprint the person supplied at
		// first contact (the admitTrust rule), the recorded root on a
		// reconnect.
		if !cfg.DirectVerified && cfg.ExpectHub.IsZero() && len(cfg.Ratchet.Root) == 0 {
			return fmt.Errorf("%w: register mode needs verified TLS to the Hub, an expected Hub fingerprint or a resume root", ErrConfig)
		}
	default:
		return fmt.Errorf("%w: unknown mode %q", ErrConfig, cfg.Mode)
	}
	if cfg.Protocols == (proto.Range{}) {
		cfg.Protocols = proto.Range{Min: proto.Current, Max: proto.Current}
	}
	return cfg.Protocols.Validate()
}

// code returns the code of a CPace mode: the pairing code in pair_code mode,
// the invitation code in enroll_code mode.
func (cfg *WorkerConfig) code() identity.PairingCode {
	if cfg.Mode == ModeEnrollCode {
		return cfg.InvitationCode
	}
	return cfg.PairingCode
}

// WorkerHandshake runs the Worker side of the AD-6 handshake over conn and
// returns the encrypted channel. conn carries raw handshake frames until the
// handshake ends and then the channel's records. On any error conn is closed.
//
// sig_worker (purpose hs-worker) is sent only after the Hub is authenticated,
// in every mode: in connect and enroll_invite mode the Hub key is checked
// against the pin or the fingerprint first, in pair_code and enroll_code mode
// the Hub's pake.confirm (CPace tag and pake-confirm signature) must verify
// first, in register mode the root must be the recorded or the expected one,
// or the dial must have been verified TLS to the configured host.
//
// In pair_code and enroll_code mode the Worker does send its own pake.confirm
// (the CPace tag and the Ed25519 pake-confirm signature over
// transcript_hash || tag) before the Hub has proved that it knows the code.
// The Worker confirms first on purpose: the Hub, which alone counts attempts
// (AD-8), never reveals its tag to an unverified peer, so a peer that gets
// nothing from the Hub without submitting a confirmation cannot learn anything
// about the code without spending a counted attempt.
//
// With a resume record (Ratchet.Root set) a code mode and register mode accept
// only that root: a Hub hello with another root ends the handshake with
// ErrResumeRootMismatch before the Worker sends anything after its hello.
func WorkerHandshake(conn net.Conn, cfg WorkerConfig) (res *WorkerResult, err error) {
	if err := cfg.validate(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	finish := startDeadline(conn, cfg.Timeout)
	defer func() { err = finish(err) }()

	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	var kem *mlkem.DecapsulationKey1024
	if !cfg.classical {
		if kem, err = mlkem.GenerateKey1024(); err != nil {
			return nil, err
		}
	}
	hello := WorkerHello{
		Type:        proto.TypeHello,
		Range:       cfg.Protocols,
		Ops:         cfg.Ops,
		Features:    proto.NormaliseFeatures(cfg.Features),
		WorkerFacts: cfg.Facts,
		WorkerPub:   identity.B64(cfg.Key.Public()),
		EphW:        eph.PublicKey().Bytes(),
		Nonce:       make([]byte, NonceSize),
		Mode:        cfg.Mode,
		Name:        cfg.Name,
	}
	if kem != nil {
		hello.KemW = kem.EncapsulationKey().Bytes()
	}
	if hello.Ops == nil {
		hello.Ops = []string{}
	}
	if _, err := rand.Read(hello.Nonce); err != nil {
		return nil, err
	}
	if cfg.Mode.usesCode() {
		hello.PairingID = cfg.code().PairingID()
	}
	workerBytes, err := sendFrame(conn, hello)
	if err != nil {
		return nil, err
	}

	hubBytes, err := expectFrame(conn, proto.TypeHello)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("%w: %w", ErrClosedBeforeHello, err)
	}
	if err != nil {
		return nil, err
	}
	if err := checkKEMMember(hubBytes, "kem_ct"); err != nil {
		return nil, err
	}
	var hub HubHello
	if err := decode(hubBytes, &hub); err != nil {
		return nil, err
	}
	// Step a: shape, including the certificate's structure.
	cert, err := checkHubHello(&hub, cfg.Mode, cfg.Protocols, kem != nil)
	if err != nil {
		return nil, err
	}
	if len(hub.KemCT) == 0 && memberPresent(hubBytes, "kem_ct") {
		return nil, fmt.Errorf("%w: kem_ct must be %d bytes", ErrProtocol, mlkem.CiphertextSize1024)
	}
	hubPub := ed25519.PublicKey(hub.HubPub)
	hash := TranscriptHash(workerBytes, hubBytes)

	// Step b: the root. The candidate stays in memory until the commit.
	pin := identity.Pin{Pub: bytes.Clone(hubPub)}
	var passed []ed25519.PublicKey
	switch cfg.Mode {
	case ModeConnect:
		if pin, passed, err = resolvePin(cfg.Pin, hubPub, hub.Chain); err != nil {
			return nil, &HubKeyError{Presented: bytes.Clone(hubPub), Err: err}
		}
	case ModeEnrollInvite:
		if !cfg.HubFingerprint.Matches(hubPub) {
			return nil, ErrFingerprintMismatch
		}
		if !cfg.ExpectHub.IsZero() && !cfg.ExpectHub.Matches(hubPub) {
			return nil, &HubKeyError{Presented: bytes.Clone(hubPub), Err: ErrExpectedHubMismatch}
		}
	case ModePairCode, ModeEnrollCode, ModeRegister:
		// A resume record holds the root an earlier exchange with this code,
		// or the first contact of this registration, authenticated: no other
		// root is accepted, before any CPace message or signature.
		if len(cfg.Ratchet.Root) > 0 && !bytes.Equal(cfg.Ratchet.Root, hubPub) {
			return nil, ErrResumeRootMismatch
		}
		if !cfg.ExpectHub.IsZero() && !cfg.ExpectHub.Matches(hubPub) {
			return nil, &HubKeyError{Presented: bytes.Clone(hubPub), Err: ErrExpectedHubMismatch}
		}
	}
	candidate := ed25519.PublicKey(pin.Pub)

	// Step c: the certificate under the candidate root.
	if !bytes.Equal(cert.RootPub, hubPub) {
		return nil, identity.ErrCertRootMismatch
	}
	if err := cert.Verify(candidate); err != nil {
		return nil, err
	}

	// Step d: the window. The wall clock and the monotonic clock are read back
	// to back.
	clk := cfg.Clock
	if clk == nil {
		clk = SystemWallMono
	}
	now, mono0 := clk.Wall(), clk.Mono()
	if err := cert.CheckWindow(now.UnixMilli()); err != nil {
		return nil, err
	}
	expiry, err := newExpiry(cert, now.UnixMilli(), mono0)
	if err != nil {
		return nil, err
	}

	// Step e: the serial scope. The verdict is kept and applied after sig_hub.
	configured := cfg.Ratchet
	if cfg.Mode == ModeConnect && len(configured.Root) == 0 {
		configured.Root = cfg.Pin.Pub
	}
	scope := configured
	if cfg.Mode == ModeEnrollInvite {
		scope = Ratchet{}
	}
	certHashV := certHash(cert)
	verdict := scope.verdict(candidate, cert.Serial, certHashV)

	var session *pake.Session
	admitted := false
	if cfg.Mode.usesCode() {
		if cfg.Mode == ModePairCode && cfg.OnHubHello != nil {
			if err := cfg.OnHubHello(bytes.Clone(hubPub)); err != nil {
				return nil, err
			}
		}
		if session, admitted, err = workerPake(conn, cfg, hash[:], cert.OpPub); err != nil {
			return nil, err
		}
	}

	// sig_hub is made by the operational key of the certificate, never by the
	// root.
	if err := expectSig(conn, cert.OpPub, identity.PurposeHandshakeHub, hash[:]); err != nil {
		if errors.Is(err, ErrBadSignature) {
			return nil, fmt.Errorf("%w: %w", ErrHubSigInvalid, err)
		}
		return nil, err
	}
	if verdict != nil {
		// Authenticated but refused: close without sig_worker; nothing was
		// written.
		return nil, verdict
	}
	newRatchet := scope.Raise(candidate, cert.Serial, certHashV)
	auth := HubAuth{
		Mode: cfg.Mode, Root: candidate, Pin: identity.Pin{Pub: bytes.Clone(pin.Pub), Seq: pin.Seq},
		Cert: cert, CertSHA256: certHashV, Ratchet: newRatchet,
		RatchetChanged: cfg.Mode != ModeConnect || !newRatchet.Equal(configured), Expiry: expiry,
		Admitted: admitted,
	}
	if cfg.BeforeSigWorker != nil {
		if err := cfg.BeforeSigWorker(auth); err != nil {
			return nil, err
		}
	}
	// Both clocks are read again immediately before sig_worker (section 11.3):
	// the PAKE, sig_hub and BeforeSigWorker (a durable write) can block, and no
	// signature leaves after the certificate's end.
	if expiry.Expired(clk) {
		return nil, ErrExpiredBeforeSigWorker
	}
	sig, err := cfg.Key.Sign(identity.PurposeHandshakeWorker, hash[:])
	if err != nil {
		return nil, err
	}
	if _, err := sendFrame(conn, sigFrame{Type: proto.TypeSig, Sig: sig}); err != nil {
		return nil, err
	}

	var kemSS []byte
	if len(hub.KemCT) > 0 {
		if kemSS, err = kem.Decapsulate(hub.KemCT); err != nil {
			return nil, fmt.Errorf("%w: kem_ct: %w", ErrProtocol, err)
		}
	}
	ch, err := openChannel(conn, eph, hub.EphH, kemSS, session, hash[:], true)
	if err != nil {
		return nil, err
	}
	return &WorkerResult{
		hybrid:         kemSS != nil,
		Channel:        ch,
		HubPub:         hubPub,
		Version:        hub.Version,
		TranscriptHash: hash,
		Pin:            pin,
		PinChanged:     cfg.Mode != ModeConnect || !bytes.Equal(pin.Pub, cfg.Pin.Pub) || pin.Seq != cfg.Pin.Seq,
		PinPassed:      passed,
		Cert:           cert,
		OpPub:          bytes.Clone(cert.OpPub),
		CertSHA256:     certHashV,
		Ratchet:        newRatchet,
		RatchetChanged: auth.RatchetChanged,
		Expiry:         expiry,
		Admitted:       admitted,
	}, nil
}

// checkHubHello is step a of the Worker's validation: the lengths, the version
// range, the chain only in connect mode, and a present, well-formed
// certificate (the structural part of step c is in the shape tier of the
// precedence, so a malformed certificate wins over a root mismatch).
func checkHubHello(h *HubHello, mode Mode, own proto.Range, sentKem bool) (*identity.HubCert, error) {
	if err := checkLens(map[string]struct {
		got  int
		want int
	}{
		"hub_pub": {len(h.HubPub), ed25519.PublicKeySize},
		"eph_h":   {len(h.EphH), 32},
		"nonce":   {len(h.Nonce), NonceSize},
	}); err != nil {
		return nil, err
	}
	// kem_ct answers kem_w: present only when the Worker sent kem_w. Without
	// it the Hub is an older one and the key exchange stays classical; the
	// signed transcript holds both hellos, so it cannot be removed on the way.
	if len(h.KemCT) > 0 && (!sentKem || len(h.KemCT) != mlkem.CiphertextSize1024) {
		return nil, fmt.Errorf("%w: kem_ct must be %d bytes and only answer kem_w", ErrProtocol, mlkem.CiphertextSize1024)
	}
	if !own.Contains(h.Version) {
		return nil, proto.NewError(proto.CodeProtoIncompatible,
			fmt.Sprintf("hub chose protocol %s outside the supported range %s..%s", h.Version, own.Min, own.Max))
	}
	if len(h.Chain) > 0 && mode != ModeConnect {
		return nil, ErrUnexpectedChain
	}
	if len(h.HubCert) == 0 {
		return nil, ErrCertMissing
	}
	return identity.ParseHubCert(h.HubCert)
}

func checkLens(m map[string]struct{ got, want int }) error {
	for name, l := range m {
		if l.got != l.want {
			return fmt.Errorf("%w: %s must be %d bytes", ErrProtocol, name, l.want)
		}
	}
	return nil
}

// resolvePin applies the part of the Hub's chain that starts at the pinned
// key and checks that the result is the key the Hub presented. Links before
// the pinned key (older rotations the Worker already knows) are skipped.
//
// passed are the keys between the pinned key and the result that the
// verified chain went through (neither end included).
func resolvePin(pin identity.Pin, hubPub ed25519.PublicKey, chain []identity.Transition) (next identity.Pin, passed []ed25519.PublicKey, err error) {
	var links []identity.Transition
	for i, t := range chain {
		if bytes.Equal(t.OldPub, pin.Pub) {
			links = chain[i:]
			break
		}
	}
	next, err = identity.VerifyChain(pin, links)
	if err != nil {
		return identity.Pin{}, nil, fmt.Errorf("%w: %w", ErrChainInvalid, err)
	}
	if !bytes.Equal(next.Pub, hubPub) {
		return identity.Pin{}, nil, ErrPinMismatch
	}
	for i := 0; i+1 < len(links); i++ {
		passed = append(passed, bytes.Clone(links[i].NewPub))
	}
	return next, passed, nil
}

// workerPake runs the Worker side of the AD-8 exchange: pake.msg, pake.msg,
// pake.confirm in both directions, with the code of the mode as the password.
// It returns the CPace session once the Hub's confirmation tag and
// pake-confirm signature verified.
//
// In pair_code mode with cfg.AllowAdmit the Hub may answer the Worker's
// pake.msg with pair.admit instead (an administrator admitted the pairing
// request): then no CPace follows, nothing about the code was exposed (the
// Worker's confirmation is never sent), and admitted is true. The caller still
// requires sig_hub over the transcript, made by the operational key certified
// by the root of the hello.
func workerPake(conn net.Conn, cfg WorkerConfig, hash []byte, opPub ed25519.PublicKey) (session *pake.Session, admitted bool, err error) {
	params := pake.Params{Password: cfg.code().Password(), SessionID: hash}
	init, msgA, err := pake.Start(params)
	if err != nil {
		return nil, false, err
	}
	if _, err := sendFrame(conn, pakeMsgFrame{Type: proto.TypePakeMsg, Msg: msgA}); err != nil {
		return nil, false, err
	}
	wants := []string{proto.TypePakeMsg}
	if cfg.Mode == ModePairCode && cfg.AllowAdmit && (cfg.AdmitAllowed == nil || cfg.AdmitAllowed()) {
		wants = append(wants, proto.TypePairAdmit)
	}
	body, got, err := expectFrameOf(conn, wants...)
	if err != nil {
		return nil, false, err
	}
	if got == proto.TypePairAdmit {
		var f pairAdmitFrame
		if err := decode(body, &f); err != nil {
			return nil, false, err
		}
		return nil, true, nil
	}
	var msgB pakeMsgFrame
	if err := decode(body, &msgB); err != nil {
		return nil, false, err
	}
	session, err = init.Finish(msgB.Msg)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	if err := sendConfirm(conn, session, cfg.Key, hash); err != nil {
		return nil, false, err
	}
	if err := expectConfirm(conn, session, opPub, hash); err != nil {
		return nil, false, err
	}
	return session, false, nil
}

// pairAdmitFrame is the Hub's pair.admit: it carries nothing but its type. What
// authenticates the Hub afterwards is sig_hub over the transcript hash.
type pairAdmitFrame struct {
	Type string `json:"type"`
}

// ------------------------------------------------------------------- Hub

// HubConfig configures HubHandshake.
type HubConfig struct {
	// Key is the Hub's OPERATIONAL key: it makes sig_hub, the pake-confirm
	// signature and (outside the handshake) the revoke of this connection.
	Key *identity.Key
	// Cert is the certificate of Key, issued by the root. Its root is sent as
	// hub_pub and the certificate itself in hub_cert, in every mode. Key and
	// Cert are one pair, taken together from the Hub identity service.
	Cert *identity.HubCert
	// Now is the Hub's wall clock; nil means time.Now. A certificate whose
	// not_after has been reached (now >= not_after) is never sent: the
	// handshake fails with hub_cert_expired.
	Now func() time.Time
	// Current is the Hub's protocol version; the Hub accepts it and its
	// previous minor (AD-4). The zero value means proto.Current.
	Current proto.Version
	// Chain is the Hub's transition chain, sent in connect mode only.
	Chain []identity.Transition
	// Admit, when set, is called with the validated Worker hello before
	// anything else is sent. Returning an error aborts the handshake; a
	// *proto.Error is also sent to the Worker as an error frame (use it for
	// rate limiting and pairing id collisions).
	Admit func(WorkerHello) error
	// PairingPassword returns the CPace password of the live pairing code
	// with the given public pairing id. An error aborts the handshake and is
	// sent like an Admit error. PairingWait, when set, is used instead.
	PairingPassword func(pairingID string) ([]byte, error)
	// PairingWait waits for the decision on a pair_code connection: the
	// password of a claimed code, or an administrator's admission of the
	// pairing request. The Hub calls it after it sent its hello and read the
	// Worker's first pake.msg, so that the waiting Worker can show the Hub's
	// fingerprint. An error aborts the handshake and is sent like an Admit
	// error. One of PairingWait and PairingPassword is required for pair_code.
	PairingWait func(pairingID string) (PairingAnswer, error)
	// EnrollCode serves the enroll_code mode. It is called with the validated
	// Worker hello, after Admit and before the Hub sends anything, and returns
	// the CPace password of the invitation code with the hello's pairing id,
	// which it has claimed for this connection: the Hub answers at once and
	// never waits. An error aborts the handshake and is sent like an Admit
	// error, so that a refused code (unknown, not live, used by another key)
	// and a code that another handshake holds (busy) get no handshake message
	// at all. Without it the Hub refuses the mode.
	//
	// HubHandshake's result tells the caller the outcome of the claim:
	// ErrPairingConfirm is a wrong code (the Worker's confirmation was checked
	// and failed: the caller retires the code); any other error ended the
	// handshake before a confirmation was checked or after a right one (the
	// caller releases the claim); success is a Worker that proved the code
	// and its key.
	EnrollCode func(WorkerHello) ([]byte, error)
	// Timeout bounds the whole handshake; zero means
	// DefaultHandshakeTimeout.
	Timeout time.Duration
	// classical ignores kem_w, as a Hub before the hybrid key exchange did
	// (tests only).
	classical bool
}

// PairingAnswer is the decision on a waiting pair_code connection: exactly
// one of Password (a user claimed the code) and Admit (an administrator
// admitted the pairing request) is set.
type PairingAnswer struct {
	Password []byte
	Admit    bool
}

// HubResult is the outcome of a successful Hub handshake.
type HubResult struct {
	// hybrid is true when the keys came from X25519 and ML-KEM-1024.
	hybrid bool
	// Channel is the encrypted channel over the same connection.
	Channel *Channel
	// Worker is the Worker hello as received; the Worker proved possession
	// of Worker.WorkerPub, but whether it is enrolled is the caller's
	// decision (AD-6: answer inside the channel).
	Worker WorkerHello
	// WorkerPub is the authenticated Worker identity key.
	WorkerPub ed25519.PublicKey
	// Version is the negotiated protocol version.
	Version proto.Version
	// TranscriptHash identifies this handshake; signed revocations use it.
	TranscriptHash [TranscriptHashSize]byte
	// Admitted is true for a pair_code handshake completed by pair.admit (no
	// CPace): the Worker proved its key with sig_worker only.
	Admitted bool
}

// HubHandshake runs the Hub side of the AD-6 handshake (protocol 3.0) over conn. On any
// error conn is closed. In pair_code and enroll_code mode a failed confirmation
// returns ErrPairingConfirm after an error frame pairing_code_invalid was sent,
// so the caller can count the attempt (AD-8).
func HubHandshake(conn net.Conn, cfg HubConfig) (res *HubResult, err error) {
	if cfg.Key == nil || cfg.Cert == nil {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: no operational key or certificate", ErrConfig)
	}
	if !bytes.Equal(cfg.Cert.OpPub, cfg.Key.Public()) || len(cfg.Cert.Bytes()) != identity.HubCertSize {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: the certificate does not belong to the operational key", ErrConfig)
	}
	if cfg.Current == (proto.Version{}) {
		cfg.Current = proto.Current
	}
	finish := startDeadline(conn, cfg.Timeout)
	defer func() { err = finish(err) }()

	workerBytes, err := expectFrame(conn, proto.TypeHello)
	if err != nil {
		return nil, err
	}
	if err := checkKEMMember(workerBytes, "kem_w"); err != nil {
		return nil, err
	}
	var wh WorkerHello
	if err := decode(workerBytes, &wh); err != nil {
		return nil, err
	}
	if err := checkWorkerHello(&wh); err != nil {
		return nil, err
	}
	if len(wh.KemW) == 0 && memberPresent(workerBytes, "kem_w") {
		return nil, fmt.Errorf("%w: kem_w must be %d bytes", ErrProtocol, mlkem.EncapsulationKeySize1024)
	}
	var kemEK *mlkem.EncapsulationKey1024
	if len(wh.KemW) > 0 && !cfg.classical {
		if kemEK, err = mlkem.NewEncapsulationKey1024(wh.KemW); err != nil {
			return nil, fmt.Errorf("%w: kem_w: %w", ErrProtocol, err)
		}
	}
	version, err := proto.Negotiate(wh.Range, proto.Supported(cfg.Current))
	if err != nil {
		return nil, abortWith(conn, err)
	}
	if cfg.Admit != nil {
		if err := cfg.Admit(wh); err != nil {
			return nil, abortWith(conn, err)
		}
	}
	// enroll_code: the code is looked up and claimed before the Hub sends
	// anything, so that a refusal or busy is the only frame the Worker gets.
	// The claim comes before the certificate check, so that a claim that
	// blocks cannot carry the hello past not_after.
	var codePassword []byte
	if wh.Mode == ModeEnrollCode {
		if cfg.EnrollCode == nil {
			return nil, abortWith(conn, proto.NewError(proto.CodeInvalidArgument, "this Hub does not accept the enroll_code mode"))
		}
		if codePassword, err = cfg.EnrollCode(wh); err != nil {
			return nil, abortWith(conn, err)
		}
	}
	// The Hub sends its hello only with a certificate whose not_after is still
	// in the future.
	now := time.Now
	if cfg.Now != nil {
		now = cfg.Now
	}
	if now().UnixMilli() >= cfg.Cert.NotAfterMs {
		return nil, abortWith(conn, proto.NewError(proto.CodeHubCertExpired, "the Hub certificate has expired"))
	}
	if wh.Mode == ModePairCode && cfg.PairingWait == nil && cfg.PairingPassword == nil {
		return nil, abortWith(conn, proto.NewError(proto.CodePairingCodeInvalid, "pairing is not available"))
	}

	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	hh := HubHello{
		Type:    proto.TypeHello,
		Version: version,
		HubPub:  identity.B64(cfg.Cert.RootPub),
		HubCert: cfg.Cert.Bytes(),
		EphH:    eph.PublicKey().Bytes(),
		Nonce:   make([]byte, NonceSize),
	}
	if _, err := rand.Read(hh.Nonce); err != nil {
		return nil, err
	}
	var kemSS []byte
	if kemEK != nil {
		kemSS, hh.KemCT = kemEK.Encapsulate()
	}
	if wh.Mode == ModeConnect {
		hh.Chain = cfg.Chain
	}
	hubBytes, err := sendFrame(conn, hh)
	if err != nil {
		return nil, err
	}
	hash := TranscriptHash(workerBytes, hubBytes)
	workerPub := ed25519.PublicKey(wh.WorkerPub)

	var session *pake.Session
	admitted := false
	switch wh.Mode {
	case ModePairCode:
		// The hello goes out at once (v0.12.0), so that the waiting Worker can
		// show the Hub's fingerprint; the transcript binds it into CPace. The
		// Worker answers with its pake.msg, which reveals nothing about the
		// code, and the Hub then waits for the claim or the admission.
		msgA, err := readPakeMsg(conn)
		if err != nil {
			return nil, err
		}
		ans, err := cfg.pairingAnswer(wh.PairingID)
		if err != nil {
			return nil, abortWith(conn, err)
		}
		// The wait can be long: no signature leaves after the certificate's
		// end.
		if now().UnixMilli() >= cfg.Cert.NotAfterMs {
			return nil, abortWith(conn, proto.NewError(proto.CodeHubCertExpired, "the Hub certificate has expired"))
		}
		if ans.Admit {
			if !hasFeature(wh.Features, proto.FeaturePairAdmit) {
				return nil, abortWith(conn, proto.NewError(proto.CodeInvalidArgument, "this Worker cannot be admitted without its code"))
			}
			if _, err := sendFrame(conn, pairAdmitFrame{Type: proto.TypePairAdmit}); err != nil {
				return nil, err
			}
			admitted = true
		} else if session, err = hubPake(conn, cfg.Key, ans.Password, hash[:], workerPub, msgA); err != nil {
			return nil, err
		}
	case ModeEnrollCode:
		// The code was claimed before the hello: the Hub answers the Worker's
		// pake.msg at once. Its confirmation leaves only after the Worker's
		// verified (hubPake), so a wrong code learns nothing but the error
		// frame and spends the code, and a Worker that stops before its
		// confirmation has seen nothing a guess can be checked against.
		msgA, err := readPakeMsg(conn)
		if err != nil {
			return nil, err
		}
		if session, err = hubPake(conn, cfg.Key, codePassword, hash[:], workerPub, msgA); err != nil {
			return nil, err
		}
	}

	sig, err := cfg.Key.Sign(identity.PurposeHandshakeHub, hash[:])
	if err != nil {
		return nil, err
	}
	if _, err := sendFrame(conn, sigFrame{Type: proto.TypeSig, Sig: sig}); err != nil {
		return nil, err
	}
	if err := expectSig(conn, workerPub, identity.PurposeHandshakeWorker, hash[:]); err != nil {
		return nil, err
	}

	ch, err := openChannel(conn, eph, wh.EphW, kemSS, session, hash[:], false)
	if err != nil {
		return nil, err
	}
	return &HubResult{hybrid: kemSS != nil, Channel: ch, Worker: wh, WorkerPub: workerPub, Version: version, TranscriptHash: hash, Admitted: admitted}, nil
}

// pairingAnswer waits for the decision on a pair_code connection through
// PairingWait, or PairingPassword when only that one is set.
func (cfg *HubConfig) pairingAnswer(id string) (PairingAnswer, error) {
	if cfg.PairingWait != nil {
		return cfg.PairingWait(id)
	}
	pw, err := cfg.PairingPassword(id)
	return PairingAnswer{Password: pw}, err
}

// hasFeature reports whether the hello's feature list names f.
func hasFeature(features []string, f string) bool {
	for _, x := range features {
		if x == f {
			return true
		}
	}
	return false
}

// readPakeMsg reads the Worker's pake.msg.
func readPakeMsg(conn net.Conn) ([]byte, error) {
	body, err := expectFrame(conn, proto.TypePakeMsg)
	if err != nil {
		return nil, err
	}
	var msgA pakeMsgFrame
	if err := decode(body, &msgA); err != nil {
		return nil, err
	}
	return msgA.Msg, nil
}

func checkWorkerHello(h *WorkerHello) error {
	if err := checkLens(map[string]struct{ got, want int }{
		"worker_pub": {len(h.WorkerPub), ed25519.PublicKeySize},
		"eph_w":      {len(h.EphW), 32},
		"nonce":      {len(h.Nonce), NonceSize},
	}); err != nil {
		return err
	}
	if len(h.KemW) > 0 && len(h.KemW) != mlkem.EncapsulationKeySize1024 {
		return fmt.Errorf("%w: kem_w must be %d bytes", ErrProtocol, mlkem.EncapsulationKeySize1024)
	}
	if !h.Mode.Valid() {
		return fmt.Errorf("%w: unknown mode %q", ErrProtocol, h.Mode)
	}
	if len(h.Name) > maxNameLen {
		return fmt.Errorf("%w: name longer than %d bytes", ErrProtocol, maxNameLen)
	}
	if h.Mode.usesCode() != (h.PairingID != "") || len(h.PairingID) > maxPairingIDLen {
		return fmt.Errorf("%w: pairing_id is required in pair_code and enroll_code mode and only there", ErrProtocol)
	}
	return nil
}

// hubPake runs the Hub side of the AD-8 exchange. It sends its confirmation
// only after the Worker's confirmation verified, so a wrong code learns
// nothing from the Hub beyond the error frame.
func hubPake(conn net.Conn, key *identity.Key, password, hash []byte, workerPub ed25519.PublicKey, msgA []byte) (*pake.Session, error) {
	session, msgB, err := pake.Respond(pake.Params{Password: password, SessionID: hash}, msgA)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	if _, err := sendFrame(conn, pakeMsgFrame{Type: proto.TypePakeMsg, Msg: msgB}); err != nil {
		return nil, err
	}
	if err := expectConfirm(conn, session, workerPub, hash); err != nil {
		if errors.Is(err, ErrPairingConfirm) {
			_ = abortWith(conn, proto.NewError(proto.CodePairingCodeInvalid, "pairing confirmation failed"))
		}
		return nil, err
	}
	if err := sendConfirm(conn, session, key, hash); err != nil {
		return nil, err
	}
	return session, nil
}

// ---------------------------------------------------------------- shared

func sendConfirm(conn net.Conn, s *pake.Session, key *identity.Key, hash []byte) error {
	tag := s.Confirmation()
	sig, err := key.Sign(identity.PurposePAKEConfirm, pakeConfirmData(hash, tag))
	if err != nil {
		return err
	}
	_, err = sendFrame(conn, pakeConfirmFrame{Type: proto.TypePakeConfirm, Tag: tag, Sig: sig})
	return err
}

// expectConfirm reads a pake.confirm and checks the CPace tag against the
// session and the signature against the peer's identity key.
func expectConfirm(conn net.Conn, s *pake.Session, peerPub ed25519.PublicKey, hash []byte) error {
	body, err := expectFrame(conn, proto.TypePakeConfirm)
	if err != nil {
		return err
	}
	var f pakeConfirmFrame
	if err := decode(body, &f); err != nil {
		return err
	}
	if err := s.VerifyConfirmation(f.Tag); err != nil {
		return ErrPairingConfirm
	}
	if err := identity.Verify(peerPub, identity.PurposePAKEConfirm, pakeConfirmData(hash, f.Tag), f.Sig); err != nil {
		return fmt.Errorf("%w: pake-confirm", ErrBadSignature)
	}
	return nil
}

func expectSig(conn net.Conn, pub ed25519.PublicKey, p identity.Purpose, hash []byte) error {
	body, err := expectFrame(conn, proto.TypeSig)
	if err != nil {
		return err
	}
	var f sigFrame
	if err := decode(body, &f); err != nil {
		return err
	}
	if err := identity.Verify(pub, p, hash, f.Sig); err != nil {
		return fmt.Errorf("%w: %s", ErrBadSignature, p)
	}
	return nil
}

// memberPresent reports whether the JSON object body has the member name,
// matched without regard to case as encoding/json decodes it: an empty or null
// kem_w or kem_ct is refused like any other wrong size, only its absence means
// an older peer.
// checkKEMMember refuses a hello whose top-level member name, once its
// escapes are resolved, matches name the way encoding/json matches a field
// (Unicode simple case folding) but is not spelled exactly name, or matches
// it more than once. The thin Worker (clients/core, mt_json_kem_member)
// applies the same rule, so the Go and the C side never read a different
// key exchange from the same signed bytes.
func checkKEMMember(body []byte, name string) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil // not an object: decode refuses it
	}
	seen := 0
	for dec.More() {
		start := dec.InputOffset()
		tok, err := dec.Token()
		if err != nil {
			return nil
		}
		key, _ := tok.(string)
		raw := bytes.TrimLeft(body[start:dec.InputOffset()], " \t\r\n,")
		if strings.EqualFold(key, name) {
			seen++
			if string(raw) != `"`+name+`"` || seen > 1 {
				return fmt.Errorf("%w: the member %s must appear once, spelled exactly so", ErrProtocol, name)
			}
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil
		}
	}
	return nil
}

func memberPresent(body []byte, name string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return false
	}
	for k := range m {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

// openChannel derives the keys (AD-6 step 6) and wraps conn. peerEph is the
// peer's ephemeral X25519 key; kemSS is the ML-KEM-1024 shared secret of a
// hybrid handshake and nil otherwise; session is the CPace session in
// pair_code and enroll_code mode and nil otherwise.
func openChannel(conn net.Conn, eph *ecdh.PrivateKey, peerEph, kemSS []byte, session *pake.Session, hash []byte, worker bool) (*Channel, error) {
	pub, err := ecdh.X25519().NewPublicKey(peerEph)
	if err != nil {
		return nil, fmt.Errorf("%w: ephemeral key: %w", ErrProtocol, err)
	}
	dh, err := eph.ECDH(pub)
	if err != nil {
		return nil, fmt.Errorf("%w: ephemeral key agreement: %w", ErrProtocol, err)
	}
	var isk []byte
	if session != nil {
		isk = session.Key()
		defer clear(isk)
	}
	defer clear(dh)
	defer clear(kemSS)
	keys, err := deriveKeys(dh, kemSS, isk, hash)
	if err != nil {
		return nil, err
	}
	defer keys.wipe()
	if worker {
		return newChannel(conn, keys.workerToHub[:], keys.hubToWorker[:])
	}
	return newChannel(conn, keys.hubToWorker[:], keys.workerToHub[:])
}

// startDeadline arms the handshake deadline and returns the function that
// finishes the handshake: it closes conn on error and clears the deadline on
// success.
func startDeadline(conn net.Conn, timeout time.Duration) func(error) error {
	if timeout <= 0 {
		timeout = DefaultHandshakeTimeout
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	return func(err error) error {
		if err != nil {
			_ = conn.Close()
			return err
		}
		return conn.SetDeadline(time.Time{})
	}
}

// sendFrame marshals v, writes it as one handshake frame and returns the
// exact body bytes sent (the bytes the transcript hashes).
func sendFrame(w io.Writer, v any) ([]byte, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	if len(body) > proto.HandshakeFrameLimit {
		return nil, proto.NewError(proto.CodeFrameTooLarge, "handshake frame exceeds 64 KiB")
	}
	buf := make([]byte, 4, 4+len(body))
	binary.BigEndian.PutUint32(buf, uint32(len(body)))
	buf = append(buf, body...)
	if _, err := w.Write(buf); err != nil {
		return nil, err
	}
	return body, nil
}

// expectFrame reads one handshake frame and returns its body when it has the
// wanted type. An error or not_enrolled frame from the peer is returned as a
// *proto.Error. These frames arrive before the peer is authenticated (the
// transport accepts any certificate until the inner key authentication), so
// they are information for the user and never a reason to change stored state,
// and their wording is never shown: the error has the peer's code when this
// build knows it and a fixed local text, see [unauthenticatedPeerError].
func expectFrame(r io.Reader, want string) ([]byte, error) {
	body, _, err := expectFrameOf(r, want)
	return body, err
}

// expectFrameOf is expectFrame for a frame of one of several wanted types; it
// returns the body and the type that arrived.
func expectFrameOf(r io.Reader, wants ...string) ([]byte, string, error) {
	body, err := proto.ReadFrame(r, proto.HandshakeFrameLimit)
	if err != nil {
		return nil, "", err
	}
	got, err := proto.FrameType(body)
	if err != nil {
		return nil, "", err
	}
	for _, w := range wants {
		if got == w {
			return body, got, nil
		}
	}
	switch got {
	case proto.TypeError:
		var f proto.ErrorFrame
		if err := proto.DecodeFrame(body, &f); err != nil {
			return nil, "", err
		}
		return nil, "", unauthenticatedPeerError(f.Code, f.Details)
	case proto.TypeNotEnrolled:
		return nil, "", proto.NewError(proto.CodeNotEnrolled, "the Hub does not know this Worker")
	}
	return nil, "", fmt.Errorf("%w: got %q frame, want %q", ErrProtocol, got, strings.Join(wants, `" or "`))
}

// peerReasons are the reasons a pre-authentication error frame may name in
// details.reason. The peer picks one token of this closed set; the sentence that
// the operator reads is written here, so the token is the only thing that
// travels. Tokens are lower-case ASCII; anything else is ignored.
var peerReasons = map[proto.Code]map[string]string{
	proto.CodePairingCodeInvalid: {
		"expired":  "the pairing code expired; the Worker shows a new one",
		"rejected": "the pairing request was rejected on the Hub; the Worker shows a new code",
	},
}

// maxPeerAttempts bounds details.attempts_left, which is shown as a number.
const maxPeerAttempts = 99

// unauthenticatedPeerError is the error for an error frame that arrived before
// the peer proved its identity. Anyone who can answer the connection can send
// it, so nothing the peer chose is shown but its code, and only a code this
// build declares (the text comes from the local code table): an unknown code
// becomes untrusted_peer. Two details are kept because they are useful and carry
// no free text: a reason token of the closed set [peerReasons] and a bounded
// attempts_left number; both are rendered from local text. The text says that
// the peer is not authenticated, so it cannot be taken for an instruction of the
// Hub, and the peer's message and any other detail are dropped.
func unauthenticatedPeerError(code proto.Code, details json.RawMessage) *proto.Error {
	if !code.Known() {
		return proto.NewError(proto.CodeUntrustedPeer,
			"the peer answered with an error code this client does not know; the peer is not authenticated, its wording is not shown")
	}
	text := code.Description()
	reason := ""
	var d struct {
		Reason       string `json:"reason"`
		AttemptsLeft *int   `json:"attempts_left"`
	}
	if len(details) > 0 && len(details) <= 256 && json.Unmarshal(details, &d) == nil {
		if r, ok := peerReasons[code][d.Reason]; ok {
			text = r
			reason = d.Reason
		}
		if d.AttemptsLeft != nil && *d.AttemptsLeft >= 0 && *d.AttemptsLeft <= maxPeerAttempts {
			text += fmt.Sprintf(" (%d attempts left)", *d.AttemptsLeft)
		}
	}
	e := proto.NewError(code, "reported by a peer that is not authenticated (its wording is not shown): "+text)
	if reason != "" {
		// Only a token of the closed set travels on, so that the Worker can act
		// on it (a new code); it is never shown as the peer's text.
		e.Details = json.RawMessage(`{"reason":"` + reason + `"}`)
	}
	return e
}

// PeerReason returns the reason token of the closed set [peerReasons] that an
// unauthenticated error frame named, or "".
func PeerReason(err error) string {
	var pe *proto.Error
	if !errors.As(err, &pe) || len(pe.Details) == 0 {
		return ""
	}
	var d struct {
		Reason string `json:"reason"`
	}
	if json.Unmarshal(pe.Details, &d) != nil {
		return ""
	}
	if _, ok := peerReasons[pe.Code][d.Reason]; !ok {
		return ""
	}
	return d.Reason
}

func decode(body []byte, v any) error {
	if err := proto.DecodeFrame(body, v); err != nil {
		return fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	return nil
}

// abortWith sends err to the peer as an error frame (best effort) and returns
// err. A *proto.Error is sent as it is; any other error is sent as a bare
// internal error so that no internal detail leaves the process.
func abortWith(w io.Writer, err error) error {
	var pe *proto.Error
	if !errors.As(err, &pe) {
		pe = proto.NewError(proto.CodeInternal, "")
	}
	_, _ = sendFrame(w, pe.Frame())
	return err
}
