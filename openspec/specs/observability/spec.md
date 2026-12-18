# Remote logging, traffic and compliance Specification

## Purpose

Hub and Worker diagnostics need to remain usable when a remote collector is down. Traffic metadata, optional monitored session content, operational logs and metrics have distinct disclosure and delivery rules.

## Requirements

### Requirement: Replace and retire destinations without blocking producers

The sink manager SHALL serialize configuration changes, install a replacement in an enabled slot without a transient empty slot, and disable a destination when requested. A stalled writer SHALL NOT keep the process alive indefinitely. Diagnostic status SHALL withhold secrets, untrusted collector content and authentication headers.

#### Scenario: Rotate a working destination

- **WHEN** a process replaces a configured and enabled sink
- **THEN** new records encounter a complete destination. The enabled slot never appears temporarily empty.

[Source](../../../internal/obs/manager.go) · [TestApplyNeverEmptiesAnEnabledSlot](../../../internal/obs/manager_test.go)

<!-- transition {"id":"observability.install","from":"observability.configured","to":"observability.active","actor":"exporter","event":"apply","outcome":"enabled","entry":true,"expect":{"emptyDuringRotation":false},"source":["code:internal/obs/manager.go","setting:otel_ca_file","setting:otel_client_cert_file","setting:otel_client_key_file"],"test":"internal/obs/manager_test.go::TestApplyNeverEmptiesAnEnabledSlot","via":["test"],"logs":[],"noLog":"The configuration probe checks the handler slot, independently of event delivery."} -->

#### Scenario: Remove a destination

- **WHEN** the effective configuration disables a sink
- **THEN** subsequent records stop going to the retired destination, including when a replacement is unavailable.

[Source](../../../internal/obs/manager.go) · [TestDisableFailsClosed](../../../internal/obs/manager_test.go)

<!-- transition {"id":"observability.disable","from":"observability.active","to":"observability.off","actor":"exporter","event":"retire","outcome":"disabled","end":true,"requires":["disabled","stalled"],"expect":{"retiredReceivesNew":false},"source":["code:internal/obs/manager.go"],"test":"internal/obs/manager_test.go::TestDisableFailsClosed","via":["test"],"logs":[],"noLog":"A disabled sink must receive no subsequent records from the process."} -->

#### Scenario: Bound shutdown when local output is stalled

- **WHEN** a local writer blocks while the manager applies settings or shuts down
- **THEN** the operation still reaches its deadline without waiting indefinitely for that writer.

[Source](../../../internal/obs/manager.go) · [TestBlockedLocalWriterNeverHoldsApplyOrShutdown](../../../internal/obs/manager_test.go)

<!-- transition {"id":"observability.stalled","from":"observability.active","to":"observability.off","actor":"exporter","event":"retire","outcome":"stalled","expect":{"bounded":true},"source":["code:internal/obs/manager.go"],"test":"internal/obs/manager_test.go::TestBlockedLocalWriterNeverHoldsApplyOrShutdown","via":["test"],"logs":[],"noLog":"An unresponsive writer cannot be used to attest its own shutdown."} -->

### Requirement: Count only accepted OpenTelemetry deliveries

The exporter SHALL respect its configured threshold and signal endpoint, bound its queue and account for dropped records. It SHALL refuse redirection and reject unrelated HTML or malformed responses as delivery evidence. The sender SHALL NOT include peer-controlled response text in status diagnostics.

#### Scenario: Send a log at the sink level

- **WHEN** a record meets the configured remote threshold
- **THEN** the test collector receives the enabled record. Filtering at a different local threshold does not redefine the remote threshold.

[Source](../../../internal/obs/otel/logs.go) · [TestLogsReachTheCollectorAtTheSinkLevel](../../../internal/obs/otel/logs_test.go)

<!-- transition {"id":"observability.deliver","from":"observability.active","to":"observability.active","actor":"exporter","event":"export-logs","outcome":"accepted","stay":"The sender can continue processing its queue.","requires":["accepted","redirect","html","dropped"],"expect":{"delivered":true},"source":["code:internal/obs/otel/logs.go","setting:otel","setting:otel_level"],"test":"internal/obs/otel/logs_test.go::TestLogsReachTheCollectorAtTheSinkLevel","via":["test"],"logs":["worker-lost@otel","store-failed@otel"]} -->

#### Scenario: Do not forward export credentials

- **WHEN** a collector responds with a redirect
- **THEN** the exporter does not follow it or deliver the batch to the redirected endpoint.

[Source](../../../internal/obs/otel/logs.go) · [TestRedirectIsNotFollowed](../../../internal/obs/otel/logs_gate_test.go)

<!-- transition {"id":"observability.redirect","from":"observability.active","to":"observability.active","actor":"exporter","event":"export-logs","outcome":"redirect","stay":"An administrator can set the correct endpoint directly.","expect":{"followed":false},"source":["code:internal/obs/otel/logs.go"],"test":"internal/obs/otel/logs_gate_test.go::TestRedirectIsNotFollowed","via":["test"],"logs":[],"noLog":"No log is expected at the redirect destination."} -->

#### Scenario: Reject an unrelated success page

- **WHEN** the endpoint answers with HTML rather than an accepted OTLP response
- **THEN** the batch is not counted as delivered. Status excludes the response body.

[Source](../../../internal/obs/otel/logs.go) · [TestHTMLAnswerIsNotADelivery](../../../internal/obs/otel/logs_gate2_test.go)

<!-- transition {"id":"observability.html","from":"observability.active","to":"observability.active","actor":"exporter","event":"export-logs","outcome":"html","stay":"The caller can inspect sanitized failure status.","expect":{"delivered":false},"source":["code:internal/obs/otel/logs.go"],"paths":["internal/obs/otel/diag.go"],"test":"internal/obs/otel/logs_gate2_test.go::TestHTMLAnswerIsNotADelivery","via":["test"],"logs":[],"noLog":"Collector body text must not be copied to the diagnostic log."} -->

#### Scenario: Handle a full queue

- **WHEN** a producer submits records faster than the remote queue can drain
- **THEN** the exporter accounts for drops without waiting for space on the producer’s critical path.

[Source](../../../internal/obs/otel/logs.go) · [TestQueueOverflowIsCounted](../../../internal/obs/otel/logs_gate_test.go)

<!-- transition {"id":"observability.overflow","from":"observability.active","to":"observability.active","actor":"exporter","event":"export-logs","outcome":"dropped","stay":"Available queue space can accept future records.","expect":{"dropCountIncreased":true},"source":["code:internal/obs/otel/logs.go"],"test":"internal/obs/otel/logs_gate_test.go::TestQueueOverflowIsCounted","via":["test"],"logs":[],"noLog":"The loss counter is the evidence for records the remote sink never received."} -->

#### Scenario: Withhold peer text and credentials

- **WHEN** an untrusted header or reason phrase accompanies a failed export
- **THEN** the diagnostic surfaces exclude the peer text and header contents.

[Source](../../../internal/obs/otel/logs.go) · [TestPeerTextInHeadersAndStatusLineIsWithheld](../../../internal/obs/otel/logs_gate2_test.go)

<!-- transition {"id":"observability.headers","from":"observability.active","to":"observability.active","actor":"exporter","event":"diagnose","outcome":"sanitized","stay":"A sanitized error remains available for follow-up.","expect":{"peerTextVisible":false},"source":["code:internal/obs/otel/logs.go","setting:otel_headers_path"],"paths":["internal/obs/otel/diag.go","internal/config/obs_resolve.go"],"test":"internal/obs/otel/logs_gate2_test.go::TestPeerTextInHeadersAndStatusLineIsWithheld","via":["test"],"logs":[],"noLog":"The probe checks absence of peer-controlled text from status and diagnostic logs."} -->

### Requirement: Respect transport framing and loss bounds for syslog

The syslog sink SHALL send one bounded RFC 5424 message per UDP datagram and use octet counting over TCP or TLS. It SHALL support configured trust material and client authentication. Failure of the peer SHALL be handled off the logging caller’s path.

#### Scenario: Fit a datagram

- **WHEN** a record needs reduction to satisfy the configured UDP budget
- **THEN** one valid syslog datagram fits within the byte limit.

[Source](../../../internal/obs/syslog/format.go) · [TestUDPDatagramWithinBudget](../../../internal/obs/syslog/writer_test.go)

<!-- transition {"id":"observability.udp","from":"observability.active","to":"observability.active","actor":"exporter","event":"send-syslog","outcome":"datagram","stay":"Each new message has a separate budget.","expect":{"withinBudget":true,"datagrams":1},"source":["code:internal/obs/syslog/format.go","setting:syslog_max_bytes"],"paths":["internal/obs/syslog/writer.go"],"test":"internal/obs/syslog/writer_test.go::TestUDPDatagramWithinBudget","via":["test"],"logs":[],"noLog":"The fixture reads the UDP datagram and its truncation marker. Event naming is unmeasured.","requires":["datagram","stream","mutual-tls","backoff"]} -->

#### Scenario: Frame messages on a stream

- **WHEN** two records share one TCP connection
- **THEN** the receiver can separate messages by the leading octet counts, including multibyte content.

[Source](../../../internal/obs/syslog/writer.go) · [TestTCPOctetCountedFrames](../../../internal/obs/syslog/writer_test.go)

<!-- transition {"id":"observability.tcp","from":"observability.active","to":"observability.active","actor":"exporter","event":"send-syslog","outcome":"stream","stay":"A healthy connection can carry subsequent records.","expect":{"framing":"octet-counted"},"source":["code:internal/obs/syslog/writer.go"],"test":"internal/obs/syslog/writer_test.go::TestTCPOctetCountedFrames","via":["test"],"logs":["line-one-with-newline@syslog","two@syslog"]} -->

#### Scenario: Authenticate a client certificate

- **WHEN** the syslog endpoint requires a configured client certificate
- **THEN** the TLS sender uses its selected trust and client material to deliver the record.

[Source](../../../internal/obs/syslog/writer.go) · [TestTLSWithRequiredClientCertificate](../../../internal/obs/syslog/writer_test.go)

<!-- transition {"id":"observability.tls","from":"observability.active","to":"observability.active","actor":"exporter","event":"send-syslog","outcome":"mutual-tls","stay":"Transport policy applies to each new connection.","expect":{"clientCertificate":true},"source":["code:internal/obs/syslog/writer.go","setting:syslog_ca_file","setting:syslog_client_cert_file","setting:syslog_client_key_file"],"paths":["internal/config/obs_resolve.go"],"test":"internal/obs/syslog/writer_test.go::TestTLSWithRequiredClientCertificate","via":["test"],"logs":["over-mtls@syslog"]} -->

#### Scenario: Avoid a retry loop

- **WHEN** writes to a peer fail repeatedly
- **THEN** the asynchronous writer backs off. Producers can still log through the remaining handlers.

[Source](../../../internal/obs/syslog/writer.go) · [TestWriteFailuresBackOff](../../../internal/obs/syslog/writer_gate_test.go)

<!-- transition {"id":"observability.backoff","from":"observability.active","to":"observability.active","actor":"exporter","event":"send-syslog","outcome":"backoff","stay":"The writer can attempt a later delivery after backoff.","expect":{"backoff":true},"source":["code:internal/obs/syslog/writer.go"],"test":"internal/obs/syslog/writer_gate_test.go::TestWriteFailuresBackOff","via":["test"],"logs":[],"noLog":"The failing destination cannot count a failed write as a delivered record."} -->

### Requirement: Keep traffic records metadata-only

The traffic tap SHALL correlate framed requests and results on the relevant stream, emit bounded metadata without the frame body and forget correlation on reset. It SHALL respect the selected Workers and destinations. A queued record from one configuration SHALL NOT reach its replacement.

#### Scenario: Reject an invalid filter

- **WHEN** a nonempty Worker filter contains no valid names
- **THEN** validation fails instead of widening the filter to every Worker.

[Source](../../../internal/config/obs_traffic.go) · [TestTrafficWorkersList](../../../internal/config/obs_traffic_test.go)

<!-- transition {"id":"observability.filter","from":"observability.configured","to":"observability.configured","actor":"exporter","event":"validate","outcome":"rejected","stay":"The administrator may correct the filter and apply it.","expect":{"allWorkers":false},"source":["code:internal/config/obs_traffic.go","setting:worker_traffic_log_workers"],"test":"internal/config/obs_traffic_test.go::TestTrafficWorkersList","via":["test"],"logs":[],"noLog":"A rejected filter cannot start a traffic logger.","requires":["rejected","metrics-refused","content-refused"]} -->

#### Scenario: Correlate the response

- **WHEN** the tap sees a request and its result on the same connection
- **THEN** the result can carry request identity, operation, outcome and elapsed time. The frame payload is excluded.

[Source](../../../internal/obs/traffic/log.go) · [TestLoopbackRequestResultPairs](../../../internal/obs/traffic/log_test.go)

<!-- transition {"id":"observability.frame","from":"observability.active","to":"observability.active","actor":"exporter","event":"observe-frame","outcome":"matched","stay":"The stream remains available for its next request.","expect":{"correlated":true},"absent":["body"],"source":["code:internal/obs/traffic/log.go","setting:worker_traffic_log","setting:worker_traffic_log_to"],"test":"internal/obs/traffic/log_test.go::TestLoopbackRequestResultPairs","via":["test"],"logs":["worker-traffic@hub-log","worker-traffic@worker-log"],"requires":["matched","reset","old-generation"]} -->

#### Scenario: Forget a reset stream

- **WHEN** a stream resets before a corresponding result
- **THEN** subsequent traffic cannot inherit that stream’s old request correlation.

[Source](../../../internal/obs/traffic/log.go) · [TestResetStreamForgetsItsRequest](../../../internal/obs/traffic/log_test.go)

<!-- transition {"id":"observability.reset","from":"observability.active","to":"observability.active","actor":"exporter","event":"observe-frame","outcome":"reset","stay":"The next request can establish a new correlation.","expect":{"oldRequestRetained":false},"source":["code:internal/obs/traffic/log.go"],"test":"internal/obs/traffic/log_test.go::TestResetStreamForgetsItsRequest","via":["test"],"logs":[],"noLog":"The reset must not generate a fabricated matched result."} -->

#### Scenario: Fence a destination change

- **WHEN** a queued frame observation predates a live destination switch
- **THEN** the queued observation cannot be disclosed to the newly configured sink.

[Source](../../../internal/obs/traffic/log.go) · [TestQueuedRecordsDoNotCrossASinkRotation](../../../internal/obs/traffic/log_test.go)

<!-- transition {"id":"observability.rotate","from":"observability.active","to":"observability.active","actor":"exporter","event":"observe-frame","outcome":"old-generation","stay":"Records produced after the switch can use the new sink.","expect":{"deliveredToNewSink":false},"source":["code:internal/obs/traffic/log.go"],"test":"internal/obs/traffic/log_test.go::TestQueuedRecordsDoNotCrossASinkRotation","via":["test"],"logs":[],"noLog":"The replacement sink must be silent for the earlier frame."} -->

### Requirement: Measure traffic within a finite series budget

Hub metrics SHALL require the OpenTelemetry sink when enabled. The detailed level SHALL bound the number of individually identified Workers at 500 and combine additional Workers into an overflow series. Returning to a lower level SHALL remove per-Worker series.

#### Scenario: Reject metrics with no destination

- **WHEN** a configuration enables metrics while disabling OpenTelemetry
- **THEN** the Hub rejects the incompatible settings.

[Source](../../../internal/config/obs_traffic.go) · [TestHubMetricsNeedOTel](../../../internal/hub/server/mod_traffic_test.go)

<!-- transition {"id":"observability.require-sink","from":"observability.configured","to":"observability.configured","actor":"exporter","event":"validate","outcome":"metrics-refused","stay":"Enable a compatible sink before requesting metrics.","expect":{"accepted":false},"source":["code:internal/config/obs_traffic.go","setting:otel_metrics"],"paths":["internal/hub/server/mod_traffic.go"],"test":"internal/hub/server/mod_traffic_test.go::TestHubMetricsNeedOTel","via":["test"],"logs":[],"noLog":"The rejected combination cannot start metric export."} -->

#### Scenario: Bound high-cardinality labels

- **WHEN** the detailed exporter observes more than 500 different Workers
- **THEN** additional Workers contribute to an overflow series without unbounded per-Worker labels.

[Source](../../../internal/obs/otel/metrics.go) · [TestMetricsWorkerOverflow](../../../internal/obs/otel/metrics_test.go)

<!-- transition {"id":"observability.aggregate","from":"observability.active","to":"observability.active","actor":"exporter","event":"measure","outcome":"overflow","stay":"The aggregator continues counting traffic beyond the bound.","expect":{"maxWorkers":500,"overflow":true},"source":["code:internal/obs/otel/metrics.go"],"test":"internal/obs/otel/metrics_test.go::TestMetricsWorkerOverflow","via":["test"],"logs":[],"noLog":"The observable is an exported metric series, not a log event.","requires":["overflow","basic"]} -->

#### Scenario: Drop detail after a configuration change

- **WHEN** an administrator lowers the metrics level from detailed
- **THEN** subsequent metric output omits the former per-Worker series.

[Source](../../../internal/obs/otel/metrics.go) · [TestDowngradeDropsWorkerSeries](../../../internal/obs/otel/metrics_test.go)

<!-- transition {"id":"observability.downgrade","from":"observability.active","to":"observability.active","actor":"exporter","event":"measure","outcome":"basic","stay":"Basic aggregate measurement can continue.","expect":{"perWorker":false},"source":["code:internal/obs/otel/metrics.go"],"test":"internal/obs/otel/metrics_test.go::TestDowngradeDropsWorkerSeries","via":["test"],"logs":[],"noLog":"This probe inspects metric label sets independently of logs."} -->

### Requirement: Gate session content independently

Compliance monitoring SHALL default to off for an unknown mode. Increasing levels SHALL distinguish actions, output and full content including input. Enabled content delivery SHALL require HTTPS or loopback HTTP. The emitter SHALL mask recognized Minion secret formats before partitioning UTF-8 content into bounded records and stop an emission on configuration change.

#### Scenario: Refuse network cleartext for session monitoring

- **WHEN** a Hub configuration enables monitoring against an insecure non-loopback HTTP destination
- **THEN** the configuration is refused. No session content is shipped to the destination.

[Source](../../../internal/config/obs_traffic.go) · [TestHubComplianceMonitoringSetting](../../../internal/hub/server/mod_traffic_test.go)

<!-- transition {"id":"observability.policy","from":"observability.configured","to":"observability.configured","actor":"exporter","event":"validate","outcome":"content-refused","stay":"The administrator can choose a secure collector or disable monitoring.","expect":{"contentSent":false},"source":["code:internal/config/obs_traffic.go"],"test":"internal/hub/server/mod_traffic_test.go::TestHubComplianceMonitoringSetting","via":["test"],"logs":[],"noLog":"There is no authorized content destination on this path."} -->

#### Scenario: Mask before partitioning

- **WHEN** a permitted monitored record contains a recognized Minion credential crossing a chunk boundary
- **THEN** masking is applied before splitting. A lower disclosure mode suppresses higher-level content.

[Source](../../../internal/obs/compliance/compliance.go) · [TestEmitMasksBeforeSplittingAndGatesByMode](../../../internal/obs/compliance/compliance_test.go)

<!-- transition {"id":"observability.mask","from":"observability.active","to":"observability.active","actor":"exporter","event":"monitor","outcome":"masked","stay":"Subsequent events use the current monitoring level.","expect":{"maskBeforeSplit":true},"source":["code:internal/obs/compliance/compliance.go"],"test":"internal/obs/compliance/compliance_test.go::TestEmitMasksBeforeSplittingAndGatesByMode","via":["test"],"logs":["minion.session.input@compliance-capture"],"requires":["masked","split","changed"]} -->

#### Scenario: Preserve Unicode in long output

- **WHEN** a permitted output exceeds the individual record bound
- **THEN** the emitter splits it into complete UTF-8 chunks of at most 8 KiB that can be joined in order.

[Source](../../../internal/obs/compliance/compliance.go) · [TestChunksKeepRunesWholeAndLoseNothing](../../../internal/obs/compliance/compliance_test.go)

<!-- transition {"id":"observability.unicode","from":"observability.active","to":"observability.active","actor":"exporter","event":"monitor","outcome":"split","stay":"Each chunk belongs to the same emission.","expect":{"chunkBytesMax":8192,"utf8":true},"source":["code:internal/obs/compliance/compliance.go"],"test":"internal/obs/compliance/compliance_test.go::TestChunksKeepRunesWholeAndLoseNothing","via":["test"],"logs":[],"noLog":"The fixture checks UTF-8 byte splitting and reconstruction in memory. Sink delivery is unmeasured."} -->

#### Scenario: Stop an obsolete emission

- **WHEN** the sink generation changes while a long record is being emitted
- **THEN** the remaining old content is not forwarded into the new generation.

[Source](../../../internal/obs/compliance/compliance.go) · [TestEmitDropsWhenTheConfigurationChangesMidway](../../../internal/obs/compliance/compliance_test.go)

<!-- transition {"id":"observability.cutoff","from":"observability.active","to":"observability.active","actor":"exporter","event":"monitor","outcome":"changed","stay":"New emissions can use the replacement destination.","expect":{"oldContentInNewSink":false},"source":["code:internal/obs/compliance/compliance.go"],"test":"internal/obs/compliance/compliance_test.go::TestEmitDropsWhenTheConfigurationChangesMidway","via":["test"],"logs":[],"noLog":"The new sink cannot receive chunks from the old observation."} -->

### Requirement: Export subscription data through the configured metrics reader

An enabled Hub OpenTelemetry destination with a usable metrics endpoint SHALL export usage by default. Explicit off MUST disable export. Auto alone MUST NOT enable traffic or compliance. Series SHALL distinguish measured and conditional evidence, bound labels and avoid raw identity or session data. No additional provider queries are permitted.

#### Scenario: Resolve usage export

- **WHEN** the metrics level is defaulted, explicitly disabled or selected
- **THEN** auto uses a configured metrics destination only. An explicit traffic level still requires a valid sink

[Source](../../../internal/config/obs_traffic.go) · [TestResolveMetricsLevel](../../../internal/config/obs_traffic_test.go)

<!-- transition {"id":"observability.resolve-usage-export","actor":"exporter","event":"resolve-usage-export","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"autoRequiresSink":true},"source":["code:internal/config/obs_traffic.go","setting:otel_metrics","setting:otel"],"paths":["internal/config/settings_obs.go"],"test":"internal/config/obs_traffic_test.go::TestResolveMetricsLevel","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"observability.configured","to":"observability.configured"} -->

#### Scenario: Observe usage without a browser

- **WHEN** a periodic reader collects stored subscriptions while no page is open
- **THEN** the receiver obtains measured values and qualifying signed comparisons, forecasts and previous intervals. Missing or unchanged replies cannot become invented observations. Arbitrary names and identity data stay out of series labels

[Source](../../../internal/obs/otel/usage.go) · [TestHubUsageMetricsOTLPProjection](../../../internal/hub/server/mod_usage_metrics_test.go)

<!-- transition {"id":"observability.observe-usage-without-a-browser","actor":"exporter","event":"observe-usage-without-a-browser","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"providerCalls":0,"uiRequired":false},"source":["code:internal/obs/otel/usage.go","setting:otel_metrics","setting:otel"],"paths":["internal/hub/server/mod_obs.go","internal/obs/otel/metrics.go","internal/hub/store/usage_insights.go","internal/obs/otlptest/otlptest.go"],"test":"internal/hub/server/mod_usage_metrics_test.go::TestHubUsageMetricsOTLPProjection","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"observability.configured","to":"observability.configured"} -->

#### Scenario: Switch live usage export

- **WHEN** an operator enables, disables or changes a metrics destination or level
- **THEN** the effective configuration and credentials govern subsequent output. An inactive destination receives no new observations

[Source](../../../internal/hub/server/mod_obs.go) · [TestHubUsageMetricsOTLPLiveSettings](../../../internal/hub/server/mod_usage_metrics_test.go)

<!-- transition {"id":"observability.switch-live-usage-export","actor":"exporter","event":"switch-live-usage-export","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"live":true},"source":["code:internal/hub/server/mod_obs.go","setting:otel_metrics","setting:otel"],"paths":["internal/obs/otel/usage.go","internal/obs/otel/metrics.go","internal/config/settings_obs.go"],"test":"internal/hub/server/mod_usage_metrics_test.go::TestHubUsageMetricsOTLPLiveSettings","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"observability.configured","to":"observability.configured"} -->

#### Scenario: Retain metric key on restart

- **WHEN** a Hub restarts on its existing database
- **THEN** its final collection precedes database closure and a subsequent export has the same opaque identities. A distinct Hub has unrelated keys

[Source](../../../internal/hub/server/mod_obs.go) · [TestHubUsageMetricsOTLPShutdown](../../../internal/hub/server/mod_usage_metrics_test.go)

<!-- transition {"id":"observability.retain-metric-key-on-restart","actor":"exporter","event":"retain-metric-key-on-restart","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"crossHubIdentity":false},"source":["code:internal/hub/server/mod_obs.go","setting:otel_metrics","setting:otel"],"paths":["internal/obs/otel/usage.go","internal/obs/otel/metrics.go"],"test":"internal/hub/server/mod_usage_metrics_test.go::TestHubUsageMetricsOTLPShutdown","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"observability.configured","to":"observability.configured"} -->

#### Scenario: Omit expired usage series

- **WHEN** the provider reset passes or the account read fails
- **THEN** the next observation no longer asserts the expired balance or stale cached forecast. The ordinary traffic pipeline remains independent

[Source](../../../internal/obs/otel/usage.go) · [TestUsageMetricsRolloverAndSnapshotFailure](../../../internal/obs/otel/metrics_test.go)

<!-- transition {"id":"observability.omit-expired-usage-series","actor":"exporter","event":"omit-expired-usage-series","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"inferredZero":false},"source":["code:internal/obs/otel/usage.go","setting:otel_metrics","setting:otel"],"paths":["internal/obs/otel/metrics.go"],"test":"internal/obs/otel/metrics_test.go::TestUsageMetricsRolloverAndSnapshotFailure","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"observability.configured","to":"observability.configured"} -->

### Requirement: Export one resolved reset forecast per eligible allowance

Configured Hub metrics SHALL reuse the published reset forecast and existing opaque account and allowance labels. The six-hour lookback MUST NOT be exported as a forward forecast horizon. A missing forecast cannot become zero or a green status.

#### Scenario: Distinguish reset projections from fixed horizons

- **WHEN** an enabled Hub collects an eligible forecast before the next provider reset
- **THEN** the receiver obtains separate capped usage, projected demand, risk and actual coverage when present. The same account, allowance and evidence identifiers as the authorized projection apply. No identity data, additional requests or unbounded labels are introduced

[Source](../../../internal/obs/otel/usage.go) · [TestHubUsageMetricsOTLPResetForecast](../../../internal/hub/server/mod_usage_metrics_test.go)

<!-- transition {"id":"observability.reset-forecast-export","actor":"exporter","event":"collect-reset-forecast","outcome":"collected","requires":["collected","omitted"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"dedicatedSeries":true,"usesOpaqueKeys":true,"providerCalls":0},"source":["code:internal/obs/otel/usage.go","setting:otel_metrics","setting:otel"],"paths":["internal/hub/store/usage_insights.go","docs/guides/observability.md"],"test":"internal/hub/server/mod_usage_metrics_test.go::TestHubUsageMetricsOTLPResetForecast","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"observability.configured","to":"observability.configured"} -->

#### Scenario: Skip unsupported reset evidence

- **WHEN** an observation is expired or has an invalid or unavailable projection
- **THEN** no reset gauges are emitted for that invalid result. Valid neighboring observations retain their own evidence label

[Source](../../../internal/obs/otel/usage.go) · [TestUsageMetricsResetForecastEvidence](../../../internal/obs/otel/metrics_test.go)

<!-- transition {"id":"observability.reset-forecast-omit","actor":"exporter","event":"collect-reset-forecast","outcome":"omitted","requires":["collected","omitted"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"invalidGauges":0},"source":["code:internal/obs/otel/usage.go","setting:otel_metrics","setting:otel"],"paths":["internal/ops/hub_usage.go"],"test":"internal/obs/otel/metrics_test.go::TestUsageMetricsResetForecastEvidence","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"observability.configured","to":"observability.configured"} -->
