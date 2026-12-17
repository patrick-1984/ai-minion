## ADDED Requirements

### Requirement: Recover a detached quota lease after a profile change

A Linux Worker SHALL obtain fresh proof for the exact known active Claude profile before collecting quota from a changed credential generation. It MUST verify the current account and subscription throughout the exchange. A change during the read SHALL withhold that reading. A later eligible lease MAY independently verify the same account on a stable generation.

#### Scenario: Recover the same subscription before the next inventory scan

- **WHEN** the credential generation of an already verified and currently active Claude profile has changed and becomes stable before a later quota lease
- **THEN** the Worker verifies the native account on that exact profile and returns its usable windows when available, while the independent profile and its measurements remain separate

[Source](../../../../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaRecoversVerifiedProfileAfterRotation](../../../../../../internal/worker/agent/usage_claude_recovery_linux_test.go)

<!-- transition {"id":"worker-usage.claude-recover-generation","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"prove-claude-quota-generation","outcome":"recovered","expect":{"sameAccountVerified":true,"independentlyBoundProfiles":2,"inventoryScanRequired":false,"userTurns":0},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go"],"test":"internal/worker/agent/usage_claude_recovery_linux_test.go::TestClaudeQuotaRecoversVerifiedProfileAfterRotation","via":["test"],"logs":[],"requires":["recovered","withheld"],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Withhold quota that spans a credential change

- **WHEN** the credential generation changes during native initialization or quota measurement, or the native login identifies a different account
- **THEN** the Worker withholds the reading, keeps uncertainty distinct from a confirmed account replacement and does not request quota if the proof changes during initialization

[Source](../../../../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaRecoversVerifiedProfileAfterRotation](../../../../../../internal/worker/agent/usage_claude_recovery_linux_test.go)

<!-- transition {"id":"worker-usage.claude-generation-withheld","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"prove-claude-quota-generation","outcome":"withheld","expect":{"unstableMeasurementPublished":false,"queryAfterInitializationChange":false,"replacementAccountAccepted":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"paths":["internal/worker/agent/usage_accounts.go"],"test":"internal/worker/agent/usage_claude_recovery_linux_test.go::TestClaudeQuotaRecoversVerifiedProfileAfterRotation","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Accept genuine quota when the provider resumes

- **WHEN** the same verified Claude login first has no usable quota and a later eligible native lease receives usable subscription windows
- **THEN** the Worker reports the new measurement on that lease without inventing limits during the gap

[Source](../../../../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaRecoversVerifiedProfileAfterRotation](../../../../../../internal/worker/agent/usage_claude_recovery_linux_test.go)

<!-- transition {"id":"worker-usage.claude-recover-empty-quota","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"read-native-quota-after-gap","outcome":"measured","expect":{"falseQuotaDuringGap":false,"nextEligibleLeaseSucceeds":true,"userTurns":0},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"paths":["internal/worker/agent/usage.go"],"test":"internal/worker/agent/usage_claude_recovery_linux_test.go::TestClaudeQuotaRecoversVerifiedProfileAfterRotation","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->
