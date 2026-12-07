package oidc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// newDeviceService returns a sign-in service with one provider, the fake
// issuer, prepared by mod.
func newDeviceService(t *testing.T, mod func(f *fakeIdP)) (*Service, *fakeIdP) {
	t.Helper()
	idp := newFakeIdP(t)
	if mod != nil {
		idp.set(mod)
	}
	return &Service{Configs: &staticSource{cfgs: []Config{baseConfig(idp)}}}, idp
}

// deviceSignIn starts a device sign-in with the provider "default" and
// waits for its end.
func deviceSignIn(t *testing.T, svc *Service) (*DeviceSignIn, Identity, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d, err := svc.StartDeviceSignIn(ctx, "default")
	if err != nil {
		return nil, Identity{}, err
	}
	ident, err := svc.AwaitDeviceSignIn(ctx, d)
	return d, ident, err
}

// TestDeviceSignIn: the Hub requests a device code with its client, hands out
// address and sign-in code, polls (pending, slow down), verifies the ID
// token, returns the identity and drops the tokens.
func TestDeviceSignIn(t *testing.T) {
	t.Run("request, pending, identity, tokens dropped", func(t *testing.T) {
		t.Parallel()
		svc, idp := newDeviceService(t, func(f *fakeIdP) {
			f.deviceAnswers = []string{"pending", "ok"}
			f.claims = map[string]any{"email": "alice@example.com", "email_verified": true}
		})
		before := time.Now()
		d, ident, err := deviceSignIn(t, svc)
		if err != nil {
			t.Fatal(err)
		}
		if d.VerificationURI != idp.Issuer()+"/activate" || d.UserCode != fakeUserCode ||
			d.VerificationURIComplete != idp.Issuer()+"/activate?user_code="+fakeUserCode {
			t.Errorf("sign-in to show = %q %q %q", d.VerificationURI, d.VerificationURIComplete, d.UserCode)
		}
		if d.Interval != time.Second || d.Expiry.Before(before.Add(590*time.Second)) || d.Expiry.After(before.Add(601*time.Second)) {
			t.Errorf("interval %s, expiry in %s", d.Interval, d.Expiry.Sub(before))
		}
		if ident.Issuer != idp.Issuer() || ident.Subject != "user-1" {
			t.Errorf("identity = %q %q", ident.Issuer, ident.Subject)
		}
		email, _, reason := CheckRegistrationEmail(ident.Claims, []string{"example.com"})
		if reason != RegistrationAllowed || email != "alice@example.com" {
			t.Errorf("e-mail claims: %q %q", email, reason)
		}
		idp.mu.Lock()
		form, polls, hits, issued := idp.deviceForm, idp.devicePolls, idp.userInfoHits, idp.issued
		var deviceCode string
		for code := range idp.devices {
			deviceCode = code
		}
		idp.mu.Unlock()
		// The Hub's existing client, with its secret, and the scopes of a
		// registration.
		if form.Get("client_id") != idp.ClientID || form.Get("client_secret") != idp.ClientSecret || form.Get("scope") != "openid email" {
			t.Errorf("device request: client %q, secret sent %v, scope %q", form.Get("client_id"), form.Get("client_secret") != "", form.Get("scope"))
		}
		if polls != 2 {
			t.Errorf("polls = %d, want 2 (one request per poll)", polls)
		}
		if hits != 0 {
			t.Errorf("UserInfo asked %d time(s) although the ID token holds the e-mail claims", hits)
		}
		// Nothing of the token answer is kept, and the device code is never
		// shown.
		out := fmt.Sprintf("%+v %#v %+v %#v", ident, ident, *d, *d)
		for _, secret := range append(issued, deviceCode) {
			if secret == "" || strings.Contains(out, secret) {
				t.Errorf("a token or the device code is in the result (%d bytes)", len(secret))
			}
		}
	})
	t.Run("slow down", func(t *testing.T) {
		t.Parallel()
		svc, idp := newDeviceService(t, func(f *fakeIdP) {
			f.deviceAnswers = []string{"slow_down", "ok"}
		})
		start := time.Now()
		if _, _, err := deviceSignIn(t, svc); err != nil {
			t.Fatal(err)
		}
		// The first poll after one second, the next after 1+5 seconds more.
		if d := time.Since(start); d < 6*time.Second {
			t.Errorf("signed in after %s: the interval did not grow after slow_down", d)
		}
		idp.mu.Lock()
		defer idp.mu.Unlock()
		if idp.devicePolls != 2 {
			t.Errorf("polls = %d, want 2", idp.devicePolls)
		}
	})
	// A confidential client that the provider authenticates only with HTTP
	// Basic: the device request and the polls send the secret in the header.
	t.Run("client_secret_basic only", func(t *testing.T) {
		t.Parallel()
		svc, idp := newDeviceService(t, func(f *fakeIdP) {
			f.basicOnly = true
			f.deviceAnswers = []string{"pending", "ok"}
		})
		if _, ident, err := deviceSignIn(t, svc); err != nil || ident.Subject != "user-1" {
			t.Fatalf("sign-in = %+v, %v", ident, err)
		}
		idp.mu.Lock()
		defer idp.mu.Unlock()
		if idp.deviceForm.Get("client_secret") != "" || idp.devicePolls != 2 {
			t.Errorf("secret in the form %v, polls %d", idp.deviceForm.Get("client_secret") != "", idp.devicePolls)
		}
	})
	// A public client (no secret) on a provider that names only
	// client_secret_basic: the polls send the client id in the form and no
	// Authorization header with an empty password (follow-up A8).
	t.Run("public client, client_secret_basic only", func(t *testing.T) {
		t.Parallel()
		svc, idp := newDeviceService(t, func(f *fakeIdP) {
			f.basicOnly = true
			f.ClientSecret = ""
			f.deviceAnswers = []string{"pending", "ok"}
		})
		if _, ident, err := deviceSignIn(t, svc); err != nil || ident.Subject != "user-1" {
			t.Fatalf("sign-in = %+v, %v", ident, err)
		}
		idp.mu.Lock()
		defer idp.mu.Unlock()
		if idp.pollAuthHeader || idp.devicePolls != 2 {
			t.Errorf("Authorization header on a poll %v, polls %d", idp.pollAuthHeader, idp.devicePolls)
		}
	})
	t.Run("ID token verified", func(t *testing.T) {
		t.Parallel()
		svc, _ := newDeviceService(t, func(f *fakeIdP) { f.badIDToken = true })
		_, ident, err := deviceSignIn(t, svc)
		if !errors.Is(err, ErrDeviceUnavailable) || !errors.Is(err, ErrInvalidIDToken) || ident.Subject != "" {
			t.Fatalf("an ID token with a broken signature: %v", err)
		}
	})
}

// TestDeviceSignInAnnounced: a provider announces device login when its
// discovery document names the endpoint; an unknown provider announces none.
func TestDeviceSignInAnnounced(t *testing.T) {
	ctx := context.Background()
	svc, _ := newDeviceService(t, nil)
	if !svc.AnnouncesDeviceLogin(ctx, "default") || svc.AnnouncesDeviceLogin(ctx, "other") {
		t.Error("device login with the endpoint, or of an unknown provider")
	}
	without, _ := newDeviceService(t, func(f *fakeIdP) { f.noDevice = true })
	if without.AnnouncesDeviceLogin(ctx, "default") {
		t.Error("device login without the endpoint")
	}
}

// TestDeviceSignInUserInfo: e-mail claims that only the UserInfo endpoint
// returns are read there with the access token of the same answer; an answer
// about another subject is refused.
func TestDeviceSignInUserInfo(t *testing.T) {
	t.Run("claims only at UserInfo", func(t *testing.T) {
		t.Parallel()
		svc, idp := newDeviceService(t, func(f *fakeIdP) {
			f.claims = map[string]any{"preferred_username": "alice"}
			f.userInfo = map[string]any{"email": "alice@example.com", "email_verified": true}
		})
		_, ident, err := deviceSignIn(t, svc)
		if err != nil {
			t.Fatal(err)
		}
		email, _, reason := CheckRegistrationEmail(ident.Claims, []string{"example.com"})
		if reason != RegistrationAllowed || email != "alice@example.com" || ident.Claims["preferred_username"] != "alice" {
			t.Errorf("claims after UserInfo: %q %q", email, reason)
		}
		idp.mu.Lock()
		defer idp.mu.Unlock()
		if idp.userInfoHits != 1 || idp.userInfoToken != idp.issued[0] {
			t.Errorf("UserInfo asked %d time(s), with the access token of the answer: %v", idp.userInfoHits, idp.userInfoToken == idp.issued[0])
		}
	})
	t.Run("another subject", func(t *testing.T) {
		t.Parallel()
		svc, _ := newDeviceService(t, func(f *fakeIdP) {
			f.userInfo = map[string]any{"email": "mallory@example.com", "email_verified": true}
			f.userInfoSub = "user-2"
		})
		_, ident, err := deviceSignIn(t, svc)
		if !errors.Is(err, ErrUserInfoMismatch) || ident.Subject != "" {
			t.Fatalf("a UserInfo answer about another subject: %v", err)
		}
		if errors.Is(err, ErrDeviceUnavailable) {
			t.Error("the refusal changes the method")
		}
	})
}

// TestDeviceSignInNotAvailable: every failure of the device method is the one
// error that sends the caller to the Hub sign-in page (Q6).
func TestDeviceSignInNotAvailable(t *testing.T) {
	for name, mod := range map[string]func(f *fakeIdP){
		"no endpoint":                 func(f *fakeIdP) { f.noDevice = true },
		"endpoint not https":          func(f *fakeIdP) { f.deviceURL = "http://idp.example/device" },
		"request refused":             func(f *fakeIdP) { f.deviceRefuse = true },
		"error while polling":         func(f *fakeIdP) { f.deviceAnswers = []string{"pending", "error"} },
		"sign-in code expired unused": func(f *fakeIdP) { f.deviceAnswers = []string{"expired_token"} },
		"no ID token":                 func(f *fakeIdP) { f.omitIDToken = true },
		"address too long":            func(f *fakeIdP) { f.devicePad = "?pad=" + strings.Repeat("a", proto.MaxRegisterAddress) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			svc, _ := newDeviceService(t, mod)
			_, _, err := deviceSignIn(t, svc)
			if !errors.Is(err, ErrDeviceUnavailable) || errors.Is(err, ErrDeviceRefused) {
				t.Fatalf("err = %v, want device login not available", err)
			}
			if strings.Contains(err.Error(), "details about") {
				t.Errorf("the error carries the provider's description: %v", err)
			}
		})
	}
}

// TestDeviceSignInLongCompleteAddress: a complete address that the Worker
// cannot show is dropped; the address and the sign-in code remain.
func TestDeviceSignInLongCompleteAddress(t *testing.T) {
	svc, idp := newDeviceService(t, func(f *fakeIdP) { f.deviceCompletePad = "&pad=" + strings.Repeat("a", proto.MaxRegisterAddress) })
	d, err := svc.StartDeviceSignIn(context.Background(), "default")
	if err != nil {
		t.Fatal(err)
	}
	if d.VerificationURI != idp.Issuer()+"/activate" || d.VerificationURIComplete != "" || d.UserCode != fakeUserCode {
		t.Errorf("sign-in to show = %q %q %q", d.VerificationURI, d.VerificationURIComplete, d.UserCode)
	}
}

// TestDeviceSignInRefused: the person's refusal at the provider is told as
// such and does not change the method.
func TestDeviceSignInRefused(t *testing.T) {
	svc, _ := newDeviceService(t, func(f *fakeIdP) { f.deviceAnswers = []string{"pending", "access_denied"} })
	_, _, err := deviceSignIn(t, svc)
	if !errors.Is(err, ErrDeviceRefused) || errors.Is(err, ErrDeviceUnavailable) {
		t.Fatalf("err = %v, want refused", err)
	}
}
