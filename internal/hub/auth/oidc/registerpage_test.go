package oidc

// Tests of the sign-in of a Worker registration on the Hub page (epic E2, H9,
// G7): the purpose register of the sign-in endpoints.

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

const regRequestID = "0190a1b2-c3d4-7e5f-8a6b-0000000000e1"

// fakeRegistrations is the registrations service of the tests: one request
// that waits for a sign-in on the Hub page through a provider, or with a
// local account.
type fakeRegistrations struct {
	mu        sync.Mutex
	waiting   map[string]string // request id -> provider id
	local     map[string]bool
	domains   []string
	fileErr   error
	filed     []RegistrationIdentity
	refusals  []string
	domainsOf []string
	// choices: request id -> providers to choose from on the page.
	choices map[string][]proto.RegisterProvider
}

func newFakeRegistrations() *fakeRegistrations {
	return &fakeRegistrations{waiting: map[string]string{regRequestID: "default"}, local: map[string]bool{}, domains: []string{"example.com"}}
}

func (f *fakeRegistrations) ChooseOnPage(id, providerID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.choices[id] {
		if p.ID == providerID {
			delete(f.choices, id)
			f.waiting[id] = providerID
			return true
		}
	}
	return false
}

func (f *fakeRegistrations) PageProviders(id string) []proto.RegisterProvider {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.choices[id]
}

func (f *fakeRegistrations) PageSignIn(id string) (string, bool, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.local[id] {
		return "", true, true
	}
	p, ok := f.waiting[id]
	return p, false, ok
}

func (f *fakeRegistrations) RegistrationDomains(_ context.Context, cfg Config) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.domainsOf = append(f.domainsOf, cfg.ID)
	return f.domains, nil
}

func (f *fakeRegistrations) RegistrationSignedIn(_ context.Context, id string, who RegistrationIdentity) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fileErr != nil {
		return f.fileErr
	}
	f.filed = append(f.filed, who)
	delete(f.waiting, id)
	return nil
}

func (f *fakeRegistrations) RegistrationRefused(_ context.Context, id, reason string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refusals = append(f.refusals, id+" "+reason)
	return nil
}

func (f *fakeRegistrations) result() ([]RegistrationIdentity, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]RegistrationIdentity(nil), f.filed...), append([]string(nil), f.refusals...)
}

func (f *fakeRegistrations) domainsRead() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.domainsOf...)
}

// newRegisterHub is a test Hub whose sign-in serves the purpose register.
func newRegisterHub(t *testing.T) (*testHub, *fakeRegistrations) {
	t.Helper()
	h := newTestHub(t, nil)
	f := newFakeRegistrations()
	h.svc.SetRegistrationPage(f)
	h.idp.set(func(i *fakeIdP) {
		i.claims["email"] = "Alice@Example.com"
		i.claims["email_verified"] = true
	})
	// The browser follows the link of the registration page.
	h.client.Transport = fetchSite{"same-origin", h.client.Transport}
	return h, f
}

// fetchSite sets the Sec-Fetch-Site header of the requests that have none.
type fetchSite struct {
	site string
	next http.RoundTripper
}

func (f fetchSite) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("Sec-Fetch-Site") == "" && f.site != "" {
		r = r.Clone(r.Context())
		r.Header.Set("Sec-Fetch-Site", f.site)
	}
	return f.next.RoundTrip(r)
}

// TestRegisterPageStartOnlyFromThePage: the sign-in starts from the
// registration page of the request (Sec-Fetch-Site same-origin, or without
// Fetch Metadata the page as the Referer); any other start is sent to the
// page first, with or without Fetch Metadata.
func TestRegisterPageStartOnlyFromThePage(t *testing.T) {
	h, _ := newRegisterHub(t)
	page := h.srv.URL + registerPagePath(regRequestID)
	for name, tc := range map[string]struct {
		site, referer string
		want          int
	}{
		"from the page":                    {"same-origin", page, http.StatusFound},
		"from another site":                {"cross-site", "", http.StatusSeeOther},
		"typed":                            {"none", "", http.StatusSeeOther},
		"no metadata, from the page":       {"", page, http.StatusFound},
		"no metadata, no referer":          {"", "", http.StatusSeeOther},
		"no metadata, another page":        {"", h.srv.URL + "/register/0190a1b2-c3d4-7e5f-8a6b-0000000000e9", http.StatusSeeOther},
		"no metadata, another site's page": {"", "https://other.example" + registerPagePath(regRequestID), http.StatusSeeOther},
	} {
		req, err := http.NewRequest(http.MethodGet, h.srv.URL+RegisterStartPath("default", regRequestID), nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.site != "" {
			req.Header.Set("Sec-Fetch-Site", tc.site)
		}
		if tc.referer != "" {
			req.Header.Set("Referer", tc.referer)
		}
		cl := newBrowser(t, h.client.Transport.(fetchSite).next.(*http.Transport).TLSClientConfig.RootCAs)
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s: start = %d, want %d", name, resp.StatusCode, tc.want)
		}
	}
}

// register runs a registration sign-in through the provider and returns the
// answer of the callback.
func (h *testHub) register() reply {
	h.t.Helper()
	cb, _ := h.begin(RegisterStartPath("default", regRequestID))
	return h.get(h.client, cb)
}

// noSession fails when the answer set a session cookie or the Hub has an
// account: a registration sign-in makes no session and no account.
func (h *testHub) noSession(r reply) {
	h.t.Helper()
	if c := r.cookie(session.CookieName); c != nil && c.Value != "" {
		h.t.Errorf("a session cookie was set: %+v", c)
	}
	if n := h.countUsers(); n != 0 {
		h.t.Errorf("%d accounts after a registration sign-in", n)
	}
}

// The sign-in with the purpose register checks the verified e-mail address
// against the provider's registration domains, files the request with the
// identity and makes no session.
func TestRegisterPageSignInFilesTheRequest(t *testing.T) {
	h, f := newRegisterHub(t)
	h.groups("minion-admins")
	cb, authorize := h.begin(RegisterStartPath("default", regRequestID))
	u, _ := url.Parse(authorize)
	if q := u.Query(); q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" || q.Get("redirect_uri") != h.srv.URL+CallbackPath {
		t.Errorf("authorization request: %s", u.RawQuery)
	}
	r := h.get(h.client, cb)
	if r.status != http.StatusOK {
		t.Fatalf("callback = %d %s", r.status, r.body)
	}
	mustContain(t, r.body, "Registration requested for alice@example.com.", `href="/register/`+regRequestID+`"`, "confirmation code")
	filed, refusals := f.result()
	if len(filed) != 1 || filed[0] != (RegistrationIdentity{ProviderID: "default", Issuer: h.idp.Issuer(), Subject: "user-1", Email: "alice@example.com"}) {
		t.Errorf("filed = %+v", filed)
	}
	if d := f.domainsRead(); len(refusals) != 0 || len(d) != 1 || d[0] != "default" {
		t.Errorf("refusals = %v, domains read for %v", refusals, d)
	}
	// An admin role at the provider changes nothing: no account, no session,
	// no stored refresh token.
	h.noSession(r)
	if h.aud.has(AuditActionLogin, OutcomeSuccess) {
		t.Errorf("a sign-in was audited: %+v", h.aud.all())
	}
	// The state is used once.
	if again := h.get(h.client, cb); again.status != http.StatusBadRequest {
		t.Errorf("replay = %d %s", again.status, again.body)
	}
	if filed, _ := f.result(); len(filed) != 1 {
		t.Errorf("filed after the replay = %+v", filed)
	}
}

// A provider that gives the e-mail claims only at its UserInfo endpoint: they
// are read there with the access token of the sign-in; an answer about
// another subject files nothing.
func TestRegisterPageEmailClaimsFromUserInfo(t *testing.T) {
	h, f := newRegisterHub(t)
	h.idp.set(func(i *fakeIdP) {
		delete(i.claims, "email")
		delete(i.claims, "email_verified")
		i.userInfo = map[string]any{"email": "bob@example.com", "email_verified": true}
	})
	r := h.register()
	if r.status != http.StatusOK {
		t.Fatalf("callback = %d %s", r.status, r.body)
	}
	mustContain(t, r.body, "Registration requested for bob@example.com.")
	if filed, _ := f.result(); len(filed) != 1 || filed[0].Email != "bob@example.com" {
		t.Errorf("filed = %+v", filed)
	}
	h.idp.mu.Lock()
	hits, token, issued := h.idp.userInfoHits, h.idp.userInfoToken, h.idp.issued
	h.idp.mu.Unlock()
	if hits != 1 || len(issued) != 1 || token != issued[0] {
		t.Errorf("UserInfo hits %d with %q, issued %v", hits, token, issued)
	}
	h.noSession(r)

	f.mu.Lock()
	f.waiting[regRequestID] = "default"
	f.mu.Unlock()
	h.idp.set(func(i *fakeIdP) { i.userInfoSub = "someone-else" })
	r = h.register()
	if r.status != http.StatusBadGateway || !strings.Contains(r.body, "could not be read") {
		t.Fatalf("another subject = %d %s", r.status, r.body)
	}
	if filed, refusals := f.result(); len(filed) != 1 || len(refusals) != 0 {
		t.Errorf("filed %+v, refused %v", filed, refusals)
	}
	if !h.aud.has(AuditActionLogin, OutcomeFailed) {
		t.Errorf("the failure is not audited: %+v", h.aud.all())
	}
}

// A sign-in that may not register is told to the machine with its reason,
// files nothing and leads back to the registration page.
func TestRegisterPageRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		claims       map[string]any
	}{
		{"domain not allowed", proto.SignInRefusedDomain, map[string]any{"email": "eve@other.example", "email_verified": true}},
		{"e-mail not verified", proto.SignInRefusedEmailUnverified, map[string]any{"email": "alice@example.com", "email_verified": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, f := newRegisterHub(t)
			h.idp.set(func(i *fakeIdP) {
				for k, v := range tc.claims {
					i.claims[k] = v
				}
			})
			r := h.register()
			if r.status != http.StatusForbidden {
				t.Fatalf("callback = %d %s", r.status, r.body)
			}
			mustContain(t, r.body, "Registration refused", `href="/register/`+regRequestID+`"`)
			filed, refusals := f.result()
			if len(filed) != 0 || len(refusals) != 1 || refusals[0] != regRequestID+" "+tc.reason {
				t.Errorf("filed %+v, refused %v", filed, refusals)
			}
			h.noSession(r)
		})
	}

	t.Run("refused at the provider", func(t *testing.T) {
		h, f := newRegisterHub(t)
		start := h.get(h.client, h.srv.URL+RegisterStartPath("default", regRequestID))
		u, _ := url.Parse(start.location)
		r := h.get(h.client, h.srv.URL+CallbackPath+"?error=access_denied&state="+url.QueryEscape(u.Query().Get("state")))
		if r.status != http.StatusForbidden || !strings.Contains(r.body, "refused at the identity provider") {
			t.Fatalf("callback = %d %s", r.status, r.body)
		}
		if filed, refusals := f.result(); len(filed) != 0 || len(refusals) != 1 || refusals[0] != regRequestID+" "+proto.SignInRefusedAtProvider {
			t.Errorf("filed %+v, refused %v", filed, refusals)
		}
	})
}

// The start needs a request that waits for a sign-in on the Hub page through
// this provider; the answers of the filing have their own sentences.
func TestRegisterPageStartAndFiling(t *testing.T) {
	h, f := newRegisterHub(t)
	other := "0190a1b2-c3d4-7e5f-8a6b-0000000000e2"
	f.mu.Lock()
	f.waiting[other] = "corp"
	f.local["0190a1b2-c3d4-7e5f-8a6b-0000000000e3"] = true
	f.mu.Unlock()
	for path, want := range map[string]int{
		LoginPath("default") + "?purpose=reveal":                                      http.StatusBadRequest,
		LoginPath("default") + "?purpose=register&request_id=nope":                    http.StatusNotFound,
		RegisterStartPath("default", "0190a1b2-c3d4-7e5f-8a6b-0000000000e9"):          http.StatusGone,
		RegisterStartPath("default", other):                                           http.StatusGone,
		RegisterStartPath("default", "0190a1b2-c3d4-7e5f-8a6b-0000000000e3"):          http.StatusGone,
		RegisterStartPath("default", regRequestID) + "&silent=1":                      http.StatusFound,
		LoginPath("default") + "?purpose=register&request_id=" + url.QueryEscape(" "): http.StatusNotFound,
	} {
		if r := h.get(h.client, h.srv.URL+path); r.status != want {
			t.Errorf("GET %s = %d, want %d\n%s", path, r.status, want, r.body)
		}
	}

	h.svc.SetRegistrationPage(nil)
	if r := h.get(h.client, h.srv.URL+RegisterStartPath("default", regRequestID)); r.status != http.StatusNotFound {
		t.Errorf("without the registrations = %d", r.status)
	}
	h.svc.SetRegistrationPage(f)

	f.mu.Lock()
	f.fileErr = proto.NewError(proto.CodeTooManyOpenRequests, "too many")
	f.mu.Unlock()
	if r := h.register(); r.status != http.StatusTooManyRequests || !strings.Contains(r.body, "most registration requests") {
		t.Errorf("too many = %d %s", r.status, r.body)
	}
	f.mu.Lock()
	f.fileErr = proto.NewError(proto.CodeRegistrationExpired, "expired")
	f.mu.Unlock()
	if r := h.register(); r.status != http.StatusGone || !strings.Contains(r.body, "no longer waits") {
		t.Errorf("expired = %d %s", r.status, r.body)
	}

	// A request that stops waiting between the start and the callback files
	// nothing.
	f.mu.Lock()
	f.fileErr = nil
	f.mu.Unlock()
	cb, _ := h.begin(RegisterStartPath("default", regRequestID))
	f.mu.Lock()
	delete(f.waiting, regRequestID)
	f.mu.Unlock()
	if r := h.get(h.client, cb); r.status != http.StatusGone {
		t.Errorf("not waiting at the callback = %d %s", r.status, r.body)
	}
	if filed, _ := f.result(); len(filed) != 0 {
		t.Errorf("filed = %+v", filed)
	}
}

// A request whose Worker leaves the provider choice to the page: the start of
// the sign-in at one of its providers chooses it, then files as usual; a
// provider it does not offer is refused, and a start from another site only
// leads to the page.
func TestRegisterPageProviderChosenOnThePage(t *testing.T) {
	h, f := newRegisterHub(t)
	f.mu.Lock()
	delete(f.waiting, regRequestID)
	f.choices = map[string][]proto.RegisterProvider{regRequestID: {{ID: "default", Name: "Example ID"}, {ID: "corp", Name: "Corp ID"}}}
	f.mu.Unlock()
	if r := h.get(h.client, h.srv.URL+RegisterStartPath("nope", regRequestID)); r.status != http.StatusGone {
		t.Fatalf("a provider the request does not offer = %d", r.status)
	}
	cb, _ := h.begin(RegisterStartPath("default", regRequestID))
	if r := h.get(h.client, cb); r.status != http.StatusOK {
		t.Fatalf("callback = %d %s", r.status, r.body)
	}
	if filed, _ := f.result(); len(filed) != 1 || filed[0].ProviderID != "default" {
		t.Errorf("filed = %+v", filed)
	}
}
