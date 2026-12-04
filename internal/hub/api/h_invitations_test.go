package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The tests of this file check how the invitation handlers derive the caller
// of the invitation service (invitationHandlers.caller): the user, the actor,
// act-as and whether the caller is an admin, also for an API key with a
// scope. Since epic E1 the invitation operations are the code forms
// (h_invitation_codes.go); no operation makes an invitation key.

// invCatalog is a catalog with invitation_create, invitation_list and
// invitation_revoke as the Default catalog holds them.
func invCatalog(t testing.TB) *ops.Registry {
	t.Helper()
	cat := ops.NewRegistry()
	for _, n := range []string{ops.OpInvitationCreate, ops.OpInvitationList, ops.OpInvitationRevoke} {
		op, ok := ops.Lookup(n)
		if !ok {
			t.Fatalf("ops.Default lacks %s", n)
		}
		cat.Register(op)
	}
	return cat
}

// fakeInvitations records the callers and answers from fixed values.
type fakeInvitations struct {
	mu      sync.Mutex
	callers []workers.InvitationCaller
	create  workers.CodeCreateArgs
	all     bool
	revoked string
	err     error
}

func (f *fakeInvitations) CreateCode(_ context.Context, c workers.InvitationCaller, a workers.CodeCreateArgs) (workers.CodeCreated, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.callers, f.create = append(f.callers, c), a
	code, err := identity.ParsePairingCode("MN-ABCD-EFGH")
	if err != nil {
		panic(err)
	}
	return workers.CodeCreated{ID: "inv-1", PairingID: code.PairingID(), Code: code, Kind: a.Kind, MaxUses: a.MaxUses}, f.err
}

func (f *fakeInvitations) ListCodes(_ context.Context, c workers.InvitationCaller, all bool) ([]workers.CodeInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.callers, f.all = append(f.callers, c), all
	return nil, f.err
}

func (f *fakeInvitations) RevokeCode(_ context.Context, c workers.InvitationCaller, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.callers, f.revoked = append(f.callers, c), id
	return f.err
}

func (f *fakeInvitations) CheckReveal(context.Context, workers.InvitationCaller, string) error {
	return proto.NewError(proto.CodeNotFound, "invitation not found")
}

func (f *fakeInvitations) RevealCode(context.Context, workers.InvitationCaller, string) (identity.PairingCode, error) {
	return identity.PairingCode{}, proto.NewError(proto.CodeNotFound, "invitation not found")
}

func (f *fakeInvitations) AuditRevealRefused(context.Context, workers.InvitationCaller, string, string) {
}

func (f *fakeInvitations) ReissueEnrollment(context.Context, workers.InvitationCaller, string) (workers.CodeCreated, error) {
	return workers.CodeCreated{}, proto.NewError(proto.CodeNotFound, "worker not found")
}

type invRig struct {
	*rig
	svc *fakeInvitations
}

func newInvRig(t *testing.T) *invRig {
	t.Helper()
	cat := codeCatalog(t)
	r := &rig{
		authn: &fakeAuthn{id: testIdentity}, decide: &fakeDecider{}, audit: &fakeAudit{},
		reg: NewRegistry(cat), mux: http.NewServeMux(), logs: &strings.Builder{},
	}
	r.d = &Dispatcher{Catalog: cat, Handlers: r.reg, Auth: r.authn, Authz: r.decide, Audit: r.audit, Log: testLogger(r.logs)}
	var err error
	if r.router, err = NewRouter(r.d, r.mux); err != nil {
		t.Fatal(err)
	}
	svc := &fakeInvitations{}
	err = RegisterInvitationCodeHandlers(r.reg, InvitationCodeConfig{
		Service: svc, Decider: r.decide, HubURL: func(*http.Request) string { return "https://hub.example" },
	})
	if err != nil {
		t.Fatal(err)
	}
	return &invRig{rig: r, svc: svc}
}

// adminOnManage makes the decider grant manage and refuse everything else
// that is not the caller's own operate/read: it models an admin.
func adminDecider(c decideCall) error {
	return nil
}

func userDecider(c decideCall) error {
	if c.accepted.Permits(ops.ActionManage) && len(c.accepted) == 1 {
		return proto.NewError(proto.CodeForbidden, "not allowed")
	}
	return nil
}

func TestInvitationCreateHandlerPassesTheCallerAndArguments(t *testing.T) {
	r := newInvRig(t)
	r.decide.fn = userDecider
	w := r.do("POST", "/api/v1/ops/invitation_create", `{"label":"lab","validity":"1w","kind":"private","max_uses":3}`)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var res ops.InvitationCodeCreateResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Code != "MN-ABCD-EFGH" || res.ID != "inv-1" {
		t.Fatalf("result = %+v err=%v", res, err)
	}
	if len(r.svc.callers) != 1 {
		t.Fatalf("callers = %+v", r.svc.callers)
	}
	c := r.svc.callers[0]
	if c.UserID != "user-1" || c.Actor != "user-1" || c.ActingAs != "" || c.Admin {
		t.Errorf("caller = %+v", c)
	}
	if a := r.svc.create; a.Label != "lab" || a.Validity != 7*24*time.Hour || a.Unlimited || a.Kind != "private" || a.MaxUses != 3 {
		t.Errorf("args = %+v", a)
	}
	// The dispatcher decided operate on the caller's own user resource; the
	// handler asked for manage on the same resource to tell admins apart.
	calls := r.decide.calls
	if len(calls) != 2 {
		t.Fatalf("decide calls = %d", len(calls))
	}
	if calls[0].accepted.String() != "operate" || calls[0].res != (authz.UserResource{ID: "user-1"}) {
		t.Errorf("first decision = %+v", calls[0])
	}
	if calls[1].accepted.String() != "manage" || calls[1].res != (authz.UserResource{ID: "user-1"}) {
		t.Errorf("admin probe = %+v", calls[1])
	}
}

func TestInvitationHandlersSeeAnAdmin(t *testing.T) {
	r := newInvRig(t)
	r.decide.fn = adminDecider
	r.authn.id = Identity{Principal: authz.NewSessionPrincipal("root"), Actor: "root", Via: ViaSession, IP: testIdentity.IP}
	if w := r.do("POST", "/api/v1/ops/invitation_list", `{}`); w.Code != 200 || !r.svc.all {
		t.Fatalf("list: %d %s all=%v", w.Code, w.Body, r.svc.all)
	}
	if !r.svc.callers[0].Admin {
		t.Errorf("caller = %+v, want Admin", r.svc.callers[0])
	}
	if raw := r.do("GET", "/api/v1/ops/invitation_list", "").Body.String(); !strings.Contains(raw, `"invitations":[]`) {
		t.Errorf("empty list = %s", raw)
	}
}

func TestInvitationHandlerActAsKeepsBothIdentities(t *testing.T) {
	r := newInvRig(t)
	r.decide.fn = userDecider
	r.authn.id = Identity{
		Principal: authz.Principal{Kind: authz.KindActAs, UserID: "alice", ActorID: "root"}, Actor: "root", ActingAs: "alice",
		Via: ViaSession, IP: testIdentity.IP,
	}
	if w := r.do("POST", "/api/v1/ops/invitation_create", `{"validity":"1h"}`); w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	c := r.svc.callers[0]
	if c.UserID != "alice" || c.Actor != "root" || c.ActingAs != "alice" {
		t.Errorf("caller = %+v", c)
	}
}

func TestInvitationRevokeHandler(t *testing.T) {
	r := newInvRig(t)
	r.decide.fn = userDecider
	id := ops.NewUUIDv7()
	w := r.do("POST", "/api/v1/ops/invitation_revoke", `{"request_id":"`+ops.NewUUIDv7()+`","id":"`+id+`"}`)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var res ops.WriteResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Outcome != ops.OutcomeDelivered {
		t.Fatalf("result = %+v err=%v", res, err)
	}
	if r.svc.revoked != id {
		t.Errorf("revoked %q, want %q", r.svc.revoked, id)
	}
	// The dispatcher audits the write op.
	evs := r.audit.all()
	if len(evs) != 1 || evs[0].Action != ops.OpInvitationRevoke || evs[0].Outcome != AuditOutcomeSuccess {
		t.Errorf("audit = %+v", evs)
	}
	// Bad arguments never reach the service.
	r.svc.revoked = ""
	for name, body := range map[string]string{
		"no request id": `{"id":"` + id + `"}`,
		"bad id":        `{"request_id":"` + ops.NewUUIDv7() + `","id":"x"}`,
	} {
		if w := r.do("POST", "/api/v1/ops/invitation_revoke", body); w.Code != 400 || r.svc.revoked != "" {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
}

func TestInvitationServiceErrorsKeepTheirCodes(t *testing.T) {
	r := newInvRig(t)
	r.decide.fn = userDecider
	for err, want := range map[error]int{
		proto.NewError(proto.CodeForbidden, "only an admin"): 403,
		proto.NewError(proto.CodeNotFound, "gone"):           404,
		errors.New("database exploded"):                      500,
	} {
		r.svc.err = err
		w := r.do("POST", "/api/v1/ops/invitation_create", `{"validity":"1h"}`)
		if w.Code != want {
			t.Errorf("%v: status %d, want %d", err, w.Code, want)
		}
		if strings.Contains(w.Body.String(), "exploded") {
			t.Errorf("the response leaks the internal error: %s", w.Body)
		}
	}
}

func TestInvitationAdminProbeFailureIsNotTreatedAsAdmin(t *testing.T) {
	r := newInvRig(t)
	r.decide.fn = func(c decideCall) error {
		if c.accepted.Permits(ops.ActionManage) {
			return errors.New("user lookup failed")
		}
		return nil
	}
	w := r.do("POST", "/api/v1/ops/invitation_create", `{"validity":"1h","kind":"infrastructure"}`)
	if w.Code != 500 || len(r.svc.callers) != 0 {
		t.Errorf("status %d, service called %d times: %s", w.Code, len(r.svc.callers), w.Body)
	}
}

func TestInvitationValidationRunsBeforeTheHandler(t *testing.T) {
	r := newInvRig(t)
	for name, body := range map[string]string{
		"validity": `{"validity":"3x"}`,
		"kind":     `{"validity":"1h","kind":"x"}`,
		"max_uses": `{"validity":"1h","max_uses":-1}`,
		"label":    `{"label":"bad\u0000label"}`,
	} {
		if w := r.do("POST", "/api/v1/ops/invitation_create", body); w.Code != 400 {
			t.Errorf("%s: status %d", name, w.Code)
		}
	}
	if len(r.svc.callers) != 0 {
		t.Error("the service ran for an invalid request")
	}
}

func TestRegisterInvitationHandlersNeedsItsPorts(t *testing.T) {
	cfg := InvitationCodeConfig{Service: &fakeInvitations{}, Decider: &fakeDecider{}, HubURL: func(*http.Request) string { return "" }}
	reg := NewRegistry(invCatalog(t))
	if err := RegisterInvitationCodeHandlers(reg, cfg); err == nil {
		t.Error("registration against a catalog without invitation_reveal succeeded")
	}
	reg = NewRegistry(codeCatalog(t))
	if err := RegisterInvitationCodeHandlers(reg, cfg); err != nil {
		t.Fatal(err)
	}
	if err := RegisterInvitationCodeHandlers(reg, cfg); err == nil {
		t.Error("a second registration was accepted")
	}
	// A catalog without the operations fails at registration, not on a request.
	if err := RegisterInvitationCodeHandlers(NewRegistry(ops.NewRegistry()), cfg); err == nil {
		t.Error("registration against an empty catalog succeeded")
	}
}

// --- the whole path with the real service, store and authorizer ---

type fakeUsers map[string]authz.UserState

func (f fakeUsers) User(_ context.Context, id string) (authz.UserState, error) {
	u, ok := f[id]
	if !ok {
		return authz.UserState{}, authz.ErrNotFound
	}
	return u, nil
}

func TestInvitationsEndToEndThroughTheDispatcher(t *testing.T) {
	r := newCodeRig(t)
	// A user creates a code in their own space.
	r.as("alice")
	aliceCode := r.create(t, `{"label":"pi","validity":"4h"}`)
	if !strings.HasPrefix(aliceCode.Code, "MN-") || aliceCode.Kind != "private" || aliceCode.ExpiresAt == nil {
		t.Errorf("created = %+v", aliceCode)
	}
	// ... but not one for infrastructure Workers.
	if w := r.call(t, "invitation_create", `{"validity":"1w","kind":"infrastructure"}`, nil); w.Code != 403 {
		t.Errorf("user creating an infrastructure code: %d %s", w.Code, w.Body)
	}
	var list ops.InvitationCodeListResult
	r.call(t, "invitation_list", `{}`, &list)
	if len(list.Invitations) != 1 || list.Invitations[0].ID != aliceCode.ID || list.Invitations[0].State != "active" {
		t.Fatalf("alice's list = %+v", list)
	}
	if strings.Contains(r.do("POST", "/api/v1/ops/invitation_list", "{}").Body.String(), aliceCode.Code) {
		t.Error("the list holds the code")
	}

	// The admin creates an infrastructure code and sees everything.
	r.as("root")
	rootCode := r.create(t, `{"validity":"unlimited","kind":"infrastructure"}`)
	if rootCode.Kind != "infrastructure" {
		t.Fatalf("admin create = %+v", rootCode)
	}
	r.call(t, "invitation_list", `{}`, &list)
	if len(list.Invitations) != 2 {
		t.Errorf("admin list = %d codes, want 2", len(list.Invitations))
	}

	// Another user cannot see or revoke alice's code: not_found.
	r.as("bob")
	r.call(t, "invitation_list", `{}`, &list)
	if len(list.Invitations) != 0 {
		t.Errorf("bob sees %d codes", len(list.Invitations))
	}
	revoke := func(id string) *httptest.ResponseRecorder {
		return r.call(t, "invitation_revoke", `{"request_id":"`+ops.NewUUIDv7()+`","id":"`+id+`"}`, nil)
	}
	if w := revoke(aliceCode.ID); w.Code != 404 {
		t.Errorf("bob revoking alice's code: %d %s", w.Code, w.Body)
	}

	// The creator revokes; the list shows it.
	r.as("alice")
	if w := revoke(aliceCode.ID); w.Code != 200 {
		t.Fatalf("alice revoking: %d %s", w.Code, w.Body)
	}
	r.call(t, "invitation_list", `{}`, &list)
	if list.Invitations[0].State != "revoked" {
		t.Errorf("after revoke: %+v", list.Invitations[0])
	}
	// The admin may revoke any code.
	r.as("root")
	if w := revoke(rootCode.ID); w.Code != 200 {
		t.Errorf("admin revoke: %d %s", w.Code, w.Body)
	}

	// The audit log has the creations and revocations, no codes.
	page, err := r.log.List(context.Background(), audit.Filter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]int{}
	for _, e := range page.Events {
		actions[e.Action+"/"+e.Outcome]++
		for _, c := range []string{aliceCode.Code, rootCode.Code} {
			if strings.Contains(e.Target, c) || strings.Contains(e.Detail, c) {
				t.Errorf("audit event leaks a code: %+v", e)
			}
		}
	}
	for want, n := range map[string]int{
		"invitation.create/success": 2, "invitation.revoke/success": 2, "invitation_revoke/failed": 1,
	} {
		if actions[want] != n {
			t.Errorf("audit %s = %d, want %d (all: %v)", want, actions[want], n, actions)
		}
	}
}

// Creating a code changes state, so it must not be reachable by GET: a cookie
// session needs no CSRF token on GET, so a cross-site navigation could create
// a code.
func TestInvitationCreateIsNotReachableByGET(t *testing.T) {
	r := newCodeRig(t)
	r.as("alice")
	for _, m := range []string{"GET", "HEAD", "PUT", "DELETE"} {
		w := r.do(m, "/api/v1/ops/invitation_create?validity=unlimited", "")
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: status %d, want 405: %s", m, w.Code, w.Body)
		}
	}
	rows, err := r.st.ListInvitationCodes(context.Background(), "")
	if err != nil || len(rows) != 0 {
		t.Fatalf("codes after the refused requests = %d err=%v, want 0", len(rows), err)
	}
	if w := r.do("POST", "/api/v1/ops/invitation_create", `{"validity":"1h"}`); w.Code != 200 {
		t.Fatalf("POST: %d %s", w.Code, w.Body)
	}
	// Listing stays readable by GET.
	if w := r.do("GET", "/api/v1/ops/invitation_list", ""); w.Code != 200 {
		t.Errorf("GET list: %d %s", w.Code, w.Body)
	}
}

// userScope grants the same actions on the listed users only.
type userScope map[string][]ops.Action

func (s userScope) Actions(res authz.ResolvedResource) []ops.Action { return s[res.UserID] }

var allOps = []ops.Action{ops.ActionRead, ops.ActionOperate, ops.ActionMessage, ops.ActionManage}

func (r *codeRig) asKey(owner string, scope authz.Scope) {
	r.authn.id = Identity{Principal: authz.NewAPIKeyPrincipal(owner, scope, ""), Actor: owner, Via: ViaAPIKey, IP: testIdentity.IP}
}

// An admin's API key that is scoped to the admin's own user resource must not
// list, revoke or make infrastructure codes beyond that scope.
func TestScopedAdminAPIKeyKeepsItsResourceScope(t *testing.T) {
	r := newCodeRig(t)
	r.as("alice")
	aliceCode := r.create(t, `{"validity":"1w"}`)
	r.as("root")
	rootCode := r.create(t, `{"validity":"1w"}`)
	revoke := func(id string) *httptest.ResponseRecorder {
		return r.call(t, "invitation_revoke", `{"request_id":"`+ops.NewUUIDv7()+`","id":"`+id+`"}`, nil)
	}
	revoked := func(id string) bool {
		row, err := r.st.InvitationCodeByID(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		return row.RevokedAt != 0
	}

	// A key limited to root's own resource.
	r.asKey("root", userScope{"root": allOps})
	var list ops.InvitationCodeListResult
	if w := r.call(t, "invitation_list", `{}`, &list); w.Code != 200 {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	if len(list.Invitations) != 1 || list.Invitations[0].ID != rootCode.ID {
		t.Errorf("the scoped key lists %+v, want only root's own code", list.Invitations)
	}
	if w := revoke(aliceCode.ID); w.Code != 404 {
		t.Errorf("revoking another user's code: %d %s, want 404", w.Code, w.Body)
	}
	if w := r.call(t, "invitation_create", `{"validity":"1w","kind":"infrastructure"}`, nil); w.Code != 403 {
		t.Errorf("infrastructure code from a scoped key: %d %s, want 403", w.Code, w.Body)
	}
	if revoked(aliceCode.ID) {
		t.Fatal("alice's code was revoked through the scoped key")
	}
	if w := revoke(rootCode.ID); w.Code != 200 {
		t.Errorf("revoking its own code: %d %s", w.Code, w.Body)
	}

	// A key whose scope also names alice reaches her codes but not bob's.
	r.as("bob")
	bobCode := r.create(t, `{"validity":"1w"}`)
	r.asKey("root", userScope{"root": allOps, "alice": allOps})
	r.call(t, "invitation_list", `{}`, &list)
	if len(list.Invitations) != 2 {
		t.Errorf("two-user scope lists %d codes, want 2: %+v", len(list.Invitations), list.Invitations)
	}
	for _, i := range list.Invitations {
		if i.ID == bobCode.ID {
			t.Error("the list shows a code of a user outside the scope")
		}
	}
	if w := revoke(bobCode.ID); w.Code != 404 {
		t.Errorf("revoking bob's code: %d, want 404", w.Code)
	}
	if w := revoke(aliceCode.ID); w.Code != 200 {
		t.Errorf("revoking alice's code: %d %s", w.Code, w.Body)
	}

	// An everything scope keeps the full admin reach, infrastructure codes too.
	r.asKey("root", everythingScope{})
	r.call(t, "invitation_list", `{}`, &list)
	if len(list.Invitations) != 3 {
		t.Errorf("everything scope lists %d codes, want 3", len(list.Invitations))
	}
	if w := revoke(bobCode.ID); w.Code != 200 {
		t.Errorf("everything scope revoking bob's code: %d %s", w.Code, w.Body)
	}
	if w := r.call(t, "invitation_create", `{"validity":"1w","kind":"infrastructure"}`, nil); w.Code != 200 {
		t.Errorf("infrastructure code from an everything scope: %d %s", w.Code, w.Body)
	}
}

type everythingScope struct{}

func (everythingScope) Actions(authz.ResolvedResource) []ops.Action { return allOps }
