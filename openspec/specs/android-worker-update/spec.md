# Android Worker Signed Self-update Specification

## Purpose

The Android app consumes a separately signed Worker APK request and uses Android’s package installer. The app binds approval and recovery to the same candidate and records installation only when Android or package readback proves it.

## Requirements

### Requirement: Validate the signed Worker candidate and current approval

Before preparing self-update, the app SHALL verify the release evidence and candidate digest, package, signer and version, then apply the current policy and bound approval.

#### Scenario: Accept the exact verified release APK

- **WHEN** a signed Worker update request matches the staged file and its verified release manifest
- **THEN** the app can prepare that candidate after package, digest, signing and version checks

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt) · [verifiedReleaseMustMatchRequestAndFile](../../../android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt)

<!-- transition {"id":"android-worker-update.verify","from":"android.running","to":"android-worker-update.update-verified","actor":"app","event":"check-update","outcome":"eligible","entry":true,"requires":["eligible","invalid"],"expect":{"release_request_match":true,"digest_match":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/UpdateChecks.kt","internal/worker/agent/selfupdate_apk.go"],"test":"android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt::verifiedReleaseMustMatchRequestAndFile","via":["test"],"logs":[],"noLog":"The unit test compares request and verified file identity."} -->

#### Scenario: Refuse an archive with a different package, signer or version

- **WHEN** a staged Worker update fails a package, signature or version constraint
- **THEN** the candidate is refused before an Android package session is committed

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/UpdateChecks.kt) · [archiveRefusals](../../../android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt)

<!-- transition {"id":"android-worker-update.verify-invalid","from":"android.running","to":"android-worker-update.update-refused","actor":"app","event":"check-update","outcome":"invalid","end":true,"expect":{"android_commit":false,"candidate_verified":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/UpdateChecks.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt::archiveRefusals","via":["test"],"logs":[],"noLog":"The fixture checks each invalid archive outcome."} -->

#### Scenario: Bind local approval to one release candidate

- **WHEN** the operator approves one verified update and a different candidate is subsequently proposed
- **THEN** the existing approval does not authorize the replacement candidate

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/UpdateChecks.kt) · [approvalIsBoundToItsCandidate](../../../android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt)

<!-- transition {"id":"android-worker-update.approval-scope","from":"android-worker-update.update-verified","to":"android-worker-update.update-verified","actor":"operator","event":"approve-update","outcome":"candidate-bound","stay":"The new candidate is subject to its own approval and policy.","expect":{"replacement_inherits_approval":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/UpdateChecks.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt::approvalIsBoundToItsCandidate","via":["test"],"logs":[],"noLog":"The test varies the approved candidate identity."} -->

#### Scenario: Wait for the prepared session’s current commit grant

- **WHEN** the app has written and checked the verified bytes but the Worker commit permit is absent, stale or tied to a previous preparation
- **THEN** the app does not commit the session. A matching current permit is required before proceeding

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt) · [goAheadLease](../../../android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt)

<!-- transition {"id":"android-worker-update.commit-lease","from":"android-worker-update.update-verified","to":"android-worker-update.update-verified","actor":"app","event":"request-commit","outcome":"waiting","stay":"The prepared session can obtain an eligible permit after current policy checks.","requires":["waiting","submitted"],"expect":{"commit_without_current_lease":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/UpdateChecks.kt","internal/worker/agent/selfupdate_apk.go"],"test":"android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt::goAheadLease","via":["test"],"logs":[],"noLog":"The permit fixture checks expiry and preparation identity."} -->

#### Scenario: Submit only after the current policy and commit permit allow it

- **WHEN** the prepared update remains eligible and its current commit permit is granted
- **THEN** the app can hand the persisted session to Android. The attempt remains installing until its outcome is known

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt) · [goAheadAfterPreparation](../../../android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt)

<!-- transition {"id":"android-worker-update.commit-valid","from":"android-worker-update.update-verified","to":"android-worker-update.update-committed","actor":"app","event":"request-commit","outcome":"submitted","expect":{"commit_after_prepare":true,"success_without_status":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/UpdateChecks.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt::goAheadAfterPreparation","via":["test"],"logs":[],"noLog":"The permit test exercises the readiness and commit decision."} -->

### Requirement: Treat Android refusal and recovery as distinct outcomes

The app SHALL preserve Android’s actual status, bound silent retry and confirmation to the current attempt, and keep managed recovery separate from ordinary device confirmation.

#### Scenario: Wait for one eligible silent retry after a confirmed locked denial

- **WHEN** Android refuses a silent Worker self-update with the qualifying lock-at-commit evidence and no earlier confirmation or spent retry
- **THEN** the app can queue one retry and submit it only after positive unlock evidence and a fresh permit

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt) · [silentRetryRequiresAnExactLockedDenialAndRunsOnce](../../../android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt)

<!-- transition {"id":"android-worker-update.silent-lock-denial","from":"android-worker-update.update-committed","to":"android-worker-update.unlock-pending","actor":"android","event":"update-result","outcome":"retry-locked","requires":["retry-locked","managed-recovery","confirmation","final-status"],"expect":{"max_silent_retries":1,"unlock_evidence_required":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/UpdateChecks.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt::silentRetryRequiresAnExactLockedDenialAndRunsOnce","via":["test"],"logs":[],"noLog":"The rule fixture varies denial mode, lock evidence and prior retry status."} -->

#### Scenario: Recheck proof of unlock before committing the one retry

- **WHEN** the device sends a screen event while a silent retry waits
- **THEN** screen-on alone does not permit the retry. Positive unlock evidence and the current commit permit are required

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt) · [silentRetryNeedsProvenUnlockEvenAfterScreenOn](../../../android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt)

<!-- transition {"id":"android-worker-update.unlock-confirmed","from":"android-worker-update.unlock-pending","to":"android-worker-update.update-committed","actor":"app","event":"retry-on-unlock","outcome":"unlocked","expect":{"screen_on_sufficient":false,"positive_unlock_required":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/UpdateChecks.kt","android/app/src/main/kotlin/cc/nasz/minion/AppEvents.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt::silentRetryNeedsProvenUnlockEvenAfterScreenOn","via":["test"],"logs":[],"noLog":"The state fixture isolates screen-on and unlocked device facts."} -->

#### Scenario: Route eligible self-update denial to managed recovery

- **WHEN** the same silent permission denial has a capable enrolled device-owner Controller able to recover the Worker update
- **THEN** the ordinary attempt reports the OS denial and makes the managed recovery route available without opening a normal prompt

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt) · [capableControllerRecoversSilentPermissionDenialBeforeAnyPrompt](../../../android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt)

<!-- transition {"id":"android-worker-update.managed-referral","from":"android-worker-update.update-committed","to":"android-worker-update.managed-needed","actor":"android","event":"update-result","outcome":"managed-recovery","end":true,"expect":{"os_denial_recorded":true,"ordinary_prompt_opened":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/UpdateChecks.kt","android/app/src/main/kotlin/cc/nasz/minion/ControllerClient.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt::capableControllerRecoversSilentPermissionDenialBeforeAnyPrompt","via":["test"],"logs":[],"noLog":"The targeted rule test verifies precedence of managed recovery."} -->

#### Scenario: Reopen a permitted attempt in user-action mode

- **WHEN** a silent self-update receives a qualifying refusal for which the current policy permits device confirmation
- **THEN** the app may request Android’s user-action path once for the same update. A previous prompt or refusal prevents repeated prompting

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt) · [permissionDeniedRetriesOnceWithUserAction](../../../android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt)

<!-- transition {"id":"android-worker-update.user-action","from":"android-worker-update.update-committed","to":"android-worker-update.update-confirmation","actor":"android","event":"update-result","outcome":"confirmation","expect":{"user_action_retry_bounded":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/UpdateChecks.kt","android/app/src/main/kotlin/cc/nasz/minion/PendingActions.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt::permissionDeniedRetriesOnceWithUserAction","via":["test"],"logs":[],"noLog":"The fixture evaluates first refusal and repeated attempt outcomes."} -->

#### Scenario: Map Android’s final typed result to the attempt

- **WHEN** Android returns a terminal success, denial, cancellation or incompatibility for the matching self-update session
- **THEN** the app records the corresponding typed outcome. A missing or ambiguous status is not a successful install

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt) · [outcomes](../../../android/app/src/test/kotlin/cc/nasz/minion/InstallOutcomeTest.kt)

<!-- transition {"id":"android-worker-update.final-status","from":"android-worker-update.update-committed","to":"android-worker-update.update-settled","actor":"android","event":"update-result","outcome":"final-status","expect":{"os_outcome_preserved":true,"unknown_is_success":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt","android:app/main/InstallStatusReceiver"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/InstallOutcome.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/InstallOutcomeTest.kt::outcomes","via":["test"],"logs":[],"noLog":"The table test checks reported Android statuses and their outcome categories."} -->

#### Scenario: Do not reinterpret a decline as a retryable silent failure

- **WHEN** the confirmation attempt was declined, cancelled or completed with a different ambiguous Android abort
- **THEN** the app retains the corresponding terminal or unknown state and does not retry it as a locked silent attempt

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt) · [otherAbortsStayUnknownOrDeclined](../../../android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt)

<!-- transition {"id":"android-worker-update.confirm-result","from":"android-worker-update.update-confirmation","to":"android-worker-update.update-settled","actor":"android","event":"confirmation-result","outcome":"settled","expect":{"decline_retried_silently":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/ApkUpdater.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/UpdateChecks.kt","android/app/src/main/kotlin/cc/nasz/minion/InstallOutcome.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt::otherAbortsStayUnknownOrDeclined","via":["test"],"logs":[],"noLog":"The test varies ambiguous abort and explicit decline evidence."} -->
