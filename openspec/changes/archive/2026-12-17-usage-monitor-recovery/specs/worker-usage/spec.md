## ADDED Requirements

### Requirement: Preserve verified account attribution and genuine exporter measurements

A Worker SHALL keep the native subscription label distinct from presentation metadata and report it only when verified. A cached exporter sample MUST NOT replace another current account. A redraw without quota SHALL preserve the previous measured windows and time only within their matching identity scope.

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

### Requirement: Read Claude Code quota without a user turn

A compatible Worker SHALL obtain structured Claude Code quota only for a current verified first-party subscription account. It MUST use a bounded, isolated, metadata-only exchange with no user turn, deferred work or behavior analysis. Output SHALL exclude credentials, tool content and raw provider diagnostics.

#### Scenario: Make an isolated Claude quota control exchange

- **WHEN** a compatible Linux Worker receives an account-specific Claude usage request for a currently active verified profile
- **THEN** the Worker verifies the profile login around the request, initializes the restricted CLI, and sends only the supported quota control command with behavior analysis disabled

[Source](../../../../../../internal/worker/agent/usage_claude_quota.go) · [TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn](../../../../../../test/e2e/usage_claude_quota_linux_test.go)

<!-- transition {"id":"worker-usage.claude-detached-control","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"read-claude-quota","outcome":"metadata-only","expect":{"initializes":true,"behaviorAnalysisDisabled":true,"userTurns":0,"backgroundEndpointOnly":true},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"test/e2e/usage_claude_quota_linux_test.go::TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage.go","internal/worker/agent/usage_accounts.go","internal/worker/agent/usage_profiles_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Project only usable subscription windows

- **WHEN** the detached response provides recognized subscription windows with zero, exhausted or unknown-reset readings
- **THEN** the Worker keeps measured percentages and usable future resets, leaves missing resets and pace unknown, and drops other provider content

[Source](../../../../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaControlExchange](../../../../../../internal/worker/agent/usage_claude_quota_test.go)

<!-- transition {"id":"worker-usage.claude-projection","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"decode-claude-quota","outcome":"usable-windows","expect":{"actualZeroPreserved":true,"exhaustionPreserved":true,"missingResetPreserved":true,"unknownResetPace":"unknown","rawProviderContent":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/worker/agent/usage_claude_quota_test.go::TestClaudeQuotaControlExchange","via":["test"],"logs":[],"paths":["internal/ops/usage.go","internal/ops/usage_windows_merge.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Decline unsupported, mismatched and unavailable quota responses

- **WHEN** the CLI lacks the detached capability, requests deferred work, has the wrong provider identity or returns no usable quota
- **THEN** the Worker reports a content-free refusal without supplying a user message or inventing a measurement

[Source](../../../../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaControlExchange](../../../../../../internal/worker/agent/usage_claude_quota_test.go)

<!-- transition {"id":"worker-usage.claude-incompatible","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"decode-claude-quota","outcome":"unavailable-or-unsupported","expect":{"userTurns":0,"unknownReadInventsMeasurement":false,"wrongAccountAccepted":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/worker/agent/usage_claude_quota_test.go::TestClaudeQuotaControlExchange","via":["test"],"logs":[],"paths":["internal/worker/agent/usage.go","internal/worker/agent/usage_accounts.go","internal/ops/usage_monitor.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Stop a detached exchange on excess or unexpected messages

- **WHEN** the child exceeds the bounded response or emits a tool request or unrelated message
- **THEN** the Worker stops the read before requesting further quota and returns a fixed error without reflecting that message

[Source](../../../../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaProtocolRefusesExcessAndOtherRequests](../../../../../../internal/worker/agent/usage_claude_quota_test.go)

<!-- transition {"id":"worker-usage.claude-protocol-bounds","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"decode-claude-quota","outcome":"invalid-protocol","expect":{"quotaQuerySent":false,"rawErrorReflected":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/worker/agent/usage_claude_quota_test.go::TestClaudeQuotaProtocolRefusesExcessAndOtherRequests","via":["test"],"logs":[],"paths":["internal/worker/agent/usage.go","internal/ops/usage.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Recheck the detached reader’s account, organization and plan

- **WHEN** a detached initialization or quota reply identifies a different token source, organization, account or plan or fails to identify the plan
- **THEN** the Worker discards the reply without attaching quota to the earlier verified account

[Source](../../../../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaControlExchange](../../../../../../internal/worker/agent/usage_claude_quota_test.go)

<!-- transition {"id":"worker-usage.claude-subscription-proof","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"decode-claude-quota","outcome":"subscription-mismatch","expect":{"mismatchedAccountAccepted":false,"mismatchedOrganizationAccepted":false,"missingOrReplacementPlanAccepted":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/worker/agent/usage_claude_quota_test.go::TestClaudeQuotaControlExchange","via":["test"],"logs":[],"paths":["internal/worker/agent/usage.go","internal/worker/agent/usage_accounts.go","internal/worker/agent/usage_profiles_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->
