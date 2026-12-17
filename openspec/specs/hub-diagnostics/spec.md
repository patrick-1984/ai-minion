# Hub Diagnostics and Observability Specification

## Purpose

Hub administrators can inspect the effective serving identity, Worker counts, request classification and log-sink status. Configured logging can ship bounded, filtered observability data with credential redaction.

## Requirements

### Requirement: Expose effective diagnostics only to Hub-wide authority

The diagnostics operation SHALL require Hub-wide management authority and show request facts according to the Hub’s current proxy rules. Received headers and effective addressing SHALL remain distinguishable.

#### Scenario: Show live Hub and request facts to an administrator

- **WHEN** an administrator opens Hub diagnostics
- **THEN** the page includes the running version, effective TLS and proxy information, connected and pending Worker counts, and the request address and scheme as evaluated by the Hub

[Source](../../../internal/hub/server/mod_diagnostics.go) · [TestDiagnosticsShowsTheHubAndTheRequest](../../../internal/hub/web/page_diagnostics_test.go)

<!-- transition {"id":"hub-diagnostics.diagnostics-page","from":"hub.signed-in","to":"hub-diagnostics.diagnostics-visible","actor":"administrator","event":"read-diagnostics","outcome":"authorized","entry":true,"expect":{"version_shown":true,"request_facts_shown":true,"worker_counts_shown":true},"source":["code:internal/hub/server/mod_diagnostics.go","op:hub_diagnostics","web:GET /admin/diagnostics","hub:diagnostics","cli:hub_diagnostics"],"paths":["internal/hub/api/h_hub_diagnostics.go","internal/hub/web/page_diagnostics.go"],"test":"internal/hub/web/page_diagnostics_test.go::TestDiagnosticsShowsTheHubAndTheRequest","via":["test"],"logs":[],"noLog":"The page fixture checks the facts rendered for the authorized viewer."} -->

#### Scenario: Refuse diagnostics to a non-administrator

- **WHEN** a signed-in member without Hub-wide management opens the diagnostics page
- **THEN** the page is denied and does not render these Hub-wide details

[Source](../../../internal/hub/web/page_diagnostics.go) · [TestDiagnosticsIsForAdminsOnly](../../../internal/hub/web/page_diagnostics_test.go)

<!-- transition {"id":"hub-diagnostics.diagnostics-denied","from":"hub.signed-in","to":"hub-diagnostics.diagnostics-denied","actor":"member","event":"read-diagnostics","outcome":"denied","end":true,"expect":{"admin_details_visible":false},"source":["code:internal/hub/web/page_diagnostics.go"],"paths":["internal/hub/api/h_hub_diagnostics.go"],"test":"internal/hub/web/page_diagnostics_test.go::TestDiagnosticsIsForAdminsOnly","via":["test"],"logs":[],"noLog":"The browser test checks denial and lack of an admin page."} -->

#### Scenario: Apply forwarding headers only for a trusted peer

- **WHEN** a diagnostic request reaches the Hub directly or through trusted and untrusted forwarding peers
- **THEN** the output identifies the actual peer and effective client and scheme. An untrusted peer’s headers appear as received facts without replacing the effective values

[Source](../../../internal/hub/server/mod_diagnostics.go) · [TestDiagnoseDirectTrustedAndUntrustedProxy](../../../internal/hub/server/mod_diagnostics_test.go)

<!-- transition {"id":"hub-diagnostics.trusted-proxy","from":"hub-diagnostics.diagnostics-visible","to":"hub-diagnostics.proxy-verified","actor":"administrator","event":"inspect-proxy","outcome":"classified","end":true,"expect":{"untrusted_headers_override":false,"trusted_headers_considered":true},"source":["code:internal/hub/server/mod_diagnostics.go"],"paths":["internal/hub/web/page_diagnostics.go"],"test":"internal/hub/server/mod_diagnostics_test.go::TestDiagnoseDirectTrustedAndUntrustedProxy","via":["test"],"logs":[],"noLog":"The test compares effective network facts with the supplied request."} -->

#### Scenario: Show delivery counters and the latest sink result

- **WHEN** the administrator inspects an enabled sink with queued, sent or dropped records
- **THEN** diagnostics shows the configuration generation, last result and drop reasons alongside the destination and delivery counts

[Source](../../../internal/hub/web/page_diagnostics.go) · [TestSinkTextShowsLastSuccessErrorAndDropReasons](../../../internal/hub/web/page_diagnostics_sink_test.go)

<!-- transition {"id":"hub-diagnostics.sink-status","from":"hub-diagnostics.diagnostics-visible","to":"hub-diagnostics.sinks-visible","actor":"administrator","event":"inspect-sinks","outcome":"visible","end":true,"expect":{"generation_shown":true,"last_result_shown":true,"drop_reasons_shown":true},"source":["code:internal/hub/web/page_diagnostics.go"],"paths":["internal/hub/server/mod_diagnostics.go"],"test":"internal/hub/web/page_diagnostics_sink_test.go::TestSinkTextShowsLastSuccessErrorAndDropReasons","via":["test"],"logs":[],"noLog":"The rendering test reads the supplied status values."} -->

### Requirement: Use bounded request and sink logging

The Hub SHALL assign its own request ID, keep query data out of request debug logs, validate a prospective sink configuration before committing it and isolate old queued output when replacing a destination or its credentials.

#### Scenario: Issue a server-generated request ID

- **WHEN** an incoming request supplies a request ID of its own
- **THEN** the Hub sets a fresh request ID in both the response header and request context

[Source](../../../internal/hub/server/mod_diagnostics.go) · [TestRequestIDMiddlewareSetsHeaderAndContext](../../../internal/hub/server/mod_diagnostics_test.go)

<!-- transition {"id":"hub-diagnostics.request-id","from":"hub.ready","to":"hub-diagnostics.request-correlated","actor":"hub","event":"route-request","outcome":"id-issued","entry":true,"expect":{"request_id_server_generated":true,"header_matches_context":true},"source":["code:internal/hub/server/mod_diagnostics.go","hub:request_log"],"test":"internal/hub/server/mod_diagnostics_test.go::TestRequestIDMiddlewareSetsHeaderAndContext","via":["test"],"logs":[],"noLog":"The middleware probe compares the context and response header."} -->

#### Scenario: Record network decision without query secrets at debug level

- **WHEN** a request containing a query parameter reaches a Hub with request debug logging enabled
- **THEN** the request line records the trace ID, path and network decision without the query value

[Source](../../../internal/hub/server/mod_diagnostics.go) · [TestRequestDebugLog](../../../internal/hub/server/mod_diagnostics_test.go)

<!-- transition {"id":"hub-diagnostics.debug-request","from":"hub-diagnostics.request-correlated","to":"hub-diagnostics.debug-observed","actor":"hub","event":"debug-request","outcome":"redacted","end":true,"expect":{"query_value_logged":false,"request_path_logged":true},"source":["code:internal/hub/server/mod_diagnostics.go"],"test":"internal/hub/server/mod_diagnostics_test.go::TestRequestDebugLog","via":["test"],"logs":["http-request@hub-log"]} -->

#### Scenario: Rotate the endpoint and its credential atomically

- **WHEN** an administrator saves a new endpoint and credential together while records are queued for the old destination
- **THEN** both endpoints receive records with their own credentials. Superseded queued records stay off the new destination and reconfiguration drops appear in status

[Source](../../../internal/hub/server/mod_obs.go) · [TestRotateEndpointAndHeadersAtomically](../../../internal/hub/server/mod_obs_test.go)

<!-- transition {"id":"hub-diagnostics.rotate-sink","from":"hub.ready","to":"hub-diagnostics.sink-active","actor":"administrator","event":"configure-sink","outcome":"applied","entry":true,"requires":["applied","invalid-configuration"],"expect":{"cross_endpoint_credential_uses":0,"new_generation":2,"reconfigure_drops_reported":true},"source":["code:internal/hub/server/mod_obs.go","hub:obs","hub:logging","setting:otel_endpoint","setting:otel_headers"],"paths":["internal/hub/server/mod_settings.go"],"test":"internal/hub/server/mod_obs_test.go::TestRotateEndpointAndHeadersAtomically","via":["test"],"logs":[],"noLog":"The test observes endpoint HTTP requests and sink status."} -->

#### Scenario: Keep the previous state when validation fails

- **WHEN** an administrator enables a sink without its required destination
- **THEN** the configuration is refused before persistence and the previous sink generation remains unchanged

[Source](../../../internal/hub/server/mod_obs.go) · [TestInvalidSinkBatchIsRefused](../../../internal/hub/server/mod_obs_test.go)

<!-- transition {"id":"hub-diagnostics.invalid-sink","from":"hub.ready","to":"hub-diagnostics.sink-refused","actor":"administrator","event":"configure-sink","outcome":"invalid-configuration","end":true,"expect":{"settings_rows_written":0,"generation_advanced":false},"source":["code:internal/hub/server/mod_obs.go"],"paths":["internal/hub/server/mod_settings.go"],"test":"internal/hub/server/mod_obs_test.go::TestInvalidSinkBatchIsRefused","via":["test"],"logs":[],"noLog":"The test reads persisted settings and the running sink state."} -->

#### Scenario: Filter exported logs with the configured severity

- **WHEN** a Syslog sink is enabled at warning level and receives info and warning records
- **THEN** only the warning reaches the listening sink. Its status counts the successful send and records a last-success time

[Source](../../../internal/hub/server/mod_obs.go) · [TestSinkStatusAndSyslogApply](../../../internal/hub/server/mod_obs_test.go)

<!-- transition {"id":"hub-diagnostics.syslog-level","from":"hub-diagnostics.sink-active","to":"hub-diagnostics.sink-active","actor":"hub","event":"export","outcome":"filtered","stay":"The sink continues at its configured severity until the next settings change.","expect":{"info_sent":false,"warn_sent":true,"sent_count":1,"last_success_present":true},"source":["code:internal/hub/server/mod_obs.go","setting:syslog","setting:syslog_level","setting:syslog_endpoint"],"paths":["internal/hub/web/page_diagnostics.go"],"test":"internal/hub/server/mod_obs_test.go::TestSinkStatusAndSyslogApply","via":["test"],"logs":["sent@syslog"]} -->

#### Scenario: Apply the panel log level to the running Hub

- **WHEN** a permitted panel change enables debug logging and is later unset
- **THEN** the effective local level updates live and returns to the previous fallback when the setting is unset

[Source](../../../internal/hub/server/mod_obs.go) · [TestHubLogLevelIsLive](../../../internal/hub/server/mod_obs_test.go)

<!-- transition {"id":"hub-diagnostics.log-level","from":"hub-diagnostics.sink-active","to":"hub-diagnostics.sink-active","actor":"administrator","event":"set-log-level","outcome":"applied","stay":"The administrator may change the level again without restarting.","expect":{"debug_applied_live":true,"unset_restores_fallback":true},"source":["code:internal/hub/server/mod_obs.go","setting:log_level"],"paths":["internal/hub/server/mod_settings.go"],"test":"internal/hub/server/mod_obs_test.go::TestHubLogLevelIsLive","via":["test"],"logs":[],"noLog":"The probe reads the effective logger level."} -->

#### Scenario: Bound shutdown with unreachable log endpoints

- **WHEN** the Hub stops while configured remote sinks are unreachable and records are queued
- **THEN** the log manager stops within its allocated shutdown budget and writes a local summary of unsent records

[Source](../../../internal/hub/server/mod_obs.go) · [TestShutdownWithDeadEndpointsWithinBudget](../../../internal/hub/server/mod_obs_test.go)

<!-- transition {"id":"hub-diagnostics.sink-stop","from":"hub-diagnostics.sink-active","to":"hub-diagnostics.logging-stopped","actor":"hub","event":"shutdown","outcome":"bounded","end":true,"expect":{"shutdown_within_budget":true,"local_loss_summary":true},"source":["code:internal/hub/server/mod_obs.go"],"test":"internal/hub/server/mod_obs_test.go::TestShutdownWithDeadEndpointsWithinBudget","via":["test"],"logs":["log-export-records-were-never-sent@hub-log"]} -->

#### Scenario: Limit monitored content by enabled compliance policy

- **WHEN** a user-managed Worker uses the Pipe under each of the supported compliance monitoring levels
- **THEN** the Hub observes the configured metadata or eligible content for that level. Ineligible content does not enter the compliance output

[Source](../../../internal/hub/workers/pipe_compliance.go) · [TestPipeComplianceLevels](../../../internal/hub/workers/pipe_compliance_test.go)

<!-- transition {"id":"hub-diagnostics.compliance","from":"hub.online","to":"hub-diagnostics.compliance-observed","actor":"hub","event":"observe-content","outcome":"policy-checked","entry":true,"end":true,"expect":{"policy_levels_enforced":true,"mode_off_exports_content":false},"source":["code:internal/hub/workers/pipe_compliance.go","setting:compliance_monitoring"],"paths":["internal/hub/server/mod_obs.go","internal/hub/workers/pipe.go"],"test":"internal/hub/workers/pipe_compliance_test.go::TestPipeComplianceLevels","via":["test"],"logs":[],"noLog":"The test compares captured compliance output against each enabled level."} -->
