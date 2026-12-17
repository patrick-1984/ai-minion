## ADDED Requirements

### Requirement: Distinguish a missing observation from a replaced monitor

The Hub SHALL defer work on an unrecognized harness without removing the current selection. A confirmed replacement MUST stop the prior selection. An owner MAY explicitly resume a stopped selection for the same verified account and session. The Hub MUST preserve prompt holds and require a separate opt-in for automatic updates.

#### Scenario: Wait for the same verified process

- **WHEN** a current session temporarily lacks a recognized harness at claim or before input
- **THEN** the Hub withholds work, preserves the original authority and checks the same selection later

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorDefersMissingHarness](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.missing-harness","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"verify-monitor-snapshot","outcome":"deferred","expect":{"promptReserved":false,"retryScheduled":true,"revisionPreserved":true},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorDefersMissingHarness","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor_prompt.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Retire a positive contradiction

- **WHEN** a different account, binding, harness or provider is reported, even alongside missing information
- **THEN** the Hub stops the previous selection and never grants authority to the replacement

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorStillRetiresConfirmedReplacement](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.identity-conflict","from":"monitor.marked","to":"monitor.stopped","actor":"hub","event":"verify-monitor-snapshot","outcome":"retired","expect":{"nextCheck":0,"adoptedReplacement":false},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorStillRetiresConfirmedReplacement","via":["test"],"logs":[],"paths":["internal/hub/store/usage_maintenance.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test."} -->

#### Scenario: Defer maintenance through an observation gap

- **WHEN** an update-enabled selection temporarily loses harness evidence
- **THEN** no maintenance action is sent and the unchanged selection can resume checking once the original binding returns

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMaintenancePreservesOptInWhenHarnessIsMissing](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.defer-maintenance","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"check-monitor-availability","outcome":"maintenance-deferred","expect":{"dispatchedDuringGap":false,"consentPreserved":true},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMaintenancePreservesOptInWhenHarnessIsMissing","via":["test"],"logs":[],"paths":["internal/hub/store/usage_maintenance.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Explicitly resume the verified account on the current process

- **WHEN** the owner confirms the current binding of the same Worker, session, harness, provider and subscription using the current stopped revision
- **THEN** the Hub issues a new selection revision in an audited transaction without transferring maintenance permission or clearing a held prompt

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorResumeFencesSelection](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.resume-saved","from":"hub-usage.usage-visible","to":"monitor.marked","actor":"owner","event":"resume-monitor","outcome":"resumed","expect":{"revisionChanged":true,"autoUpdate":false,"holdPreserved":true,"cooldownPreserved":true},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorResumeFencesSelection","via":["test"],"logs":["usage_monitor.resume@hub-audit"],"paths":["internal/ops/usage_monitor.go","internal/hub/server/usage_monitor.go"]} -->

#### Scenario: Reject a stale or unrelated selection

- **WHEN** a stale browser, different account, unsupported session or unauthorized reader attempts to resume a monitor
- **THEN** the Hub rejects the request without changing the saved selection

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorResumeFencesSelection](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.reject-resume","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"resume-monitor","outcome":"refused","expect":{"updated":false,"revisionPreserved":true},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorResumeFencesSelection","via":["test"],"logs":[],"paths":["internal/ops/usage_monitor.go","internal/hub/server/usage_monitor.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Keep resume private to the signed-in owner

- **WHEN** a scoped key, impersonating operator or unavailable Worker is involved in a resume request
- **THEN** the Hub refuses to open a new selection and does not change the stored revision

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorHTTPPrivateOwner](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.resume-private","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"hub","event":"admit-monitor-resume","outcome":"denied","expect":{"staleSelectionReplaced":false,"impersonationAllowed":false},"source":["code:internal/hub/server/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorHTTPPrivateOwner","via":["test"],"logs":[],"paths":["internal/ops/usage_monitor.go","internal/hub/store/usage_monitor.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Offer a single action with observable session status

- **WHEN** the owner compares matching and unverified stopped selections with a prompt-restricted or temporarily unavailable session
- **THEN** the Hub offers one resume action for eligible current evidence, keeps removal available and explains that prompt access and quota reporting are independent

[Source](../../../../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorResumeCurrentSelection](../../../../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.resume-view","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"view-monitor-actions","outcome":"eligible-only","expect":{"extraConfirmation":false,"autoUpdate":false,"wrongAccountOffered":false},"source":["code:internal/hub/web/page_usage_monitors.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/web/page_usage_monitors_test.go::TestUsageMonitorResumeCurrentSelection","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/page_usage.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->
