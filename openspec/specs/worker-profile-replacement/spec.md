# Worker profile replacement and identity renewal Specification

## Purpose

An explicit replacement changes the Hub of a native Worker while preserving a recoverable incumbent profile. Same-Hub key renewal keeps the chosen Hub and guards the retirement of the previous identity.

## Requirements

### Requirement: Distinguish a setup edit from authorized profile replacement

Worker setup SHALL preserve the enrolled Hub during ordinary configuration edits. A move to another Hub SHALL require the explicit replacement path and the selected user's actual Worker profile.

#### Scenario: Ordinary setup cannot switch an enrolled Worker to another Hub

- **WHEN** setup receives a different Hub address for a profile with an existing enrollment
- **THEN** the operation refuses the move, preserves the enrolled address and share rule, and makes no connection check to the new Hub.

[Source](../../../internal/cli/worker_setup.go) · [TestWorkerSetupChangingTheHubKeepsThePairingAndTheConfiguration](../../../internal/cli/worker_setup_review_test.go)

<!-- transition {"id":"worker-profile-replacement.reject-unconfirmed-move","from":"worker-profile-replacement.profile-selected","to":"worker-profile-replacement.profile-selected","actor":"operator","event":"edit-worker-setup","outcome":"hub-change-refused","entry":true,"stay":"The operator can keep the enrolled Hub or explicitly ask to replace it.","expect":{"pairingChanged":false,"shareRuleChanged":false,"newHubChecks":0},"source":["code:internal/cli/worker_setup.go"],"paths":["internal/worker/setup/terminal.go"],"test":"internal/cli/worker_setup_review_test.go::TestWorkerSetupChangingTheHubKeepsThePairingAndTheConfiguration","via":["test"],"logs":[],"noLog":"The setup guard rejects the move before either persistence layer is written."} -->

#### Scenario: Equivalent normalized Hub address can continue ordinary setup

- **WHEN** a setup edit spells the already-enrolled Hub URL with different case or a trailing slash
- **THEN** setup treats it as the same Hub and accepts the selected sharing edit.

[Source](../../../internal/cli/worker_setup.go) · [TestWorkerSetupChangingTheHubKeepsThePairingAndTheConfiguration](../../../internal/cli/worker_setup_review_test.go)

<!-- transition {"id":"worker-profile-replacement.canonical-hub","from":"worker-profile-replacement.profile-selected","to":"worker-profile-replacement.profile-selected","actor":"operator","event":"edit-worker-setup","outcome":"updated","stay":"The existing enrollment remains current.","requires":["hub-change-refused","updated"],"expect":{"shareMode":"none","sameHubAccepted":true},"source":["code:internal/cli/worker_setup.go"],"paths":["internal/cli/worker_code_input.go","internal/worker/setup/terminal.go"],"test":"internal/cli/worker_setup_review_test.go::TestWorkerSetupChangingTheHubKeepsThePairingAndTheConfiguration","via":["test"],"logs":[],"noLog":"The allowed edit does not re-enroll the existing Worker."} -->

#### Scenario: Declining replacement leaves the current Worker in place

- **WHEN** the operator declines the prompted move to another Hub
- **THEN** the command exits successfully without stopping the current Worker or persisting replacement state.

[Source](../../../internal/cli/worker_replace.go) · [TestReplaceDeclineIsANoOpWithExitZero](../../../internal/cli/worker_replace_test.go)

<!-- transition {"id":"worker-profile-replacement.replace-declined","from":"worker-profile-replacement.profile-selected","to":"worker-profile-replacement.profile-selected","actor":"operator","event":"confirm-profile-replacement","outcome":"declined","stay":"Ordinary operation continues with the incumbent profile.","expect":{"exitCode":0,"oldWorkerStopped":false,"profileChanged":false},"source":["code:internal/cli/worker_replace.go"],"test":"internal/cli/worker_replace_test.go::TestReplaceDeclineIsANoOpWithExitZero","via":["test"],"logs":[],"noLog":"Declining replacement never enters its destructive phase."} -->

#### Scenario: Explicit replacement prepares the intended incumbent profile

- **WHEN** the operator chooses to replace an already configured Worker using a valid new Hub and code
- **THEN** the replacement path starts from a prepared copy with the old enrollment and trust settings cleared for joining the new Hub.

[Source](../../../internal/cli/worker_replace.go) · [TestReplaceYesJoinsWithAClearedProfile](../../../internal/cli/worker_replace_test.go)

<!-- transition {"id":"worker-profile-replacement.replace-confirmed","from":"worker-profile-replacement.profile-selected","to":"worker-profile-replacement.candidate-starting","actor":"operator","event":"confirm-profile-replacement","outcome":"authorized","requires":["declined","authorized"],"expect":{"candidatePairingCleared":true,"replacementAuthorized":true},"source":["code:internal/cli/worker_replace.go"],"paths":["internal/cli/worker_code_input.go","internal/worker/agent/reset.go"],"test":"internal/cli/worker_replace_test.go::TestReplaceYesJoinsWithAClearedProfile","via":["test"],"logs":[],"noLog":"The previous Hub receives no retirement request during profile preparation."} -->

#### Scenario: Installed incumbent in another directory is detected

- **WHEN** setup targets a user who already has an installed Worker bound to a different state directory
- **THEN** ordinary setup refuses to create a competing profile and surfaces the incumbent location.

[Source](../../../internal/cli/worker_replace.go) · [TestSetupWithoutReplaceFlagsRefusesAnIncumbentInAnotherStateDir](../../../internal/cli/worker_replace_test.go)

<!-- transition {"id":"worker-profile-replacement.different-state-dir","from":"worker-profile-replacement.profile-selected","to":"worker-profile-replacement.profile-selected","actor":"operator","event":"check-incumbent","outcome":"competing-profile","stay":"An explicit replacement can operate on the discovered incumbent.","expect":{"competingProfileCreated":false,"incumbentStateNamed":true},"source":["code:internal/cli/worker_replace.go"],"paths":["internal/worker/service/service.go"],"test":"internal/cli/worker_replace_test.go::TestSetupWithoutReplaceFlagsRefusesAnIncumbentInAnotherStateDir","via":["test"],"logs":[],"noLog":"The competing profile check runs ahead of installation."} -->

### Requirement: Commit replacement only after candidate readiness

The replacement SHALL stop the incumbent before moving its profile, holding an enrollment lock while preparing the candidate. Retirement of the previous identity SHALL wait until the replacement commits. A failed join SHALL restore the stopped snapshot and previous service when rollback is possible.

#### Scenario: Replacement retains a protected record of the stopped identity

- **WHEN** replacement has stopped the previous Worker and is about to start the candidate
- **THEN** the original enrollment is captured from the stopped profile and its retirement is staged before the candidate starts.

[Source](../../../internal/cli/worker_replace.go) · [TestWorkerLeaveReplaceKeepsTheOldIdentityBeforeTheNewWorkerStarts](../../../internal/cli/worker_leave_test.go)

<!-- transition {"id":"worker-profile-replacement.before-new-start","from":"worker-profile-replacement.candidate-starting","to":"worker-profile-replacement.candidate-live-check","actor":"worker-cli","event":"prepare-replacement","outcome":"staged","expect":{"oldIdentityRetirementStaged":true,"retirementDispatchedBeforeStart":false},"source":["code:internal/cli/worker_replace.go"],"paths":["internal/worker/agent/pair_retire.go"],"test":"internal/cli/worker_leave_test.go::TestWorkerLeaveReplaceKeepsTheOldIdentityBeforeTheNewWorkerStarts","via":["test"],"logs":[],"noLog":"The retirement record is held until the replacement commit."} -->

#### Scenario: Failed candidate replaces neither the old profile nor its live service

- **WHEN** the replacement candidate fails to join or start
- **THEN** the old profile is restored and its previous installed service is started again.

[Source](../../../internal/cli/worker_replace.go) · [TestReplaceFailureRestoresTheOldProfileAndRestartsIt](../../../internal/cli/worker_replace_test.go)

<!-- transition {"id":"worker-profile-replacement.restore-on-failure","from":"worker-profile-replacement.candidate-live-check","to":"worker-profile-replacement.profile-selected","actor":"worker-cli","event":"verify-replacement","outcome":"rolled-back","expect":{"oldProfileRestored":true,"oldWorkerRestarted":true},"source":["code:internal/cli/worker_replace.go"],"paths":["internal/worker/agent/enroll_lock.go"],"test":"internal/cli/worker_replace_test.go::TestReplaceFailureRestoresTheOldProfileAndRestartsIt","via":["test"],"logs":[],"noLog":"Rollback keeps the preexisting enrollment instead of retiring it."} -->

#### Scenario: Committed replacement retires the previous Hub enrollment

- **WHEN** the candidate successfully joins and its service becomes live
- **THEN** the old profile backup is released and the previous Hub is told to retire the captured old identity.

[Source](../../../internal/cli/worker_replace.go) · [TestWorkerLeaveReplaceTellsTheOldHubAfterTheCommit](../../../internal/cli/worker_leave_test.go)

<!-- transition {"id":"worker-profile-replacement.candidate-kept","from":"worker-profile-replacement.candidate-live-check","to":"worker.ready","actor":"worker-cli","event":"verify-replacement","outcome":"committed","requires":["rolled-back","committed"],"expect":{"prospectiveWorkerLive":true,"oldIdentityRetirementAfterCommit":true},"source":["code:internal/cli/worker_replace.go"],"paths":["internal/worker/agent/pair_retire.go","internal/hub/store/withdrawals.go"],"test":"internal/cli/worker_leave_test.go::TestWorkerLeaveReplaceTellsTheOldHubAfterTheCommit","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: A failed replacement does not retire the previous Hub enrollment

- **WHEN** joining the new Hub fails after staging the old identity
- **THEN** rollback leaves the previous Hub Worker record in place.

[Source](../../../internal/cli/worker_replace.go) · [TestWorkerLeaveReplaceThatFailsTellsTheOldHubNothing](../../../internal/cli/worker_leave_test.go)

<!-- transition {"id":"worker-profile-replacement.old-hub-preserved","from":"worker-profile-replacement.candidate-live-check","to":"worker-profile-replacement.profile-selected","actor":"worker-cli","event":"observe-old-hub-after-failure","outcome":"preserved","expect":{"oldHubRetirementSent":false},"source":["code:internal/cli/worker_replace.go"],"paths":["internal/worker/agent/pair_retire.go"],"test":"internal/cli/worker_leave_test.go::TestWorkerLeaveReplaceThatFailsTellsTheOldHubNothing","via":["test"],"logs":[],"noLog":"The rollback fixture explicitly checks the old Hub receives no retirement."} -->

#### Scenario: Candidate must be stopped before enrollment can resume against the restored path

- **WHEN** another process needs the same enrollment path while replacement rolls back
- **THEN** the enrollment lock holds until the failed candidate is gone and the original profile is restored.

[Source](../../../internal/cli/worker_replace.go) · [TestReplaceRollbackHoldsTheEnrollmentLockUntilTheCandidateIsGone](../../../internal/cli/worker_replace_lock_unix_test.go)

<!-- transition {"id":"worker-profile-replacement.rollback-lock","from":"worker-profile-replacement.candidate-live-check","to":"worker-profile-replacement.profile-selected","actor":"worker-cli","event":"rollback-with-concurrent-join","outcome":"serialized","expect":{"enrollmentContinuesInRestoredProfile":true},"source":["code:internal/cli/worker_replace.go"],"paths":["internal/worker/agent/enroll_lock.go","internal/worker/agent/enrollment.go"],"test":"internal/cli/worker_replace_lock_unix_test.go::TestReplaceRollbackHoldsTheEnrollmentLockUntilTheCandidateIsGone","via":["test"],"logs":[],"noLog":"The lock gates filesystem placement before the waiting process can attempt enrollment."} -->

### Requirement: Renew a Worker key only against the verified enrolled Hub

Same-Hub identity renewal SHALL verify the chosen current Hub, including certificate memory, before ending the current enrollment. An in-progress matching enrollment SHALL keep its key. A pending retirement SHALL survive a failed delivery.

#### Scenario: Renewal refuses a Hub that fails admission checks before changing keys

- **WHEN** the operator chooses same-Hub renewal and authenticated admission refuses it
- **THEN** no new Worker key or retirement is committed.

[Source](../../../internal/cli/worker_up_newkey.go) · [TestWorkerNewKeyChecksTheHubBeforeRetiring](../../../internal/cli/worker_up_newkey_test.go)

<!-- transition {"id":"worker-profile-replacement.renew-probe-refused","from":"worker-profile-replacement.profile-selected","to":"worker-profile-replacement.profile-selected","actor":"operator","event":"renew-worker-key","outcome":"probe-refused","stay":"The existing enrollment remains available for a later eligible renewal.","expect":{"currentKeyUnchanged":true,"retirementStarted":false},"source":["code:internal/cli/worker_up_newkey.go"],"paths":["internal/worker/agent/renew_probe.go","internal/worker/agent/pair.go"],"test":"internal/cli/worker_up_newkey_test.go::TestWorkerNewKeyChecksTheHubBeforeRetiring","via":["test"],"logs":[],"noLog":"The probe guard runs before the local retirement record is created."} -->

#### Scenario: Repeated renewal preserves the pending enrollment key

- **WHEN** same-Hub renewal is repeated for an already active matching enrollment attempt
- **THEN** the attempt resumes with that pending key.

[Source](../../../internal/cli/worker_up_newkey.go) · [TestWorkerNewKeyKeepsTheKeyOfAnEnrollmentUnderWay](../../../internal/cli/worker_up_newkey_test.go)

<!-- transition {"id":"worker-profile-replacement.renew-pending-resume","from":"worker-profile-replacement.profile-selected","to":"worker-profile-replacement.profile-selected","actor":"operator","event":"renew-worker-key","outcome":"resumed","stay":"The pending invitation or registration can still complete on the original key.","requires":["probe-refused","resumed","renewed"],"expect":{"pendingWorkerKeyUnchanged":true},"source":["code:internal/cli/worker_up_newkey.go"],"paths":["internal/worker/agent/enrollment.go"],"test":"internal/cli/worker_up_newkey_test.go::TestWorkerNewKeyKeepsTheKeyOfAnEnrollmentUnderWay","via":["test"],"logs":[],"noLog":"The repeated renewal leaves the already started identity in place."} -->

#### Scenario: Renewal preserves the incumbent certificate memory into the new join

- **WHEN** the paired Hub passes the required Worker admission check before renewal
- **THEN** the new Worker key joins with the original Hub root and remembered certificate scope.

[Source](../../../internal/cli/worker_up_newkey.go) · [TestWorkerNewKeyCarriesTheIncumbentCertificateMemory](../../../internal/cli/worker_up_newkey_test.go)

<!-- transition {"id":"worker-profile-replacement.renew-committed","from":"worker-profile-replacement.profile-selected","to":"worker.ready","actor":"operator","event":"renew-worker-key","outcome":"renewed","expect":{"newWorkerKeyUsed":true,"hubRootScopePreserved":true},"source":["code:internal/cli/worker_up_newkey.go"],"paths":["internal/worker/agent/renew_probe.go","internal/worker/agent/enrollment.go"],"test":"internal/cli/worker_up_newkey_test.go::TestWorkerNewKeyCarriesTheIncumbentCertificateMemory","via":["test"],"logs":[],"noLog":"The probe checks local key renewal and certificate carry-over."} -->
