package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// UsageMaintenanceReceipt records only the evidence needed to reconcile a
// possibly committed installer or native restart. Raw account and process
// data never enter the receipt.
type UsageMaintenanceReceipt struct {
	Revision, Attempt, Phase, OldBinding, NewBinding string
	Running, Available, Install, Pane, Conversation  string
	Policy, PermissionMode, Executable               string
	StartedAt                                        int64
	// Unobserved marks a Claude Code restart that began without lifecycle
	// evidence (a session left alone): its conversation came from Claude
	// Code's own session registry. Omitted when false, so receipts written
	// before this field compare equal.
	Unobserved bool `json:",omitempty"`
	// Rearmed: an unconfirmed restart of this selection was once found not
	// to have happened (the old release still ran) and the receipt was set
	// back to "installed", so that the restart is tried once more. It stays
	// set through every later phase of the selection: a second unconfirmed
	// restart is only observed, never tried a third time. Omitted when
	// false, so receipts written before this field compare equal.
	Rearmed bool `json:",omitempty"`
	// Model and Effort are what a Claude Code restart by its exit command
	// wrote into the start command, read from the session's status row: the
	// restarted process must name the same. Empty for every other restart,
	// and omitted then, so earlier receipts compare equal.
	Model  string `json:",omitempty"`
	Effort string `json:",omitempty"`
	// Reopened is the binding of a Codex process whose second unconfirmed
	// restart was set back once more because its own exit command was
	// still in the editor (lateCodexResume): it happens once per process.
	// It is carried on while the receipt names that process. Omitted when
	// empty, so earlier receipts compare equal.
	Reopened string `json:",omitempty"`
	// Cleared is the digest of the conversation a confirmed context clear
	// began (Conversation is the one it ended). It is kept in a row of its
	// own (usageClearEvidence): a Worker before v0.35.42 compares the exact
	// body of a receipt and could not go on from one with a field it does
	// not know.
	Cleared string `json:"-"`
}

// usageClearEvidence belongs to the receipt of the same attempt only: an
// older Worker that made a later clear left the row as it was.
type usageClearEvidence struct{ Revision, Attempt, Cleared string }

// usageClearEvidenceKey is the row of the evidence in the receipts' table,
// which ends with the grant like the receipt itself.
func usageClearEvidenceKey(session string) string {
	return ops.UsageID("usage-clear-evidence", session)
}

func (s *Store) UsageMaintenanceReceipt(ctx context.Context, grant, session string) (UsageMaintenanceReceipt, error) {
	var receipt UsageMaintenanceReceipt
	var encoded string
	var evidence sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT body, (SELECT body FROM usage_maintenance_receipts WHERE grant_id=?1 AND session_id=?3)
 FROM usage_maintenance_receipts
 WHERE grant_id=?1 AND session_id=?2 AND EXISTS (SELECT 1 FROM effective_usage_enrollment WHERE id=1 AND grant_id=?1)`,
		grant, session, usageClearEvidenceKey(session)).Scan(&encoded, &evidence)
	if errors.Is(err, sql.ErrNoRows) {
		return receipt, nil
	}
	if err != nil {
		return receipt, err
	}
	if err := json.Unmarshal([]byte(encoded), &receipt); err != nil {
		return receipt, err
	}
	var clear usageClearEvidence
	if evidence.Valid && json.Unmarshal([]byte(evidence.String), &clear) == nil &&
		clear.Revision == receipt.Revision && clear.Attempt == receipt.Attempt {
		receipt.Cleared = clear.Cleared
	}
	return receipt, nil
}

// AdvanceUsageMaintenance reserves an effect or replaces its receipt only
// while the same grant and previously observed row are in effect.
func (s *Store) AdvanceUsageMaintenance(ctx context.Context, grant, session string, before, after UsageMaintenanceReceipt) (bool, error) {
	encoded, err := json.Marshal(after)
	if err != nil {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var res sql.Result
	if before == (UsageMaintenanceReceipt{}) {
		res, err = tx.ExecContext(ctx, `INSERT INTO usage_maintenance_receipts (grant_id, session_id, body)
 SELECT ?,?,? FROM effective_usage_enrollment WHERE id=1 AND grant_id=? ON CONFLICT DO NOTHING`, grant, session, string(encoded), grant)
	} else {
		previous, err := json.Marshal(before)
		if err != nil {
			return false, err
		}
		res, err = tx.ExecContext(ctx, `UPDATE usage_maintenance_receipts SET body=?
 WHERE grant_id=? AND session_id=? AND body=? AND EXISTS (SELECT 1 FROM effective_usage_enrollment WHERE id=1 AND grant_id=?)`,
			string(encoded), grant, session, string(previous), grant)
		if err != nil {
			return false, err
		}
	}
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return false, err
	}
	if after.Cleared != "" {
		evidence, err := json.Marshal(usageClearEvidence{after.Revision, after.Attempt, after.Cleared})
		if err != nil {
			return false, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage_maintenance_receipts (grant_id, session_id, body) VALUES (?,?,?)
 ON CONFLICT (grant_id, session_id) DO UPDATE SET body=excluded.body`, grant, usageClearEvidenceKey(session), string(evidence)); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// HoldWrites begins an immediate write transaction (the store opens every
// transaction with _txlock=immediate) and keeps the database write lock until
// release. Every other writer of this database, in this process and in other
// processes such as the share command and the harness hooks, waits until
// then. It writes nothing.
func (s *Store) HoldWrites(ctx context.Context) (release func(), err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return func() { _ = tx.Rollback() }, nil
}
