## ADDED Requirements

### Requirement: Export one resolved reset forecast per eligible allowance

Configured Hub metrics SHALL reuse the published reset forecast and existing opaque account and allowance labels. The six-hour lookback MUST NOT be exported as a forward forecast horizon. A missing forecast cannot become zero or a green status.

#### Scenario: Distinguish reset projections from fixed horizons

- **WHEN** an enabled Hub collects an eligible forecast before the next provider reset
- **THEN** the receiver obtains separate capped usage, projected demand, risk and actual coverage when present. The same account, allowance and evidence identifiers as the authorized projection apply. No identity data, additional requests or unbounded labels are introduced

[Source](../../../../../../internal/obs/otel/usage.go) · [TestHubUsageMetricsOTLPResetForecast](../../../../../../internal/hub/server/mod_usage_metrics_test.go)

<!-- transition {"id":"observability.reset-forecast-export","actor":"exporter","event":"collect-reset-forecast","outcome":"collected","requires":["collected","omitted"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"dedicatedSeries":true,"usesOpaqueKeys":true,"providerCalls":0},"source":["code:internal/obs/otel/usage.go","setting:otel_metrics","setting:otel"],"paths":["internal/hub/store/usage_insights.go","docs/guides/observability.md"],"test":"internal/hub/server/mod_usage_metrics_test.go::TestHubUsageMetricsOTLPResetForecast","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"observability.configured","to":"observability.configured"} -->

#### Scenario: Skip unsupported reset evidence

- **WHEN** an observation is expired or has an invalid or unavailable projection
- **THEN** no reset gauges are emitted for that invalid result. Valid neighboring observations retain their own evidence label

[Source](../../../../../../internal/obs/otel/usage.go) · [TestUsageMetricsResetForecastEvidence](../../../../../../internal/obs/otel/metrics_test.go)

<!-- transition {"id":"observability.reset-forecast-omit","actor":"exporter","event":"collect-reset-forecast","outcome":"omitted","requires":["collected","omitted"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"invalidGauges":0},"source":["code:internal/obs/otel/usage.go","setting:otel_metrics","setting:otel"],"paths":["internal/ops/hub_usage.go"],"test":"internal/obs/otel/metrics_test.go::TestUsageMetricsResetForecastEvidence","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"observability.configured","to":"observability.configured"} -->
