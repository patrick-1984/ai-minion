package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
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
}

// InsertRegistrationRequest stores a new registration request in one
// transaction, and only while its root is the recorded Hub root
// (ErrRootChanged otherwise). A Worker key has at most one request waiting
// for approval: one whose deadline has not passed refuses the insert with
// ErrRegistrationKeyOpen, one whose deadline passed is closed as expired
// first. The identity (issuer and subject, or the local account) may hold at
// most MaxOpenPerIdentity open requests whose deadline has not passed,
// ErrRegistrationIdentityLimit otherwise.
func (s *Store) InsertRegistrationRequest(ctx context.Context, p InsertRegistrationParams) error {
	r := p.Row
	if p.MaxOpenPerIdentity < 1 {
		return errors.New("store: the limit of open registration requests must be at least 1")
	}
	if err := checkNewRegistration(r); err != nil {
		return err
	}
	now := r.CreatedAt
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if err := currentRootIs(ctx, tx, r.RootID); err != nil {
			return err
		}
		if r.WorkerPub != nil {
			open, err := scanRegistration(tx.QueryRowContext(ctx,
				`SELECT `+registrationColumns+` FROM registration_requests WHERE worker_pub = ? AND state = ?`,
				r.WorkerPub, RegistrationAwaitingApproval))
			switch {
			case errors.Is(err, sql.ErrNoRows):
			case err != nil:
				return fmt.Errorf("store: insert registration request: %w", err)
			case open.Open(now):
				return ErrRegistrationKeyOpen
			default:
				if _, err := s.expireRegistration(ctx, tx, open, now, p.ExpireAudit); err != nil {
					return err
				}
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
		return s.auditIn(ctx, tx, p.Audit)
	})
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

// RegistrationRequestByKey returns the newest request of the Worker key, in
// whatever state, or ErrRegistrationNotFound.
func (s *Store) RegistrationRequestByKey(ctx context.Context, pub []byte) (RegistrationRequestRow, error) {
	if len(pub) == 0 {
		return RegistrationRequestRow{}, ErrRegistrationNotFound
	}
	return s.registrationWhere(ctx, `worker_pub = ? ORDER BY created_at DESC, id DESC LIMIT 1`, pub)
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
	ID        string
	DecidedBy string
	NowMS     int64
	// Audit, when not nil, is written in the same transaction.
	Audit *AuditRow
}

// RejectRegistrationRequest rejects the request, a conditional change: it
// takes effect only while the request waits for approval and its deadline
// has not passed. It returns ErrRegistrationNotFound or
// ErrRegistrationNotOpen.
func (s *Store) RejectRegistrationRequest(ctx context.Context, p RejectRegistrationParams) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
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
			if ok, err := rowExists(ctx, tx, `SELECT 1 FROM registration_requests WHERE id = ?`, p.ID); err != nil {
				return fmt.Errorf("store: reject registration request: %w", err)
			} else if !ok {
				return ErrRegistrationNotFound
			}
			return ErrRegistrationNotOpen
		}
		return s.auditIn(ctx, tx, p.Audit)
	})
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
