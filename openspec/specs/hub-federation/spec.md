# Hub identity-provider sign-in Specification

## Purpose

The Hub uses configured OpenID Connect providers for browser and device authentication, links verified identities under administrator policy, and reconciles provider-derived roles separately from local grants.

## Requirements

### Requirement: Verify browser authorization responses and identity-provider configuration

A provider sign-in SHALL use a pending, browser-bound authorization transaction with one-time state and nonce. The Hub SHALL verify the provider's ID token before resolving the account and SHALL enforce current authorization configuration before granting a browser session.

#### Scenario: Opening a provider starts one browser-bound sign-in

- **WHEN** a user opens the configured provider sign-in from the Hub
- **THEN** the Hub redirects to authorization and returns a binding cookie for the pending transaction.

[Source](../../../internal/hub/auth/oidc/login.go) · [TestStartAnswersWithRedirectAndBindingCookie](../../../internal/hub/auth/oidc/login_test.go)

<!-- transition {"id":"hub-federation.start","from":"hub-federation.provider-ready","to":"hub-federation.callback-wait","actor":"browser-user","event":"start-sign-in","outcome":"redirected","entry":true,"requires":["redirected","unavailable"],"expect":{"status":302,"bindingCookie":true,"authorizationRedirect":true},"source":["code:internal/hub/auth/oidc/login.go","http:GET /auth/oidc/{provider}/login","hub:oidc","setting:oidc_scopes"],"paths":["internal/hub/store/oidc.go"],"test":"internal/hub/auth/oidc/login_test.go::TestStartAnswersWithRedirectAndBindingCookie","via":["test"],"logs":[],"noLog":"Starting authorization creates a pending transaction before any completed-login audit."} -->

#### Scenario: Unknown or disabled provider cannot start a login

- **WHEN** a browser opens the start route for an unknown or disabled provider
- **THEN** the Hub returns not found and provides no authorization redirect.

[Source](../../../internal/hub/auth/oidc/login.go) · [TestUnknownOrDisabledProvider](../../../internal/hub/auth/oidc/login_test.go)

<!-- transition {"id":"hub-federation.unknown-provider","from":"hub-federation.provider-ready","to":"hub-federation.provider-ready","actor":"browser-user","event":"start-sign-in","outcome":"unavailable","stay":"The user can choose an available provider.","expect":{"status":404,"authorizationRedirect":false},"source":["code:internal/hub/auth/oidc/login.go"],"paths":["internal/hub/server/mod_oidc.go"],"test":"internal/hub/auth/oidc/login_test.go::TestUnknownOrDisabledProvider","via":["test"],"logs":[],"noLog":"The disabled route is refused before a provider login transaction is created."} -->

#### Scenario: Verified first login creates a signed-in account

- **WHEN** the provider callback carries the valid state, original binding and a verified ID token with an allowed role
- **THEN** the Hub creates or resolves that provider identity, records the current role and returns a session at the safe return path.

[Source](../../../internal/hub/auth/oidc/login.go) · [TestFullLoginCreatesAccountWithIdPRole](../../../internal/hub/auth/oidc/login_test.go)

<!-- transition {"id":"hub-federation.verified-callback","from":"hub-federation.callback-wait","to":"hub.signed-in","actor":"browser-user","event":"provider-callback","outcome":"signed-in","expect":{"status":303,"accountCreated":true,"sessionIssued":true},"source":["code:internal/hub/auth/oidc/login.go","http:GET /auth/oidc/callback"],"paths":["internal/hub/store/oidc.go"],"test":"internal/hub/auth/oidc/login_test.go::TestFullLoginCreatesAccountWithIdPRole","via":["test"],"logs":["login@audit"]} -->

#### Scenario: Used or foreign authorization transaction cannot grant a session

- **WHEN** the callback presents an expired, consumed or incorrectly browser-bound state
- **THEN** the Hub refuses it and issues no browser session. A new sign-in needs a new transaction.

[Source](../../../internal/hub/auth/oidc/login.go) · [TestCallbackStateChecks](../../../internal/hub/auth/oidc/login_test.go)

<!-- transition {"id":"hub-federation.bad-state","from":"hub-federation.callback-wait","to":"hub-federation.provider-ready","actor":"browser-user","event":"provider-callback","outcome":"invalid-state","expect":{"status":400,"sessionIssued":false},"source":["code:internal/hub/auth/oidc/login.go"],"paths":["internal/hub/store/oidc.go"],"test":"internal/hub/auth/oidc/login_test.go::TestCallbackStateChecks","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Verified signature with wrong nonce is insufficient

- **WHEN** the ID token nonce does not match the stored authorization transaction
- **THEN** the Hub returns unauthorized and creates no session.

[Source](../../../internal/hub/auth/oidc/login.go) · [TestNonceMismatchIsRefused](../../../internal/hub/auth/oidc/login_test.go)

<!-- transition {"id":"hub-federation.wrong-nonce","from":"hub-federation.callback-wait","to":"hub-federation.provider-ready","actor":"browser-user","event":"provider-callback","outcome":"invalid-token","expect":{"status":401,"sessionIssued":false},"source":["code:internal/hub/auth/oidc/login.go"],"paths":["internal/hub/auth/oidc/provider.go"],"test":"internal/hub/auth/oidc/login_test.go::TestNonceMismatchIsRefused","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Provider account without a matching role is refused

- **WHEN** authorization succeeds and the current provider policy yields no effective role for the account
- **THEN** the browser receives forbidden and a new user session is not issued.

[Source](../../../internal/hub/auth/oidc/login.go) · [TestNoMatchingRuleMeansNoAccess](../../../internal/hub/auth/oidc/login_test.go)

<!-- transition {"id":"hub-federation.no-role","from":"hub-federation.callback-wait","to":"hub-federation.provider-ready","actor":"browser-user","event":"provider-callback","outcome":"no-access","expect":{"status":403,"sessionIssued":false},"source":["code:internal/hub/auth/oidc/login.go"],"paths":["internal/hub/auth/oidc/roles.go"],"test":"internal/hub/auth/oidc/login_test.go::TestNoMatchingRuleMeansNoAccess","via":["test"],"logs":["login@audit"]} -->

#### Scenario: Failed sign-in audit revokes the new session

- **WHEN** the callback has valid credentials, and the Hub cannot record the successful sign-in
- **THEN** the Hub reports failure before sending the cookie and revokes the newly issued session.

[Source](../../../internal/hub/auth/oidc/login.go) · [TestAuditFailureRevokesTheSession](../../../internal/hub/auth/oidc/login_test.go)

<!-- transition {"id":"hub-federation.audit-failure","from":"hub-federation.callback-wait","to":"hub-federation.provider-ready","actor":"browser-user","event":"provider-callback","outcome":"audit-failed","requires":["signed-in","invalid-state","invalid-token","no-access","audit-failed"],"expect":{"sessionIssued":false,"sessionRows":0},"source":["code:internal/hub/auth/oidc/login.go"],"paths":["internal/hub/auth/session/session.go"],"test":"internal/hub/auth/oidc/login_test.go::TestAuditFailureRevokesTheSession","via":["test"],"logs":[],"noLog":"The successful-login audit write itself fails in this verification scenario."} -->

#### Scenario: Provider-only administrator grant requires refreshable proof

- **WHEN** a provider presents only an administrator role and supplies no refresh token
- **THEN** the Hub declines to grant that provider administrator access.

[Source](../../../internal/hub/auth/oidc/login.go) · [TestAdminRoleWithoutARefreshTokenIsNotGranted](../../../internal/hub/auth/oidc/login_test.go)

<!-- transition {"id":"hub-federation.require-refreshable-admin","from":"hub-federation.provider-ready","to":"hub-federation.provider-ready","actor":"browser-user","event":"evaluate-provider-admin","outcome":"refused","stay":"A fresh provider authorization can supply a refresh token.","expect":{"providerAdminGranted":false},"source":["code:internal/hub/auth/oidc/login.go"],"paths":["internal/hub/auth/oidc/roles.go"],"test":"internal/hub/auth/oidc/login_test.go::TestAdminRoleWithoutARefreshTokenIsNotGranted","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Provider discovery refuses cleartext issuer before network exchange

- **WHEN** an issuer is configured using a disallowed cleartext address
- **THEN** provider construction fails before sending a discovery request.

[Source](../../../internal/hub/auth/oidc/provider.go) · [TestCleartextIssuerIsRefusedBeforeAnyRequest](../../../internal/hub/auth/oidc/login_test.go)

<!-- transition {"id":"hub-federation.refuse-cleartext","from":"hub-federation.provider-configuration","to":"hub-federation.provider-configuration","actor":"hub","event":"configure-provider","outcome":"insecure","entry":true,"stay":"The provider configuration can be corrected.","expect":{"discoveryRequests":0,"configured":false},"source":["code:internal/hub/auth/oidc/provider.go","setting:oidc_issuer"],"paths":["internal/hub/server/mod_oidc.go"],"test":"internal/hub/auth/oidc/login_test.go::TestCleartextIssuerIsRefusedBeforeAnyRequest","via":["test"],"logs":[],"noLog":"The invalid configuration never starts a user authentication request."} -->

#### Scenario: A changed provider configuration forces fresh discovery

- **WHEN** the Hub uses an identical provider configuration again and later changes the discovery inputs
- **THEN** it reuses the first provider while the inputs match and discovers again after the change.

[Source](../../../internal/hub/auth/oidc/provider.go) · [TestProviderIsCachedAndRediscoveredOnChange](../../../internal/hub/auth/oidc/login_test.go)

<!-- transition {"id":"hub-federation.rediscover","from":"hub-federation.provider-configuration","to":"hub-federation.provider-ready","actor":"hub","event":"configure-provider","outcome":"resolved","requires":["insecure","resolved"],"expect":{"cachedForSameInputs":true,"rediscoveredAfterChange":true},"source":["code:internal/hub/auth/oidc/provider.go"],"paths":["internal/hub/auth/oidc/login.go"],"test":"internal/hub/auth/oidc/login_test.go::TestProviderIsCachedAndRediscoveredOnChange","via":["test"],"logs":[],"noLog":"Provider cache resolution does not complete a user login."} -->

### Requirement: Control first identity links and reauthentication

The Hub SHALL resolve established identities by issuer and subject. A first link to an existing local account SHALL satisfy verified-email, domain, account, role and consent policy, rechecked before storage. OIDC freshness SHALL be raised only for the existing verified subject after a new fresh authentication.

#### Scenario: First verified allowed address links to the existing account

- **WHEN** a verified first sign-in has an eligible email and the current link policy allows the existing local account
- **THEN** the Hub durably links the provider issuer and subject to that account and the user signs in as it.

[Source](../../../internal/hub/auth/oidc/link.go) · [TestVerifiedAllowedEmailLinksTheIdentityToTheLocalAccount](../../../internal/hub/auth/oidc/link_test.go)

<!-- transition {"id":"hub-federation.link-existing","from":"hub-federation.callback-wait","to":"hub.signed-in","actor":"hub","event":"resolve-account-link","outcome":"linked","expect":{"sameUserID":true,"identityLinkCreated":true},"source":["code:internal/hub/auth/oidc/link.go","migration:hub/0013_account_linking"],"paths":["internal/hub/store/linking.go"],"test":"internal/hub/auth/oidc/link_test.go::TestVerifiedAllowedEmailLinksTheIdentityToTheLocalAccount","via":["test"],"logs":["identity.link@audit"]} -->

#### Scenario: An administrator account link requires explicit policy and account consent

- **WHEN** a first verified email matches an existing administrator account without the required consent
- **THEN** the Hub leaves the account unlinked.

[Source](../../../internal/hub/auth/oidc/link.go) · [TestLinkingIntoAnAdminAccountNeedsThePanelConsent](../../../internal/hub/auth/oidc/link_test.go)

<!-- transition {"id":"hub-federation.admin-consent","from":"hub-federation.callback-wait","to":"hub-federation.provider-ready","actor":"hub","event":"resolve-account-link","outcome":"consent-required","expect":{"identityLinkCreated":false},"source":["code:internal/hub/auth/oidc/link.go"],"paths":["internal/hub/store/linking.go"],"test":"internal/hub/auth/oidc/link_test.go::TestLinkingIntoAnAdminAccountNeedsThePanelConsent","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Revoking link policy before commit prevents the stale link

- **WHEN** the link rule was allowed at decision time and is revoked before the database link transaction
- **THEN** the transaction does not attach that first identity under the superseded policy.

[Source](../../../internal/hub/auth/oidc/link.go) · [TestAPolicyRevokedAfterTheDecisionIsNotLinkedThrough](../../../internal/hub/auth/oidc/link_test.go)

<!-- transition {"id":"hub-federation.policy-change-race","from":"hub-federation.callback-wait","to":"hub-federation.provider-ready","actor":"hub","event":"resolve-account-link","outcome":"policy-changed","requires":["linked","consent-required","policy-changed","already-linked"],"expect":{"identityLinkCreated":false},"source":["code:internal/hub/auth/oidc/link.go"],"paths":["internal/hub/store/linking.go"],"test":"internal/hub/auth/oidc/link_test.go::TestAPolicyRevokedAfterTheDecisionIsNotLinkedThrough","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Concurrent sign-in can continue through the existing first link

- **WHEN** the same provider identity has already been attached by a concurrent first login
- **THEN** the later operation continues with that same account and does not create a duplicate link.

[Source](../../../internal/hub/auth/oidc/link.go) · [TestAConcurrentFirstSignInThatLinkedTheIdentityFirstContinues](../../../internal/hub/auth/oidc/link_test.go)

<!-- transition {"id":"hub-federation.concurrent-link","from":"hub-federation.callback-wait","to":"hub.signed-in","actor":"hub","event":"resolve-account-link","outcome":"already-linked","expect":{"sameUserID":true,"duplicateLinks":0},"source":["code:internal/hub/auth/oidc/link.go"],"paths":["internal/hub/store/linking.go"],"test":"internal/hub/auth/oidc/link_test.go::TestAConcurrentFirstSignInThatLinkedTheIdentityFirstContinues","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Administrator detaches provider login from a local account

- **WHEN** an administrator lists then detaches an attached provider identity
- **THEN** the detached identity drops from the account list and the detach is auditable.

[Source](../../../internal/hub/auth/oidc/link.go) · [TestAdminListsAndDetachesIdentitiesWithAudit](../../../internal/hub/auth/oidc/link_test.go)

<!-- transition {"id":"hub-federation.link-detach","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"detach-identity","outcome":"detached","stay":"The administrator can manage other attached identities.","expect":{"identityStillListed":false},"source":["code:internal/hub/auth/oidc/link.go","cli:identity_detach","cli:identity_list","op:identity_detach","op:identity_list","web:GET /admin/users/{id}","web:POST /admin/users/{id}/identities/{identity}/detach"],"paths":["internal/hub/store/linking.go","internal/hub/api/h_oidc.go"],"test":"internal/hub/auth/oidc/link_test.go::TestAdminListsAndDetachesIdentitiesWithAudit","via":["test"],"logs":["identity.detach@audit"]} -->

#### Scenario: Browser requests fresh provider authentication for existing session

- **WHEN** a signed-in OIDC browser requests session reauthentication
- **THEN** the authorization request requests a fresh provider authentication tied to its session.

[Source](../../../internal/hub/auth/oidc/reauth.go) · [TestReauthStartAsksForANewAuthenticationAndOnlyWhenSignedInThroughTheIdP](../../../internal/hub/auth/oidc/reauth_test.go)

<!-- transition {"id":"hub-federation.reauth-start","from":"hub.signed-in","to":"hub-federation.reauth-wait","actor":"browser-user","event":"start-provider-reauth","outcome":"redirected","expect":{"providerReauthRequested":true},"source":["code:internal/hub/auth/oidc/reauth.go","http:POST /auth/reauth/oidc"],"paths":["internal/hub/auth/oidc/login.go"],"test":"internal/hub/auth/oidc/reauth_test.go::TestReauthStartAsksForANewAuthenticationAndOnlyWhenSignedInThroughTheIdP","via":["test"],"logs":[],"noLog":"Starting the reauthentication flow does not raise freshness."} -->

#### Scenario: Callback raises freshness only for the same verified subject

- **WHEN** the one-time reauth callback has the matching browser, provider subject and fresh auth_time
- **THEN** the Hub updates freshness on the existing session.

[Source](../../../internal/hub/auth/oidc/reauth.go) · [TestReauthRaisesTheSessionOnlyWithAFreshAuthTimeAndTheSameSubject](../../../internal/hub/auth/oidc/reauth_test.go)

<!-- transition {"id":"hub-federation.reauth-complete","from":"hub-federation.reauth-wait","to":"hub.signed-in","actor":"browser-user","event":"complete-provider-reauth","outcome":"fresh","expect":{"fresh":true,"sameSession":true},"source":["code:internal/hub/auth/oidc/reauth.go"],"paths":["internal/hub/auth/session/session.go"],"test":"internal/hub/auth/oidc/reauth_test.go::TestReauthRaisesTheSessionOnlyWithAFreshAuthTimeAndTheSameSubject","via":["test"],"logs":[],"noLog":"Freshness is raised in place without issuing a new session."} -->

#### Scenario: Stale subject proof or old auth_time cannot raise freshness

- **WHEN** the reauth callback presents a different provider subject or an old authentication time
- **THEN** the Hub refuses to raise session freshness.

[Source](../../../internal/hub/auth/oidc/reauth.go) · [TestReauthRaisesTheSessionOnlyWithAFreshAuthTimeAndTheSameSubject](../../../internal/hub/auth/oidc/reauth_test.go)

<!-- transition {"id":"hub-federation.reauth-refusal","from":"hub-federation.reauth-wait","to":"hub.signed-in","actor":"browser-user","event":"complete-provider-reauth","outcome":"refused","requires":["fresh","refused"],"expect":{"fresh":false,"sameSession":true},"source":["code:internal/hub/auth/oidc/reauth.go"],"paths":["internal/hub/auth/session/session.go"],"test":"internal/hub/auth/oidc/reauth_test.go::TestReauthRaisesTheSessionOnlyWithAFreshAuthTimeAndTheSameSubject","via":["test"],"logs":["hub_identity.reauth_failed@audit"]} -->

### Requirement: Reconcile provider roles without replacing local grants

The Hub SHALL apply current provider claim mappings on sign-in and refresh. Provider refresh SHALL preserve local grants, fence updates older than a newer login, and suspend provider-derived rights when the provider rejects the refresh token. Transient errors SHALL permit another refresh attempt.

#### Scenario: Refresh removes a provider administrator grant

- **WHEN** an account refresh reports user group membership after its admin group was removed
- **THEN** the Hub retains the user provider role, removes provider administration and records the role change.

[Source](../../../internal/hub/auth/oidc/refresh.go) · [TestRefreshDropsRoleWhenGroupRemoved](../../../internal/hub/auth/oidc/refresh_test.go)

<!-- transition {"id":"hub-federation.role-reduced","from":"hub-federation.refresh-eligible","to":"hub-federation.refresh-eligible","actor":"hub","event":"refresh-provider","outcome":"role-reduced","entry":true,"stay":"The account remains eligible for refresh with its current token.","expect":{"providerRoles":["user"],"changed":1,"suspended":0},"source":["code:internal/hub/auth/oidc/refresh.go","hub:oidc-refresh","setting:oidc_admin_values","setting:oidc_user_values"],"paths":["internal/hub/store/oidc_refresh.go"],"test":"internal/hub/auth/oidc/refresh_test.go::TestRefreshDropsRoleWhenGroupRemoved","via":["test"],"logs":["role.sync@audit"]} -->

#### Scenario: Unchanged effective provider groups produce no role audit

- **WHEN** the provider refresh returns the same valid authorization facts
- **THEN** the existing provider roles remain and no additional role audit row is written.

[Source](../../../internal/hub/auth/oidc/refresh.go) · [TestRefreshWithUnchangedGroupsChangesNothingAndWritesNoAudit](../../../internal/hub/auth/oidc/refresh_test.go)

<!-- transition {"id":"hub-federation.refresh-unchanged","from":"hub-federation.refresh-eligible","to":"hub-federation.refresh-eligible","actor":"hub","event":"refresh-provider","outcome":"unchanged","stay":"The next refresh remains scheduled.","expect":{"changed":0,"refreshed":1,"additionalAuditRows":0},"source":["code:internal/hub/auth/oidc/refresh.go"],"paths":["internal/hub/store/oidc_refresh.go"],"test":"internal/hub/auth/oidc/refresh_test.go::TestRefreshWithUnchangedGroupsChangesNothingAndWritesNoAudit","via":["test"],"logs":[],"noLog":"The refresh test explicitly checks no additional audit row on unchanged groups."} -->

#### Scenario: Unreachable provider leaves grants intact

- **WHEN** the current provider is temporarily unreachable during refresh
- **THEN** the pending refresh leaves stored credentials and role grants intact.

[Source](../../../internal/hub/auth/oidc/refresh.go) · [TestUnreachableIdPChangesNothing](../../../internal/hub/auth/oidc/refresh_test.go)

<!-- transition {"id":"hub-federation.refresh-transient","from":"hub-federation.refresh-eligible","to":"hub-federation.refresh-eligible","actor":"hub","event":"refresh-provider","outcome":"unreachable","stay":"The next scheduled pass can retry the connection.","expect":{"rolesChanged":false,"tokenChanged":false},"source":["code:internal/hub/auth/oidc/refresh.go"],"paths":["internal/hub/store/oidc_refresh.go"],"test":"internal/hub/auth/oidc/refresh_test.go::TestUnreachableIdPChangesNothing","via":["test"],"logs":[],"noLog":"The failed provider fetch does not commit a role mutation."} -->

#### Scenario: Rejected refresh token suspends federated rights

- **WHEN** the provider rejects a stored refresh token for an account which also holds a local user grant
- **THEN** the Hub clears the token and provider roles, ends the old federated session, and keeps the local user grant.

[Source](../../../internal/hub/auth/oidc/refresh.go) · [TestRejectedRefreshTokenSuspendsIdPRolesUntilNextLogin](../../../internal/hub/auth/oidc/refresh_test.go)

<!-- transition {"id":"hub-federation.refresh-suspend","from":"hub-federation.refresh-eligible","to":"hub-federation.suspended","actor":"hub","event":"refresh-provider","outcome":"suspended","requires":["role-reduced","unchanged","unreachable","suspended","stale"],"expect":{"suspended":1,"providerRoles":[],"localRoles":["user"],"sessionAlive":false,"tokenPresent":false},"source":["code:internal/hub/auth/oidc/refresh.go"],"paths":["internal/hub/store/oidc_refresh.go"],"test":"internal/hub/auth/oidc/refresh_test.go::TestRejectedRefreshTokenSuspendsIdPRolesUntilNextLogin","via":["test"],"logs":["role.suspend@audit"]} -->

#### Scenario: A newer sign-in wins over a late refresh

- **WHEN** a previous refresh returns after a newer browser login updated the account's credentials
- **THEN** the late result leaves the newer token and mapped roles in force.

[Source](../../../internal/hub/auth/oidc/refresh.go) · [TestLaterSignInWinsOverARefreshThatStartedBefore](../../../internal/hub/auth/oidc/refresh_test.go)

<!-- transition {"id":"hub-federation.refresh-stale","from":"hub-federation.refresh-eligible","to":"hub-federation.refresh-eligible","actor":"hub","event":"refresh-provider","outcome":"stale","stay":"Continue refreshing the new login generation.","expect":{"olderRefreshApplied":false},"source":["code:internal/hub/auth/oidc/refresh.go"],"paths":["internal/hub/store/oidc_refresh.go"],"test":"internal/hub/auth/oidc/refresh_test.go::TestLaterSignInWinsOverARefreshThatStartedBefore","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Fresh sign-in restores suspended provider roles

- **WHEN** an account with suspended provider rights completes a new valid provider login
- **THEN** fresh mapped roles and a new usable token are stored and the account becomes refreshable again.

[Source](../../../internal/hub/auth/oidc/login.go) · [TestRejectedRefreshTokenSuspendsIdPRolesUntilNextLogin](../../../internal/hub/auth/oidc/refresh_test.go)

<!-- transition {"id":"hub-federation.refresh-restored","from":"hub-federation.suspended","to":"hub-federation.refresh-eligible","actor":"browser-user","event":"sign-in-again","outcome":"restored","expect":{"status":303,"providerRoles":["admin","user"],"tokenPresent":true},"source":["code:internal/hub/auth/oidc/login.go"],"paths":["internal/hub/store/oidc_refresh.go"],"test":"internal/hub/auth/oidc/refresh_test.go::TestRejectedRefreshTokenSuspendsIdPRolesUntilNextLogin","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Settings provider appears read-only with safe configuration metadata

- **WHEN** an administrator lists configured identity providers with a settings-backed provider enabled
- **THEN** the provider row is read-only, reports that the client secret exists, and exposes the configured insecure TLS flag.

[Source](../../../internal/hub/api/h_oidc.go) · [TestProviderListShowsTheSettingsProviderReadOnlyAndInsecureTLS](../../../internal/hub/api/h_oidc_test.go)

<!-- transition {"id":"hub-federation.provider-list","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"list-providers","outcome":"listed","stay":"The caller may inspect this provider without changing its settings.","expect":{"readOnly":true,"clientSecretSet":true,"insecureTLS":true},"source":["code:internal/hub/api/h_oidc.go","cli:oidc_provider_list","op:oidc_provider_list","setting:oidc_name","setting:oidc_tls_insecure_skip_verify","web:GET /admin/oidc"],"paths":["internal/hub/server/mod_oidc.go","internal/hub/web/page_oidc.go"],"test":"internal/hub/api/h_oidc_test.go::TestProviderListShowsTheSettingsProviderReadOnlyAndInsecureTLS","via":["test"],"logs":[],"noLog":"Provider listing reads configuration without changing it."} -->

#### Scenario: Editable provider persists configuration and keeps its secret private

- **WHEN** an administrator creates and later updates a panel identity provider
- **THEN** the Hub stores the provider and exposes only whether a secret is set. An empty replacement secret preserves the stored secret.

[Source](../../../internal/hub/api/h_oidc.go) · [TestProviderSetCreatesListsAndNeverReturnsTheSecret](../../../internal/hub/api/h_oidc_test.go)

<!-- transition {"id":"hub-federation.provider-configure","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"configure-provider","outcome":"saved","stay":"The editable provider remains available for authorized changes.","expect":{"providerStored":true,"secretEchoed":false,"emptySecretPreservedExisting":true},"source":["code:internal/hub/api/h_oidc.go","cli:oidc_provider_set","migration:hub/0008_oidc","op:oidc_provider_set","setting:oidc_client_id","setting:oidc_client_secret","web:POST /admin/oidc/providers"],"paths":["internal/hub/store/oidc.go","internal/hub/web/page_oidc.go"],"test":"internal/hub/api/h_oidc_test.go::TestProviderSetCreatesListsAndNeverReturnsTheSecret","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Delete an editable provider

- **WHEN** an administrator removes a stored panel identity provider
- **THEN** the provider is absent on readback and repeating deletion finds it absent.

[Source](../../../internal/hub/api/h_oidc.go) · [TestProviderSetDeleteAndNotFound](../../../internal/hub/api/h_oidc_test.go)

<!-- transition {"id":"hub-federation.provider-delete","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"delete-provider","outcome":"deleted","stay":"The remaining provider collection can still be managed.","expect":{"providerPresent":false,"repeatCode":"not_found"},"source":["code:internal/hub/api/h_oidc.go","web:POST /admin/oidc/providers/{id}/delete"],"paths":["internal/hub/store/oidc.go","internal/hub/web/page_oidc.go"],"test":"internal/hub/api/h_oidc_test.go::TestProviderSetDeleteAndNotFound","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Provider role form validates before writing and reports a partial save

- **WHEN** an administrator submits valid provider role mappings and the second role write fails
- **THEN** the page reports a partial save and the first submitted rule is identified as accepted.

[Source](../../../internal/hub/web/page_oidc.go) · [TestOIDCRolesReportsAPartialSave](../../../internal/hub/web/page_admin_test.go)

<!-- transition {"id":"hub-federation.provider-roles","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"save-provider-roles","outcome":"partial","stay":"The administrator can correct and retry the incomplete role mapping.","expect":{"partialSaveReported":true},"source":["code:internal/hub/web/page_oidc.go","cli:role_rule_set","op:role_rule_set","web:POST /admin/oidc/providers/{id}/roles"],"paths":["internal/hub/api/h_oidc.go","internal/hub/store/oidc.go"],"test":"internal/hub/web/page_admin_test.go::TestOIDCRolesReportsAPartialSave","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Link policy lists normalized eligible domains

- **WHEN** an administrator enables account linking for an existing provider with a mixed-case domain
- **THEN** the stored policy lists the normalized domain and rejects changing policy for an unknown provider.

[Source](../../../internal/hub/auth/oidc/link.go) · [TestAdminLinkConsentAndPolicy](../../../internal/hub/auth/oidc/link_test.go)

<!-- transition {"id":"hub-federation.link-policy","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"set-link-policy","outcome":"saved","stay":"The active policy governs later first sign-ins.","expect":{"linkingAllowed":true,"normalizedDomains":["example.com"],"unknownProviderAccepted":false},"source":["code:internal/hub/auth/oidc/link.go","cli:oidc_link_policy_list","cli:oidc_link_policy_set","op:oidc_link_policy_list","op:oidc_link_policy_set"],"paths":["internal/hub/api/h_oidc.go","internal/hub/store/linking.go"],"test":"internal/hub/auth/oidc/link_test.go::TestAdminLinkConsentAndPolicy","via":["test"],"logs":["oidc.link_policy_set@audit"]} -->

#### Scenario: Only an eligible administrator can change administrator link consent

- **WHEN** an administrator records its own consent for linking an administrator account
- **THEN** the consent holds, repeating the same choice has no additional effect and act-as cannot change the consent.

[Source](../../../internal/hub/auth/oidc/link.go) · [TestAdminLinkConsentAndPolicy](../../../internal/hub/auth/oidc/link_test.go)

<!-- transition {"id":"hub-federation.link-consent-set","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"set-link-consent","outcome":"saved","stay":"The administrator can later withdraw this policy choice.","expect":{"consentPersisted":true,"repeatChanged":false,"actAsAccepted":false},"source":["code:internal/hub/auth/oidc/link.go","cli:admin_link_consent","op:admin_link_consent"],"paths":["internal/hub/api/h_oidc.go","internal/hub/store/linking.go"],"test":"internal/hub/auth/oidc/link_test.go::TestAdminLinkConsentAndPolicy","via":["test"],"logs":["admin.link_consent@audit"]} -->

#### Scenario: Registration domain form saves the selected provider policy

- **WHEN** an administrator updates a provider's registration domains in sign-in settings
- **THEN** the form normalises the lines and submits the provider-scoped domain list. The empty form submits an empty list.

[Source](../../../internal/hub/web/page_oidc.go) · [TestRegistrationsMenuSignInSettings](../../../internal/hub/web/page_oidc_registration_test.go)

<!-- transition {"id":"hub-federation.registration-domains","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"save-registration-domains","outcome":"submitted","stay":"Further updates replace only the chosen provider's registration domains.","expect":{"providerIdScoped":true,"linesNormalized":true,"emptyListAccepted":true},"source":["code:internal/hub/web/page_oidc.go","cli:oidc_registration_policy_list","cli:oidc_registration_policy_set","op:oidc_registration_policy_list","op:oidc_registration_policy_set","setting:registration_local_accounts","setting:registration_max_open_per_identity","setting:registration_pending_days","web:POST /admin/oidc/providers/{id}/registration"],"paths":["internal/hub/api/h_oidc.go","internal/hub/server/mod_registration.go"],"test":"internal/hub/web/page_oidc_registration_test.go::TestRegistrationsMenuSignInSettings","via":["test"],"logs":[],"noLog":"This form test verifies operation arguments against a fake API, with store policy tested separately."} -->

#### Scenario: Administrator adds a local password to a provider account

- **WHEN** an administrator sets local credentials for an existing provider-backed account
- **THEN** the affected user can sign in to that account with its new local credential.

[Source](../../../internal/hub/auth/oidc/link.go) · [TestAdminSetsALocalPasswordOnAnOIDCAccountAndTheUserSignsInLocally](../../../internal/hub/auth/oidc/link_test.go)

<!-- transition {"id":"hub-federation.local-password-on-linked","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"set-local-credential","outcome":"saved","stay":"The linked account may continue with either allowed login method.","expect":{"localSignInWorks":true,"userIdentityRetained":true},"source":["code:internal/hub/auth/oidc/link.go","cli:user_set_password","op:user_set_password"],"paths":["internal/hub/store/linking.go","internal/hub/api/h_oidc.go"],"test":"internal/hub/auth/oidc/link_test.go::TestAdminSetsALocalPasswordOnAnOIDCAccountAndTheUserSignsInLocally","via":["test"],"logs":["user.set_password@audit"]} -->

#### Scenario: Provider refresh schedule follows the live panel interval

- **WHEN** the administrator changes the provider role refresh interval in the settings panel
- **THEN** the running Hub applies the new interval without restart.

[Source](../../../internal/hub/server/mod_oidc_refresh.go) · [TestOIDCRefreshIntervalIsAPanelSettingThatAppliesAtOnce](../../../internal/hub/server/mod_oidc_refresh_test.go)

<!-- transition {"id":"hub-federation.refresh-schedule","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"set-oidc-refresh-interval","outcome":"applied","stay":"Subsequent refresh passes continue on the configured schedule.","expect":{"restartRequired":false,"newIntervalApplied":true},"source":["code:internal/hub/server/mod_oidc_refresh.go","setting:oidc_refresh_interval"],"paths":["internal/hub/auth/oidc/refresh.go","internal/hub/server/mod_settings.go"],"test":"internal/hub/server/mod_oidc_refresh_test.go::TestOIDCRefreshIntervalIsAPanelSettingThatAppliesAtOnce","via":["test"],"logs":[],"noLog":"The refresh scheduling probe observes the running interval and does not assert a role mutation."} -->

#### Scenario: Refresh uses the current configured role claim

- **WHEN** the provider role claim setting changes while the discovery client is still cached
- **THEN** the next refresh evaluates role membership against the current claim setting.

[Source](../../../internal/hub/auth/oidc/refresh.go) · [TestRefreshUsesTheRoleRulesOfNowNotOfTheCachedProvider_RoleClaim](../../../internal/hub/auth/oidc/refresh_test.go)

<!-- transition {"id":"hub-federation.live-role-mapping","from":"hub-federation.refresh-eligible","to":"hub-federation.refresh-eligible","actor":"hub","event":"reload-provider-role-rule","outcome":"current","stay":"Future passes continue to use current settings.","expect":{"usesCurrentRoleClaim":true},"source":["code:internal/hub/auth/oidc/refresh.go","setting:oidc_role_claim"],"paths":["internal/hub/server/mod_oidc.go"],"test":"internal/hub/auth/oidc/refresh_test.go::TestRefreshUsesTheRoleRulesOfNowNotOfTheCachedProvider_RoleClaim","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Provider discovery is bounded by its configured timeout

- **WHEN** configured provider discovery takes longer than its effective timeout
- **THEN** discovery returns a timeout and cannot issue a browser session.

[Source](../../../internal/hub/auth/oidc/provider.go) · [TestDiscoveryHasADeadline](../../../internal/hub/auth/oidc/login_test.go)

<!-- transition {"id":"hub-federation.discovery-timeout","from":"hub-federation.provider-configuration","to":"hub-federation.provider-configuration","actor":"hub","event":"discover-provider","outcome":"timed-out","stay":"Discovery can be retried after the provider becomes responsive.","expect":{"discoveryTimedOut":true},"source":["code:internal/hub/auth/oidc/provider.go","setting:oidc_timeout"],"paths":["internal/hub/server/mod_oidc.go"],"test":"internal/hub/auth/oidc/login_test.go::TestDiscoveryHasADeadline","via":["test"],"logs":[],"noLog":"Discovery times out before a usable authorization exchange."} -->
