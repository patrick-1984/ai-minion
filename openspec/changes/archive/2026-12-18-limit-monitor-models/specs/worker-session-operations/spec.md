## MODIFIED Requirements

### Requirement: Preserve terminal action semantics and definite outcomes

An ordinary terminal send with submit SHALL carry text and the guarded Enter in one requested operation. A busy agent may receive a draft without automatic submission where the adapter can safely type it. Keys SHALL check the current pane and preserve a partial count when a later key fails. A guarded answer SHALL be bound to the exact reviewed dialog.

#### Scenario: Deliver text and guarded Enter to the selected pane

- **WHEN** an authorized terminal submit reaches an idle supported agent process
- **THEN** the Worker pastes the submitted text and then presses Enter within its guarded write

[Source](../../../../../../internal/worker/agent/exec_write.go) · [TestTmuxSendTextSubmitPressesEnter](../../../../../../internal/worker/agent/exec_tmux_unix_test.go)

<!-- transition {"id":"worker-session-operations.submit","from":"worker-session-operations.write-admitted","to":"worker.selected","actor":"worker-executor","event":"deliver","outcome":"submitted","requires":["submitted","draft","partial","unknown","guarded-dialog","stale-dialog"],"expect":{"outcome":"delivered","enterPressed":true},"source":["code:internal/worker/agent/exec_write.go","op:send_text","feature:send_text.submit"],"paths":["internal/worker/term/tmux/write.go"],"test":"internal/worker/agent/exec_tmux_unix_test.go::TestTmuxSendTextSubmitPressesEnter","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Type a busy agent draft without auto-submission

- **WHEN** an authorized busy-agent send requests submit and the host can safely type its text
- **THEN** the text reaches the input line without automatic Enter and the result communicates partial delivery

[Source](../../../../../../internal/worker/agent/exec_write.go) · [TestTmuxSendTextToBusyClaudeIsTypedNotSubmitted](../../../../../../internal/worker/agent/exec_tmux_unix_test.go)

<!-- transition {"id":"worker-session-operations.busy-draft","from":"worker-session-operations.write-admitted","to":"worker.selected","actor":"worker-executor","event":"deliver","outcome":"draft","expect":{"outcome":"partial","reason":"busy","enterPressed":false},"source":["code:internal/worker/agent/exec_write.go","op:send_text"],"paths":["internal/worker/term/tmux/write.go"],"test":"internal/worker/agent/exec_tmux_unix_test.go::TestTmuxSendTextToBusyClaudeIsTypedNotSubmitted","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Keep emitted keys reflected when the pane changes

- **WHEN** the pane changes after some keys of a multi-key operation were sent
- **THEN** the Worker stops and returns partial with the pane changed reason

[Source](../../../../../../internal/worker/agent/exec_write.go) · [TestSendKeysPaneChangedMidwayIsPartial](../../../../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.partial-keys","from":"worker-session-operations.write-admitted","to":"worker.selected","actor":"worker-executor","event":"deliver","outcome":"partial","expect":{"outcome":"partial","reason":"pane_changed"},"source":["code:internal/worker/agent/exec_write.go","op:send_keys","cli:send_keys"],"paths":["internal/worker/term/host.go"],"test":"internal/worker/agent/exec_test.go::TestSendKeysPaneChangedMidwayIsPartial","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Return unknown on an indeterminate host write

- **WHEN** the host reports an error after the pane paste may have happened
- **THEN** the Worker returns unknown and does not claim that nothing was sent

[Source](../../../../../../internal/worker/agent/exec_write.go) · [TestUnknownHostErrorsOnPasteAreUnknownOutcome](../../../../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-operations.unknown-paste","from":"worker-session-operations.write-admitted","to":"worker.selected","actor":"worker-executor","event":"deliver","outcome":"unknown","expect":{"outcome":"unknown"},"source":["code:internal/worker/agent/exec_write.go","op:send_text"],"test":"internal/worker/agent/exec_test.go::TestUnknownHostErrorsOnPasteAreUnknownOutcome","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Deliver the permitted option for the reviewed dialog

- **WHEN** the operator’s answer matches the current process and reviewed dialog identity
- **THEN** the Worker emits the option’s supported keys, and uses the reviewed identity guard

[Source](../../../../../../internal/worker/agent/exec_write.go) · [TestTmuxAnswerIsBoundToTheReviewedDialog](../../../../../../internal/worker/agent/exec_tmux_unix_test.go)

<!-- transition {"id":"worker-session-operations.dialog-answer","from":"worker-session-operations.write-admitted","to":"worker.selected","actor":"worker-executor","event":"deliver","outcome":"guarded-dialog","expect":{"matchingAnswerDelivered":true},"source":["code:internal/worker/agent/exec_write.go","op:answer","cli:answer","feature:answer.reviewed"],"paths":["internal/worker/agentdetect/digest.go"],"test":"internal/worker/agent/exec_tmux_unix_test.go::TestTmuxAnswerIsBoundToTheReviewedDialog","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Refuse an answer to a different dialog

- **WHEN** the pane still exists but now shows a different dialog from the reviewed one
- **THEN** the Worker refuses with dialog_changed and cannot be forced to send through it

[Source](../../../../../../internal/worker/agent/exec_write.go) · [TestTmuxAnswerIsBoundToTheReviewedDialog](../../../../../../internal/worker/agent/exec_tmux_unix_test.go)

<!-- transition {"id":"worker-session-operations.dialog-changed","from":"worker-session-operations.write-admitted","to":"worker.selected","actor":"worker-executor","event":"deliver","outcome":"stale-dialog","expect":{"reason":"dialog_changed","forceable":false,"inputSent":false},"source":["code:internal/worker/agent/exec_write.go","op:answer"],"paths":["internal/worker/agentdetect/digest.go"],"test":"internal/worker/agent/exec_tmux_unix_test.go::TestTmuxAnswerIsBoundToTheReviewedDialog","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Apply the narrow signed command-shell exception

- **WHEN** the current applicable grant designates the target as a command shell
- **THEN** the shell guard is skipped while the other write guards still apply

[Source](../../../../../../internal/worker/agent/exec_write.go) · [TestShellOKKeepsTheOtherGuards](../../../../../../internal/worker/agent/exec_command_shell_test.go)

<!-- transition {"id":"worker-session-operations.command-shell","from":"worker-session-operations.write-admitted","to":"worker-session-operations.write-admitted","actor":"worker-executor","event":"check-command-shell","outcome":"narrow","stay":"Complete only the action admitted by the remaining guards.","expect":{"otherGuardsApply":true},"source":["code:internal/worker/agent/exec_write.go","feature:send_text.shell"],"test":"internal/worker/agent/exec_command_shell_test.go::TestShellOKKeepsTheOtherGuards","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Restrict automatic quota prompts to the designated idle agent

The Worker SHALL prefer native reads. An optional Claude turn MUST use the verified subscription, isolated Haiku and one fixed message without tools or interactive input. The Worker SHALL recheck the selected account, idle session, live request, executable and policy before sending. Private checks require explicit permission. Withdrawal blocks unsent turns. Uncertain delivery stays held. A reply is not a quota reading.

#### Scenario: Refresh a stale monitored subscription

- **WHEN** the Hub has an authorized stale account and the Worker confirms the selected shared Claude session is eligible, signed in and idle
- **THEN** the Hub can dispatch the fixed guarded request only when the Worker advertises isolated model checks. The request names the same selected session

[Source](../../../../../../internal/hub/workers/usage_monitor.go) · [TestLinuxUsageMonitorStaleClaude](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.dispatch","from":"monitor.reserved","to":"monitor.dispatched","actor":"hub","event":"admit","outcome":"guarded","expect":{"guarded":true,"force":false,"submit":true},"source":["code:internal/hub/workers/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit","feature:usage.monitor.model.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/server/usage_monitor.go","internal/ops/usage_monitor.go","internal/ops/worker_ops.go","internal/worker/agent/exec_write.go","internal/worker/agent/usage_monitor_claude_linux.go"],"handoff":{"after":"subscription-monitors.reserve","from":"hub","to":"linux-worker"}} -->

#### Scenario: Preserve the user’s work

- **WHEN** a draft, a dialog, an attached interactive client, active work, a replaced process, a missing integration or an unverified session is observed
- **THEN** the Worker withholds the detached turn, preserves the pane and returns a bounded reason

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.refused","from":"monitor.dispatched","to":"monitor.marked","actor":"hub","event":"settle","outcome":"refused","expect":{"submittedCount":0,"forceable":false},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/worker/agent/usage_monitor_linux.go","internal/worker/store/usage.go","internal/worker/agent/usage_access.go","internal/worker/agent/usage_monitor_claude_linux.go"],"guard":"definite refusal before writing a detached user frame"} -->

#### Scenario: Retain authority during a rolling upgrade

- **WHEN** the connected Worker lacks the isolated model capability or the selected private session lacks its required refresh capability
- **THEN** the Hub reports worker_update and withholds the model turn. Regular usage collection can continue

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorBoundedChecks](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.incompatible","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"inspect","outcome":"old-worker","expect":{"status":"worker_update","writes":0},"source":["code:internal/hub/server/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.model.v1"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorBoundedChecks","via":["test"],"logs":[],"paths":["internal/proto/features.go","internal/worker/agent/mod_connector.go","internal/worker/agent/usage_monitor_other.go","internal/ops/features.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Recheck before Enter

- **WHEN** a compatible monitor result reports legacy partial delivery
- **THEN** the Hub treats the outcome as uncertain and keeps the attempt on hold pending account evidence

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorDeliveryEvidence](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.partial","from":"monitor.dispatched","to":"monitor.waiting","actor":"hub","event":"settle","outcome":"partial","expect":{"status":"uncertain","retry":false},"source":["code:internal/hub/server/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorDeliveryEvidence","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/worker/agent/usage_monitor.go","internal/hub/store/usage_monitor_prompt.go"]} -->

#### Scenario: Refuse an ordinary caller’s monitor selector

- **WHEN** an ordinary public operation supplies a monitor selector or a caller attempts to supply a different message
- **THEN** the request is refused before a stripped selector could become a generic terminal write

[Source](../../../../../../internal/hub/api/dispatch.go) · [TestUsageMonitorHTTPPrivateOwner](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.public-guard","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"caller","event":"forge-selector","outcome":"refused","expect":{"httpStatus":400,"framesWritten":0},"source":["code:internal/hub/api/dispatch.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorHTTPPrivateOwner","via":["test"],"logs":[],"paths":["internal/hub/workers/usage_monitor.go","internal/ops/worker_ops.go","internal/ops/hub_usage.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"An ordinary authorized interactive call remains available."} -->

#### Scenario: Verify the editor before staging

- **WHEN** the editor uses a software cursor with a hidden terminal caret
- **THEN** the Worker requires one exact inverse-space caret, an empty composer, the surrounding rules and corresponding live tmux coordinates. It compares the same empty editor after preflight

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.painted-caret","from":"monitor.eligible","to":"monitor.eligible","actor":"worker","event":"check-editor","outcome":"guarded","expect":{"hiddenDraftAccepted":false,"interactiveInputBytes":0},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/worker/term/tmux/read.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"The active selection, process and visible editor must still agree before the detached turn."} -->

#### Scenario: Reject incomplete activity evidence

- **WHEN** the harness runtime or schedule registry is missing or a scheduled action could wake the session
- **THEN** the monitor withholds the optional turn and preserves the ordinary session state and schedule privacy

[Source](../../../../../../internal/worker/store/harness_state.go) · [TestUsageMonitorSchedulesDoNotChangeOrdinaryState](../../../../../../internal/worker/store/harness_state_test.go)

<!-- transition {"id":"subscription-monitors.scheduled","from":"monitor.checking","to":"monitor.marked","actor":"worker","event":"check-activity","outcome":"defer","expect":{"ordinaryStateUnchanged":true,"scheduleBlocksInput":true},"source":["code:internal/worker/store/harness_state.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/worker/store/harness_state_test.go::TestUsageMonitorSchedulesDoNotChangeOrdinaryState","via":["test"],"logs":[],"paths":["internal/cli/harness_claude.go","internal/worker/agent/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Accept a silent but corroborated session

- **WHEN** an idle session’s last complete hook and status line have aged past the quota freshness window
- **THEN** the Worker can corroborate them for at most an hour, subject to all fresh process, login, editor and policy checks

[Source](../../../../../../internal/worker/store/harness_state.go) · [TestUsageMonitorCanCorroborateAnIdleSessionAfterQuotaAgesOut](../../../../../../internal/worker/store/harness_state_test.go)

<!-- transition {"id":"subscription-monitors.corroborate","from":"monitor.checking","to":"monitor.checking","actor":"worker","event":"check-history","outcome":"corroborated","expect":{"usableAtTwentyMinutes":true,"expiredAfterOneHour":true},"source":["code:internal/worker/store/harness_state.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/worker/store/harness_state_test.go::TestUsageMonitorCanCorroborateAnIdleSessionAfterQuotaAgesOut","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"A fresh login check and empty editor are still required."} -->

#### Scenario: Preserve the local receipt

- **WHEN** the identical fixed monitor request is presented again with the same request ID during the receipt lifetime
- **THEN** the Worker returns the recorded outcome without another detached user frame

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.delivered","from":"monitor.dispatched","to":"monitor.submitted","actor":"hub","event":"settle","outcome":"delivered","expect":{"outcome":"delivered","submissionsAfterReplay":1},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test","worker","api"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/worker/agent/exec_write.go","internal/worker/agent/usage_monitor_claude_linux.go"]} -->

#### Scenario: Confirm a matching idle profile

- **WHEN** the selected Worker confirms an eligible Claude subscription on the same live profile
- **THEN** the Hub may evaluate freshness and account pacing without treating the check as a write grant

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestLinuxUsageMonitorStaleClaude](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.profile","from":"monitor.checking","to":"monitor.eligible","actor":"hub","event":"inspect","outcome":"eligible","expect":{"verified":true,"harness":"claude","inputNotYetSent":true},"source":["code:internal/worker/agent/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage.go","internal/worker/agentdetect/detect.go","internal/worker/agent/usage_monitor_linux.go","internal/worker/store/harness_state.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Stay passive on a legacy terminal

- **WHEN** the Linux Worker runs on tmux 3.0a where some control clients are missing from the attachment count
- **THEN** the Worker can check the selected profile but returns terminal_upgrade for a model turn because idle state cannot be proved

[Source](../../../../../../internal/worker/term/tmux/monitor_linux.go) · [TestLinuxUsageMonitorStaleClaude](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.legacy-terminal","from":"monitor.checking","to":"monitor.marked","actor":"worker","event":"check-terminal","outcome":"passive","expect":{"status":"terminal_upgrade","inputBytes":0,"attempts":0},"source":["code:internal/worker/term/tmux/monitor_linux.go","op:worker_usage","feature:usage.monitor.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","guard":"tmux 3.0a"} -->

#### Scenario: Check verified account evidence separately from session metadata

- **WHEN** a Worker combines a monitor status with a regular report or reports an inconsistent account verification
- **THEN** the Hub treats the response as unavailable and withholds authority for the optional turn

[Source](../../../../../../internal/ops/usage.go) · [TestUsageMonitorReportIsClosed](../../../../../../internal/ops/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.malformed-observation","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"inspect","outcome":"invalid","expect":{"resultValid":false,"reserved":false},"source":["code:internal/ops/usage.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/ops/usage_monitor_test.go::TestUsageMonitorReportIsClosed","via":["test"],"logs":[],"paths":["internal/hub/server/usage_monitor.go","internal/ops/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Pin the fixed message and negotiated feature

- **WHEN** a monitor write changes text or target, carries force or shell options, or omits the agent-only submit restriction
- **THEN** the typed arguments fail validation and the private fields remain unavailable to ordinary callers

[Source](../../../../../../internal/ops/worker_ops.go) · [TestUsageMonitorStrictShapeAndFeature](../../../../../../internal/ops/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.fixed","from":"monitor.reserved","to":"monitor.marked","actor":"hub","event":"admit","outcome":"wrong-shape","expect":{"valid":false,"selectorPublic":false},"source":["code:internal/ops/worker_ops.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/ops/usage_monitor_test.go::TestUsageMonitorStrictShapeAndFeature","via":["test"],"logs":[],"paths":["internal/ops/usage_monitor.go","internal/ops/features.go","internal/hub/workers/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Retry a transient pre-paste guard

- **WHEN** the deadline expires or the editor changes before the detached user frame without establishing that the session or login was replaced
- **THEN** the Worker withholds the turn and allows a later fresh eligibility check

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.transient","from":"monitor.dispatched","to":"monitor.marked","actor":"hub","event":"settle","outcome":"defer","expect":{"forced":false,"submittedCount":0,"retryable":true},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/hub/store/usage_monitor_prompt.go","internal/worker/agent/usage_monitor_claude_linux.go"],"guard":"temporary pane or deadline failure before the detached user frame"} -->

#### Scenario: Deliver the fixed quota refresh through a live private monitor

- **WHEN** the current owner has explicitly selected private monitoring and the approved Linux Worker verifies the live connection, access map, matching request, subscription and idle Claude pane
- **THEN** the Worker can submit the fixed message through the isolated CLI for the verified subscription. Ordinary console access remains subject to sharing

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-selected","from":"monitor.dispatched","to":"monitor.waiting","actor":"worker","event":"apply-private-monitor-prompt","outcome":"fixed-prompt","expect":{"fixedPromptOnly":true,"ordinaryConsoleGranted":false,"sessionChoiceVerified":true,"interactiveInputBytes":0},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1","feature:usage.monitor.model.v1"],"paths":["internal/worker/agent/opserver.go","internal/worker/agent/mod_connector.go","internal/worker/term/tmux/monitor_linux.go","internal/proto/features.go","internal/ops/usage_monitor.go","internal/worker/agent/usage_monitor_claude_linux.go"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"requires":["fixed-prompt","refused"],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Refuse private input without current owner and terminal proof

- **WHEN** a direct caller, preview-only Worker, changed subscription or occupied editor attempts or receives the private refresh
- **THEN** the Worker withholds the isolated turn, keeps console access closed and preserves the existing draft

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-refused","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"apply-private-monitor-prompt","outcome":"refused","expect":{"draftPreserved":true,"indirectCallerAuthorized":false,"wrongAccountAccepted":false,"ordinaryConsoleGranted":false},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1","feature:usage.monitor.model.v1"],"paths":["internal/worker/agent/opserver.go","internal/worker/term/tmux/monitor_linux.go","internal/ops/worker_ops.go"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Keep the partial result when the private stream ends after paste

- **WHEN** the live private operation stream ends during preflight before the detached user frame
- **THEN** the Worker cancels the attempt, retains a failed_not_sent receipt and preserves the private editor

[Source](../../../../../../internal/worker/agent/opserver.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-stream-reset","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"fence-private-monitor-submit","outcome":"stream-ended","expect":{"outcome":"failed_not_sent","submittedCount":0,"interactiveInputBytes":0},"source":["code:internal/worker/agent/opserver.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1","feature:usage.monitor.model.v1"],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/agent/exec_write.go","internal/worker/term/tmux/monitor_linux.go","internal/worker/agent/usage_monitor_claude_linux.go"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"requires":["stream-ended","paused"],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Honor a Worker pause before submission

- **WHEN** work pauses during the private preflight before the detached user frame
- **THEN** the Worker withholds the turn, retains a failed_not_sent receipt and preserves the private editor

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-pause-after-paste","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"fence-private-monitor-submit","outcome":"paused","expect":{"outcome":"failed_not_sent","submittedCount":0,"interactiveInputBytes":0},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1","feature:usage.monitor.model.v1"],"paths":["internal/worker/agent/mod_opserver.go","internal/worker/agent/opserver.go","internal/worker/agent/pause_work.go","internal/worker/term/tmux/monitor_linux.go","internal/worker/agent/usage_monitor_claude_linux.go"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Require the private refresh capability on the guarded protocol

- **WHEN** a monitored status or write request specifies private Claude refresh
- **THEN** the operation requires the private-prompt capability, limits the prompt to the fixed text and refuses unrelated harnesses and combined maintenance

[Source](../../../../../../internal/ops/features.go) · [TestPrivateMonitorScope](../../../../../../internal/ops/usage_monitor_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-feature","from":"monitor.checking","to":"monitor.checking","actor":"worker","event":"validate-private-monitor-shape","outcome":"feature-required","expect":{"negotiatedFeatureRequired":true,"arbitraryTextAccepted":false,"maintenanceAllowsPrivatePrompt":false},"source":["code:internal/ops/features.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1"],"paths":["internal/ops/usage_monitor.go","internal/ops/worker_ops.go","internal/ops/usage_maintenance.go","internal/proto/features.go"],"test":"internal/ops/usage_monitor_test.go::TestPrivateMonitorScope","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Use a current native Claude quota reading

- **WHEN** the verified selected profile supplies a usable native quota window
- **THEN** the Worker reports monitor_native with no detached user frame. The native account reader handles measurement separately

[Source](../../../../../../internal/worker/agent/usage_monitor_claude_linux.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-claude-native-first","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"read-detached-quota","outcome":"native","expect":{"outcome":"failed_not_sent","reason":"monitor_native","submittedCount":0},"source":["code:internal/worker/agent/usage_monitor_claude_linux.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly.","requires":["native","unavailable","unmeasured"]} -->

#### Scenario: Withhold inference when native quota evidence is unreadable

- **WHEN** the rate-limit report is missing or malformed, or unreadable or unfamiliar windows leave no usable native reading
- **THEN** the Worker reports monitor_unavailable without treating the malformed report as permission to spend

[Source](../../../../../../internal/worker/agent/usage_monitor_claude_linux.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-claude-unreadable-quota","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"read-detached-quota","outcome":"unavailable","expect":{"outcome":"failed_not_sent","reason":"monitor_unavailable","submittedCount":0},"source":["code:internal/worker/agent/usage_monitor_claude_linux.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly."} -->

#### Scenario: Continue preflight only for a recognized absence of current quota

- **WHEN** the matching native response explicitly has no limits, or its recognized windows are absent or have valid elapsed reset times
- **THEN** the Worker can continue the isolated model checks under the existing reservation

[Source](../../../../../../internal/worker/agent/usage_monitor_claude_linux.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-claude-no-current-window","from":"monitor.dispatched","to":"monitor.dispatched","actor":"worker","event":"read-detached-quota","outcome":"unmeasured","expect":{"recognizedExpiredWindowsAllowPreflight":true,"recognizedMissingWindowsAllowPreflight":true},"source":["code:internal/worker/agent/usage_monitor_claude_linux.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly.","stay":"The current model, account and authority checks still decide whether the one turn can proceed."} -->

#### Scenario: Confirm the exact model and isolated CLI envelope before the fixed turn

- **WHEN** an otherwise eligible Claude fallback reaches the current installed CLI and its local control responses prove the selected first-party subscription and restricted process settings
- **THEN** the Worker can send one fixed user frame on claude-haiku-5-5 at low effort with a 16-token requested output limit, leaving the interactive pane and its model untouched

[Source](../../../../../../internal/worker/agent/usage_monitor_claude_linux.go) · [TestLinuxUsageMonitorStaleClaude](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-claude-verified-model","from":"monitor.dispatched","to":"monitor.submitted","actor":"worker","event":"verify-detached-model","outcome":"verified","expect":{"model":"claude-haiku-5-5","outputTokenLimit":16,"effort":"low","submittedCount":1,"interactiveInputBytes":0,"interactiveModelChanged":false},"source":["code:internal/worker/agent/usage_monitor_claude_linux.go","op:send_text","feature:usage.monitor.model.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly.","requires":["verified","model-unavailable"]} -->

#### Scenario: Refuse a fallback when the harness cannot prove the model or isolation

- **WHEN** the current CLI, account or local control evidence cannot prove the supported model and isolation, including an alternate active model, missing capability, loaded extension or managed plan
- **THEN** the Worker reports monitor_model_unavailable and submits no user frame. Native quota checks remain available

[Source](../../../../../../internal/worker/agent/usage_monitor_claude_linux.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-claude-model-unavailable","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"verify-detached-model","outcome":"model-unavailable","expect":{"outcome":"failed_not_sent","reason":"monitor_model_unavailable","submittedCount":0},"source":["code:internal/worker/agent/usage_monitor_claude_linux.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly."} -->

#### Scenario: Recheck the installed launcher and exact profile before the user frame

- **WHEN** the launcher changes during preflight or a new login reports a different account
- **THEN** the Worker withholds the frame. A later authorized check must verify the installed launcher and selected subscription again

[Source](../../../../../../internal/worker/agent/usage_monitor_claude_linux.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-claude-replacement-fence","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"revalidate-detached-target","outcome":"changed","expect":{"submittedCount":0,"replacementLauncherAccepted":false,"differentAccountAccepted":false},"source":["code:internal/worker/agent/usage_monitor_claude_linux.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/agent/usage_maintenance_install_linux.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly."} -->

#### Scenario: Retain an uncertain receipt after an attempted isolated submission

- **WHEN** the Worker may have sent the one detached user frame but the CLI cannot confirm its completion or model
- **THEN** the Worker records unknown and leaves the terminal untouched. The request ID cannot start another turn during the receipt lifetime

[Source](../../../../../../internal/worker/agent/usage_monitor_claude_linux.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-claude-turn-unconfirmed","from":"monitor.dispatched","to":"monitor.waiting","actor":"worker","event":"confirm-detached-turn","outcome":"unconfirmed","expect":{"outcome":"unknown","interactiveInputBytes":0},"source":["code:internal/worker/agent/usage_monitor_claude_linux.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/agent/exec_write.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly."} -->

#### Scenario: Stop a shared refresh when its stream ends before submission

- **WHEN** the Hub abandons the current shared monitoring stream during preflight
- **THEN** the Worker cancels that attempt before a detached user frame and preserves the shared editor

[Source](../../../../../../internal/worker/agent/opserver.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.shared-monitor-stream-reset","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"fence-shared-monitor-submit","outcome":"stream-ended","expect":{"outcome":"failed_not_sent","submittedCount":0,"interactiveInputBytes":0},"source":["code:internal/worker/agent/opserver.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/agent/usage_monitor_claude_linux.go","internal/worker/agent/exec_write.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly.","requires":["stream-ended","paused"]} -->

#### Scenario: Honor a Worker pause before shared submission

- **WHEN** work pauses during the shared preflight before the detached user frame
- **THEN** the Worker withholds the turn under the changed local authority and leaves the interactive editor intact

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.shared-monitor-pause","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"fence-shared-monitor-submit","outcome":"paused","expect":{"outcome":"failed_not_sent","submittedCount":0,"interactiveInputBytes":0},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","feature:usage.monitor.model.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/opserver.go","internal/worker/agent/usage_monitor_claude_linux.go","internal/worker/agent/pause_work.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly."} -->

#### Scenario: Read a nominated Codex subscription without a model turn

- **WHEN** a selected Codex account supports its native quota exchange
- **THEN** the Worker uses only initialization, account status and rate-limit reads and never starts a model turn

[Source](../../../../../../internal/worker/agent/usage_accounts.go) · [TestLinuxUsageMonitorPrivateOwner](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.monitor-codex-native-only","from":"monitor.checking","to":"monitor.marked","actor":"worker","event":"read-codex-monitor-quota","outcome":"native","expect":{"modelTurns":0,"nativeQuotaMeasured":true,"interactiveInputBytes":0},"source":["code:internal/worker/agent/usage_accounts.go","op:worker_usage","feature:usage.monitor.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorPrivateOwner","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_monitor_linux.go","internal/worker/agent/codex_monitor_linux.go"],"noLog":"The synthetic fixture observes the operation and its local effects directly."} -->
