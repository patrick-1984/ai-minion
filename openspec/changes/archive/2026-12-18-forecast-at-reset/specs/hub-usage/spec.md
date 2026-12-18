## ADDED Requirements

### Requirement: Project consumption immediately before the current reset

The Hub SHALL calculate a separate end-of-period estimate from the most recent comparable six hours for each authorized subscription allowance. It MUST retain the existing three forward horizons and their reset rules. The reset target is the instant just before the provider starts a new period. Never carry a rate between accounts, sources, plans, allowances or cycles.

#### Scenario: Extrapolate the last six hours through the reset

- **WHEN** two fresh or historical readings establish a six-hour rate ending at a current balance
- **THEN** the current share plus the change in percentage points times the time from the later observation to reset divided by the observed interval gives the projected demand. Calculation uses unrounded inputs and the actual endpoints. Usage stops at 100%, while demand may exceed 100%

[Source](../../../../../../internal/hub/quota/history.go) · [TestResetForecastMeasured](../../../../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.reset-projection","actor":"member","event":"estimate-before-reset","outcome":"computed","requires":["computed","withheld","qualified","isolated"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"lookbackHours":6,"capsUsage":true,"includesUncappedDemand":true},"source":["code:internal/hub/quota/history.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/quota/insights_test.go::TestResetForecastMeasured","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Bound the evidence and withhold misleading estimates

- **WHEN** the ideal six-hour checkpoint is missing, the allowance has less history, the period has ended or evidence is invalid
- **THEN** the nearest valid checkpoint within ten minutes of the target may establish full coverage. Otherwise a shorter observed interval starts with the oldest eligible point in the last six hours. It is labelled partial and requires at least one hour or 5% of the cycle, whichever is shorter. Insufficient, stale, expired or unknown evidence gives a reason without a number. A current exhausted allowance stays at 100% without a fabricated interval

[Source](../../../../../../internal/hub/quota/history.go) · [TestResetForecastBoundaries](../../../../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.reset-bounds","actor":"member","event":"estimate-before-reset","outcome":"withheld","requires":["computed","withheld","qualified","isolated"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"boundaryToleranceMinutes":10,"usesActualCoverage":true,"inferredZeros":0},"source":["code:internal/hub/quota/history.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/quota/insights_test.go::TestResetForecastBoundaries","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Keep reported changes and assumptions distinct from measurements

- **WHEN** the same allowance has a qualifying native reading and a measured history, possibly with different coverage
- **THEN** full intervals take priority over partial intervals. Comparable direct measurements win ties. A longer eligible partial interval can provide the input when full coverage is absent. A cached reply can support only a conditional forecast. Neither the measurement clock nor the measured comparisons change

[Source](../../../../../../internal/hub/quota/native.go) · [TestResetForecastSelectsQualifiedEvidence](../../../../../../internal/hub/quota/native_test.go)

<!-- transition {"id":"hub-usage.reset-qualified","actor":"member","event":"estimate-before-reset","outcome":"qualified","requires":["computed","withheld","qualified","isolated"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"preservesMeasurement":true,"conditionalMarked":true},"source":["code:internal/hub/quota/native.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/history.go","internal/hub/quota/insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/quota/native_test.go::TestResetForecastSelectsQualifiedEvidence","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Resolve only authorized data for each allowance

- **WHEN** stored observations are merged for a permitted account and source
- **THEN** the Hub resolves the forecast from that allowance's own comparable history and any matching authorized native check. Another Worker or unrelated period cannot supply the rate

[Source](../../../../../../internal/hub/store/usage_insights.go) · [TestUsageResetForecastStoredSelection](../../../../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.reset-isolation","actor":"member","event":"estimate-before-reset","outcome":"isolated","requires":["computed","withheld","qualified","isolated"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"borrowsHistory":false},"source":["code:internal/hub/store/usage_insights.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/store/usage_native_checks.go","internal/hub/quota/insights.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageResetForecastStoredSelection","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Compare the same reset result in the dashboard and the account API

An authorized account response SHALL expose the resolved reset forecast separately from the forward forecasts. Both lists MUST display this value without a browser-side projection or extra provider request. Details SHALL distinguish the endpoint, the time covered and the limits of the estimate.

#### Scenario: Read a projected finish even when every fixed horizon crosses the reset

- **WHEN** the allowance went from 20% to 32% over six hours and resets ninety minutes after the later reading
- **THEN** the scoped account API and both lists report 35% at reset. Each ordinary horizon reports a reset. A different owner without qualifying history cannot read the first owner's forecast. No new Worker request is opened

[Source](../../../../../../internal/hub/store/usage_insights.go) · [TestUsageHTTPResetForecast](../../../../../../internal/hub/server/usage_http_verification_test.go)

<!-- transition {"id":"hub-usage.reset-readback","actor":"member","event":"compare-reset-forecast","outcome":"returned","requires":["returned","displayed","explained"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"usedPercent":35,"horizons":[6,12,24],"workerCalls":0},"source":["code:internal/hub/store/usage_insights.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","docs/api/openapi.json","research/minion-usage/openapi.json","internal/hub/web/templates/usage.html"],"test":"internal/hub/server/usage_http_verification_test.go::TestUsageHTTPResetForecast","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: See the estimate in both account lists

- **WHEN** the member scans Subscriptions or Accounts with more than one allowance
- **THEN** each forecast has a separate At reset value adjacent to the existing estimates. Over-cap demand is distinguishable from available usage. Details retains each allowance's own explanation

[Source](../../../../../../internal/hub/web/templates/usage.html) · [TestUsageResetForecastListsAndDetails](../../../../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.reset-visible","actor":"member","event":"compare-reset-forecast","outcome":"displayed","requires":["returned","displayed","explained"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"hasResetColumn":true,"extraActions":0},"source":["code:internal/hub/web/templates/usage.html","op:usage_list","web:GET /usage"],"paths":["internal/hub/web/static/usage.css","internal/hub/web/page_usage.go","internal/hub/web/usage_forecast.go"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageResetForecastListsAndDetails","via":["test","browser"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Understand uncertainty without guessing a balance

- **WHEN** an estimate depends on a shorter interval or cached response, or there is no usable estimate
- **THEN** the list and Details distinguish partial coverage, conditional assumptions and absence. Unavailable data cannot look like zero percent used

[Source](../../../../../../internal/hub/web/usage_forecast.go) · [TestUsageResetForecastDisclosesEvidenceAndUnavailableStates](../../../../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.reset-explanation","actor":"member","event":"compare-reset-forecast","outcome":"explained","requires":["returned","displayed","explained"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"conditionalDistinct":true,"missingIsZero":false},"source":["code:internal/hub/web/usage_forecast.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageResetForecastDisclosesEvidenceAndUnavailableStates","via":["test","browser"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Open Usage details from the row

A primary click or tap on the noninteractive part of a Usage row with a detail opener SHALL invoke that row's existing panel. The explicit button and table semantics SHALL remain available for keyboard users. Row activation MUST NOT submit a form, change selections or bypass access.

#### Scenario: Open the current row after sorting or refresh

- **WHEN** a member activates ordinary text or whitespace in a Usage row with a detail button, including a replacement row
- **THEN** the associated panel opens once via that row's own button. It retains its keyboard path and its existing close action

[Source](../../../../../../internal/hub/web/static/usage.js) · [TestUsageInteractionScript](../../../../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.row-details","actor":"member","event":"activate-usage-row","outcome":"opened","requires":["opened","preserved"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"opensCurrentRow":true,"extraActions":0},"source":["code:internal/hub/web/static/usage.js","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css","internal/hub/web/testdata/usage_table_test.js"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageInteractionScript","via":["test","browser"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Preserve independent actions

- **WHEN** the member selects text, uses a modified click, works in bulk mode, activates a link, editor, help control or checkbox, or interacts inside an open panel
- **THEN** only the original interaction applies and no row shortcut is invoked. Rows without a detail action stay inert

[Source](../../../../../../internal/hub/web/static/usage.js) · [TestUsageInteractionScript](../../../../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.row-controls","actor":"member","event":"activate-usage-row","outcome":"preserved","requires":["opened","preserved"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"extraActivations":0,"writes":0},"source":["code:internal/hub/web/static/usage.js","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/testdata/usage_table_test.js"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageInteractionScript","via":["test","browser"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->
