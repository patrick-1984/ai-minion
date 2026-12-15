//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	wagent "github.com/patrick-1984/ai-minion/internal/worker/agent"
	wstore "github.com/patrick-1984/ai-minion/internal/worker/store"
)

// TestCompatE1 holds the rows of the compatibility table for epic E1
// (invitation codes; G11), against the real Hub with its enrollment modes
// registered as the Hub's invitations module registers them, and the real
// Worker enrollment of this release:
//
//   - a v0.26.0 Worker (an enroll_invite hello without features, as the Worker
//     of that release sends it) enrolls with a key issued before the upgrade,
//     reusable or one-time, and then connects as before;
//   - the infrastructure key file enrolls a v0.26.0 Worker, a thin client
//     (OpenWrt, ESP32: the same hello) and a Worker of this release;
//   - a one-time key from the Hub page (the key service) enrolls a thin
//     client, and is refused, with "use an invitation code", to a Worker of
//     this release, which announces enroll.code;
//   - a Worker of this release enrolls with an invitation code, and at a Hub
//     older than E1 a code fails at the first frame with the message that the
//     Hub must be updated;
//   - no operation of the catalog takes or returns a key form.
func TestCompatE1(t *testing.T) {
	h := newCompatHub(t, true)
	ctx := context.Background()

	t.Run("a key issued before the upgrade enrolls a v0.26.0 Worker, which then connects", func(t *testing.T) {
		for _, maxUses := range []int{0, 1} {
			key := h.preUpgradeKey(t, maxUses, store.InvitationReusable)
			wk := newWorkerKey(t)
			typ, body := enrollOld(t, h.url(), h.fpr(), wk, "old-"+string(rune('a'+maxUses)), secretOf(t, key))
			if typ != proto.TypeWelcome {
				t.Fatalf("max_uses %d: %s %s", maxUses, typ, body)
			}
			connectOld(t, h, wk)
		}
		oneTime := h.preUpgradeKey(t, 1, store.InvitationOneTime)
		if typ, body := enrollOld(t, h.url(), h.fpr(), newWorkerKey(t), "old-one-time", secretOf(t, oneTime)); typ != proto.TypeWelcome {
			t.Fatalf("a one-time key issued before the upgrade: %s %s", typ, body)
		}
	})

	t.Run("the infrastructure key file enrolls a v0.26.0 Worker, the thin clients and a Worker of this release", func(t *testing.T) {
		secret := secretOf(t, h.infra)
		for _, name := range []string{"old-infra", "esp32-infra", "openwrt-infra"} {
			typ, body := enrollOld(t, h.url(), h.fpr(), newWorkerKey(t), name, secret)
			var w workers.Welcome
			if typ != proto.TypeWelcome || json.Unmarshal(body, &w) != nil || w.Kind != store.WorkerKindInfrastructure {
				t.Fatalf("%s: %s %s", name, typ, body)
			}
		}
		res, err := newInviteWorker(t, h.url(), nil).enroller.Enroll(ctx, h.infra)
		if err != nil || res.Enrollment.Kind != store.WorkerKindInfrastructure {
			t.Fatalf("a Worker of this release with the infrastructure key: %+v %v", res, err)
		}
	})

	t.Run("a one-time key from the Hub page enrolls a thin client and is refused to a Worker of this release", func(t *testing.T) {
		for _, name := range []string{"esp32", "openwrt"} {
			key := h.pageKey(t)
			if typ, body := enrollOld(t, h.url(), h.fpr(), newWorkerKey(t), name, secretOf(t, key)); typ != proto.TypeWelcome {
				t.Fatalf("%s: %s %s", name, typ, body)
			}
		}
		key := h.pageKey(t)
		_, err := newInviteWorker(t, h.url(), nil).enroller.Enroll(ctx, key)
		var pe *proto.Error
		if !errors.As(err, &pe) || pe.Code != proto.CodeInviteInvalid || !strings.Contains(pe.Message, "use an invitation code") {
			t.Fatalf("a Worker of this release with a one-time key: %v", err)
		}
		// The refusal consumed nothing: a thin client still enrolls with it.
		if typ, body := enrollOld(t, h.url(), h.fpr(), newWorkerKey(t), "openwrt-2", secretOf(t, key)); typ != proto.TypeWelcome {
			t.Fatalf("the refused key no longer enrolls a thin client: %s %s", typ, body)
		}
	})

	t.Run("a Worker of this release enrolls with an invitation code", func(t *testing.T) {
		created, err := h.inv.CreateCode(ctx, workers.InvitationCaller{UserID: "alice", Actor: "alice"}, workers.CodeCreateArgs{})
		if err != nil {
			t.Fatal(err)
		}
		res, err := newCodeWorker(t, h.url()).Enroll(ctx, created.Code)
		if err != nil || !res.Pending || res.Enrollment.Owner != "alice" {
			t.Fatalf("enrollment with a code: %+v %v", res, err)
		}
		// The Workers list names the code the Worker enrolled with: the Hub
		// page that shows the code lists it as a device that used it (v0.35.0).
		recs, err := workers.StoreDirectory{Store: h.st}.AllWorkers(ctx)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, r := range recs {
			if r.ID == res.Enrollment.WorkerID {
				found = r.InvitationID == created.ID && r.Pending
			}
		}
		if !found {
			t.Errorf("the enrolled Worker %s does not name invitation %s: %+v", res.Enrollment.WorkerID, created.ID, recs)
		}
	})

	t.Run("at a Hub older than E1 a code fails at the first frame", func(t *testing.T) {
		// The tagged v0.26.0 Hub reads the hello, refuses the unknown mode
		// and closes the connection without an error frame.
		code := h.code(t) // a code of another Hub: the old Hub refuses the mode before the code matters
		_, err := newCodeWorker(t, v026FirstFrameHub(t)).Enroll(ctx, code)
		if err == nil || !strings.Contains(err.Error(), "must be updated for invitation codes") {
			t.Fatalf("a code at a v0.26.0 Hub: %v", err)
		}
		// A Hub of this release with the code mode switched off answers
		// invalid_argument: the same advice.
		old := newCompatHub(t, false)
		_, err = newCodeWorker(t, old.url()).Enroll(ctx, code)
		if !errors.Is(err, wagent.ErrHubWithoutCodes) || !strings.Contains(err.Error(), "this Hub must be updated for invitation codes") {
			t.Fatalf("a code at an old Hub: %v", err)
		}
		// The key of the old Hub still enrolls the Worker of this release.
		key := old.preUpgradeKey(t, 0, store.InvitationReusable)
		if _, err := newInviteWorker(t, old.url(), nil).enroller.Enroll(ctx, key); err != nil {
			t.Fatalf("a key at an old Hub: %v", err)
		}
	})

	t.Run("no operation takes or returns a key form", func(t *testing.T) {
		keyForms := map[reflect.Type]bool{
			reflect.TypeFor[ops.InvitationCreateArgs](): true, reflect.TypeFor[ops.InvitationCreateResult](): true,
			reflect.TypeFor[ops.InvitationListResult](): true,
		}
		for _, op := range ops.All() {
			if keyForms[op.Args] || keyForms[op.Result] {
				t.Errorf("%s takes or returns an invitation key form", op.Name)
			}
		}
		create, ok := ops.Lookup(ops.OpInvitationCreate)
		if !ok || create.Args != reflect.TypeFor[ops.InvitationCodeCreateArgs]() {
			t.Errorf("invitation_create = %+v", create)
		}
	})
}

// v026FirstFrameHub is the first frame of a v0.26.0 Hub as a Worker of this
// release meets it with the enroll_code mode: v0.26.0 reads the hello, refuses
// the unknown mode in checkWorkerHello and closes the connection without
// sending a frame. It returns the Hub's address.
func v026FirstFrameHub(t *testing.T) string {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := transport.Accept(w, r)
		if err != nil {
			return
		}
		_, _ = proto.ReadFrame(conn, proto.HandshakeFrameLimit)
		_ = conn.Close()
	}))
	t.Cleanup(srv.Close)
	return "https://" + srv.Listener.Addr().String()
}

// compatHub is the real Hub with the enroll_invite mode, the infrastructure key
// file, the key service of the Hub page and, unless it plays a Hub older than
// E1, the enroll_code mode with the code service.
type compatHub struct {
	*connHub
	inv   *workers.Invitations
	infra identity.InviteKey
}

func newCompatHub(t *testing.T, codes bool) *compatHub {
	t.Helper()
	h := &compatHub{connHub: newConnHub(t)}
	fpr := h.fpr()
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO users (id, username, active, created_at, updated_at) VALUES ('alice', 'alice', 1, 1, 1)`,
		`INSERT INTO users (id, username, active, created_at, updated_at) VALUES ('root', 'root', 1, 1, 1)`,
		`INSERT INTO user_roles (user_id, role, source) VALUES ('root', 'admin', 'local')`,
	} {
		if _, err := h.st.DB().ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	var err error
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
	if h.inv, err = workers.NewInvitations(workers.InvitationsConfig{Store: h.st, HubFingerprint: fpr}); err != nil {
		t.Fatal(err)
	}
	enr, err := workers.NewEnroller(workers.EnrollConfig{Store: h.st, HubFingerprint: fpr, Infra: infra, InfraOwner: "root"})
	if err != nil {
		t.Fatal(err)
	}
	if err := workers.RegisterEnroller(h.service().Handler(), enr); err != nil {
		t.Fatal(err)
	}
	if codes {
		if err := workers.RegisterCodeEnroller(h.service().Handler(), enr); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func (h *compatHub) fpr() identity.Fingerprint { return h.service().Identity().Fingerprint() }

// preUpgradeKey stores a key of alice as the Hub made it before E1.
func (h *compatHub) preUpgradeKey(t *testing.T, maxUses int, mode string) identity.InviteKey {
	t.Helper()
	k, err := identity.NewInviteKey(h.fpr())
	if err != nil {
		t.Fatal(err)
	}
	hash := k.SecretHash()
	now := time.Now()
	row := store.InvitationRow{
		ID: store.NewID(), SecretHash: hash[:], Name: "before the upgrade", Mode: mode, Kind: store.WorkerKindPrivate, TTL: "1h",
		CreatorID: "alice", CreatedAt: store.UnixMS(now), ExpiresAt: store.UnixMS(now.Add(time.Hour)), MaxUses: maxUses,
	}
	if err := h.st.InsertInvitation(context.Background(), row); err != nil {
		t.Fatal(err)
	}
	return k
}

// pageKey is a one-time key of alice as the Hub page makes it.
func (h *compatHub) pageKey(t *testing.T) identity.InviteKey {
	t.Helper()
	res, err := h.inv.Create(context.Background(), workers.InvitationCaller{UserID: "alice", Actor: "alice"},
		ops.InvitationCreateArgs{Mode: ops.InvitationOneTime, TTL: ops.TTL1h, Name: "small device"})
	if err != nil {
		t.Fatal(err)
	}
	k, err := identity.ParseInviteKey(res.Key)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// code is an invitation code of alice for one machine.
func (h *compatHub) code(t *testing.T) identity.PairingCode {
	t.Helper()
	created, err := h.inv.CreateCode(context.Background(), workers.InvitationCaller{UserID: "alice", Actor: "alice"}, workers.CodeCreateArgs{})
	if err != nil {
		t.Fatal(err)
	}
	return created.Code
}

func newWorkerKey(t *testing.T) *identity.Key {
	t.Helper()
	k, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// secretOf is the secret part of an invitation key, what invite.secret carries.
func secretOf(t *testing.T, k identity.InviteKey) string {
	t.Helper()
	_, secret, ok := strings.Cut(k.String(), ".")
	if !ok {
		t.Fatal("malformed invitation key")
	}
	return secret
}

// enrollOld runs the enroll_invite mode as a Worker of v0.26.0 and the thin
// clients run it: a hello without features, then the secret.
func enrollOld(t *testing.T, hubURL string, hubFpr identity.Fingerprint, wk *identity.Key, name, secret string) (string, []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := transport.Dial(ctx, hubURL)
	if err != nil {
		t.Fatal(err)
	}
	res, err := transport.WorkerHandshake(conn, transport.WorkerConfig{
		Key: wk, Name: name, Mode: transport.ModeEnrollInvite, HubFingerprint: hubFpr, Ops: []string{"send_text"}, Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("handshake: %v", err)
	}
	defer func() { _ = res.Channel.Close() }()
	if err := proto.WriteFrame(res.Channel, proto.StreamFrameLimit, map[string]string{"type": "invite.secret", "secret": secret}); err != nil {
		t.Fatal(err)
	}
	return readFrame(t, res.Channel)
}

// connectOld connects the enrolled Worker key wk in connect mode, as before.
func connectOld(t *testing.T, h *compatHub, wk *identity.Key) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := transport.Dial(ctx, h.url())
	if err != nil {
		t.Fatal(err)
	}
	res, err := transport.WorkerHandshake(conn, transport.WorkerConfig{
		Key: wk, Name: "old", Mode: transport.ModeConnect, Pin: h.pin(), Ops: []string{"send_text"}, Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("connect handshake: %v", err)
	}
	defer func() { _ = res.Channel.Close() }()
	if typ, body := readFrame(t, res.Channel); typ != proto.TypeWelcome {
		t.Fatalf("connect answer = %s %s", typ, body)
	}
}

func readFrame(t *testing.T, ch *transport.Channel) (string, []byte) {
	t.Helper()
	_ = ch.SetReadDeadline(time.Now().Add(10 * time.Second))
	body, err := proto.ReadFrame(ch, proto.StreamFrameLimit)
	if err != nil {
		t.Fatalf("reading the answer: %v", err)
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(body, &head); err != nil {
		t.Fatal(err)
	}
	return head.Type, body
}

// newCodeWorker is a Worker state of this release with the production code
// enroller.
func newCodeWorker(t *testing.T, hubURL string) *wagent.CodeEnroller {
	t.Helper()
	dir := t.TempDir()
	st, err := wstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e, err := wagent.NewCodeEnroller(wagent.CodeEnrollerConfig{
		Enrollment: wagent.NewEnrollments(st, dir), HubURL: hubURL, Name: "build-box", Attempts: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return e
}
