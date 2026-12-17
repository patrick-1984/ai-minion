## ADDED Requirements

### Requirement: Attest isolated profiles across routine launcher behavior

A Linux Worker SHALL preserve the selected process home and provider identity while observing ordinary launcher options and native login bookkeeping. It MAY recheck Claude inventory once under an unchanged credential anchor. It SHALL withhold a native Codex binding when the invocation or configuration can choose another account or provider.

#### Scenario: Discover a stable login after an auth status metadata rewrite

- **WHEN** a Claude status command rewrites profile metadata while the same credential anchor remains present and unchanged
- **THEN** the Worker repeats the account check once and binds the profile only when the login and observed files remain stable on that retry

[Source](../../../../../../internal/worker/agent/usage_accounts.go) · [TestActiveClaudeDiscoveryRechecksBookkeeping](../../../../../../internal/worker/agent/usage_claude_recovery_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.claude-discovery-bookkeeping","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"attest-claude-inventory","outcome":"bookkeeping-rechecked","expect":{"stableAnchorRequired":true,"metadataRechecked":true,"separateProfiles":2},"source":["code:internal/worker/agent/usage_accounts.go","op:worker_usage"],"paths":["internal/worker/agent/usage_claude_quota.go","internal/worker/agent/usage_profiles_linux.go"],"test":"internal/worker/agent/usage_claude_recovery_linux_test.go::TestActiveClaudeDiscoveryRechecksBookkeeping","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Keep a supported sandbox override on the selected subscription

- **WHEN** a Linux Codex process supplies a supported sandbox mode while its profile and provider route remain unambiguous
- **THEN** the monitor can use that process's verified subscription and ordinary tool configuration leaves the existing binding rules in force

[Source](../../../../../../internal/worker/agent/usage_access_unix.go) · [TestCodexInvocationOverrideCannotBorrowTheDefaultProfileAccount](../../../../../../internal/worker/agent/usage_profiles_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.codex-sandbox-eligible","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"check-codex-launch-route","outcome":"sandbox-eligible","expect":{"sandboxPreservesSubscription":true,"correctProfileBound":true},"source":["code:internal/worker/agent/usage_access_unix.go","op:worker_usage","feature:usage.monitor.v1"],"paths":["internal/worker/agent/usage_monitor_linux.go","internal/worker/agent/usage_profiles_linux.go"],"test":"internal/worker/agent/usage_profiles_linux_test.go::TestCodexInvocationOverrideCannotBorrowTheDefaultProfileAccount","via":["test"],"logs":[],"requires":["sandbox-eligible","alternate-route-withheld"],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Hold monitor authority for a different provider route

- **WHEN** a Codex invocation or profile selects a different provider, login workspace, remote runtime or an unknown configuration override
- **THEN** the Worker withholds the native monitor binding and does not use a separate default account for that profile

[Source](../../../../../../internal/worker/agent/usage_monitor_linux.go) · [TestCodexMonitorAllowsSandboxAndMCPConfig](../../../../../../internal/worker/agent/usage_profiles_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.codex-routed-monitor-refused","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"check-codex-launch-route","outcome":"alternate-route-withheld","expect":{"alternateRouteBound":false,"unrelatedMCPAllowed":true},"source":["code:internal/worker/agent/usage_monitor_linux.go","op:worker_usage","feature:usage.monitor.v1"],"paths":["internal/worker/agent/usage_access_unix.go","internal/worker/agent/usage_profiles_linux_test.go"],"test":"internal/worker/agent/usage_profiles_linux_test.go::TestCodexMonitorAllowsSandboxAndMCPConfig","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->
