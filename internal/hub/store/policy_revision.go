package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// The policy revision of the access map (epic E4, change map items H19 and
// M3b; migration 0047): one persisted Hub-wide counter. Every event that
// marks Workers whose access map changes takes the next value, for a
// database change inside the transaction of that change, and a map carries
// the revision its inputs were read with as its serial.

// PolicyRevisionKey is the settings-table key of the Hub value
// policy_revision. It is not a panel setting: [Store.ListSettings] leaves it
// out, and no setting has its name.
const PolicyRevisionKey = "policy_revision"

// policyRevisionStart is the value of the counter that migration 0047 writes;
// a database without the row reads as this value.
const policyRevisionStart = 1

// PolicyRevision returns the current policy revision.
func (s *Store) PolicyRevision(ctx context.Context) (uint64, error) {
	return readPolicyRevision(ctx, s.db)
}

// PolicyRevisionTx is [Store.PolicyRevision] inside tx, the transaction that
// also reads the inputs of an access map, so that the map and its serial come
// from one snapshot.
func (s *Store) PolicyRevisionTx(ctx context.Context, tx *sql.Tx) (uint64, error) {
	return readPolicyRevision(ctx, tx)
}

// NextPolicyRevisionTx takes the next policy revision inside tx, the
// transaction of the change that marks Workers: the new value commits or
// rolls back with that change. It returns the new value.
func (s *Store) NextPolicyRevisionTx(ctx context.Context, tx *sql.Tx) (uint64, error) {
	cur, err := readPolicyRevision(ctx, tx)
	if err != nil {
		return 0, err
	}
	next := cur + 1
	if next > maxPolicyRevision {
		return 0, fmt.Errorf("store: the policy revision is at its end")
	}
	now := time.Now().UnixMilli()
	if _, err := tx.ExecContext(ctx, `
INSERT INTO settings (key, value, updated_at, updated_by) VALUES (?, ?, ?, 'system')
ON CONFLICT(key) DO UPDATE SET value = excluded.value, value_enc = NULL, updated_at = excluded.updated_at`,
		PolicyRevisionKey, strconv.FormatUint(next, 10), now); err != nil {
		return 0, fmt.Errorf("store: write %s: %w", PolicyRevisionKey, err)
	}
	return next, nil
}

// NextPolicyRevision is [Store.NextPolicyRevisionTx] in a transaction of its
// own, for a mark that is no database change (a grant or an API key that
// expires).
func (s *Store) NextPolicyRevision(ctx context.Context) (uint64, error) {
	var next uint64
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		next, err = s.NextPolicyRevisionTx(ctx, tx)
		return err
	})
	return next, err
}

// maxPolicyRevision is the largest revision: the largest serial of a map
// (proto.MaxPolicyMapSerial), which is also the largest SQLite integer.
const maxPolicyRevision = 1<<63 - 1

func readPolicyRevision(ctx context.Context, q queryRower) (uint64, error) {
	var text sql.NullString
	err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, PolicyRevisionKey).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return policyRevisionStart, nil
	}
	if err != nil {
		return 0, fmt.Errorf("store: read %s: %w", PolicyRevisionKey, err)
	}
	v, perr := strconv.ParseUint(text.String, 10, 64)
	if perr != nil || v < policyRevisionStart || v > maxPolicyRevision {
		return 0, fmt.Errorf("store: %s is not a revision", PolicyRevisionKey)
	}
	return v, nil
}
