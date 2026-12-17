# Android job intake, dispatch and receipts Specification

## Purpose

The Worker receives a file reference and intent. Immutable staging, durable job identity and current authorization connect that request to exactly one package handoff, even across a lost acknowledgement.

## Requirements

### Requirement: Separate local gestures and routed requests

The public app install operation SHALL require the Hub route for this Worker. A local app gesture SHALL use a distinct launch-key-authenticated socket operation, scoped to the Minion files area. The launch credentials SHALL be consumed from the supervising app’s input stream.

#### Scenario: Route a job to this Worker

- **WHEN** the authenticated Hub sends the accepted job to the target Worker
- **THEN** the Worker checks the relative file and install intent through the ordinary job intake.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallIntentReachesTheApp](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.routed","from":"app.submitted","to":"worker-app-install.intake","actor":"worker","event":"receive","outcome":"routed","requires":["routed","rejected"],"expect":{"intentPreserved":true},"source":["code:internal/worker/agent/app_install.go","feature:app.install.v1"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallIntentReachesTheApp","via":["test"],"logs":[],"noLog":"Job intake precedes terminal result delivery.","handoff":{"after":"hub-app-jobs.create","from":"hub","to":"worker"}} -->

#### Scenario: Reject another target

- **WHEN** a local caller invokes the routed operation or the request names another Worker
- **THEN** the target refuses the operation without staging a package.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallRefusesLocalCallersAndOtherWorkers](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.wrong","from":"app.submitted","to":"worker-app-install.refused","actor":"worker","event":"receive","outcome":"rejected","end":true,"expect":{"staged":false},"source":["code:internal/worker/agent/app_install.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallRefusesLocalCallersAndOtherWorkers","via":["test"],"logs":[],"noLog":"The wrong target cannot create a durable job."} -->

#### Scenario: Read launch-scoped controls

- **WHEN** the Android app starts the Worker with both local control lines
- **THEN** one reader distributes the values to their intended modules. They are not passed as command arguments.

[Source](../../../internal/worker/agent/app_stdin.go) · [TestAppStdinLines](../../../internal/worker/agent/local_app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.input","from":"worker.ready","to":"worker-app-install.app-bound","actor":"worker","event":"attach","outcome":"keys-read","expect":{"sharedReader":true},"source":["code:internal/worker/agent/app_stdin.go"],"test":"internal/worker/agent/local_app_install_unix_test.go::TestAppStdinLines","via":["test"],"logs":[],"noLog":"Launch credentials are private process input and must stay out of logs."} -->

#### Scenario: Browse one application folder

- **WHEN** the local app proves the launch key and names a folder
- **THEN** the Worker returns confined file entries and pagination, without remote job history.

[Source](../../../internal/worker/agent/local_app_install.go) · [TestLocalAppFilesListsTheConfinedFolder](../../../internal/worker/agent/local_app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.browse","from":"worker-app-install.app-bound","to":"worker-app-install.app-bound","actor":"worker","event":"browse","outcome":"listed","stay":"The browser can select an APK or request another folder.","expect":{"confined":true},"source":["code:internal/worker/agent/local_app_install.go","local:worker_app_files_local"],"test":"internal/worker/agent/local_app_install_unix_test.go::TestLocalAppFilesListsTheConfinedFolder","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Install from the local file browser

- **WHEN** the launching app submits an authenticated install gesture
- **THEN** the Worker records local origin and uses the ordinary package intake without asking the Hub to initiate it.

[Source](../../../internal/worker/agent/local_app_install.go) · [TestLocalAppInstallFromTheAppsFilesBrowser](../../../internal/worker/agent/local_app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.gesture","from":"worker-app-install.app-bound","to":"worker-app-install.intake","actor":"worker","event":"install","outcome":"local","expect":{"source":"local"},"source":["code:internal/worker/agent/local_app_install.go","local:worker_app_install_local"],"test":"internal/worker/agent/local_app_install_unix_test.go::TestLocalAppInstallFromTheAppsFilesBrowser","via":["test"],"logs":[],"noLog":"The local operation never creates a Hub-originated submission."} -->

### Requirement: Stage before accepting and deduplicate by submission

Intake SHALL reject traversal, links below the authorized root, nonregular input, oversized APKs and insufficient staging space. An accepted submission SHALL have a stable job ID and immutable staged bytes bound to the digest before the reply. A matching replay SHALL reuse its job.

#### Scenario: Reject a link below the transfer root

- **WHEN** a selected APK path would follow a symlink outside the authorized file tree
- **THEN** the Worker refuses that source and queues no install.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallConfinement](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.confine","from":"worker-app-install.intake","to":"worker-app-install.refused","actor":"worker","event":"stage","outcome":"path","requires":["path","space","size","queued","duplicate"],"expect":{"queued":false},"source":["code:internal/worker/agent/app_install.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallConfinement","via":["test"],"logs":[],"noLog":"No job exists for a rejected source."} -->

#### Scenario: Account for existing staged files

- **WHEN** the new copy would exceed the available staging space
- **THEN** the request is refused without deleting another active job’s bytes.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallDiskSpace](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.space","from":"worker-app-install.intake","to":"worker-app-install.refused","actor":"worker","event":"stage","outcome":"space","expect":{"accepted":false},"source":["code:internal/worker/agent/app_install.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallDiskSpace","via":["test"],"logs":[],"noLog":"Capacity refusal precedes acceptance."} -->

#### Scenario: Reject an oversized package

- **WHEN** the regular APK exceeds the operation limit
- **THEN** the Worker refuses the package before handoff.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallSizeLimit](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.size","from":"worker-app-install.intake","to":"worker-app-install.refused","actor":"worker","event":"stage","outcome":"size","expect":{"accepted":false},"source":["code:internal/worker/agent/app_install.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallSizeLimit","via":["test"],"logs":[],"noLog":"The size guard creates no job."} -->

#### Scenario: Isolate staged content from the original path

- **WHEN** a valid package passes intake and its original path is then changed
- **THEN** the acknowledged job still refers to its own staged bytes and stored digest.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallStagesImmutableBytesBeforeTheAnswer](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.stage","from":"worker-app-install.intake","to":"worker-app-install.queued","actor":"worker","event":"stage","outcome":"queued","expect":{"durableBeforeReply":true,"sourceChangeAffectsJob":false},"source":["code:internal/worker/agent/app_install.go"],"paths":["internal/worker/store/app_jobs.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallStagesImmutableBytesBeforeTheAnswer","via":["test"],"logs":[],"noLog":"Durable acceptance is separate from the final outcome audit.","sequence":["worker-app-install.routed"]} -->

#### Scenario: Receive a repeated submission

- **WHEN** the same matching submission is retried after an uncertain reply
- **THEN** the Worker reuses the recorded job instead of dispatching a second copy.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallDeduplicatesASubmission](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.dedupe","from":"worker-app-install.intake","to":"worker-app-install.queued","actor":"worker","event":"stage","outcome":"duplicate","expect":{"distinctJobs":1},"source":["code:internal/worker/agent/app_install.go"],"paths":["internal/worker/store/app_jobs.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallDeduplicatesASubmission","via":["test"],"logs":[],"noLog":"The replay reuses the existing job identity."} -->

### Requirement: Reauthorize delayed work and release the queue

Before queued remote dispatch or recreation the Worker SHALL recheck the original authority with the Hub. Temporary loss of that authority service SHALL defer rather than grant execution. A job pending confirmation SHALL NOT monopolize the queue. Cancellation SHALL apply only to the named job.

#### Scenario: Wait for the Hub

- **WHEN** a remote job is queued and current authorization cannot be obtained
- **THEN** dispatch waits. The Worker verifies the staged bytes again when the Hub returns.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallWaitsForTheHubAndReverifiesBytes](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.hold","from":"worker-app-install.queued","to":"worker-app-install.queued","actor":"worker","event":"dispatch","outcome":"offline","stay":"A later dispatcher tick retries the authorization check.","requires":["offline","revoked","handed-off","missing"],"expect":{"handedOff":false},"source":["code:internal/worker/agent/app_install.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallWaitsForTheHubAndReverifiesBytes","via":["test"],"logs":[],"noLog":"A temporary absence of authorization does not create an install result."} -->

#### Scenario: Refuse revoked work

- **WHEN** the Hub reports that the original caller no longer has installation authority
- **THEN** the Worker does not hand the queued APK to the app.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallRecheckAuthorityBeforeDispatch](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.recheck","from":"worker-app-install.queued","to":"worker-app-install.terminal","actor":"worker","event":"dispatch","outcome":"revoked","expect":{"handedOff":false},"source":["code:internal/worker/agent/app_install.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallRecheckAuthorityBeforeDispatch","via":["test"],"logs":[],"noLog":"The final job outcome is acknowledged in a separate exchange."} -->

#### Scenario: Handle missing staged bytes

- **WHEN** the dispatcher recovers a job whose staged copy is absent
- **THEN** it cannot silently read a replacement from the old source path and reports the lost input.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallMissingBytesAndLostJobs](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.missing","from":"worker-app-install.queued","to":"worker-app-install.terminal","actor":"worker","event":"dispatch","outcome":"missing","expect":{"sourceReused":false},"source":["code:internal/worker/agent/app_install.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallMissingBytesAndLostJobs","via":["test"],"logs":[],"noLog":"Recovery examines local artifacts before result reporting."} -->

#### Scenario: Make the job visible to the app

- **WHEN** the queued job passes byte and authorization checks
- **THEN** the job list exposes the current dispatch and its immutable copy for the app to take.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallHandsTheAPKToTheApp](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.handoff","from":"worker-app-install.queued","to":"worker-app-install.offered","actor":"worker","event":"dispatch","outcome":"handed-off","expect":{"dispatched":true},"source":["code:internal/worker/agent/app_install.go","feature:app.install.jobs.v1"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallHandsTheAPKToTheApp","via":["test"],"logs":[],"noLog":"The dispatcher publishes private handoff files."} -->

#### Scenario: Leave a confirmation pending

- **WHEN** the app takes the job and waits for Android confirmation
- **THEN** another eligible job can still be dispatched. The pending job remains addressable by ID.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallWaitingJobDoesNotHoldTheQueue](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.waiting","from":"worker-app-install.offered","to":"worker-app-install.waiting","actor":"worker","event":"observe","outcome":"waiting","requires":["waiting","not-taken","lost","final"],"expect":{"queueBlocked":false},"source":["code:internal/worker/agent/app_install.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallWaitingJobDoesNotHoldTheQueue","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Expire an untaken dispatch

- **WHEN** the app has not taken a dispatched job within two minutes
- **THEN** the Worker ends the handoff and withdraws that job.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallNotTakenInTime](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.timeout","from":"worker-app-install.offered","to":"worker-app-install.terminal","actor":"worker","event":"observe","outcome":"not-taken","expect":{"handoffTimeoutSeconds":120},"source":["code:internal/worker/agent/app_install.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallNotTakenInTime","via":["test"],"logs":[],"noLog":"The deadline is local to the dispatcher."} -->

#### Scenario: Require a new decision before recreation

- **WHEN** the earlier installer session has been lost and a new session is required
- **THEN** recreating the operation returns to authorization under the original job identity.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallRecreateNeedsAuthority](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.lost","from":"worker-app-install.offered","to":"worker-app-install.queued","actor":"worker","event":"observe","outcome":"lost","expect":{"reauthorize":true},"source":["code:internal/worker/agent/app_install.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallRecreateNeedsAuthority","via":["test"],"logs":[],"noLog":"Recreation itself is not a successful installation."} -->

#### Scenario: Report a silent update that needs confirmation

- **WHEN** Android returns a permission denial, an ineligible update or a request for user action on the silent-only path
- **THEN** the Worker preserves the typed outcome so the caller can distinguish refusal from confirmation. It does not report an installation.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallSilentUpdateOutcomes](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.silent","from":"worker-app-install.offered","to":"worker-app-install.terminal","actor":"worker","event":"observe","outcome":"final","expect":{"installed":false,"typedOutcome":true},"source":["code:internal/worker/agent/app_install.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallSilentUpdateOutcomes","via":["test"],"logs":[],"noLog":"Status is persisted before the Hub result is sent."} -->

#### Scenario: Expire a confirmation wait

- **WHEN** the job still needs confirmation after thirty minutes, including across restart
- **THEN** the Worker expires that job without holding the other queued jobs.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallConfirmationExpires](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.expire","from":"worker-app-install.waiting","to":"worker-app-install.terminal","actor":"worker","event":"resolve","outcome":"expired","requires":["expired","cancel","completed"],"expect":{"confirmationMinutes":30},"source":["code:internal/worker/agent/app_install.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallConfirmationExpires","via":["test"],"logs":[],"noLog":"The timeout precedes acknowledgement of the terminal revision."} -->

#### Scenario: Cancel one of several jobs

- **WHEN** the caller cancels an identified pending job
- **THEN** the dispatcher applies cancellation to that job alone. A later observed outcome retains the original identity.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallCancel](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.cancel","from":"worker-app-install.waiting","to":"worker-app-install.terminal","actor":"worker","event":"resolve","outcome":"cancel","expect":{"otherJobsCancelled":false},"source":["code:internal/worker/agent/app_install.go","op:app_install_cancel","cli:app_install_cancel"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallCancel","via":["test"],"logs":[],"noLog":"The cancellation request and final job result are separate."} -->

#### Scenario: Finish the correlated handoff

- **WHEN** the app reports the terminal result of a taken job
- **THEN** the dispatcher stores it before dropping the staged copy. The caller can still obtain the result by job ID.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallOutcomes](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.complete","from":"worker-app-install.waiting","to":"worker-app-install.terminal","actor":"worker","event":"resolve","outcome":"completed","expect":{"durableResult":true},"source":["code:internal/worker/agent/app_install.go"],"paths":["internal/worker/store/app_jobs.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallOutcomes","via":["test"],"logs":[],"noLog":"The probe checks local persistence before outcome delivery."} -->

### Requirement: Recover durable job state and send final revisions

Restart SHALL reconcile unfinished jobs and import the previous single-request format once. The dispatcher SHALL retain the result of a routed job for retransmission until its revision is acknowledged. A process restart SHALL NOT create a second submission.

#### Scenario: Recover pending work

- **WHEN** the Worker restarts with an existing queued job
- **THEN** the original job and identity remain in the queue.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallJobsSurviveARestart](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.restart","from":"worker-app-install.queued","to":"worker-app-install.queued","actor":"worker","event":"resume","outcome":"recovered","stay":"The dispatcher can continue authorization after recovery.","expect":{"newSubmission":false},"source":["code:internal/worker/agent/app_install.go"],"paths":["internal/worker/store/app_jobs.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallJobsSurviveARestart","via":["test"],"logs":[],"noLog":"No new job was accepted during recovery."} -->

#### Scenario: Migrate a previous handoff

- **WHEN** the state directory contains a legacy request and history
- **THEN** the Worker imports their state once and retains already stored jobs when migration resumes.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallImportsTheV1HandoverOnce](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.legacy","from":"worker.ready","to":"worker-app-install.queued","actor":"worker","event":"migrate","outcome":"imported","expect":{"imports":1},"source":["code:internal/worker/agent/app_install.go"],"paths":["internal/worker/store/app_jobs.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallImportsTheV1HandoverOnce","via":["test"],"logs":[],"noLog":"Local schema import does not rerun a completed install."} -->

#### Scenario: Repeat a result after a lost reply

- **WHEN** the Hub has not acknowledged the routed job’s terminal revision
- **THEN** the Worker keeps reporting that revision until acknowledged. Acknowledgement stops further delivery of that revision.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallDeliversOutcomesUntilAcknowledged](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.ack","from":"worker-app-install.terminal","to":"worker-app-install.settled","actor":"worker","event":"report","outcome":"acknowledged","end":true,"guard":"routed job","expect":{"retryUntilAck":true},"source":["code:internal/worker/agent/app_install.go","internal:app_job_v1"],"paths":["internal/worker/store/app_jobs.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallDeliversOutcomesUntilAcknowledged","via":["test"],"logs":[],"noLog":"The Worker fixture verifies result delivery and acknowledgment. Hub audit persistence is unmeasured in this fixture.","requires":["acknowledged","local"]} -->

#### Scenario: Keep the local outcome local

- **WHEN** a standalone application install finishes without a Hub-originated actor
- **THEN** the local job does not require the remote reauthorization round trip.

[Source](../../../internal/worker/agent/app_install.go) · [TestAppInstallAloneJobNeedsNoRecheckWhateverTheTime](../../../internal/worker/agent/app_install_unix_test.go)

<!-- transition {"id":"worker-app-install.local","from":"worker-app-install.terminal","to":"worker-app-install.settled","actor":"worker","event":"report","outcome":"local","guard":"local job","expect":{"remoteRecheck":false},"source":["code:internal/worker/agent/app_install.go"],"test":"internal/worker/agent/app_install_unix_test.go::TestAppInstallAloneJobNeedsNoRecheckWhateverTheTime","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->
