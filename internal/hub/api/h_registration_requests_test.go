package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// testWorkerFP is the fingerprint of a Worker key.
const testWorkerFP = "to7lcal2ljtsreilmsriq6xqkqhemi67na4jpbthuy5k7slnwe7a"

// fakeRegistrations records the calls of the registration request handlers.
type fakeRegistrations struct {
	caller   workers.RegistrationCaller
	state    string
	approval workers.RegistrationApproval
	rejected [2]string
	infos    []workers.RegistrationRequestInfo
	err      error
}

func (f *fakeRegistrations) ListRequests(_ context.Context, c workers.RegistrationCaller, state string) ([]workers.RegistrationRequestInfo, error) {
	f.caller, f.state = c, state
	return f.infos, f.err
}

func (f *fakeRegistrations) Approve(_ context.Context, c workers.RegistrationCaller, a workers.RegistrationApproval) (store.WorkerRow, error) {
	f.caller, f.approval = c, a
	if f.err != nil {
		return store.WorkerRow{}, f.err
	}
	return store.WorkerRow{ID: "w-1", OwnerID: c.UserID}, nil
}

func (f *fakeRegistrations) Reject(_ context.Context, c workers.RegistrationCaller, id, reason string) error {
	f.caller, f.rejected = c, [2]string{id, reason}
	return f.err
}

// registrationRig serves the registration request operations with svc; the
// decider holds manage only for admin.
func registrationRig(t *testing.T, svc *fakeRegistrations, admin bool) *rig {
	t.Helper()
	cat := ops.NewRegistry()
	for _, op := range ops.RegistrationRequestOps() {
		cat.Register(op)
	}
	r := &rig{
		authn: &fakeAuthn{id: testIdentity}, audit: &fakeAudit{}, reg: NewRegistry(cat), mux: http.NewServeMux(), logs: &strings.Builder{},
		decide: &fakeDecider{fn: func(c decideCall) error {
			if !admin && c.accepted.Permits(ops.ActionManage) {
				return NewError(proto.CodeForbidden, "not allowed")
			}
			return nil
		}},
	}
	r.d = &Dispatcher{Catalog: cat, Handlers: r.reg, Auth: r.authn, Authz: r.decide, Audit: r.audit, Log: testLogger(r.logs)}
	var err error
	if r.router, err = NewRouter(r.d, r.mux); err != nil {
		t.Fatal(err)
	}
	if err := RegisterRegistrationRequestHandlers(r.reg, svc, r.decide); err != nil {
		t.Fatal(err)
	}
	return r
}

// TestRegistrationApprovalOps: the handlers pass the caller (admin or not,
// with the client address), the arguments and the results of the table of
// 5.5; the list shows the confirmation code to an admin only.
func TestRegistrationApprovalOps(t *testing.T) {
	created := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	info := workers.RegistrationRequestInfo{
		RegistrationRequestRow: store.RegistrationRequestRow{
			ID: "r-1", Name: "build-box", OS: "linux", Arch: "amd64", SourceAddr: "192.0.2.9", ProviderID: "default",
			Email: "alice@example.com", Origin: store.RegistrationOriginClient, SignInMethod: store.RegistrationSignInDevice,
			State: store.RegistrationAwaitingApproval, CreatedAt: created.UnixMilli(), ExpiresAt: created.Add(7 * 24 * time.Hour).UnixMilli(),
		},
		LinkedUserID: "user-1", WorkerFingerprint: testWorkerFP, ConfirmationCode: "482-107",
	}
	for _, admin := range []bool{true, false} {
		svc := &fakeRegistrations{infos: []workers.RegistrationRequestInfo{info}}
		r := registrationRig(t, svc, admin)
		w := r.do("POST", "/api/v1/ops/registration_request_list", `{"state":"awaiting_approval"}`)
		if w.Code != 200 {
			t.Fatalf("list: %d %s", w.Code, w.Body)
		}
		if svc.caller.UserID != "user-1" || svc.caller.Admin != admin || svc.caller.IP != testIdentity.IP || svc.state != "awaiting_approval" {
			t.Errorf("caller = %+v, state %q", svc.caller, svc.state)
		}
		var res ops.RegistrationRequestListResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || len(res.Requests) != 1 {
			t.Fatalf("list = %s, %v", w.Body, err)
		}
		got := res.Requests[0]
		if got.ID != "r-1" || got.WorkerName != "build-box" || got.Platform != "linux/amd64" || got.SourceAddress != "192.0.2.9" ||
			got.Identity != (ops.RegistrationIdentity{Provider: "default", Email: "alice@example.com"}) || got.LinkedUserID != "user-1" ||
			got.Origin != "client" || got.SignInMethod != "device" || got.WorkerFingerprint != testWorkerFP ||
			got.State != "awaiting_approval" || time.Time(got.CreatedAt) != created || time.Time(got.ExpiresAt) != created.Add(7*24*time.Hour) {
			t.Errorf("row = %+v", got)
		}
		if (got.ConfirmationCode == "482-107") != admin || strings.Contains(w.Body.String(), "nonce") {
			t.Errorf("admin %v: %s", admin, w.Body)
		}
	}

	svc := &fakeRegistrations{}
	r := registrationRig(t, svc, false)
	id := ops.NewUUIDv7()
	w := r.do("POST", "/api/v1/ops/registration_request_approve",
		`{"id":"`+id+`","worker_fingerprint":"`+testWorkerFP+`","confirmation_code":"482-107"}`)
	if w.Code != 200 {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	var ap ops.RegistrationRequestApproveResult
	if err := json.Unmarshal(w.Body.Bytes(), &ap); err != nil || ap != (ops.RegistrationRequestApproveResult{WorkerID: "w-1", OwnerID: "user-1"}) {
		t.Errorf("approve = %s, %v", w.Body, err)
	}
	if svc.approval != (workers.RegistrationApproval{ID: id, WorkerFingerprint: testWorkerFP, ConfirmationCode: "482-107"}) || svc.caller.Admin {
		t.Errorf("approval = %+v, caller %+v", svc.approval, svc.caller)
	}
	if w := r.do("GET", "/api/v1/ops/registration_request_approve?id="+id, ""); w.Code == 200 {
		t.Errorf("approve over GET: %d", w.Code)
	}
	w = r.do("POST", "/api/v1/ops/registration_request_reject", `{"request_id":"`+ops.NewUUIDv7()+`","id":"`+id+`","reason":"not mine"}`)
	if w.Code != 200 || svc.rejected != [2]string{id, "not mine"} {
		t.Errorf("reject: %d %s, %v", w.Code, w.Body, svc.rejected)
	}
}

// TestRegistrationApprovalOpsErrors: a wrong code is confirmation_code_wrong
// with the attempts left; a rate limit sets Retry-After.
func TestRegistrationApprovalOpsErrors(t *testing.T) {
	wrong := proto.NewError(proto.CodeConfirmationCodeWrong, "the confirmation code does not match")
	wrong.Details = json.RawMessage(`{"attempts_left":3}`)
	svc := &fakeRegistrations{err: wrong}
	r := registrationRig(t, svc, false)
	body := `{"id":"` + ops.NewUUIDv7() + `","worker_fingerprint":"` + testWorkerFP + `","confirmation_code":"000-000"}`
	w := r.do("POST", "/api/v1/ops/registration_request_approve", body)
	var env struct {
		Error struct {
			Code    proto.Code     `json:"code"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	if w.Code != 403 || json.Unmarshal(w.Body.Bytes(), &env) != nil || env.Error.Code != proto.CodeConfirmationCodeWrong ||
		env.Error.Details["attempts_left"] != float64(3) {
		t.Errorf("wrong code: %d %s", w.Code, w.Body)
	}
	svc.err = &workers.RateLimitError{Err: proto.NewError(proto.CodeRateLimited, "too many confirmation codes; retry later"), After: time.Minute}
	w = r.do("POST", "/api/v1/ops/registration_request_approve", body)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Errorf("rate limited: %d %s %v", w.Code, w.Body, w.Header())
	}
}

// TestRegistrationApprovalOpsCallers: a Worker identity and a key bound to a
// Worker decide nothing; an admin's API key keeps the rights of an admin
// only with a scope that reaches every user.
func TestRegistrationApprovalOpsCallers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		id    Identity
		code  int
		admin bool
	}{
		{"worker", Identity{Principal: authz.NewWorkerPrincipal("worker-1"), Actor: "worker:worker-1", Via: ViaAPIKey}, 403, false},
		{"bound key", Identity{Principal: authz.NewAPIKeyPrincipal("root", allScope{}, "worker-1"), Actor: "key:k1", Via: ViaAPIKey}, 403, false},
		{"scoped admin key", Identity{Principal: authz.NewAPIKeyPrincipal("root", allScope{}, ""), Actor: "key:k2", Via: ViaAPIKey}, 200, false},
		{"admin key", Identity{Principal: authz.NewAPIKeyPrincipal("root", everythingScope{}, ""), Actor: "key:k3", Via: ViaAPIKey}, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeRegistrations{}
			r := registrationRig(t, svc, true)
			r.authn.id = tc.id
			w := r.do("POST", "/api/v1/ops/registration_request_list", `{}`)
			if w.Code != tc.code {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if tc.code == 200 && (svc.caller.Admin != tc.admin || svc.caller.UserID != "root" || svc.caller.Actor != tc.id.Actor) {
				t.Errorf("caller = %+v", svc.caller)
			}
		})
	}
}
