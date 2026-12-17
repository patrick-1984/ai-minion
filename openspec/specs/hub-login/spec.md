# Hub sign-in and sessions Specification

## Purpose

The Hub authenticates local browser users and exposes a polled sign-in for command-line clients. The browser session governs current user access, request CSRF and freshness.

## Requirements

### Requirement: Seed the initial local administrator once

An uninitialised Hub SHALL create at most one local bootstrap administrator under configured seeding. An automatically generated password SHALL require replacement, and an existing seed marker SHALL prevent repeated seeding.

#### Scenario: Generate a one-time bootstrap password

- **WHEN** local seeding is enabled on a fresh Hub and no password was configured
- **THEN** the Hub creates an administrator that must change its generated password and keeps the password out of the audit row.

[Source](../../../internal/hub/auth/local/seed.go) · [TestSeedWithoutPasswordGeneratesOneAndFlagsMustChange](../../../internal/hub/auth/local/seed_test.go)

<!-- transition {"id":"hub-login.seed","from":"hub-login.unseeded","to":"hub-login.anonymous","actor":"hub","event":"seed-admin","outcome":"seeded","entry":true,"expect":{"adminCreated":true,"mustChangePassword":true,"passwordInAudit":false},"source":["code:internal/hub/auth/local/seed.go"],"paths":["internal/hub/store/users.go"],"test":"internal/hub/auth/local/seed_test.go::TestSeedWithoutPasswordGeneratesOneAndFlagsMustChange","via":["test"],"logs":["initial-admin-generated-password@hub-log"]} -->

#### Scenario: Restart never resets bootstrap credentials

- **WHEN** a Hub already marked seeded starts again with a different configured password
- **THEN** the existing account and its password are preserved and no second seed event is recorded.

[Source](../../../internal/hub/auth/local/seed.go) · [TestSeedRunsOnceAndNeverResetsAPassword](../../../internal/hub/auth/local/seed_test.go)

<!-- transition {"id":"hub-login.already-seeded","from":"hub-login.anonymous","to":"hub-login.anonymous","actor":"hub","event":"seed-admin","outcome":"unchanged","entry":true,"stay":"This Hub keeps accepting sign-in with its existing accounts.","expect":{"additionalUsers":0,"additionalAuditRows":0,"accountUnchanged":true},"source":["code:internal/hub/auth/local/seed.go"],"paths":["internal/hub/store/users.go"],"test":"internal/hub/auth/local/seed_test.go::TestSeedRunsOnceAndNeverResetsAPassword","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Issue a local session only after authenticated and audited sign-in

The Hub SHALL accept local account identifiers and valid passwords under its address and account limits. It SHALL issue an HTTP-only session cookie and a matching CSRF proof after success, store the token hash and apply the current account and credential state.

#### Scenario: Successful local sign-in creates a bound session

- **WHEN** a user submits the correct local account identifier and password
- **THEN** the Hub returns user state and a CSRF proof bound to the session cookie. The cookie value is absent from both the response body and the stored row.

[Source](../../../internal/hub/auth/local/login.go) · [TestLoginIssuesCookieAndCSRFToken](../../../internal/hub/auth/local/login_test.go)

<!-- transition {"id":"hub-login.local-sign-in","from":"hub-login.anonymous","to":"hub.signed-in","actor":"browser-user","event":"password-sign-in","outcome":"signed-in","requires":["signed-in","wrong-password","rate-limited","audit-unavailable","foreign-origin"],"expect":{"status":200,"httpOnly":true,"csrfBound":true,"plaintextStored":false,"cacheControl":"no-store"},"source":["code:internal/hub/auth/local/login.go","http:POST /auth/login","hub:auth"],"paths":["internal/hub/auth/session/session.go"],"test":"internal/hub/auth/local/login_test.go::TestLoginIssuesCookieAndCSRFToken","via":["test"],"logs":["login@audit"],"guard":"eligible local credential with no outstanding password change"} -->

#### Scenario: Inactive account looks like invalid credentials

- **WHEN** a user submits credentials of an inactive local account
- **THEN** the Hub returns the same authentication failure used for an incorrect password.

[Source](../../../internal/hub/auth/local/login.go) · [TestAuthenticateInactiveAccountLooksLikeAWrongPassword](../../../internal/hub/auth/local/login_test.go)

<!-- transition {"id":"hub-login.incorrect-password","from":"hub-login.anonymous","to":"hub-login.anonymous","actor":"browser-user","event":"password-sign-in","outcome":"wrong-password","stay":"A different credential may be tried subject to the rate limit.","expect":{"authenticated":false,"sameErrorAsWrongPassword":true},"source":["code:internal/hub/auth/local/login.go"],"paths":["internal/hub/store/users.go"],"test":"internal/hub/auth/local/login_test.go::TestAuthenticateInactiveAccountLooksLikeAWrongPassword","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Repeated failures trigger a retry delay

- **WHEN** the client exhausts the local authentication attempt budget
- **THEN** the Hub returns rate_limited with the applicable retry indication.

[Source](../../../internal/hub/auth/local/login.go) · [TestLoginRateLimitedResponse](../../../internal/hub/auth/local/login_test.go)

<!-- transition {"id":"hub-login.login-backoff","from":"hub-login.anonymous","to":"hub-login.anonymous","actor":"browser-user","event":"password-sign-in","outcome":"rate-limited","stay":"The client can retry after the reported delay.","expect":{"status":429,"code":"rate_limited","retryAfterPresent":true},"source":["code:internal/hub/auth/local/login.go"],"test":"internal/hub/auth/local/login_test.go::TestLoginRateLimitedResponse","via":["test"],"logs":["login@audit"]} -->

#### Scenario: Failed success audit rolls back the issued session

- **WHEN** the password verifies and the audit sink rejects the attempted login registration
- **THEN** the request returns internal and no session row or cookie survives.

[Source](../../../internal/hub/auth/local/login.go) · [TestLoginFailsWhenTheSuccessCannotBeAudited](../../../internal/hub/auth/local/login_test.go)

<!-- transition {"id":"hub-login.login-audit-failure","from":"hub-login.anonymous","to":"hub-login.anonymous","actor":"browser-user","event":"password-sign-in","outcome":"audit-unavailable","stay":"Sign-in can be retried after the audit path recovers.","expect":{"status":500,"cookieIssued":false,"sessionRows":0},"source":["code:internal/hub/auth/local/login.go"],"paths":["internal/hub/auth/session/session.go"],"test":"internal/hub/auth/local/login_test.go::TestLoginFailsWhenTheSuccessCannotBeAudited","via":["test"],"logs":[],"noLog":"The injected audit failure yields no committed login row."} -->

#### Scenario: Foreign-origin login cannot plant a session cookie

- **WHEN** a browser submits the local login form from an unrelated origin
- **THEN** the request is forbidden without setting a session cookie.

[Source](../../../internal/hub/auth/local/login.go) · [TestCrossOriginLoginIsForbiddenAndSetsNoCookie](../../../internal/hub/auth/local/login_test.go)

<!-- transition {"id":"hub-login.cross-origin-login","from":"hub-login.anonymous","to":"hub-login.anonymous","actor":"browser-user","event":"password-sign-in","outcome":"foreign-origin","stay":"The Hub login page remains available.","expect":{"status":403,"cookieIssued":false},"source":["code:internal/hub/auth/local/login.go"],"paths":["internal/hub/server/mod_auth.go"],"test":"internal/hub/auth/local/login_test.go::TestCrossOriginLoginIsForbiddenAndSetsNoCookie","via":["test"],"logs":[],"noLog":"The origin guard refuses the request before calling the local authenticator."} -->

#### Scenario: Temporary credential leads to password change

- **WHEN** an account flagged must-change signs in with its temporary password
- **THEN** the Hub directs protected browser navigation to the password change page.

[Source](../../../internal/hub/auth/local/login.go) · [TestMustChangeForcedToPasswordPage](../../../internal/hub/web/web_test.go)

<!-- transition {"id":"hub-login.temporary-password","from":"hub.password-required","to":"hub.password-required","actor":"browser-user","event":"open-protected-page","outcome":"change-required","stay":"The browser may change its own password while the flag remains in force.","expect":{"passwordChangeRequired":true},"source":["code:internal/hub/auth/local/login.go","http:GET /account/password"],"paths":["internal/hub/web/layout.go"],"test":"internal/hub/web/web_test.go::TestMustChangeForcedToPasswordPage","via":["test"],"logs":[],"noLog":"The page gate redirects without applying a password change."} -->

### Requirement: Resolve browser sessions and revoke them safely

A valid browser cookie SHALL resolve against current user state and session lifetimes. Foreground activity SHALL slide the idle deadline up to the absolute cap. Background work SHALL leave activity expiry alone. Non-GET cookie API requests SHALL require session-bound CSRF.

#### Scenario: Foreground activity slides the idle window

- **WHEN** a local session is used with qualifying foreground activity before its idle deadline
- **THEN** the idle deadline moves and the absolute cap remains effective.

[Source](../../../internal/hub/auth/session/session.go) · [TestLocalSessionSlidesWithActivityAndEndsWhenIdle](../../../internal/hub/auth/session/idle_test.go)

<!-- transition {"id":"hub-login.activity","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"foreground-request","outcome":"continued","stay":"The session continues inside its absolute cap.","expect":{"sessionAvailable":true,"idleDeadlineExtended":true},"source":["code:internal/hub/auth/session/session.go"],"paths":["internal/hub/auth/session/middleware.go"],"test":"internal/hub/auth/session/idle_test.go::TestLocalSessionSlidesWithActivityAndEndsWhenIdle","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Activity cannot carry a session past its absolute end

- **WHEN** a local session is resolved at its absolute limit
- **THEN** resolution returns an expired session even if there was recent activity.

[Source](../../../internal/hub/auth/session/session.go) · [TestLocalSessionEndsAtItsAbsoluteEnd](../../../internal/hub/auth/session/idle_test.go)

<!-- transition {"id":"hub-login.absolute-end","from":"hub.signed-in","to":"hub-login.anonymous","actor":"browser-user","event":"foreground-request","outcome":"expired","requires":["continued","expired"],"expect":{"sessionAvailable":false},"source":["code:internal/hub/auth/session/session.go"],"paths":["internal/hub/auth/session/middleware.go"],"test":"internal/hub/auth/session/idle_test.go::TestLocalSessionEndsAtItsAbsoluteEnd","via":["test"],"logs":[],"noLog":"Expiry is detected during resolution without an explicit logout transaction."} -->

#### Scenario: An expired background request receives a quiet response

- **WHEN** a background page request runs after its OIDC session is idle
- **THEN** the Hub answers unauthorized and leaves the current page in place without redirecting.

[Source](../../../internal/hub/auth/session/middleware.go) · [TestIdleSessionGetsTheQuietIdle401](../../../internal/hub/web/web_test.go)

<!-- transition {"id":"hub-login.background-idle","from":"hub.signed-in","to":"hub-login.idle-browser","actor":"browser-user","event":"background-request","outcome":"idle","expect":{"status":401,"redirect":false},"source":["code:internal/hub/auth/session/middleware.go"],"paths":["internal/hub/web/layout.go"],"test":"internal/hub/web/web_test.go::TestIdleSessionGetsTheQuietIdle401","via":["test"],"logs":[],"noLog":"The request gates on idle state without attempting a new login."} -->

#### Scenario: Foreground navigation can renew an expired OIDC session

- **WHEN** a user with an expired OIDC session opens a foreground page and its provider allows silent login
- **THEN** the Hub issues a new session and returns to the same in-Hub page.

[Source](../../../internal/hub/auth/oidc/login.go) · [TestSilentSignInReturnsToTheSamePageWithANewSession](../../../internal/hub/auth/oidc/login_test.go)

<!-- transition {"id":"hub-login.foreground-idle","from":"hub-login.idle-browser","to":"hub.signed-in","actor":"browser-user","event":"navigate","outcome":"renewed","expect":{"newSession":true,"returnsToOriginalPage":true},"source":["code:internal/hub/auth/oidc/login.go"],"paths":["internal/hub/auth/session/middleware.go"],"test":"internal/hub/auth/oidc/login_test.go::TestSilentSignInReturnsToTheSamePageWithANewSession","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Provider refusal leads to the ordinary sign-in page

- **WHEN** silent OIDC login is attempted for foreground navigation and the provider requires interaction
- **THEN** the Hub returns to the sign-in page with the original safe path for a later successful login.

[Source](../../../internal/hub/auth/oidc/login.go) · [TestSilentSignInThatTheIdPRefusesShowsTheSignInPage](../../../internal/hub/auth/oidc/login_test.go)

<!-- transition {"id":"hub-login.foreground-denied","from":"hub-login.idle-browser","to":"hub-login.anonymous","actor":"browser-user","event":"navigate","outcome":"sign-in-needed","requires":["renewed","sign-in-needed"],"expect":{"signedIn":false,"loginPage":true},"source":["code:internal/hub/auth/oidc/login.go"],"paths":["internal/hub/web/layout.go"],"test":"internal/hub/auth/oidc/login_test.go::TestSilentSignInThatTheIdPRefusesShowsTheSignInPage","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Password confirmation raises only the calling session

- **WHEN** a signed-in local user submits the correct password for reauthentication
- **THEN** the calling session becomes fresh and another session of that account stays at its previous freshness.

[Source](../../../internal/hub/auth/local/reauth.go) · [TestReauthWithThePasswordRaisesOnlyThatSession](../../../internal/hub/auth/local/reauth_test.go)

<!-- transition {"id":"hub-login.password-freshness","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"reauthenticate","outcome":"fresh","stay":"The caller can immediately repeat the protected operation.","expect":{"callingSessionFresh":true,"otherSessionFresh":false},"source":["code:internal/hub/auth/local/reauth.go","http:POST /auth/reauth","migration:hub/0022_session_auth"],"paths":["internal/hub/auth/session/session.go"],"test":"internal/hub/auth/local/reauth_test.go::TestReauthWithThePasswordRaisesOnlyThatSession","via":["test"],"logs":[],"noLog":"Successful local confirmation updates freshness without issuing another login session."} -->

#### Scenario: Local confirmation and login share failure budget

- **WHEN** a signed-in user submits repeated incorrect local confirmation passwords
- **THEN** the shared login limit causes the confirmation to return a rate limit and the session stays stale.

[Source](../../../internal/hub/auth/local/reauth.go) · [TestReauthFailuresShareTheLoginBackoff](../../../internal/hub/auth/local/reauth_test.go)

<!-- transition {"id":"hub-login.reauth-backoff","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"reauthenticate","outcome":"rate-limited","stay":"The caller can reauthenticate when its shared limit permits.","requires":["fresh","rate-limited"],"expect":{"status":429,"fresh":false},"source":["code:internal/hub/auth/local/reauth.go"],"paths":["internal/hub/auth/local/login.go"],"test":"internal/hub/auth/local/reauth_test.go::TestReauthFailuresShareTheLoginBackoff","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Logout deletes the server session and clears the browser cookie

- **WHEN** a signed-in user logs out with matching CSRF proof
- **THEN** the server-side token stops resolving and the response clears the cookie.

[Source](../../../internal/hub/auth/local/login.go) · [TestLogoutDeletesTheSessionAndClearsTheCookie](../../../internal/hub/auth/local/login_test.go)

<!-- transition {"id":"hub-login.logout","from":"hub.signed-in","to":"hub-login.anonymous","actor":"browser-user","event":"logout","outcome":"revoked","expect":{"status":200,"sessionRows":0,"cookieCleared":true},"source":["code:internal/hub/auth/local/login.go","http:POST /auth/logout"],"paths":["internal/hub/auth/session/session.go"],"test":"internal/hub/auth/local/login_test.go::TestLogoutDeletesTheSessionAndClearsTheCookie","via":["test"],"logs":["logout@audit"]} -->

#### Scenario: Storage interruption preserves a retriable logout

- **WHEN** logout cannot delete the server-side session
- **THEN** the request returns internal, leaves its row and cookie available, and a later successful retry deletes the row.

[Source](../../../internal/hub/auth/local/login.go) · [TestLogoutReportsAFailedDeletion](../../../internal/hub/auth/local/login_test.go)

<!-- transition {"id":"hub-login.logout-store-failure","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"logout","outcome":"internal","stay":"The same authenticated user can retry after storage recovers.","requires":["revoked","internal","forbidden"],"expect":{"status":500,"sessionRows":1,"cookieCleared":false,"retryStatus":200},"source":["code:internal/hub/auth/local/login.go"],"paths":["internal/hub/auth/session/session.go"],"test":"internal/hub/auth/local/login_test.go::TestLogoutReportsAFailedDeletion","via":["test"],"logs":["logout@audit"]} -->

#### Scenario: Logout with invalid CSRF preserves the session

- **WHEN** a browser sends the session cookie with missing or incorrect CSRF proof on logout
- **THEN** the Hub returns forbidden and the stored session survives.

[Source](../../../internal/hub/auth/session/middleware.go) · [TestLogoutRequiresCSRF](../../../internal/hub/auth/local/login_test.go)

<!-- transition {"id":"hub-login.logout-csrf","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"logout","outcome":"forbidden","stay":"The legitimate browser can retry with the bound token.","expect":{"status":403,"sessionRows":1},"source":["code:internal/hub/auth/session/middleware.go"],"paths":["internal/hub/auth/local/login.go"],"test":"internal/hub/auth/local/login_test.go::TestLogoutRequiresCSRF","via":["test"],"logs":[],"noLog":"The middleware short-circuits the logout before the handler writes its audit row."} -->

### Requirement: Bind CLI sign-in to its pending request and poll credential

The Hub SHALL offer supported provider device sign-in or a browser confirmation path, bind completion to one pending request, require the independent poll secret and issue one login key only when the verified current account remains eligible.

#### Scenario: CLI start returns a device flow when available

- **WHEN** a CLI requests sign-in with a provider supporting device authorization
- **THEN** the Hub returns a pending request, verified device instructions and polling interval.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInDevice](../../../internal/hub/api/h_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-start-device","from":"hub-login.cli-ready","to":"hub-login.device-wait","actor":"cli","event":"start-sign-in","outcome":"device","entry":true,"requires":["device","browser","invalid"],"expect":{"state":"pending","method":"device","pollSeconds":3},"source":["code:internal/hub/api/h_auth_cli.go","http:POST /api/v1/auth/cli/start"],"paths":["internal/hub/auth/oidc/clilogin.go"],"test":"internal/hub/api/h_auth_cli_test.go::TestCLISignInDevice","via":["test"],"logs":[],"noLog":"Opening the request starts a pending decision and issues no API key."} -->

#### Scenario: CLI start can use a Hub browser page

- **WHEN** the CLI starts on a local-only Hub or device authorization cannot start
- **THEN** the Hub returns a pending browser page and its confirmation code.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInFallbackToPage](../../../internal/hub/api/h_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-start-page","from":"hub-login.cli-ready","to":"hub-login.browser-wait","actor":"cli","event":"start-sign-in","outcome":"browser","expect":{"state":"pending","method":"page"},"source":["code:internal/hub/api/h_auth_cli.go","web:GET /login/cli/{id}"],"paths":["internal/hub/web/page_cli_login.go"],"test":"internal/hub/api/h_auth_cli_test.go::TestCLISignInFallbackToPage","via":["test"],"logs":[],"noLog":"Creating a pending browser sign-in leaves key issuance until verified poll completion."} -->

#### Scenario: CLI rejects an invalid device label

- **WHEN** a CLI starts with a missing, multiline or oversized device label
- **THEN** the Hub returns invalid_argument without creating a sign-in.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInDeviceLabel](../../../internal/hub/api/h_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-invalid-label","from":"hub-login.cli-ready","to":"hub-login.cli-ready","actor":"cli","event":"start-sign-in","outcome":"invalid","stay":"The CLI may retry with a valid one-line label.","expect":{"status":400,"code":"invalid_argument"},"source":["code:internal/hub/api/h_auth_cli.go"],"test":"internal/hub/api/h_auth_cli_test.go::TestCLISignInDeviceLabel","via":["test"],"logs":[],"noLog":"Argument validation runs before opening a pending sign-in."} -->

#### Scenario: Verified device result can produce a single login key

- **WHEN** the provider authorizes the pending request and the CLI polls it with the matching secret
- **THEN** the poll returns one valid key. A repeat poll returns not found.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInDevice](../../../internal/hub/api/h_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-device-complete","from":"hub-login.device-wait","to":"hub-login.key-delivered","actor":"cli","event":"poll-sign-in","outcome":"issued","expect":{"state":"signed_in","keysMade":1,"repeatCode":"not_found"},"source":["code:internal/hub/api/h_auth_cli.go"],"paths":["internal/hub/auth/apikey/login.go"],"test":"internal/hub/api/h_auth_cli_test.go::TestCLISignInDevice","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Device expiry permits a fresh browser decision

- **WHEN** the pending device sign-in expires before a usable response
- **THEN** the poll returns a pending browser confirmation and a late device authorization leaves that choice pending.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInFallbackToPage](../../../internal/hub/api/h_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-device-expired","from":"hub-login.device-wait","to":"hub-login.browser-wait","actor":"cli","event":"poll-sign-in","outcome":"fallback","requires":["issued","fallback","refused"],"expect":{"stateAfterLateResult":"pending","method":"page","deviceFailed":true},"source":["code:internal/hub/api/h_auth_cli.go"],"paths":["internal/hub/web/page_cli_login.go"],"test":"internal/hub/api/h_auth_cli_test.go::TestCLISignInFallbackToPage","via":["test"],"logs":[],"noLog":"Device fallback changes pending request state before any login key is issued."} -->

#### Scenario: Provider denies a CLI account with no access

- **WHEN** the device provider finishes the request with a no-access result
- **THEN** the CLI receives a refused result and no key is created.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInRefused](../../../internal/hub/api/h_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-provider-refusal","from":"hub-login.device-wait","to":"hub-login.cli-refused","actor":"cli","event":"poll-sign-in","outcome":"refused","end":true,"expect":{"state":"refused","reason":"no_access","keysMade":0},"source":["code:internal/hub/api/h_auth_cli.go"],"paths":["internal/hub/auth/oidc/clilogin.go"],"test":"internal/hub/api/h_auth_cli_test.go::TestCLISignInRefused","via":["test"],"logs":[],"noLog":"The no-access provider result prevents the key service from running."} -->

#### Scenario: Browser confirmation supersedes a pending device result

- **WHEN** a signed-in browser confirms the Hub page alternative before the device result returns
- **THEN** the account on the browser page determines the sign-in result and the late device result cannot replace it.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInDeviceWithPageAlternative](../../../internal/hub/api/h_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-browser-alternative","from":"hub-login.device-wait","to":"hub-login.browser-approved","actor":"browser-user","event":"confirm-cli","outcome":"approved","expect":{"winningMethod":"page","lateDeviceCanChangeAccount":false},"source":["code:internal/hub/api/h_auth_cli.go"],"paths":["internal/hub/web/page_cli_login.go"],"test":"internal/hub/api/h_auth_cli_test.go::TestCLISignInDeviceWithPageAlternative","via":["test"],"logs":[],"noLog":"Confirmation selects an account, and the later CLI poll performs credential issuance."} -->

#### Scenario: Wrong browser confirmation code leaves the request pending

- **WHEN** a signed-in browser submits the wrong CLI confirmation code
- **THEN** the Hub refuses that code and the CLI still polls a pending sign-in.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInPage](../../../internal/hub/api/h_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-browser-wrong","from":"hub-login.browser-wait","to":"hub-login.browser-wait","actor":"browser-user","event":"confirm-cli","outcome":"wrong-code","stay":"The holder can enter the valid code while the request is current.","expect":{"state":"pending","keyIssued":false},"source":["code:internal/hub/api/h_auth_cli.go"],"paths":["internal/hub/web/page_cli_login.go"],"test":"internal/hub/api/h_auth_cli_test.go::TestCLISignInPage","via":["test"],"logs":[],"noLog":"An incorrect code does not invoke the login key service."} -->

#### Scenario: Valid browser code confirms the browser account

- **WHEN** a signed-in browser submits the matching confirmation code with optional case and separator differences
- **THEN** the Hub binds the request to that browser user. A second confirmation cannot replace the decision.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInPage](../../../internal/hub/api/h_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-browser-approve","from":"hub-login.browser-wait","to":"hub-login.browser-approved","actor":"browser-user","event":"confirm-cli","outcome":"approved","requires":["wrong-code","approved","expired"],"expect":{"waitingAfterConfirmation":false,"secondConfirmationAccepted":false},"source":["code:internal/hub/api/h_auth_cli.go","web:POST /login/cli/{id}/confirm"],"paths":["internal/hub/web/page_cli_login.go"],"test":"internal/hub/api/h_auth_cli_test.go::TestCLISignInPage","via":["test"],"logs":[],"noLog":"A confirmed request awaits a poll with the original secret before key issuance."} -->

#### Scenario: Expired browser request cannot be approved

- **WHEN** a browser attempts to confirm an expired CLI request
- **THEN** confirmation is gone and the CLI poll returns not found.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInPage](../../../internal/hub/api/h_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-browser-expired","from":"hub-login.browser-wait","to":"hub-login.cli-expired","actor":"browser-user","event":"confirm-cli","outcome":"expired","end":true,"expect":{"confirmationAccepted":false,"pollCode":"not_found"},"source":["code:internal/hub/api/h_auth_cli.go"],"paths":["internal/hub/web/page_cli_login.go"],"test":"internal/hub/api/h_auth_cli_test.go::TestCLISignInPage","via":["test"],"logs":[],"noLog":"The expired request cannot invoke the key service."} -->

#### Scenario: Declining a CLI request makes it terminally refused

- **WHEN** the signed-in browser declines the pending sign-in
- **THEN** the CLI observes refused with the declined reason, and a repeated decline is gone.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInPage](../../../internal/hub/api/h_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-browser-decline","from":"hub-login.browser-wait","to":"hub-login.cli-refused","actor":"browser-user","event":"decline-cli","outcome":"refused","expect":{"state":"refused","reason":"declined","secondDeclineAccepted":false},"source":["code:internal/hub/api/h_auth_cli.go","web:POST /login/cli/{id}/decline"],"paths":["internal/hub/web/page_cli_login.go"],"test":"internal/hub/api/h_auth_cli_test.go::TestCLISignInPage","via":["test"],"logs":[],"noLog":"The refusal prevents credential creation."} -->

#### Scenario: Wrong poll secret never reveals the confirmed key

- **WHEN** a client polls a confirmed request using the secret belonging to another request
- **THEN** the server gives the same not-found response as for an unknown request and makes no key.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInPollSecret](../../../internal/hub/api/h_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-secret","from":"hub-login.browser-approved","to":"hub-login.browser-approved","actor":"cli","event":"poll-sign-in","outcome":"not-found","stay":"The real CLI can still poll with its original secret.","expect":{"status":404,"code":"not_found","keysMade":0},"source":["code:internal/hub/api/h_auth_cli.go"],"test":"internal/hub/api/h_auth_cli_test.go::TestCLISignInPollSecret","via":["test"],"logs":[],"noLog":"The poll credential check runs ahead of issuance."} -->

#### Scenario: Transient issuance failure leaves a confirmed request retriable

- **WHEN** the valid CLI poll finds a confirmed account and the key storage layer fails
- **THEN** the poll returns internal and a subsequent poll after recovery can return signed_in.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInKeyRefusedOrFailed](../../../internal/hub/api/h_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-key-failure","from":"hub-login.browser-approved","to":"hub-login.browser-approved","actor":"cli","event":"poll-sign-in","outcome":"internal","stay":"The confirmation survives a transient issuance failure.","requires":["issued","not-found","internal","account-changed"],"expect":{"code":"internal","retryState":"signed_in"},"source":["code:internal/hub/api/h_auth_cli.go"],"paths":["internal/hub/auth/apikey/login.go"],"test":"internal/hub/api/h_auth_cli_test.go::TestCLISignInKeyRefusedOrFailed","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Credential change refuses the pending CLI sign-in

- **WHEN** the CLI polls after confirmation and the confirmed account has changed credentials
- **THEN** the poll returns refused with the account-changed reason.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInKeyRefusedOrFailed](../../../internal/hub/api/h_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-key-account","from":"hub-login.browser-approved","to":"hub-login.cli-refused","actor":"cli","event":"poll-sign-in","outcome":"account-changed","expect":{"state":"refused","reason":"account_changed"},"source":["code:internal/hub/api/h_auth_cli.go"],"paths":["internal/hub/auth/apikey/login.go","internal/hub/store/apikeys.go"],"test":"internal/hub/api/h_auth_cli_test.go::TestCLISignInKeyRefusedOrFailed","via":["test"],"logs":[],"noLog":"Credential-version check refuses issuance before writing a key."} -->

#### Scenario: Confirmed Hub browser request yields a usable login key

- **WHEN** the CLI polls a confirmed Hub-browser request with its original secret and the account remains eligible
- **THEN** it receives a bearer key that can list authorized Workers and is discoverable as a login-origin key.

[Source](../../../internal/hub/api/h_auth_cli.go) · [TestCLISignInHub](../../../internal/hub/server/mod_auth_cli_test.go)

<!-- transition {"id":"hub-login.cli-key-issued","from":"hub-login.browser-approved","to":"hub-login.key-delivered","actor":"cli","event":"poll-sign-in","outcome":"issued","expect":{"state":"signed_in","workerListStatus":200,"keyOrigin":"login"},"source":["code:internal/hub/api/h_auth_cli.go","http:POST /api/v1/auth/cli/poll","hub:auth_cli"],"paths":["internal/hub/auth/apikey/login.go","internal/hub/server/mod_auth_cli.go"],"test":"internal/hub/server/mod_auth_cli_test.go::TestCLISignInHub","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Configured bootstrap username and password create the initial local administrator

- **WHEN** the new Hub starts with explicit bootstrap credentials
- **THEN** the local administrator owns the configured username and authenticates with the configured password without the generated-password change flag.

[Source](../../../internal/hub/auth/local/seed.go) · [TestSeedWithConfiguredPassword](../../../internal/hub/auth/local/seed_test.go)

<!-- transition {"id":"hub-login.configured-seed","from":"hub-login.unseeded","to":"hub-login.anonymous","actor":"hub","event":"seed-admin","outcome":"configured","requires":["seeded","configured"],"expect":{"configuredUsernameUsed":true,"configuredPasswordValid":true,"mustChangePassword":false},"source":["code:internal/hub/auth/local/seed.go","setting:admin_password","setting:admin_username"],"paths":["internal/hub/server/mod_auth.go","internal/hub/store/users.go"],"test":"internal/hub/auth/local/seed_test.go::TestSeedWithConfiguredPassword","via":["test"],"logs":["user.seed@audit"]} -->

#### Scenario: Configured session lifetime governs issued idle deadline

- **WHEN** a person signs in after the Hub's session lifetime setting changes
- **THEN** the issued session reflects the configured lifetime.

[Source](../../../internal/hub/server/mod_auth.go) · [TestAuthModuleSessionTTLSettingApplies](../../../internal/hub/server/mod_auth_test.go)

<!-- transition {"id":"hub-login.session-ttl","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"inspect-session-lifetime","outcome":"configured","stay":"Later issued sessions continue to use effective settings.","expect":{"configuredLifetimeApplied":true},"source":["code:internal/hub/server/mod_auth.go","setting:session_ttl"],"paths":["internal/hub/auth/session/session.go"],"test":"internal/hub/server/mod_auth_test.go::TestAuthModuleSessionTTLSettingApplies","via":["test"],"logs":[],"noLog":"The timing assertion inspects the session issued by the separately logged sign-in."} -->

#### Scenario: Anonymous login page gives available provider and local options

- **WHEN** a visitor opens the sign-in page with supported login methods configured
- **THEN** the page shows the available provider choices alongside local credentials.

[Source](../../../internal/hub/web/page_login.go) · [TestLoginPageShowsOneButtonPerProvider](../../../internal/hub/web/web_test.go)

<!-- transition {"id":"hub-login.login-page","from":"hub-login.anonymous","to":"hub-login.anonymous","actor":"browser-user","event":"open-sign-in","outcome":"shown","stay":"The visitor may choose a listed method.","expect":{"providerButtonsMatchList":true},"source":["code:internal/hub/web/page_login.go","http:GET /login"],"paths":["internal/hub/web/web.go","internal/hub/server/mod_auth.go"],"test":"internal/hub/web/web_test.go::TestLoginPageShowsOneButtonPerProvider","via":["test"],"logs":[],"noLog":"Rendering login initializes no authenticated session."} -->
