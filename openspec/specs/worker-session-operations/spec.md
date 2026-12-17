# Worker Session Operations Specification

## Purpose

The Worker executes typed read and write operations for its local and Hub-routed entry points. It identifies the current pane, protects each write with local policy and ordering, and records the result against the request identity.

## Requirements

### Requirement: Read only the target visible under current Worker policy

A message or write grant SHALL leave read and operate prerequisites distinct. Hub requests SHALL name this Worker or use the routing-supported absent form. Session listing, snapshot and capture SHALL use present sharing and the resolved pane.

#### Scenario: List only currently shared session facts

- **WHEN** the Worker receives an authorized session-list request
- **THEN** the result includes the dedicated probes only for currently shared sessions

[Source](../../../internal/worker/agent/exec_sessions.go) · [TestSessionsListEchoesTheProbeOfSharedSessionsOnly](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.list-shared","from":"worker.connected","to":"worker-session-operations.worker-sessions-listed","actor":"hub","event":"list-worker-sessions","outcome":"shared","end":true,"expect":{"sharedProbeVisible":true,"unsharedProbeVisible":false},"source":["code:internal/worker/agent/exec_sessions.go","op:sessions_list"],"paths":["internal/worker/agent/policy.go"],"test":"internal/worker/agent/exec_test.go::TestSessionsListEchoesTheProbeOfSharedSessionsOnly","via":["test"],"logs":[],"noLog":"Session listing reads the effective share policy without recording a write."} -->

#### Scenario: Read a visible snapshot or capture

- **WHEN** the caller has read permission on the selected session
- **THEN** the Worker reads the selected pane and returns its bounded display screen or captured rows

[Source](../../../internal/worker/agent/exec_sessions.go) · [TestSnapshotAndCapture](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.read-target","from":"worker.selected","to":"worker-session-operations.worker-sessions-listed","actor":"client","event":"read-terminal","outcome":"read","requires":["read","forbidden"],"expect":{"snapshotReturned":true,"captureReturned":true},"source":["code:internal/worker/agent/exec_sessions.go","op:session_snapshot","op:session_capture","cli:session_capture","cli:session_snapshot"],"paths":["internal/worker/term/host.go"],"test":"internal/worker/agent/exec_test.go::TestSnapshotAndCapture","via":["test"],"logs":[],"noLog":"Snapshot and capture are read operations."} -->

#### Scenario: Require the read action independently of a write scope

- **WHEN** a client holds a permission set without read for a target read
- **THEN** the Worker refuses the read before returning terminal content

[Source](../../../internal/worker/agent/exec_sessions.go) · [TestReadsNeedTheReadAction](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.read-denial","from":"worker.selected","to":"worker-session-operations.read-refused","actor":"client","event":"read-terminal","outcome":"forbidden","end":true,"expect":{"code":"forbidden","terminalRead":false},"source":["code:internal/worker/agent/exec_sessions.go"],"test":"internal/worker/agent/exec_test.go::TestReadsNeedTheReadAction","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Refuse a Hub write naming another Worker

- **WHEN** an authenticated remote write names a different Worker in the typed target
- **THEN** the Worker refuses the operation and sends no terminal input

[Source](../../../internal/worker/agent/exec_write.go) · [TestHubSessionOpNamingAnotherWorkerIsRefused](../../../internal/worker/agent/exec_target_worker_test.go)

<!-- transition {"id":"worker-session-operations.target-worker","from":"worker.connected","to":"worker-session-operations.write-refused","actor":"hub","event":"targeted-write","outcome":"wrong-worker","end":true,"expect":{"targetAccepted":false,"terminalWrites":0},"source":["code:internal/worker/agent/exec_write.go"],"paths":["internal/worker/agent/opserver.go"],"test":"internal/worker/agent/exec_target_worker_test.go::TestHubSessionOpNamingAnotherWorkerIsRefused","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Keep authorization and pane identity through write locks

The Worker SHALL serialize duplicate request IDs and writes to one pane across entry points. It SHALL recheck current local restrictions and relevant authority after acquiring locks, then compare the resolved pane identity before input. Force SHALL apply only to the operation’s designated forceable guards.

#### Scenario: Serialize multiple writers on one pane

- **WHEN** several eligible writes target one pane concurrently
- **THEN** the writes enter the same pane lock and terminal actions are serialized within that pane

[Source](../../../internal/worker/agent/exec_write.go) · [TestWritersToOnePaneAreSerialised](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.begin","from":"worker.selected","to":"worker-session-operations.write-admitted","actor":"client","event":"write-terminal","outcome":"serialized","requires":["serialized","policy-changed","lock-busy","pane-changed"],"expect":{"maxConcurrentWritesToPane":1},"source":["code:internal/worker/agent/exec_write.go"],"paths":["internal/worker/agent/locks.go"],"test":"internal/worker/agent/exec_test.go::TestWritersToOnePaneAreSerialised","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Refuse a queued write when current policy changed under its lock

- **WHEN** a write is waiting and the selected sharing or write policy becomes more restrictive
- **THEN** the policy is checked again after lock acquisition and the terminal receives no input

[Source](../../../internal/worker/agent/exec_write.go) · [TestQueuedWriteRechecksPolicyAfterTheLock](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.policy-recheck","from":"worker.selected","to":"worker-session-operations.write-refused","actor":"client","event":"write-terminal","outcome":"policy-changed","end":true,"expect":{"code":"forbidden","terminalWrites":0},"source":["code:internal/worker/agent/exec_write.go"],"paths":["internal/worker/agent/locks.go"],"test":"internal/worker/agent/exec_test.go::TestQueuedWriteRechecksPolicyAfterTheLock","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Report a pane-lock timeout as a definite busy refusal

- **WHEN** a different request still holds the pane lock at the end of the bounded wait
- **THEN** the blocked attempt reports failed_not_sent with busy and does not offer force

[Source](../../../internal/worker/agent/exec_write.go) · [TestWriterLockTimeoutIsBusyAndNotForceable](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.lock-wait","from":"worker.selected","to":"worker.selected","actor":"client","event":"write-terminal","outcome":"lock-busy","stay":"Use a new action after the pane is available.","expect":{"outcome":"failed_not_sent","reason":"busy","forceable":false},"source":["code:internal/worker/agent/exec_write.go"],"paths":["internal/worker/agent/locks.go"],"test":"internal/worker/agent/exec_test.go::TestWriterLockTimeoutIsBusyAndNotForceable","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Hold the pane identity check under force

- **WHEN** the pane identity changes after review, including for a forced request
- **THEN** the Worker returns pane_changed and sends no further input to the replacement

[Source](../../../internal/worker/agent/exec_write.go) · [TestPaneChangedIsKeepForceCannotOverride](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.pane-keep","from":"worker.selected","to":"worker.selected","actor":"client","event":"write-terminal","outcome":"pane-changed","stay":"Read and reselect the current pane before another action.","expect":{"reason":"pane_changed","forceable":false,"inputSent":false},"source":["code:internal/worker/agent/exec_write.go"],"paths":["internal/worker/term/host.go"],"test":"internal/worker/agent/exec_test.go::TestPaneChangedIsKeepForceCannotOverride","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Share a pane lock across independent entry points

- **WHEN** an operation competes with a caller that entered through another path for the same pane
- **THEN** both use the same pane lock and the second cannot write through the first

[Source](../../../internal/worker/agent/exec_write.go) · [TestPaneLockIsSharedWithOtherEntryPoints](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.common-lock","from":"worker-session-operations.write-admitted","to":"worker-session-operations.write-admitted","actor":"client","event":"compete-for-pane","outcome":"serialized","stay":"Allow the current operation to finish before the next admission.","expect":{"lockSharedAcrossEntrypoints":true},"source":["code:internal/worker/agent/exec_write.go"],"paths":["internal/worker/agent/locks.go"],"test":"internal/worker/agent/exec_test.go::TestPaneLockIsSharedWithOtherEntryPoints","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Preserve terminal action semantics and definite outcomes

Send text with submit SHALL carry text and the guarded Enter in one requested operation. A busy agent may receive a draft without automatic submission where the adapter can safely type it. Keys SHALL check the current pane and preserve a partial count when a later key fails. A guarded answer SHALL be bound to the exact reviewed dialog.

#### Scenario: Deliver text and guarded Enter to the selected pane

- **WHEN** an authorized submit reaches an idle supported agent process
- **THEN** the Worker pastes the submitted text and then presses Enter within its guarded write

[Source](../../../internal/worker/agent/exec_write.go) · [TestTmuxSendTextSubmitPressesEnter](../../../internal/worker/agent/exec_tmux_unix_test.go)

<!-- transition {"id":"worker-session-operations.submit","from":"worker-session-operations.write-admitted","to":"worker.selected","actor":"worker-executor","event":"deliver","outcome":"submitted","requires":["submitted","draft","partial","unknown","guarded-dialog","stale-dialog"],"expect":{"outcome":"delivered","enterPressed":true},"source":["code:internal/worker/agent/exec_write.go","op:send_text","feature:send_text.submit"],"paths":["internal/worker/term/tmux/write.go"],"test":"internal/worker/agent/exec_tmux_unix_test.go::TestTmuxSendTextSubmitPressesEnter","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Type a busy agent draft without auto-submission

- **WHEN** an authorized busy-agent send requests submit and the host can safely type its text
- **THEN** the text reaches the input line without automatic Enter and the result communicates partial delivery

[Source](../../../internal/worker/agent/exec_write.go) · [TestTmuxSendTextToBusyClaudeIsTypedNotSubmitted](../../../internal/worker/agent/exec_tmux_unix_test.go)

<!-- transition {"id":"worker-session-operations.busy-draft","from":"worker-session-operations.write-admitted","to":"worker.selected","actor":"worker-executor","event":"deliver","outcome":"draft","expect":{"outcome":"partial","reason":"busy","enterPressed":false},"source":["code:internal/worker/agent/exec_write.go","op:send_text"],"paths":["internal/worker/term/tmux/write.go"],"test":"internal/worker/agent/exec_tmux_unix_test.go::TestTmuxSendTextToBusyClaudeIsTypedNotSubmitted","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Keep emitted keys reflected when the pane changes

- **WHEN** the pane changes after some keys of a multi-key operation were sent
- **THEN** the Worker stops and returns partial with the pane changed reason

[Source](../../../internal/worker/agent/exec_write.go) · [TestSendKeysPaneChangedMidwayIsPartial](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.partial-keys","from":"worker-session-operations.write-admitted","to":"worker.selected","actor":"worker-executor","event":"deliver","outcome":"partial","expect":{"outcome":"partial","reason":"pane_changed"},"source":["code:internal/worker/agent/exec_write.go","op:send_keys","cli:send_keys"],"paths":["internal/worker/term/host.go"],"test":"internal/worker/agent/exec_test.go::TestSendKeysPaneChangedMidwayIsPartial","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Return unknown on an indeterminate host write

- **WHEN** the host reports an error after the pane paste may have happened
- **THEN** the Worker returns unknown and does not claim that nothing was sent

[Source](../../../internal/worker/agent/exec_write.go) · [TestUnknownHostErrorsOnPasteAreUnknownOutcome](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.unknown-paste","from":"worker-session-operations.write-admitted","to":"worker.selected","actor":"worker-executor","event":"deliver","outcome":"unknown","expect":{"outcome":"unknown"},"source":["code:internal/worker/agent/exec_write.go","op:send_text"],"test":"internal/worker/agent/exec_test.go::TestUnknownHostErrorsOnPasteAreUnknownOutcome","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Deliver the permitted option for the reviewed dialog

- **WHEN** the operator’s answer matches the current process and reviewed dialog identity
- **THEN** the Worker emits the option’s supported keys, and uses the reviewed identity guard

[Source](../../../internal/worker/agent/exec_write.go) · [TestTmuxAnswerIsBoundToTheReviewedDialog](../../../internal/worker/agent/exec_tmux_unix_test.go)

<!-- transition {"id":"worker-session-operations.dialog-answer","from":"worker-session-operations.write-admitted","to":"worker.selected","actor":"worker-executor","event":"deliver","outcome":"guarded-dialog","expect":{"matchingAnswerDelivered":true},"source":["code:internal/worker/agent/exec_write.go","op:answer","cli:answer","feature:answer.reviewed"],"paths":["internal/worker/agentdetect/digest.go"],"test":"internal/worker/agent/exec_tmux_unix_test.go::TestTmuxAnswerIsBoundToTheReviewedDialog","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Refuse an answer to a different dialog

- **WHEN** the pane still exists but now shows a different dialog from the reviewed one
- **THEN** the Worker refuses with dialog_changed and cannot be forced to send through it

[Source](../../../internal/worker/agent/exec_write.go) · [TestTmuxAnswerIsBoundToTheReviewedDialog](../../../internal/worker/agent/exec_tmux_unix_test.go)

<!-- transition {"id":"worker-session-operations.dialog-changed","from":"worker-session-operations.write-admitted","to":"worker.selected","actor":"worker-executor","event":"deliver","outcome":"stale-dialog","expect":{"reason":"dialog_changed","forceable":false,"inputSent":false},"source":["code:internal/worker/agent/exec_write.go","op:answer"],"paths":["internal/worker/agentdetect/digest.go"],"test":"internal/worker/agent/exec_tmux_unix_test.go::TestTmuxAnswerIsBoundToTheReviewedDialog","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Apply the narrow signed command-shell exception

- **WHEN** the current applicable grant designates the target as a command shell
- **THEN** the shell guard is skipped while the other write guards still apply

[Source](../../../internal/worker/agent/exec_write.go) · [TestShellOKKeepsTheOtherGuards](../../../internal/worker/agent/exec_command_shell_test.go)

<!-- transition {"id":"worker-session-operations.command-shell","from":"worker-session-operations.write-admitted","to":"worker-session-operations.write-admitted","actor":"worker-executor","event":"check-command-shell","outcome":"narrow","stay":"Complete only the action admitted by the remaining guards.","expect":{"otherGuardsApply":true},"source":["code:internal/worker/agent/exec_write.go","feature:send_text.shell"],"test":"internal/worker/agent/exec_command_shell_test.go::TestShellOKKeepsTheOtherGuards","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Use the persisted write identity to avoid repeat delivery

The Worker SHALL reserve the request ID before effects, bind it to the admitted caller and normalized payload, and store the result for replay for ten minutes from creation. Within that window, an unfinished reservation with a possible effect SHALL yield unknown. After expiry the same ID can cause another write. Earlier stored rows remain compatible with their available identity fields.

#### Scenario: Persist an unfinished reservation before terminal input

- **WHEN** a new authorized request is about to perform a terminal action
- **THEN** the durable result store has the unfinished request marker before the write occurs

[Source](../../../internal/worker/agent/exec_write.go) · [TestRequestIsRecordedBeforeItRuns](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.reserved-before","from":"worker-session-operations.write-admitted","to":"worker-session-operations.request-reserved","actor":"worker-executor","event":"reserve-id","outcome":"stored","expect":{"reservationBeforeEffect":true},"source":["code:internal/worker/agent/exec_write.go"],"paths":["internal/worker/store/results.go"],"test":"internal/worker/agent/exec_test.go::TestRequestIsRecordedBeforeItRuns","via":["test"],"logs":[],"noLog":"Reservation precedes the final terminal write audit."} -->

#### Scenario: Return a cached result for a matching request

- **WHEN** an authorized caller repeats the exact request ID and its payload from the same origin before receipt expiry
- **THEN** the Worker returns the previous result without sending input again

[Source](../../../internal/worker/agent/exec_write.go) · [TestDuplicateRequestIDReturnsTheCachedResult](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.duplicate","from":"worker-session-operations.request-reserved","to":"worker-session-operations.request-reserved","actor":"client","event":"repeat-write","outcome":"cached","stay":"Keep the request bound to this caller and payload for its configured lifetime.","requires":["cached","conflict","running","unknown-after-restart"],"expect":{"terminalWrites":1,"sameResult":true},"source":["code:internal/worker/agent/exec_write.go","migration:worker/0003_results_audit"],"paths":["internal/worker/store/results.go"],"test":"internal/worker/agent/exec_test.go::TestDuplicateRequestIDReturnsTheCachedResult","via":["test"],"logs":[],"noLog":"The cached result path skips the duplicate write audit.","sequence":["worker-session-operations.reserved-before"],"guard":"the matching receipt is still valid"} -->

#### Scenario: Reject reuse of a request ID by another admitted source session

- **WHEN** a second authenticated session reuses the first session’s request ID
- **THEN** the Worker returns conflict before sending new input

[Source](../../../internal/worker/agent/exec_write.go) · [TestRequestIDReusedByAnotherSessionOfTheSameWorkerConflicts](../../../internal/worker/agent/exec_target_worker_test.go)

<!-- transition {"id":"worker-session-operations.other-caller","from":"worker-session-operations.request-reserved","to":"worker-session-operations.request-reserved","actor":"client","event":"repeat-write","outcome":"conflict","stay":"A distinct request must use a distinct identifier.","expect":{"code":"conflict","additionalTerminalWrites":0},"source":["code:internal/worker/agent/exec_write.go"],"paths":["internal/worker/store/results.go"],"test":"internal/worker/agent/exec_target_worker_test.go::TestRequestIDReusedByAnotherSessionOfTheSameWorkerConflicts","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Report unknown for a duplicate still waiting on its original request

- **WHEN** a repeat times out waiting for the still-running original request ID
- **THEN** the repeat reports unknown without opening a second terminal action

[Source](../../../internal/worker/agent/exec_write.go) · [TestDuplicateWhileTheOriginalRunsIsUnknownNeverNotSent](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.running-replay","from":"worker-session-operations.request-reserved","to":"worker-session-operations.request-reserved","actor":"client","event":"repeat-write","outcome":"running","stay":"The original may still complete. Inspect its actual result before any other action.","expect":{"outcome":"unknown","additionalTerminalWrites":0},"source":["code:internal/worker/agent/exec_write.go"],"test":"internal/worker/agent/exec_test.go::TestDuplicateWhileTheOriginalRunsIsUnknownNeverNotSent","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Recover uncertain result after restart without repeating input

- **WHEN** terminal input was delivered but storing the final result failed and the process restarted
- **THEN** a repeat before expiry sees the durable unfinished reservation and returns unknown, with no second terminal write

[Source](../../../internal/worker/agent/exec_write.go) · [TestResultStoreFailureAfterDeliverySurvivesARestart](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.result-write-failed","from":"worker-session-operations.request-reserved","to":"worker-session-operations.request-reserved","actor":"client","event":"repeat-write","outcome":"unknown-after-restart","stay":"Inspect current terminal state before deciding on a new operation.","expect":{"outcome":"unknown","additionalTerminalWrites":0},"source":["code:internal/worker/agent/exec_write.go"],"paths":["internal/worker/store/results.go"],"test":"internal/worker/agent/exec_test.go::TestResultStoreFailureAfterDeliverySurvivesARestart","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Record one bounded audit record per actual write attempt

- **WHEN** the Worker handles accepted, blocked and forced actions
- **THEN** the local audit records target, request identity, time and outcome without storing the terminal payload

[Source](../../../internal/worker/agent/exec_write.go) · [TestEveryWriteWritesOneAuditRowWithoutContent](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.audit","from":"worker-session-operations.request-reserved","to":"worker.selected","actor":"worker-executor","event":"finish-write","outcome":"audited","expect":{"oneAuditPerAttempt":true,"terminalPayloadRecorded":false},"source":["code:internal/worker/agent/exec_write.go","migration:worker/0008_audit_origin"],"test":"internal/worker/agent/exec_test.go::TestEveryWriteWritesOneAuditRowWithoutContent","via":["test"],"logs":["send_text@worker-audit","send_keys@worker-audit","set_task@worker-audit","session_create@worker-audit"]} -->

#### Scenario: Report locally applied access policy and its available history

- **WHEN** an authorized operator reads the local Worker access status
- **THEN** the Worker reports the current map and relevant state without exchanging authority or accepting a new rule

[Source](../../../internal/worker/agent/access_view.go) · [TestAccessViewLocal](../../../internal/worker/agent/access_view_test.go)

<!-- transition {"id":"worker-session-operations.inspect-access-map","from":"worker.ready","to":"worker.ready","actor":"operator","event":"read-local-worker-access","outcome":"reported","stay":"Use the currently reported revision to inspect access.","expect":{"localMapReported":true},"source":["code:internal/worker/agent/access_view.go","op:worker_access_get","cli:worker_access_get"],"test":"internal/worker/agent/access_view_test.go::TestAccessViewLocal","via":["test"],"logs":[],"noLog":"The local Worker status path reads the applied access map."} -->
