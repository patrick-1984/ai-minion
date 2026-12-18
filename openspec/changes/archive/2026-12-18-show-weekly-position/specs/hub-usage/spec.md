## ADDED Requirements

### Requirement: Show the current position in each subscription week

The Hub SHALL overlay a small red vertical marker on every visible weekly subscription bar whose reported duration and reset define a current seven-day window. The marker SHALL represent elapsed time independently of consumed quota. The Hub MUST preserve the usage values and status of each allowance.

#### Scenario: Locate the current instant on each weekly bar

- **WHEN** a member compares weekly allowances with distinct reset times in Subscriptions or Accounts
- **THEN** the red marker is positioned at the elapsed fraction of each allowance's own seven days using the Hub clock. A later page refresh moves the marker independently of the measured fill

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageWeeklyMarkersFollowEachAllowance](../../../../../../internal/hub/web/usage_limit_rows_test.go)

<!-- transition {"id":"hub-usage.week-position","actor":"member","event":"compare-weekly-position","outcome":"position","expect":{"windowHours":168,"perAllowance":true,"consumedValueUnchanged":true},"source":["code:internal/hub/web/page_usage.go","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css","internal/ops/usage.go"],"test":"internal/hub/web/usage_limit_rows_test.go::TestUsageWeeklyMarkersFollowEachAllowance","via":["test"],"logs":[],"noLog":"The browser presents existing usage data and a calculated time position. No new event is emitted.","stay":"Keep the allowance visible while the next page refresh is pending.","requires":["position","unavailable"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Omit markers without a current weekly window

- **WHEN** a displayed allowance has no known reset or duration, starts in the future, has expired or covers a different period
- **THEN** the Hub draws no weekly marker for that allowance and retains the ordinary eligibility and labels for its usage bar

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageWeeklyMarkersFollowEachAllowance](../../../../../../internal/hub/web/usage_limit_rows_test.go)

<!-- transition {"id":"hub-usage.week-unavailable","actor":"member","event":"compare-weekly-position","outcome":"unavailable","expect":{"markerVisible":false},"source":["code:internal/hub/web/page_usage.go","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css","internal/ops/usage.go"],"test":"internal/hub/web/usage_limit_rows_test.go::TestUsageWeeklyMarkersFollowEachAllowance","via":["test"],"logs":[],"noLog":"The browser presents existing usage data and a calculated time position. No new event is emitted.","stay":"Keep the allowance visible while the next page refresh is pending.","requires":["position","unavailable"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Compare time and forecast consumption for each allowance

The authorized Hub account read SHALL expose elapsed time, time until reset, a relative rate against a uniform budget, and separate consumption forecasts for the next 6, 12 and 24 hours. Each window SHALL keep its own identity, measurement age and reset. The dashboard MUST display the Hub values without recalculating them in the browser.

#### Scenario: Compare predictions with a subscription account read

- **WHEN** a visible subscription has a sufficiently established, measured allowance
- **THEN** the account result and the two account lists show the same countdown, position, relative pace and forecast levels. Green is within budget, amber exceeds the tolerance and red means exhaustion

[Source](../../../../../../internal/hub/store/usage_read.go) · [TestUsageHTTPWindowInsights](../../../../../../internal/hub/server/usage_http_verification_test.go)

<!-- transition {"id":"hub-usage.forecast-reading","actor":"member","event":"compare-allowance-forecast","outcome":"estimate","expect":{"horizons":[6,12,24],"serverCalculated":true},"source":["code:internal/hub/store/usage_read.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/page_usage.go","internal/hub/web/static/usage.css","internal/hub/quota/insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/server/usage_http_verification_test.go::TestUsageHTTPWindowInsights","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["estimate","withheld"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Avoid forecasts across a reset or without evidence

- **WHEN** a horizon reaches a reset, a reading is stale, too early or missing, or timing is invalid
- **THEN** the Hub reports the reason instead of a predicted percentage. No zero is inferred. A full valid window stays exhausted until reset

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

### Requirement: Give a dated fallback for account averages

An average SHALL include only fresh reported percentages when any are available. With no fresh reading in a group, the Hub SHALL present a separately identified last-known mean, count and measurement dates from valid observations in still-open cycles. It MUST preserve the coverage counts.

#### Scenario: Offer a separate last-known mean

- **WHEN** every usable reading in a comparable group is stale
- **THEN** the authorized overview exposes the last-known mean with its own contributors and the page labels their dates in Warsaw time. Fresh data remains separate and hidden accounts stay hidden

[Source](../../../../../../internal/ops/usage_overview.go) · [TestUsageHTTPLastKnownAveragesKeepScopeAndFreshMean](../../../../../../internal/hub/server/usage_http_verification_test.go)

<!-- transition {"id":"hub-usage.mean-last-known","actor":"member","event":"read-allowance-mean","outcome":"dated","expect":{"label":"Last known","freshOnly":true},"source":["code:internal/ops/usage_overview.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/page_usage.go","internal/hub/web/static/usage.css","internal/hub/store/usage_read.go"],"test":"internal/hub/server/usage_http_verification_test.go::TestUsageHTTPLastKnownAveragesKeepScopeAndFreshMean","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["dated","absent"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Omit readings from an earlier allowance

- **WHEN** all old observations lack a usable current interval
- **THEN** no last-known mean is supplied. Expired synthetic zeros and missing values stay out of the computation

[Source](../../../../../../internal/ops/usage_overview.go) · [TestUsageSummaryLastKnownWithinMeasuredCycle](../../../../../../internal/ops/usage_overview_test.go)

<!-- transition {"id":"hub-usage.mean-no-current","actor":"member","event":"read-allowance-mean","outcome":"absent","expect":{"inferredValues":0},"source":["code:internal/ops/usage_overview.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/store/usage_read.go"],"test":"internal/ops/usage_overview_test.go::TestUsageSummaryLastKnownWithinMeasuredCycle","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["dated","absent"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Arrange the viewer’s account lists

The Hub SHALL expose editing of private account names and numeric positions on both Subscriptions and Accounts. Native account identity SHALL stay visible. A compact Worker identifier MUST expose the full authorized name. Numeric order applies before pagination and a temporary header sort can be cleared.

#### Scenario: Rename or number an account from either list

- **WHEN** a signed-in viewer saves a private display name or order
- **THEN** both lists preserve the original login and show the private preference in the filtered view. Other viewers do not receive that preference

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageAccountDisplaySettingsOnBothPages](../../../../../../internal/hub/web/usage_display_order_test.go)

<!-- transition {"id":"hub-usage.edit-display","actor":"member","event":"arrange-accounts","outcome":"saved","expect":{"viewerScoped":true,"consoleGrants":0},"source":["code:internal/hub/web/page_usage.go","op:usage_account_set","web:POST /usage/{action}"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css","internal/hub/store/usage_buckets.go","internal/hub/web/static/ui-extras.js"],"test":"internal/hub/web/usage_display_order_test.go::TestUsageAccountDisplaySettingsOnBothPages","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["saved","paged"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Page through numbered accounts before automatic ones

- **WHEN** a list contains positive positions, ties, zeros and unset positions
- **THEN** the Hub sorts ascending by position with account ID ties. Zero and unset rows follow numbered rows and the same ordering applies to every page

[Source](../../../../../../internal/hub/store/usage_read.go) · [TestUsageAccountDisplayOrderCursor](../../../../../../internal/hub/web/usage_display_order_test.go)

<!-- transition {"id":"hub-usage.order-accounts","actor":"member","event":"arrange-accounts","outcome":"paged","expect":{"unsetLast":true,"maxPosition":1000000},"source":["code:internal/hub/store/usage_read.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go"],"test":"internal/hub/web/usage_display_order_test.go::TestUsageAccountDisplayOrderCursor","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["saved","paged"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Clear a temporary header sort

- **WHEN** a viewer returns to saved account order after a temporary column sort
- **THEN** the current response order is restored, the other table stays as it was and a later refresh keeps the saved order

[Source](../../../../../../internal/hub/web/static/ui-extras.js) · [TestUsageRestoreSavedAccountOrder](../../../../../../internal/hub/web/usage_display_order_test.go)

<!-- transition {"id":"hub-usage.restore-account-order","actor":"member","event":"restore-order","outcome":"restored","expect":{"scope":"one-table"},"source":["code:internal/hub/web/static/ui-extras.js","web:GET /usage"],"paths":["internal/hub/web/testdata/usage_saved_order_test.js","internal/hub/web/templates/usage.html"],"test":"internal/hub/web/usage_display_order_test.go::TestUsageRestoreSavedAccountOrder","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["restored"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Refresh visible readings without losing the comparison

The Hub SHALL reload the requested Usage data in place after manual refresh and retain open read-only account averages. A delayed collector response SHALL have bounded follow-up reads. Refresh MUST protect an unfinished edit and keep the query filters.

#### Scenario: Refresh expanded account averages

- **WHEN** a viewer requests a refresh while comparing expanded averages
- **THEN** the data reloads after the action settles and the comparison stays open. Older responses cannot overwrite it and any follow-up reads use the stored results

[Source](../../../../../../internal/hub/web/static/usage.js) · [TestUsageInteractionScript](../../../../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.refresh-visible","actor":"member","event":"reload-usage","outcome":"updated","expect":{"reloadNeeded":false,"maxFollowUps":3},"source":["code:internal/hub/web/static/usage.js","web:POST /usage/{action}","web:GET /usage"],"paths":["internal/hub/web/testdata/usage_table_test.js","internal/hub/web/templates/usage.html","internal/hub/web/page_usage.go"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageInteractionScript","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["updated","limited"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Wait only for accepted quota requests

- **WHEN** a native collector reports a future eligibility deadline
- **THEN** the response shows when to try again, reloads the latest stored measurements and does not initiate a follow-up series

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestAccountRefreshQueuesTheNativeQuotaQuery](../../../../../../internal/hub/web/status_checked_test.go)

<!-- transition {"id":"hub-usage.refresh-eligibility","actor":"member","event":"reload-usage","outcome":"limited","expect":{"extraCollectorCalls":0},"source":["code:internal/hub/web/page_usage.go","web:POST /usage/{action}"],"paths":["internal/hub/web/static/usage.js","internal/hub/web/templates/usage.html"],"test":"internal/hub/web/status_checked_test.go::TestAccountRefreshQueuesTheNativeQuotaQuery","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["updated","limited"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Separate current position, prior spending and aggregate coverage

For each authorized subscription the Hub SHALL supply a signed point difference and relative rate at the measurement. It MUST use only observations from the same allowance and source for historical spending. The overview SHALL count each account once and report running-session input and output tokens independently with coverage. The web view MUST distinguish an older measurement from an expired cycle.

#### Scenario: Count each subscription once by its most pressing allowance

- **WHEN** a filtered overview contains accounts with several limits
- **THEN** each account contributes one status across the entire scope, independently of account paging. The Worker identifier remains unambiguous

[Source](../../../../../../internal/hub/quota/history.go) · [TestBudgetSummaryCountsOnlyOnce](../../../../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.budget-snapshot","actor":"member","event":"read-usage-budget","outcome":"scoped","expect":{"oneStatusPerAccount":true},"source":["code:internal/hub/quota/history.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/quota/worker.go","internal/ops/usage_overview.go"],"test":"internal/hub/quota/insights_test.go::TestBudgetSummaryCountsOnlyOnce","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["scoped","paged"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Include the projection in the account page budget

- **WHEN** a list with many allowance comparisons exceeds the response budget
- **THEN** the Hub includes complete account rows only, returning the last included cursor so no account is lost

[Source](../../../../../../internal/hub/store/usage_insights.go) · [TestUsageInsightsByteLimitCursorIncludesEveryAccount](../../../../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.budget-pages","actor":"member","event":"read-usage-budget","outcome":"paged","expect":{"completeRows":true},"source":["code:internal/hub/store/usage_insights.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/store/usage_read.go","internal/hub/quota/insights.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageInsightsByteLimitCursorIncludesEveryAccount","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["scoped","paged"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Measure the preceding hours separately

- **WHEN** a valid reading has a comparable earlier endpoint within ten minutes of the requested start
- **THEN** the Hub reports the actual measurement times, observed and expected changes, signed difference in percentage points and relative rate for the measured span. A positive difference means faster consumption

[Source](../../../../../../internal/hub/quota/history.go) · [TestLookbacksUseMeasuredIntervals](../../../../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.budget-hours","actor":"member","event":"read-usage-history","outcome":"observed","expect":{"hours":[1,6,12,24],"toleranceMinutes":10,"maximumPoints":146},"source":["code:internal/hub/quota/history.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/store/usage_insights.go","internal/hub/quota/insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/quota/insights_test.go::TestLookbacksUseMeasuredIntervals","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["observed","gap","redraw"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Do not invent a baseline from a carried allowance

- **WHEN** the first report in a new source session carries an older reading belonging to the prior one
- **THEN** the previous source cannot seed its history. Two genuine current-source measurements establish a new comparison

[Source](../../../../../../internal/hub/quota/insights.go) · [TestUsageInsightsCarriedWindowCannotSeedAnotherSession](../../../../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.budget-gap","actor":"member","event":"read-usage-history","outcome":"gap","expect":{"crossSource":false},"source":["code:internal/hub/quota/insights.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/history.go","internal/hub/store/usage_insights.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageInsightsCarriedWindowCannotSeedAnotherSession","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["observed","gap","redraw"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Withhold forecasts after an unverified status line redraw

- **WHEN** an older status line simply repeats the last value without a matching process binding
- **THEN** the Hub keeps the observation date, supplies no artificial zero-spend interval and withholds a live estimate

[Source](../../../../../../internal/ops/usage_windows_merge.go) · [TestUsageInsightsLegacyRedrawKeepsMeasurementAge](../../../../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.budget-redraw","actor":"member","event":"read-usage-history","outcome":"redraw","expect":{"freshened":false},"source":["code:internal/ops/usage_windows_merge.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/history.go","internal/hub/store/usage_collector.go","internal/hub/quota/insights.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageInsightsLegacyRedrawKeepsMeasurementAge","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["observed","gap","redraw"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Label older observations and the time of prior spending

- **WHEN** a more recent general allowance arrives while another model allowance ages
- **THEN** both lists and the account API keep the measurement clocks separate. The older measurement shows its age and the general allowance has matching signed differences, risk levels and times

[Source](../../../../../../internal/hub/web/usage_forecast.go) · [TestUsageHTTPWindowInsights](../../../../../../internal/hub/server/usage_http_verification_test.go)

<!-- transition {"id":"hub-usage.budget-labels","actor":"member","event":"distinguish-usage-age","outcome":"older","expect":{"perWindow":true,"observedVsPredicted":true},"source":["code:internal/hub/web/usage_forecast.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/page_usage.go","internal/hub/web/static/usage.css","internal/hub/quota/history.go","internal/hub/store/usage_insights.go"],"test":"internal/hub/server/usage_http_verification_test.go::TestUsageHTTPWindowInsights","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["older","reset","future"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Label an expired allowance separately

- **WHEN** the reported reset is at or before the Hub time
- **THEN** Details identifies the reset, and the old reading contributes no current pace or projection

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageMidweekPaceLabelsAndNullableDisplay](../../../../../../internal/hub/web/usage_quota_boundary_test.go)

<!-- transition {"id":"hub-usage.budget-reset","actor":"member","event":"distinguish-usage-age","outcome":"reset","expect":{"rollForward":false},"source":["code:internal/hub/web/page_usage.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/quota/history.go"],"test":"internal/hub/web/usage_quota_boundary_test.go::TestUsageMidweekPaceLabelsAndNullableDisplay","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["older","reset","future"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Treat clock skew as unknown

- **WHEN** a reported measurement lies ahead of the Hub clock
- **THEN** the measurement receives no pace and does not contribute to a fresh mean

[Source](../../../../../../internal/hub/quota/history.go) · [TestFutureReadingHasNoBudgetOrMean](../../../../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.budget-future","actor":"member","event":"distinguish-usage-age","outcome":"future","expect":{"known":false},"source":["code:internal/hub/quota/history.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/usage_overview.go","internal/hub/web/page_usage.go"],"test":"internal/hub/quota/insights_test.go::TestFutureReadingHasNoBudgetOrMean","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["older","reset","future"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Count reported tokens in scope

- **WHEN** the member filters a Usage overview by Worker or bucket
- **THEN** the latest cumulative input and output counters of the selected running sessions contribute once each. The result names the contributing counts, with no sum of hourly snapshots

[Source](../../../../../../internal/hub/store/usage_tokens.go) · [TestUsageOverviewTokensFollowLiveSessionScope](../../../../../../internal/hub/store/usage_tokens_test.go)

<!-- transition {"id":"hub-usage.budget-tokens","actor":"member","event":"summarize-active-tokens","outcome":"reported","expect":{"endedIncluded":false},"source":["code:internal/hub/store/usage_tokens.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage_tokens.go","internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html"],"test":"internal/hub/store/usage_tokens_test.go::TestUsageOverviewTokensFollowLiveSessionScope","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["reported","unknown"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Keep missing counters and overflow separate from zero

- **WHEN** one direction is unreported or exceeds the counter range
- **THEN** that total stays null with its own coverage and overflow flag while a reported zero remains visible

[Source](../../../../../../internal/hub/store/usage_tokens.go) · [TestUsageOverviewTokensKeepZeroMissingAndOverflowDistinct](../../../../../../internal/hub/store/usage_tokens_test.go)

<!-- transition {"id":"hub-usage.budget-absent","actor":"member","event":"summarize-active-tokens","outcome":"unknown","expect":{"unknownIsZero":false},"source":["code:internal/hub/store/usage_tokens.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage_tokens.go","internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html"],"test":"internal/hub/store/usage_tokens_test.go::TestUsageOverviewTokensKeepZeroMissingAndOverflowDistinct","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["reported","unknown"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->
