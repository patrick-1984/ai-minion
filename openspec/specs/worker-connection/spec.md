# Native Worker connection and recovery Specification

## Purpose

The native Worker maintains its outbound Hub connection, applies verified welcomes and handles loss, retirement and explicit local control. The connection is tied to the enrollment generation that authenticated it.

## Requirements

### Requirement: Connect only with current enrollment and an accepted welcome

The Worker SHALL load the current paired Hub identity before dialing and use fresh operation and feature advertisements. A connector without paired state or Hub address SHALL stay idle. A valid welcome SHALL be persisted and locally enforceable before normal handlers run.

#### Scenario: Worker without a Hub or enrollment remains idle

- **WHEN** the connector starts without a Hub address or without an enrolled identity
- **THEN** it stays idle without a dial attempt.

[Source](../../../internal/worker/agent/connector.go) · [TestIdleWithoutAHubUrlOrWithoutEnrollment](../../../internal/worker/agent/connector_test.go)

<!-- transition {"id":"worker-connection.idle","from":"worker.ready","to":"worker.ready","actor":"worker","event":"start-connector","outcome":"idle","stay":"Waiting for normal configuration or enrollment is deliberate.","expect":{"state":"idle","dialAttempts":0},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/worker/agent/mod_connector.go"],"test":"internal/worker/agent/connector_test.go::TestIdleWithoutAHubUrlOrWithoutEnrollment","via":["test"],"logs":[],"noLog":"The idle probe checks absence of outbound connection activity."} -->

#### Scenario: Persist a valid welcome before normal serving

- **WHEN** the Worker connects to its pinned Hub and receives an admissible approved welcome
- **THEN** its stored identity reflects the welcome, current restrictions apply and the link serves operations.

[Source](../../../internal/worker/agent/connector.go) · [TestWelcomeStoresDataAppliesPolicyAndLogsWithoutSecrets](../../../internal/worker/agent/connector_test.go)

<!-- transition {"id":"worker-connection.connect","from":"worker.ready","to":"worker.connected","actor":"worker","event":"start-connector","outcome":"connected","expect":{"welcomeStored":true,"hubPolicyApplied":true,"connected":true},"source":["code:internal/worker/agent/connector.go","desktop:connector","frame:welcome","worker:connector"],"paths":["internal/worker/agent/connector_transport.go","internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/connector_test.go::TestWelcomeStoresDataAppliesPolicyAndLogsWithoutSecrets","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Pending welcome does not start event and turn handlers

- **WHEN** the authenticated Hub sends its pending approval welcome
- **THEN** the Worker reports pending and omits the regular event and turn handlers for that connection.

[Source](../../../internal/worker/agent/connector.go) · [TestPendingWelcomeDoesNotStartTheEventAndTurnHandlers](../../../internal/worker/agent/connector_test.go)

<!-- transition {"id":"worker-connection.pending","from":"worker.ready","to":"worker-connection.link-pending","actor":"worker","event":"start-connector","outcome":"pending-approval","expect":{"pending":true,"eventHandlerStarts":0,"turnHandlerStarts":0},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/worker/agent/mod_connector.go"],"test":"internal/worker/agent/connector_test.go::TestPendingWelcomeDoesNotStartTheEventAndTurnHandlers","via":["test"],"logs":[],"noLog":"The handler counters measure restricted pending work before approval."} -->

#### Scenario: Approved reconnect opens regular operations

- **WHEN** the Hub approves a pending Worker and the native Worker reconnects under its enrolled identity
- **THEN** the approved connection admits the advertised operations and calls.

[Source](../../../internal/worker/agent/connector.go) · [TestApprovalEnablesOpsAndCallsAfterTheReconnect](../../../internal/hub/workers/pending_test.go)

<!-- transition {"id":"worker-connection.approval-reconnect","from":"worker-connection.link-pending","to":"worker.connected","actor":"worker","event":"reconnect-approved","outcome":"connected","expect":{"pending":false,"operationsAllowed":true,"callsAllowed":true},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/hub/workers/approve.go","internal/hub/workers/connect.go"],"test":"internal/hub/workers/pending_test.go::TestApprovalEnablesOpsAndCallsAfterTheReconnect","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Welcome missing Worker ID is refused

- **WHEN** the authenticated peer sends a welcome without a Worker identifier
- **THEN** the Worker closes the link and does not accept the welcome.

[Source](../../../internal/worker/agent/connector.go) · [TestWelcomeWithoutWorkerIdIsRefused](../../../internal/worker/agent/connector_test.go)

<!-- transition {"id":"worker-connection.invalid-welcome","from":"worker.ready","to":"worker-connection.retry-wait","actor":"worker","event":"start-connector","outcome":"invalid-welcome","requires":["idle","connected","pending-approval","invalid-welcome","persist-failed"],"expect":{"linkClosed":true,"welcomeAccepted":false},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/worker/agent/connector_transport.go"],"test":"internal/worker/agent/connector_test.go::TestWelcomeWithoutWorkerIdIsRefused","via":["test"],"logs":[],"noLog":"The malformed welcome fails before normal connected handlers start."} -->

#### Scenario: Failed welcome write keeps a newly restrictive policy

- **WHEN** a welcome increases restrictions and persisting it fails
- **THEN** the Worker does not report a healthy connection, keeps the restrictive policy in force and retries.

[Source](../../../internal/worker/agent/connector.go) · [TestFailedWelcomePersistenceKeepsTheNewRestrictionAndRetries](../../../internal/worker/agent/connector_review_test.go)

<!-- transition {"id":"worker-connection.welcome-write-failed","from":"worker.ready","to":"worker-connection.retry-wait","actor":"worker","event":"start-connector","outcome":"persist-failed","expect":{"connected":false,"restrictionActive":true,"retryScheduled":true},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/connector_review_test.go::TestFailedWelcomePersistenceKeepsTheNewRestrictionAndRetries","via":["test"],"logs":[],"noLog":"The failed welcome cannot produce a successful enrollment mutation."} -->

#### Scenario: Dial and handshake stalls fit within attempt bounds

- **WHEN** the upgraded peer stalls the authenticated handshake
- **THEN** the Worker bounds the attempt, releases it and can connect on the next attempt.

[Source](../../../internal/worker/agent/connector_transport.go) · [TestStalledHandshakeIsBounded](../../../internal/worker/agent/connector_review_test.go)

<!-- transition {"id":"worker-connection.retry-stall","from":"worker-connection.retry-wait","to":"worker.connected","actor":"worker","event":"retry-connection","outcome":"recovered","expect":{"stalledAttemptEnded":true,"nextConnectionSucceeded":true},"source":["code:internal/worker/agent/connector_transport.go"],"paths":["internal/worker/agent/connector.go"],"test":"internal/worker/agent/connector_review_test.go::TestStalledHandshakeIsBounded","via":["test"],"logs":[],"noLog":"The retry probe does not request another Hub enrollment."} -->

#### Scenario: Hub not_enrolled preserves existing identity for retry

- **WHEN** the Worker reaches its authenticated Hub after the Hub restored an older backup and receives not_enrolled
- **THEN** the existing enrollment and key survive and another attempt can proceed.

[Source](../../../internal/worker/agent/connector.go) · [TestNotEnrolledKeepsAllStateAndRetries](../../../internal/worker/agent/connector_test.go)

<!-- transition {"id":"worker-connection.retry-unknown","from":"worker-connection.retry-wait","to":"worker-connection.retry-wait","actor":"worker","event":"retry-connection","outcome":"unknown-to-hub","stay":"The Hub may regain its Worker record on a later attempt.","requires":["recovered","unknown-to-hub"],"expect":{"enrollmentPresent":true,"sameWorkerKey":true,"reportedNotEnrolled":true},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/connector_test.go::TestNotEnrolledKeepsAllStateAndRetries","via":["test"],"logs":[],"noLog":"This reply does not authorize removal of local state."} -->

#### Scenario: Lost link classifies in-flight outcomes as unknown

- **WHEN** a normal outbound link disappears while an operation is in flight
- **THEN** the Worker reports the loss, gives the in-flight work an unknown outcome and returns to retry.

[Source](../../../internal/worker/agent/connector.go) · [TestLostConnectionEndsInFlightOpsAsUnknownAndReconnects](../../../internal/worker/agent/connector_test.go)

<!-- transition {"id":"worker-connection.link-loss","from":"worker.connected","to":"worker-connection.retry-wait","actor":"worker","event":"observe-link-loss","outcome":"unknown","expect":{"opOutcome":"unknown","reconnects":true},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/transport/mux.go"],"test":"internal/worker/agent/connector_test.go::TestLostConnectionEndsInFlightOpsAsUnknownAndReconnects","via":["test"],"logs":[],"noLog":"The probe classifies the connection loss and adds no confirmed operation outcome."} -->

#### Scenario: Reconnect nudge wakes backoff immediately

- **WHEN** network recovery triggers reconnect while the Worker is waiting between attempts
- **THEN** the Worker wakes and dials without waiting for the old backoff duration.

[Source](../../../internal/worker/agent/connector.go) · [TestReconnectEndsTheBackoffWaitAtOnce](../../../internal/worker/agent/connector_reconnect_test.go)

<!-- transition {"id":"worker-connection.nudge-backoff","from":"worker-connection.retry-wait","to":"worker.connected","actor":"operator","event":"nudge-reconnect","outcome":"woken","expect":{"status":"woken","dialAttempts":8},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/transport/backoff.go"],"test":"internal/worker/agent/connector_reconnect_test.go::TestReconnectEndsTheBackoffWaitAtOnce","via":["test"],"logs":[],"noLog":"The reconnect nudge advances an existing connector without mutating its enrollment."} -->

#### Scenario: Reconnect probe keeps a healthy authenticated link

- **WHEN** an operator requests reconnect while the connection answers its verification probe
- **THEN** the Worker keeps its current connection and does not open a new one.

[Source](../../../internal/worker/agent/connector.go) · [TestReconnectKeepsALiveLink](../../../internal/worker/agent/connector_reconnect_test.go)

<!-- transition {"id":"worker-connection.nudge-live","from":"worker.connected","to":"worker.connected","actor":"operator","event":"nudge-reconnect","outcome":"kept","stay":"The same link remains current after a successful probe.","expect":{"newDialAttempts":0},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/transport/mux.go"],"test":"internal/worker/agent/connector_reconnect_test.go::TestReconnectKeepsALiveLink","via":["test"],"logs":[],"noLog":"A successful probe verifies liveness without re-enrollment."} -->

#### Scenario: Reconnect probe replaces a half-open connection

- **WHEN** a reconnect signal arrives while the current Hub link has stopped answering
- **THEN** the Worker probes once, closes the failed link and redials without an extra clock step.

[Source](../../../internal/worker/agent/connector.go) · [TestReconnectProbesAHalfOpenLinkAndRedials](../../../internal/worker/agent/connector_reconnect_test.go)

<!-- transition {"id":"worker-connection.nudge-half-open","from":"worker.connected","to":"worker.connected","actor":"operator","event":"nudge-reconnect","outcome":"redialed","stay":"The replacement link resumes current-identity operations.","requires":["kept","redialed"],"expect":{"failedLinkProbes":1,"totalDialAttempts":2,"connected":true},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/transport/mux.go"],"test":"internal/worker/agent/connector_reconnect_test.go::TestReconnectProbesAHalfOpenLinkAndRedials","via":["test"],"logs":[],"noLog":"The probe and redial retain the original enrollment."} -->

#### Scenario: Re-enrollment replaces a live link without waiting backoff

- **WHEN** recorded enrollment changes while the native connector serves its old connection
- **THEN** the old link closes and the next attempt uses the replacement pin immediately.

[Source](../../../internal/worker/agent/connector.go) · [TestReEnrollmentDuringALiveConnectionReconnectsWithTheNewPinAtOnce](../../../internal/worker/agent/connector_review_test.go)

<!-- transition {"id":"worker-connection.new-epoch","from":"worker.connected","to":"worker.connected","actor":"worker","event":"observe-enrollment-change","outcome":"replaced","stay":"The new enrollment now governs the current connection.","expect":{"oldLinkClosed":true,"replacementPinUsed":true},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/worker/agent/enrollment_epoch.go"],"test":"internal/worker/agent/connector_review_test.go::TestReEnrollmentDuringALiveConnectionReconnectsWithTheNewPinAtOnce","via":["test"],"logs":[],"noLog":"The connector closes the old link based on the already committed generation change."} -->

#### Scenario: Scheduled certificate expiry closes a silent connection

- **WHEN** the serving certificate reaches its authenticated time limit while the Hub never disconnects
- **THEN** the Worker closes the old link and refuses operations against its expired authority.

[Source](../../../internal/worker/agent/connector.go) · [TestDeadlineTimerClosesAHubThatNeverDisconnects](../../../internal/worker/agent/expiry_test.go)

<!-- transition {"id":"worker-connection.expiry","from":"worker.connected","to":"worker-connection.retry-wait","actor":"worker","event":"certificate-expiry","outcome":"closed","expect":{"expiredLinkClosed":true},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/worker/agent/expiry.go","internal/transport/cert.go"],"test":"internal/worker/agent/expiry_test.go::TestDeadlineTimerClosesAHubThatNeverDisconnects","via":["test"],"logs":[],"noLog":"The certificate-lifetime fence applies locally without a Hub enrollment action."} -->

### Requirement: Withdraw or retire identities using authenticated and current evidence

The Worker SHALL apply a revoke only when it authenticates the current operational key and connection transcript and belongs to the active enrollment generation within certificate lifetime. Identity replacement and leaving SHALL preserve an applicable retirement record until trustworthy Hub evidence resolves it.

#### Scenario: Current signed revoke clears enrollment and preserves Worker-local data

- **WHEN** the current authenticated Hub operational key sends a valid revoke for the connector's enrollment
- **THEN** the Worker wipes Hub pin and enrollment, preserves its local key and share selection, and returns to idle.

[Source](../../../internal/worker/agent/connector.go) · [TestValidRevokeWipesPinAndEnrollmentOnlyAndGoesIdle](../../../internal/worker/agent/connector_test.go)

<!-- transition {"id":"worker-connection.signed-revoke","from":"worker.connected","to":"worker-connection.unpaired","actor":"worker","event":"observe-revoke","outcome":"applied","expect":{"enrollmentPresent":false,"workerKeyPresent":true,"shareSelectionPresent":true,"state":"idle"},"source":["code:internal/worker/agent/connector.go","frame:revoke"],"paths":["internal/worker/agent/reset.go","internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/connector_test.go::TestValidRevokeWipesPinAndEnrollmentOnlyAndGoesIdle","via":["test"],"logs":[],"noLog":"The connection test checks local wipe and the removal diagnostic after receiving Hub revoke."} -->

#### Scenario: Invalid revoke cannot erase enrollment

- **WHEN** a live revoke lacks valid proof from the current Hub operational key and transcript
- **THEN** the Worker ignores it and keeps its current enrollment.

[Source](../../../internal/worker/agent/connector.go) · [TestLiveRevokeThatTheHubKeyDidNotSignForThisConnectionIsIgnored](../../../internal/worker/agent/reset_test.go)

<!-- transition {"id":"worker-connection.revoke-wrong-key","from":"worker.connected","to":"worker.connected","actor":"worker","event":"observe-revoke","outcome":"invalid","stay":"The current enrollment remains usable until a valid revoke or reset.","expect":{"enrollmentPresent":true},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/worker/agent/reset.go"],"test":"internal/worker/agent/reset_test.go::TestLiveRevokeThatTheHubKeyDidNotSignForThisConnectionIsIgnored","via":["test"],"logs":[],"noLog":"The refused revoke does not commit a local wipe."} -->

#### Scenario: Stale connection revoke cannot erase replacement state

- **WHEN** the enrollment is replaced concurrently with delivery of a valid revoke for the old generation
- **THEN** the Worker keeps the replacement enrollment and reconnects using its pin.

[Source](../../../internal/worker/agent/connector.go) · [TestRevokeOfTheOldHubDoesNotDeleteAReplacementEnrollment](../../../internal/worker/agent/connector_review_test.go)

<!-- transition {"id":"worker-connection.revoke-old-epoch","from":"worker.connected","to":"worker.connected","actor":"worker","event":"observe-revoke","outcome":"superseded","stay":"The replacement will be revoked only by a matching current-generation proof.","requires":["applied","invalid","superseded"],"expect":{"replacementEnrollmentPresent":true},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/worker/agent/enrollment_epoch.go"],"test":"internal/worker/agent/connector_review_test.go::TestRevokeOfTheOldHubDoesNotDeleteAReplacementEnrollment","via":["test"],"logs":[],"noLog":"The generation fence refuses to commit the old connection's deletion."} -->

#### Scenario: Local reset returns the running connector to idle

- **WHEN** an operator resets the running Worker configuration
- **THEN** the old link closes and the connector becomes unpaired and idle.

[Source](../../../internal/worker/agent/reset.go) · [TestResetOfARunningConnectorMakesItIdleUnpaired](../../../internal/worker/agent/reset_test.go)

<!-- transition {"id":"worker-connection.live-reset","from":"worker.connected","to":"worker-connection.unpaired","actor":"operator","event":"reset-worker","outcome":"cleared","expect":{"connected":false,"paired":false},"source":["code:internal/worker/agent/reset.go"],"paths":["internal/worker/agent/connector.go"],"test":"internal/worker/agent/reset_test.go::TestResetOfARunningConnectorMakesItIdleUnpaired","via":["test"],"logs":[],"noLog":"The local reset transition is observed without a new Hub registration."} -->

#### Scenario: Retirement stays pending when the prior Hub is unreachable

- **WHEN** an explicit Worker leave resets an identity with a known Hub that cannot currently be reached
- **THEN** a retirement record survives local reset for a later authenticated attempt.

[Source](../../../internal/worker/agent/reset.go) · [TestWorkerLeaveUnreachableHubIsToldByTheServiceLater](../../../internal/worker/agent/leave_test.go)

<!-- transition {"id":"worker-connection.leave-hub-offline","from":"worker.connected","to":"worker-connection.retirement-pending","actor":"operator","event":"leave-hub","outcome":"deferred","expect":{"activeKeyDeleted":true,"pendingRetirements":1},"source":["code:internal/worker/agent/reset.go"],"paths":["internal/worker/agent/pair_retire.go"],"test":"internal/worker/agent/leave_test.go::TestWorkerLeaveUnreachableHubIsToldByTheServiceLater","via":["test"],"logs":[],"noLog":"The disconnected Hub cannot yet record a retirement outcome."} -->

#### Scenario: Retirement sends a current authenticated request after Hub recovery

- **WHEN** the previous Hub becomes reachable while the Worker holds the retired identity
- **THEN** the old Worker key receives a durable tombstone and the local retirement record is removed.

[Source](../../../internal/worker/agent/pair_retire.go) · [TestWorkerLeaveUnreachableHubIsToldByTheServiceLater](../../../internal/worker/agent/leave_test.go)

<!-- transition {"id":"worker-connection.leave-delivered","from":"worker-connection.retirement-pending","to":"worker-connection.unpaired","actor":"worker","event":"retry-retirement","outcome":"retired","expect":{"hubTombstonePresent":true,"pendingRetirements":0},"source":["code:internal/worker/agent/pair_retire.go","cli:worker_retire","op:worker_retire"],"paths":["internal/hub/workers/connect.go","internal/hub/store/withdrawals.go"],"test":"internal/worker/agent/leave_test.go::TestWorkerLeaveUnreachableHubIsToldByTheServiceLater","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Expired retirement evidence leaves the record pending

- **WHEN** the authenticated Hub revoke or not_enrolled response arrives after its certificate deadline
- **THEN** the retirement record stays available for a later eligible attempt.

[Source](../../../internal/worker/agent/pair_retire.go) · [TestRetirementIgnoresARevokeOrNotEnrolledThatArrivesAfterTheDeadline](../../../internal/worker/agent/retire_expiry_test.go)

<!-- transition {"id":"worker-connection.retire-late","from":"worker-connection.retirement-pending","to":"worker-connection.retirement-pending","actor":"worker","event":"retry-retirement","outcome":"expired","stay":"The Worker can retry with a current certificate.","requires":["retired","expired","unsupported"],"expect":{"pendingRetirements":1},"source":["code:internal/worker/agent/pair_retire.go","feature:worker.retire.v1"],"paths":["internal/worker/agent/expiry.go"],"test":"internal/worker/agent/retire_expiry_test.go::TestRetirementIgnoresARevokeOrNotEnrolledThatArrivesAfterTheDeadline","via":["test"],"logs":[],"noLog":"Late evidence cannot complete the retirement record."} -->

#### Scenario: Missing retirement support retains pending withdrawal

- **WHEN** the Worker requests retirement from a Hub whose admitted link lacks the retirement call
- **THEN** the local record remains pending.

[Source](../../../internal/worker/agent/pair_retire.go) · [TestPendingRevocationStaysWhenTheHubDoesNotSupportRetiring](../../../internal/worker/agent/pair_security_test.go)

<!-- transition {"id":"worker-connection.retire-legacy","from":"worker-connection.retirement-pending","to":"worker-connection.retirement-pending","actor":"worker","event":"retry-retirement","outcome":"unsupported","stay":"A later Hub can complete authenticated retirement.","expect":{"pendingRetirements":1},"source":["code:internal/worker/agent/pair_retire.go"],"paths":["internal/proto/features.go"],"test":"internal/worker/agent/pair_security_test.go::TestPendingRevocationStaysWhenTheHubDoesNotSupportRetiring","via":["test"],"logs":[],"noLog":"The unsupported peer does not provide confirmation of withdrawal."} -->

#### Scenario: Explicit enrollment after reset chooses a new key and pin

- **WHEN** the operator joins after the native Worker was reset
- **THEN** the new Worker key and target Hub pin are committed in the new enrollment.

[Source](../../../internal/worker/agent/reset.go) · [TestResetThenEnrollAgainUsesANewKeyAndANewPin](../../../internal/worker/agent/reset_test.go)

<!-- transition {"id":"worker-connection.local-join-after-reset","from":"worker-connection.unpaired","to":"worker.ready","actor":"operator","event":"enroll-after-reset","outcome":"configured","expect":{"keyChanged":true,"pinChanged":true},"source":["code:internal/worker/agent/reset.go"],"paths":["internal/worker/agent/enroll_invite.go"],"test":"internal/worker/agent/reset_test.go::TestResetThenEnrollAgainUsesANewKeyAndANewPin","via":["test"],"logs":[],"noLog":"The probe checks the new local key and pin against the completed replacement."} -->
