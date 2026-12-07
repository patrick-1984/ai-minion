package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
)

// Invitation codes (epic E1, migration 0046). An invitation is a code
// MN-XXXX-XXXX from the pairing code generator, or MN-XXXX-XXXX-XXXX for a
// code with several uses: the first four characters are the public pairing id
// a Worker names when it enrolls, the whole code is the password of the code
// exchange. A code enrolls Workers of its kind, at most its number of uses.
// The code is sealed with the data key while it can be redeemed; only the
// workers domain package writes the table.

const (
	invitationCodesTable     = "invitation_codes"
	invitationCodeSealColumn = "code_sealed"

	// CodeCommitLife is the longest time a used-up code still answers after
	// its last use: within it, and before the code's own expiry, the Worker
	// key that used a code with one use, or a key that is already a Worker
	// for a code with several uses, redeems the code again after a lost reply.
	// At its end the sealed value is erased; the row stays.
	CodeCommitLife = 24 * time.Hour

	// MaxCodeWrongGuesses is the number of wrong guesses that retires a code
	// whose wrong guesses are counted ([Store.CountWrongGuess]).
	MaxCodeWrongGuesses = 1000
)

// Errors of the invitation codes beside the ones they share with the
// invitation keys (ErrInvitationNotFound, ErrInvitationRevoked,
// ErrInvitationExpired, ErrInvitationExhausted, ErrWorkerTombstoned,
// ErrRootChanged). Callers match them with errors.Is.
var (
	// ErrInvitationCodeRetired: the code was retired (a wrong confirmation or
	// a Hub root rotation) and can never be redeemed again.
	ErrInvitationCodeRetired = errors.New("store: the invitation code was retired")
	// ErrInvitationCodeBound: the code was issued for one Worker key (a repair
	// code) and the presented key is another one, or the code would enroll a
	// new Worker; nothing was consumed.
	ErrInvitationCodeBound = errors.New("store: the invitation code is bound to another Worker key")
	// ErrInvitationCodeErased: the sealed code is no longer stored.
	ErrInvitationCodeErased = errors.New("store: the invitation code is no longer stored")
	// ErrRevealSessionEnded: the session that asked to see an invitation
	// code was signed out, revoked or ended before the code was read.
	ErrRevealSessionEnded = errors.New("store: the session that asked for the invitation code has ended")
	// ErrInvitationPairingIDTaken: another invitation code has this pairing
	// id; the caller makes a new code.
	ErrInvitationPairingIDTaken = errors.New("store: an invitation code with this pairing id exists")
)

// InvitationCodeRow is one invitation code. It never holds the code: the
// sealed value is read only by [Store.InvitationCodeSecret].
type InvitationCodeRow struct {
	ID        string // UUIDv7
	PairingID string // the first four characters of the code, canonical
	// CreatorID owns the Worker the code enrolls; empty for a pre-registration
	// code (none exists yet).
	CreatorID string
	Label     string
	// WorkerName is the name the enrolled Worker gets, whatever name it
	// announces; empty leaves the Worker its own name.
	WorkerName string
	// Kind is the kind of the Workers the code enrolls: WorkerKindPrivate or
	// WorkerKindInfrastructure. An insert takes empty as WorkerKindPrivate.
	Kind string
	// MaxUses is the number of Workers the code enrolls, at least 1; an insert
	// takes 0 as 1. Uses counts the Workers it enrolled (an insert ignores
	// it).
	MaxUses int
	Uses    int
	// ApproveAtOnce inserts the enrolled Worker approved, as long as the
	// creator is an active admin when the code is redeemed.
	ApproveAtOnce bool
	// RootID is the fingerprint of the Hub root the code was made under. The
	// code is redeemed only while that root is the Hub's current root.
	RootID    string
	CreatedAt int64 // unix milliseconds
	ExpiresAt int64 // unix milliseconds, 0 for an unlimited validity
	// UsedAt is the time of the last use (0 = unused). UsedByWorkerPub is the
	// Worker key that used a code with one use; nil for a code with several
	// uses.
	UsedAt          int64
	UsedByWorkerPub []byte
	RetiredAt       int64 // 0 = not retired
	RevokedAt       int64 // 0 = not revoked
	// RequestID is the registration request of the code of a
	// pre-registration (flow 4.3), which has no creator; empty for every
	// other code.
	RequestID string
	// BoundWorkerPub is the Worker key of a repair code: only that key
	// redeems it, and it enrolls no new Worker. Nil for an ordinary code.
	BoundWorkerPub []byte

	// WrongGuesses counts the wrong guesses of the code ([Store.CountWrongGuess],
	// read only).
	WrongGuesses int
	// Sealed reports whether the sealed code is still stored (read only).
	Sealed bool
	// UsedByWorkerID is the id of the Worker that used the code, also after
	// its removal; empty while unused (read only).
	UsedByWorkerID string
}

const invitationCodeColumns = `c.id, c.pairing_id, c.creator_id, c.label, c.worker_name, c.kind, c.max_uses, c.uses,
    c.approve_at_once, c.root_id, c.created_at,
    COALESCE(c.expires_at, 0), COALESCE(c.used_at, 0), c.used_by_worker_pub, COALESCE(c.retired_at, 0),
    COALESCE(c.revoked_at, 0), c.request_id, c.bound_worker_pub, c.wrong_guesses, c.code_sealed IS NOT NULL,
    COALESCE((SELECT w.id FROM workers w WHERE w.worker_pub = c.used_by_worker_pub),
             (SELECT t.worker_id FROM worker_tombstones t WHERE t.worker_pub = c.used_by_worker_pub), '')`

func scanInvitationCode(row interface{ Scan(...any) error }) (InvitationCodeRow, error) {
	var r InvitationCodeRow
	err := row.Scan(&r.ID, &r.PairingID, &r.CreatorID, &r.Label, &r.WorkerName, &r.Kind, &r.MaxUses, &r.Uses,
		&r.ApproveAtOnce, &r.RootID, &r.CreatedAt,
		&r.ExpiresAt, &r.UsedAt, &r.UsedByWorkerPub, &r.RetiredAt, &r.RevokedAt, &r.RequestID, &r.BoundWorkerPub, &r.WrongGuesses,
		&r.Sealed, &r.UsedByWorkerID)
	return r, err
}

// InsertInvitationCode stores a new invitation code with code sealed under
// the data key. r.PairingID must be the pairing id of code. The insert is
// conditional on r.RootID being the Hub's current root, read in the same
// transaction: when it is not (also when no root is recorded) nothing is
// stored and ErrRootChanged is returned. A pairing id that another code has
// returns ErrInvitationPairingIDTaken. The use, retirement and revocation
// fields of r are ignored: a new code is unused. An empty Kind is
// WorkerKindPrivate and a MaxUses of 0 is 1.
func (s *Store) InsertInvitationCode(ctx context.Context, r InvitationCodeRow, code identity.PairingCode) error {
	if code.PairingID() == "" || code.PairingID() != r.PairingID || r.ID == "" || r.RootID == "" {
		return errors.New("store: malformed invitation code")
	}
	if r.BoundWorkerPub != nil && len(r.BoundWorkerPub) != 32 {
		return errors.New("store: malformed invitation code")
	}
	sealed, err := s.box.Seal(invitationCodesTable, invitationCodeSealColumn, r.ID, code.Password())
	if err != nil {
		return fmt.Errorf("store: seal the invitation code: %w", err)
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if err := currentRootIs(ctx, tx, r.RootID); err != nil {
			return err
		}
		return insertInvitationCode(ctx, tx, r, sealed)
	})
}

// ErrRepairNotAllowed: the Worker is not (or no longer) eligible for a repair
// code.
var ErrRepairNotAllowed = errors.New("store: the Worker is not eligible for a re-issue")

// InsertRepairInvitationCode stores a repair code (H5) for the Worker
// workerID: a new invitation code bound to that Worker row and to its public
// key, which is read from the row in the same transaction and stored as
// r.BoundWorkerPub (r.BoundWorkerPub must be nil). Only that key can redeem
// the code, and it gets its existing row back ([Store.EnrollWithCode]).
//
// One transaction checks, beside the current root of
// [Store.InsertInvitationCode], that the Worker row exists
// (ErrWorkerNotFound), that it never completed a connect handshake, that its
// key was not removed, and that it was enrolled with an invitation code (a
// code row used by its key, or the code recorded on its row by
// [Store.EnrollWithCode]); otherwise nothing is stored and
// ErrRepairNotAllowed is returned. A repair code has one use.
func (s *Store) InsertRepairInvitationCode(ctx context.Context, r InvitationCodeRow, code identity.PairingCode, workerID string) error {
	if code.PairingID() == "" || code.PairingID() != r.PairingID || r.ID == "" || r.RootID == "" || r.BoundWorkerPub != nil || r.MaxUses > 1 {
		return errors.New("store: malformed invitation code")
	}
	sealed, err := s.box.Seal(invitationCodesTable, invitationCodeSealColumn, r.ID, code.Password())
	if err != nil {
		return fmt.Errorf("store: seal the invitation code: %w", err)
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if err := currentRootIs(ctx, tx, r.RootID); err != nil {
			return err
		}
		var (
			pub       []byte
			connected bool
		)
		err := tx.QueryRowContext(ctx,
			`SELECT worker_pub, first_connected_at IS NOT NULL FROM workers WHERE id = ?`, workerID).Scan(&pub, &connected)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return ErrWorkerNotFound
		case err != nil:
			return fmt.Errorf("store: read the Worker of a repair code: %w", err)
		case connected:
			return ErrRepairNotAllowed
		}
		var eligible bool
		err = tx.QueryRowContext(ctx,
			`SELECT NOT EXISTS (SELECT 1 FROM worker_tombstones t WHERE t.worker_pub = ?1)
			    AND (EXISTS (SELECT 1 FROM invitation_codes c WHERE c.used_by_worker_pub = ?1)
			         OR EXISTS (SELECT 1 FROM workers w WHERE w.worker_pub = ?1 AND w.invitation_code_id <> ''))`, pub).Scan(&eligible)
		switch {
		case err != nil:
			return fmt.Errorf("store: check the Worker of a repair code: %w", err)
		case !eligible:
			return ErrRepairNotAllowed
		}
		r.BoundWorkerPub = pub
		return insertInvitationCode(ctx, tx, r, sealed)
	})
}

// insertInvitationCode inserts r with its sealed code; the use, retirement
// and revocation fields of r are ignored. An empty Kind is WorkerKindPrivate
// and a MaxUses of 0 is 1.
func insertInvitationCode(ctx context.Context, tx *sql.Tx, r InvitationCodeRow, sealed []byte) error {
	if r.Kind == "" {
		r.Kind = WorkerKindPrivate
	}
	if r.MaxUses == 0 {
		r.MaxUses = 1
	}
	if (r.Kind != WorkerKindPrivate && r.Kind != WorkerKindInfrastructure) || r.MaxUses < 1 {
		return errors.New("store: malformed invitation code")
	}
	var expires any
	if r.ExpiresAt != 0 {
		expires = r.ExpiresAt
	}
	var bound any
	if r.BoundWorkerPub != nil {
		bound = r.BoundWorkerPub
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO invitation_codes (id, pairing_id, code_sealed, creator_id, label, worker_name, kind, max_uses,
		    approve_at_once, root_id, created_at, expires_at, request_id, bound_worker_pub)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.PairingID, sealed, r.CreatorID, r.Label, r.WorkerName, r.Kind, r.MaxUses,
		r.ApproveAtOnce, r.RootID, r.CreatedAt, expires, r.RequestID, bound)
	switch {
	case err == nil:
		return nil
	case strings.Contains(err.Error(), "invitation_codes.pairing_id"):
		return ErrInvitationPairingIDTaken
	}
	return fmt.Errorf("store: insert invitation code: %w", err)
}

// currentRootIs returns ErrRootChanged unless rootID is the fingerprint of the
// recorded Hub root. A database without a recorded root has no current root.
func currentRootIs(ctx context.Context, tx *sql.Tx, rootID string) error {
	var fp string
	switch err := tx.QueryRowContext(ctx, `SELECT fingerprint FROM hub_identity WHERE id = 1`).Scan(&fp); {
	case errors.Is(err, sql.ErrNoRows):
		return ErrRootChanged
	case err != nil:
		return fmt.Errorf("store: read the root fingerprint: %w", err)
	case fp != rootID:
		return ErrRootChanged
	}
	return nil
}

// InvitationCodeByID returns the invitation code with the given id, or
// ErrInvitationNotFound.
func (s *Store) InvitationCodeByID(ctx context.Context, id string) (InvitationCodeRow, error) {
	r, err := scanInvitationCode(s.db.QueryRowContext(ctx,
		`SELECT `+invitationCodeColumns+` FROM invitation_codes c WHERE c.id = ?`, id))
	return r, invitationErr("read invitation code", err)
}

// InvitationCodeByPairingID returns the invitation code with the given
// pairing id, or ErrInvitationNotFound.
func (s *Store) InvitationCodeByPairingID(ctx context.Context, pairingID string) (InvitationCodeRow, error) {
	r, err := scanInvitationCode(s.db.QueryRowContext(ctx,
		`SELECT `+invitationCodeColumns+` FROM invitation_codes c WHERE c.pairing_id = ?`, pairingID))
	return r, invitationErr("read invitation code", err)
}

// ListInvitationCodes returns the invitation codes of creatorID, newest
// first; an empty creatorID returns every code (the admin view).
func (s *Store) ListInvitationCodes(ctx context.Context, creatorID string) ([]InvitationCodeRow, error) {
	q := `SELECT ` + invitationCodeColumns + ` FROM invitation_codes c`
	var args []any
	if creatorID != "" {
		q += ` WHERE c.creator_id = ?`
		args = append(args, creatorID)
	}
	q += ` ORDER BY c.created_at DESC, c.id DESC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list invitation codes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []InvitationCodeRow
	for rows.Next() {
		r, err := scanInvitationCode(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan invitation code: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list invitation codes: %w", err)
	}
	return out, nil
}

// InvitationCodeSecret opens the sealed code of the invitation code id. It
// returns ErrInvitationNotFound for an unknown id and ErrInvitationCodeErased
// when the sealed value was erased. It decides nothing about the state of the
// code: the caller does, from the row.
func (s *Store) InvitationCodeSecret(ctx context.Context, id string) (identity.PairingCode, error) {
	var sealed []byte
	err := s.db.QueryRowContext(ctx, `SELECT code_sealed FROM invitation_codes WHERE id = ?`, id).Scan(&sealed)
	if err := invitationErr("read invitation code", err); err != nil {
		return identity.PairingCode{}, err
	}
	return s.openInvitationCode(id, sealed)
}

// openInvitationCode opens the sealed code of the invitation code id.
func (s *Store) openInvitationCode(id string, sealed []byte) (identity.PairingCode, error) {
	if sealed == nil {
		return identity.PairingCode{}, ErrInvitationCodeErased
	}
	plain, err := s.box.Open(invitationCodesTable, invitationCodeSealColumn, id, sealed)
	if err != nil {
		return identity.PairingCode{}, err
	}
	code, err := identity.ParsePairingCode(string(plain))
	if err != nil {
		return identity.PairingCode{}, fmt.Errorf("store: the stored invitation code is malformed: %w", ErrDecrypt)
	}
	return code, nil
}

// InvitationCodeSecretForSession is [Store.InvitationCodeSecret] bound to the
// session sessionID of userID in the same statement: the code is read only
// while that session row still exists, has not run out at nowMS, keeps the
// account's credential version, and the account is active with a role. It
// returns ErrRevealSessionEnded otherwise, so a sign-out or revocation that
// commits before the read shows no code.
func (s *Store) InvitationCodeSecretForSession(ctx context.Context, id, sessionID, userID string, nowMS int64) (identity.PairingCode, error) {
	var (
		sealed []byte
		live   bool
	)
	err := s.db.QueryRowContext(ctx, `
SELECT c.code_sealed, EXISTS (
    SELECT 1 FROM sessions x JOIN users u ON u.id = x.user_id
    WHERE x.id = ? AND x.user_id = ? AND x.expires_at > ? AND x.credential_version = u.credential_version
      AND u.active AND EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = u.id))
FROM invitation_codes c WHERE c.id = ?`, sessionID, userID, nowMS, id).Scan(&sealed, &live)
	if err := invitationErr("read invitation code", err); err != nil {
		return identity.PairingCode{}, err
	}
	if !live {
		return identity.PairingCode{}, ErrRevealSessionEnded
	}
	return s.openInvitationCode(id, sealed)
}

// RevokeInvitationCode revokes the invitation code id and erases its sealed
// value. It is idempotent: a second revocation keeps the first time. It
// returns ErrInvitationNotFound for an unknown id. A Worker that the code
// enrolled is not touched. The first revocation is added to the withdrawal
// list before it commits; a line that cannot be written fails it.
func (s *Store) RevokeInvitationCode(ctx context.Context, id string, nowMS int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var revoked bool
		switch err := tx.QueryRowContext(ctx, `SELECT revoked_at IS NOT NULL FROM invitation_codes WHERE id = ?`, id).Scan(&revoked); {
		case errors.Is(err, sql.ErrNoRows):
			return ErrInvitationNotFound
		case err != nil:
			return fmt.Errorf("store: end invitation code: %w", err)
		}
		if err := endInvitationCode(ctx, tx, `revoked_at`, id, nowMS); err != nil || revoked {
			return err
		}
		return s.appendWithdrawals(Withdrawal{Kind: WithdrawalInvitationCodeRevoked, ID: id, At: withdrawalAt(nowMS)})
	})
}

// RetireInvitationCode retires the invitation code id for good (a wrong
// confirmation in its exchange) and erases its sealed value. It is idempotent
// and returns ErrInvitationNotFound for an unknown id. The first end of the
// code is added to the withdrawal list before it commits, as a revocation
// is; a line that cannot be written fails it.
func (s *Store) RetireInvitationCode(ctx context.Context, id string, nowMS int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		ended, err := invitationCodeEnded(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := endInvitationCode(ctx, tx, `retired_at`, id, nowMS); err != nil || ended {
			return err
		}
		return s.appendWithdrawals(Withdrawal{Kind: WithdrawalInvitationCodeRevoked, ID: id, At: withdrawalAt(nowMS)})
	})
}

// invitationCodeEnded reports whether the invitation code id is revoked or
// retired; ErrInvitationNotFound for an unknown id.
func invitationCodeEnded(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	var ended bool
	err := tx.QueryRowContext(ctx,
		`SELECT revoked_at IS NOT NULL OR retired_at IS NOT NULL FROM invitation_codes WHERE id = ?`, id).Scan(&ended)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, ErrInvitationNotFound
	case err != nil:
		return false, fmt.Errorf("store: read invitation code: %w", err)
	}
	return ended, nil
}

// CountWrongGuess adds one wrong guess (a wrong confirmation in its exchange)
// to the invitation code id. The guess that makes [MaxCodeWrongGuesses]
// retires the code for good and erases its sealed value, as
// [Store.RetireInvitationCode] does, and adds it to the withdrawal list. It reports whether the code is retired
// now and returns ErrInvitationNotFound for an unknown id.
func (s *Store) CountWrongGuess(ctx context.Context, id string, nowMS int64) (retired bool, err error) {
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		ended, err := invitationCodeEnded(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE invitation_codes SET wrong_guesses = wrong_guesses + 1 WHERE id = ?`, id); err != nil {
			return fmt.Errorf("store: count a wrong guess: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE invitation_codes SET retired_at = COALESCE(retired_at, ?), code_sealed = NULL
			  WHERE id = ? AND wrong_guesses >= ?`, nowMS, id, MaxCodeWrongGuesses); err != nil {
			return fmt.Errorf("store: retire a guessed code: %w", err)
		}
		if err := tx.QueryRowContext(ctx,
			`SELECT retired_at IS NOT NULL FROM invitation_codes WHERE id = ?`, id).Scan(&retired); err != nil {
			return fmt.Errorf("store: read a guessed code: %w", err)
		}
		// The guess that retires the code adds it to the withdrawal list.
		if retired && !ended {
			return s.appendWithdrawals(Withdrawal{Kind: WithdrawalInvitationCodeRevoked, ID: id, At: withdrawalAt(nowMS)})
		}
		return nil
	})
	return retired, err
}

func endInvitationCode(ctx context.Context, ex Execer, column, id string, nowMS int64) error {
	res, err := ex.ExecContext(ctx,
		`UPDATE invitation_codes SET `+column+` = COALESCE(`+column+`, ?), code_sealed = NULL WHERE id = ?`, nowMS, id)
	if err != nil {
		return fmt.Errorf("store: end invitation code: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrInvitationNotFound
	}
	return nil
}

// EraseSpentInvitationCodes erases the sealed value of every invitation code
// that can no longer be redeemed at nowMS: revoked, retired, expired, or used
// up with its last use at least [CodeCommitLife] minus early ago (a caller
// that runs every early keeps the limit of CodeCommitLife). A code with uses
// left keeps its sealed value. The rows stay. It returns how many values it
// erased.
func (s *Store) EraseSpentInvitationCodes(ctx context.Context, nowMS int64, early time.Duration) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE invitation_codes SET code_sealed = NULL
		  WHERE code_sealed IS NOT NULL
		    AND (revoked_at IS NOT NULL OR retired_at IS NOT NULL
		         OR (expires_at IS NOT NULL AND expires_at <= ?1)
		         OR (uses >= max_uses AND used_at <= ?1 - ?2))`,
		nowMS, (CodeCommitLife - max(early, 0)).Milliseconds())
	if err != nil {
		return 0, fmt.Errorf("store: erase spent invitation codes: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// EnrollCodeParams describes one enrollment with an invitation code whose
// exchange the Worker has just completed.
type EnrollCodeParams struct {
	// PairingID names the code.
	PairingID string
	// Pub is the raw public key of the enrolling Worker.
	Pub []byte
	// Name is the Worker's wanted name, already cleaned; the Worker name of
	// the code, when it has a valid one, takes its place. A collision within
	// the owner's space gets the suffix -2, -3, and so on.
	Name string
	// WorkerID is the UUIDv7 of a new Worker row.
	WorkerID string
	// Now is the current time in unix milliseconds.
	Now int64
	// Addr is the client address the Worker enrolled from.
	Addr string
	// Audit, when not nil, is written in the same transaction when a pending
	// Worker row is created. ApprovedAudit, when not nil, is written in its
	// place when the Worker is inserted approved at once. The store sets the
	// target (the Worker id) and adds invitation=<code id> to the detail.
	Audit         *AuditRow
	ApprovedAudit *AuditRow

	// For the code of a pre-registration (flow 4.3, H15) only: OS and Arch
	// are what the Worker announced. RequestDeadline is the deadline of its
	// request once the code moves it to RegistrationAwaitingApproval
	// (registration_pending_days, D13); it must be after Now. RequestAudit,
	// when not nil, is written in the same transaction when the code moves
	// the request; the store sets the target (the request id) and adds
	// invitation=<code id> to the detail. ExpireAudit gives the audit row of
	// a request of the same Worker key whose deadline passed and which the
	// move therefore closes as expired.
	OS, Arch        string
	RequestDeadline int64
	RequestAudit    *AuditRow
	ExpireAudit     func(RegistrationRequestRow) *AuditRow

	// Clock, when not nil, is read once the transaction holds the write
	// lock, and its time (unix milliseconds) takes the place of Now: a code
	// or request whose time ran out while the enrollment waited for the
	// lock is refused, and the times of the audit rows move with it.
	// PendingDeadline, when not nil, then gives RequestDeadline from that
	// time, so that the request waits for approval as long as configured.
	Clock           func() int64
	PendingDeadline func(nowMS int64) int64
}

// at returns p with the time now in place of p.Now: the audit rows are
// copies with that time, and RequestDeadline is PendingDeadline(now) when
// that is set, otherwise moved by the same difference.
func (p EnrollCodeParams) at(now int64) EnrollCodeParams {
	d := now - p.Now
	retime := func(a *AuditRow) *AuditRow {
		if a == nil {
			return nil
		}
		c := *a
		c.TS = now
		return &c
	}
	p.Audit, p.ApprovedAudit, p.RequestAudit = retime(p.Audit), retime(p.ApprovedAudit), retime(p.RequestAudit)
	if exp := p.ExpireAudit; exp != nil {
		p.ExpireAudit = func(r RegistrationRequestRow) *AuditRow { return retime(exp(r)) }
	}
	switch {
	case p.PendingDeadline != nil:
		p.RequestDeadline = p.PendingDeadline(now)
	case p.RequestDeadline != 0:
		p.RequestDeadline += d
	}
	p.Now = now
	return p
}

// EnrollWithCode runs the enrollment with an invitation code in one
// transaction:
//
//  1. the code is looked up by its pairing id (ErrInvitationNotFound);
//  2. a removed Worker key is refused with ErrWorkerTombstoned and nothing
//     is consumed;
//  3. a repair code is refused for any key but the one it was issued for
//     (ErrInvitationCodeBound), and nothing is consumed;
//  4. the code must be redeemable: not revoked (ErrInvitationRevoked), not
//     retired (ErrInvitationCodeRetired), made under the Hub's current root
//     (ErrRootChanged), not expired (ErrInvitationExpired); a used-up code
//     only for a key it still answers (ErrInvitationExhausted): with one use
//     the Worker key that used it, with several uses a key that is already a
//     Worker, and only for [CodeCommitLife] after its last use
//     (ErrInvitationExpired); its creator must be an active user
//     (ErrInvitationRevoked);
//  5. a Worker key that is already enrolled gets its row back (Existing).
//     An ordinary code is not consumed by this; a repair code is marked used
//     by that key;
//  6. otherwise one use of the code is consumed by the new key and the
//     Worker is inserted with owner = creator, the kind of the code, PENDING,
//     or APPROVED when the code says "approve at once" and its creator is an
//     active admin now. A repair code and a used-up code enroll no new
//     Worker.
//
// The code of a pre-registration (flow 4.3, H15: linked to a registration
// request, without a creator) inserts no Worker: see
// [Store.enrollPreRegistration] for what takes the place of steps 4 to 6.
//
// Every use of a code is added to the withdrawal list, with the count of its
// uses, before the commit; a line that cannot be written fails the
// enrollment.
//
// Two Workers racing on the last use of a code cannot both pass step 6
// because every transaction takes the write lock when it begins (AD-16).
func (s *Store) EnrollWithCode(ctx context.Context, p EnrollCodeParams) (EnrollResult, error) {
	var res EnrollResult
	base := p
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		p := base
		if p.Clock != nil {
			// The transaction holds the write lock now (AD-16): the time
			// of every decision is taken here, not before the wait.
			p = p.at(p.Clock())
		}
		c, err := scanInvitationCode(tx.QueryRowContext(ctx,
			`SELECT `+invitationCodeColumns+` FROM invitation_codes c WHERE c.pairing_id = ?`, p.PairingID))
		if err := invitationErr("read invitation code", err); err != nil {
			return err
		}
		res.InvitationID = c.ID
		if err := refuseTombstoned(ctx, tx, p.Pub); err != nil {
			return err
		}
		if c.BoundWorkerPub != nil && !bytes.Equal(c.BoundWorkerPub, p.Pub) {
			return ErrInvitationCodeBound
		}
		existing, enrolled, err := workerOfKey(ctx, tx, p.Pub)
		if err != nil {
			return err
		}
		if err := codeRedeemable(ctx, tx, c, p.Pub, enrolled, p.Now); err != nil {
			return err
		}
		if c.RequestID != "" {
			return s.enrollPreRegistration(ctx, tx, c, p, existing, enrolled, &res)
		}
		active, admin, err := codeCreator(ctx, tx, c.CreatorID)
		if err != nil {
			return err
		}
		if !active {
			return ErrInvitationRevoked
		}
		if enrolled {
			res.Worker, res.Existing = existing, true
			if c.BoundWorkerPub != nil && !codeUsedUp(c) {
				if err := markCodeUsed(ctx, tx, c.ID, p.Pub, p.Now); err != nil {
					return err
				}
				return s.appendWithdrawals(codeUse(c, p.Now))
			}
			return nil
		}
		switch {
		case c.BoundWorkerPub != nil:
			return ErrInvitationCodeBound
		case codeUsedUp(c):
			return ErrInvitationExhausted
		}
		if err := markCodeUsed(ctx, tx, c.ID, p.Pub, p.Now); err != nil {
			return err
		}
		approved := c.ApproveAtOnce && admin
		row := WorkerRow{
			ID: p.WorkerID, Pub: p.Pub, Name: enrollName(c.WorkerName, p.Name), OwnerID: c.CreatorID,
			Kind: c.Kind, CreatedAt: p.Now, Pending: !approved, EnrollAddr: p.Addr,
		}
		audit := p.Audit
		if approved {
			row.ApprovedAt, row.ApprovedBy = p.Now, ApprovedByInvitation+c.ID
			if p.ApprovedAudit != nil {
				audit = p.ApprovedAudit
			}
		}
		w, err := s.insertWorkerNamed(ctx, tx, row)
		if err != nil {
			return err
		}
		res.Worker = w
		// The code the Worker enrolled with: a code with several uses binds
		// no Worker key, so the repair code is decided by this.
		if _, err := tx.ExecContext(ctx, `UPDATE workers SET invitation_code_id = ? WHERE id = ?`, c.ID, w.ID); err != nil {
			return fmt.Errorf("store: record the invitation code of the worker: %w", err)
		}
		if err := s.auditCodeEnroll(ctx, tx, audit, w.ID, c.ID); err != nil {
			return err
		}
		return s.appendWithdrawals(codeUse(c, p.Now))
	})
	if err != nil {
		// The code id stays known for the audit row of a refusal.
		return EnrollResult{InvitationID: res.InvitationID}, err
	}
	return res, nil
}

// enrollPreRegistration is the part of [Store.EnrollWithCode] for the code c
// of a pre-registration (flow 4.3, H15), after the tombstone and the checks
// of the code (step 4 without the creator, whom such a code does not have):
//
//   - a Worker key that is already a Worker gets its row back (Existing), as
//     in step 5: its request was approved;
//   - a code that this key used before (the retry after a lost reply) gives
//     the request of the code back, in whatever state it is now, and
//     consumes nothing;
//   - a key with another request that waits for approval is refused
//     (ErrKeyHasOtherRequest; a key has at most one), and the code stays
//     unused;
//   - otherwise the code is used by the key and its request, which must
//     still wait for its device before its deadline, gets the key, the name
//     (the one typed for the code, else the Worker's), the platform and the
//     address of the Worker and waits for approval until p.RequestDeadline;
//     ErrRegistrationNotOpen when it no longer waits, and nothing is
//     consumed.
func (s *Store) enrollPreRegistration(ctx context.Context, tx *sql.Tx, c InvitationCodeRow, p EnrollCodeParams,
	existing WorkerRow, enrolled bool, res *EnrollResult,
) error {
	if enrolled {
		res.Worker, res.Existing = existing, true
		return nil
	}
	r, err := scanRegistration(tx.QueryRowContext(ctx, `SELECT `+registrationColumns+` FROM registration_requests WHERE id = ?`, c.RequestID))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrInvitationNotFound
	case err != nil:
		return fmt.Errorf("store: read the registration request of a code: %w", err)
	}
	if codeUsedUp(c) {
		// codeRedeemable answered a used code only for the key that used it,
		// which its request holds.
		res.Registration, res.Existing = &r, true
		return nil
	}
	if p.RequestDeadline <= p.Now {
		return errors.New("store: a pre-registration needs the deadline of its request")
	}
	if _, ok, err := s.openRequestOfKey(ctx, tx, p.Pub, p.Now, p.ExpireAudit); err != nil {
		return err
	} else if ok {
		return ErrKeyHasOtherRequest
	}
	if err := markCodeUsed(ctx, tx, c.ID, p.Pub, p.Now); err != nil {
		return err
	}
	name := enrollName(c.WorkerName, p.Name)
	up, err := tx.ExecContext(ctx, `
UPDATE registration_requests SET worker_pub = ?, name = ?, os = ?, arch = ?, source_addr = ?, state = ?, expires_at = ?
 WHERE id = ? AND state = ? AND worker_pub IS NULL AND expires_at > ?`,
		p.Pub, name, p.OS, p.Arch, p.Addr, RegistrationAwaitingApproval, p.RequestDeadline,
		r.ID, RegistrationAwaitingDevice, p.Now)
	if err != nil {
		return fmt.Errorf("store: move a registration request to its device: %w", err)
	}
	if n, err := up.RowsAffected(); err != nil {
		return fmt.Errorf("store: move a registration request to its device: %w", err)
	} else if n != 1 {
		return ErrRegistrationNotOpen
	}
	r.WorkerPub, r.Name, r.OS, r.Arch, r.SourceAddr = p.Pub, name, p.OS, p.Arch, p.Addr
	r.State, r.ExpiresAt = RegistrationAwaitingApproval, p.RequestDeadline
	if err := s.auditCodeEnroll(ctx, tx, p.RequestAudit, r.ID, c.ID); err != nil {
		return err
	}
	res.Registration = &r
	return s.appendWithdrawals(codeUse(c, p.Now))
}

// codeUse is the line of the withdrawal list for the use of code c that
// [markCodeUsed] consumed in this transaction: c was read in it, so its uses
// are one more now.
func codeUse(c InvitationCodeRow, now int64) Withdrawal {
	return Withdrawal{Kind: WithdrawalInvitationCodeUsed, ID: c.ID, Uses: c.Uses + 1, At: withdrawalAt(now)}
}

// CheckInvitationCode applies, without a transaction and without writing, the
// checks of [Store.EnrollWithCode] that decide whether a Worker may start the
// exchange of the code with the given pairing id: the code exists
// (ErrInvitationNotFound); a repair code is presented by the Worker key it
// was issued for (ErrInvitationCodeBound); it is not revoked or retired; it
// was made under rootID, the root the exchange presents (ErrRootChanged); it
// has not expired; a used-up code only for a key it still answers (with one
// use the Worker key that used it, with several uses a key that is already a
// Worker) and only within [CodeCommitLife] after its last use; its creator is
// an active user (ErrInvitationRevoked), except for the code of a
// pre-registration, which has none; its sealed value is stored
// (ErrInvitationCodeErased). It returns the row, also with an error once the
// row was read.
//
// It reads no tombstone: a removed key completes the exchange and is then
// answered with the signed revoke. EnrollWithCode repeats every check in its
// transaction; this one spares the key work of an exchange that cannot
// enroll anything.
func (s *Store) CheckInvitationCode(ctx context.Context, pairingID string, pub []byte, rootID string, nowMS int64) (InvitationCodeRow, error) {
	c, err := s.InvitationCodeByPairingID(ctx, pairingID)
	if err != nil {
		return InvitationCodeRow{}, err
	}
	if c.BoundWorkerPub != nil && !bytes.Equal(c.BoundWorkerPub, pub) {
		return c, ErrInvitationCodeBound
	}
	if err := codeOpen(c); err != nil {
		return c, err
	}
	if c.RootID != rootID {
		return c, ErrRootChanged
	}
	_, enrolled, err := workerOfKey(ctx, s.db, pub)
	if err != nil {
		return c, err
	}
	if err := codeInTime(c, pub, enrolled, nowMS); err != nil {
		return c, err
	}
	if c.RequestID == "" {
		active, _, err := codeCreator(ctx, s.db, c.CreatorID)
		switch {
		case err != nil:
			return c, err
		case !active:
			return c, ErrInvitationRevoked
		}
	}
	if !c.Sealed {
		return c, ErrInvitationCodeErased
	}
	return c, nil
}

// codeRedeemable applies step 4 of [Store.EnrollWithCode] except the creator;
// enrolled says whether pub is already a Worker.
func codeRedeemable(ctx context.Context, tx *sql.Tx, c InvitationCodeRow, pub []byte, enrolled bool, now int64) error {
	if err := codeOpen(c); err != nil {
		return err
	}
	if err := currentRootIs(ctx, tx, c.RootID); err != nil {
		return err
	}
	return codeInTime(c, pub, enrolled, now)
}

// codeOpen refuses a revoked or a retired code.
func codeOpen(c InvitationCodeRow) error {
	switch {
	case c.RevokedAt != 0:
		return ErrInvitationRevoked
	case c.RetiredAt != 0:
		return ErrInvitationCodeRetired
	}
	return nil
}

// codeInTime refuses a code that is past its validity, and a used-up code for
// a key it no longer answers or after its commit record ended: a code with
// one use answers only the Worker key that used it, a code with several uses
// only a key that is already a Worker (enrolled), each for [CodeCommitLife]
// after the last use.
func codeInTime(c InvitationCodeRow, pub []byte, enrolled bool, now int64) error {
	if codeUsedUp(c) {
		if (c.MaxUses == 1 && !bytes.Equal(c.UsedByWorkerPub, pub)) || (c.MaxUses > 1 && !enrolled) {
			return ErrInvitationExhausted
		}
		if now >= c.UsedAt+CodeCommitLife.Milliseconds() {
			return ErrInvitationExpired
		}
	}
	if c.ExpiresAt != 0 && c.ExpiresAt <= now {
		return ErrInvitationExpired
	}
	return nil
}

// codeCreator reports whether the user id is an active user, and an active
// admin, at this moment. An empty or unknown id is neither.
func codeCreator(ctx context.Context, q queryRower, id string) (active, admin bool, err error) {
	err = q.QueryRowContext(ctx,
		`SELECT u.active <> 0, u.active <> 0 AND EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = u.id AND r.role = 'admin')
		   FROM users u WHERE u.id = ?`, id).Scan(&active, &admin)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, false, nil
	case err != nil:
		return false, false, fmt.Errorf("store: read invitation creator: %w", err)
	}
	return active, admin, nil
}

// codeUsedUp reports whether every use of the code is consumed.
func codeUsedUp(c InvitationCodeRow) bool { return c.Uses >= c.MaxUses }

// markCodeUsed consumes one use of the code for the Worker key pub: it counts
// the use, records its time as the last use and, for a code with one use,
// binds the code to the key. The guard repeats the checks of the transaction,
// so a code is never used more often than its number of uses.
func markCodeUsed(ctx context.Context, tx *sql.Tx, id string, pub []byte, now int64) error {
	r, err := tx.ExecContext(ctx,
		`UPDATE invitation_codes SET uses = uses + 1, used_at = ?1, used_by_worker_pub = CASE WHEN max_uses = 1 THEN ?2 END
		  WHERE id = ?3 AND uses < max_uses AND revoked_at IS NULL AND retired_at IS NULL`, now, pub, id)
	if err != nil {
		return fmt.Errorf("store: mark invitation code used: %w", err)
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return ErrInvitationExhausted
	}
	return nil
}

func (s *Store) auditCodeEnroll(ctx context.Context, tx *sql.Tx, a *AuditRow, workerID, codeID string) error {
	if a == nil {
		return nil
	}
	row := *a
	row.Target = workerID
	if row.Detail != "" {
		row.Detail += " "
	}
	row.Detail += "invitation=" + codeID
	return s.InsertAudit(ctx, tx, row)
}
