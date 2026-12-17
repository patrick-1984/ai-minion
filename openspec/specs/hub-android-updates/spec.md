# Android release selection and recovery Specification

## Purpose

A package listed on a release, a verified Android build, a dispatched update and a Worker observed running that build are four distinct facts. The Hub tracks them per enrollment.

## Requirements

### Requirement: Resolve the actual Android payload

The Android catalog SHALL consider compatible component releases and the APK build carried by stable releases. It SHALL distinguish incomplete discovery from a complete search with no newer candidate. Reused APK bytes SHALL match the verified target.

#### Scenario: Find a Worker update independent of the Hub version

- **WHEN** the connected Android Worker supports component updates and the catalog verifies a newer compatible build
- **THEN** the catalog can select that build even when the Hub itself has not changed.

[Source](../../../internal/hub/updates/android.go) · [TestAppAutoUpdaterOlderHubSendsTheNewerAndroidBuild](../../../internal/hub/server/mod_app_update_test.go)

<!-- transition {"id":"hub-android-updates.component","from":"hub.online","to":"hub-android-updates.eligible","actor":"hub","event":"discover","outcome":"newer","requires":["newer","incomplete","carried"],"expect":{"newerBuild":true},"source":["code:internal/hub/updates/android.go","hub:app-update"],"paths":["internal/hub/server/mod_app_update.go"],"test":"internal/hub/server/mod_app_update_test.go::TestAppAutoUpdaterOlderHubSendsTheNewerAndroidBuild","via":["test"],"logs":[],"noLog":"Catalog selection precedes any attempt audit."} -->

#### Scenario: Keep an incomplete search visible

- **WHEN** a required release lookup fails before the catalog can resolve the target
- **THEN** discovery remains incomplete. The page cannot claim that the device is up to date.

[Source](../../../internal/hub/updates/android.go) · [TestAndroidCatalogIncompleteIsNotUpToDate](../../../internal/hub/updates/android_test.go)

<!-- transition {"id":"hub-android-updates.unknown","from":"hub.online","to":"hub.online","actor":"hub","event":"discover","outcome":"incomplete","stay":"A later completed discovery can decide eligibility.","expect":{"upToDate":false,"complete":false},"source":["code:internal/hub/updates/android.go"],"test":"internal/hub/updates/android_test.go::TestAndroidCatalogIncompleteIsNotUpToDate","via":["test"],"logs":[],"noLog":"An incomplete lookup is not an installation outcome."} -->

#### Scenario: Recognize an unchanged Worker

- **WHEN** the newer release tag carries the same installed APK build
- **THEN** the catalog does not send an update just to match the release tag.

[Source](../../../internal/hub/updates/android.go) · [TestAndroidCatalogCarriedOnly](../../../internal/hub/updates/android_test.go)

<!-- transition {"id":"hub-android-updates.carried","from":"hub.online","to":"hub.online","actor":"hub","event":"discover","outcome":"carried","stay":"The running Worker can wait for a genuinely newer payload.","expect":{"dispatch":false},"source":["code:internal/hub/updates/android.go"],"test":"internal/hub/updates/android_test.go::TestAndroidCatalogCarriedOnly","via":["test"],"logs":[],"noLog":"No new install job is created."} -->

#### Scenario: Open a verified download

- **WHEN** the Android download handler requests bytes for an already cached release asset
- **THEN** the cache associates the file with the verified candidate and rejects an invalid size or digest before reuse.

[Source](../../../internal/hub/updates/apk_cache.go) · [TestAPKCache](../../../internal/hub/updates/apk_cache_test.go)

<!-- transition {"id":"hub-android-updates.cache","from":"hub-android-updates.eligible","to":"hub-android-updates.eligible","actor":"hub","event":"download","outcome":"checked","stay":"Obtaining an APK does not select a device or schedule an update.","expect":{"verifiedBytesRequired":true},"source":["code:internal/hub/updates/apk_cache.go","web:GET /workers/add/android-apk"],"paths":["internal/hub/web/page_android_apk.go"],"test":"internal/hub/updates/apk_cache_test.go::TestAPKCache","via":["test"],"logs":[],"noLog":"A download is separate from changing a Worker."} -->

### Requirement: Reserve an automatic update under current policy

The Hub SHALL consider online, approved, update-capable Android Workers. Per-Worker off and manual choices SHALL take precedence over the unattended preset and automatic defaults. Before routing, the Hub SHALL verify current policy, actor, discovery and candidate and reserve the attempt in persistent storage.

#### Scenario: Explain the effective policy

- **WHEN** an administrator inspects a device with an explicit manual choice and an unattended preset
- **THEN** manual still wins. The panel reports the effective policy and its source.

[Source](../../../internal/hub/store/worker_app_update.go) · [TestEffectiveAppUpdatePrecedence](../../../internal/hub/store/worker_app_update_test.go)

<!-- transition {"id":"hub-android-updates.policy","from":"hub-android-updates.eligible","to":"hub-android-updates.eligible","actor":"hub","event":"inspect","outcome":"manual","stay":"The operator can change policy independently of the current attempt.","expect":{"automatic":false},"source":["code:internal/hub/store/worker_app_update.go","web:GET /w/{worker}/app-update","migration:hub/0042_worker_app_update","migration:hub/0059_worker_app_update_manual"],"paths":["internal/hub/web/page_worker_app_update.go"],"test":"internal/hub/store/worker_app_update_test.go::TestEffectiveAppUpdatePrecedence","via":["test"],"logs":[],"noLog":"Reading the effective policy does not change it."} -->

#### Scenario: Set the unattended preset

- **WHEN** an administrator changes the preset on the selected Worker
- **THEN** the Hub records the preset separately from the reported device-side application state. Only an administrator can edit it.

[Source](../../../internal/hub/web/page_worker_unattended.go) · [TestWorkerUnattendedPanel](../../../internal/hub/web/page_worker_unattended_test.go)

<!-- transition {"id":"hub-android-updates.preset","from":"hub.online","to":"hub.online","actor":"administrator","event":"set-preset","outcome":"changed","stay":"A later device report can update the application state.","expect":{"adminRequired":true},"source":["code:internal/hub/web/page_worker_unattended.go","web:GET /w/{worker}/unattended","web:POST /w/{worker}/unattended","op:worker_unattended_set","op:worker_unattended_panel","op:worker_unattended","cli:worker_unattended","cli:worker_unattended_panel","cli:worker_unattended_set","migration:hub/0056_worker_unattended"],"paths":["internal/hub/store/worker_app_update.go"],"test":"internal/hub/web/page_worker_unattended_test.go::TestWorkerUnattendedPanel","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Apply a Worker-specific policy

- **WHEN** an administrator chooses a Worker-specific automatic update policy
- **THEN** the authenticated action records the choice for that Worker. The panel re-evaluates the effective source.

[Source](../../../internal/hub/web/page_worker_app_update.go) · [TestWorkerAppUpdatePanelShowsTheEffectivePolicy](../../../internal/hub/web/page_worker_app_update_test.go)

<!-- transition {"id":"hub-android-updates.manual","from":"hub-android-updates.eligible","to":"hub-android-updates.eligible","actor":"administrator","event":"set-policy","outcome":"changed","stay":"The next scheduler pass evaluates the saved decision.","expect":{"workerScoped":true},"source":["code:internal/hub/web/page_worker_app_update.go","op:worker_app_update_set","web:POST /w/{worker}/app-update","cli:worker_app_update_set"],"paths":["internal/hub/store/worker_app_update.go"],"test":"internal/hub/web/page_worker_app_update_test.go::TestWorkerAppUpdatePanelShowsTheEffectivePolicy","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Persist before dispatch

- **WHEN** the current actor and verified candidate remain eligible
- **THEN** the Hub stores the request identity and target before routing an automatic Worker update.

[Source](../../../internal/hub/server/mod_app_update.go) · [TestAppAutoUpdaterReservesBeforeSending](../../../internal/hub/server/mod_app_update_test.go)

<!-- transition {"id":"hub-android-updates.reserve","from":"hub-android-updates.eligible","to":"hub-android-updates.sent","actor":"hub","event":"dispatch","outcome":"reserved","requires":["reserved","withdrawn"],"expect":{"persistBeforeCall":true},"source":["code:internal/hub/server/mod_app_update.go","migration:hub/0062_android_update_attempt"],"paths":["internal/hub/store/android_update_attempt.go"],"test":"internal/hub/server/mod_app_update_test.go::TestAppAutoUpdaterReservesBeforeSending","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Withdraw authority before forwarding

- **WHEN** the effective policy changes between planning and dispatch
- **THEN** the Hub skips the send under the obsolete authorization.

[Source](../../../internal/hub/server/mod_app_update.go) · [TestAppAutoUpdaterRechecksPolicyBeforeDispatch](../../../internal/hub/server/mod_app_update_test.go)

<!-- transition {"id":"hub-android-updates.withdraw","from":"hub-android-updates.eligible","to":"hub.online","actor":"hub","event":"dispatch","outcome":"withdrawn","expect":{"sent":false},"source":["code:internal/hub/server/mod_app_update.go"],"test":"internal/hub/server/mod_app_update_test.go::TestAppAutoUpdaterRechecksPolicyBeforeDispatch","via":["test"],"logs":[],"noLog":"The policy recheck prevents dispatch of the obsolete attempt."} -->

### Requirement: Reconcile uncertain delivery and back off safely

A typed transient failure SHALL be retried after one, six and twenty-four hours, stopping after the third retry fails. Pending or offline delivery SHALL defer without spending a retry. Unknown delivery SHALL be reconciled against the Worker job. An unclassified failure SHALL require attention. Only a reconnect after the send with the targeted running build can confirm installation.

#### Scenario: Keep approval pending

- **WHEN** the matching Worker reports a pending Android confirmation
- **THEN** the Hub treats it as an active attempt and waits without duplicating it.

[Source](../../../internal/hub/server/mod_app_update.go) · [TestAppAutoUpdaterWaitingApprovalIsActive](../../../internal/hub/server/mod_app_update_test.go)

<!-- transition {"id":"hub-android-updates.wait","from":"hub-android-updates.sent","to":"hub-android-updates.sent","actor":"hub","event":"observe","outcome":"approval","stay":"The next status or reconnect resolves the pending attempt.","requires":["approval","unknown","transient","attention","installed","blocked"],"expect":{"active":true,"resent":false},"source":["code:internal/hub/server/mod_app_update.go"],"test":"internal/hub/server/mod_app_update_test.go::TestAppAutoUpdaterWaitingApprovalIsActive","via":["test"],"logs":[],"noLog":"No terminal result is recorded for a pending confirmation."} -->

#### Scenario: Reconcile an interrupted call

- **WHEN** the Hub cannot tell whether its send reached the Worker
- **THEN** the Hub queries matching job status before considering another action. A missing reply alone does not permit a second installation.

[Source](../../../internal/hub/server/mod_app_update.go) · [TestAppAutoUpdaterReconcilesUnknownDelivery](../../../internal/hub/server/mod_app_update_test.go)

<!-- transition {"id":"hub-android-updates.unknown-delivery","from":"hub-android-updates.sent","to":"hub-android-updates.sent","actor":"hub","event":"observe","outcome":"unknown","stay":"Poll for correlated state or surface the unknown result for attention.","expect":{"blindRetry":false},"source":["code:internal/hub/server/mod_app_update.go"],"test":"internal/hub/server/mod_app_update_test.go::TestAppAutoUpdaterReconcilesUnknownDelivery","via":["test"],"logs":[],"noLog":"Reconciliation is a status read until the outcome is classified."} -->

#### Scenario: Schedule a typed retry

- **WHEN** a matching failure has an explicitly retryable reason and retries remain
- **THEN** the next attempt uses the next backoff interval. Retry timing is stored for the Worker and target.

[Source](../../../internal/hub/server/mod_app_update.go) · [TestAppAutoUpdaterRetriesTypedTransientFailures](../../../internal/hub/server/mod_app_update_test.go)

<!-- transition {"id":"hub-android-updates.backoff","from":"hub-android-updates.sent","to":"hub-android-updates.waiting","actor":"hub","event":"observe","outcome":"transient","expect":{"hours":[1,6,24]},"source":["code:internal/hub/server/mod_app_update.go"],"paths":["internal/hub/store/android_update_attempt.go"],"test":"internal/hub/server/mod_app_update_test.go::TestAppAutoUpdaterRetriesTypedTransientFailures","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Wait for the due time

- **WHEN** a deferred retry reaches its deadline
- **THEN** the scheduler returns to eligibility checks before sending the same target again.

[Source](../../../internal/hub/server/mod_app_update.go) · [TestAppAutoUpdaterTypedRetryDispatchesAtEachDeadline](../../../internal/hub/server/mod_app_update_test.go)

<!-- transition {"id":"hub-android-updates.retry","from":"hub-android-updates.waiting","to":"hub-android-updates.eligible","actor":"hub","event":"deadline","outcome":"due","sequence":["hub-android-updates.backoff"],"expect":{"earlyRetry":false},"source":["code:internal/hub/server/mod_app_update.go"],"test":"internal/hub/server/mod_app_update_test.go::TestAppAutoUpdaterTypedRetryDispatchesAtEachDeadline","via":["test"],"logs":[],"noLog":"The timer itself is not a new update request."} -->

#### Scenario: Avoid guessing from text

- **WHEN** an ordinary failure lacks a classified transient reason
- **THEN** the Hub stops automatic retries and exposes the need for attention.

[Source](../../../internal/hub/server/mod_app_update.go) · [TestAppAutoUpdaterNeverRetriesUnclassified](../../../internal/hub/server/mod_app_update_test.go)

<!-- transition {"id":"hub-android-updates.unclassified","from":"hub-android-updates.sent","to":"hub-android-updates.attention","actor":"hub","event":"observe","outcome":"attention","expect":{"automaticRetry":false},"source":["code:internal/hub/server/mod_app_update.go"],"test":"internal/hub/server/mod_app_update_test.go::TestAppAutoUpdaterNeverRetriesUnclassified","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Respect an incompatible build or rollback

- **WHEN** the Worker reports rollback or a permanent incompatibility
- **THEN** the attempt is blocked instead of repeating an ineligible update.

[Source](../../../internal/hub/server/mod_app_update.go) · [TestAppAutoUpdaterTypedReasonCodes](../../../internal/hub/server/mod_app_update_test.go)

<!-- transition {"id":"hub-android-updates.block","from":"hub-android-updates.sent","to":"hub-android-updates.blocked","actor":"hub","event":"observe","outcome":"blocked","end":true,"expect":{"retry":false},"source":["code:internal/hub/server/mod_app_update.go"],"test":"internal/hub/server/mod_app_update_test.go::TestAppAutoUpdaterTypedReasonCodes","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Verify the running build

- **WHEN** a later connection for the same Worker reports the attempt’s target build
- **THEN** the persisted in-flight attempt can become successful. Acceptance or a pre-existing connection is insufficient.

[Source](../../../internal/hub/server/mod_app_update.go) · [TestAppAutoUpdaterOlderHubSendsTheNewerAndroidBuild](../../../internal/hub/server/mod_app_update_test.go)

<!-- transition {"id":"hub-android-updates.installed","from":"hub-android-updates.sent","to":"hub-android-updates.installed","actor":"hub","event":"observe","outcome":"installed","end":true,"expect":{"postSendConnection":true,"runningMatchesTarget":true},"source":["code:internal/hub/server/mod_app_update.go"],"paths":["internal/hub/store/android_update_attempt.go"],"test":"internal/hub/server/mod_app_update_test.go::TestAppAutoUpdaterOlderHubSendsTheNewerAndroidBuild","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Adopt an explicit attempt

- **WHEN** an operator starts a matching explicit Worker update after a failure
- **THEN** the Hub can follow the Worker job rather than sending another automatic attempt.

[Source](../../../internal/hub/server/mod_app_update.go) · [TestAppAutoUpdaterAdoptsTheExplicitJob](../../../internal/hub/server/mod_app_update_test.go)

<!-- transition {"id":"hub-android-updates.manual-job","from":"hub-android-updates.attention","to":"hub-android-updates.sent","actor":"hub","event":"adopt","outcome":"matched","expect":{"duplicateSend":false},"source":["code:internal/hub/server/mod_app_update.go"],"test":"internal/hub/server/mod_app_update_test.go::TestAppAutoUpdaterAdoptsTheExplicitJob","via":["test"],"logs":[],"noLog":"Adoption reconciles a job that already has an initiating actor."} -->

### Requirement: Require an independently authorized managed recovery

A recovery attempt SHALL require a matching terminal Android permission refusal, a current eligible Worker and a ready enrolled device owner with update and idle-reservation support. It SHALL reject cancellation, UI involvement, an unrelated target and a changed actor. The Hub SHALL recheck authorization after staging. A recorded submission SHALL fence any further dispatch of that recovery.

#### Scenario: Stage a managed recovery

- **WHEN** the failed ordinary job matches the current attempt and running build, is final with OS status 3 and a recognized permission denial, and the managed path is ready
- **THEN** the Hub persists a recovery identity and stages the verified APK through the normal transfer gate. It cannot overwrite an unrelated file.

[Source](../../../internal/hub/server/android_recovery.go) · [TestManagedRecoveryDispatchAndProof](../../../internal/hub/server/android_recovery_test.go)

<!-- transition {"id":"hub-android-updates.recover","from":"hub-android-updates.attention","to":"hub-android-updates.staged","actor":"hub","event":"recover","outcome":"eligible","requires":["eligible","ineligible"],"expect":{"recoveryIdRequired":true,"overwrite":false},"source":["code:internal/hub/server/android_recovery.go","migration:hub/0064_managed_worker_updates"],"paths":["internal/hub/server/android_recovery_authority.go"],"test":"internal/hub/server/android_recovery_test.go::TestManagedRecoveryDispatchAndProof","via":["test"],"logs":[],"noLog":"This checkpoint tests staging before submission, without asserting a recovery outcome."} -->

#### Scenario: Leave a user decision alone

- **WHEN** the earlier job requested UI, showed UI, was cancelled or failed for another reason
- **THEN** the ordinary failure cannot authorize managed recovery.

[Source](../../../internal/hub/server/android_recovery_authority.go) · [TestAndroidRecoveryAuthorization](../../../internal/hub/server/android_recovery_authority_test.go)

<!-- transition {"id":"hub-android-updates.exclude","from":"hub-android-updates.attention","to":"hub-android-updates.attention","actor":"hub","event":"recover","outcome":"ineligible","stay":"An administrator can investigate or make a separate explicit request.","expect":{"managedInstall":false},"source":["code:internal/hub/server/android_recovery_authority.go"],"test":"internal/hub/server/android_recovery_authority_test.go::TestAndroidRecoveryAuthorization","via":["test"],"logs":[],"noLog":"The eligibility predicate grants no controller operation."} -->

#### Scenario: Check the staged bytes again

- **WHEN** the actor, tag and digest still match after staging
- **THEN** the Hub can submit the recovery job with independent controller authorization and wait for proof.

[Source](../../../internal/hub/workers/app_jobs_controller.go) · [TestManagedWorkerRecoveryRequiresIndependentAuthorityAndSignedResult](../../../internal/hub/workers/app_jobs_controller_test.go)

<!-- transition {"id":"hub-android-updates.submit","from":"hub-android-updates.staged","to":"hub-android-updates.managed","actor":"hub","event":"submit","outcome":"authorized","requires":["authorized","stale"],"expect":{"independentAuthority":true,"proofRequired":true},"source":["code:internal/hub/workers/app_jobs_controller.go"],"paths":["internal/hub/server/android_recovery.go"],"test":"internal/hub/workers/app_jobs_controller_test.go::TestManagedWorkerRecoveryRequiresIndependentAuthorityAndSignedResult","via":["test"],"logs":[],"noLog":"Submission alone is not a terminal result audit."} -->

#### Scenario: Prevent a changed target from inheriting consent

- **WHEN** authorization or the artifact no longer matches the original recovery intent
- **THEN** the Hub withholds the managed grant. Pre-forwarding attempts are bounded to three.

[Source](../../../internal/hub/server/android_recovery_authority.go) · [TestAndroidRecoveryAuthorization](../../../internal/hub/server/android_recovery_authority_test.go)

<!-- transition {"id":"hub-android-updates.reject","from":"hub-android-updates.staged","to":"hub-android-updates.attention","actor":"hub","event":"submit","outcome":"stale","expect":{"signedGrant":false},"source":["code:internal/hub/server/android_recovery_authority.go"],"paths":["internal/hub/server/android_recovery.go"],"test":"internal/hub/server/android_recovery_authority_test.go::TestAndroidRecoveryAuthorization","via":["test"],"logs":[],"noLog":"The authorization callback returns a refusal before signing."} -->

#### Scenario: Keep a submitted recovery unique

- **WHEN** a recovery submission was already recorded but its routed answer was lost
- **THEN** the Hub does not re-submit the recorded recovery on the next pass.

[Source](../../../internal/hub/server/android_recovery.go) · [TestManagedRecoveryDispatchAndProof](../../../internal/hub/server/android_recovery_test.go)

<!-- transition {"id":"hub-android-updates.dedupe","from":"hub-android-updates.managed","to":"hub-android-updates.managed","actor":"hub","event":"poll","outcome":"submitted","stay":"A correlated proof and later reconnect can establish success.","expect":{"resubmitted":false},"source":["code:internal/hub/server/android_recovery.go","migration:hub/0065_android_recovery_submission"],"paths":["internal/hub/store/android_update_attempt.go"],"test":"internal/hub/server/android_recovery_test.go::TestManagedRecoveryDispatchAndProof","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured.","requires":["submitted","verified"]} -->

#### Scenario: Settle a managed installation

- **WHEN** verified recovery evidence matches the stored submission and the same Worker reconnects running the target after dispatch
- **THEN** the Hub can record installed success for that exact attempt.

[Source](../../../internal/hub/server/android_recovery.go) · [TestManagedRecoveryDispatchAndProof](../../../internal/hub/server/android_recovery_test.go)

<!-- transition {"id":"hub-android-updates.proof","from":"hub-android-updates.managed","to":"hub-android-updates.installed","actor":"hub","event":"poll","outcome":"verified","expect":{"proofMatches":true,"runningMatchesTarget":true},"source":["code:internal/hub/server/android_recovery.go"],"paths":["internal/hub/server/mod_app_update.go","internal/hub/store/android_update_attempt.go"],"test":"internal/hub/server/android_recovery_test.go::TestManagedRecoveryDispatchAndProof","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->
