package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"
)

// The log of the access maps (epic E4, change map items A16 and M10): one row
// for every access map the Worker applied that differs from the one before,
// and one for every map it refused. A row says when and how the access list
// of the Worker changed, with the Hub's signature of that state; the map
// itself is never stored (it lives in memory for one connection).

// PolicyLogCap is the number of policy log rows kept. AppendPolicyLog drops
// the oldest rows beyond it.
const PolicyLogCap = 1000

// The verdicts of a policy log row.
const (
	// PolicyApplied: the Worker applied the map.
	PolicyApplied = "applied"
	// PolicyRefused: the map was not applied and the connection was ended.
	PolicyRefused = "refused"
)

// PolicyLogRow is one row of the policy log.
type PolicyLogRow struct {
	ID int64
	// ReceivedAt is set by [Store.AppendPolicyLog] from the store clock.
	ReceivedAt time.Time
	// Serial is the serial of the map (the Hub's policy revision); 0 for a
	// refused map whose serial was not read.
	Serial uint64
	// MapSHA256 is the SHA-256 of the map bytes, Sig the Hub's
	// signature over that digest (purpose policy-map). Either is nil when the
	// frame did not carry it readably.
	MapSHA256 []byte
	Sig       []byte
	// CertSerial is the serial of the Hub certificate the frame names.
	CertSerial uint64
	// Verdict is [PolicyApplied] or [PolicyRefused].
	Verdict string
	// Summary is the change against the map logged before, or why the map
	// was refused.
	Summary string
}

// AppendPolicyLog adds a row to the policy log and trims the table to
// [PolicyLogCap] rows.
func (s *Store) AppendPolicyLog(ctx context.Context, row PolicyLogRow) error {
	switch {
	case row.Verdict != PolicyApplied && row.Verdict != PolicyRefused:
		return errors.New("store: policy log row needs the verdict applied or refused")
	case row.Serial > math.MaxInt64 || row.CertSerial > math.MaxInt64:
		return errors.New("store: policy log serial out of range")
	case row.MapSHA256 != nil && len(row.MapSHA256) != 32, row.Sig != nil && len(row.Sig) != 64:
		return errors.New("store: policy log row has a hash or signature of the wrong length")
	}
	now := s.clock.now().UnixMilli()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: append policy log: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	if err := tx.QueryRowContext(ctx,
		`INSERT INTO policy_log (received_at, serial, map_sha256, sig, cert_serial, verdict, summary)
		 VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		now, int64(row.Serial), row.MapSHA256, row.Sig, int64(row.CertSerial), row.Verdict, row.Summary).Scan(&id); err != nil {
		return fmt.Errorf("store: append policy log: %w", err)
	}
	if id > PolicyLogCap {
		if _, err := tx.ExecContext(ctx, `DELETE FROM policy_log WHERE id <= ?`, id-PolicyLogCap); err != nil {
			return fmt.Errorf("store: append policy log: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: append policy log: %w", err)
	}
	return nil
}

// ListPolicyLog returns up to limit rows, newest first. A limit below 1 means
// [PolicyLogCap].
func (s *Store) ListPolicyLog(ctx context.Context, limit int) ([]PolicyLogRow, error) {
	if limit < 1 {
		limit = PolicyLogCap
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, received_at, serial, map_sha256, sig, cert_serial, verdict, summary
		 FROM policy_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list policy log: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []PolicyLogRow{}
	for rows.Next() {
		var (
			r                  PolicyLogRow
			at, serial, certSN int64
		)
		if err := rows.Scan(&r.ID, &at, &serial, &r.MapSHA256, &r.Sig, &certSN, &r.Verdict, &r.Summary); err != nil {
			return nil, fmt.Errorf("store: list policy log: %w", err)
		}
		r.ReceivedAt, r.Serial, r.CertSerial = time.UnixMilli(at).UTC(), uint64(serial), uint64(certSN)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list policy log: %w", err)
	}
	return out, nil
}
