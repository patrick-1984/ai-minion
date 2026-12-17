# Android Controller Optional Device Control Specification

## Purpose

The optional Controller device-control feature maintains a locally authorized connection to Android debugging for an unshared Worker. Local enablement is independent of Device Owner setup and Hub enrollment of the Controller. The Controller retains its own debugging credentials.

## Requirements

### Requirement: Require local enablement for an eligible Worker

Ordinary device control SHALL require a capable Controller build on Android API 31 or later, a running Worker verified to have sharing set to none and an explicit action on the device. Remote requests cannot enable ordinary device control.

#### Scenario: Enable from the device for a verified unshared Worker

- **WHEN** the operator enables device control on an eligible Android device and the live Worker reports sharing set to none
- **THEN** the Controller records local enablement and attempts to establish an eligible debugging connection. Device Owner enrollment is independent of this decision

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt) · [android-device-control.md](../../../docs/guides/android-device-control.md)

<!-- transition {"id":"android-device-control.enable-local","from":"android.running","to":"android-device-control.local-enabled","actor":"operator","event":"enable-local-device-control","outcome":"enabled","entry":true,"requires":["enabled","ineligible"],"expect":{"minimum_android_api":31,"running_unshared_worker_required":true,"device_owner_required":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControlActivity.kt","android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt","android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerService.kt"],"test":"docs/guides/android-device-control.md","via":["manual"],"logs":[],"noLog":"Availability, local activation and the Worker report are source-backed. The on-device control path remains a manual probe."} -->

#### Scenario: Refuse enablement without the required local Worker evidence

- **WHEN** an operator tries to enable device control with an unsupported build or Android version, or without a live report that the Worker shares nothing
- **THEN** the feature is unavailable or refuses the local request. The operator can try again when the prerequisites are met

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt) · [android-device-control.md](../../../docs/guides/android-device-control.md)

<!-- transition {"id":"android-device-control.enable-refused","from":"android.running","to":"android-device-control.enable-refused","actor":"operator","event":"enable-local-device-control","outcome":"ineligible","end":true,"expect":{"enablement_granted":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControlActivity.kt","android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt"],"test":"docs/guides/android-device-control.md","via":["manual"],"logs":[],"noLog":"The local enable guard and platform check are visible in source. The UI refusal needs on-device verification."} -->

### Requirement: Authorize the available debugging transport and verify its endpoint

Device control SHALL verify that the authorized debugging endpoint belongs to the intended Android device before sending a device operation. Legacy on-device debugging can use prior Android authorization. The Wireless debugging transport uses its own pairing.

#### Scenario: Use previously authorized legacy on-device debugging

- **WHEN** ordinary device control is enabled and the Controller is establishing a new connection, with an available legacy on-device debugging endpoint, a key already authorized by Android and no preferred paired Wireless debugging endpoint
- **THEN** the Controller can establish the legacy connection after endpoint proof without a new authorization prompt or a Wireless debugging pairing

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt) · [knownKeyAuthenticatesSilentlyAndRunsShellWithExitCodes](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbLegacyTest.kt)

<!-- transition {"id":"android-device-control.legacy-authorized","from":"android-device-control.local-enabled","to":"android-device-control.endpoint-ready","actor":"controller","event":"connect","outcome":"legacy-authorized","requires":["legacy-authorized","legacy-waiting","legacy-unverified","wireless-preferred"],"expect":{"android_key_authorized":true,"endpoint_proof_required":true,"wireless_pairing_required":false,"new_authorization_prompt":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbLegacy.kt","android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/Provenance.kt","android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/ConnectPolicy.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbLegacyTest.kt::knownKeyAuthenticatesSilentlyAndRunsShellWithExitCodes","via":["test"],"logs":[],"noLog":"The loopback fixture verifies reuse of an authorized key and endpoint proof before the operation."} -->

#### Scenario: Wait for local Android authorization on first legacy use

- **WHEN** the legacy endpoint requires authorization of the Controller key
- **THEN** the Controller waits for Android’s on-device authorization. Until it arrives, device operations receive the authorization-required result

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt) · [unknownKeyOffersThePublicKeyAndConnectsAfterTheOwnerAllows](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbLegacyTest.kt)

<!-- transition {"id":"android-device-control.legacy-waiting","from":"android-device-control.local-enabled","to":"android-device-control.legacy-approval-pending","actor":"controller","event":"connect","outcome":"legacy-waiting","expect":{"local_authorization_required":true,"operation_before_authorization":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbLegacy.kt","android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/Provenance.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbLegacyTest.kt::unknownKeyOffersThePublicKeyAndConnectsAfterTheOwnerAllows","via":["test"],"logs":[],"noLog":"The loopback fixture observes the pending authorization result and resolves it explicitly."} -->

#### Scenario: Verify the legacy endpoint after Android grants approval

- **WHEN** the operator allows the Controller key in Android’s authorization dialog
- **THEN** the Controller verifies the local endpoint before adopting the connection for device operations

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt) · [unknownKeyOffersThePublicKeyAndConnectsAfterTheOwnerAllows](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbLegacyTest.kt)

<!-- transition {"id":"android-device-control.legacy-approved","from":"android-device-control.legacy-approval-pending","to":"android-device-control.endpoint-ready","actor":"android","event":"resolve-legacy-approval","outcome":"approved","requires":["approved","denied-or-expired"],"expect":{"endpoint_verified_after_approval":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbLegacy.kt","android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/Provenance.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbLegacyTest.kt::unknownKeyOffersThePublicKeyAndConnectsAfterTheOwnerAllows","via":["test"],"logs":[],"noLog":"The loopback fixture observes successful local operations only after authorization and endpoint proof."} -->

#### Scenario: Keep legacy device operations unavailable after refusal or timeout

- **WHEN** Android denies local authorization or the authorization wait expires
- **THEN** the Controller reports that authorization is still needed. A later request still has to pass the local authorization check

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt) · [ownerDenyingOrNotAnsweringIsNeedsAuthorization](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbLegacyTest.kt)

<!-- transition {"id":"android-device-control.legacy-denied","from":"android-device-control.legacy-approval-pending","to":"android-device-control.local-enabled","actor":"android","event":"resolve-legacy-approval","outcome":"denied-or-expired","expect":{"ready_connection":false,"requires_authorization":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbLegacy.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbLegacyTest.kt::ownerDenyingOrNotAnsweringIsNeedsAuthorization","via":["test"],"logs":[],"noLog":"The loopback fixture verifies both refusal and timeout."} -->

#### Scenario: Reject a legacy-only endpoint that fails device proof

- **WHEN** an already authorized legacy endpoint fails the local device-identity check and no eligible paired alternative is available
- **THEN** the Controller reports the endpoint as unverified. Authorization of the key alone cannot admit a device operation

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt) · [failedProvenanceRefusesTheLegacyEndpoint](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbLegacyTest.kt)

<!-- transition {"id":"android-device-control.legacy-provenance-failed","from":"android-device-control.local-enabled","to":"android-device-control.local-enabled","actor":"controller","event":"connect","outcome":"legacy-unverified","stay":"A later eligible endpoint still has to prove its identity.","expect":{"endpoint_status":"endpoint_unverified","device_operation_forwarded":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbLegacy.kt","android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/Provenance.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbLegacyTest.kt::failedProvenanceRefusesTheLegacyEndpoint","via":["test"],"logs":[],"noLog":"The loopback fixture denies endpoint proof even when the key is already authorized."} -->

#### Scenario: Prefer a usable paired Wireless debugging endpoint

- **WHEN** ordinary device control is enabled and the Controller is establishing a new connection with an existing Wireless debugging pairing and a usable endpoint
- **THEN** the Controller tries the paired Wireless debugging connection before a legacy authorization dialog can block it

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt) · [pairingAndOrder](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/ConnectPolicyTest.kt)

<!-- transition {"id":"android-device-control.prefer-wireless","from":"android-device-control.local-enabled","to":"android-device-control.paired","actor":"controller","event":"connect","outcome":"wireless-preferred","expect":{"paired_usable_tls_tried_first":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/ConnectPolicy.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/ConnectPolicyTest.kt::pairingAndOrder","via":["test"],"logs":[],"noLog":"The fixture verifies transport order for paired and unpaired endpoint combinations."} -->

#### Scenario: Choose the available local pairing interaction

- **WHEN** the operator explicitly selects Wireless debugging pairing on the device, after the ordinary enablement requirements are satisfied
- **THEN** the Controller offers in-app entry or the TV overlay when permitted. Pairing prepares the Wireless debugging transport

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControlActivity.kt) · [pairingAndOrder](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/ConnectPolicyTest.kt)

<!-- transition {"id":"android-device-control.pair-route","from":"android-device-control.local-enabled","to":"android-device-control.pairing","actor":"operator","event":"pair","outcome":"interactive","expect":{"overlay_requires_permission":true,"pairing_is_bridge_authorization":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControlActivity.kt","android:controller/deviceControl/DeviceControlActivity"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/PairingOverlay.kt","android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/ConnectPolicy.kt","android/controller/src/deviceControl/AndroidManifest.xml"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/ConnectPolicyTest.kt::pairingAndOrder","via":["test"],"logs":[],"noLog":"The rule fixture checks pairing routes and transport order."} -->

#### Scenario: Reject a peer that did not prove the pairing code

- **WHEN** the Controller and candidate use different authorized pairing secrets
- **THEN** the authenticated pairing envelope fails verification and the endpoint cannot become a trusted paired connection

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbBridge.kt) · [spake2WrongCodeDisagreesAndPeerInfoFails](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbWireTest.kt)

<!-- transition {"id":"android-device-control.pair-proof","from":"android-device-control.pairing","to":"android-device-control.pairing-refused","actor":"controller","event":"verify-pairing","outcome":"wrong-proof","end":true,"requires":["wrong-proof","verified"],"expect":{"verified_pairing":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbBridge.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/Spake2.kt","android/controller/src/main/cpp/spake2_jni.c"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbWireTest.kt::spake2WrongCodeDisagreesAndPeerInfoFails","via":["test"],"logs":[],"noLog":"The host cryptography fixture checks the pairing result without using a real device."} -->

#### Scenario: Wipe the pairing password buffer in the native wrapper

- **WHEN** the Kotlin Controller invokes the bundled JNI pairing operation with its transient password buffer
- **THEN** the native function clears that buffer after use and ends the context when it closes

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/Spake2.kt) · [spake2PasswordIsWiped](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbWireTest.kt)

<!-- transition {"id":"android-device-control.pair-wipe","from":"android-device-control.pairing","to":"android-device-control.pairing","actor":"controller","event":"exchange","outcome":"buffer-cleared","stay":"Finish pairing using only the verified result and close the context.","expect":{"caller_password_buffer_cleared":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/Spake2.kt"],"paths":["android/controller/src/main/cpp/spake2_jni.c"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbWireTest.kt::spake2PasswordIsWiped","via":["test"],"logs":[],"noLog":"The host JNI fixture reads the caller buffer after the native invocation."} -->

#### Scenario: Verify the pairing envelope for an eligible local endpoint

- **WHEN** the optional local debugging peer proves the selected pairing exchange successfully
- **THEN** the Controller can establish matching authenticated peer information through the pairing envelope

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbBridge.kt) · [spake2FullEnvelopeRoundTrip](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbWireTest.kt)

<!-- transition {"id":"android-device-control.pair-valid","from":"android-device-control.pairing","to":"android-device-control.paired","actor":"controller","event":"verify-pairing","outcome":"verified","expect":{"pairing_envelope_verified":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbBridge.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbWire.kt","android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/Spake2.kt","android/controller/src/main/cpp/spake2_jni.c"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/AdbWireTest.kt::spake2FullEnvelopeRoundTrip","via":["test"],"logs":[],"noLog":"The native/JVM host test exercises both sides of the bounded pairing exchange."} -->

#### Scenario: Verify the paired endpoint belongs to the intended device

- **WHEN** the Controller reaches a candidate connection using its Wireless debugging pairing
- **THEN** the Controller adopts the endpoint only after its local one-time provenance check verifies the expected Android shell identity

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/Provenance.kt) · [provenanceAcceptsOnlyShellUidWithPendingNonce](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/DeviceControlTest.kt)

<!-- transition {"id":"android-device-control.endpoint-provenance","from":"android-device-control.paired","to":"android-device-control.endpoint-ready","actor":"controller","event":"verify-endpoint","outcome":"local-proof","expect":{"expected_shell_identity_required":true,"one_time_proof_required":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/Provenance.kt","android:controller/deviceControl/ProvenanceProvider"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt","android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbBridge.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/DeviceControlTest.kt::provenanceAcceptsOnlyShellUidWithPendingNonce","via":["test"],"logs":[],"noLog":"The fixture checks the expected UID and nonce decision."} -->

#### Scenario: Do not select between multiple unproven device endpoints

- **WHEN** discovery returns several possible endpoints for this device and there is no verified selection
- **THEN** device control reports ambiguity and waits for an explicit permitted selection instead of connecting at random

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt) · [severalLocalCandidatesAreAmbiguous](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/DeviceControlTest.kt)

<!-- transition {"id":"android-device-control.endpoint-ambiguous","from":"android-device-control.paired","to":"android-device-control.paired","actor":"controller","event":"discover-endpoint","outcome":"ambiguous","stay":"An explicit selection can be checked for local provenance.","expect":{"automatic_endpoint_selected":false,"reported_state":"ambiguous"},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/Endpoints.kt","android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/ConnectPolicy.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/DeviceControlTest.kt::severalLocalCandidatesAreAmbiguous","via":["test"],"logs":[],"noLog":"The discovery fixture checks the candidate choice decision."} -->

#### Scenario: Keep pairing on a transient transport failure

- **WHEN** a previously paired connection times out or encounters an ordinary transport interruption
- **THEN** the Controller classifies the connection failure without treating it as proof that the pairing was revoked. A certificate refusal is separately classified

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/ConnectPolicy.kt) · [handshakeErrors](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/ConnectPolicyTest.kt)

<!-- transition {"id":"android-device-control.pairing-retained","from":"android-device-control.paired","to":"android-device-control.paired","actor":"controller","event":"connect","outcome":"classified","stay":"An eligible later attempt can reconnect without repeating pairing.","expect":{"transport_failure_revokes_pairing":false,"certificate_refusal_distinct":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/ConnectPolicy.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/ConnectPolicyTest.kt::handshakeErrors","via":["test"],"logs":[],"noLog":"The test classifies independent handshake failures."} -->

### Requirement: Constrain the local bridge and tear it down when authority ends

The Controller SHALL keep its launch-scoped bridge token private and enforce its local device-control policy. Ending the caller or revoking the eligible Worker context SHALL stop associated device streams.

#### Scenario: Validate the exact bridge token for this launch

- **WHEN** the local Worker-side relay sends an operation while device control is enabled for the unshared Worker and an authorized endpoint is verified
- **THEN** the Controller admits the operation only through the matching launch-scoped bridge token. Bridge setup alone does not enable device control

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/BridgeServer.kt) · [tokenIsRandomAndComparedExactly](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/DeviceControlTest.kt)

<!-- transition {"id":"android-device-control.bridge-token","from":"android-device-control.endpoint-ready","to":"android-device-control.bridge-ready","actor":"controller","event":"open-bridge","outcome":"token-verified","expect":{"different_token_accepted":false,"bridge_setup_enables_device_control":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/BridgeServer.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/BridgeProtocol.kt","android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerService.kt","android/app/src/main/kotlin/cc/nasz/minion/BridgeRelay.kt","android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/DeviceControlTest.kt::tokenIsRandomAndComparedExactly","via":["test"],"logs":[],"noLog":"The fixture checks token comparison. The enabled, unshared and connection checks are anchored in the Controller operation path."} -->

#### Scenario: Stop local device control when sharing is enabled

- **WHEN** the Worker becomes shared while it was using the optional local device-control bridge
- **THEN** device control is disabled and ongoing privilege is not preserved on the newly shared context

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt) · [TestShareChangeBehindTheGuardDisables](../../../internal/worker/agent/exec_adb_test.go)

<!-- transition {"id":"android-device-control.bridge-disabled-on-share","from":"android-device-control.bridge-ready","to":"android-device-control.bridge-closed","actor":"worker","event":"share-changed","outcome":"disabled","end":true,"expect":{"device_control_enabled_after_share":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/DeviceControl.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/BridgeRelay.kt","internal/worker/agent/exec_adb.go"],"test":"internal/worker/agent/exec_adb_test.go::TestShareChangeBehindTheGuardDisables","via":["test"],"logs":[],"noLog":"The Worker-side fixture checks the revocation after sharing changes."} -->

#### Scenario: Close the device stream when its Worker caller disconnects

- **WHEN** a Worker hangs up while a bridged device stream is open and silent
- **THEN** the Controller cancels the device stream promptly without waiting for it to emit content

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/BridgeServer.kt) · [workerHangupClosesASilentStreamAtOnce](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/DeviceControlTest.kt)

<!-- transition {"id":"android-device-control.bridge-worker-departed","from":"android-device-control.bridge-ready","to":"android-device-control.bridge-closed","actor":"controller","event":"cancel-bridge","outcome":"caller-gone","expect":{"device_stream_closed":true,"waits_for_output":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/BridgeServer.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbConnection.kt","android/app/src/main/kotlin/cc/nasz/minion/BridgeRelay.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/DeviceControlTest.kt::workerHangupClosesASilentStreamAtOnce","via":["test"],"logs":[],"noLog":"The stream fixture observes closure while no device output is arriving."} -->

#### Scenario: Preserve the device operation’s channels and exit result

- **WHEN** an authorized local device operation finishes over the supported bridge
- **THEN** the Controller returns the device operation’s exit code and keeps output channels distinct

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbConnection.kt) · [shellV2ReturnsRemoteExitCodeAndSeparatesStreams](../../../android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/DeviceControlTest.kt)

<!-- transition {"id":"android-device-control.bridge-result","from":"android-device-control.bridge-ready","to":"android-device-control.bridge-ready","actor":"controller","event":"read-operation","outcome":"returned","stay":"The current local bridge may admit another eligible operation.","expect":{"exit_code_preserved":true,"output_channels_distinct":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbConnection.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/AdbWire.kt","android/controller/src/main/kotlin/cc/nasz/minion/devicecontrol/BridgeServer.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/devicecontrol/DeviceControlTest.kt::shellV2ReturnsRemoteExitCodeAndSeparatesStreams","via":["test"],"logs":[],"noLog":"The transport fixture verifies framed output and the returned status."} -->
