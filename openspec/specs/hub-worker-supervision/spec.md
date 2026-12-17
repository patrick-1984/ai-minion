# Worker status, diagnostics and bulk updates Specification

## Purpose

An operator needs to distinguish an offline Worker, a stale page, a delayed update and a verified result. A status read must stay tied to the intended Worker and connection.

## Requirements

### Requirement: Refresh only the Worker in view

The worker page SHALL limit refreshes per Worker, permit retry after a failed request and advance the displayed check time only for a confirmed Hub list matching the Worker’s session names.

#### Scenario: Confirm the displayed list

- **WHEN** the selected Worker responds with the same names as the synchronized Hub rows
- **THEN** the response replaces the check timestamp for that Worker.

[Source](../../../internal/hub/web/page_worker.go) · [TestWorkerRefreshRoute](../../../internal/hub/web/status_checked_test.go)

<!-- transition {"id":"hub-worker-supervision.fresh","from":"hub.signed-in","to":"hub.signed-in","actor":"hub","event":"refresh-worker","outcome":"matched","stay":"The operator stays on the same Worker page.","requires":["matched","stale","cooldown"],"expect":{"checkedTimeAdvanced":true},"source":["code:internal/hub/web/page_worker.go","web:POST /workers/{worker}/refresh"],"paths":["internal/hub/web/status_checked.go"],"test":"internal/hub/web/status_checked_test.go::TestWorkerRefreshRoute","via":["test"],"logs":[],"noLog":"A status refresh does not change the Worker."} -->

#### Scenario: Avoid claiming stale rows are current

- **WHEN** the Worker answers but the Hub has not confirmed the same session list
- **THEN** the page explains the discrepancy without advancing the previous check time.

[Source](../../../internal/hub/web/page_worker.go) · [TestWorkerRefreshHonesty](../../../internal/hub/web/status_checked_test.go)

<!-- transition {"id":"hub-worker-supervision.stale","from":"hub.signed-in","to":"hub.signed-in","actor":"hub","event":"refresh-worker","outcome":"stale","stay":"Allow time for the event feed, then reload the Worker page.","expect":{"checkedTimeAdvanced":false},"source":["code:internal/hub/web/page_worker.go"],"test":"internal/hub/web/status_checked_test.go::TestWorkerRefreshHonesty","via":["test"],"logs":[],"noLog":"The message reports a read inconsistency."} -->

#### Scenario: Avoid polling the same Worker repeatedly

- **WHEN** the operator refreshes the same Worker within ten seconds of an admitted refresh
- **THEN** the limiter suppresses the repeated probe without suppressing a different Worker.

[Source](../../../internal/hub/web/status_checked.go) · [TestRefreshLimiterAllowsOnePerWorkerPer10Seconds](../../../internal/hub/web/status_checked_test.go)

<!-- transition {"id":"hub-worker-supervision.cooldown","from":"hub.signed-in","to":"hub.signed-in","actor":"hub","event":"refresh-worker","outcome":"cooldown","stay":"An admitted failure gives the slot back. Otherwise wait for the cooldown.","expect":{"seconds":10,"perWorker":true},"source":["code:internal/hub/web/status_checked.go"],"test":"internal/hub/web/status_checked_test.go::TestRefreshLimiterAllowsOnePerWorkerPer10Seconds","via":["test"],"logs":[],"noLog":"A suppressed probe makes no Worker call."} -->

### Requirement: Retain the source of a disconnect report

The Hub SHALL distinguish a plain end of stream from a confirmed close notice and correlate replayed evidence to its original connection. The diagnostics page SHALL label offline information as last known. It SHALL preserve an available debug control when a separate log read fails.

#### Scenario: Avoid guessing why a connection ended

- **WHEN** the stream ends without an authenticated close notice
- **THEN** the displayed cause remains unknown.

[Source](../../../internal/hub/workers/diag.go) · [TestDiagPlainEOFStaysUnknown](../../../internal/hub/workers/diag_test.go)

<!-- transition {"id":"hub-worker-supervision.eof","from":"hub.online","to":"hub-worker-supervision.offline","actor":"hub","event":"link-end","outcome":"unknown","requires":["unknown","confirmed"],"expect":{"confirmed":false},"source":["code:internal/hub/workers/diag.go","hub:worker_diag","internal:diag_report_v1"],"test":"internal/hub/workers/diag_test.go::TestDiagPlainEOFStaysUnknown","via":["test"],"logs":[],"noLog":"No confirmed close event exists for a plain end of stream."} -->

#### Scenario: Record a confirmed reason

- **WHEN** the current connection supplies a matching close notice
- **THEN** the Hub preserves the confirmed reason for the corresponding generation.

[Source](../../../internal/hub/workers/diag.go) · [TestDiagCloseNoticeConfirmsCause](../../../internal/hub/workers/diag_test.go)

<!-- transition {"id":"hub-worker-supervision.notice","from":"hub.online","to":"hub-worker-supervision.offline","actor":"hub","event":"link-end","outcome":"confirmed","expect":{"confirmed":true},"source":["code:internal/hub/workers/diag.go","migration:hub/0055_worker_diag"],"paths":["internal/hub/store/worker_diag.go"],"test":"internal/hub/workers/diag_test.go::TestDiagCloseNoticeConfirmsCause","via":["test"],"logs":[],"noLog":"The evidence sink is the connection history, not a second operator action."} -->

#### Scenario: Attach a replay to its original connection

- **WHEN** a delayed diagnostic arrives after the Worker has reconnected
- **THEN** the replay can enrich the older connection without changing the replacement connection’s cause.

[Source](../../../internal/hub/workers/diag.go) · [TestDiagLateReplayAttachesToItsOwnGeneration](../../../internal/hub/workers/diag_test.go)

<!-- transition {"id":"hub-worker-supervision.late","from":"hub.online","to":"hub.online","actor":"hub","event":"reconnect","outcome":"correlated","expect":{"replacementChanged":false},"source":["code:internal/hub/workers/diag.go","feature:diag.report.v1","migration:hub/0060_worker_diag_earlier"],"test":"internal/hub/workers/diag_test.go::TestDiagLateReplayAttachesToItsOwnGeneration","via":["test"],"logs":[],"noLog":"Replay updates the matching diagnostic row without attributing another disconnect.","stay":"Leave the newer Worker connection healthy while attaching the reply to its original generation."} -->

#### Scenario: Read a disconnected device

- **WHEN** an authorized operator opens diagnostics while the target is offline
- **THEN** the panel marks prior values as last known. It does not claim that they describe a live device.

[Source](../../../internal/hub/web/page_worker_diag.go) · [TestDiagPanelOfflineLastKnown](../../../internal/hub/web/page_worker_diag_test.go)

<!-- transition {"id":"hub-worker-supervision.history","from":"hub-worker-supervision.offline","to":"hub-worker-supervision.offline","actor":"hub","event":"inspect","outcome":"historical","stay":"The operator can wait for a live report or inspect an earlier connection.","expect":{"live":false},"source":["code:internal/hub/web/page_worker_diag.go","op:worker_diag_status","web:GET /w/{worker}/diag","cli:worker_diag_status"],"paths":["internal/hub/workers/diag.go"],"test":"internal/hub/web/page_worker_diag_test.go::TestDiagPanelOfflineLastKnown","via":["test"],"logs":[],"noLog":"Last-known status requires no remote action."} -->

#### Scenario: Read the journal with authority

- **WHEN** the current operator requests journal entries from a reachable Worker
- **THEN** the panel returns the authorized journal slice for that Worker.

[Source](../../../internal/hub/web/page_worker_diag.go) · [TestDiagPanelReadsTheJournal](../../../internal/hub/web/page_worker_diag_test.go)

<!-- transition {"id":"hub-worker-supervision.read","from":"hub.online","to":"hub.online","actor":"hub","event":"inspect","outcome":"journal","stay":"The operator can request another permitted range.","expect":{"workerScoped":true},"source":["code:internal/hub/web/page_worker_diag.go","web:POST /w/{worker}/diag","feature:diag.read.v1"],"test":"internal/hub/web/page_worker_diag_test.go::TestDiagPanelReadsTheJournal","via":["test"],"logs":[],"noLog":"A diagnostic read is separate from changing the debug level."} -->

#### Scenario: Respect the remote debug opt-in

- **WHEN** the Worker refuses a debug level change
- **THEN** the panel shows the refusal instead of claiming the requested level became active.

[Source](../../../internal/hub/web/page_worker_debug.go) · [TestDebugPostSwitchesAndShowsRefusals](../../../internal/hub/web/page_worker_debug_test.go)

<!-- transition {"id":"hub-worker-supervision.debug","from":"hub.online","to":"hub.online","actor":"hub","event":"debug","outcome":"refused","stay":"The operator can inspect the reason and the current level.","expect":{"successClaimed":false},"source":["code:internal/hub/web/page_worker_debug.go","web:GET /w/{worker}/debug","web:POST /w/{worker}/debug","setting:allow_debug_remote"],"test":"internal/hub/web/page_worker_debug_test.go::TestDebugPostSwitchesAndShowsRefusals","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured.","requires":["refused","partial"]} -->

#### Scenario: Keep debug controls available

- **WHEN** the independent log request fails after a level change
- **THEN** debug controls remain usable and the log failure is shown separately.

[Source](../../../internal/hub/web/page_worker_debug.go) · [TestDebugSwitchKeepsControlsWhenTheLogReadFails](../../../internal/hub/web/page_worker_debug_test.go)

<!-- transition {"id":"hub-worker-supervision.no-log","from":"hub.online","to":"hub.online","actor":"hub","event":"debug","outcome":"partial","stay":"A new log request need not repeat the level change.","expect":{"controlsPresent":true},"source":["code:internal/hub/web/page_worker_debug.go"],"test":"internal/hub/web/page_worker_debug_test.go::TestDebugSwitchKeepsControlsWhenTheLogReadFails","via":["test"],"logs":[],"noLog":"The panel renders the failed read independently of the change."} -->

### Requirement: Bound and reconcile bulk dispatch

The Hub SHALL atomically reserve a Worker and one of eight concurrent slots before dispatch. Concurrent clicks SHALL NOT duplicate an active reservation. On dequeue the Hub SHALL refresh the Worker and target and recheck the initiating administrator’s authority. It SHALL retain uncertain deliveries until reconciliation or the tracking deadline.

#### Scenario: Reserve a single Worker atomically

- **WHEN** concurrent clicks include the same eligible Worker
- **THEN** only one reservation owns that Worker and the global limit remains eight.

[Source](../../../internal/hub/web/page_worker_update_queue.go) · [TestBulkReservationIsAtomic](../../../internal/hub/web/page_worker_update_test.go)

<!-- transition {"id":"hub-worker-supervision.slot","from":"hub.signed-in","to":"hub-worker-supervision.running","actor":"hub","event":"update-all","outcome":"reserved","requires":["reserved","queued"],"expect":{"concurrency":8,"reservationsPerWorker":1},"source":["code:internal/hub/web/page_worker_update_queue.go"],"test":"internal/hub/web/page_worker_update_test.go::TestBulkReservationIsAtomic","via":["test"],"logs":[],"noLog":"Reservation is an in-memory scheduling step."} -->

#### Scenario: Reach the ninth Worker

- **WHEN** eight updates are already running and another eligible target is selected
- **THEN** the ninth waits with a visible queued status until a slot is free.

[Source](../../../internal/hub/web/page_worker_update_queue.go) · [TestUpdateAllQueuesBeyondEight](../../../internal/hub/web/page_worker_update_test.go)

<!-- transition {"id":"hub-worker-supervision.queue","from":"hub.signed-in","to":"hub-worker-supervision.queued","actor":"hub","event":"update-all","outcome":"queued","expect":{"startedImmediately":false},"source":["code:internal/hub/web/page_worker_update_queue.go"],"test":"internal/hub/web/page_worker_update_test.go::TestUpdateAllQueuesBeyondEight","via":["test"],"logs":[],"noLog":"Queueing is distinct from the update audit at dispatch."} -->

#### Scenario: Use current eligibility

- **WHEN** a slot opens and a previously queued Worker is available
- **THEN** the Hub refreshes the target and dispatches with the original administrator’s current rights. Ineligible entries retain a visible outcome.

[Source](../../../internal/hub/web/page_worker_update_queue.go) · [TestUpdateAllDequeueRechecksAndKeepsOutcomes](../../../internal/hub/web/page_worker_update_test.go)

<!-- transition {"id":"hub-worker-supervision.dequeue","from":"hub-worker-supervision.queued","to":"hub-worker-supervision.running","actor":"hub","event":"dequeue","outcome":"eligible","guard":"target is still eligible","expect":{"recheck":true},"source":["code:internal/hub/web/page_worker_update_queue.go"],"test":"internal/hub/web/page_worker_update_test.go::TestUpdateAllDequeueRechecksAndKeepsOutcomes","via":["test"],"logs":[],"noLog":"This probe observes the dispatch decision.","requires":["eligible","expired"]} -->

#### Scenario: Retain the slot on an uncertain reply

- **WHEN** a bulk send may have reached the Worker before its acknowledgement was lost
- **THEN** the Hub keeps tracking that Worker without sending a duplicate update.

[Source](../../../internal/hub/web/page_worker_update_queue.go) · [TestUpdateAllKeepsLostAcknowledgements](../../../internal/hub/web/page_worker_update_test.go)

<!-- transition {"id":"hub-worker-supervision.lost","from":"hub-worker-supervision.running","to":"hub-worker-supervision.running","actor":"hub","event":"follow","outcome":"uncertain","stay":"Poll current status or observe the installed build before freeing the slot.","expect":{"resent":false},"source":["code:internal/hub/web/page_worker_update_queue.go"],"test":"internal/hub/web/page_worker_update_test.go::TestUpdateAllKeepsLostAcknowledgements","via":["test"],"logs":[],"noLog":"The queue cannot claim a terminal result from a missing reply.","requires":["uncertain","settled"]} -->

#### Scenario: Finish tracking an update

- **WHEN** the Hub can reconcile the Worker or the running target remains unreachable past its tracking deadline
- **THEN** the queue releases the slot with the observed outcome or an explicit unreachable state. A timeout does not establish installation.

[Source](../../../internal/hub/web/page_worker_update_queue.go) · [TestUpdateAllBoundsUnreachableAndWaiting](../../../internal/hub/web/page_worker_update_test.go)

<!-- transition {"id":"hub-worker-supervision.finish","from":"hub-worker-supervision.running","to":"hub-worker-supervision.finished","actor":"hub","event":"follow","outcome":"settled","end":true,"expect":{"slotReleased":true},"source":["code:internal/hub/web/page_worker_update_queue.go"],"test":"internal/hub/web/page_worker_update_test.go::TestUpdateAllBoundsUnreachableAndWaiting","via":["test"],"logs":[],"noLog":"The queue records its own tracking outcome separately from a device result."} -->

#### Scenario: Bound the waiting list

- **WHEN** a queued Worker never becomes dispatchable
- **THEN** the queue expires the waiting item with a visible outcome instead of holding it forever.

[Source](../../../internal/hub/web/page_worker_update_queue.go) · [TestUpdateAllBoundsUnreachableAndWaiting](../../../internal/hub/web/page_worker_update_test.go)

<!-- transition {"id":"hub-worker-supervision.timeout","from":"hub-worker-supervision.queued","to":"hub-worker-supervision.finished","actor":"hub","event":"dequeue","outcome":"expired","expect":{"dispatched":false},"source":["code:internal/hub/web/page_worker_update_queue.go"],"test":"internal/hub/web/page_worker_update_test.go::TestUpdateAllBoundsUnreachableAndWaiting","via":["test"],"logs":[],"noLog":"Expiration before dispatch has no device effect."} -->
