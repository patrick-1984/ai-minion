## ADDED Requirements

### Requirement: Export subscription data through the configured metrics reader

An enabled Hub OpenTelemetry destination with a usable metrics endpoint SHALL export usage by default. Explicit off MUST disable export. Auto alone MUST NOT enable traffic or compliance. Series SHALL distinguish measured and conditional evidence, bound labels and avoid raw identity or session data. No additional provider queries are permitted.

#### Scenario: Resolve usage export

- **WHEN** the metrics level is defaulted, explicitly disabled or selected
- **THEN** auto uses a configured metrics destination only. An explicit traffic level still requires a valid sink

[Source](../../../../../../internal/config/obs_traffic.go) · [TestResolveMetricsLevel](../../../../../../internal/config/obs_traffic_test.go)

<!-- transition {"id":"observability.resolve-usage-export","actor":"exporter","event":"resolve-usage-export","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"autoRequiresSink":true},"source":["code:internal/config/obs_traffic.go","setting:otel_metrics","setting:otel"],"paths":["internal/config/settings_obs.go"],"test":"internal/config/obs_traffic_test.go::TestResolveMetricsLevel","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"observability.configured","to":"observability.configured"} -->

#### Scenario: Observe usage without a browser

- **WHEN** a periodic reader collects stored subscriptions while no page is open
- **THEN** the receiver obtains measured values and qualifying signed comparisons, forecasts and previous intervals. Missing or unchanged replies cannot become invented observations. Arbitrary names and identity data stay out of series labels

[Source](../../../../../../internal/obs/otel/usage.go) · [TestHubUsageMetricsOTLPProjection](../../../../../../internal/hub/server/mod_usage_metrics_test.go)

<!-- transition {"id":"observability.observe-usage-without-a-browser","actor":"exporter","event":"observe-usage-without-a-browser","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"providerCalls":0,"uiRequired":false},"source":["code:internal/obs/otel/usage.go","setting:otel_metrics","setting:otel"],"paths":["internal/hub/server/mod_obs.go","internal/obs/otel/metrics.go","internal/hub/store/usage_insights.go","internal/obs/otlptest/otlptest.go"],"test":"internal/hub/server/mod_usage_metrics_test.go::TestHubUsageMetricsOTLPProjection","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"observability.configured","to":"observability.configured"} -->

#### Scenario: Switch live usage export

- **WHEN** an operator enables, disables or changes a metrics destination or level
- **THEN** the effective configuration and credentials govern subsequent output. An inactive destination receives no new observations

[Source](../../../../../../internal/hub/server/mod_obs.go) · [TestHubUsageMetricsOTLPLiveSettings](../../../../../../internal/hub/server/mod_usage_metrics_test.go)

<!-- transition {"id":"observability.switch-live-usage-export","actor":"exporter","event":"switch-live-usage-export","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"live":true},"source":["code:internal/hub/server/mod_obs.go","setting:otel_metrics","setting:otel"],"paths":["internal/obs/otel/usage.go","internal/obs/otel/metrics.go","internal/config/settings_obs.go"],"test":"internal/hub/server/mod_usage_metrics_test.go::TestHubUsageMetricsOTLPLiveSettings","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"observability.configured","to":"observability.configured"} -->

#### Scenario: Retain metric key on restart

- **WHEN** a Hub restarts on its existing database
- **THEN** its final collection precedes database closure and a subsequent export has the same opaque identities. A distinct Hub has unrelated keys

[Source](../../../../../../internal/hub/server/mod_obs.go) · [TestHubUsageMetricsOTLPShutdown](../../../../../../internal/hub/server/mod_usage_metrics_test.go)

<!-- transition {"id":"observability.retain-metric-key-on-restart","actor":"exporter","event":"retain-metric-key-on-restart","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"crossHubIdentity":false},"source":["code:internal/hub/server/mod_obs.go","setting:otel_metrics","setting:otel"],"paths":["internal/obs/otel/usage.go","internal/obs/otel/metrics.go"],"test":"internal/hub/server/mod_usage_metrics_test.go::TestHubUsageMetricsOTLPShutdown","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"observability.configured","to":"observability.configured"} -->

#### Scenario: Omit expired usage series

- **WHEN** the provider reset passes or the account read fails
- **THEN** the next observation no longer asserts the expired balance or stale cached forecast. The ordinary traffic pipeline remains independent

[Source](../../../../../../internal/obs/otel/usage.go) · [TestUsageMetricsRolloverAndSnapshotFailure](../../../../../../internal/obs/otel/metrics_test.go)

<!-- transition {"id":"observability.omit-expired-usage-series","actor":"exporter","event":"omit-expired-usage-series","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"inferredZero":false},"source":["code:internal/obs/otel/usage.go","setting:otel_metrics","setting:otel"],"paths":["internal/obs/otel/metrics.go"],"test":"internal/obs/otel/metrics_test.go::TestUsageMetricsRolloverAndSnapshotFailure","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"observability.configured","to":"observability.configured"} -->
