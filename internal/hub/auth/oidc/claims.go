package oidc

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/patrick-1984/ai-minion/internal/logx"
)

// The e-mail claims of a Worker registration (epic E2): email and
// email_verified, which [CheckRegistrationEmail] checks against the
// provider's list of domains allowed to register Workers.
const (
	claimEmail         = "email"
	claimEmailVerified = "email_verified"
)

// ErrUserInfoMismatch is returned when the provider's UserInfo answer names
// another subject than the verified ID token: its claims are not about the
// person who signed in (OpenID Connect Core 1.0, section 5.3.2).
var ErrUserInfoMismatch = errors.New("oidc: the UserInfo answer names another subject than the ID token")

// withEmailClaims returns ident with the e-mail claims of a registration. When
// the ID token holds both email and email_verified they are used as they are.
// Otherwise the two are read from the provider's UserInfo endpoint with
// accessToken, the access token of the same token answer (a provider may
// return them only there, OpenID Connect Core 1.0, section 5.4): the answer
// must name the subject of the ID token, and its two claims replace those of
// the ID token. A provider that announces no UserInfo endpoint leaves the
// claims as the ID token has them, and the registration check refuses what is
// missing. The Hub reads UserInfo for registration only (the device sign-in
// and the Hub page); the access token is used for this one request and
// dropped.
func (p *Provider) withEmailClaims(ctx context.Context, ident Identity, accessToken logx.Secret) (Identity, error) {
	_, hasEmail := ident.Claims[claimEmail]
	_, hasVerified := ident.Claims[claimEmailVerified]
	if hasEmail && hasVerified {
		return ident, nil
	}
	endpoint := p.op.UserInfoEndpoint()
	if endpoint == "" {
		return ident, nil
	}
	if !p.cfg.InsecureSkipVerify && !isHTTPS(endpoint) {
		// The request carries the access token, like the token endpoint
		// carries the client secret (see checkEndpoints).
		return Identity{}, errors.New("oidc: the UserInfo endpoint is not an https URL")
	}
	ctx, cancel := context.WithTimeout(gooidc.ClientContext(ctx, p.client), p.cfg.timeout())
	defer cancel()
	info, err := p.op.UserInfo(ctx, oauth2.StaticTokenSource(&oauth2.Token{AccessToken: accessToken.Reveal(), TokenType: "Bearer"}))
	if err != nil {
		return Identity{}, fmt.Errorf("oidc: the UserInfo request failed: %w", sanitizeUserInfoError(err))
	}
	if info.Subject == "" || info.Subject != ident.Subject {
		return Identity{}, ErrUserInfoMismatch
	}
	answer := map[string]any{}
	if err := info.Claims(&answer); err != nil {
		return Identity{}, errors.New("oidc: the UserInfo answer is not a claims object")
	}
	claims := maps.Clone(ident.Claims)
	if claims == nil {
		claims = map[string]any{}
	}
	for _, name := range []string{claimEmail, claimEmailVerified} {
		delete(claims, name)
		if v, ok := answer[name]; ok {
			claims[name] = v
		}
	}
	ident.Claims = claims
	return ident, nil
}

// sanitizeUserInfoError keeps a transport error and replaces every other one:
// go-oidc puts the body of a refused or unreadable answer into its error, and
// the body may hold details about the person.
func sanitizeUserInfoError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return err
	}
	return errors.New("the UserInfo endpoint gave no usable answer")
}
