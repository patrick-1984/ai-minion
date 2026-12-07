package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
)

// Change marks of the access maps (epic E4, change map items H18 and H19).
// Every change of a stored fact that an access map is built from marks the
// Workers whose map it changes: inside the transaction of the change it takes
// the next policy revision, and after the commit the policy observer is told
// which Workers were marked. A change that rolls back marks nothing and takes
// no revision. A transaction takes one revision, however many marks it makes.
// A mark that is no database change (a grant or an API key that expires) takes
// a revision in a transaction of its own ([Store.MarkPolicy]).

// PolicyMark is one committed change of the facts of the access maps.
type PolicyMark struct {
	// Revision is the policy revision the change took.
	Revision uint64
	// All marks every Worker.
	All bool
	// Workers are the marked Workers when All is false.
	Workers []string
}

// Marks reports whether m marks the Worker workerID.
func (m PolicyMark) Marks(workerID string) bool {
	return m.All || slices.Contains(m.Workers, workerID)
}

// PolicyObserver is told about every committed [PolicyMark], after the
// commit, by the goroutine that committed. It must not block.
type PolicyObserver func(PolicyMark)

// SetPolicyObserver makes obs see every change mark this store commits; nil
// stops it.
func (s *Store) SetPolicyObserver(obs PolicyObserver) {
	if obs == nil {
		s.policyObs.Store(nil)
		return
	}
	s.policyObs.Store(&obs)
}

// errMarkOutsideTx refuses a mark on a transaction that [Tx] did not start:
// its observer could not wait for the commit.
var errMarkOutsideTx = errors.New("store: a policy mark needs a transaction of Store.Tx")

// MarkPolicyTx marks, inside tx, the Workers whose access map the change of tx
// affects: every Worker (all) or workers. The first mark of tx takes the next
// policy revision in tx; a later one adds its Workers to that mark. The
// observer is told once tx committed. tx must be a transaction of [Store.Tx].
func (s *Store) MarkPolicyTx(ctx context.Context, tx *sql.Tx, all bool, workers ...string) error {
	v, ok := pending.Load(tx)
	if !ok {
		return errMarkOutsideTx
	}
	h := v.(*commitHooks)
	h.mu.Lock()
	m := h.mark
	h.mu.Unlock()
	if m == nil {
		rev, err := s.NextPolicyRevisionTx(ctx, tx)
		if err != nil {
			return err
		}
		m = &PolicyMark{Revision: rev}
		h.mu.Lock()
		h.mark = m
		h.fns = append(h.fns, func() { s.tellPolicy(*m) })
		h.mu.Unlock()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	m.All = m.All || all
	for _, w := range workers {
		if w != "" && !slices.Contains(m.Workers, w) {
			m.Workers = append(m.Workers, w)
		}
	}
	return nil
}

// MarkPolicy is [Store.MarkPolicyTx] in a transaction of its own, for a mark
// that is no database change: a grant or an API key that expires.
func (s *Store) MarkPolicy(ctx context.Context, all bool, workers ...string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error { return s.MarkPolicyTx(ctx, tx, all, workers...) })
}

func (s *Store) tellPolicy(m PolicyMark) {
	if obs := s.policyObs.Load(); obs != nil {
		m.Workers = slices.Clone(m.Workers)
		(*obs)(m)
	}
}

// markGrantsTx marks the target Workers of grants.
func (s *Store) markGrantsTx(ctx context.Context, tx *sql.Tx, grants ...SessionGrantRow) error {
	if len(grants) == 0 {
		return nil
	}
	targets := make([]string, 0, len(grants))
	for _, g := range grants {
		targets = append(targets, g.TargetWorkerID)
	}
	return s.MarkPolicyTx(ctx, tx, false, targets...)
}

// markKeyTx marks the Workers the scope of an API key reaches: every Worker
// for the scope everything, the Workers of a user for a user resource, the
// Worker of a Worker or session resource. A key has an entry only in the map
// of such a Worker, and the Worker that holds a bound key is listed only there.
func (s *Store) markKeyTx(ctx context.Context, tx *sql.Tx, scopes []APIKeyScopeRow) error {
	var workers []string
	for _, sc := range scopes {
		switch sc.Kind {
		case "everything":
			return s.MarkPolicyTx(ctx, tx, true)
		case "user":
			rows, err := tx.QueryContext(ctx, `SELECT id FROM workers WHERE owner_id = ?`, sc.UserID)
			if err != nil {
				return fmt.Errorf("store: read the Workers of a key scope: %w", err)
			}
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					_ = rows.Close()
					return fmt.Errorf("store: read the Workers of a key scope: %w", err)
				}
				workers = append(workers, id)
			}
			_ = rows.Close()
			if err := rows.Err(); err != nil {
				return fmt.Errorf("store: read the Workers of a key scope: %w", err)
			}
		default:
			workers = append(workers, sc.WorkerID)
		}
	}
	return s.MarkPolicyTx(ctx, tx, false, workers...)
}

// keyScopesTx reads the scope rows of one API key inside tx.
func keyScopesTx(ctx context.Context, tx *sql.Tx, keyID string) ([]APIKeyScopeRow, error) {
	rows, err := tx.QueryContext(ctx, `SELECT kind, user_id, worker_id, session_name FROM api_key_scopes WHERE key_id = ?`, keyID)
	if err != nil {
		return nil, fmt.Errorf("store: read API key scopes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []APIKeyScopeRow
	for rows.Next() {
		var sc APIKeyScopeRow
		if err := rows.Scan(&sc.Kind, &sc.UserID, &sc.WorkerID, &sc.SessionName); err != nil {
			return nil, fmt.Errorf("store: read API key scope: %w", err)
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}
