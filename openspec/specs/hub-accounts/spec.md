# Hub accounts and credentials Specification

## Purpose

The Hub manages human accounts, role grants, local credential lifecycle, scoped bearer keys and administrator act-as periods. Resource access is resolved from current account state.

## Requirements

### Requirement: Manage local accounts and credentials transactionally

The Hub SHALL restrict administrative account operations to their authorized caller and target. Local role changes SHALL preserve a last eligible administrator. Credential changes SHALL validate current credential state and revoke the applicable sessions and keys atomically.

#### Scenario: Create a user with a temporary password

- **WHEN** an administrator creates a local account with no role override
- **THEN** the Hub creates an active user role account with a temporary password requiring change, returns it once and excludes it from audit.

[Source](../../../internal/hub/api/h_accounts.go) · [TestUserCreateReturnsThePasswordOnceAndAuditsWithoutIt](../../../internal/hub/api/h_accounts_test.go)

<!-- transition {"id":"hub-accounts.create","from":"hub-accounts.account-admin","to":"hub-accounts.account-active","actor":"admin","event":"create-user","outcome":"created","entry":true,"expect":{"status":200,"temporaryPasswordReturned":true,"passwordInAudit":false},"source":["code:internal/hub/api/h_accounts.go","cli:user_create","hub:accounts","migration:hub/0003_users_sessions","op:user_create","web:POST /admin/users"],"paths":["internal/hub/auth/local/admin.go","internal/hub/store/users_admin.go"],"test":"internal/hub/api/h_accounts_test.go::TestUserCreateReturnsThePasswordOnceAndAuditsWithoutIt","via":["test"],"logs":["user.create@audit"]} -->

#### Scenario: New accounts default to the ordinary user role

- **WHEN** the account creation request omits a role
- **THEN** the created account is assigned the user role.

[Source](../../../internal/hub/api/h_accounts.go) · [TestUserCreateDefaultsToTheUserRole](../../../internal/hub/api/h_accounts_test.go)

<!-- transition {"id":"hub-accounts.default-role","from":"hub-accounts.account-admin","to":"hub-accounts.account-active","actor":"admin","event":"create-user-default","outcome":"created","expect":{"role":"user"},"source":["code:internal/hub/api/h_accounts.go"],"paths":["internal/hub/auth/local/admin.go"],"test":"internal/hub/api/h_accounts_test.go::TestUserCreateDefaultsToTheUserRole","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Local administration preserves a last administrator

- **WHEN** a local administrative request tries to demote or deactivate the final administrator
- **THEN** the requested change is refused and that account remains active with its administrator role.

[Source](../../../internal/hub/auth/local/admin.go) · [TestLastAdminCannotBeDemotedOrDeactivated](../../../internal/hub/auth/local/admin_test.go)

<!-- transition {"id":"hub-accounts.last-local-admin","from":"hub-accounts.account-active","to":"hub-accounts.account-active","actor":"admin","event":"change-role-or-state","outcome":"last-admin","stay":"Another administrator may be established before changing this account.","expect":{"role":"admin","active":true},"source":["code:internal/hub/auth/local/admin.go"],"paths":["internal/hub/store/users_admin.go"],"test":"internal/hub/auth/local/admin_test.go::TestLastAdminCannotBeDemotedOrDeactivated","via":["test"],"logs":[],"noLog":"The store rejects the change before recording a successful account mutation."} -->

#### Scenario: Deactivation revokes associated keys in the transaction

- **WHEN** an authorized administrator deactivates an eligible local user with a live API key
- **THEN** the user is deactivated and the key is revoked in the same store transaction.

[Source](../../../internal/hub/auth/local/admin.go) · [TestDeactivateRevokesKeysInTheSameTransaction](../../../internal/hub/auth/local/admin_test.go)

<!-- transition {"id":"hub-accounts.deactivate","from":"hub-accounts.account-active","to":"hub-accounts.account-inactive","actor":"admin","event":"change-role-or-state","outcome":"deactivated","end":true,"requires":["last-admin","deactivated"],"expect":{"active":false,"keyRevoked":true},"source":["code:internal/hub/auth/local/admin.go","cli:user_deactivate","op:user_deactivate","web:POST /admin/users/{id}/deactivate"],"paths":["internal/hub/store/users_admin.go","internal/hub/store/apikeys.go"],"test":"internal/hub/auth/local/admin_test.go::TestDeactivateRevokesKeysInTheSameTransaction","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Administrator password reset ends all browser sessions

- **WHEN** an administrator resets another eligible local account's password
- **THEN** the Hub creates a temporary password that must change and revokes existing browser sessions for the account.

[Source](../../../internal/hub/auth/local/admin.go) · [TestResetPasswordRevokesAllSessionsAndFlagsMustChange](../../../internal/hub/auth/local/admin_test.go)

<!-- transition {"id":"hub-accounts.reset","from":"hub-accounts.account-active","to":"hub-accounts.password-reset","actor":"admin","event":"reset-password","outcome":"reset","expect":{"sessionRows":0,"mustChangePassword":true},"source":["code:internal/hub/auth/local/admin.go","cli:user_reset_password","op:user_reset_password","web:POST /admin/users/{id}/reset-password"],"paths":["internal/hub/store/users_admin.go"],"test":"internal/hub/auth/local/admin_test.go::TestResetPasswordRevokesAllSessionsAndFlagsMustChange","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Temporary credential signs in subject to required change

- **WHEN** the local user signs in with a still-valid temporary password
- **THEN** the browser session resolves and the account carries the must-change flag.

[Source](../../../internal/hub/auth/local/admin.go) · [TestCreatedAccountSignsInWithItsTemporaryPasswordAndMustChangeIt](../../../internal/hub/auth/local/admin_test.go)

<!-- transition {"id":"hub-accounts.use-temporary","from":"hub-accounts.password-reset","to":"hub.password-required","actor":"browser-user","event":"use-temporary-password","outcome":"must-change","expect":{"sessionAvailable":true,"mustChangePassword":true},"source":["code:internal/hub/auth/local/admin.go"],"paths":["internal/hub/auth/local/login.go"],"test":"internal/hub/auth/local/admin_test.go::TestCreatedAccountSignsInWithItsTemporaryPasswordAndMustChangeIt","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Self-service password change keeps only the calling session

- **WHEN** a signed-in local user changes its password with valid current credential proof
- **THEN** the current session survives and other sessions of that account are revoked.

[Source](../../../internal/hub/api/h_accounts.go) · [TestChangePasswordRevokesOtherSessionsOnly](../../../internal/hub/auth/local/admin_test.go)

<!-- transition {"id":"hub-accounts.password-change","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"change-password","outcome":"changed","stay":"The user continues in the same browser session.","expect":{"currentSessionAlive":true,"otherSessionsAlive":false},"source":["code:internal/hub/api/h_accounts.go","cli:password_change","op:password_change"],"paths":["internal/hub/auth/local/admin.go","internal/hub/store/users_admin.go"],"test":"internal/hub/auth/local/admin_test.go::TestChangePasswordRevokesOtherSessionsOnly","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Concurrent password changes have one winning credential

- **WHEN** two requests try to change a local password using the same previous credential version
- **THEN** one succeeds and the other is refused as stale.

[Source](../../../internal/hub/auth/local/admin.go) · [TestConcurrentPasswordChangesHaveOneWinner](../../../internal/hub/auth/local/admin_test.go)

<!-- transition {"id":"hub-accounts.password-race","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"change-password","outcome":"concurrent-change","stay":"The successful credential version governs further password changes.","requires":["changed","concurrent-change"],"expect":{"successfulChanges":1,"losingChanges":1},"source":["code:internal/hub/auth/local/admin.go"],"paths":["internal/hub/store/users_admin.go"],"test":"internal/hub/auth/local/admin_test.go::TestConcurrentPasswordChangesHaveOneWinner","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Explicit keep choice is carried by reset operation

- **WHEN** an authorized reset request includes the explicit keep-API-keys argument
- **THEN** the account API passes that choice through to the password reset service.

[Source](../../../internal/hub/api/h_accounts.go) · [TestResetPasswordPassesKeepAPIKeysThroughTheAPI](../../../internal/hub/api/h_accounts_test.go)

<!-- transition {"id":"hub-accounts.keep-selected-keys","from":"hub-accounts.account-active","to":"hub-accounts.password-reset","actor":"admin","event":"reset-password-keeping-keys","outcome":"reset","expect":{"keepAPIKeysForwarded":true},"source":["code:internal/hub/api/h_accounts.go"],"paths":["internal/hub/auth/local/admin.go"],"test":"internal/hub/api/h_accounts_test.go::TestResetPasswordPassesKeepAPIKeysThroughTheAPI","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Save selected harness preferences

- **WHEN** a signed-in user changes its wanted harness preferences
- **THEN** the account preferences API persists and returns its selected harness list under that account.

[Source](../../../internal/hub/api/h_account_prefs.go) · [TestAccountPrefsSetWantedHarnesses](../../../internal/hub/api/h_account_prefs_test.go)

<!-- transition {"id":"hub-accounts.prefs","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"save-preferences","outcome":"saved","stay":"The user can change these preferences again.","expect":{"wantedHarnessesPersisted":true},"source":["code:internal/hub/api/h_account_prefs.go","cli:account_prefs_set","migration:hub/0026_user_prefs","op:account_prefs_set"],"paths":["internal/hub/store/user_prefs.go"],"test":"internal/hub/api/h_account_prefs_test.go::TestAccountPrefsSetWantedHarnesses","via":["test"],"logs":[],"noLog":"This preference probe checks only the account-scoped preference row."} -->

### Requirement: Issue and evaluate API keys within the current owner boundary

The Hub SHALL show a key secret only at issuance, store its hash and visible hint, enforce its current scope, owner and credential version, and immediately deny expired or revoked keys. A bound key SHALL be accepted only by its authenticated Worker call path.

#### Scenario: Key listing preserves hint and omits the secret

- **WHEN** an eligible signed-in issuer creates an API key for an owned Worker with selected actions
- **THEN** the result contains the secret once, the stored hash verifies it, and later list and audit output contain no secret.

[Source](../../../internal/hub/api/h_apikeys.go) · [TestCreateReturnsTheKeyOnceAndStoresOnlyHashAndHint](../../../internal/hub/auth/apikey/apikey_test.go)

<!-- transition {"id":"hub-accounts.issue-key","from":"hub.signed-in","to":"hub-accounts.key-live","actor":"browser-user","event":"create-api-key","outcome":"issued","expect":{"plaintextReturnedOnce":true,"storedHashMatches":true,"hintLength":8,"secretInAudit":false},"source":["code:internal/hub/api/h_apikeys.go","cli:apikey_create","hub:apikey","migration:hub/0007_api_keys","op:apikey_create","web:POST /api-keys"],"paths":["internal/hub/auth/apikey/apikey.go","internal/hub/store/apikeys.go"],"test":"internal/hub/auth/apikey/apikey_test.go::TestCreateReturnsTheKeyOnceAndStoresOnlyHashAndHint","via":["test"],"logs":["apikey.create@audit"]} -->

#### Scenario: Password reset fences a pending key creation

- **WHEN** the credential version changes after authentication and before the API key transaction
- **THEN** the key request returns unauthenticated and there is no stored key.

[Source](../../../internal/hub/auth/apikey/apikey.go) · [TestAKeyRequestAuthenticatedBeforeAPasswordResetCannotMintAKeyAfterIt](../../../internal/hub/auth/apikey/apikey_test.go)

<!-- transition {"id":"hub-accounts.issuance-race","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"create-api-key","outcome":"credentials-changed","stay":"The user needs current credentials for another request.","requires":["issued","credentials-changed","role-denied"],"expect":{"code":"unauthenticated","keyRows":0},"source":["code:internal/hub/auth/apikey/apikey.go"],"paths":["internal/hub/store/apikeys.go"],"test":"internal/hub/auth/apikey/apikey_test.go::TestAKeyRequestAuthenticatedBeforeAPasswordResetCannotMintAKeyAfterIt","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: A demoted issuer cannot create an everything key

- **WHEN** the key issuer's administrative grant has been removed
- **THEN** the Hub refuses creation of a Hub-wide key.

[Source](../../../internal/hub/auth/apikey/apikey.go) · [TestCreateRefusesEverythingForADemotedOrDeactivatedAdmin](../../../internal/hub/auth/apikey/apikey_test.go)

<!-- transition {"id":"hub-accounts.key-create-widening","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"create-api-key","outcome":"role-denied","stay":"A permitted scope can still be requested if the owner remains active.","expect":{"keyCreated":false},"source":["code:internal/hub/auth/apikey/apikey.go"],"paths":["internal/hub/auth/apikey/scope.go"],"test":"internal/hub/auth/apikey/apikey_test.go::TestCreateRefusesEverythingForADemotedOrDeactivatedAdmin","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Existing key shrinks on owner demotion

- **WHEN** the owner of a Hub-wide administrative key becomes a regular user
- **THEN** the same key loses manage, gets not_found for the other user's Worker and keeps authorized own-account read.

[Source](../../../internal/hub/auth/apikey/apikey.go) · [TestDemotingTheOwnerReducesTheKeyOnTheNextRequest](../../../internal/hub/auth/apikey/apikey_test.go)

<!-- transition {"id":"hub-accounts.key-demotion","from":"hub-accounts.key-live","to":"hub-accounts.key-live","actor":"key-holder","event":"use-key","outcome":"reduced","stay":"The key remains effective within its current owner-permission intersection.","expect":{"foreignWorker":"not_found","manage":"forbidden","ownRead":true},"source":["code:internal/hub/auth/apikey/apikey.go"],"paths":["internal/hub/authz/decide.go"],"test":"internal/hub/auth/apikey/apikey_test.go::TestDemotingTheOwnerReducesTheKeyOnTheNextRequest","via":["test"],"logs":[],"noLog":"The authorization probe directly reads current decisions and runs no operation handler."} -->

#### Scenario: Expiry instant invalidates a key

- **WHEN** a client authenticates with the bearer key exactly at its recorded expiry
- **THEN** the key is rejected as invalid.

[Source](../../../internal/hub/auth/apikey/apikey.go) · [TestExpiredKeyFailsAsInvalidAtTheExpiryInstant](../../../internal/hub/auth/apikey/apikey_test.go)

<!-- transition {"id":"hub-accounts.key-expiry","from":"hub-accounts.key-live","to":"hub-accounts.key-ended","actor":"key-holder","event":"use-key","outcome":"expired","end":true,"requires":["reduced","expired"],"expect":{"accepted":false},"source":["code:internal/hub/auth/apikey/apikey.go"],"paths":["internal/hub/store/apikeys.go"],"test":"internal/hub/auth/apikey/apikey_test.go::TestExpiredKeyFailsAsInvalidAtTheExpiryInstant","via":["test"],"logs":[],"noLog":"The service-level expiry probe performs no REST failed-bearer recording."} -->

#### Scenario: Revocation takes effect on the next authentication

- **WHEN** an authorized owner or administrator revokes an already issued key
- **THEN** new authentication using that key is immediately refused.

[Source](../../../internal/hub/auth/apikey/apikey.go) · [TestRevokedKeyFailsImmediately](../../../internal/hub/auth/apikey/apikey_test.go)

<!-- transition {"id":"hub-accounts.key-revoke","from":"hub-accounts.key-live","to":"hub-accounts.key-ended","actor":"key-owner","event":"revoke-key","outcome":"revoked","expect":{"revokedKeyAccepted":false},"source":["code:internal/hub/auth/apikey/apikey.go","cli:apikey_revoke","op:apikey_revoke","web:POST /api-keys/{id}/revoke"],"paths":["internal/hub/store/apikeys.go"],"test":"internal/hub/auth/apikey/apikey_test.go::TestRevokedKeyFailsImmediately","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Binding limits the connection using the key

- **WHEN** a Worker-bound key is presented by its named Worker and then by a different Worker
- **THEN** the named Worker may authenticate under scope and the other call is refused.

[Source](../../../internal/hub/auth/apikey/apikey.go) · [TestBoundKeyIsAcceptedOnlyOnItsWorkersCallStream](../../../internal/hub/auth/apikey/apikey_test.go)

<!-- transition {"id":"hub-accounts.bound-key","from":"hub-accounts.key-live","to":"hub-accounts.key-live","actor":"worker","event":"use-bound-key","outcome":"binding-enforced","stay":"The legitimate connection can continue using the key under its resource scope.","expect":{"matchingWorkerAccepted":true,"otherWorkerAccepted":false},"source":["code:internal/hub/auth/apikey/apikey.go"],"paths":["internal/hub/workers/callserver.go","internal/hub/api/auth.go"],"test":"internal/hub/auth/apikey/apikey_test.go::TestBoundKeyIsAcceptedOnlyOnItsWorkersCallStream","via":["test"],"logs":[],"noLog":"The binding probe directly invokes the call authenticator without running a mutation."} -->

#### Scenario: CLI login key may revoke itself only

- **WHEN** a CLI login key requests revocation of a different key and then its own key
- **THEN** the other key remains valid and subsequent use of the requesting key fails.

[Source](../../../internal/hub/auth/apikey/login.go) · [TestLoginKeyRevokesItselfOnly](../../../internal/hub/auth/apikey/login_test.go)

<!-- transition {"id":"hub-accounts.login-key-revoke","from":"hub-accounts.key-live","to":"hub-accounts.key-ended","actor":"key-holder","event":"self-revoke","outcome":"revoked","expect":{"otherKeyRemainsValid":true,"ownKeyRemainsValid":false},"source":["code:internal/hub/auth/apikey/login.go","migration:hub/0048_api_key_origin"],"paths":["internal/hub/auth/apikey/apikey.go"],"test":"internal/hub/auth/apikey/login_test.go::TestLoginKeyRevokesItselfOnly","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Bind act-as to one browser session and its current eligibility

An active administrator may start an explicit act-as period in its browser session. The Hub SHALL evaluate that period as the target and retain the original actor for audit. Expiry, permission loss and explicit stop SHALL end it.

#### Scenario: Act-as uses target authority and keeps the original actor

- **WHEN** an administrator starts act-as for an eligible target from its browser session without a duration
- **THEN** the session acts with the target's permission for one hour and retains the original actor.

[Source](../../../internal/hub/api/h_actas.go) · [TestStartActAsResolvesTheSessionAsTheTarget](../../../internal/hub/auth/session/actas_test.go)

<!-- transition {"id":"hub-accounts.act-as-start","from":"hub.signed-in","to":"hub-accounts.acting","actor":"browser-user","event":"start-act-as","outcome":"started","expect":{"principalKind":"act_as","durationSeconds":3600,"actorPreserved":true},"source":["code:internal/hub/api/h_actas.go","cli:act_as_start","hub:actas","migration:hub/0012_act_as","op:act_as_start","web:POST /admin/users/{id}/act-as"],"paths":["internal/hub/auth/session/actas.go","internal/hub/store/actas.go"],"test":"internal/hub/auth/session/actas_test.go::TestStartActAsResolvesTheSessionAsTheTarget","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Regular user has no act-as administration

- **WHEN** a non-administrator browser tries to start act-as
- **THEN** the request is refused before a delegation period is created.

[Source](../../../internal/hub/api/h_actas.go) · [TestActAsStartIsRefusedForNonAdminsBeforeTheHandlerRuns](../../../internal/hub/api/h_actas_test.go)

<!-- transition {"id":"hub-accounts.act-as-denied","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"start-act-as","outcome":"forbidden","stay":"The caller keeps its ordinary signed-in access.","requires":["started","forbidden"],"expect":{"delegationCreated":false},"source":["code:internal/hub/api/h_actas.go"],"paths":["internal/hub/auth/session/actas.go"],"test":"internal/hub/api/h_actas_test.go::TestActAsStartIsRefusedForNonAdminsBeforeTheHandlerRuns","via":["test"],"logs":["act_as_start@audit"]} -->

#### Scenario: Act-as expires at the stored deadline

- **WHEN** the next request resolves a browser act-as period exactly at expiration
- **THEN** the request is evaluated as the administrator again, the period is removed and one expiry event names actor and target.

[Source](../../../internal/hub/auth/session/actas.go) · [TestActAsEndsAutomaticallyAtExpiry](../../../internal/hub/auth/session/actas_test.go)

<!-- transition {"id":"hub-accounts.act-as-expired","from":"hub-accounts.acting","to":"hub.signed-in","actor":"browser-user","event":"resolve-act-as","outcome":"expired","expect":{"actsAsTarget":false,"actAsRows":0,"expiryAuditRows":1},"source":["code:internal/hub/auth/session/actas.go"],"paths":["internal/hub/store/actas.go"],"test":"internal/hub/auth/session/actas_test.go::TestActAsEndsAutomaticallyAtExpiry","via":["test"],"logs":["act_as.expire@audit"]} -->

#### Scenario: Failed expiry cleanup cannot revive target authority

- **WHEN** the act-as period expires and the database temporarily refuses cleanup
- **THEN** the next request has no delegated authority, and cleanup can succeed on a later request.

[Source](../../../internal/hub/auth/session/actas.go) · [TestExpiredActAsIsNeverServedEvenWhenTheCleanupFails](../../../internal/hub/auth/session/actas_test.go)

<!-- transition {"id":"hub-accounts.act-as-expiry-store-failure","from":"hub-accounts.acting","to":"hub-accounts.act-as-cleanup","actor":"browser-user","event":"resolve-act-as","outcome":"cleanup-pending","requires":["expired","cleanup-pending","target-inactive"],"expect":{"actsAsTarget":false,"cleanupRetried":true},"source":["code:internal/hub/auth/session/actas.go"],"paths":["internal/hub/store/actas.go"],"test":"internal/hub/auth/session/actas_test.go::TestExpiredActAsIsNeverServedEvenWhenTheCleanupFails","via":["test"],"logs":[],"noLog":"The failure leaves no successful expiry row until cleanup is retried."} -->

#### Scenario: Later cleanup removes the same expired period

- **WHEN** the expired period is resolved again after the database recovers
- **THEN** the old row disappears and one expiry audit exists.

[Source](../../../internal/hub/auth/session/actas.go) · [TestExpiredActAsIsNeverServedEvenWhenTheCleanupFails](../../../internal/hub/auth/session/actas_test.go)

<!-- transition {"id":"hub-accounts.act-as-cleanup-retry","from":"hub-accounts.act-as-cleanup","to":"hub.signed-in","actor":"browser-user","event":"retry-cleanup","outcome":"cleared","expect":{"actAsRows":0,"expiryAuditRows":1},"source":["code:internal/hub/auth/session/actas.go"],"paths":["internal/hub/store/actas.go"],"test":"internal/hub/auth/session/actas_test.go::TestExpiredActAsIsNeverServedEvenWhenTheCleanupFails","via":["test"],"logs":["act_as.expire@audit"]} -->

#### Scenario: Act-as ends when the target is no longer active

- **WHEN** the target account is deactivated during the delegated period
- **THEN** the next browser request no longer resolves as the target.

[Source](../../../internal/hub/auth/session/actas.go) · [TestActAsEndsWhenTheTargetIsDeactivated](../../../internal/hub/auth/session/actas_test.go)

<!-- transition {"id":"hub-accounts.act-as-target-deactivation","from":"hub-accounts.acting","to":"hub.signed-in","actor":"browser-user","event":"resolve-act-as","outcome":"target-inactive","expect":{"actsAsTarget":false},"source":["code:internal/hub/auth/session/actas.go"],"paths":["internal/hub/authz/decide.go"],"test":"internal/hub/auth/session/actas_test.go::TestActAsEndsWhenTheTargetIsDeactivated","via":["test"],"logs":["act_as.end@audit"]} -->

#### Scenario: Explicit stop returns to original administrator

- **WHEN** the administrator stops the delegated period from the same browser session
- **THEN** the next request uses the administrator's original principal.

[Source](../../../internal/hub/api/h_actas.go) · [TestStopActAs](../../../internal/hub/auth/session/actas_test.go)

<!-- transition {"id":"hub-accounts.act-as-stop","from":"hub-accounts.acting","to":"hub.signed-in","actor":"browser-user","event":"stop-act-as","outcome":"ended","expect":{"actsAsTarget":false},"source":["code:internal/hub/api/h_actas.go","cli:act_as_stop","op:act_as_stop"],"paths":["internal/hub/auth/session/actas.go"],"test":"internal/hub/auth/session/actas_test.go::TestStopActAs","via":["test"],"logs":["act_as_stop@audit"]} -->

#### Scenario: Administrator user list shows current accounts

- **WHEN** an eligible administrator opens the account administration list
- **THEN** the response lists accounts and provides the account creation action.

[Source](../../../internal/hub/web/page_users.go) · [TestUsersPageListsAccountsAndOffersCreation](../../../internal/hub/web/page_admin_test.go)

<!-- transition {"id":"hub-accounts.account-list","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"view-user-list","outcome":"listed","stay":"The administrator can select a listed account.","expect":{"accountsListed":true,"creationActionAvailable":true},"source":["code:internal/hub/web/page_users.go","cli:users_list","hub:adminops","op:users_list","web:GET /admin","web:GET /admin/users"],"paths":["internal/hub/api/h_accounts.go","internal/hub/auth/local/admin.go"],"test":"internal/hub/web/page_admin_test.go::TestUsersPageListsAccountsAndOffersCreation","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Administrator changes a non-final account role

- **WHEN** an authorized administrator selects another role for an eligible account
- **THEN** the operation stores that role and a subsequent user lookup uses it.

[Source](../../../internal/hub/auth/local/admin.go) · [TestSetRole](../../../internal/hub/auth/local/admin_test.go)

<!-- transition {"id":"hub-accounts.account-role","from":"hub-accounts.account-active","to":"hub-accounts.account-active","actor":"admin","event":"set-account-role","outcome":"changed","stay":"Future authorization reads the resulting role.","expect":{"roleChanged":true},"source":["code:internal/hub/auth/local/admin.go","cli:user_set_role","op:user_set_role","web:POST /admin/users/{id}/role"],"paths":["internal/hub/store/users_admin.go","internal/hub/api/h_accounts.go"],"test":"internal/hub/auth/local/admin_test.go::TestSetRole","via":["test"],"logs":["user.set_role@audit"]} -->

#### Scenario: Account panel uses the session's current identity

- **WHEN** a signed-in user opens its account page
- **THEN** the page displays information for the authenticated session without disclosing other accounts.

[Source](../../../internal/hub/web/page_account.go) · [TestAccountShowsOnlyWhatTheSessionKnows](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-accounts.account-prefs-read","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"view-account","outcome":"shown","stay":"The same user can change its account preferences.","expect":{"currentUserDisplayed":true,"foreignAccountsShown":false},"source":["code:internal/hub/web/page_account.go","cli:account_prefs","op:account_prefs","web:GET /account"],"paths":["internal/hub/api/h_account_prefs.go","internal/hub/store/user_prefs.go"],"test":"internal/hub/web/workbench_test.go::TestAccountShowsOnlyWhatTheSessionKnows","via":["test"],"logs":[],"noLog":"Rendering the account page does not change account records."} -->

#### Scenario: Harness preference selection submits an account-scoped change

- **WHEN** the user changes its chosen harness preferences from the harnesses page
- **THEN** the page routes the selection to the account preferences operation and can request the supported fresh inventory scan.

[Source](../../../internal/hub/web/page_harnesses.go) · [TestHarnessesSaveChoiceAndScan](../../../internal/hub/web/page_harnesses_test.go)

<!-- transition {"id":"hub-accounts.harness-pref-form","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"save-harness-choice","outcome":"submitted","stay":"The same account can revise choices or scan again.","expect":{"prefsOperationCalled":true,"scanOffered":true},"source":["code:internal/hub/web/page_harnesses.go","migration:hub/0031_user_prefs_harnesses","web:GET /harnesses","web:POST /harnesses/{action}"],"paths":["internal/hub/api/h_account_prefs.go"],"test":"internal/hub/web/page_harnesses_test.go::TestHarnessesSaveChoiceAndScan","via":["test"],"logs":[],"noLog":"The web fixture verifies the typed operation arguments without a backing account mutation."} -->

#### Scenario: Key listing is scoped and shows expiry or revocation status

- **WHEN** an authorized caller lists its API keys including revoked and expired credentials
- **THEN** the Hub exposes the credentials' status and hint without returning key secrets.

[Source](../../../internal/hub/auth/apikey/apikey.go) · [TestListShowsRevokedAndExpiredKeysWithTheirState](../../../internal/hub/auth/apikey/apikey_test.go)

<!-- transition {"id":"hub-accounts.key-list","from":"hub-accounts.key-live","to":"hub-accounts.key-live","actor":"key-owner","event":"list-keys","outcome":"listed","stay":"Listing does not consume any key.","expect":{"revokedStateVisible":true,"expiredStateVisible":true,"secretReturned":false},"source":["code:internal/hub/auth/apikey/apikey.go","cli:apikey_list","migration:hub/0014_api_key_last_used","op:apikey_list","web:GET /api-keys"],"paths":["internal/hub/api/h_apikeys.go","internal/hub/web/page_apikeys.go"],"test":"internal/hub/auth/apikey/apikey_test.go::TestListShowsRevokedAndExpiredKeysWithTheirState","via":["test"],"logs":[],"noLog":"This key inventory read writes no key issue or revocation record."} -->

#### Scenario: Session preference form belongs to the current account

- **WHEN** a signed-in browser opens the current Account session preferences and later submits the form for its current effective user
- **THEN** the Hub submits the selected hidden-session preference, and a form for a different account submits no mutation.

[Source](../../../internal/hub/web/page_account.go) · [TestAccountSessionsCardReadsAndSavesThePreference](../../../internal/hub/web/page_hidden_sessions_test.go)

<!-- transition {"id":"hub-accounts.account-session-preference","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"save-session-preference","outcome":"scoped","stay":"The person may reload the form after its account context changes.","expect":{"ownPreferenceOperationCalls":1,"foreignPreferenceOperationCalls":0},"source":["code:internal/hub/web/page_account.go","web:POST /account/sessions"],"paths":["internal/hub/api/h_account_prefs.go","internal/hub/store/user_prefs.go"],"test":"internal/hub/web/page_hidden_sessions_test.go::TestAccountSessionsCardReadsAndSavesThePreference","via":["test"],"logs":[],"noLog":"The fixture checks the typed API call and does not change a real user record."} -->
