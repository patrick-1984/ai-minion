package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
)

// cliFixture is a CLI sign-in with fake ports: the providers, a device
// sign-in whose outcome the test sends, and a key maker that records.
type cliFixture struct {
	t   *testing.T
	svc *CLISignIns
	srv *httptest.Server

	mu        sync.Mutex
	providers []CLISignInProvider
	startErr  error
	onStart   func() // called when a device sign-in starts
	outcomes  chan cliOutcome
	keys      []cliKeyCall
	keyErr    error
	now       time.Time
	ip        netip.Addr
}

type cliOutcome struct {
	user CLIUser
	err  error
}

type cliKeyCall struct {
	user          CLIUser
	label, detail string
}

func (f *cliFixture) CreateLoginKey(_ context.Context, u CLIUser, label, detail string) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.keyErr != nil {
		return "", "", f.keyErr
	}
	f.keys = append(f.keys, cliKeyCall{u, label, detail})
	return "mn_key" + string(rune('A'+len(f.keys))), "key-" + string(rune('a'+len(f.keys))), nil
}

func (f *cliFixture) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *cliFixture) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

func newCLIFixture(t *testing.T, limiter Limiter, providers ...CLISignInProvider) *cliFixture {
	t.Helper()
	f := &cliFixture{t: t, providers: providers, outcomes: make(chan cliOutcome, 8),
		now: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC), ip: netip.MustParseAddr("192.0.2.10")}
	if limiter == nil {
		limiter = cliAllowAll{}
	}
	svc, err := NewCLISignIns(CLISignInsConfig{
		Providers: func(context.Context) ([]CLISignInProvider, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.providers, nil
		},
		StartDevice: func(_ context.Context, providerID string) (*CLIDeviceSignIn, error) {
			f.mu.Lock()
			err, onStart := f.startErr, f.onStart
			f.mu.Unlock()
			if err != nil {
				return nil, err
			}
			if onStart != nil {
				onStart()
			}
			return &CLIDeviceSignIn{
				VerificationURI: "https://idp.example/device", VerificationURIComplete: "https://idp.example/device?code=WDJB-MJHT",
				UserCode: "WDJB-MJHT", Expiry: f.clock().Add(10 * time.Minute),
				Await: func(ctx context.Context) (CLIUser, error) {
					select {
					case o := <-f.outcomes:
						return o.user, o.err
					case <-ctx.Done():
						return CLIUser{}, ctx.Err()
					}
				},
			}, nil
		},
		Keys: f, Limiter: limiter,
		ClientIP: func(*http.Request) netip.Addr {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.ip
		},
		BaseURL: func(*http.Request) string { return "https://hub.example" },
		Now:     f.clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.svc = svc
	mux := http.NewServeMux()
	svc.Register(mux)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(func() {
		f.srv.Close()
		svc.Close()
	})
	return f
}

type cliAllowAll struct{}

func (cliAllowAll) Allow(ratelimit.Policy, netip.Addr, string) (bool, time.Duration) { return true, 0 }

// post sends body to path and decodes the answer into out; it returns the
// status and the error code of an error answer.
func (f *cliFixture) post(path string, body any, out any) (int, proto.Code) {
	f.t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(f.srv.URL+path, "application/json", bytes.NewReader(b))
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var raw bytes.Buffer
	_, _ = raw.ReadFrom(resp.Body)
	if resp.StatusCode != http.StatusOK {
		var env struct {
			Error struct {
				Code proto.Code `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw.Bytes(), &env)
		return resp.StatusCode, env.Error.Code
	}
	if out != nil {
		if err := json.Unmarshal(raw.Bytes(), out); err != nil {
			f.t.Fatalf("answer of %s: %v", path, err)
		}
	}
	return resp.StatusCode, ""
}

func (f *cliFixture) start(label, provider string) CLISignInStartResult {
	f.t.Helper()
	var res CLISignInStartResult
	if code, ecode := f.post(CLISignInStartPath, CLISignInStartArgs{DeviceLabel: label, ProviderID: provider}, &res); code != http.StatusOK {
		f.t.Fatalf("start = %d %s", code, ecode)
	}
	return res
}

func (f *cliFixture) poll(id, secret string) (CLISignInPollResult, proto.Code) {
	f.t.Helper()
	var res CLISignInPollResult
	_, ecode := f.post(CLISignInPollPath, CLISignInPollArgs{ID: id, Secret: secret}, &res)
	return res, ecode
}

// pollUntil polls until the state is not pending.
func (f *cliFixture) pollUntil(id, secret string) CLISignInPollResult {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		res, ecode := f.poll(id, secret)
		if ecode != "" {
			f.t.Fatalf("poll = %s", ecode)
		}
		if res.State != CLISignInPending {
			return res
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatal("the sign-in stayed pending")
	return CLISignInPollResult{}
}

var alice = CLIUser{ID: "u-alice", Username: "alice", CredentialVersion: 3}

// TestCLISignInDevice: with one provider the start answers with the device
// sign-in to show; the poll is pending until the Hub's sign-in decision
// accepts the person, then it carries the login key once, made for that
// user with the device label; then the sign-in is gone.
func TestCLISignInDevice(t *testing.T) {
	f := newCLIFixture(t, nil, CLISignInProvider{ID: "default", Name: "Acme SSO"})
	res := f.start("  laptop ", "")
	if res.State != CLISignInPending || res.ID == "" || len(res.Secret) < 40 || res.Interval != 3 || res.SignIn == nil ||
		res.SignIn.Method != CLISignInDevice || res.SignIn.VerificationURI != "https://idp.example/device" ||
		res.SignIn.UserCode != "WDJB-MJHT" || res.SignIn.URL != "" || res.SignIn.Code != "" {
		t.Fatalf("start = %+v %+v", res, res.SignIn)
	}
	if strings.Contains(fmt.Sprintf("%v %+v %#v", res, res, res), res.Secret) {
		t.Error("the start answer prints its secret")
	}
	if p, ecode := f.poll(res.ID, res.Secret); ecode != "" || p.State != CLISignInPending || p.SignIn.Method != CLISignInDevice {
		t.Fatalf("poll before the sign-in = %+v %s", p, ecode)
	}
	f.outcomes <- cliOutcome{user: alice}
	p := f.pollUntil(res.ID, res.Secret)
	if p.State != CLISignInSignedIn || p.Key == "" || p.KeyID == "" || p.Username != "alice" ||
		strings.Contains(fmt.Sprintf("%v %+v %#v", p, p, p), p.Key) {
		t.Fatalf("poll after the sign-in = %+v", p)
	}
	f.mu.Lock()
	keys := f.keys
	f.mu.Unlock()
	if len(keys) != 1 || keys[0].user != alice || keys[0].label != "laptop" || keys[0].detail != "origin=login method=device source=192.0.2.10" {
		t.Fatalf("key calls = %+v", keys)
	}
	if _, ecode := f.poll(res.ID, res.Secret); ecode != proto.CodeNotFound {
		t.Errorf("a second poll after the key = %s, want not_found", ecode)
	}
}

// TestCLISignInFallbackToPage: the Hub page is used when the device sign-in
// cannot start, on a Hub without an identity provider (local accounts), and
// when the device sign-in fails while it waits; the page gets its time anew.
func TestCLISignInFallbackToPage(t *testing.T) {
	wantPage := func(t *testing.T, v *CLISignInView, id string, failed bool) {
		t.Helper()
		if v == nil || v.Method != CLISignInPage || v.URL != "https://hub.example/login/cli/"+id || len(v.Code) != 9 ||
			v.Code[4] != '-' || v.UserCode != "" || v.DeviceFailed != failed {
			t.Fatalf("sign-in = %+v, want the Hub page", v)
		}
	}
	t.Run("device sign-in cannot start", func(t *testing.T) {
		f := newCLIFixture(t, nil, CLISignInProvider{ID: "default", Name: "Acme SSO"})
		f.startErr = errors.New("device login is not available")
		res := f.start("laptop", "")
		wantPage(t, res.SignIn, res.ID, false)
	})
	t.Run("local accounts", func(t *testing.T) {
		f := newCLIFixture(t, nil)
		res := f.start("laptop", "")
		wantPage(t, res.SignIn, res.ID, false)
		if label, addr, ok := f.svc.Waiting(res.ID); !ok || label != "laptop" || addr != "192.0.2.10" {
			t.Errorf("waiting = %q %q %v", label, addr, ok)
		}
	})
	t.Run("device sign-in fails", func(t *testing.T) {
		f := newCLIFixture(t, nil, CLISignInProvider{ID: "default", Name: "Acme SSO"})
		res := f.start("laptop", "")
		f.advance(10 * time.Minute)
		f.outcomes <- cliOutcome{err: errors.New("the sign-in code expired")}
		var p CLISignInPollResult
		for range 500 {
			p, _ = f.poll(res.ID, res.Secret)
			if p.SignIn != nil && p.SignIn.Method == CLISignInPage {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		wantPage(t, p.SignIn, res.ID, true)
		if !time.Time(p.SignIn.ExpiresAt).Equal(f.clock().Add(CLISignInTTL)) {
			t.Errorf("the page waits until %s", time.Time(p.SignIn.ExpiresAt))
		}
	})
	// The device sign-in's time ends while the wait for the provider has not
	// returned (a sign-in code that the provider keeps valid longer, a slow
	// answer): the next poll changes to the Hub page instead of ending the
	// sign-in, and a late outcome of the device sign-in changes nothing.
	t.Run("the device sign-in's time ends first", func(t *testing.T) {
		f := newCLIFixture(t, nil, CLISignInProvider{ID: "default", Name: "Acme SSO"})
		res := f.start("laptop", "")
		f.advance(CLISignInTTL)
		p, ecode := f.poll(res.ID, res.Secret)
		if ecode != "" {
			t.Fatalf("poll = %s", ecode)
		}
		wantPage(t, p.SignIn, res.ID, true)
		f.outcomes <- cliOutcome{user: CLIUser{ID: "u1", Username: "alice"}}
		time.Sleep(50 * time.Millisecond)
		if p, _ = f.poll(res.ID, res.Secret); p.State != CLISignInPending || p.SignIn == nil || p.SignIn.Method != CLISignInPage {
			t.Fatalf("after a late device outcome: %+v", p)
		}
	})
	// An abandoned device sign-in is not revived by a sweep long after its
	// time: the page's time counts from the end of the device sign-in.
	t.Run("an abandoned device sign-in ends", func(t *testing.T) {
		f := newCLIFixture(t, nil, CLISignInProvider{ID: "default", Name: "Acme SSO"})
		res := f.start("laptop", "")
		f.advance(2 * CLISignInTTL)
		f.start("desktop", "")
		if _, ecode := f.poll(res.ID, res.Secret); ecode != proto.CodeNotFound {
			t.Fatalf("poll = %s, want not_found", ecode)
		}
	})
}

// TestCLISignInDeviceWithPageAlternative (E-4): a device sign-in also
// carries the Hub page with its code, so that a person with a local Hub
// account confirms there at once; that ends the device sign-in and signs the
// command line in by the page. When the device sign-in later fails, the page
// keeps the same code. "Not mine" on the page ends the sign-in, and a device
// outcome after the page decided changes nothing.
func TestCLISignInDeviceWithPageAlternative(t *testing.T) {
	prov := CLISignInProvider{ID: "default", Name: "Acme SSO"}
	confirm := func(f *cliFixture, id, code string, u CLIUser) error {
		r := httptest.NewRequest(http.MethodPost, "/login/cli/"+id+"/confirm", nil)
		return f.svc.Confirm(r, id, code, u)
	}
	t.Run("the page decides first", func(t *testing.T) {
		f := newCLIFixture(t, nil, prov)
		res := f.start("laptop", "")
		v := res.SignIn
		if v == nil || v.Method != CLISignInDevice || v.UserCode != "WDJB-MJHT" ||
			v.PageURL != "https://hub.example/login/cli/"+res.ID || len(v.PageCode) != 9 || v.PageCode[4] != '-' {
			t.Fatalf("start = %+v, want the device sign-in with the Hub page beside it", v)
		}
		if label, _, ok := f.svc.Waiting(res.ID); !ok || label != "laptop" {
			t.Fatal("the Hub page does not wait beside the device sign-in")
		}
		if err := confirm(f, res.ID, "WRONG-CODE", alice); !errors.Is(err, ErrCLICodeWrong) {
			t.Fatalf("a wrong code = %v", err)
		}
		bob := CLIUser{ID: "u-bob", Username: "bob", CredentialVersion: 1}
		if err := confirm(f, res.ID, strings.ToLower(v.PageCode), bob); err != nil {
			t.Fatalf("confirm = %v", err)
		}
		f.outcomes <- cliOutcome{user: alice} // a late device outcome is ignored
		p := f.pollUntil(res.ID, res.Secret)
		if p.State != CLISignInSignedIn || p.Username != "bob" {
			t.Fatalf("poll = %+v", p)
		}
		f.mu.Lock()
		keys := f.keys
		f.mu.Unlock()
		if len(keys) != 1 || keys[0].user != bob || !strings.HasPrefix(keys[0].detail, "origin=login method=page") {
			t.Fatalf("key calls = %+v", keys)
		}
	})
	t.Run("the page keeps its code after the device sign-in fails", func(t *testing.T) {
		f := newCLIFixture(t, nil, prov)
		res := f.start("laptop", "")
		f.outcomes <- cliOutcome{err: errors.New("the sign-in code expired")}
		var p CLISignInPollResult
		for range 500 {
			p, _ = f.poll(res.ID, res.Secret)
			if p.SignIn != nil && p.SignIn.Method == CLISignInPage {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if p.SignIn == nil || p.SignIn.Method != CLISignInPage || p.SignIn.Code != res.SignIn.PageCode ||
			p.SignIn.URL != res.SignIn.PageURL || !p.SignIn.DeviceFailed || p.SignIn.PageURL != "" {
			t.Fatalf("after the failed device sign-in: %+v, want the page with code %s", p.SignIn, res.SignIn.PageCode)
		}
	})
	t.Run("not mine on the page", func(t *testing.T) {
		f := newCLIFixture(t, nil, prov)
		res := f.start("laptop", "")
		if err := f.svc.Decline(res.ID); err != nil {
			t.Fatal(err)
		}
		if p := f.pollUntil(res.ID, res.Secret); p.State != CLISignInRefused || p.Reason != CLIRefusedDeclined {
			t.Fatalf("poll = %+v", p)
		}
	})
}

// TestCLISignInChooseProvider: with several providers and none named the
// start lists them and opens nothing; with one named it starts there; an
// unknown one is not found.
func TestCLISignInChooseProvider(t *testing.T) {
	f := newCLIFixture(t, nil, CLISignInProvider{ID: "default", Name: "Acme SSO"}, CLISignInProvider{ID: "corp", Name: "Corp"})
	res := f.start("laptop", "")
	if res.State != CLISignInChooseProvider || len(res.Providers) != 2 || res.Providers[1].Name != "Corp" || !res.HubPage ||
		res.ID != "" || res.Secret != "" {
		t.Fatalf("start without a provider = %+v", res)
	}
	// The Hub page as the choice: a person with a local Hub account signs in
	// there, without a provider.
	var page CLISignInStartResult
	if code, ecode := f.post(CLISignInStartPath, CLISignInStartArgs{DeviceLabel: "laptop", HubPage: true}, &page); code != http.StatusOK ||
		page.State != CLISignInPending || page.SignIn == nil || page.SignIn.Method != CLISignInPage ||
		page.SignIn.URL != "https://hub.example/login/cli/"+page.ID || page.SignIn.Code == "" {
		t.Fatalf("start with the Hub page = %d %s %+v", code, ecode, page)
	}
	if label, _, ok := f.svc.Waiting(page.ID); !ok || label != "laptop" {
		t.Fatal("the Hub page sign-in does not wait on the page")
	}
	if code, ecode := f.post(CLISignInStartPath, CLISignInStartArgs{DeviceLabel: "laptop", ProviderID: "corp", HubPage: true}, nil); code != http.StatusBadRequest || ecode != proto.CodeInvalidArgument {
		t.Fatalf("the Hub page and a provider = %d %s", code, ecode)
	}
	if res := f.start("laptop", "corp"); res.State != CLISignInPending || res.SignIn.Method != CLISignInDevice {
		t.Fatalf("start with a provider = %+v", res)
	}
	if code, ecode := f.post(CLISignInStartPath, CLISignInStartArgs{DeviceLabel: "laptop", ProviderID: "other"}, nil); code != http.StatusNotFound || ecode != proto.CodeNotFound {
		t.Fatalf("an unknown provider = %d %s", code, ecode)
	}
}

// TestCLISignInRefused: a refusal of the sign-in decision is told once with
// its reason, and ends the sign-in.
func TestCLISignInRefused(t *testing.T) {
	f := newCLIFixture(t, nil, CLISignInProvider{ID: "default", Name: "Acme SSO"})
	res := f.start("laptop", "")
	f.outcomes <- cliOutcome{err: &CLISignInRefusedError{Reason: "no_access", Message: "No role gives access."}}
	p := f.pollUntil(res.ID, res.Secret)
	if p.State != CLISignInRefused || p.Reason != "no_access" || p.Message != "No role gives access." || p.Key != "" {
		t.Fatalf("poll = %+v", p)
	}
	if _, ecode := f.poll(res.ID, res.Secret); ecode != proto.CodeNotFound {
		t.Errorf("poll after the refusal = %s", ecode)
	}
	if len(f.keys) != 0 {
		t.Error("a key was made")
	}
}

// TestCLISignInPage: on the Hub page a wrong code changes nothing, the right
// one (in any letter case, with or without the hyphen) signs the command line
// in as the user of the page; "Not mine" refuses it; the page answers only
// while the sign-in waits for it.
func TestCLISignInPage(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/login/cli/x/confirm", nil)
	t.Run("wrong code, then the right one", func(t *testing.T) {
		f := newCLIFixture(t, nil)
		res := f.start("laptop", "")
		if err := f.svc.Confirm(r, res.ID, "0000-0000", alice); !errors.Is(err, ErrCLICodeWrong) {
			t.Fatalf("wrong code: %v", err)
		}
		if p, _ := f.poll(res.ID, res.Secret); p.State != CLISignInPending {
			t.Fatalf("poll after a wrong code = %+v", p)
		}
		code := strings.ToLower(strings.ReplaceAll(res.SignIn.Code, "-", ""))
		if err := f.svc.Confirm(r, res.ID, code, alice); err != nil {
			t.Fatalf("right code: %v", err)
		}
		if _, _, ok := f.svc.Waiting(res.ID); ok {
			t.Error("a confirmed sign-in still waits on the page")
		}
		if err := f.svc.Confirm(r, res.ID, code, CLIUser{ID: "u-bob", Username: "bob", CredentialVersion: 1}); !errors.Is(err, ErrCLISignInGone) {
			t.Errorf("a second confirmation: %v", err)
		}
		p := f.pollUntil(res.ID, res.Secret)
		if p.State != CLISignInSignedIn || p.Username != "alice" || f.keys[0].user != alice ||
			f.keys[0].detail != "origin=login method=page source=192.0.2.10" {
			t.Fatalf("poll = %+v, keys %+v", p, f.keys)
		}
	})
	t.Run("not mine", func(t *testing.T) {
		f := newCLIFixture(t, nil)
		res := f.start("laptop", "")
		if err := f.svc.Decline(res.ID); err != nil {
			t.Fatal(err)
		}
		p := f.pollUntil(res.ID, res.Secret)
		if p.State != CLISignInRefused || p.Reason != CLIRefusedDeclined {
			t.Fatalf("poll = %+v", p)
		}
		if err := f.svc.Decline(res.ID); !errors.Is(err, ErrCLISignInGone) {
			t.Errorf("a second decline: %v", err)
		}
	})
	t.Run("expiry", func(t *testing.T) {
		f := newCLIFixture(t, nil)
		res := f.start("laptop", "")
		f.advance(CLISignInTTL)
		if _, _, ok := f.svc.Waiting(res.ID); ok {
			t.Error("an expired sign-in waits on the page")
		}
		if err := f.svc.Confirm(r, res.ID, res.SignIn.Code, alice); !errors.Is(err, ErrCLISignInGone) {
			t.Errorf("confirm after the expiry: %v", err)
		}
		if _, ecode := f.poll(res.ID, res.Secret); ecode != proto.CodeNotFound {
			t.Errorf("poll after the expiry = %s", ecode)
		}
	})
	// A device sign-in waits on the page as its alternative (E-4), and only
	// until it was decided.
	t.Run("device sign-in", func(t *testing.T) {
		f := newCLIFixture(t, nil, CLISignInProvider{ID: "default", Name: "Acme SSO"})
		res := f.start("laptop", "")
		if _, _, ok := f.svc.Waiting(res.ID); !ok {
			t.Error("a device sign-in does not wait on the page")
		}
		f.outcomes <- cliOutcome{user: alice}
		f.pollUntil(res.ID, res.Secret)
		if _, _, ok := f.svc.Waiting(res.ID); ok {
			t.Error("a decided device sign-in still waits on the page")
		}
	})
}

// TestCLISignInPollSecret: a poll without the secret, or of an unknown
// sign-in, gets the same not_found and changes nothing.
func TestCLISignInPollSecret(t *testing.T) {
	f := newCLIFixture(t, nil)
	res := f.start("laptop", "")
	if err := f.svc.Confirm(httptest.NewRequest(http.MethodPost, "/", nil), res.ID, res.SignIn.Code, alice); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string]CLISignInPollArgs{
		"wrong secret":   {ID: res.ID, Secret: res.Secret[:len(res.Secret)-1] + "x"},
		"no secret":      {ID: res.ID},
		"unknown":        {ID: "0193a7c0-0000-7000-8000-000000000000", Secret: res.Secret},
		"empty":          {},
		"other's secret": {ID: res.ID, Secret: f.start("desktop", "").Secret},
	} {
		var p CLISignInPollResult
		if code, ecode := f.post(CLISignInPollPath, args, &p); code != http.StatusNotFound || ecode != proto.CodeNotFound || p.Key != "" {
			t.Errorf("%s: %d %s %+v", name, code, ecode, p)
		}
	}
	if len(f.keys) != 0 {
		t.Fatal("a key was made")
	}
	if p := f.pollUntil(res.ID, res.Secret); p.State != CLISignInSignedIn {
		t.Fatalf("the poll with the secret = %+v", p)
	}
}

// TestCLISignInSameDeviceLabel: a second sign-in with the same device label
// ends nothing: both sign in, each with its own key.
func TestCLISignInSameDeviceLabel(t *testing.T) {
	f := newCLIFixture(t, nil)
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	first, second := f.start("laptop", ""), f.start("laptop", "")
	for _, res := range []CLISignInStartResult{first, second} {
		if err := f.svc.Confirm(r, res.ID, res.SignIn.Code, alice); err != nil {
			t.Fatal(err)
		}
	}
	a, b := f.pollUntil(first.ID, first.Secret), f.pollUntil(second.ID, second.Secret)
	if a.State != CLISignInSignedIn || b.State != CLISignInSignedIn || a.Key == b.Key || len(f.keys) != 2 {
		t.Fatalf("polls = %+v %+v, keys %+v", a, b, f.keys)
	}
}

// TestCLISignInKeyRefusedOrFailed: a key refused for a changed account ends
// the sign-in with the reason; a failure to make it leaves the sign-in, and
// the next poll makes it.
func TestCLISignInKeyRefusedOrFailed(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	f := newCLIFixture(t, nil)
	res := f.start("laptop", "")
	if err := f.svc.Confirm(r, res.ID, res.SignIn.Code, alice); err != nil {
		t.Fatal(err)
	}
	f.keyErr = errors.New("database is locked")
	if _, ecode := f.poll(res.ID, res.Secret); ecode != proto.CodeInternal {
		t.Fatalf("poll with a failing key = %s", ecode)
	}
	f.keyErr = nil
	if p := f.pollUntil(res.ID, res.Secret); p.State != CLISignInSignedIn {
		t.Fatalf("poll after the failure = %+v", p)
	}

	res = f.start("laptop", "")
	if err := f.svc.Confirm(r, res.ID, res.SignIn.Code, alice); err != nil {
		t.Fatal(err)
	}
	f.keyErr = &CLISignInRefusedError{Reason: CLIRefusedAccountChanged, Message: "Sign in again."}
	if p := f.pollUntil(res.ID, res.Secret); p.State != CLISignInRefused || p.Reason != CLIRefusedAccountChanged {
		t.Fatalf("poll for a changed account = %+v", p)
	}
}

// TestCLISignInDeviceLabel: the device label is one line of text of at most
// 64 bytes.
func TestCLISignInDeviceLabel(t *testing.T) {
	f := newCLIFixture(t, nil)
	for name, label := range map[string]string{
		"empty": "", "blank": "   ", "too long": strings.Repeat("a", 65), "newline": "lap\ntop", "control": "lap\x1btop",
	} {
		if code, ecode := f.post(CLISignInStartPath, CLISignInStartArgs{DeviceLabel: label}, nil); code != http.StatusBadRequest || ecode != proto.CodeInvalidArgument {
			t.Errorf("%s: %d %s", name, code, ecode)
		}
	}
	if code, ecode := f.post(CLISignInStartPath, "not an object", nil); ecode != proto.CodeInvalidArgument {
		t.Errorf("a body that is not an object: %d %s", code, ecode)
	}
}

// TestCLISignInRateLimits: start and poll are limited by client address, the
// codes typed for one sign-in by the sign-in, and the sign-ins that wait by
// client network.
func TestCLISignInRateLimits(t *testing.T) {
	t.Run("start and poll", func(t *testing.T) {
		lim, err := ratelimit.New(ratelimit.Config{Policies: map[ratelimit.Policy]ratelimit.Spec{
			ratelimit.PolicyCLILogin: {IP: ratelimit.Bucket{Burst: 2, Interval: time.Hour}, Target: ratelimit.Bucket{Burst: 1, Interval: time.Hour}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		f := newCLIFixture(t, lim)
		res := f.start("laptop", "")
		if _, ecode := f.poll(res.ID, res.Secret); ecode != "" {
			t.Fatalf("first poll = %s", ecode)
		}
		b, _ := json.Marshal(CLISignInPollArgs{ID: res.ID, Secret: res.Secret})
		resp, err := http.Post(f.srv.URL+CLISignInPollPath, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
			t.Fatalf("third request = %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
		}
		if code, ecode := f.post(CLISignInStartPath, CLISignInStartArgs{DeviceLabel: "laptop"}, nil); code != http.StatusTooManyRequests || ecode != proto.CodeRateLimited {
			t.Fatalf("start over the limit = %d %s", code, ecode)
		}
		// Another client address has its own bucket.
		f.mu.Lock()
		f.ip = netip.MustParseAddr("198.51.100.7")
		f.mu.Unlock()
		other := f.start("desktop", "")
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		if err := f.svc.Confirm(r, other.ID, "0000-0000", alice); !errors.Is(err, ErrCLICodeWrong) {
			t.Fatalf("first code: %v", err)
		}
		var ae *Error
		if err := f.svc.Confirm(r, other.ID, other.SignIn.Code, alice); !errors.As(err, &ae) || ae.Code != proto.CodeRateLimited {
			t.Fatalf("second code for the same sign-in: %v", err)
		}
	})
	t.Run("sign-ins that wait per network", func(t *testing.T) {
		f := newCLIFixture(t, nil)
		for range maxCLISignInsPerNetwork {
			f.start("laptop", "")
		}
		if code, ecode := f.post(CLISignInStartPath, CLISignInStartArgs{DeviceLabel: "laptop"}, nil); code != http.StatusTooManyRequests || ecode != proto.CodeRateLimited {
			t.Fatalf("one sign-in too many = %d %s", code, ecode)
		}
		// Sign-ins whose time is over make room.
		f.advance(CLISignInTTL)
		f.start("laptop", "")
	})
}
