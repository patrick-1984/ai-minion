# Cross-process handoffs Specification

## Purpose

These scenarios follow an object between processes. The producer’s success establishes only its own step. The receiving side must still establish identity, authorization and the durable result.

## Requirements

### Requirement: Bridge storage, routing and a current admission

A Hub SHALL compose its store and authenticated application routes before admitting operational requests. A verified transport by itself SHALL NOT grant access to an unapproved Worker. Reconnect SHALL preserve the enrolled Worker identity when the Hub and retained trust state still agree.

#### Scenario: Open the store behind the startup gate

- **WHEN** the Hub has opened its listener and begins normal module initialization
- **THEN** the store opens behind the still-closed application gate. Its connection check becomes a readiness dependency.

[Source](../../../internal/hub/server/mod_store.go) · [TestHealthEndpointsAnswerWhileInitialisationIsBlocked](../../../internal/hub/server/lifecycle_test.go)

<!-- transition {"id":"interactions.startup-store","from":"hub-runtime.listening","to":"hub-storage.directory","actor":"hub","event":"start-store","outcome":"opening","expect":{"duringStartupReady":false},"source":["code:internal/hub/server/mod_store.go"],"paths":["internal/hub/server/server.go"],"test":"internal/hub/server/lifecycle_test.go::TestHealthEndpointsAnswerWhileInitialisationIsBlocked","via":["test"],"logs":[],"noLog":"The readiness dependency is checked before application access."} -->

#### Scenario: Admit traffic after initialization

- **WHEN** the schema is current, the remaining modules have started and readiness checks pass
- **THEN** the ready endpoint reports success. A later database check failure makes readiness fail without requiring a new authentication attempt.

[Source](../../../internal/hub/server/mod_store.go) · [TestStoreModuleReadyCheckFollowsTheDatabase](../../../internal/hub/server/lifecycle_test.go)

<!-- transition {"id":"interactions.store-ready","from":"hub-storage.available","to":"hub.ready","actor":"hub","event":"finish-startup","outcome":"ready","expect":{"status":200},"source":["code:internal/hub/server/mod_store.go"],"paths":["internal/hub/server/health.go"],"test":"internal/hub/server/lifecycle_test.go::TestStoreModuleReadyCheckFollowsTheDatabase","via":["test"],"logs":[],"noLog":"No end-user transaction occurs during a readiness probe."} -->

#### Scenario: Use the shipped protocol

- **WHEN** the current native binary initiates a Worker connection
- **THEN** it uses protocol 3.0. Higher minor versions in negotiation fixtures are examples for interoperability tests.

[Source](../../../internal/proto/version.go) · [TestCurrentIsThreePointZero](../../../internal/proto/version_test.go)

<!-- transition {"id":"interactions.link","from":"worker.ready","to":"hub-worker-wire.transport-idle","actor":"worker","event":"dial","outcome":"current","expect":{"protocol":"3.0"},"source":["code:internal/proto/version.go"],"paths":["internal/transport/handshake.go"],"test":"internal/proto/version_test.go::TestCurrentIsThreePointZero","via":["test"],"logs":[],"noLog":"The local version constant is checked independently of network traffic."} -->

#### Scenario: Check the Worker enrollment after transport authentication

- **WHEN** the transport authenticates the pinned Hub and an already approved Worker presents its enrolled identity
- **THEN** the Hub can admit the current connection for that identity. Unsupported or revoked enrollments do not acquire a session from this path.

[Source](../../../internal/hub/workers/connect.go) · [TestFirstConnectionWithoutUsageAcceptance](../../../test/e2e/first_connection_unix_test.go)

<!-- transition {"id":"interactions.authenticated","from":"hub-worker-wire.authenticated","to":"hub.online","actor":"hub","event":"admit-peer","outcome":"approved","guard":"approved owner and Worker key still match","expect":{"sameEnrollment":true},"source":["code:internal/hub/workers/connect.go"],"paths":["internal/worker/agent/connector.go"],"test":"test/e2e/first_connection_unix_test.go::TestFirstConnectionWithoutUsageAcceptance","via":["test"],"logs":[],"noLog":"This integration probe observes the established connection without collecting audit events.","requires":["approved","pending"]} -->

#### Scenario: Resume the same enrollment after Hub restart

- **WHEN** a previously approved Worker reconnects to its restarted Hub and validates the welcome
- **THEN** the Hub observes the Worker online under its retained identity without a new invitation. Authorization for subsequent requests is checked separately.

[Source](../../../internal/worker/agent/connector.go) · [TestWorkerReconnectsWhenTheRealHubRestarts](../../../test/e2e/worker_connector_test.go)

<!-- transition {"id":"interactions.welcome","from":"hub.online","to":"worker.connected","actor":"worker","event":"receive-welcome","outcome":"resumed","handoff":{"after":"interactions.authenticated","from":"hub","to":"worker"},"expect":{"newInvitation":false},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/hub/workers/connect.go"],"test":"test/e2e/worker_connector_test.go::TestWorkerReconnectsWhenTheRealHubRestarts","via":["test"],"logs":[],"noLog":"This probe observes connection state from both peers."} -->

### Requirement: Bind a routed command to a verified pane and one result

Selecting a session in the browser SHALL NOT establish local pane identity. A routed write SHALL retain its request ID through the Hub and Worker. Within the ten-minute receipt lifetime, a matching replay SHALL NOT cause a second terminal mutation. A broken transport after dispatch SHALL NOT cause an automatic write retry.

#### Scenario: Resolve a web session into an authorized route

- **WHEN** an authorized operator submits text from the active session dock
- **THEN** the action carries the intended Worker and session into routing. A changed target must still pass the actual Worker’s checks.

[Source](../../../internal/hub/web/page_session.go) · [TestSendTextWithEnterIsOneAtomicSubmit](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"interactions.browser-send","from":"hub-session-console.operator-dock","to":"hub-worker-routing.target-known","actor":"operator","event":"route-text","outcome":"selected","expect":{"atomicSubmit":true},"source":["code:internal/hub/web/page_session.go"],"paths":["internal/hub/workers/route.go"],"test":"internal/hub/web/page_session_test.go::TestSendTextWithEnterIsOneAtomicSubmit","via":["test"],"logs":[],"noLog":"The web fixture checks command construction before remote execution."} -->

#### Scenario: Revalidate a routed write

- **WHEN** the target Worker receives a routed write with a request ID for a shared pane
- **THEN** the Worker resolves the target locally and applies current readiness, authorization and pane checks before any input.

[Source](../../../internal/worker/agent/exec_write.go) · [TestADuplicateRequestIDAtTheRealHubIsAnsweredFromTheCacheAndThePaneGetsTheTextOnce](../../../test/e2e/composition_ops_unix_test.go)

<!-- transition {"id":"interactions.write","from":"hub-worker-routing.request-open","to":"worker.selected","actor":"worker","event":"receive-write","outcome":"resolved","guard":"live target, same caller and permitted operation","handoff":{"after":"hub-worker-routing.send-write","from":"hub","to":"worker"},"expect":{"requestIdPreserved":true},"source":["code:internal/worker/agent/exec_write.go"],"paths":["internal/hub/workers/route.go"],"test":"test/e2e/composition_ops_unix_test.go::TestADuplicateRequestIDAtTheRealHubIsAnsweredFromTheCacheAndThePaneGetsTheTextOnce","via":["test"],"logs":[],"noLog":"This checkpoint observes the identity carried into the Worker, before the write result.","sequence":["hub-worker-routing.send-write"]} -->

#### Scenario: Return the original result across a repeated call

- **WHEN** the same client resubmits the matching command with the original request ID before its receipt expires
- **THEN** the Worker returns the recorded reply. The pane receives the text once.

[Source](../../../internal/worker/agent/exec_write.go) · [TestADuplicateRequestIDAtTheRealHubIsAnsweredFromTheCacheAndThePaneGetsTheTextOnce](../../../test/e2e/composition_ops_unix_test.go)

<!-- transition {"id":"interactions.retry","from":"worker-session-operations.request-reserved","to":"hub-worker-routing.route-answered","actor":"hub","event":"reply","outcome":"replayed","handoff":{"after":"worker-session-operations.duplicate","from":"worker","to":"hub"},"expect":{"terminalWrites":1,"sameReply":true},"source":["code:internal/worker/agent/exec_write.go"],"paths":["internal/hub/workers/route.go"],"test":"test/e2e/composition_ops_unix_test.go::TestADuplicateRequestIDAtTheRealHubIsAnsweredFromTheCacheAndThePaneGetsTheTextOnce","via":["test"],"logs":[],"noLog":"The replay does not request another terminal write.","sequence":["worker-session-operations.reserved-before","worker-session-operations.duplicate"]} -->

#### Scenario: Retain uncertainty about delivery

- **WHEN** the link drops after a write may have reached the pane
- **THEN** the router reports an unknown result. A new request ID is not a safe automatic retry.

[Source](../../../internal/hub/workers/route.go) · [TestATransportCutDuringAWriteIsUnknownAtTheRealRouterAndIsNeverRetried](../../../test/e2e/composition_ops_unix_test.go)

<!-- transition {"id":"interactions.transport-loss","from":"hub-worker-routing.request-open","to":"interactions.uncertain","actor":"hub","event":"lose-reply","outcome":"unknown","end":true,"expect":{"outcome":"unknown","automaticRetry":false},"source":["code:internal/hub/workers/route.go"],"test":"test/e2e/composition_ops_unix_test.go::TestATransportCutDuringAWriteIsUnknownAtTheRealRouterAndIsNeverRetried","via":["test"],"logs":[],"noLog":"The probe counts routed attempts and observes the returned outcome."} -->

### Requirement: Join a private usage observation without console rights

The Hub SHALL keep usage rows for distinct accounts independent of console grants. A report from one Worker SHALL stay within the current enrollment and match the native account that supplied each window.

#### Scenario: Preserve account identity at the Hub

- **WHEN** a Worker with sharing set to none reports three synthetic sessions, including two distinct Codex subscriptions
- **THEN** the Hub shows all three usage rows. The two Codex accounts retain their respective 17% and 63% windows in the fixture. The ordinary session listing exposes none of the three.

[Source](../../../internal/hub/server/usage_collection.go) · [TestLinuxIsolatedProfileUsage](../../../test/e2e/usage_profile_linux_test.go)

<!-- transition {"id":"interactions.private","from":"worker-linux-profiles.profiles-reported","to":"hub-usage.report-stored","actor":"hub","event":"store-report","outcome":"isolated","handoff":{"after":"worker-linux-profiles.multi-profile-report","from":"worker","to":"hub"},"expect":{"usageSessions":3,"distinctLimits":true,"sharedSessions":0},"source":["code:internal/hub/server/usage_collection.go"],"paths":["internal/worker/agent/usage.go"],"test":"test/e2e/usage_profile_linux_test.go::TestLinuxIsolatedProfileUsage","via":["test"],"logs":[],"noLog":"The observation compares the usage and console APIs with no terminal content in the report."} -->

#### Scenario: Verify a metadata-only Worker

- **WHEN** a new approved Worker reports an unshared session before optional profile integrations are accepted
- **THEN** the Hub can store the available metadata without permitting the owner to capture that private console.

[Source](../../../internal/hub/server/usage_collection.go) · [TestUsageRegisteredWorkerAutomaticallyReportsUnsharedSessionAndNativeQuota](../../../test/e2e/usage_native_unix_test.go)

<!-- transition {"id":"interactions.local","from":"worker-usage.baseline","to":"hub-usage.report-stored","actor":"hub","event":"store-report","outcome":"baseline","handoff":{"after":"worker-usage.unshared","from":"worker","to":"hub"},"expect":{"usageVisible":true,"consoleShared":false},"source":["code:internal/hub/server/usage_collection.go"],"paths":["internal/worker/agent/usage.go"],"test":"test/e2e/usage_native_unix_test.go::TestUsageRegisteredWorkerAutomaticallyReportsUnsharedSessionAndNativeQuota","via":["test"],"logs":[],"noLog":"The probe verifies response visibility independently of audit delivery."} -->

### Requirement: Preserve the Android enrollment across boundaries

Android join SHALL pass the selected enrollment destination to the managed Worker. The supervised runtime SHALL enforce both the hidden-session policy and the device’s local limits. Saving a configuration alone SHALL NOT count as a successful connection.

#### Scenario: Start the managed Worker with a configured invitation

- **WHEN** a valid invitation and destination are supplied by the Android join flow
- **THEN** the managed process can establish the intended enrollment. Usage registration is checked against that enrollment.

[Source](../../../internal/cli/worker_up.go) · [TestAndroidUsageEnrollment](../../../test/e2e/android_managed_unix_test.go)

<!-- transition {"id":"interactions.android-join","from":"android-worker-join.joining","to":"worker-enrollment.enrolled-local","actor":"worker","event":"configure-managed","outcome":"enrolled","guard":"verified invitation completion","expect":{"managedHost":"android","enrollmentBound":true},"source":["code:internal/cli/worker_up.go"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/NativeWorker.kt"],"test":"test/e2e/android_managed_unix_test.go::TestAndroidUsageEnrollment","via":["test"],"logs":[],"noLog":"The local Hub fixture checks enrollment and usage state."} -->

#### Scenario: Apply the Hub rule to a managed session

- **WHEN** the managed Worker is online but the Hub does not allow creating a hidden session
- **THEN** creation is refused. When the authority explicitly permits hidden sessions the same host can create a session unless another current restriction blocks it.

[Source](../../../internal/worker/agent/host_managed.go) · [TestAndroidManagedWorkerCreatesSessionsUnderHubPolicy](../../../test/e2e/android_managed_unix_test.go)

<!-- transition {"id":"interactions.android-runtime","from":"android.running","to":"worker.connected","actor":"worker","event":"apply-managed-policy","outcome":"connected","guard":"authenticated Worker with its Android session host","expect":{"hiddenDenied":403,"afterPermission":200},"source":["code:internal/worker/agent/host_managed.go"],"paths":["internal/hub/workers/route.go"],"test":"test/e2e/android_managed_unix_test.go::TestAndroidManagedWorkerCreatesSessionsUnderHubPolicy","via":["test"],"logs":[],"noLog":"The fixture compares operation results under different policy settings."} -->

### Requirement: Follow Android attempts from verified input to a matching receipt

The Hub, native Worker, application and optional controller SHALL preserve job and candidate identity. The receiver SHALL verify the relevant evidence at each boundary. An authorization for another staged copy, changed target or different caller SHALL NOT settle the job.

#### Scenario: Match an automatic update to the native attempt

- **WHEN** the scheduled Worker update reaches the matching Android Worker
- **THEN** the Worker preserves the Hub attempt identity when handing over the verified payload.

[Source](../../../internal/worker/agent/selfupdate_apk.go) · [TestAPKUpdateCarriesTheAttemptID](../../../internal/worker/agent/selfupdate_apk_test.go)

<!-- transition {"id":"interactions.apk-request","from":"hub-android-updates.sent","to":"worker-apk-update.mobile","actor":"worker","event":"accept-update","outcome":"correlated","handoff":{"after":"hub-android-updates.reserve","from":"hub","to":"worker"},"expect":{"sameAttempt":true},"source":["code:internal/worker/agent/selfupdate_apk.go"],"paths":["internal/hub/server/mod_app_update.go"],"test":"internal/worker/agent/selfupdate_apk_test.go::TestAPKUpdateCarriesTheAttemptID","via":["test"],"logs":[],"noLog":"The handoff assertion checks the echoed attempt identifier before installation."} -->

#### Scenario: Verify the same offered payload

- **WHEN** the Android app observes the current native update request
- **THEN** it checks release evidence and the package bytes independently of the values written by the Worker. Only a matching candidate can reach preparation.

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt) · [verifiedReleaseMustMatchRequestAndFile](../../../android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt)

<!-- transition {"id":"interactions.apk-verify","from":"worker-apk-update.offered","to":"android-worker-update.update-verified","actor":"android","event":"inspect-apk","outcome":"verified","handoff":{"after":"worker-apk-update.offer","from":"worker","to":"android"},"expect":{"sameDigest":true,"samePackage":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt"],"paths":["internal/worker/agent/selfupdate_apk.go"],"test":"android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt::verifiedReleaseMustMatchRequestAndFile","via":["test"],"logs":[],"noLog":"This assertion inspects the verified request before a package commit."} -->

#### Scenario: Hold the same prepared update

- **WHEN** the app has prepared the package and asks for a fresh commit grant on that attempt
- **THEN** the Worker grants or renews the reservation only for the matching prepared handoff under the applicable idle policy.

[Source](../../../internal/worker/agent/selfupdate_apk.go) · [TestAPKGoAheadOnlyAfterPreparation](../../../internal/worker/agent/selfupdate_apk_test.go)

<!-- transition {"id":"interactions.apk-lease","from":"android-worker-update.update-verified","to":"worker-apk-update.committing","actor":"worker","event":"request-lease","outcome":"held","guard":"eligible prepared candidate","handoff":{"after":"interactions.apk-verify","from":"android","to":"worker"},"expect":{"prepared":true,"freshLease":true},"source":["code:internal/worker/agent/selfupdate_apk.go"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt"],"test":"internal/worker/agent/selfupdate_apk_test.go::TestAPKGoAheadOnlyAfterPreparation","via":["test"],"logs":[],"noLog":"The commit grant is visible in the private request before OS submission.","sequence":["worker-apk-update.offer","interactions.apk-verify"]} -->

#### Scenario: Bridge a remote job into application staging

- **WHEN** the Worker publishes the dispatched job and its private staged copy
- **THEN** the application receives the selected intent and byte identity. It checks the archive before passing bytes to Android.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallHandsTheAPKToTheApp](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"interactions.app-offer","from":"worker-app-install.offered","to":"android-app-installation.app-staging","actor":"android","event":"consume-job","outcome":"received","handoff":{"after":"worker-app-install.handoff","from":"worker","to":"android"},"expect":{"jobBound":true},"source":["code:internal/worker/agent/app_install.go"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallHandsTheAPKToTheApp","via":["test"],"logs":[],"noLog":"Job pickup is not a terminal installation result."} -->

#### Scenario: Carry the grant for this exact staged copy

- **WHEN** the Worker relay obtains a managed authorization for the enrolled controller
- **THEN** the controller accepts only the authorization for its own staged facts before commit. Restaging requires matching new facts.

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/Authorization.kt) · [theAuthorizationMatchesOnlyItsOwnFacts](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/AuthorizationTest.kt)

<!-- transition {"id":"interactions.managed-copy","from":"worker-controller-relay.granted","to":"android-controller-jobs.controller-authorized","actor":"controller","event":"check-grant","outcome":"matched","guard":"verified controller and current staged identity","handoff":{"after":"worker-controller-relay.facts","from":"worker","to":"controller"},"expect":{"otherCopyAccepted":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/Authorization.kt"],"paths":["internal/worker/agent/app_controller.go"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/AuthorizationTest.kt::theAuthorizationMatchesOnlyItsOwnFacts","via":["test"],"logs":[],"noLog":"The validation fixture checks a signed grant without submitting the installation."} -->

### Requirement: Bound terminal replay by receipt lifetime

A completed matching native write SHALL reuse its result during the ten-minute receipt lifetime measured from creation. An expired ID can be used again. The comparison SHALL always check operation, session and force, and compare caller, source session and payload digest where both records provide each field.

#### Scenario: Reconcile an expired ID before resending

- **WHEN** the caller sends the same native request at 9 minutes 59 seconds and again at 10 minutes 1 second
- **THEN** the first repeat uses the receipt. The later call can write again because the stored result has expired. The fixture observes two total pastes.

[Source](../../../internal/worker/store/results.go) · [TestResultCacheExpiresAfterTenMinutes](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"interactions.expired","from":"worker-session-operations.request-reserved","to":"worker.selected","actor":"worker","event":"replay-window","outcome":"expired","expect":{"pastesBeforeExpiry":1,"pastesAfterExpiry":2},"source":["code:internal/worker/store/results.go"],"paths":["internal/worker/agent/exec_write.go"],"test":"internal/worker/agent/exec_test.go::TestResultCacheExpiresAfterTenMinutes","via":["test"],"logs":[],"noLog":"This clock-controlled replay probe counts host writes rather than exported events."} -->

#### Scenario: Compare an older receipt

- **WHEN** a stored receipt lacks individual caller or payload comparison fields
- **THEN** matching still requires the same operation, session and force. An absent optional field cannot establish that the callers are identical.

[Source](../../../internal/worker/store/results.go) · [TestResultSameRequest](../../../internal/worker/store/results_test.go)

<!-- transition {"id":"interactions.legacy","from":"worker-session-operations.request-reserved","to":"worker-session-operations.request-reserved","actor":"worker","event":"compare-legacy","outcome":"limited","stay":"The caller must inspect the receipt before deciding how to reconcile the result.","expect":{"forceCompared":true,"absentSourceCompared":false},"source":["code:internal/worker/store/results.go"],"test":"internal/worker/store/results_test.go::TestResultSameRequest","via":["test"],"logs":[],"noLog":"The comparison is a pure predicate."} -->

### Requirement: Distinguish login approval from local possession

A CLI sign-in SHALL bind the approval to its pending request and save the returned key before reporting success. If local persistence fails the client SHALL attempt to revoke the new key at the issuing Hub. This flow SHALL NOT mint a browser session for the CLI.

#### Scenario: Resolve the approval at the issuing Hub

- **WHEN** the CLI polls an existing request that falls back to browser approval
- **THEN** the CLI displays the pending page and code from the same issuing Hub. The CLI has no saved new key while approval is pending.

[Source](../../../internal/cli/login.go) · [TestLoginDeviceSignInFallbackAndProviderChoice](../../../internal/cli/login_test.go)

<!-- transition {"id":"interactions.login-wait","from":"cli-hub-login.awaiting-approval","to":"hub-login.browser-wait","actor":"cli","event":"poll-issuer","outcome":"awaiting","expect":{"credentialSaved":false},"source":["code:internal/cli/login.go"],"paths":["internal/hub/api/h_auth_cli.go"],"test":"internal/cli/login_test.go::TestLoginDeviceSignInFallbackAndProviderChoice","via":["test"],"logs":[],"noLog":"Pending sign-in is distinct from credential issuance.","guard":"the approval flow offers a browser page"} -->

#### Scenario: Revoke a login that cannot be saved

- **WHEN** the Hub issues the key but the local login path cannot be written
- **THEN** the client reports failure and requests revocation. In the reachable-Hub fixture one revocation leaves zero valid new keys.

[Source](../../../internal/cli/login.go) · [TestLoginRefusedOrNotSaved](../../../internal/cli/login_test.go)

<!-- transition {"id":"interactions.save-failed","from":"hub-login.key-delivered","to":"cli-hub-login.login-refused","actor":"operator","event":"finish-login","outcome":"failed","expect":{"newCredentialSaved":false,"revokeCalls":1},"source":["code:internal/cli/login.go"],"test":"internal/cli/login_test.go::TestLoginRefusedOrNotSaved","via":["test"],"logs":[],"noLog":"The probe counts revocations at the test Hub without retaining the key."} -->

### Requirement: Recover the supported usage connection mode

An unsupported positive policy version SHALL prevent a normal session. Peers that negotiate restricted operation SHALL retain diagnosis and the signed-update path when an unsupported policy or an unreadable local usage record blocks ordinary work. An older Hub without a usage policy SHALL NOT be treated as an unsupported positive version.

#### Scenario: Retain the negotiated recovery channel

- **WHEN** an unknown policy version arrives with restricted-link support and an installed restriction handler
- **THEN** the Worker remains connected with reason usage_policy_newer. The operator can obtain diagnostics and update to compatible software.

[Source](../../../internal/worker/agent/connector.go) · [TestUsageRestrictedNewerPolicy](../../../internal/worker/agent/connector_diag_test.go)

<!-- transition {"id":"interactions.restricted","from":"worker-usage.policy-unavailable","to":"interactions.restricted","actor":"worker","event":"negotiate-recovery","outcome":"supported","requires":["supported","unsupported"],"expect":{"connected":true,"reason":"usage_policy_newer"},"source":["code:internal/worker/agent/connector.go","feature:usage.restricted.v1"],"test":"internal/worker/agent/connector_diag_test.go::TestUsageRestrictedNewerPolicy","via":["test"],"logs":[],"noLog":"The fixture reads connector state independently of the warning logger."} -->

#### Scenario: Do not invent a restricted channel

- **WHEN** the policy is newer than supported and the peer did not negotiate the restricted link
- **THEN** the Worker closes the link and enters reconnect backoff.

[Source](../../../internal/worker/agent/connector.go) · [TestUsageRestrictedUnknownPolicyWithoutNegotiationCloses](../../../internal/worker/agent/connector_diag_test.go)

<!-- transition {"id":"interactions.close","from":"worker-usage.policy-unavailable","to":"worker-connection.retry-wait","actor":"worker","event":"negotiate-recovery","outcome":"unsupported","expect":{"closed":true,"backoff":true},"source":["code:internal/worker/agent/connector.go"],"test":"internal/worker/agent/connector_diag_test.go::TestUsageRestrictedUnknownPolicyWithoutNegotiationCloses","via":["test"],"logs":[],"noLog":"The observed outcome is session closure and the backoff state."} -->

#### Scenario: Wait for compatible software

- **WHEN** a Worker remains connected with a newer policy than it can interpret
- **THEN** status continues to show the restriction. Ordinary work is not enabled just because a transport exists.

[Source](../../../internal/worker/agent/connector.go) · [TestUsageRestrictedNewerPolicy](../../../internal/worker/agent/connector_diag_test.go)

<!-- transition {"id":"interactions.limited","from":"interactions.restricted","to":"interactions.restricted","actor":"worker","event":"read-status","outcome":"update-required","stay":"Install compatible software before expecting a normal connection.","expect":{"normalWork":false},"source":["code:internal/worker/agent/connector.go"],"test":"internal/worker/agent/connector_diag_test.go::TestUsageRestrictedNewerPolicy","via":["test"],"logs":[],"noLog":"A read of the restriction code creates no further mutation."} -->

#### Scenario: Preserve diagnostics during a local read failure

- **WHEN** the supported policy cannot be checked because the local store is unreadable, and both sides support a restricted connection
- **THEN** the Worker keeps the operation channel and suppresses ordinary handler startup. The visible reason is usage_registration_pending.

[Source](../../../internal/worker/agent/connector.go) · [TestUsageRestrictedKeepsTheLinkConnected](../../../internal/worker/agent/connector_diag_test.go)

<!-- transition {"id":"interactions.local-error","from":"worker.connected","to":"interactions.waiting-for-store","actor":"worker","event":"read-permission","outcome":"unreadable","expect":{"ordinaryHandlers":0,"reason":"usage_registration_pending"},"source":["code:internal/worker/agent/connector.go"],"test":"internal/worker/agent/connector_diag_test.go::TestUsageRestrictedKeepsTheLinkConnected","via":["test"],"logs":[],"noLog":"The fixture counts handlers rather than capturing console disclosures."} -->

#### Scenario: Reconnect when the store can be read

- **WHEN** the same supported policy can be checked again after the local read failure
- **THEN** the restricted connection is replaced and ordinary handlers resume. Readability and optional exporter acceptance are distinct.

[Source](../../../internal/worker/agent/connector.go) · [TestUsageRestrictedKeepsTheLinkConnected](../../../internal/worker/agent/connector_diag_test.go)

<!-- transition {"id":"interactions.reread","from":"interactions.waiting-for-store","to":"worker.connected","actor":"worker","event":"retry","outcome":"readable","sequence":["interactions.local-error"],"expect":{"oldLinkClosed":true,"restriction":""},"source":["code:internal/worker/agent/connector.go"],"test":"internal/worker/agent/connector_diag_test.go::TestUsageRestrictedKeepsTheLinkConnected","via":["test"],"logs":[],"noLog":"The test records the session transition without measuring log delivery."} -->

### Requirement: Record push results only after the commit gate

The Hub SHALL retain a delivered push receipt for the admitted transfer. Before the final gate, revocation SHALL prevent publication. After the gate, an unreadable receipt SHALL be recorded as unknown because the target may already have published the file.

#### Scenario: Commit a verified push receipt

- **WHEN** the target receives the admitted bytes and trailer and returns a valid created receipt
- **THEN** the Hub returns HTTP 201 and records one delivered file with its manifest digest.

[Source](../../../internal/hub/files/relay.go) · [TestPushRelay](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"interactions.push-success","from":"hub-file-transfer.streaming","to":"hub-file-transfer.delivered","actor":"hub","event":"finish-push","outcome":"delivered","requires":["delivered","unknown","revoked"],"expect":{"status":201,"files":1,"digestRecorded":true},"source":["code:internal/hub/files/relay.go"],"paths":["internal/hub/store/file_transfers.go"],"test":"internal/hub/files/files_test.go::TestPushRelay","via":["test"],"logs":[],"noLog":"The fixture checks the stored receipt and audit grammar. It does not assert an exact set of exported records."} -->

#### Scenario: Distinguish receipt loss from a failed send

- **WHEN** the target receives the verified bytes and commit trailer but returns a truncated, invalid or oversized receipt with HTTP 201
- **THEN** the relay reports an error, records unknown for this transfer and avoids asserting a safe retry.

[Source](../../../internal/hub/files/relay.go) · [TestPushUnreadableReceiptAfterPublicationGate](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"interactions.push-uncertain","from":"hub-file-transfer.streaming","to":"interactions.uncertain","actor":"hub","event":"finish-push","outcome":"unknown","expect":{"outcome":"unknown","trailerDelivered":true},"source":["code:internal/hub/files/relay.go"],"test":"internal/hub/files/files_test.go::TestPushUnreadableReceiptAfterPublicationGate","via":["test"],"logs":[],"noLog":"The evidence comes from the target trailer and persisted transfer state."} -->

#### Scenario: Withdraw access during a transfer

- **WHEN** access is withdrawn before the file publish gate completes
- **THEN** the receiver publishes no final file. Data already streamed does not give the receiver permission to commit.

[Source](../../../internal/hub/files/relay.go) · [TestFilesRevocationDuringATransferPublishesNothing](../../../test/e2e/files_resume_revoke_unix_test.go)

<!-- transition {"id":"interactions.push-revoked","from":"hub-file-transfer.streaming","to":"hub-file-transfer.failed","actor":"hub","event":"finish-push","outcome":"revoked","expect":{"finalFileVisible":false},"source":["code:internal/hub/files/relay.go"],"paths":["internal/worker/agent/exec_files.go"],"test":"test/e2e/files_resume_revoke_unix_test.go::TestFilesRevocationDuringATransferPublishesNothing","via":["test"],"logs":[],"noLog":"The integration test checks the receiver filesystem independently of log events."} -->

### Requirement: Return mobile outcomes to the original attempt

A terminal callback recorded by the Android app or controller SHALL be correlated with the job or self-update attempt before it can affect the Worker or Hub. A managed success needs the original signed controller evidence. A reported self-update outcome does not prove a running build.

#### Scenario: Relay an ordinary install outcome

- **WHEN** an app install initiated from the Worker reaches a final Android result for its job
- **THEN** the dispatcher stores the result for that job before releasing the staged bytes. A routed result still requires Hub acknowledgement.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallOutcomes](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"interactions.app-receipt","from":"android-app-installation.app-installed","to":"worker-app-install.terminal","actor":"worker","event":"read-result","outcome":"ordinary","handoff":{"after":"android-app-installation.outcome","from":"android","to":"worker"},"expect":{"jobBound":true},"source":["code:internal/worker/agent/app_install.go"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallOutcomes","via":["test"],"logs":[],"noLog":"The dispatcher records the result before attempting remote delivery."} -->

#### Scenario: Return the controller proof

- **WHEN** the controller supplies a signed result for an ordinary managed app job bound to its staged copy and enrollment
- **THEN** the relay carries the signed result with the job for independent verification. An app status string alone is not that proof.

[Source](../../../internal/worker/agent/app_controller.go) · [TestManagedInstallRelaysFactsAuthorizationAndResult](../../../internal/worker/agent/app_controller_unix_test.go)

<!-- transition {"id":"interactions.controller-receipt","from":"android-controller-jobs.controller-settled","to":"worker-app-install.terminal","actor":"worker","event":"read-result","outcome":"managed","handoff":{"after":"interactions.ordinary-signed","from":"controller","to":"worker"},"expect":{"proofAttached":true},"source":["code:internal/worker/agent/app_controller.go"],"paths":["internal/hub/workers/app_jobs_controller.go"],"test":"internal/worker/agent/app_controller_unix_test.go::TestManagedInstallRelaysFactsAuthorizationAndResult","via":["test"],"logs":[],"noLog":"The relay is not the final result auditor."} -->

#### Scenario: Read the result of a taken update

- **WHEN** the app reports a terminal self-update status for the current attempt
- **THEN** the Worker reconciles the recorded result before cleaning pending files. Hub success still depends on running-build evidence.

[Source](../../../internal/worker/agent/selfupdate_apk.go) · [TestAPKUpdateReconcilesBeforeCleanup](../../../internal/worker/agent/selfupdate_apk_test.go)

<!-- transition {"id":"interactions.apk-outcome","from":"android-worker-update.update-settled","to":"worker-apk-update.reported","actor":"worker","event":"read-result","outcome":"self-update","handoff":{"after":"android-worker-update.final-status","from":"android","to":"worker"},"expect":{"resultBeforeCleanup":true},"source":["code:internal/worker/agent/selfupdate_apk.go"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt"],"test":"internal/worker/agent/selfupdate_apk_test.go::TestAPKUpdateReconcilesBeforeCleanup","via":["test"],"logs":[],"noLog":"This checkpoint verifies status and local cleanup before any Hub audit."} -->

### Requirement: Preserve the distinction between authentication and usable access

An enrolled Worker with pending approval SHALL be reachable for enrollment without gaining normal operation authority. A local account required to change its password SHALL regain normal navigation only after the password change succeeds.

#### Scenario: Keep an invited Worker pending

- **WHEN** the real Hub accepts the fixture’s one-time invitation and the Worker reconnects before approval
- **THEN** the registry reports the same enrolled Worker online with pending status. An online entry alone proves no operational authorization.

[Source](../../../internal/hub/workers/connect.go) · [TestWorkerEnrollsWithAnInvitationKeyAtTheRealHubAndThenConnectsWithNoTLSFlags](../../../test/e2e/worker_invite_test.go)

<!-- transition {"id":"interactions.pending","from":"hub-worker-wire.authenticated","to":"hub-worker-connection.pending","actor":"hub","event":"admit-peer","outcome":"pending","guard":"approval still required","expect":{"pending":true,"online":true},"source":["code:internal/hub/workers/connect.go"],"paths":["internal/worker/agent/connector.go"],"test":"test/e2e/worker_invite_test.go::TestWorkerEnrollsWithAnInvitationKeyAtTheRealHubAndThenConnectsWithNoTLSFlags","via":["test"],"logs":[],"noLog":"The fixture checks the stored pending row and the online registry."} -->

#### Scenario: Leave the forced password page

- **WHEN** the owner of a temporary credential changes it with valid proof
- **THEN** the account no longer requires a password change. The old password no longer works and other sessions are revoked.

[Source](../../../internal/hub/auth/local/admin.go) · [TestChangePasswordRevokesOtherSessionsOnly](../../../internal/hub/auth/local/admin_test.go)

<!-- transition {"id":"interactions.change-required","from":"hub.password-required","to":"hub.signed-in","actor":"browser-user","event":"replace-temporary","outcome":"changed","expect":{"mustChange":false,"oldPasswordAccepted":false},"source":["code:internal/hub/auth/local/admin.go"],"paths":["internal/hub/api/h_accounts.go"],"test":"internal/hub/auth/local/admin_test.go::TestChangePasswordRevokesOtherSessionsOnly","via":["test"],"logs":[],"noLog":"The probe checks account and session state independently of audit delivery."} -->

### Requirement: Enforce a desktop grant at the destination

The managed desktop attachment SHALL expose tools without independently creating access to other sessions. Each call SHALL follow the current Hub grant. Revocation SHALL affect the next attempted read even when the attachment remains active.

#### Scenario: Start with no grant

- **WHEN** an attached desktop client has no grant to the selected Worker
- **THEN** the caller cannot list that Worker, obtain a snapshot or type to its session. A second attachment of the same application does not bypass the Hub.

[Source](../../../internal/worker/agent/claude_endpoint.go) · [TestClaudeDesktopAppGrantsAndSessions](../../../test/e2e/claude_desktop_unix_test.go)

<!-- transition {"id":"interactions.desktop-denied","from":"claude-client-integration.desktop-attached","to":"claude-client-integration.desktop-attached","actor":"desktop","event":"call-target","outcome":"denied","stay":"An authorized owner can grant access through the Hub.","requires":["denied","view"],"expect":{"snapshotAllowed":false,"typed":false},"source":["code:internal/worker/agent/claude_endpoint.go"],"paths":["internal/mcp/server.go","internal/hub/workers/route.go"],"test":"test/e2e/claude_desktop_unix_test.go::TestClaudeDesktopAppGrantsAndSessions","via":["test"],"logs":[],"noLog":"The test checks the refused operations rather than a diagnostic sink."} -->

#### Scenario: Give the attachment View

- **WHEN** the owner grants View to the selected target
- **THEN** the attachment can list the allowed session and read its snapshot. The target still refuses typing.

[Source](../../../internal/worker/agent/claude_endpoint.go) · [TestClaudeDesktopAppGrantsAndSessions](../../../test/e2e/claude_desktop_unix_test.go)

<!-- transition {"id":"interactions.desktop-view","from":"claude-client-integration.desktop-attached","to":"interactions.desktop-view","actor":"desktop","event":"call-target","outcome":"view","expect":{"snapshotAllowed":true,"typed":false},"source":["code:internal/worker/agent/claude_endpoint.go"],"paths":["internal/mcp/server.go","internal/hub/workers/route.go"],"test":"test/e2e/claude_desktop_unix_test.go::TestClaudeDesktopAppGrantsAndSessions","via":["test"],"logs":[],"noLog":"The consumer verifies the target snapshot and denied write."} -->

#### Scenario: Change the grant to Message

- **WHEN** the same target now allows an agent message and advertises the required features
- **THEN** the target receives the agent prompt through the Hub, including the supported multiline submit case.

[Source](../../../internal/worker/agent/claude_endpoint.go) · [TestClaudeDesktopAppGrantsAndSessions](../../../test/e2e/claude_desktop_unix_test.go)

<!-- transition {"id":"interactions.desktop-message","from":"interactions.desktop-view","to":"interactions.desktop-message","actor":"desktop","event":"prompt","outcome":"delivered","sequence":["interactions.desktop-view"],"expect":{"promptDelivered":true},"source":["code:internal/worker/agent/claude_endpoint.go"],"paths":["internal/mcp/server.go","internal/hub/workers/route.go"],"test":"test/e2e/claude_desktop_unix_test.go::TestClaudeDesktopAppGrantsAndSessions","via":["test"],"logs":[],"noLog":"The receiving session supplies the prompt evidence."} -->

#### Scenario: Revoke while the attachment remains active

- **WHEN** the grant is revoked before the next snapshot
- **THEN** the next read is refused without requiring the desktop process to exit.

[Source](../../../internal/worker/agent/claude_endpoint.go) · [TestClaudeDesktopAppGrantsAndSessions](../../../test/e2e/claude_desktop_unix_test.go)

<!-- transition {"id":"interactions.desktop-revoke","from":"interactions.desktop-message","to":"claude-client-integration.desktop-attached","actor":"desktop","event":"snapshot","outcome":"revoked","sequence":["interactions.desktop-view","interactions.desktop-message"],"expect":{"snapshotAllowed":false},"source":["code:internal/worker/agent/claude_endpoint.go"],"paths":["internal/mcp/server.go","internal/hub/workers/route.go"],"test":"test/e2e/claude_desktop_unix_test.go::TestClaudeDesktopAppGrantsAndSessions","via":["test"],"logs":[],"noLog":"The failed read is checked independently of the revocation audit."} -->

### Requirement: Replace the nominated meter document without conflating withdrawal and ineligibility

The Hub SHALL deliver a current document over the approved Worker link. A user-mode Worker SHALL publish private bytes for that same binding. Removing the final nomination while the recipient remains eligible SHALL deliver a valid empty document. A withdrawal of eligibility instead clears the file.

#### Scenario: Read the selected slot on the Worker

- **WHEN** the eligible link receives the fixture’s nominated session bucket
- **THEN** the Hub’s Team label appears in the single nominated slot of the private Worker document. The user-mode file has permissions 0600.

[Source](../../../internal/worker/agent/readback.go) · [TestUsageReadbackNominationReachesTheWorkersFileAndWithdrawalUpdatesIt](../../../test/e2e/usage_readback_unix_test.go)

<!-- transition {"id":"interactions.meter","from":"hub-usage-readback.document-active","to":"worker-usage-readback.meters-active","actor":"worker","event":"read-nomination","outcome":"published","handoff":{"after":"hub-usage-readback.deliver","from":"hub","to":"worker"},"expect":{"mode":"0600","slots":1,"label":"Team"},"source":["code:internal/worker/agent/readback.go"],"paths":["internal/hub/server/usage_readback_delivery.go"],"test":"test/e2e/usage_readback_unix_test.go::TestUsageReadbackNominationReachesTheWorkersFileAndWithdrawalUpdatesIt","via":["test"],"logs":[],"noLog":"The fixture reads the file independently of delivery metrics."} -->

#### Scenario: Remove the last nominated slot

- **WHEN** the user removes the final nomination without changing Worker eligibility
- **THEN** the Worker still has a valid usage document with zero slots. A missing file would not satisfy this case.

[Source](../../../internal/worker/agent/readback.go) · [TestUsageReadbackNominationReachesTheWorkersFileAndWithdrawalUpdatesIt](../../../test/e2e/usage_readback_unix_test.go)

<!-- transition {"id":"interactions.meter-empty","from":"worker-usage-readback.meters-active","to":"worker-usage-readback.meters-active","actor":"worker","event":"withdraw-slot","outcome":"empty","stay":"A later nomination can repopulate the same document.","sequence":["interactions.meter"],"expect":{"exists":true,"slots":0},"source":["code:internal/worker/agent/readback.go"],"paths":["internal/hub/server/usage_readback_delivery.go"],"test":"test/e2e/usage_readback_unix_test.go::TestUsageReadbackNominationReachesTheWorkersFileAndWithdrawalUpdatesIt","via":["test"],"logs":[],"noLog":"The readback assertion checks the schema and slot count."} -->

### Requirement: Separate revision acknowledgement from installation proof

The controller SHALL require signing for Worker self-update evidence. An ordinary managed application result can reach the Hub without a signature. The Hub SHALL distinguish receipt of a revision from verification of its controller statement. A managed claim without matching proof SHALL NOT be exposed as an installed application.

#### Scenario: Carry the proof for an ordinary managed application

- **WHEN** the enrolled controller signs the result of a matching application install
- **THEN** the app passes the signed statement to the Worker for the same job. The Worker can relay the statement with that revision.

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt) · [TestManagedInstallRelaysFactsAuthorizationAndResult](../../../internal/worker/agent/app_controller_unix_test.go)

<!-- transition {"id":"interactions.ordinary-signed","from":"android-controller-jobs.controller-committing","to":"android-controller-jobs.controller-settled","actor":"controller","event":"sign-application-result","outcome":"signed","guard":"ordinary managed app with a signed result","expect":{"proofAttached":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt"],"paths":["internal/worker/agent/app_controller.go"],"test":"internal/worker/agent/app_controller_unix_test.go::TestManagedInstallRelaysFactsAuthorizationAndResult","via":["test"],"logs":[],"noLog":"The relay fixture observes the attached proof before Hub audit."} -->

#### Scenario: Require the dedicated update proof

- **WHEN** the Hub receives a result for a managed Worker self-update
- **THEN** the dedicated authorization, generation, digest and installed version must agree. Repeating an acknowledged revision without a signature does not establish a new verified receipt.

[Source](../../../internal/hub/workers/app_jobs_controller.go) · [TestManagedWorkerRecoveryRequiresIndependentAuthorityAndSignedResult](../../../internal/hub/workers/app_jobs_controller_test.go)

<!-- transition {"id":"interactions.worker-proof","from":"android-controller-jobs.controller-settled","to":"hub-android-updates.managed","actor":"hub","event":"validate-worker-result","outcome":"verified","guard":"self-update with matching proof","handoff":{"after":"android-controller-jobs.worker-update-result","from":"controller","to":"hub"},"expect":{"ordinaryInstallProofSufficient":false},"source":["code:internal/hub/workers/app_jobs_controller.go"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt"],"test":"internal/hub/workers/app_jobs_controller_test.go::TestManagedWorkerRecoveryRequiresIndependentAuthorityAndSignedResult","via":["test"],"logs":[],"noLog":"This case checks the verification result and persistence rather than an exported log."} -->

#### Scenario: Acknowledge a revision without certifying installation

- **WHEN** the Hub receives a new installed claim for a managed app with a missing statement or one signed by the wrong key
- **THEN** the Hub may acknowledge the revision and mark the audit detail unverified. It reports the unverified installed claim as failed with controller_result_unverified. Ordinary jobs without a controller retain their own result rules.

[Source](../../../internal/hub/workers/app_jobs_controller.go) · [TestControllerEnrollAuthorizeAndVerify](../../../internal/hub/workers/app_jobs_controller_test.go)

<!-- transition {"id":"interactions.receipt-only","from":"worker-app-install.terminal","to":"interactions.unverified","actor":"hub","event":"verify-application","outcome":"unverified","end":true,"guard":"managed job with no matching controller proof","expect":{"receiptAcknowledged":true,"reason":"controller_result_unverified"},"source":["code:internal/hub/workers/app_jobs_controller.go"],"paths":["internal/hub/workers/app_jobs.go"],"test":"internal/hub/workers/app_jobs_controller_test.go::TestControllerEnrollAuthorizeAndVerify","via":["test"],"logs":["app_install_result@audit"]} -->
