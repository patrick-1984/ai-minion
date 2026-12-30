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

An ordinary terminal send with submit SHALL carry text and the guarded Enter in one requested operation. A busy agent may receive a draft without automatic submission where the adapter can safely type it. Keys SHALL check the current pane and preserve a partial count when a later key fails. A guarded answer SHALL be bound to the exact reviewed dialog.

#### Scenario: Deliver text and guarded Enter to the selected pane

- **WHEN** an authorized terminal submit reaches an idle supported agent process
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

### Requirement: Restrict automatic quota messages to the designated session

The Worker SHALL prefer native reads. An optional Claude turn MUST use the verified subscription, isolated Haiku and one fixed message without tools, in a process of its own outside the console. The Worker SHALL recheck the selected process, account, live request, executable and policy before sending. The console state is no condition. Private checks require explicit permission. Withdrawal blocks unsent turns. Uncertain delivery stays held. A reply is not a quota reading.

#### Scenario: Refresh a stale monitored subscription

- **WHEN** the Hub has an authorized account without a current reading and the Worker confirms that the selected shared Claude session is running, eligible and signed in
- **THEN** the Hub can dispatch the fixed guarded request only when the Worker advertises isolated model checks. The request names the same selected session

[Source](../../../internal/hub/workers/usage_monitor.go) · [TestLinuxUsageMonitorStaleClaude](../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.dispatch","from":"monitor.reserved","to":"monitor.dispatched","actor":"hub","event":"admit","outcome":"guarded","expect":{"guarded":true,"force":false,"submit":true},"source":["code:internal/hub/workers/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit","feature:usage.monitor.model.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/server/usage_monitor.go","internal/ops/usage_monitor.go","internal/ops/worker_ops.go","internal/worker/agent/exec_write.go","internal/worker/agent/usage_monitor_claude_linux.go"],"handoff":{"after":"subscription-monitors.reserve","from":"hub","to":"linux-worker"}} -->

#### Scenario: Preserve the user’s work

- **WHEN** the console holds a draft, a dialog, active work or an attached client, or the process, login, permission or model of the selected session cannot be verified
- **THEN** the detached turn neither waits for the console nor changes it. Without that verification the Worker withholds the turn and returns a bounded reason

[Source](../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.refused","from":"monitor.dispatched","to":"monitor.marked","actor":"hub","event":"settle","outcome":"refused","expect":{"submittedCount":0,"forceable":false},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/worker/agent/usage_monitor_linux.go","internal/worker/store/usage.go","internal/worker/agent/usage_access.go","internal/worker/agent/usage_monitor_claude_linux.go"],"guard":"definite refusal before writing a detached user frame"} -->

#### Scenario: Retain authority during a rolling upgrade

- **WHEN** the connected Worker lacks the isolated model capability or the selected private session lacks its required refresh capability
- **THEN** the Hub reports worker_update and withholds the model turn. Regular usage collection can continue

[Source](../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorBoundedChecks](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.incompatible","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"inspect","outcome":"old-worker","expect":{"status":"worker_update","writes":0},"source":["code:internal/hub/server/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.model.v1"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorBoundedChecks","via":["test"],"logs":[],"paths":["internal/proto/features.go","internal/worker/agent/mod_connector.go","internal/worker/agent/usage_monitor_other.go","internal/ops/features.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Recheck before Enter

- **WHEN** a compatible monitor result reports legacy partial delivery
- **THEN** the Hub treats the outcome as uncertain and keeps the attempt on hold pending account evidence

[Source](../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorDeliveryEvidence](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.partial","from":"monitor.dispatched","to":"monitor.waiting","actor":"hub","event":"settle","outcome":"partial","expect":{"status":"uncertain","retry":false},"source":["code:internal/hub/server/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorDeliveryEvidence","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/worker/agent/usage_monitor.go","internal/hub/store/usage_monitor_prompt.go"]} -->

#### Scenario: Refuse an ordinary caller’s monitor selector

- **WHEN** an ordinary public operation supplies a monitor selector or a caller attempts to supply a different message
- **THEN** the request is refused before a stripped selector could become a generic terminal write

[Source](../../../internal/hub/api/dispatch.go) · [TestUsageMonitorHTTPPrivateOwner](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.public-guard","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"caller","event":"forge-selector","outcome":"refused","expect":{"httpStatus":400,"framesWritten":0},"source":["code:internal/hub/api/dispatch.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorHTTPPrivateOwner","via":["test"],"logs":[],"paths":["internal/hub/workers/usage_monitor.go","internal/ops/worker_ops.go","internal/ops/hub_usage.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"An ordinary authorized interactive call remains available."} -->

#### Scenario: Verify the editor before staging

- **WHEN** the editor uses a software cursor with a hidden terminal caret
- **THEN** the Worker requires one exact inverse-space caret, an empty composer, the surrounding rules and corresponding live tmux coordinates. It compares the same empty editor after preflight

[Source](../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.painted-caret","from":"monitor.eligible","to":"monitor.eligible","actor":"worker","event":"check-editor","outcome":"guarded","expect":{"hiddenDraftAccepted":false,"interactiveInputBytes":0},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/worker/term/tmux/read.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"The active selection, process and visible editor must still agree before the detached turn."} -->

#### Scenario: Reject incomplete activity evidence

- **WHEN** the harness runtime or schedule registry is missing or a scheduled action could wake the session
- **THEN** the monitor withholds the optional turn and preserves the ordinary session state and schedule privacy

[Source](../../../internal/worker/store/harness_state.go) · [TestUsageMonitorSchedulesDoNotChangeOrdinaryState](../../../internal/worker/store/harness_state_test.go)

<!-- transition {"id":"subscription-monitors.scheduled","from":"monitor.checking","to":"monitor.marked","actor":"worker","event":"check-activity","outcome":"defer","expect":{"ordinaryStateUnchanged":true,"scheduleBlocksInput":true},"source":["code:internal/worker/store/harness_state.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/worker/store/harness_state_test.go::TestUsageMonitorSchedulesDoNotChangeOrdinaryState","via":["test"],"logs":[],"paths":["internal/cli/harness_claude.go","internal/worker/agent/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Keep evidence of open work until it is over

- **WHEN** the last report of a conversation named a wake-up still to come or work running in the background, and the events of that day are removed
- **THEN** the Worker keeps that report, and shows the open work to its idle checks, until a later report, another conversation or another process in the pane ends it. An open turn, dialog or planning item is not kept. That the conversation started, and whether it ever had a turn, stays known

[Source](../../../internal/worker/store/harness_state.go) · [TestHarnessOpenWorkOutlivesTheJournal](../../../internal/worker/store/harness_state_test.go)

<!-- transition {"id":"subscription-monitors.open-work-kept","from":"monitor.checking","to":"monitor.checking","actor":"worker","event":"prune-lifecycle-events","outcome":"open-work-kept","expect":{"pendingScheduleKept":true,"backgroundWorkKept":true,"resolvedWorkKept":false,"openTurnKept":false},"source":["code:internal/worker/store/harness_state.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/worker/store/harness_state_test.go::TestHarnessOpenWorkOutlivesTheJournal","via":["test"],"logs":[],"paths":["internal/cli/harness_claude.go"],"noLog":"The fixture reads the projected state and the journal rows.","stay":"The next check reads the same evidence until a later report resolves it."} -->

#### Scenario: Accept a silent but corroborated session

- **WHEN** an idle session’s last complete hook and status line have aged past the quota freshness window
- **THEN** the Worker can corroborate them for at most an hour, subject to all fresh process, login, editor and policy checks

[Source](../../../internal/worker/store/harness_state.go) · [TestUsageMonitorCanCorroborateAnIdleSessionAfterQuotaAgesOut](../../../internal/worker/store/harness_state_test.go)

<!-- transition {"id":"subscription-monitors.corroborate","from":"monitor.checking","to":"monitor.checking","actor":"worker","event":"check-history","outcome":"corroborated","expect":{"usableAtTwentyMinutes":true,"expiredAfterOneHour":true},"source":["code:internal/worker/store/harness_state.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/worker/store/harness_state_test.go::TestUsageMonitorCanCorroborateAnIdleSessionAfterQuotaAgesOut","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"A fresh login check and empty editor are still required."} -->

#### Scenario: Preserve the local receipt

- **WHEN** the identical fixed monitor request is presented again with the same request ID during the receipt lifetime
- **THEN** the Worker returns the recorded outcome without another detached user frame

[Source](../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.delivered","from":"monitor.dispatched","to":"monitor.submitted","actor":"hub","event":"settle","outcome":"delivered","expect":{"outcome":"delivered","submissionsAfterReplay":1},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test","worker","api"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/worker/agent/exec_write.go","internal/worker/agent/usage_monitor_claude_linux.go"]} -->

#### Scenario: Confirm a matching idle profile

- **WHEN** the selected Worker confirms an eligible Claude subscription on the same live profile
- **THEN** the Hub may evaluate freshness and account pacing without treating the check as a write grant

[Source](../../../internal/worker/agent/usage_monitor.go) · [TestLinuxUsageMonitorStaleClaude](../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.profile","from":"monitor.checking","to":"monitor.eligible","actor":"hub","event":"inspect","outcome":"eligible","expect":{"verified":true,"harness":"claude","inputNotYetSent":true},"source":["code:internal/worker/agent/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage.go","internal/worker/agentdetect/detect.go","internal/worker/agent/usage_monitor_linux.go","internal/worker/store/harness_state.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Stay passive on a legacy terminal

- **WHEN** the Linux Worker runs on tmux 3.0a where some control clients are missing from the attachment count
- **THEN** the Worker can check the selected profile but returns terminal_upgrade for a model turn because idle state cannot be proved

[Source](../../../internal/worker/term/tmux/monitor_linux.go) · [TestLinuxUsageMonitorStaleClaude](../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.legacy-terminal","from":"monitor.checking","to":"monitor.marked","actor":"worker","event":"check-terminal","outcome":"passive","expect":{"status":"terminal_upgrade","inputBytes":0,"attempts":0},"source":["code:internal/worker/term/tmux/monitor_linux.go","op:worker_usage","feature:usage.monitor.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","guard":"tmux 3.0a"} -->

#### Scenario: Check verified account evidence separately from session metadata

- **WHEN** a Worker combines a monitor status with a regular report or reports an inconsistent account verification
- **THEN** the Hub treats the response as unavailable and withholds authority for the optional turn

[Source](../../../internal/ops/usage.go) · [TestUsageMonitorReportIsClosed](../../../internal/ops/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.malformed-observation","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"inspect","outcome":"invalid","expect":{"resultValid":false,"reserved":false},"source":["code:internal/ops/usage.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/ops/usage_monitor_test.go::TestUsageMonitorReportIsClosed","via":["test"],"logs":[],"paths":["internal/hub/server/usage_monitor.go","internal/ops/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Pin the fixed message and negotiated feature

- **WHEN** a monitor write changes text or target, carries force or shell options, or omits the agent-only submit restriction
- **THEN** the typed arguments fail validation and the private fields remain unavailable to ordinary callers

[Source](../../../internal/ops/worker_ops.go) · [TestUsageMonitorStrictShapeAndFeature](../../../internal/ops/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.fixed","from":"monitor.reserved","to":"monitor.marked","actor":"hub","event":"admit","outcome":"wrong-shape","expect":{"valid":false,"selectorPublic":false},"source":["code:internal/ops/worker_ops.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/ops/usage_monitor_test.go::TestUsageMonitorStrictShapeAndFeature","via":["test"],"logs":[],"paths":["internal/ops/usage_monitor.go","internal/ops/features.go","internal/hub/workers/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Retry a transient pre-paste guard

- **WHEN** the deadline expires or the editor changes before the detached user frame without establishing that the session or login was replaced
- **THEN** the Worker withholds the turn and allows a later fresh eligibility check

[Source](../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.transient","from":"monitor.dispatched","to":"monitor.marked","actor":"hub","event":"settle","outcome":"defer","expect":{"forced":false,"submittedCount":0,"retryable":true},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/hub/store/usage_monitor_prompt.go","internal/worker/agent/usage_monitor_claude_linux.go"],"guard":"temporary pane or deadline failure before the detached user frame"} -->

#### Scenario: Deliver the fixed quota refresh through a live private monitor

- **WHEN** the current owner has explicitly selected private monitoring and the approved Linux Worker verifies the live connection, access map, matching request, subscription and idle Claude pane
- **THEN** the Worker can submit the fixed message through the isolated CLI for the verified subscription. Ordinary console access remains subject to sharing

[Source](../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-selected","from":"monitor.dispatched","to":"monitor.waiting","actor":"worker","event":"apply-private-monitor-prompt","outcome":"fixed-prompt","expect":{"fixedPromptOnly":true,"ordinaryConsoleGranted":false,"sessionChoiceVerified":true,"interactiveInputBytes":0},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1","feature:usage.monitor.model.v1"],"paths":["internal/worker/agent/opserver.go","internal/worker/agent/mod_connector.go","internal/worker/term/tmux/monitor_linux.go","internal/proto/features.go","internal/ops/usage_monitor.go","internal/worker/agent/usage_monitor_claude_linux.go"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"requires":["fixed-prompt","refused"],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Refuse private input without current owner and terminal proof

- **WHEN** a direct caller, preview-only Worker, changed subscription or occupied editor attempts or receives the private refresh
- **THEN** the Worker withholds the isolated turn, keeps console access closed and preserves the existing draft

[Source](../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-refused","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"apply-private-monitor-prompt","outcome":"refused","expect":{"draftPreserved":true,"indirectCallerAuthorized":false,"wrongAccountAccepted":false,"ordinaryConsoleGranted":false},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1","feature:usage.monitor.model.v1"],"paths":["internal/worker/agent/opserver.go","internal/worker/term/tmux/monitor_linux.go","internal/ops/worker_ops.go"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Keep the partial result when the private stream ends after paste

- **WHEN** the live private operation stream ends during preflight before the detached user frame
- **THEN** the Worker cancels the attempt, retains a failed_not_sent receipt and preserves the private editor

[Source](../../../internal/worker/agent/opserver.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-stream-reset","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"fence-private-monitor-submit","outcome":"stream-ended","expect":{"outcome":"failed_not_sent","submittedCount":0,"interactiveInputBytes":0},"source":["code:internal/worker/agent/opserver.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1","feature:usage.monitor.model.v1"],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/agent/exec_write.go","internal/worker/term/tmux/monitor_linux.go","internal/worker/agent/usage_monitor_claude_linux.go"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"requires":["stream-ended","paused"],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Honor a Worker pause before submission

- **WHEN** work pauses during the private preflight, its last check included, before the detached user frame
- **THEN** the Worker withholds the turn, retains a failed_not_sent receipt and preserves the private editor

[Source](../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-pause-after-paste","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"fence-private-monitor-submit","outcome":"paused","expect":{"outcome":"failed_not_sent","submittedCount":0,"interactiveInputBytes":0},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1","feature:usage.monitor.model.v1"],"paths":["internal/worker/agent/mod_opserver.go","internal/worker/agent/opserver.go","internal/worker/agent/pause_work.go","internal/worker/term/tmux/monitor_linux.go","internal/worker/agent/usage_monitor_claude_linux.go"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Require the private refresh capability on the guarded protocol

- **WHEN** a monitored status or write request specifies private Claude refresh
- **THEN** the operation requires the private-prompt capability, limits the prompt to the fixed text and refuses unrelated harnesses and combined maintenance

[Source](../../../internal/ops/features.go) · [TestPrivateMonitorScope](../../../internal/ops/usage_monitor_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-feature","from":"monitor.checking","to":"monitor.checking","actor":"worker","event":"validate-private-monitor-shape","outcome":"feature-required","expect":{"negotiatedFeatureRequired":true,"arbitraryTextAccepted":false,"maintenanceAllowsPrivatePrompt":false},"source":["code:internal/ops/features.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1"],"paths":["internal/ops/usage_monitor.go","internal/ops/worker_ops.go","internal/ops/usage_maintenance.go","internal/proto/features.go"],"test":"internal/ops/usage_monitor_test.go::TestPrivateMonitorScope","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Use a current native Claude quota reading

- **WHEN** the verified selected profile supplies a usable native quota window
- **THEN** the Worker reports monitor_native with no detached user frame. The native account reader handles measurement separately

[Source](../../../internal/worker/agent/usage_monitor_claude_linux.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-claude-native-first","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"read-detached-quota","outcome":"native","expect":{"outcome":"failed_not_sent","reason":"monitor_native","submittedCount":0},"source":["code:internal/worker/agent/usage_monitor_claude_linux.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly.","requires":["native","unavailable","unmeasured"]} -->

#### Scenario: Withhold inference when native quota evidence is unreadable

- **WHEN** the rate-limit report is missing or malformed, unreadable or unfamiliar windows leave no usable native reading, or any member holds a used percentage above zero that nothing shows to be over
- **THEN** the Worker reports monitor_unavailable without treating the malformed report as permission to spend

[Source](../../../internal/worker/agent/usage_monitor_claude_linux.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-claude-unreadable-quota","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"read-detached-quota","outcome":"unavailable","expect":{"outcome":"failed_not_sent","reason":"monitor_unavailable","submittedCount":0},"source":["code:internal/worker/agent/usage_monitor_claude_linux.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly."} -->

#### Scenario: Continue preflight only for a recognized absence of current quota

- **WHEN** the matching native response explicitly has no limits, or its recognized windows are absent or have valid elapsed reset times
- **THEN** the Worker can continue the isolated model checks under the existing reservation

[Source](../../../internal/worker/agent/usage_monitor_claude_linux.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-claude-no-current-window","from":"monitor.dispatched","to":"monitor.dispatched","actor":"worker","event":"read-detached-quota","outcome":"unmeasured","expect":{"recognizedExpiredWindowsAllowPreflight":true,"recognizedMissingWindowsAllowPreflight":true},"source":["code:internal/worker/agent/usage_monitor_claude_linux.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly.","stay":"The current model, account and authority checks still decide whether the one turn can proceed."} -->

#### Scenario: Confirm the exact model and isolated CLI envelope before the fixed turn

- **WHEN** an otherwise eligible Claude fallback reaches the current installed CLI and its local control responses prove the selected first-party subscription and restricted process settings
- **THEN** the Worker can send one fixed user frame on claude-haiku-5-5 at low effort with a 16-token requested output limit, leaving the interactive pane and its model untouched

[Source](../../../internal/worker/agent/usage_monitor_claude_linux.go) · [TestLinuxUsageMonitorStaleClaude](../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-claude-verified-model","from":"monitor.dispatched","to":"monitor.submitted","actor":"worker","event":"verify-detached-model","outcome":"verified","expect":{"model":"claude-haiku-5-5","outputTokenLimit":16,"effort":"low","submittedCount":1,"interactiveInputBytes":0,"interactiveModelChanged":false},"source":["code:internal/worker/agent/usage_monitor_claude_linux.go","op:send_text","feature:usage.monitor.model.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly.","requires":["verified","model-unavailable"]} -->

#### Scenario: Refuse a fallback when the harness cannot prove the model or isolation

- **WHEN** the current CLI, account or local control evidence cannot prove the supported model and isolation, including an alternate active model, missing capability, loaded extension or managed plan
- **THEN** the Worker reports monitor_model_unavailable and submits no user frame. Native quota checks remain available

[Source](../../../internal/worker/agent/usage_monitor_claude_linux.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-claude-model-unavailable","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"verify-detached-model","outcome":"model-unavailable","expect":{"outcome":"failed_not_sent","reason":"monitor_model_unavailable","submittedCount":0},"source":["code:internal/worker/agent/usage_monitor_claude_linux.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly."} -->

#### Scenario: Recheck the installed launcher and exact profile before the user frame

- **WHEN** the launcher changes during preflight or a new login reports a different account
- **THEN** the Worker withholds the frame. A later authorized check must verify the installed launcher and selected subscription again

[Source](../../../internal/worker/agent/usage_monitor_claude_linux.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-claude-replacement-fence","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"revalidate-detached-target","outcome":"changed","expect":{"submittedCount":0,"replacementLauncherAccepted":false,"differentAccountAccepted":false},"source":["code:internal/worker/agent/usage_monitor_claude_linux.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/agent/usage_maintenance_install_linux.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly."} -->

#### Scenario: Retain an uncertain receipt after an attempted isolated submission

- **WHEN** the Worker may have sent the one detached user frame but the CLI cannot confirm its completion or model
- **THEN** the Worker records unknown and leaves the terminal untouched. The request ID cannot start another turn during the receipt lifetime

[Source](../../../internal/worker/agent/usage_monitor_claude_linux.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-claude-turn-unconfirmed","from":"monitor.dispatched","to":"monitor.waiting","actor":"worker","event":"confirm-detached-turn","outcome":"unconfirmed","expect":{"outcome":"unknown","interactiveInputBytes":0},"source":["code:internal/worker/agent/usage_monitor_claude_linux.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/agent/exec_write.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly."} -->

#### Scenario: Stop a shared refresh when its stream ends before submission

- **WHEN** the Hub abandons the current shared monitoring stream during preflight
- **THEN** the Worker cancels that attempt before a detached user frame and preserves the shared editor

[Source](../../../internal/worker/agent/opserver.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.shared-monitor-stream-reset","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"fence-shared-monitor-submit","outcome":"stream-ended","expect":{"outcome":"failed_not_sent","submittedCount":0,"interactiveInputBytes":0},"source":["code:internal/worker/agent/opserver.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/agent/usage_monitor_claude_linux.go","internal/worker/agent/exec_write.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly.","requires":["stream-ended","paused"]} -->

#### Scenario: Honor a Worker pause before shared submission

- **WHEN** work pauses during the shared preflight, its last check included, before the detached user frame
- **THEN** the Worker withholds the turn under the changed local authority and leaves the interactive editor intact

[Source](../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.shared-monitor-pause","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"fence-shared-monitor-submit","outcome":"paused","expect":{"outcome":"failed_not_sent","submittedCount":0,"interactiveInputBytes":0},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/opserver.go","internal/worker/agent/usage_monitor_claude_linux.go","internal/worker/agent/pause_work.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly."} -->

#### Scenario: Read a nominated Codex subscription without a model turn

- **WHEN** a selected Codex account supports its native quota exchange
- **THEN** the Worker uses only initialization, account status and rate-limit reads and never starts a model turn

[Source](../../../internal/worker/agent/usage_accounts.go) · [TestLinuxUsageMonitorPrivateOwner](../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-codex-native-only","from":"monitor.checking","to":"monitor.marked","actor":"worker","event":"read-codex-monitor-quota","outcome":"native","expect":{"modelTurns":0,"nativeQuotaMeasured":true,"interactiveInputBytes":0},"source":["code:internal/worker/agent/usage_accounts.go","op:worker_usage","feature:usage.monitor.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorPrivateOwner","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_monitor_linux.go","internal/worker/agent/codex_monitor_linux.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly."} -->

### Requirement: Constrain maintenance to the selected local harness and work boundary

The Worker MUST recheck the selected enrollment, process, account and safe pane state before a maintenance effect. Installation SHALL use a verified supported user-local distribution. A reported restart MUST verify the actual process, conversation or reader, and running release. Incomplete evidence SHALL preserve existing work or record uncertainty.

#### Scenario: Resume only a verified native Claude conversation

- **WHEN** the current native Linux Claude installation, live account, idle editor and same-conversation restart offer are verified
- **THEN** the Worker installs and verifies the supported release, uses the native restart path and reports a confirmed running release and matching binding

[Source](../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"maintain-native-claude","outcome":"resumed","expect":{"runningReleaseConfirmed":true,"matchingConversation":true,"repeatEffect":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","migration:worker/0021_usage_maintenance"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/store/usage_maintenance.go","internal/worker/term/tmux/monitor_linux.go","internal/ops/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Keep an unsafe or busy Claude pane intact

- **WHEN** the terminal has a draft, acquires an attachment, lacks a safe restart offer, or an installation mutation would affect a shared or restricted installation
- **THEN** the Worker reports installed, busy or unsupported as appropriate and withholds unsafe restart input

[Source](../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude-defer","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-native-claude","outcome":"deferred","expect":{"attachedRestartSent":false,"draftPreserved":true,"sharedInstallChanged":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/term/tmux/monitor_linux.go","internal/worker/store/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Honor a process or administrator policy restricting updates

- **WHEN** the active harness disables updates, is under managed settings, or uses an established proxy policy outside the supported installation path
- **THEN** the Worker returns unsupported without overriding the local policy or starting an installer

[Source](../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-local-policy","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-native-claude","outcome":"local-policy-refused","expect":{"disabledUpdateHonored":true,"proxyPolicyHonored":true,"unsupportedInstallerStarted":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Reject a replacement conversation or account and preserve uncertainty

- **WHEN** the original receipt is missing, the running version cannot be confirmed, or the account or conversation has changed
- **THEN** the Worker withholds a verified handoff and does not issue another potentially completed update or restart

[Source](../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude-proof","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-native-claude","outcome":"unconfirmed","expect":{"wrongConversationPromoted":false,"replacementAccountAccepted":false,"uncertainRestartRepeated":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","migration:worker/0021_usage_maintenance"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/store/usage_maintenance.go","internal/ops/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep the running release when the offered channel has no upgrade

- **WHEN** the remote vendor channel resolves to the same or an older stable release
- **THEN** the Worker reports current and leaves the installed and running releases alone

[Source](../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-no-downgrade","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-native-claude","outcome":"current","expect":{"downgradeInstalled":false,"sameVersionReinstalled":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/store/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep an ordinary Codex conversation running

- **WHEN** the selected ordinary Codex conversation uses a supported user-local package with a newer version but has no verified dedicated reader handoff
- **THEN** the Worker can stage the package and report installed, while its ordinary conversation and existing process binding remain in place

[Source](../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestUsageMaintenanceCodexPackagesStayOnTheirRunningThread](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-codex-installed","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-ordinary-codex","outcome":"installed-only","expect":{"packageInstalled":true,"originalThreadActive":true,"unverifiedBindingCommitted":false},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceCodexPackagesStayOnTheirRunningThread","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/store/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep one durable maintenance effect across restart and ownership changes

- **WHEN** overlapping attempts present one prior Worker receipt, or the enrollment that owned it is withdrawn
- **THEN** one valid receipt transition wins and the old owner cannot recreate or reuse a receipt after transfer. A Worker of the previous release can go on from every receipt, evidence it does not know is kept apart

[Source](../../../internal/worker/store/usage_maintenance.go) · [TestUsageMaintenanceReceiptSurvivesRestartAndFencesConcurrentChanges](../../../internal/worker/store/usage_maintenance_test.go)

<!-- transition {"id":"worker-session-operations.maintain-worker-receipt","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"advance-maintenance-receipt","outcome":"one-current-transition","expect":{"receiptRecovered":true,"concurrentTransitions":1,"transferredGrantCanWrite":false},"source":["code:internal/worker/store/usage_maintenance.go","scheduler:usage_maintenance","migration:worker/0021_usage_maintenance"],"test":"internal/worker/store/usage_maintenance_test.go::TestUsageMaintenanceReceiptSurvivesRestartAndFencesConcurrentChanges","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Maintain a selected unshared harness through its own authorization

- **WHEN** an independent maintenance selection reaches the approved owner's connection with a current access map, matching enrollment, exact session and verified subscription
- **THEN** the Worker can perform the supported maintenance without granting console access or authorizing other sessions

[Source](../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-maintenance-owner","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"apply-private-maintenance","outcome":"selected","expect":{"ordinaryConsoleWriteAllowed":false,"independentMaintenanceVerified":true},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/opserver.go","internal/worker/store/usage_maintenance.go","internal/ops/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test"],"logs":[],"requires":["selected","forbidden","map-required"],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Refuse indirect and unverified maintenance authority

- **WHEN** the caller lacks the current owner's approved enrollment, attempts through an indirect principal or cannot prove current private maintenance authority
- **THEN** the Worker refuses the effect without opening the console

[Source](../../../internal/worker/agent/opserver.go) · [TestUsageMaintenanceWireRefusesIndirectCallers](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-maintenance-refused","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"apply-private-maintenance","outcome":"forbidden","expect":{"indirectAuthorized":false,"ordinaryConsoleGranted":false},"source":["code:internal/worker/agent/opserver.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceWireRefusesIndirectCallers","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Keep maintenance of an unshared session behind the current access map

- **WHEN** the authenticated owner reaches an unshared Linux session on a connection without access-map enforcement
- **THEN** the Worker refuses maintenance and preserves the existing private console state

[Source](../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-maintenance-requires-map","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"apply-private-maintenance","outcome":"map-required","expect":{"legacyUnsharedMaintenanceAllowed":false,"ordinaryConsoleGranted":false,"installationMutation":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/opserver.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Verify a native Claude foreground job below its waiting shell

- **WHEN** a supported native Claude child owns the pane foreground and uses only verified launch options while its shell waits
- **THEN** the Worker confirms the observed role, launch settings and exact conversation throughout the restart, and withholds input if the pane returns to the shell

[Source](../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude-waiting-shell","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"maintain-native-claude-foreground","outcome":"verified-child","expect":{"nativeChildRequired":true,"waitingShellReceivesInput":false,"launchPolicyPreserved":true,"matchingConversation":true},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/term/tmux/monitor_linux.go","internal/worker/agentdetect/procsource.go","internal/worker/agent/testdata/usage-maintenance/main.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Adopt an already verified release without touching a sibling

- **WHEN** a private native Claude job offers a restart and an independently verified newer release is already installed while a sibling uses the installation
- **THEN** only the selected job adopts the new version, the sibling remains on its old release and no installation mutation is made

[Source](../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude-already-installed","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"maintain-native-claude-foreground","outcome":"already-installed","expect":{"siblingVersionPreserved":true,"packageMutation":false,"selectedVersionVerified":true},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/term/tmux/monitor_linux.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Withhold handoff across an unverified launcher or changed runtime policy

- **WHEN** the selected program lacks current foreground job control, uses an unsupported launch option or copied launcher, or resumes with a different validated model, effort or conversation
- **THEN** the Worker withholds unsafe input or reports an uncertain handoff after possible commitment

[Source](../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude-unsupported-launcher","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-native-claude-foreground","outcome":"unverified","expect":{"unknownLauncherExecuted":false,"changedPolicyConfirmed":false,"wrongConversationConfirmed":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/store/usage_maintenance.go","internal/worker/agent/usage_maintenance_linux_test.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

### Requirement: Maintain a dedicated Codex reader through its local foreground lease

The Linux Worker SHALL bind a dedicated Codex account reader to a verified same-user foreground caller, pane, profile and enrollment. It MUST restrict the owned child to a private metadata exchange and verify a compatible replacement before reporting a restart. Ending the lease SHALL release the selected foreground session.

#### Scenario: Open one local account reader from a verified foreground pane

- **WHEN** the operator starts worker codex-monitor in an eligible enrolled Linux tmux pane
- **THEN** the Worker holds a private foreground lease on that exact profile and reports its native subscription metadata through the approved usage channel

[Source](../../../internal/worker/agent/codex_monitor_linux.go) · [TestDedicatedCodexMonitorLease](../../../internal/worker/agent/codex_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.dedicated-codex-lease","from":"worker.ready","to":"worker.ready","actor":"worker","event":"open-dedicated-reader","outcome":"verified-lease","expect":{"profileVerified":true,"leaseForeground":true,"profilePathDisclosed":false},"source":["code:internal/worker/agent/codex_monitor_linux.go","cli:worker codex-monitor","local:worker_codex_monitor","op:worker_usage"],"test":"internal/worker/agent/codex_monitor_linux_test.go::TestDedicatedCodexMonitorLease","via":["test","worker"],"logs":[],"paths":["internal/cli/worker_codex_monitor_linux.go","internal/worker/agent/mod_localapi.go","internal/worker/agent/usage.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Read a detached Codex account through bounded private standard streams

- **WHEN** the dedicated reader is active and the Worker requests an approved subscription measurement
- **THEN** the child can perform the allowed metadata RPCs without initiating an interactive thread or exposing a control endpoint

[Source](../../../internal/worker/agent/codex_monitor_linux.go) · [TestDedicatedCodexMonitorLease](../../../internal/worker/agent/codex_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.dedicated-codex-metadata","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"read-dedicated-account","outcome":"metadata-only","expect":{"onlyApprovedRPCs":true,"matchingAccountRead":true},"source":["code:internal/worker/agent/codex_monitor_linux.go","cli:worker codex-monitor","local:worker_codex_monitor","op:worker_usage"],"test":"internal/worker/agent/codex_monitor_linux_test.go::TestDedicatedCodexMonitorLease","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Replace only the selected dedicated reader

- **WHEN** an opted-in dedicated monitor is detached and a compatible newer reader passes the stdio, remote-control and account checks
- **THEN** the Worker gracefully stops only its child and verifies the new release and matching subscription, keeping the foreground pane and its selection

[Source](../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestDedicatedCodexMonitorLease](../../../internal/worker/agent/codex_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.dedicated-codex-resume","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"replace-dedicated-reader","outcome":"new-reader-verified","expect":{"childPIDChanged":true,"expectedRunningRelease":true,"originalBindingPreserved":true,"renominationRequired":false},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","cli:worker codex-monitor","local:worker_codex_monitor"],"test":"internal/worker/agent/codex_monitor_linux_test.go::TestDedicatedCodexMonitorLease","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/codex_monitor_linux.go","internal/worker/store/usage_maintenance.go","internal/ops/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Leave a dedicated reader intact when preflight cannot prove safety

- **WHEN** an attached pane, withdrawn grant, unsuitable replacement or inconsistent account makes the handoff unsafe
- **THEN** the Worker withholds the effect or reports uncertainty without claiming an unverified restart

[Source](../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestDedicatedCodexMonitorLease](../../../internal/worker/agent/codex_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.dedicated-codex-refusal","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"replace-dedicated-reader","outcome":"handoff-refused","expect":{"attachedRestartDelivered":false,"withdrawnGrantStartsChild":false,"unsafePreflightDisturbsReader":false,"wrongAccountVerified":false},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","cli:worker codex-monitor","local:worker_codex_monitor"],"test":"internal/worker/agent/codex_monitor_linux_test.go::TestDedicatedCodexMonitorLease","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/codex_monitor_linux.go","internal/worker/store/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Finish only a committed dedicated reader handoff under the local lease

- **WHEN** the old dedicated reader has started graceful shutdown after final admission and the Hub caller is lost
- **THEN** the Worker finishes the already verified account-bound replacement under the current foreground lease. A replacement that misses an answer keeps the lease, whose heartbeat starts the reader again for a later attempt to confirm; a replacement of another account returns the foreground to the shell. It performs no second installation and does not report an unverified resume

[Source](../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestDedicatedCodexMonitorLease](../../../internal/worker/agent/codex_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.dedicated-committed-handoff","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"replace-dedicated-reader","outcome":"committed-local-handoff","expect":{"localLeaseCompletesReplacement":true,"packageInstallations":1,"missedAnswerKeepsLease":true,"otherAccountReleasesShell":true},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance","local:worker_codex_monitor","cli:worker codex-monitor","migration:worker/0021_usage_maintenance"],"test":"internal/worker/agent/codex_monitor_linux_test.go::TestDedicatedCodexMonitorLease","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/codex_monitor_linux.go","internal/worker/store/usage_maintenance.go","internal/hub/server/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Release the local foreground lease on cancellation

- **WHEN** the operator presses Ctrl-C on the dedicated monitor command
- **THEN** the Worker closes its private reader and leaves the original shell available for ordinary interactive use

[Source](../../../internal/cli/worker_codex_monitor_linux.go) · [TestDedicatedCodexMonitorLease](../../../internal/worker/agent/codex_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.dedicated-codex-close","from":"worker.ready","to":"worker.ready","actor":"operator","event":"close-dedicated-reader","outcome":"shell-restored","expect":{"originalShellAvailable":true,"leaseReleased":true},"source":["code:internal/cli/worker_codex_monitor_linux.go","cli:worker codex-monitor","local:worker_codex_monitor"],"test":"internal/worker/agent/codex_monitor_linux_test.go::TestDedicatedCodexMonitorLease","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/codex_monitor_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

### Requirement: Maintain a supported signed standalone Codex installation

On Linux amd64 and arm64 the Worker MAY maintain a supported user-owned standalone Codex installation for the exact isolated profile. It MUST verify the exact signed vendor release and authenticated transparency evidence before staging. It SHALL preserve earlier releases, coordinate with the vendor installer and fence the selector change with current authorization and a durable receipt.

#### Scenario: Install a verified standalone package without restarting the ordinary conversation

- **WHEN** a current selected Codex subscription uses a supported tracked layout without a conflicting installer or consumer and the vendor offers a newer verified release
- **THEN** the Worker installs and selects the verified package while the existing interactive process, account and binding continue unchanged

[Source](../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestUsageMaintenanceStandaloneCodexPreservesRunningProfile](../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-standalone-codex","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"stage-codex-standalone","outcome":"installed-only","expect":{"previousReleasePreserved":true,"ordinaryProcessPreserved":true,"packageSelectorAdvanced":true,"bindingChanged":false},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/store/usage_maintenance.go","internal/version/codex_verify_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceStandaloneCodexPreservesRunningProfile","via":["test"],"logs":[],"requires":["installed-only","wrong-layout","local-policy-refused"],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Honor the pinned release and competing vendor installer

- **WHEN** the selected standalone installation is pinned or its vendor installation lock is held
- **THEN** the Worker withholds the update without downloading a package or changing the selector

[Source](../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestUsageMaintenanceStandaloneCodexPreservesRunningProfile](../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-standalone-codex-local-policy","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"stage-codex-standalone","outcome":"local-policy-refused","expect":{"pinnedReleasePreserved":true,"competingInstallerHonored":true,"downloads":0},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceStandaloneCodexPreservesRunningProfile","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Refuse an archive outside the supported installation layout

- **WHEN** a candidate archive contains a path outside the allowed package entries, a link or a special file
- **THEN** the Worker rejects the archive before changing the current selector

[Source](../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestCodexStandaloneArchiveRefusesUnownedEntries](../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-standalone-codex-archive-refused","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"stage-codex-standalone","outcome":"wrong-layout","expect":{"selectorChanged":false,"externalPathWritten":false,"linkAccepted":false},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/version/codex_verify_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestCodexStandaloneArchiveRefusesUnownedEntries","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Require the exact signed release and transparency proof

- **WHEN** the Worker checks a standalone release for staging
- **THEN** only the exact signed bytes for the requested tag with an authenticated inclusion proof can serve as release evidence

[Source](../../../internal/version/codex_verify_linux.go) · [TestCodexStandaloneReleaseAuthenticity](../../../internal/version/codex_verify_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-standalone-codex-signature","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-codex-standalone-source","outcome":"verified-exact-release","expect":{"validSignatureAccepted":true,"wrongTagAccepted":false,"changedBytesAccepted":false,"missingProofAccepted":false},"source":["code:internal/version/codex_verify_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_standalone_linux.go"],"test":"internal/version/codex_verify_linux_test.go::TestCodexStandaloneReleaseAuthenticity","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Reconcile a verified selector after a lost checkpoint

- **WHEN** the standalone selector already points to the exact verified candidate and the durable receipt can prove the switched directory
- **THEN** the Worker reconciles the stale tracking marker from that receipt and reports the installation without downloading or installing it again

[Source](../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestUsageMaintenanceStandaloneCodexPreservesRunningProfile](../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-standalone-codex-checkpoint","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"reconcile-codex-standalone","outcome":"checkpoint-recovered","expect":{"committedDirectoryVerified":true,"repeatedDownload":false,"extraSelectorChange":false,"trackingReconciled":true},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceStandaloneCodexPreservesRunningProfile","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Report a newer selection installed by the vendor

- **WHEN** the foreground executable is an older verified version and the same tracked installation already selects a newer verified version without a Worker receipt
- **THEN** the Worker reports the installed version without changing the selection, downloading another package or restarting the active process

[Source](../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestUsageMaintenanceStandaloneCodexObservesVendorUpdate](../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.standalone-vendor-selected","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"observe-vendor-selection","outcome":"vendor-selected","expect":{"selectorUnchanged":true,"existingProcessPreserved":true,"downloads":0},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/store/usage_maintenance.go","internal/version/codex_verify_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceStandaloneCodexObservesVendorUpdate","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Recover a dead Worker lock and retain locks belonging to other installers

- **WHEN** the Worker holds the vendor file lock and encounters a fallback installation lock
- **THEN** it reclaims only its positively identified orphan after verifying the former owner is gone. It preserves live, unmarked and unrelated installer locks

[Source](../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestCodexStandaloneLockRecoversOnlyDeadWorker](../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.standalone-fallback-lock","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"recover-vendor-lock","outcome":"fallback-lock","expect":{"vendorLockPreserved":true,"liveLockPreserved":true,"deadWorkerRecovered":true},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/store/usage_maintenance.go","internal/version/codex_verify_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestCodexStandaloneLockRecoversOnlyDeadWorker","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Keep unsupported startup actions outside the native update check

- **WHEN** the selected standalone client profile configures executable startup actions or an unsupported provider
- **THEN** the Worker declines that configuration without running the configured action or borrowing an unrelated subscription

[Source](../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestCodexStandalonePreferencesRefuseExecutableConfig](../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.standalone-preferences","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"check-startup-preferences","outcome":"preferences","expect":{"unsupportedSettingsAccepted":false},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/store/usage_maintenance.go","internal/version/codex_verify_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestCodexStandalonePreferencesRefuseExecutableConfig","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

### Requirement: Resume only a verified standalone dedicated Codex reader

The Worker MAY replace its own standalone Codex reader under its existing local foreground lease. It MUST verify the replacement release, account and private runtime capability before reporting resume. The ordinary interactive Codex process SHALL remain available to its owner.

#### Scenario: Resume only the Worker-owned standalone reader

- **WHEN** an isolated tracked standalone installation supplies a verified replacement binary that passes the dedicated reader preflight
- **THEN** the Worker closes the previously selected reader and confirms the replacement for the same account through the local lease

[Source](../../../internal/worker/agent/codex_monitor_linux.go) · [TestDedicatedCodexMonitorLease](../../../internal/worker/agent/codex_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.dedicated-standalone-codex-resume","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"maintain-codex-standalone-reader","outcome":"resumed","expect":{"sameAccountConfirmed":true,"dedicatedLeaseRequired":true,"interactiveConversationRestarted":false},"source":["code:internal/worker/agent/codex_monitor_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_standalone_linux.go","internal/version/codex_verify_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/codex_monitor_linux_test.go::TestDedicatedCodexMonitorLease","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly."} -->

### Requirement: Maintain a shared release without disrupting other panes

An authorized update SHALL preserve previously running native images, companion resources, the other profiles and all drafts. A verified shared launcher MAY advance after a fresh owner and policy check. A staged installation MUST NOT be called a running restart without a proven native handoff.

#### Scenario: Stage shared claude

- **WHEN** two isolated sessions share an approved Claude release
- **THEN** the selected update can stage and activate one verified image. A matching safe native restart is scoped to the chosen session. A conflicting peer, digest failure or policy change blocks activation

[Source](../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeSharedWorkbenchTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.stage-shared-claude","actor":"worker","event":"stage-shared-claude","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"siblingRestarted":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/agent/usage_maintenance_linux_test.go","internal/worker/agent/testdata/usage-maintenance/main.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeSharedWorkbenchTmux","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->

#### Scenario: Stage shared codex

- **WHEN** two isolated ordinary sessions use one signed standalone Codex distribution
- **THEN** only the verified package is promoted. Both foreground programs and old resources remain usable. The second session can recognize the new installation without reinstalling it or starting a model turn

[Source](../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestUsageMaintenanceSharedStandaloneCodexPreservesBothPanes](../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.stage-shared-codex","actor":"worker","event":"stage-shared-codex","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"siblingRestarted":false,"modelTurns":0},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/agent/testdata/usage-maintenance/main.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceSharedStandaloneCodexPreservesBothPanes","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->

#### Scenario: Resume verified download

- **WHEN** a transfer stops before receiving the declared asset size
- **THEN** the Worker may retain one bounded non-executable partial file for this installation and digest. A later authorized attempt validates the response range and entire file before activation. A mismatch or cancellation cannot publish a partial image

[Source](../../../internal/worker/agent/usage_maintenance_download_linux.go) · [TestMaintenanceResumesOnlyVerifiedBytes](../../../internal/worker/agent/usage_maintenance_download_linux_test.go)

<!-- transition {"id":"worker-session-operations.resume-verified-download","actor":"worker","event":"resume-verified-download","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"executablePartial":false},"source":["code:internal/worker/agent/usage_maintenance_download_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/agent/usage_maintenance_standalone_linux.go"],"test":"internal/worker/agent/usage_maintenance_download_linux_test.go::TestMaintenanceResumesOnlyVerifiedBytes","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->

### Requirement: Clear only a verified idle managed conversation

A Linux Worker SHALL accept a scheduled clear only from the owner's authenticated scheduler link and type only the fixed Claude Code `/clear`. It MUST first prove the nominated pane, process and login, input permission, 10 idle minutes and no pending work in one lifecycle snapshot, no attached client and an empty editor, again after its receipt. It MUST confirm a start reported as the clear in the same process or report a closed reason.

#### Scenario: Clear an idle conversation once

- **WHEN** a due clear reaches the managed Claude session, which has been idle for the minimum time with an empty editor, also one that shows only Claude Code's own dimmed suggestion
- **THEN** the Worker types `/clear` once in the same tmux command queue as the final check of the editor and the session name (behind a suggestion it types the command first and sends Enter only when the editor shows exactly that command), confirms the conversation start that the harness reports as its clear in the same process, keeps a local record and answers a repeated attempt from that record

[Source](../../../internal/worker/agent/usage_context_clear_linux.go) · [TestUsageContextClearClaudeTmux](../../../internal/worker/agent/usage_context_clear_linux_test.go)

<!-- transition {"id":"worker-session-operations.context-clear","from":"context.claimed","to":"context.claimed","actor":"worker","event":"clear-context","outcome":"cleared","expect":{"clearCommands":1,"newConversationConfirmed":true,"repeatTyped":false},"source":["code:internal/worker/agent/usage_context_clear_linux.go","scheduler:usage_context_clear","feature:usage.context_clear.v1"],"test":"internal/worker/agent/usage_context_clear_linux_test.go::TestUsageContextClearClaudeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/worker/store/harness_state.go","internal/worker/store/usage_maintenance.go","internal/worker/agent/testdata/usage-maintenance/main.go"],"requires":["cleared","refused","uncertain"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"The Hub records the outcome of the attempt."} -->

#### Scenario: Refuse a busy, private or different session without typing

- **WHEN** the editor has a draft, also one a person made of the suggestion right before the keys, a turn is running or begins while the receipt is written, a wakeup is pending, a client is attached, the session is unshared, preview-only or renamed to an unshared name before the keys, the profile is signed out or reports another login, or the request names another session or binding
- **THEN** the Worker submits nothing, leaves the draft as it was and answers busy, not shared, signed out or changed. A share change or hook event that arrives during the final checks waits for the store's write lock and lands after the keys

[Source](../../../internal/worker/agent/usage_context_clear_linux.go) · [TestUsageContextClearClaudeTmux](../../../internal/worker/agent/usage_context_clear_linux_test.go)

<!-- transition {"id":"worker-session-operations.context-refuse","from":"context.claimed","to":"context.claimed","actor":"worker","event":"clear-context","outcome":"refused","expect":{"clearCommands":0,"draftPreserved":true,"privateSessionTyped":false},"source":["code:internal/worker/agent/usage_context_clear_linux.go","scheduler:usage_context_clear"],"test":"internal/worker/agent/usage_context_clear_linux_test.go::TestUsageContextClearClaudeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/agent/usage_monitor_linux.go","internal/worker/agent/exec_write.go"],"requires":["cleared","refused","uncertain"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"A later due attempt checks the session again."} -->

#### Scenario: Leave a new or recently active conversation alone

- **WHEN** the conversation has had no turn since it started, its last lifecycle event is younger than the idle minimum, or its transcript cannot be read, or is missing without evidence that the conversation was never used
- **THEN** the Worker answers fresh, recent or that a turn is needed first, without typing

[Source](../../../internal/worker/agent/usage_context_clear_linux.go) · [TestUsageContextClearClaudeTmux](../../../internal/worker/agent/usage_context_clear_linux_test.go)

<!-- transition {"id":"worker-session-operations.context-skip","from":"context.claimed","to":"context.claimed","actor":"worker","event":"inspect-context","outcome":"skipped","expect":{"clearCommands":0,"idleMinimumSeconds":600},"source":["code:internal/worker/agent/usage_context_clear_linux.go","scheduler:usage_context_clear"],"test":"internal/worker/agent/usage_context_clear_linux_test.go::TestUsageContextClearClaudeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/store/harness_state.go"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"A later due attempt checks the session again."} -->

#### Scenario: Report an unconfirmed clear as uncertain

- **WHEN** the command was typed but no conversation start that the harness reports as its clear follows in the same process generation in time, for example only a launch or resume
- **THEN** the Worker answers uncertain and a repeated attempt types nothing

[Source](../../../internal/worker/agent/usage_context_clear_linux.go) · [TestUsageContextClearClaudeTmux](../../../internal/worker/agent/usage_context_clear_linux_test.go)

<!-- transition {"id":"worker-session-operations.context-unconfirmed","from":"context.claimed","to":"context.claimed","actor":"worker","event":"clear-context","outcome":"uncertain","expect":{"status":"uncertain","clearCommands":1,"otherProcessAccepted":false},"source":["code:internal/worker/agent/usage_context_clear_linux.go","scheduler:usage_context_clear"],"test":"internal/worker/agent/usage_context_clear_linux_test.go::TestUsageContextClearClaudeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/store/usage_maintenance.go"],"requires":["cleared","refused","uncertain"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"Only the owner's review on the Hub releases the hold."} -->

#### Scenario: Refuse an indirect caller

- **WHEN** the request arrives without the current enrollment's scheduler link, from another user, an acting administrator, an API key, a source Worker, a pending Worker, with a caller proof or through the local API
- **THEN** the Worker refuses it before the handler runs

[Source](../../../internal/worker/agent/opserver.go) · [TestUsageContextClearWireRefusesIndirectCallers](../../../internal/worker/agent/usage_context_clear_linux_test.go)

<!-- transition {"id":"worker-session-operations.context-indirect","from":"context.claimed","to":"context.claimed","actor":"worker","event":"admit-context-clear","outcome":"forbidden","expect":{"handlerReached":false},"source":["code:internal/worker/agent/opserver.go","scheduler:usage_context_clear"],"test":"internal/worker/agent/usage_context_clear_linux_test.go::TestUsageContextClearWireRefusesIndirectCallers","via":["test"],"logs":[],"paths":["internal/worker/agent/mod_localapi.go","internal/worker/agent/usage_context_clear_linux.go"],"noLog":"The refusal is the error frame observed by the test.","stay":"Only the Hub scheduler on the authenticated link can retry."} -->

#### Scenario: Report Codex as unsupported

- **WHEN** a scheduled clear names a Codex selection
- **THEN** the Worker answers unsupported without inspecting or typing into the session

[Source](../../../internal/worker/agent/usage_context_clear_linux.go) · [TestUsageContextClearRefusesCodex](../../../internal/worker/agent/usage_context_clear_linux_test.go)

<!-- transition {"id":"worker-session-operations.context-codex","from":"context.claimed","to":"context.claimed","actor":"worker","event":"inspect-context-harness","outcome":"unsupported","expect":{"status":"unsupported","clearCommands":0},"source":["code:internal/worker/agent/usage_context_clear_linux.go","scheduler:usage_context_clear"],"test":"internal/worker/agent/usage_context_clear_linux_test.go::TestUsageContextClearRefusesCodex","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_context_clear_other.go"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"The Hub does not schedule a Codex selection."} -->
