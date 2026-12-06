//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	wagent "github.com/patrick-1984/ai-minion/internal/worker/agent"
)

// TestCompatE6 holds the two rows of the compatibility table for epic E6
// (retirement of the legacy admission paths; G11), against the real Hub with
// a data directory of the release before it, migrated by the Hub at its start:
//
//   - a Worker older than E1 enrolls with the infrastructure key file; a
//     reusable key issued before the upgrade is refused; a Worker that was
//     paired with a pairing code before the upgrade reconnects as before; a
//     one-time key from the Hub page still enrolls a thin client;
//   - a Worker of E1 to E5 that still has "worker pair" fails at the first
//     frame (the Hub closes the connection after the hello of mode
//     pair_code), while invitation codes and the registration work; the
//     operations pairing_claim and worker_pairing_reissue answer
//     unsupported_op.
func TestCompatE6(t *testing.T) {
	ctx := context.Background()

	t.Run("a Worker older than E1", func(t *testing.T) {
		paired := newWorkerKey(t)
		h := newE6Hub(t, paired)

		typ, body := enrollOld(t, h.url(), h.fpr(), newWorkerKey(t), "old-infra", secretOf(t, h.infra))
		if typ != proto.TypeWelcome {
			t.Fatalf("the infrastructure key file: %s %s", typ, body)
		}
		typ, body = enrollOld(t, h.url(), h.fpr(), newWorkerKey(t), "old-reusable", secretOf(t, h.reusable))
		var ef proto.ErrorFrame
		if typ != proto.TypeError || json.Unmarshal(body, &ef) != nil || ef.Code != proto.CodeInviteInvalid {
			t.Fatalf("a reusable key issued before the upgrade: %s %s", typ, body)
		}
		connectOld(t, h.compatHub, paired)
		if typ, body := enrollOld(t, h.url(), h.fpr(), newWorkerKey(t), "esp32", secretOf(t, h.pageKey(t))); typ != proto.TypeWelcome {
			t.Fatalf("a one-time key from the Hub page: %s %s", typ, body)
		}
	})

	t.Run("a Worker of E1 to E5 that still has worker pair", func(t *testing.T) {
		h := newE6Hub(t, nil)
		pairCodeHello(t, h.url())
		res, err := newCodeWorker(t, h.url()).Enroll(ctx, h.code(t))
		if err != nil || !res.Pending || res.Enrollment.Owner != "alice" {
			t.Fatalf("enrollment with a code: %+v %v", res, err)
		}

		idp := newE2IdP(t)
		prod := startE2Hub(t, idp)
		pairCodeHello(t, prod.url())
		w := newE2Worker(t, prod)
		w.until(t, func(v wagent.RegistrationView) bool { return v.State == proto.RegisterAwaitingApproval })
		prod.approve(t, w)
		w.registered(t, prod)
		for _, op := range []string{"pairing_claim", "worker_pairing_reissue"} {
			if code, body := prod.op(t, op, map[string]any{}); code == http.StatusOK || errCodeOf(body) != proto.CodeUnsupportedOp {
				t.Errorf("%s = %d %s", op, code, body)
			}
		}
	})
}

// e6Hub is a compatHub whose data directory was made by the release before
// E6 (schema 0048) and migrated by the Hub when it started.
type e6Hub struct {
	*compatHub
	// reusable is a reusable key of alice stored before the upgrade.
	reusable identity.InviteKey
}

// newE6Hub prepares a data directory of schema 0048 with alice, root, a
// reusable key of alice and, when paired is not nil, the Worker row of a
// Worker paired with a pairing code and its used code. It then starts the Hub
// on it, which applies migration 0049.
func newE6Hub(t *testing.T, paired *identity.Key) *e6Hub {
	t.Helper()
	dir := t.TempDir()
	old, err := store.Open(dir, store.WithMigrations(migrationsBefore(t, "0049"), "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO users (id, username, active, created_at, updated_at) VALUES ('alice', 'alice', 1, 1, 1)`,
		`INSERT INTO users (id, username, active, created_at, updated_at) VALUES ('root', 'root', 1, 1, 1)`,
		`INSERT INTO user_roles (user_id, role, source) VALUES ('root', 'admin', 'local')`,
	} {
		if _, err := old.DB().ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	// The row of a key keeps only the hash of its secret: the key is made for
	// any Hub here, and its secret is presented to this Hub below.
	reusable, err := identity.NewInviteKey(newWorkerKey(t).Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	hash := reusable.SecretHash()
	now := time.Now()
	if _, err := old.DB().ExecContext(ctx,
		`INSERT INTO invitation_keys (id, secret_hash, name, mode, kind, ttl, creator_id, created_at, expires_at)
		 VALUES (?, ?, 'before the upgrade', 'reusable', 'private', '1h', 'alice', ?, ?)`,
		store.NewID(), hash[:], store.UnixMS(now), store.UnixMS(now.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	if paired != nil {
		if _, err := old.DB().ExecContext(ctx,
			`INSERT INTO workers (id, worker_pub, name, owner_id, kind, created_at, first_connected_at) VALUES (?, ?, 'paired-pi', 'alice', 'private', 1, 2)`,
			store.NewID(), []byte(paired.Public())); err != nil {
			t.Fatal(err)
		}
		if _, err := old.DB().ExecContext(ctx,
			`INSERT INTO used_pairing_codes (code_digest, used_at) VALUES ('digest', 1)`); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ch := &connHub{t: t, dir: dir, st: st, cert: wrongNameCert(t)}
	ch.start("127.0.0.1:0")
	t.Cleanup(ch.stop)
	h := &e6Hub{compatHub: &compatHub{connHub: ch}, reusable: reusable}
	fpr := h.fpr()
	if h.infra, err = identity.NewInviteKey(fpr); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "infra.key")
	if err := os.WriteFile(path, []byte(h.infra.String()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	infra, err := workers.LoadInfraKey(path, fpr)
	if err != nil {
		t.Fatal(err)
	}
	if h.inv, err = workers.NewInvitations(workers.InvitationsConfig{Store: st, HubFingerprint: fpr}); err != nil {
		t.Fatal(err)
	}
	enr, err := workers.NewEnroller(workers.EnrollConfig{Store: st, HubFingerprint: fpr, Infra: infra, InfraOwner: "root"})
	if err != nil {
		t.Fatal(err)
	}
	if err := workers.RegisterEnroller(h.service().Handler(), enr); err != nil {
		t.Fatal(err)
	}
	if err := workers.RegisterCodeEnroller(h.service().Handler(), enr); err != nil {
		t.Fatal(err)
	}
	var tables int
	if err := st.DB().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('pending_pairings', 'used_pairing_codes')`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("pairing tables after the upgrade: %d, %v", tables, err)
	}
	return h
}

// migrationsDir is the directory of the Hub migrations in the repository.
const migrationsDir = "../../internal/hub/store/migrations"

// migrationsBefore returns the Hub migrations whose file names sort before
// below, as an fs for store.WithMigrations.
func migrationsBefore(t *testing.T, below string) fstest.MapFS {
	t.Helper()
	ents, err := os.ReadDir(migrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	mig := fstest.MapFS{}
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".sql") || e.Name() >= below {
			continue
		}
		b, err := os.ReadFile(filepath.Join(migrationsDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		mig["migrations/"+e.Name()] = &fstest.MapFile{Data: b}
	}
	return mig
}

// pairCodeHello sends the hello of mode pair_code that "minion worker pair"
// of a Worker of E1 to E5 sends, with its public pairing id, and expects the
// end of the connection before any Hub frame.
func pairCodeHello(t *testing.T, hubURL string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := transport.Dial(ctx, hubURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	wk := newWorkerKey(t)
	hello := map[string]any{
		"type": proto.TypeHello, "proto_min": proto.Current.String(), "proto_max": proto.Current.String(), "ops": []string{"send_text"},
		"features": []string{"pair.admit"}, "worker_pub": identity.B64(wk.Public()), "eph_w": identity.B64(make([]byte, 32)),
		"nonce": identity.B64(make([]byte, transport.NonceSize)), "mode": "pair_code", "name": "old-worker",
		"pairing_id": identity.NewPairingCode().PairingID(),
	}
	if err := proto.WriteFrame(conn, proto.HandshakeFrameLimit, hello); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	body, err := proto.ReadFrame(conn, proto.HandshakeFrameLimit)
	if err == nil {
		t.Fatalf("the Hub answered a pair_code hello: %s", body)
	}
	if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) && !strings.Contains(err.Error(), "closed") {
		t.Fatalf("the Hub did not end the connection: %v", err)
	}
}
