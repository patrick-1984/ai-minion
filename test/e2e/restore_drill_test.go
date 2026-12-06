//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/cli"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/proto"
	wagent "github.com/patrick-1984/ai-minion/internal/worker/agent"
)

// TestRestoreDrill is the restore drill of epic E7 (G15) on the real Hub
// endpoint with its enrollment modes and the real Worker connector. A backup
// is taken; after it a Worker is removed while it is offline, a Worker that
// enrolled after the backup is removed, an API key, a grant and an invitation
// are revoked and a code is used. "minion hub restore" of that backup into
// the Hub's data directory, with no further option, withdraws each again and
// names them; the Hub then starts and serves at once. The removed Workers get
// the signed revoke when they connect, the key of the Worker that had no row
// in the backup cannot enroll again, and the used code enrolls no one.
func TestRestoreDrill(t *testing.T) {
	h := newCompatHub(t, true)
	ctx := context.Background()
	if _, err := h.st.DB().ExecContext(ctx, `INSERT INTO user_roles (user_id, role, source) VALUES ('alice', 'user', 'local')`); err != nil {
		t.Fatal(err)
	}

	// Before the backup: Worker A has been online and is offline now; an API
	// key, a grant, an invitation key and a code exist.
	a := newRemovalWorker(t, h.connHub)
	rowA := h.enrol(a.key.Public(), "pi-a")
	a.start(h.connHub, true)
	eventually(t, "Worker A to be online", func() bool { return h.service().Registry().IsOnline(rowA.ID) })
	a.stop()
	eventually(t, "Worker A to be offline", func() bool { return !h.service().Registry().IsOnline(rowA.ID) })
	key := store.APIKeyRow{ID: store.NewID(), OwnerID: "alice", Name: "ci", Hash: bytes.Repeat([]byte{5}, 32), Hint: "abcdefgh",
		Actions: []string{"read"}, CreatedAt: store.UnixMS(time.Now()), Scopes: []store.APIKeyScopeRow{{Kind: "worker", WorkerID: rowA.ID}}}
	if err := h.st.CreateAPIKey(ctx, key, nil); err != nil {
		t.Fatal(err)
	}
	var grantWorkers []store.WorkerRow
	for i, name := range []string{"src", "dst"} {
		w := store.WorkerRow{ID: store.NewID(), Pub: bytes.Repeat([]byte{byte(40 + i)}, 32), Name: name, OwnerID: "alice",
			Kind: store.WorkerKindPrivate, CreatedAt: store.UnixMS(time.Now())}
		if err := h.st.InsertWorker(ctx, nil, w); err != nil {
			t.Fatal(err)
		}
		grantWorkers = append(grantWorkers, w)
	}
	g, err := h.st.PutSessionGrant(ctx, store.SessionGrantRow{SourceWorkerID: grantWorkers[0].ID, SourceSession: "boss",
		TargetWorkerID: grantWorkers[1].ID, Level: 1, Authority: store.GrantAuthorityOwner, GrantedBy: "alice",
		SourceOwnerID: "alice", TargetOwnerID: "alice", UpdatedAt: store.UnixMS(time.Now())}, 0, store.GrantWrite{ActorID: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	inv := store.InvitationRow{ID: store.NewID(), SecretHash: bytes.Repeat([]byte{6}, 32), Name: "lab", Mode: store.InvitationReusable,
		Kind: store.WorkerKindPrivate, TTL: "1h", CreatorID: "alice", CreatedAt: store.UnixMS(time.Now()),
		ExpiresAt: store.UnixMS(time.Now().Add(time.Hour))}
	if err := h.st.InsertInvitation(ctx, inv); err != nil {
		t.Fatal(err)
	}
	code := h.code(t)
	codeRow, err := h.st.InvitationCodeByPairingID(ctx, code.PairingID())
	if err != nil {
		t.Fatal(err)
	}

	archive := filepath.Join(t.TempDir(), "hub.tar.gz")
	if _, err := store.Backup(ctx, h.dir, archive, "e2e"); err != nil {
		t.Fatal(err)
	}

	// After the backup.
	d := newRemovalWorker(t, h.connHub)
	rowD := h.enrol(d.key.Public(), "pi-d")
	rm := newRemover(t, h.connHub, time.Second)
	for _, id := range []string{rowA.ID, rowD.ID} {
		if _, err := rm.Remove(ctx, workers.RemoveActor{ID: "owner-1"}, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.st.RevokeAPIKey(ctx, key.ID, store.UnixMS(time.Now()), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.RevokeSessionGrant(ctx, g.ID, g.Revision, store.GrantWrite{ActorID: "alice"}); err != nil {
		t.Fatal(err)
	}
	if err := h.st.RevokeInvitation(ctx, inv.ID, store.UnixMS(time.Now())); err != nil {
		t.Fatal(err)
	}
	if _, err := newCodeWorker(t, h.url()).Enroll(ctx, code); err != nil {
		t.Fatalf("enrollment with the code: %v", err)
	}

	// The Hub is stopped and the backup restored into its data directory.
	h.stop()
	h.mu.Lock()
	addr := h.addr
	h.mu.Unlock()
	if err := h.st.Close(); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := cli.Execute(ctx, []string{"hub", "restore", "--data-dir", h.dir, "--force", archive}, &out, &errOut); code != 0 {
		t.Fatalf("minion hub restore: exit %d: %s", code, errOut.String())
	}
	want := "Withdrawal list (withdrawals.log): 6 applied again (api_key_revoked 1, grant_revoked 1, invitation_code_used 1, " +
		"invitation_key_revoked 1, worker_removed 2), 0 added from the restored database."
	if !strings.Contains(out.String(), want) {
		t.Fatalf("restore output = %q, want %q", out.String(), want)
	}

	// The Hub starts on the restored data directory: it applies the list
	// first, which finds nothing left to do, then serves at once.
	st, err := store.Open(h.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if applied, err := st.ApplyWithdrawals(ctx); err != nil || applied.Total() != 0 || applied.Added != 0 {
		t.Fatalf("the list applied at the start = %+v, %v; want nothing left", applied, err)
	}
	h.st = st
	h.onStart = func(svc *workers.Service) {
		enr, err := workers.NewEnroller(workers.EnrollConfig{Store: st, HubFingerprint: svc.Identity().Fingerprint()})
		if err != nil {
			t.Fatal(err)
		}
		if err := workers.RegisterEnroller(svc.Handler(), enr); err != nil {
			t.Fatal(err)
		}
		if err := workers.RegisterCodeEnroller(svc.Handler(), enr); err != nil {
			t.Fatal(err)
		}
	}
	h.start(addr)

	for name, w := range map[string]*removalWorker{"A (removed while offline)": a, "D (enrolled and removed after the backup)": d} {
		w.start(h.connHub, true)
		eventually(t, "Worker "+name+" to get the revoke and wipe its enrollment", func() bool { return !w.enrolled() })
		eventually(t, "Worker "+name+" to idle", func() bool { return w.conn.Status().State == wagent.ConnIdle })
	}
	if _, err := st.WorkerByID(ctx, rowA.ID); !errors.Is(err, store.ErrWorkerNotFound) {
		t.Errorf("Worker A has a row: %v", err)
	}
	if ts, err := st.TombstoneByPub(ctx, d.key.Public()); err != nil || ts.WorkerID != rowD.ID {
		t.Errorf("tombstone of Worker D = %+v, %v", ts, err)
	}
	fresh := h.preUpgradeKey(t, 0, store.InvitationReusable)
	if typ, body := enrollOld(t, h.url(), h.fpr(), d.key, "pi-d", secretOf(t, fresh)); typ != proto.TypeRevoke {
		t.Errorf("the key of Worker D enrolled again: %s %s", typ, body)
	}
	if k, err := st.APIKeyByID(ctx, key.ID); err != nil || k.RevokedAt == 0 {
		t.Errorf("API key = %+v, %v", k, err)
	}
	if _, err := st.SessionGrant(ctx, g.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the revoked grant is back: %v", err)
	}
	if got, err := st.InvitationByID(ctx, inv.ID); err != nil || !got.Revoked {
		t.Errorf("invitation key = %+v, %v", got, err)
	}
	if got, err := st.InvitationCodeByID(ctx, codeRow.ID); err != nil || got.Uses != 1 || got.Sealed {
		t.Errorf("code = %+v, %v", got, err)
	}
	// The list of the Hub shows the code as used, as before the restore.
	codeSvc, err := workers.NewInvitations(workers.InvitationsConfig{Store: st, HubFingerprint: h.fpr()})
	if err != nil {
		t.Fatal(err)
	}
	codes, err := codeSvc.ListCodes(ctx, workers.InvitationCaller{UserID: "alice", Actor: "alice"}, false)
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, c := range codes {
		if c.ID == codeRow.ID {
			listed = true
			if c.State != workers.CodeUsed {
				t.Errorf("the restored code is listed as %s, want %s", c.State, workers.CodeUsed)
			}
		}
	}
	if !listed {
		t.Error("the restored code is not listed")
	}
	if _, err := newCodeWorker(t, h.url()).Enroll(ctx, code); err == nil {
		t.Error("the code used after the backup enrolled a second Worker")
	}
}
