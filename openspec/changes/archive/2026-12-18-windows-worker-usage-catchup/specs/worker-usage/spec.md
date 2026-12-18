## MODIFIED Requirements

### Requirement: Preserve verified account attribution and genuine exporter measurements

A Worker SHALL keep the native subscription label distinct from presentation metadata and report it only when verified. A cached exporter sample MUST NOT replace another current account. A redraw without quota SHALL preserve the previous measured windows and time only within their matching identity scope. Where no process access is readable, an explicit attribution SHALL survive unknown session access.

#### Scenario: Project verified provider labels without spilling credential material

- **WHEN** the native account query returns an account address in a supported subscription profile
- **THEN** the Worker presents a bounded native label and keeps raw authentication and profile material out of the report

[Source](../../../../../../internal/worker/agent/usage_accounts.go) · [TestNativeLoginLabelLongAddressStaysWithinTheWireBound](../../../../../../internal/worker/agent/usage_accounts_test.go)

<!-- transition {"id":"worker-usage.native-label-bounds","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"project-native-account","outcome":"bounded-label","expect":{"nativeLabelWithinWireBound":true},"source":["code:internal/worker/agent/usage_accounts.go","op:worker_usage"],"test":"internal/worker/agent/usage_accounts_test.go::TestNativeLoginLabelLongAddressStaysWithinTheWireBound","via":["test"],"logs":[],"paths":["internal/ops/usage.go","internal/worker/agent/usage.go","internal/hub/store/usage_read.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Refuse stale exporter account attribution

- **WHEN** a native exporter record for an earlier account conflicts with the newly verified active subscription in the same terminal session
- **THEN** the current native identity retains precedence and the earlier account cannot replace the session binding

[Source](../../../../../../internal/worker/store/usage_native.go) · [TestNativeUsageCannotReplaceTheActiveSubscription](../../../../../../internal/worker/store/usage_native_test.go)

<!-- transition {"id":"worker-usage.exporter-account-conflict","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"merge-native-session","outcome":"verified-account-wins","expect":{"staleAccountSelected":false,"currentAccountPreserved":true},"source":["code:internal/worker/store/usage_native.go","op:worker_usage"],"test":"internal/worker/store/usage_native_test.go::TestNativeUsageCannotReplaceTheActiveSubscription","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_profiles_linux.go","internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep measurement time on an empty exporter redraw

- **WHEN** a compatible Claude status line supplies measured quota and later redraws without windows for the same scope
- **THEN** the Worker retains the measured windows with their prior observation time

[Source](../../../../../../internal/worker/store/usage_native.go) · [TestNativeUsageClaudeRedrawWithoutWindowsKeepsObservationTime](../../../../../../internal/worker/store/usage_native_limits_test.go)

<!-- transition {"id":"worker-usage.exporter-same-scope","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"merge-exporter-windows","outcome":"previous-time","expect":{"previousWindowsPreserved":true,"quotaTimeAdvanced":false},"source":["code:internal/worker/store/usage_native.go","op:worker_usage"],"test":"internal/worker/store/usage_native_limits_test.go::TestNativeUsageClaudeRedrawWithoutWindowsKeepsObservationTime","via":["test"],"logs":[],"paths":["internal/cli/usage_integrate_export.go","internal/ops/usage_windows_merge.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Stop carrying exporter windows after an identity change

- **WHEN** an automatic Claude exporter redraw follows a change of verified process scope or provider account
- **THEN** the Worker keeps old windows with their original evidence and gives no earlier windows to the new scope

[Source](../../../../../../internal/cli/usage_integrate_export.go) · [TestAutoClaudeExporterKeepsMeasuredWindowsOnlyInCurrentScope](../../../../../../internal/cli/usage_active_linux_test.go)

<!-- transition {"id":"worker-usage.exporter-scope-change","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"merge-exporter-windows","outcome":"scope-changed","expect":{"oldQuotaImported":false,"sameScopePreservesQuota":true},"source":["code:internal/cli/usage_integrate_export.go","op:worker_usage"],"test":"internal/cli/usage_active_linux_test.go::TestAutoClaudeExporterKeepsMeasuredWindowsOnlyInCurrentScope","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_profiles_linux.go","internal/worker/store/usage_native.go","internal/worker/agent/usage.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep an explicit attribution on a Worker without process access

- **WHEN** a Worker on a platform without process access (Windows) reports a Claude or Codex session whose access is unknown, and a subscription observation the operator attributed (a manual record or an exporter bound to an account or profile) was recorded for it
- **THEN** the session keeps that account and its account row as in v0.35.15, unless another run of the same host session observed API access or another subscription. An auto-discovered or unmarked account is not kept, and a queued event keeps only its own matching account or none. On a platform with process access the same session drops the attribution; API access, a different verified account or a subscription without its verified account win on both

[Source](../../../../../../internal/worker/store/usage_native.go) · [TestNativeUsageAttributionFollowsTheProcessAccessCapability](../../../../../../internal/worker/store/usage_native_access_test.go)

<!-- transition {"id":"worker-usage.attribution-without-process-access","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"merge-native-session","outcome":"explicit-attribution-kept","guard":"platform without process access","expect":{"attributedAccountKept":true,"autoDiscoveredAccountKept":false,"ambiguousHostSessionAttributed":false,"eventMovedToAnotherAccount":false,"apiAccessWins":true,"otherVerifiedAccountWins":true,"linuxRuleUnchanged":true},"source":["code:internal/worker/store/usage_native.go","op:worker_usage"],"paths":["internal/worker/agent/usage.go","internal/worker/agent/usage_access.go","internal/worker/agent/usage_access_other.go","internal/worker/agent/usage_access_unix.go"],"test":"internal/worker/store/usage_native_access_test.go::TestNativeUsageAttributionFollowsTheProcessAccessCapability","via":["test"],"logs":[],"noLog":"The named tests read the merged report; the merge writes no log.","stay":"Later snapshots and native observations update the session under the same rule."} -->

## ADDED Requirements

### Requirement: Announce only the usage features the platform implements

A Worker SHALL announce a usage feature in its signed hello only when its platform and session host implement it. A Windows Worker MUST NOT announce the subscription monitor, private monitor, monitor model, Claude quota or usage maintenance features on either session host, and SHALL still serve the ordinary worker_usage report.

#### Scenario: Announce no Linux-only usage feature on Windows

- **WHEN** a Windows Worker with the ConPTY or the psmux session host registers its usage operations
- **THEN** its feature list contains none of usage.monitor.v1, usage.monitor.private.v1, usage.monitor.model.v1, usage.claude_quota.v1 and usage.maintenance.v1, and worker_usage returns a report

[Source](../../../../../../internal/worker/agent/mod_connector.go) · [TestWindowsWorkerAnnouncesNoLinuxUsageFeatures](../../../../../../internal/worker/agent/usage_windows_test.go)

<!-- transition {"id":"worker-usage.windows-features","from":"worker.connected","to":"worker.connected","actor":"worker","event":"announce-usage-features","outcome":"platform-only","expect":{"monitorAnnounced":false,"claudeQuotaAnnounced":false,"maintenanceAnnounced":false,"workerUsageServed":true},"source":["code:internal/worker/agent/mod_connector.go","op:worker_usage"],"paths":["internal/worker/agent/usage_maintenance_other.go","internal/worker/agent/usage_monitor_other.go"],"test":"internal/worker/agent/usage_windows_test.go::TestWindowsWorkerAnnouncesNoLinuxUsageFeatures","via":["test"],"logs":[],"noLog":"The test reads the feature list and the report directly.","stay":"The Worker announces the same list on every hello until its build changes."} -->
