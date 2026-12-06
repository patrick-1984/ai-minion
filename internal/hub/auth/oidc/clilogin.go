package oidc

import (
	"context"
	"errors"
	"fmt"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/logx"
)

// The device sign-in of a command line (epic E8, H36; Q5): `minion login`
// signs a person in with the device sign-in that the Hub runs for a Worker
// registration, and the Hub applies to the identity the sign-in decision of
// its browser login ([Service.decide]). The command line only shows the
// address and the sign-in code; it never talks to the provider and never
// holds a token. The e-mail domains of Worker registration play no part.

// StartDeviceLogin starts the device sign-in of a command line at the
// enabled provider with the given id: the device sign-in of
// [Service.StartDeviceSignIn], with the scopes of the provider's browser
// login, so that the ID token carries the claims of its role rules and the
// provider issues the refresh token that an admin role needs. Its errors are
// those of [Service.StartDeviceSignIn].
func (s *Service) StartDeviceLogin(ctx context.Context, providerID string) (*DeviceSignIn, error) {
	cfg, err := s.find(ctx, providerID)
	if err != nil {
		return nil, err
	}
	p, err := s.provider(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDeviceUnavailable, err)
	}
	return p.startDeviceSignIn(ctx, p.cfg.scopes())
}

// AwaitDeviceLogin waits for the device sign-in d of a command line, as
// [Service.AwaitDeviceSignIn] does (the e-mail claims from the ID token, or
// from UserInfo for the same subject), and applies to that identity the
// Hub's sign-in decision of the browser login, with the refresh token of the
// same answer; the other tokens are dropped. The provider must still be
// enabled with the settings that verified the identity (issuer, client,
// trust), and its current role rules decide.
//
// It returns the account that may sign in, or the refusal of the decision.
// The errors are [ErrDeviceRefused], [ErrDeviceUnavailable] (wrapped; also
// for a provider that was turned off or changed during the sign-in), a
// failing step of the decision, or the error of ctx.
func (s *Service) AwaitDeviceLogin(ctx context.Context, d *DeviceSignIn) (store.UserRow, *SignInRefusal, error) {
	if d == nil || d.poll == nil {
		return store.UserRow{}, nil, errors.New("oidc: no device sign-in was started")
	}
	used, p := d.Config(), d.poll.provider
	tok, ident, err := p.pollDevice(ctx, d)
	if err != nil {
		return store.UserRow{}, nil, err
	}
	cfg, err := s.find(ctx, used.ID)
	if err != nil || cfg.fingerprint() != used.fingerprint() {
		return store.UserRow{}, nil, fmt.Errorf("%w: the provider was turned off or changed during the sign-in", ErrDeviceUnavailable)
	}
	if ident, err = p.withEmailClaims(ctx, ident, logx.Secret(tok.AccessToken)); err != nil {
		s.record(ctx, anonymousActor, "oidc:"+cfg.ID, OutcomeFailed)
		return store.UserRow{}, nil, err
	}
	user, refused, err := s.decide(ctx, cfg, ident, tok.RefreshToken)
	if err != nil {
		s.record(ctx, anonymousActor, "oidc:"+cfg.ID, OutcomeFailed)
		return store.UserRow{}, nil, err
	}
	return user, refused, nil
}
