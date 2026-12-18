## MODIFIED Requirements

### Requirement: Project consumption immediately before the current reset

The Hub SHALL calculate a separate end-of-period estimate for each authorized subscription allowance. It MUST prefer the most recent comparable six hours, then the nearest other interval, then the cycle average, and name the basis. It MUST retain the existing three forward horizons and their reset rules. The reset target is the instant just before the provider starts a new period. Never carry a rate between accounts, sources, plans, allowances or cycles.

#### Scenario: Extrapolate the last six hours through the reset

- **WHEN** two fresh or historical readings establish a six-hour rate ending at a current balance
- **THEN** the current share plus the change in percentage points times the time from the later observation to reset divided by the observed interval gives the projected demand. Calculation uses unrounded inputs and the actual endpoints. Usage stops at 100%, while demand may exceed 100%

[Source](../../../internal/hub/quota/history.go) · [TestResetForecastMeasured](../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.reset-projection","actor":"member","event":"estimate-before-reset","outcome":"computed","requires":["computed","substituted","withheld","qualified","isolated"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"lookbackHours":6,"capsUsage":true,"includesUncappedDemand":true},"source":["code:internal/hub/quota/history.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/quota/insights_test.go::TestResetForecastMeasured","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Substitute the nearest interval or the cycle average when six hours are missing

- **WHEN** a current balance has no checkpoint within ten minutes of six hours back, because the allowance is short, the source is new or reporting paused
- **THEN** the estimate uses the retained earlier reading of the same cycle whose distance from the endpoint is closest to six hours as a ratio, shorter or longer, at least one hour or 5% of the cycle apart. The longer interval wins an equal ratio. Without any such reading it uses the current balance divided by the time since the cycle started. The result is marked as not six hours, names its basis as nearest interval or cycle average, and reports the actual start, end and coverage. An allowance that shows fixed-horizon forecasts from its own reading therefore also shows a value at reset. A balance that the merge took from another source keeps its history there, so the merged row withholds a measured cycle average for it

[Source](../../../internal/hub/quota/history.go) · [TestResetForecastNearestInterval](../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.reset-fallback","actor":"member","event":"estimate-before-reset","outcome":"substituted","requires":["computed","substituted","withheld","qualified","isolated"],"guard":"No checkpoint lies within ten minutes of six hours before the reading.","stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"bases":["six_hours","nearest_interval","cycle_average"],"marksOtherBasis":true,"inferredZeros":0},"source":["code:internal/hub/quota/history.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/insights.go","internal/ops/hub_usage.go","internal/hub/web/usage_forecast.go"],"test":"internal/hub/quota/insights_test.go::TestResetForecastNearestInterval","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Bound the evidence and withhold misleading estimates

- **WHEN** the reading falls in the first hour or first 5% of its cycle, whichever is shorter, the period has ended, the reading is too old or evidence is invalid
- **THEN** the nearest valid checkpoint within ten minutes of the six-hour target may establish full coverage. An earlier point from another cycle, with a higher balance or closer than the minimum interval never supplies a rate. Early, stale, expired or unknown evidence gives a reason without a number. A current exhausted allowance without a comparable interval stays at 100% without a fabricated interval

[Source](../../../internal/hub/quota/history.go) · [TestResetForecastBoundaries](../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.reset-bounds","actor":"member","event":"estimate-before-reset","outcome":"withheld","requires":["computed","substituted","withheld","qualified","isolated"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"boundaryToleranceMinutes":10,"usesActualCoverage":true,"inferredZeros":0},"source":["code:internal/hub/quota/history.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/quota/insights_test.go::TestResetForecastBoundaries","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Keep reported changes and assumptions distinct from measurements

- **WHEN** the same allowance has a qualifying native reading and a measured history, possibly with different coverage
- **THEN** six-hour intervals take priority over other intervals, and any interval over the cycle average. Comparable direct measurements win ties. Between two other intervals the one nearer to six hours provides the input. A cached reply can support only a conditional forecast. Neither the measurement clock nor the measured comparisons change

[Source](../../../internal/hub/quota/native.go) · [TestResetForecastSelectsQualifiedEvidence](../../../internal/hub/quota/native_test.go)

<!-- transition {"id":"hub-usage.reset-qualified","actor":"member","event":"estimate-before-reset","outcome":"qualified","requires":["computed","substituted","withheld","qualified","isolated"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"preservesMeasurement":true,"conditionalMarked":true},"source":["code:internal/hub/quota/native.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/history.go","internal/hub/quota/insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/quota/native_test.go::TestResetForecastSelectsQualifiedEvidence","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Resolve only authorized data for each allowance

- **WHEN** stored observations are merged for a permitted account and source
- **THEN** the Hub resolves the forecast from that allowance's own comparable history and any matching authorized native check. Another Worker or unrelated period cannot supply the rate

[Source](../../../internal/hub/store/usage_insights.go) · [TestUsageResetForecastStoredSelection](../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.reset-isolation","actor":"member","event":"estimate-before-reset","outcome":"isolated","requires":["computed","substituted","withheld","qualified","isolated"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"borrowsHistory":false},"source":["code:internal/hub/store/usage_insights.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/store/usage_native_checks.go","internal/hub/quota/insights.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageResetForecastStoredSelection","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->
