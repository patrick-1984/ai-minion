package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/identity"
)

// Registration requests and registration domains (epic E2, migration 0047).
// A request is stored only after a sign-in that may register a Worker; it
// waits for approval until its deadline. Approve, reject and expiry are
// conditional changes of its state, so of two decisions that race exactly
// one takes effect. Only the workers domain package writes the requests.

// States of a registration request.
const (
	// RegistrationAwaitingDevice: made in the browser first; no machine has
	// used its code yet, so it has no Worker key.
	RegistrationAwaitingDevice = "awaiting_device"
	// RegistrationAwaitingApproval: the request waits for an approver.
	RegistrationAwaitingApproval = "awaiting_approval"
	// RegistrationApproved, RegistrationRejected and RegistrationExpired are
	// the closed states.
	RegistrationApproved = "approved"
	RegistrationRejected = "rejected"
	RegistrationExpired  = "expired"
)

// Origins of a registration request.
const (
	// RegistrationOriginClient: the machine asked first (flow 4.2).
	RegistrationOriginClient = "client"
	// RegistrationOriginBrowser: the person signed in in the browser first
	// (flow 4.3).
	RegistrationOriginBrowser = "browser"
)

// Sign-in methods of a registration request.
const (
	// RegistrationSignInDevice: the provider's device sign-in, run by the Hub.
	RegistrationSignInDevice = "device"
	// RegistrationSignInPage: the sign-in on a Hub page.
	RegistrationSignInPage = "page"
)

// RegistrationNonceSize is the size of the public request nonce in bytes.
const RegistrationNonceSize = 32

// Errors of the registration requests. Callers match them with errors.Is.
// An insert under a root that is no longer the recorded one returns
// ErrRootChanged.
var (
	// ErrRegistrationNotFound: no request has this id or Worker key.
	ErrRegistrationNotFound = errors.New("store: registration request not found")
	// ErrRegistrationKeyOpen: the Worker key has a request that still waits
	// for approval.
	ErrRegistrationKeyOpen = errors.New("store: the Worker key has an open registration request")
	// ErrRegistrationIdentityLimit: the identity holds the most open requests
	// it may hold.
	ErrRegistrationIdentityLimit = errors.New("store: the identity has too many open registration requests")
	// ErrRegistrationNotOpen: the request no longer waits for approval: it
	// was decided, or its deadline passed.
	ErrRegistrationNotOpen = errors.New("store: the registration request is no longer open")
	// ErrKeyHasOtherRequest: the code of a pre-registration was presented by
	// a Worker key that already has another request waiting for approval
	// (a key has at most one); the code stays unused.
	ErrKeyHasOtherRequest = errors.New("store: the worker key already has another open registration request")
)

// RegistrationRequestRow is one registration request.
type RegistrationRequestRow struct {
	ID string // UUIDv7
	// WorkerPub is the Worker key; nil only for a request in
	// RegistrationAwaitingDevice, or one that expired in that state.
	WorkerPub []byte
	// Name, OS and Arch are what the Worker announced; SourceAddr is the
	// address it connected from.
	Name, OS, Arch, SourceAddr string
	// RootID is the fingerprint of the Hub root the request was made under.
	RootID string
	// Nonce is the public request nonce (RegistrationNonceSize bytes) of the
	// confirmation code.
	Nonce []byte
	// ProviderID, Issuer, Subject and Email are the identity of an OIDC
	// sign-in. LocalUserID is instead the local Hub account that signed in;
	// exactly one of the two is set.
	ProviderID, Issuer, Subject, Email string
	LocalUserID                        string
	// Origin is RegistrationOriginClient or RegistrationOriginBrowser;
	// SignInMethod is RegistrationSignInDevice or RegistrationSignInPage.
	Origin, SignInMethod string
	State                string
	// WrongCodes counts the wrong confirmation codes typed for the request.
	WrongCodes int
	CreatedAt  int64 // unix milliseconds
	ExpiresAt  int64
	// DecidedBy is the user who approved or rejected the request, empty for
	// an expiry; DecidedAt is 0 while the request is open.
	DecidedBy string
	DecidedAt int64
}

// Open reports whether the request still waits (for its device or for
// approval) at nowMS: an open state and a deadline in the future.
func (r RegistrationRequestRow) Open(nowMS int64) bool {
	return (r.State == RegistrationAwaitingDevice || r.State == RegistrationAwaitingApproval) && nowMS < r.ExpiresAt
}

const registrationColumns = `id, worker_pub, name, os, arch, source_addr, root_id, nonce, provider_id, issuer, subject,
    email, local_user_id, origin, signin_method, state, wrong_codes, created_at, expires_at, decided_by, decided_at`

func scanRegistration(row interface{ Scan(...any) error }) (RegistrationRequestRow, error) {
	var (
		r       RegistrationRequestRow
		decided sql.NullInt64
	)
	err := row.Scan(&r.ID, &r.WorkerPub, &r.Name, &r.OS, &r.Arch, &r.SourceAddr, &r.RootID, &r.Nonce, &r.ProviderID,
		&r.Issuer, &r.Subject, &r.Email, &r.LocalUserID, &r.Origin, &r.SignInMethod, &r.State, &r.WrongCodes,
		&r.CreatedAt, &r.ExpiresAt, &r.DecidedBy, &decided)
	if err != nil {
		return RegistrationRequestRow{}, err
	}
	r.DecidedAt = decided.Int64
	return r, nil
}

// InsertRegistrationParams describes a new registration request.
type InsertRegistrationParams struct {
	// Row is the request. Its State is RegistrationAwaitingApproval (with a
	// Worker key) or RegistrationAwaitingDevice (origin browser, no Worker
	// key); CreatedAt is the present time and ExpiresAt the deadline. The
	// counter and the decision fields are ignored.
	Row RegistrationRequestRow
	// MaxOpenPerIdentity is the most open requests the identity may hold,
	// this one included (registration_max_open_per_identity).
	MaxOpenPerIdentity int
	// Audit, when not nil, is written in the same transaction.
	Audit *AuditRow
	// ExpireAudit, when not nil, gives the audit row of a request of the same
	// Worker key whose deadline passed and which the insert therefore closes
	// as expired.
	ExpireAudit func(RegistrationRequestRow) *AuditRow
	// Admit, when not nil, is called in the transaction once it holds the
	// write lock; an error refuses the insert and is returned.
	Admit func() error
	// CodeRow and Code, when CodeRow is not nil, are the invitation code of
	// a request in RegistrationAwaitingDevice (flow 4.3, H15), and only of
	// such a request: CodeRow.RequestID names the request; the code has one
	// use, is private, never approves at once, has no creator, and has the
	// request's root and its deadline as its expiry. It is stored sealed in
	// the same transaction; a pairing id that another code has refuses the
	// insert with ErrInvitationPairingIDTaken.
	CodeRow *InvitationCodeRow
	Code    identity.PairingCode
}

// InsertRegistrationRequest stores a new registration request in one
// transaction, and only while its root is the recorded Hub root
// (ErrRootChanged otherwise). A Worker key has at most one request waiting
// for approval: one whose deadline has not passed refuses the insert with
// ErrRegistrationKeyOpen, one whose deadline passed is closed as expired
// first. The identity (issuer and subject, or the local account) may hold at
// most MaxOpenPerIdentity open requests whose deadline has not passed,
// ErrRegistrationIdentityLimit otherwise. A request that waits for its device
// is stored together with its invitation code (p.CodeRow).
func (s *Store) InsertRegistrationRequest(ctx context.Context, p InsertRegistrationParams) error {
	r := p.Row
	if p.MaxOpenPerIdentity < 1 {
		return errors.New("store: the limit of open registration requests must be at least 1")
	}
	if err := checkNewRegistration(r); err != nil {
		return err
	}
	if err := checkPreRegistrationCode(r, p.CodeRow, p.Code); err != nil {
		return err
	}
	var sealed []byte
	if p.CodeRow != nil {
		var err error
		if sealed, err = s.box.Seal(invitationCodesTable, invitationCodeSealColumn, p.CodeRow.ID, p.Code.Password()); err != nil {
			return fmt.Errorf("store: seal the invitation code: %w", err)
		}
	}
	now := r.CreatedAt
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if p.Admit != nil {
			if err := p.Admit(); err != nil {
				return err
			}
		}
		if err := currentRootIs(ctx, tx, r.RootID); err != nil {
			return err
		}
		if r.WorkerPub != nil {
			if _, open, err := s.openRequestOfKey(ctx, tx, r.WorkerPub, now, p.ExpireAudit); err != nil {
				return err
			} else if open {
				return ErrRegistrationKeyOpen
			}
		}
		var n int
		if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM registration_requests
 WHERE issuer = ? AND subject = ? AND local_user_id = ? AND state IN (?, ?) AND expires_at > ?`,
			r.Issuer, r.Subject, r.LocalUserID, RegistrationAwaitingDevice, RegistrationAwaitingApproval, now).Scan(&n); err != nil {
			return fmt.Errorf("store: count open registration requests: %w", err)
		}
		if n >= p.MaxOpenPerIdentity {
			return ErrRegistrationIdentityLimit
		}
		var pub any
		if r.WorkerPub != nil {
			pub = r.WorkerPub
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO registration_requests (id, worker_pub, name, os, arch, source_addr, root_id, nonce, provider_id, issuer,
    subject, email, local_user_id, origin, signin_method, state, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.ID, pub, r.Name, r.OS, r.Arch, r.SourceAddr, r.RootID, r.Nonce, r.ProviderID, r.Issuer,
			r.Subject, r.Email, r.LocalUserID, r.Origin, r.SignInMethod, r.State, r.CreatedAt, r.ExpiresAt); err != nil {
			return fmt.Errorf("store: insert registration request: %w", err)
		}
		if p.CodeRow != nil {
			if err := insertInvitationCode(ctx, tx, *p.CodeRow, sealed); err != nil {
				return err
			}
		}
		return s.auditIn(ctx, tx, p.Audit)
	})
}

// openRequestOfKey returns the request of the Worker key pub that waits for
// approval and whose deadline has not passed at nowMS (open is true then). A
// request of the key whose deadline passed is closed as expired first, with
// the audit row of expireAudit, so that the key may have a new one.
func (s *Store) openRequestOfKey(ctx context.Context, tx *sql.Tx, pub []byte, nowMS int64,
	expireAudit func(RegistrationRequestRow) *AuditRow,
) (RegistrationRequestRow, bool, error) {
	r, err := scanRegistration(tx.QueryRowContext(ctx,
		`SELECT `+registrationColumns+` FROM registration_requests WHERE worker_pub = ? AND state = ?`,
		pub, RegistrationAwaitingApproval))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return RegistrationRequestRow{}, false, nil
	case err != nil:
		return RegistrationRequestRow{}, false, fmt.Errorf("store: read the open registration request of a key: %w", err)
	case r.Open(nowMS):
		return r, true, nil
	}
	if _, err := s.expireRegistration(ctx, tx, r, nowMS, expireAudit); err != nil {
		return RegistrationRequestRow{}, false, err
	}
	return RegistrationRequestRow{}, false, nil
}

// checkPreRegistrationCode refuses an invitation code c of a new request
// unless the request waits for its device and the code is one of a
// pre-registration (H15): linked to the request, one use, private, never
// approved at once, without a creator or a bound key, made under the
// request's root and valid until the request's deadline. No code is
// accepted.
func checkPreRegistrationCode(r RegistrationRequestRow, c *InvitationCodeRow, code identity.PairingCode) error {
	bad := func(what string) error { return fmt.Errorf("store: malformed pre-registration: %s", what) }
	switch {
	case c == nil:
		return nil
	case r.State != RegistrationAwaitingDevice:
		return bad("only a request that waits for its device has an invitation code")
	case c.ID == "" || code.PairingID() == "" || code.PairingID() != c.PairingID:
		return bad("the invitation code has no id or another pairing id")
	case c.RequestID != r.ID || c.RootID != r.RootID || c.ExpiresAt != r.ExpiresAt:
		return bad("the invitation code is not linked to the request, its root and its deadline")
	case c.CreatorID != "" || c.MaxUses > 1 || c.ApproveAtOnce || (c.Kind != "" && c.Kind != WorkerKindPrivate) || c.BoundWorkerPub != nil:
		return bad("the invitation code of a pre-registration has one use, is private and has no creator")
	}
	return nil
}

// checkNewRegistration refuses a request that cannot be stored as a new one.
func checkNewRegistration(r RegistrationRequestRow) error {
	bad := func(what string) error { return fmt.Errorf("store: malformed registration request: %s", what) }
	switch {
	case r.ID == "" || r.RootID == "":
		return bad("an id and a root are required")
	case len(r.Nonce) != RegistrationNonceSize:
		return bad("the nonce has the wrong size")
	case r.State == RegistrationAwaitingApproval && len(r.WorkerPub) != 32:
		return bad("a request that waits for approval needs a Worker key")
	case r.State == RegistrationAwaitingDevice && (r.WorkerPub != nil || r.Origin != RegistrationOriginBrowser):
		return bad("only a request made in the browser first waits for its device, without a Worker key")
	case r.State != RegistrationAwaitingApproval && r.State != RegistrationAwaitingDevice:
		return bad("a new request waits for its device or for approval")
	case (r.LocalUserID == "") == (r.Issuer == "" || r.Subject == "" || r.ProviderID == ""):
		return bad("exactly one identity is required: an OIDC identity or a local account")
	case r.ExpiresAt <= r.CreatedAt:
		return bad("the deadline must be after the creation")
	}
	return nil
}

// RegistrationRequestByID returns the request with the given id, or
// ErrRegistrationNotFound.
func (s *Store) RegistrationRequestByID(ctx context.Context, id string) (RegistrationRequestRow, error) {
	return s.registrationWhere(ctx, `id = ?`, id)
}

// RegistrationRequestByKey returns the open request of the Worker key (a key
// has at most one), else its newest request in whatever state, or
// ErrRegistrationNotFound. The open request comes first also when the clock
// was set back and a closed one has a later creation time.
func (s *Store) RegistrationRequestByKey(ctx context.Context, pub []byte) (RegistrationRequestRow, error) {
	if len(pub) == 0 {
		return RegistrationRequestRow{}, ErrRegistrationNotFound
	}
	return s.registrationWhere(ctx, `worker_pub = ? ORDER BY state IN (?, ?) DESC, created_at DESC, id DESC LIMIT 1`,
		pub, RegistrationAwaitingDevice, RegistrationAwaitingApproval)
}

func (s *Store) registrationWhere(ctx context.Context, where string, args ...any) (RegistrationRequestRow, error) {
	r, err := scanRegistration(s.db.QueryRowContext(ctx, `SELECT `+registrationColumns+` FROM registration_requests WHERE `+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return RegistrationRequestRow{}, ErrRegistrationNotFound
	}
	if err != nil {
		return RegistrationRequestRow{}, fmt.Errorf("store: read registration request: %w", err)
	}
	return r, nil
}

// ListRegistrationRequests returns the requests in state, or every request
// when state is empty, oldest first. A request whose deadline passed keeps
// its open state until [Store.ExpireRegistrationRequests] closes it; see
// [RegistrationRequestRow.Open].
func (s *Store) ListRegistrationRequests(ctx context.Context, state string) ([]RegistrationRequestRow, error) {
	q, args := `SELECT `+registrationColumns+` FROM registration_requests`, []any(nil)
	if state != "" {
		q, args = q+` WHERE state = ?`, []any{state}
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list registration requests: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []RegistrationRequestRow
	for rows.Next() {
		r, err := scanRegistration(rows)
		if err != nil {
			return nil, fmt.Errorf("store: list registration requests: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list registration requests: %w", err)
	}
	return out, nil
}

// RejectRegistrationParams describes the rejection of a request.
type RejectRegistrationParams struct {
	ID string
	// DecidedBy is the Hub user who rejects; with Admin they reject as an
	// admin, otherwise only a request whose identity is linked to them.
	DecidedBy string
	Admin     bool
	NowMS     int64
	// Now, when not nil, gives the time of the decision once the transaction
	// holds the write lock; it replaces NowMS and the time of the audit row.
	Now func() int64
	// Audit, when not nil, is written in the same transaction.
	Audit *AuditRow
}

// RejectRegistrationRequest rejects the request, a conditional change: it
// takes effect only while the request waits for approval and its deadline
// has not passed, and while the caller may decide it (an active admin, or
// the active user linked to its identity). It returns
// ErrRegistrationNotFound, ErrRegistrationNotApprover or
// ErrRegistrationNotOpen.
func (s *Store) RejectRegistrationRequest(ctx context.Context, p RejectRegistrationParams) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if p.Now != nil {
			p.NowMS = p.Now()
			if p.Audit != nil {
				a := *p.Audit
				a.TS, p.Audit = p.NowMS, &a
			}
		}
		r, err := scanRegistration(tx.QueryRowContext(ctx, `SELECT `+registrationColumns+` FROM registration_requests WHERE id = ?`, p.ID))
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return ErrRegistrationNotFound
		case err != nil:
			return fmt.Errorf("store: reject registration request: %w", err)
		}
		linked, err := registrationLinkedUser(ctx, tx, r)
		if err != nil {
			return err
		}
		active, admin, err := codeCreator(ctx, tx, p.DecidedBy)
		if err != nil {
			return err
		}
		access, err := hasHubRole(ctx, tx, p.DecidedBy)
		switch {
		case err != nil:
			return err
		case !active, p.Admin && !admin, !p.Admin && (linked == "" || linked != p.DecidedBy || !access):
			return ErrRegistrationNotApprover
		}
		res, err := tx.ExecContext(ctx, `
UPDATE registration_requests SET state = ?, decided_by = ?, decided_at = ?
 WHERE id = ? AND state = ? AND expires_at > ?`,
			RegistrationRejected, p.DecidedBy, p.NowMS, p.ID, RegistrationAwaitingApproval, p.NowMS)
		if err != nil {
			return fmt.Errorf("store: reject registration request: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("store: reject registration request: %w", err)
		} else if n == 0 {
			return ErrRegistrationNotOpen
		}
		return s.auditIn(ctx, tx, p.Audit)
	})
}

// MaxRegistrationWrongCodes is the number of wrong confirmation codes after
// which typed approval is closed for a request (decision D5); an admin, who
// approves without a code, can still approve it.
const MaxRegistrationWrongCodes = 5

// Errors of the approval of a registration request. Callers match them with
// errors.Is.
var (
	// ErrRegistrationNotApprover: the approver does not hold the right to
	// approve the request now: an active admin approves every request, an
	// active Hub user only a request whose identity is linked to them.
	ErrRegistrationNotApprover = errors.New("store: the approver may not approve this registration request")
	// ErrRegistrationCodeWrong: the typed confirmation code is wrong; the
	// counter of wrong codes of the request was raised and committed.
	ErrRegistrationCodeWrong = errors.New("store: the confirmation code is wrong")
	// ErrRegistrationCodeClosed: the request had MaxRegistrationWrongCodes
	// wrong codes, so typed approval is closed for it.
	ErrRegistrationCodeClosed = errors.New("store: typed approval is closed for this registration request")
	// ErrRegistrationOwnerLinked: an owner was chosen for a request whose
	// identity is linked to a Hub user, who owns the Worker.
	ErrRegistrationOwnerLinked = errors.New("store: the identity of the registration request is linked to a Hub user")
	// ErrRegistrationOwnerInvalid: the chosen owner is not an active Hub user.
	ErrRegistrationOwnerInvalid = errors.New("store: the chosen owner is not an active Hub user")
)

// RegistrationLinkedUser returns the Hub user linked to the identity of the
// request: the user of its OIDC identity (external_identities, by issuer and
// subject), or the local account that signed in. It returns "" when the
// identity is linked to no user.
func (s *Store) RegistrationLinkedUser(ctx context.Context, r RegistrationRequestRow) (string, error) {
	return registrationLinkedUser(ctx, s.db, r)
}

func registrationLinkedUser(ctx context.Context, q queryRower, r RegistrationRequestRow) (string, error) {
	if r.LocalUserID != "" {
		return r.LocalUserID, nil
	}
	var id string
	err := q.QueryRowContext(ctx, `SELECT user_id FROM external_identities WHERE issuer = ? AND subject = ?`, r.Issuer, r.Subject).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("store: read the user of an identity: %w", err)
	}
	return id, nil
}

// ApproveRegistrationParams describes the approval of a request.
type ApproveRegistrationParams struct {
	// ID names the request and WorkerPub its Worker key, which the approver
	// named by its fingerprint.
	ID        string
	WorkerPub []byte
	// ApproverID is the Hub user who approves. With Admin they approve as an
	// admin, without a code; otherwise they approve their own request and
	// CodeOK says whether the code they typed is the request's.
	ApproverID string
	Admin      bool
	CodeOK     bool
	// OwnerID is the owner an admin chose for a request whose identity is
	// linked to no Hub user; empty means the approver.
	OwnerID string
	// WorkerID is the UUIDv7 of the new Worker row.
	WorkerID string
	NowMS    int64
	// Now, when not nil, gives the time of the decision once the transaction
	// holds the write lock; it replaces NowMS (the Worker's ApprovedAt).
	Now func() int64
	// Audit, when not nil, gives the audit row of the approval of the new
	// Worker, written in the same transaction.
	Audit func(w WorkerRow) *AuditRow
}

// ApproveRegistrationResult is what an approval did.
type ApproveRegistrationResult struct {
	// Worker is the new Worker row.
	Worker WorkerRow
	// WrongCodes is the counter of wrong codes of the request, this one
	// included after ErrRegistrationCodeWrong.
	WrongCodes int
}

// ApproveRegistrationRequest approves the request in one transaction
// (decisions D3, D4, D5). It takes effect only when
//
//   - the request with the id has the Worker key p.WorkerPub
//     (ErrRegistrationNotFound otherwise);
//   - the approver is an active Hub user and, as an admin, holds the admin
//     role, or otherwise is the user linked to the request's identity
//     (ErrRegistrationNotApprover);
//   - the request waits for approval and its deadline has not passed
//     (ErrRegistrationNotOpen), under the recorded Hub root (ErrRootChanged);
//   - the Worker key was not removed (ErrWorkerTombstoned) and is no Worker
//     yet (ErrWorkerExists);
//   - a non-admin typed the right code while typed approval is open: after
//     MaxRegistrationWrongCodes wrong codes ErrRegistrationCodeClosed, and a
//     wrong code adds one to the counter, which is committed, and returns
//     ErrRegistrationCodeWrong.
//
// The owner is the user linked to the identity (an admin may name only that
// one, ErrRegistrationOwnerLinked otherwise); without a linked user it is
// p.OwnerID, or the approving admin, and must be an active user
// (ErrRegistrationOwnerInvalid). The Worker is then inserted as approved,
// private, with the name of the request in the owner's space, the request is
// closed as approved, and the audit row is written.
func (s *Store) ApproveRegistrationRequest(ctx context.Context, p ApproveRegistrationParams) (ApproveRegistrationResult, error) {
	var (
		res   ApproveRegistrationResult
		wrong bool
	)
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		res, wrong = ApproveRegistrationResult{}, false
		if p.Now != nil {
			p.NowMS = p.Now()
		}
		r, err := scanRegistration(tx.QueryRowContext(ctx, `SELECT `+registrationColumns+` FROM registration_requests WHERE id = ?`, p.ID))
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return ErrRegistrationNotFound
		case err != nil:
			return fmt.Errorf("store: approve registration request: %w", err)
		case len(p.WorkerPub) == 0 || !bytes.Equal(r.WorkerPub, p.WorkerPub):
			return ErrRegistrationNotFound
		}
		res.WrongCodes = r.WrongCodes
		linked, err := registrationLinkedUser(ctx, tx, r)
		if err != nil {
			return err
		}
		active, admin, err := codeCreator(ctx, tx, p.ApproverID)
		if err != nil {
			return err
		}
		access, err := hasHubRole(ctx, tx, p.ApproverID)
		switch {
		case err != nil:
			return err
		case !active, p.Admin && !admin, !p.Admin && (linked == "" || linked != p.ApproverID || !access):
			return ErrRegistrationNotApprover
		}
		if r.State != RegistrationAwaitingApproval || !r.Open(p.NowMS) {
			return ErrRegistrationNotOpen
		}
		if err := currentRootIs(ctx, tx, r.RootID); err != nil {
			return err
		}
		if err := refuseTombstoned(ctx, tx, r.WorkerPub); err != nil {
			return err
		}
		if _, enrolled, err := workerOfKey(ctx, tx, r.WorkerPub); err != nil {
			return err
		} else if enrolled {
			return ErrWorkerExists
		}
		if !p.Admin {
			if r.WrongCodes >= MaxRegistrationWrongCodes {
				return ErrRegistrationCodeClosed
			}
			if !p.CodeOK {
				if _, err := tx.ExecContext(ctx, `UPDATE registration_requests SET wrong_codes = wrong_codes + 1 WHERE id = ?`, r.ID); err != nil {
					return fmt.Errorf("store: count a wrong confirmation code: %w", err)
				}
				res.WrongCodes, wrong = r.WrongCodes+1, true
				return nil
			}
		}
		owner := linked
		if linked != "" {
			if p.OwnerID != "" && p.OwnerID != linked {
				return ErrRegistrationOwnerLinked
			}
		} else {
			if owner = p.OwnerID; owner == "" {
				owner = p.ApproverID
			}
			ownerActive, _, err := codeCreator(ctx, tx, owner)
			if err != nil {
				return err
			}
			if !ownerActive {
				return ErrRegistrationOwnerInvalid
			}
		}
		w, err := s.insertWorkerNamed(ctx, tx, WorkerRow{
			ID: p.WorkerID, Pub: r.WorkerPub, Name: r.Name, OwnerID: owner, Kind: WorkerKindPrivate, CreatedAt: p.NowMS,
			EnrollAddr: r.SourceAddr, ApprovedAt: p.NowMS, ApprovedBy: p.ApproverID,
		})
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE registration_requests SET state = ?, decided_by = ?, decided_at = ?
 WHERE id = ? AND state = ? AND expires_at > ?`,
			RegistrationApproved, p.ApproverID, p.NowMS, r.ID, RegistrationAwaitingApproval, p.NowMS); err != nil {
			return fmt.Errorf("store: approve registration request: %w", err)
		}
		res.Worker = w
		if p.Audit != nil {
			return s.auditIn(ctx, tx, p.Audit(w))
		}
		return nil
	})
	switch {
	case err != nil:
		return ApproveRegistrationResult{WrongCodes: res.WrongCodes}, err
	case wrong:
		return res, ErrRegistrationCodeWrong
	}
	return res, nil
}

// ExpireRegistrationRequests is the sweep: it closes as expired every request
// that still waits (for its device or for approval) and whose deadline is
// nowMS or earlier, each with its audit row from audit (which may be nil), in
// one transaction, and returns the closed requests.
func (s *Store) ExpireRegistrationRequests(ctx context.Context, nowMS int64, audit func(RegistrationRequestRow) *AuditRow) ([]RegistrationRequestRow, error) {
	var out []RegistrationRequestRow
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		out = nil
		rows, err := tx.QueryContext(ctx, `SELECT `+registrationColumns+` FROM registration_requests
 WHERE state IN (?, ?) AND expires_at <= ? ORDER BY created_at, id`, RegistrationAwaitingDevice, RegistrationAwaitingApproval, nowMS)
		if err != nil {
			return fmt.Errorf("store: expire registration requests: %w", err)
		}
		var due []RegistrationRequestRow
		for rows.Next() {
			r, err := scanRegistration(rows)
			if err != nil {
				_ = rows.Close()
				return fmt.Errorf("store: expire registration requests: %w", err)
			}
			due = append(due, r)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return fmt.Errorf("store: expire registration requests: %w", err)
		}
		for _, r := range due {
			closed, err := s.expireRegistration(ctx, tx, r, nowMS, audit)
			if err != nil {
				return err
			}
			if closed {
				r.State, r.DecidedAt = RegistrationExpired, nowMS
				out = append(out, r)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// expireRegistration closes r as expired, a conditional change that takes
// effect only while r is open with a deadline at nowMS or earlier, and writes
// its audit row in tx. It reports whether the change took effect.
func (s *Store) expireRegistration(ctx context.Context, tx *sql.Tx, r RegistrationRequestRow, nowMS int64, audit func(RegistrationRequestRow) *AuditRow) (bool, error) {
	res, err := tx.ExecContext(ctx, `
UPDATE registration_requests SET state = ?, decided_at = ?
 WHERE id = ? AND state IN (?, ?) AND expires_at <= ?`,
		RegistrationExpired, nowMS, r.ID, RegistrationAwaitingDevice, RegistrationAwaitingApproval, nowMS)
	if err != nil {
		return false, fmt.Errorf("store: expire registration request: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: expire registration request: %w", err)
	}
	if n == 0 {
		return false, nil
	}
	if audit != nil {
		if err := s.auditIn(ctx, tx, audit(r)); err != nil {
			return false, err
		}
	}
	return true, nil
}

// RegistrationPolicyRow is the list of e-mail domains that may register
// Workers through one provider.
type RegistrationPolicyRow struct {
	ProviderID string
	// Domains are normalised (lower case, without a leading "@") and sorted.
	Domains []string
}

// RegistrationDomains returns the domains that may register Workers through
// the provider, sorted; none means self-registration through it is off.
func (s *Store) RegistrationDomains(ctx context.Context, providerID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT domain FROM registration_domains WHERE provider_id = ? ORDER BY domain`, providerID)
	if err != nil {
		return nil, fmt.Errorf("store: read registration domains: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, fmt.Errorf("store: read registration domains: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: read registration domains: %w", err)
	}
	return out, nil
}

// ListRegistrationDomains returns the lists of every provider that has at
// least one domain, ordered by provider id.
func (s *Store) ListRegistrationDomains(ctx context.Context) ([]RegistrationPolicyRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT provider_id, domain FROM registration_domains ORDER BY provider_id, domain`)
	if err != nil {
		return nil, fmt.Errorf("store: list registration domains: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []RegistrationPolicyRow
	for rows.Next() {
		var p, d string
		if err := rows.Scan(&p, &d); err != nil {
			return nil, fmt.Errorf("store: list registration domains: %w", err)
		}
		if len(out) == 0 || out[len(out)-1].ProviderID != p {
			out = append(out, RegistrationPolicyRow{ProviderID: p})
		}
		out[len(out)-1].Domains = append(out[len(out)-1].Domains, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list registration domains: %w", err)
	}
	return out, nil
}

// PutRegistrationDomainsParams describes the replacement of a provider's
// list.
type PutRegistrationDomainsParams struct {
	ProviderID string
	Domains    []string
	// Audit, when not nil, is written in the same transaction.
	Audit *AuditRow
}

// PutRegistrationDomains replaces the list of the provider in one
// transaction. The domains are normalised as the linking allow-list is; an
// empty list turns self-registration through the provider off.
func (s *Store) PutRegistrationDomains(ctx context.Context, p PutRegistrationDomainsParams) error {
	if strings.TrimSpace(p.ProviderID) == "" {
		return errors.New("store: a registration domain list needs a provider id")
	}
	domains := normalizeLinkDomains(p.Domains)
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM registration_domains WHERE provider_id = ?`, p.ProviderID); err != nil {
			return fmt.Errorf("store: put registration domains: %w", err)
		}
		for _, d := range domains {
			if _, err := tx.ExecContext(ctx, `INSERT INTO registration_domains (provider_id, domain) VALUES (?, ?)`, p.ProviderID, d); err != nil {
				return fmt.Errorf("store: put registration domains: %w", err)
			}
		}
		return s.auditIn(ctx, tx, p.Audit)
	})
}

// hasHubRole reports whether the user holds any Hub role now (local or from
// the identity provider's grant): a user without a role has no Hub access, so
// a decision is checked against it inside the decision transaction.
func hasHubRole(ctx context.Context, tx *sql.Tx, userID string) (bool, error) {
	var ok bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user_roles WHERE user_id = ?)`, userID).Scan(&ok); err != nil {
		return false, fmt.Errorf("store: read the roles of the decider: %w", err)
	}
	return ok, nil
}
