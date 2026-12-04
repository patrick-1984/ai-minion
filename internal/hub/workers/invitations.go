package workers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Audit vocabulary of invitation keys and enrollment (AD-20). No event holds a
// key, a secret or any part of one; the target is an invitation or Worker id.
const (
	AuditInvitationCreate = "invitation.create"
	AuditInvitationRevoke = "invitation.revoke"
	AuditWorkerEnroll     = "worker.enroll"

	auditSuccess = "success"
	// auditPending is the outcome of an enrollment: the Worker exists but
	// waits for approval.
	auditPending = "pending"
)

// InvitationCaller is who creates, lists or revokes invitation keys. The
// handler fills it from the authenticated request.
type InvitationCaller struct {
	// UserID is the user whose space the call is in: the session user, the
	// key owner or, for act-as, the target user. It becomes the creator and
	// so the owner of the Workers the key enrolls.
	UserID string
	// Actor and ActingAs are the audit identities (the admin who acts as
	// UserID, when ActingAs is set).
	Actor    string
	ActingAs string
	// Admin tells whether the caller holds the admin permission over every
	// user. The handler decides it with the authorizer; the service never
	// reads roles itself.
	Admin bool
	// Manages, when set and Admin is false, tells whether the caller may
	// manage the keys of the given creator. It serves callers whose reach is
	// limited (an admin's API key scoped to some users): they see and revoke
	// only the keys of creators they can manage. Nil means no reach beyond
	// the caller's own keys.
	Manages func(ctx context.Context, creatorID string) (bool, error)
}

// may reports whether the caller may act on a key made by creator: their own,
// or one of a creator they manage.
func (c InvitationCaller) may(ctx context.Context, creator string) (bool, error) {
	switch {
	case creator == c.UserID || c.Admin:
		return true, nil
	case c.Manages != nil:
		return c.Manages(ctx, creator)
	}
	return false, nil
}

func (c InvitationCaller) validate() error {
	if c.UserID == "" || c.Actor == "" {
		return proto.NewError(proto.CodeForbidden, "not allowed")
	}
	return nil
}

// InvitationStore is the part of the invitation tables the service needs;
// *store.Store implements it.
type InvitationStore interface {
	InsertInvitation(ctx context.Context, r store.InvitationRow) error
	InvitationByID(ctx context.Context, id string) (store.InvitationRow, error)
	ListInvitationsWithInfra(ctx context.Context, creatorID string, withInfra bool) ([]store.InvitationRow, error)
	RevokeInvitation(ctx context.Context, id string, nowMS int64) error

	InsertInvitationCode(ctx context.Context, r store.InvitationCodeRow, code identity.PairingCode) error
	InvitationCodeByID(ctx context.Context, id string) (store.InvitationCodeRow, error)
	ListInvitationCodes(ctx context.Context, creatorID string) ([]store.InvitationCodeRow, error)
	RevokeInvitationCode(ctx context.Context, id string, nowMS int64) error
	EraseSpentInvitationCodes(ctx context.Context, nowMS int64) (int64, error)
	InvitationCodeSecret(ctx context.Context, id string) (identity.PairingCode, error)
	InsertRepairInvitationCode(ctx context.Context, r store.InvitationCodeRow, code identity.PairingCode, workerID string) error
	WorkerByID(ctx context.Context, id string) (store.WorkerRow, error)
}

var _ InvitationStore = (*store.Store)(nil)

// InvitationsConfig configures [NewInvitations]. Store and HubFingerprint are
// required.
type InvitationsConfig struct {
	Store InvitationStore
	// HubFingerprint is the Hub identity fingerprint that every key carries
	// (AD-5, AD-7), so that a Worker verifies the Hub before sending the
	// secret.
	HubFingerprint identity.Fingerprint
	// FingerprintFunc, when set, supplies the ROOT fingerprint at the time of
	// each call and replaces HubFingerprint: the root can appear after start
	// (the passphrase is set) and change (master-key rotation).
	FingerprintFunc func() identity.Fingerprint
	// RootFunc, when set, replaces both: it returns the root a new key may
	// name (the serving root), or an error that refuses the creation (for
	// example a conflict while a root change is not confirmed). An empty
	// fingerprint means the Hub has no root yet.
	RootFunc func(ctx context.Context) (identity.Fingerprint, error)
	// Auditor records creation and revocation; nil disables it.
	Auditor Auditor
	// Online, when set, keeps a Worker from coming online while a repair code
	// is issued for it ([Invitations.ReissueEnrollment]); without it the
	// repair is refused.
	Online OfflineGate
	// Now is the clock; nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

// Invitations creates, lists and revokes invitation keys (AD-7, R91) and
// invitation codes (epic E1). It holds no secret: a key leaves
// [Invitations.Create] once and only its SHA-256 is kept; a code leaves
// [Invitations.CreateCode] once and is kept sealed with the data key while it
// can be redeemed.
type Invitations struct {
	st     InvitationStore
	root   func(ctx context.Context) (identity.Fingerprint, error)
	audit  Auditor
	online OfflineGate
	now    func() time.Time
	log    *slog.Logger
	// codesOn is the build switch of epic E1 (proto.EnrollCodeEnabled); a
	// test turns it on. While it is on, [Invitations.Create] makes one-time
	// keys only.
	codesOn bool
}

// NewInvitations validates cfg and returns the service.
func NewInvitations(cfg InvitationsConfig) (*Invitations, error) {
	if cfg.Store == nil {
		return nil, errors.New("workers: the invitation service needs a store")
	}
	root := cfg.RootFunc
	if root == nil {
		fpr := cfg.FingerprintFunc
		if fpr == nil {
			f, err := identity.ParseFingerprint(string(cfg.HubFingerprint))
			if err != nil {
				return nil, errors.New("workers: the invitation service needs the Hub fingerprint")
			}
			fpr = func() identity.Fingerprint { return f }
		}
		root = func(context.Context) (identity.Fingerprint, error) { return fpr(), nil }
	}
	s := &Invitations{st: cfg.Store, root: root, audit: cfg.Auditor, online: cfg.Online, now: cfg.Now, log: cfg.Logger,
		codesOn: proto.EnrollCodeEnabled}
	if s.now == nil {
		s.now = time.Now
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	return s, nil
}

// Create makes a new invitation key owned by the caller. kind=infrastructure
// needs an admin (forbidden otherwise). The returned Key is the only time the
// secret is available. Once the build switch of epic E1 is on it makes
// one-time keys only: the Hub page makes them for small devices that cannot
// use codes (Q1), and a reusable key is refused.
func (s *Invitations) Create(ctx context.Context, caller InvitationCaller, a ops.InvitationCreateArgs) (ops.InvitationCreateResult, error) {
	if err := caller.validate(); err != nil {
		return ops.InvitationCreateResult{}, err
	}
	if err := a.Validate(); err != nil {
		return ops.InvitationCreateResult{}, proto.NewError(proto.CodeInvalidArgument, err.Error())
	}
	if s.codesOn && a.Mode != ops.InvitationOneTime {
		return ops.InvitationCreateResult{}, proto.NewError(proto.CodeInvalidArgument,
			"mode: only a one-time key for a small device can be made; invite a Worker with an invitation code")
	}
	kind := a.EffectiveKind()
	if kind == ops.KindInfrastructure && !caller.Admin {
		return ops.InvitationCreateResult{}, proto.NewError(proto.CodeForbidden, "only an admin can create an infrastructure invitation key")
	}
	maxUses, err := invitationCaps(caller, a)
	if err != nil {
		return ops.InvitationCreateResult{}, err
	}
	// The key is bound to the root fingerprint read here, and the insert is
	// conditional on that fingerprint still being the stored root (one
	// transaction). A rotation in between makes the insert refuse; the key is
	// then made again for the new root, once, and a second change is a conflict.
	var (
		key identity.InviteKey
		row store.InvitationRow
	)
	for attempt := 0; ; attempt++ {
		root, err := s.root(ctx)
		if err != nil {
			return ops.InvitationCreateResult{}, err
		}
		fpr, err := identity.ParseFingerprint(string(root))
		if err != nil {
			return ops.InvitationCreateResult{}, proto.NewError(proto.CodeConflict, "the Hub has no identity yet: set the Hub passphrase first")
		}
		key, err = identity.NewInviteKey(fpr)
		if err != nil {
			return ops.InvitationCreateResult{}, fmt.Errorf("workers: create invitation key: %w", err)
		}
		hash := key.SecretHash()
		now := s.now()
		row = store.InvitationRow{
			ID: store.NewID(), SecretHash: hash[:], Name: a.Name, Mode: a.Mode, Kind: kind, TTL: a.TTL,
			CreatorID: caller.UserID, CreatedAt: store.UnixMS(now), WorkerName: a.WorkerName,
		}
		if d, _ := ops.InvitationTTLDuration(a.TTL); d > 0 {
			row.ExpiresAt = store.UnixMS(now.Add(d))
		}
		row.MaxUses = maxUses
		err = s.insert(ctx, row, fpr.String())
		if err == nil {
			break
		}
		if !errors.Is(err, store.ErrRootChanged) {
			return ops.InvitationCreateResult{}, err
		}
		if attempt >= 1 {
			return ops.InvitationCreateResult{}, proto.NewError(proto.CodeConflict, "the Hub identity changed while the key was created; try again")
		}
	}
	s.record(ctx, caller, AuditInvitationCreate, row.ID, auditSuccess)
	res := ops.InvitationCreateResult{
		ID: row.ID, Key: key.String(), Name: row.Name, WorkerName: row.WorkerName, Mode: row.Mode, Kind: row.Kind, TTL: row.TTL, MaxUses: maxUsesPtr(row.MaxUses),
		CreatedAt: ops.Timestamp(store.FromUnixMS(row.CreatedAt)),
	}
	res.ExpiresAt = optTimestamp(row.ExpiresAt)
	return res, nil
}

// insert stores row, conditional on rootFingerprint being the current root when
// the store can check it in the same transaction.
func (s *Invitations) insert(ctx context.Context, row store.InvitationRow, rootFingerprint string) error {
	if c, ok := s.st.(interface {
		InsertInvitationForRoot(ctx context.Context, r store.InvitationRow, rootFingerprint string) error
	}); ok {
		return c.InsertInvitationForRoot(ctx, row, rootFingerprint)
	}
	return s.st.InsertInvitation(ctx, row)
}

// List returns the caller's invitation keys, newest first. all=true lists the
// keys of every user and needs an admin (forbidden otherwise).
func (s *Invitations) List(ctx context.Context, caller InvitationCaller, all bool) (ops.InvitationListResult, error) {
	if err := caller.validate(); err != nil {
		return ops.InvitationListResult{}, err
	}
	creator := caller.UserID
	if all {
		if !caller.Admin && caller.Manages == nil {
			return ops.InvitationListResult{}, proto.NewError(proto.CodeForbidden, "only an admin can list every user's invitation keys")
		}
		creator = ""
	}
	// The row of the Hub-wide key file belongs to no user; an admin sees it in
	// both views, so that it can be checked and revoked like any other key.
	rows, err := s.st.ListInvitationsWithInfra(ctx, creator, caller.Admin)
	if err != nil {
		return ops.InvitationListResult{}, err
	}
	nowMS := store.UnixMS(s.now())
	out := ops.InvitationListResult{Invitations: make([]ops.InvitationInfo, 0, len(rows))}
	reach := map[string]bool{}
	for _, r := range rows {
		if all && !caller.Admin {
			ok, seen := reach[r.CreatorID]
			if !seen {
				if ok, err = caller.may(ctx, r.CreatorID); err != nil {
					return ops.InvitationListResult{}, err
				}
				reach[r.CreatorID] = ok
			}
			if !ok {
				continue
			}
		}
		out.Invitations = append(out.Invitations, invitationInfo(r, nowMS))
	}
	return out, nil
}

// Revoke revokes an invitation key of the caller (or any key, for an admin).
// A key that does not exist or belongs to someone else is not_found, so that
// ids leak nothing. Revoking twice succeeds. Workers that enrolled with the
// key are unaffected.
func (s *Invitations) Revoke(ctx context.Context, caller InvitationCaller, id string) error {
	if err := caller.validate(); err != nil {
		return err
	}
	notFound := proto.NewError(proto.CodeNotFound, "invitation key not found")
	row, err := s.st.InvitationByID(ctx, id)
	switch {
	case errors.Is(err, store.ErrInvitationNotFound):
		return notFound
	case err != nil:
		return err
	}
	// Authorise against the creator of the key, not the caller's own space:
	// a scoped admin key must not reach keys of users outside its scope.
	if ok, err := caller.may(ctx, row.CreatorID); err != nil {
		return err
	} else if !ok {
		return notFound
	}
	if err := s.st.RevokeInvitation(ctx, id, store.UnixMS(s.now())); err != nil {
		if errors.Is(err, store.ErrInvitationNotFound) {
			return notFound
		}
		return err
	}
	s.record(ctx, caller, AuditInvitationRevoke, id, auditSuccess)
	return nil
}

func (s *Invitations) record(ctx context.Context, c InvitationCaller, action, target, outcome string) {
	s.recordDetail(ctx, c, action, target, outcome, "")
}

// recordDetail is record with a detail (see audit.ValidDetail).
func (s *Invitations) recordDetail(ctx context.Context, c InvitationCaller, action, target, outcome, detail string) {
	if s.audit == nil {
		return
	}
	ev := audit.Event{Actor: c.Actor, ActingAs: c.ActingAs, Action: action, Target: target, Outcome: outcome, Detail: detail}
	if err := s.audit.Record(context.WithoutCancel(ctx), ev); err != nil {
		s.log.Error("invitation audit write failed", "action", action, "error", err.Error())
	}
}

func invitationInfo(r store.InvitationRow, nowMS int64) ops.InvitationInfo {
	info := ops.InvitationInfo{
		ID: r.ID, Name: r.Name, WorkerName: r.WorkerName, Mode: r.Mode, Kind: r.Kind, TTL: r.TTL, CreatorID: r.CreatorID,
		CreatedAt: ops.Timestamp(store.FromUnixMS(r.CreatedAt)), ExpiresAt: optTimestamp(r.ExpiresAt),
		Uses: r.Uses, Revoked: r.Revoked, RevokedAt: optTimestamp(r.RevokedAt), Notice: r.Notice,
	}
	if r.Source == store.InvitationSourceInfraFile {
		info.Source = r.Source
	}
	if r.MaxUses != 0 {
		m := r.MaxUses
		info.MaxUses = &m
	}
	switch {
	case r.Revoked:
		info.Status = ops.InvitationRevoked
	case r.MaxUses != 0 && r.Uses >= r.MaxUses:
		// A key that was used up stays "exhausted" after its time ran out:
		// it did its job and did not lapse unused.
		info.Status = ops.InvitationExhausted
	case r.ExpiresAt != 0 && r.ExpiresAt <= nowMS:
		info.Status = ops.InvitationExpired
	default:
		info.Status = ops.InvitationActive
	}
	return info
}

// optTimestamp converts unix milliseconds to a timestamp, nil for 0.
func optTimestamp(ms int64) *ops.Timestamp {
	if ms == 0 {
		return nil
	}
	t := ops.Timestamp(store.FromUnixMS(ms))
	return &t
}

func maxUsesPtr(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

// invitationCaps applies the creation caps of F-02 and returns the max_uses of
// the new key (0 for none). An admin is not capped. A non-admin cannot create a
// key that is valid longer than a week or a reusable key without a use limit
// (the default is ten uses, the most is one hundred). The messages say what is
// allowed, so the web page, the API and the CLI show the same text.
func invitationCaps(caller InvitationCaller, a ops.InvitationCreateArgs) (int, error) {
	bad := func(msg string) error { return proto.NewError(proto.CodeInvalidArgument, msg) }
	if !caller.Admin {
		if d, _ := ops.InvitationTTLDuration(a.TTL); d == 0 || d > mustTTL(ops.NonAdminMaxInvitationTTL) {
			return 0, bad("ttl: only an admin can create a key that is valid longer than 1 week; choose 1h, 4h, 8h, 24h or 1w")
		}
	}
	switch {
	case a.Mode == ops.InvitationOneTime:
		return 1, nil
	case caller.Admin:
		return a.MaxUses, nil
	case a.MaxUses == 0:
		return ops.DefaultReusableMaxUses, nil
	case a.MaxUses > ops.MaxReusableUsesNonAdmin:
		return 0, bad(fmt.Sprintf("max_uses: a reusable key allows at most %d enrollments unless you are an admin", ops.MaxReusableUsesNonAdmin))
	}
	return a.MaxUses, nil
}

func mustTTL(label string) time.Duration {
	d, _ := ops.InvitationTTLDuration(label)
	return d
}

// Invitation codes (epic E1). A code MN-XXXX-XXXX from the pairing code
// generator enrolls one Worker, a code MN-XXXX-XXXX-XXXX in the long form up
// to its number of uses (Q2): its first four characters are the public
// pairing id a Worker names when it enrolls, the whole code is the password
// of the code exchange. The validity is chosen per invitation (decision D10),
// an admin may make an invitation that approves its Worker at once (P15) and
// one for shared infrastructure Workers (Q2). The enrollment itself is
// [store.Store.EnrollWithCode].

const (
	// DefaultCodeValidity is the validity of a code when none is chosen.
	DefaultCodeValidity = time.Hour
	// NonAdminMaxCodeValidity is the longest validity a non-admin may
	// choose, the limit of the invitation keys (ops.NonAdminMaxInvitationTTL).
	// An admin may choose any validity, and unlimited.
	NonAdminMaxCodeValidity = 7 * 24 * time.Hour
	// codeAttempts bounds the search for a pairing id that no code has.
	codeAttempts = 16
)

// States of an invitation code in a list. A code that was revoked is revoked
// whatever else happened to it; a code whose every use is taken is used, also
// after it expired or was retired.
const (
	CodeActive  = "active"
	CodeUsed    = "used"
	CodeExpired = "expired"
	CodeRevoked = "revoked"
	CodeRetired = "retired"
)

// CodeCreateArgs are the choices of a new invitation code.
type CodeCreateArgs struct {
	// Label names the invitation in the list; optional.
	Label string
	// WorkerName is the name the enrolled Worker gets, whatever name it
	// announces; optional. It follows the rules of a Worker name.
	WorkerName string
	// Validity is how long the code can be redeemed after its creation; 0
	// means [DefaultCodeValidity]. A non-admin may choose at most
	// [NonAdminMaxCodeValidity].
	Validity time.Duration
	// Unlimited makes a code without expiry (admins only); Validity is 0
	// then.
	Unlimited bool
	// ApproveAtOnce inserts the enrolled Worker approved instead of pending
	// (admins only). It takes effect only while the creator is an active
	// admin when the code is redeemed.
	ApproveAtOnce bool
	// Kind is the kind of the Workers the code enrolls: ops.KindPrivate (the
	// default when empty) or ops.KindInfrastructure (admins only).
	Kind string
	// MaxUses is the number of Workers the code enrolls; 0 means 1. A
	// non-admin may choose at most ops.MaxReusableUsesNonAdmin, an admin at
	// most ops.MaxInvitationUses. A code with more than one use is made in
	// the long form.
	MaxUses int
}

// CodeCreated is a new invitation code. Code is available here once; the
// service never returns it again.
type CodeCreated struct {
	ID         string
	PairingID  string
	Code       identity.PairingCode
	Label      string
	WorkerName string
	CreatedAt  time.Time
	// ExpiresAt is the end of the validity; the zero time for an unlimited
	// code.
	ExpiresAt     time.Time
	ApproveAtOnce bool
	Kind          string
	MaxUses       int
}

// CodeInfo describes one invitation code. It never carries the code.
type CodeInfo struct {
	ID         string
	PairingID  string
	Label      string
	WorkerName string
	CreatorID  string
	// State is CodeActive, CodeUsed, CodeExpired, CodeRevoked or CodeRetired.
	State     string
	CreatedAt time.Time
	// ExpiresAt is the end of the validity; the zero time for an unlimited
	// code.
	ExpiresAt     time.Time
	ApproveAtOnce bool
	// Kind is the kind of the Workers the code enrolls; MaxUses is their
	// number and Uses the number it enrolled.
	Kind    string
	MaxUses int
	Uses    int
	// UsedByWorkerID is the Worker that used a code with one use; empty
	// while unused and for a code with several uses.
	UsedByWorkerID string
}

// CreateCode makes a new invitation code owned by the caller. The validity,
// "approve at once", the kind and the number of uses follow the caps of
// [codeCaps]; a code with more than one use is made in the long form. The
// code is bound to the Hub root read here, and the insert is conditional on
// that root still being the stored one; a rotation in between makes it
// refuse, and the code is then made again for the new root, once. The audit
// event holds the id of the invitation, never the code.
func (s *Invitations) CreateCode(ctx context.Context, caller InvitationCaller, a CodeCreateArgs) (CodeCreated, error) {
	if err := caller.validate(); err != nil {
		return CodeCreated{}, err
	}
	a, err := codeCaps(caller, a)
	if err != nil {
		return CodeCreated{}, err
	}
	tmpl := store.InvitationCodeRow{
		CreatorID: caller.UserID, Label: a.Label, WorkerName: a.WorkerName, ApproveAtOnce: a.ApproveAtOnce,
		Kind: a.Kind, MaxUses: a.MaxUses,
	}
	validity := a.Validity
	if a.Unlimited {
		validity = 0
	}
	row, code, err := s.makeCode(ctx, tmpl, validity, s.st.InsertInvitationCode)
	if err != nil {
		return CodeCreated{}, err
	}
	s.record(ctx, caller, AuditInvitationCreate, row.ID, auditSuccess)
	return codeCreated(row, code), nil
}

// makeCode makes a new code from the template tmpl (creator, label, Worker
// name, "approve at once", kind, number of uses) with the given validity (0:
// unlimited) and stores it with insert. A code with more than one use has the
// long form. The code is bound to the Hub root read here, and the insert is
// conditional on that root still being the stored one; a rotation in between
// makes it refuse, and the code is then made again for the new root, once. A
// pairing id that another code has is made again.
func (s *Invitations) makeCode(ctx context.Context, tmpl store.InvitationCodeRow, validity time.Duration,
	insert func(ctx context.Context, r store.InvitationCodeRow, code identity.PairingCode) error,
) (store.InvitationCodeRow, identity.PairingCode, error) {
	for rootChanges, taken := 0, 0; ; {
		root, err := s.root(ctx)
		if err != nil {
			return store.InvitationCodeRow{}, identity.PairingCode{}, err
		}
		fpr, err := identity.ParseFingerprint(string(root))
		if err != nil {
			return store.InvitationCodeRow{}, identity.PairingCode{}, proto.NewError(proto.CodeConflict, "the Hub has no identity yet: set the Hub passphrase first")
		}
		code := identity.NewPairingCode()
		if tmpl.MaxUses > 1 {
			code = identity.NewLongPairingCode()
		}
		now := s.now()
		row := tmpl
		row.ID, row.PairingID, row.RootID, row.CreatedAt = store.NewID(), code.PairingID(), fpr.String(), store.UnixMS(now)
		if validity > 0 {
			row.ExpiresAt = store.UnixMS(now.Add(validity))
		}
		err = insert(ctx, row, code)
		if err == nil {
			return row, code, nil
		}
		switch {
		case errors.Is(err, store.ErrInvitationPairingIDTaken) && taken < codeAttempts-1:
			taken++
		case errors.Is(err, store.ErrRootChanged) && rootChanges < 1:
			rootChanges++
		case errors.Is(err, store.ErrRootChanged):
			return store.InvitationCodeRow{}, identity.PairingCode{}, proto.NewError(proto.CodeConflict, "the Hub identity changed while the code was created; try again")
		default:
			return store.InvitationCodeRow{}, identity.PairingCode{}, fmt.Errorf("workers: create invitation code: %w", err)
		}
	}
}

// codeCreated is the answer of a new code.
func codeCreated(row store.InvitationCodeRow, code identity.PairingCode) CodeCreated {
	out := CodeCreated{
		ID: row.ID, PairingID: row.PairingID, Code: code, Label: row.Label, WorkerName: row.WorkerName,
		CreatedAt: store.FromUnixMS(row.CreatedAt), ApproveAtOnce: row.ApproveAtOnce, Kind: row.Kind, MaxUses: row.MaxUses,
	}
	if row.ExpiresAt != 0 {
		out.ExpiresAt = store.FromUnixMS(row.ExpiresAt)
	}
	return out
}

// ListCodes returns the caller's invitation codes, newest first. all=true
// lists the codes of every user and needs an admin, or a caller that manages
// some users, who sees the codes of those (forbidden otherwise).
func (s *Invitations) ListCodes(ctx context.Context, caller InvitationCaller, all bool) ([]CodeInfo, error) {
	if err := caller.validate(); err != nil {
		return nil, err
	}
	creator := caller.UserID
	if all {
		if !caller.Admin && caller.Manages == nil {
			return nil, proto.NewError(proto.CodeForbidden, "only an admin can list every user's invitations")
		}
		creator = ""
	}
	rows, err := s.st.ListInvitationCodes(ctx, creator)
	if err != nil {
		return nil, err
	}
	nowMS := store.UnixMS(s.now())
	out := make([]CodeInfo, 0, len(rows))
	reach := map[string]bool{}
	for _, r := range rows {
		if all && !caller.Admin {
			ok, seen := reach[r.CreatorID]
			if !seen {
				if ok, err = caller.may(ctx, r.CreatorID); err != nil {
					return nil, err
				}
				reach[r.CreatorID] = ok
			}
			if !ok {
				continue
			}
		}
		out = append(out, codeInfo(r, nowMS))
	}
	return out, nil
}

// RevokeCode revokes an invitation code of the caller (or of a creator the
// caller manages, or any code for an admin) and erases its sealed value. A
// code that does not exist or belongs to someone else is not_found, so that
// ids leak nothing. Revoking twice succeeds. A Worker the code enrolled is
// not affected.
func (s *Invitations) RevokeCode(ctx context.Context, caller InvitationCaller, id string) error {
	if err := caller.validate(); err != nil {
		return err
	}
	notFound := proto.NewError(proto.CodeNotFound, "invitation not found")
	row, err := s.st.InvitationCodeByID(ctx, id)
	switch {
	case errors.Is(err, store.ErrInvitationNotFound):
		return notFound
	case err != nil:
		return err
	}
	if ok, err := caller.may(ctx, row.CreatorID); err != nil {
		return err
	} else if !ok {
		return notFound
	}
	if err := s.st.RevokeInvitationCode(ctx, id, store.UnixMS(s.now())); err != nil {
		if errors.Is(err, store.ErrInvitationNotFound) {
			return notFound
		}
		return err
	}
	s.record(ctx, caller, AuditInvitationRevoke, id, auditSuccess)
	return nil
}

// EraseSpentCodes erases the sealed value of every code that can no longer
// be redeemed: revoked, retired, expired, or used [store.CodeCommitLife] ago.
// It returns how many it erased.
func (s *Invitations) EraseSpentCodes(ctx context.Context) (int64, error) {
	return s.st.EraseSpentInvitationCodes(ctx, store.UnixMS(s.now()))
}

// codeCaps checks the arguments of a new code and applies the caps by role:
// a non-admin may choose a validity of at most [NonAdminMaxCodeValidity] and
// no unlimited one, at most ops.MaxReusableUsesNonAdmin uses and only the
// kind private, and may not set ApproveAtOnce; an admin at most
// ops.MaxInvitationUses uses. It returns the arguments with the defaults
// applied: the validity (the default when none was chosen), the kind and the
// number of uses. The messages say what is allowed, so every caller shows the
// same text.
func codeCaps(caller InvitationCaller, a CodeCreateArgs) (CodeCreateArgs, error) {
	bad := func(msg string) (CodeCreateArgs, error) {
		return CodeCreateArgs{}, proto.NewError(proto.CodeInvalidArgument, msg)
	}
	switch {
	case !validCodeLabel(a.Label):
		return bad(fmt.Sprintf("label: must be valid UTF-8 of at most %d characters without control characters", ops.MaxInvitationNameLen))
	case a.WorkerName != "" && !ops.ValidWorkerName(a.WorkerName):
		return bad(fmt.Sprintf("worker_name: must be 1 to %d bytes without ':', whitespace or control characters", ops.MaxWorkerNameLen))
	case a.Validity < 0:
		return bad("validity: must be positive")
	case a.Unlimited && a.Validity != 0:
		return bad("validity: a code is valid for a time or unlimited, not both")
	case a.Kind != "" && a.Kind != ops.KindPrivate && a.Kind != ops.KindInfrastructure:
		return bad(fmt.Sprintf("kind: must be %s or %s", ops.KindPrivate, ops.KindInfrastructure))
	case a.MaxUses < 0 || a.MaxUses > ops.MaxInvitationUses:
		return bad(fmt.Sprintf("max_uses: must be between 1 and %d", ops.MaxInvitationUses))
	}
	if a.Validity == 0 {
		a.Validity = DefaultCodeValidity
	}
	if a.Kind == "" {
		a.Kind = ops.KindPrivate
	}
	if a.MaxUses == 0 {
		a.MaxUses = 1
	}
	if !caller.Admin && (a.Unlimited || a.Validity > NonAdminMaxCodeValidity) {
		return bad("validity: only an admin can create a code that is valid longer than 1 week or without expiry")
	}
	if !caller.Admin && a.MaxUses > ops.MaxReusableUsesNonAdmin {
		return bad(fmt.Sprintf("max_uses: only an admin can create a code for more than %d Workers", ops.MaxReusableUsesNonAdmin))
	}
	if a.ApproveAtOnce && !caller.Admin {
		return CodeCreateArgs{}, proto.NewError(proto.CodeForbidden, "only an admin can create an invitation that approves the Worker at once")
	}
	if a.Kind == ops.KindInfrastructure && !caller.Admin {
		return CodeCreateArgs{}, proto.NewError(proto.CodeForbidden, "only an admin can create an invitation for infrastructure Workers")
	}
	return a, nil
}

// validCodeLabel applies the rules of an invitation name: valid UTF-8, at
// most ops.MaxInvitationNameLen characters, no control characters.
func validCodeLabel(s string) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > ops.MaxInvitationNameLen {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func codeInfo(r store.InvitationCodeRow, nowMS int64) CodeInfo {
	info := CodeInfo{
		ID: r.ID, PairingID: r.PairingID, Label: r.Label, WorkerName: r.WorkerName, CreatorID: r.CreatorID,
		CreatedAt: store.FromUnixMS(r.CreatedAt), ApproveAtOnce: r.ApproveAtOnce, UsedByWorkerID: r.UsedByWorkerID,
		Kind: r.Kind, MaxUses: r.MaxUses, Uses: r.Uses,
	}
	if r.ExpiresAt != 0 {
		info.ExpiresAt = store.FromUnixMS(r.ExpiresAt)
	}
	switch {
	case r.RevokedAt != 0:
		info.State = CodeRevoked
	case r.UsedAt != 0 && r.Uses >= r.MaxUses:
		info.State = CodeUsed
	case r.RetiredAt != 0:
		info.State = CodeRetired
	case r.ExpiresAt != 0 && r.ExpiresAt <= nowMS:
		info.State = CodeExpired
	default:
		info.State = CodeActive
	}
	return info
}
