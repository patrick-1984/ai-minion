## ADDED Requirements

### Requirement: Maintain only a nominated harness

Automatic harness maintenance SHALL require a separate current owner opt-in attached to one monitor revision and verified subscription binding. It SHALL have independent scheduling and visible outcomes. A Worker MUST verify any resumed running release before the Hub records a successful handoff.

#### Scenario: Leave ordinary monitoring independent from maintenance

- **WHEN** an owner starts ordinary subscription monitoring or an existing selection is migrated
- **THEN** the selection is retained with automatic maintenance off until the owner deliberately enables it

[Source](../../../../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal](../../../../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-off","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"read-maintenance-choice","outcome":"off-by-default","expect":{"initialAutoUpdate":false,"ordinaryMonitoringPreserved":true},"source":["code:internal/hub/store/usage_maintenance.go","migration:hub/0068_usage_maintenance","op:usage_monitor_set"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/web/page_usage_monitors.go","internal/hub/web/templates/usage.html"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Enable automatic updates on one current selection

- **WHEN** the owner turns on automatic updates for a current monitor with an exact verified subscription and revision
- **THEN** the Hub commits an independent audited preference and changes the selection revision. The setting does not follow a new session or account

[Source](../../../../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal](../../../../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-choice","from":"monitor.marked","to":"maintenance.selected","actor":"owner","event":"set-maintenance","outcome":"enabled","expect":{"autoUpdate":true,"revisionChanged":true,"otherAccountSelected":false},"source":["code:internal/hub/store/usage_maintenance.go","op:usage_monitor_set","web:POST /usage/{action}","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal","via":["test"],"logs":["usage_monitor.updates_on@hub-audit"],"paths":["internal/hub/store/usage_monitor.go","internal/hub/server/usage_monitor.go","internal/ops/usage_monitor.go"],"requires":["enabled","refused"]} -->

#### Scenario: Refuse a stale, foreign or unauditable maintenance choice

- **WHEN** a different owner, stale tab, unmatched binding, or failed audit attempts to change maintenance
- **THEN** the Hub leaves the current selection and preference unchanged

[Source](../../../../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal](../../../../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-choice-refused","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"set-maintenance","outcome":"refused","expect":{"foreignChoiceAccepted":false,"staleChoiceAccepted":false,"unauditedChoiceCommitted":false},"source":["code:internal/hub/store/usage_maintenance.go","op:usage_monitor_set","web:POST /usage/{action}","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/server/usage_monitor.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change.","requires":["enabled","refused"]} -->

#### Scenario: Expose maintenance separately from quota and verify the submitted choice

- **WHEN** the owner reads a monitored session and changes its automatic maintenance control
- **THEN** the page shows running versus available release and the maintenance disposition. Saving sends the current revision, account and binding, and a stale save cannot claim success

[Source](../../../../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorMaintenancePreference](../../../../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-view","from":"maintenance.selected","to":"maintenance.selected","actor":"owner","event":"save-maintenance-ui","outcome":"revisioned","expect":{"exactRevisionSent":true,"installedMeansRestartPending":true,"staleSuccessAnnounced":false},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage","web:POST /usage/{action}","op:usage_monitor_set"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageMonitorMaintenancePreference","via":["test","browser"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/hub/web/static/usage.js"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Withdraw maintenance while preserving quota monitoring

- **WHEN** the owner turns off updates while a current maintenance attempt is staged or dispatched
- **THEN** the Hub invalidates that attempt, retains the ordinary quota selection, and a late outcome cannot change the binding

[Source](../../../../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal](../../../../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-withdraw","from":"maintenance.selected","to":"monitor.marked","actor":"owner","event":"withdraw-maintenance","outcome":"off","expect":{"autoUpdate":false,"activeAttempt":false,"lateBindingChanged":false,"quotaStillScheduled":true},"source":["code:internal/hub/store/usage_maintenance.go","op:usage_monitor_set","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal","via":["test"],"logs":["usage_monitor.updates_off@hub-audit"],"paths":["internal/hub/server/usage_maintenance.go","internal/hub/store/usage_monitor.go"]} -->

#### Scenario: Claim and dispatch at most one current maintenance job for the Worker

- **WHEN** an enabled selection is due on its current enrolled Worker
- **THEN** the Hub reserves maintenance separately from quota checks, excludes overlapping input for that selection and admits only one matching dispatch

[Source](../../../../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceSingleDispatchAndInterruptedRecovery](../../../../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-claim","from":"maintenance.selected","to":"maintenance.claimed","actor":"hub","event":"claim-maintenance","outcome":"exclusive","expect":{"matchingDispatchCount":1,"duplicateClaimAccepted":false},"source":["code:internal/hub/store/usage_maintenance.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceSingleDispatchAndInterruptedRecovery","via":["test"],"logs":[],"paths":["internal/hub/server/usage_maintenance.go","internal/hub/store/usage_monitor.go","internal/hub/store/usage_monitor_prompt.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Recheck Worker authority and audit before maintenance dispatch

- **WHEN** a due selection reaches scheduler admission
- **THEN** the Hub requires the same approved Worker and capabilities, the current owner selection and a recorded reservation before releasing its typed request

[Source](../../../../../../internal/hub/server/usage_maintenance.go) · [TestUsageMaintenanceRechecksAndRecordsEvidence](../../../../../../internal/hub/server/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-guard","from":"maintenance.claimed","to":"maintenance.claimed","actor":"hub","event":"admit-maintenance","outcome":"current-only","expect":{"oldWorkerDispatched":false,"wrongOwnerDispatched":false,"unauditedDispatch":false},"source":["code:internal/hub/server/usage_maintenance.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","feature:usage.monitor.v1"],"test":"internal/hub/server/usage_maintenance_test.go::TestUsageMaintenanceRechecksAndRecordsEvidence","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"],"paths":["internal/hub/store/usage_maintenance.go","internal/hub/workers/usage_monitor.go","internal/ops/usage_maintenance.go"],"stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Cancel an in-flight call when maintenance is withdrawn

- **WHEN** the owner removes the permission while the authenticated Worker call is active
- **THEN** the Hub cancels the call and does not commit its late result against the withdrawn selection

[Source](../../../../../../internal/hub/server/usage_maintenance.go) · [TestUsageMaintenanceRechecksAndRecordsEvidence](../../../../../../internal/hub/server/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-cancel","from":"maintenance.claimed","to":"monitor.marked","actor":"hub","event":"withdraw-in-flight","outcome":"cancelled","expect":{"inflightCancelled":true,"oldBindingRestored":false},"source":["code:internal/hub/server/usage_maintenance.go","op:usage_monitor_set","scheduler:usage_maintenance","migration:hub/0068_usage_maintenance"],"test":"internal/hub/server/usage_maintenance_test.go::TestUsageMaintenanceRechecksAndRecordsEvidence","via":["test"],"logs":[],"paths":["internal/hub/store/usage_maintenance.go","internal/hub/workers/usage_monitor.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Hold maintenance after an interrupted dispatch

- **WHEN** the Hub loses a reply after dispatch or restarts with a previously dispatched attempt whose lease has expired
- **THEN** the selected maintenance check becomes uncertain and does not automatically retry the effect

[Source](../../../../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceSingleDispatchAndInterruptedRecovery](../../../../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-uncertain","from":"maintenance.claimed","to":"maintenance.held","actor":"hub","event":"settle-maintenance","outcome":"uncertain","expect":{"state":"uncertain","nextUpdate":0,"automaticReplay":false},"source":["code:internal/hub/store/usage_maintenance.go","migration:hub/0068_usage_maintenance","scheduler:usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceSingleDispatchAndInterruptedRecovery","via":["test"],"logs":[],"paths":["internal/hub/server/usage_maintenance.go","internal/worker/store/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Keep on-disk installation separate from a running restart

- **WHEN** the Worker confirms that a newer release was installed but an eligible running handoff was not verified
- **THEN** the Hub reports installed and retains the old running version and process binding

[Source](../../../../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceVerifiedHandoffOrInstalledOnly](../../../../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-installed","from":"maintenance.claimed","to":"maintenance.selected","actor":"hub","event":"settle-maintenance","outcome":"installed","expect":{"state":"installed","originalBindingPreserved":true,"installedVersionEqualsRunning":false},"source":["code:internal/hub/store/usage_maintenance.go","scheduler:usage_maintenance","op:usage_monitor_set","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceVerifiedHandoffOrInstalledOnly","via":["test"],"logs":[],"paths":["internal/hub/server/usage_maintenance.go","internal/hub/web/page_usage_monitors.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Record a verified safe restart

- **WHEN** the Worker confirms the authorized subscription’s resumed process and reports the same running and available release with its binding
- **THEN** the Hub rechecks the selection and observed session before updating the binding and readback. The ordinary quota monitor continues on the verified handoff

[Source](../../../../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceVerifiedHandoffOrInstalledOnly](../../../../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-handoff","from":"maintenance.claimed","to":"maintenance.selected","actor":"hub","event":"settle-maintenance","outcome":"resumed","expect":{"state":"resumed","bindingReadBack":true,"ordinaryCheckResumes":true,"wrongProcessAdopted":false},"source":["code:internal/hub/store/usage_maintenance.go","scheduler:usage_maintenance","op:usage_monitor_set","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceVerifiedHandoffOrInstalledOnly","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"],"paths":["internal/hub/server/usage_maintenance.go","internal/hub/store/usage_monitor.go","internal/ops/usage_maintenance.go"]} -->

#### Scenario: Require fresh owner review after a held attempt or backup restore

- **WHEN** a backup carrying automatic maintenance is restored
- **THEN** the selection remains inspectable with maintenance off and the restored installation cannot rearm itself

[Source](../../../../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceBackupNeverRearmsInstallation](../../../../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-restore","from":"maintenance.held","to":"monitor.marked","actor":"hub","event":"restore-maintenance","outcome":"disabled","expect":{"autoUpdateAfterRestore":false,"scheduledAfterRestore":false},"source":["code:internal/hub/store/usage_maintenance.go","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceBackupNeverRearmsInstallation","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/store/backup_identity.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Withdraw a held maintenance setting deliberately

- **WHEN** a monitor is still selected after an uncertain effect and the owner explicitly withdraws its update permission
- **THEN** ordinary monitoring can continue while the held installation and restart are left alone

[Source](../../../../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal](../../../../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-recover-choice","from":"maintenance.held","to":"monitor.marked","actor":"owner","event":"withdraw-maintenance","outcome":"off","expect":{"autoUpdate":false,"quotaStillScheduled":true},"source":["code:internal/hub/store/usage_maintenance.go","op:usage_monitor_set","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/web/page_usage_monitors.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

### Requirement: Treat detached Claude measurements as quota evidence

A current native Claude account measurement SHALL participate in subscription monitoring for the identical account. Missing, rejected and cached replies MUST NOT advance the quota watermark or independently authorize a prompt. Existing guarded terminal input remains subject to its own requirements.

#### Scenario: Read eligible Claude quota without preparing a prompt

- **WHEN** a compatible current Claude profile returns verified detached subscription windows on its account lease
- **THEN** the Hub can use the actual measurement and its provider time without issuing terminal input or changing the console grant

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn](../../../../../../test/e2e/usage_claude_quota_linux_test.go)

<!-- transition {"id":"subscription-monitors.claude-nonconsole-quota","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"record-detached-quota","outcome":"measured","expect":{"freshQuotaAvailable":true,"consoleCaptureDenied":true,"turnsSent":0},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage","feature:usage.claude_quota.v1","feature:usage.monitor.v1"],"test":"test/e2e/usage_claude_quota_linux_test.go::TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn","via":["test","worker","api"],"logs":[],"paths":["internal/hub/server/usage_collection.go","internal/hub/store/usage_collector.go","internal/worker/agent/usage_claude_quota.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Keep an identical detached reply from advancing the monitor watermark

- **WHEN** a later Claude query repeats the same canonical window values from the same account and plan
- **THEN** the Hub preserves the earlier measurement time. The cached reply cannot substitute for a new observation

[Source](../../../../../../internal/hub/store/usage_collector.go) · [TestClaudeQuotaLeaseAndFreshness](../../../../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"subscription-monitors.claude-cached-watermark","from":"monitor.waiting","to":"monitor.waiting","actor":"hub","event":"record-detached-quota","outcome":"cached","expect":{"measurementTimeAdvanced":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeQuotaLeaseAndFreshness","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor_prompt.go","internal/hub/store/usage_claude.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"Only changed verified provider evidence or existing owner actions can release a held prompt."} -->
