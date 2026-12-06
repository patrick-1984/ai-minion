package oidc

import "testing"

// TestRegistrationStoreDomainCheck: a sign-in may register a Worker only with
// an address the IdP verified, in a domain on the provider's list; an empty
// list allows nothing.
func TestRegistrationStoreDomainCheck(t *testing.T) {
	list := []string{"example.com", "corp.example"}
	for name, c := range map[string]struct {
		claims  map[string]any
		domains []string
		email   string
		reason  RegistrationReason
	}{
		"allowed": {map[string]any{"email": "Alice@Example.COM", "email_verified": true}, list, "alice@example.com", RegistrationAllowed},
		"second domain": {map[string]any{"email": "bob@corp.example", "email_verified": true}, list, "bob@corp.example",
			RegistrationAllowed},
		"not verified":       {map[string]any{"email": "alice@example.com", "email_verified": false}, list, "", RegistrationEmailUnverified},
		"verified as string": {map[string]any{"email": "alice@example.com", "email_verified": "true"}, list, "", RegistrationEmailUnverified},
		"no verified claim":  {map[string]any{"email": "alice@example.com"}, list, "", RegistrationEmailUnverified},
		"other domain":       {map[string]any{"email": "alice@example.org", "email_verified": true}, list, "", RegistrationDomainNotAllowed},
		"subdomain":          {map[string]any{"email": "alice@sub.example.com", "email_verified": true}, list, "", RegistrationDomainNotAllowed},
		"empty list":         {map[string]any{"email": "alice@example.com", "email_verified": true}, nil, "", RegistrationDomainNotAllowed},
		"no address":         {map[string]any{"email_verified": true}, list, "", RegistrationDomainNotAllowed},
		"two at signs":       {map[string]any{"email": "a@b@example.com", "email_verified": true}, list, "", RegistrationDomainNotAllowed},
	} {
		email, domain, reason := CheckRegistrationEmail(c.claims, c.domains)
		if email != c.email || reason != c.reason {
			t.Errorf("%s: %q %q %q, want %q %q", name, email, domain, reason, c.email, c.reason)
		}
		if reason == RegistrationAllowed && domain == "" {
			t.Errorf("%s: no domain", name)
		}
	}
}
