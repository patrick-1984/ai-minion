package store

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ErrNoPairResume is returned by [Store.LoadPairResume] when no record
// exists.
var ErrNoPairResume = errors.New("store: no pairing resume record")

// PairResume is what a reset needs of the pairing resume record that a
// release up to 0.29 wrote before it sent sig_worker in a pairing with a
// pairing code (A1-20): the root that the pairing authenticated and its
// certificate memory. The pairing code is not read. No current release writes
// the record; [Store.ResetPairing] deletes it.
type PairResume struct {
	RootPub    ed25519.PublicKey
	Serial     uint64
	CertSHA256 []byte
}

// LoadPairResume reads the record.
func (s *Store) LoadPairResume(ctx context.Context) (PairResume, error) {
	var (
		r      PairResume
		root   []byte
		serial int64
	)
	err := s.db.QueryRowContext(ctx, `SELECT root_pub, serial, cert_sha256 FROM pair_resume WHERE id = 1`).
		Scan(&root, &serial, &r.CertSHA256)
	if errors.Is(err, sql.ErrNoRows) || err != nil && strings.Contains(err.Error(), "no such table: pair_resume") {
		return PairResume{}, ErrNoPairResume
	}
	if err != nil {
		return PairResume{}, fmt.Errorf("store: load pairing resume record: %w", err)
	}
	r.RootPub = ed25519.PublicKey(root)
	r.Serial = uint64(serial)
	return r, nil
}
