# Android Worker Join and Local Actions Specification

## Purpose

Android onboarding supports manual invitation codes, camera scanning, and Hub registration. Optional local permissions and device settings are presented separately from the primary join.

## Requirements

### Requirement: Accept a valid current join request without exposing its secret

The app SHALL validate join input, hand credentials only to the intended local native Worker and preserve an existing active enrollment until its allowed transition is decided.

#### Scenario: Accept the first valid invitation during a scan

- **WHEN** the user opens the camera scanner and it recognizes a valid Hub invitation
- **THEN** the app selects that Hub and code once and starts the join without an additional confirmation checkbox

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/ScanActivity.kt) · [oneJoinPerScanScreen](../../../android/app/src/test/kotlin/cc/nasz/minion/ScanCamerasTest.kt)

<!-- transition {"id":"android-worker-join.scan","from":"android-worker-join.join-screen","to":"android-worker-join.joining","actor":"operator","event":"scan","outcome":"accepted","entry":true,"requires":["accepted","invalid-code"],"expect":{"joins_per_scan":1,"repeat_frame_ignored":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/ScanActivity.kt","android:app/main/ScanActivity"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/JoinQr.kt","android/app/src/main/kotlin/cc/nasz/minion/ScanCameras.kt","android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/ScanCamerasTest.kt::oneJoinPerScanScreen","via":["test"],"logs":[],"noLog":"The fixture checks that a successful scan is acted on once."} -->

#### Scenario: Keep scanning when the image is not an invitation

- **WHEN** the camera decodes text that does not represent a valid Hub invitation
- **THEN** the app refuses that input without starting a join

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/JoinQr.kt) · [anythingElseIsNotAnInvitation](../../../android/app/src/test/kotlin/cc/nasz/minion/JoinQrTest.kt)

<!-- transition {"id":"android-worker-join.scan-invalid","from":"android-worker-join.join-screen","to":"android-worker-join.join-screen","actor":"operator","event":"scan","outcome":"invalid-code","stay":"A later valid result can still start the join.","expect":{"join_started":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/JoinQr.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/ScanActivity.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/JoinQrTest.kt::anythingElseIsNotAnInvitation","via":["test"],"logs":[],"noLog":"The parser fixture checks invalid input types."} -->

#### Scenario: Pass a valid invitation through stdin to the native Worker

- **WHEN** a user enters a valid invitation code and Hub address
- **THEN** the app hands the invitation to the embedded Worker on standard input and leaves it out of the process argument list

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/InvitationCode.kt) · [theCodeGoesToTheEmbeddedWorkerOnStdinOnly](../../../android/app/src/test/kotlin/cc/nasz/minion/InvitationCodeTest.kt)

<!-- transition {"id":"android-worker-join.manual-code","from":"android-worker-join.join-screen","to":"android-worker-join.joining","actor":"operator","event":"enter-code","outcome":"accepted","expect":{"invitation_in_arguments":false,"stdin_used":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/InvitationCode.kt","android:app/main/MainActivity"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/NativeWorker.kt","android/app/src/main/kotlin/cc/nasz/minion/MainActivity.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/InvitationCodeTest.kt::theCodeGoesToTheEmbeddedWorkerOnStdinOnly","via":["test"],"logs":[],"noLog":"The test inspects the native invocation arguments and input."} -->

#### Scenario: Preserve an enrollment or an active registration request

- **WHEN** the app already has a current approved enrollment or an active pending request when another join is attempted
- **THEN** the current enrollment or request is retained with a reason visible to the caller

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/JoinEligibility.kt) · [activeRequestsAndEnrollmentsArePreserved](../../../android/app/src/test/kotlin/cc/nasz/minion/JoinEligibilityTest.kt)

<!-- transition {"id":"android-worker-join.active-join","from":"android-worker-join.joining","to":"android-worker-join.join-held","actor":"app","event":"check-eligibility","outcome":"existing","end":true,"expect":{"current_identity_replaced":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/JoinEligibility.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/JoinEligibilityTest.kt::activeRequestsAndEnrollmentsArePreserved","via":["test"],"logs":[],"noLog":"The unit test checks the classified existing states."} -->

#### Scenario: Allow replacement of an ended unpaired request

- **WHEN** the running Worker has an ended registration and no current approved enrollment
- **THEN** the app admits preparation of a fresh registration rather than treating the ended request as active

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/JoinEligibility.kt) · [endedUnpairedRegistrationsAreReplacedWhileTheWorkerRuns](../../../android/app/src/test/kotlin/cc/nasz/minion/JoinEligibilityTest.kt)

<!-- transition {"id":"android-worker-join.ended-join","from":"android-worker-join.joining","to":"android-worker-join.joining","actor":"app","event":"check-eligibility","outcome":"ended","stay":"The app may proceed with a fresh registration.","requires":["existing","ended"],"expect":{"new_registration_allowed":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/JoinEligibility.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/JoinEligibilityTest.kt::endedUnpairedRegistrationsAreReplacedWhileTheWorkerRuns","via":["test"],"logs":[],"noLog":"The fixture checks eligible terminal states."} -->

#### Scenario: Present registration sign-in and the confirmation code

- **WHEN** a user chooses the Hub registration path and the Hub supplies a sign-in or approval challenge
- **THEN** the app presents the relevant sign-in and, after identification, shows the owner and the confirmation code for approval

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/Registration.kt) · [theAccountAndTheConfirmationCodeAreShown](../../../android/app/src/test/kotlin/cc/nasz/minion/RegistrationTest.kt)

<!-- transition {"id":"android-worker-join.registration","from":"android-worker-join.joining","to":"android-worker-join.approval-pending","actor":"hub","event":"register","outcome":"pending","expect":{"account_shown":true,"approval_code_shown":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/Registration.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/MainActivity.kt","android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/RegistrationTest.kt::theAccountAndTheConfirmationCodeAreShown","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Preserve default baseline usage and sharing with passive disclosure

- **WHEN** a new Android Worker uses the normal join defaults
- **THEN** the initial sharing choice is all and baseline reporting is disclosed separately from explicit native integration acceptance

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/JoinDefaults.kt) · [joiningUsesBaselineReportingAndSharesAllSessions](../../../android/app/src/test/kotlin/cc/nasz/minion/JoinDefaultsTest.kt)

<!-- transition {"id":"android-worker-join.baseline-disclosure","from":"android-worker-join.joining","to":"android-worker-join.approval-pending","actor":"operator","event":"join-defaults","outcome":"disclosed","expect":{"initial_share":"all","explicit_acceptance_implied":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/JoinDefaults.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/MainActivity.kt","android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/JoinDefaultsTest.kt::joiningUsesBaselineReportingAndSharesAllSessions","via":["test"],"logs":[],"noLog":"The test reads the join defaults. The disclosure text is covered by the companion presenter tests."} -->

#### Scenario: Restore the current pending registration status after restart

- **WHEN** the app activity restarts while the native Worker has a known registration request
- **THEN** the app resumes displaying the current request state rather than asking to start registration again

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/Registration.kt) · [resumeAfterAnAppRestart](../../../android/app/src/test/kotlin/cc/nasz/minion/RegistrationTest.kt)

<!-- transition {"id":"android-worker-join.pending-resume","from":"android-worker-join.approval-pending","to":"android-worker-join.approval-pending","actor":"app","event":"reopen","outcome":"restored","stay":"The device can continue waiting for Hub approval.","expect":{"new_registration_started":false,"pending_state_restored":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/Registration.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/MainActivity.kt","android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/RegistrationTest.kt::resumeAfterAnAppRestart","via":["test"],"logs":[],"noLog":"The fixture checks the persisted registration presentation."} -->

#### Scenario: Explain a registration that ended without approval

- **WHEN** the active pending registration expires or is refused
- **THEN** the app shows the ended reason and the operator can begin a separate new request

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/Registration.kt) · [anEndedRegistrationSaysWhy](../../../android/app/src/test/kotlin/cc/nasz/minion/RegistrationTest.kt)

<!-- transition {"id":"android-worker-join.pending-ended","from":"android-worker-join.approval-pending","to":"android-worker-join.join-screen","actor":"hub","event":"registration-result","outcome":"ended","expect":{"ended_reason_visible":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/Registration.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/JoinEligibility.kt","android/app/src/main/kotlin/cc/nasz/minion/MainActivity.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/RegistrationTest.kt::anEndedRegistrationSaysWhy","via":["test"],"logs":[],"noLog":"The UI mapper test checks the returned terminal reason."} -->

#### Scenario: Use Android confirmation for the signed Controller APK

- **WHEN** the user explicitly starts the eligible hands-off setup and selects installation of the downloaded Controller
- **THEN** the Worker app checks the Controller package and matching release signer, then hands that APK to Android and reports the Controller installation or required confirmation

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/ControllerInstall.kt) · [android-dedicated-devices.md](../../../docs/guides/android-dedicated-devices.md)

<!-- transition {"id":"android-worker-join.install-controller","from":"android.running","to":"android-worker-join.controller-install-requested","actor":"operator","event":"install-controller","outcome":"submitted","entry":true,"end":true,"expect":{"controller_signer_checked":true,"android_owns_outcome":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/ControllerInstall.kt","android:app/main/ControllerInstallReceiver"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/HandsOffActivity.kt","android/app/src/main/AndroidManifest.xml"],"test":"docs/guides/android-dedicated-devices.md","via":["manual"],"logs":[],"noLog":"Package identity and callback handling are anchored in source. Android confirmation remains a device probe."} -->

### Requirement: Keep optional device changes and pending confirmations explicit

The app SHALL keep optional permissions out of the primary join. Android confirmation actions SHALL stay bound to the exact pending action and run at most once while the activity is eligible.

#### Scenario: Show the status of optional setup permissions

- **WHEN** the user opens device settings for an installed Worker
- **THEN** the app presents the current notification, power and install-source readiness and detects a previously granted setting that was revoked

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/SetupChecklist.kt) · [aRegressionOfAVerifiedRowIsSeen](../../../android/app/src/test/kotlin/cc/nasz/minion/SetupChecklistTest.kt)

<!-- transition {"id":"android-worker-join.checklist","from":"android.running","to":"android-worker-join.setup-checked","actor":"operator","event":"inspect-device","outcome":"shown","entry":true,"end":true,"expect":{"revoked_status_detected":true,"automatic_permission_grant":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/SetupChecklist.kt","android:app/main/SetupActivity"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/SetupActivity.kt","android/app/src/main/kotlin/cc/nasz/minion/InstallCapabilities.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/SetupChecklistTest.kt::aRegressionOfAVerifiedRowIsSeen","via":["test"],"logs":[],"noLog":"The checklist logic fixture changes one granted fact."} -->

#### Scenario: Launch one matching Android confirmation when locally ready

- **WHEN** an Android-owned pending action is offered while the app can present it on an unlocked device
- **THEN** the oldest eligible action is launched once. A notification selects its own exact pending action

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/PendingActions.kt) · [resumedLaunchesTheOldestOnceWhenUnlocked](../../../android/app/src/test/kotlin/cc/nasz/minion/PendingActionRulesTest.kt)

<!-- transition {"id":"android-worker-join.action","from":"android.running","to":"android-worker-join.action-shown","actor":"app","event":"offer-confirmation","outcome":"launched","entry":true,"end":true,"expect":{"same_confirmation_launched_twice":false,"unlock_required":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/PendingActions.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/PendingActionRulesTest.kt::resumedLaunchesTheOldestOnceWhenUnlocked","via":["test"],"logs":[],"noLog":"The rule fixture checks priority and one-time delivery."} -->
