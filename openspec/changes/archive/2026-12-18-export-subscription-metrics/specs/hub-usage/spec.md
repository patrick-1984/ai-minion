## ADDED Requirements

### Requirement: Restrict subscription telemetry and identifier readback

The Hub SHALL export only a bounded deduplicated projection of authorized approved subscription sources. Its key lookup SHALL be available to a non-impersonating administrator with full authority when the actual usage pipeline is active. A restricted API key or ordinary account response MUST NOT expose the link between a real account and its telemetry series.

#### Scenario: Bound usage snapshots

- **WHEN** multiple Workers report a subscription and other subscriptions exceed the projection limit
- **THEN** a read-only snapshot deduplicates approved sources with a finite account budget, preserving each allowance’s own evidence and avoiding a write lock

[Source](../../../../../../internal/hub/store/usage_insights.go) · [TestUsageTelemetrySnapshotApprovalAndBound](../../../../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.bound-usage-snapshots","actor":"hub","event":"bound-usage-snapshots","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"maxAccounts":128},"source":["code:internal/hub/store/usage_insights.go","setting:otel_metrics","setting:otel"],"paths":["internal/hub/store/usage_read.go","internal/hub/store/usage_native_checks.go","internal/obs/otel/usage.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageTelemetrySnapshotApprovalAndBound","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Skip reset candidates

- **WHEN** recently reset account records outnumber the evaluation budget
- **THEN** the Hub excludes exhausted historical cycles from that candidate budget while retaining genuine zero readings and authorized current peer allowances

[Source](../../../../../../internal/hub/store/usage_insights.go) · [TestUsageTelemetryExpiredAccountsDoNotUseExportBudget](../../../../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.skip-reset-candidates","actor":"hub","event":"skip-reset-candidates","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"resetConsumesBudget":false},"source":["code:internal/hub/store/usage_insights.go","setting:otel_metrics","setting:otel"],"paths":["internal/hub/store/usage_read.go","internal/obs/otel/usage.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageTelemetryExpiredAccountsDoNotUseExportBudget","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Match usage series

- **WHEN** an authorized administrator opens account details with the exporter running
- **THEN** the returned account and allowance keys match the collector. No restricted, impersonated or inactive read can reveal them

[Source](../../../../../../internal/hub/server/mod_usage.go) · [TestUsageHTTPMetricKeysRequireDomainAdminAndActiveExport](../../../../../../internal/hub/server/mod_usage_metrics_test.go)

<!-- transition {"id":"hub-usage.match-usage-series","actor":"hub","event":"match-usage-series","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"rawIdentityExported":false},"source":["code:internal/hub/server/mod_usage.go","setting:otel_metrics","setting:otel","op:usage_list"],"paths":["internal/obs/otel/usage.go","internal/ops/hub_usage.go","internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/web/page_usage.go","internal/hub/web/static/usage.css"],"test":"internal/hub/server/mod_usage_metrics_test.go::TestUsageHTTPMetricKeysRequireDomainAdminAndActiveExport","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Page usage series

- **WHEN** the metric identifiers increase an account response size
- **THEN** the Hub counts the final byte cost before selecting the cursor so that paging neither duplicates nor skips a subscription

[Source](../../../../../../internal/hub/store/usage_insights.go) · [TestUsageInsightsByteLimitCursorIncludesEveryAccount](../../../../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.page-usage-series","actor":"hub","event":"page-usage-series","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"paginationPreserved":true},"source":["code:internal/hub/store/usage_insights.go","op:usage_list"],"paths":["internal/hub/server/mod_usage.go","internal/hub/store/usage_read.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageInsightsByteLimitCursorIncludesEveryAccount","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->
