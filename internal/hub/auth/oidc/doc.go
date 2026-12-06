// Package oidc implements OIDC login with role rules (AD-10, Story 6.2). It is
// the only package that imports go-oidc and oauth2 (AD-1).
//
// Owner: Story 6.2.
//
// The package is split into small parts with ports between them:
//
//   - provider.go: the [Config] of a provider, discovery, the HTTP client
//     (deadline, private CA file, the explicit insecure flag), the
//     authorization-code URL with PKCE (S256), state and nonce, the code
//     exchange and the verification of the ID token.
//   - roles.go: [Rules], the claim-to-role evaluation. It reads only the
//     configured claim; a missing or empty claim, or no matching value, yields
//     no roles, and no roles means no access.
//   - login.go: the [Service] with the two HTTP endpoints. The callback turns a
//     verified identity, (issuer, subject), into an account and its source-idp
//     roles in one transaction, then into a browser session. That decision
//     (role rules, account link, roles) is one function, which the sign-in of
//     a command line applies as well; a refusal is a [SignInRefusal].
//   - reauth.go: the re-authentication of a signed-in session (max_age=0,
//     prompt=login, a fresh auth_time and the same subject), which raises the
//     session for the Hub identity operations; with the purpose reveal it is
//     made for one invitation instead, raises nothing and shows that
//     invitation's code through the [InvitationRevealer] (invitation_reveal).
//   - devicegrant.go: the device sign-in of a Worker registration (epic E2):
//     the OAuth 2.0 Device Authorization Grant (RFC 8628), run by the Hub with
//     its existing client. [Service.StartDeviceSignIn] returns the address and
//     the sign-in code that the machine shows and keeps the device code;
//     [Service.AwaitDeviceSignIn] polls, verifies the ID token and returns the
//     identity, and drops the tokens. [ErrDeviceUnavailable] tells the caller
//     to use the Hub sign-in page instead.
//   - clilogin.go: the device sign-in of a command line (`minion login`,
//     epic E8): [Service.StartDeviceLogin] and [Service.AwaitDeviceLogin] run
//     the device sign-in with the scopes of the browser login and apply the
//     sign-in decision of the browser login to its identity.
//   - claims.go: the e-mail claims of a registration, from the ID token or,
//     when it lacks them, from the provider's UserInfo answer for the same
//     subject.
//   - registerpage.go: the sign-in of a Worker registration on the Hub page,
//     the fallback of the device sign-in: the purpose register of the sign-in
//     endpoints ([RegisterStartPath]). Its callback checks the e-mail claims
//     against the provider's registration domains and files the request
//     through the [RegistrationPage] port, or tells the machine the refusal;
//     it makes no session.
//   - preregister.go: the sign-in of a pre-registration (epic E3), the
//     purpose preregister, started from the page /register. Its callback
//     checks the e-mail claims in the same way, files a request that waits
//     for its machine through the [PreRegistration] port and shows the
//     invitation code linked to it once, with the command; it makes no
//     session.
//
// Persistence is the store's: [Store] and [ConfigSource] are the ports, and the
// tests run the whole flow against an in-process fake issuer over TLS with a
// private CA.
//
// Every network call has a deadline (10 s by default). A failure ends the
// sign-in with an English error page and changes no roles. Secrets (the client
// secret, the refresh token) are redacted in logs; the refresh token is stored
// encrypted.
package oidc
