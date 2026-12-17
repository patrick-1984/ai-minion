## ADDED Requirements

### Requirement: Reconcile Claude plan labels without changing subscription identity

The Linux Worker SHALL recognize compatible labels for the verified Max 20x tier. It MUST still verify the current account and active profile before and after the read and MUST withhold quota whenever that verification fails.

#### Scenario: Read weekly-only quota for separate Ultra profiles

- **WHEN** two isolated profiles identify Max 20x as max and initialize with the Claude Ultra title
- **THEN** the Worker reports the two independent Ultra accounts and their measured weekly windows without a fabricated five-hour window, console sharing or a model turn

[Source](../../../../../../internal/worker/agent/usage_claude_quota.go) · [TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn](../../../../../../test/e2e/usage_claude_quota_linux_test.go)

<!-- transition {"id":"worker-usage.ultra-weekly","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"reconcile-claude-plan","outcome":"verified-ultra","expect":{"ultraAccounts":2,"weeklyObserved":true,"syntheticFiveHour":false,"sharedConsoles":0,"userTurns":0},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"test/e2e/usage_claude_quota_linux_test.go::TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go"],"noLog":"The assertion compares the native control exchange or the independently observed report.","stay":"The current profile remains subject to a new check on a later lease."} -->

#### Scenario: Reject conflicting tiers and identities

- **WHEN** a title or a generic family contradicts the selected subscription tier, account or organization
- **THEN** the Worker refuses that evidence and does not publish quota for the selection

[Source](../../../../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeUltraQuotaBoundary](../../../../../../internal/worker/agent/usage_claude_quota_test.go)

<!-- transition {"id":"worker-usage.ultra-guard","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"reconcile-claude-plan","outcome":"incompatible-evidence","expect":{"wrongAccountAccepted":false,"wrongTierAccepted":false,"ordinaryMaxRelabeled":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/worker/agent/usage_claude_quota_test.go::TestClaudeUltraQuotaBoundary","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go"],"noLog":"The assertion compares the native control exchange or the independently observed report.","stay":"The current profile remains subject to a new check on a later lease."} -->

#### Scenario: Distinguish a missing profile from a changed login

- **WHEN** a lookup loses the current profile, times out or has only insufficient login evidence
- **THEN** the Worker reports temporary unavailability and publishes no reading or invented identity change

[Source](../../../../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaEvidenceGap](../../../../../../internal/worker/agent/usage_claude_quota_test.go)

<!-- transition {"id":"worker-usage.claude-proof-gap","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"reconcile-claude-plan","outcome":"unavailable-evidence","expect":{"temporary":true,"reportedReplacement":false,"quotaPublished":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/worker/agent/usage_claude_quota_test.go::TestClaudeQuotaEvidenceGap","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go"],"noLog":"The assertion compares the native control exchange or the independently observed report.","stay":"The current profile remains subject to a new check on a later lease."} -->

#### Scenario: Recheck a profile after ordinary startup bookkeeping

- **WHEN** only the metadata file changes and the credential file remains present and unchanged
- **THEN** a detached reader can recheck the native identity while a different credential generation or a missing credential anchor cannot use this exception

[Source](../../../../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaBookkeepingGuard](../../../../../../internal/worker/agent/usage_claude_quota_test.go)

<!-- transition {"id":"worker-usage.claude-bookkeeping","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"reconcile-claude-plan","outcome":"native-recheck","expect":{"metadataOnlyRecheck":true,"changedCredentialAccepted":false,"unanchoredRewriteAccepted":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/worker/agent/usage_claude_quota_test.go::TestClaudeQuotaBookkeepingGuard","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go"],"noLog":"The assertion compares the native control exchange or the independently observed report.","stay":"The current profile remains subject to a new check on a later lease."} -->
