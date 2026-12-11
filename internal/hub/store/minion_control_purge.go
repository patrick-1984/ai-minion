package store

// Vanished sessions lose their grants (v0.9.1, A20; since v0.34.1 the grants
// are the only settings of a session). A session is known to the Hub by its
// name only, and a name can come back as another terminal (a renamed tmux
// session, a new one under an old name). So when a session ends or stops
// being shared, every grant that names it ends. A name that comes back holds
// nothing.

import (
	"context"
	"database/sql"
)

// Every purge takes the time of the evidence (asOf, unix milliseconds: when
// the Hub saw the session end or applied the snapshot) and changes only rows
// saved strictly before it: a grant saved later (or in the same millisecond)
// was made for the session as it is now and stays.

// PurgeGoneSessions ends the grants of the named sessions of workerID. It
// returns the number of grants ended.
func (s *Store) PurgeGoneSessions(ctx context.Context, workerID string, gone []string, asOf int64) (int64, error) {
	if workerID == "" || len(gone) == 0 {
		return 0, nil
	}
	set := make(map[string]bool, len(gone))
	for _, n := range gone {
		set[n] = true
	}
	return s.purgeSessions(ctx, workerID, func(n string) bool { return set[n] }, asOf)
}

// PurgeSessionsNotIn ends the grants of every session of workerID that is not
// in live (the Worker's sessions after a resync).
func (s *Store) PurgeSessionsNotIn(ctx context.Context, workerID string, live []string, asOf int64) (int64, error) {
	if workerID == "" {
		return 0, nil
	}
	set := make(map[string]bool, len(live))
	for _, n := range live {
		set[n] = true
	}
	return s.purgeSessions(ctx, workerID, func(n string) bool { return !set[n] }, asOf)
}

func (s *Store) purgeSessions(ctx context.Context, workerID string, gone func(string) bool, asOf int64) (int64, error) {
	var total int64
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		total, err = s.purgeSessionsTx(ctx, tx, workerID, gone, asOf)
		return err
	})
	return total, err
}

// purgeSessionsTx is the purge of [Store.PurgeGoneSessions] inside tx: every
// grant that names a gone session ends, with its audit row in this
// transaction (a failed insert rolls the whole purge back).
func (s *Store) purgeSessionsTx(ctx context.Context, tx *sql.Tx, workerID string, gone func(string) bool, asOf int64) (int64, error) {
	return s.endGoneSessionGrants(ctx, tx, workerID, gone, asOf)
}
