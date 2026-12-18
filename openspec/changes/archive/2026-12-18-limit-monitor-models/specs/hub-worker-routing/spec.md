## MODIFIED Requirements

### Requirement: Bind private quota refresh to the reviewed selection and live Worker

The Hub MUST require a negotiated private capability for a private quota prompt. It SHALL preserve the fixed-message, ownership, activity, reservation and delivery guards. It MUST cancel the private stream on withdrawal and keep unresolved delivery held. The grant MUST NOT make a console readable or writable through another operation.

#### Scenario: Refuse an older peer before private input

- **WHEN** a saved private selection is checked against an older Worker or one that no longer advertises support
- **THEN** the Hub withholds the request and reports that the Worker needs updating. A selection without private permission remains unchanged

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestMonitorPrivatePromptNegotiation](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.negotiate-private","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"negotiate-private-monitor","outcome":"feature-gated","expect":{"legacyGranted":false,"downgradeSent":false},"source":["code:internal/hub/server/usage_monitor.go","feature:usage.monitor.private.v1","feature:usage.monitor.v1"],"test":"internal/hub/server/usage_monitor_test.go::TestMonitorPrivatePromptNegotiation","via":["test"],"logs":[],"paths":["internal/ops/features.go","internal/hub/workers/usage_monitor.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Recheck a private monitor on the opened connection

- **WHEN** the target changes enrollment or drops the private capability before final admission
- **THEN** the router sends nothing to the changed peer and refuses ordinary callers carrying the private monitor selector

[Source](../../../../../../internal/hub/workers/usage_monitor.go) · [TestUsageMonitorFinalAdmission](../../../../../../internal/hub/workers/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.recheck-private-route","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"admit-private-route","outcome":"rechecked","expect":{"staleFrames":0},"source":["code:internal/hub/workers/usage_monitor.go","feature:usage.monitor.private.v1","feature:usage.monitor.v1"],"test":"internal/hub/workers/usage_monitor_test.go::TestUsageMonitorFinalAdmission","via":["test"],"logs":[],"paths":["internal/ops/usage_monitor.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Refresh an eligible private subscription

- **WHEN** the enrolled owner explicitly selects the verified private session and a stale reading qualifies for fallback
- **THEN** the Worker submits one fixed message through the isolated Haiku process. The conversation remains unchanged and ordinary capture still fails

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestLinuxUsageMonitorStaleClaude](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"hub-worker-routing.private-refresh-live","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"deliver-private-refresh","outcome":"fixed-only","expect":{"deliveries":1,"captureStatus":403},"source":["code:internal/hub/server/usage_monitor.go","feature:usage.monitor.private.v1","feature:usage.monitor.v1","op:send_text"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/store/usage_monitor_prompt.go","internal/hub/workers/usage_monitor.go","internal/worker/agent/usage_monitor.go"],"stay":"Retain the current context for a later verified request."} -->

#### Scenario: Withdraw a private refresh already in flight

- **WHEN** the owner stops monitoring after dispatch but before an acknowledgement
- **THEN** the Hub closes the private request and treats the result as uncertain. Withdrawal alone cannot release the prompt hold

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestPrivateRefreshWithdrawalStopsPendingInput](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.cancel-private","from":"monitor.marked","to":"hub-usage.usage-visible","actor":"owner","event":"cancel-private-refresh","outcome":"held","expect":{"status":"uncertain","held":true},"source":["code:internal/hub/server/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}","feature:usage.monitor.private.v1","feature:usage.monitor.v1"],"test":"internal/hub/server/usage_monitor_test.go::TestPrivateRefreshWithdrawalStopsPendingInput","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/store/usage_monitor_prompt.go","internal/hub/store/usage_monitor.go"]} -->

## ADDED Requirements

### Requirement: Require an isolated model capability for monitor turns

The Hub MUST require the isolated model capability on the current approved Worker before dispatch of any scheduled model turn. It SHALL retain the existing selection, ownership, private access and account-level guards. It MUST cancel both shared and private operations on withdrawal and retain unresolved delivery holds.

#### Scenario: Withhold fallback from an older Worker

- **WHEN** the Worker supports monitoring but lacks isolated model checks
- **THEN** the Hub permits a native observation but dispatches no paid fallback and indicates that a Worker update is needed

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorBoundedChecks](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.model-negotiate","actor":"hub","event":"route-isolated-check","outcome":"older","expect":{"legacyModelTurns":0},"source":["code:internal/hub/server/usage_monitor.go","feature:usage.monitor.model.v1","op:send_text","feature:usage.monitor.v1"],"paths":["internal/hub/workers/usage_monitor.go","internal/proto/features.go","internal/worker/agent/mod_connector.go","internal/worker/agent/opserver.go","internal/hub/store/usage_monitor_prompt.go"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorBoundedChecks","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["older","changed","cancelled"],"from":"monitor.marked","to":"monitor.marked","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Recheck the negotiated transport

- **WHEN** a reconnected or downgraded Worker cannot preserve the expected link and model capability
- **THEN** the router releases no user frame and cannot fall back to ordinary text input

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorFinalAdmission](../../../../../../internal/hub/workers/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.model-link","actor":"hub","event":"route-isolated-check","outcome":"changed","expect":{"substitutions":0},"source":["code:internal/hub/server/usage_monitor.go","feature:usage.monitor.model.v1","op:send_text","feature:usage.monitor.v1"],"paths":["internal/hub/workers/usage_monitor.go","internal/proto/features.go","internal/worker/agent/mod_connector.go","internal/worker/agent/opserver.go","internal/hub/store/usage_monitor_prompt.go"],"test":"internal/hub/workers/usage_monitor_test.go::TestUsageMonitorFinalAdmission","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["older","changed","cancelled"],"from":"monitor.marked","to":"monitor.marked","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Withdraw while an isolated turn is pending

- **WHEN** the owner removes a shared or private nomination during preflight
- **THEN** the Hub cancels the stream and continues to hold any potentially delivered request

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestPrivateRefreshWithdrawalStopsPendingInput](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.model-cancel","actor":"hub","event":"route-isolated-check","outcome":"cancelled","expect":{"withdrawalCancels":true,"held":true},"source":["code:internal/hub/server/usage_monitor.go","feature:usage.monitor.model.v1","op:send_text","feature:usage.monitor.v1"],"paths":["internal/hub/workers/usage_monitor.go","internal/proto/features.go","internal/worker/agent/mod_connector.go","internal/worker/agent/opserver.go","internal/hub/store/usage_monitor_prompt.go"],"test":"internal/hub/server/usage_monitor_test.go::TestPrivateRefreshWithdrawalStopsPendingInput","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"requires":["older","changed","cancelled"],"from":"monitor.marked","to":"monitor.marked","stay":"Allow only the next action under the current selection and authority."} -->
