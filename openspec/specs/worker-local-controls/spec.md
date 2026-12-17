# Worker Local Runtime Controls Specification

## Purpose

Local management operations address the verified Worker instance. Stop, connection pause, work pause and Hub review have distinct effects.

## Requirements

### Requirement: Bind local mutations to the Worker that was inspected

A local runtime mutation SHALL apply to the currently addressed Worker and observe any required instance proof before changing its state.

#### Scenario: Reply before stopping the addressed Worker

- **WHEN** a local caller asks the matching Worker instance to stop
- **THEN** the local endpoint replies and then requests runtime shutdown

[Source](../../../internal/worker/agent/mod_localapi.go) · [TestLocalStopOpAsksTheRuntimeToStop](../../../internal/worker/agent/restart_pending_test.go)

<!-- transition {"id":"worker-local-controls.stop-instance","from":"worker.ready","to":"worker-local-controls.stop-requested","actor":"operator","event":"local-stop","outcome":"accepted","entry":true,"end":true,"requires":["accepted","instance-changed"],"expect":{"reply_before_shutdown":true},"source":["code:internal/worker/agent/mod_localapi.go","local:worker_stop"],"paths":["internal/worker/agent/status_local.go","internal/worker/agent/runtime.go"],"test":"internal/worker/agent/restart_pending_test.go::TestLocalStopOpAsksTheRuntimeToStop","via":["test"],"logs":[],"noLog":"The test records the acknowledgment followed by the stop request."} -->

#### Scenario: Refuse a stop naming an earlier Worker instance

- **WHEN** a local stop request identifies the previously running instance after a replacement has started
- **THEN** the replacement does not stop

[Source](../../../internal/worker/agent/mod_localapi.go) · [TestLocalStopRefusesAReplacementWorker](../../../internal/worker/agent/restart_pending_test.go)

<!-- transition {"id":"worker-local-controls.stop-replaced","from":"worker.ready","to":"worker-local-controls.stop-refused","actor":"operator","event":"local-stop","outcome":"instance-changed","end":true,"expect":{"replacement_stopped":false},"source":["code:internal/worker/agent/mod_localapi.go"],"paths":["internal/worker/agent/status_local.go"],"test":"internal/worker/agent/restart_pending_test.go::TestLocalStopRefusesAReplacementWorker","via":["test"],"logs":[],"noLog":"The test checks the conflict and absence of the stop signal."} -->

#### Scenario: Apply a Hub review only to the same live Worker state

- **WHEN** the local user confirms a Hub trust change for a particular checked Worker
- **THEN** the command applies it only when the current Worker and reviewed state still match its proof

[Source](../../../internal/worker/agent/hubexpect.go) · [TestLocalVerifyHubAppliesChangesOnlyToTheProbedWorker](../../../internal/worker/agent/mod_localapi_status_unix_test.go)

<!-- transition {"id":"worker-local-controls.verify-hub","from":"worker.ready","to":"worker-local-controls.review-applied","actor":"operator","event":"verify-hub","outcome":"matched","end":true,"expect":{"mismatching_target_changed":false,"matching_target_changed":true},"source":["code:internal/worker/agent/hubexpect.go","cli:worker verify-hub","local:worker_verify_hub"],"paths":["internal/worker/agent/mod_localapi.go","internal/cli/worker_verify_hub.go"],"test":"internal/worker/agent/mod_localapi_status_unix_test.go::TestLocalVerifyHubAppliesChangesOnlyToTheProbedWorker","via":["test"],"logs":[],"noLog":"The test submits mismatched and matching review bindings."} -->

#### Scenario: Read effective local access and its source

- **WHEN** the local operator requests the running Worker access view
- **THEN** the endpoint reports the currently delivered local access map and its status without substituting a fabricated permission where information is absent

[Source](../../../internal/worker/agent/access_view.go) · [TestAccessViewLocal](../../../internal/worker/agent/access_view_test.go)

<!-- transition {"id":"worker-local-controls.local-access","from":"worker.ready","to":"worker-local-controls.access-viewed","actor":"operator","event":"view-access","outcome":"reported","end":true,"expect":{"current_map_readable":true},"source":["code:internal/worker/agent/access_view.go","local:worker_access"],"paths":["internal/worker/agent/mod_localapi.go"],"test":"internal/worker/agent/access_view_test.go::TestAccessViewLocal","via":["test"],"logs":[],"noLog":"The test asserts the scoped read result."} -->

### Requirement: Keep connection and work lifecycle controls distinct

Local pause and work-pause actions SHALL identify the requested target state. A work pause may retain the Hub link while a connection pause prevents reconnect until resumed.

#### Scenario: Pause the Hub connection while retaining local access

- **WHEN** a local operator uses the connection pause for an enrolled running Worker
- **THEN** the Worker pauses the Hub connection and keeps its local endpoint usable for status and permitted operations

[Source](../../../internal/worker/agent/pause.go) · [TestLocalPauseOpKeepsLocalControl](../../../internal/worker/agent/pause_test.go)

<!-- transition {"id":"worker-local-controls.hard-pause","from":"worker.connected","to":"worker-pause.disconnected","actor":"operator","event":"pause-connection","outcome":"paused","entry":true,"expect":{"hub_link_paused":true,"local_control_retained":true},"source":["code:internal/worker/agent/pause.go","local:worker_pause"],"paths":["internal/worker/agent/mod_localapi.go"],"test":"internal/worker/agent/pause_test.go::TestLocalPauseOpKeepsLocalControl","via":["test"],"logs":[],"noLog":"The fixture checks the local endpoint after the pause."} -->

#### Scenario: Pause work without dropping the Hub link

- **WHEN** a local operator sets work pause on the Worker
- **THEN** the local command sets the work-paused state, which keeps the link separate from the work admission gate

[Source](../../../internal/worker/agent/pause_work.go) · [TestLocalPauseWorkOp](../../../internal/worker/agent/pause_work_test.go)

<!-- transition {"id":"worker-local-controls.work-pause","from":"worker.connected","to":"worker-pause.suspended","actor":"operator","event":"pause-work","outcome":"paused","expect":{"work_paused":true,"connection_pause_requested":false},"source":["code:internal/worker/agent/pause_work.go","local:worker_pause_work"],"paths":["internal/worker/agent/mod_localapi.go"],"test":"internal/worker/agent/pause_work_test.go::TestLocalPauseWorkOp","via":["test"],"logs":[],"noLog":"The fixture reads the paused work state and its acknowledgment."} -->

#### Scenario: Request reconnect through the local endpoint

- **WHEN** the owner requests a reconnect for the running Worker
- **THEN** the local operation passes the request to its current connector and reports the result

[Source](../../../internal/worker/agent/connector.go) · [TestLocalReconnectOp](../../../internal/worker/agent/connector_reconnect_test.go)

<!-- transition {"id":"worker-local-controls.reconnect-request","from":"worker.ready","to":"worker-local-controls.reconnect-requested","actor":"operator","event":"reconnect","outcome":"requested","end":true,"expect":{"connector_nudged":true},"source":["code:internal/worker/agent/connector.go","local:worker_reconnect"],"paths":["internal/worker/agent/mod_localapi.go"],"test":"internal/worker/agent/connector_reconnect_test.go::TestLocalReconnectOp","via":["test"],"logs":[],"noLog":"The test checks the local connector request and returned status."} -->
