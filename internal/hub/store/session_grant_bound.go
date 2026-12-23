package store

// Verified session grants (DESIGN section 6): a grant whose
// source_incarnation is not empty belongs to one kernel-proven terminal
// incarnation of its source session. This file binds and unbinds a grant and
// reads the verified grants for the bound-master lane.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// BindSessionGrant ties the grant to one prepared terminal of its source
// session: an incarnation id makes it Verified, "" makes it Claimed again.
// The revision is checked, both Workers' owners are pinned and the revision
// goes up. The acting user w.ActorID must be, in the same transaction, an
// active administrator or the active owner of both Workers, else
// [ErrGrantAuthority]; the audit row of w (old = the grant before, now = the
// grant as stored) commits with the change. A second grant for the same
// source (with that incarnation) and target returns [ErrGrantExists]. Tying
// clears the pipe box; untying clears the file and app boxes.
func (s *Store) BindSessionGrant(ctx context.Context, id, incarnation string, ifRevision uint64, w GrantWrite) (SessionGrantRow, error) {
	var out SessionGrantRow
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = s.bindSessionGrantTx(ctx, tx, id, incarnation, ifRevision, w)
		return err
	})
	if err != nil {
		return SessionGrantRow{}, err
	}
	return out, nil
}

// GrantRef names one grant at the revision a caller looked at.
type GrantRef struct {
	ID         string
	IfRevision uint64
}

// BindSessionGrants ties several grants of one source session to the same
// terminal (or unties them), each as [Store.BindSessionGrant] does, in one
// transaction: all of them change or none does (owner decision D4, "tie all
// grants of this session"). Every grant must name the same source Worker and
// session. A grant that is tied to that terminal already is left as it is.
// The request receipt is w.ReceiptMany of the rows (w.Receipt is not used);
// the rows are returned in the order given.
func (s *Store) BindSessionGrants(ctx context.Context, refs []GrantRef, incarnation string, w GrantWrite) ([]SessionGrantRow, error) {
	if len(refs) == 0 {
		return nil, fmt.Errorf("%w: no grant", ErrGrantInvalid)
	}
	var out []SessionGrantRow
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		out = make([]SessionGrantRow, 0, len(refs))
		one := w
		one.Receipt = nil
		var worker, session string
		for i, r := range refs {
			cur, err := sessionGrantByID(ctx, tx, r.ID)
			if err != nil {
				return err
			}
			if i == 0 {
				worker, session = cur.SourceWorkerID, cur.SourceSession
			} else if cur.SourceWorkerID != worker || cur.SourceSession != session {
				return fmt.Errorf("%w: the grants are not of one source session", ErrGrantInvalid)
			}
			if cur.SourceIncarnation == incarnation {
				if cur.Revision != r.IfRevision {
					return ErrGrantRevision
				}
				out = append(out, cur)
				continue
			}
			g, err := s.bindSessionGrantTx(ctx, tx, r.ID, incarnation, r.IfRevision, one)
			if err != nil {
				return err
			}
			out = append(out, g)
		}
		if w.ReceiptMany == nil {
			return nil
		}
		r, err := w.ReceiptMany(out)
		if err != nil || r == nil {
			return err
		}
		if r.CreatedAt == 0 {
			r.CreatedAt = time.Now().UnixMilli()
		}
		_, err = putOpRequestTx(ctx, tx, *r)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// bindSessionGrantTx is [Store.BindSessionGrant] inside tx.
func (s *Store) bindSessionGrantTx(ctx context.Context, tx *sql.Tx, id, incarnation string, ifRevision uint64, w GrantWrite) (SessionGrantRow, error) {
	cur, err := sessionGrantByID(ctx, tx, id)
	if err != nil {
		return SessionGrantRow{}, err
	}
	if ifRevision == 0 || cur.Revision != ifRevision {
		return SessionGrantRow{}, ErrGrantRevision
	}
	if !cur.NamedSource() {
		// A tie names one source session; a Worker-wide or everyone grant
		// has none.
		return SessionGrantRow{}, fmt.Errorf("%w: only a grant for one named source session can be tied", ErrGrantInvalid)
	}
	if err := pinGrantOwners(ctx, tx, cur); err != nil {
		return SessionGrantRow{}, err
	}
	// Whoever owns both Workers may tie, whatever authority stands behind
	// the grant: tying changes the proof of the source only.
	may := cur
	may.Authority = GrantAuthorityOwner
	if err := grantActorMay(ctx, tx, w, may, false); err != nil {
		return SessionGrantRow{}, err
	}
	// A claimed grant carries no file authority: untying clears the file
	// transfer flags (files.v1) and the app install flag. Tying clears the
	// pipe box, which needs a grant that is not tied (v0.34.0).
	if _, err := tx.ExecContext(ctx, `UPDATE session_grant SET source_incarnation = ?1,
		files_pull = CASE WHEN ?1 = '' THEN 0 ELSE files_pull END, files_push = CASE WHEN ?1 = '' THEN 0 ELSE files_push END,
		apps_install = CASE WHEN ?1 = '' THEN 0 ELSE apps_install END, pipe = CASE WHEN ?1 <> '' THEN 0 ELSE pipe END,
		revision = revision + 1, updated_at = ?2 WHERE id = ?3 AND revision = ?4`, incarnation, time.Now().UnixMilli(), id, int64(ifRevision)); err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint") {
			return SessionGrantRow{}, ErrGrantExists
		}
		return SessionGrantRow{}, fmt.Errorf("store: bind session grant: %w", err)
	}
	out, err := sessionGrantByID(ctx, tx, id)
	if err != nil {
		return SessionGrantRow{}, err
	}
	if err := s.markGrantsTx(ctx, tx, out); err != nil {
		return SessionGrantRow{}, err
	}
	return out, w.audit(ctx, s, tx, &cur, out)
}

// VerifiedGrantSource is one terminal incarnation of a source session that
// holds at least one verified grant.
type VerifiedGrantSource struct {
	SessionName   string
	IncarnationID string
}

// VerifiedGrantSources lists the (session, incarnation) pairs of the Worker
// that hold a verified grant, while the Worker is approved and still enrolled
// with that owner and key. Suspended and expired grants are included; the
// call judges them.
func (s *Store) VerifiedGrantSources(ctx context.Context, workerID, ownerID string, workerPub []byte) ([]VerifiedGrantSource, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT g.source_session, g.source_incarnation FROM session_grant g
		JOIN workers w ON w.id = g.source_worker_id
		WHERE g.source_worker_id = ? AND g.source_incarnation <> '' AND g.source_owner_id = w.owner_id
		AND w.owner_id = ? AND w.worker_pub = ? AND w.approval = 'approved'
		ORDER BY g.source_session, g.source_incarnation`, workerID, ownerID, workerPub)
	if err != nil {
		return nil, fmt.Errorf("store: verified grant sources: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []VerifiedGrantSource
	for rows.Next() {
		var v VerifiedGrantSource
		if err := rows.Scan(&v.SessionName, &v.IncarnationID); err != nil {
			return nil, fmt.Errorf("store: verified grant sources: %w", err)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// VerifiedGrantCaller is the proven caller of the bound-master lane: one
// terminal incarnation of a session on an enrolled Worker.
type VerifiedGrantCaller struct {
	WorkerID      string
	OwnerID       string
	WorkerPub     []byte
	SessionName   string
	IncarnationID string
}

// VerifiedSessionGrants takes one store snapshot of the grants of the
// caller's incarnation: those pinned to it (legacy bound grants) and those
// whose source selector covers its session (by name, Worker or everyone) (expired and suspended rows included, the decision
// judges them). The source Worker must be enrolled as the caller says and its
// session shared, else [ErrWorkerOwnerChanged] or [ErrMasterCandidate]. With a
// target it is also the dispatch fence: the target Worker must be approved and
// owned as given, and at least one of the given sessions must be shared and
// covered by a grant that is usable at now (unix milliseconds: not suspended,
// not expired, owners as stored, an administrator behind an admin grant);
// otherwise [ErrMasterCandidate].
func (s *Store) VerifiedSessionGrants(ctx context.Context, c VerifiedGrantCaller, target *MasterTarget, now int64) ([]SessionGrantRow, error) {
	var out []SessionGrantRow
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		out = nil
		if err := grantSourceEnrollment(ctx, tx, c.WorkerID, c.OwnerID, c.WorkerPub); err != nil {
			return err
		}
		if c.IncarnationID == "" {
			return ErrMasterCandidate
		}
		if err := requireMasterShare(ctx, tx, c.WorkerID, []string{c.SessionName}); err != nil {
			return err
		}
		// The grants of this incarnation's session by name, by Worker or for
		// everyone (a prepared terminal uses an ordinary grant it matches),
		// and the legacy grants pinned to this very incarnation.
		rows, err := tx.QueryContext(ctx, `SELECT `+sessionGrantCols+` FROM session_grant
			WHERE `+grantSourceMatch("?3")+` ORDER BY created_at, id`,
			c.WorkerID, c.SessionName, c.IncarnationID)
		if err != nil {
			return fmt.Errorf("store: verified session grants: %w", err)
		}
		for rows.Next() {
			g, err := scanSessionGrant(rows)
			if err != nil {
				_ = rows.Close()
				return fmt.Errorf("store: verified session grants: %w", err)
			}
			out = append(out, g)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if target == nil {
			return nil
		}
		var owner string
		if err := tx.QueryRowContext(ctx, `SELECT owner_id FROM workers WHERE id = ? AND approval = 'approved'`, target.WorkerID).Scan(&owner); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrMasterCandidate
			}
			return err
		}
		if owner != target.OwnerID {
			return ErrMasterCandidate
		}
		admins := map[string]bool{}
		usable := func(g SessionGrantRow) (bool, error) {
			if g.TargetWorkerID != target.WorkerID || g.SuspendedAt != nil || g.ExpiresAt != nil && *g.ExpiresAt <= now ||
				g.Scope() != GrantSourceEveryone && g.SourceOwnerID != c.OwnerID || g.TargetOwnerID != owner {
				return false, nil
			}
			switch g.Authority {
			case GrantAuthorityOwner:
				return g.SourceOwnerID == g.TargetOwnerID, nil
			case GrantAuthorityAdmin:
				live, done := admins[g.GrantedBy]
				if !done {
					if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users u JOIN user_roles r ON r.user_id = u.id
						WHERE u.id = ? AND u.active = 1 AND r.role = 'admin')`, g.GrantedBy).Scan(&live); err != nil {
						return false, err
					}
					admins[g.GrantedBy] = live
				}
				return live, nil
			}
			return false, nil
		}
		if target.WorkerAction != "" {
			for _, g := range out {
				if !g.AllowsWorkerAction(target.WorkerAction) {
					continue
				}
				ok, err := usable(g)
				if err != nil || ok {
					return err
				}
			}
			return ErrMasterCandidate
		}
		var allowed []string
		for _, name := range target.Sessions {
			for _, g := range out {
				if g.TargetSession != "" && g.TargetSession != name {
					continue
				}
				ok, err := usable(g)
				if err != nil {
					return err
				}
				if ok {
					allowed = append(allowed, name)
					break
				}
			}
		}
		return requireMasterShare(ctx, tx, target.WorkerID, allowed)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// MasterTarget is a captured destination link and the shared session names
// relevant to the call. A session listing needs at least one allowed name.
type MasterTarget struct {
	WorkerID, OwnerID string
	Sessions          []string
	// WorkerAction names a device operation authenticated by a wildcard
	// grant instead of a target session's share.
	WorkerAction ops.Action
}

// AllowsWorkerAction checks the selector and flag on the same row. The
// caller must still check the grant's current authority.
func (g SessionGrantRow) AllowsWorkerAction(action ops.Action) bool {
	if g.TargetSession != "" {
		return false
	}
	switch action {
	case ops.ActionFileRead:
		return g.FilesPull && g.Level >= 1 && g.Level <= 3
	case ops.ActionFileWrite:
		return g.FilesPush && g.Level == 3
	case ops.ActionAppInstall:
		return g.AppsInstall && g.Level == 3
	}
	return false
}

// ErrMasterCandidate is returned when the prepared shared session of a
// verified call is no longer available (not shared, or not reported).
var ErrMasterCandidate = errors.New("the prepared shared session is no longer available")

// requireMasterShare checks, inside tx, that the Worker shares one of the
// names now (no pending restriction excludes it).
func requireMasterShare(ctx context.Context, tx *sql.Tx, workerID string, names []string) error {
	if len(names) == 0 {
		return ErrMasterCandidate
	}
	data, err := json.Marshal(names)
	if err != nil {
		return err
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM json_each(?1) choice
	 JOIN worker_share s ON s.worker_id=?2 WHERE
	 (s.mode='all' OR s.mode='select' AND choice.value IN (SELECT value FROM json_each(s.names)))
	 AND NOT EXISTS(SELECT 1 FROM worker_share_pending p WHERE p.worker_id=s.worker_id
	  AND NOT(p.mode='all' OR p.mode='select' AND choice.value IN (SELECT value FROM json_each(p.names)))))`, string(data), workerID).Scan(&allowed)
	if err == nil && !allowed {
		err = ErrMasterCandidate
	}
	return err
}
