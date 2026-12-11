package store

// The one access model (DESIGN 3.3), removal release N+1 (v0.34.1):
//
//   - converted: the master sessions, acceptances and bound nominations were
//     converted into session grants (access_convert.go), and the marker row of
//     access_conversion records it. The grants alone decide. Migration 0054
//     then drops the old tables of Minion control.
//   - not converted: only a database that skipped v0.34.0 (or whose
//     conversion never committed) between its opening and the conversion at
//     the start of the Hub. Migration 0054 is held for it (it stays at schema
//     53), so the conversion still reads the old tables; when the conversion
//     check fails, the Hub does not start and v0.34.0 can still run it.
//
// The state is read once when the database opens and changes only when the
// conversion commits; there is no way back.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/patrick-1984/ai-minion/internal/sqlmigrate"
)

// accessRemovalVersion is the migration that drops the tables of Minion
// control (0054_access_removal.sql). It runs only on a converted database.
const accessRemovalVersion = 54

// ErrAccessNotConverted is returned by [Store.ApplyAccessRemoval] for a
// database without the conversion marker.
var ErrAccessNotConverted = errors.New("store: the database is not converted to the one access model")

// holdAccessRemoval holds a pending migration 0054 in the migrations that run
// when a database opens (the runner keeps every later one pending too);
// [Store.ApplyAccessRemoval] applies it once the conversion committed. Once
// 0054 is applied nothing is held: a later migration runs at open.
func holdAccessRemoval(version int) bool { return version == accessRemovalVersion }

// accessModel is the state of the database, kept by the Store.
type accessModel struct {
	converted atomic.Bool
}

// AccessConverted reports whether the database was converted to the one
// access model: then the grants alone decide.
func (s *Store) AccessConverted() bool { return s.access.converted.Load() }

// AccessRemovalPending reports whether migration 0054 (the removal of the
// tables of Minion control) is still to be applied.
func (s *Store) AccessRemovalPending(ctx context.Context) (bool, error) {
	migs, err := sqlmigrate.Load(s.migrations.fsys, s.migrations.dir)
	if err != nil {
		return false, err
	}
	known := false
	for _, m := range migs {
		known = known || m.Version == accessRemovalVersion
	}
	if !known {
		return false, nil
	}
	var applied bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = ?)`, accessRemovalVersion).Scan(&applied); err != nil {
		return false, fmt.Errorf("store: read the schema version: %w", err)
	}
	return !applied, nil
}

// ApplyAccessRemoval applies the held migrations: 0054 drops the tables of
// Minion control, and every later one follows. It requires the conversion
// marker ([ErrAccessNotConverted] otherwise) and writes the backup of every
// migration first.
func (s *Store) ApplyAccessRemoval(ctx context.Context) error {
	if !s.AccessConverted() {
		return ErrAccessNotConverted
	}
	if _, err := migrateAs(ctx, s.db, s.migrationDir, backupPrefix+"-before-access-removal", s.migrations, s.clock, nil); err != nil {
		return fmt.Errorf("store: migrate database: %w", err)
	}
	return nil
}

// removeOldModel applies the removal when the database opens: at once for a
// converted database, and for a database created by this opening (fresh):
// it gets the marker of an empty conversion, without an audit row or a new
// policy revision, since there is no access to change. Every other database
// that is not converted waits for the conversion and its check at the start
// of the Hub (accessconv.Start), which also honours the deferring option.
func (s *Store) removeOldModel(ctx context.Context, fresh bool) error {
	pending, err := s.AccessRemovalPending(ctx)
	if err != nil || !pending {
		return err
	}
	if !s.AccessConverted() {
		if !fresh {
			return nil
		}
		empty, err := s.oldModelEmpty(ctx)
		if err != nil || !empty {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO access_conversion (id, converted_at, summary) VALUES (1, ?, '{}')`,
			s.openNow()); err != nil {
			return fmt.Errorf("store: mark the empty conversion: %w", err)
		}
		if err := s.loadAccessModel(ctx); err != nil {
			return err
		}
	}
	return s.ApplyAccessRemoval(ctx)
}

// oldModelEmpty reports whether the tables of Minion control give nothing:
// no nomination, no bound nomination, no acceptance and no accept-all.
func (s *Store) oldModelEmpty(ctx context.Context) (bool, error) {
	var any bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM master_session)
		OR EXISTS (SELECT 1 FROM bound_master_session)
		OR EXISTS (SELECT 1 FROM control_accept)
		OR EXISTS (SELECT 1 FROM worker_control WHERE accept_all = 1)`).Scan(&any)
	if err != nil {
		return false, fmt.Errorf("store: read the tables of Minion control: %w", err)
	}
	return !any, nil
}

// ConvertWithdrawn are the grants on the withdrawal list as the conversion
// uses them: every revoked grant id, and the pairs of the
// revoked converted grants.
type ConvertWithdrawn struct {
	IDs   map[string]bool
	Pairs []GrantPair
}

// Covers reports whether the converted grant of the pair is withdrawn: its
// stable id is on the list, or a withdrawn converted pair overlaps it.
func (w ConvertWithdrawn) Covers(sourceWorker, session, incarnation, targetWorker, targetSession string) bool {
	if w.IDs[ConvertedGrantID(sourceWorker, session, incarnation, targetWorker, targetSession)] {
		return true
	}
	for _, p := range w.Pairs {
		if p.Overlaps(sourceWorker, session, incarnation, targetWorker, targetSession) {
			return true
		}
	}
	return false
}

// ConvertWithdrawnFrom collects the grant withdrawals of a withdrawal list.
func ConvertWithdrawnFrom(list []Withdrawal) ConvertWithdrawn {
	out := ConvertWithdrawn{IDs: map[string]bool{}}
	for _, w := range list {
		if w.Kind != WithdrawalGrantRevoked {
			continue
		}
		out.IDs[w.ID] = true
		if w.Pair != nil {
			out.Pairs = append(out.Pairs, *w.Pair)
		}
	}
	return out
}

// AccessConversionRow is the marker of a converted database.
type AccessConversionRow struct {
	ConvertedAt int64
	// Summary is the JSON count of what was converted and dropped.
	Summary string
}

// AccessConversion returns the marker of the conversion; ok is false for a
// database that is not converted.
func (s *Store) AccessConversion(ctx context.Context) (AccessConversionRow, bool, error) {
	return readAccessConversion(ctx, s.db)
}

func readAccessConversion(ctx context.Context, q queryRower) (AccessConversionRow, bool, error) {
	var r AccessConversionRow
	var has bool
	// A database with the migrations of a test may not have the table yet:
	// it is not converted.
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'access_conversion')`).Scan(&has); err != nil {
		return r, false, fmt.Errorf("store: read the access conversion: %w", err)
	}
	if !has {
		return r, false, nil
	}
	err := q.QueryRowContext(ctx, `SELECT converted_at, summary FROM access_conversion WHERE id = 1`).Scan(&r.ConvertedAt, &r.Summary)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return AccessConversionRow{}, false, nil
	case err != nil:
		return AccessConversionRow{}, false, fmt.Errorf("store: read the access conversion: %w", err)
	}
	return r, true, nil
}

// loadAccessModel reads the marker when the database opens.
func (s *Store) loadAccessModel(ctx context.Context) error {
	_, ok, err := readAccessConversion(ctx, s.db)
	if err != nil {
		return err
	}
	s.access.converted.Store(ok)
	return nil
}

// ConvertedGrantID is the stable id of the converted grant of one pair:
// computed from the source Worker, session and incarnation and the target
// Worker and session alone, in the form of a UUIDv7.
func ConvertedGrantID(sourceWorker, session, incarnation, targetWorker, targetSession string) string {
	sum := sha256.Sum256([]byte("minion converted grant\x00" + sourceWorker + "\x00" + session + "\x00" + incarnation +
		"\x00" + targetWorker + "\x00" + targetSession))
	b := sum[:16]
	b[6] = b[6]&0x0f | 0x70
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// openNow is the time of the clock the database was opened with, in unix
// milliseconds.
func (s *Store) openNow() int64 {
	if s.clock != nil {
		return UnixMS(s.clock())
	}
	return NowMS()
}
