# Hub and Worker wire protocol Specification

## Purpose

The wire protocol authenticates Hub and Worker peers, negotiates compatible capabilities and protects channel records and multiplexed streams. Application registration, rendering and executor semantics are defined by their owning capabilities.

## Requirements

### Requirement: Negotiate and authenticate the Hub and Worker before serving

The native Hub and Worker SHALL agree on a supported common protocol and validate the certificate, identity and signed transcript appropriate to the requested mode. The Worker SHALL withhold its proof if the Hub cannot be authenticated.

#### Scenario: Upgrade negotiates the Worker WebSocket subprotocol

- **WHEN** both peers agree on the Worker WebSocket subprotocol at the Hub connection path
- **THEN** the upgrade yields the connection that carries binary records.

[Source](../../../internal/transport/ws.go) · [TestRecordsAreBinaryMessages](../../../internal/transport/ws_test.go)

<!-- transition {"id":"hub-worker-wire.upgrade","from":"hub-worker-wire.transport-idle","to":"hub-worker-wire.handshake","actor":"peers","event":"websocket-upgrade","outcome":"accepted","entry":true,"requires":["accepted","refused"],"expect":{"binaryMessages":true,"upgradeSucceeded":true},"source":["code:internal/transport/ws.go"],"paths":["internal/transport/handshake.go"],"test":"internal/transport/ws_test.go::TestRecordsAreBinaryMessages","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Missing negotiated subprotocol refuses the upgrade

- **WHEN** a peer attempts the Worker session without the required WebSocket or subprotocol
- **THEN** the server refuses to expose a Worker connection.

[Source](../../../internal/transport/ws.go) · [TestAcceptRefusesNonWebSocketAndMissingSubprotocol](../../../internal/transport/ws_test.go)

<!-- transition {"id":"hub-worker-wire.upgrade-refusal","from":"hub-worker-wire.transport-idle","to":"hub-worker-wire.transport-idle","actor":"peers","event":"websocket-upgrade","outcome":"refused","stay":"A client can retry with the required transport.","expect":{"upgradeSucceeded":false},"source":["code:internal/transport/ws.go"],"test":"internal/transport/ws_test.go::TestAcceptRefusesNonWebSocketAndMissingSubprotocol","via":["test"],"logs":[],"noLog":"The HTTP guard runs before the Worker authentication handshake."} -->

#### Scenario: Version selection chooses the highest shared supported version

- **WHEN** in the negotiation fixture, a Worker offering protocol 3.0 through 3.5 connects to a Hub whose current protocol is 3.2
- **THEN** both ends negotiate 3.2 and complete the handshake.

[Source](../../../internal/transport/handshake.go) · [TestVersionNegotiation](../../../internal/transport/handshake_test.go)

<!-- transition {"id":"hub-worker-wire.versions","from":"hub-worker-wire.handshake","to":"hub-worker-wire.authenticated","actor":"peers","event":"negotiate-protocol","outcome":"compatible","requires":["compatible","incompatible"],"expect":{"negotiated":"3.2","channelEstablished":true},"source":["code:internal/transport/handshake.go","frame:hello"],"paths":["internal/proto/version.go"],"test":"internal/transport/handshake_test.go::TestVersionNegotiation","via":["test"],"logs":[],"noLog":"Version selection does not run an application operation.","guard":"negotiation example with a synthetic supported range"} -->

#### Scenario: Disjoint version support does not open a channel

- **WHEN** the peers offer incompatible protocol major versions
- **THEN** both receive proto_incompatible and neither can serve through a channel.

[Source](../../../internal/transport/handshake.go) · [TestVersionNegotiation](../../../internal/transport/handshake_test.go)

<!-- transition {"id":"hub-worker-wire.incompatible","from":"hub-worker-wire.handshake","to":"hub-worker-wire.transport-idle","actor":"peers","event":"negotiate-protocol","outcome":"incompatible","expect":{"hubCode":"proto_incompatible","workerCode":"proto_incompatible","channelEstablished":false},"source":["code:internal/transport/handshake.go","frame:error"],"paths":["internal/proto/version.go"],"test":"internal/transport/handshake_test.go::TestVersionNegotiation","via":["test"],"logs":[],"noLog":"The handshake exits before application authentication can proceed."} -->

#### Scenario: Mutual authentication uses the committed Hub root and transcript

- **WHEN** an enrolled Worker performs connect mode to the Hub with a matching root and current certificate
- **THEN** both peers obtain the same transcript and use their protected channel for the exchanged application records.

[Source](../../../internal/transport/handshake.go) · [TestConnectHandshake](../../../internal/transport/handshake_test.go)

<!-- transition {"id":"hub-worker-wire.pinned-connect","from":"hub-worker-wire.handshake","to":"hub-worker-wire.authenticated","actor":"peers","event":"authenticate","outcome":"connected","expect":{"sameTranscript":true,"channelEstablished":true},"source":["code:internal/transport/handshake.go","frame:sig"],"paths":["internal/transport/cert.go","internal/transport/transcript.go"],"test":"internal/transport/handshake_test.go::TestConnectHandshake","via":["test"],"logs":[],"noLog":"The handshake test stops at channel acceptance without a Hub enrollment mutation."} -->

#### Scenario: Wrong paired pin prevents Worker authentication proof

- **WHEN** the Worker receives a valid-looking certificate for an unrelated Hub root
- **THEN** the Worker refuses the peer without sending its own signature.

[Source](../../../internal/transport/handshake.go) · [TestConnectWrongPinSendsNoWorkerSignature](../../../internal/transport/handshake_test.go)

<!-- transition {"id":"hub-worker-wire.pin-mismatch","from":"hub-worker-wire.handshake","to":"hub-worker-wire.transport-idle","actor":"peers","event":"authenticate","outcome":"wrong-pin","expect":{"workerSignatureSent":false,"channelEstablished":false},"source":["code:internal/transport/handshake.go"],"paths":["internal/transport/cert.go"],"test":"internal/transport/handshake_test.go::TestConnectWrongPinSendsNoWorkerSignature","via":["test"],"logs":[],"noLog":"The proof refusal occurs before a usable encrypted channel exists."} -->

#### Scenario: Stale and conflicting certificate serials stop early authentication

- **WHEN** the peer presents an older serial or conflicting certificate at the known serial for that Hub root
- **THEN** the Worker refuses before sending its own handshake signature.

[Source](../../../internal/transport/cert.go) · [TestRollbackAndSerialConflictRefusalSendsNoSigWorker](../../../internal/transport/handshake_cert_test.go)

<!-- transition {"id":"hub-worker-wire.serial-refusal","from":"hub-worker-wire.handshake","to":"hub-worker-wire.transport-idle","actor":"peers","event":"authenticate","outcome":"certificate-refused","requires":["connected","wrong-pin","certificate-refused","deadline"],"expect":{"workerSignatureSent":false,"channelEstablished":false},"source":["code:internal/transport/cert.go"],"paths":["internal/transport/handshake.go"],"test":"internal/transport/handshake_cert_test.go::TestRollbackAndSerialConflictRefusalSendsNoSigWorker","via":["test"],"logs":[],"noLog":"The certificate check refuses before the authenticated transport becomes usable."} -->

#### Scenario: Deadline fences Worker proof after a blocking validation handoff

- **WHEN** the handshake or certificate deadline passes while the Worker waits on its proof-admission callback
- **THEN** the Worker sends no signature for the expired handshake.

[Source](../../../internal/transport/handshake.go) · [TestSigWorkerIsNotSentWhenTheDeadlinePassesDuringBeforeSigWorker](../../../internal/transport/handshake_deadline_test.go)

<!-- transition {"id":"hub-worker-wire.deadline","from":"hub-worker-wire.handshake","to":"hub-worker-wire.transport-idle","actor":"peers","event":"authenticate","outcome":"deadline","expect":{"workerSignatureSent":false},"source":["code:internal/transport/handshake.go"],"paths":["internal/transport/cert.go"],"test":"internal/transport/handshake_deadline_test.go::TestSigWorkerIsNotSentWhenTheDeadlinePassesDuringBeforeSigWorker","via":["test"],"logs":[],"noLog":"The expired attempt never creates an authenticated operation channel."} -->

#### Scenario: Authenticated chain can advance a pinned Hub root

- **WHEN** the connected Hub presents a valid transition chain from the Worker's previously pinned root
- **THEN** the handshake authenticates the new root and returns its updated pin.

[Source](../../../internal/transport/handshake.go) · [TestConnectAppliesTransitionChain](../../../internal/transport/handshake_test.go)

<!-- transition {"id":"hub-worker-wire.transitions","from":"hub-worker-wire.handshake","to":"hub-worker-wire.authenticated","actor":"peers","event":"apply-root-transitions","outcome":"advanced","expect":{"pinChanged":true,"channelEstablished":true},"source":["code:internal/transport/handshake.go"],"paths":["internal/identity/chain.go"],"test":"internal/transport/handshake_test.go::TestConnectAppliesTransitionChain","via":["test"],"logs":[],"noLog":"The handshake returns the accepted root. Its caller owns durable pin updates."} -->

#### Scenario: Invalid chain cannot replace a trusted root

- **WHEN** the connect-mode transition chain has invalid verification, order or destination
- **THEN** the handshake refuses the candidate and yields no accepted pin.

[Source](../../../internal/transport/handshake.go) · [TestConnectRejectsBadChains](../../../internal/transport/handshake_test.go)

<!-- transition {"id":"hub-worker-wire.bad-chain","from":"hub-worker-wire.handshake","to":"hub-worker-wire.transport-idle","actor":"peers","event":"apply-root-transitions","outcome":"refused","requires":["advanced","refused"],"expect":{"acceptedPin":false,"channelEstablished":false},"source":["code:internal/transport/handshake.go"],"paths":["internal/identity/chain.go"],"test":"internal/transport/handshake_test.go::TestConnectRejectsBadChains","via":["test"],"logs":[],"noLog":"The validated root is unchanged by the refused handshake."} -->

### Requirement: Protect enrollment modes and negotiated cryptographic features

Invitation secrets SHALL travel only inside the authenticated channel. Pairing-code enrollment SHALL verify its expected Hub and mutual code proof before using channel keys. If both peers support the hybrid exchange it SHALL be transcript-bound. Explicitly compatible older peers may negotiate the classical exchange.

#### Scenario: Invitation secret is sent only in the authenticated channel

- **WHEN** both peers complete invitation-mode authentication and the Worker sends the invitation secret
- **THEN** the encoded secret is absent from the preceding handshake bytes and available through the protected channel.

[Source](../../../internal/transport/handshake.go) · [TestInvitationSecretOnlyTravelsInsideTheChannel](../../../internal/transport/handshake_test.go)

<!-- transition {"id":"hub-worker-wire.invitation-secret","from":"hub-worker-wire.handshake","to":"hub-worker-wire.authenticated","actor":"peers","event":"enroll-with-invite","outcome":"protected","expect":{"secretInHandshake":false,"channelCarriesSecret":true},"source":["code:internal/transport/handshake.go","frame:invite.secret"],"paths":["internal/transport/channel.go","internal/worker/agent/enroll_invite.go"],"test":"internal/transport/handshake_test.go::TestInvitationSecretOnlyTravelsInsideTheChannel","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Invitation fingerprint mismatch precedes Worker proof

- **WHEN** the invitation identifies a Hub root different from the one authenticated in the peer hello
- **THEN** the Worker refuses before sending its proof or releasing the invitation secret.

[Source](../../../internal/transport/handshake.go) · [TestEnrollInviteWrongFingerprintSendsNoWorkerSignature](../../../internal/transport/handshake_test.go)

<!-- transition {"id":"hub-worker-wire.wrong-invite-root","from":"hub-worker-wire.handshake","to":"hub-worker-wire.transport-idle","actor":"peers","event":"enroll-with-invite","outcome":"wrong-root","requires":["protected","wrong-root"],"expect":{"workerSignatureSent":false,"channelEstablished":false},"source":["code:internal/transport/handshake.go"],"paths":["internal/identity/invite.go"],"test":"internal/transport/handshake_test.go::TestEnrollInviteWrongFingerprintSendsNoWorkerSignature","via":["test"],"logs":[],"noLog":"The wrong invitation target never receives an enrollment secret."} -->

#### Scenario: Matching pairing-code proof establishes the protected enrollment channel

- **WHEN** the two peers authenticate the pairing-code exchange and Hub identity
- **THEN** the result provides matching transcript identity and bidirectional protected communication.

[Source](../../../internal/transport/handshake.go) · [TestEnrollCodeHandshake](../../../internal/transport/handshake_enrollcode_test.go)

<!-- transition {"id":"hub-worker-wire.code-proof","from":"hub-worker-wire.handshake","to":"hub-worker-wire.authenticated","actor":"peers","event":"enroll-with-code","outcome":"protected","expect":{"channelEstablished":true,"transcriptMatches":true},"source":["code:internal/transport/handshake.go","frame:pake.confirm","frame:pake.msg"],"paths":["internal/transport/kdf.go","internal/pake/cpace.go"],"test":"internal/transport/handshake_enrollcode_test.go::TestEnrollCodeHandshake","via":["test"],"logs":[],"noLog":"The proof checks the protected channel without recording raw code inputs."} -->

#### Scenario: Unexpected Hub at code enrollment receives no code proof

- **WHEN** the Worker has an explicit expected root and the authenticated Hub hello presents a different one
- **THEN** the Worker rejects the Hub before exchanging a pairing proof.

[Source](../../../internal/transport/handshake.go) · [TestEnrollCodeExpectHubMismatchSendsNoPakeMessage](../../../internal/transport/handshake_expect_test.go)

<!-- transition {"id":"hub-worker-wire.code-expected-hub","from":"hub-worker-wire.handshake","to":"hub-worker-wire.transport-idle","actor":"peers","event":"enroll-with-code","outcome":"wrong-root","expect":{"code":"unauthenticated","pairingProofSent":false},"source":["code:internal/transport/handshake.go"],"paths":["internal/identity/fingerprint.go"],"test":"internal/transport/handshake_expect_test.go::TestEnrollCodeExpectHubMismatchSendsNoPakeMessage","via":["test"],"logs":[],"noLog":"The expectation guard refuses before code proof or enrollment receipt."} -->

#### Scenario: Incorrect pairing proof establishes no channel keys

- **WHEN** the authenticated pairing-code exchange cannot validate the supplied proof
- **THEN** neither peer receives an established channel for enrollment.

[Source](../../../internal/transport/handshake.go) · [TestEnrollCodeWrongCodeDerivesNoKeys](../../../internal/transport/handshake_test.go)

<!-- transition {"id":"hub-worker-wire.code-proof-refused","from":"hub-worker-wire.handshake","to":"hub-worker-wire.transport-idle","actor":"peers","event":"enroll-with-code","outcome":"wrong-code","requires":["protected","wrong-root","wrong-code"],"expect":{"channelEstablished":false},"source":["code:internal/transport/handshake.go"],"paths":["internal/pake/cpace.go","internal/transport/kdf.go"],"test":"internal/transport/handshake_test.go::TestEnrollCodeWrongCodeDerivesNoKeys","via":["test"],"logs":[],"noLog":"The handshake refusal prevents the subsequent enrollment request."} -->

#### Scenario: Current peers agree on the transcript-bound hybrid exchange

- **WHEN** both native peers support the hybrid exchange in one of the eligible handshake modes
- **THEN** they use the same selected hybrid mode and exchange authenticated payloads.

[Source](../../../internal/transport/handshake.go) · [TestHybridKeyExchangeInEveryMode](../../../internal/transport/handshake_pq_test.go)

<!-- transition {"id":"hub-worker-wire.hybrid","from":"hub-worker-wire.handshake","to":"hub-worker-wire.authenticated","actor":"peers","event":"negotiate-key-agreement","outcome":"hybrid","expect":{"hybridSelected":true,"bidirectionalPayloads":true},"source":["code:internal/transport/handshake.go"],"paths":["internal/transport/kdf.go","internal/transport/transcript.go"],"test":"internal/transport/handshake_pq_test.go::TestHybridKeyExchangeInEveryMode","via":["test"],"logs":[],"noLog":"The fixture checks derived channel behavior on in-memory peers."} -->

#### Scenario: Compatible peer without hybrid offer can use classical key agreement

- **WHEN** a native peer legitimately omits hybrid capability while sharing the base protocol
- **THEN** both peers establish a classical protected channel under the supported compatibility path.

[Source](../../../internal/transport/handshake.go) · [TestClassicalWithOlderPeers](../../../internal/transport/handshake_pq_test.go)

<!-- transition {"id":"hub-worker-wire.older-peer","from":"hub-worker-wire.handshake","to":"hub-worker-wire.authenticated","actor":"peers","event":"negotiate-key-agreement","outcome":"classical-compatible","expect":{"hybridSelected":false,"channelEstablished":true},"source":["code:internal/transport/handshake.go"],"paths":["internal/transport/kdf.go"],"test":"internal/transport/handshake_pq_test.go::TestClassicalWithOlderPeers","via":["test"],"logs":[],"noLog":"Valid compatibility negotiation creates no application mutation."} -->

#### Scenario: Changed signed handshake membership cannot fall back

- **WHEN** the authenticated transcript differs from the original hybrid negotiation
- **THEN** the handshake fails instead of producing a downgraded channel.

[Source](../../../internal/transport/handshake.go) · [TestRemovedKemMembersFailTheHandshake](../../../internal/transport/handshake_pq_test.go)

<!-- transition {"id":"hub-worker-wire.signed-feature-change","from":"hub-worker-wire.handshake","to":"hub-worker-wire.transport-idle","actor":"peers","event":"negotiate-key-agreement","outcome":"proof-refused","requires":["hybrid","classical-compatible","proof-refused"],"expect":{"channelEstablished":false},"source":["code:internal/transport/handshake.go"],"paths":["internal/transport/transcript.go"],"test":"internal/transport/handshake_pq_test.go::TestRemovedKemMembersFailTheHandshake","via":["test"],"logs":[],"noLog":"Authentication stops before an application channel is created."} -->

#### Scenario: Worker feature advertisements are authenticated

- **WHEN** the Worker includes supported operations and feature identifiers in its connection hello
- **THEN** the Hub receives the advertised features as part of the authenticated transcript.

[Source](../../../internal/transport/handshake.go) · [TestWorkerFeaturesTravelInTheSignedHello](../../../internal/transport/handshake_test.go)

<!-- transition {"id":"hub-worker-wire.feature-announcement","from":"hub-worker-wire.authenticated","to":"hub-worker-wire.authenticated","actor":"peers","event":"observe-capabilities","outcome":"authenticated","stay":"Subsequent handlers use features for this authenticated connection.","expect":{"featuresAuthenticallyBound":true},"source":["code:internal/transport/handshake.go"],"paths":["internal/proto/features.go"],"test":"internal/transport/handshake_test.go::TestWorkerFeaturesTravelInTheSignedHello","via":["test"],"logs":[],"noLog":"Reading verified feature advertisements causes no application write."} -->

### Requirement: Enforce protected record and stream boundaries

The channel SHALL authenticate ordered binary records and close on authentication error. Multiplexed streams SHALL enforce opening role and negotiated capabilities, bounded frame size and independent stream cancellation.

#### Scenario: Protected records round trip both directions

- **WHEN** authenticated peers send payload bytes over the protected channel
- **THEN** each peer receives the expected plaintext and large writes remain bounded by record size.

[Source](../../../internal/transport/channel.go) · [TestChannelSmallReadsAndLargeWriteSplit](../../../internal/transport/channel_test.go)

<!-- transition {"id":"hub-worker-wire.records","from":"hub-worker-wire.authenticated","to":"hub-worker-wire.authenticated","actor":"peers","event":"exchange-record","outcome":"delivered","stay":"The protected byte channel remains available.","expect":{"bytesPreserved":true,"maxRecordPlaintext":16384},"source":["code:internal/transport/channel.go"],"paths":["internal/transport/kdf.go"],"test":"internal/transport/channel_test.go::TestChannelSmallReadsAndLargeWriteSplit","via":["test"],"logs":[],"noLog":"The record-layer test exchanges bytes without running an application operation."} -->

#### Scenario: Record authentication failure closes the encrypted connection

- **WHEN** the receiver cannot authenticate a record under the expected position and key
- **THEN** the receiver closes the channel and does not deliver the rejected plaintext.

[Source](../../../internal/transport/channel.go) · [TestWrongKeyAndReflectionClose](../../../internal/transport/channel_test.go)

<!-- transition {"id":"hub-worker-wire.invalid-record","from":"hub-worker-wire.authenticated","to":"hub-worker-wire.transport-idle","actor":"peers","event":"exchange-record","outcome":"refused","requires":["delivered","refused"],"expect":{"channelClosed":true,"invalidPlaintextDelivered":false},"source":["code:internal/transport/channel.go"],"paths":["internal/transport/kdf.go"],"test":"internal/transport/channel_test.go::TestWrongKeyAndReflectionClose","via":["test"],"logs":[],"noLog":"Unverified bytes are rejected inside the channel before dispatch."} -->

#### Scenario: Accepted stream kind carries a bounded length-prefixed frame

- **WHEN** the Hub opens an operation stream or the Worker opens a call or event stream
- **THEN** the peer accepts the kind and reads the length-prefixed frame on that independent stream.

[Source](../../../internal/transport/streams.go) · [TestOpenedStreamsWriteExactBytes](../../../internal/transport/streams_test.go)

<!-- transition {"id":"hub-worker-wire.stream-open","from":"hub-worker-wire.authenticated","to":"hub-worker-wire.multiplexed","actor":"peers","event":"open-stream","outcome":"opened","expect":{"kindPrefixBytes":2,"lengthFieldBytes":4,"byteOrder":"big-endian"},"source":["code:internal/transport/streams.go"],"paths":["internal/transport/mux.go","internal/proto/frame.go"],"test":"internal/transport/streams_test.go::TestOpenedStreamsWriteExactBytes","via":["test"],"logs":[],"noLog":"The framing harness checks wire bytes without reaching an application handler."} -->

#### Scenario: Wrong stream opening role resets the stream

- **WHEN** the remote peer opens a recognized stream kind reserved for the opposite side
- **THEN** the recipient refuses and resets that stream.

[Source](../../../internal/transport/streams.go) · [TestKindFromWrongSideIsReset](../../../internal/transport/streams_test.go)

<!-- transition {"id":"hub-worker-wire.stream-role","from":"hub-worker-wire.authenticated","to":"hub-worker-wire.authenticated","actor":"peers","event":"open-stream","outcome":"wrong-role","stay":"The authenticated link can still carry legitimately opened streams.","requires":["opened","wrong-role"],"expect":{"streamReset":true,"channelClosed":false},"source":["code:internal/transport/streams.go"],"paths":["internal/transport/mux.go"],"test":"internal/transport/streams_test.go::TestKindFromWrongSideIsReset","via":["test"],"logs":[],"noLog":"The wrong stream kind is refused before its application handler."} -->

#### Scenario: Oversized body resets only its stream

- **WHEN** a stream announces a frame above the supported size
- **THEN** the recipient refuses that frame and resets its stream.

[Source](../../../internal/transport/streams.go) · [TestOversizedInboundFrameResetsStream](../../../internal/transport/streams_test.go)

<!-- transition {"id":"hub-worker-wire.stream-length","from":"hub-worker-wire.multiplexed","to":"hub-worker-wire.multiplexed","actor":"peers","event":"read-frame","outcome":"oversize","stay":"Other streams can continue on the protected connection.","expect":{"streamReset":true,"frameDelivered":false},"source":["code:internal/transport/streams.go"],"paths":["internal/proto/frame.go"],"test":"internal/transport/streams_test.go::TestOversizedInboundFrameResetsStream","via":["test"],"logs":[],"noLog":"The frame is refused before any application action is interpreted."} -->

#### Scenario: Stream admission budget is applied before reading kind

- **WHEN** a peer presents a new inbound stream while admission checks deny it
- **THEN** the transport consults the budget before reading the offered stream prefix.

[Source](../../../internal/transport/mux.go) · [TestStreamBudgetIsConsultedBeforeTheKindIsRead](../../../internal/transport/mux_test.go)

<!-- transition {"id":"hub-worker-wire.stream-credit","from":"hub-worker-wire.multiplexed","to":"hub-worker-wire.multiplexed","actor":"peers","event":"check-stream-budget","outcome":"bounded","stay":"The surviving streams remain independent of the denied opening.","expect":{"budgetCheckedBeforeKind":true},"source":["code:internal/transport/mux.go"],"paths":["internal/transport/streams.go"],"test":"internal/transport/mux_test.go::TestStreamBudgetIsConsultedBeforeTheKindIsRead","via":["test"],"logs":[],"noLog":"An unopened stream does not reach application dispatch."} -->

#### Scenario: Silent new stream cannot block correct streams

- **WHEN** one incoming stream fails to send its type prefix promptly
- **THEN** the silent stream times out and another legitimate stream continues.

[Source](../../../internal/transport/mux.go) · [TestSilentStreamDoesNotBlockOthersAndTimesOut](../../../internal/transport/streams_test.go)

<!-- transition {"id":"hub-worker-wire.stream-silent","from":"hub-worker-wire.multiplexed","to":"hub-worker-wire.multiplexed","actor":"peers","event":"wait-for-stream-prefix","outcome":"timed-out","stay":"Working streams retain their own lifecycle.","expect":{"silentStreamReset":true,"otherStreamAccepted":true},"source":["code:internal/transport/mux.go"],"paths":["internal/transport/streams.go"],"test":"internal/transport/streams_test.go::TestSilentStreamDoesNotBlockOthersAndTimesOut","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Worker detects silence within its keepalive window

- **WHEN** the native Worker's current link stops producing valid traffic and fails keepalive checks
- **THEN** the Worker transport closes the link within its bounded silence window.

[Source](../../../internal/transport/keepalive.go) · [TestWorkerSessionDiesWithinAMinuteOfSilence](../../../internal/transport/liveness_test.go)

<!-- transition {"id":"hub-worker-wire.link-liveness","from":"hub-worker-wire.multiplexed","to":"hub-worker-wire.transport-idle","actor":"worker","event":"supervise-link","outcome":"dead","expect":{"timeLimitSeconds":60,"connectionClosed":true},"source":["code:internal/transport/keepalive.go","frame:ping","frame:pong"],"paths":["internal/transport/mux.go"],"test":"internal/transport/liveness_test.go::TestWorkerSessionDiesWithinAMinuteOfSilence","via":["test"],"logs":[],"noLog":"Link supervision closes the channel without performing application mutation."} -->

#### Scenario: Healthy peer can survive a liveness probe

- **WHEN** a liveness probe reaches a responsive authenticated peer
- **THEN** the existing link stays open.

[Source](../../../internal/transport/mux.go) · [TestProbeKeepsALiveLink](../../../internal/transport/liveness_test.go)

<!-- transition {"id":"hub-worker-wire.link-health","from":"hub-worker-wire.multiplexed","to":"hub-worker-wire.multiplexed","actor":"worker","event":"supervise-link","outcome":"alive","stay":"Valid responses keep the connection live.","requires":["dead","alive"],"expect":{"connectionClosed":false},"source":["code:internal/transport/mux.go"],"paths":["internal/transport/keepalive.go"],"test":"internal/transport/liveness_test.go::TestProbeKeepsALiveLink","via":["test"],"logs":[],"noLog":"A liveness check does not alter application authorization or state."} -->
