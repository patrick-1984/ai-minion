# Worker relay to the Android controller Specification

## Purpose

The Android app, its native Worker and the controller package run on different sides of a trust boundary. The Worker transports signed statements between the controller and Hub. Files alone do not attest authority.

## Requirements

### Requirement: Deliver setup and enrollment statements

A hands-off request SHALL distinguish opening a screen, delivering a notification and failing delivery. The Worker SHALL relay setup material bound to the Worker, verify a controller download against its expected digest and forward the signed enrollment response without making the enrollment decision itself.

#### Scenario: Deliver an operator request

- **WHEN** the Hub requests the hands-off setup screen for a supported Worker
- **THEN** the Worker relays the app acknowledgement for that request. A notification alone is not evidence that setup finished.

[Source](../../../internal/worker/agent/app_handsoff.go) · [TestDeviceHandsoffDelivery](../../../internal/worker/agent/app_handsoff_unix_test.go)

<!-- transition {"id":"worker-controller-relay.open","from":"worker.connected","to":"worker-controller-relay.setup","actor":"worker","event":"request-setup","outcome":"delivered","expect":{"ackRequired":true},"source":["code:internal/worker/agent/app_handsoff.go"],"test":"internal/worker/agent/app_handsoff_unix_test.go::TestDeviceHandsoffDelivery","via":["test"],"logs":[],"noLog":"The delivery receipt conveys UI state without recording any enrollment secret."} -->

#### Scenario: Obtain a device-specific setup code

- **WHEN** the app requests setup material on a connected Worker
- **THEN** the Worker asks the Hub for the bound code, Hub root and controller package, and verifies the download digest before handing it to the app.

[Source](../../../internal/worker/agent/app_handsoff.go) · [TestHandsoffCodeRelay](../../../internal/worker/agent/app_handsoff_unix_test.go)

<!-- transition {"id":"worker-controller-relay.code","from":"worker-controller-relay.setup","to":"worker-controller-relay.provisioning","actor":"worker","event":"request-code","outcome":"bound","expect":{"digestRequired":true},"source":["code:internal/worker/agent/app_handsoff.go"],"test":"internal/worker/agent/app_handsoff_unix_test.go::TestHandsoffCodeRelay","via":["test"],"logs":[],"noLog":"The local exchange must not log the setup code."} -->

#### Scenario: Relay an enrollment

- **WHEN** the app posts the controller enrollment statement
- **THEN** the Worker relays the statement to the authenticated Hub and returns the Hub answer through the app’s private handoff.

[Source](../../../internal/worker/agent/app_controller.go) · [TestControllerEnrollmentRelay](../../../internal/worker/agent/app_controller_unix_test.go)

<!-- transition {"id":"worker-controller-relay.enroll","from":"worker-controller-relay.provisioning","to":"hub-app-jobs.controller-bound","actor":"worker","event":"forward","outcome":"answered","guard":"the Hub verifies and accepts the binding","expect":{"relay":true},"source":["code:internal/worker/agent/app_controller.go"],"test":"internal/worker/agent/app_controller_unix_test.go::TestControllerEnrollmentRelay","via":["test"],"logs":[],"noLog":"The fixture observes Controller enrollment statement relay. Hub audit persistence is unmeasured in this fixture."} -->

### Requirement: Keep signed authority coupled to the exact package

A managed attempt SHALL relay controller facts, obtain a Hub authorization bound to those facts and include the controller’s signed statement with the job when available. A change to the staged facts SHALL invalidate the earlier authorization. A managed self-update SHALL reserve session creation while the controller can still be installing.

#### Scenario: Ask for a bound grant

- **WHEN** the controller reports signed facts for an active job
- **THEN** the Worker sends those facts to the Hub, then delivers the resulting authorization for that job to the app.

[Source](../../../internal/worker/agent/app_controller.go) · [TestManagedInstallRelaysFactsAuthorizationAndResult](../../../internal/worker/agent/app_controller_unix_test.go)

<!-- transition {"id":"worker-controller-relay.facts","from":"hub-app-jobs.controller-bound","to":"worker-controller-relay.granted","actor":"worker","event":"request-grant","outcome":"issued","requires":["issued","refused"],"expect":{"factsRelayed":true,"grantRelayed":true},"source":["code:internal/worker/agent/app_controller.go","feature:android.controller.v1"],"test":"internal/worker/agent/app_controller_unix_test.go::TestManagedInstallRelaysFactsAuthorizationAndResult","via":["test"],"logs":[],"noLog":"The grant is an intermediate artifact, separate from the final controller result."} -->

#### Scenario: Respect a missing or refused authority

- **WHEN** the Hub refuses a managed request or the feature is unsupported
- **THEN** the Worker reports the refusal and supplies no managed grant to the app.

[Source](../../../internal/worker/agent/app_controller.go) · [TestManagedInstallRefusedOrUnsupported](../../../internal/worker/agent/app_controller_unix_test.go)

<!-- transition {"id":"worker-controller-relay.denied","from":"hub-app-jobs.controller-bound","to":"worker-controller-relay.refused","actor":"worker","event":"request-grant","outcome":"refused","end":true,"expect":{"grantRelayed":false},"source":["code:internal/worker/agent/app_controller.go"],"test":"internal/worker/agent/app_controller_unix_test.go::TestManagedInstallRefusedOrUnsupported","via":["test"],"logs":[],"noLog":"The refusal is returned through the handoff without exposing signed material."} -->

#### Scenario: Discard a stale grant

- **WHEN** a new staging generation supplies different controller facts
- **THEN** the previous authorization is removed and fresh authorization is required.

[Source](../../../internal/worker/agent/app_controller.go) · [TestRestagedFactsInvalidateTheAuthorization](../../../internal/worker/agent/app_controller_unix_test.go)

<!-- transition {"id":"worker-controller-relay.restage","from":"worker-controller-relay.granted","to":"hub-app-jobs.controller-bound","actor":"worker","event":"handoff","outcome":"changed","requires":["changed","held","result"],"expect":{"reuseGrant":false},"source":["code:internal/worker/agent/app_controller.go"],"test":"internal/worker/agent/app_controller_unix_test.go::TestRestagedFactsInvalidateTheAuthorization","via":["test"],"logs":[],"noLog":"Invalidation is local to the job handoff."} -->

#### Scenario: Report the controller result

- **WHEN** a managed application job returns a signed outcome
- **THEN** the relay carries the signed result with the original job for Hub verification.

[Source](../../../internal/worker/agent/app_controller.go) · [TestManagedInstallRelaysFactsAuthorizationAndResult](../../../internal/worker/agent/app_controller_unix_test.go)

<!-- transition {"id":"worker-controller-relay.outcome","from":"worker-controller-relay.granted","to":"worker-app-install.terminal","actor":"worker","event":"handoff","outcome":"result","expect":{"proofAttached":true},"source":["code:internal/worker/agent/app_controller.go"],"test":"internal/worker/agent/app_controller_unix_test.go::TestManagedInstallRelaysFactsAuthorizationAndResult","via":["test"],"logs":[],"noLog":"Audit follows verification and durable receipt at the Hub."} -->

#### Scenario: Fence session creation during self-update

- **WHEN** a managed Worker upgrade is ready to pass to the controller
- **THEN** the Worker acquires the exclusive hold before handoff and reconstructs it across restart while a commit may be in flight.

[Source](../../../internal/worker/agent/app_controller.go) · [TestManagedWorkerUpdateHoldsSessionsUntilControllerResult](../../../internal/worker/agent/app_controller_unix_test.go)

<!-- transition {"id":"worker-controller-relay.hold","from":"worker-controller-relay.granted","to":"worker-controller-relay.hold","actor":"worker","event":"handoff","outcome":"held","expect":{"creationHeld":true,"restartPreservesHold":true},"source":["code:internal/worker/agent/app_controller.go","feature:android.managed_update.idle.v1"],"test":"internal/worker/agent/app_controller_unix_test.go::TestManagedWorkerUpdateHoldsSessionsUntilControllerResult","via":["test"],"logs":[],"noLog":"The hold is an internal exclusion mechanism."} -->

#### Scenario: Finish a controller handoff

- **WHEN** the matching controller result arrives
- **THEN** the Worker releases the session hold and relays the outcome for the same job.

[Source](../../../internal/worker/agent/app_controller.go) · [TestManagedWorkerUpdateHoldsSessionsUntilControllerResult](../../../internal/worker/agent/app_controller_unix_test.go)

<!-- transition {"id":"worker-controller-relay.release","from":"worker-controller-relay.hold","to":"worker-app-install.terminal","actor":"worker","event":"finish","outcome":"result","requires":["result","timeout"],"expect":{"creationHeld":false},"source":["code:internal/worker/agent/app_controller.go"],"test":"internal/worker/agent/app_controller_unix_test.go::TestManagedWorkerUpdateHoldsSessionsUntilControllerResult","via":["test"],"logs":[],"noLog":"The hold is released before remote result acknowledgement."} -->

#### Scenario: Recover after silence

- **WHEN** the grant expires and the controller stops reporting
- **THEN** expiry alone does not release the hold. After the additional result wait the Worker can resume without asserting installation success.

[Source](../../../internal/worker/agent/app_controller.go) · [TestManagedWorkerUpdateHoldExpiresWhenControllerStopsReporting](../../../internal/worker/agent/app_controller_unix_test.go)

<!-- transition {"id":"worker-controller-relay.expire","from":"worker-controller-relay.hold","to":"worker-controller-relay.uncertain","actor":"worker","event":"finish","outcome":"timeout","end":true,"expect":{"successClaimed":false,"waitBeyondExpiry":true},"source":["code:internal/worker/agent/app_controller.go"],"test":"internal/worker/agent/app_controller_unix_test.go::TestManagedWorkerUpdateHoldExpiresWhenControllerStopsReporting","via":["test"],"logs":[],"noLog":"An expired hold does not supply a signed success receipt."} -->

#### Scenario: Carry a large package inventory

- **WHEN** a package listing returns its signed canonical payload only
- **THEN** the Worker accepts the supported compact transport without requiring a second copy of the large result.

[Source](../../../internal/worker/agent/app_controller.go) · [TestDevicePackagesRelayCanonicalOnly](../../../internal/worker/agent/app_controller_unix_test.go)

<!-- transition {"id":"worker-controller-relay.inventory","from":"hub-app-jobs.controller-bound","to":"hub-app-jobs.controller-bound","actor":"worker","event":"relay-inventory","outcome":"compact","stay":"The same controller can serve another signed listing.","expect":{"secondCopyRequired":false},"source":["code:internal/worker/agent/app_controller.go"],"test":"internal/worker/agent/app_controller_unix_test.go::TestDevicePackagesRelayCanonicalOnly","via":["test"],"logs":[],"noLog":"This probe observes response shape without emitting application content."} -->
