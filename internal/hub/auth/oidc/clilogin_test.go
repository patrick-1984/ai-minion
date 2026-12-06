package oidc

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// deviceLogin runs the device sign-in of a command line with the provider
// "default" of h to its end.
func (h *testHub) deviceLogin() (func() (string, *SignInRefusal, error), error) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	d, err := h.svc.StartDeviceLogin(ctx, "default")
	if err != nil {
		cancel()
		return nil, err
	}
	return func() (string, *SignInRefusal, error) {
		defer cancel()
		u, refused, err := h.svc.AwaitDeviceLogin(ctx, d)
		return u.ID, refused, err
	}, nil
}

// TestCLISignInDeviceLogin: the device sign-in of a command line asks for the
// scopes of the browser login and applies the Hub's sign-in decision of the
// browser login to the identity: the account and its roles from the role
// claim, the refresh token kept; a later browser login finds the same
// account. The e-mail domains of Worker registration play no part.
func TestCLISignInDeviceLogin(t *testing.T) {
	h := newTestHub(t, nil)
	h.groups("minion-admins")
	h.idp.set(func(f *fakeIdP) { f.deviceAnswers = []string{"pending", "ok"} })
	await, err := h.deviceLogin()
	if err != nil {
		t.Fatal(err)
	}
	userID, refused, err := await()
	if err != nil || refused != nil || userID == "" {
		t.Fatalf("device login = %q, %+v, %v", userID, refused, err)
	}
	h.idp.mu.Lock()
	scope := h.idp.deviceForm.Get("scope")
	h.idp.mu.Unlock()
	if scope != "openid profile email" {
		t.Errorf("scopes of the device request = %q, want those of the browser login", scope)
	}
	// The admin role needs a refresh token, which the device answer brought.
	if got := h.idpRoles(userID); !slices.Equal(got, []string{"admin"}) {
		t.Errorf("roles = %v, want admin", got)
	}
	var sealed []byte
	if err := h.st.DB().QueryRow(`SELECT refresh_token_enc FROM external_identities WHERE user_id = ?`, userID).Scan(&sealed); err != nil || len(sealed) == 0 {
		t.Errorf("the refresh token of the device answer is not kept: %v", err)
	}
	s, ok := h.sessionOf(h.signIn())
	if !ok || s.UserID != userID {
		t.Errorf("the browser login found another account: %+v", s)
	}
	if h.countUsers() != 1 {
		t.Errorf("accounts = %d, want 1", h.countUsers())
	}
}

// TestCLISignInDeviceLoginRefusals: what the browser login refuses, the
// device sign-in of a command line refuses with the same reason; the
// person's refusal at the provider and device login that does not work are
// errors of their own.
func TestCLISignInDeviceLoginRefusals(t *testing.T) {
	t.Run("no role", func(t *testing.T) {
		h := newTestHub(t, nil)
		h.groups("strangers")
		await, err := h.deviceLogin()
		if err != nil {
			t.Fatal(err)
		}
		if _, refused, err := await(); err != nil || refused == nil || refused.Reason != RefusalNoAccess {
			t.Fatalf("refusal = %+v, %v", refused, err)
		}
		if h.countUsers() != 0 || !h.aud.has(AuditActionLogin, OutcomeDenied) {
			t.Errorf("accounts %d, audit %+v", h.countUsers(), h.aud.all())
		}
	})
	t.Run("deactivated account", func(t *testing.T) {
		h := newTestHub(t, nil)
		h.groups("minion-users")
		s, ok := h.sessionOf(h.signIn())
		if !ok {
			t.Fatal("no browser login")
		}
		if _, err := h.st.DB().Exec(`UPDATE users SET active = 0 WHERE id = ?`, s.UserID); err != nil {
			t.Fatal(err)
		}
		await, err := h.deviceLogin()
		if err != nil {
			t.Fatal(err)
		}
		if _, refused, err := await(); err != nil || refused == nil || refused.Reason != RefusalInactive {
			t.Fatalf("refusal = %+v, %v", refused, err)
		}
	})
	t.Run("refused at the provider", func(t *testing.T) {
		h := newTestHub(t, nil)
		h.idp.set(func(f *fakeIdP) { f.deviceAnswers = []string{"access_denied"} })
		await, err := h.deviceLogin()
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := await(); !errors.Is(err, ErrDeviceRefused) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("sign-in code expired unused", func(t *testing.T) {
		h := newTestHub(t, nil)
		h.idp.set(func(f *fakeIdP) { f.deviceAnswers = []string{"expired_token"} })
		await, err := h.deviceLogin()
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := await(); !errors.Is(err, ErrDeviceUnavailable) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("no device endpoint", func(t *testing.T) {
		h := newTestHub(t, nil)
		h.idp.set(func(f *fakeIdP) { f.noDevice = true })
		if _, err := h.deviceLogin(); !errors.Is(err, ErrDeviceUnavailable) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("provider changed during the sign-in", func(t *testing.T) {
		h := newTestHub(t, nil)
		h.groups("minion-users")
		await, err := h.deviceLogin()
		if err != nil {
			t.Fatal(err)
		}
		h.cfgs.set(func(c *Config) { c.ClientID = "another-client" })
		if _, _, err := await(); !errors.Is(err, ErrDeviceUnavailable) {
			t.Fatalf("err = %v", err)
		}
		if h.countUsers() != 0 {
			t.Error("an account was created")
		}
	})
	t.Run("provider trust changed during the sign-in", func(t *testing.T) {
		h := newTestHub(t, nil)
		h.groups("minion-users")
		await, err := h.deviceLogin()
		if err != nil {
			t.Fatal(err)
		}
		h.cfgs.set(func(c *Config) { c.CAFile = "/etc/minion/other-ca.pem" })
		if _, _, err := await(); !errors.Is(err, ErrDeviceUnavailable) {
			t.Fatalf("err = %v", err)
		}
		if h.countUsers() != 0 {
			t.Error("an account was created")
		}
	})
	// Only the provider's trust ends the sign-in: a changed request timeout
	// does not.
	t.Run("provider timeout changed during the sign-in", func(t *testing.T) {
		h := newTestHub(t, nil)
		h.groups("minion-users")
		await, err := h.deviceLogin()
		if err != nil {
			t.Fatal(err)
		}
		h.cfgs.set(func(c *Config) { c.Timeout = 42 * time.Second })
		if _, refused, err := await(); err != nil || refused != nil {
			t.Fatalf("device login = %+v, %v", refused, err)
		}
	})
	// As at the browser login, the decision reads the ID token only: a role
	// rule on a claim that only UserInfo holds gives no access, and UserInfo
	// is not read.
	t.Run("role claim only in UserInfo", func(t *testing.T) {
		h := newTestHub(t, nil)
		h.cfgs.set(func(c *Config) { c.RoleClaim, c.UserValues = "email", []string{"user@example.com"} })
		h.idp.set(func(f *fakeIdP) {
			delete(f.claims, "email")
			delete(f.claims, "email_verified")
			f.userInfo = map[string]any{"email": "user@example.com", "email_verified": true}
		})
		await, err := h.deviceLogin()
		if err != nil {
			t.Fatal(err)
		}
		if _, refused, err := await(); err != nil || refused == nil || refused.Reason != RefusalNoAccess {
			t.Fatalf("refusal = %+v, %v", refused, err)
		}
		h.idp.mu.Lock()
		calls := h.idp.userInfoHits
		h.idp.mu.Unlock()
		if calls != 0 {
			t.Errorf("UserInfo was read %d times", calls)
		}
		if h.countUsers() != 0 {
			t.Error("an account was created")
		}
	})
}
