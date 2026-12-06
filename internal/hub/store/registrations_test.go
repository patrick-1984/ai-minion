package store

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

// openRegistrationTest opens a store whose recorded Hub root is codeRoot.
func openRegistrationTest(t *testing.T) *Store {
	t.Helper()
	s := openTest(t)
	if err := s.PutHubIdentity(context.Background(), HubIdentityRow{Pub: pub(200), Fingerprint: codeRoot, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	seedActiveUser(t, s, "admin")
	if _, err := s.db.Exec(`INSERT INTO user_roles (user_id, role, source) VALUES ('admin', 'admin', 'local')`); err != nil {
		t.Fatal(err)
	}
	return s
}

// regRow is a request of the Worker key pub(key) by the OIDC identity
// subject at acme, made at 1000 and waiting for approval for one hour.
func regRow(key byte, subject string) RegistrationRequestRow {
	return RegistrationRequestRow{
		ID: NewID(), WorkerPub: pub(key), Name: "build-box", OS: "linux", Arch: "amd64", SourceAddr: "192.0.2.10",
		RootID: codeRoot, Nonce: bytes.Repeat([]byte{key}, RegistrationNonceSize),
		ProviderID: "acme", Issuer: "https://idp.example", Subject: subject, Email: subject + "@example.com",
		Origin: RegistrationOriginClient, SignInMethod: RegistrationSignInDevice, State: RegistrationAwaitingApproval,
		CreatedAt: 1000, ExpiresAt: 1000 + hourMS,
	}
}

func insertReg(t *testing.T, s *Store, r RegistrationRequestRow, limit int) {
	t.Helper()
	if err := s.InsertRegistrationRequest(context.Background(), InsertRegistrationParams{Row: r, MaxOpenPerIdentity: limit}); err != nil {
		t.Fatal(err)
	}
}

func regByID(t *testing.T, s *Store, id string) RegistrationRequestRow {
	t.Helper()
	r, err := s.RegistrationRequestByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func regAudit(action string) func(RegistrationRequestRow) *AuditRow {
	return func(r RegistrationRequestRow) *AuditRow {
		return &AuditRow{ID: NewID(), TS: 1, Actor: "system", Action: action, Target: r.ID, Outcome: "success"}
	}
}

// TestRegistrationStoreStates: a request is stored waiting for approval (or,
// made in the browser first, for its device), read back as written, and
// closed as rejected or expired; malformed requests are refused.
func TestRegistrationStoreStates(t *testing.T) {
	s := openRegistrationTest(t)
	ctx := context.Background()
	r := regRow(1, "alice")
	if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: r, MaxOpenPerIdentity: 5,
		Audit: &AuditRow{ID: NewID(), TS: 1000, Actor: "system", Action: "registration.request", Target: r.ID, Outcome: "success"}}); err != nil {
		t.Fatal(err)
	}
	if got := regByID(t, s, r.ID); !reflect.DeepEqual(got, r) {
		t.Fatalf("row = %+v, want %+v", got, r)
	}
	if got, err := s.RegistrationRequestByKey(ctx, pub(1)); err != nil || got.ID != r.ID {
		t.Fatalf("by key = %+v, %v", got, err)
	}
	if !r.Open(1000) || r.Open(1000+hourMS) {
		t.Error("Open does not follow the deadline")
	}
	if !slices.Equal(auditActions(t, s), []string{"registration.request"}) {
		t.Errorf("audit = %v", auditActions(t, s))
	}

	// A request made in the browser first waits for its device, without a key.
	dev := regRow(0, "bob")
	dev.WorkerPub, dev.Origin, dev.SignInMethod, dev.State = nil, RegistrationOriginBrowser, RegistrationSignInPage, RegistrationAwaitingDevice
	insertReg(t, s, dev, 5)
	if got := regByID(t, s, dev.ID); got.WorkerPub != nil || got.State != RegistrationAwaitingDevice || got.Origin != RegistrationOriginBrowser {
		t.Fatalf("browser-first row = %+v", got)
	}
	// A local Hub account is an identity of its own (P20).
	local := regRow(2, "")
	local.ProviderID, local.Issuer, local.Subject, local.Email, local.LocalUserID, local.SignInMethod = "", "", "", "", "u1", RegistrationSignInPage
	insertReg(t, s, local, 5)

	if err := s.RejectRegistrationRequest(ctx, RejectRegistrationParams{ID: r.ID, DecidedBy: "admin", Admin: true, NowMS: 2000}); err != nil {
		t.Fatal(err)
	}
	if got := regByID(t, s, r.ID); got.State != RegistrationRejected || got.DecidedBy != "admin" || got.DecidedAt != 2000 || got.Open(2000) {
		t.Fatalf("rejected row = %+v", got)
	}
	if _, err := s.ExpireRegistrationRequests(ctx, 1000+hourMS, nil); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{dev.ID, local.ID} {
		if got := regByID(t, s, id); got.State != RegistrationExpired || got.DecidedAt != 1000+hourMS || got.DecidedBy != "" {
			t.Errorf("expired row = %+v", got)
		}
	}
	for state, want := range map[string]int{"": 3, RegistrationAwaitingApproval: 0, RegistrationRejected: 1, RegistrationExpired: 2} {
		if list, err := s.ListRegistrationRequests(ctx, state); err != nil || len(list) != want {
			t.Errorf("list %q = %d rows, %v; want %d", state, len(list), err, want)
		}
	}
	if _, err := s.RegistrationRequestByID(ctx, NewID()); !errors.Is(err, ErrRegistrationNotFound) {
		t.Errorf("unknown id: %v", err)
	}
	if _, err := s.RegistrationRequestByKey(ctx, pub(9)); !errors.Is(err, ErrRegistrationNotFound) {
		t.Errorf("unknown key: %v", err)
	}

	for name, edit := range map[string]func(*RegistrationRequestRow){
		"closed state": func(r *RegistrationRequestRow) { r.State = RegistrationApproved },
		"no key":       func(r *RegistrationRequestRow) { r.WorkerPub = nil },
		"device wait with a key": func(r *RegistrationRequestRow) {
			r.State, r.Origin = RegistrationAwaitingDevice, RegistrationOriginBrowser
		},
		"device wait from client": func(r *RegistrationRequestRow) {
			r.WorkerPub, r.State = nil, RegistrationAwaitingDevice
		},
		"short nonce":         func(r *RegistrationRequestRow) { r.Nonce = r.Nonce[:16] },
		"no identity":         func(r *RegistrationRequestRow) { r.Issuer, r.Subject, r.ProviderID = "", "", "" },
		"two identities":      func(r *RegistrationRequestRow) { r.LocalUserID = "u1" },
		"no deadline":         func(r *RegistrationRequestRow) { r.ExpiresAt = r.CreatedAt },
		"unknown origin":      func(r *RegistrationRequestRow) { r.Origin = "elsewhere" },
		"unknown sign-in way": func(r *RegistrationRequestRow) { r.SignInMethod = "password" },
		"no root":             func(r *RegistrationRequestRow) { r.RootID = "" },
	} {
		bad := regRow(3, "carol")
		edit(&bad)
		if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: bad, MaxOpenPerIdentity: 5}); err == nil {
			t.Errorf("%s: stored", name)
		}
	}
	if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: regRow(3, "carol")}); err == nil {
		t.Error("stored without a limit per identity")
	}
	// A request is stored only under the recorded Hub root.
	old := regRow(3, "carol")
	old.RootID = "an-older-root"
	if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: old, MaxOpenPerIdentity: 5}); !errors.Is(err, ErrRootChanged) {
		t.Errorf("other root: %v", err)
	}
}

// TestRegistrationStoreOneOpenRequestPerKey: a Worker key has at most one
// request waiting for approval; a decided one, or one whose deadline passed,
// makes room for the next.
func TestRegistrationStoreOneOpenRequestPerKey(t *testing.T) {
	s := openRegistrationTest(t)
	ctx := context.Background()
	first := regRow(1, "alice")
	insertReg(t, s, first, 5)
	again := regRow(1, "bob")
	again.CreatedAt, again.ExpiresAt = 2000, 2000+hourMS
	if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: again, MaxOpenPerIdentity: 5}); !errors.Is(err, ErrRegistrationKeyOpen) {
		t.Fatalf("second open request: %v", err)
	}
	// The unique index holds the rule even without the check.
	if _, err := s.db.Exec(`INSERT INTO registration_requests (id, worker_pub, root_id, nonce, provider_id, issuer, subject,
	    origin, signin_method, state, created_at, expires_at) VALUES (?, ?, 'r', ?, 'p', 'i', 's', 'client', 'device', 'awaiting_approval', 1, 2)`,
		NewID(), pub(1), first.Nonce); err == nil || !strings.Contains(err.Error(), "UNIQUE") {
		t.Errorf("a second open request of the key in the table: %v", err)
	}

	if err := s.RejectRegistrationRequest(ctx, RejectRegistrationParams{ID: first.ID, DecidedBy: "admin", Admin: true, NowMS: 1500}); err != nil {
		t.Fatal(err)
	}
	insertReg(t, s, again, 5)
	if got, err := s.RegistrationRequestByKey(ctx, pub(1)); err != nil || got.ID != again.ID {
		t.Fatalf("newest request of the key = %+v, %v", got, err)
	}

	// The deadline of the open request passed and no sweep ran: the insert
	// closes it as expired, with its audit row, and stores the new one.
	late := regRow(1, "carol")
	late.CreatedAt, late.ExpiresAt = again.ExpiresAt, again.ExpiresAt+hourMS
	if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: late, MaxOpenPerIdentity: 5,
		ExpireAudit: regAudit("registration.expire")}); err != nil {
		t.Fatal(err)
	}
	if got := regByID(t, s, again.ID); got.State != RegistrationExpired || got.DecidedAt != late.CreatedAt {
		t.Errorf("overdue request = %+v", got)
	}
	if got := regByID(t, s, late.ID); got.State != RegistrationAwaitingApproval {
		t.Errorf("new request = %+v", got)
	}
	if !slices.Equal(auditActions(t, s), []string{"registration.expire"}) {
		t.Errorf("audit = %v", auditActions(t, s))
	}
	// Another key is not affected.
	insertReg(t, s, regRow(2, "alice"), 5)
}

// TestRegistrationStoreLimitPerIdentity: one identity holds at most the
// configured number of open requests; requests whose deadline passed or that
// were decided do not count, and other identities are not affected.
func TestRegistrationStoreLimitPerIdentity(t *testing.T) {
	s := openRegistrationTest(t)
	ctx := context.Background()
	a1, a2 := regRow(1, "alice"), regRow(2, "alice")
	insertReg(t, s, a1, 2)
	insertReg(t, s, a2, 2)
	a3 := regRow(3, "alice")
	if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: a3, MaxOpenPerIdentity: 2}); !errors.Is(err, ErrRegistrationIdentityLimit) {
		t.Fatalf("third request: %v", err)
	}
	// The same subject at another issuer, and a local account, are other
	// identities.
	other := regRow(4, "alice")
	other.Issuer = "https://other-idp.example"
	insertReg(t, s, other, 2)
	local := regRow(5, "")
	local.ProviderID, local.Issuer, local.Subject, local.LocalUserID = "", "", "", "u1"
	insertReg(t, s, local, 1)
	local2 := regRow(6, "")
	local2.ProviderID, local2.Issuer, local2.Subject, local2.LocalUserID = "", "", "", "u1"
	if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: local2, MaxOpenPerIdentity: 1}); !errors.Is(err, ErrRegistrationIdentityLimit) {
		t.Fatalf("second request of the local account: %v", err)
	}
	// A request made in the browser first counts while it waits.
	dev := regRow(0, "bob")
	dev.WorkerPub, dev.Origin, dev.SignInMethod, dev.State = nil, RegistrationOriginBrowser, RegistrationSignInPage, RegistrationAwaitingDevice
	insertReg(t, s, dev, 1)
	if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: regRow(7, "bob"), MaxOpenPerIdentity: 1}); !errors.Is(err, ErrRegistrationIdentityLimit) {
		t.Fatalf("request beside a browser-first one: %v", err)
	}
	// A rejection frees a place; so does a deadline that passed.
	if err := s.RejectRegistrationRequest(ctx, RejectRegistrationParams{ID: a1.ID, DecidedBy: "admin", Admin: true, NowMS: 1500}); err != nil {
		t.Fatal(err)
	}
	insertReg(t, s, a3, 2)
	a4 := regRow(8, "alice")
	if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: a4, MaxOpenPerIdentity: 2}); !errors.Is(err, ErrRegistrationIdentityLimit) {
		t.Fatalf("request over the limit again: %v", err)
	}
	a4.CreatedAt, a4.ExpiresAt = a2.ExpiresAt, a2.ExpiresAt+hourMS
	insertReg(t, s, a4, 2)
}

// TestRegistrationStoreConditionalChanges: a rejection takes effect only
// while the request waits for approval and its deadline has not passed; of a
// rejection and an expiry that race, exactly one takes effect.
func TestRegistrationStoreConditionalChanges(t *testing.T) {
	s := openRegistrationTest(t)
	ctx := context.Background()
	r := regRow(1, "alice")
	insertReg(t, s, r, 5)
	reject := func(id string, now int64) error {
		return s.RejectRegistrationRequest(ctx, RejectRegistrationParams{ID: id, DecidedBy: "admin", Admin: true, NowMS: now, Audit: regAudit("registration.reject")(r)})
	}
	if err := reject(NewID(), 1500); !errors.Is(err, ErrRegistrationNotFound) {
		t.Errorf("unknown request: %v", err)
	}
	if err := reject(r.ID, r.ExpiresAt); !errors.Is(err, ErrRegistrationNotOpen) {
		t.Errorf("rejection at the deadline: %v", err)
	}
	if err := reject(r.ID, 1500); err != nil {
		t.Fatal(err)
	}
	if err := reject(r.ID, 1600); !errors.Is(err, ErrRegistrationNotOpen) {
		t.Errorf("second rejection: %v", err)
	}
	if got := regByID(t, s, r.ID); got.DecidedAt != 1500 {
		t.Errorf("the second rejection changed the row: %+v", got)
	}
	if closed, err := s.ExpireRegistrationRequests(ctx, r.ExpiresAt, nil); err != nil || len(closed) != 0 {
		t.Errorf("the sweep closed a rejected request: %+v, %v", closed, err)
	}
	if !slices.Equal(auditActions(t, s), []string{"registration.reject"}) {
		t.Errorf("audit = %v", auditActions(t, s))
	}
	// Rejection and expiry race at the deadline: exactly one takes effect.
	for i := range 20 {
		race := regRow(byte(10+i), "carol")
		insertReg(t, s, race, 50)
		var (
			wg      sync.WaitGroup
			rejErr  error
			expired []RegistrationRequestRow
			expErr  error
		)
		wg.Add(2)
		go func() { defer wg.Done(); rejErr = reject(race.ID, race.ExpiresAt-1) }()
		go func() { defer wg.Done(); expired, expErr = s.ExpireRegistrationRequests(ctx, race.ExpiresAt, nil) }()
		wg.Wait()
		if expErr != nil {
			t.Fatal(expErr)
		}
		got := regByID(t, s, race.ID)
		switch {
		case rejErr == nil && got.State == RegistrationRejected && len(expired) == 0:
		case errors.Is(rejErr, ErrRegistrationNotOpen) && got.State == RegistrationExpired && len(expired) == 1:
		default:
			t.Fatalf("race %d: rejection %v, expired %d, state %s", i, rejErr, len(expired), got.State)
		}
	}

	// A browser-first request is not rejected while it waits for its device.
	dev := regRow(0, "bob")
	dev.WorkerPub, dev.Origin, dev.SignInMethod, dev.State = nil, RegistrationOriginBrowser, RegistrationSignInPage, RegistrationAwaitingDevice
	insertReg(t, s, dev, 5)
	if err := reject(dev.ID, 1500); !errors.Is(err, ErrRegistrationNotOpen) {
		t.Errorf("rejection of a request without a device: %v", err)
	}
}

// TestRegistrationStoreSweep: the sweep closes, with their audit rows, the
// open requests whose deadline passed, and nothing else; a second sweep
// closes nothing.
func TestRegistrationStoreSweep(t *testing.T) {
	s := openRegistrationTest(t)
	ctx := context.Background()
	due := regRow(1, "alice")
	later := regRow(2, "alice")
	later.ExpiresAt = due.ExpiresAt + 1
	dev := regRow(0, "bob")
	dev.WorkerPub, dev.Origin, dev.SignInMethod, dev.State = nil, RegistrationOriginBrowser, RegistrationSignInPage, RegistrationAwaitingDevice
	decided := regRow(3, "carol")
	for _, r := range []RegistrationRequestRow{due, later, dev, decided} {
		insertReg(t, s, r, 5)
	}
	if err := s.RejectRegistrationRequest(ctx, RejectRegistrationParams{ID: decided.ID, DecidedBy: "admin", Admin: true, NowMS: 1500}); err != nil {
		t.Fatal(err)
	}
	closed, err := s.ExpireRegistrationRequests(ctx, due.ExpiresAt, regAudit("registration.expire"))
	if err != nil {
		t.Fatal(err)
	}
	if len(closed) != 2 || closed[0].ID != due.ID || closed[1].ID != dev.ID ||
		closed[0].State != RegistrationExpired || closed[0].DecidedAt != due.ExpiresAt {
		t.Fatalf("closed = %+v", closed)
	}
	for id, want := range map[string]string{due.ID: RegistrationExpired, dev.ID: RegistrationExpired,
		later.ID: RegistrationAwaitingApproval, decided.ID: RegistrationRejected} {
		if got := regByID(t, s, id); got.State != want {
			t.Errorf("%s: state %s, want %s", id, got.State, want)
		}
	}
	if !slices.Equal(auditActions(t, s), []string{"registration.expire", "registration.expire"}) {
		t.Errorf("audit = %v", auditActions(t, s))
	}
	if again, err := s.ExpireRegistrationRequests(ctx, due.ExpiresAt, regAudit("registration.expire")); err != nil || len(again) != 0 {
		t.Errorf("second sweep = %+v, %v", again, err)
	}
}

// TestRegistrationStoreDomainList: the list of domains that may register
// Workers is kept per provider, normalised and replaced as a whole; an empty
// list removes it, and deleting a provider in the panel removes its list.
func TestRegistrationStoreDomainList(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if got, err := s.RegistrationDomains(ctx, "acme"); err != nil || len(got) != 0 {
		t.Fatalf("default list = %v, %v", got, err)
	}
	put := func(provider string, domains ...string) {
		t.Helper()
		if err := s.PutRegistrationDomains(ctx, PutRegistrationDomainsParams{ProviderID: provider, Domains: domains,
			Audit: &AuditRow{ID: NewID(), TS: 1, Actor: "adm", Action: "oidc.registration_policy_set", Target: provider, Outcome: "success"}}); err != nil {
			t.Fatal(err)
		}
	}
	put("acme", " @Example.COM ", "corp.example", "example.com", "")
	if got, _ := s.RegistrationDomains(ctx, "acme"); !slices.Equal(got, []string{"corp.example", "example.com"}) {
		t.Fatalf("list = %v", got)
	}
	put("default", "example.org")
	put("acme", "only.example")
	all, err := s.ListRegistrationDomains(ctx)
	want := []RegistrationPolicyRow{{ProviderID: "acme", Domains: []string{"only.example"}}, {ProviderID: "default", Domains: []string{"example.org"}}}
	if err != nil || !reflect.DeepEqual(all, want) {
		t.Fatalf("all = %+v, %v", all, err)
	}
	put("acme")
	if got, _ := s.RegistrationDomains(ctx, "acme"); len(got) != 0 {
		t.Errorf("emptied list = %v", got)
	}
	if n := len(auditActions(t, s)); n != 4 {
		t.Errorf("audit rows = %d, want 4", n)
	}
	if err := s.PutRegistrationDomains(ctx, PutRegistrationDomainsParams{Domains: []string{"example.com"}}); err == nil {
		t.Error("a list without a provider id was stored")
	}

	if err := s.PutOIDCProvider(ctx, provider("acme")); err != nil {
		t.Fatal(err)
	}
	put("acme", "example.com")
	if ok, err := s.DeleteOIDCProvider(ctx, "acme"); err != nil || !ok {
		t.Fatalf("delete = %v, %v", ok, err)
	}
	if got, _ := s.RegistrationDomains(ctx, "acme"); len(got) != 0 {
		t.Errorf("list survived the provider: %v", got)
	}
	// The list of the settings provider (not in oidc_providers) is not touched.
	if got, _ := s.RegistrationDomains(ctx, "default"); !slices.Equal(got, []string{"example.org"}) {
		t.Errorf("settings provider list = %v", got)
	}
}
