# Hub Worker Connection Specification

## Purpose

The Hub admits authenticated outbound Worker links, keeps the current connection for each approved enrollment, and routes only the features that the peer announced. Approval and transport readiness are separate states.

## Requirements

### Requirement: Admit the connection under a single Hub identity

The Hub SHALL enforce the HTTP admission limit before upgrading. An accepted connection SHALL negotiate the supported wire version and authenticate using one operational certificate and identity generation. Failure to resolve the serving identity or peer authentication SHALL end admission.

#### Scenario: Limit before upgrading

- **WHEN** a client exceeds the connection allowance for its address
- **THEN** the Hub returns HTTP 429 with Retry-After before a WebSocket handshake begins

[Source](../../../internal/hub/workers/connect.go) · [TestConnectFloodIsLimitedBeforeTheHandshake](../../../internal/hub/workers/connect_test.go)

<!-- transition {"id":"hub-worker-connection.rate-limit","from":"hub.ready","to":"hub-worker-connection.limited","actor":"worker","event":"connect","outcome":"rate-limited","end":true,"expect":{"status":429,"upgraded":false},"source":["code:internal/hub/workers/connect.go"],"test":"internal/hub/workers/connect_test.go::TestConnectFloodIsLimitedBeforeTheHandshake","via":["test"],"logs":[],"noLog":"The request returns before any Worker identity is admitted."} -->

#### Scenario: Refuse an incompatible wire generation

- **WHEN** a Worker attempts to connect with an unsupported wire major
- **THEN** the transport refuses the handshake with proto_incompatible

[Source](../../../internal/hub/workers/connect.go) · [TestMajorVersionMismatchIsProtoIncompatible](../../../internal/hub/workers/connect_test.go)

<!-- transition {"id":"hub-worker-connection.version-refusal","from":"hub.ready","to":"hub-worker-connection.incompatible","actor":"worker","event":"connect","outcome":"incompatible","end":true,"expect":{"code":"proto_incompatible"},"source":["code:internal/hub/workers/connect.go"],"paths":["internal/transport/handshake.go"],"test":"internal/hub/workers/connect_test.go::TestMajorVersionMismatchIsProtoIncompatible","via":["test"],"logs":[],"noLog":"Protocol negotiation fails before a Worker welcome or approval change."} -->

#### Scenario: Exercise a previous minor in a negotiation fixture

- **WHEN** a test Hub supporting 1.2 and 1.1 receives a compatible offer of 1.1
- **THEN** the Hub negotiates that compatible version and authenticates the link

[Source](../../../internal/hub/workers/connect.go) · [TestVersionNegotiationAcceptsCurrentAndPreviousMinor](../../../internal/hub/workers/connect_test.go)

<!-- transition {"id":"hub-worker-connection.minor-range","from":"hub.ready","to":"hub-worker-connection.authenticated","actor":"worker","event":"connect","outcome":"compatible","requires":["rate-limited","incompatible","compatible"],"expect":{"previousMinorAccepted":true},"source":["code:internal/hub/workers/connect.go"],"paths":["internal/transport/handshake.go"],"test":"internal/hub/workers/connect_test.go::TestVersionNegotiationAcceptsCurrentAndPreviousMinor","via":["test"],"logs":[],"noLog":"Version agreement precedes any enrollment mutation.","guard":"negotiation example with a synthetic supported range"} -->

#### Scenario: Verify the certified operational key

- **WHEN** the Hub sends its authenticated hello during a compatible handshake
- **THEN** the hello carries the certificate and the handshake signature verifies with the operational key

[Source](../../../internal/hub/workers/connect.go) · [TestHelloCarriesTheCertificateAndSigHubIsMadeByTheOperationalKey](../../../internal/hub/workers/fence_test.go)

<!-- transition {"id":"hub-worker-connection.operational-certificate","from":"hub-worker-connection.authenticated","to":"hub-worker-connection.identity-verified","actor":"worker","event":"verify-hub","outcome":"verified","end":true,"expect":{"hasCertificate":true,"operationalSignatureValid":true},"source":["code:internal/hub/workers/connect.go"],"paths":["internal/transport/handshake.go"],"test":"internal/hub/workers/fence_test.go::TestHelloCarriesTheCertificateAndSigHubIsMadeByTheOperationalKey","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Decide whether the authenticated key may serve

The Hub SHALL consult the removal tombstone before the enrollment. It SHALL distinguish an unknown key, a pending Worker, and an approved Worker. Pending Workers SHALL receive a limited welcome and SHALL remain outside ordinary operation routing.

#### Scenario: Close after an ordinary unknown-key refusal

- **WHEN** the authenticated key has no enrollment or tombstone and requests ordinary connection
- **THEN** the Hub returns not_enrolled and closes the link

[Source](../../../internal/hub/workers/connect.go) · [TestUnknownKeyIsAnsweredNotEnrolledAndClosed](../../../internal/hub/workers/connect_test.go)

<!-- transition {"id":"hub-worker-connection.unknown-key","from":"hub-worker-connection.authenticated","to":"hub-worker-connection.unknown-key","actor":"worker","event":"resolve","outcome":"not-enrolled","end":true,"expect":{"frame":"not_enrolled","closed":true},"source":["code:internal/hub/workers/connect.go","frame:not_enrolled"],"paths":["internal/hub/store/workers.go"],"test":"internal/hub/workers/connect_test.go::TestUnknownKeyIsAnsweredNotEnrolledAndClosed","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Prove revocation on reconnect

- **WHEN** the authenticated key is in the removal tombstones
- **THEN** the Hub sends a revoke signed for this connection and omits the key from the online registry

[Source](../../../internal/hub/workers/connect.go) · [TestTombstonedKeyGetsASignedRevoke](../../../internal/hub/workers/connect_test.go)

<!-- transition {"id":"hub-worker-connection.tombstoned-key","from":"hub-worker-connection.authenticated","to":"hub-worker-connection.revoked","actor":"worker","event":"resolve","outcome":"revoked","end":true,"expect":{"signedRevoke":true,"online":false},"source":["code:internal/hub/workers/connect.go"],"paths":["internal/hub/store/workers.go"],"test":"internal/hub/workers/connect_test.go::TestTombstonedKeyGetsASignedRevoke","via":["test"],"logs":["worker.connect@audit"]} -->

#### Scenario: Keep a pending link out of operation routing

- **WHEN** an enrolled key still waits for approval
- **THEN** the welcome marks it pending and ordinary requests to or from the Worker receive a refusal

[Source](../../../internal/hub/workers/connect.go) · [TestPendingWorkerConnectsButCannotCallOrBeOperated](../../../internal/hub/workers/pending_test.go)

<!-- transition {"id":"hub-worker-connection.pending-key","from":"hub-worker-connection.authenticated","to":"hub-worker-connection.pending","actor":"worker","event":"resolve","outcome":"pending","requires":["not-enrolled","revoked","pending"],"expect":{"pending":true,"ordinaryCallAccepted":false},"source":["code:internal/hub/workers/connect.go"],"paths":["internal/hub/workers/callserver.go"],"test":"internal/hub/workers/pending_test.go::TestPendingWorkerConnectsButCannotCallOrBeOperated","via":["test"],"logs":[],"noLog":"A pending welcome leaves approval and user policy unchanged."} -->

#### Scenario: End a pending link raced by approval

- **WHEN** approval commits between reading the Worker row and admitting the captured welcome
- **THEN** the Hub closes that pending link so the Worker can reconnect under the approved row

[Source](../../../internal/hub/workers/connect.go) · [TestApprovalDuringTheConnectEndsThePendingConnection](../../../internal/hub/workers/pending_test.go)

<!-- transition {"id":"hub-worker-connection.pending-race","from":"hub-worker-connection.pending","to":"hub.approved","actor":"hub","event":"approval-race","outcome":"reconnect","expect":{"pendingLinkClosed":true},"source":["code:internal/hub/workers/connect.go"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/pending_test.go::TestApprovalDuringTheConnectEndsThePendingConnection","via":["test"],"logs":[],"noLog":"The approval has its own audit path. This probe is the follow-up link fence."} -->

### Requirement: Publish the approved connection after durable admission

The Hub SHALL persist first runtime contact before making an approved Worker available. Publication SHALL preserve the latest approved owner, restrictions and Hub identity generation across changes during the handshake. The registry SHALL close a superseded connection without losing the replacement.

#### Scenario: Route through the approved reconnect

- **WHEN** a Worker reconnects after approval
- **THEN** the new connection has an approved welcome and supports the permitted outbound operations and inbound calls

[Source](../../../internal/hub/workers/connect.go) · [TestApprovalEnablesOpsAndCallsAfterTheReconnect](../../../internal/hub/workers/pending_test.go)

<!-- transition {"id":"hub-worker-connection.approve-and-connect","from":"hub.approved","to":"hub.online","actor":"worker","event":"connect","outcome":"online","requires":["online","store-failed","generation-changed","owner-changed"],"expect":{"pending":false,"ordinaryOpsAccepted":true,"ordinaryCallsAccepted":true},"source":["code:internal/hub/workers/connect.go","http:GET /api/v1/worker/connect","hub:workers","migration:hub/0004_workers"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/pending_test.go::TestApprovalEnablesOpsAndCallsAfterTheReconnect","via":["test"],"logs":[],"noLog":"Reconnecting uses the stored approval. The runtime route does not create another approval record."} -->

#### Scenario: Keep the Worker unpublished when first contact cannot persist

- **WHEN** first runtime contact fails to write its durable marker after welcome
- **THEN** the Hub closes the connection and the registry has no online Worker

[Source](../../../internal/hub/workers/connect.go) · [TestAFailedFirstConnectRecordClosesTheConnectionAndNeverPublishesTheWorker](../../../internal/hub/workers/connect_firstconnect_test.go)

<!-- transition {"id":"hub-worker-connection.store-failure","from":"hub.approved","to":"hub-worker-connection.approved-offline","actor":"worker","event":"connect","outcome":"store-failed","expect":{"closed":true,"online":false},"source":["code:internal/hub/workers/connect.go"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/connect_firstconnect_test.go::TestAFailedFirstConnectRecordClosesTheConnectionAndNeverPublishesTheWorker","via":["test"],"logs":[],"noLog":"The first-contact write failed before publication. No enrollment mutation is committed by the probe."} -->

#### Scenario: Reject a handshake on an earlier identity generation

- **WHEN** Hub identity activation races an authenticated connection before registration
- **THEN** the old sessions end and the earlier attempt closes before it can become a usable current link

[Source](../../../internal/hub/workers/connect.go) · [TestActivationClosesSessionsAndAStalledHandshakeFailsAtRegistration](../../../internal/hub/workers/fence_test.go)

<!-- transition {"id":"hub-worker-connection.identity-rotated","from":"hub.approved","to":"hub-worker-connection.approved-offline","actor":"worker","event":"connect","outcome":"generation-changed","expect":{"oldLinkClosed":true,"staleLinkAdmitted":false},"source":["code:internal/hub/workers/connect.go"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/fence_test.go::TestActivationClosesSessionsAndAStalledHandshakeFailsAtRegistration","via":["test"],"logs":[],"noLog":"The identity activation has its own audit path. The probe checks the fenced connection."} -->

#### Scenario: Reconnect for the new owner after reassignment

- **WHEN** the Hub reassigns the Worker after the row is read but before registration finishes
- **THEN** the stale connection closes and a later welcome uses the new owner

[Source](../../../internal/hub/workers/connect.go) · [TestReassignmentBetweenTheRowReadAndRegistrationEndsTheConnection](../../../internal/hub/workers/reassign_register_test.go)

<!-- transition {"id":"hub-worker-connection.owner-race","from":"hub.approved","to":"hub-worker-connection.approved-offline","actor":"worker","event":"connect","outcome":"owner-changed","expect":{"staleLinkClosed":true,"newOwnerInWelcome":true},"source":["code:internal/hub/workers/connect.go"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/reassign_register_test.go::TestReassignmentBetweenTheRowReadAndRegistrationEndsTheConnection","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Publish only after recording first contact

- **WHEN** storage accepts the first runtime contact of the approved Worker on retry
- **THEN** the first-contact marker exists by the time the registry publishes the Worker

[Source](../../../internal/hub/workers/connect.go) · [TestTheWorkerIsPublishedOnlyAfterTheFirstConnectIsPersisted](../../../internal/hub/workers/connect_firstconnect_test.go)

<!-- transition {"id":"hub-worker-connection.durable-contact","from":"hub-worker-connection.approved-offline","to":"hub.online","actor":"worker","event":"retry","outcome":"online","expect":{"firstContactStored":true,"online":true},"source":["code:internal/hub/workers/connect.go","migration:hub/0050_worker_last_seen"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/connect_firstconnect_test.go::TestTheWorkerIsPublishedOnlyAfterTheFirstConnectIsPersisted","via":["test"],"logs":[],"noLog":"The expected durable effect is a runtime contact marker."} -->

#### Scenario: Keep one current link per Worker

- **WHEN** a correctly authenticated connection replaces an existing link for the same Worker
- **THEN** the older link closes and the latest connection stays in the registry under the same Worker identity

[Source](../../../internal/hub/workers/registry.go) · [TestReconnectReplacesTheStaleConnection](../../../internal/hub/workers/connect_test.go)

<!-- transition {"id":"hub-worker-connection.replace-link","from":"hub.online","to":"hub.online","actor":"worker","event":"reconnect","outcome":"replaced","stay":"Subsequent calls use the replacement connection.","expect":{"oldClosed":true,"newOnline":true},"source":["code:internal/hub/workers/registry.go"],"paths":["internal/hub/workers/connect.go"],"test":"internal/hub/workers/connect_test.go::TestReconnectReplacesTheStaleConnection","via":["test"],"logs":[],"noLog":"Replacing the transport does not change the stored enrollment."} -->

#### Scenario: Reclaim the registry entry on disconnect

- **WHEN** the last current link ends
- **THEN** the Worker becomes offline until it authenticates again

[Source](../../../internal/hub/workers/registry.go) · [TestRegistryOnlineAndOfflineTransitions](../../../internal/hub/workers/registry_test.go)

<!-- transition {"id":"hub-worker-connection.loss","from":"hub.online","to":"hub-worker-connection.approved-offline","actor":"worker","event":"disconnect","outcome":"offline","expect":{"online":false},"source":["code:internal/hub/workers/registry.go"],"paths":["internal/hub/workers/connect.go"],"test":"internal/hub/workers/registry_test.go::TestRegistryOnlineAndOfflineTransitions","via":["test"],"logs":[],"noLog":"This is an online registry transition. The approval row remains available for retry."} -->

#### Scenario: Reissue welcome after restricting a Worker during admission

- **WHEN** preview-only changes after reading policy and before registering the new link
- **THEN** the Hub closes the stale connection and exposes preview-only on the next welcome

[Source](../../../internal/hub/workers/connect.go) · [TestRestrictCommittingBetweenThePolicyReadAndTheRegistrationEndsTheConnection](../../../internal/hub/workers/restrict_test.go)

<!-- transition {"id":"hub-worker-connection.restricted-link","from":"hub.online","to":"hub-worker-connection.approved-offline","actor":"hub","event":"policy-changed","outcome":"reconnect","expect":{"staleLinkClosed":true,"nextPreviewOnly":true},"source":["code:internal/hub/workers/connect.go"],"paths":["internal/hub/workers/restrict.go"],"test":"internal/hub/workers/restrict_test.go::TestRestrictCommittingBetweenThePolicyReadAndTheRegistrationEndsTheConnection","via":["test"],"logs":[],"noLog":"The restriction write has its own audit. This recheck closes the stale connection."} -->

### Requirement: Respect announced capability and stream capacity

The Hub SHALL check the operation and feature sets announced during handshake, preserve current online routing on link replacement, and hold bounded capacity for unopened and classified lanes. A stream that exceeds its allowance SHALL be refused or disconnected under the configured budget.

#### Scenario: Negotiate map enforcement explicitly

- **WHEN** a Worker advertises access-map support during connection
- **THEN** the welcome selects map enforcement when the Hub supports it

[Source](../../../internal/hub/workers/connect.go) · [TestPolicyMapWelcomeMember](../../../internal/hub/workers/welcome_policy_test.go)

<!-- transition {"id":"hub-worker-connection.announce-map","from":"hub.online","to":"hub.online","actor":"hub","event":"read-welcome","outcome":"map-enforced","stay":"Continue on the negotiated link and deliver the current map.","expect":{"enforcement":"map"},"source":["code:internal/hub/workers/connect.go"],"paths":["internal/hub/workers/registry.go"],"test":"internal/hub/workers/welcome_policy_test.go::TestPolicyMapWelcomeMember","via":["test"],"logs":[],"noLog":"Feature selection is communicated in welcome."} -->

#### Scenario: Negotiate signing support explicitly

- **WHEN** a Worker announces signed call support during handshake
- **THEN** the welcome marks call signing support for that connection

[Source](../../../internal/hub/workers/connect.go) · [TestCallRelayWelcome](../../../internal/hub/workers/call_sign_test.go)

<!-- transition {"id":"hub-worker-connection.announce-proof","from":"hub.online","to":"hub.online","actor":"hub","event":"read-welcome","outcome":"call-signing","stay":"Worker-origin calls still go through their per-call proof gate.","requires":["map-enforced","call-signing"],"expect":{"callSignV1":true,"advertisedToUnsupportedPeer":false},"source":["code:internal/hub/workers/connect.go","feature:call.sign"],"paths":["internal/hub/workers/call_sign.go"],"test":"internal/hub/workers/call_sign_test.go::TestCallRelayWelcome","via":["test"],"logs":[],"noLog":"The welcome advertises a feature and changes no grant."} -->

#### Scenario: Refuse an operation missing from the announced catalog

- **WHEN** the Hub is asked to open an operation that the current Worker did not announce
- **THEN** the registry refuses it without opening an operation stream

[Source](../../../internal/hub/workers/registry.go) · [TestOpenOpRefusesWhatTheWorkerDidNotAnnounce](../../../internal/hub/workers/registry_test.go)

<!-- transition {"id":"hub-worker-connection.missing-operation","from":"hub.online","to":"hub.online","actor":"hub","event":"open-op","outcome":"unsupported","stay":"Choose an advertised operation or update the Worker.","expect":{"code":"unsupported_op","openedStreams":0},"source":["code:internal/hub/workers/registry.go"],"test":"internal/hub/workers/registry_test.go::TestOpenOpRefusesWhatTheWorkerDidNotAnnounce","via":["test"],"logs":[],"noLog":"The registry refuses before stream admission and before dispatching a Worker operation."} -->

#### Scenario: Bound pending streams and recover capacity

- **WHEN** several authenticated Workers exceed the raw-stream budget before sending a lane kind
- **THEN** the Hub closes the over-budget sessions and releases their tracked pending, refusal and lane capacity

[Source](../../../internal/hub/workers/admission.go) · [TestStreamsWithoutAKindAreAdmittedBeforeTheyAreClassified](../../../internal/hub/workers/admission_budget_test.go)

<!-- transition {"id":"hub-worker-connection.stream-pressure","from":"hub.online","to":"hub-worker-connection.approved-offline","actor":"worker","event":"open-unclassified-stream","outcome":"capacity-exhausted","expect":{"pendingAfterClose":0,"refusedAfterClose":0,"callsAfterClose":0,"eventsAfterClose":0},"source":["code:internal/hub/workers/admission.go"],"paths":["internal/hub/workers/connect.go"],"test":"internal/hub/workers/admission_budget_test.go::TestStreamsWithoutAKindAreAdmittedBeforeTheyAreClassified","via":["test"],"logs":[],"noLog":"The test inspects the lane budget and teardown. No application operation was admitted."} -->
