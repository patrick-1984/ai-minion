# Hub Worker Routing Specification

## Purpose

The Hub resolves authorized Worker and session targets, applies live authority and capability checks when opening a lane, and preserves the operation outcome across protocol and application boundaries.

## Requirements

### Requirement: Resolve and authorize a concrete live target

The Hub SHALL resolve visible target forms to a concrete Worker and session and use current ownership, caller scope, sharing and capability. It SHALL derive the routed origin from the authenticated principal. It SHALL refuse an unauthorized or ambiguous route before issuing an operation request.

#### Scenario: Resolve the target through the current directory

- **WHEN** a client looks up a visible Worker and session using a supported target form
- **THEN** the Hub resolves the qualified target under the caller’s scope

[Source](../../../internal/hub/workers/route.go) · [TestResolveTargetTable](../../../internal/hub/workers/route_test.go)

<!-- transition {"id":"hub-worker-routing.resolve","from":"hub.online","to":"hub-worker-routing.target-known","actor":"client","event":"resolve","outcome":"resolved","requires":["resolved","ambiguous"],"expect":{"resolvedInScope":true},"source":["code:internal/hub/workers/route.go"],"paths":["internal/hub/server/mod_route.go"],"test":"internal/hub/workers/route_test.go::TestResolveTargetTable","via":["test"],"logs":[],"noLog":"Target lookup uses the directory and does not send an operation."} -->

#### Scenario: Return qualified alternatives for ambiguous names

- **WHEN** a target spelling matches more than one visible Worker
- **THEN** the Hub returns a conflict with qualified forms the caller can use

[Source](../../../internal/hub/workers/route.go) · [TestResolveConflictNamesTheQualifiedForms](../../../internal/hub/workers/route_test.go)

<!-- transition {"id":"hub-worker-routing.ambiguous","from":"hub.online","to":"hub.online","actor":"client","event":"resolve","outcome":"ambiguous","stay":"Retry with one qualified identifier.","expect":{"code":"conflict","qualifiedChoices":true},"source":["code:internal/hub/workers/route.go"],"test":"internal/hub/workers/route_test.go::TestResolveConflictNamesTheQualifiedForms","via":["test"],"logs":[],"noLog":"An ambiguous target is resolved before any operation write or audit."} -->

#### Scenario: Keep unauthorized traffic off the Worker stream

- **WHEN** the authenticated caller lacks the target operation action
- **THEN** the Hub refuses before opening a stream to the Worker

[Source](../../../internal/hub/workers/route.go) · [TestCallDeniesBeforeAnythingIsOpened](../../../internal/hub/workers/route_test.go)

<!-- transition {"id":"hub-worker-routing.denied","from":"hub-worker-routing.target-known","to":"hub-worker-routing.route-refused","actor":"hub","event":"route","outcome":"forbidden","end":true,"expect":{"streamsOpened":0},"source":["code:internal/hub/workers/route.go"],"paths":["internal/hub/authz/decide.go"],"test":"internal/hub/workers/route_test.go::TestCallDeniesBeforeAnythingIsOpened","via":["test"],"logs":[],"noLog":"The router probe stops before opening the Worker lane. REST and call-server denial audit are separate."} -->

#### Scenario: Return worker_offline before a write stream can open

- **WHEN** the resolved Worker is offline when the Hub tries to route the operation
- **THEN** worker_offline is returned as an error without a write outcome

[Source](../../../internal/hub/workers/route.go) · [TestOfflineWorkerIsWorkerOffline](../../../internal/hub/workers/route_test.go)

<!-- transition {"id":"hub-worker-routing.unavailable","from":"hub-worker-routing.target-known","to":"hub-worker-routing.route-refused","actor":"hub","event":"route","outcome":"offline","end":true,"expect":{"code":"worker_offline","hasOutcome":false},"source":["code:internal/hub/workers/route.go"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/route_test.go::TestOfflineWorkerIsWorkerOffline","via":["test"],"logs":[],"noLog":"The write has not reached a Worker lane."} -->

#### Scenario: Require an announced operation

- **WHEN** the target Worker did not advertise the requested operation
- **THEN** the Hub returns unsupported_op before opening a stream

[Source](../../../internal/hub/workers/route.go) · [TestUnannouncedOpIsUnsupportedWithoutOpeningAStream](../../../internal/hub/workers/route_test.go)

<!-- transition {"id":"hub-worker-routing.capability","from":"hub-worker-routing.target-known","to":"hub-worker-routing.route-refused","actor":"hub","event":"route","outcome":"unsupported","end":true,"expect":{"code":"unsupported_op","streamsOpened":0},"source":["code:internal/hub/workers/route.go"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/route_test.go::TestUnannouncedOpIsUnsupportedWithoutOpeningAStream","via":["test"],"logs":[],"noLog":"The routing capability gate declines the operation before Worker dispatch."} -->

#### Scenario: Carry the exact write ID and effective actions

- **WHEN** a permitted Worker write proceeds on the live route
- **THEN** the Hub forwards the operation with its original request ID and the effective actions

[Source](../../../internal/hub/workers/route.go) · [TestCallRoutesAWriteWithItsRequestIDAndActions](../../../internal/hub/workers/route_test.go)

<!-- transition {"id":"hub-worker-routing.send-write","from":"hub-worker-routing.target-known","to":"hub-worker-routing.request-open","actor":"hub","event":"route","outcome":"opened","requires":["opened","forbidden","offline","unsupported","origin-required"],"expect":{"requestIdPreserved":true,"actionsPresent":true},"source":["code:internal/hub/workers/route.go","op:send_text","frame:op.request","hub:route"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/route_test.go::TestCallRoutesAWriteWithItsRequestIDAndActions","via":["test"],"logs":[],"noLog":"This transport probe checks the forwarded envelope. The API owns caller-side mutation auditing."} -->

#### Scenario: Fail closed when provenance cannot be derived

- **WHEN** the authenticated principal lacks a usable kind, source Worker or required identity field
- **THEN** the Hub sends no request frame

[Source](../../../internal/hub/workers/route.go) · [TestRequestWithoutADerivableOriginIsNotSent](../../../internal/hub/workers/route_origin_test.go)

<!-- transition {"id":"hub-worker-routing.origin-required","from":"hub-worker-routing.target-known","to":"hub-worker-routing.route-refused","actor":"hub","event":"route","outcome":"origin-required","end":true,"expect":{"requestFrames":0},"source":["code:internal/hub/workers/route.go"],"test":"internal/hub/workers/route_origin_test.go::TestRequestWithoutADerivableOriginIsNotSent","via":["test"],"logs":[],"noLog":"The missing authenticated origin prevents dispatch."} -->

#### Scenario: Preserve the authenticated browser origin

- **WHEN** request arguments contain an origin different from the authenticated user session
- **THEN** the routed origin remains the authenticated user

[Source](../../../internal/hub/workers/route.go) · [TestOriginIsNeverTakenFromTheArguments](../../../internal/hub/workers/route_origin_test.go)

<!-- transition {"id":"hub-worker-routing.origin-from-session","from":"hub-worker-routing.target-known","to":"hub-worker-routing.route-answered","actor":"hub","event":"origin","outcome":"authenticated","end":true,"expect":{"originKind":"user","usesAuthenticatedIdentity":true},"source":["code:internal/hub/workers/route.go"],"test":"internal/hub/workers/route_origin_test.go::TestOriginIsNeverTakenFromTheArguments","via":["test"],"logs":[],"noLog":"The tested call reads the session list and performs no mutation."} -->

### Requirement: Gate operations on the current access map

For a Worker negotiating map enforcement, the Hub SHALL wait for acknowledgement of its current applicable policy snapshot before opening operations. A stale acknowledgement SHALL leave newer withdrawals in effect. The Hub SHALL end a link whose required policy push fails.

#### Scenario: Wait for the negotiated map acknowledgement

- **WHEN** the mapped approved Worker is online but has not acknowledged its required map
- **THEN** the operation cannot open and the attempted request can return not_ready

[Source](../../../internal/hub/workers/policy_push.go) · [TestMapPushReadiness](../../../internal/hub/workers/policy_push_test.go)

<!-- transition {"id":"hub-worker-routing.await-map","from":"hub.online","to":"hub-worker-routing.waiting-for-map","actor":"hub","event":"map-admission","outcome":"pending","requires":["pending","legacy"],"expect":{"beforeAckCode":"not_ready"},"source":["code:internal/hub/workers/policy_push.go"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/policy_push_test.go::TestMapPushReadiness","via":["test"],"logs":[],"noLog":"No Worker operation opens while the negotiated policy is unacknowledged."} -->

#### Scenario: Use the supported unmapped route for a legacy peer

- **WHEN** an approved compatible Worker has no map feature
- **THEN** the Hub starts operations under the legacy connection enforcement path with no map acknowledgement

[Source](../../../internal/hub/workers/policy_push.go) · [TestMapPushReadiness](../../../internal/hub/workers/policy_push_test.go)

<!-- transition {"id":"hub-worker-routing.legacy-map","from":"hub.online","to":"hub-worker-routing.target-known","actor":"hub","event":"map-admission","outcome":"legacy","expect":{"mapped":false,"operationOpened":true},"source":["code:internal/hub/workers/policy_push.go"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/policy_push_test.go::TestMapPushReadiness","via":["test"],"logs":[],"noLog":"This read-routing probe uses a legacy connection and performs no grant mutation."} -->

#### Scenario: Send a newer map when an opening grant has been withdrawn

- **WHEN** a grant is withdrawn while the first map is in flight and the Worker acknowledges that older serial
- **THEN** the Hub sends a later map without the grant and keeps the requested operation blocked

[Source](../../../internal/hub/workers/policy_push.go) · [TestMapPushWithdrawnGrantNotInOpeningMap](../../../internal/hub/workers/policy_push_test.go)

<!-- transition {"id":"hub-worker-routing.older-ack","from":"hub-worker-routing.waiting-for-map","to":"hub-worker-routing.waiting-for-map","actor":"worker","event":"ack-map","outcome":"stale","stay":"Await acknowledgement of the new map.","requires":["stale","current"],"expect":{"serialIncreased":true,"grantPresent":false,"openedBeforeCurrentAck":false},"source":["code:internal/hub/workers/policy_push.go"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/policy_push_test.go::TestMapPushWithdrawnGrantNotInOpeningMap","via":["test"],"logs":[],"noLog":"The revoke transaction owns its audit. Policy acknowledgement does not change the grant."} -->

#### Scenario: Open routing when the current map is acknowledged

- **WHEN** the mapped Worker confirms the active serial
- **THEN** the registry permits opening a supported operation

[Source](../../../internal/hub/workers/policy_push.go) · [TestMapPushReadiness](../../../internal/hub/workers/policy_push_test.go)

<!-- transition {"id":"hub-worker-routing.current-ack","from":"hub-worker-routing.waiting-for-map","to":"hub-worker-routing.target-known","actor":"worker","event":"ack-map","outcome":"current","expect":{"openedAfterAck":true},"source":["code:internal/hub/workers/policy_push.go","frame:policy.ack","migration:hub/0058_worker_policy_delivery"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/policy_push_test.go::TestMapPushReadiness","via":["test"],"logs":[],"noLog":"The acknowledgement changes the routing gate and creates no grant."} -->

#### Scenario: Close after an unsuccessful required map push

- **WHEN** policy-map delivery to the Worker fails
- **THEN** the Hub closes the affected link and a later authenticated reconnect can receive current policy

[Source](../../../internal/hub/workers/policy_push.go) · [TestMapPushFailedPushCloses](../../../internal/hub/workers/policy_push_test.go)

<!-- transition {"id":"hub-worker-routing.delivery-error","from":"hub-worker-routing.waiting-for-map","to":"hub.approved","actor":"hub","event":"push-map","outcome":"link-closed","expect":{"linkClosed":true},"source":["code:internal/hub/workers/policy_push.go"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/policy_push_test.go::TestMapPushFailedPushCloses","via":["test"],"logs":[],"noLog":"The probe ends the link before an operation can run."} -->

#### Scenario: Recheck a policy mark encountered inside the final lookup

- **WHEN** policy changes while the router performs the final current-owner lookup
- **THEN** the Hub prevents the operation from reaching the Worker until its current policy is usable

[Source](../../../internal/hub/workers/route.go) · [TestMarkDuringFinalLookupBlocksDispatch](../../../internal/hub/workers/route_test.go)

<!-- transition {"id":"hub-worker-routing.final-mark","from":"hub-worker-routing.target-known","to":"hub-worker-routing.waiting-for-map","actor":"hub","event":"final-check","outcome":"policy-stale","expect":{"forwardedBeforeNewMap":false},"source":["code:internal/hub/workers/route.go"],"paths":["internal/hub/workers/policy_push.go","internal/hub/workers/registry.go"],"test":"internal/hub/workers/route_test.go::TestMarkDuringFinalLookupBlocksDispatch","via":["test"],"logs":[],"noLog":"The final gate refuses an operation before forwarding its request."} -->

### Requirement: Preserve Worker proof and outcome semantics

A Worker-originated operation that can reach a Worker SHALL present the required proof form before relay. The Hub SHALL preserve signed caller arguments and route its own policy-owned fields separately. The receiving Worker verifies the signature and local policy. A lost write result SHALL remain unknown without an automatic retry.

#### Scenario: Relay the Worker proof with its signed call arguments

- **WHEN** a Worker-origin call arrives with the required signed envelope
- **THEN** the target receives the caller proof and the unchanged signed argument bytes

[Source](../../../internal/hub/workers/call_sign.go) · [TestCallRelayOutsideSignerBytes](../../../internal/hub/workers/call_sign_test.go)

<!-- transition {"id":"hub-worker-routing.signed-relay","from":"hub-worker-routing.target-known","to":"hub-worker-routing.request-open","actor":"worker","event":"relay-call","outcome":"accepted","requires":["accepted","proof-required"],"expect":{"signedBytesPreserved":true,"proofPresent":true},"source":["code:internal/hub/workers/call_sign.go"],"paths":["internal/hub/workers/route.go"],"test":"internal/hub/workers/call_sign_test.go::TestCallRelayOutsideSignerBytes","via":["test"],"logs":[],"noLog":"The probe checks routing envelope integrity. Mutation audit lives at the operation boundary."} -->

#### Scenario: Refuse an unsigned Worker-origin operation before delivery

- **WHEN** a Worker without a usable proof calls an operation that can reach a Worker
- **THEN** the Hub returns caller_proof_required before the target handles it

[Source](../../../internal/hub/workers/call_sign.go) · [TestCompatE5Step2](../../../test/e2e/compat_e5_unix_test.go)

<!-- transition {"id":"hub-worker-routing.proof-required","from":"hub-worker-routing.target-known","to":"hub-worker-routing.route-refused","actor":"worker","event":"relay-call","outcome":"proof-required","end":true,"expect":{"code":"caller_proof_required","targetHandled":false},"source":["code:internal/hub/workers/call_sign.go"],"paths":["internal/hub/workers/callserver.go"],"test":"test/e2e/compat_e5_unix_test.go::TestCompatE5Step2","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Preserve a typed Worker result

- **WHEN** the Worker answers the routed operation with a valid result frame
- **THEN** the Hub decodes the payload to the catalog operation’s result type

[Source](../../../internal/hub/workers/route.go) · [TestCallDecodesTheResultIntoTheOpsResultType](../../../internal/hub/workers/route_test.go)

<!-- transition {"id":"hub-worker-routing.reply","from":"hub-worker-routing.request-open","to":"hub-worker-routing.route-answered","actor":"worker","event":"result","outcome":"decoded","end":true,"requires":["decoded","worker-refusal","unknown","read-offline"],"expect":{"typedResult":true},"source":["code:internal/hub/workers/route.go","frame:op.result"],"test":"internal/hub/workers/route_test.go::TestCallDecodesTheResultIntoTheOpsResultType","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Preserve a typed refusal from the target

- **WHEN** the Worker returns not_shared, preview_only, target_not_found or forbidden
- **THEN** the Hub relays the same error code and omits the write result

[Source](../../../internal/hub/workers/route.go) · [TestWorkerErrorFrameIsReturnedAsTheSameCode](../../../internal/hub/workers/route_test.go)

<!-- transition {"id":"hub-worker-routing.explicit-refusal","from":"hub-worker-routing.request-open","to":"hub-worker-routing.route-refused","actor":"worker","event":"result","outcome":"worker-refusal","end":true,"expect":{"workerCodePreserved":true,"hasOutcome":false},"source":["code:internal/hub/workers/route.go"],"test":"internal/hub/workers/route_test.go::TestWorkerErrorFrameIsReturnedAsTheSameCode","via":["test"],"logs":[],"noLog":"The router probe sees the typed refusal. Higher-level write handling owns audit."} -->

#### Scenario: Keep a lost write result unknown without repeating the action

- **WHEN** the stream disappears before the final write result
- **THEN** the caller sees unknown with the no-answer warning, and the router opens the write once

[Source](../../../internal/hub/workers/route.go) · [TestDroppedStreamDuringAWriteIsUnknownAndNeverRetried](../../../internal/hub/workers/route_test.go)

<!-- transition {"id":"hub-worker-routing.lost-write","from":"hub-worker-routing.request-open","to":"hub-worker-routing.route-unknown","actor":"worker","event":"result","outcome":"unknown","end":true,"expect":{"outcome":"unknown","forceable":false,"streamsOpened":1},"source":["code:internal/hub/workers/route.go"],"test":"internal/hub/workers/route_test.go::TestDroppedStreamDuringAWriteIsUnknownAndNeverRetried","via":["test"],"logs":[],"noLog":"The router probe returns a typed result. Caller-side dispatch audits any write independently."} -->

#### Scenario: Report lost read as worker_offline

- **WHEN** an open read stream ends before its reply
- **THEN** the Hub reports worker_offline and ends this attempt

[Source](../../../internal/hub/workers/route.go) · [TestDroppedStreamDuringAReadIsWorkerOffline](../../../internal/hub/workers/route_test.go)

<!-- transition {"id":"hub-worker-routing.lost-read","from":"hub-worker-routing.request-open","to":"hub-worker-routing.route-refused","actor":"worker","event":"result","outcome":"read-offline","end":true,"expect":{"code":"worker_offline","streamsOpened":1},"source":["code:internal/hub/workers/route.go"],"test":"internal/hub/workers/route_test.go::TestDroppedStreamDuringAReadIsWorkerOffline","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Keep desktop authority separate from terminal sharing

The Hub SHALL answer desktop calls from the enrolled Worker identity on its current authenticated connection. The Worker MUST advertise its forwarding capability and use the explicitly defined desktop client operations. Terminal grants, call keys, asserted pane identity and forwarded authority MUST NOT augment a desktop grant. A disconnected or unsupported path MUST fail without falling back to another terminal, identity or network route.

#### Scenario: Advertise native desktop forwarding on the first Worker hello

- **WHEN** an eligible native Worker starts with a local control socket and a Hub call path
- **THEN** the Worker includes the desktop forwarding capability in the signed first hello

[Source](../../../internal/worker/agent/mod_connector.go) · [TestDesktopFeatureInFirstHelloOfNativeForwarder](../../../internal/worker/agent/mod_connector_test.go)

<!-- transition {"id":"hub-worker-routing.native-feature","from":"rdp.workbench","to":"rdp.workbench","actor":"worker","event":"connect-hub","outcome":"capability-advertised","expect":{"desktopFeatureAdvertised":true},"source":["code:internal/worker/agent/mod_connector.go","feature:rdp.forward.v1"],"test":"internal/worker/agent/mod_connector_test.go::TestDesktopFeatureInFirstHelloOfNativeForwarder","via":["test"],"logs":[],"paths":["internal/worker/agent/local_forward.go","internal/proto/features.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Leave unsupported managed Worker modes out of desktop forwarding

- **WHEN** a managed Worker starts in a mode without desktop forwarding authority
- **THEN** its hello does not announce the feature and the local desktop call remains unavailable

[Source](../../../internal/worker/agent/mod_connector.go) · [TestManagedWorkerOmitsDesktopForwarding](../../../internal/worker/agent/mod_connector_test.go)

<!-- transition {"id":"hub-worker-routing.managed-feature","from":"rdp.workbench","to":"rdp.workbench","actor":"worker","event":"connect-hub","outcome":"desktop-not-available","expect":{"desktopFeatureAdvertised":false},"source":["code:internal/worker/agent/mod_connector.go","feature:rdp.forward.v1"],"test":"internal/worker/agent/mod_connector_test.go::TestManagedWorkerOmitsDesktopForwarding","via":["test"],"logs":[],"paths":["internal/worker/agent/local_forward.go","internal/worker/agent/mod_localapi.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Forward typed requests with the enrolled Worker identity only

- **WHEN** a locally authorized program requests a desktop observation through a compatible Worker
- **THEN** the Worker qualifies the local operation, forwards the unchanged typed desktop arguments without key, caller proof, pane or source session, and preserves the bounded image reply

[Source](../../../internal/worker/agent/local_forward.go) · [TestDesktopForwardUsesWorkerIdentityAndPreservesImage](../../../internal/worker/agent/rdp_forward_test.go)

<!-- transition {"id":"hub-worker-routing.worker-identity","from":"rdp.shared","to":"rdp.shared","actor":"worker","event":"call-desktop","outcome":"typed-worker-call","expect":{"readDefaultKey":false,"alternateAuthorityFields":0,"maximumImagePreserved":true},"source":["code:internal/worker/agent/local_forward.go","feature:rdp.forward.v1","op:rdp_observe","cli:rdp_observe"],"test":"internal/worker/agent/rdp_forward_test.go::TestDesktopForwardUsesWorkerIdentityAndPreservesImage","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/mod_localapi.go","internal/worker/agent/call.go","internal/ops/features.go","internal/hub/workers/callserver.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Resolve the closed catalog of desktop operations at the Hub

- **WHEN** an enrolled Worker forwards any of the six desktop client operations under its own identity
- **THEN** the Hub resolves the typed operation without an implicit terminal grant, returns its typed result and records authorized effects without desktop payloads

[Source](../../../internal/hub/workers/callserver.go) · [TestDesktopCallUsesEnrolledWorkerAndTypedArguments](../../../internal/hub/workers/rdp_call_test.go)

<!-- transition {"id":"hub-worker-routing.worker-call-catalog","from":"rdp.shared","to":"rdp.shared","actor":"hub","event":"resolve-worker-call","outcome":"typed-result","expect":{"clientOperationCount":6,"workerPrincipal":true,"terminalGrantCount":0,"writeAuditCount":3,"desktopPayloadInLogs":false},"source":["code:internal/hub/workers/callserver.go","feature:rdp.forward.v1","op:rdp_list","op:rdp_observe","op:rdp_input","op:rdp_clipboard_get","op:rdp_clipboard_set","op:rdp_clipboard_copy"],"test":"internal/hub/workers/rdp_call_test.go::TestDesktopCallUsesEnrolledWorkerAndTypedArguments","via":["test","worker"],"logs":["rdp_input@hub-audit","rdp_clipboard_set@hub-audit","rdp_clipboard_copy@hub-audit"],"paths":["internal/hub/server/mod_rdp.go","internal/hub/server/rdp_access.go","internal/ops/rdp.go","internal/worker/agent/call.go"],"stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Reject alternate principals and unknown members

- **WHEN** a caller supplies a key, source session, caller proof, client rule or unsupported operation arguments to a desktop Worker call
- **THEN** the Hub rejects the request before dispatch. It does not consult the key lookup or enable the management operation for Workers

[Source](../../../internal/hub/workers/callserver.go) · [TestDesktopCallRefusesOtherAuthoritiesAndUnknownMembers](../../../internal/hub/workers/rdp_call_test.go)

<!-- transition {"id":"hub-worker-routing.refuse-other-authority","from":"rdp.shared","to":"rdp.shared","actor":"hub","event":"resolve-worker-call","outcome":"refused","expect":{"dispatched":false,"keyLookups":0,"managementAccepted":false,"unknownMembersRejected":true},"source":["code:internal/hub/workers/callserver.go","feature:rdp.forward.v1","op:rdp_list","op:rdp_manage"],"test":"internal/hub/workers/rdp_call_test.go::TestDesktopCallRefusesOtherAuthoritiesAndUnknownMembers","via":["test"],"logs":[],"paths":["internal/ops/rdp.go","internal/ops/strict.go","internal/hub/server/mod_rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Refuse old and disconnected forwarding paths without fallback

- **WHEN** the current Worker is offline, the negotiated forwarding qualifier does not match, or the Hub is too old to accept the operation
- **THEN** the client receives an unavailable or unsupported outcome and no desktop action falls back to local terminal input

[Source](../../../internal/worker/agent/local_forward.go) · [TestDesktopForwardRejectsManagementAndCannotFallBack](../../../internal/worker/agent/rdp_forward_test.go)

<!-- transition {"id":"hub-worker-routing.worker-unsupported","from":"rdp.shared","to":"rdp.shared","actor":"worker","event":"call-desktop","outcome":"unsupported-or-offline","expect":{"olderHubError":"unsupported_op","offlineError":"worker_offline","localTerminalPastes":0},"source":["code:internal/worker/agent/local_forward.go","feature:rdp.forward.v1","op:rdp_list","op:rdp_input"],"test":"internal/worker/agent/rdp_forward_test.go::TestDesktopForwardRejectsManagementAndCannotFallBack","via":["test"],"logs":[],"paths":["internal/hub/workers/callserver.go","internal/ops/features.go","internal/worker/agent/mod_localapi.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Cancel a desktop observation when the Worker leaves

- **WHEN** a native Worker closes its current call stream while waiting for an observation
- **THEN** the Hub cancels the observation and sends no pixels to the departed caller

[Source](../../../internal/hub/workers/callserver.go) · [TestDesktopCallCancelsWhenWorkerLeaves](../../../internal/hub/workers/rdp_call_test.go)

<!-- transition {"id":"hub-worker-routing.caller-cancel","from":"rdp.shared","to":"rdp.shared","actor":"hub","event":"cancel-worker-call","outcome":"cancelled","expect":{"callerFramesWritten":0,"observationCancelled":true},"source":["code:internal/hub/workers/callserver.go","op:rdp_observe","feature:rdp.forward.v1"],"test":"internal/hub/workers/rdp_call_test.go::TestDesktopCallCancelsWhenWorkerLeaves","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_effects.go","internal/worker/agent/call.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep a canceled write uncertain after dispatch

- **WHEN** a Worker cancels a clipboard write after the request reaches the Hub
- **THEN** the Worker returns unknown and closes the call stream, without sending the write again

[Source](../../../internal/worker/agent/local_forward.go) · [TestDesktopForwardCancelledWriteKeepsUncertainOutcome](../../../internal/worker/agent/rdp_forward_test.go)

<!-- transition {"id":"hub-worker-routing.caller-write-uncertain","from":"rdp.shared","to":"rdp.shared","actor":"worker","event":"cancel-worker-write","outcome":"uncertain","expect":{"outcome":"unknown","forwardedCount":1,"streamClosed":true},"source":["code:internal/worker/agent/local_forward.go","op:rdp_clipboard_set","feature:rdp.forward.v1"],"test":"internal/worker/agent/rdp_forward_test.go::TestDesktopForwardCancelledWriteKeepsUncertainOutcome","via":["test"],"logs":[],"paths":["internal/hub/workers/callserver.go","internal/worker/agent/call.go","internal/hub/server/rdp_effects.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep desktop payloads out of local socket diagnostics

- **WHEN** a desktop result or error passes through the local control socket
- **THEN** the valid result goes to its caller, while the logs and mapped errors exclude screen and clipboard contents

[Source](../../../internal/worker/localapi/server.go) · [TestDesktopLocalSocketOmitsContentFromDiagnostics](../../../internal/worker/localapi/rdp_test.go)

<!-- transition {"id":"hub-worker-routing.local-diagnostics","from":"rdp.shared","to":"rdp.shared","actor":"worker","event":"report-local-call","outcome":"redacted","expect":{"resultDelivered":true,"failedReplyContainsText":false,"diagnosticContainsContent":false},"source":["code:internal/worker/localapi/server.go","feature:rdp.forward.v1","op:rdp_observe","op:rdp_clipboard_set"],"test":"internal/worker/localapi/rdp_test.go::TestDesktopLocalSocketOmitsContentFromDiagnostics","via":["test"],"logs":[],"paths":["internal/worker/agent/local_forward.go","internal/hub/workers/callserver.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep a desktop failure’s private diagnostic at the implementation boundary

- **WHEN** an internal desktop call fails with an unexpected error containing sensitive data
- **THEN** the Hub returns a structured failure without leaking the underlying text to the caller or diagnostic sink

[Source](../../../internal/hub/workers/callserver.go) · [TestDesktopCallDiagnosticDropsInternalErrorContent](../../../internal/hub/workers/rdp_call_test.go)

<!-- transition {"id":"hub-worker-routing.hub-diagnostics","from":"rdp.shared","to":"rdp.shared","actor":"hub","event":"report-worker-failure","outcome":"redacted","expect":{"exposesUnderlyingError":false},"source":["code:internal/hub/workers/callserver.go","feature:rdp.forward.v1","op:rdp_observe"],"test":"internal/hub/workers/rdp_call_test.go::TestDesktopCallDiagnosticDropsInternalErrorContent","via":["test"],"logs":[],"paths":["internal/hub/server/mod_rdp.go","internal/worker/agent/local_forward.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

### Requirement: Keep scheduled maintenance on its exact authenticated Worker connection

The Hub SHALL route usage maintenance only through the private scheduler with the current owner selection and negotiated Worker capabilities. Routing MUST reject stale, substituted or indirect authority before dispatch. Ordinary terminal and key-based routes retain their own scope.

#### Scenario: Dispatch the private operation through an enrolled native Worker

- **WHEN** an authorized owner enables maintenance and the scheduler selects that matching Worker
- **THEN** the Worker receives typed target, monitor revision and attempt values on its authenticated operation stream, and the Hub records the result without sending terminal input

[Source](../../../internal/hub/workers/usage_monitor.go) · [TestLinuxUsageMaintenanceSchedulerOwnsTheWorkerCall](../../../test/e2e/usage_maintenance_linux_test.go)

<!-- transition {"id":"hub-worker-routing.maintenance-wire","from":"maintenance.claimed","to":"maintenance.claimed","actor":"hub","event":"route-maintenance","outcome":"owner-scheduled","expect":{"scheduledWireCall":true,"ownerAuthorityPreserved":true,"typedResultReturned":true,"terminalInputBytes":0},"source":["code:internal/hub/workers/usage_monitor.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","feature:usage.monitor.v1"],"test":"test/e2e/usage_maintenance_linux_test.go::TestLinuxUsageMaintenanceSchedulerOwnsTheWorkerCall","via":["test","worker","api"],"logs":["usage_monitor.maintenance@hub-audit"],"paths":["internal/hub/server/usage_maintenance.go","internal/ops/usage_maintenance.go","internal/worker/agent/opserver.go"],"stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Recheck the current negotiated Worker link before opening maintenance

- **WHEN** the prepared target loses approval, changes connection or lacks a required feature
- **THEN** the Hub refuses to open or use another Worker link for the attempt

[Source](../../../internal/hub/workers/usage_monitor.go) · [TestUsageMaintenanceOnlyScheduledOnOneWorkerLink](../../../internal/hub/workers/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.maintenance-link","from":"maintenance.claimed","to":"maintenance.claimed","actor":"hub","event":"route-maintenance","outcome":"stale-link","expect":{"replacementConnectionUsed":false,"unscheduledCallDelivered":false},"source":["code:internal/hub/workers/usage_monitor.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","feature:usage.monitor.v1"],"test":"internal/hub/workers/usage_monitor_test.go::TestUsageMaintenanceOnlyScheduledOnOneWorkerLink","via":["test"],"logs":[],"paths":["internal/hub/server/usage_maintenance.go","internal/hub/workers/route.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Reject a maintenance request carrying user, key or forwarded authority outside its private route

- **WHEN** a local or relayed caller tries to use the internal maintenance operation with injectable authority or mismatched provenance
- **THEN** the Worker refuses before the operation handler can install or restart anything

[Source](../../../internal/worker/agent/opserver.go) · [TestUsageMaintenanceWireRefusesIndirectCallers](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"hub-worker-routing.maintenance-indirect","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"admit-maintenance-wire","outcome":"indirect-refused","expect":{"indirectCallsDelivered":false,"localCallDelivered":false},"source":["code:internal/worker/agent/opserver.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceWireRefusesIndirectCallers","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/mod_localapi.go","internal/hub/workers/usage_monitor.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Reject malformed private maintenance arguments and handoffs

- **WHEN** a scheduler request gives an arbitrary pane, mismatched subscription or revision, or a reply claims a completed restart without verified matching release and binding
- **THEN** typed validation refuses the input or reply before it can change an active selection

[Source](../../../internal/ops/usage_maintenance.go) · [TestUsageMaintenanceIsPrivateAndTyped](../../../internal/ops/usage_maintenance_test.go)

<!-- transition {"id":"hub-worker-routing.maintenance-typed-contract","from":"maintenance.claimed","to":"maintenance.claimed","actor":"hub","event":"validate-maintenance-contract","outcome":"private-typed","expect":{"arbitraryPaneAccepted":false,"mismatchedReleaseAccepted":false,"installedOnlyBindingAccepted":false},"source":["code:internal/ops/usage_maintenance.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","feature:usage.monitor.v1"],"test":"internal/ops/usage_maintenance_test.go::TestUsageMaintenanceIsPrivateAndTyped","via":["test"],"logs":[],"paths":["internal/hub/store/usage_maintenance.go","internal/hub/workers/usage_monitor.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

### Requirement: Bind private quota refresh to the reviewed selection and live Worker

The Hub MUST require a negotiated private capability for a private quota prompt. It SHALL preserve the fixed-message, ownership, activity, reservation and delivery guards. It MUST cancel the private stream on withdrawal and keep unresolved delivery held. The grant MUST NOT make a console readable or writable through another operation.

#### Scenario: Refuse an older peer before private input

- **WHEN** a saved private selection is checked against an older Worker or one that no longer advertises support
- **THEN** the Hub withholds the request and reports that the Worker needs updating. A selection without private permission remains unchanged

[Source](../../../internal/hub/server/usage_monitor.go) · [TestMonitorPrivatePromptNegotiation](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.negotiate-private","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"negotiate-private-monitor","outcome":"feature-gated","expect":{"legacyGranted":false,"downgradeSent":false},"source":["code:internal/hub/server/usage_monitor.go","feature:usage.monitor.private.v1","feature:usage.monitor.v1"],"test":"internal/hub/server/usage_monitor_test.go::TestMonitorPrivatePromptNegotiation","via":["test"],"logs":[],"paths":["internal/ops/features.go","internal/hub/workers/usage_monitor.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Recheck a private monitor on the opened connection

- **WHEN** the target changes enrollment or drops the private capability before final admission
- **THEN** the router sends nothing to the changed peer and refuses ordinary callers carrying the private monitor selector

[Source](../../../internal/hub/workers/usage_monitor.go) · [TestUsageMonitorFinalAdmission](../../../internal/hub/workers/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.recheck-private-route","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"admit-private-route","outcome":"rechecked","expect":{"staleFrames":0},"source":["code:internal/hub/workers/usage_monitor.go","feature:usage.monitor.private.v1","feature:usage.monitor.v1"],"test":"internal/hub/workers/usage_monitor_test.go::TestUsageMonitorFinalAdmission","via":["test"],"logs":[],"paths":["internal/ops/usage_monitor.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Refresh an eligible private subscription

- **WHEN** the enrolled owner explicitly selects the verified private session and a stale reading qualifies for fallback
- **THEN** the Worker submits one fixed message through the isolated Haiku process. The conversation remains unchanged and ordinary capture still fails

[Source](../../../internal/hub/server/usage_monitor.go) · [TestLinuxUsageMonitorStaleClaude](../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"hub-worker-routing.private-refresh-live","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"deliver-private-refresh","outcome":"fixed-only","expect":{"deliveries":1,"captureStatus":403},"source":["code:internal/hub/server/usage_monitor.go","feature:usage.monitor.private.v1","feature:usage.monitor.v1","op:send_text"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/store/usage_monitor_prompt.go","internal/hub/workers/usage_monitor.go","internal/worker/agent/usage_monitor.go"],"stay":"Retain the current context for a later verified request."} -->

#### Scenario: Withdraw a private refresh already in flight

- **WHEN** the owner stops monitoring after dispatch but before an acknowledgement
- **THEN** the Hub closes the private request and treats the result as uncertain. Withdrawal alone cannot release the prompt hold

[Source](../../../internal/hub/server/usage_monitor.go) · [TestPrivateRefreshWithdrawalStopsPendingInput](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.cancel-private","from":"monitor.marked","to":"hub-usage.usage-visible","actor":"owner","event":"cancel-private-refresh","outcome":"held","expect":{"status":"uncertain","held":true},"source":["code:internal/hub/server/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}","feature:usage.monitor.private.v1","feature:usage.monitor.v1"],"test":"internal/hub/server/usage_monitor_test.go::TestPrivateRefreshWithdrawalStopsPendingInput","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/store/usage_monitor_prompt.go","internal/hub/store/usage_monitor.go"]} -->

### Requirement: Require an isolated model capability for monitor turns

The Hub MUST require the isolated model capability on the current approved Worker before dispatch of any scheduled model turn. It SHALL retain the existing selection, ownership, private access and account-level guards. It MUST cancel both shared and private operations on withdrawal and retain unresolved delivery holds.

#### Scenario: Withhold fallback from an older Worker

- **WHEN** the Worker supports monitoring but lacks isolated model checks
- **THEN** the Hub permits a native observation but dispatches no paid fallback and indicates that a Worker update is needed

[Source](../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorBoundedChecks](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.model-negotiate","actor":"hub","event":"route-isolated-check","outcome":"older","expect":{"legacyModelTurns":0},"source":["code:internal/hub/server/usage_monitor.go","feature:usage.monitor.model.v1","op:send_text","feature:usage.monitor.v1"],"paths":["internal/hub/workers/usage_monitor.go","internal/proto/features.go","internal/worker/agent/mod_connector.go","internal/worker/agent/opserver.go","internal/hub/store/usage_monitor_prompt.go"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorBoundedChecks","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["older","changed","cancelled"],"from":"monitor.marked","to":"monitor.marked","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Recheck the negotiated transport

- **WHEN** a reconnected or downgraded Worker cannot preserve the expected link and model capability
- **THEN** the router releases no user frame and cannot fall back to ordinary text input

[Source](../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorFinalAdmission](../../../internal/hub/workers/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.model-link","actor":"hub","event":"route-isolated-check","outcome":"changed","expect":{"substitutions":0},"source":["code:internal/hub/server/usage_monitor.go","feature:usage.monitor.model.v1","op:send_text","feature:usage.monitor.v1"],"paths":["internal/hub/workers/usage_monitor.go","internal/proto/features.go","internal/worker/agent/mod_connector.go","internal/worker/agent/opserver.go","internal/hub/store/usage_monitor_prompt.go"],"test":"internal/hub/workers/usage_monitor_test.go::TestUsageMonitorFinalAdmission","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["older","changed","cancelled"],"from":"monitor.marked","to":"monitor.marked","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Withdraw while an isolated turn is pending

- **WHEN** the owner removes a shared or private nomination during preflight
- **THEN** the Hub cancels the stream and continues to hold any potentially delivered request

[Source](../../../internal/hub/server/usage_monitor.go) · [TestPrivateRefreshWithdrawalStopsPendingInput](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.model-cancel","actor":"hub","event":"route-isolated-check","outcome":"cancelled","expect":{"withdrawalCancels":true,"held":true},"source":["code:internal/hub/server/usage_monitor.go","feature:usage.monitor.model.v1","op:send_text","feature:usage.monitor.v1"],"paths":["internal/hub/workers/usage_monitor.go","internal/proto/features.go","internal/worker/agent/mod_connector.go","internal/worker/agent/opserver.go","internal/hub/store/usage_monitor_prompt.go"],"test":"internal/hub/server/usage_monitor_test.go::TestPrivateRefreshWithdrawalStopsPendingInput","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"requires":["older","changed","cancelled"],"from":"monitor.marked","to":"monitor.marked","stay":"Allow only the next action under the current selection and authority."} -->

### Requirement: Refuse generic Worker operations on a desktop Worker

The Hub SHALL refuse, before authorization and dispatch, every non-desktop operation whose arguments or textual target name a saved desktop of the calling user's own browser session (a Worker operation, a session grant source or target, an API-key resource or binding, an update, a removal or a reassignment) with unsupported_op and a message that names rdp_list. For any other caller, an API key included, the desktop SHALL be indistinguishable from an unknown Worker.

#### Scenario: Answer unsupported_op for the owner's desktop Worker

- **WHEN** the owner sends sessions_list, send_text, file_list, worker_update, worker_reassign, worker_remove, grant_set or apikey_create naming the desktop Worker, and an API key, an act-as session or a demoted owner tries to manage it
- **THEN** every generic request is refused with unsupported_op naming rdp_list and changes nothing, management by the key, the act-as session and the demoted owner is forbidden, and workers_list shows the desktop with its state

[Source](../../../internal/hub/api/desktop_guard.go) · [TestRDPDesktopWorkerRoutingRefusals](../../../internal/hub/server/rdp_desktop_api_test.go)

<!-- transition {"id":"hub-worker-routing.desktop-worker-refused","from":"rdp.saved","to":"rdp.saved","actor":"caller","event":"route-worker-op","outcome":"unsupported","expect":{"error":"unsupported_op","mentionsRDPList":true,"dispatched":false},"source":["code:internal/hub/api/desktop_guard.go","http:/api/v1/ops/{name}","op:sessions_list","op:send_text","op:grant_set","op:worker_reassign","op:apikey_create","op:workers_list"],"test":"internal/hub/server/rdp_desktop_api_test.go::TestRDPDesktopWorkerRoutingRefusals","via":["test","api"],"logs":[],"paths":["internal/hub/api/dispatch.go","internal/hub/api/h_workers_list.go","internal/hub/server/rdp_saved.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Mask another owner's desktop Worker

- **WHEN** another administrator lists Workers or routes an operation to the desktop Worker's ID
- **THEN** the desktop is not listed and the request meets the ordinary unknown-Worker refusal, not unsupported_op

[Source](../../../internal/hub/api/desktop_guard.go) · [TestRDPDesktopWorkerRoutingRefusals](../../../internal/hub/server/rdp_desktop_api_test.go)

<!-- transition {"id":"hub-worker-routing.desktop-worker-masked","from":"rdp.saved","to":"rdp.saved","actor":"caller","event":"route-worker-op","outcome":"masked","expect":{"listed":false,"unsupportedOp":false},"source":["code:internal/hub/api/desktop_guard.go","http:/api/v1/ops/{name}","op:sessions_list","op:workers_list"],"test":"internal/hub/server/rdp_desktop_api_test.go::TestRDPDesktopWorkerRoutingRefusals","via":["test","api"],"logs":[],"paths":["internal/hub/api/dispatch.go","internal/hub/authz/decide.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->
