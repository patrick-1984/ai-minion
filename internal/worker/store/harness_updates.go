package store

import (
	"context"
	"database/sql"
	"errors"
)

// HarnessUpdateRecord reads one row of the scheduled harness updates: a
// harness name or "hub" for the Hub's switch. A missing row is ("", false).
func (s *Store) HarnessUpdateRecord(ctx context.Context, name string) (string, bool, error) {
	var body string
	err := s.db.QueryRowContext(ctx, `SELECT body FROM harness_updates WHERE name=?`, name).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return body, true, nil
}

// SetHarnessUpdateRecord replaces one row of the scheduled harness updates.
func (s *Store) SetHarnessUpdateRecord(ctx context.Context, name, body string) error {
	if name == "" || len(name) > 32 || len(body) > 4096 {
		return errors.New("invalid harness update record")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO harness_updates(name, body) VALUES(?,?)
 ON CONFLICT(name) DO UPDATE SET body=excluded.body`, name, body)
	return err
}
