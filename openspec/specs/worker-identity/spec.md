# Worker identity and Hub trust Specification

## Purpose

A native Worker keeps a private operating identity, a durable Hub pin and certificate memory, and a record of past identity retirement. Local state governs what may connect or be retired after interruption.

## Requirements

### Requirement: Load or establish one protected identity

The Worker SHALL persist one protected key on first use and preserve it on restart. A key, enrollment generation or Hub state that cannot be read safely SHALL block dependent operations.

#### Scenario: Key creation is stable across Worker process restarts

- **WHEN** a Worker state directory receives its first identity request
- **THEN** the Worker saves one private key and reopening the directory returns the same public identity.

[Source](../../../internal/worker/agent/enrollment.go) · [TestWorkerKeyIsCreatedOnceAndPersisted](../../../internal/worker/agent/enrollment_test.go)

<!-- transition {"id":"worker-identity.create-key","from":"worker.ready","to":"worker-identity.keyed","actor":"worker","event":"load-or-create-key","outcome":"created","entry":true,"expect":{"sameKeyOnReopen":true,"unixMode":"0600"},"source":["code:internal/worker/agent/enrollment.go"],"paths":["internal/identity/keys.go"],"test":"internal/worker/agent/enrollment_test.go::TestWorkerKeyIsCreatedOnceAndPersisted","via":["test"],"logs":[],"noLog":"Local key creation does not send an enrollment operation to the Hub."} -->

#### Scenario: Permissive existing key is refused

- **WHEN** a Worker tries to load an existing key with group or other read permission
- **THEN** key load and load-or-create both fail, preserving the original file.

[Source](../../../internal/worker/agent/enrollment.go) · [TestWorkerKeyFileThatOthersCanReadIsRefused](../../../internal/worker/agent/enrollment_test.go)

<!-- transition {"id":"worker-identity.unsafe-key","from":"worker.ready","to":"worker-identity.key-refused","actor":"worker","event":"load-or-create-key","outcome":"unsafe","end":true,"requires":["created","unsafe"],"expect":{"loaded":false,"replacementCreated":false},"source":["code:internal/worker/agent/enrollment.go"],"paths":["internal/identity/perm_unix.go"],"test":"internal/worker/agent/enrollment_test.go::TestWorkerKeyFileThatOthersCanReadIsRefused","via":["test"],"logs":[],"noLog":"The private-file read fails before any enrollment action."} -->

#### Scenario: Competing processes use one enrollment key

- **WHEN** two native Worker processes attempt first enrollment for the same state directory
- **THEN** the enrollment lock serializes them and preserves one Worker identity.

[Source](../../../internal/worker/agent/enroll_lock.go) · [TestConcurrentProcessesEnrollOneWorkerIdentity](../../../internal/worker/agent/enroll_invite_process_test.go)

<!-- transition {"id":"worker-identity.concurrent-key","from":"worker-identity.keyed","to":"worker-identity.keyed","actor":"worker","event":"competing-enrollment","outcome":"one-key","stay":"Each subsequent operation observes the same stored identity.","expect":{"distinctWorkerKeys":1},"source":["code:internal/worker/agent/enroll_lock.go"],"paths":["internal/worker/agent/enroll_invite.go"],"test":"internal/worker/agent/enroll_invite_process_test.go::TestConcurrentProcessesEnrollOneWorkerIdentity","via":["test"],"logs":[],"noLog":"The losing enrollment attempt performs no independent Worker registration."} -->

#### Scenario: Corrupt persisted enrollment generation is an error

- **WHEN** the connector reads an unreadable or corrupt generation value for the state directory
- **THEN** the read fails before the Worker uses it to authorize a write to enrollment state.

[Source](../../../internal/worker/agent/enrollment_epoch.go) · [TestCorruptGenerationFileIsAnErrorNotAReset](../../../internal/worker/agent/pair_security_test.go)

<!-- transition {"id":"worker-identity.epoch-corrupt","from":"worker-identity.keyed","to":"worker-identity.generation-refused","actor":"worker","event":"read-enrollment-generation","outcome":"corrupt","end":true,"expect":{"generationReset":false,"readSucceeded":false},"source":["code:internal/worker/agent/enrollment_epoch.go"],"paths":["internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/pair_security_test.go::TestCorruptGenerationFileIsAnErrorNotAReset","via":["test"],"logs":[],"noLog":"Reading a corrupt generation file commits no enrollment mutation."} -->

### Requirement: Persist explicit Hub trust and reject superseded certificate state

The Worker SHALL bind automatic connections to the paired root and its authenticated lineage. A stored mismatch SHALL suspend connection attempts. Explicit verification with the full matching pin may clear that quarantine, while forgetting an enrolled pin SHALL also prevent unattended re-enrollment to it.

#### Scenario: Verification of an unrelated fingerprint quarantines the Worker

- **WHEN** the operator supplies a full fingerprint different from the paired root
- **THEN** the Worker records a mismatch and the connector has no authority to dial while that state is present.

[Source](../../../internal/worker/agent/hubexpect.go) · [TestConnectorStaysIdleOnAStoredMismatch](../../../internal/worker/agent/hubexpect_test.go)

<!-- transition {"id":"worker-identity.mismatch","from":"worker-identity.keyed","to":"worker-identity.quarantined","actor":"operator","event":"verify-hub","outcome":"mismatch","expect":{"quarantined":true,"connectionAttempts":0},"source":["code:internal/worker/agent/hubexpect.go","setting:hub_fingerprint"],"paths":["internal/worker/agent/enrollment.go","internal/worker/agent/connector.go"],"test":"internal/worker/agent/hubexpect_test.go::TestConnectorStaysIdleOnAStoredMismatch","via":["test"],"logs":[],"noLog":"Quarantine remains local and does not send requests to the Hub."} -->

#### Scenario: Fingerprint words alone cannot clear quarantine

- **WHEN** the operator enters matching verification words after an explicit mismatch
- **THEN** the result requires the full fingerprint and the stored mismatch remains.

[Source](../../../internal/worker/agent/hubexpect.go) · [TestVerifyHubAndForget](../../../internal/worker/agent/hubexpect_test.go)

<!-- transition {"id":"worker-identity.quarantine-words","from":"worker-identity.quarantined","to":"worker-identity.quarantined","actor":"operator","event":"verify-hub","outcome":"needs-full","stay":"The operator can verify the full matching fingerprint.","expect":{"outcome":"need_full","quarantined":true},"source":["code:internal/worker/agent/hubexpect.go","migration:worker/0010_hub_check"],"paths":["internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/hubexpect_test.go::TestVerifyHubAndForget","via":["test"],"logs":[],"noLog":"Partial verification never leaves the stored quarantine."} -->

#### Scenario: Full matching pin clears quarantine

- **WHEN** the operator enters the complete paired root fingerprint from a trusted source
- **THEN** the Worker records a matching check and connection attempts can resume.

[Source](../../../internal/worker/agent/hubexpect.go) · [TestVerifyHubAndForget](../../../internal/worker/agent/hubexpect_test.go)

<!-- transition {"id":"worker-identity.quarantine-full","from":"worker-identity.quarantined","to":"worker-identity.keyed","actor":"operator","event":"verify-hub","outcome":"matched","requires":["needs-full","matched"],"expect":{"outcome":"match","quarantined":false},"source":["code:internal/worker/agent/hubexpect.go"],"paths":["internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/hubexpect_test.go::TestVerifyHubAndForget","via":["test"],"logs":[],"noLog":"The verification writes local Hub evidence without a remote identity change."} -->

#### Scenario: An authenticated lineage fingerprint remains a valid expectation

- **WHEN** the configured expected root matches a recorded root in the verified rotation history
- **THEN** verification accepts the lineage and retains the current pin and rotation history.

[Source](../../../internal/worker/agent/hubexpect.go) · [TestCheckEnrolledHubAcceptsAKeyOfTheVerifiedLineage](../../../internal/worker/agent/hubexpect_test.go)

<!-- transition {"id":"worker-identity.lineage","from":"worker-identity.keyed","to":"worker-identity.keyed","actor":"operator","event":"verify-lineage","outcome":"matched","stay":"The current paired identity remains available.","expect":{"lineageAccepted":true,"currentPinRetained":true},"source":["code:internal/worker/agent/hubexpect.go","migration:hub/0027_worker_hub_check","migration:worker/0011_hub_check_lineage"],"paths":["internal/identity/chain.go"],"test":"internal/worker/agent/hubexpect_test.go::TestCheckEnrolledHubAcceptsAKeyOfTheVerifiedLineage","via":["test"],"logs":[],"noLog":"The check uses stored verified ancestry and sends no new pairing request."} -->

#### Scenario: Forgetting a matching root persists a local suppression entry

- **WHEN** the operator forgets the current paired root by its full fingerprint
- **THEN** the enrollment is removed and the forgotten root is remembered across subsequent attempts.

[Source](../../../internal/worker/agent/hubexpect.go) · [TestVerifyHubAndForget](../../../internal/worker/agent/hubexpect_test.go)

<!-- transition {"id":"worker-identity.forget","from":"worker-identity.keyed","to":"worker-identity.forgotten","actor":"operator","event":"forget-hub","outcome":"forgotten","expect":{"paired":false,"forgottenRoots":1},"source":["code:internal/worker/agent/hubexpect.go"],"paths":["internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/hubexpect_test.go::TestVerifyHubAndForget","via":["test"],"logs":[],"noLog":"The probe checks local forget state without issuing remote retirement."} -->

#### Scenario: Failed repair preserves explicit forget

- **WHEN** the operator tries an enrollment after forgetting the prior root and the repair attempt fails
- **THEN** the forgotten root remains remembered.

[Source](../../../internal/worker/agent/hubexpect.go) · [TestForgetRecordSurvivesAFailedRepair](../../../internal/worker/agent/hubexpect_test.go)

<!-- transition {"id":"worker-identity.failed-repair","from":"worker-identity.forgotten","to":"worker-identity.forgotten","actor":"operator","event":"repair-enrollment","outcome":"failed","stay":"A successful explicit enrollment can change the remembered state.","expect":{"forgottenRootStillPresent":true},"source":["code:internal/worker/agent/hubexpect.go"],"paths":["internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/hubexpect_test.go::TestForgetRecordSurvivesAFailedRepair","via":["test"],"logs":[],"noLog":"Failure leaves the successful-enrollment cleanup inactive."} -->

#### Scenario: Explicit successful enrollment clears forget suppression

- **WHEN** an operator completes a successful explicit enrollment after forgetting the previous Hub
- **THEN** the corresponding forget record is cleared.

[Source](../../../internal/worker/agent/hubexpect.go) · [TestForgetIsRecordedUntilAnExplicitEnrollment](../../../internal/worker/agent/hubexpect_test.go)

<!-- transition {"id":"worker-identity.successful-repair","from":"worker-identity.forgotten","to":"worker-identity.keyed","actor":"operator","event":"repair-enrollment","outcome":"completed","requires":["failed","completed"],"expect":{"forgottenRootStillPresent":false},"source":["code:internal/worker/agent/hubexpect.go"],"paths":["internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/hubexpect_test.go::TestForgetIsRecordedUntilAnExplicitEnrollment","via":["test"],"logs":[],"noLog":"Clearance belongs to the completed enrollment's local commit."} -->

#### Scenario: Authenticated newer certificate becomes durable before operations

- **WHEN** an authenticated Hub supplies an acceptable higher serial for the current root
- **THEN** the Worker commits the new serial and fingerprint together before serving the connection.

[Source](../../../internal/worker/agent/connector.go) · [TestConnectCommitsPinRatchetAtomicallyBeforeServing](../../../internal/worker/agent/ratchet_connector_test.go)

<!-- transition {"id":"worker-identity.ratchet","from":"worker-identity.keyed","to":"worker-identity.keyed","actor":"worker","event":"adopt-certificate","outcome":"advanced","stay":"The next connection must verify against the new durable state.","expect":{"ratchetStoredBeforeServing":true},"source":["code:internal/worker/agent/connector.go","migration:worker/0009_cert_ratchet"],"paths":["internal/worker/agent/enrollment.go","internal/worker/store/enrollment.go"],"test":"internal/worker/agent/ratchet_connector_test.go::TestConnectCommitsPinRatchetAtomicallyBeforeServing","via":["test"],"logs":[],"noLog":"This acceptance probe observes the private enrollment transaction before serving."} -->

#### Scenario: Lower serial or conflicting equal serial is refused

- **WHEN** the paired Hub presents a lower serial or a different certificate at the current serial
- **THEN** the Worker refuses that certificate and retains its earlier pin and serial memory.

[Source](../../../internal/worker/agent/connector.go) · [TestRollbackAndEqualSerialWithOtherBytesAreRefusedWithTheOperatorCommand](../../../internal/worker/agent/ratchet_connector_test.go)

<!-- transition {"id":"worker-identity.rollback","from":"worker-identity.keyed","to":"worker-identity.keyed","actor":"worker","event":"adopt-certificate","outcome":"rollback-refused","stay":"The Worker can accept a subsequent certificate that satisfies its remembered lineage.","requires":["advanced","rollback-refused","root-transition"],"expect":{"accepted":false,"ratchetChanged":false},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/transport/cert.go","internal/worker/store/enrollment.go"],"test":"internal/worker/agent/ratchet_connector_test.go::TestRollbackAndEqualSerialWithOtherBytesAreRefusedWithTheOperatorCommand","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Authenticated root transition resets the serial comparison scope

- **WHEN** the Worker verifies a valid transition chain from its pin to a new Hub root
- **THEN** it uses the new root's certificate serial scope and retains verified ancestry.

[Source](../../../internal/worker/agent/connector.go) · [TestARootTransitionResetsTheSerialScope](../../../internal/worker/agent/ratchet_connector_test.go)

<!-- transition {"id":"worker-identity.root-transition","from":"worker-identity.keyed","to":"worker-identity.keyed","actor":"worker","event":"adopt-certificate","outcome":"root-transition","stay":"Later connections are judged against the new root.","expect":{"rootChanged":true,"newRootSerialAccepted":true},"source":["code:internal/worker/agent/connector.go","migration:hub/0011_key_transitions"],"paths":["internal/transport/cert.go","internal/identity/chain.go"],"test":"internal/worker/agent/ratchet_connector_test.go::TestARootTransitionResetsTheSerialScope","via":["test"],"logs":[],"noLog":"The acceptance probe observes private pin and certificate memory."} -->
