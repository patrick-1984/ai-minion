## ADDED Requirements

### Requirement: Recover a native reader and compare each allowance in its own time window

A temporary Claude quota failure with no provider restriction SHALL retain the ordinary five-minute native cadence. Explicit provider waits, existing leases, current ownership, source choices and measurement ages MUST be preserved. Usage SHALL distinguish model-specific limits from the general allowance and display human-readable dates in Warsaw time.

#### Scenario: Recover after an empty native response

- **WHEN** a Claude reader returns no usable measurements without a provider delay
- **THEN** the next eligible native lease can run after five minutes and ordinary jitter even after earlier failures. Only actual returned windows establish quota

[Source](../../../../../../internal/hub/store/usage_collector.go) · [TestClaudeTemporaryFailureRecovery](../../../../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.retry-temporary","from":"hub-usage.collector-ready","to":"hub-usage.collector-ready","actor":"hub","event":"complete-temporary-native-query","outcome":"ordinary-cadence","expect":{"minimumSeconds":300,"duplicateLease":false,"returnsVerifiedWindows":true},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeTemporaryFailureRecovery","via":["test"],"logs":[],"paths":["internal/hub/store/usage_claude.go","internal/hub/server/usage_collection.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Recover a long local delay on a newly verified profile

- **WHEN** a currently eligible first-party Claude profile on the failed Worker is observed again while an old unavailable delay remains
- **THEN** a current matching subscription can recover after the minimum interval. An absent session, stale proof, cached display label, custom route, passive source or different subscription cannot qualify

[Source](../../../../../../internal/hub/store/usage_collector.go) · [TestClaudeLegacyUnavailableCollectorRecoversOnCurrentInventory](../../../../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.recover-legacy-delay","from":"hub-usage.collector-ready","to":"hub-usage.collector-ready","actor":"hub","event":"check-local-retry-proof","outcome":"current-reader-required","expect":{"legacyDelayRecoverable":true,"retainedLabelSufficient":false,"providerHoldShortened":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeLegacyUnavailableCollectorRecoversOnCurrentInventory","via":["test"],"logs":[],"paths":["internal/hub/store/usage.go","internal/hub/store/usage_read.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Retain the provider deadline on fresh activity

- **WHEN** an otherwise eligible Claude reader returns an explicit retry delay or rate limit and the owner chooses Refresh
- **THEN** a profile update or immediate refresh cannot cause an earlier native request

[Source](../../../../../../internal/hub/store/usage_collector.go) · [TestClaudeTemporaryFailureRecovery](../../../../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.respect-retry","from":"hub-usage.collector-ready","to":"hub-usage.collector-ready","actor":"hub","event":"honor-native-wait","outcome":"deferred","expect":{"earlyLease":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1","op:usage_collector_set"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeTemporaryFailureRecovery","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Ask for fresh profile information without starting a turn

- **WHEN** an owner refreshes Subscriptions, Accounts or Subscription monitors
- **THEN** the Hub requests current local profile information and keeps quota leases separate from the session sample. Refresh never designates a monitor or types into a console

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestSubscriptionsRefreshQueuesQueriesAndScanReportsCached](../../../../../../internal/hub/web/status_checked_test.go)

<!-- transition {"id":"hub-usage.refresh-local-inventory","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"refresh-account-pages","outcome":"separate-queries","expect":{"fresh":true,"inventory":true,"monitor":false},"source":["code:internal/hub/web/page_usage.go","web:POST /usage/{action}","op:usage_collector_set"],"test":"internal/hub/web/status_checked_test.go::TestSubscriptionsRefreshQueuesQueriesAndScanReportsCached","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/server/usage_collection.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Show a recovered limit on an open Accounts page

- **WHEN** a measurement arrives after the Accounts page has been opened
- **THEN** one protected read every minute refreshes both the displayed account table and its notices. It leaves edits in progress alone and does not request another native quota probe

[Source](../../../../../../internal/hub/web/templates/usage.html) · [TestAccountsRefreshesStoredLimitsWithoutAProbe](../../../../../../internal/hub/web/status_checked_test.go)

<!-- transition {"id":"hub-usage.accounts-live-recovery","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"member","event":"read-recovered-account-table","outcome":"observations-only","expect":{"intervalSeconds":60,"nativeRequests":0,"monitorWrites":0},"source":["code:internal/hub/web/templates/usage.html","web:GET /usage"],"test":"internal/hub/web/status_checked_test.go::TestAccountsRefreshesStoredLimitsWithoutAProbe","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/static/usage.js"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Distinguish a scheduled check from rate limiting

- **WHEN** the next account read is in the future
- **THEN** the response shows the eligible time in Warsaw and distinguishes the ordinary schedule from an explicit rate limit

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestAccountRefreshQueuesTheNativeQuotaQuery](../../../../../../internal/hub/web/status_checked_test.go)

<!-- transition {"id":"hub-usage.quota-check-time","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"refresh-one-account","outcome":"schedule-explained","expect":{"ordinaryDelayLabelledRateLimit":false},"source":["code:internal/hub/web/page_usage.go","web:POST /usage/{action}"],"test":"internal/hub/web/status_checked_test.go::TestAccountRefreshQueuesTheNativeQuotaQuery","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Keep a model limit alongside the general limit

- **WHEN** the same account reports a general weekly window and a weekly window for a named model
- **THEN** Subscriptions and Accounts show independent labels and percentages. Each limit keeps its own remaining value, reset and pace. Extra windows remain accessible from Details

[Source](../../../../../../internal/hub/web/templates/usage.html) · [TestUsageQuotaRowsKeepScopeAndValuesTogether](../../../../../../internal/hub/web/usage_limit_rows_test.go)

<!-- transition {"id":"hub-usage.aligned-allowances","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"member","event":"compare-limits","outcome":"separate-scopes","expect":{"generalUsed":7,"modelUsed":2,"generalRemaining":93,"modelRemaining":98},"source":["code:internal/hub/web/templates/usage.html","web:GET /usage"],"test":"internal/hub/web/usage_limit_rows_test.go::TestUsageQuotaRowsKeepScopeAndValuesTogether","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/static/usage.css"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Display both occurrences of an autumn clock hour

- **WHEN** the user compares readings across midnight or either Warsaw daylight saving transition
- **THEN** local time has the correct date and seasonal offset. The two repeated clock readings remain distinguishable and missing dates stay unknown

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageShowsWarsawClock](../../../../../../internal/hub/web/page_usage_test.go)

<!-- transition {"id":"hub-usage.warsaw-clock","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"member","event":"read-usage-date","outcome":"warsaw-civil-time","expect":{"winter":"CET","summer":"CEST","repeatedHourDistinguishable":true},"source":["code:internal/hub/web/page_usage.go","web:GET /usage"],"test":"internal/hub/web/page_usage_test.go::TestUsageShowsWarsawClock","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/ui-extras.js"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->
