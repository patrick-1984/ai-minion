package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// AccessMapFacts are the stored facts the access maps of the Workers are built
// from (epic E4, change map items H16 and H17), read in one read-only
// transaction together with the policy revision, so that a map and its serial
// come from one snapshot.
type AccessMapFacts struct {
	// Revision is the policy revision of the snapshot.
	Revision uint64
	// Workers are the approved Workers.
	Workers []WorkerRow
	// PreviewOnly holds the approved Workers whose Hub-side preview_only
	// policy is on.
	PreviewOnly map[string]bool
	Users       []AccessMapUser
	// Keys are the API keys that are not revoked, with their scopes.
	Keys   []APIKeyRow
	Grants []SessionGrantRow
	// Nominations are the nominations by name and the active bound master
	// nominations of a Worker that is still enrolled as the binding says,
	// each with its computed targets.
	Nominations []AccessMapNomination
	Accepts     []AcceptRow
}

// AccessMapUser is a user account with its effective role ("admin", "user"
// or "": no access) and its state.
type AccessMapUser struct {
	ID       string
	Username string
	Role     string
	Active   bool
}

// AccessMapNomination is a nominated session with the targets the
// nomination computes (what [Store.SessionControl] and
// [Store.BoundMasterTargets] compute before their checks of the moment).
type AccessMapNomination struct {
	WorkerID    string
	SessionName string
	// Bound is true for a bound master nomination.
	Bound   bool
	Targets []ops.KeyResource
}

// AccessMapFacts reads the facts of the access maps and the policy revision in
// one read-only transaction (a deferred BEGIN that never takes the write lock).
func (s *Store) AccessMapFacts(ctx context.Context) (AccessMapFacts, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return AccessMapFacts{}, fmt.Errorf("store: access map facts: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	out, err := s.readAccessMapFacts(ctx, tx)
	if err != nil {
		return AccessMapFacts{}, fmt.Errorf("store: access map facts: %w", err)
	}
	return out, nil
}

func (s *Store) readAccessMapFacts(ctx context.Context, tx *sql.Tx) (AccessMapFacts, error) {
	return s.readAccessMapFactsAs(ctx, tx, s.AccessConverted())
}

// readAccessMapFactsAs reads the facts as a database in the state converted
// reads them: a converted one reads no nomination and no acceptance.
func (s *Store) readAccessMapFactsAs(ctx context.Context, tx *sql.Tx, converted bool) (AccessMapFacts, error) {
	out := AccessMapFacts{PreviewOnly: map[string]bool{}}
	var err error
	if out.Revision, err = s.PolicyRevisionTx(ctx, tx); err != nil {
		return out, err
	}
	keyIndex := map[string]int{}
	type named struct {
		worker, session, legacy, incarnation string
		bound                                bool
	}
	var nominated []named
	steps := []struct {
		query string
		scan  func(*sql.Rows) error
	}{
		{`SELECT ` + workerColumns + `, preview_only FROM workers WHERE approval = 'approved' ORDER BY id`, func(r *sql.Rows) error {
			var w WorkerRow
			var preview bool
			if err := r.Scan(&w.ID, &w.Pub, &w.Name, &w.OwnerID, &w.Kind, &w.CreatedAt, &w.Pending, &w.EnrollAddr, &w.ApprovedAt,
				&w.ApprovedBy, &w.FirstConnectedAt, &w.HubCheck, &preview); err != nil {
				return err
			}
			out.Workers = append(out.Workers, w)
			if preview {
				out.PreviewOnly[w.ID] = true
			}
			return nil
		}},
		{`SELECT u.id, u.username, u.active,
		   CASE WHEN EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = u.id AND r.role = 'admin') THEN 'admin'
		        WHEN EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = u.id) THEN 'user'
		        ELSE '' END
		  FROM users u ORDER BY u.id`, func(r *sql.Rows) error {
			var u AccessMapUser
			err := r.Scan(&u.ID, &u.Username, &u.Active, &u.Role)
			out.Users = append(out.Users, u)
			return err
		}},
		{`SELECT id, owner_id, name, actions, COALESCE(bound_worker_id, ''), COALESCE(expires_at, 0)
		  FROM api_keys WHERE revoked_at IS NULL ORDER BY id`, func(r *sql.Rows) error {
			var k APIKeyRow
			var actions string
			if err := r.Scan(&k.ID, &k.OwnerID, &k.Name, &actions, &k.BoundWorkerID, &k.ExpiresAt); err != nil {
				return err
			}
			k.Actions = strings.Split(actions, ",")
			keyIndex[k.ID] = len(out.Keys)
			out.Keys = append(out.Keys, k)
			return nil
		}},
		{`SELECT key_id, kind, user_id, worker_id, session_name FROM api_key_scopes
		  WHERE key_id IN (SELECT id FROM api_keys WHERE revoked_at IS NULL) ORDER BY key_id, kind, user_id, worker_id, session_name`, func(r *sql.Rows) error {
			var id string
			var sc APIKeyScopeRow
			if err := r.Scan(&id, &sc.Kind, &sc.UserID, &sc.WorkerID, &sc.SessionName); err != nil {
				return err
			}
			if i, ok := keyIndex[id]; ok {
				out.Keys[i].Scopes = append(out.Keys[i].Scopes, sc)
			}
			return nil
		}},
		{`SELECT ` + sessionGrantCols + ` FROM session_grant ORDER BY created_at, id`, func(r *sql.Rows) error {
			g, err := scanSessionGrant(r)
			out.Grants = append(out.Grants, g)
			return err
		}},
		{`SELECT worker_id, session_name, COALESCE(legacy_targets_json, '') FROM master_session ORDER BY worker_id, session_name`, func(r *sql.Rows) error {
			var n named
			err := r.Scan(&n.worker, &n.session, &n.legacy)
			nominated = append(nominated, n)
			return err
		}},
		// A bound nomination counts while it is active and its Worker is still
		// enrolled with the owner and the key of the binding (masterEnrollment).
		{`SELECT b.worker_id, b.session_name, b.legacy_targets_json, b.incarnation_id FROM bound_master_session b
		  JOIN workers w ON w.id = b.worker_id AND w.owner_id = b.owner_id AND w.worker_pub = b.worker_pub AND w.approval = 'approved'
		  WHERE b.active = 1 ORDER BY b.worker_id, b.session_name`, func(r *sql.Rows) error {
			n := named{bound: true}
			err := r.Scan(&n.worker, &n.session, &n.legacy, &n.incarnation)
			nominated = append(nominated, n)
			return err
		}},
	}
	if converted {
		// One access model (v0.34.0): the grants alone; the nominations and
		// acceptances are not read.
		steps = steps[:len(steps)-2]
	}
	for _, st := range steps {
		if err := accessRows(ctx, tx, st.query, st.scan); err != nil {
			return out, err
		}
	}
	if converted {
		return out, nil
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT target_worker_id, source_worker_id, sessions_json, created_by, created_at, files_pull, files_push, apps_install,
		 files_pull_bound, files_push_bound, apps_install_bound FROM control_accept ORDER BY target_worker_id, source_worker_id`)
	if err != nil {
		return out, err
	}
	out.Accepts, err = scanAccepts(rows)
	_ = rows.Close()
	if err != nil {
		return out, err
	}
	for _, n := range nominated {
		targets, err := controlTargetsFrom(ctx, tx, n.worker, n.legacy)
		if err != nil {
			return out, err
		}
		targets = s.skipWithdrawnTargets(n.worker, n.session, n.incarnation, targets)
		nom := AccessMapNomination{WorkerID: n.worker, SessionName: n.session, Bound: n.bound}
		for _, t := range targets {
			nom.Targets = append(nom.Targets, ops.KeyResource{Kind: t.Kind, WorkerID: t.WorkerID, SessionName: t.SessionName})
		}
		out.Nominations = append(out.Nominations, nom)
	}
	return out, nil
}
