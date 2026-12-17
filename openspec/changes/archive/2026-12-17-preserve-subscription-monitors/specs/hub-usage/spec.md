## ADDED Requirements

### Requirement: Recover a verified Ultra profile after a previous identity rejection

The Hub SHALL allow one recovery attempt for a newly verified active Ultra subscription after a previous identity refusal. The ordinary minimum interval, source permissions and provider cooldowns MUST remain in force. A retry MUST NOT replace a measurement until new data arrives.

#### Scenario: Allow a corrected reader to recover an earlier identity refusal

- **WHEN** the same approved Worker reports an active Ultra account in its current inventory after an identity rejection and the minimum interval has elapsed
- **THEN** the Hub can issue one native lease and keeps earlier measurements and their ages intact until it receives a valid result

[Source](../../../../../../internal/hub/store/usage_collector.go) · [TestClaudeUltraRecoveryAfterIdentityRejection](../../../../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.ultra-recovery","from":"hub-usage.collector-ready","to":"hub-usage.collector-ready","actor":"hub","event":"recover-claude-collector","outcome":"one-retry","expect":{"minimumIntervalSeconds":300,"earlyLeases":1,"measurementInvented":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeUltraRecoveryAfterIdentityRejection","via":["test"],"logs":[],"paths":["internal/hub/server/usage_collection.go","internal/hub/store/usage_read.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Preserve cooldowns and source restrictions

- **WHEN** an account lacks fresh matching evidence or its lease, provider delay or source policy forbids an early check
- **THEN** the Hub does not accelerate the collector or assign its deadline to another Worker

[Source](../../../../../../internal/hub/store/usage_collector.go) · [TestClaudeUltraRecoveryBoundaries](../../../../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.ultra-recovery-refused","from":"hub-usage.collector-ready","to":"hub-usage.collector-ready","actor":"hub","event":"recover-claude-collector","outcome":"unchanged","expect":{"earlyLease":false,"sourceOverridden":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeUltraRecoveryBoundaries","via":["test"],"logs":[],"paths":["internal/hub/server/usage_collection.go","internal/hub/store/usage_read.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->
