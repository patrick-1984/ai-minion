package web

// Tests of the registration page of a Worker (epic E2, W5; H9, H27, P20,
// P24; G7).

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/local"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/oidc"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
)

const (
	regID     = "0190a1b2-c3d4-7e5f-8a6b-0000000000a1"
	regFP     = "joyg7dsohj3rluqb2vz5bkscg5rokxnl2yncyarhr6swzrwsstqa"
	regCode   = "731-905"
	regName   = "build-box"
	regSource = "198.51.100.7"
)

// fakeRegRequests is the registrations service of the page: the requests
// that wait for a sign-in on the Hub page, by id, with their provider ("" for
// a local account).
type fakeRegRequests struct {
	mu      sync.Mutex
	waiting map[string]string
	err     error
	filed   []string
	choices map[string][]proto.RegisterProvider
}

func (f *fakeRegRequests) PageProviders(id string) []proto.RegisterProvider {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.choices[id]
}

func (f *fakeRegRequests) PageSignIn(id string) (string, bool, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.waiting[id]
	return p, ok && p == "", ok
}

func (f *fakeRegRequests) SignedIn(_ context.Context, id string, who workers.SignInIdentity) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.filed = append(f.filed, id+" "+who.LocalUserID+" "+who.Email)
	delete(f.waiting, id)
	return nil
}

func (f *fakeRegRequests) filings() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.filed...)
}

// fakePasswords is the local login: the password "right" of any name is
// right; err, when set, is its answer.
type fakePasswords struct {
	mu    sync.Mutex
	calls []local.Credentials
	err   error
}

func (f *fakePasswords) Authenticate(_ context.Context, c local.Credentials) (store.UserRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	if f.err != nil {
		return store.UserRow{}, f.err
	}
	if c.Password != "right" {
		return store.UserRow{}, local.ErrInvalidCredentials
	}
	return store.UserRow{ID: "u-" + c.Identifier, Username: c.Identifier}, nil
}

func (f *fakePasswords) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type regLimiter struct{ deny bool }

func (l regLimiter) Allow(p ratelimit.Policy, _ netip.Addr, _ string) (bool, time.Duration) {
	return !l.deny || p != ratelimit.PolicyRegisterPage, time.Second
}

// regPages connects the registration page to fakes and returns the server
// of a registry that has the page and one other page.
func regPages(t *testing.T, waiting map[string]string) (*Server, *fakeRegRequests, *fakePasswords) {
	t.Helper()
	reqs := &fakeRegRequests{waiting: waiting}
	pw := &fakePasswords{}
	t.Cleanup(SetRegistrationPages(&RegistrationPages{Requests: reqs, Passwords: pw, Limiter: regLimiter{},
		ClientIP: func(*http.Request) netip.Addr { return netip.MustParseAddr("192.0.2.1") }}))
	reg := NewRegistry()
	registerRegistrationPages(reg)
	if err := reg.RegisterPage(Page{Pattern: "/workers", Title: "Workers", Template: "probe.html"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.RegisterNav(NavItem{Label: "Workers", Path: "/workers"}); err != nil {
		t.Fatal(err)
	}
	return newServer(t, reg), reqs, pw
}

// httptestPost is a form post of htmx with the extra headers hdr (name,
// value, ...).
func httptestPost(path string, form url.Values, hdr ...string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	return req
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// waitingRequest is the list of the operation with the request, as an admin
// sees it (with the code) or another user (without).
func waitingRequest(admin bool, linked string) ops.RegistrationRequestListResult {
	q := ops.RegistrationRequestInfo{
		ID: regID, WorkerName: regName, Platform: "linux/amd64", SourceAddress: regSource,
		Identity: ops.RegistrationIdentity{Provider: "default", Email: "alice@example.com"}, LinkedUserID: linked,
		Origin: "client", SignInMethod: "page", WorkerFingerprint: regFP, State: ops.RegistrationAwaitingApproval,
		CreatedAt: onbTime, ExpiresAt: onbWeek,
	}
	if admin {
		q.ConfirmationCode = regCode
	}
	return ops.RegistrationRequestListResult{Requests: []ops.RegistrationRequestInfo{q}}
}

// Before the sign-in the page shows nothing about the client: only the
// sign-in at the request's provider, with the purpose register. It reads no
// list and shows nothing else of the Hub, to a visitor with or without a
// session.
func TestRegisterPageShowsNothingBeforeTheSignIn(t *testing.T) {
	srv, _, _ := regPages(t, map[string]string{regID: "corp"})
	f := newFakeOps().reply(ops.OpRegistrationRequestList, waitingRequest(true, ""))
	connect(t, f)
	for _, who := range []string{"", adminHeader} {
		var hdr []string
		if who != "" {
			hdr = []string{"X-Test-Session", who}
		}
		rec := get(t, srv, registerPagePath(regID), hdr...)
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("GET as %q = %d %v", who, rec.Code, rec.Header())
		}
		body := mainOf(t, rec.Body.String())
		mustHave(t, body, "Sign in to register a Worker", `href="`+html.EscapeString(oidc.RegisterStartPath("corp", regID))+`"`)
		mustNotHave(t, body, regName, regSource, "linux/amd64", regCode, "alice@example.com", "data-register-local", "Approve", "nonce")
	}
	if n := f.total(); n != 0 {
		t.Errorf("%d operations were called before the sign-in", n)
	}
	anon := get(t, srv, registerPagePath(regID)).Body.String()
	mustNotHave(t, anon, `id="site-nav"`, `href="/workers"`, "data-hub-identity")
}

// A visitor without a session reaches no other Hub page; an id that is not
// a request id, and a Hub without the registrations, have no page.
func TestRegisterPageNoOtherPageReachable(t *testing.T) {
	srv, _, _ := regPages(t, map[string]string{regID: "corp"})
	for _, p := range []string{"/workers", "/", pathRegister, registerPagePath(regID) + "/approve"} {
		if rec := get(t, srv, p); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), pathLogin) {
			t.Errorf("GET %s = %d %q", p, rec.Code, rec.Header().Get("Location"))
		}
	}
	f := newFakeOps()
	connect(t, f)
	for _, p := range []string{registerPagePath(regID) + "/approve", registerPagePath(regID) + "/reject"} {
		if rec := post(t, srv, p, "", url.Values{"worker_fingerprint": {regFP}}); !strings.HasPrefix(rec.Header().Get("HX-Redirect"), pathLogin) {
			t.Errorf("POST %s = %d %v", p, rec.Code, rec.Header())
		}
	}
	if f.total() != 0 {
		t.Errorf("operations called without a session: %d", f.total())
	}
	if rec := get(t, srv, registerPagePath("not-a-request")); rec.Code != http.StatusNotFound {
		t.Errorf("malformed id = %d", rec.Code)
	}
	SetRegistrationPages(nil)
	if rec := get(t, srv, registerPagePath(regID)); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "Sign in to register") {
		t.Errorf("without the registrations = %d", rec.Code)
	}
}

// The Hub serves the page; a public page or route cannot be limited to
// roles.
func TestRegisterPageServed(t *testing.T) {
	DefaultRegistry.mu.Lock()
	served := DefaultRegistry.hasPattern("GET " + pathRegister + "/{id}")
	DefaultRegistry.mu.Unlock()
	if !served {
		t.Error("the registration page is not served")
	}
	reg := NewRegistry()
	if err := reg.RegisterPage(Page{Pattern: "/p", Public: true, Roles: []authz.Role{authz.RoleAdmin}}); err == nil {
		t.Error("a public page with roles was registered")
	}
	if err := reg.RegisterRoute(Route{Pattern: "POST /p", Public: true, Roles: []authz.Role{authz.RoleUser}, Handler: http.NotFoundHandler()}); err == nil {
		t.Error("a public route with roles was registered")
	}
}

// The register_page limit by client address applies to the page and to the
// sign-in of a local account.
func TestRegisterPageRateLimit(t *testing.T) {
	srv, _, pw := regPages(t, map[string]string{regID: ""})
	p := registrationPages.Load()
	p.Limiter = regLimiter{deny: true}
	if rec := get(t, srv, registerPagePath(regID)); rec.Code != http.StatusTooManyRequests {
		t.Errorf("GET = %d", rec.Code)
	}
	rec := post(t, srv, registerPagePath(regID)+"/signin", "", url.Values{"username": {"jordan"}, "password": {"right"}})
	mustHave(t, rec.Body.String(), "Too many requests")
	if pw.count() != 0 {
		t.Errorf("the password was checked %d times", pw.count())
	}
}

// Once the request waits for approval, only a session that may decide it
// sees it with the approval controls (P24): an admin with the code and the
// owner, a user with the field for the code. Anybody else reads that an
// admin approves it; a visitor without a session is offered the Hub sign-in.
func TestRegisterPageApprovalControls(t *testing.T) {
	srv, _, _ := regPages(t, map[string]string{})

	t.Run("no session", func(t *testing.T) {
		f := newFakeOps()
		connect(t, f)
		body := mainOf(t, get(t, srv, registerPagePath(regID)).Body.String())
		mustHave(t, body, "A Hub admin approves this registration request",
			`href="/login?next=`+url.QueryEscape(registerPagePath(regID))+`"`)
		mustNotHave(t, body, "data-register-approve", "data-register-reject", regName, regCode)
		if f.total() != 0 {
			t.Errorf("operations called: %d", f.total())
		}
	})

	t.Run("admin", func(t *testing.T) {
		users := ops.UsersListResult{Users: []ops.UserInfo{
			{ID: "u-alice", Username: "alice", Active: true}, {ID: "u-carol", Username: "carol", Active: true},
			{ID: "u-dave", Username: "dave", Active: false},
		}}
		connect(t, newFakeOps().reply(ops.OpRegistrationRequestList, waitingRequest(true, "")).reply(ops.OpUsersList, users))
		body := mainOf(t, get(t, srv, registerPagePath(regID), "X-Test-Session", adminHeader).Body.String())
		mustHave(t, body, regName, regSource, "linux/amd64", "alice@example.com", `<code data-confirmation-code>`+regCode+`</code>`,
			identity.Fingerprint(regFP).Words(), `<input type="hidden" name="worker_fingerprint" value="`+regFP+`">`,
			`hx-post="/register/`+regID+`/approve"`, `hx-post="/register/`+regID+`/reject"`,
			`<select id="register-owner" name="owner_id"`, `<option value="u-alice" selected>alice (you)</option>`,
			`<option value="u-carol">carol</option>`)
		mustNotHave(t, body, `name="confirmation_code"`, "dave", "Sign in to register")

		connect(t, newFakeOps().reply(ops.OpRegistrationRequestList, waitingRequest(true, "u-carol")).reply(ops.OpUsersList, users))
		body = mainOf(t, get(t, srv, registerPagePath(regID), "X-Test-Session", adminHeader).Body.String())
		mustHave(t, body, "Owner: <strong>carol</strong>", regCode)
		mustNotHave(t, body, `name="owner_id"`)
	})

	t.Run("user who may approve", func(t *testing.T) {
		f := newFakeOps().reply(ops.OpRegistrationRequestList, waitingRequest(false, "u-bob"))
		connect(t, f)
		body := mainOf(t, get(t, srv, registerPagePath(regID), "X-Test-Session", userHeader).Body.String())
		mustHave(t, body, regName, "Confirmation code shown on the client", `name="confirmation_code"`, "data-register-approve", "data-register-reject")
		mustNotHave(t, body, regCode, "data-confirmation-code", `name="owner_id"`, "nonce")
		if len(f.called(ops.OpUsersList)) != 0 {
			t.Error("a user's page listed the users")
		}
	})

	t.Run("user who may not approve", func(t *testing.T) {
		connect(t, newFakeOps().reply(ops.OpRegistrationRequestList, ops.RegistrationRequestListResult{}))
		body := mainOf(t, get(t, srv, registerPagePath(regID), "X-Test-Session", userHeader).Body.String())
		mustHave(t, body, "A Hub admin approves this registration request")
		mustNotHave(t, body, "data-register-approve", regName, "Sign in to the Hub")
	})
}

// The decisions are the operations, run as the signed-in user; the outcome
// replaces the controls, and a wrong code says how many attempts are left.
func TestRegisterPageDecisions(t *testing.T) {
	srv, _, _ := regPages(t, map[string]string{})
	wrong := 0
	f := newFakeOps().on(ops.OpRegistrationRequestApprove, func(a map[string]any) (any, error) {
		if a["confirmation_code"] == "111-111" {
			wrong++
			return nil, &OpError{Status: 403, Code: string(proto.CodeConfirmationCodeWrong), Message: "wrong",
				Details: map[string]any{"attempts_left": float64(5 - wrong)}}
		}
		return ops.RegistrationRequestApproveResult{WorkerID: onbWorkerID, OwnerID: "u-bob"}, nil
	}).reply(ops.OpRegistrationRequestReject, delivered)
	connect(t, f)
	path := registerPagePath(regID)

	rec := post(t, srv, path+"/approve", userHeader, url.Values{"worker_fingerprint": {regFP}, "confirmation_code": {"111-111"}})
	mustHave(t, rec.Body.String(), "does not match", "Attempts left: 4.")
	if rec.Header().Get("HX-Retarget") != "" {
		t.Errorf("a refusal replaced the controls: %v", rec.Header())
	}

	rec = post(t, srv, path+"/approve", userHeader, url.Values{"worker_fingerprint": {regFP}, "confirmation_code": {" " + regCode + " "}})
	if rec.Code != http.StatusOK || rec.Header().Get("HX-Retarget") != "#register-decision" {
		t.Fatalf("approve = %d %v", rec.Code, rec.Header())
	}
	mustHave(t, rec.Body.String(), "data-register-decided", "Approved.")
	calls := f.called(ops.OpRegistrationRequestApprove)
	if last := calls[len(calls)-1]; last.User != "bob" || last.Args["id"] != regID || last.Args["worker_fingerprint"] != regFP ||
		last.Args["confirmation_code"] != regCode || last.Args["owner_id"] != nil {
		t.Errorf("approve call = %+v", last)
	}

	post(t, srv, path+"/approve", adminHeader, url.Values{"worker_fingerprint": {regFP}, "owner_id": {"u-carol"}})
	calls = f.called(ops.OpRegistrationRequestApprove)
	if last := calls[len(calls)-1]; last.User != "alice" || last.Args["owner_id"] != "u-carol" || last.Args["confirmation_code"] != nil {
		t.Errorf("admin approve call = %+v", last)
	}

	rec = post(t, srv, path+"/reject", userHeader, url.Values{})
	mustHave(t, rec.Body.String(), "Rejected.")
	if c := f.called(ops.OpRegistrationRequestReject); len(c) != 1 || c[0].Args["id"] != regID || c[0].Args["request_id"] == nil {
		t.Errorf("reject calls = %+v", c)
	}
}

// On a Hub without OIDC the page takes the name and password of a local Hub
// account (P20): the local login checks them with its limits, the request is
// filed for that Hub user, and no session is made. A request that waits for
// a provider's sign-in takes no password.
func TestRegisterPageLocalAccount(t *testing.T) {
	other := "0190a1b2-c3d4-7e5f-8a6b-0000000000a2"
	srv, reqs, pw := regPages(t, map[string]string{regID: "", other: "corp"})
	body := mainOf(t, get(t, srv, registerPagePath(regID)).Body.String())
	mustHave(t, body, "data-register-local", `hx-post="/register/`+regID+`/signin"`, `name="username"`, `name="password"`)
	mustNotHave(t, body, "data-register-start", "/auth/oidc/")
	mustNotHave(t, mainOf(t, get(t, srv, registerPagePath(other)).Body.String()), "data-register-local", `name="password"`)

	signIn := func(id string, form url.Values, hdr ...string) string {
		t.Helper()
		req := httptestPost(registerPagePath(id)+"/signin", form, hdr...)
		rec := serve(srv, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST = %d %s", rec.Code, rec.Body)
		}
		for _, c := range rec.Result().Cookies() {
			if c.Name == session.CookieName {
				t.Errorf("a session cookie was set: %+v", c)
			}
		}
		return rec.Body.String()
	}
	mustHave(t, signIn(other, url.Values{"username": {"jordan"}, "password": {"right"}}), "no longer waits")
	mustHave(t, signIn(regID, url.Values{"username": {"jordan"}}), "Type the user name")
	if pw.count() != 0 {
		t.Fatalf("the password was checked %d times", pw.count())
	}
	mustHave(t, signIn(regID, url.Values{"username": {"jordan"}, "password": {"wrong"}}), "The user name or the password is wrong.")
	pw.err = &local.RateLimitedError{RetryAfter: 9 * time.Second}
	mustHave(t, signIn(regID, url.Values{"username": {"jordan"}, "password": {"right"}}), "Too many sign-in attempts. Try again in 10 seconds.")
	pw.err = nil
	if got := reqs.filings(); len(got) != 0 {
		t.Fatalf("filed = %v", got)
	}
	body = signIn(regID, url.Values{"username": {" jordan "}, "password": {"right"}})
	mustHave(t, body, "data-register-requested", "Registration requested for <strong>jordan</strong>",
		`href="/login?next=`+url.QueryEscape(registerPagePath(regID))+`"`)
	if got := reqs.filings(); len(got) != 1 || got[0] != regID+" u-jordan " {
		t.Errorf("filed = %v", got)
	}
	if c := pw.calls[len(pw.calls)-1]; c.Identifier != "jordan" || c.IP != netip.MustParseAddr("192.0.2.1") {
		t.Errorf("credentials = %+v", c)
	}
	mustHave(t, signIn(regID, url.Values{"username": {"jordan"}, "password": {"right"}}), "no longer waits")

	reqs.waiting[regID] = ""
	reqs.err = proto.NewError(proto.CodeTooManyOpenRequests, "too many")
	mustHave(t, signIn(regID, url.Values{"username": {"jordan"}, "password": {"right"}}), "the most registration requests")

	// Another site cannot post the form.
	n := pw.count()
	rec := serve(srv, httptestPost(registerPagePath(regID)+"/signin", url.Values{"username": {"jordan"}, "password": {"right"}},
		"Sec-Fetch-Site", "cross-site"))
	if rec.Code != http.StatusForbidden || pw.count() != n {
		t.Errorf("cross-site POST = %d, password checks %d -> %d", rec.Code, n, pw.count())
	}
}

// Over plain HTTP the local account form is not offered, and a posted
// password is refused before it is checked.
func TestRegisterPageLocalAccountNeedsHTTPS(t *testing.T) {
	srv, _, pw := regPages(t, map[string]string{regID: ""})
	p := registrationPages.Load()
	plain := *p
	plain.EffectiveHTTPS = func(*http.Request) bool { return false }
	t.Cleanup(SetRegistrationPages(&plain))
	body := mainOf(t, get(t, srv, registerPagePath(regID)).Body.String())
	mustHave(t, body, "data-register-https", "only over HTTPS")
	mustNotHave(t, body, "data-register-local", `name="password"`)
	rec := serve(srv, httptestPost(registerPagePath(regID)+"/signin", url.Values{"username": {"jordan"}, "password": {"right"}}))
	if !strings.Contains(rec.Body.String(), "only over HTTPS") || pw.count() != 0 {
		t.Fatalf("POST = %d %s, password checks %d", rec.Code, rec.Body, pw.count())
	}
}

// A request whose Worker leaves the provider choice to the page lists the
// providers, each with the start of its sign-in, and nothing about the client.
func TestRegisterPageProviderChoice(t *testing.T) {
	srv, reqs, _ := regPages(t, map[string]string{})
	reqs.choices = map[string][]proto.RegisterProvider{regID: {{ID: "default", Name: "Example ID"}, {ID: "corp", Name: "Corp ID"}}}
	rec := get(t, srv, registerPagePath(regID))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d", rec.Code)
	}
	body := mainOf(t, rec.Body.String())
	mustHave(t, body, "Sign in with Example ID", "Sign in with Corp ID",
		`href="`+html.EscapeString(oidc.RegisterStartPath("default", regID))+`"`, `href="`+html.EscapeString(oidc.RegisterStartPath("corp", regID))+`"`)
	mustNotHave(t, body, regName, regSource, "Approve")
}
