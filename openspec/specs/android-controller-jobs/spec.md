# Android Controller Managed Packages Specification

## Purpose

The enrolled Device Owner Controller stages ordinary APKs and authorized Worker updates in its private directory. Android decides the result of each installation. The Controller reports an unexpected request for user action as a failed managed job.

## Requirements

### Requirement: Stage and authorize the exact managed operation

Controller installation SHALL require current device ownership and enrollment. It SHALL verify the staged bytes and bind Hub authorization to the exact operation, Controller, package, copy and job generation before commit.

#### Scenario: Stage one checked copy and return signed facts

- **WHEN** the enrolled Controller receives a bounded file descriptor from its Worker app for a valid candidate
- **THEN** it copies and verifies size and digest, reads package identity and signer, signs the copy-specific facts and keeps the staged job for authorization

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt) · [TestManagedInstallRelaysFactsAuthorizationAndResult](../../../internal/worker/agent/app_controller_unix_test.go)

<!-- transition {"id":"android-controller-jobs.stage","from":"controller.ready","to":"android-controller-jobs.controller-staged","actor":"controller","event":"stage","outcome":"facts","entry":true,"requires":["facts","incompatible"],"expect":{"facts_signed":true,"copy_digest_bound":true,"generation_bound":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/Statements.kt","android/controller/src/main/kotlin/cc/nasz/minion/controller/JobStore.kt","android/app/src/main/kotlin/cc/nasz/minion/ControllerRelay.kt"],"test":"internal/worker/agent/app_controller_unix_test.go::TestManagedInstallRelaysFactsAuthorizationAndResult","via":["test"],"logs":[],"noLog":"The Go relay test checks statement forwarding, with private copy verification anchored in Controller staging."} -->

#### Scenario: Reject an ineligible package candidate before commitment

- **WHEN** the archive has an incompatible signer or a requested version that the configured install intent forbids
- **THEN** the installation decision refuses it before an Android package session is committed

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/InstallRules.kt) · [installDecisions](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt)

<!-- transition {"id":"android-controller-jobs.stage-refuses","from":"controller.ready","to":"android-controller-jobs.controller-refused","actor":"controller","event":"stage","outcome":"incompatible","end":true,"expect":{"eligibility_failed":true,"commit_called":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/InstallRules.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt::installDecisions","via":["test"],"logs":[],"noLog":"The pure rules test compares candidate and installed package facts."} -->

#### Scenario: Accept authorization only for the current staged identity

- **WHEN** the staged copy has fresh signed facts and the Hub sends a matching authorization under the pinned root
- **THEN** the Controller verifies the intended operation and proceeds only when the job, generation, package, digest, signing facts and copy nonce match

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/Authorization.kt) · [theAuthorizationMatchesOnlyItsOwnFacts](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/AuthorizationTest.kt)

<!-- transition {"id":"android-controller-jobs.authorize","from":"android-controller-jobs.controller-staged","to":"android-controller-jobs.controller-authorized","actor":"controller","event":"authorize-install","outcome":"matched","requires":["matched","copy-replaced"],"expect":{"copy_bound":true,"other_job_accepted":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/Authorization.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt","android/controller/src/main/kotlin/cc/nasz/minion/controller/Statements.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/AuthorizationTest.kt::theAuthorizationMatchesOnlyItsOwnFacts","via":["test"],"logs":[],"noLog":"The fixture compares the valid facts with changed fields."} -->

#### Scenario: Refuse an authorization after the copy was replaced

- **WHEN** a staged request has a new copy-specific identity but still carries a previous authorization
- **THEN** the Controller will not commit the changed bytes under the earlier authorization

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt) · [TestRestagedFactsInvalidateTheAuthorization](../../../internal/worker/agent/app_controller_unix_test.go)

<!-- transition {"id":"android-controller-jobs.restage-refused","from":"android-controller-jobs.controller-staged","to":"android-controller-jobs.controller-staged","actor":"controller","event":"authorize-install","outcome":"copy-replaced","stay":"The replacement bytes need current signed facts and matching authorization.","expect":{"old_authorization_accepted":false,"renewal_needed":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/Authorization.kt","android/app/src/main/kotlin/cc/nasz/minion/ControllerRelay.kt","internal/worker/agent/app_controller.go"],"test":"internal/worker/agent/app_controller_unix_test.go::TestRestagedFactsInvalidateTheAuthorization","via":["test"],"logs":[],"noLog":"The test changes staged facts and checks authorization invalidation."} -->

#### Scenario: Require a dedicated operation for Worker replacement

- **WHEN** a candidate targets the Minion Worker package
- **THEN** an ordinary authorization cannot replace it. The dedicated Worker update operation requires an existing package, the pinned release signer and a higher version

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/Authorization.kt) · [managedWorkerUpdateRequiresExistingPinnedPackageAndHigherVersion](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt)

<!-- transition {"id":"android-controller-jobs.worker-update-policy","from":"android-controller-jobs.controller-authorized","to":"android-controller-jobs.controller-authorized","actor":"controller","event":"check-worker-update","outcome":"dedicated","stay":"Continue only under the signed Worker update authorization.","expect":{"ordinary_install_can_replace_worker":false,"dedicated_version_increase_required":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/Authorization.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/InstallRules.kt","android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt::managedWorkerUpdateRequiresExistingPinnedPackageAndHigherVersion","via":["test"],"logs":[],"noLog":"The rules fixture varies signer, version and operation."} -->

#### Scenario: Record the prepared session before Android commit

- **WHEN** an authorized correctly staged package completes input streaming to the Android session
- **THEN** the Controller checks the streamed digest, persists the prepared session mapping and submits Android’s commit while current policy and identity allow it

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/Installer.kt) · [committingSteps](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/GateBTest.kt)

<!-- transition {"id":"android-controller-jobs.commit","from":"android-controller-jobs.controller-authorized","to":"android-controller-jobs.controller-committing","actor":"controller","event":"commit","outcome":"submitted","expect":{"session_id_persisted_before_commit":true,"outcome_proven_at_commit":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/Installer.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt","android/controller/src/main/kotlin/cc/nasz/minion/controller/JobStore.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/GateBTest.kt::committingSteps","via":["test"],"logs":[],"noLog":"The state tests distinguish prepared and committed recovery, and Installer source anchors write-before-commit."} -->

#### Scenario: Resume a committing job rather than opening a parallel session

- **WHEN** the same job is retried or queried while its durable record is committing
- **THEN** the Controller returns that job’s state and retains the identity of the already prepared or submitted session

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt) · [jobsAndUsedOperationsSurviveARestart](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt)

<!-- transition {"id":"android-controller-jobs.commit-replay","from":"android-controller-jobs.controller-committing","to":"android-controller-jobs.controller-committing","actor":"controller","event":"commit","outcome":"existing-job","stay":"Poll the existing job and await platform evidence.","expect":{"durable_job_retained":true,"parallel_commit":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/JobStore.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt::jobsAndUsedOperationsSurviveARestart","via":["test"],"logs":[],"noLog":"The store fixture verifies job and operation persistence."} -->

### Requirement: Settle managed operations from authenticated outcomes

The Controller SHALL accept a result only for the applicable durable job and session. A Worker self-update requires a signed result and retains the callback for retry if signing fails. An ordinary managed application may finish without a signature. The Hub SHALL require matching proof before reporting a verified managed installation.

#### Scenario: Require installed readback for a managed Worker update result

- **WHEN** Android reports success for the matched committed Worker update
- **THEN** the Controller reports installed only when readback proves the installed version advanced and the installed APK matches the authorized digest

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt) · [workerUpdateProofNeedsEarlierInstalledVersionAndAuthorizedBytes](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/RecoveryTest.kt)

<!-- transition {"id":"android-controller-jobs.worker-update-result","from":"android-controller-jobs.controller-committing","to":"android-controller-jobs.controller-settled","actor":"android","event":"callback","outcome":"installed-proven","requires":["installed-proven","user-action-required"],"expect":{"installed_version_advanced":true,"authorized_digest_verified":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt","android:controller/main/InstallResultReceiver"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/JobStore.kt","android/controller/src/main/kotlin/cc/nasz/minion/controller/Statements.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/RecoveryTest.kt::workerUpdateProofNeedsEarlierInstalledVersionAndAuthorizedBytes","via":["test"],"logs":[],"noLog":"The fixture evaluates installed readback as proof."} -->

#### Scenario: End a managed install when Android demands a prompt

- **WHEN** the Device Owner’s correlated package session reports that user action is required
- **THEN** the Controller attempts to abandon the session and records a failed managed job with reason user_action_required. It presents no device confirmation

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt) · [android-dedicated-devices.md](../../../docs/guides/android-dedicated-devices.md)

<!-- transition {"id":"android-controller-jobs.unexpected-prompt","from":"android-controller-jobs.controller-committing","to":"android-controller-jobs.controller-settled","actor":"android","event":"callback","outcome":"user-action-required","expect":{"reason_code":"user_action_required","confirmation_offered":false,"session_abandon_attempted":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/Installer.kt"],"test":"docs/guides/android-dedicated-devices.md","via":["manual"],"logs":[],"noLog":"The failure branch is explicit in the callback implementation. Android’s response and cleanup remain device probes."} -->

#### Scenario: Infer a lost result only from the installed package and exact bytes

- **WHEN** the Controller restarts or polls and a committed session no longer has a deliverable callback
- **THEN** it replays the durable callback inbox if available. Otherwise it reports installed only when the current package proves the exact requested result, and reports interruption when proof is absent

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt) · [inference](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/RecoveryTest.kt)

<!-- transition {"id":"android-controller-jobs.lost-callback","from":"android-controller-jobs.controller-committing","to":"android-controller-jobs.controller-settled","actor":"controller","event":"reconcile","outcome":"outcome-checked","expect":{"installed_inferred_only_with_proof":true,"unproved_state":"interrupted"},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/JobStore.kt","android/controller/src/main/kotlin/cc/nasz/minion/controller/Installer.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/RecoveryTest.kt::inference","via":["test"],"logs":[],"noLog":"The recovery fixture tests version and digest readback cases."} -->

#### Scenario: Keep a pending committed job when writing its result fails

- **WHEN** a terminal job update cannot be persisted when Android delivers its callback
- **THEN** the previous committing record remains available for safe callback replay

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/JobStore.kt) · [failedTerminalWriteLeavesTheCommittingJobForCallbackReplay](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt)

<!-- transition {"id":"android-controller-jobs.commit-persistence","from":"android-controller-jobs.controller-committing","to":"android-controller-jobs.controller-committing","actor":"controller","event":"save-result","outcome":"retryable","stay":"The durable callback may be applied again when persistence succeeds.","expect":{"committing_record_preserved":true,"unpersisted_result_final":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/JobStore.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt::failedTerminalWriteLeavesTheCommittingJobForCallbackReplay","via":["test"],"logs":[],"noLog":"The test refuses the terminal write and rereads the existing job."} -->

### Requirement: Constrain managed package inventory and state operations

A managed package operation SHALL have its own current signed authorization and operation identity. Inventory SHALL be bounded and a requested package change SHALL reflect the effective Android state.

#### Scenario: Return bounded signed inventory for one authorized request

- **WHEN** the enrolled Controller receives a valid package-list command
- **THEN** it returns current present package facts with explicit truncation at its budget, using canonical result bytes whose digest is included in the Controller signature

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt) · [inventoryBudget](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/GateBTest.kt)

<!-- transition {"id":"android-controller-jobs.package-list","from":"controller.ready","to":"android-controller-jobs.inventory-returned","actor":"controller","event":"list-packages","outcome":"signed","end":true,"expect":{"inventory_budget_enforced":true,"explicit_truncation":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt","op:device_packages"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/Authorization.kt","android/controller/src/main/kotlin/cc/nasz/minion/controller/Statements.kt","internal/worker/agent/app_controller.go"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/GateBTest.kt::inventoryBudget","via":["test"],"logs":[],"noLog":"The budget and canonicalization fixtures check returned bytes."} -->

#### Scenario: Refuse unsupported or protected package mutations

- **WHEN** an authorized package request seeks an unsupported Android action or targets a protected package with a mutation
- **THEN** the Controller refuses the request and does not substitute a different package operation

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt) · [packageRules](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt)

<!-- transition {"id":"android-controller-jobs.package-protected","from":"controller.ready","to":"android-controller-jobs.package-refused","actor":"controller","event":"change-package","outcome":"protected","end":true,"expect":{"unsupported_action_applied":false,"protected_package_modified":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/InstallRules.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt::packageRules","via":["test"],"logs":[],"noLog":"The rules fixture varies actions and package type."} -->

#### Scenario: Reject an already-consumed managed package operation

- **WHEN** a package operation repeats the same previously consumed signed operation identity
- **THEN** the Controller rejects the replay even when it restarts before the second request

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt) · [jobsAndUsedOperationsSurviveARestart](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt)

<!-- transition {"id":"android-controller-jobs.package-replay","from":"controller.ready","to":"android-controller-jobs.package-refused","actor":"controller","event":"repeat-package-op","outcome":"replay","expect":{"second_operation_accepted":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/JobStore.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt::jobsAndUsedOperationsSurviveARestart","via":["test"],"logs":[],"noLog":"The store fixture reloads the operation identities after restart."} -->
