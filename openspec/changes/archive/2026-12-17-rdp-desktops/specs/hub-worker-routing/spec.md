## ADDED Requirements

### Requirement: Keep desktop authority separate from terminal sharing

The Hub SHALL answer desktop calls from the enrolled Worker identity on its current authenticated connection. The Worker MUST advertise its forwarding capability and use the explicitly defined desktop client operations. Terminal grants, call keys, asserted pane identity and forwarded authority MUST NOT augment a desktop grant. A disconnected or unsupported path MUST fail without falling back to another terminal, identity or network route.

#### Scenario: Advertise native desktop forwarding on the first Worker hello

- **WHEN** an eligible native Worker starts with a local control socket and a Hub call path
- **THEN** the Worker includes the desktop forwarding capability in the signed first hello

[Source](../../../../../../internal/worker/agent/mod_connector.go) · [TestDesktopFeatureInFirstHelloOfNativeForwarder](../../../../../../internal/worker/agent/mod_connector_test.go)

<!-- transition {"id":"hub-worker-routing.native-feature","from":"rdp.workbench","to":"rdp.workbench","actor":"worker","event":"connect-hub","outcome":"capability-advertised","expect":{"desktopFeatureAdvertised":true},"source":["code:internal/worker/agent/mod_connector.go","feature:rdp.forward.v1"],"test":"internal/worker/agent/mod_connector_test.go::TestDesktopFeatureInFirstHelloOfNativeForwarder","via":["test"],"logs":[],"paths":["internal/worker/agent/local_forward.go","internal/proto/features.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Leave unsupported managed Worker modes out of desktop forwarding

- **WHEN** a managed Worker starts in a mode without desktop forwarding authority
- **THEN** its hello does not announce the feature and the local desktop call remains unavailable

[Source](../../../../../../internal/worker/agent/mod_connector.go) · [TestManagedWorkerOmitsDesktopForwarding](../../../../../../internal/worker/agent/mod_connector_test.go)

<!-- transition {"id":"hub-worker-routing.managed-feature","from":"rdp.workbench","to":"rdp.workbench","actor":"worker","event":"connect-hub","outcome":"desktop-not-available","expect":{"desktopFeatureAdvertised":false},"source":["code:internal/worker/agent/mod_connector.go","feature:rdp.forward.v1"],"test":"internal/worker/agent/mod_connector_test.go::TestManagedWorkerOmitsDesktopForwarding","via":["test"],"logs":[],"paths":["internal/worker/agent/local_forward.go","internal/worker/agent/mod_localapi.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Forward typed requests with the enrolled Worker identity only

- **WHEN** a locally authorized program requests a desktop observation through a compatible Worker
- **THEN** the Worker qualifies the local operation, forwards the unchanged typed desktop arguments without key, caller proof, pane or source session, and preserves the bounded image reply

[Source](../../../../../../internal/worker/agent/local_forward.go) · [TestDesktopForwardUsesWorkerIdentityAndPreservesImage](../../../../../../internal/worker/agent/rdp_forward_test.go)

<!-- transition {"id":"hub-worker-routing.worker-identity","from":"rdp.shared","to":"rdp.shared","actor":"worker","event":"call-desktop","outcome":"typed-worker-call","expect":{"readDefaultKey":false,"alternateAuthorityFields":0,"maximumImagePreserved":true},"source":["code:internal/worker/agent/local_forward.go","feature:rdp.forward.v1","op:rdp_observe","cli:rdp_observe"],"test":"internal/worker/agent/rdp_forward_test.go::TestDesktopForwardUsesWorkerIdentityAndPreservesImage","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/mod_localapi.go","internal/worker/agent/call.go","internal/ops/features.go","internal/hub/workers/callserver.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Resolve the closed catalog of desktop operations at the Hub

- **WHEN** an enrolled Worker forwards any of the six desktop client operations under its own identity
- **THEN** the Hub resolves the typed operation without an implicit terminal grant, returns its typed result and records authorized effects without desktop payloads

[Source](../../../../../../internal/hub/workers/callserver.go) · [TestDesktopCallUsesEnrolledWorkerAndTypedArguments](../../../../../../internal/hub/workers/rdp_call_test.go)

<!-- transition {"id":"hub-worker-routing.worker-call-catalog","from":"rdp.shared","to":"rdp.shared","actor":"hub","event":"resolve-worker-call","outcome":"typed-result","expect":{"clientOperationCount":6,"workerPrincipal":true,"terminalGrantCount":0,"writeAuditCount":3,"desktopPayloadInLogs":false},"source":["code:internal/hub/workers/callserver.go","feature:rdp.forward.v1","op:rdp_list","op:rdp_observe","op:rdp_input","op:rdp_clipboard_get","op:rdp_clipboard_set","op:rdp_clipboard_copy"],"test":"internal/hub/workers/rdp_call_test.go::TestDesktopCallUsesEnrolledWorkerAndTypedArguments","via":["test","worker"],"logs":["rdp_input@hub-audit","rdp_clipboard_set@hub-audit","rdp_clipboard_copy@hub-audit"],"paths":["internal/hub/server/mod_rdp.go","internal/hub/server/rdp_access.go","internal/ops/rdp.go","internal/worker/agent/call.go"],"stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Reject alternate principals and unknown members

- **WHEN** a caller supplies a key, source session, caller proof, client rule or unsupported operation arguments to a desktop Worker call
- **THEN** the Hub rejects the request before dispatch. It does not consult the key lookup or enable the management operation for Workers

[Source](../../../../../../internal/hub/workers/callserver.go) · [TestDesktopCallRefusesOtherAuthoritiesAndUnknownMembers](../../../../../../internal/hub/workers/rdp_call_test.go)

<!-- transition {"id":"hub-worker-routing.refuse-other-authority","from":"rdp.shared","to":"rdp.shared","actor":"hub","event":"resolve-worker-call","outcome":"refused","expect":{"dispatched":false,"keyLookups":0,"managementAccepted":false,"unknownMembersRejected":true},"source":["code:internal/hub/workers/callserver.go","feature:rdp.forward.v1","op:rdp_list","op:rdp_manage"],"test":"internal/hub/workers/rdp_call_test.go::TestDesktopCallRefusesOtherAuthoritiesAndUnknownMembers","via":["test"],"logs":[],"paths":["internal/ops/rdp.go","internal/ops/strict.go","internal/hub/server/mod_rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Refuse old and disconnected forwarding paths without fallback

- **WHEN** the current Worker is offline, the negotiated forwarding qualifier does not match, or the Hub is too old to accept the operation
- **THEN** the client receives an unavailable or unsupported outcome and no desktop action falls back to local terminal input

[Source](../../../../../../internal/worker/agent/local_forward.go) · [TestDesktopForwardRejectsManagementAndCannotFallBack](../../../../../../internal/worker/agent/rdp_forward_test.go)

<!-- transition {"id":"hub-worker-routing.worker-unsupported","from":"rdp.shared","to":"rdp.shared","actor":"worker","event":"call-desktop","outcome":"unsupported-or-offline","expect":{"olderHubError":"unsupported_op","offlineError":"worker_offline","localTerminalPastes":0},"source":["code:internal/worker/agent/local_forward.go","feature:rdp.forward.v1","op:rdp_list","op:rdp_input"],"test":"internal/worker/agent/rdp_forward_test.go::TestDesktopForwardRejectsManagementAndCannotFallBack","via":["test"],"logs":[],"paths":["internal/hub/workers/callserver.go","internal/ops/features.go","internal/worker/agent/mod_localapi.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Cancel a desktop observation when the Worker leaves

- **WHEN** a native Worker closes its current call stream while waiting for an observation
- **THEN** the Hub cancels the observation and sends no pixels to the departed caller

[Source](../../../../../../internal/hub/workers/callserver.go) · [TestDesktopCallCancelsWhenWorkerLeaves](../../../../../../internal/hub/workers/rdp_call_test.go)

<!-- transition {"id":"hub-worker-routing.caller-cancel","from":"rdp.shared","to":"rdp.shared","actor":"hub","event":"cancel-worker-call","outcome":"cancelled","expect":{"callerFramesWritten":0,"observationCancelled":true},"source":["code:internal/hub/workers/callserver.go","op:rdp_observe","feature:rdp.forward.v1"],"test":"internal/hub/workers/rdp_call_test.go::TestDesktopCallCancelsWhenWorkerLeaves","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_effects.go","internal/worker/agent/call.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep a canceled write uncertain after dispatch

- **WHEN** a Worker cancels a clipboard write after the request reaches the Hub
- **THEN** the Worker returns unknown and closes the call stream, without sending the write again

[Source](../../../../../../internal/worker/agent/local_forward.go) · [TestDesktopForwardCancelledWriteKeepsUncertainOutcome](../../../../../../internal/worker/agent/rdp_forward_test.go)

<!-- transition {"id":"hub-worker-routing.caller-write-uncertain","from":"rdp.shared","to":"rdp.shared","actor":"worker","event":"cancel-worker-write","outcome":"uncertain","expect":{"outcome":"unknown","forwardedCount":1,"streamClosed":true},"source":["code:internal/worker/agent/local_forward.go","op:rdp_clipboard_set","feature:rdp.forward.v1"],"test":"internal/worker/agent/rdp_forward_test.go::TestDesktopForwardCancelledWriteKeepsUncertainOutcome","via":["test"],"logs":[],"paths":["internal/hub/workers/callserver.go","internal/worker/agent/call.go","internal/hub/server/rdp_effects.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep desktop payloads out of local socket diagnostics

- **WHEN** a desktop result or error passes through the local control socket
- **THEN** the valid result goes to its caller, while the logs and mapped errors exclude screen and clipboard contents

[Source](../../../../../../internal/worker/localapi/server.go) · [TestDesktopLocalSocketOmitsContentFromDiagnostics](../../../../../../internal/worker/localapi/rdp_test.go)

<!-- transition {"id":"hub-worker-routing.local-diagnostics","from":"rdp.shared","to":"rdp.shared","actor":"worker","event":"report-local-call","outcome":"redacted","expect":{"resultDelivered":true,"failedReplyContainsText":false,"diagnosticContainsContent":false},"source":["code:internal/worker/localapi/server.go","feature:rdp.forward.v1","op:rdp_observe","op:rdp_clipboard_set"],"test":"internal/worker/localapi/rdp_test.go::TestDesktopLocalSocketOmitsContentFromDiagnostics","via":["test"],"logs":[],"paths":["internal/worker/agent/local_forward.go","internal/hub/workers/callserver.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep a desktop failure’s private diagnostic at the implementation boundary

- **WHEN** an internal desktop call fails with an unexpected error containing sensitive data
- **THEN** the Hub returns a structured failure without leaking the underlying text to the caller or diagnostic sink

[Source](../../../../../../internal/hub/workers/callserver.go) · [TestDesktopCallDiagnosticDropsInternalErrorContent](../../../../../../internal/hub/workers/rdp_call_test.go)

<!-- transition {"id":"hub-worker-routing.hub-diagnostics","from":"rdp.shared","to":"rdp.shared","actor":"hub","event":"report-worker-failure","outcome":"redacted","expect":{"exposesUnderlyingError":false},"source":["code:internal/hub/workers/callserver.go","feature:rdp.forward.v1","op:rdp_observe"],"test":"internal/hub/workers/rdp_call_test.go::TestDesktopCallDiagnosticDropsInternalErrorContent","via":["test"],"logs":[],"paths":["internal/hub/server/mod_rdp.go","internal/worker/agent/local_forward.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->
