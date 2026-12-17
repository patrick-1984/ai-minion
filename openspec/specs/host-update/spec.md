# Host-managed Hub update transaction Specification

## Purpose

On a TrueNAS host, the updater works outside the application. The exchange document is an input to local policy, and the journal defines what can be recovered after an interruption.

## Requirements

### Requirement: Admit one eligible host transaction

The updater SHALL serialize overlapping runs, reconcile interrupted attempts before starting new work and verify the host policy, release, mounted dataset, current application and any one-shot baseline. Unsafe exchange or journal paths SHALL fail closed. It SHALL recheck the maintenance window before disruption.

#### Scenario: Run a scheduled reconciliation

- **WHEN** the host invokes the updater with its local policy
- **THEN** it obtains exclusive coordination before considering a new update. Overlapping invocations cannot start a second transaction.

[Source](../../../internal/hub/selfupdate/truenas/executor.go) · [TestOverlappingRunsDoNotRace](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.schedule","from":"host-update.schedule","to":"host-update.requested","actor":"host-updater","event":"run","outcome":"locked","entry":true,"expect":{"concurrentTransactions":1},"source":["code:internal/hub/selfupdate/truenas/executor.go","cli:hub-updater"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestOverlappingRunsDoNotRace","via":["test"],"logs":[],"noLog":"This lock probe observes mutually exclusive execution before any job."} -->

#### Scenario: Reject an unsafe request file

- **WHEN** the exchange entry is a symlink or FIFO
- **THEN** the reader refuses that entry without following the link or waiting on a writer.

[Source](../../../internal/hub/selfupdate/truenas/exchange.go) · [TestReadRequestRefusesSymlinkAndFIFO](../../../internal/hub/selfupdate/truenas/exchange_test.go)

<!-- transition {"id":"host-update.unsafe","from":"host-update.requested","to":"host-update.deferred","actor":"host-updater","event":"check","outcome":"unsafe","end":true,"requires":["unsafe","stale","outside","mount","ready"],"expect":{"accepted":false},"source":["code:internal/hub/selfupdate/truenas/exchange.go"],"test":"internal/hub/selfupdate/truenas/exchange_test.go::TestReadRequestRefusesSymlinkAndFIFO","via":["test"],"logs":[],"noLog":"The path check runs before job submission."} -->

#### Scenario: Reject a stale baseline

- **WHEN** the one-shot request describes another installed build
- **THEN** the updater refuses that request without stopping the current app.

[Source](../../../internal/hub/selfupdate/truenas/executor.go) · [TestOneShotWithWrongBaselineIsRefused](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.wrong","from":"host-update.requested","to":"host-update.deferred","actor":"host-updater","event":"check","outcome":"stale","expect":{"stopped":false},"source":["code:internal/hub/selfupdate/truenas/executor.go"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestOneShotWithWrongBaselineIsRefused","via":["test"],"logs":[],"noLog":"The policy decision prevents a middleware job."} -->

#### Scenario: Respect a closed window

- **WHEN** the permitted update window closes during preparation
- **THEN** the final check prevents disruptive work. Reconciliation of earlier attempts remains possible.

[Source](../../../internal/hub/selfupdate/truenas/executor.go) · [TestWindowIsRecheckedBeforeDisruption](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.window","from":"host-update.requested","to":"host-update.deferred","actor":"host-updater","event":"check","outcome":"outside","expect":{"newDisruption":false},"source":["code:internal/hub/selfupdate/truenas/executor.go"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestWindowIsRecheckedBeforeDisruption","via":["test"],"logs":[],"noLog":"The window prevents a new application mutation."} -->

#### Scenario: Require the actual data mount

- **WHEN** the candidate policy points to a valid dataset different from the one mounted by this Hub
- **THEN** the updater refuses the transaction without stopping the app.

[Source](../../../internal/hub/selfupdate/truenas/executor.go) · [TestUpdaterRefusesAValidButWrongDataMount](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.mount","from":"host-update.requested","to":"host-update.deferred","actor":"host-updater","event":"check","outcome":"mount","expect":{"stopped":false},"source":["code:internal/hub/selfupdate/truenas/executor.go"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestUpdaterRefusesAValidButWrongDataMount","via":["test"],"logs":[],"noLog":"The preflight mount comparison creates no checkpoint."} -->

#### Scenario: Prepare a verified trial

- **WHEN** the application, release, data location, version and policy agree
- **THEN** the updater records the attempt and checkpoints the previous deployment before running a candidate with writes fenced.

[Source](../../../internal/hub/selfupdate/truenas/executor.go) · [TestHappyPath](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.admit","from":"host-update.requested","to":"host-update.trial","actor":"host-updater","event":"check","outcome":"ready","expect":{"maintenance":"readonly"},"source":["code:internal/hub/selfupdate/truenas/executor.go"],"paths":["internal/hub/selfupdate/truenas/transaction.go"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestHappyPath","via":["test"],"logs":[],"noLog":"The fixture observes durable attempt state from the updater journal. A separate emitted log event is unmeasured."} -->

### Requirement: Reconcile pending jobs before a rollback

The updater SHALL record job intent before middleware submission and reconcile a missing identifier or timeout before applying another destructive step. On a recoverable failed read-only trial it SHALL restore the correct checkpoint and previous configuration. An unsafe or incomplete recovery SHALL retain recovery evidence.

#### Scenario: Hold recovery after a lost job acknowledgement

- **WHEN** the host loses the job identifier after a middleware operation was accepted
- **THEN** the journal retains the pending intent. Restoration cannot race the running job.

[Source](../../../internal/hub/selfupdate/truenas/transaction.go) · [TestAcceptedJobWithLostIDBlocksRecoveryUntilItEnds](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.pending","from":"host-update.trial","to":"host-update.fenced","actor":"host-updater","event":"evaluate","outcome":"unknown-job","requires":["unknown-job","unhealthy","healthy","replaced"],"expect":{"restoreWhileActive":false},"source":["code:internal/hub/selfupdate/truenas/transaction.go"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestAcceptedJobWithLostIDBlocksRecoveryUntilItEnds","via":["test"],"logs":[],"noLog":"The fixture reads the attempt phase and observes whether the outstanding job may still run. A separate emitted log event is unmeasured."} -->

#### Scenario: Avoid racing a timed-out job

- **WHEN** a job exceeds the polling deadline but the host still considers it active
- **THEN** the updater waits for later reconciliation and preserves the checkpoint.

[Source](../../../internal/hub/selfupdate/truenas/transaction.go) · [TestJobTimeoutDoesNotRestoreWhileJobRuns](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.waiting","from":"host-update.fenced","to":"host-update.fenced","actor":"host-updater","event":"reconcile","outcome":"active","stay":"Another invocation can determine whether the recorded job has completed.","expect":{"restoreWhileActive":false},"source":["code:internal/hub/selfupdate/truenas/transaction.go"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestJobTimeoutDoesNotRestoreWhileJobRuns","via":["test"],"logs":[],"noLog":"Polling the same job does not submit another job.","requires":["active","recoverable"]} -->

#### Scenario: Reconcile an interrupted attempt

- **WHEN** the next invocation can resolve the recorded operation and finds a failed pre-commit trial
- **THEN** the updater follows the recorded phase to recovery without opening a second attempt.

[Source](../../../internal/hub/selfupdate/truenas/transaction.go) · [TestInterruptedRunsAreReconciledAtEveryStep](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.resume","from":"host-update.fenced","to":"host-update.restore","actor":"host-updater","event":"reconcile","outcome":"recoverable","expect":{"newAttempt":false},"source":["code:internal/hub/selfupdate/truenas/transaction.go"],"paths":["internal/hub/selfupdate/truenas/executor.go"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestInterruptedRunsAreReconciledAtEveryStep","via":["test"],"logs":[],"noLog":"The fixture observes recovery results and simulated host effects. Log delivery is unmeasured."} -->

#### Scenario: Fail a read-only trial after migration

- **WHEN** the candidate fails verification after upgrading its database while writes are fenced
- **THEN** the updater uses the retained checkpoint and enters ordered rollback.

[Source](../../../internal/hub/selfupdate/truenas/transaction.go) · [TestFailureAfterMigrationRestoresInOrder](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.failure","from":"host-update.trial","to":"host-update.restore","actor":"host-updater","event":"evaluate","outcome":"unhealthy","expect":{"rollback":true},"source":["code:internal/hub/selfupdate/truenas/transaction.go"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestFailureAfterMigrationRestoresInOrder","via":["test"],"logs":[],"noLog":"The fixture reads the quarantine state and host restore effects. Log delivery is unmeasured."} -->

#### Scenario: Resume the old application

- **WHEN** the rollback can restore the recorded data and configuration without replacing a concurrent administrator edit
- **THEN** the previous deployment becomes usable again with the original data.

[Source](../../../internal/hub/selfupdate/truenas/transaction.go) · [TestFailureAfterMigrationRestoresInOrder](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.recover","from":"host-update.restore","to":"host-update.rolled-back","actor":"host-updater","event":"rollback","outcome":"restored","end":true,"requires":["restored","unsafe"],"sequence":["host-update.failure"],"expect":{"oldDataRestored":true},"source":["code:internal/hub/selfupdate/truenas/transaction.go"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestFailureAfterMigrationRestoresInOrder","via":["test"],"logs":[],"noLog":"The fixture verifies the restore sequence and resulting data. Log delivery is unmeasured."} -->

#### Scenario: Retain the checkpoint for manual recovery

- **WHEN** a rollback step cannot safely complete
- **THEN** the journal marks recovery as required and retains the checkpoint for intervention.

[Source](../../../internal/hub/selfupdate/truenas/transaction.go) · [TestRollbackFailureNeedsRecoveryAndKeepsCheckpoint](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.hold","from":"host-update.restore","to":"host-update.intervention","actor":"host-updater","event":"rollback","outcome":"unsafe","end":true,"expect":{"checkpointRetained":true},"source":["code:internal/hub/selfupdate/truenas/transaction.go"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestRollbackFailureNeedsRecoveryAndKeepsCheckpoint","via":["test"],"logs":[],"noLog":"The fixture verifies the persisted recovery_required phase and preserved checkpoint. Log delivery is unmeasured."} -->

### Requirement: Do not reverse acknowledged writes

Readiness SHALL be sustained by the same candidate container on its configured listener. The updater SHALL persist the forward-only decision before removing the write fence, protect concurrent administrator edits and reconcile interruptions without restoring older data over a writable deployment.

#### Scenario: Reset readiness on replacement

- **WHEN** the application container changes during the readiness interval
- **THEN** the previous container’s successful probes no longer count toward the new container’s sustained readiness.

[Source](../../../internal/hub/selfupdate/truenas/transaction.go) · [TestSustainedReadinessRestartsOnContainerReplacement](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.restart","from":"host-update.trial","to":"host-update.trial","actor":"host-updater","event":"evaluate","outcome":"replaced","stay":"Readiness must accrue again on the current identity.","expect":{"readinessReset":true},"source":["code:internal/hub/selfupdate/truenas/transaction.go"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestSustainedReadinessRestartsOnContainerReplacement","via":["test"],"logs":[],"noLog":"Restarting an observation interval does not commit the update."} -->

#### Scenario: Lift the fence only after readiness

- **WHEN** the same intended image remains ready through the trial interval
- **THEN** the updater records the decision to go forward before making the candidate writable.

[Source](../../../internal/hub/selfupdate/truenas/transaction.go) · [TestRunningTrialIsReadOnlyAndLiftedBeforeCommit](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.forward","from":"host-update.trial","to":"host-update.committing","actor":"host-updater","event":"evaluate","outcome":"healthy","expect":{"trialReadOnly":true,"forwardOnly":true},"source":["code:internal/hub/selfupdate/truenas/transaction.go"],"paths":["internal/hub/selfupdate/truenas/executor.go"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestRunningTrialIsReadOnlyAndLiftedBeforeCommit","via":["test"],"logs":[],"noLog":"The fixture verifies the read-only trial and forward transition with host state. Log delivery is unmeasured."} -->

#### Scenario: Protect acknowledged data

- **WHEN** a writable candidate has accepted changes and the updater restarts
- **THEN** reconciliation continues forward without restoring the previous dataset over the new writes.

[Source](../../../internal/hub/selfupdate/truenas/transaction.go) · [TestWritableCandidateNeverRollsBackAcknowledgedData](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.finish","from":"host-update.committing","to":"host-update.committed","actor":"host-updater","event":"finalize","outcome":"preserved","end":true,"expect":{"rollback":false,"newDataPreserved":true},"source":["code:internal/hub/selfupdate/truenas/transaction.go"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestWritableCandidateNeverRollsBackAcknowledgedData","via":["test"],"logs":[],"noLog":"The fixture verifies the persisted forward decision and retained acknowledged data. Log delivery is unmeasured.","requires":["preserved","edited"]} -->

#### Scenario: Preserve a concurrent edit

- **WHEN** an administrator changes the compose configuration during finalization
- **THEN** the updater leaves that edit intact and surfaces the unsafe continuation for reconciliation.

[Source](../../../internal/hub/selfupdate/truenas/transaction.go) · [TestFinalizationPreservesAdministratorComposeEdit](../../../internal/hub/selfupdate/truenas/executor_test.go)

<!-- transition {"id":"host-update.admin-edit","from":"host-update.committing","to":"host-update.intervention","actor":"host-updater","event":"finalize","outcome":"edited","expect":{"adminEditPreserved":true},"source":["code:internal/hub/selfupdate/truenas/transaction.go"],"test":"internal/hub/selfupdate/truenas/executor_test.go::TestFinalizationPreservesAdministratorComposeEdit","via":["test"],"logs":[],"noLog":"This probe checks the compose document independently of status export."} -->
