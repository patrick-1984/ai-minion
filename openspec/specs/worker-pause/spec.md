# Connected and disconnected pause Specification

## Purpose

Disconnecting a Worker and suspending new work have different recovery paths. The local control socket remains the way back when the Hub link is closed.

## Requirements

### Requirement: Persist a disconnected pause

A local pause SHALL require enrollment and retain the choice across restarts. The Worker SHALL gate reconnect, settle the Hub link and admitted work, and withhold a positive acknowledgement while that link remains active. A failed save SHALL preserve the previous setting.

#### Scenario: Wait for the connection to close

- **WHEN** the local operator pauses an enrolled online Worker
- **THEN** the Worker closes the link and blocks reconnect until a resume. Local management remains available.

[Source](../../../internal/worker/agent/pause.go) · [TestPauseClosesTheLinkAndGatesReconnect](../../../internal/worker/agent/pause_test.go)

<!-- transition {"id":"worker-pause.pause","from":"worker.connected","to":"worker-pause.disconnected","actor":"worker","event":"pause","outcome":"closed","requires":["closed","not-saved","unsettled"],"expect":{"connected":false,"reconnect":false},"source":["code:internal/worker/agent/pause.go","cli:worker pause"],"paths":["internal/cli/worker_pause.go"],"test":"internal/worker/agent/pause_test.go::TestPauseClosesTheLinkAndGatesReconnect","via":["test"],"logs":[],"noLog":"The local pause marker is the durable evidence."} -->

#### Scenario: Reject an unsaved pause

- **WHEN** the marker cannot be saved
- **THEN** the local operation fails without changing the prior effective mode.

[Source](../../../internal/worker/agent/pause.go) · [TestPauseNotSavedChangesNothing](../../../internal/worker/agent/pause_test.go)

<!-- transition {"id":"worker-pause.save-failed","from":"worker.connected","to":"worker.connected","actor":"worker","event":"pause","outcome":"not-saved","stay":"The operator can repair the state directory and retry.","expect":{"changed":false},"source":["code:internal/worker/agent/pause.go"],"test":"internal/worker/agent/pause_test.go::TestPauseNotSavedChangesNothing","via":["test"],"logs":[],"noLog":"No committed pause exists to acknowledge."} -->

#### Scenario: Avoid a false acknowledgement

- **WHEN** the Hub link remains active past the pause settlement deadline
- **THEN** the caller receives a failure instead of confirmation that the Worker has disconnected.

[Source](../../../internal/worker/agent/pause.go) · [TestPauseNotAckedWhenTheLinkStays](../../../internal/worker/agent/pause_test.go)

<!-- transition {"id":"worker-pause.settling","from":"worker.connected","to":"worker-pause.pending","actor":"worker","event":"pause","outcome":"unsettled","expect":{"acknowledged":false},"source":["code:internal/worker/agent/pause.go"],"test":"internal/worker/agent/pause_test.go::TestPauseNotAckedWhenTheLinkStays","via":["test"],"logs":[],"noLog":"Settlement failure is returned to the local control caller."} -->

#### Scenario: Serialize concurrent pauses

- **WHEN** a second pause arrives during an admitted connection attempt
- **THEN** it waits for the admitted attempt to settle before reporting completion.

[Source](../../../internal/worker/agent/pause.go) · [TestSecondPauseWaitsForTheAdmittedAttempt](../../../internal/worker/agent/pause_test.go)

<!-- transition {"id":"worker-pause.follow","from":"worker-pause.pending","to":"worker-pause.disconnected","actor":"worker","event":"settle","outcome":"closed","expect":{"waitForAttempt":true},"source":["code:internal/worker/agent/pause.go"],"test":"internal/worker/agent/pause_test.go::TestSecondPauseWaitsForTheAdmittedAttempt","via":["test"],"logs":[],"noLog":"Duplicate control requests share the same settlement boundary."} -->

#### Scenario: Stay disconnected on restart

- **WHEN** a paused Worker restarts with a saved marker
- **THEN** it does not automatically rejoin the Hub. An unreadable marker also keeps the connection paused.

[Source](../../../internal/worker/agent/pause.go) · [TestPauseSurvivesARestart](../../../internal/worker/agent/pause_test.go)

<!-- transition {"id":"worker-pause.restart","from":"worker-pause.disconnected","to":"worker-pause.disconnected","actor":"worker","event":"restart","outcome":"held","stay":"The local operator can resume the disconnected Worker.","expect":{"reconnect":false},"source":["code:internal/worker/agent/pause.go"],"test":"internal/worker/agent/pause_test.go::TestPauseSurvivesARestart","via":["test"],"logs":[],"noLog":"A restart must not create remote work on this path."} -->

#### Scenario: Reopen the local connection gate

- **WHEN** the operator resumes the paused Worker locally
- **THEN** the connector can attempt its authenticated link again. The local command does not guarantee immediate reachability.

[Source](../../../internal/worker/agent/pause.go) · [TestLocalPauseOpKeepsLocalControl](../../../internal/worker/agent/pause_test.go)

<!-- transition {"id":"worker-pause.resume","from":"worker-pause.disconnected","to":"worker.ready","actor":"worker","event":"resume","outcome":"allowed","expect":{"reconnectAllowed":true},"source":["code:internal/worker/agent/pause.go","cli:worker resume"],"paths":["internal/cli/worker_pause.go"],"test":"internal/worker/agent/pause_test.go::TestLocalPauseOpKeepsLocalControl","via":["test"],"logs":[],"noLog":"The operation changes local admission before the next handshake."} -->

### Requirement: Suspend new work without losing remote recovery

Connected work pause SHALL preserve the authenticated link and heartbeats. It SHALL refuse new state changes while allowing reads, diagnostics, cancellations and an authorized resume. Saving the same mode twice SHALL keep its revision unless a corrupt marker needs repair.

#### Scenario: Preserve control while suspended

- **WHEN** the local operator requests pause-work
- **THEN** the Worker stays connected with work admission paused and the Hub can still read its state.

[Source](../../../internal/worker/agent/pause_work.go) · [TestWorkPauseKeepsTheLink](../../../internal/worker/agent/pause_work_test.go)

<!-- transition {"id":"worker-pause.suspend","from":"worker.connected","to":"worker-pause.suspended","actor":"worker","event":"pause-work","outcome":"held","expect":{"connected":true,"workPaused":true},"source":["code:internal/worker/agent/pause_work.go","cli:worker pause-work","op:worker_pause_state","cli:worker_pause_state"],"paths":["internal/cli/worker_pause.go"],"test":"internal/worker/agent/pause_work_test.go::TestWorkPauseKeepsTheLink","via":["test"],"logs":[],"noLog":"The pause state is read over the existing connection."} -->

#### Scenario: Retry the same pause

- **WHEN** the current saved work pause is requested again
- **THEN** the Worker returns the same state and revision without creating another transition.

[Source](../../../internal/worker/agent/pause_work.go) · [TestWorkPauseIsIdempotentWithARevision](../../../internal/worker/agent/pause_work_test.go)

<!-- transition {"id":"worker-pause.same","from":"worker-pause.suspended","to":"worker-pause.suspended","actor":"worker","event":"pause-work","outcome":"same","stay":"An authorized resume remains available.","expect":{"revisionChanged":false},"source":["code:internal/worker/agent/pause_work.go"],"test":"internal/worker/agent/pause_work_test.go::TestWorkPauseIsIdempotentWithARevision","via":["test"],"logs":[],"noLog":"An idempotent retry leaves the persisted revision intact."} -->

#### Scenario: Reject a new write

- **WHEN** a normal state-changing Hub operation arrives while work is paused
- **THEN** the Worker returns paused before executing it. Permitted diagnostics, reads and cancellation still pass through their own authorization checks.

[Source](../../../internal/worker/agent/pause_work.go) · [TestWorkPauseBlocksNewWorkAndAdmitsResume](../../../internal/worker/agent/pause_work_test.go)

<!-- transition {"id":"worker-pause.blocked","from":"worker-pause.suspended","to":"worker-pause.suspended","actor":"worker","event":"admit","outcome":"refused","stay":"The owner can use the existing connection to resume work.","expect":{"code":"paused","executed":false},"source":["code:internal/worker/agent/pause_work.go"],"test":"internal/worker/agent/pause_work_test.go::TestWorkPauseBlocksNewWorkAndAdmitsResume","via":["test"],"logs":[],"noLog":"The work gate prevents execution of the requested write."} -->

#### Scenario: Resume from the Worker page

- **WHEN** an authorized owner or administrator requests resume over the authenticated Hub link
- **THEN** the Worker records the mode change and returns to normal work admission.

[Source](../../../internal/worker/agent/pause_work.go) · [TestHubResumeWork](../../../internal/worker/agent/pause_work_test.go)

<!-- transition {"id":"worker-pause.remote-resume","from":"worker-pause.suspended","to":"worker.connected","actor":"worker","event":"resume","outcome":"remote","expect":{"workPaused":false},"source":["code:internal/worker/agent/pause_work.go","op:worker_resume_work","web:GET /w/{worker}/work","web:POST /w/{worker}/work","cli:worker_resume_work"],"paths":["internal/hub/web/page_worker_work.go"],"test":"internal/worker/agent/pause_work_test.go::TestHubResumeWork","via":["test"],"logs":[],"noLog":"The fixture observes the stored work revision and result.","requires":["remote","repaired"]} -->

#### Scenario: Recover a damaged work marker

- **WHEN** an unreadable or corrupt marker caused a protective work pause and the operator explicitly resumes work
- **THEN** the Worker writes a valid record and clears the error. A local resume-work does not clear a separate disconnected pause.

[Source](../../../internal/worker/agent/pause_work.go) · [TestCorruptWorkPauseMarkerIsSurfacedAndRepaired](../../../internal/worker/agent/pause_work_test.go)

<!-- transition {"id":"worker-pause.repair","from":"worker-pause.suspended","to":"worker.connected","actor":"worker","event":"resume","outcome":"repaired","guard":"repair succeeds and there is no separate link pause","expect":{"workPaused":false,"errorCleared":true},"source":["code:internal/worker/agent/pause_work.go","cli:worker resume-work"],"test":"internal/worker/agent/pause_work_test.go::TestCorruptWorkPauseMarkerIsSurfacedAndRepaired","via":["test"],"logs":[],"noLog":"The work marker is repaired locally."} -->
