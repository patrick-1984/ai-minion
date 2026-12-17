# Android App Installation and Local Minion Files Specification

## Purpose

The Worker app admits ordinary package installation from its confined files and app-job staging area. Android owns the package commit and any required device confirmation. Minion self-update uses a separate signed path.

## Requirements

### Requirement: Verify a confined ordinary package before staging

The app SHALL validate the selected package, staged bytes, requested installation intent and installed-package evidence. An ordinary install must not replace the Worker app.

#### Scenario: Route an ordinary APK through app installation

- **WHEN** the user chooses an installable APK in the Minion files view
- **THEN** an ordinary APK follows the app-install action. A Minion Worker candidate follows the separately verified update route

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/MinionFilesActivity.kt) · [routing](../../../android/app/src/test/kotlin/cc/nasz/minion/MinionFilesRulesTest.kt)

<!-- transition {"id":"android-app-installation.choose-apk","from":"android.running","to":"android-app-installation.file-selected","actor":"operator","event":"select-package","outcome":"routed","entry":true,"expect":{"ordinary_install_route":true,"worker_update_separate":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/MinionFilesActivity.kt","android:app/main/MinionFilesActivity"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/MinionFilesRules.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/MinionFilesRulesTest.kt::routing","via":["test"],"logs":[],"noLog":"The presentation rule fixture checks file-type routing."} -->

#### Scenario: Reject a selected file outside the allowed Minion file area

- **WHEN** a file operation resolves to an unsafe path or link outside the selected root
- **THEN** the local view cannot read or export that file through the request

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/MinionFilesActivity.kt) · [confinement](../../../android/app/src/test/kotlin/cc/nasz/minion/MinionFilesRulesTest.kt)

<!-- transition {"id":"android-app-installation.confined-read","from":"android-app-installation.file-selected","to":"android-app-installation.file-refused","actor":"app","event":"read-file","outcome":"outside-root","end":true,"expect":{"outside_file_opened":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/MinionFilesActivity.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/MinionFilesRules.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/MinionFilesRulesTest.kt::confinement","via":["test"],"logs":[],"noLog":"The confinement fixture checks selected paths."} -->

#### Scenario: Check the requested ordinary APK and installed intent

- **WHEN** the job references a valid ordinary APK and requests an update of the already installed package
- **THEN** the checker requires an installed package with a compatible signer and an allowed forward version. A verified eligible candidate may proceed to staging

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/AppInstallChecks.kt) · [updateWithTheSameSignerIsAccepted](../../../android/app/src/test/kotlin/cc/nasz/minion/AppInstallChecksTest.kt)

<!-- transition {"id":"android-app-installation.candidate","from":"android-app-installation.file-selected","to":"android-app-installation.app-staging","actor":"app","event":"check-install","outcome":"eligible","requires":["eligible","package-hidden","not-worker-replacement"],"expect":{"same_signer_verified":true,"decision":"install"},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/AppInstallChecks.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AppInstallChecksTest.kt::updateWithTheSameSignerIsAccepted","via":["test"],"logs":[],"noLog":"The fixture reads the install decision for the candidate and installed package facts."} -->

#### Scenario: Keep update-only when the installed package cannot be verified

- **WHEN** an update-only request targets a package that Android does not expose through the app’s current visibility
- **THEN** the app reports a refusal without turning the request into a new installation

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/AppInstallChecks.kt) · [hiddenPackageKeepsUpdateOnly](../../../android/app/src/test/kotlin/cc/nasz/minion/AppInstallChecksTest.kt)

<!-- transition {"id":"android-app-installation.hidden-update","from":"android-app-installation.file-selected","to":"android-app-installation.app-refused","actor":"app","event":"check-install","outcome":"package-hidden","end":true,"expect":{"converted_to_new_install":false,"install_committed":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/AppInstallChecks.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt","android/app/src/main/AndroidManifest.xml"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AppInstallChecksTest.kt::hiddenPackageKeepsUpdateOnly","via":["test"],"logs":[],"noLog":"The rule test compares the result for unknown installed package visibility."} -->

#### Scenario: Reject Worker replacement through an ordinary APK job

- **WHEN** an ordinary app request targets Minion’s own Android package
- **THEN** the app refuses it and reserves Worker replacement for the signed self-update path

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/AppInstallChecks.kt) · [minionItselfIsRefused](../../../android/app/src/test/kotlin/cc/nasz/minion/AppInstallChecksTest.kt)

<!-- transition {"id":"android-app-installation.self-install-refused","from":"android-app-installation.file-selected","to":"android-app-installation.app-refused","actor":"app","event":"check-install","outcome":"not-worker-replacement","expect":{"ordinary_self_replacement_allowed":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/AppInstallChecks.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AppInstallChecksTest.kt::minionItselfIsRefused","via":["test"],"logs":[],"noLog":"The package decision is checked before invoking Android."} -->

#### Scenario: Use the checked copy even when the source changes

- **WHEN** the staged package copy was verified and the original source path changes afterwards
- **THEN** the job uses the private checked bytes, with a matching digest, for the Android session

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/AppInstallChecks.kt) · [stagedCopyIsTheHashedBytesAndOutlivesASwap](../../../android/app/src/test/kotlin/cc/nasz/minion/AppInstallChecksTest.kt)

<!-- transition {"id":"android-app-installation.stage-copy","from":"android-app-installation.app-staging","to":"android-app-installation.app-staged","actor":"app","event":"stage","outcome":"verified","requires":["verified","digest-mismatch"],"expect":{"committed_source":"private-verified-copy","source_swap_changes_bytes":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/AppInstallChecks.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AppInstallChecksTest.kt::stagedCopyIsTheHashedBytesAndOutlivesASwap","via":["test"],"logs":[],"noLog":"The fixture verifies the bytes that survive independently of the source file."} -->

#### Scenario: Remove a staging copy that does not match the request

- **WHEN** the confined source content does not match the expected bytes
- **THEN** staging is refused and the untrusted copy is removed before Android is asked to install it

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/AppInstallChecks.kt) · [stagingRefusesAnotherFileAndRemovesTheCopy](../../../android/app/src/test/kotlin/cc/nasz/minion/AppInstallChecksTest.kt)

<!-- transition {"id":"android-app-installation.stage-digest","from":"android-app-installation.app-staging","to":"android-app-installation.app-refused","actor":"app","event":"stage","outcome":"digest-mismatch","expect":{"staged_copy_retained":false,"android_commit":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/AppInstallChecks.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AppInstallChecksTest.kt::stagingRefusesAnotherFileAndRemovesTheCopy","via":["test"],"logs":[],"noLog":"The fixture checks the staging result and removed copy."} -->

### Requirement: Keep Android install session identity and confirmation scoped

Before committing, the app SHALL persist the job and session binding, recheck current approval, and let Android decide the outcome. An eligible ordinary silent update-only request stops if Android refuses or requires confirmation.

#### Scenario: Classify an eligible ordinary Hub update-only request as silent

- **WHEN** the current job is an ordinary Hub update-only request and Android reports the required install eligibility
- **THEN** the app asks Android to run without user action. Other ordinary install intents keep their own confirmation rules

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt) · [onlyOrdinaryHubUpdateOnlyGetsThePersonalModeMarker](../../../android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt)

<!-- transition {"id":"android-app-installation.personal-silent","from":"android-app-installation.app-staged","to":"android-app-installation.android-committed","actor":"app","event":"submit","outcome":"silent-requested","requires":["silent-requested","ordinary-requested"],"expect":{"mode":"user-action-not-required","os_success_proven":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppJobRules.kt","android/app/src/main/kotlin/cc/nasz/minion/AppInstallChecks.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt::onlyOrdinaryHubUpdateOnlyGetsThePersonalModeMarker","via":["test"],"logs":[],"noLog":"The Kotlin hook checks the chosen request mode, not a physical installation."} -->

#### Scenario: Keep ordinary package submission bound to the exact job

- **WHEN** a valid ordinary install is admitted with the applicable user-action mode
- **THEN** the Android session is bound to the durable job ID and generation, and its status callbacks correlate to that binding

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt) · [callbackRecordRoundTrips](../../../android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt)

<!-- transition {"id":"android-app-installation.ordinary-submit","from":"android-app-installation.app-staged","to":"android-app-installation.android-committed","actor":"app","event":"submit","outcome":"ordinary-requested","expect":{"job_identity_round_trips":true,"matching_generation_required":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppJobRules.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt::callbackRecordRoundTrips","via":["test"],"logs":[],"noLog":"The fixture checks serialization of the scoped callback."} -->

#### Scenario: Offer the exact Android confirmation for a prompt-eligible install

- **WHEN** Android requests user action for an ordinary confirmation-eligible job and supplies a confirmation intent
- **THEN** the app exposes a pending action for that job rather than claiming the install succeeded

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt) · [callbacksMapToStates](../../../android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt)

<!-- transition {"id":"android-app-installation.ordinary-prompt","from":"android-app-installation.android-committed","to":"android-app-installation.confirmation","actor":"android","event":"callback","outcome":"prompt","requires":["prompt","silent-refused","foreign-ignored","completed"],"expect":{"state":"needs_confirmation_on_device","installed_claimed":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt","android:app/main/AppInstallStatusReceiver"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppJobRules.kt","android/app/src/main/kotlin/cc/nasz/minion/PendingActions.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt::callbacksMapToStates","via":["test"],"logs":[],"noLog":"The callback fixture checks the waiting result."} -->

#### Scenario: Stop a silent update when Android asks for confirmation

- **WHEN** Android requires confirmation or denies the ordinary update-only job that was submitted in silent mode
- **THEN** the job ends with the classified reason and no confirmation is opened or recreated

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt) · [silentPersonalUpdateDoesNotOpenOrRecreateAConfirmation](../../../android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt)

<!-- transition {"id":"android-app-installation.no-silent-prompt","from":"android-app-installation.android-committed","to":"android-app-installation.app-refused","actor":"android","event":"callback","outcome":"silent-refused","expect":{"confirmation_opened":false,"confirmation_recreated":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppJobRules.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt::silentPersonalUpdateDoesNotOpenOrRecreateAConfirmation","via":["test"],"logs":[],"noLog":"The fixture checks both the callback decision and subsequent recovery behavior."} -->

#### Scenario: Ignore a callback for another generation or finalized job

- **WHEN** a callback belongs to a different job/session or repeats a completed result
- **THEN** the current job state stays unchanged and cannot become the other job’s result

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/AppJobRules.kt) · [foreignAndRepeatedCallbacksAreIgnored](../../../android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt)

<!-- transition {"id":"android-app-installation.ignore-stale","from":"android-app-installation.android-committed","to":"android-app-installation.android-committed","actor":"android","event":"callback","outcome":"foreign-ignored","stay":"A correlated callback can still settle the current job.","expect":{"current_job_changed":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/AppJobRules.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt::foreignAndRepeatedCallbacksAreIgnored","via":["test"],"logs":[],"noLog":"The test checks the ignored result for each stale callback."} -->

#### Scenario: Record Android’s actual completion result

- **WHEN** the correlated Android status reports success for the committed job
- **THEN** the app records the installed outcome. Submission itself is never treated as proof of installation

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt) · [callbacksMapToStates](../../../android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt)

<!-- transition {"id":"android-app-installation.outcome","from":"android-app-installation.android-committed","to":"android-app-installation.app-installed","actor":"android","event":"callback","outcome":"completed","expect":{"state":"installed","requires_os_result":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppJobRules.kt","android/app/src/main/kotlin/cc/nasz/minion/InstallOutcome.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt::callbacksMapToStates","via":["test"],"logs":[],"noLog":"The fixture maps an actual status result to the recorded outcome."} -->

#### Scenario: Wait for old Android session to close before recreating confirmation

- **WHEN** the app restarts while the ordinary install confirmation is lost and the matching Android session may still exist
- **THEN** the app checks package readback and session state. It can ask for a new generation only after the prior session is confirmed inactive

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt) · [recreationWaitsForAnInactiveSession](../../../android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt)

<!-- transition {"id":"android-app-installation.confirm-recovery","from":"android-app-installation.confirmation","to":"android-app-installation.confirmation","actor":"app","event":"recover","outcome":"wait-old-session","stay":"The existing session can finish or release its replacement fence.","expect":{"new_session_while_old_active":false,"wait_old_session":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppJobRules.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt::recreationWaitsForAnInactiveSession","via":["test"],"logs":[],"noLog":"The recovery test varies session liveness and checks when recreation is allowed."} -->

#### Scenario: Keep the actual result if cancellation follows commit

- **WHEN** a cancel request races an already committed Android install and a matching late success arrives
- **THEN** the Worker reports Android’s completed result rather than treating the earlier cancellation as proof nothing installed

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt) · [lateSuccessAfterCancel](../../../android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt)

<!-- transition {"id":"android-app-installation.late-success","from":"android-app-installation.confirmation","to":"android-app-installation.app-installed","actor":"android","event":"callback-after-cancel","outcome":"completed","expect":{"late_success_recognized":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/AppInstaller.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/AppJobRules.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt::lateSuccessAfterCancel","via":["test"],"logs":[],"noLog":"The fixture checks the terminal result after cancellation."} -->
