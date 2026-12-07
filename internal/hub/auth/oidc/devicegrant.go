package oidc

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/patrick-1984/ai-minion/internal/logx"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The device sign-in of a Worker registration (epic E2, D1, Q5): the OAuth 2.0
// Device Authorization Grant (RFC 8628), run by the Hub with its existing
// client of the provider. The Hub asks the provider for a device code and a
// sign-in code, the machine only shows the address and the sign-in code, and
// the Hub polls the token endpoint itself. The machine never talks to the
// provider and never holds a token. The order of the steps follows NetBird's
// device flow; the HTTP exchange is golang.org/x/oauth2's.

// deviceScopes are the scopes of a device sign-in: a registration needs the
// subject and the e-mail claims (flow 4.2, step 5).
var deviceScopes = []string{gooidc.ScopeOpenID, "email"}

// defaultDeviceInterval is the polling interval when the provider names none
// (RFC 8628, section 3.2).
const defaultDeviceInterval = 5 * time.Second

// Errors of the device sign-in, matched with [errors.Is].
var (
	// ErrDeviceUnavailable is "device login not available": the provider
	// announces no device authorization endpoint (or one that is not https),
	// refused or failed the device request or did not answer it within its
	// deadline, its answer named no https address to show, the sign-in code
	// expired before anybody signed in with it,
	// the polling ended with any other error than the person's refusal, or
	// the token answer held no ID token that verifies. The caller uses the
	// Hub sign-in page instead (Q6).
	ErrDeviceUnavailable = errors.New("oidc: device login is not available")
	// ErrDeviceRefused is returned when the person refused the sign-in at the
	// provider (access_denied). It is about the person: the method does not
	// change.
	ErrDeviceRefused = errors.New("oidc: the sign-in was refused at the identity provider")
)

// DeviceSignIn is a started device sign-in. Its exported fields are what the
// machine shows. The device code stays in the Hub: it is sent only to the
// provider's token endpoint and is never part of an output.
type DeviceSignIn struct {
	// VerificationURI is the address where the person enters the sign-in
	// code.
	VerificationURI string
	// VerificationURIComplete is the address with the sign-in code in it,
	// or "" when the provider sent none.
	VerificationURIComplete string
	// UserCode is the sign-in code the person enters.
	UserCode string
	// Expiry is when the device code and the sign-in code expire.
	Expiry time.Time
	// Interval is the polling interval the provider asked for.
	Interval time.Duration

	// poll is behind a pointer, so that fmt prints only its address.
	poll *devicePoll
}

// devicePoll is what the Hub keeps to poll for a [DeviceSignIn]: the device
// code and the PKCE verifier of the attempt, and the scopes it asked for.
type devicePoll struct {
	provider   *Provider
	deviceCode logx.Secret
	verifier   logx.Secret
	scopes     []string
}

// StartDeviceSignIn sends the device authorization request to the enabled
// provider with the given id, with the Hub's client and under the provider's
// deadline (10 s by default), and returns the sign-in to show. A failure that
// makes the device method unusable for this sign-in wraps
// [ErrDeviceUnavailable]; an unknown or disabled provider is another error.
func (s *Service) StartDeviceSignIn(ctx context.Context, providerID string) (*DeviceSignIn, error) {
	cfg, err := s.find(ctx, providerID)
	if err != nil {
		return nil, err
	}
	p, err := s.provider(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDeviceUnavailable, err)
	}
	return p.startDeviceSignIn(ctx, deviceScopes)
}

// AnnouncesDeviceLogin reports whether the enabled provider with the given
// id announces device login: its discovery document names an https device
// authorization endpoint. An unknown, disabled or unreachable provider
// announces none.
func (s *Service) AnnouncesDeviceLogin(ctx context.Context, providerID string) bool {
	cfg, err := s.find(ctx, providerID)
	if err != nil {
		return false
	}
	p, err := s.provider(ctx, cfg)
	return err == nil && p.deviceAuthURL != ""
}

// Config returns the configuration of the provider that started d: the one
// that verifies its identity.
func (d *DeviceSignIn) Config() Config {
	if d == nil || d.poll == nil || d.poll.provider == nil {
		return Config{}
	}
	return d.poll.provider.cfg
}

// AwaitDeviceSignIn polls the provider that started d by the rules of RFC
// 8628 (authorization_pending: wait; slow_down: a longer interval) until the
// person signed in, refused, or the sign-in code expired. It verifies the ID
// token of the answer (signature, issuer, audience, expiry; the device grant
// has no nonce) and returns the identity it names, with the e-mail claims of
// the provider's UserInfo answer when the ID token lacks them (claims.go). The
// tokens of the answer are dropped.
//
// The errors are [ErrDeviceRefused], [ErrDeviceUnavailable] (wrapped), an
// error of the UserInfo request ([ErrUserInfoMismatch] among them), or the
// error of ctx when the caller gave up.
func (s *Service) AwaitDeviceSignIn(ctx context.Context, d *DeviceSignIn) (Identity, error) {
	if d == nil || d.poll == nil {
		return Identity{}, errors.New("oidc: no device sign-in was started")
	}
	return d.poll.provider.awaitDeviceSignIn(ctx, d)
}

// deviceOAuth is the client configuration of the device grant with the
// scopes of the attempt. The client authenticates with its secret in the
// form, or in the Authorization header when the provider names only
// client_secret_basic (p.basicAuth); a fixed style keeps every poll at one
// request, where the detection of the style would send each pending poll
// twice. A public client (no secret) sends only its client id in the form,
// never an Authorization header with an empty password.
func (p *Provider) deviceOAuth(scopes []string) *oauth2.Config {
	c := p.oauth("")
	c.Scopes = scopes
	c.Endpoint.DeviceAuthURL = p.deviceAuthURL
	c.Endpoint.AuthStyle = oauth2.AuthStyleInParams
	if p.basicAuth && p.cfg.ClientSecret.Reveal() != "" {
		c.Endpoint.AuthStyle = oauth2.AuthStyleInHeader
	}
	return c
}

// deviceClient is the HTTP client of the device request. oauth2 sends only
// the form there, so with p.basicAuth this client adds the client id and
// secret as the Authorization header (RFC 6749, section 2.3.1).
func (p *Provider) deviceClient() *http.Client {
	secret := p.cfg.ClientSecret.Reveal()
	if !p.basicAuth || secret == "" {
		return p.client
	}
	c := *p.client
	base := c.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	c.Transport = basicAuthTransport{base: base, id: url.QueryEscape(p.cfg.ClientID), secret: url.QueryEscape(secret)}
	return &c
}

// basicAuthTransport adds HTTP Basic authentication to each request.
type basicAuthTransport struct {
	base       http.RoundTripper
	id, secret string
}

func (t basicAuthTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.SetBasicAuth(t.id, t.secret)
	return t.base.RoundTrip(r)
}

func (p *Provider) startDeviceSignIn(ctx context.Context, scopes []string) (*DeviceSignIn, error) {
	if p.deviceAuthURL == "" {
		return nil, fmt.Errorf("%w: the provider announces no https device authorization endpoint", ErrDeviceUnavailable)
	}
	ctx, cancel := context.WithTimeout(gooidc.ClientContext(ctx, p.deviceClient()), p.cfg.timeout())
	defer cancel()
	// The attempt carries a PKCE challenge (S256), as the browser login does:
	// a provider that requires PKCE for the Hub's client (Keycloak with
	// pkce.code.challenge.method) requires it on the device request too, and
	// one that does not ignores it.
	verifier := oauth2.GenerateVerifier()
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}
	if secret := p.cfg.ClientSecret.Reveal(); secret != "" && !p.basicAuth {
		opts = append(opts, oauth2.SetAuthURLParam("client_secret", secret))
	}
	da, err := p.deviceOAuth(scopes).DeviceAuth(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("%w: the device request failed: %w", ErrDeviceUnavailable, sanitizeEndpointError(err, "device authorization endpoint"))
	}
	if da.DeviceCode == "" || da.UserCode == "" || da.VerificationURI == "" || da.Expiry.IsZero() {
		return nil, fmt.Errorf("%w: the device answer lacks a device code, sign-in code, address or expiry", ErrDeviceUnavailable)
	}
	// The machine shows these addresses and may open them in a browser: an
	// https URL with a host (http only with the insecure flag, as for the
	// issuer), never one with credentials in it. An address that is not
	// usable leaves the device sign-in; a complete address that is not is
	// dropped.
	if !p.browserURL(da.VerificationURI) {
		return nil, fmt.Errorf("%w: the device answer's address is not an https URL with a host", ErrDeviceUnavailable)
	}
	if da.VerificationURIComplete != "" && !p.browserURL(da.VerificationURIComplete) {
		da.VerificationURIComplete = ""
	}
	interval := defaultDeviceInterval
	if da.Interval > 0 && da.Interval <= math.MaxInt64/int64(time.Second) {
		interval = time.Duration(da.Interval) * time.Second
	}
	return &DeviceSignIn{
		VerificationURI:         da.VerificationURI,
		VerificationURIComplete: da.VerificationURIComplete,
		UserCode:                da.UserCode,
		Expiry:                  da.Expiry,
		Interval:                interval,
		poll: &devicePoll{provider: p, deviceCode: logx.Secret(da.DeviceCode), verifier: logx.Secret(verifier),
			scopes: scopes},
	}, nil
}

// browserURL reports whether raw is an address of the provider that a person
// may open: https (or http with the insecure flag), a host, no credentials,
// and one that the Worker shows as it is (one line, not longer than
// proto.MaxRegisterAddress).
func (p *Provider) browserURL(raw string) bool {
	if proto.SafeText(raw, proto.MaxRegisterAddress) != raw {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != "" && u.User == nil &&
		(u.Scheme == "https" || (u.Scheme == "http" && p.cfg.InsecureSkipVerify))
}

func (p *Provider) awaitDeviceSignIn(ctx context.Context, d *DeviceSignIn) (Identity, error) {
	tok, ident, err := p.pollDevice(ctx, d)
	if err != nil {
		return Identity{}, err
	}
	return p.withEmailClaims(ctx, ident, logx.Secret(tok.AccessToken))
}

// pollDevice polls the token endpoint for d by the rules of RFC 8628 and
// returns the token answer with the identity of its verified ID token, or
// the errors of [Service.AwaitDeviceSignIn].
func (p *Provider) pollDevice(ctx context.Context, d *DeviceSignIn) (*oauth2.Token, Identity, error) {
	da := &oauth2.DeviceAuthResponse{
		DeviceCode: d.poll.deviceCode.Reveal(),
		Expiry:     d.Expiry,
		Interval:   int64(d.Interval / time.Second),
	}
	// oauth2 polls until the expiry of the sign-in code; each request has
	// the provider's deadline (the HTTP client's).
	tok, err := p.deviceOAuth(d.poll.scopes).DeviceAccessToken(gooidc.ClientContext(ctx, p.client), da,
		oauth2.VerifierOption(d.poll.verifier.Reveal()))
	if err != nil {
		if ctx.Err() != nil {
			return nil, Identity{}, ctx.Err()
		}
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.ErrorCode == "access_denied" {
			return nil, Identity{}, ErrDeviceRefused
		}
		if errors.Is(err, context.DeadlineExceeded) && !time.Now().Before(d.Expiry) {
			return nil, Identity{}, fmt.Errorf("%w: the sign-in code expired before anybody signed in with it", ErrDeviceUnavailable)
		}
		return nil, Identity{}, fmt.Errorf("%w: polling failed: %w", ErrDeviceUnavailable, sanitizeExchangeError(err))
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return nil, Identity{}, fmt.Errorf("%w: %w", ErrDeviceUnavailable, ErrNoIDToken)
	}
	ident, err := p.verifyIDToken(ctx, raw, false, "")
	if err != nil {
		return nil, Identity{}, fmt.Errorf("%w: %w", ErrDeviceUnavailable, err)
	}
	return tok, ident, nil
}
