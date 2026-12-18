## MODIFIED Requirements

### Requirement: Compare time and forecast consumption for each allowance

The authorized Hub account read SHALL expose elapsed time, time until reset, a relative rate against a uniform budget, and separate consumption forecasts for the next 6, 12 and 24 hours. Each window SHALL keep its own identity, measurement age and reset. The dashboard MUST display the Hub values without recalculating them in the browser.

#### Scenario: Compare predictions with a subscription account read

- **WHEN** a visible subscription has a sufficiently established, measured allowance
- **THEN** the account result and the two account lists show the same countdown, position, relative pace and forecast levels. Green is within budget, amber exceeds the tolerance and red means exhaustion

[Source](../../../../../../internal/hub/store/usage_read.go) · [TestUsageHTTPWindowInsights](../../../../../../internal/hub/server/usage_http_verification_test.go)

<!-- transition {"id":"hub-usage.forecast-reading","actor":"member","event":"compare-allowance-forecast","outcome":"estimate","expect":{"horizons":[6,12,24],"serverCalculated":true},"source":["code:internal/hub/store/usage_read.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/page_usage.go","internal/hub/web/static/usage.css","internal/hub/quota/insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/server/usage_http_verification_test.go::TestUsageHTTPWindowInsights","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["estimate","withheld"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Avoid forecasts across a reset or without evidence

- **WHEN** a horizon reaches a reset, a reading is stale, too early or missing, or timing is invalid
- **THEN** the measurement-based forecast gives the reason and no numeric estimate. Any estimate from a repeated native check is a separate, labelled assumption. No zero is inferred. A full valid window stays exhausted until reset

[Source](../../../../../../internal/hub/quota/insights.go) · [TestInsightBoundaries](../../../../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.forecast-held","actor":"member","event":"compare-allowance-forecast","outcome":"withheld","expect":{"crossesReset":false,"inferredValues":0},"source":["code:internal/hub/quota/insights.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/quota/insights_test.go::TestInsightBoundaries","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["estimate","withheld"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Adapt projections to recent consumption

- **WHEN** a second measurement belongs to the same source, plan and allowance cycle
- **THEN** the Hub combines the rate over the cycle with a bounded recent trend. A single burst influences the nearer horizon most

[Source](../../../../../../internal/hub/quota/insights.go) · [TestRecentTrendDampensBursts](../../../../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.forecast-trend","actor":"member","event":"measure-quota-trend","outcome":"updated","expect":{"rawHistory":false,"decayHours":6},"source":["code:internal/hub/quota/insights.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/quota/insights_test.go::TestRecentTrendDampensBursts","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["updated","isolated"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Reset the trend at an evidence boundary

- **WHEN** the account, plan, source, measurement sequence or reset changes incompatibly
- **THEN** the next valid forecast uses the new cycle average without carrying a trend from other observations

[Source](../../../../../../internal/hub/quota/insights.go) · [TestTrendIsolation](../../../../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.forecast-isolation","actor":"member","event":"measure-quota-trend","outcome":"isolated","expect":{"crossAccount":false,"crossWindow":false},"source":["code:internal/hub/quota/insights.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/quota/insights_test.go::TestTrendIsolation","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["updated","isolated"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

## ADDED Requirements

### Requirement: Distinguish an unchanged native allowance from an absent reading

The Hub SHALL keep recent matching native replies separate from measured quota. Only the active authorized source and exact returned allowance may supply a conditional estimate. An ordinary report, redraw or login MUST NOT create this evidence. A repeat MUST NOT advance the measurement time, coverage, measured history, prompt authority, collector schedule or delivery hold.

#### Scenario: Remember only the returned allowances

- **WHEN** a successful native check repeats a weekly limit but omits another allowance
- **THEN** the Hub keeps a separate check for the matching weekly amount only. A matching passive redraw can retain that evidence but cannot create it. A missing, failed or rejected lower balance cannot confirm usage

[Source](../../../../../../internal/hub/store/usage_native_checks.go) · [TestUsageNativeChecksTrackOnlyReturnedWindows](../../../../../../internal/hub/store/usage_native_checks_test.go)

<!-- transition {"id":"hub-usage.native-recheck","actor":"hub","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible","event":"native-balance-reply","outcome":"matched","requires":["matched","invalid","source"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"advancesMeasurement":false,"omittedConfirmed":false},"source":["code:internal/hub/store/usage_native_checks.go","migration:hub/0071_usage_native_checks","feature:usage.claude_quota.v1","op:worker_usage"],"paths":["internal/hub/store/usage_collector.go","internal/hub/store/migrations/0071_usage_native_checks.sql","internal/hub/quota/native.go","internal/hub/store/usage_read.go","internal/hub/store/usage_insights.go"],"test":"internal/hub/store/usage_native_checks_test.go::TestUsageNativeChecksTrackOnlyReturnedWindows","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Reject an unsuitable native response

- **WHEN** the reply has the wrong timing, comes from an expired claim or lacks the original measurement contract
- **THEN** the Hub does not infer a recent check from its own clock, an ordinary Worker report or the account probe timestamp

[Source](../../../../../../internal/hub/store/usage_native_checks.go) · [TestUsageNativeChecksRejectInvalidReceipts](../../../../../../internal/hub/store/usage_native_checks_test.go)

<!-- transition {"id":"hub-usage.native-receipt","actor":"hub","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible","event":"native-balance-reply","outcome":"invalid","requires":["matched","invalid","source"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"reconstructed":false},"source":["code:internal/hub/store/usage_native_checks.go","migration:hub/0071_usage_native_checks","feature:usage.claude_quota.v1","op:worker_usage"],"paths":["internal/hub/store/usage_collector.go","internal/hub/store/migrations/0071_usage_native_checks.sql","internal/hub/quota/native.go","internal/hub/store/usage_read.go","internal/hub/store/usage_insights.go"],"test":"internal/hub/store/usage_native_checks_test.go::TestUsageNativeChecksRejectInvalidReceipts","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Constrain evidence to the current source

- **WHEN** a Worker changes owner, an owner changes their preferred source or a Worker filter excludes the native reader
- **THEN** evidence from the unavailable or former source cannot be used. The existing account visibility and ordinary passive readings remain independently scoped

[Source](../../../../../../internal/hub/store/usage_native_checks.go) · [TestUsageNativeChecksFollowAuthorizedActiveSource](../../../../../../internal/hub/store/usage_native_checks_test.go)

<!-- transition {"id":"hub-usage.native-provenance","actor":"hub","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible","event":"native-balance-reply","outcome":"source","requires":["matched","invalid","source"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"crossOwner":false,"crossWorkerHistory":false},"source":["code:internal/hub/store/usage_native_checks.go","migration:hub/0071_usage_native_checks","feature:usage.claude_quota.v1","op:worker_usage"],"paths":["internal/hub/store/usage_collector.go","internal/hub/store/migrations/0071_usage_native_checks.sql","internal/hub/quota/native.go","internal/hub/store/usage_read.go","internal/hub/store/usage_insights.go"],"test":"internal/hub/store/usage_native_checks_test.go::TestUsageNativeChecksFollowAuthorizedActiveSource","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Compare an unchanged balance on its own clock

- **WHEN** an exact current native response repeats a value measured more than fifteen minutes ago
- **THEN** the conditional projection assumes the reported balance at check time and stops at reset. Its timeline stays separate from the measured forecast, quota watermark and fresh mean

[Source](../../../../../../internal/hub/quota/native.go) · [TestNativeCheckIsSeparateFromAQuotaMeasurement](../../../../../../internal/hub/quota/native_test.go)

<!-- transition {"id":"hub-usage.native-conditional","actor":"hub","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","event":"native-balance-estimate","outcome":"estimated","requires":["estimated","withheld","reported"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"conditional":true,"activeMinutes":15},"source":["code:internal/hub/quota/native.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/quota/history.go","internal/hub/store/usage_insights.go","internal/hub/store/usage_native_checks.go","internal/ops/usage_overview.go"],"test":"internal/hub/quota/native_test.go::TestNativeCheckIsSeparateFromAQuotaMeasurement","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Refuse a projection when its support changes

- **WHEN** an account, plan, cycle, scope, amount, unit or source differs, or the check is too old or in the future
- **THEN** the response supplies no conditional estimate for that allowance

[Source](../../../../../../internal/hub/quota/native.go) · [TestNativeCheckCannotCrossEvidenceBoundaries](../../../../../../internal/hub/quota/native_test.go)

<!-- transition {"id":"hub-usage.native-conditional-absent","actor":"hub","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","event":"native-balance-estimate","outcome":"withheld","requires":["estimated","withheld","reported"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"unverifiedEstimate":false},"source":["code:internal/hub/quota/native.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/quota/history.go","internal/hub/store/usage_insights.go","internal/hub/store/usage_native_checks.go","internal/ops/usage_overview.go"],"test":"internal/hub/quota/native_test.go::TestNativeCheckCannotCrossEvidenceBoundaries","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Compare only like native checks

- **WHEN** an authorized pair of returned balances is available for a previous-hour interval
- **THEN** the Hub can compare reported values over their true interval. An identical balance indicates no reported change and never establishes zero actual spending. Newly introduced or missing windows have no transferred history

[Source](../../../../../../internal/hub/quota/native.go) · [TestNativeHistoryUsesOnlyMatchingReports](../../../../../../internal/hub/quota/native_test.go)

<!-- transition {"id":"hub-usage.native-comparisons","actor":"hub","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","event":"native-balance-estimate","outcome":"reported","requires":["estimated","withheld","reported"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"observedZeroInferred":false},"source":["code:internal/hub/quota/native.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/quota/history.go","internal/hub/store/usage_insights.go","internal/hub/store/usage_native_checks.go","internal/ops/usage_overview.go"],"test":"internal/hub/quota/native_test.go::TestNativeHistoryUsesOnlyMatchingReports","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Keep the check and measurement visible

- **WHEN** a native recheck provides estimates and historical comparisons across a clock change
- **THEN** both dates follow Warsaw time and the forecast identifies its assumption. A repeated balance has no measured zero. When matching evidence disappears the older measurement remains visible

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageConditionalEstimateKeepsBothDates](../../../../../../internal/hub/web/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.native-explanation","actor":"hub","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","event":"read-native-balance","outcome":"labelled","requires":["labelled","resumed","scoped","hidden"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"zone":"Europe/Warsaw","independentClocks":true},"source":["code:internal/hub/web/page_usage.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/quota/native.go","internal/hub/store/usage_native_checks.go","internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/web/usage_forecast.go","internal/hub/web/static/usage.css"],"test":"internal/hub/web/usage_native_check_test.go::TestUsageConditionalEstimateKeepsBothDates","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Retain the reported comparison after a new measurement

- **WHEN** a new measured balance lacks a measured comparison for one of the previous-hour intervals
- **THEN** the dashboard can use a labelled comparison from that allowance’s native replies for the missing interval. A measured comparison takes precedence. The API keeps both sources distinct

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageReactivatedBalanceKeepsReportedHistory](../../../../../../internal/hub/web/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.native-reactivated","actor":"hub","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","event":"read-native-balance","outcome":"resumed","requires":["labelled","resumed","scoped","hidden"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"preferMeasured":true,"markReported":true},"source":["code:internal/hub/web/page_usage.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/quota/native.go","internal/hub/store/usage_native_checks.go","internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/web/usage_forecast.go","internal/hub/web/static/usage.css"],"test":"internal/hub/web/usage_native_check_test.go::TestUsageReactivatedBalanceKeepsReportedHistory","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Keep authorized readback consistent with the dashboard

- **WHEN** an owner compares a recently repeated allowance, an omitted one and an old redraw
- **THEN** only the matching allowance has a separate native check. The dashboard identifies the same conditional pace and risk. Existing measured history, coverage and monitor state are unchanged

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageHTTPNativeCheckKeepsMeasurementAndForecastSeparate](../../../../../../internal/hub/server/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.native-readback","actor":"hub","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","event":"read-native-balance","outcome":"scoped","requires":["labelled","resumed","scoped","hidden"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"apiAndViews":true,"updatesMonitor":false},"source":["code:internal/hub/web/page_usage.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/quota/native.go","internal/hub/store/usage_native_checks.go","internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/web/usage_forecast.go","internal/hub/web/static/usage.css"],"test":"internal/hub/server/usage_native_check_test.go::TestUsageHTTPNativeCheckKeepsMeasurementAndForecastSeparate","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Withhold information from a hidden native checker

- **WHEN** an account appears on several Workers and the current viewer or filter excludes the Worker reporting a native balance
- **THEN** the returned account can retain its visible measurement but no check or private history from the other Worker

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageHTTPNativeCheckFollowsAuthorizedWorker](../../../../../../internal/hub/server/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.native-filter","actor":"hub","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","event":"read-native-balance","outcome":"hidden","requires":["labelled","resumed","scoped","hidden"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"privateSourceLeaked":false},"source":["code:internal/hub/web/page_usage.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/quota/native.go","internal/hub/store/usage_native_checks.go","internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/web/usage_forecast.go","internal/hub/web/static/usage.css"],"test":"internal/hub/server/usage_native_check_test.go::TestUsageHTTPNativeCheckFollowsAuthorizedWorker","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->
