# Hub identity Specification

## Purpose

The Hub manages a durable signing root and operational signing certificate for its public identity. Browser administration and local commands protect changes and share the same identity service.

## Requirements

### Requirement: Recover the signing identity from durable state

The Hub SHALL serve a Worker identity only with a confirmed, usable operational certificate. It SHALL recover known bootstrap and interrupted key transitions from the recorded state and matching key material.

#### Scenario: Fresh Hub starts with no signing certificate

- **WHEN** the identity service starts with a new data directory
- **THEN** its state is pristine and requesting a serving snapshot fails.

[Source](../../../internal/hub/hubid/recover.go) · [TestPristineStartsInB0AndServesNothing](../../../internal/hub/hubid/service_test.go)

<!-- transition {"id":"hub-identity.pristine","from":"hub-identity.startup","to":"hub-identity.pristine","actor":"hub","event":"recover-identity","outcome":"pristine","entry":true,"expect":{"state":"B0","snapshotAvailable":false},"source":["code:internal/hub/hubid/recover.go","hub:hubid"],"paths":["internal/hub/hubid/service.go"],"test":"internal/hub/hubid/service_test.go::TestPristineStartsInB0AndServesNothing","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured.","requires":["pristine","plain"]} -->

#### Scenario: Existing plain root is recognised

- **WHEN** startup finds a valid legacy root key with no identity row
- **THEN** the Hub records the matching plain root and starts in the migrated state.

[Source](../../../internal/hub/hubid/recover.go) · [TestKeyFileWithoutARowIsRecordedAsB1](../../../internal/hub/hubid/migration_test.go)

<!-- transition {"id":"hub-identity.plain-migration","from":"hub-identity.startup","to":"hub-identity.plain","actor":"hub","event":"recover-identity","outcome":"plain","expect":{"state":"B1","rootMatchesKeyFile":true},"source":["code:internal/hub/hubid/recover.go"],"paths":["internal/hub/store/identity_v2.go"],"test":"internal/hub/hubid/migration_test.go::TestKeyFileWithoutARowIsRecordedAsB1","via":["test"],"logs":[],"noLog":"Migration establishes the legacy row before an administrator invokes an identity operation."} -->

#### Scenario: Set the first passphrase and certificate

- **WHEN** an authorized administrator supplies a valid matching passphrase on a pristine Hub
- **THEN** the Hub seals the root, issues an operational certificate and serves the new generation.

[Source](../../../internal/hub/hubid/api.go) · [TestSetPassphraseFromB0](../../../internal/hub/hubid/service_test.go)

<!-- transition {"id":"hub-identity.bootstrap","from":"hub-identity.pristine","to":"hub-identity.established","actor":"admin","event":"set-passphrase","outcome":"issued","expect":{"state":"B3","rootSealed":true,"certificateAvailable":true},"source":["code:internal/hub/hubid/api.go","http:POST /v1/identity/set-passphrase","migration:hub/0021_hub_identity_v2","op:hub_identity_set_passphrase"],"paths":["internal/hub/hubid/activate.go"],"test":"internal/hub/hubid/service_test.go::TestSetPassphraseFromB0","via":["test"],"logs":["hub_identity.passphrase_set@audit","hub_identity.reissue@audit"]} -->

#### Scenario: Seal a migrated root

- **WHEN** an authorized administrator sets a passphrase for a migrated plain identity
- **THEN** the Hub preserves the root public key, seals it and issues an operational certificate.

[Source](../../../internal/hub/hubid/api.go) · [TestSetPassphraseFromB1KeepsTheIdentity](../../../internal/hub/hubid/service_test.go)

<!-- transition {"id":"hub-identity.seal-plain","from":"hub-identity.plain","to":"hub-identity.established","actor":"admin","event":"set-passphrase","outcome":"sealed","expect":{"state":"B3","rootUnchanged":true,"certificateAvailable":true},"source":["code:internal/hub/hubid/api.go"],"paths":["internal/hub/hubid/activate.go"],"test":"internal/hub/hubid/service_test.go::TestSetPassphraseFromB1KeepsTheIdentity","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: First certificate cannot serve before confirmation

- **WHEN** the first identity operation commits its database update and confirmation fails
- **THEN** the operation reports an unconfirmed durable state, the generation stays at its pre-activation value and no certificate is served.

[Source](../../../internal/hub/hubid/activate.go) · [TestUnconfirmedFirstCertificateCompletesOnRetryWithOneGenerationBump](../../../internal/hub/hubid/round3_test.go)

<!-- transition {"id":"hub-identity.pending-durability","from":"hub-identity.pristine","to":"hub-identity.unconfirmed","actor":"admin","event":"set-passphrase","outcome":"unconfirmed","requires":["issued","unconfirmed"],"expect":{"state":"B2","generation":1,"snapshotAvailable":false},"source":["code:internal/hub/hubid/activate.go"],"paths":["internal/hub/hubid/ops.go"],"test":"internal/hub/hubid/round3_test.go::TestUnconfirmedFirstCertificateCompletesOnRetryWithOneGenerationBump","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Retry completes the same issuance

- **WHEN** the same first passphrase operation is retried after durability is restored
- **THEN** the committed certificate becomes current with a single generation increment and no second serial.

[Source](../../../internal/hub/hubid/ops.go) · [TestUnconfirmedFirstCertificateCompletesOnRetryWithOneGenerationBump](../../../internal/hub/hubid/round3_test.go)

<!-- transition {"id":"hub-identity.resume-known-certificate","from":"hub-identity.unconfirmed","to":"hub-identity.established","actor":"admin","event":"retry-set-passphrase","outcome":"resumed","expect":{"state":"B3","generation":2,"additionalSerials":0,"snapshotAvailable":true},"source":["code:internal/hub/hubid/ops.go"],"paths":["internal/hub/hubid/activate.go"],"test":"internal/hub/hubid/round3_test.go::TestUnconfirmedFirstCertificateCompletesOnRetryWithOneGenerationBump","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Reopening recovers committed keys

- **WHEN** the process reopens the data directory after the key activation commit was interrupted
- **THEN** the Hub reconciles key files to the committed certificate and serves that certificate.

[Source](../../../internal/hub/hubid/recover.go) · [TestRealReopenRecoveryKeepsTheCommit](../../../internal/hub/hubid/round2_test.go)

<!-- transition {"id":"hub-identity.rename-recovery","from":"hub-identity.interrupted","to":"hub-identity.established","actor":"hub","event":"reopen","outcome":"recovered","entry":true,"expect":{"committedSerialRecovered":true},"source":["code:internal/hub/hubid/recover.go"],"paths":["internal/hub/hubid/activate.go","internal/hub/store/identity_v2.go"],"test":"internal/hub/hubid/round2_test.go::TestRealReopenRecoveryKeepsTheCommit","via":["test"],"logs":[],"noLog":"Startup reconciliation finishes the stored operation without a second administrator request."} -->

#### Scenario: Fail closed when required key material is unusable

- **WHEN** startup cannot find valid material matching the recorded identity state
- **THEN** the identity service fails startup and does not serve the damaged state.

[Source](../../../internal/hub/hubid/recover.go) · [TestFailClosedStates](../../../internal/hub/hubid/crash_test.go)

<!-- transition {"id":"hub-identity.missing-material","from":"hub-identity.interrupted","to":"hub-identity.refused-startup","actor":"hub","event":"reopen","outcome":"refused","end":true,"requires":["recovered","refused"],"expect":{"startupSucceeded":false},"source":["code:internal/hub/hubid/recover.go"],"paths":["internal/hub/hubid/files.go"],"test":"internal/hub/hubid/crash_test.go::TestFailClosedStates","via":["test"],"logs":[],"noLog":"No identity change is accepted in the failed process startup."} -->

### Requirement: Authorize sensitive operations before opening the root

Browser passphrase operations SHALL require a fresh authorized administrator session acting as itself, session-bound CSRF, an origin check and the supported HTTPS/proxy check. The local admin socket SHALL authorize by filesystem and operating-system peer credentials. The passphrase attempt budget SHALL be independent for browser and local command use.

#### Scenario: Stale administrator session requires reauthentication

- **WHEN** an administrator requests reissue with a session authenticated six minutes earlier
- **THEN** the Hub returns reauth_required, and the certificate serial and passphrase failure count remain unchanged.

[Source](../../../internal/hub/api/h_hub_identity.go) · [TestIdentityOperationsAuthorizationMatrix](../../../internal/hub/server/mod_hub_identity_test.go)

<!-- transition {"id":"hub-identity.stale-browser","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-caller","event":"identity-reissue","outcome":"reauth-required","stay":"The same session can reauthenticate before retrying.","requires":["reauth-required","forbidden","issued"],"expect":{"status":403,"code":"reauth_required","webFailures":0,"serialUnchanged":true},"source":["code:internal/hub/api/h_hub_identity.go"],"paths":["internal/hub/auth/session/session.go"],"test":"internal/hub/server/mod_hub_identity_test.go::TestIdentityOperationsAuthorizationMatrix","via":["test"],"logs":[],"noLog":"Freshness fails before the identity service records a passphrase attempt."} -->

#### Scenario: Fresh non-administrator session is refused

- **WHEN** a freshly authenticated non-administrator requests reissue
- **THEN** the Hub returns forbidden and does not issue a new serial.

[Source](../../../internal/hub/api/h_hub_identity.go) · [TestIdentityOperationsAuthorizationMatrix](../../../internal/hub/server/mod_hub_identity_test.go)

<!-- transition {"id":"hub-identity.non-admin","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-caller","event":"identity-reissue","outcome":"forbidden","stay":"Normal signed-in access continues while the operation is refused.","expect":{"status":403,"code":"forbidden","serialUnchanged":true},"source":["code:internal/hub/api/h_hub_identity.go"],"paths":["internal/hub/api/dispatch.go"],"test":"internal/hub/server/mod_hub_identity_test.go::TestIdentityOperationsAuthorizationMatrix","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Fresh administrator can reissue

- **WHEN** an authorized browser administrator requests reissue four minutes after reauthentication
- **THEN** the Hub accepts the request and identifies the administrator on the identity audit row.

[Source](../../../internal/hub/api/h_hub_identity.go) · [TestIdentityOperationsAuthorizationMatrix](../../../internal/hub/server/mod_hub_identity_test.go)

<!-- transition {"id":"hub-identity.fresh-browser","from":"hub.signed-in","to":"hub-identity.established","actor":"browser-caller","event":"identity-reissue","outcome":"issued","expect":{"status":200,"kind":"reissue","channel":"ui"},"source":["code:internal/hub/api/h_hub_identity.go","hub:hub_identity","op:hub_identity_reissue"],"paths":["internal/hub/hubid/api.go"],"test":"internal/hub/server/mod_hub_identity_test.go::TestIdentityOperationsAuthorizationMatrix","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Manage key can read status and cannot mutate identity

- **WHEN** a Hub-wide manage key queries identity status and submits an identity mutation
- **THEN** the status query succeeds and the mutation is forbidden.

[Source](../../../internal/hub/api/h_hub_identity.go) · [TestIdentityOperationsAuthorizationMatrix](../../../internal/hub/server/mod_hub_identity_test.go)

<!-- transition {"id":"hub-identity.api-key","from":"hub-identity.key","to":"hub-identity.key","actor":"key-holder","event":"query-and-mutate","outcome":"read-only","entry":true,"stay":"Status can be queried again with the same scope.","expect":{"statusRead":200,"mutation":403},"source":["code:internal/hub/api/h_hub_identity.go"],"paths":["internal/hub/api/dispatch.go"],"test":"internal/hub/server/mod_hub_identity_test.go::TestIdentityOperationsAuthorizationMatrix","via":["test"],"logs":[],"noLog":"The status read and the session-only credential rejection do not invoke an identity mutation."} -->

#### Scenario: Browser origin and CSRF are checked

- **WHEN** a browser administrator submits a mutation from a foreign origin or without the session CSRF proof
- **THEN** the Hub refuses the requested identity change.

[Source](../../../internal/hub/api/h_hub_identity.go) · [TestIdentityCSRFAndSameOriginRules](../../../internal/hub/server/mod_hub_identity_test.go)

<!-- transition {"id":"hub-identity.origin","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"submit-untrusted-identity-request","outcome":"forbidden","stay":"The administrator can resubmit from a valid page and session.","expect":{"status":403},"source":["code:internal/hub/api/h_hub_identity.go"],"paths":["internal/hub/api/auth.go"],"test":"internal/hub/server/mod_hub_identity_test.go::TestIdentityCSRFAndSameOriginRules","via":["test"],"logs":[],"noLog":"The request does not reach the passphrase service."} -->

#### Scenario: HTTPS proxy exception is an explicit request

- **WHEN** an administrator behind an unrecognised HTTPS proxy submits a same-host browser identity request
- **THEN** the initial request receives tls_required, and the guarded confirmation can allow the otherwise valid request.

[Source](../../../internal/hub/api/h_hub_identity.go) · [TestIdentityTrustedProxyConfirmation](../../../internal/hub/server/mod_hub_identity_test.go)

<!-- transition {"id":"hub-identity.proxy","from":"hub.signed-in","to":"hub-identity.established","actor":"admin","event":"confirm-identity-proxy","outcome":"accepted","expect":{"beforeConfirmation":"tls_required","afterConfirmation":200},"source":["code:internal/hub/api/h_hub_identity.go"],"paths":["internal/hub/server/publicurl.go"],"test":"internal/hub/server/mod_hub_identity_test.go::TestIdentityTrustedProxyConfirmation","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Local socket identifies the operating-system peer

- **WHEN** the Hub user or root calls the local identity socket
- **THEN** the service receives channel cli and an actor derived from the kernel peer identity.

[Source](../../../internal/hub/adminsock/server.go) · [TestTheActorComesFromThePeerCredentialsNotFromTheClient](../../../internal/hub/adminsock/server_test.go)

<!-- transition {"id":"hub-identity.peer-credentials","from":"hub-identity.socket","to":"hub-identity.established","actor":"local-operator","event":"call-identity","outcome":"admitted","entry":true,"expect":{"channel":"cli","peerDeterminesActor":true},"source":["code:internal/hub/adminsock/server.go","http:POST /v1/identity/reissue"],"paths":["internal/hub/adminsock/peercred_linux.go"],"test":"internal/hub/adminsock/server_test.go::TestTheActorComesFromThePeerCredentialsNotFromTheClient","via":["test"],"logs":[],"noLog":"The actor probe checks the identity delivered to the fake operation service."} -->

#### Scenario: Local socket refuses a foreign operating-system peer

- **WHEN** a peer with a different non-root UID connects
- **THEN** the service refuses the peer before handing any operations to the identity service.

[Source](../../../internal/hub/adminsock/server.go) · [TestOnlyTheHubsUserAndRootAreServed](../../../internal/hub/adminsock/server_test.go)

<!-- transition {"id":"hub-identity.foreign-peer","from":"hub-identity.socket","to":"hub-identity.foreign-peer-refused","actor":"local-operator","event":"call-identity","outcome":"refused","end":true,"requires":["admitted","refused"],"expect":{"serviceReached":false},"source":["code:internal/hub/adminsock/server.go"],"paths":["internal/hub/adminsock/listen_unix.go"],"test":"internal/hub/adminsock/server_test.go::TestOnlyTheHubsUserAndRootAreServed","via":["test"],"logs":[],"noLog":"The peer gate refuses the connection ahead of application audit."} -->

#### Scenario: Incorrect passphrase has a generic result

- **WHEN** an otherwise authorized operation uses the wrong passphrase
- **THEN** the Hub reports the generic passphrase error without changing the identity.

[Source](../../../internal/hub/hubid/ops.go) · [TestWrongPassphraseIsOneGenericAnswer](../../../internal/hub/hubid/service_test.go)

<!-- transition {"id":"hub-identity.wrong-passphrase","from":"hub-identity.established","to":"hub-identity.established","actor":"admin","event":"open-root","outcome":"invalid","stay":"Another operation is possible subject to the current scope budget.","expect":{"code":"passphrase_invalid","identityChanged":false},"source":["code:internal/hub/hubid/ops.go"],"paths":["internal/hub/hubid/sealer.go"],"test":"internal/hub/hubid/service_test.go::TestWrongPassphraseIsOneGenericAnswer","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Unconfirmed failure locks the affected scope

- **WHEN** the Hub cannot confirm durable recording of a passphrase failure
- **THEN** the affected scope refuses another attempt until its pending failure is settled.

[Source](../../../internal/hub/hubid/ops.go) · [TestAFailureThatCannotBeConfirmedLocksTheScopeUntilItIs](../../../internal/hub/hubid/round2_test.go)

<!-- transition {"id":"hub-identity.uncertain-failure","from":"hub-identity.established","to":"hub-identity.scope-held","actor":"admin","event":"open-root","outcome":"unconfirmed","requires":["invalid","unconfirmed"],"expect":{"scopeHeld":true},"source":["code:internal/hub/hubid/ops.go"],"paths":["internal/hub/store/identity_v2.go"],"test":"internal/hub/hubid/round2_test.go::TestAFailureThatCannotBeConfirmedLocksTheScopeUntilItIs","via":["test"],"logs":[],"noLog":"The locked attempt adds no second confirmed passphrase failure."} -->

#### Scenario: Restart recounts pending failure exactly once

- **WHEN** the Hub restarts with a pending failure record after four earlier failed attempts
- **THEN** the recovered count reaches five and the affected scope is locked.

[Source](../../../internal/hub/hubid/ops.go) · [TestRestartAfterAFailedFailureRecordLocksAtTheFifth](../../../internal/hub/hubid/round3_test.go)

<!-- transition {"id":"hub-identity.settle-failure","from":"hub-identity.scope-held","to":"hub-identity.established","actor":"hub","event":"reconcile-failure","outcome":"locked","expect":{"failures":5,"scopeLocked":true},"source":["code:internal/hub/hubid/ops.go"],"paths":["internal/hub/hubid/recover.go"],"test":"internal/hub/hubid/round3_test.go::TestRestartAfterAFailedFailureRecordLocksAtTheFifth","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Browser lockout leaves the local command scope available

- **WHEN** the browser passphrase scope is locked while the local command scope is clear
- **THEN** browser status exposes the lock and the authorized local command can proceed.

[Source](../../../internal/hub/hubid/ops.go) · [TestIdentityLockoutIsShownAndTheWebLockDoesNotBlockTheCommand](../../../internal/hub/server/mod_hub_identity_test.go)

<!-- transition {"id":"hub-identity.cli-independent","from":"hub-identity.established","to":"hub-identity.established","actor":"local-operator","event":"reissue-under-web-lock","outcome":"issued","stay":"The new certificate is established and the web budget keeps its own state.","expect":{"webLocked":true,"cliSucceeded":true},"source":["code:internal/hub/hubid/ops.go"],"paths":["internal/hub/hubid/status.go","internal/hub/adminsock/server.go"],"test":"internal/hub/server/mod_hub_identity_test.go::TestIdentityLockoutIsShownAndTheWebLockDoesNotBlockTheCommand","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Rotate and expire the operational identity

The Hub SHALL use increasing certificate serials. Reissue SHALL preserve the root and refresh the operational key, root rotation SHALL publish the signed transition, and resealing SHALL preserve the operational certificate. Expiry and activation SHALL fence old connections and stale timers.

#### Scenario: Reissue rotates the operational signing key

- **WHEN** an administrator reissues a certificate for an established identity
- **THEN** the root is retained, the operational key changes and the new serial exceeds the previous serial.

[Source](../../../internal/hub/hubid/api.go) · [TestReissueIsRotationOfTheOperationalKey](../../../internal/hub/hubid/service_test.go)

<!-- transition {"id":"hub-identity.reissue","from":"hub-identity.established","to":"hub-identity.established","actor":"admin","event":"reissue","outcome":"issued","stay":"The new pair replaces the previous serving generation.","expect":{"rootUnchanged":true,"opKeyChanged":true,"serialIncreased":true},"source":["code:internal/hub/hubid/api.go"],"paths":["internal/hub/hubid/activate.go","internal/hub/hubid/ops.go"],"test":"internal/hub/hubid/service_test.go::TestReissueIsRotationOfTheOperationalKey","via":["test"],"logs":["hub_identity.reissue@audit"]} -->

#### Scenario: Root rotation records a signed transition

- **WHEN** an administrator confirms a master-key rotation with the current passphrase and new matching passphrase
- **THEN** the Hub installs a new root, records the signed transition and issues its operational certificate.

[Source](../../../internal/hub/hubid/api.go) · [TestRotateMasterFollowsTheChain](../../../internal/hub/hubid/service_test.go)

<!-- transition {"id":"hub-identity.rotate","from":"hub-identity.established","to":"hub-identity.established","actor":"admin","event":"rotate-root","outcome":"rotated","stay":"The Hub continues with the new serving root.","expect":{"rootChanged":true,"transitionVerifies":true},"source":["code:internal/hub/hubid/api.go","http:POST /v1/identity/rotate-master","op:hub_identity_rotate"],"paths":["internal/hub/hubid/activate.go","internal/hub/store/transitions.go"],"test":"internal/hub/hubid/service_test.go::TestRotateMasterFollowsTheChain","via":["test"],"logs":["hub_identity.rotate@audit"]} -->

#### Scenario: Change passphrase keeps the serving identity

- **WHEN** an administrator changes the root passphrase with valid current and new credentials
- **THEN** the root key and certificate serial remain the same and the new passphrase opens the root.

[Source](../../../internal/hub/hubid/api.go) · [TestChangePassphraseKeepsEverythingElse](../../../internal/hub/hubid/service_test.go)

<!-- transition {"id":"hub-identity.reseal","from":"hub-identity.established","to":"hub-identity.established","actor":"admin","event":"change-passphrase","outcome":"resealed","stay":"The next operation uses the re-sealed root.","expect":{"rootUnchanged":true,"serialUnchanged":true,"newPassphraseWorks":true},"source":["code:internal/hub/hubid/api.go","http:POST /v1/identity/change-passphrase","op:hub_identity_change_passphrase"],"paths":["internal/hub/hubid/activate.go"],"test":"internal/hub/hubid/service_test.go::TestChangePassphraseKeepsEverythingElse","via":["test"],"logs":["hub_identity.passphrase_change@audit"]} -->

#### Scenario: Certificate expiry ends connected sessions

- **WHEN** the exact active certificate reaches its expiration time
- **THEN** the service stops admitting its generation and connected sessions close.

[Source](../../../internal/hub/hubid/status.go) · [TestExpiryTimerClosesSessionsAtNotAfterAndRearmsAfterReissue](../../../internal/hub/server/mod_hubid_timer_test.go)

<!-- transition {"id":"hub-identity.expire","from":"hub-identity.established","to":"hub-identity.expired","actor":"hub","event":"certificate-expiry","outcome":"closed","expect":{"activeGenerationAdmitted":false,"sessionsClosed":true},"source":["code:internal/hub/hubid/status.go"],"paths":["internal/hub/hubid/service.go","internal/hub/server/mod_hubid.go"],"test":"internal/hub/server/mod_hubid_timer_test.go::TestExpiryTimerClosesSessionsAtNotAfterAndRearmsAfterReissue","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Reissue after expiry restores admission

- **WHEN** an administrator reissues following the expiration of the active certificate
- **THEN** the Hub admits the fresh certificate and arms its expiry timer.

[Source](../../../internal/hub/server/mod_hubid.go) · [TestExpiryTimerClosesSessionsAtNotAfterAndRearmsAfterReissue](../../../internal/hub/server/mod_hubid_timer_test.go)

<!-- transition {"id":"hub-identity.reissue-expired","from":"hub-identity.expired","to":"hub-identity.established","actor":"admin","event":"reissue","outcome":"restored","expect":{"freshCertificateAdmitted":true,"timerRearmed":true},"source":["code:internal/hub/server/mod_hubid.go"],"paths":["internal/hub/hubid/api.go","internal/hub/hubid/status.go"],"test":"internal/hub/server/mod_hubid_timer_test.go::TestExpiryTimerClosesSessionsAtNotAfterAndRearmsAfterReissue","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: An old timer cannot close a new certificate

- **WHEN** the old expiry check races in-flight reissue and observes a superseded serial
- **THEN** the current operational generation remains admitted.

[Source](../../../internal/hub/hubid/status.go) · [TestReissueRacingAnExpiryTickIsNotClosedByTheTick](../../../internal/hub/hubid/round2_test.go)

<!-- transition {"id":"hub-identity.old-timer","from":"hub-identity.established","to":"hub-identity.established","actor":"hub","event":"certificate-expiry","outcome":"stale-timer","stay":"The current certificate is governed by its own timer.","requires":["closed","stale-timer"],"expect":{"newGenerationAdmitted":true},"source":["code:internal/hub/hubid/status.go"],"paths":["internal/hub/store/identity_v2.go"],"test":"internal/hub/hubid/round2_test.go::TestReissueRacingAnExpiryTickIsNotClosedByTheTick","via":["test"],"logs":[],"noLog":"The stale timer cannot record a current-certificate expiry."} -->

#### Scenario: Identity page presents only operations fitting the current state

- **WHEN** a signed-in administrator opens the Hub identity page
- **THEN** the page shows the current identity state and offers the actions permitted in that state.

[Source](../../../internal/hub/web/page_identity.go) · [TestIdentityPageShowsTheStateAndOnlyTheButtonsThatFit](../../../internal/hub/web/page_identity_test.go)

<!-- transition {"id":"hub-identity.identity-status-page","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"inspect-hub-identity","outcome":"shown","stay":"Status can be inspected after the next key transition.","expect":{"stateVisible":true,"actionsMatchState":true},"source":["code:internal/hub/web/page_identity.go","cli:hub_identity_status","op:hub_identity_status","web:GET /admin/identity"],"paths":["internal/hub/api/h_hub_identity.go","internal/hub/hubid/status.go"],"test":"internal/hub/web/page_identity_test.go::TestIdentityPageShowsTheStateAndOnlyTheButtonsThatFit","via":["test"],"logs":[],"noLog":"The read-only status page does not request a passphrase operation."} -->

#### Scenario: Local status is served under the operating-system peer identity

- **WHEN** an allowed local peer requests identity status on the private socket
- **THEN** the local HTTP service gives the response from the identity status operation.

[Source](../../../internal/hub/adminsock/server.go) · [TestEveryCommandReachesItsOperationWithTheCLIChannel](../../../internal/hub/adminsock/server_test.go)

<!-- transition {"id":"hub-identity.socket-status","from":"hub-identity.socket","to":"hub-identity.socket","actor":"local-operator","event":"inspect-hub-identity","outcome":"shown","stay":"The same authorized peer can make a later status request.","expect":{"statusOperationReached":true,"channel":"cli"},"source":["code:internal/hub/adminsock/server.go","http:GET /v1/identity/status"],"paths":["internal/hub/api/h_hub_identity.go"],"test":"internal/hub/adminsock/server_test.go::TestEveryCommandReachesItsOperationWithTheCLIChannel","via":["test"],"logs":[],"noLog":"The status-read part of the socket test does not perform an identity alteration."} -->
