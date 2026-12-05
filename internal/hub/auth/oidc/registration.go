package oidc

// RegistrationReason says why the e-mail claims of a sign-in do not allow it
// to register a Worker, or [RegistrationAllowed] when they do.
type RegistrationReason string

// The reasons of [CheckRegistrationEmail]. They are checked in this order.
const (
	// RegistrationAllowed: the IdP verified the address and its domain is on
	// the provider's list.
	RegistrationAllowed RegistrationReason = "allowed"
	// RegistrationEmailUnverified: the IdP did not say email_verified=true.
	RegistrationEmailUnverified RegistrationReason = "email_unverified"
	// RegistrationDomainNotAllowed: the claim holds no usable address, or its
	// domain is not on the provider's list of domains allowed to register
	// Workers. An empty list allows no domain.
	RegistrationDomainNotAllowed RegistrationReason = "domain_not_allowed"
)

// CheckRegistrationEmail is the domain check of a Worker registration (epic
// E2, D3), for the device sign-in and for the Hub page. It applies the checks
// of the e-mail link to the provider's list of domains allowed to register
// Workers: the IdP verified the address (email_verified is the JSON boolean
// true) and its domain is on the list; entries match the whole domain, lower
// case. The claims are those of the ID token, or of the provider's UserInfo
// answer when the ID token does not hold them. It returns the lower-case
// address and its domain, which become the identity of the request, or the
// reason of the refusal.
func CheckRegistrationEmail(claims map[string]any, domains []string) (email, domain string, reason RegistrationReason) {
	email, domain, ok := ParseEmailClaim(claims)
	switch {
	case !emailVerified(claims):
		return "", "", RegistrationEmailUnverified
	case !ok || !domainAllowed(domains, domain):
		return "", "", RegistrationDomainNotAllowed
	}
	return email, domain, RegistrationAllowed
}
