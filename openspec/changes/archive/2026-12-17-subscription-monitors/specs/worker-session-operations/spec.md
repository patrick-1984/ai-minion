## ADDED Requirements

### Requirement: Restrict automatic quota prompts to the designated idle agent

A Worker SHALL accept a monitor write only for an unexpired matching request on an explicitly supported path. It SHALL verify the same live incarnation, harness, profile, account and current write policy, and require an eligible empty prompt with no active work before sending the fixed short message. It SHALL refuse unsafe, ambiguous, forced or incompatible calls without substituting a generic send.

#### Scenario: Refresh a stale monitored subscription

- **WHEN** the Hub has authorized one stale account and the Worker confirms the selected shared Claude session is eligible, signed in and idle
- **THEN** the Worker can submit only the fixed message to that exact session and records the delivery separately from the next observed quota

[Source](../../../../../../internal/hub/workers/usage_monitor.go) · [TestLinuxUsageMonitorStaleClaude](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.dispatch","from":"monitor.reserved","to":"monitor.dispatched","actor":"hub","event":"admit","outcome":"guarded","expect":{"guarded":true,"force":false,"submit":true},"source":["code:internal/hub/workers/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/server/usage_monitor.go","internal/ops/usage_monitor.go","internal/ops/worker_ops.go","internal/worker/agent/exec_write.go"],"handoff":{"after":"subscription-monitors.reserve","from":"hub","to":"linux-worker"}} -->

#### Scenario: Preserve the user’s work

- **WHEN** a draft, a dialog, an attached interactive client, active work, a replaced process, a missing integration or an unverified session is observed
- **THEN** the Worker withholds automatic input and returns a bounded reason

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.refused","from":"monitor.dispatched","to":"monitor.marked","actor":"hub","event":"settle","outcome":"refused","expect":{"submittedCount":0,"forceable":false},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/worker/agent/usage_monitor_linux.go","internal/worker/store/usage.go","internal/worker/agent/usage_access.go"],"guard":"definite no-send before any staged input"} -->

#### Scenario: Retain authority during a rolling upgrade

- **WHEN** the connected Worker does not advertise the monitor feature or the session is not shared
- **THEN** regular usage collection can continue but the Hub cannot fall back to an unguarded message

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorBoundedChecks](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.incompatible","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"inspect","outcome":"old-worker","expect":{"status":"worker_update","writes":0},"source":["code:internal/hub/server/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorBoundedChecks","via":["test"],"logs":[],"paths":["internal/proto/features.go","internal/worker/agent/mod_connector.go","internal/worker/agent/usage_monitor_other.go","internal/ops/features.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Recheck before Enter

- **WHEN** the input or destination changes during the guarded write
- **THEN** Enter is withheld and the reported outcome cannot assert that no input was sent after a possible paste

[Source](../../../../../../internal/worker/term/tmux/monitor_linux.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.partial","from":"monitor.dispatched","to":"monitor.waiting","actor":"hub","event":"settle","outcome":"partial","expect":{"outcome":"partial","enterSent":false},"source":["code:internal/worker/term/tmux/monitor_linux.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/term/tmux/anchor.go"]} -->

#### Scenario: Refuse an ordinary caller’s monitor selector

- **WHEN** an ordinary public operation supplies a monitor selector or a caller attempts to supply a different message
- **THEN** the request is refused before a stripped selector could become a generic terminal write

[Source](../../../../../../internal/hub/api/dispatch.go) · [TestUsageMonitorHTTPPrivateOwner](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.public-guard","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"caller","event":"forge-selector","outcome":"refused","expect":{"httpStatus":400,"framesWritten":0},"source":["code:internal/hub/api/dispatch.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorHTTPPrivateOwner","via":["test"],"logs":[],"paths":["internal/hub/workers/usage_monitor.go","internal/ops/worker_ops.go","internal/ops/hub_usage.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"An ordinary authorized interactive call remains available."} -->

#### Scenario: Verify the editor before staging

- **WHEN** the editor uses a software cursor with a hidden terminal caret
- **THEN** the Worker requires one exact inverse-space caret, matching prompt content, surrounding rules and the corresponding live tmux coordinates

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorPaintedCaretRequiresExactPosition](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.painted-caret","from":"monitor.eligible","to":"monitor.eligible","actor":"worker","event":"check-editor","outcome":"guarded","expect":{"equalDigestAfterStaging":true,"hiddenDraftAccepted":false},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorPaintedCaretRequiresExactPosition","via":["test"],"logs":[],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/worker/term/tmux/read.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"The claim, process and terminal row must still agree before input."} -->

#### Scenario: Reject incomplete activity evidence

- **WHEN** the harness runtime or schedule registry is missing or a scheduled action could wake the session
- **THEN** the monitor withholds input without changing the ordinary session state or retaining schedule text

[Source](../../../../../../internal/worker/store/harness_state.go) · [TestUsageMonitorSchedulesDoNotChangeOrdinaryState](../../../../../../internal/worker/store/harness_state_test.go)

<!-- transition {"id":"subscription-monitors.scheduled","from":"monitor.checking","to":"monitor.marked","actor":"worker","event":"check-activity","outcome":"defer","expect":{"ordinaryStateUnchanged":true,"scheduleBlocksInput":true},"source":["code:internal/worker/store/harness_state.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/worker/store/harness_state_test.go::TestUsageMonitorSchedulesDoNotChangeOrdinaryState","via":["test"],"logs":[],"paths":["internal/cli/harness_claude.go","internal/worker/agent/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Accept a silent but corroborated session

- **WHEN** an idle session’s last complete hook and status line have aged past the quota freshness window
- **THEN** the Worker can corroborate them for at most an hour, subject to all fresh process, login, editor and policy checks

[Source](../../../../../../internal/worker/store/harness_state.go) · [TestUsageMonitorCanCorroborateAnIdleSessionAfterQuotaAgesOut](../../../../../../internal/worker/store/harness_state_test.go)

<!-- transition {"id":"subscription-monitors.corroborate","from":"monitor.checking","to":"monitor.checking","actor":"worker","event":"check-history","outcome":"corroborated","expect":{"usableAtTwentyMinutes":true,"expiredAfterOneHour":true},"source":["code:internal/worker/store/harness_state.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/worker/store/harness_state_test.go::TestUsageMonitorCanCorroborateAnIdleSessionAfterQuotaAgesOut","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"A fresh login check and empty editor are still required."} -->

#### Scenario: Preserve the local receipt

- **WHEN** the identical fixed write is presented again with the same request ID during the receipt lifetime
- **THEN** the Worker returns the recorded outcome without a second submission

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.delivered","from":"monitor.dispatched","to":"monitor.submitted","actor":"hub","event":"settle","outcome":"delivered","expect":{"outcome":"delivered","submissionsAfterReplay":1},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test","worker","api"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/worker/agent/exec_write.go"]} -->

#### Scenario: Confirm a matching idle profile

- **WHEN** the selected Worker confirms an eligible Claude subscription on the same live profile
- **THEN** the Hub may evaluate freshness and account pacing without treating the check as a write grant

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestLinuxUsageMonitorStaleClaude](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.profile","from":"monitor.checking","to":"monitor.eligible","actor":"hub","event":"inspect","outcome":"eligible","expect":{"verified":true,"harness":"claude","inputNotYetSent":true},"source":["code:internal/worker/agent/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage.go","internal/worker/agentdetect/detect.go","internal/worker/agent/usage_monitor_linux.go","internal/worker/store/harness_state.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Stay passive on a legacy terminal

- **WHEN** the Linux Worker runs on tmux 3.0a where some control clients are missing from the attachment count
- **THEN** the Worker can check the selected profile but returns terminal_upgrade for automatic input and preserves the pane

[Source](../../../../../../internal/worker/term/tmux/monitor_linux.go) · [TestLinuxUsageMonitorStaleClaude](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.legacy-terminal","from":"monitor.checking","to":"monitor.marked","actor":"worker","event":"check-terminal","outcome":"passive","expect":{"status":"terminal_upgrade","inputBytes":0,"attempts":0},"source":["code:internal/worker/term/tmux/monitor_linux.go","op:worker_usage","feature:usage.monitor.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","guard":"tmux 3.0a"} -->

#### Scenario: Check verified account evidence separately from session metadata

- **WHEN** a Worker combines a monitor status with a regular report or reports an inconsistent account verification
- **THEN** the Hub treats the response as unavailable and does not authorize input

[Source](../../../../../../internal/ops/usage.go) · [TestUsageMonitorReportIsClosed](../../../../../../internal/ops/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.malformed-observation","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"inspect","outcome":"invalid","expect":{"resultValid":false,"reserved":false},"source":["code:internal/ops/usage.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/ops/usage_monitor_test.go::TestUsageMonitorReportIsClosed","via":["test"],"logs":[],"paths":["internal/hub/server/usage_monitor.go","internal/ops/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Pin the fixed message and negotiated feature

- **WHEN** a monitor write changes text or target, carries force or shell options, or omits the agent-only submit restriction
- **THEN** the typed arguments fail validation and the private fields remain unavailable to ordinary callers

[Source](../../../../../../internal/ops/worker_ops.go) · [TestUsageMonitorStrictShapeAndFeature](../../../../../../internal/ops/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.fixed","from":"monitor.reserved","to":"monitor.marked","actor":"hub","event":"admit","outcome":"wrong-shape","expect":{"valid":false,"selectorPublic":false},"source":["code:internal/ops/worker_ops.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/ops/usage_monitor_test.go::TestUsageMonitorStrictShapeAndFeature","via":["test"],"logs":[],"paths":["internal/ops/usage_monitor.go","internal/ops/features.go","internal/hub/workers/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Retry a transient pre-paste guard

- **WHEN** the deadline expires or the input position changes without establishing that the session or login was replaced
- **THEN** the Worker withholds the message and defers the attempt without permanently disabling monitoring

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.transient","from":"monitor.dispatched","to":"monitor.marked","actor":"hub","event":"settle","outcome":"defer","expect":{"forced":false,"staged":false,"retryable":true},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/hub/store/usage_monitor_prompt.go"],"guard":"temporary pane or deadline failure before staging"} -->
