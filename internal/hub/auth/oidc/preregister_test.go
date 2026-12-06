package oidc

// Tests of the sign-in of a pre-registration (epic E3, H9 with the purpose
// preregister, W9, G7): the code is shown once after a sign-in that may
// register, and no session is made.

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// fakePreRegistration is the registrations service of the pre-registration
// tests: it records what was filed and answers with a fixed code.
type fakePreRegistration struct {
	mu      sync.Mutex
	domains []string
	err     error
	filed   []string
}

func (f *fakePreRegistration) RegistrationDomains(context.Context, Config) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.domains, nil
}

func (f *fakePreRegistration) PreRegister(_ context.Context, who RegistrationIdentity, name, hubURL string) (PreRegistered, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return PreRegistered{}, f.err
	}
	f.filed = append(f.filed, strings.Join([]string{who.ProviderID, who.Issuer, who.Subject, who.Email, name, hubURL}, " "))
	return PreRegistered{Code: "MN-ABCD-EFGH", Command: "minion worker up --server " + hubURL + " --code MN-ABCD-EFGH",
		ExpiresAt: time.Date(2026, 12, 6, 13, 0, 0, 0, time.UTC)}, nil
}

func (f *fakePreRegistration) result() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.filed...)
}

// newPreRegisterHub is a test Hub whose sign-in serves the purpose
// preregister.
func newPreRegisterHub(t *testing.T) (*testHub, *fakePreRegistration) {
	t.Helper()
	h := newTestHub(t, nil)
	f := &fakePreRegistration{domains: []string{"example.com"}}
	h.svc.SetPreRegistration(f)
	h.idp.set(func(i *fakeIdP) {
		i.claims["email"] = "Alice@Example.com"
		i.claims["email_verified"] = true
	})
	// The browser sends the form of the page /register.
	h.client.Transport = fetchSite{"same-origin", h.client.Transport}
	return h, f
}

const preRegisterStart = "/auth/oidc/default/login?purpose=preregister&name=lab-box"

// The sign-in with the purpose preregister checks the verified e-mail
// address against the provider's registration domains, files the
// pre-registration with the identity and the name, shows the code and the
// command once and makes no session.
func TestPreRegistrationSignInShowsTheCode(t *testing.T) {
	h, f := newPreRegisterHub(t)
	h.groups("minion-admins")
	cb, authorize := h.begin(preRegisterStart)
	u, _ := url.Parse(authorize)
	if q := u.Query(); q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" || q.Get("redirect_uri") != h.srv.URL+CallbackPath {
		t.Errorf("authorization request: %s", u.RawQuery)
	}
	r := h.get(h.client, cb)
	if r.status != http.StatusOK {
		t.Fatalf("callback = %d %s", r.status, r.body)
	}
	mustContain(t, r.body, "Signed in as alice@example.com.", "MN-ABCD-EFGH",
		"minion worker up --server "+h.srv.URL+" --code MN-ABCD-EFGH", "2026-12-06 13:00 UTC", "confirmation code")
	if got := f.result(); len(got) != 1 || got[0] != "default "+h.idp.Issuer()+" user-1 alice@example.com lab-box "+h.srv.URL {
		t.Errorf("filed = %v", got)
	}
	h.noSession(r)
	// The state is used once.
	if again := h.get(h.client, cb); again.status != http.StatusBadRequest {
		t.Errorf("replay = %d %s", again.status, again.body)
	}
	if got := f.result(); len(got) != 1 {
		t.Errorf("filed after the replay = %v", got)
	}
}

// A sign-in that may not register files nothing and leads back to /register.
func TestPreRegistrationSignInRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		claims map[string]any
	}{
		{"domain not allowed", map[string]any{"email": "eve@other.example", "email_verified": true}},
		{"e-mail not verified", map[string]any{"email": "alice@example.com", "email_verified": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, f := newPreRegisterHub(t)
			h.idp.set(func(i *fakeIdP) {
				for k, v := range tc.claims {
					i.claims[k] = v
				}
			})
			cb, _ := h.begin(preRegisterStart)
			r := h.get(h.client, cb)
			if r.status != http.StatusForbidden {
				t.Fatalf("callback = %d %s", r.status, r.body)
			}
			mustContain(t, r.body, "Registration refused", `href="/register"`)
			if strings.Contains(r.body, "MN-ABCD-EFGH") || len(f.result()) != 0 {
				t.Errorf("filed %v", f.result())
			}
			if !h.aud.has(AuditActionLogin, OutcomeDenied) {
				t.Errorf("the refusal is not audited: %+v", h.aud.all())
			}
			h.noSession(r)
		})
	}

	t.Run("refused at the provider", func(t *testing.T) {
		h, f := newPreRegisterHub(t)
		start := h.get(h.client, h.srv.URL+preRegisterStart)
		u, _ := url.Parse(start.location)
		r := h.get(h.client, h.srv.URL+CallbackPath+"?error=access_denied&state="+url.QueryEscape(u.Query().Get("state")))
		if r.status != http.StatusForbidden || !strings.Contains(r.body, "refused at the identity provider") || len(f.result()) != 0 {
			t.Fatalf("callback = %d %s, filed %v", r.status, r.body, f.result())
		}
	})

	t.Run("too many open requests", func(t *testing.T) {
		h, f := newPreRegisterHub(t)
		f.mu.Lock()
		f.err = proto.NewError(proto.CodeTooManyOpenRequests, "too many")
		f.mu.Unlock()
		cb, _ := h.begin(preRegisterStart)
		if r := h.get(h.client, cb); r.status != http.StatusTooManyRequests || !strings.Contains(r.body, "most registration requests") {
			t.Fatalf("too many = %d %s", r.status, r.body)
		}
	})
}

// The sign-in starts only from the page /register (Sec-Fetch-Site
// same-origin, or without Fetch Metadata that page as the Referer), with a
// name that is a Worker name, and only while the Hub pre-registers.
func TestPreRegistrationSignInStart(t *testing.T) {
	h, f := newPreRegisterHub(t)
	page := h.srv.URL + PreRegisterPagePath
	for name, tc := range map[string]struct {
		site, referer string
		want          int
	}{
		"from the page":              {"same-origin", page, http.StatusFound},
		"from another site":          {"cross-site", "", http.StatusSeeOther},
		"no metadata, from the page": {"", page, http.StatusFound},
		"no metadata, no referer":    {"", "", http.StatusSeeOther},
		"no metadata, another page":  {"", h.srv.URL + "/workers", http.StatusSeeOther},
	} {
		req, err := http.NewRequest(http.MethodGet, h.srv.URL+preRegisterStart, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.site != "" {
			req.Header.Set("Sec-Fetch-Site", tc.site)
		}
		if tc.referer != "" {
			req.Header.Set("Referer", tc.referer)
		}
		cl := newBrowser(t, nil)
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want || (tc.want == http.StatusSeeOther && resp.Header.Get("Location") != PreRegisterPagePath) {
			t.Errorf("%s: start = %d %q, want %d", name, resp.StatusCode, resp.Header.Get("Location"), tc.want)
		}
	}
	if r := h.get(h.client, h.srv.URL+"/auth/oidc/default/login?purpose=preregister&name="+url.QueryEscape("lab box")); r.status != http.StatusBadRequest ||
		!strings.Contains(r.body, "Name not valid") {
		t.Errorf("a name with a space = %d %s", r.status, r.body)
	}
	h.svc.SetPreRegistration(nil)
	if r := h.get(h.client, h.srv.URL+preRegisterStart); r.status != http.StatusNotFound {
		t.Errorf("without the pre-registration = %d", r.status)
	}
	if len(f.result()) != 0 {
		t.Errorf("filed %v", f.result())
	}
}

// Started pre-registrations take at most half of the table of started
// sign-ins, so that the registration sign-ins of Workers still start.
func TestPreRegistrationStartsLeaveRoomForRegistrations(t *testing.T) {
	var tab registerTable
	now := time.Now()
	exp := now.Add(time.Minute)
	for i := 0; i <= maxPreRegisterPending; i++ {
		ok := tab.put(fmt.Sprint("pre-", i), registerTx{preregister: true, expiresAt: exp}, now)
		if ok != (i < maxPreRegisterPending) {
			t.Fatalf("start %d of a pre-registration: %v", i, ok)
		}
	}
	if !tab.put("reg", registerTx{requestID: "req-1", expiresAt: exp}, now) {
		t.Fatal("a registration sign-in found no room")
	}
}
