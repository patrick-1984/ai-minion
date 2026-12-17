# Hub Audit Trail Specification

## Purpose

The Hub records structured audit facts for security-relevant operations. Authorized administrators can query that durable trail. Log export observes committed rows independently of the primary audit store.

## Requirements

### Requirement: Record bounded and attributable audit facts

The Hub SHALL validate audit metadata, record who acted and whom they represented, and preserve the resource, action and outcome where known. Audit detail may contain only fields accepted by the structured grammar.

#### Scenario: Write an attributable audit record

- **WHEN** an audit producer submits a valid action and actor
- **THEN** the Hub stores a unique UUIDv7 and its timestamp in Unix milliseconds with the supplied actor, target and outcome

[Source](../../../internal/hub/audit/audit.go) · [TestRecordWritesRowWithUUIDv7AndUnixMS](../../../internal/hub/audit/audit_test.go)

<!-- transition {"id":"hub-audit.record","from":"hub.ready","to":"hub-audit.record-stored","actor":"hub","event":"record","outcome":"stored","entry":true,"requires":["stored","invalid"],"expect":{"id_kind":"uuidv7","timestamp_unit":"milliseconds","persisted":true},"source":["code:internal/hub/audit/audit.go","hub:audit","migration:hub/0001_audit","migration:hub/0033_audit_attribution"],"paths":["internal/hub/store/audit.go"],"test":"internal/hub/audit/audit_test.go::TestRecordWritesRowWithUUIDv7AndUnixMS","via":["test"],"logs":[],"noLog":"The test reads the exact fields from the database."} -->

#### Scenario: Reject audit content outside the supported fields

- **WHEN** a submitted audit event includes an oversized or invalid field
- **THEN** validation fails before any such event becomes a durable audit record

[Source](../../../internal/hub/audit/audit.go) · [TestOversizeFieldIsRejectedAndNotWritten](../../../internal/hub/audit/audit_test.go)

<!-- transition {"id":"hub-audit.invalid","from":"hub.ready","to":"hub-audit.record-refused","actor":"hub","event":"record","outcome":"invalid","end":true,"expect":{"invalid_rows":0,"valid_boundary_rows":5},"source":["code:internal/hub/audit/audit.go"],"test":"internal/hub/audit/audit_test.go::TestOversizeFieldIsRejectedAndNotWritten","via":["test"],"logs":[],"noLog":"The fixture verifies the saved row count and field limits."} -->

#### Scenario: Commit the audit entry with its related mutation

- **WHEN** a transaction records an audit event and then either commits or rolls back
- **THEN** the record becomes durable only when the transaction commits. A rolled-back event is not exported

[Source](../../../internal/hub/audit/audit.go) · [TestRecordTxExportsOnlyAfterCommit](../../../internal/hub/audit/audit_test.go)

<!-- transition {"id":"hub-audit.transaction","from":"hub-audit.record-stored","to":"hub-audit.transaction-observed","actor":"hub","event":"commit","outcome":"atomic","end":true,"expect":{"committed_export_count":1,"rolled_back_exports":0},"source":["code:internal/hub/audit/audit.go"],"paths":["internal/hub/store/audit.go"],"test":"internal/hub/audit/audit_test.go::TestRecordTxExportsOnlyAfterCommit","via":["test"],"logs":["audit@hub-log"]} -->

#### Scenario: Attribute a Worker local report to the authenticated Worker

- **WHEN** a connected Worker reports an allowed local operation with a valid report identity
- **THEN** the event names the Worker local actor and the target session when supplied. Free-form reasons and unsupported operation names are refused

[Source](../../../internal/hub/workers/local_audit.go) · [TestLocalAuditEvent](../../../internal/hub/workers/local_audit_test.go)

<!-- transition {"id":"hub-audit.report-local","from":"hub.online","to":"hub-audit.local-observed","actor":"worker","event":"report","outcome":"attributed","entry":true,"expect":{"actor_origin":"worker-local","unsupported_fields_accepted":false},"source":["code:internal/hub/workers/local_audit.go","internal:local_audit_v1"],"paths":["internal/hub/audit/audit.go"],"test":"internal/hub/workers/local_audit_test.go::TestLocalAuditEvent","via":["test"],"logs":[],"noLog":"The unit test checks validated event fields before store submission."} -->

#### Scenario: Acknowledge local audit only after its record commits

- **WHEN** the local audit report repeats or its initial store write fails
- **THEN** a committed report is recognized as a duplicate and a failed write cannot be acknowledged as recorded

[Source](../../../internal/hub/workers/local_audit.go) · [TestLocalAuditAcknowledgesOnlyCommittedReports](../../../internal/hub/workers/local_audit_test.go)

<!-- transition {"id":"hub-audit.report-ack","from":"hub-audit.local-observed","to":"hub-audit.local-settled","actor":"hub","event":"acknowledge","outcome":"commit-gated","end":true,"expect":{"ack_before_commit":false,"repeat_second_row":false},"source":["code:internal/hub/workers/local_audit.go"],"paths":["internal/hub/store/audit.go"],"test":"internal/hub/workers/local_audit_test.go::TestLocalAuditAcknowledgesOnlyCommittedReports","via":["test"],"logs":[],"noLog":"The fixture measures acknowledgment and durable row count."} -->

### Requirement: Read and export audit with separate durability

The Hub SHALL paginate authorized audit queries by stable ordering across equal timestamps. A configured log sink receives a bounded asynchronous projection of committed audit records.

#### Scenario: Page matching audit records once across equal timestamps

- **WHEN** a Hub administrator reads successive filtered pages of audit results using the returned cursor
- **THEN** records appear newest first and each matching event appears once even when several share a timestamp

[Source](../../../internal/hub/audit/audit.go) · [TestListPaginatesWithCursorIncludingEqualTimestamps](../../../internal/hub/audit/audit_test.go)

<!-- transition {"id":"hub-audit.read-audit","from":"hub.signed-in","to":"hub-audit.audit-page","actor":"administrator","event":"list-audit","outcome":"page","entry":true,"end":true,"requires":["page","invalid-cursor"],"expect":{"descending":true,"duplicates":0,"page_cursor_stable":true},"source":["code:internal/hub/audit/audit.go","op:audit_list","web:GET /admin/audit","cli:audit_list","http:GET /api/v1/audit"],"paths":["internal/hub/store/audit.go","internal/hub/web/page_audit.go"],"test":"internal/hub/audit/audit_test.go::TestListPaginatesWithCursorIncludingEqualTimestamps","via":["test"],"logs":[],"noLog":"The query fixture checks ordered rows and duplicate IDs."} -->

#### Scenario: Reject a cursor used with different filters

- **WHEN** an administrator continues an audit query with filters that differ from the query that produced its cursor
- **THEN** the cursor is refused rather than silently changing the page’s selection

[Source](../../../internal/hub/audit/audit.go) · [TestCursorKeepsFiltersConsistent](../../../internal/hub/audit/audit_test.go)

<!-- transition {"id":"hub-audit.audit-cursor-mismatch","from":"hub.signed-in","to":"hub-audit.audit-query-refused","actor":"administrator","event":"list-audit","outcome":"invalid-cursor","end":true,"expect":{"query_accepted":false},"source":["code:internal/hub/audit/audit.go"],"paths":["internal/hub/store/audit.go"],"test":"internal/hub/audit/audit_test.go::TestCursorKeepsFiltersConsistent","via":["test"],"logs":[],"noLog":"The query checks the cursor validation error."} -->

#### Scenario: Correlate audit output with the request identifier

- **WHEN** a valid successful audit action and a failed login are recorded with a Hub-assigned request identifier
- **THEN** the log projection includes the request ID, the successful action at info level and the failed outcome at warn level

[Source](../../../internal/hub/audit/audit.go) · [TestRecordLogsInfoAndWarnWithRequestID](../../../internal/hub/audit/audit_test.go)

<!-- transition {"id":"hub-audit.log-observed","from":"hub-audit.record-stored","to":"hub-audit.exported","actor":"hub","event":"project","outcome":"logged","end":true,"requires":["logged","sink-stalled"],"expect":{"request_id_preserved":true,"success_level":"INFO","failure_level":"WARN"},"source":["code:internal/hub/audit/audit.go"],"paths":["internal/hub/server/mod_diagnostics.go"],"test":"internal/hub/audit/audit_test.go::TestRecordLogsInfoAndWarnWithRequestID","via":["test"],"logs":["audit@hub-log"]} -->

#### Scenario: Forward a committed audit row produced by a trigger

- **WHEN** a security mutation produces a committed audit row through a database trigger
- **THEN** the sink receives the committed row through the audit observer

[Source](../../../internal/hub/store/audit.go) · [TestTriggerGrantAuditReachesTheLogSink](../../../internal/hub/audit/sql_export_test.go)

<!-- transition {"id":"hub-audit.sql-forward","from":"hub-audit.record-stored","to":"hub-audit.exported","actor":"hub","event":"forward","outcome":"sent","expect":{"committed_event_observed":true},"source":["code:internal/hub/store/audit.go","migration:hub/0036_audit_export"],"paths":["internal/hub/audit/audit.go"],"test":"internal/hub/audit/sql_export_test.go::TestTriggerGrantAuditReachesTheLogSink","via":["test"],"logs":["audit@hub-log"]} -->

#### Scenario: Preserve the durable trail when output stalls

- **WHEN** the audit log output stalls while the Hub records another valid action
- **THEN** committing to the primary audit store remains possible without waiting for the stalled log output

[Source](../../../internal/hub/audit/audit.go) · [TestStalledLogOutputDoesNotBlockCommits](../../../internal/hub/audit/audit_test.go)

<!-- transition {"id":"hub-audit.slow-log","from":"hub-audit.record-stored","to":"hub-audit.record-stored","actor":"hub","event":"project","outcome":"sink-stalled","stay":"The durable entry can still be read even if export is delayed or dropped.","expect":{"row_committed":true,"blocked_on_output":false},"source":["code:internal/hub/audit/audit.go"],"paths":["internal/hub/store/audit.go"],"test":"internal/hub/audit/audit_test.go::TestStalledLogOutputDoesNotBlockCommits","via":["test"],"logs":[],"noLog":"The probe measures primary commit completion while blocking output."} -->
