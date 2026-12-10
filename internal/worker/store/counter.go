package store

import (
	"context"
	"fmt"
)

// SessionPrefix is the name prefix of sessions the Worker creates (R74).
const SessionPrefix = "minion-"

// SessionName returns the tmux session name for number n, "minion-N". Since
// v0.34.0 a Worker whose host reports session instances names a new session
// with the lowest free number (agent.Executor.freeSessionName); a host without
// them still takes the counter below.
func SessionName(n int64) string { return fmt.Sprintf("%s%d", SessionPrefix, n) }

// NextSessionNumber increments the persisted session counter and returns the
// new value: 1 on a new database, then 2, 3, and so on. The increment is one
// atomic statement, so concurrent callers (also in other processes) get
// distinct numbers, and the value survives a reopen. A number is never handed
// out twice, whether or not its session still exists (AD-13, R74); a host that
// reports session instances does not use it (agent.Executor.freeSessionName).
func (s *Store) NextSessionNumber() (int64, error) {
	return s.NextSessionNumberContext(context.Background())
}

// NextSessionNumberContext is [Store.NextSessionNumber] with a context.
func (s *Store) NextSessionNumberContext(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx,
		`UPDATE session_counter SET last = last + 1 WHERE id = 1 RETURNING last`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: next session number: %w", err)
	}
	return n, nil
}

// RaiseSessionCounterContext raises the persisted session counter to n when it
// is lower, so that [Store.NextSessionNumber] never hands out a number up to n:
// the Worker calls it for every number it gives a session by the lowest free
// name (agent.Executor.freeSessionName). It never lowers the counter.
func (s *Store) RaiseSessionCounterContext(ctx context.Context, n int64) error {
	if _, err := s.db.ExecContext(ctx,
		`UPDATE session_counter SET last = MAX(last, ?) WHERE id = 1`, n); err != nil {
		return fmt.Errorf("store: raise the session counter: %w", err)
	}
	return nil
}
