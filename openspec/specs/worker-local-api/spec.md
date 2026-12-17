# Worker Local API and Status Specification

## Purpose

The Worker offers same-user control and status without relying on a Hub link. The local protocol distinguishes a verified running Worker from absent or stale saved state.

## Requirements

### Requirement: Bind local access to the intended user and endpoint

The Worker SHALL use a verified private local endpoint for each installation. It SHALL preserve a live existing listener and replace only a verified stale socket where Unix sockets are used.

#### Scenario: Create a private local Unix socket

- **WHEN** the Worker starts its local API in a valid private runtime directory
- **THEN** the socket is created for the local owner and is removed when the listener closes

[Source](../../../internal/worker/agent/mod_localapi.go) · [TestListenCreatesAPrivateSocketInAPrivateDirectory](../../../internal/worker/localapi/socket_unix_test.go)

<!-- transition {"id":"worker-local-api.listen-unix","from":"worker-runtime.initializing","to":"worker-local-api.local-ready","actor":"worker","event":"listen-unix","outcome":"private","requires":["private","live-exists","stale-replaced"],"expect":{"owner_only":true,"private_directory":true},"source":["code:internal/worker/agent/mod_localapi.go","worker:localapi"],"paths":["internal/worker/localapi/socket_unix.go"],"test":"internal/worker/localapi/socket_unix_test.go::TestListenCreatesAPrivateSocketInAPrivateDirectory","via":["test"],"logs":[],"noLog":"The test verifies the endpoint and parent modes."} -->

#### Scenario: Do not displace a live local socket

- **WHEN** a second Worker sees a live socket at the same local endpoint
- **THEN** the new attempt is refused and the running Worker keeps its endpoint

[Source](../../../internal/worker/agent/mod_localapi.go) · [TestLocalAPIModuleRefusesToTakeOverALiveSocket](../../../internal/worker/agent/mod_localapi_unix_test.go)

<!-- transition {"id":"worker-local-api.existing-live","from":"worker-runtime.initializing","to":"worker-local-api.endpoint-owned","actor":"worker","event":"listen-unix","outcome":"live-exists","end":true,"expect":{"existing_endpoint_preserved":true,"second_listener":false},"source":["code:internal/worker/agent/mod_localapi.go"],"paths":["internal/worker/localapi/socket_unix.go"],"test":"internal/worker/agent/mod_localapi_unix_test.go::TestLocalAPIModuleRefusesToTakeOverALiveSocket","via":["test"],"logs":[],"noLog":"The fixture confirms the first listener remains available."} -->

#### Scenario: Replace a stale local socket

- **WHEN** a Worker finds a same-user stale socket that no process answers
- **THEN** it replaces the stale endpoint and can provide local service through the same address

[Source](../../../internal/worker/agent/mod_localapi.go) · [TestLocalAPIModuleReplacesAStaleSocket](../../../internal/worker/agent/mod_localapi_unix_test.go)

<!-- transition {"id":"worker-local-api.existing-stale","from":"worker-runtime.initializing","to":"worker-local-api.local-ready","actor":"worker","event":"listen-unix","outcome":"stale-replaced","expect":{"stale_socket_replaced":true},"source":["code:internal/worker/agent/mod_localapi.go"],"paths":["internal/worker/localapi/socket_unix.go"],"test":"internal/worker/agent/mod_localapi_unix_test.go::TestLocalAPIModuleReplacesAStaleSocket","via":["test"],"logs":[],"noLog":"The test dials the replaced endpoint after startup."} -->

#### Scenario: Use the stable macOS local socket location

- **WHEN** the current process has a different temporary-directory environment than the macOS launch agent
- **THEN** both resolve the same per-user endpoint location instead of using a transient shell TMPDIR

[Source](../../../internal/worker/localapi/endpoint.go) · [TestEndpointSocketPathOnMacOSIgnoresTMPDIR](../../../internal/worker/localapi/endpoint_unix_test.go)

<!-- transition {"id":"worker-local-api.macos-endpoint","from":"worker.ready","to":"worker-local-api.macos-endpoint","actor":"worker","event":"compute-endpoint","outcome":"stable","end":true,"expect":{"uses_tmpdir_override":false},"source":["code:internal/worker/localapi/endpoint.go"],"test":"internal/worker/localapi/endpoint_unix_test.go::TestEndpointSocketPathOnMacOSIgnoresTMPDIR","via":["test"],"logs":[],"noLog":"The test compares the computed socket paths."} -->

#### Scenario: Protect the Windows named pipe for the intended user

- **WHEN** the Windows Worker opens its local named pipe
- **THEN** the pipe security descriptor admits the selected user and SYSTEM and is protected from inherited access entries

[Source](../../../internal/worker/localapi/pipe_windows.go) · [TestPipeACLIsProtectedAndNamesOnlyTheUserAndSystem](../../../internal/worker/localapi/pipe_windows_test.go)

<!-- transition {"id":"worker-local-api.listen-windows","from":"worker-runtime.initializing","to":"worker-local-api.local-ready","actor":"worker","event":"listen-windows","outcome":"private","expect":{"pipe_acl_protected":true,"allowed_identities":["user","system"]},"source":["code:internal/worker/localapi/pipe_windows.go"],"paths":["internal/worker/localapi/endpoint.go"],"test":"internal/worker/localapi/pipe_windows_test.go::TestPipeACLIsProtectedAndNamesOnlyTheUserAndSystem","via":["test"],"logs":[],"noLog":"The Windows test inspects the actual pipe security descriptor."} -->

#### Scenario: Reject a pipe name for a different Windows user

- **WHEN** a Windows process tries to open another user’s Worker pipe name
- **THEN** the endpoint is refused without serving local calls

[Source](../../../internal/worker/localapi/pipe_windows.go) · [TestListenRefusesThePipeOfAnotherUser](../../../internal/worker/localapi/pipe_windows_test.go)

<!-- transition {"id":"worker-local-api.reject-foreign-pipe","from":"worker-local-api.local-ready","to":"worker-local-api.foreign-pipe-denied","actor":"worker","event":"verify-pipe","outcome":"denied","end":true,"expect":{"foreign_pipe_listened":false},"source":["code:internal/worker/localapi/pipe_windows.go"],"paths":["internal/worker/localapi/endpoint.go"],"test":"internal/worker/localapi/pipe_windows_test.go::TestListenRefusesThePipeOfAnotherUser","via":["test"],"logs":[],"noLog":"The test compares the result for a different user SID."} -->

### Requirement: Run local calls with local authority and bounded framing

The local endpoint SHALL derive access from the verified local caller rather than caller-supplied action fields. It SHALL return a typed result or error and cancel pending work on disconnect or shutdown.

#### Scenario: Use local owner actions regardless of request claims

- **WHEN** the same-user client submits an operation with its own action claims
- **THEN** the local API executes with the verified local owner’s actions. The request payload cannot broaden or reduce the caller’s local role

[Source](../../../internal/worker/localapi/server.go) · [TestLocalOwnerHoldsEveryActionWhateverTheRequestSays](../../../internal/worker/localapi/server_test.go)

<!-- transition {"id":"worker-local-api.local-op","from":"worker-local-api.local-ready","to":"worker-local-api.local-ready","actor":"operator","event":"call","outcome":"authorized","stay":"The endpoint can accept another separately framed local request.","requires":["authorized","bad-frame","disconnected"],"expect":{"authority_source":"local-owner","payload_changes_actions":false},"source":["code:internal/worker/localapi/server.go"],"paths":["internal/worker/agent/mod_localapi.go"],"test":"internal/worker/localapi/server_test.go::TestLocalOwnerHoldsEveryActionWhateverTheRequestSays","via":["test"],"logs":[],"noLog":"The fixture inspects the actions passed to the executor."} -->

#### Scenario: Reject invalid local requests before execution

- **WHEN** an incoming local call has invalid request framing or arguments
- **THEN** the server rejects it and does not call the executor

[Source](../../../internal/worker/localapi/server.go) · [TestBadRequestsAreRefusedWithoutCallingTheExecutor](../../../internal/worker/localapi/server_test.go)

<!-- transition {"id":"worker-local-api.local-invalid","from":"worker-local-api.local-ready","to":"worker-local-api.local-ready","actor":"operator","event":"call","outcome":"bad-frame","stay":"Other independent connections can still submit valid requests.","expect":{"executor_called":false},"source":["code:internal/worker/localapi/server.go"],"test":"internal/worker/localapi/server_test.go::TestBadRequestsAreRefusedWithoutCallingTheExecutor","via":["test"],"logs":[],"noLog":"The fixture observes the error and checks the executor call count."} -->

#### Scenario: Cancel the operation when its caller disconnects

- **WHEN** a local caller disconnects while a cancellable operation is active
- **THEN** the executor context is cancelled and later requests remain independent

[Source](../../../internal/worker/localapi/server.go) · [TestDisconnectCancelsTheOperation](../../../internal/worker/localapi/server_test.go)

<!-- transition {"id":"worker-local-api.local-disconnect","from":"worker-local-api.local-ready","to":"worker-local-api.local-ready","actor":"operator","event":"call","outcome":"disconnected","stay":"A new local connection can use the listener.","expect":{"executor_context_cancelled":true},"source":["code:internal/worker/localapi/server.go"],"test":"internal/worker/localapi/server_test.go::TestDisconnectCancelsTheOperation","via":["test"],"logs":[],"noLog":"The test observes cancellation in the operation callback."} -->

#### Scenario: Stream progress before the final result

- **WHEN** the local CLI uses an operation that emits progress
- **THEN** progress frames precede the terminal result, and the connection closes after completion

[Source](../../../internal/worker/localapi/server.go) · [TestProgressFramesPrecedeTheResult](../../../internal/worker/localapi/server_test.go)

<!-- transition {"id":"worker-local-api.local-progress","from":"worker-local-api.local-ready","to":"worker-local-api.local-ready","actor":"worker","event":"stream-result","outcome":"completed","stay":"The listener remains available to other calls.","expect":{"progress_precedes_terminal":true,"terminal_results":1},"source":["code:internal/worker/localapi/server.go"],"paths":["internal/worker/agent/mod_localapi.go"],"test":"internal/worker/localapi/server_test.go::TestProgressFramesPrecedeTheResult","via":["test"],"logs":[],"noLog":"The test reads the framed progress and result."} -->

#### Scenario: Cancel in-flight local requests during shutdown

- **WHEN** the Worker shuts down while local operations are active
- **THEN** the listener rejects new work and cancels operations in flight before the shutdown wait completes

[Source](../../../internal/worker/localapi/server.go) · [TestCloseCancelsOperationsInFlightAndWaits](../../../internal/worker/localapi/server_test.go)

<!-- transition {"id":"worker-local-api.local-stop","from":"worker-local-api.local-ready","to":"worker-local-api.local-stopped","actor":"worker","event":"close","outcome":"cancelled","end":true,"expect":{"inflight_cancelled":true,"close_waited":true},"source":["code:internal/worker/localapi/server.go"],"paths":["internal/worker/agent/mod_localapi.go"],"test":"internal/worker/localapi/server_test.go::TestCloseCancelsOperationsInFlightAndWaits","via":["test"],"logs":[],"noLog":"The test checks the closed listener and cancellation signal."} -->

### Requirement: Distinguish live status from stored and unknown facts

The status command SHALL identify live facts from the verified local endpoint, preserve known saved settings when the Worker is unreachable and report unavailable measures as unknown.

#### Scenario: Use the answering local Worker for live status

- **WHEN** a local operator asks for status while the Worker is listening on its own socket
- **THEN** the command uses the answering Worker’s live result when reporting activity and the Worker connection state

[Source](../../../internal/cli/worker_status.go) · [TestWorkerStatusAsksTheRunningWorkerOverItsSocket](../../../internal/cli/worker_status_unix_test.go)

<!-- transition {"id":"worker-local-api.status-live","from":"worker-local-api.local-ready","to":"worker-local-api.status-live","actor":"operator","event":"status","outcome":"live","end":true,"expect":{"local_endpoint_queried":true,"live_status_used":true},"source":["code:internal/cli/worker_status.go","local:worker_status"],"paths":["internal/worker/agent/status_local.go","internal/worker/agent/mod_localapi.go"],"test":"internal/cli/worker_status_unix_test.go::TestWorkerStatusAsksTheRunningWorkerOverItsSocket","via":["test"],"logs":[],"noLog":"The test supplies a verified local reply and checks the resulting status."} -->

#### Scenario: Keep activity unknown when the Worker cannot be reached

- **WHEN** an operator requests local status and there is no verified response from a running Worker
- **THEN** saved state is reported where available and the command does not claim that a Worker is running or that the Hub is reachable

[Source](../../../internal/cli/worker_status.go) · [TestWorkerStatusClaimsNothingAboutAWorkerItDidNotReach](../../../internal/cli/worker_status_test.go)

<!-- transition {"id":"worker-local-api.status-unknown","from":"worker-local-api.inspect","to":"worker-local-api.status-unknown","actor":"operator","event":"status","outcome":"unknown","entry":true,"end":true,"expect":{"running_claimed":false,"hub_reachable_claimed":false},"source":["code:internal/cli/worker_status.go"],"paths":["internal/worker/agent/status.go","internal/worker/agent/status_startup.go"],"test":"internal/cli/worker_status_test.go::TestWorkerStatusClaimsNothingAboutAWorkerItDidNotReach","via":["test"],"logs":[],"noLog":"The CLI test checks the distinction between stored and live facts."} -->

#### Scenario: Exclude key material from status output

- **WHEN** a Worker has saved enrollment material and the operator requests status
- **THEN** the status representation identifies the Worker without printing the keys themselves

[Source](../../../internal/worker/agent/status.go) · [TestStatusNeverPrintsKeyMaterial](../../../internal/worker/agent/status_test.go)

<!-- transition {"id":"worker-local-api.status-redacted","from":"worker-local-api.local-ready","to":"worker-local-api.status-redacted","actor":"operator","event":"inspect-secrets","outcome":"safe","end":true,"expect":{"key_material_printed":false},"source":["code:internal/worker/agent/status.go"],"paths":["internal/cli/worker_status.go"],"test":"internal/worker/agent/status_test.go::TestStatusNeverPrintsKeyMaterial","via":["test"],"logs":[],"noLog":"The test scans status output for sensitive material."} -->
