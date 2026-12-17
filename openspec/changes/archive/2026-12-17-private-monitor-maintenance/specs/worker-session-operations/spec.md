## MODIFIED Requirements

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

- **WHEN** the connected Worker does not advertise the monitor feature or the unshared session lacks a supported private refresh selection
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

#### Scenario: Deliver the fixed quota refresh through a live private monitor

- **WHEN** the current owner has explicitly selected private monitoring and the approved Linux Worker verifies the live connection, access map, matching request, subscription and idle Claude pane
- **THEN** the Worker can send only the fixed prompt under the active selection and ordinary console access remains subject to sharing

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-selected","from":"monitor.dispatched","to":"monitor.waiting","actor":"worker","event":"apply-private-monitor-prompt","outcome":"fixed-prompt","expect":{"fixedPromptOnly":true,"ordinaryConsoleGranted":false,"sessionChoiceVerified":true},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1"],"paths":["internal/worker/agent/opserver.go","internal/worker/agent/mod_connector.go","internal/worker/term/tmux/monitor_linux.go","internal/proto/features.go","internal/ops/usage_monitor.go"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"requires":["fixed-prompt","refused"],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Refuse private input without current owner and terminal proof

- **WHEN** a direct caller, preview-only Worker, changed subscription or occupied editor attempts or receives the private refresh
- **THEN** the Worker withholds input without opening the console or changing the existing draft

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-refused","from":"monitor.dispatched","to":"monitor.marked","actor":"worker","event":"apply-private-monitor-prompt","outcome":"refused","expect":{"draftPreserved":true,"indirectCallerAuthorized":false,"wrongAccountAccepted":false,"ordinaryConsoleGranted":false},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1"],"paths":["internal/worker/agent/opserver.go","internal/worker/term/tmux/monitor_linux.go","internal/ops/worker_ops.go"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Keep the partial result when the private stream ends after paste

- **WHEN** the live private operation stream ends after the fixed text may have been pasted and before submission
- **THEN** the Worker withholds Enter, keeps the composer contents and records a partial or uncertain result that a replay cannot repeat

[Source](../../../../../../internal/worker/agent/opserver.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-stream-reset","from":"monitor.dispatched","to":"monitor.waiting","actor":"worker","event":"fence-private-monitor-submit","outcome":"stream-ended","expect":{"enterSent":false,"partialResultRetained":true,"replayInputSent":false},"source":["code:internal/worker/agent/opserver.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1"],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/agent/exec_write.go","internal/worker/term/tmux/monitor_linux.go"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"requires":["stream-ended","paused"],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Honor a Worker pause before submission

- **WHEN** work pauses after staging the fixed text on the private pane
- **THEN** the Worker withholds Enter and preserves the partial result

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-pause-after-paste","from":"monitor.dispatched","to":"monitor.waiting","actor":"worker","event":"fence-private-monitor-submit","outcome":"paused","expect":{"enterSent":false,"partialResultRetained":true},"source":["code:internal/worker/agent/usage_monitor.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1"],"paths":["internal/worker/agent/mod_opserver.go","internal/worker/agent/opserver.go","internal/worker/agent/pause_work.go","internal/worker/term/tmux/monitor_linux.go"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Require the private refresh capability on the guarded protocol

- **WHEN** a monitored status or write request specifies private Claude refresh
- **THEN** the operation requires the private-prompt capability, limits the prompt to the fixed text and refuses unrelated harnesses and combined maintenance

[Source](../../../../../../internal/ops/features.go) · [TestPrivateMonitorScope](../../../../../../internal/ops/usage_monitor_test.go)

<!-- transition {"id":"worker-session-operations.private-monitor-feature","from":"monitor.checking","to":"monitor.checking","actor":"worker","event":"validate-private-monitor-shape","outcome":"feature-required","expect":{"negotiatedFeatureRequired":true,"arbitraryTextAccepted":false,"maintenanceAllowsPrivatePrompt":false},"source":["code:internal/ops/features.go","op:send_text","op:worker_usage","feature:usage.monitor.v1","feature:usage.monitor.private.v1"],"paths":["internal/ops/usage_monitor.go","internal/ops/worker_ops.go","internal/ops/usage_maintenance.go","internal/proto/features.go"],"test":"internal/ops/usage_monitor_test.go::TestPrivateMonitorScope","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

### Requirement: Constrain maintenance to the selected local harness and work boundary

The Worker MUST recheck the selected enrollment, process, account and safe pane state before a maintenance effect. Installation SHALL use a verified supported user-local distribution. A reported restart MUST verify the actual process, conversation or reader, and running release. Incomplete evidence SHALL preserve existing work or record uncertainty.

#### Scenario: Resume only a verified native Claude conversation

- **WHEN** the current native Linux Claude installation, live account, idle editor and same-conversation restart offer are verified
- **THEN** the Worker installs and verifies the supported release, uses the native restart path and reports a confirmed running release and matching binding

[Source](../../../../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"maintain-native-claude","outcome":"resumed","expect":{"runningReleaseConfirmed":true,"matchingConversation":true,"repeatEffect":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","migration:worker/0021_usage_maintenance"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/store/usage_maintenance.go","internal/worker/term/tmux/monitor_linux.go","internal/ops/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Keep an unsafe or busy Claude pane intact

- **WHEN** the terminal has a draft, acquires an attachment, lacks a safe restart offer, or an installation mutation would affect a shared or restricted installation
- **THEN** the Worker reports installed, busy or unsupported as appropriate and withholds unsafe restart input

[Source](../../../../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude-defer","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-native-claude","outcome":"deferred","expect":{"attachedRestartSent":false,"draftPreserved":true,"sharedInstallChanged":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/term/tmux/monitor_linux.go","internal/worker/store/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Honor a process or administrator policy restricting updates

- **WHEN** the active harness disables updates, is under managed settings, or uses an established proxy policy outside the supported installation path
- **THEN** the Worker returns unsupported without overriding the local policy or starting an installer

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-local-policy","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-native-claude","outcome":"local-policy-refused","expect":{"disabledUpdateHonored":true,"proxyPolicyHonored":true,"unsupportedInstallerStarted":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Reject a replacement conversation or account and preserve uncertainty

- **WHEN** the original receipt is missing, the running version cannot be confirmed, or the account or conversation has changed
- **THEN** the Worker withholds a verified handoff and does not issue another potentially completed update or restart

[Source](../../../../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude-proof","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-native-claude","outcome":"unconfirmed","expect":{"wrongConversationPromoted":false,"replacementAccountAccepted":false,"uncertainRestartRepeated":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","migration:worker/0021_usage_maintenance"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/store/usage_maintenance.go","internal/ops/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep the running release when the offered channel has no upgrade

- **WHEN** the remote vendor channel resolves to the same or an older stable release
- **THEN** the Worker reports current and leaves the installed and running releases alone

[Source](../../../../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-no-downgrade","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-native-claude","outcome":"current","expect":{"downgradeInstalled":false,"sameVersionReinstalled":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/store/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep an ordinary Codex conversation running

- **WHEN** the selected ordinary Codex conversation uses a supported user-local package with a newer version but has no verified dedicated reader handoff
- **THEN** the Worker can stage the package and report installed, while its ordinary conversation and existing process binding remain in place

[Source](../../../../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestUsageMaintenanceCodexPackagesStayOnTheirRunningThread](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-codex-installed","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-ordinary-codex","outcome":"installed-only","expect":{"packageInstalled":true,"originalThreadActive":true,"unverifiedBindingCommitted":false},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceCodexPackagesStayOnTheirRunningThread","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/store/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep one durable maintenance effect across restart and ownership changes

- **WHEN** overlapping attempts present one prior Worker receipt, or the enrollment that owned it is withdrawn
- **THEN** one valid receipt transition wins and the old owner cannot recreate or reuse a receipt after transfer

[Source](../../../../../../internal/worker/store/usage_maintenance.go) · [TestUsageMaintenanceReceiptSurvivesRestartAndFencesConcurrentChanges](../../../../../../internal/worker/store/usage_maintenance_test.go)

<!-- transition {"id":"worker-session-operations.maintain-worker-receipt","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"advance-maintenance-receipt","outcome":"one-current-transition","expect":{"receiptRecovered":true,"concurrentTransitions":1,"transferredGrantCanWrite":false},"source":["code:internal/worker/store/usage_maintenance.go","scheduler:usage_maintenance","migration:worker/0021_usage_maintenance"],"test":"internal/worker/store/usage_maintenance_test.go::TestUsageMaintenanceReceiptSurvivesRestartAndFencesConcurrentChanges","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Maintain a selected unshared harness through its own authorization

- **WHEN** an independent maintenance selection reaches the approved owner's connection with a current access map, matching enrollment, exact session and verified subscription
- **THEN** the Worker can perform the supported maintenance without granting console access or authorizing other sessions

[Source](../../../../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-maintenance-owner","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"apply-private-maintenance","outcome":"selected","expect":{"ordinaryConsoleWriteAllowed":false,"independentMaintenanceVerified":true},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/opserver.go","internal/worker/store/usage_maintenance.go","internal/ops/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test"],"logs":[],"requires":["selected","forbidden","map-required"],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Refuse indirect and unverified maintenance authority

- **WHEN** the caller lacks the current owner's approved enrollment, attempts through an indirect principal or cannot prove current private maintenance authority
- **THEN** the Worker refuses the effect without opening the console

[Source](../../../../../../internal/worker/agent/opserver.go) · [TestUsageMaintenanceWireRefusesIndirectCallers](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-maintenance-refused","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"apply-private-maintenance","outcome":"forbidden","expect":{"indirectAuthorized":false,"ordinaryConsoleGranted":false},"source":["code:internal/worker/agent/opserver.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceWireRefusesIndirectCallers","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Keep maintenance of an unshared session behind the current access map

- **WHEN** the authenticated owner reaches an unshared Linux session on a connection without access-map enforcement
- **THEN** the Worker refuses maintenance and preserves the existing private console state

[Source](../../../../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.private-maintenance-requires-map","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"apply-private-maintenance","outcome":"map-required","expect":{"legacyUnsharedMaintenanceAllowed":false,"ordinaryConsoleGranted":false,"installationMutation":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/opserver.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Verify a native Claude foreground job below its waiting shell

- **WHEN** a supported native Claude child owns the pane foreground and uses only verified launch options while its shell waits
- **THEN** the Worker confirms the observed role, launch settings and exact conversation throughout the restart, and withholds input if the pane returns to the shell

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude-waiting-shell","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"maintain-native-claude-foreground","outcome":"verified-child","expect":{"nativeChildRequired":true,"waitingShellReceivesInput":false,"launchPolicyPreserved":true,"matchingConversation":true},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/term/tmux/monitor_linux.go","internal/worker/agentdetect/procsource.go","internal/worker/agent/testdata/usage-maintenance/main.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Adopt an already verified release without touching a sibling

- **WHEN** a private native Claude job offers a restart and an independently verified newer release is already installed while a sibling uses the installation
- **THEN** only the selected job adopts the new version, the sibling remains on its old release and no installation mutation is made

[Source](../../../../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude-already-installed","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"maintain-native-claude-foreground","outcome":"already-installed","expect":{"siblingVersionPreserved":true,"packageMutation":false,"selectedVersionVerified":true},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/term/tmux/monitor_linux.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly."} -->

#### Scenario: Withhold handoff across an unverified launcher or changed runtime policy

- **WHEN** the selected program lacks current foreground job control, uses an unsupported launch option or copied launcher, or resumes with a different validated model, effort or conversation
- **THEN** the Worker withholds unsafe input or reports an uncertain handoff after possible commitment

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude-unsupported-launcher","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-native-claude-foreground","outcome":"unverified","expect":{"unknownLauncherExecuted":false,"changedPolicyConfirmed":false,"wrongConversationConfirmed":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/store/usage_maintenance.go","internal/worker/agent/usage_maintenance_linux_test.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

## ADDED Requirements

### Requirement: Maintain a supported signed standalone Codex installation

On Linux amd64 and arm64 the Worker MAY maintain a supported user-owned standalone Codex installation for the exact isolated profile. It MUST verify the exact signed vendor release and authenticated transparency evidence before staging. It SHALL preserve earlier releases, coordinate with the vendor installer and fence the selector change with current authorization and a durable receipt.

#### Scenario: Install a verified standalone package without restarting the ordinary conversation

- **WHEN** a current selected Codex subscription uses a supported tracked layout without a conflicting installer or consumer and the vendor offers a newer verified release
- **THEN** the Worker installs and selects the verified package while the existing interactive process, account and binding continue unchanged

[Source](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestUsageMaintenanceStandaloneCodexPreservesRunningProfile](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-standalone-codex","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"stage-codex-standalone","outcome":"installed-only","expect":{"previousReleasePreserved":true,"ordinaryProcessPreserved":true,"packageSelectorAdvanced":true,"bindingChanged":false},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/store/usage_maintenance.go","internal/version/codex_verify_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceStandaloneCodexPreservesRunningProfile","via":["test"],"logs":[],"requires":["installed-only","wrong-layout","local-policy-refused"],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Honor the pinned release and competing vendor installer

- **WHEN** the selected standalone installation is pinned or its vendor installation lock is held
- **THEN** the Worker withholds the update without downloading a package or changing the selector

[Source](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestUsageMaintenanceStandaloneCodexPreservesRunningProfile](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-standalone-codex-local-policy","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"stage-codex-standalone","outcome":"local-policy-refused","expect":{"pinnedReleasePreserved":true,"competingInstallerHonored":true,"downloads":0},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceStandaloneCodexPreservesRunningProfile","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Refuse an archive outside the supported installation layout

- **WHEN** a candidate archive contains a path outside the allowed package entries, a link or a special file
- **THEN** the Worker rejects the archive before changing the current selector

[Source](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestCodexStandaloneArchiveRefusesUnownedEntries](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-standalone-codex-archive-refused","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"stage-codex-standalone","outcome":"wrong-layout","expect":{"selectorChanged":false,"externalPathWritten":false,"linkAccepted":false},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/version/codex_verify_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestCodexStandaloneArchiveRefusesUnownedEntries","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Require the exact signed release and transparency proof

- **WHEN** the Worker checks a standalone release for staging
- **THEN** only the exact signed bytes for the requested tag with an authenticated inclusion proof can serve as release evidence

[Source](../../../../../../internal/version/codex_verify_linux.go) · [TestCodexStandaloneReleaseAuthenticity](../../../../../../internal/version/codex_verify_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-standalone-codex-signature","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-codex-standalone-source","outcome":"verified-exact-release","expect":{"validSignatureAccepted":true,"wrongTagAccepted":false,"changedBytesAccepted":false,"missingProofAccepted":false},"source":["code:internal/version/codex_verify_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_standalone_linux.go"],"test":"internal/version/codex_verify_linux_test.go::TestCodexStandaloneReleaseAuthenticity","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Reconcile a verified selector after a lost checkpoint

- **WHEN** the standalone selector already points to the exact verified candidate and the durable receipt can prove the switched directory
- **THEN** the Worker reconciles the stale tracking marker from that receipt and reports the installation without downloading or installing it again

[Source](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestUsageMaintenanceStandaloneCodexPreservesRunningProfile](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-standalone-codex-checkpoint","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"reconcile-codex-standalone","outcome":"checkpoint-recovered","expect":{"committedDirectoryVerified":true,"repeatedDownload":false,"extraSelectorChange":false,"trackingReconciled":true},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceStandaloneCodexPreservesRunningProfile","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Report a newer selection installed by the vendor

- **WHEN** the foreground executable is an older verified version and the same tracked installation already selects a newer verified version without a Worker receipt
- **THEN** the Worker reports the installed version without changing the selection, downloading another package or restarting the active process

[Source](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestUsageMaintenanceStandaloneCodexObservesVendorUpdate](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.standalone-vendor-selected","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"observe-vendor-selection","outcome":"vendor-selected","expect":{"selectorUnchanged":true,"existingProcessPreserved":true,"downloads":0},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/store/usage_maintenance.go","internal/version/codex_verify_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceStandaloneCodexObservesVendorUpdate","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Recover a dead Worker lock and retain locks belonging to other installers

- **WHEN** the Worker holds the vendor file lock and encounters a fallback installation lock
- **THEN** it reclaims only its positively identified orphan after verifying the former owner is gone. It preserves live, unmarked and unrelated installer locks

[Source](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestCodexStandaloneLockRecoversOnlyDeadWorker](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.standalone-fallback-lock","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"recover-vendor-lock","outcome":"fallback-lock","expect":{"vendorLockPreserved":true,"liveLockPreserved":true,"deadWorkerRecovered":true},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/store/usage_maintenance.go","internal/version/codex_verify_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestCodexStandaloneLockRecoversOnlyDeadWorker","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Keep unsupported startup actions outside the native update check

- **WHEN** the selected standalone client profile configures executable startup actions or an unsupported provider
- **THEN** the Worker declines that configuration without running the configured action or borrowing an unrelated subscription

[Source](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestCodexStandalonePreferencesRefuseExecutableConfig](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.standalone-preferences","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"check-startup-preferences","outcome":"preferences","expect":{"unsupportedSettingsAccepted":false},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/store/usage_maintenance.go","internal/version/codex_verify_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestCodexStandalonePreferencesRefuseExecutableConfig","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

### Requirement: Resume only a verified standalone dedicated Codex reader

The Worker MAY replace its own standalone Codex reader under its existing local foreground lease. It MUST verify the replacement release, account and private runtime capability before reporting resume. The ordinary interactive Codex process SHALL remain available to its owner.

#### Scenario: Resume only the Worker-owned standalone reader

- **WHEN** an isolated tracked standalone installation supplies a verified replacement binary that passes the dedicated reader preflight
- **THEN** the Worker closes the previously selected reader and confirms the replacement for the same account through the local lease

[Source](../../../../../../internal/worker/agent/codex_monitor_linux.go) · [TestDedicatedCodexMonitorLease](../../../../../../internal/worker/agent/codex_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.dedicated-standalone-codex-resume","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"maintain-codex-standalone-reader","outcome":"resumed","expect":{"sameAccountConfirmed":true,"dedicatedLeaseRequired":true,"interactiveConversationRestarted":false},"source":["code:internal/worker/agent/codex_monitor_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_standalone_linux.go","internal/version/codex_verify_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/codex_monitor_linux_test.go::TestDedicatedCodexMonitorLease","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly."} -->
