package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// AccessUser is what the access read model needs of one account.
type AccessUser struct {
	Username string
	// Active: the account is active and holds a role, so its Workers may
	// make calls. Admin: it is also an administrator.
	Active, Admin bool
}

// AccessSnapshot is every durable fact the access matrix and the explainer
// are computed from, read at one moment.
type AccessSnapshot struct {
	Workers []WorkerRow
	Users   map[string]AccessUser
	Control map[string]WorkerControlRow
	Shares  map[string]ops.ShareDecl
	// Pending are the restrictive share changes that are dispatched and not
	// settled: a session one of them excludes does not count as shared.
	Pending []PendingShare
	Grants  []SessionGrantRow
	// Converted is true when the database carries the conversion marker of
	// the one access model (always, once the Hub started).
	Converted bool
}

// AccessSnapshot reads the access facts in one read-only transaction: every
// table is seen at the same commit, and the transaction never takes the write
// lock (it is a deferred BEGIN, unlike [Store.Tx]).
func (s *Store) AccessSnapshot(ctx context.Context) (AccessSnapshot, error) {
	var out AccessSnapshot
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, fmt.Errorf("store: access snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.readAccessSnapshot(ctx, tx, &out); err != nil {
		return AccessSnapshot{}, fmt.Errorf("store: access snapshot: %w", err)
	}
	out.Converted = s.AccessConverted()
	return out, nil
}

// accessRows runs one query of the snapshot and scans every row.
func accessRows(ctx context.Context, tx *sql.Tx, query string, scan func(*sql.Rows) error) error {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func accessShareRule(mode, names string) (ops.ShareRule, error) {
	r := ops.ShareRule{Mode: mode}
	if err := json.Unmarshal([]byte(names), &r.Names); err != nil {
		return r, err
	}
	if len(r.Names) == 0 {
		r.Names = nil
	}
	return r, nil
}

func (s *Store) readAccessSnapshot(ctx context.Context, tx *sql.Tx, out *AccessSnapshot) error {
	out.Users, out.Control, out.Shares = map[string]AccessUser{}, map[string]WorkerControlRow{}, map[string]ops.ShareDecl{}
	steps := []struct {
		query string
		scan  func(*sql.Rows) error
	}{
		{`SELECT ` + workerColumns + ` FROM workers ORDER BY name, id`, func(r *sql.Rows) error {
			w, err := scanWorker(r)
			out.Workers = append(out.Workers, w)
			return err
		}},
		{`SELECT u.id, u.username,
		   u.active = 1 AND EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = u.id),
		   u.active = 1 AND EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = u.id AND r.role = 'admin')
		  FROM users u`, func(r *sql.Rows) error {
			var id string
			var u AccessUser
			err := r.Scan(&id, &u.Username, &u.Active, &u.Admin)
			out.Users[id] = u
			return err
		}},
		{`SELECT worker_id, user_managed FROM worker_control`, func(r *sql.Rows) error {
			var c WorkerControlRow
			var um int
			err := r.Scan(&c.WorkerID, &um)
			c.UserManaged = um == 1
			out.Control[c.WorkerID] = c
			return err
		}},
		{`SELECT worker_id, mode, names, revision FROM worker_share`, func(r *sql.Rows) error {
			var id, mode, names string
			var rev int64
			if err := r.Scan(&id, &mode, &names, &rev); err != nil {
				return err
			}
			rule, err := accessShareRule(mode, names)
			out.Shares[id] = ops.ShareDecl{Rule: rule, Revision: uint64(rev)}
			return err
		}},
		{`SELECT seq, worker_id, mode, names, base_revision FROM worker_share_pending ORDER BY seq`, func(r *sql.Rows) error {
			var p PendingShare
			var seq, base int64
			var names string
			if err := r.Scan(&seq, &p.WorkerID, &p.Rule.Mode, &names, &base); err != nil {
				return err
			}
			rule, err := accessShareRule(p.Rule.Mode, names)
			p.Seq, p.BaseRevision, p.Rule = uint64(seq), uint64(base), rule
			out.Pending = append(out.Pending, p)
			return err
		}},
		{`SELECT ` + sessionGrantCols + ` FROM session_grant ORDER BY created_at, id`, func(r *sql.Rows) error {
			g, err := scanSessionGrant(r)
			out.Grants = append(out.Grants, g)
			return err
		}},
	}
	for _, st := range steps {
		if err := accessRows(ctx, tx, st.query, st.scan); err != nil {
			return err
		}
	}
	return nil
}
