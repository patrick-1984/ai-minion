package server

import (
	"context"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
)

// The identity provider's answer page shows a code's QR code with the warning
// of a code that approves at once from the start: the mode is read with the
// reveal's own authority (the creator, or an active admin), and not at all for
// anyone else (v0.35.0).
func TestRevealPanelReadsTheApprovalMode(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO users (id, username, active, created_at, updated_at) VALUES ('root', 'root', 1, 1, 1)`,
		`INSERT INTO users (id, username, active, created_at, updated_at) VALUES ('alice', 'alice', 1, 1, 1)`,
		`INSERT INTO users (id, username, active, created_at, updated_at) VALUES ('gone', 'gone', 0, 1, 1)`,
		`INSERT INTO user_roles (user_id, role, source) VALUES ('root', 'admin', 'local')`,
		`INSERT INTO user_roles (user_id, role, source) VALUES ('alice', 'user', 'local')`,
		`INSERT INTO user_roles (user_id, role, source) VALUES ('gone', 'admin', 'local')`,
	} {
		if _, err := st.DB().ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	key, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutHubIdentity(ctx, store.HubIdentityRow{Pub: key.Public(), Fingerprint: key.Fingerprint().String(), CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	inv, err := workers.NewInvitations(workers.InvitationsConfig{Store: st, HubFingerprint: key.Fingerprint()})
	if err != nil {
		t.Fatal(err)
	}
	atOnce, err := inv.CreateCode(ctx, workers.InvitationCaller{UserID: "root", Actor: "root", Admin: true}, workers.CodeCreateArgs{ApproveAtOnce: true})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := inv.CreateCode(ctx, workers.InvitationCaller{UserID: "alice", Actor: "alice"}, workers.CodeCreateArgs{})
	if err != nil {
		t.Fatal(err)
	}
	rv := invitationRevealer{inv: inv, users: st}
	for _, tc := range []struct {
		user, id   string
		atOnce, ok bool
	}{
		{"root", atOnce.ID, true, true},
		{"alice", plain.ID, false, true},
		{"root", plain.ID, false, true},    // an admin reads every user's codes
		{"alice", atOnce.ID, false, false}, // not hers
		{"gone", atOnce.ID, false, false},  // a deactivated account reads nothing
		{"nobody", plain.ID, false, false},
		{"root", "0190a1b2-c3d4-7e5f-8a6b-0000000000ff", false, false},
	} {
		if a, ok := rv.approvesAtOnce(ctx, tc.user, tc.id); a != tc.atOnce || ok != tc.ok {
			t.Errorf("approvesAtOnce(%s, %s) = %v, %v; want %v, %v", tc.user, tc.id, a, ok, tc.atOnce, tc.ok)
		}
	}
}
