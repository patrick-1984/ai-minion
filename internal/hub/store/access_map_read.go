package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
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
}

// AccessMapUser is a user account with its effective role ("admin", "user"
// or "": no access) and its state.
type AccessMapUser struct {
	ID       string
	Username string
	Role     string
	Active   bool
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
	out := AccessMapFacts{PreviewOnly: map[string]bool{}}
	var err error
	if out.Revision, err = s.PolicyRevisionTx(ctx, tx); err != nil {
		return out, err
	}
	keyIndex := map[string]int{}
	steps := []struct {
		query string
		scan  func(*sql.Rows) error
	}{
		{`SELECT ` + workerColumns + `, preview_only FROM workers WHERE approval = 'approved' ORDER BY id`, func(r *sql.Rows) error {
			var w WorkerRow
			var preview bool
			if err := r.Scan(&w.ID, &w.Pub, &w.Name, &w.OwnerID, &w.Kind, &w.CreatedAt, &w.Pending, &w.EnrollAddr, &w.ApprovedAt,
				&w.ApprovedBy, &w.FirstConnectedAt, &w.HubCheck, &w.InvitationCodeID, &preview); err != nil {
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
	}
	for _, st := range steps {
		if err := accessRows(ctx, tx, st.query, st.scan); err != nil {
			return out, err
		}
	}
	return out, nil
}
