package store

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/identity"
)

// ErrNoEnrollResume is returned by [Store.LoadEnrollResume] when no record
// exists.
var ErrNoEnrollResume = errors.New("store: no enrollment resume record")

// EnrollResume is the enrolment resume record of an invitation code exchange
// (epic E1, handshake mode enroll_code): the Hub address the enrolling command
// used, the root key that the code exchange authenticated, its certificate
// memory (serial and certificate hash) and the public pairing id of the code.
// It holds no code: the Worker keeps the code in memory only.
//
// The record is written durably before sig_worker is sent. Until the welcome
// is committed it is the only Hub root the Worker accepts on a retry, also
// after a restart. [Store.SaveEnrollment] deletes it in the transaction that
// commits the enrollment and [Store.ResetPairing] deletes it; nothing else
// does.
type EnrollResume struct {
	HubURL     string
	PairingID  string
	RootPub    ed25519.PublicKey
	Serial     uint64
	CertSHA256 []byte
}

// ErrEnrollResumeOtherRoot is returned by [Store.SaveEnrollResume] when the
// stored record names another Hub root: the first root that an exchange
// authenticated stays the only one until the enrollment ends.
var ErrEnrollResumeOtherRoot = errors.New("store: the enrollment resume record names another Hub root")

// ErrEnrollResumeOlderCert is returned by [Store.SaveEnrollResume] when the
// stored record of the same Hub root holds a higher certificate serial, or
// another certificate at the same serial: the certificate memory never goes
// back.
var ErrEnrollResumeOlderCert = errors.New("store: the enrollment resume record holds a newer Hub certificate")

// SaveEnrollResume stores the record. An earlier record is replaced only when
// it names the same Hub root (its certificate memory and pairing id move on);
// one with another root is kept, and [ErrEnrollResumeOtherRoot] is returned.
// The serial only goes up: a lower serial, or another certificate at the same
// serial, keeps the stored record ([ErrEnrollResumeOlderCert]).
// The check and the write are one statement, so two processes that both
// started without a record cannot both store theirs. The commit is durable
// when it returns (the database syncs the log on every commit): the caller
// sends sig_worker only afterwards.
func (s *Store) SaveEnrollResume(ctx context.Context, r EnrollResume) error {
	if strings.TrimSpace(r.HubURL) == "" || !identity.ValidPairingID(r.PairingID) ||
		len(r.RootPub) != ed25519.PublicKeySize || len(r.CertSHA256) != 32 || r.Serial < 1 {
		return fmt.Errorf("%w: incomplete enrollment resume record", ErrInvalidEnrollment)
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO enroll_resume (id, hub_url, pairing_id, root_pub, serial, cert_sha256)
		 VALUES (1, ?, ?, ?, ?, ?)
		 ON CONFLICT (id) DO UPDATE SET hub_url = excluded.hub_url, pairing_id = excluded.pairing_id,
		   root_pub = excluded.root_pub, serial = excluded.serial, cert_sha256 = excluded.cert_sha256
		 WHERE enroll_resume.root_pub = excluded.root_pub
		   AND (enroll_resume.serial < excluded.serial
		     OR enroll_resume.serial = excluded.serial AND enroll_resume.cert_sha256 = excluded.cert_sha256)`,
		r.HubURL, r.PairingID, []byte(r.RootPub), int64(r.Serial), r.CertSHA256)
	if err != nil {
		return fmt.Errorf("store: save enrollment resume record: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("store: save enrollment resume record: %w", err)
	} else if n == 0 {
		if cur, err := s.LoadEnrollResume(ctx); err == nil && bytes.Equal(cur.RootPub, r.RootPub) {
			return ErrEnrollResumeOlderCert
		}
		return ErrEnrollResumeOtherRoot
	}
	return nil
}

// LoadEnrollResume returns the record, or [ErrNoEnrollResume]. A read-only
// store of an older release, whose schema has no enroll_resume table yet,
// holds no record either.
func (s *Store) LoadEnrollResume(ctx context.Context) (EnrollResume, error) {
	var (
		r      EnrollResume
		root   []byte
		serial int64
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT hub_url, pairing_id, root_pub, serial, cert_sha256 FROM enroll_resume WHERE id = 1`).
		Scan(&r.HubURL, &r.PairingID, &root, &serial, &r.CertSHA256)
	if errors.Is(err, sql.ErrNoRows) || err != nil && strings.Contains(err.Error(), "no such table: enroll_resume") {
		return EnrollResume{}, ErrNoEnrollResume
	}
	if err != nil {
		return EnrollResume{}, fmt.Errorf("store: load enrollment resume record: %w", err)
	}
	r.RootPub = ed25519.PublicKey(root)
	r.Serial = uint64(serial)
	return r, nil
}

// DeleteEnrollResume removes the record and reports whether there was one.
func (s *Store) DeleteEnrollResume(ctx context.Context) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM enroll_resume`)
	if err != nil {
		return false, fmt.Errorf("store: delete enrollment resume record: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// DeleteEnrollResumeIfSame removes the record when it is still exactly r,
// the one the caller read (Hub address, pairing id, root and certificate
// memory), and reports whether it did: a registration continued from it
// (flow 4.3) that the Hub ended. A record that another exchange replaced
// or moved on meanwhile is kept.
func (s *Store) DeleteEnrollResumeIfSame(ctx context.Context, r EnrollResume) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM enroll_resume WHERE `+sameEnrollResume, sameEnrollResumeArgs(r)...)
	if err != nil {
		return false, fmt.Errorf("store: delete enrollment resume record: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// sameEnrollResume is the condition that the stored record is the one of
// sameEnrollResumeArgs.
const sameEnrollResume = `id = 1 AND hub_url = ? AND pairing_id = ? AND root_pub = ? AND serial = ? AND cert_sha256 = ?`

func sameEnrollResumeArgs(r EnrollResume) []any {
	return []any{r.HubURL, r.PairingID, []byte(r.RootPub), int64(r.Serial), r.CertSHA256}
}
