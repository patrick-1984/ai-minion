package local

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
)

// TestInvitationOpsCheckSessionPassword covers the password check of
// invitation_reveal: the password of the session's own user is checked with
// the login's limits, and the session is never raised by it.
func TestInvitationOpsCheckSessionPassword(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	is := f.sessionWith(session.Auth{At: f.clock.Now().Add(-time.Hour), Method: session.AuthMethodLocal})
	sess, err := f.mgr.Resolve(ctx, is.Token)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.auth.CheckSessionPassword(ctx, sess, alicePassword, ip1); err != nil {
		t.Fatalf("right password: %v", err)
	}
	// auth_at is neither read nor written.
	after, _ := f.mgr.Resolve(ctx, is.Token)
	if after.Fresh(f.clock.Now()) || !after.AuthAt.Equal(sess.AuthAt) {
		t.Errorf("the check raised the session: %+v", after)
	}
	// A fresh session proves nothing without the password.
	fresh := f.sessionWith(session.Auth{At: f.clock.Now(), Method: session.AuthMethodLocal})
	fs, _ := f.mgr.Resolve(ctx, fresh.Token)
	if err := f.auth.CheckSessionPassword(ctx, fs, "", ip1); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("fresh session without a password: %v", err)
	}
	if err := f.auth.CheckSessionPassword(ctx, sess, "nope", ip1); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("wrong password: %v", err)
	}
	// A session that signed in through an identity provider, or that acts as
	// another user, cannot prove a password.
	idp := f.sessionWith(session.Auth{At: f.clock.Now(), Method: "oidc:default"})
	is2, _ := f.mgr.Resolve(ctx, idp.Token)
	if err := f.auth.CheckSessionPassword(ctx, is2, alicePassword, ip1); !errors.Is(err, ErrReauthUnavailable) {
		t.Errorf("OIDC session: %v", err)
	}
	actAs := *sess
	actAs.ActAs = &session.ActAs{TargetID: "u-bob"}
	if err := f.auth.CheckSessionPassword(ctx, &actAs, alicePassword, ip1); !errors.Is(err, ErrReauthUnavailable) {
		t.Errorf("act-as session: %v", err)
	}
	if err := f.auth.CheckSessionPassword(ctx, nil, alicePassword, ip1); !errors.Is(err, ErrReauthUnavailable) {
		t.Errorf("no session: %v", err)
	}
	// The password is never audited.
	f.audit.mu.Lock()
	for _, ev := range f.audit.events {
		if strings.Contains(ev.Target+ev.Detail+ev.Outcome, alicePassword) || strings.Contains(ev.Target+ev.Detail, "nope") {
			t.Errorf("event with the password: %+v", ev)
		}
	}
	f.audit.mu.Unlock()
	// Wrong passwords share the login back-off.
	var limited *RateLimitedError
	for i := 0; i < 30 && !errors.As(err, &limited); i++ {
		err = f.auth.CheckSessionPassword(ctx, sess, "wrong", ip1)
	}
	if !errors.As(err, &limited) {
		t.Fatal("repeated wrong passwords were never rate limited")
	}
	if err := f.auth.CheckSessionPassword(ctx, sess, alicePassword, ip1); !errors.As(err, &limited) {
		t.Errorf("the right password during the back-off: %v", err)
	}
}
