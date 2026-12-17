# Android self-update handoff Specification

## Purpose

The native Worker stages a verified APK and negotiates a commit window with the Android application. The same attempt must survive a process restart, an idle wait and a second check at unlock.

## Requirements

### Requirement: Stage an authenticated Android build

A supervised Android Worker SHALL use the APK route instead of overwriting its embedded executable. The Worker SHALL distinguish the release tag from the carried APK build, verify the expected package artifact and preserve the signed verification material for a separate app-side check.

#### Scenario: Use the mobile update adapter

- **WHEN** the managed Android Worker is asked to replace its embedded program
- **THEN** the native executable update is blocked. Updates must use the application package path.

[Source](../../../internal/worker/agent/selfupdate_block.go) · [TestManagedUpdateBlock](../../../internal/worker/agent/managed_mode_test.go)

<!-- transition {"id":"worker-apk-update.select","from":"worker.ready","to":"worker-apk-update.mobile","actor":"worker","event":"choose-updater","outcome":"apk","expect":{"nativeReplace":false},"source":["code:internal/worker/agent/selfupdate_block.go"],"test":"internal/worker/agent/managed_mode_test.go::TestManagedUpdateBlock","via":["test"],"logs":[],"noLog":"The managed installation check makes no package request."} -->

#### Scenario: Verify a component release

- **WHEN** the selected Android-only release has an authenticated base manifest and signed APK checksums
- **THEN** the Worker stages the APK and verification material for the requested tag. The application can verify the staged bytes again.

[Source](../../../internal/version/apk.go) · [TestStageAPKOnlyReleaseUsesBaseManifest](../../../internal/version/apk_test.go)

<!-- transition {"id":"worker-apk-update.stage","from":"worker-apk-update.mobile","to":"worker-apk-update.staged","actor":"worker","event":"stage","outcome":"valid","requires":["valid","invalid","unchanged"],"expect":{"signedChecksums":true,"staged":true},"source":["code:internal/version/apk.go","cli:worker apk-verify"],"paths":["internal/cli/worker_apk_verify.go","internal/worker/agent/selfupdate_apk.go"],"test":"internal/version/apk_test.go::TestStageAPKOnlyReleaseUsesBaseManifest","via":["test"],"logs":[],"noLog":"The staging test validates signed files before handoff."} -->

#### Scenario: Clean up a bad download

- **WHEN** the downloaded package fails its authenticated digest check
- **THEN** the stage operation fails and leaves no installable candidate.

[Source](../../../internal/version/apk.go) · [TestStageAPKTamperedDownloadLeavesNothing](../../../internal/version/apk_test.go)

<!-- transition {"id":"worker-apk-update.digest","from":"worker-apk-update.mobile","to":"worker-apk-update.failed","actor":"worker","event":"stage","outcome":"invalid","end":true,"expect":{"staged":false},"source":["code:internal/version/apk.go"],"test":"internal/version/apk_test.go::TestStageAPKTamperedDownloadLeavesNothing","via":["test"],"logs":[],"noLog":"Failed staging never submits a request to the app."} -->

#### Scenario: Skip the currently installed component

- **WHEN** the release tag is newer but the authenticated staged APK build already matches the Worker
- **THEN** the Worker reports up to date without performing an installation.

[Source](../../../internal/worker/agent/selfupdate_apk.go) · [TestAPKUpdateStagedUpToDate](../../../internal/worker/agent/selfupdate_apk_test.go)

<!-- transition {"id":"worker-apk-update.carried","from":"worker-apk-update.mobile","to":"worker-apk-update.current","actor":"worker","event":"stage","outcome":"unchanged","end":true,"expect":{"upToDate":true,"submitted":false},"source":["code:internal/worker/agent/selfupdate_apk.go"],"test":"internal/worker/agent/selfupdate_apk_test.go::TestAPKUpdateStagedUpToDate","via":["test"],"logs":[],"noLog":"No installation result is produced for an unchanged build."} -->

### Requirement: Require an idle commit window unless explicitly overridden

The normal path SHALL wait for an idle device, including attached clients, busy agents and dialogs. A failure to list sessions SHALL defer the idle path. An explicit immediate update may skip this wait. The Worker SHALL hold new session creation before the final idle recheck. Preparation alone SHALL NOT authorize commit.

#### Scenario: Protect an active session

- **WHEN** a client is attached or a classified agent is busy or awaiting an answer
- **THEN** the updater waits rather than handing over the APK, subject to a bounded idle wait.

[Source](../../../internal/worker/agent/selfupdate_apk.go) · [TestUpdateIdleFromSessionState](../../../internal/worker/agent/selfupdate_apk_test.go)

<!-- transition {"id":"worker-apk-update.busy","from":"worker-apk-update.staged","to":"worker-apk-update.staged","actor":"worker","event":"offer","outcome":"busy","stay":"Recheck the current sessions. The idle wait is bounded to 24 hours.","requires":["busy","ready","immediate"],"expect":{"idle":false},"source":["code:internal/worker/agent/selfupdate_apk.go"],"test":"internal/worker/agent/selfupdate_apk_test.go::TestUpdateIdleFromSessionState","via":["test"],"logs":[],"noLog":"The idle predicate never submits an Android install request."} -->

#### Scenario: Hand over one correlated request

- **WHEN** idleness permits the ordinary path
- **THEN** the Worker publishes the handoff with the attempt ID and a two-minute pickup deadline.

[Source](../../../internal/worker/agent/selfupdate_apk.go) · [TestAPKUpdateWaitsForIdleAndHandsOver](../../../internal/worker/agent/selfupdate_apk_test.go)

<!-- transition {"id":"worker-apk-update.offer","from":"worker-apk-update.staged","to":"worker-apk-update.offered","actor":"worker","event":"offer","outcome":"ready","expect":{"pickupSeconds":120},"source":["code:internal/worker/agent/selfupdate_apk.go"],"test":"internal/worker/agent/selfupdate_apk_test.go::TestAPKUpdateWaitsForIdleAndHandsOver","via":["test"],"logs":[],"noLog":"The handoff is an atomic private-file exchange."} -->

#### Scenario: Honor an immediate request

- **WHEN** an authorized update explicitly asks for immediate application
- **THEN** the Worker skips the idle delay and hands off a verified candidate. The request does not override Android installation policy.

[Source](../../../internal/worker/agent/selfupdate_apk.go) · [TestAPKUpdateNowSkipsTheIdleWait](../../../internal/worker/agent/selfupdate_apk_test.go)

<!-- transition {"id":"worker-apk-update.now","from":"worker-apk-update.staged","to":"worker-apk-update.offered","actor":"worker","event":"offer","outcome":"immediate","expect":{"idleWait":false},"source":["code:internal/worker/agent/selfupdate_apk.go"],"test":"internal/worker/agent/selfupdate_apk_test.go::TestAPKUpdateNowSkipsTheIdleWait","via":["test"],"logs":[],"noLog":"The test checks Worker handoff, before any Android installer result."} -->

#### Scenario: Withdraw an abandoned handoff

- **WHEN** the app does not take the request before the pickup deadline
- **THEN** the Worker withdraws the pending request so a later app tick cannot execute it.

[Source](../../../internal/worker/agent/selfupdate_apk.go) · [TestAPKUpdateNotTakenByTheAppIsWithdrawn](../../../internal/worker/agent/selfupdate_apk_test.go)

<!-- transition {"id":"worker-apk-update.untaken","from":"worker-apk-update.offered","to":"worker-apk-update.failed","actor":"worker","event":"pickup","outcome":"expired","requires":["expired","prepared"],"expect":{"pending":false},"source":["code:internal/worker/agent/selfupdate_apk.go"],"test":"internal/worker/agent/selfupdate_apk_test.go::TestAPKUpdateNotTakenByTheAppIsWithdrawn","via":["test"],"logs":[],"noLog":"The withdrawal is observed at the handoff file."} -->

#### Scenario: Authorize commit only after preparation

- **WHEN** the app acknowledges the attempt and prepares the installer session
- **THEN** the Worker grants commit only after readiness, a session-creation hold and any required fresh idle check.

[Source](../../../internal/worker/agent/selfupdate_apk.go) · [TestAPKGoAheadOnlyAfterPreparation](../../../internal/worker/agent/selfupdate_apk_test.go)

<!-- transition {"id":"worker-apk-update.prepared","from":"worker-apk-update.offered","to":"worker-apk-update.committing","actor":"worker","event":"pickup","outcome":"prepared","sequence":["worker-apk-update.offer"],"expect":{"preparedBeforeCommit":true},"source":["code:internal/worker/agent/selfupdate_apk.go"],"test":"internal/worker/agent/selfupdate_apk_test.go::TestAPKGoAheadOnlyAfterPreparation","via":["test"],"logs":[],"noLog":"The private commit flag is checked separately from final installation."} -->

#### Scenario: Renew the lease after waiting for unlock

- **WHEN** a silent update enters another unlock wait
- **THEN** an earlier commit permission cannot carry into the new wait. A fresh idle lease is required.

[Source](../../../internal/worker/agent/selfupdate_apk.go) · [TestAPKSilentUnlockNeedsFreshIdleLease](../../../internal/worker/agent/selfupdate_apk_test.go)

<!-- transition {"id":"worker-apk-update.unlock","from":"worker-apk-update.committing","to":"worker-apk-update.offered","actor":"worker","event":"recheck","outcome":"unlock","requires":["unlock","restart","finished"],"expect":{"reuseLease":false},"source":["code:internal/worker/agent/selfupdate_apk.go"],"test":"internal/worker/agent/selfupdate_apk_test.go::TestAPKSilentUnlockNeedsFreshIdleLease","via":["test"],"logs":[],"noLog":"A lease renewal is an app-to-Worker handshake, not a result."} -->

#### Scenario: Forget pre-restart permission

- **WHEN** the Worker restarts with a persisted commit go-ahead
- **THEN** the saved permission is retracted before resuming the still-current attempt.

[Source](../../../internal/worker/agent/selfupdate_apk.go) · [TestAPKStartUpTakesASavedGoAheadBack](../../../internal/worker/agent/selfupdate_apk_test.go)

<!-- transition {"id":"worker-apk-update.restart","from":"worker-apk-update.committing","to":"worker-apk-update.offered","actor":"worker","event":"recheck","outcome":"restart","expect":{"oldLeaseValid":false},"source":["code:internal/worker/agent/selfupdate_apk.go"],"test":"internal/worker/agent/selfupdate_apk_test.go::TestAPKStartUpTakesASavedGoAheadBack","via":["test"],"logs":[],"noLog":"The recovery probe reads the handoff flag on disk."} -->

#### Scenario: Keep distinct terminal outcomes

- **WHEN** the app returns a correlated failure, cancellation or installation outcome
- **THEN** the Worker preserves the distinct outcome for status. Hub installation success still requires a matching running build.

[Source](../../../internal/worker/agent/selfupdate_apk.go) · [TestAPKUpdateOutcomesStayApart](../../../internal/worker/agent/selfupdate_apk_test.go)

<!-- transition {"id":"worker-apk-update.settle","from":"worker-apk-update.committing","to":"worker-apk-update.reported","actor":"worker","event":"recheck","outcome":"finished","end":true,"expect":{"outcomesDistinct":true},"source":["code:internal/worker/agent/selfupdate_apk.go"],"test":"internal/worker/agent/selfupdate_apk_test.go::TestAPKUpdateOutcomesStayApart","via":["test"],"logs":[],"noLog":"The status readback is distinct from the Hub’s later result audit."} -->
