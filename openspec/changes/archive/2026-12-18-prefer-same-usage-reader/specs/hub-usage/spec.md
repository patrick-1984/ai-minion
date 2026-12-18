## ADDED Requirements

### Requirement: Preserve comparable subscription readings across automatic polls

The Hub SHALL give the last successful automatic Worker the first fifteen seconds to claim an ordinary due check. It MUST retain account-wide exclusivity, eligibility, explicit selections, minimum polling intervals and source isolation. No comparison may splice readings from two Workers. Inventory updates MUST invalidate the corresponding provider only.

#### Scenario: Preserve history through competing claims

- **WHEN** a second Worker asks first at the next ordinary deadline
- **THEN** the last successful reader can claim without any earlier duplicate, keeping its prior-hour comparison intact

[Source](../../../../../../internal/hub/store/usage_collector.go) · [TestUsageAutomaticReaderKeepsHistory](../../../../../../internal/hub/store/usage_poll_order_test.go)

<!-- transition {"id":"hub-usage.poll-priority","actor":"hub","event":"select-native-collector","outcome":"steady","requires":["steady","failover","selection","inventory"],"stay":"Preserve authorization and all source-specific observation times.","expect":{"preferredSeconds":15,"sharedHistory":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","op:usage_list"],"paths":["internal/hub/store/usage.go","internal/hub/store/usage_native_checks.go","internal/hub/server/usage_collection.go"],"test":"internal/hub/store/usage_poll_order_test.go::TestUsageAutomaticReaderKeepsHistory","via":["test"],"logs":[],"noLog":"The collector lease and authorized account read provide the evidence. No new log is needed.","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible"} -->

#### Scenario: Limit the cost of a disconnected reader

- **WHEN** the previous automatic reader misses the next slot
- **THEN** a second eligible Worker can take over at fifteen seconds and only one lease is issued. An unrelated due account can still be claimed during the wait

[Source](../../../../../../internal/hub/store/usage_collector.go) · [TestUsageAutomaticReaderCanFailOver](../../../../../../internal/hub/store/usage_poll_order_test.go)

<!-- transition {"id":"hub-usage.poll-handoff","actor":"hub","event":"select-native-collector","outcome":"failover","requires":["steady","failover","selection","inventory"],"stay":"Preserve authorization and all source-specific observation times.","expect":{"retrySeconds":15,"blocksOthers":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","op:usage_list"],"paths":["internal/hub/store/usage.go","internal/hub/store/usage_native_checks.go","internal/hub/server/usage_collection.go"],"test":"internal/hub/store/usage_poll_order_test.go::TestUsageAutomaticReaderCanFailOver","via":["test"],"logs":[],"noLog":"The collector lease and authorized account read provide the evidence. No new log is needed.","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible"} -->

#### Scenario: Preserve explicit source choices and cooldowns

- **WHEN** an owner requests a check, selects a Worker or the provider instructs the collector to wait
- **THEN** the normal waiting or selected rule applies and no reader can claim before the authorized deadline

[Source](../../../../../../internal/hub/store/usage_collector.go) · [TestUsageAutomaticReaderRespectsSelection](../../../../../../internal/hub/store/usage_poll_order_test.go)

<!-- transition {"id":"hub-usage.poll-choice","actor":"hub","event":"select-native-collector","outcome":"selection","requires":["steady","failover","selection","inventory"],"stay":"Preserve authorization and all source-specific observation times.","expect":{"overridesSelection":false,"ignoresRetry":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","op:usage_list"],"paths":["internal/hub/store/usage.go","internal/hub/store/usage_native_checks.go","internal/hub/server/usage_collection.go"],"test":"internal/hub/store/usage_poll_order_test.go::TestUsageAutomaticReaderRespectsSelection","via":["test"],"logs":[],"noLog":"The collector lease and authorized account read provide the evidence. No new log is needed.","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible"} -->

#### Scenario: Keep independent provider evidence through inventory refresh

- **WHEN** a Worker refreshes the Codex inventory while reporting an active Claude subscription
- **THEN** the Hub updates Codex eligibility without erasing the corresponding Claude comparison. A signed-out Codex account loses polling eligibility

[Source](../../../../../../internal/hub/store/usage.go) · [TestUsageCodexInventoryPreservesClaudeChecks](../../../../../../internal/hub/store/usage_native_checks_test.go)

<!-- transition {"id":"hub-usage.poll-inventory","actor":"hub","event":"select-native-collector","outcome":"inventory","requires":["steady","failover","selection","inventory"],"stay":"Preserve authorization and all source-specific observation times.","expect":{"crossProviderInvalidation":false},"source":["code:internal/hub/store/usage.go","op:worker_usage","op:usage_list"],"paths":["internal/hub/store/usage_collector.go","internal/hub/store/usage_native_checks.go","internal/hub/server/usage_collection.go"],"test":"internal/hub/store/usage_native_checks_test.go::TestUsageCodexInventoryPreservesClaudeChecks","via":["test"],"logs":[],"noLog":"The collector lease and authorized account read provide the evidence. No new log is needed.","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible"} -->
