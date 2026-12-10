package store

// The two states of a Hub database in v0.34.0 (one access model, DESIGN 3.3):
//
//   - converted: the master sessions, acceptances and bound nominations were
//     converted into session grants (access_convert.go), and the marker row of
//     access_conversion records it. The grants alone decide; the old tables
//     stay in the database, unread, until the removal release drops them.
//   - not converted: the conversion check failed, or the operator deferred
//     the conversion. The old rules decide exactly as in v0.33, except that a
//     converted grant revoked earlier (its stable id on the withdrawal list,
//     after a restore of an older backup) is skipped.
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
	"sync"
	"sync/atomic"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// accessModel is the state of the database, kept by the Store.
type accessModel struct {
	converted atomic.Bool
	mu        sync.RWMutex
	// oldRules is why a database that is not converted runs on the old rules
	// ("" before the Hub decided).
	oldRules string
	// withdrawn are the stable ids of converted grants that are on the
	// withdrawal list, and pairs their pairs: the old readers skip every pair
	// that overlaps one.
	withdrawn map[string]bool
	pairs     []GrantPair
}

// AccessConverted reports whether the database was converted to the one
// access model: then the grants alone decide, and the old minion-control and
// bound-master tables are not read by any decision.
func (s *Store) AccessConverted() bool { return s.access.converted.Load() }

// AccessOldRulesReason is why a database that is not converted runs on the old
// rules ("" when it is converted or nothing was decided yet).
func (s *Store) AccessOldRulesReason() string {
	if s.AccessConverted() {
		return ""
	}
	s.access.mu.RLock()
	defer s.access.mu.RUnlock()
	return s.access.oldRules
}

// SetAccessOldRules records why the database stays on the old rules, and the
// converted grants that were withdrawn (w.Withdrawn ids and w.Pairs; the old
// readers skip every pair they cover). The Hub calls it when it starts
// without converting.
func (s *Store) SetAccessOldRules(reason string, w ConvertWithdrawn) {
	s.access.mu.Lock()
	defer s.access.mu.Unlock()
	s.access.oldRules = reason
	s.access.withdrawn, s.access.pairs = w.IDs, w.Pairs
}

// ConvertWithdrawn are the grants on the withdrawal list as the conversion
// and the old rules use them: every revoked grant id, and the pairs of the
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

// withdrawnNow is the withdrawn grants of a database on the old rules.
func (s *Store) withdrawnNow() ConvertWithdrawn {
	s.access.mu.RLock()
	defer s.access.mu.RUnlock()
	return ConvertWithdrawn{IDs: s.access.withdrawn, Pairs: s.access.pairs}
}

// hasConvertWithdrawn reports whether any pair is withdrawn.
func (s *Store) hasConvertWithdrawn() bool {
	s.access.mu.RLock()
	defer s.access.mu.RUnlock()
	return len(s.access.withdrawn) > 0 || len(s.access.pairs) > 0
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

// skipWithdrawnTargets leaves out of the computed targets of a nomination the
// pairs whose converted grant is on the withdrawal list: a database restored
// from before its conversion and run on the old rules does not bring back a
// reach that was revoked as a grant.
func (s *Store) skipWithdrawnTargets(worker, session, incarnation string, targets []controlResource) []controlResource {
	if s.AccessConverted() || !s.hasConvertWithdrawn() {
		return targets
	}
	w := s.withdrawnNow()
	kept := targets[:0:0]
	for _, t := range targets {
		name := t.SessionName
		if t.Kind == ops.KeyResourceWorker {
			name = ""
		}
		if w.Covers(worker, session, incarnation, t.WorkerID, name) {
			continue
		}
		kept = append(kept, t)
	}
	return kept
}
