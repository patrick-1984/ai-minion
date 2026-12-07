package workers

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// addrText is the client address as shown, "" when unknown.
func addrText(ip netip.Addr) string {
	if !ip.IsValid() {
		return ""
	}
	return ip.String()
}

// fingerprintOfPub is the fingerprint of a raw key, "" for a malformed one.
func fingerprintOfPub(pub []byte) identity.Fingerprint {
	if len(pub) != ed25519.PublicKeySize {
		return ""
	}
	fp, err := identity.FingerprintOf(ed25519.PublicKey(pub))
	if err != nil {
		return ""
	}
	return fp
}

// InviteSecretFrame is the frame a Worker sends inside the secure channel in
// enroll_invite mode, after it verified the Hub against the fingerprint of the
// invitation key (AD-6, AD-7):
//
//	{"type":"invite.secret","secret":"<52 lowercase base32 characters>"}
//
// Secret is the part of mnk_<fingerprint>.<secret> after the dot. The whole
// key is accepted as well, as long as its fingerprint is the Hub's.
type InviteSecretFrame struct {
	Type   string `json:"type"`
	Secret string `json:"secret"`
}

// Limits of a Worker name derived from the hello.
const (
	// maxEnrollNameLen leaves room for the "-N" collision suffix inside the
	// 64-byte Worker name limit of the catalog.
	maxEnrollNameLen  = 56
	defaultWorkerName = "worker"
)

// EnrollStore is the part of the database the enrollment needs; *store.Store
// implements it.
type EnrollStore interface {
	EnrollWithInvitation(ctx context.Context, p store.EnrollParams) (store.EnrollResult, error)
	EnsureInfraKey(ctx context.Context, hash []byte, expiresAt, nowMS int64) (store.InvitationRow, error)
	InfraOwnerID(ctx context.Context, name string) (string, error)

	// The invitation codes of the enroll_code mode (epic E1).
	CheckInvitationCode(ctx context.Context, pairingID string, pub []byte, rootID string, nowMS int64) (store.InvitationCodeRow, error)
	InvitationCodeSecret(ctx context.Context, id string) (identity.PairingCode, error)
	EnrollWithCode(ctx context.Context, p store.EnrollCodeParams) (store.EnrollResult, error)
	RetireInvitationCode(ctx context.Context, id string, nowMS int64) error
	CountWrongGuess(ctx context.Context, id string, nowMS int64) (retired bool, err error)
}

var _ EnrollStore = (*store.Store)(nil)

// EnrollConfig configures [NewEnroller]. Store and HubFingerprint are
// required.
type EnrollConfig struct {
	Store EnrollStore
	// HubFingerprint is the Hub identity fingerprint named by every
	// invitation key.
	HubFingerprint identity.Fingerprint
	// FingerprintFunc, when set, supplies the ROOT fingerprint at the time of
	// each call and replaces HubFingerprint.
	FingerprintFunc func() identity.Fingerprint
	// Limiter applies the enroll policy (AD-19) by client IP and Hub
	// fingerprint before the secret is read; nil disables it. The Hub's
	// Service passes its limiter.
	Limiter Limiter
	// Auditor records refused enrollments; nil disables it. Successful
	// enrollments are audited in the enrollment transaction itself.
	Auditor Auditor
	// Infra is the Hub-wide infrastructure key (MINION_INFRA_INVITE_KEY_FILE),
	// or nil when none is configured.
	Infra *InfraKey
	// InfraExpiry is how long the key file is valid from its first load (the
	// default is [DefaultInfraKeyLifetime] when zero is not meant; use
	// [NoInfraExpiry] for none). The first load stores the expiry in the
	// key's row; a later load never changes it.
	InfraExpiry time.Duration
	// InfraOwner is infra_default_owner: the user name (or e-mail address)
	// that owns Workers enrolled with Infra. Empty means the seeded admin.
	InfraOwner string
	// Now is the clock; nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

// Enroller serves the enroll_invite handshake mode (AD-7). Register it with
// Handler.Handle(transport.ModeEnrollInvite, enroller). It also serves the
// enroll_code mode of the invitation codes (epic E1) once
// [RegisterCodeEnroller] registered it.
type Enroller struct {
	cfg EnrollConfig
	now func() time.Time
	log *slog.Logger

	// codeMu guards codes: the invitation codes whose exchange runs now, by
	// pairing id. One handshake per code at a time.
	codeMu sync.Mutex
	codes  map[string]*CodeClaim

	// beforeCodeCommit, when set by a test, runs after an enroll_code
	// handshake succeeded and before its enrollment transaction.
	beforeCodeCommit func()
}

var _ ModeHandler = (*Enroller)(nil)

// NewEnroller validates cfg and returns the enroll_invite handler.
func NewEnroller(cfg EnrollConfig) (*Enroller, error) {
	if cfg.Store == nil {
		return nil, errors.New("workers: the enroller needs a store")
	}
	if cfg.FingerprintFunc == nil {
		fpr, err := identity.ParseFingerprint(string(cfg.HubFingerprint))
		if err != nil {
			return nil, errors.New("workers: the enroller needs the Hub fingerprint")
		}
		cfg.FingerprintFunc = func() identity.Fingerprint { return fpr }
	}
	e := &Enroller{cfg: cfg, now: cfg.Now, log: cfg.Logger, codes: map[string]*CodeClaim{}}
	if e.now == nil {
		e.now = time.Now
	}
	if e.log == nil {
		e.log = slog.Default()
	}
	if cfg.Infra != nil {
		if err := e.loadInfra(); err != nil {
			return nil, err
		}
	}
	return e, nil
}

// Infrastructure key file lifetime (F-02). The key file is stored as a row keyed
// by the hash of its secret; the first load gives it an expiry, a reload never
// changes the row.
const (
	// DefaultInfraKeyLifetime is the lifetime of a new key file row when the
	// setting infra_invite_key_days is left at its default (30 days).
	DefaultInfraKeyLifetime = 30 * 24 * time.Hour
	// NoInfraExpiry as InfraExpiry stores a key file row without expiry (the
	// Hub warns at every start).
	NoInfraExpiry time.Duration = -1
)

// loadInfra records the key file in the database. An existing row is left as it
// is: its expiry, use counter and revocation survive every reload.
func (e *Enroller) loadInfra() error {
	now := e.now()
	var expires int64
	switch life := e.cfg.InfraExpiry; {
	case life == 0:
		expires = store.UnixMS(now.Add(DefaultInfraKeyLifetime))
	case life > 0:
		expires = store.UnixMS(now.Add(life))
	}
	row, err := e.cfg.Store.EnsureInfraKey(context.Background(), e.cfg.Infra.hash[:], expires, store.UnixMS(now))
	if err != nil {
		return fmt.Errorf("workers: record the infrastructure invitation key: %w", err)
	}
	switch {
	case row.Revoked:
		e.log.Warn("the infrastructure invitation key file holds a revoked key; it enrolls nothing until the file holds a new key",
			"invitation_id", row.ID)
	case row.ExpiresAt == 0:
		e.log.Warn("the infrastructure invitation key has no expiry: anyone who obtains the file can enroll Workers for as long as it is loaded; "+
			"set infra_invite_key_days AND rotate the key file secret (or revoke this key): "+
			"changing the setting alone does not change an existing key", "invitation_id", row.ID)
	case row.ExpiresAt <= store.UnixMS(now):
		e.log.Warn("the infrastructure invitation key has expired; it enrolls nothing until the file holds a new key",
			"invitation_id", row.ID)
	}
	return nil
}

// Handle runs one enrollment on an authenticated enroll_invite connection:
//
//  1. the enroll rate limit applies by client IP and Hub fingerprint;
//  2. the Worker's invite.secret frame is read from inside the channel;
//  3. the key is looked up by the SHA-256 of its secret and the enrollment
//     transaction runs (see [store.Store.EnrollWithInvitation]);
//  4. the Worker gets welcome, or an error frame: invite_invalid (unknown or
//     revoked), invite_expired, invite_exhausted.
//
// A Worker key that was removed is answered with the signed revoke of AD-9,
// consuming nothing. A one-time key is for small devices that cannot use
// codes (Q1): a client whose hello
// announces proto.FeatureEnrollCode is refused with invite_invalid and the
// text "use an invitation code", consuming nothing. A reusable key and the
// infrastructure key file are not affected.
func (e *Enroller) Handle(ctx context.Context, c *Conn) error {
	if e.cfg.Limiter != nil {
		if ok, _ := e.cfg.Limiter.Allow(ratelimit.PolicyEnroll, c.ClientIP(), string(e.cfg.FingerprintFunc())); !ok {
			e.refuse(ctx, c, "", proto.NewError(proto.CodeRateLimited, "too many enrollment attempts; retry later"))
			return nil
		}
	}
	body, err := c.ReadFrame()
	if err != nil {
		return fmt.Errorf("read invite.secret: %w", err)
	}
	hash, perr := e.secretHash(body)
	if perr != nil {
		e.refuse(ctx, c, "", perr)
		return nil
	}

	name := cleanWorkerName(c.Worker().Name)
	now := e.now()
	var res store.EnrollResult
	params := store.EnrollParams{
		SecretHash: hash[:], Pub: []byte(c.WorkerPub()), Name: name, WorkerID: store.NewID(), Now: store.UnixMS(now),
		Audit: e.auditRow(c, now), Addr: c.ClientIP().String(),
		NoOneTime: slices.Contains(c.Worker().Features, proto.FeatureEnrollCode),
	}
	if e.cfg.Infra != nil && e.cfg.Infra.matches(hash) {
		params.Infra = true
		params.OwnerID, err = e.cfg.Store.InfraOwnerID(ctx, e.cfg.InfraOwner)
		if err != nil {
			err = fmt.Errorf("resolve the infrastructure owner (infra_default_owner): %w", err)
		}
	}
	if err == nil {
		res, err = e.cfg.Store.EnrollWithInvitation(ctx, params)
	}
	switch {
	case err == nil:
	case errors.Is(err, store.ErrWorkerTombstoned):
		return c.revokeKey(ctx)
	default:
		pe := mapEnrollError(err)
		e.refuse(ctx, c, res.InvitationID, pe)
		if pe.Code == proto.CodeInternal {
			return fmt.Errorf("enroll: %w", err)
		}
		return nil
	}
	if res.Existing {
		e.log.Info("worker enroll: known key enrolled again", "worker_id", res.Worker.ID, "client_ip", c.ClientIP().String())
	} else {
		e.log.Info("worker enrolled; it is pending until its owner or an admin approves it", "worker_id", res.Worker.ID, "name", res.Worker.Name, "kind", res.Worker.Kind,
			"owner", res.Worker.OwnerID, "client_ip", c.ClientIP().String())
	}
	return c.Welcome(ctx, res.Worker)
}

func (e *Enroller) auditRow(c *Conn, now time.Time) *store.AuditRow {
	return &store.AuditRow{
		ID: store.NewID(), TS: store.UnixMS(now), Actor: "worker:" + c.fingerprint(),
		Action: AuditWorkerEnroll, Outcome: auditPending,
	}
}

// secretHash decodes the invite.secret frame and returns SHA-256 of the
// secret. The errors it returns are proto errors safe to send to the Worker.
func (e *Enroller) secretHash(body json.RawMessage) ([sha256.Size]byte, *proto.Error) {
	var f InviteSecretFrame
	if err := json.Unmarshal(body, &f); err != nil || f.Type != proto.TypeInviteSecret {
		return [sha256.Size]byte{}, proto.NewError(proto.CodeInvalidArgument, "expected an invite.secret frame")
	}
	k, err := parseSecret(e.cfg.FingerprintFunc(), f.Secret)
	if err != nil {
		return [sha256.Size]byte{}, proto.NewError(proto.CodeInviteInvalid, "the invitation key is not valid")
	}
	return k.SecretHash(), nil
}

// parseSecret accepts the bare secret or the whole key of this Hub.
func parseSecret(hub identity.Fingerprint, s string) (identity.InviteKey, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "mnk_") {
		k, err := identity.ParseInviteKey(s)
		if err != nil {
			return identity.InviteKey{}, err
		}
		if k.Fingerprint != hub {
			return identity.InviteKey{}, errors.New("the invitation key names another Hub")
		}
		return k, nil
	}
	return identity.ParseInviteKey("mnk_" + string(hub) + "." + s)
}

// mapEnrollError maps a store error to the code the Worker sees.
func mapEnrollError(err error) *proto.Error {
	switch {
	case errors.Is(err, store.ErrInvitationNotFound), errors.Is(err, store.ErrInvitationRevoked):
		return proto.NewError(proto.CodeInviteInvalid, "the invitation key is not valid")
	case errors.Is(err, store.ErrInvitationExpired):
		return proto.NewError(proto.CodeInviteExpired, "the invitation key has expired")
	case errors.Is(err, store.ErrInvitationExhausted):
		return proto.NewError(proto.CodeInviteExhausted, "the invitation key has no uses left")
	case errors.Is(err, store.ErrInvitationOneTime):
		return proto.NewError(proto.CodeInviteInvalid, "a one-time invitation key is for small devices only: use an invitation code")
	}
	return proto.NewError(proto.CodeInternal, "")
}

// refuse answers the Worker with an error frame and audits the refusal. The
// audit row names the invitation id when it is known, never the secret.
func (e *Enroller) refuse(ctx context.Context, c *Conn, invitationID string, pe *proto.Error) {
	// The audit row is written before the answer, so that a Worker that sees
	// the refusal can rely on the row being there.
	if e.cfg.Auditor != nil {
		ev := audit.Event{Actor: "worker:" + c.fingerprint(), Action: AuditWorkerEnroll, Target: invitationID, Outcome: string(pe.Code)}
		if err := e.cfg.Auditor.Record(context.WithoutCancel(ctx), ev); err != nil {
			e.log.Warn("worker enroll: cannot audit the refusal", "error", err.Error())
		}
	}
	if err := c.Reject(pe); err != nil {
		e.log.Info("worker enroll: cannot send the refusal", "error", err.Error())
	}
	e.log.Info("worker enroll: refused", "code", string(pe.Code), "client_ip", c.ClientIP().String())
}

// revokeKey answers a removed Worker key with the signed revoke (AD-9).
func (c *Conn) revokeKey(ctx context.Context) error {
	t, err := c.h.cfg.Repository.TombstoneByPub(ctx, []byte(c.res.WorkerPub))
	if err != nil {
		_ = c.Reject(proto.NewError(proto.CodeInternal, ""))
		return fmt.Errorf("read tombstone: %w", err)
	}
	return c.revoke(ctx, t)
}

// cleanWorkerName turns the name of a hello into a Worker name: control
// characters, white space and ":" (the separator of "worker:session")
// become "-", the result is trimmed and cut at maxEnrollNameLen bytes on a
// character boundary, and an empty result becomes "worker".
func cleanWorkerName(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "-")
	}
	s = strings.Map(func(r rune) rune {
		if r == ':' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return '-'
		}
		return r
	}, s)
	s = strings.Trim(s, "-.")
	if len(s) > maxEnrollNameLen {
		cut := maxEnrollNameLen
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = strings.TrimRight(s[:cut], "-.")
	}
	if s == "" {
		return defaultWorkerName
	}
	return s
}

// InfraKey is the Hub-wide infrastructure invitation key read from
// MINION_INFRA_INVITE_KEY_FILE. It enrols infrastructure Workers owned by
// infra_default_owner. Its secret hash is also a row of the invitation table
// (see [Enroller] and [store.Store.EnsureInfraKey]) with an expiry, a use
// counter and a revocation that survive reloads; removing the file setting
// and restarting the Hub withdraws it. Only the hash of its secret is kept in
// memory.
type InfraKey struct {
	hash [sha256.Size]byte
}

// NewInfraKey parses the text of an infrastructure key: either a complete
// mnk_<fingerprint>.<secret> whose fingerprint must be the Hub's, or just the
// 52-character base32 secret, which saves the operator from knowing the
// fingerprint before the Hub has started. The errors never echo the text.
func NewInfraKey(text string, hub identity.Fingerprint) (*InfraKey, error) {
	fpr, err := identity.ParseFingerprint(string(hub))
	if err != nil {
		return nil, errors.New("workers: the Hub fingerprint is invalid")
	}
	k, err := parseSecret(fpr, text)
	if err != nil {
		return nil, errors.New("workers: the infrastructure invitation key is malformed or names another Hub: " +
			"expected mnk_<this Hub's fingerprint>.<secret>, or only the 52-character secret")
	}
	return &InfraKey{hash: k.SecretHash()}, nil
}

// LoadInfraKey reads the key from the file at path (one line, trailing newline
// removed) and parses it with [NewInfraKey].
func LoadInfraKey(path string, hub identity.Fingerprint) (*InfraKey, error) {
	text, err := config.ReadSecretFile(path)
	if err != nil {
		return nil, fmt.Errorf("workers: infrastructure invitation key file: %w", err)
	}
	k, err := NewInfraKey(text, hub)
	if err != nil {
		return nil, fmt.Errorf("%w (file %s)", err, path)
	}
	return k, nil
}

// matches compares secret hashes in constant time.
func (k *InfraKey) matches(hash [sha256.Size]byte) bool {
	return subtle.ConstantTimeCompare(k.hash[:], hash[:]) == 1
}

// RegisterEnroller registers e as the handler of the enroll_invite mode on h.
func RegisterEnroller(h *Handler, e *Enroller) error {
	return h.Handle(transport.ModeEnrollInvite, e)
}

// Enrollment with an invitation code (epic E1, handshake mode enroll_code).
//
// The Worker names the public pairing id of its code in the hello. Before the
// Hub sends anything, and so before any key agreement or signature, the
// enroller applies the enroll rate limit, looks the code up
// ([store.Store.CheckInvitationCode]) and claims it for this connection; the
// Hub then answers at once, with the code as the CPace password. One
// handshake per code runs at a time: a second one gets busy and no handshake
// message. The end of the handshake decides what happens to the code:
//
//   - a wrong confirmation by the Worker retires a code with one use for
//     good; on a code with several uses it is counted as a wrong guess, and
//     the [store.MaxCodeWrongGuesses]th retires the code;
//   - a handshake that ends before the Worker's confirmation was checked, or
//     after a right one, releases the claim and counts as nothing;
//   - a Worker that proved the code and its key runs the enrollment
//     transaction ([store.Store.EnrollWithCode]), which uses the code, gives
//     a known key its row back, or refuses a removed key, which then gets the
//     signed revoke.
//
// A claim carries the identity generation of its handshake: once that
// generation is no longer admitted (a rotation or a certificate reissue was
// activated) the claim ends without enrolling anything and the Worker tries
// again. A rotation also retires every invitation code in its own
// transaction.
//
// The code of a pre-registration (epic E3, flow 4.3) is linked to a
// registration request that a person filed in the browser. It is claimed
// only for a hello that announces proto.FeatureRegister: an older Worker is
// told to update itself before the claim, and the code stays unused. Its
// enrollment inserts no Worker: the transaction moves the request to the
// Worker key, waiting for approval for registration_pending_days, and the
// Hub answers with register.pending in place of welcome
// ([Registrations.codeAnswer]); a key that is already a Worker, the retry
// after a lost reply and a removed key get the answers by Worker key.

// Audit outcomes of an enrollment with an invitation code beside
// auditPending.
const (
	// auditApproved: the invitation approved the Worker at once.
	auditApproved = "approved"
	// auditWrongCode: the Worker's confirmation was wrong; the code is
	// retired, or the wrong guess is counted for a code with several uses.
	auditWrongCode = "wrong_code"
)

// CodeClaim is an invitation code claimed for one enroll_code connection. The
// connect handler keeps it for the connection and reports the end of the
// handshake through it; the enrollment uses the claim and never looks the
// pairing id up for another connection.
type CodeClaim struct {
	e         *Enroller
	pairingID string
	codeID    string
	// pub is the Worker key of the hello, which the handshake proves.
	pub []byte
	// current reports whether the identity generation of the handshake is
	// still admitted; nil means always.
	current  func() bool
	password []byte
	// countGuesses: the code has several uses, so a wrong confirmation is
	// counted instead of retiring it.
	countGuesses bool
	// requestID is the registration request of a pre-registration code,
	// empty for every other code.
	requestID string
	once      sync.Once
}

// RegisterCodeEnroller registers e as the handler of the enroll_code mode on
// h: from then on the Hub claims the code of every enroll_code hello before
// it answers. A Hub that does not call it refuses the mode.
func RegisterCodeEnroller(h *Handler, e *Enroller) error {
	if err := h.Handle(transport.ModeEnrollCode, codeMode{e: e}); err != nil {
		return err
	}
	h.setCodes(e)
	return nil
}

// codeMode is the [ModeHandler] of enroll_code.
type codeMode struct{ e *Enroller }

// Handle runs the enrollment of a Worker that proved its invitation code and
// its key.
func (m codeMode) Handle(ctx context.Context, c *Conn) error { return m.e.handleCode(ctx, c) }

// claimCode serves HubConfig.EnrollCode for one connection: the enroll rate
// limit and the lookup of the code, before any key work, then the claim. root
// is the root key the Hub's hello on this connection carries, current reports
// whether the identity generation of the handshake is still admitted. The
// errors are the only frame the Worker gets: rate_limited, busy,
// pairing_code_invalid for a code that is unknown, revoked, retired, made
// under another root, expired, used up, used by another Worker key or issued
// for another one (a repair code), or client_update_required for the code of
// a pre-registration whose hello does not announce proto.FeatureRegister; a
// code that is refused is left as it is.
func (e *Enroller) claimCode(ctx context.Context, wh transport.WorkerHello, ip netip.Addr, root []byte, current func() bool) (*CodeClaim, error) {
	if e.cfg.Limiter != nil {
		if ok, _ := e.cfg.Limiter.Allow(ratelimit.PolicyEnroll, ip, string(e.cfg.FingerprintFunc())); !ok {
			e.codeRefused(ip, "", "rate limited")
			return nil, proto.NewError(proto.CodeRateLimited, "too many enrollment attempts; retry later")
		}
	}
	if !identity.ValidPairingID(wh.PairingID) {
		e.codeRefused(ip, "", "malformed pairing id")
		return nil, errCodeInvalid()
	}
	if current != nil && !current() {
		e.codeRefused(ip, "", "the Hub identity changed")
		return nil, errCodeIdentityChanged()
	}
	cl := &CodeClaim{e: e, pairingID: wh.PairingID, pub: bytes.Clone(wh.WorkerPub), current: current}
	e.codeMu.Lock()
	if _, held := e.codes[cl.pairingID]; held {
		e.codeMu.Unlock()
		e.codeRefused(ip, "", "another handshake holds the code")
		return nil, errCodeBusy()
	}
	e.codes[cl.pairingID] = cl
	e.codeMu.Unlock()

	row, err := e.cfg.Store.CheckInvitationCode(ctx, cl.pairingID, cl.pub, string(fingerprintOfPub(root)), store.UnixMS(e.now()))
	if err == nil && row.RequestID != "" && !slices.Contains(wh.Features, proto.FeatureRegister) {
		cl.release()
		e.codeRefused(ip, row.ID, "a pre-registration code for a Worker that cannot wait for approval")
		return nil, proto.NewError(proto.CodeClientUpdateRequired,
			"this code registers a machine that a person signed in for in the browser; update this client and use the code again")
	}
	var code identity.PairingCode
	if err == nil {
		code, err = e.cfg.Store.InvitationCodeSecret(ctx, row.ID)
	}
	if err != nil {
		cl.release()
		pe, reason := codeError(err)
		if pe.Code == proto.CodeInternal {
			e.log.Error("worker enroll: cannot read the invitation code", "error", err.Error())
		} else {
			e.codeRefused(ip, row.ID, reason)
		}
		return nil, pe
	}
	cl.codeID, cl.password, cl.countGuesses, cl.requestID = row.ID, code.Password(), row.MaxUses > 1, row.RequestID
	return cl, nil
}

// codeRefused logs a refusal before the handshake. It is not audited: the
// Worker key of the hello is not proven yet and such a refusal costs its
// sender nothing.
func (e *Enroller) codeRefused(ip netip.Addr, codeID, reason string) {
	e.log.Info("worker enroll: invitation code refused before the handshake", "reason", reason, "invitation_id", codeID,
		"client_ip", addrText(ip))
}

// release ends the claim: another handshake may claim the code again. It is
// idempotent.
func (cl *CodeClaim) release() {
	cl.once.Do(func() {
		e := cl.e
		e.codeMu.Lock()
		if e.codes[cl.pairingID] == cl {
			delete(e.codes, cl.pairingID)
		}
		e.codeMu.Unlock()
	})
}

// wipe zeroes the password once the handshake that used it has ended.
func (cl *CodeClaim) wipe() { clear(cl.password) }

// admitted reports whether the identity generation of the claim's handshake
// is still admitted.
func (cl *CodeClaim) admitted() bool { return cl.current == nil || cl.current() }

// handshakeFailed reports a handshake that used the claim's code and did not
// succeed. A wrong confirmation by the Worker retires a code with one use for
// good, so such a code allows one checked guess; on a code with several uses
// (the long form) it is counted, and the [store.MaxCodeWrongGuesses]th wrong
// guess retires the code. The claim ends only after the retirement or the
// count is stored, so that no other handshake checks a guess before it. Any
// other end releases the claim and counts as nothing: the Hub has shown
// nothing a guess can be checked against. When the retirement or the count
// cannot be stored the claim is kept, and the code stays busy until the Hub
// restarts.
func (cl *CodeClaim) handshakeFailed(hsErr error) {
	if !errors.Is(hsErr, transport.ErrPairingConfirm) {
		cl.release()
		return
	}
	e, ctx := cl.e, context.Background()
	var (
		retired = true
		err     error
	)
	if cl.countGuesses {
		retired, err = e.cfg.Store.CountWrongGuess(ctx, cl.codeID, store.UnixMS(e.now()))
	} else {
		err = e.cfg.Store.RetireInvitationCode(ctx, cl.codeID, store.UnixMS(e.now()))
	}
	if err != nil {
		e.log.Error("worker enroll: cannot record a wrong invitation code; it stays busy", "invitation_id", cl.codeID,
			"error", err.Error())
		cl.once.Do(func() {}) // the claim is never released
		return
	}
	cl.release()
	e.record(ctx, audit.Event{Actor: "worker:" + string(fingerprintOfPub(cl.pub)), Action: AuditWorkerEnroll, Target: cl.codeID, Outcome: auditWrongCode})
	if retired {
		e.log.Info("worker enroll: wrong invitation code; the code is retired", "invitation_id", cl.codeID)
	} else {
		e.log.Info("worker enroll: wrong invitation code; the wrong guess is counted", "invitation_id", cl.codeID)
	}
}

// handleCode runs the enrollment of a Worker that proved the invitation code
// and its key, with the three cases of [store.Store.EnrollWithCode]: a removed
// key consumes nothing and gets the signed revoke; a known key gets its row
// back; a new key uses the code and is inserted pending, or approved when the
// invitation says "approve at once" and its creator is an active admin now.
// The code of a pre-registration moves its request to the key instead, and
// the answer is the request's ([Registrations.codeAnswer]). The claim ends
// with the transaction, before the answer. A claim whose identity generation
// is no longer admitted enrolls nothing and is answered with busy, so that
// the Worker tries again on a new connection.
func (e *Enroller) handleCode(ctx context.Context, c *Conn) error {
	cl := c.code
	if cl == nil || cl.e != e {
		return c.Reject(proto.NewError(proto.CodeInternal, ""))
	}
	if e.beforeCodeCommit != nil {
		e.beforeCodeCommit()
	}
	if !cl.admitted() {
		cl.release()
		e.refuse(ctx, c, cl.codeID, errCodeIdentityChanged())
		return nil
	}
	now := e.now()
	pending := e.auditRow(c, now)
	approved := *pending
	approved.ID, approved.Outcome = store.NewID(), auditApproved
	params := store.EnrollCodeParams{
		PairingID: cl.pairingID, Pub: []byte(c.WorkerPub()), Name: cleanWorkerName(c.Worker().Name), WorkerID: store.NewID(),
		Now: store.UnixMS(now), Addr: c.ClientIP().String(), Audit: pending, ApprovedAudit: &approved,
		Clock: func() int64 { return store.UnixMS(e.now()) },
	}
	var regs *Registrations
	if cl.requestID != "" {
		if regs = c.h.registrations(); regs == nil {
			cl.release()
			e.refuse(ctx, c, cl.codeID, proto.NewError(proto.CodeRegistrationDisabled, "Self-registration is not enabled on this Hub. Ask for an invitation code."))
			return nil
		}
		set, err := regs.hubSettings(ctx)
		if err != nil {
			cl.release()
			e.refuse(ctx, c, cl.codeID, proto.NewError(proto.CodeInternal, ""))
			return fmt.Errorf("enroll with a pre-registration code: read the settings: %w", err)
		}
		facts := CleanFacts(c.Worker().WorkerFacts)
		params.OS, params.Arch = facts.OS, facts.Arch
		params.RequestDeadline, params.PendingDeadline = set.PendingDeadline(params.Now), set.PendingDeadline
		params.RequestAudit = &store.AuditRow{ID: store.NewID(), TS: params.Now, Actor: "worker:" + c.fingerprint(),
			Action: AuditRegistrationRequest, Outcome: store.RegistrationAwaitingApproval}
		params.ExpireAudit = expireAudit(params.Now)
	}
	res, err := e.cfg.Store.EnrollWithCode(context.WithoutCancel(ctx), params)
	cl.release()
	switch {
	case err == nil:
	case errors.Is(err, store.ErrWorkerTombstoned):
		return c.revokeKey(ctx)
	default:
		pe, reason := codeError(err)
		e.refuse(ctx, c, res.InvitationID, pe)
		if pe.Code == proto.CodeInternal {
			return fmt.Errorf("enroll with an invitation code: %w", err)
		}
		e.log.Info("worker enroll: invitation code refused", "reason", reason, "invitation_id", res.InvitationID)
		return nil
	}
	if res.Registration != nil && regs != nil {
		return regs.codeAnswer(ctx, c, *res.Registration, !res.Existing, res.InvitationID)
	}
	switch {
	case res.Existing:
		e.log.Info("worker enroll: known key enrolled again with an invitation code", "worker_id", res.Worker.ID,
			"invitation_id", res.InvitationID, "client_ip", c.ClientIP().String())
	case res.Worker.Pending:
		e.log.Info("worker enrolled with an invitation code; it is pending until its owner or an admin approves it",
			"worker_id", res.Worker.ID, "name", res.Worker.Name, "owner", res.Worker.OwnerID, "invitation_id", res.InvitationID,
			"client_ip", c.ClientIP().String())
	default:
		e.log.Info("worker enrolled with an invitation code and approved at once by the invitation", "worker_id", res.Worker.ID,
			"name", res.Worker.Name, "owner", res.Worker.OwnerID, "invitation_id", res.InvitationID, "client_ip", c.ClientIP().String())
	}
	return c.Welcome(ctx, res.Worker)
}

// record writes an audit event; a failure is logged.
func (e *Enroller) record(ctx context.Context, ev audit.Event) {
	if e.cfg.Auditor == nil {
		return
	}
	if err := e.cfg.Auditor.Record(context.WithoutCancel(ctx), ev); err != nil {
		e.log.Warn("worker enroll: cannot audit", "action", ev.Action, "error", err.Error())
	}
}

// codeError maps a store error of an invitation code to the error the Worker
// gets and to the reason the Hub logs.
func codeError(err error) (*proto.Error, string) {
	switch {
	case errors.Is(err, store.ErrInvitationNotFound):
		return errCodeInvalid(), "unknown code"
	case errors.Is(err, store.ErrInvitationRevoked):
		return errCodeInvalid(), "revoked, or its creator is no longer active"
	case errors.Is(err, store.ErrInvitationCodeRetired):
		return errCodeInvalid(), "retired"
	case errors.Is(err, store.ErrRootChanged):
		return errCodeInvalid(), "made under another Hub root"
	case errors.Is(err, store.ErrInvitationExhausted):
		return errCodeInvalid(), "used up, or used by another Worker key"
	case errors.Is(err, store.ErrInvitationCodeBound):
		return errCodeInvalid(), "a repair code for another Worker key"
	case errors.Is(err, store.ErrInvitationCodeErased):
		return errCodeInvalid(), "no longer stored"
	case errors.Is(err, store.ErrInvitationExpired):
		return errCodeExpired(), "expired"
	case errors.Is(err, store.ErrRegistrationNotOpen):
		return errCodeExpired(), "its pre-registration no longer waits for a device"
	case errors.Is(err, store.ErrKeyHasOtherRequest):
		return proto.NewError(proto.CodeConflict, "this machine already waits for approval of another registration request; "+
			"the invitation code was not used. Wait for that request to be approved or rejected, or run minion worker reset "+
			"and use the code again"), "the Worker key has another open request"
	}
	return proto.NewError(proto.CodeInternal, ""), "internal"
}

// errCodeInvalid is the "code invalid" answer: the Worker stops and asks for a
// new code.
func errCodeInvalid() *proto.Error {
	return proto.NewError(proto.CodePairingCodeInvalid, "the invitation code is not valid; ask for a new code")
}

// errCodeExpired is "code invalid" with the reason token expired, which a
// Worker reads also from a Hub it cannot trust yet (transport.PeerReason).
func errCodeExpired() *proto.Error {
	e := proto.NewError(proto.CodePairingCodeInvalid, "the invitation code has expired; ask for a new code")
	e.Details = json.RawMessage(`{"reason":"expired"}`)
	return e
}

// errCodeBusy answers a second handshake on a code whose exchange runs: the
// Worker tries again after a short pause.
func errCodeBusy() *proto.Error {
	return proto.NewError(proto.CodeBusy, "another enrollment with this invitation code is in progress; try again in a moment")
}

// errCodeIdentityChanged answers a handshake whose identity generation is no
// longer admitted: like busy, the Worker tries again on a new connection.
func errCodeIdentityChanged() *proto.Error {
	return proto.NewError(proto.CodeBusy, "the Hub identity changed during the enrollment; try again in a moment")
}
