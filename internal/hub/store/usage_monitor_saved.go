package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// SetSavedUsageMonitor applies one explicit choice to a previously selected
// subscription. The row, its live counterpart, any combined resume and
// maintenance changes, and their audit are checked in one transaction.
func (s *Store) SetSavedUsageMonitor(ctx context.Context, owner string, a ops.UsageMonitorSetArgs, resume bool, now time.Time, audit ...func(Execer) error) error {
	if err := a.Validate(); err != nil {
		return err
	}
	if a.SavedAction == "" || resume != (a.SavedAction == "resume" || a.SavedAction == "resume_and_update") {
		return ErrMonitorConflict
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		readSelection := func() (MonitorJob, error) {
			return scanMonitor(tx.QueryRowContext(ctx, `SELECT `+monitorColumns+` FROM usage_monitors m
				JOIN workers w ON w.id=m.worker_id AND w.owner_id=m.owner_id AND w.approval='approved'
				WHERE m.session_id=? AND m.worker_id=? AND m.owner_id=? AND `+monitorOwnerEligible,
				a.SessionID, a.WorkerID, owner))
		}
		old, err := readSelection()
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if old.Revision != a.Revision || old.AccountID != a.AccountID || old.LoginRequired ||
			resume != (old.NextCheck == 0) || !resume && old.Binding != a.Binding {
			return ErrMonitorConflict
		}
		row, err := currentUsageMonitorSession(ctx, tx, a.WorkerID, a.SessionID)
		if err != nil {
			return err
		}
		if row.MonitorBinding != a.Binding || !sameMaintenanceSession(old, row) {
			return ErrMonitorConflict
		}
		if err := verifyNativeMonitorAccount(ctx, tx, a.WorkerID, row, now); err != nil {
			return err
		}
		if resume {
			if err := resumeUsageMonitor(ctx, tx, old, row, false, now); err != nil {
				return err
			}
			if a.AutoUpdate != nil {
				// Only the revision created by this transaction can be
				// used for the owner's explicit combined choice.
				old, err = readSelection()
				if err != nil {
					return err
				}
				a.Revision = old.Revision
			}
		}
		if a.AutoUpdate != nil {
			if err := setMonitorMaintenance(ctx, tx, old, a, now); err != nil {
				return err
			}
		}
		return auditUsageMonitor(tx, audit)
	})
}
