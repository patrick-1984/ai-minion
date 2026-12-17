# Thin Worker protocol and operations Specification

## Purpose

The portable Thin Worker runs a bounded C implementation of the Worker protocol 3.0. Platform adapters provide time, entropy, private state, network I/O and session input and output.

## Requirements

### Requirement: Enroll and reconnect with durable pinned Hub identity

A Thin Worker SHALL join using a valid small-device invitation and persist its native identity before enrolling. It SHALL trust the authenticated protocol root and certificate, persist its accepted pin and serial before use, and recover a known current identity through reconnect and verified rotation.

#### Scenario: Use a one-time invitation to enroll one pending Thin Worker

- **WHEN** the Thin Worker receives a one-time small-device invitation for the authenticated Hub and a suitable clock
- **THEN** it saves its operating identity and enrollment, erases the invitation after the welcome and appears pending in the Hub.

[Source](../../../clients/core/mt_worker.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.enroll","from":"thin-worker-core.unpaired","to":"thin.enrolled","actor":"thin-worker","event":"enroll-with-invitation","outcome":"pending","entry":true,"expect":{"pending":true,"importFilePresent":false,"storedInvitePresent":false},"source":["code:clients/core/mt_worker.c"],"paths":["clients/core/mt_platform.h","clients/linux/main.c"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The interoperability fixture checks the Hub pending record and local credential cleanup."} -->

#### Scenario: Malformed invitation cannot begin enrollment

- **WHEN** the unpaired Thin Worker reads a malformed invitation from its local state
- **THEN** it reports invalid input before opening an enrollment connection.

[Source](../../../clients/core/mt_worker.c) · [README.md](../../../clients/README.md)

<!-- transition {"id":"thin-worker-core.invalid-invite","from":"thin-worker-core.unpaired","to":"thin-worker-core.unpaired","actor":"thin-worker","event":"enroll-with-invitation","outcome":"bad-invitation","stay":"The operator can provide a valid invitation.","requires":["pending","bad-invitation"],"expect":{"enrollmentStarted":false},"source":["code:clients/core/mt_worker.c"],"paths":["clients/core/mt_enc.c"],"test":"clients/README.md","via":["manual"],"logs":[],"noLog":"The guarded early return precedes any enrollment operation."} -->

#### Scenario: Approved Thin Worker starts the live session event feed

- **WHEN** the owner or administrator approves the pending Thin Worker
- **THEN** its subsequent approved link makes its shared shell session visible to authorized Hub callers.

[Source](../../../clients/core/mt_worker.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.approval","from":"thin.enrolled","to":"thin.connected","actor":"thin-worker","event":"receive-approval","outcome":"connected","expect":{"approvalOutcome":"delivered","sessionListed":true},"source":["code:clients/core/mt_worker.c"],"paths":["internal/hub/workers/approve.go"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Client restart reuses the enrolled identity

- **WHEN** the Thin Worker restarts with its existing state and without an invitation
- **THEN** the same Hub Worker becomes online and its shared session continues to accept authorized commands.

[Source](../../../clients/core/mt_worker.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.restart","from":"thin.connected","to":"thin.connected","actor":"thin-worker","event":"restart","outcome":"resumed","stay":"The old enrollment remains the one presented to the Hub.","expect":{"sameWorkerId":true,"connectedAfterRestart":true,"sessionAvailable":true},"source":["code:clients/core/mt_worker.c"],"paths":["clients/linux/main.c"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The restart probe observes normal connect-mode reuse rather than a second invitation enrollment."} -->

#### Scenario: Hub certificate reissue resumes the same Thin Worker

- **WHEN** the Hub reissues the operational certificate for the pinned root
- **THEN** the Thin Worker reconnects and serves the existing session under the same Worker identity.

[Source](../../../clients/core/mt_worker.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.reissue","from":"thin.connected","to":"thin.connected","actor":"hub","event":"reissue-certificate","outcome":"reconnected","stay":"The accepted new certificate becomes the effective serial memory.","expect":{"sameWorkerId":true,"sessionReadable":true},"source":["code:clients/core/mt_worker.c"],"paths":["clients/core/mt_proto.c","internal/hub/hubid/api.go"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Signed Hub root transition preserves pairing

- **WHEN** the Hub publishes a signed root transition and closes the previous link
- **THEN** the Thin Worker verifies the chain, reconnects and serves the same Worker session.

[Source](../../../clients/core/mt_worker.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.rotate","from":"thin.connected","to":"thin.connected","actor":"hub","event":"rotate-root","outcome":"reconnected","stay":"The new root is now the trusted pin.","expect":{"sameWorkerId":true,"sessionReadableAfterRotation":true},"source":["code:clients/core/mt_worker.c"],"paths":["clients/core/mt_proto.c","internal/hub/hubid/api.go"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Thin Worker reconnects after Hub restart

- **WHEN** the Hub stops and restarts from its existing data
- **THEN** the same Thin Worker reconnects without a new invitation.

[Source](../../../clients/core/mt_worker.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.hub-restart","from":"thin.connected","to":"thin.connected","actor":"hub","event":"restart","outcome":"reconnected","stay":"The transport uses the same durably enrolled identity.","expect":{"sameWorkerId":true,"onlineAfterHubRestart":true},"source":["code:clients/core/mt_worker.c"],"paths":["clients/core/mt_ws.c"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The recovery does not submit a new enrollment."} -->

#### Scenario: Older or conflicting certificate cannot advance remembered trust

- **WHEN** certificate serial verification sees an older serial or conflicting bytes at the remembered serial
- **THEN** verification rejects the candidate.

[Source](../../../clients/core/mt_proto.c) · [test_ratchet](../../../clients/core/tests/test_proto.c)

<!-- transition {"id":"thin-worker-core.ratchet-refused","from":"thin.connected","to":"thin.connected","actor":"thin-worker","event":"check-certificate-memory","outcome":"refused","stay":"Future attempts must authenticate a current acceptable certificate.","expect":{"olderSerialAccepted":false,"equalSerialConflictAccepted":false},"source":["code:clients/core/mt_proto.c"],"paths":["clients/core/mt_worker.c"],"test":"clients/core/tests/test_proto.c::test_ratchet","via":["test"],"logs":[],"noLog":"The vector test exercises verification without issuing an application request."} -->

#### Scenario: Signed current revoke clears the Thin Worker's enrolled identity

- **WHEN** the Hub removes the active Thin Worker and sends the current signed revoke
- **THEN** the Thin Worker clears its stored enrollment and rotates the local key before replacement.

[Source](../../../clients/core/mt_worker.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.withdraw","from":"thin.connected","to":"thin-worker-core.unpaired","actor":"thin-worker","event":"observe-signed-revoke","outcome":"cleared","expect":{"enrollmentPresent":false,"revokedKeyRetained":false},"source":["code:clients/core/mt_worker.c"],"paths":["clients/core/mt_proto.c","clients/linux/main.c"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Limit protocol and stream handling to the supported device profile

The Thin Worker SHALL authenticate framing, handle incremental input under device bounds and cap resources per connection. It SHALL expose only its supported operation catalog and refuse oversized frames with the device's request limit.

#### Scenario: Thin implementation agrees with the Hub's golden protocol vectors

- **WHEN** the certificate and handshake test vectors generated from the Go wire implementation are loaded by the Thin test suite
- **THEN** the test verifies corresponding certificate and handshake results.

[Source](../../../clients/core/mt_proto.c) · [test_handshake_vectors](../../../clients/core/tests/test_proto.c)

<!-- transition {"id":"thin-worker-core.wire-vectors","from":"thin-worker-core.vectors-ready","to":"thin-worker-core.vectors-checked","actor":"tester","event":"run-wire-conformance","outcome":"passed","entry":true,"end":true,"expect":{"vectorChecksPassed":true},"source":["code:clients/core/mt_proto.c"],"paths":["clients/core/mt_enc.c","clients/core/tests/gen_vectors.py"],"test":"clients/core/tests/test_proto.c::test_handshake_vectors","via":["test"],"logs":[],"noLog":"The tests compare local public fixtures without an application session."} -->

#### Scenario: Fragmented TCP delivery preserves the protocol session

- **WHEN** the Hub's normal bytes arrive through an adapter with split and delayed reads
- **THEN** the Thin Worker completes the normal enrollment and operation flow.

[Source](../../../clients/core/mt_ws.c) · [chop_proxy](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.fragmented-input","from":"thin.connected","to":"thin.connected","actor":"thin-worker","event":"read-fragmented-transport","outcome":"reassembled","stay":"Subsequent records may still arrive in multiple reads.","expect":{"interopFlowSucceeded":true},"source":["code:clients/core/mt_ws.c"],"paths":["clients/core/mt_worker.c","clients/linux/main.c"],"test":"clients/tests/e2e.py::chop_proxy","via":["test"],"logs":[],"noLog":"Reassembly does not write an application mutation of its own."} -->

#### Scenario: Oversized request is refused within its stream

- **WHEN** a Hub request's length exceeds the Thin Worker's frame capacity
- **THEN** the Thin Worker reports message_too_large and discards the remaining request bytes.

[Source](../../../clients/core/mt_worker.c) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-core.over-limit","from":"thin.connected","to":"thin.connected","actor":"thin-worker","event":"read-request-frame","outcome":"oversize","stay":"Other eligible streams can continue.","expect":{"code":"message_too_large","routeExecuted":false},"source":["code:clients/core/mt_worker.c"],"paths":["clients/core/mt_platform.h"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"The framing guard emits its wire error before any target session input."} -->

### Requirement: Read and change only eligible shared sessions

The Thin Worker SHALL report and serve only sessions in its current share rule. It SHALL bound capture size, require explicit write request data, preserve replay outcomes for remembered request IDs and return a durable share change only after saving it.

#### Scenario: Session list includes only sessions selected by current sharing

- **WHEN** an authorized caller requests the Worker's sessions while its chosen share mode excludes the session
- **THEN** the Worker returns an empty list for that session set and returns the session again after sharing is restored.

[Source](../../../clients/core/mt_worker.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.list","from":"thin.connected","to":"thin.connected","actor":"hub","event":"list-thin-sessions","outcome":"scoped","stay":"The listing can be repeated after any share change.","expect":{"hiddenSessionListed":false,"sharedSessionListed":true},"source":["code:clients/core/mt_worker.c","thin:sessions_list"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The session list reads the current selection without editing it."} -->

#### Scenario: Snapshot returns the active screen from the selected session

- **WHEN** an authorized caller asks for a shared Thin Worker session's current screen
- **THEN** the current pane and screen include the command output on that session.

[Source](../../../clients/core/mt_worker.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.snapshot","from":"thin.connected","to":"thin.connected","actor":"hub","event":"snapshot-thin-session","outcome":"read","stay":"The screen can be requested again after further output.","expect":{"screenOutputPresent":true},"source":["code:clients/core/mt_worker.c","thin:session_snapshot"],"paths":["clients/core/mt_vt.c"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"Snapshot reads the terminal buffer without sending session input."} -->

#### Scenario: Capture includes retained screen output

- **WHEN** an authorized caller requests 50 captured lines after a shell write
- **THEN** the returned screen includes the stored echo and single resulting output.

[Source](../../../clients/core/mt_worker.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.capture","from":"thin.connected","to":"thin.connected","actor":"hub","event":"capture-thin-session","outcome":"read","stay":"The caller may read another capture under the current rule.","expect":{"expectedMarkerOccurrences":2},"source":["code:clients/core/mt_worker.c","thin:session_capture"],"paths":["clients/core/mt_vt.c"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"Capture reads the bounded screen state without editing it."} -->

#### Scenario: Submitted text reaches the shared Thin Worker session

- **WHEN** an authorized caller submits text with submit enabled to a shared writable session
- **THEN** the Thin Worker delivers input and submission, and the next snapshot contains the expected output.

[Source](../../../clients/core/mt_worker.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.send-text","from":"thin.connected","to":"thin.connected","actor":"hub","event":"send-thin-text","outcome":"delivered","stay":"Further input requires a current request and authorized target.","expect":{"outcome":"delivered","screenOutputPresent":true},"source":["code:clients/core/mt_worker.c","thin:send_text"],"paths":["clients/linux/main.c"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Named keys are validated and sent with replay protection

- **WHEN** an authorized caller sends named keys and replays the same request identifier within its cached validity
- **THEN** the replay yields the same result and the terminal output shows one execution.

[Source](../../../clients/core/mt_worker.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.send-keys","from":"thin.connected","to":"thin.connected","actor":"hub","event":"send-thin-keys","outcome":"delivered-and-replayed","stay":"The current request result remains available during the replay window.","expect":{"sameReplayResult":true,"executions":1},"source":["code:clients/core/mt_worker.c","thin:send_keys"],"paths":["clients/core/mt_keys.c"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Read the Thin Worker's durable share rule

- **WHEN** the Hub reads the current share rule after the Thin Worker updates its selection
- **THEN** the response returns that up-to-date rule.

[Source](../../../clients/core/mt_worker.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.share-get","from":"thin.connected","to":"thin.connected","actor":"hub","event":"read-thin-share","outcome":"read","stay":"The operation can observe subsequent selection changes.","expect":{"returnsCurrentRule":true},"source":["code:clients/core/mt_worker.c","thin:share_get"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The read reports the stored rule without mutating it."} -->

#### Scenario: Share edits hide and restore session listing

- **WHEN** an authorized caller changes the Thin Worker's share mode to none and later to all
- **THEN** the authorized session list follows those changes.

[Source](../../../clients/core/mt_worker.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-core.share-set","from":"thin.connected","to":"thin.connected","actor":"hub","event":"set-thin-share","outcome":"stored","stay":"The current rule governs direct operations and event publication.","expect":{"sessionVisibleInNone":false,"sessionVisibleInAll":true},"source":["code:clients/core/mt_worker.c","thin:share_set"],"paths":["clients/core/mt_platform.h"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->
