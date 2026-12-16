package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
)

// Automatic removal of Workers that stay offline (epic E9, P13). The workers
// package owns the job; this file holds its SQL: workers.last_seen_at and the
// Hub value last_alive_at (migration 0050). A Worker whose last_seen_at is
// NULL was not seen since its enrolment: its created_at counts.

// lastSeen is the time a Worker was last seen, in SQL.
const lastSeen = `COALESCE(last_seen_at, created_at)`

// LastAliveAtKey is the settings-table key of the Hub value last_alive_at:
// the last time the Hub showed that it runs (unix milliseconds). It is not a
// panel setting: [Store.ListSettings] leaves it out, and no setting has its
// name.
const LastAliveAtKey = "last_alive_at"

// CleanStopAtKey is the settings-table key of the Hub value clean_stop_at:
// the last_alive_at that the final stamp of a clean stop wrote
// ([Store.StampStop]). Equal to last_alive_at at the next start, it shows
// that every Worker connected at the stop has a durable last_seen_at; any
// other value (a Hub that was killed, or whose final stamp failed) makes the
// stop time uncertain. Like last_alive_at it is not a panel setting.
const CleanStopAtKey = "clean_stop_at"

// SetWorkerLastSeen writes at (unix milliseconds) into last_seen_at of the
// Worker: a connection of it was registered or ended. An unknown or removed
// Worker is no error.
func (s *Store) SetWorkerLastSeen(ctx context.Context, workerID string, at int64) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE workers SET last_seen_at = ? WHERE id = ?`, at, workerID); err != nil {
		return fmt.Errorf("store: set worker last seen: %w", err)
	}
	return nil
}

// StampAlive writes at into last_seen_at of every connected Worker and into
// last_alive_at, in one transaction. gone maps Workers whose connection ended
// to the time it ended (unix milliseconds): it is written first, never moving
// last_seen_at back, so that an end whose own write failed is durable before
// last_alive_at moves past it.
func (s *Store) StampAlive(ctx context.Context, connected []string, gone map[string]int64, at int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error { return stampAlive(ctx, tx, connected, gone, at) })
}

// StampStop is [Store.StampAlive] at a clean stop of the Hub: in the same
// transaction it records at as clean_stop_at ([CleanStopAtKey]), so that the
// next start knows that the stop time is certain.
func (s *Store) StampStop(ctx context.Context, connected []string, gone map[string]int64, at int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if err := stampAlive(ctx, tx, connected, gone, at); err != nil {
			return err
		}
		return putHubValue(ctx, tx, CleanStopAtKey, at)
	})
}

func stampAlive(ctx context.Context, tx *sql.Tx, connected []string, gone map[string]int64, at int64) error {
	for id, end := range gone {
		if _, err := tx.ExecContext(ctx, `UPDATE workers SET last_seen_at = ? WHERE id = ? AND `+lastSeen+` < ?`, end, id, end); err != nil {
			return fmt.Errorf("store: stamp worker last seen: %w", err)
		}
	}
	for _, id := range connected {
		if _, err := tx.ExecContext(ctx, `UPDATE workers SET last_seen_at = ? WHERE id = ?`, at, id); err != nil {
			return fmt.Errorf("store: stamp worker last seen: %w", err)
		}
	}
	return putLastAliveAt(ctx, tx, at)
}

// ShiftLastSeen runs at the Hub start (start in unix milliseconds), before
// any Worker can connect: it moves last_seen_at of every Worker forward by
// the time between last_alive_at and start, never beyond start, and writes
// start into last_alive_at, in one transaction. The time during which the
// Hub did not run is therefore not offline time of a Worker, and it is
// counted once also when the Hub stops again before its job ran. A missing
// last_alive_at, or one that is not before start, moves nothing.
//
// When the previous run did not end with a clean stop ([CleanStopAtKey] is
// not last_alive_at: the Hub was killed, or its final stamp failed), a Worker
// may have been connected at the end although its last_seen_at could not be
// written (A2-9): every Worker last seen before start is then taken as seen
// at start, so that no Worker is removed before the Hub itself has observed
// the whole offline interval.
func (s *Store) ShiftLastSeen(ctx context.Context, start int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		text, err := hubValue(ctx, tx, LastAliveAtKey)
		if err != nil {
			return err
		}
		clean, err := hubValue(ctx, tx, CleanStopAtKey)
		if err != nil {
			return err
		}
		if alive, perr := strconv.ParseInt(text, 10, 64); perr == nil && alive < start {
			if clean != text {
				return restartOfflineTime(ctx, tx, start)
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE workers SET last_seen_at = MIN(`+lastSeen+` + ?, ?) WHERE `+lastSeen+` < ?`,
				start-alive, start, start); err != nil {
				return fmt.Errorf("store: shift worker last seen: %w", err)
			}
		}
		return putLastAliveAt(ctx, tx, start)
	})
}

// RestartOfflineTime runs at the end of a restore (at in unix milliseconds):
// a restored database does not know the connections that came after its
// backup, so every Worker starts a fresh offline interval at, and at becomes
// last_alive_at. The automatic removal errs to the late side.
func (s *Store) RestartOfflineTime(ctx context.Context, at int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error { return restartOfflineTime(ctx, tx, at) })
}

func restartOfflineTime(ctx context.Context, tx *sql.Tx, at int64) error {
	if _, err := tx.ExecContext(ctx, `UPDATE workers SET last_seen_at = ? WHERE `+lastSeen+` < ?`, at, at); err != nil {
		return fmt.Errorf("store: restart worker offline time: %w", err)
	}
	return putLastAliveAt(ctx, tx, at)
}

// restartStagedOfflineTime is [Store.RestartOfflineTime] on the migrated
// database of a restore, before it is installed: an install that the restore
// does not finish leaves no backup-time offline age behind. A schema without
// last_seen_at (test migrations) is left alone.
func restartStagedOfflineTime(ctx context.Context, db *sql.DB, at int64) error {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('workers') WHERE name = 'last_seen_at'`).Scan(&n); err != nil {
		return fmt.Errorf("store: read worker schema: %w", err)
	}
	if n == 0 {
		return nil
	}
	return Tx(ctx, db, func(tx *sql.Tx) error { return restartOfflineTime(ctx, tx, at) })
}

func putLastAliveAt(ctx context.Context, tx *sql.Tx, at int64) error {
	return putHubValue(ctx, tx, LastAliveAtKey, at)
}

// putHubValue writes the Hub value key (a time in unix milliseconds) into
// the settings table.
func putHubValue(ctx context.Context, tx *sql.Tx, key string, at int64) error {
	if _, err := tx.ExecContext(ctx, `
INSERT INTO settings (key, value, updated_at, updated_by) VALUES (?, ?, ?, 'system')
ON CONFLICT(key) DO UPDATE SET value = excluded.value, value_enc = NULL, updated_at = excluded.updated_at`,
		key, strconv.FormatInt(at, 10), at); err != nil {
		return fmt.Errorf("store: write %s: %w", key, err)
	}
	return nil
}

// hubValue reads the Hub value key; a missing one is "".
func hubValue(ctx context.Context, tx *sql.Tx, key string) (string, error) {
	var text sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&text)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("store: read %s: %w", key, err)
	}
	return text.String, nil
}

// WorkersSeenBefore returns the ids of the Workers whose last_seen_at is
// before cutoff (unix milliseconds), in id order.
func (s *Store) WorkersSeenBefore(ctx context.Context, cutoff int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM workers WHERE `+lastSeen+` < ? ORDER BY id`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("store: list workers seen before: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("store: list workers seen before: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list workers seen before: %w", err)
	}
	return out, nil
}

// WorkerSeenBeforeTx reports inside tx whether last_seen_at of the Worker is
// still before cutoff. An unknown or removed Worker is ErrWorkerNotFound.
func (s *Store) WorkerSeenBeforeTx(ctx context.Context, tx *sql.Tx, workerID string, cutoff int64) (bool, error) {
	var seen int64
	err := tx.QueryRowContext(ctx, `SELECT `+lastSeen+` FROM workers WHERE id = ?`, workerID).Scan(&seen)
	if err := rowErr("read worker last seen", err); err != nil {
		return false, err
	}
	return seen < cutoff, nil
}
