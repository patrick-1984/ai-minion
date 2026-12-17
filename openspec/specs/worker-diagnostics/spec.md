# Worker Diagnostics and Logs Specification

## Purpose

The Worker exposes bounded diagnostic facts and optional operational log views. Remote activity is scoped to the current enrollment and its allowed diagnostic mode.

## Requirements

### Requirement: Limit diagnostic controls and reads to current authority

Remote debug and log operations SHALL respect the Worker setting and current caller identity. A temporary debug override SHALL expire and shall not carry across a change of enrollment identity.

#### Scenario: Refuse remote debug when disabled

- **WHEN** a remote caller requests debug from a Worker that has not enabled remote debug
- **THEN** the request is refused and the current logging level is preserved

[Source](../../../internal/worker/agent/debug_remote.go) · [TestDebugRemoteRefusedUnlessAllowed](../../../internal/worker/agent/debug_remote_test.go)

<!-- transition {"id":"worker-diagnostics.denied","from":"worker.connected","to":"worker-diagnostics.debug-refused","actor":"hub","event":"enable-debug","outcome":"disabled","entry":true,"end":true,"requires":["disabled","enabled","wrong-origin"],"expect":{"debug_changed":false,"allowed":false},"source":["code:internal/worker/agent/debug_remote.go","op:worker_debug","cli:worker_debug"],"test":"internal/worker/agent/debug_remote_test.go::TestDebugRemoteRefusedUnlessAllowed","via":["test"],"logs":[],"noLog":"The test checks the refusal and the effective logging level."} -->

#### Scenario: Temporarily enable debug for an authorized diagnostics caller

- **WHEN** the permitted diagnostics caller enables remote debug for an allowed duration
- **THEN** the Worker applies the temporary level, exposes bounded recent logs under the allowed operation and restores the level when the duration expires

[Source](../../../internal/worker/agent/debug_remote.go) · [TestDebugRemoteOnAutoOffAndLogs](../../../internal/worker/agent/debug_remote_test.go)

<!-- transition {"id":"worker-diagnostics.enabled","from":"worker.connected","to":"worker-diagnostics.debug-active","actor":"hub","event":"enable-debug","outcome":"enabled","expect":{"temporary_debug":true,"after_expiry_restored":true},"source":["code:internal/worker/agent/debug_remote.go","op:worker_logs","cli:worker_logs","setting:debug"],"paths":["internal/worker/agent/mod_logsinks.go"],"test":"internal/worker/agent/debug_remote_test.go::TestDebugRemoteOnAutoOffAndLogs","via":["test"],"logs":[],"noLog":"The test reads the level and bounded ring output before and after expiry."} -->

#### Scenario: Refuse local or another Worker origin for remote controls

- **WHEN** the remote debug operation is invoked as a local peer or a different Worker origin
- **THEN** the Worker refuses that origin even when the setting allows authorized Hub diagnostics

[Source](../../../internal/worker/agent/debug_remote.go) · [TestDebugRemoteRefusesLocalAndOtherWorker](../../../internal/worker/agent/debug_remote_test.go)

<!-- transition {"id":"worker-diagnostics.wrong-origin","from":"worker.connected","to":"worker-diagnostics.debug-refused","actor":"hub","event":"enable-debug","outcome":"wrong-origin","expect":{"local_origin_allowed":false,"foreign_worker_allowed":false},"source":["code:internal/worker/agent/debug_remote.go"],"test":"internal/worker/agent/debug_remote_test.go::TestDebugRemoteRefusesLocalAndOtherWorker","via":["test"],"logs":[],"noLog":"The fixture compares authorization failures across origin types."} -->

#### Scenario: Clear temporary debug when enrollment identity changes

- **WHEN** the Worker changes its Hub or enrollment identity while a temporary debug override is active
- **THEN** the old debug override ends and is unavailable to the next enrollment

[Source](../../../internal/worker/agent/debug_remote.go) · [TestDebugRemoteResetsOnIdentityChange](../../../internal/worker/agent/debug_remote_test.go)

<!-- transition {"id":"worker-diagnostics.identity-reset","from":"worker-diagnostics.debug-active","to":"worker-diagnostics.debug-cleared","actor":"worker","event":"identity-change","outcome":"reset","end":true,"expect":{"previous_override_active":false},"source":["code:internal/worker/agent/debug_remote.go"],"test":"internal/worker/agent/debug_remote_test.go::TestDebugRemoteResetsOnIdentityChange","via":["test"],"logs":[],"noLog":"The test observes the reset of the effective debug state."} -->

#### Scenario: Allow bounded diagnostic facts with debug off

- **WHEN** an authorized diagnostics request asks for available status while temporary debug is off
- **THEN** bounded diagnostic facts are available without enabling debug capture

[Source](../../../internal/worker/agent/diag_link.go) · [TestDiagReadWithDebugOff](../../../internal/worker/agent/diag_link_test.go)

<!-- transition {"id":"worker-diagnostics.report-only","from":"worker.connected","to":"worker-diagnostics.diagnostics-read","actor":"hub","event":"read-diagnostics","outcome":"facts","end":true,"expect":{"facts_readable":true,"required_debug_enable":false},"source":["code:internal/worker/agent/diag_link.go"],"test":"internal/worker/agent/diag_link_test.go::TestDiagReadWithDebugOff","via":["test"],"logs":[],"noLog":"The fixture checks the diagnostic result with debug disabled."} -->

### Requirement: Bound local diagnostic retention and expose sink status

The Worker SHALL keep diagnostic output redacted and bounded, report live configured sink status, and keep sink shutdown from blocking the Worker’s allotted stop sequence.

#### Scenario: Remove sensitive canaries from diagnostic fields

- **WHEN** local diagnostic data includes known sensitive values
- **THEN** the sanitizer removes credential and private-value canaries from the resulting diagnostic record

[Source](../../../internal/worker/diag/redact.go) · [TestRedactCanaries](../../../internal/worker/diag/journal_test.go)

<!-- transition {"id":"worker-diagnostics.redact","from":"worker.ready","to":"worker-diagnostics.redaction-checked","actor":"worker","event":"redact-diagnostics","outcome":"sanitized","entry":true,"end":true,"expect":{"credential_canary_present":false},"source":["code:internal/worker/diag/redact.go"],"paths":["internal/worker/diag/journal.go"],"test":"internal/worker/diag/journal_test.go::TestRedactCanaries","via":["test"],"logs":[],"noLog":"The redaction test inspects the transformed record before publication."} -->

#### Scenario: Rotate stored diagnostic data by age and size

- **WHEN** the diagnostic journal reaches its configured retention or size limit
- **THEN** old records are rotated according to the limits and the recent readable window remains available

[Source](../../../internal/worker/diag/journal.go) · [TestRotationBySizeAndAge](../../../internal/worker/diag/journal_test.go)

<!-- transition {"id":"worker-diagnostics.journal","from":"worker.ready","to":"worker-diagnostics.journal-rotated","actor":"worker","event":"retain-diagnostics","outcome":"rotated","end":true,"expect":{"age_limit_enforced":true,"size_limit_enforced":true},"source":["code:internal/worker/diag/journal.go"],"test":"internal/worker/diag/journal_test.go::TestRotationBySizeAndAge","via":["test"],"logs":[],"noLog":"The fixture reads the retained segments and times."} -->

#### Scenario: Show effective sink state in Worker status

- **WHEN** the operator queries the running Worker with remote sink status available
- **THEN** status includes the effective sink configuration and reported state

[Source](../../../internal/worker/agent/status.go) · [TestStatusShowsLogSinks](../../../internal/worker/agent/status_logsinks_test.go)

<!-- transition {"id":"worker-diagnostics.sink-status","from":"worker.ready","to":"worker-diagnostics.sink-status-read","actor":"operator","event":"read-sink-status","outcome":"reported","end":true,"expect":{"sink_status_present":true},"source":["code:internal/worker/agent/status.go","worker:log_sinks"],"paths":["internal/worker/agent/mod_logsinks.go"],"test":"internal/worker/agent/status_logsinks_test.go::TestStatusShowsLogSinks","via":["test"],"logs":[],"noLog":"The test inspects the Worker status report."} -->

#### Scenario: Bound the sink shutdown budget

- **WHEN** the Worker is stopping and a remote sink cannot flush promptly
- **THEN** the log-sink module returns within its assigned share so other shutdown cleanup can finish

[Source](../../../internal/worker/agent/mod_logsinks.go) · [TestLogSinksModuleStopsWithinItsShare](../../../internal/worker/agent/status_logsinks_test.go)

<!-- transition {"id":"worker-diagnostics.sink-stop","from":"worker.ready","to":"worker-diagnostics.sink-stop-reported","actor":"worker","event":"stop-sinks","outcome":"bounded","end":true,"expect":{"stop_within_sink_budget":true},"source":["code:internal/worker/agent/mod_logsinks.go","desktop:log_sinks"],"paths":["internal/worker/agent/runtime.go"],"test":"internal/worker/agent/status_logsinks_test.go::TestLogSinksModuleStopsWithinItsShare","via":["test"],"logs":[],"noLog":"The fixture measures module stop time."} -->
