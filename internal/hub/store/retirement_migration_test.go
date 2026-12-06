package store

import (
	"bytes"
	"context"
	"testing"
)

// TestRetirementMigration (epic E6, items M8 and H33): migration 0049 revokes
// every reusable invitation key a person created, keeps the one-time keys and
// the row of the infrastructure key file, drops the pairing tables, and leaves
// the Workers that were paired with a pairing code as they are, so that they
// reconnect. The revocations reach the withdrawal list at the next start.
func TestRetirementMigration(t *testing.T) {
	dir := t.TempDir()
	old := openBefore(t, dir, "0049")
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := old.DB().ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	keys := []struct {
		id, mode, source string
		revoked          int
	}{
		{"k-reusable", "reusable", "user", 0},
		{"k-reusable-revoked", "reusable", "user", 1},
		{"k-one-time", "one_time", "user", 0},
		{"k-infra", "reusable", "infra_file", 0},
	}
	for _, k := range keys {
		var maxUses, revokedAt any
		if k.mode == "one_time" {
			maxUses = 1
		}
		if k.revoked == 1 {
			revokedAt = 7
		}
		exec(`INSERT INTO invitation_keys (id, secret_hash, mode, kind, ttl, creator_id, created_at, max_uses, revoked, revoked_at, source)
		      VALUES (?, randomblob(32), ?, 'private', 'unlimited', 'u1', 1, ?, ?, ?, ?)`, k.id, k.mode, maxUses, k.revoked, revokedAt, k.source)
	}
	// A Worker paired with a pairing code, its used code and a pending one.
	exec(`INSERT INTO workers (id, worker_pub, name, owner_id, kind, created_at, first_connected_at) VALUES ('w1', ?, 'paired', 'u1', 'private', 5, 6)`, pub(1))
	exec(`INSERT INTO used_pairing_codes (code_digest, used_at, pairing_id, worker_pub, worker_id, owner_id, expires_at) VALUES ('d1', 5, 'ABCD', ?, 'w1', 'u1', 9)`, pub(1))
	exec(`INSERT INTO pending_pairings (pairing_id, status, created_at, expires_at) VALUES ('EFGH', 'pending', 5, 9)`)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := openCached(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for _, k := range keys {
		var revoked bool
		var revokedAt *int64
		if err := s.DB().QueryRowContext(ctx, `SELECT revoked, revoked_at FROM invitation_keys WHERE id = ?`, k.id).Scan(&revoked, &revokedAt); err != nil {
			t.Fatal(err)
		}
		switch k.id {
		case "k-reusable":
			if !revoked || revokedAt == nil || *revokedAt <= 0 {
				t.Errorf("%s: revoked %v at %v, want revoked by the migration", k.id, revoked, revokedAt)
			}
		case "k-reusable-revoked":
			if !revoked || revokedAt == nil || *revokedAt != 7 {
				t.Errorf("%s: revoked %v at %v, want the earlier revocation kept", k.id, revoked, revokedAt)
			}
		default:
			if revoked {
				t.Errorf("%s was revoked by the migration", k.id)
			}
		}
	}
	for _, table := range []string{"pending_pairings", "used_pairing_codes"} {
		var n int
		if err := s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n); err != nil || n != 0 {
			t.Errorf("table %s: %d, %v; want it dropped", table, n, err)
		}
	}
	w, err := s.WorkerByPub(ctx, pub(1))
	if err != nil || w.ID != "w1" || w.Name != "paired" || w.FirstConnectedAt != 6 || !bytes.Equal(w.Pub, pub(1)) {
		t.Fatalf("the paired Worker = %+v, %v", w, err)
	}

	if _, err := s.ApplyWithdrawals(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := ReadWithdrawals(dir)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, wd := range list {
		if wd.Kind == WithdrawalInvitationKeyRevoked {
			listed[wd.ID] = true
		}
	}
	if !listed["k-reusable"] || listed["k-one-time"] || listed["k-infra"] {
		t.Errorf("withdrawal list %+v: want the revoked reusable key and neither the one-time key nor the infrastructure key", list)
	}
}
