## ADDED Requirements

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
- **THEN** the guarded request delivers exactly the fixed message once. Capturing the unshared console still fails

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestLinuxUsageMonitorStaleClaude](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"hub-worker-routing.private-refresh-live","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"deliver-private-refresh","outcome":"fixed-only","expect":{"deliveries":1,"captureStatus":403},"source":["code:internal/hub/server/usage_monitor.go","feature:usage.monitor.private.v1","feature:usage.monitor.v1","op:send_text"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/store/usage_monitor_prompt.go","internal/hub/workers/usage_monitor.go","internal/worker/agent/usage_monitor.go"],"stay":"Retain the current context for a later verified request."} -->

#### Scenario: Withdraw a private refresh already in flight

- **WHEN** the owner stops monitoring after dispatch but before an acknowledgement
- **THEN** the Hub closes the private request and treats the result as uncertain. Withdrawal alone cannot release the prompt hold

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestPrivateRefreshWithdrawalStopsPendingInput](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.cancel-private","from":"monitor.marked","to":"hub-usage.usage-visible","actor":"owner","event":"cancel-private-refresh","outcome":"held","expect":{"status":"uncertain","held":true},"source":["code:internal/hub/server/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}","feature:usage.monitor.private.v1","feature:usage.monitor.v1"],"test":"internal/hub/server/usage_monitor_test.go::TestPrivateRefreshWithdrawalStopsPendingInput","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/store/usage_monitor_prompt.go","internal/hub/store/usage_monitor.go"]} -->
