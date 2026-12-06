package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

// Migration 0047: a new database starts with the policy revision 1, the
// smallest serial of an access map, and the Hub value is no panel setting.
func TestPolicyRevisionStartsAtOne(t *testing.T) {
	s := openSettingsStore(t)
	ctx := context.Background()
	if v, err := s.PolicyRevision(ctx); err != nil || v != 1 {
		t.Fatalf("revision = %d, %v; want 1", v, err)
	}
	if list, err := s.ListSettings(ctx); err != nil || len(list) != 0 {
		t.Fatalf("settings = %+v, %v; want none", list, err)
	}
	if rec, ok, err := s.GetSetting(ctx, PolicyRevisionKey); err != nil || !ok || rec.Value != "1" {
		t.Fatalf("stored value = %+v, %v, %v", rec, ok, err)
	}
}

// Every mark takes the next revision; inside the transaction of a change it
// commits or rolls back with that change.
func TestPolicyRevisionNext(t *testing.T) {
	s := openSettingsStore(t)
	ctx := context.Background()
	if v, err := s.NextPolicyRevision(ctx); err != nil || v != 2 {
		t.Fatalf("next = %d, %v; want 2", v, err)
	}
	failed := errors.New("the change failed")
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if v, err := s.NextPolicyRevisionTx(ctx, tx); err != nil || v != 3 {
			t.Fatalf("next in the transaction = %d, %v; want 3", v, err)
		}
		return failed
	})
	if !errors.Is(err, failed) {
		t.Fatalf("transaction: %v", err)
	}
	if v, err := s.PolicyRevision(ctx); err != nil || v != 2 {
		t.Fatalf("after a rollback = %d, %v; want 2", v, err)
	}
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := s.NextPolicyRevisionTx(ctx, tx); err != nil {
			return err
		}
		v, err := s.PolicyRevisionTx(ctx, tx)
		if err != nil || v != 3 {
			t.Errorf("read in the transaction = %d, %v; want 3", v, err)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if v, err := s.PolicyRevision(ctx); err != nil || v != 3 {
		t.Fatalf("after a commit = %d, %v; want 3", v, err)
	}
	if list, err := s.ListSettings(ctx); err != nil || len(list) != 0 {
		t.Fatalf("settings = %+v, %v; want none", list, err)
	}
}

// A database without the row reads as the start and goes on from it; a value
// that is not a revision is an error, never a serial.
func TestPolicyRevisionWithoutTheRow(t *testing.T) {
	s := openSettingsStore(t)
	ctx := context.Background()
	if _, err := s.DB().ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, PolicyRevisionKey); err != nil {
		t.Fatal(err)
	}
	if v, err := s.PolicyRevision(ctx); err != nil || v != 1 {
		t.Fatalf("revision without the row = %d, %v; want 1", v, err)
	}
	if v, err := s.NextPolicyRevision(ctx); err != nil || v != 2 {
		t.Fatalf("next without the row = %d, %v; want 2", v, err)
	}
	for _, bad := range []string{"0", "-1", "x", "9223372036854775808"} {
		if _, err := s.DB().ExecContext(ctx, `UPDATE settings SET value = ? WHERE key = ?`, bad, PolicyRevisionKey); err != nil {
			t.Fatal(err)
		}
		if v, err := s.PolicyRevision(ctx); err == nil {
			t.Errorf("value %q read as %d", bad, v)
		}
		if v, err := s.NextPolicyRevision(ctx); err == nil {
			t.Errorf("value %q went on to %d", bad, v)
		}
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE settings SET value = ? WHERE key = ?`, "9223372036854775807", PolicyRevisionKey); err != nil {
		t.Fatal(err)
	}
	if v, err := s.NextPolicyRevision(ctx); err == nil {
		t.Errorf("the last revision went on to %d", v)
	}
}
