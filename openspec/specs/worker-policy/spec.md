# Worker connection and share policy Specification

## Purpose

The native Worker independently enforces the negotiated policy model, current Hub and local restrictions, and origin and sharing rules at its own operation boundary.

## Requirements

### Requirement: Apply only maps authenticated on the current enforcing connection

A Worker in access-map enforcement SHALL wait for a current signed map before accepting ordinary requests. It SHALL validate the connection key, certificate serial, receiver and map content before deciding with the map. A changed map SHALL be acknowledged only when required recording succeeds.

#### Scenario: Map-managed connection refuses work before its first map

- **WHEN** a map-enforced Worker receives an ordinary operation before the first authenticated map is installed
- **THEN** it returns not_ready and the executor receives no operation.

[Source](../../../internal/worker/agent/policymap.go) · [TestWorkerMapNotReadyThenApplied](../../../internal/worker/agent/policymap_test.go)

<!-- transition {"id":"worker-policy.enforcement-wait","from":"worker.connected","to":"worker-policy.map-wait","actor":"worker","event":"receive-operation","outcome":"not-ready","expect":{"code":"not_ready","executorRequests":0},"source":["code:internal/worker/agent/policymap.go"],"paths":["internal/worker/agent/opserver.go"],"test":"internal/worker/agent/policymap_test.go::TestWorkerMapNotReadyThenApplied","via":["test"],"logs":[],"noLog":"The operation is refused ahead of execution."} -->

#### Scenario: Valid map is applied, recorded and acknowledged in that order

- **WHEN** the Worker receives map serial 5 signed by the current connection's operational key for the same Worker
- **THEN** it installs that map, records its signature evidence and acknowledges serial 5. Newly authorized work can reach the executor.

[Source](../../../internal/worker/agent/policymap.go) · [TestWorkerMapNotReadyThenApplied](../../../internal/worker/agent/policymap_test.go)

<!-- transition {"id":"worker-policy.map-accepted","from":"worker-policy.map-wait","to":"worker-policy.map-active","actor":"worker","event":"receive-policy-map","outcome":"applied","requires":["applied","refused"],"expect":{"ackSerial":5,"policyRows":1,"policyRowSignatureVerifies":true,"subsequentOpAllowed":true},"source":["code:internal/worker/agent/policymap.go","feature:policy.map","frame:policy.map","migration:hub/0051_policy_revision"],"paths":["internal/policymap/sign.go","internal/worker/store/policy_log.go"],"test":"internal/worker/agent/policymap_test.go::TestWorkerMapNotReadyThenApplied","via":["test"],"logs":["applied@worker-policy-log"]} -->

#### Scenario: Invalid map clears applicability and ends that connection

- **WHEN** the enforcing Worker receives a map with invalid proof or a different receiver binding
- **THEN** it refuses the map and closes that connection.

[Source](../../../internal/worker/agent/policymap.go) · [TestWorkerMapRefused](../../../internal/worker/agent/policymap_test.go)

<!-- transition {"id":"worker-policy.map-untrusted","from":"worker-policy.map-wait","to":"worker.ready","actor":"worker","event":"receive-policy-map","outcome":"refused","expect":{"acknowledged":false,"connectionClosed":true},"source":["code:internal/worker/agent/policymap.go"],"paths":["internal/policymap/sign.go"],"test":"internal/worker/agent/policymap_test.go::TestWorkerMapRefused","via":["test"],"logs":["refused@worker-policy-log"]} -->

#### Scenario: Older map is ignored and the acknowledgment names the held serial

- **WHEN** the active Worker receives a signed map with a lower serial than the one it already holds
- **THEN** it retains the active map and acknowledges the held serial.

[Source](../../../internal/worker/agent/policymap.go) · [TestWorkerMapSerials](../../../internal/worker/agent/policymap_test.go)

<!-- transition {"id":"worker-policy.old-map","from":"worker-policy.map-active","to":"worker-policy.map-active","actor":"worker","event":"update-policy-map","outcome":"older-ignored","stay":"Further operations are decided by the current higher serial.","expect":{"olderMapActivated":false,"ackUsesHeldSerial":true},"source":["code:internal/worker/agent/policymap.go"],"paths":["internal/proto/policy.go"],"test":"internal/worker/agent/policymap_test.go::TestWorkerMapSerials","via":["test"],"logs":[],"noLog":"Ignoring the lower serial does not append another applied-map row."} -->

#### Scenario: A policy-log failure prevents acknowledgment while keeping withdrawal

- **WHEN** the Worker applies a withdrawing map and cannot write its required policy-log row
- **THEN** the map's restrictive decisions take effect, pending writes are refused, the map is not acknowledged and the link ends.

[Source](../../../internal/worker/agent/policymap.go) · [TestWorkerMapLogFailureKeepsTheWithdrawal](../../../internal/worker/agent/policymap_test.go)

<!-- transition {"id":"worker-policy.map-log-interrupted","from":"worker-policy.map-active","to":"worker.ready","actor":"worker","event":"update-policy-map","outcome":"write-failed","requires":["older-ignored","write-failed","replaced"],"expect":{"acknowledged":false,"targetWrites":0,"withdrawalApplied":true},"source":["code:internal/worker/agent/policymap.go","migration:worker/0017_policy_log"],"paths":["internal/worker/agent/opserver.go","internal/worker/store/policy_log.go"],"test":"internal/worker/agent/policymap_test.go::TestWorkerMapLogFailureKeepsTheWithdrawal","via":["test"],"logs":[],"noLog":"The rejected policy-log write creates no applied-map row."} -->

#### Scenario: New map replaces previously live key scope

- **WHEN** the current Hub publishes a valid higher-serial map which removes a formerly allowed key
- **THEN** the Worker applies the new map and refuses operations presenting the removed key.

[Source](../../../internal/worker/agent/policymap.go) · [TestWorkerMapRevokedKeyReplacesALiveMap](../../../internal/worker/agent/policymap_test.go)

<!-- transition {"id":"worker-policy.map-key-withdrawal","from":"worker-policy.map-active","to":"worker-policy.map-active","actor":"worker","event":"update-policy-map","outcome":"replaced","stay":"The new map governs subsequent admissions.","expect":{"revokedKeyAllowed":false},"source":["code:internal/worker/agent/policymap.go"],"paths":["internal/policymap/evaluate.go"],"test":"internal/worker/agent/policymap_test.go::TestWorkerMapRevokedKeyReplacesALiveMap","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Replacement link waits for its own map

- **WHEN** the Worker reconnects after serving with a current map on an earlier link
- **THEN** ordinary work on the replacement returns not_ready until its own map arrives.

[Source](../../../internal/worker/agent/connector.go) · [TestWorkerMapDroppedOnReconnect](../../../internal/worker/agent/policymap_test.go)

<!-- transition {"id":"worker-policy.map-reconnect","from":"worker-policy.map-active","to":"worker-policy.map-wait","actor":"worker","event":"replace-connection","outcome":"wait-for-map","expect":{"oldMapUsedOnReplacement":false,"code":"not_ready"},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/worker/agent/policymap.go"],"test":"internal/worker/agent/policymap_test.go::TestWorkerMapDroppedOnReconnect","via":["test"],"logs":[],"noLog":"Resetting connection-local state does not create an applied policy-log row."} -->

#### Scenario: Unknown enforcement closes the connection before applying welcome

- **WHEN** a Hub asks the Worker for an enforcement mode the Worker does not support
- **THEN** the connector closes without falling back to ordinary work under another model.

[Source](../../../internal/worker/agent/connector.go) · [TestWorkerMapUnknownEnforcement](../../../internal/worker/agent/policymap_test.go)

<!-- transition {"id":"worker-policy.unknown-enforcement","from":"worker.connected","to":"worker.ready","actor":"worker","event":"receive-enforcement","outcome":"unsupported","expect":{"welcomeApplied":false,"operationsAllowed":false},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/proto/policy.go"],"test":"internal/worker/agent/policymap_test.go::TestWorkerMapUnknownEnforcement","via":["test"],"logs":[],"noLog":"The unsupported welcome exits before a policy map can be recorded."} -->

### Requirement: Decide signed caller authority and local restrictions at final use

The Worker SHALL validate the authenticated Hub origin and applicable signed caller proof, reject replay outside allowed deduplication semantics, and hold grant-backed operations to current receiver constraints. Local preview and sharing restrictions SHALL remain in force when connection policy changes.

#### Scenario: Valid signed caller can reach the authorized executor

- **WHEN** a current access map authorizes the caller and the signed operation matches its bound proof
- **THEN** the Worker validates caller authorization under that map and accepts the allowed operation.

[Source](../../../internal/worker/agent/call_verify.go) · [TestCallVerifySignedCall](../../../internal/worker/agent/call_verify_test.go)

<!-- transition {"id":"worker-policy.valid-caller","from":"worker-policy.map-active","to":"worker-policy.map-active","actor":"worker","event":"validate-caller-proof","outcome":"accepted","stay":"Subsequent calls require their own valid proof and current authority.","expect":{"signedCallAccepted":true},"source":["code:internal/worker/agent/call_verify.go"],"paths":["internal/proto/caller.go","internal/policymap/evaluate.go"],"test":"internal/worker/agent/call_verify_test.go::TestCallVerifySignedCall","via":["test"],"logs":[],"noLog":"The verifier test finishes at the admission decision."} -->

#### Scenario: Replay guard refuses a repeated signed request

- **WHEN** a previously consumed signed request is presented again to the Worker
- **THEN** the proof replay is refused before a fresh execution.

[Source](../../../internal/worker/agent/call_verify.go) · [TestCallVerifyReplay](../../../internal/worker/agent/call_verify_test.go)

<!-- transition {"id":"worker-policy.caller-replay","from":"worker-policy.map-active","to":"worker-policy.map-active","actor":"worker","event":"validate-caller-proof","outcome":"replay","stay":"A new eligible signed request can be considered.","requires":["accepted","replay"],"expect":{"replayAccepted":false},"source":["code:internal/worker/agent/call_verify.go"],"paths":["internal/proto/caller.go"],"test":"internal/worker/agent/call_verify_test.go::TestCallVerifyReplay","via":["test"],"logs":[],"noLog":"A declined replay performs no new executor operation."} -->

#### Scenario: Hub operation without valid origin is refused

- **WHEN** the Worker receives a Hub operation whose origin is missing or does not validate
- **THEN** it refuses the operation before execution.

[Source](../../../internal/worker/agent/opserver.go) · [TestEveryHubOpNeedsAValidOrigin](../../../internal/worker/agent/opserver_origin_test.go)

<!-- transition {"id":"worker-policy.origin-required","from":"worker.connected","to":"worker.connected","actor":"worker","event":"validate-origin","outcome":"refused","stay":"Properly attributed authorized requests may still use the link.","expect":{"executorReached":false},"source":["code:internal/worker/agent/opserver.go","desktop:opserver","worker:opserver"],"paths":["internal/proto/origin.go"],"test":"internal/worker/agent/opserver_origin_test.go::TestEveryHubOpNeedsAValidOrigin","via":["test"],"logs":[],"noLog":"Origin validation stops the request before the operation audit."} -->

#### Scenario: A Worker grant remains subject to preview and share restrictions

- **WHEN** an operation has an applicable Hub grant while the local Worker has preview-only or excludes the target session
- **THEN** the Worker refuses the prohibited operation.

[Source](../../../internal/worker/agent/policy.go) · [TestGrantOriginDoesNotLiftPreviewOnlyOrTheShareSelection](../../../internal/worker/agent/opserver_origin_test.go)

<!-- transition {"id":"worker-policy.grant-limits","from":"worker.connected","to":"worker.connected","actor":"worker","event":"use-granted-origin","outcome":"locally-refused","stay":"The grant continues to apply to its eligible actions.","expect":{"previewBypassed":false,"shareSelectionBypassed":false},"source":["code:internal/worker/agent/policy.go"],"paths":["internal/worker/agent/opserver.go"],"test":"internal/worker/agent/opserver_origin_test.go::TestGrantOriginDoesNotLiftPreviewOnlyOrTheShareSelection","via":["test"],"logs":[],"noLog":"The protected operation never reaches the host terminal."} -->

#### Scenario: Hub settings persist a current file restriction

- **WHEN** a current Hub connection publishes a supported file policy
- **THEN** the Worker saves the current rule and reads it back after reopening its policy file.

[Source](../../../internal/worker/agent/hub_policy_file.go) · [TestHubPolicyFileKeepsTheHubFileRule](../../../internal/worker/agent/hub_policy_file_test.go)

<!-- transition {"id":"worker-policy.additional-hub-policy","from":"worker.connected","to":"worker.connected","actor":"worker","event":"apply-hub-policy","outcome":"stored","stay":"The Worker uses the durable rule on later requests.","expect":{"hubFileRuleRecovered":true},"source":["code:internal/worker/agent/hub_policy_file.go","feature:hub.policy.v1","frame:hub.policy"],"paths":["internal/proto/hubpolicy.go"],"test":"internal/worker/agent/hub_policy_file_test.go::TestHubPolicyFileKeepsTheHubFileRule","via":["test"],"logs":[],"noLog":"The file round-trip test probes local persistence only."} -->

### Requirement: Keep the current local share selection authoritative

The Worker SHALL atomically persist changes to its share selection, where honored. A local share lock SHALL deny remote changes. It SHALL include a revision on authoritative changes, protect a probe barrier from obsolete writes and recheck in-flight reads at delivery.

#### Scenario: Accepted share change commits one durable rule

- **WHEN** an authorized Hub operation changes sharing under a Worker whose local policy permits it
- **THEN** the new selection survives a reopened store and its result exposes only the intended share facts.

[Source](../../../internal/worker/agent/exec_share.go) · [TestShareSetAppliesAtomicallyAndDurably](../../../internal/worker/agent/exec_share_test.go)

<!-- transition {"id":"worker-policy.share-applied","from":"worker.connected","to":"worker-policy.share-current","actor":"worker","event":"change-share-selection","outcome":"stored","expect":{"shareSelectionPersisted":true},"source":["code:internal/worker/agent/exec_share.go","migration:worker/0007_share_revision"],"paths":["internal/worker/store/share.go"],"test":"internal/worker/agent/exec_share_test.go::TestShareSetAppliesAtomicallyAndDurably","via":["test"],"logs":[],"noLog":"The fixture reads the local saved share rule and checks session access. Hub audit delivery is unmeasured."} -->

#### Scenario: Local share lock prevents the Hub changing selection

- **WHEN** the Hub asks for a share edit while local share lock or preview-only disallows it
- **THEN** the Worker refuses and preserves the current selection.

[Source](../../../internal/worker/agent/exec_share.go) · [TestShareSetRefusedByTheLocalLockAndByPreviewOnly](../../../internal/worker/agent/exec_share_test.go)

<!-- transition {"id":"worker-policy.share-lock","from":"worker.connected","to":"worker.connected","actor":"worker","event":"change-share-selection","outcome":"refused","stay":"An operator may adjust the local policy governing this Worker.","requires":["stored","refused"],"expect":{"shareSelectionChanged":false},"source":["code:internal/worker/agent/exec_share.go"],"paths":["internal/worker/agent/policy.go"],"test":"internal/worker/agent/exec_share_test.go::TestShareSetRefusedByTheLocalLockAndByPreviewOnly","via":["test"],"logs":[],"noLog":"The refused request cannot commit a share mutation."} -->

#### Scenario: An older share mutation cannot change a proven rule

- **WHEN** a numbered share update arrives at or below the barrier raised by a Hub probe
- **THEN** the Worker refuses it and keeps the current rule.

[Source](../../../internal/worker/agent/exec_share.go) · [TestAShareSetAtOrBelowTheBarrierIsRefusedAndChangesNothing](../../../internal/worker/agent/exec_share_barrier_test.go)

<!-- transition {"id":"worker-policy.share-barrier","from":"worker-policy.share-current","to":"worker-policy.share-current","actor":"worker","event":"process-share-update","outcome":"superseded","stay":"An update above the barrier can be considered.","expect":{"ruleChanged":false},"source":["code:internal/worker/agent/exec_share.go"],"paths":["internal/worker/agent/opserver.go"],"test":"internal/worker/agent/exec_share_barrier_test.go::TestAShareSetAtOrBelowTheBarrierIsRefusedAndChangesNothing","via":["test"],"logs":[],"noLog":"The stale share update leaves no committed local rule change."} -->

#### Scenario: A revoked share stops a previously started read delivering content

- **WHEN** a read started while the session was shared and pauses as the Worker applies an unshare rule
- **THEN** the read fails its final decision and emits no session content.

[Source](../../../internal/worker/agent/exec_share.go) · [TestReadStartedBeforeShareSetNeverDeliversContentAfterIt](../../../internal/worker/agent/share_privacy_test.go)

<!-- transition {"id":"worker-policy.share-read-race","from":"worker-policy.share-current","to":"worker-policy.share-current","actor":"worker","event":"finish-session-read","outcome":"withheld","stay":"A later read must use the current sharing revision.","expect":{"contentDelivered":false},"source":["code:internal/worker/agent/exec_share.go"],"paths":["internal/worker/agent/opserver.go","internal/worker/agent/policy.go"],"test":"internal/worker/agent/share_privacy_test.go::TestReadStartedBeforeShareSetNeverDeliversContentAfterIt","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Event snapshot carries current share rule

- **WHEN** the Worker opens its event feed after local selection is configured
- **THEN** its snapshot carries the authoritative rule and revision for the Hub's visibility checks.

[Source](../../../internal/worker/agent/events.go) · [TestTheEventStreamDeclaresTheShareRule](../../../internal/worker/agent/share_privacy_test.go)

<!-- transition {"id":"worker-policy.share-announce","from":"worker-policy.share-current","to":"worker.connected","actor":"worker","event":"announce-share-state","outcome":"published","expect":{"snapshotShareRulePresent":true},"source":["code:internal/worker/agent/events.go"],"paths":["internal/worker/store/share.go"],"test":"internal/worker/agent/share_privacy_test.go::TestTheEventStreamDeclaresTheShareRule","via":["test"],"logs":[],"noLog":"Advertising the existing rule issues no second share mutation."} -->
