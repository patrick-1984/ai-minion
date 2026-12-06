package server

import (
	"context"
	"encoding/json"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubstore"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/hubid/hubidtest"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

func TestInvitationsModuleIsRegisteredInTheDefaultRegistry(t *testing.T) {
	names := DefaultRegistry.Names()
	pos := map[string]int{}
	for i, n := range names {
		pos[n] = i
	}
	inv, ok := pos["invitations"]
	if !ok {
		t.Fatalf("modules = %v", names)
	}
	for _, dep := range []string{"store", "audit", "authz", "auth", "api", "workers"} {
		if d, ok := pos[dep]; !ok || d > inv {
			t.Errorf("module %q (at %d) must come before invitations (at %d): %v", dep, d, inv, names)
		}
	}
}

func TestInvitationsModuleNamesMissingServices(t *testing.T) {
	r := NewRegistry()
	registerInvitationsModule(r)
	err := NewKernel(r).Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), `"invitations"`) {
		t.Errorf("err = %v", err)
	}
}

// enrollWorker dials the Hub in enroll_invite mode with key (a whole key, or
// only its secret when hubFpr names the Hub) and returns the Hub's answer
// frame type and body.
func enrollWorker(t *testing.T, addr string, hubFpr identity.Fingerprint, name, secret string) (string, []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := transport.Dial(ctx, "https://"+addr)
	if err != nil {
		t.Fatal(err)
	}
	wk, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	res, err := transport.WorkerHandshake(conn, transport.WorkerConfig{
		Key: wk, Name: name, Mode: transport.ModeEnrollInvite, HubFingerprint: hubFpr,
		Ops: []string{"send_text"}, Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("handshake: %v", err)
	}
	t.Cleanup(func() { _ = res.Channel.Close() })
	if err := proto.WriteFrame(res.Channel, proto.StreamFrameLimit, map[string]string{"type": "invite.secret", "secret": secret}); err != nil {
		t.Fatal(err)
	}
	_ = res.Channel.SetReadDeadline(time.Now().Add(10 * time.Second))
	body, err := proto.ReadFrame(res.Channel, proto.StreamFrameLimit)
	if err != nil {
		t.Fatalf("reading the answer: %v", err)
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(body, &head); err != nil {
		t.Fatalf("answer %s: %v", body, err)
	}
	return head.Type, body
}

func secretPart(t *testing.T, key string) string {
	t.Helper()
	_, secret, ok := strings.Cut(key, ".")
	if !ok {
		t.Fatal("malformed key")
	}
	return secret
}

// TestProductionStartupCreatesAnInvitationAndEnrollsAWorker starts the Hub with
// the process-wide module registry, exactly as `minion hub serve` does, with
// MINION_INFRA_INVITE_KEY_FILE set. No test code wires a service: an admin
// makes a one-time key with the key service the module provides (as the Hub
// page does; no operation makes a key) and a Worker enrolls with it, then a
// Worker enrolls with the infrastructure key.
func TestProductionStartupCreatesAnInvitationAndEnrollsAWorker(t *testing.T) {
	const adminPW = "invitations-integration-pw-1"
	t.Setenv("MINION_ADMIN_USERNAME", "root")
	t.Setenv("MINION_ADMIN_PASSWORD", adminPW)

	// The infrastructure key is the bare secret: the operator does not know
	// the Hub fingerprint before the first start.
	other, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	infra, err := identity.NewInviteKey(other.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	infraSecret := secretPart(t, infra.String())
	keyFile := filepath.Join(t.TempDir(), "infra.key")
	if err := os.WriteFile(keyFile, []byte(infraSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINION_INFRA_INVITE_KEY_FILE", keyFile)

	data := hubstore.Dir(t)
	rootPub := hubidtest.Provision(t, data)
	reg := DefaultRegistry.Clone()
	var auditLog *audit.Log
	if err := reg.Register("auditprobe", auditModuleOrder+1, func(_ context.Context, env *Env) (err error) {
		auditLog, err = Require[*audit.Log](env)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var (
		keys *workers.Invitations
		st   *store.Store
	)
	if err := reg.Register("keysprobe", invitationsModuleOrder+1, func(_ context.Context, env *Env) (err error) {
		if keys, err = Require[*workers.Invitations](env); err != nil {
			return err
		}
		st, err = Require[*store.Store](env)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	h := startHub(t, &Config{DataDir: data}, reg)
	logs := h.logs
	hubFpr, err := identity.FingerprintOf(rootPub)
	if err != nil {
		t.Fatal(err)
	}

	hc := newHubClient(t, h, "https")
	code, body, csrf := hc.login("root", adminPW)
	if code != 200 || csrf == "" {
		t.Fatalf("login = %d %s", code, body)
	}
	hdr := map[string]string{session.CSRFHeader: csrf}

	// The key service makes a one-time key for the admin.
	ctx := context.Background()
	admin, err := st.UserByIdentifier(ctx, "root")
	if err != nil {
		t.Fatal(err)
	}
	caller := workers.InvitationCaller{UserID: admin.ID, Actor: admin.ID, Admin: true}
	created, err := keys.Create(ctx, caller, ops.InvitationCreateArgs{Mode: ops.InvitationOneTime, TTL: ops.TTL1h, Name: "lab"})
	if err != nil || created.ID == "" || !strings.HasPrefix(created.Key, "mnk_") {
		t.Fatalf("create result = %+v (%v)", created, err)
	}
	pk, err := identity.ParseInviteKey(created.Key)
	if err != nil || pk.Fingerprint != hubFpr {
		t.Fatalf("the key does not name this Hub: fingerprint %v want %v (%v)", pk.Fingerprint, hubFpr, err)
	}

	// A Worker enrolls with the key; a one-time key is then exhausted.
	typ, ans := enrollWorker(t, h.srv.Addr(), hubFpr, "edge-1", secretPart(t, created.Key))
	var w workers.Welcome
	// The owner name is the username, not the user id: the lookup is wired.
	if typ != proto.TypeWelcome || json.Unmarshal(ans, &w) != nil || w.WorkerID == "" || w.Kind != "private" || w.Owner != "root" {
		t.Fatalf("enrollment answer = %s", ans)
	}
	typ, ans = enrollWorker(t, h.srv.Addr(), hubFpr, "edge-2", secretPart(t, created.Key))
	var ef proto.ErrorFrame
	if typ != proto.TypeError || json.Unmarshal(ans, &ef) != nil || ef.Code != proto.CodeInviteExhausted {
		t.Fatalf("second use answer = %s, want invite_exhausted", ans)
	}

	// The list of the keys shows the use.
	list, err := keys.List(ctx, caller, true)
	if err != nil || len(list.Invitations) != 2 {
		t.Fatalf("key list = %+v %v (want the user key and the key file row)", list, err)
	}
	var infraRow ops.InvitationInfo
	for _, got := range list.Invitations {
		switch got.Source {
		case "infra_file":
			infraRow = got
		default:
			if got.ID != created.ID || got.Uses != 1 || got.Status != "exhausted" {
				t.Errorf("listed invitation = %+v", got)
			}
		}
	}
	if infraRow.ID == "" || infraRow.ExpiresAt == nil || infraRow.Kind != "infrastructure" {
		t.Errorf("the key file has no row with an expiry: %+v", infraRow)
	}

	// MINION_INFRA_INVITE_KEY_FILE takes effect: the infrastructure key
	// enrolls an infrastructure Worker, repeatedly.
	for _, name := range []string{"infra-1", "infra-2"} {
		typ, ans = enrollWorker(t, h.srv.Addr(), hubFpr, name, infraSecret)
		w = workers.Welcome{}
		if typ != proto.TypeWelcome || json.Unmarshal(ans, &w) != nil || w.Kind != "infrastructure" {
			t.Fatalf("infrastructure enrollment answer = %s", ans)
		}
	}

	// F-02: every one of them is pending. workers_list says so with the
	// fingerprint; worker_approve (as the admin) approves one, and the other two
	// stay pending. The key file row counted its uses and can be revoked like any key.
	code, body, _ = hc.do("POST", "/api/v1/ops/workers_list", ops.WorkersListArgs{All: true}, hdr)
	var wl ops.WorkersListResult
	if code != 200 || json.Unmarshal([]byte(body), &wl) != nil || len(wl.Workers) != 3 {
		t.Fatalf("workers_list = %d %s", code, body)
	}
	for _, x := range wl.Workers {
		if !x.Pending || len(x.Fingerprint) != 52 || x.EnrollAddr == "" {
			t.Errorf("an enrolled Worker is not pending with its facts: %+v", x)
		}
	}
	first := wl.Workers[0]
	code, body, _ = hc.do("POST", "/api/v1/ops/worker_approve",
		ops.WorkerApproveArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, WorkerID: first.ID, Fingerprint: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}, hdr)
	if code != 409 {
		t.Fatalf("worker_approve with a wrong fingerprint = %d %s, want 409", code, body)
	}
	code, body, _ = hc.do("POST", "/api/v1/ops/worker_approve",
		ops.WorkerApproveArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, WorkerID: first.ID, Fingerprint: first.Fingerprint}, hdr)
	if code != 200 {
		t.Fatalf("worker_approve = %d %s", code, body)
	}
	// One approval leaves one audit row (the store's worker.approve, no
	// second worker_approve row from the dispatcher) and one exported record.
	// The refused attempt above left its own failed row; it is not counted.
	for _, action := range []string{workers.AuditWorkerApprove, ops.OpWorkerApprove} {
		code, body, _ = hc.do("POST", "/api/v1/ops/audit_list", ops.AuditListArgs{Action: action}, hdr)
		var al ops.AuditListResult
		if code != 200 || json.Unmarshal([]byte(body), &al) != nil {
			t.Fatalf("audit_list = %d %s", code, body)
		}
		want := 0
		if action == workers.AuditWorkerApprove {
			want = 1
		}
		rows := 0
		for _, e := range al.Events {
			if e.Outcome != "failed" {
				rows++
			}
		}
		if rows != want {
			t.Errorf("%s audit rows = %d, want %d: %s", action, rows, want, body)
		}
		flushAudit(t, auditLog)
		exported := 0
		for _, line := range strings.Split(logs.String(), "\n") {
			if strings.Contains(line, "msg=audit ") && strings.Contains(line, " action="+action+" ") && !strings.Contains(line, "outcome=failed") {
				exported++
			}
		}
		if exported != want {
			t.Errorf("%s exported %d times, want %d", action, exported, want)
		}
	}
	code, body, _ = hc.do("POST", "/api/v1/ops/workers_list", ops.WorkersListArgs{All: true}, hdr)
	wl = ops.WorkersListResult{}
	if code != 200 || json.Unmarshal([]byte(body), &wl) != nil {
		t.Fatalf("workers_list = %d %s", code, body)
	}
	pendingLeft := 0
	for _, x := range wl.Workers {
		if x.ID == first.ID && x.Pending {
			t.Error("the approved Worker is still pending")
		}
		if x.Pending {
			pendingLeft++
		}
	}
	if pendingLeft != 2 {
		t.Errorf("%d Workers pending after one approval, want 2", pendingLeft)
	}
	if err := keys.Revoke(ctx, caller, infraRow.ID); err != nil {
		t.Fatalf("revoking the key file row: %v", err)
	}
	if typ, ans = enrollWorker(t, h.srv.Addr(), hubFpr, "infra-3", infraSecret); typ != proto.TypeError {
		t.Fatalf("a revoked key file enrolled a Worker: %s", ans)
	}

	// The audit log holds the creation and the enrollments, and no secret.
	code, body, _ = hc.do("POST", "/api/v1/ops/audit_list", map[string]any{"limit": 100}, hdr)
	if code != 200 {
		t.Fatalf("audit_list = %d %s", code, body)
	}
	var events ops.AuditListResult
	if err := json.Unmarshal([]byte(body), &events); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, e := range events.Events {
		if e.Outcome == "success" || (e.Action == workers.AuditWorkerEnroll && e.Outcome == "pending") {
			seen[e.Action]++
		}
	}
	if seen[workers.AuditInvitationCreate] != 1 || seen[workers.AuditWorkerEnroll] != 3 || seen[workers.AuditWorkerApprove] != 1 {
		t.Errorf("audit actions = %v, want 1 %s, 3 %s (pending) and 1 %s", seen, workers.AuditInvitationCreate, workers.AuditWorkerEnroll, workers.AuditWorkerApprove)
	}
	for _, secret := range []string{secretPart(t, created.Key), infraSecret, adminPW} {
		if strings.Contains(body, secret) || strings.Contains(h.logs.String(), secret) {
			t.Error("a secret reached the audit log or the Hub log")
		}
	}
}

// TestProductionStartupRejectsABrokenInfrastructureKeyFile: a configured key
// file that cannot be loaded stops the start, instead of leaving infrastructure
// Workers rejected without a word.
func TestProductionStartupRejectsABrokenInfrastructureKeyFile(t *testing.T) {
	t.Setenv("MINION_ADMIN_USERNAME", "root")
	t.Setenv("MINION_ADMIN_PASSWORD", "invitations-integration-pw-1")
	for name, content := range map[string]string{
		"malformed":  "not-a-key\n",
		"other hub":  "mnk_" + strings.Repeat("a", 52) + "." + strings.Repeat("b", 52) + "\n",
		"empty file": "",
	} {
		t.Run(name, func(t *testing.T) {
			keyFile := filepath.Join(t.TempDir(), "infra.key")
			if err := os.WriteFile(keyFile, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("MINION_INFRA_INVITE_KEY_FILE", keyFile)
			logs := &syncBuf{}
			srv := New(&Config{DataDir: hubstore.Dir(t), Listen: "127.0.0.1:0", Logger: testLogger(logs)}, DefaultRegistry)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			err := srv.Run(ctx)
			if err == nil || !strings.Contains(err.Error(), "invitations") {
				t.Fatalf("err = %v", err)
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		t.Setenv("MINION_INFRA_INVITE_KEY_FILE", filepath.Join(t.TempDir(), "absent.key"))
		srv := New(&Config{DataDir: hubstore.Dir(t), Listen: "127.0.0.1:0", Logger: testLogger(&syncBuf{})}, DefaultRegistry)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := srv.Run(ctx); err == nil || !strings.Contains(err.Error(), "invitations") {
			t.Fatalf("err = %v", err)
		}
	})
}

// TestEnrollCodeHandlerIsServed starts the Hub from its own modules: the Hub
// serves the handshake mode enroll_code and refuses a code it does not know
// before any key work.
func TestEnrollCodeHandlerIsServed(t *testing.T) {
	t.Setenv("MINION_ADMIN_USERNAME", "root")
	t.Setenv("MINION_ADMIN_PASSWORD", "invitations-integration-pw-1")
	h := startHub(t, &Config{DataDir: hubstore.Dir(t)}, DefaultRegistry.Clone())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := transport.Dial(ctx, "https://"+h.srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	wk, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	res, err := transport.WorkerHandshake(conn, transport.WorkerConfig{
		Key: wk, Name: "build-box", Mode: transport.ModeEnrollCode, InvitationCode: identity.NewPairingCode(),
		Ops: []string{"send_text"}, Timeout: 10 * time.Second,
	})
	if err == nil {
		_ = res.Channel.Close()
		t.Fatal("the Hub completed an enroll_code handshake for a code it does not know")
	}
	if got, want := proto.CodeOf(err), proto.CodePairingCodeInvalid; got != want {
		t.Fatalf("enroll_code: %v (code %s), want %s", err, got, want)
	}
}
