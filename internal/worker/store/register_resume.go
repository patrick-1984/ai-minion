package store

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ErrNoRegisterResume is returned by [Store.LoadRegisterResume] when no
// record exists.
var ErrNoRegisterResume = errors.New("store: no registration resume record")

// Values of RegisterResume.Basis: how the root of a registration was
// authenticated. Each is also the hub_check the enrollment is stored with.
const (
	// RegisterBasisTLS: verified TLS straight to the configured host.
	RegisterBasisTLS = HubCheckTLS
	// RegisterBasisFingerprint: the Hub fingerprint the person supplied.
	RegisterBasisFingerprint = HubCheckFingerprint
	// RegisterBasisCode: the invitation code exchange of a pre-registration.
	RegisterBasisCode = HubCheckCode
)

// Values of RegisterResume.State.
const (
	// RegisterAwaitingLogin: nobody has signed in for the request yet.
	RegisterAwaitingLogin = "awaiting_login"
	// RegisterAwaitingApproval: the request waits for an approver.
	RegisterAwaitingApproval = "awaiting_approval"
)

// RegisterResume is the resume record of a registration that waits (epic
// E2): the Hub address, the root the registration authenticated at first
// contact with its certificate memory, how it was authenticated (Basis), and
// the request the Hub filed for this Worker key: its id, its public nonce
// and its state. It holds no secret.
//
// A reconnect in the handshake mode register accepts only RootPub.
// [Store.SaveEnrollment] deletes the record in the transaction that commits
// the enrollment, [Store.ResetPairing] deletes it, and
// [Store.DeleteRegisterResume] deletes it when the Hub ended the
// registration.
type RegisterResume struct {
	HubURL     string
	RootPub    ed25519.PublicKey
	Serial     uint64
	CertSHA256 []byte
	Basis      string
	RequestID  string
	Nonce      []byte
	State      string
}

// registerNonceSize is the size of the request nonce.
const registerNonceSize = 32

func (r RegisterResume) valid() bool {
	switch {
	case strings.TrimSpace(r.HubURL) == "", len(r.RootPub) != ed25519.PublicKeySize, len(r.CertSHA256) != 32, r.Serial < 1,
		r.RequestID == "", len(r.Nonce) != registerNonceSize:
		return false
	}
	switch r.Basis {
	case RegisterBasisTLS, RegisterBasisFingerprint, RegisterBasisCode:
	default:
		return false
	}
	return r.State == RegisterAwaitingLogin || r.State == RegisterAwaitingApproval
}

const upsertRegisterResume = `INSERT INTO register_resume (id, hub_url, root_pub, serial, cert_sha256, basis, request_id, nonce, state)
	 VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?)
	 ON CONFLICT (id) DO UPDATE SET hub_url = excluded.hub_url, root_pub = excluded.root_pub, serial = excluded.serial,
	   cert_sha256 = excluded.cert_sha256, basis = excluded.basis, request_id = excluded.request_id,
	   nonce = excluded.nonce, state = excluded.state`

func registerResumeArgs(r RegisterResume) []any {
	return []any{r.HubURL, []byte(r.RootPub), int64(r.Serial), r.CertSHA256, r.Basis, r.RequestID, r.Nonce, r.State}
}

// SaveRegisterResume stores the record, replacing an earlier one. The commit
// is durable when it returns (the database syncs the log on every commit).
func (s *Store) SaveRegisterResume(ctx context.Context, r RegisterResume) error {
	if !r.valid() {
		return fmt.Errorf("%w: incomplete registration resume record", ErrInvalidEnrollment)
	}
	if _, err := s.db.ExecContext(ctx, upsertRegisterResume, registerResumeArgs(r)...); err != nil {
		return fmt.Errorf("store: save registration resume record: %w", err)
	}
	return nil
}

// RegisterFromEnrollResume turns the enrolment resume record of an invitation
// code exchange into the registration resume record r, in one transaction:
// the code of a pre-registration led to a registration request (flow 4.3).
// The enrolment resume record must still be exactly observed, the one the
// caller read or wrote, and hold the root of r; otherwise (it is gone, or
// another exchange replaced it or moved it on) nothing changes and
// [ErrNoEnrollResume] is returned.
func (s *Store) RegisterFromEnrollResume(ctx context.Context, observed EnrollResume, r RegisterResume) error {
	if !r.valid() || r.Basis != RegisterBasisCode {
		return fmt.Errorf("%w: incomplete registration resume record", ErrInvalidEnrollment)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: register from the enrollment resume record: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var root []byte
	err = tx.QueryRowContext(ctx, `SELECT root_pub FROM enroll_resume WHERE `+sameEnrollResume, sameEnrollResumeArgs(observed)...).Scan(&root)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !bytes.Equal(root, r.RootPub) {
		return ErrNoEnrollResume
	}
	if err != nil {
		return fmt.Errorf("store: register from the enrollment resume record: %w", err)
	}
	if _, err := tx.ExecContext(ctx, upsertRegisterResume, registerResumeArgs(r)...); err != nil {
		return fmt.Errorf("store: register from the enrollment resume record: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM enroll_resume`); err != nil {
		return fmt.Errorf("store: register from the enrollment resume record: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: register from the enrollment resume record: %w", err)
	}
	return nil
}

// LoadRegisterResume returns the record, or [ErrNoRegisterResume]. A
// read-only store of an older release, whose schema has no register_resume
// table yet, holds no record either.
func (s *Store) LoadRegisterResume(ctx context.Context) (RegisterResume, error) {
	var (
		r      RegisterResume
		root   []byte
		serial int64
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT hub_url, root_pub, serial, cert_sha256, basis, request_id, nonce, state FROM register_resume WHERE id = 1`).
		Scan(&r.HubURL, &root, &serial, &r.CertSHA256, &r.Basis, &r.RequestID, &r.Nonce, &r.State)
	if errors.Is(err, sql.ErrNoRows) || err != nil && strings.Contains(err.Error(), "no such table: register_resume") {
		return RegisterResume{}, ErrNoRegisterResume
	}
	if err != nil {
		return RegisterResume{}, fmt.Errorf("store: load registration resume record: %w", err)
	}
	r.RootPub = ed25519.PublicKey(root)
	r.Serial = uint64(serial)
	return r, nil
}

// DeleteRegisterResume removes the record and reports whether there was one.
func (s *Store) DeleteRegisterResume(ctx context.Context) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM register_resume`)
	if err != nil {
		return false, fmt.Errorf("store: delete registration resume record: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
