# Worker Prepared Terminal Specification

## Purpose

An eligible Linux tmux Worker offers a scoped local lane for one prepared Claude terminal. The lane verifies the calling process and ties the operation to the current authenticated Hub link and grant lease.

## Requirements

### Requirement: Bind a prepared terminal to the actual local process and current link

The Worker SHALL identify the local peer with kernel-backed process identity and verify that it is the attached terminal’s current harness or an explicitly authorized descendant for a supported operation. A lease SHALL bind its terminal incarnation, generation and authorized Hub link and SHALL become unusable when any required binding is lost.

#### Scenario: Identify the prepared caller by the actual local socket peer

- **WHEN** an eligible prepared terminal requests a scoped local entry
- **THEN** the Worker accepts the process attached to the socket and rejects a different process claiming that terminal

[Source](../../../internal/worker/agent/master_linux.go) · [TestMasterBrokerUsesTheSocketProcess](../../../internal/worker/agent/master_linux_test.go)

<!-- transition {"id":"worker-prepared-terminal.attach","from":"worker.connected","to":"worker-prepared-terminal.prepared-terminal","actor":"worker-harness","event":"prepare-terminal","outcome":"verified","expect":{"actualSocketPeerUsed":true,"foreignClaimAccepted":false},"source":["code:internal/worker/agent/master_linux.go","frame:master.open","worker:master"],"paths":["internal/worker/agent/master_peer_linux.go"],"test":"internal/worker/agent/master_linux_test.go::TestMasterBrokerUsesTheSocketProcess","via":["test"],"logs":[],"noLog":"The local broker verifies a peer and creates no terminal write."} -->

#### Scenario: Acknowledge the active Hub lease

- **WHEN** the current authenticated link supplies a valid lease for the attached terminal
- **THEN** the Worker recognizes the lease generation and makes the scoped lane available for that attachment

[Source](../../../internal/worker/agent/master_linux.go) · [TestMasterLeaseAcknowledgementAndRetirement](../../../internal/worker/agent/master_linux_test.go)

<!-- transition {"id":"worker-prepared-terminal.lease","from":"worker-prepared-terminal.prepared-terminal","to":"worker-prepared-terminal.scoped-lease","actor":"worker","event":"process-lease","outcome":"accepted","expect":{"leaseAcknowledged":true,"generationMatched":true},"source":["code:internal/worker/agent/master_linux.go","feature:master.session.v1","frame:master.state","migration:hub/0029_bound_master"],"paths":["internal/worker/agent/master_wire_linux.go"],"test":"internal/worker/agent/master_linux_test.go::TestMasterLeaseAcknowledgementAndRetirement","via":["test"],"logs":[],"noLog":"Acknowledging the lease does not submit a session operation."} -->

#### Scenario: Retire the lane when the leased attachment loses its binding

- **WHEN** the active lease is retired for that terminal or the link that supplied it ends
- **THEN** the Worker stops admitting calls under the retired generation

[Source](../../../internal/worker/agent/master_linux.go) · [TestMasterLeaseAcknowledgementAndRetirement](../../../internal/worker/agent/master_linux_test.go)

<!-- transition {"id":"worker-prepared-terminal.lease-revoked","from":"worker-prepared-terminal.scoped-lease","to":"worker-prepared-terminal.prepared-terminal","actor":"worker","event":"retire-lease","outcome":"withdrawn","expect":{"retiredLeaseUsable":false},"source":["code:internal/worker/agent/master_linux.go","frame:master.report"],"paths":["internal/worker/agent/master_wire_linux.go"],"test":"internal/worker/agent/master_linux_test.go::TestMasterLeaseAcknowledgementAndRetirement","via":["test"],"logs":[],"noLog":"Retirement withdraws local admission before another terminal call can run."} -->

### Requirement: Use the dedicated lane for the allowed scoped operations

The Worker SHALL require a current lease, a matching generation and a still-shared source terminal at dispatch. Prompt sends SHALL use the supported complete operation contract. Files and app calls SHALL require the appropriate authenticated lineage, required features and an active lease.

#### Scenario: Validate the complete typed scoped write

- **WHEN** the attached process asks to send a supported ordinary prompt on its scope
- **THEN** the Worker admits the complete prompt and refuses unsupported or incomplete write forms

[Source](../../../internal/worker/agent/master_linux.go) · [TestScopedMasterLocalWriteRequiresACompleteOrdinaryPrompt](../../../internal/worker/agent/master_linux_test.go)

<!-- transition {"id":"worker-prepared-terminal.complete-prompt","from":"worker-prepared-terminal.scoped-lease","to":"worker-prepared-terminal.scoped-lease","actor":"worker-harness","event":"scoped-prompt","outcome":"validated","stay":"Use the explicit, scoped prompt operation for further calls.","expect":{"completePromptAccepted":true,"incompleteAccepted":false},"source":["code:internal/worker/agent/master_linux.go"],"paths":["internal/worker/agent/master_wire_linux.go"],"test":"internal/worker/agent/master_linux_test.go::TestScopedMasterLocalWriteRequiresACompleteOrdinaryPrompt","via":["test"],"logs":[],"noLog":"The validation probe does not mutate a destination terminal."} -->

#### Scenario: Sign the destination-bound request on the prepared lane

- **WHEN** a verified terminal submits a supported operation over a link that negotiates signed Worker calls
- **THEN** the Worker attaches a proof for the scoped call envelope on the dedicated lane

[Source](../../../internal/worker/agent/master_wire_linux.go) · [TestCallSignMasterLane](../../../internal/worker/agent/call_sign_linux_test.go)

<!-- transition {"id":"worker-prepared-terminal.proof","from":"worker-prepared-terminal.scoped-lease","to":"worker-prepared-terminal.scoped-lease","actor":"worker-harness","event":"sign-prepared-call","outcome":"signed","stay":"Each later call is scoped and signed independently.","expect":{"proofAttached":true},"source":["code:internal/worker/agent/master_wire_linux.go","internal:master_call_v1"],"paths":["internal/worker/agent/call_verify.go"],"test":"internal/worker/agent/call_sign_linux_test.go::TestCallSignMasterLane","via":["test"],"logs":[],"noLog":"This test checks the forwarded proof. Admission and operation audit remain at their boundaries."} -->

#### Scenario: Require a real descendant for a scoped file caller

- **WHEN** a process asks to use the scoped file lane
- **THEN** the file lane confirms it is beneath the verified harness and refuses unrelated callers

[Source](../../../internal/worker/agent/master_files_linux.go) · [TestMasterFileCallerMustRunBelowTheHarness](../../../internal/worker/agent/master_files_linux_test.go)

<!-- transition {"id":"worker-prepared-terminal.verify-descendant","from":"worker-prepared-terminal.scoped-lease","to":"worker-prepared-terminal.scoped-lease","actor":"worker-harness","event":"scoped-file","outcome":"validated","stay":"Only scoped calls of the matching attachment can proceed.","expect":{"unrelatedCallerAccepted":false},"source":["code:internal/worker/agent/master_files_linux.go"],"paths":["internal/worker/agent/master_linux.go"],"test":"internal/worker/agent/master_files_linux_test.go::TestMasterFileCallerMustRunBelowTheHarness","via":["test"],"logs":[],"noLog":"The peer proof check occurs before a transfer is admitted."} -->

#### Scenario: Require an active capable Hub lane for a scoped application call

- **WHEN** the Worker’s current Hub link does not route app operations on the scoped lane
- **THEN** the scoped app request is refused without falling back to broader authority

[Source](../../../internal/worker/agent/master_files_linux.go) · [TestMasterAppCallNeedsAHubThatRoutesAppsOnTheLane](../../../internal/worker/agent/master_files_linux_test.go)

<!-- transition {"id":"worker-prepared-terminal.unsupported-app","from":"worker-prepared-terminal.scoped-lease","to":"worker-prepared-terminal.scoped-lease","actor":"worker-harness","event":"scoped-app","outcome":"unsupported","stay":"Keep the attachment for supported scoped actions.","expect":{"appDispatched":false},"source":["code:internal/worker/agent/master_files_linux.go"],"paths":["internal/worker/agent/master_linux.go"],"test":"internal/worker/agent/master_files_linux_test.go::TestMasterAppCallNeedsAHubThatRoutesAppsOnTheLane","via":["test"],"logs":[],"noLog":"The capability refusal precedes application installation admission."} -->
