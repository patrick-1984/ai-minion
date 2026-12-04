package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/local"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/oidc"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// codeCatalog is a catalog with the invitation operations of epic E1, as the
// Default catalog holds them once the build switch is on.
func codeCatalog(t testing.TB) *ops.Registry {
	t.Helper()
	cat := ops.NewRegistry()
	for _, op := range ops.InvitationCodeOps() {
		cat.Register(op)
	}
	cat.Register(ops.WorkerEnrollmentReissueOp())
	return cat
}

const rightPassword = "right-password"

// fakePasswords is the local password check: rightPassword is right for a
// local session, "slow-down" is rate limited, anything else is wrong.
type fakePasswords struct{ calls int }

func (f *fakePasswords) CheckSessionPassword(_ context.Context, sess *session.Session, pw string, _ netip.Addr) error {
	f.calls++
	switch {
	case sess == nil || sess.ActAs != nil || (sess.AuthMethod != "" && sess.AuthMethod != session.AuthMethodLocal):
		return local.ErrReauthUnavailable
	case pw == rightPassword:
		return nil
	case pw == "slow-down":
		return &local.RateLimitedError{RetryAfter: time.Minute}
	}
	return local.ErrInvalidCredentials
}

// gateOpen keeps every Worker offline.
type gateOpen struct{ online bool }

func (g gateOpen) WhileOffline(_ string, fn func() error) (bool, error) {
	if g.online {
		return true, nil
	}
	return false, fn()
}

// storeWorkers answers the authorizer's Worker owner lookup from the store.
type storeWorkers struct{ st *store.Store }

func (s storeWorkers) WorkerOwner(ctx context.Context, id string) (string, error) {
	w, err := s.st.WorkerByID(ctx, id)
	if errors.Is(err, store.ErrWorkerNotFound) {
		return "", authz.ErrNotFound
	}
	return w.OwnerID, err
}

type codeRig struct {
	*rig
	st        *store.Store
	log       *audit.Log
	svc       *workers.Invitations
	passwords *fakePasswords
}

// newCodeRig serves the code forms with the real service, store and
// authorizer: the users alice and bob, and the admin root.
func newCodeRig(t *testing.T) *codeRig {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := st.PutHubIdentity(ctx, store.HubIdentityRow{Pub: key.Public(), Fingerprint: key.Fingerprint().String(), CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"alice", "bob", "root"} {
		if _, err := st.DB().Exec(`INSERT INTO users (id, username, active, created_at, updated_at) VALUES (?, ?, 1, 1, 1)`, u, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.DB().Exec(`INSERT INTO user_roles (user_id, role, source) VALUES ('root', 'admin', 'local')`); err != nil {
		t.Fatal(err)
	}
	alog := audit.New(st)
	svc, err := workers.NewInvitations(workers.InvitationsConfig{Store: st, HubFingerprint: key.Fingerprint(), Auditor: alog, Online: gateOpen{}})
	if err != nil {
		t.Fatal(err)
	}
	az := authz.New(fakeUsers{
		"alice": {Role: authz.RoleUser, Active: true},
		"bob":   {Role: authz.RoleUser, Active: true},
		"root":  {Role: authz.RoleAdmin, Active: true},
	}, storeWorkers{st})
	cat := codeCatalog(t)
	r := &rig{authn: &fakeAuthn{id: testIdentity}, audit: &fakeAudit{}, reg: NewRegistry(cat), mux: http.NewServeMux(), logs: &strings.Builder{}}
	r.d = &Dispatcher{Catalog: cat, Handlers: r.reg, Auth: r.authn, Authz: az, Audit: alog, Log: testLogger(r.logs)}
	if r.router, err = NewRouter(r.d, r.mux); err != nil {
		t.Fatal(err)
	}
	pw := &fakePasswords{}
	err = RegisterInvitationCodeHandlers(r.reg, InvitationCodeConfig{
		Service: svc, Decider: az, Passwords: pw,
		HubURL: func(*http.Request) string { return "https://hub.example" },
	})
	if err != nil {
		t.Fatal(err)
	}
	return &codeRig{rig: r, st: st, log: alog, svc: svc, passwords: pw}
}

// as signs in as user with a local password session that is fresh.
func (r *codeRig) as(user string) {
	r.asMethod(user, session.AuthMethodLocal)
}

func (r *codeRig) asMethod(user, method string) {
	r.authn.id = Identity{
		Principal: authz.NewSessionPrincipal(user), Actor: user, Via: ViaSession, IP: testIdentity.IP,
		Session: &session.Session{ID: "s-" + user, UserID: user, Username: user, AuthMethod: method, AuthAt: time.Now()},
	}
}

func (r *codeRig) call(t *testing.T, op, body string, into any) *httptest.ResponseRecorder {
	t.Helper()
	w := r.do("POST", "/api/v1/ops/"+op, body)
	if into != nil && w.Code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
			t.Fatalf("%s: %v: %s", op, err, w.Body)
		}
	}
	return w
}

func (r *codeRig) create(t *testing.T, body string) ops.InvitationCodeCreateResult {
	t.Helper()
	var res ops.InvitationCodeCreateResult
	if w := r.call(t, ops.OpInvitationCreate, body, &res); w.Code != 200 {
		t.Fatalf("create %s: %d %s", body, w.Code, w.Body)
	}
	return res
}

// apiError is the error envelope of an answer.
func apiError(t *testing.T, w *httptest.ResponseRecorder) (proto.Code, map[string]any) {
	t.Helper()
	var env struct {
		Error struct {
			Code    proto.Code     `json:"code"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("not an error envelope: %s", w.Body)
	}
	return env.Error.Code, env.Error.Details
}

// TestInvitationOpsCreate covers invitation_create of the table of 5.5.
func TestInvitationOpsCreate(t *testing.T) {
	r := newCodeRig(t)
	r.as("alice")
	start := time.Now()
	res := r.create(t, `{"label":"lab","worker_name":"pi"}`)
	if !strings.HasPrefix(res.Code, "MN-") || len(res.Code) != 12 || res.PairingID != res.Code[3:7] || !ops.ValidUUIDv7(res.ID) {
		t.Fatalf("created = %+v", res)
	}
	// The default validity is one hour; approve at once is off; the kind is
	// private and the code has one use.
	if res.ExpiresAt == nil || time.Time(*res.ExpiresAt).Sub(start) < 59*time.Minute || time.Time(*res.ExpiresAt).Sub(start) > 61*time.Minute || res.ApproveAtOnce {
		t.Errorf("validity = %+v", res)
	}
	if res.Kind != ops.KindPrivate || res.MaxUses != 1 {
		t.Errorf("kind and uses = %+v", res)
	}
	// The command is the one line with the code (Q3).
	if res.Command != "minion worker up --server https://hub.example --code "+res.Code {
		t.Errorf("command = %q", res.Command)
	}
	// A chosen validity.
	if got := r.create(t, `{"validity":"3d"}`); got.ExpiresAt == nil || time.Time(*got.ExpiresAt).Sub(start) < 71*time.Hour {
		t.Errorf("3d = %+v", got)
	}
	if got := r.create(t, `{"validity":"1w"}`); got.ExpiresAt == nil {
		t.Errorf("1w = %+v", got)
	}
	// A non-admin: no more than one week, no unlimited, no approve at once.
	for body, want := range map[string]proto.Code{
		`{"validity":"8d"}`:                           proto.CodeInvalidArgument,
		`{"validity":"2w"}`:                           proto.CodeInvalidArgument,
		`{"validity":"unlimited"}`:                    proto.CodeInvalidArgument,
		`{"approve_at_once":true}`:                    proto.CodeForbidden,
		`{"validity":"0h"}`:                           proto.CodeInvalidArgument,
		`{"validity":"1y"}`:                           proto.CodeInvalidArgument,
		`{"worker_name":"has space"}`:                 proto.CodeInvalidArgument,
		`{"label":"` + strings.Repeat("x", 65) + `"}`: proto.CodeInvalidArgument,
	} {
		w := r.call(t, ops.OpInvitationCreate, body, nil)
		if code, _ := apiError(t, w); code != want {
			t.Errorf("alice %s = %d %s, want %s", body, w.Code, w.Body, want)
		}
	}
	// An admin: unlimited and approve at once.
	r.as("root")
	adm := r.create(t, `{"validity":"unlimited","approve_at_once":true}`)
	if adm.ExpiresAt != nil || !adm.ApproveAtOnce {
		t.Errorf("admin = %+v", adm)
	}
	if got := r.create(t, `{"validity":"52w"}`); got.ExpiresAt == nil {
		t.Errorf("admin 52w = %+v", got)
	}
	// The code is in no audit event.
	page, _ := r.log.List(context.Background(), audit.Filter{})
	raw, _ := json.Marshal(page.Events)
	if bytes.Contains(raw, []byte(res.Code)) || bytes.Contains(raw, []byte(adm.Code)) {
		t.Error("a code is in the audit log")
	}
	// The key forms are gone from this operation: no key, no mode.
	if bytes.Contains(raw, []byte("mnk_")) {
		t.Error("a key was made")
	}
}

// TestInvitationOpsListAndRevoke covers invitation_list and
// invitation_revoke of the table of 5.5.
func TestInvitationOpsListAndRevoke(t *testing.T) {
	r := newCodeRig(t)
	r.as("alice")
	a1 := r.create(t, `{"label":"one","worker_name":"pi"}`)
	a2 := r.create(t, `{"label":"two"}`)
	r.as("bob")
	b1 := r.create(t, `{}`)
	r.as("root")
	root1 := r.create(t, `{"validity":"unlimited"}`)

	list := func(t *testing.T, body string) ops.InvitationCodeListResult {
		t.Helper()
		var l ops.InvitationCodeListResult
		if w := r.call(t, ops.OpInvitationList, body, &l); w.Code != 200 {
			t.Fatalf("list %s: %d %s", body, w.Code, w.Body)
		}
		return l
	}
	ids := func(l ops.InvitationCodeListResult) string {
		var s []string
		for _, i := range l.Invitations {
			s = append(s, i.ID)
		}
		return strings.Join(s, ",")
	}
	// Own invitations; an admin sees all, newest first.
	r.as("alice")
	l := list(t, `{}`)
	if ids(l) != a2.ID+","+a1.ID {
		t.Errorf("alice's list = %s", ids(l))
	}
	row := l.Invitations[1]
	if row.PairingID != a1.PairingID || row.Label != "one" || row.WorkerName != "pi" || row.Creator != "alice" ||
		row.State != ops.InvitationActive || row.ExpiresAt == nil || row.ApproveAtOnce || row.UsedByWorkerID != "" ||
		row.Kind != ops.KindPrivate || row.MaxUses != 1 || row.Uses != 0 {
		t.Errorf("row = %+v", row)
	}
	r.as("root")
	if got := ids(list(t, `{}`)); got != root1.ID+","+b1.ID+","+a2.ID+","+a1.ID {
		t.Errorf("admin's list = %s", got)
	}
	// Never the code.
	w := r.do("POST", "/api/v1/ops/invitation_list", `{}`)
	for _, c := range []ops.InvitationCodeCreateResult{a1, a2, b1, root1} {
		if strings.Contains(w.Body.String(), c.Code) || strings.Contains(w.Body.String(), c.Code[8:]) {
			t.Errorf("the list holds a code: %s", w.Body)
		}
	}
	if !strings.Contains(w.Body.String(), `"expires_at":null`) {
		t.Errorf("an unlimited code is not null: %s", w.Body)
	}

	// Revoke: the creator or an admin; someone else learns nothing.
	r.as("bob")
	if w := r.call(t, ops.OpInvitationRevoke, `{"request_id":"`+ops.NewUUIDv7()+`","id":"`+a1.ID+`"}`, nil); w.Code != 404 {
		t.Errorf("bob revokes alice's: %d %s", w.Code, w.Body)
	}
	r.as("alice")
	var wr ops.WriteResult
	if w := r.call(t, ops.OpInvitationRevoke, `{"request_id":"`+ops.NewUUIDv7()+`","id":"`+a1.ID+`"}`, &wr); w.Code != 200 || wr.Outcome != ops.OutcomeDelivered {
		t.Errorf("alice revokes hers: %d %s", w.Code, w.Body)
	}
	r.as("root")
	if w := r.call(t, ops.OpInvitationRevoke, `{"request_id":"`+ops.NewUUIDv7()+`","id":"`+b1.ID+`"}`, &wr); w.Code != 200 {
		t.Errorf("admin revokes bob's: %d %s", w.Code, w.Body)
	}
	// The state filter.
	if got := ids(list(t, `{"state":"revoked"}`)); got != b1.ID+","+a1.ID {
		t.Errorf("revoked = %s", got)
	}
	if got := ids(list(t, `{"state":"active"}`)); got != root1.ID+","+a2.ID {
		t.Errorf("active = %s", got)
	}
	if w := r.call(t, ops.OpInvitationList, `{"state":"exhausted"}`, nil); w.Code != 400 {
		t.Errorf("unknown state = %d", w.Code)
	}
	// A used code is listed as used, with its Worker.
	res, err := r.st.EnrollWithCode(context.Background(), store.EnrollCodeParams{
		PairingID: a2.PairingID, Pub: bytes.Repeat([]byte{9}, 32), Name: "pi", WorkerID: store.NewID(), Now: store.UnixMS(time.Now()),
	})
	if err != nil {
		t.Fatal(err)
	}
	used := list(t, `{"state":"used"}`)
	if len(used.Invitations) != 1 || used.Invitations[0].ID != a2.ID || used.Invitations[0].UsedByWorkerID != res.Worker.ID ||
		used.Invitations[0].Uses != 1 {
		t.Errorf("used = %+v", used)
	}
	// The list is a read: GET works too.
	if w := r.do("GET", "/api/v1/ops/invitation_list?state=used", ""); w.Code != 200 || !strings.Contains(w.Body.String(), a2.ID) {
		t.Errorf("GET = %d %s", w.Code, w.Body)
	}
}

// TestInvitationOpsReveal covers invitation_reveal (H24): the right password,
// a session that is fresh from another operation, a wrong password, an OIDC
// session, an API key, an act-as session, another user's invitation and a
// used code.
func TestInvitationOpsReveal(t *testing.T) {
	r := newCodeRig(t)
	r.as("alice")
	c := r.create(t, `{}`)
	other := r.create(t, `{}`)
	reveal := func(id, password string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(ops.InvitationRevealArgs{ID: id, Password: password})
		return r.do("POST", "/api/v1/ops/invitation_reveal", string(b))
	}

	// The right password shows the code, in that answer.
	w := reveal(c.ID, rightPassword)
	var got ops.InvitationRevealResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Code != c.Code {
		t.Fatalf("right password = %d %s", w.Code, w.Body)
	}
	// A session that is fresh (auth_at now) proves nothing without the
	// password: reauth_required, and no code.
	w = reveal(c.ID, "")
	if code, det := apiError(t, w); code != proto.CodeReauthRequired || det["method"] != "local" || strings.Contains(w.Body.String(), c.Code) {
		t.Errorf("fresh session without a password = %d %s", w.Code, w.Body)
	}
	// A wrong password: reauth_required again, audited.
	w = reveal(c.ID, "wrong")
	if code, _ := apiError(t, w); code != proto.CodeReauthRequired || strings.Contains(w.Body.String(), c.Code) {
		t.Errorf("wrong password = %d %s", w.Code, w.Body)
	}
	w = reveal(c.ID, "slow-down")
	if code, _ := apiError(t, w); code != proto.CodeRateLimited || w.Header().Get("Retry-After") == "" {
		t.Errorf("rate limited = %d %s %v", w.Code, w.Body, w.Header())
	}
	// An OIDC session gets the address that starts the re-authentication for
	// this invitation; the answer holds no code, also when the session is
	// fresh and sends a password.
	r.asMethod("alice", "oidc:default")
	calls := r.passwords.calls
	w = reveal(c.ID, rightPassword)
	code, det := apiError(t, w)
	if code != proto.CodeReauthRequired || det["method"] != "oidc" || det["reauth_url"] != oidc.RevealStartPath(c.ID) || strings.Contains(w.Body.String(), c.Code) {
		t.Errorf("OIDC session = %d %s", w.Code, w.Body)
	}
	if r.passwords.calls != calls {
		t.Error("the password of an OIDC session was checked")
	}
	// The address names that invitation alone.
	w = reveal(other.ID, "")
	if _, det := apiError(t, w); det["reauth_url"] != oidc.RevealStartPath(other.ID) {
		t.Errorf("other invitation = %s", w.Body)
	}
	// An API key is refused, whatever it carries.
	r.authn.id = Identity{Principal: authz.NewAPIKeyPrincipal("alice", nil, ""), Actor: "key:k1", Via: ViaAPIKey, IP: testIdentity.IP}
	w = reveal(c.ID, rightPassword)
	if code, _ := apiError(t, w); code != proto.CodeForbidden || strings.Contains(w.Body.String(), c.Code) {
		t.Errorf("API key = %d %s", w.Code, w.Body)
	}
	// An admin acting as alice is refused.
	r.authn.id = Identity{
		Principal: authz.NewActAsPrincipal("root", "alice", time.Now().Add(time.Hour)), Actor: "root", ActingAs: "alice", Via: ViaSession,
		IP:      testIdentity.IP,
		Session: &session.Session{ID: "s-root", UserID: "root", Username: "root", AuthMethod: "local", ActAs: &session.ActAs{TargetID: "alice"}},
	}
	if w := reveal(c.ID, rightPassword); w.Code != 403 {
		t.Errorf("act-as = %d %s", w.Code, w.Body)
	}
	// Another user learns nothing; an admin may see it.
	r.as("bob")
	if w := reveal(c.ID, rightPassword); w.Code != 404 || strings.Contains(w.Body.String(), c.Code) {
		t.Errorf("bob = %d %s", w.Code, w.Body)
	}
	r.as("root")
	if w := reveal(c.ID, rightPassword); w.Code != 200 || !strings.Contains(w.Body.String(), c.Code) {
		t.Errorf("admin = %d %s", w.Code, w.Body)
	}
	// A used code is never shown, and nothing asks for a credential first.
	if _, err := r.st.EnrollWithCode(context.Background(), store.EnrollCodeParams{
		PairingID: c.PairingID, Pub: bytes.Repeat([]byte{4}, 32), Name: "pi", WorkerID: store.NewID(), Now: store.UnixMS(time.Now()),
	}); err != nil {
		t.Fatal(err)
	}
	r.as("alice")
	calls = r.passwords.calls
	for _, pw := range []string{"", rightPassword} {
		w := reveal(c.ID, pw)
		if code, _ := apiError(t, w); code != proto.CodeConflict || strings.Contains(w.Body.String(), c.Code) {
			t.Errorf("used code, password %q = %d %s", pw, w.Code, w.Body)
		}
	}
	r.asMethod("alice", "oidc:default")
	if code, _ := apiError(t, reveal(c.ID, "")); code != proto.CodeConflict {
		t.Errorf("used code, OIDC session = %s", code)
	}
	if r.passwords.calls != calls {
		t.Error("a password was checked for a used code")
	}
	// Every reveal is audited, without the code or the password.
	page, _ := r.log.List(context.Background(), audit.Filter{Action: workers.AuditInvitationReveal})
	outcomes := map[string]int{}
	for _, e := range page.Events {
		outcomes[e.Outcome+" "+e.Detail]++
	}
	if outcomes["success "] != 2 || outcomes["failed reason=credentials"] != 1 || outcomes["failed reason=rate_limited"] != 1 {
		t.Errorf("reveal events = %v", outcomes)
	}
	all, _ := r.log.List(context.Background(), audit.Filter{})
	raw, _ := json.Marshal(all.Events)
	if bytes.Contains(raw, []byte(c.Code)) || bytes.Contains(raw, []byte(rightPassword)) {
		t.Error("the audit log holds the code or the password")
	}
	if strings.Contains(r.logs.String(), rightPassword) || strings.Contains(r.logs.String(), c.Code) {
		t.Error("the log holds the code or the password")
	}
}

// TestInvitationOpsRevealNeedsAPassword: without a password check a local
// session cannot reveal.
func TestInvitationOpsRevealNeedsAPassword(t *testing.T) {
	r := newCodeRig(t)
	reg := NewRegistry(codeCatalog(t))
	r.reg = reg
	r.d.Handlers = reg
	az := r.d.Authz
	if err := RegisterInvitationCodeHandlers(reg, InvitationCodeConfig{
		Service: r.svc, Decider: az, HubURL: func(*http.Request) string { return "https://hub.example" },
	}); err != nil {
		t.Fatal(err)
	}
	r.as("alice")
	c := r.create(t, `{}`)
	b, _ := json.Marshal(ops.InvitationRevealArgs{ID: c.ID, Password: rightPassword})
	w := r.do("POST", "/api/v1/ops/invitation_reveal", string(b))
	if code, _ := apiError(t, w); code != proto.CodeReauthUnavailable || strings.Contains(w.Body.String(), c.Code) {
		t.Errorf("no password check = %d %s", w.Code, w.Body)
	}
}

// TestInvitationOpsReissue covers worker_enrollment_reissue (H5): the new
// code is bound to the Worker's key; only the owner or an admin may issue
// it, and only for a Worker that enrolled with a code and never connected.
func TestInvitationOpsReissue(t *testing.T) {
	r := newCodeRig(t)
	ctx := context.Background()
	r.as("alice")
	first := r.create(t, `{}`)
	key := bytes.Repeat([]byte{5}, 32)
	enrolled, err := r.st.EnrollWithCode(ctx, store.EnrollCodeParams{
		PairingID: first.PairingID, Pub: key, Name: "pi", WorkerID: store.NewID(), Now: store.UnixMS(time.Now()),
	})
	if err != nil {
		t.Fatal(err)
	}
	w := enrolled.Worker
	var res ops.InvitationCodeCreateResult
	if resp := r.call(t, ops.OpWorkerEnrollmentReissue, `{"worker_id":"`+w.ID+`"}`, &res); resp.Code != 200 {
		t.Fatalf("re-issue: %d %s", resp.Code, resp.Body)
	}
	if !strings.HasPrefix(res.Code, "MN-") || res.ExpiresAt == nil || res.ApproveAtOnce || res.Command != "minion worker up --server https://hub.example --code "+res.Code ||
		res.Kind != ops.KindPrivate || res.MaxUses != 1 {
		t.Errorf("repair code = %+v", res)
	}
	row, err := r.st.InvitationCodeByID(ctx, res.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(row.BoundWorkerPub, key) {
		t.Fatalf("the repair code is not bound to the Worker's key: %+v", row)
	}
	// Only that key can use it, and it gets its row back.
	if _, err := r.st.EnrollWithCode(ctx, store.EnrollCodeParams{
		PairingID: res.PairingID, Pub: bytes.Repeat([]byte{6}, 32), Name: "x", WorkerID: store.NewID(), Now: store.UnixMS(time.Now()),
	}); !errors.Is(err, store.ErrInvitationCodeBound) {
		t.Errorf("another key: %v", err)
	}
	back, err := r.st.EnrollWithCode(ctx, store.EnrollCodeParams{
		PairingID: res.PairingID, Pub: key, Name: "pi", WorkerID: store.NewID(), Now: store.UnixMS(time.Now()),
	})
	if err != nil || !back.Existing || back.Worker.ID != w.ID {
		t.Errorf("the Worker's key = %+v, %v", back, err)
	}
	// The repair code is in the owner's list.
	var l ops.InvitationCodeListResult
	r.call(t, ops.OpInvitationList, `{}`, &l)
	if len(l.Invitations) != 2 || l.Invitations[0].ID != res.ID || l.Invitations[0].Creator != "alice" {
		t.Errorf("list = %+v", l)
	}
	// Another user is refused by the authorizer; an admin may issue it.
	r.as("bob")
	if resp := r.call(t, ops.OpWorkerEnrollmentReissue, `{"worker_id":"`+w.ID+`"}`, nil); resp.Code != 403 && resp.Code != 404 {
		t.Errorf("bob: %d %s", resp.Code, resp.Body)
	}
	r.as("root")
	if resp := r.call(t, ops.OpWorkerEnrollmentReissue, `{"worker_id":"`+w.ID+`"}`, nil); resp.Code != 200 {
		t.Errorf("admin: %d %s", resp.Code, resp.Body)
	}
	// A Worker that has connected is not eligible.
	if _, err := r.st.MarkFirstConnected(ctx, w.ID, store.UnixMS(time.Now())); err != nil {
		t.Fatal(err)
	}
	resp := r.call(t, ops.OpWorkerEnrollmentReissue, `{"worker_id":"`+w.ID+`"}`, nil)
	if code, _ := apiError(t, resp); code != proto.CodeConflict {
		t.Errorf("connected Worker: %d %s", resp.Code, resp.Body)
	}
	if resp := r.call(t, ops.OpWorkerEnrollmentReissue, `{"worker_id":"nope"}`, nil); resp.Code != 400 {
		t.Errorf("malformed id: %d", resp.Code)
	}
	// A GET cannot issue a code.
	if resp := r.do("GET", "/api/v1/ops/worker_enrollment_reissue?worker_id="+w.ID, ""); resp.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET = %d", resp.Code)
	}
}

// TestInvitationOpsHandlersFitTheCodeFormsOnly: the handlers register on a
// catalog with the code forms, and on the Default catalog only while it holds
// them (the build switch of epic E1).
func TestInvitationOpsHandlersFitTheCodeFormsOnly(t *testing.T) {
	cfg := InvitationCodeConfig{Service: &workers.Invitations{}, Decider: &fakeDecider{}, HubURL: func(*http.Request) string { return "" }}
	if err := RegisterInvitationCodeHandlers(NewRegistry(codeCatalog(t)), cfg); err != nil {
		t.Fatal(err)
	}
	err := RegisterInvitationCodeHandlers(NewRegistry(ops.Default), cfg)
	if (err == nil) != proto.EnrollCodeEnabled {
		t.Errorf("Default catalog with the switch %v: %v", proto.EnrollCodeEnabled, err)
	}
	for _, bad := range []InvitationCodeConfig{
		{Decider: cfg.Decider, HubURL: cfg.HubURL},
		{Service: cfg.Service, HubURL: cfg.HubURL},
		{Service: cfg.Service, Decider: cfg.Decider},
	} {
		if err := RegisterInvitationCodeHandlers(NewRegistry(codeCatalog(t)), bad); err == nil {
			t.Errorf("incomplete config accepted: %+v", bad)
		}
	}
}

func TestInvitationOpsWorkerUpCommand(t *testing.T) {
	short, err := identity.ParsePairingCode("mn-abcd-efgh")
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"https://hub.example":         "minion worker up --server https://hub.example --code MN-ABCD-EFGH",
		"https://[2001:db8::1]:8443":  "minion worker up --server https://[2001:db8::1]:8443 --code MN-ABCD-EFGH",
		"https://hub.example/a b":     "minion worker up --server 'https://hub.example/a b' --code MN-ABCD-EFGH",
		"https://hub.example/it's;rm": `minion worker up --server 'https://hub.example/it'\''s;rm' --code MN-ABCD-EFGH`,
	} {
		if got := WorkerUpCommand(in, short); got != want {
			t.Errorf("WorkerUpCommand(%q) = %q, want %q", in, got, want)
		}
	}
	long, err := identity.ParsePairingCode("ABCDEFGHJKMN")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := WorkerUpCommand("https://hub.example", long), "minion worker up --server https://hub.example --code MN-ABCD-EFGH-JKMN"; got != want {
		t.Errorf("long code: %q, want %q", got, want)
	}
}

// TestInvitationOpsKindAndUsesByRole covers the kind and the number of uses
// of invitation_create (Q2): infrastructure and more than 100 uses only for
// an admin, the long form for a code with more than one use, and the list
// rows with kind, max_uses and uses.
func TestInvitationOpsKindAndUsesByRole(t *testing.T) {
	r := newCodeRig(t)
	ctx := context.Background()
	r.as("alice")
	for body, want := range map[string]proto.Code{
		`{"kind":"infrastructure"}`: proto.CodeForbidden,
		`{"max_uses":101}`:          proto.CodeInvalidArgument,
		`{"max_uses":1000001}`:      proto.CodeInvalidArgument,
		`{"max_uses":-1}`:           proto.CodeInvalidArgument,
		`{"kind":"shared"}`:         proto.CodeInvalidArgument,
	} {
		w := r.call(t, ops.OpInvitationCreate, body, nil)
		if code, _ := apiError(t, w); code != want {
			t.Errorf("alice %s = %d %s, want %s", body, w.Code, w.Body, want)
		}
	}
	isLong := func(code string) bool {
		c, err := identity.ParsePairingCode(code)
		return err == nil && len(c.Canonical()) == 12 && code == c.String()
	}
	fleet := r.create(t, `{"max_uses":100,"kind":"private"}`)
	if fleet.Kind != ops.KindPrivate || fleet.MaxUses != 100 || !isLong(fleet.Code) || fleet.PairingID != fleet.Code[3:7] ||
		fleet.Command != "minion worker up --server https://hub.example --code "+fleet.Code {
		t.Errorf("a code for 100 Workers = %+v", fleet)
	}
	three := r.create(t, `{"max_uses":3}`)
	if three.MaxUses != 3 || !isLong(three.Code) {
		t.Errorf("a code for 3 Workers = %+v", three)
	}
	if one := r.create(t, `{"max_uses":1}`); one.MaxUses != 1 || isLong(one.Code) || len(one.Code) != 12 {
		t.Errorf("a code for one Worker = %+v", one)
	}

	r.as("root")
	infra := r.create(t, `{"kind":"infrastructure"}`)
	if infra.Kind != ops.KindInfrastructure || infra.MaxUses != 1 || isLong(infra.Code) {
		t.Errorf("an admin's infrastructure code = %+v", infra)
	}
	most := r.create(t, `{"kind":"infrastructure","max_uses":1000000}`)
	if most.Kind != ops.KindInfrastructure || most.MaxUses != 1000000 || !isLong(most.Code) {
		t.Errorf("an admin's code for 1000000 Workers = %+v", most)
	}
	// An infrastructure code makes a shared Worker owned by the admin.
	res, err := r.st.EnrollWithCode(ctx, store.EnrollCodeParams{
		PairingID: infra.PairingID, Pub: bytes.Repeat([]byte{7}, 32), Name: "nas", WorkerID: store.NewID(), Now: store.UnixMS(time.Now()),
	})
	if err != nil || res.Worker.Kind != store.WorkerKindInfrastructure || res.Worker.OwnerID != "root" {
		t.Errorf("enrolled with an infrastructure code = %+v, %v", res.Worker, err)
	}

	// The list rows: each new Worker takes one use; the code is used once
	// every use is taken.
	byID := func(id string) ops.InvitationCodeInfo {
		t.Helper()
		var l ops.InvitationCodeListResult
		if w := r.call(t, ops.OpInvitationList, `{}`, &l); w.Code != 200 {
			t.Fatalf("list: %d %s", w.Code, w.Body)
		}
		for _, in := range l.Invitations {
			if in.ID == id {
				return in
			}
		}
		t.Fatalf("%s is not listed", id)
		return ops.InvitationCodeInfo{}
	}
	if got := byID(infra.ID); got.Kind != ops.KindInfrastructure || got.MaxUses != 1 || got.Uses != 1 || got.State != ops.InvitationUsed {
		t.Errorf("the used infrastructure code = %+v", got)
	}
	for i := range 3 {
		if _, err := r.st.EnrollWithCode(ctx, store.EnrollCodeParams{
			PairingID: three.PairingID, Pub: bytes.Repeat([]byte{byte(20 + i)}, 32), Name: "pi", WorkerID: store.NewID(), Now: store.UnixMS(time.Now()),
		}); err != nil {
			t.Fatal(err)
		}
		got := byID(three.ID)
		want := ops.InvitationActive
		if i == 2 {
			want = ops.InvitationUsed
		}
		if got.Kind != ops.KindPrivate || got.MaxUses != 3 || got.Uses != i+1 || got.State != want || got.UsedByWorkerID != "" {
			t.Errorf("after %d Workers: %+v", i+1, got)
		}
	}
}
