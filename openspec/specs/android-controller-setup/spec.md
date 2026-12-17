# Android Controller Provisioning and Trust Specification

## Purpose

The optional Android Controller has its own app identity and device-owner state. It accepts a dedicated provisioning flow or an explicitly initiated adoption of an eligible running device.

## Requirements

### Requirement: Establish device ownership and enroll the controller with the intended Hub

The Controller SHALL validate provisioning input and require actual Android device-owner authority before acting as a manager. Adoption SHALL keep the Hub root pending until a signed matching confirmation is verified.

#### Scenario: Accept the validated fully managed provisioning input

- **WHEN** Android starts a dedicated device provisioning flow with a valid Minion provisioning payload
- **THEN** the Controller validates Worker archive and Hub root metadata and requests fully managed device mode through the Android provisioning activity

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/ProvisioningExtras.kt) · [provisioningExtras](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt)

<!-- transition {"id":"android-controller-setup.qr-provisioning","from":"android-controller-setup.setup","to":"android-controller-setup.provisioning","actor":"android","event":"provision","outcome":"validated","entry":true,"requires":["validated","invalid"],"expect":{"requested_mode":"fully-managed","signer_checked":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/ProvisioningExtras.kt","android:controller/main/AdminReceiver","android:controller/main/ProvisioningModeActivity"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/ProvisioningModeActivity.kt","android/controller/src/main/AndroidManifest.xml"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt::provisioningExtras","via":["test"],"logs":[],"noLog":"The test checks the provisioning payload constraints, with the Android mode selection anchored in the activity."} -->

#### Scenario: Reject a provisioning payload with mismatched signer or invalid fields

- **WHEN** the provisioning input is missing required fields or names a Worker signer different from the Controller’s release signer
- **THEN** the Controller does not retain those fields as valid setup input

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/ProvisioningExtras.kt) · [provisioningExtras](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt)

<!-- transition {"id":"android-controller-setup.qr-invalid","from":"android-controller-setup.setup","to":"android-controller-setup.setup-refused","actor":"android","event":"provision","outcome":"invalid","end":true,"expect":{"stored_as_valid_provisioning":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/ProvisioningExtras.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/Setup.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/RulesTest.kt::provisioningExtras","via":["test"],"logs":[],"noLog":"The parser fixture checks refusal of the invalid input."} -->

#### Scenario: Keep a bounded setup successor for an interrupted attempt

- **WHEN** a Controller in a valid provisioning flow makes another setup attempt through its retry path
- **THEN** the retry mechanism arms its successor before running setup and disarms it when setup finishes

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/Setup.kt) · [setupArmsBeforeEachAttempt](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/GateBTest.kt)

<!-- transition {"id":"android-controller-setup.setup-retry","from":"android-controller-setup.provisioning","to":"android-controller-setup.provisioning","actor":"controller","event":"retry-setup","outcome":"guarded","stay":"A recoverable interrupted setup remains eligible to continue.","expect":{"successor_armed_before_attempt":true,"cancelled_after_success":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/Setup.kt","android:controller/main/BootReceiver","android:controller/main/SetupRetryReceiver"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/BootReceiver.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/GateBTest.kt::setupArmsBeforeEachAttempt","via":["test"],"logs":[],"noLog":"The test records the retry-operation order."} -->

#### Scenario: Install and link the signed Worker in dedicated setup

- **WHEN** Android confirms Controller device ownership and the provisioning payload names the intended signed Worker artifact
- **THEN** the Controller checks the downloaded Worker’s digest, package and release signer before installation. It completes setup only after the Worker confirms the Hub join

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/Setup.kt) · [android-dedicated-devices.md](../../../docs/guides/android-dedicated-devices.md)

<!-- transition {"id":"android-controller-setup.provisioned-app","from":"android-controller-setup.provisioning","to":"controller.ready","actor":"controller","event":"complete-setup","outcome":"joined","expect":{"worker_package_verified":true,"join_confirmed":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/Setup.kt","android:app/main/ControllerLinkService","android:controller/main/PolicyComplianceActivity","android:controller/main/ProvisioningSuccessfulActivity"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/ControllerLinkService.kt","android/controller/src/main/kotlin/cc/nasz/minion/controller/Installer.kt","android/controller/src/main/kotlin/cc/nasz/minion/controller/Owner.kt"],"test":"docs/guides/android-dedicated-devices.md","via":["manual"],"logs":[],"noLog":"This is an Android end-to-end provisioning flow. The source checks and manual guide are linked."} -->

#### Scenario: Start managed setup only after explicit user action

- **WHEN** the current Worker opens the hands-off setup screen without a user start action on that screen
- **THEN** the app allows the operator to leave unchanged. It does not initiate managed adoption until explicitly requested

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/HandsOffActivity.kt) · [managedSetupRequiresAnExplicitStartOnEveryNewScreen](../../../android/app/src/test/kotlin/cc/nasz/minion/HandsOffFlowTest.kt)

<!-- transition {"id":"android-controller-setup.hands-off-start","from":"android.running","to":"android-controller-setup.adoption-review","actor":"operator","event":"review-hands-off","outcome":"awaits-start","entry":true,"expect":{"automatic_adoption":false,"explicit_start_required":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/HandsOffActivity.kt","android:app/main/HandsOffActivity"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/HandsOffFlow.kt","android/app/src/main/kotlin/cc/nasz/minion/HandsOffRequests.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/HandsOffFlowTest.kt::managedSetupRequiresAnExplicitStartOnEveryNewScreen","via":["test"],"logs":[],"noLog":"The state fixture records the modeled action before user authorization."} -->

#### Scenario: Surface an incompatible management state

- **WHEN** the preflight for an already-in-use device identifies accounts, multiple users, a profile owner or an unrelated device owner
- **THEN** the setup surfaces the incompatibility and does not proceed past the prerequisite checks

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/HandsOff.kt) · [anOlderHubOrABlockerStopsBeforeAnythingChanges](../../../android/app/src/test/kotlin/cc/nasz/minion/HandsOffFlowTest.kt)

<!-- transition {"id":"android-controller-setup.owner-blocked","from":"android-controller-setup.adoption-review","to":"android-controller-setup.setup-refused","actor":"controller","event":"check-adoption","outcome":"blocked","expect":{"change_before_prerequisites":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/HandsOff.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/HandsOffFlow.kt","android/app/src/main/kotlin/cc/nasz/minion/HandsOffActivity.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/HandsOffFlowTest.kt::anOlderHubOrABlockerStopsBeforeAnythingChanges","via":["test"],"logs":[],"noLog":"The fixture checks the first blocked setup step."} -->

#### Scenario: Distinguish another owner, profiles and current Controller ownership

- **WHEN** the owner-status preflight reads Android management facts
- **THEN** the Controller returns bounded account and user facts and distinguishes its own device-owner status from a different owner or profile owner

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/HandsOff.kt) · [accountsUsersAndOwnersAreRead](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/HandsOffTest.kt)

<!-- transition {"id":"android-controller-setup.owner-facts","from":"android-controller-setup.adoption-review","to":"android-controller-setup.adoption-review","actor":"controller","event":"read-owner-facts","outcome":"classified","stay":"The user can address a genuine prerequisite and check again.","expect":{"other_owner_distinct":true,"profile_owner_distinct":true,"account_list_bounded":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/HandsOff.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/Owner.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/HandsOffTest.kt::accountsUsersAndOwnersAreRead","via":["test"],"logs":[],"noLog":"The Kotlin fixture tests the parsed local facts."} -->

#### Scenario: Publish an enrollment statement for a pending adoption

- **WHEN** the Controller is device owner and the already linked Worker supplies a current one-time adoption binding from the intended Hub
- **THEN** the Controller signs an enrollment statement bound to its key and that Hub root, and retains the root as pending until confirmation

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/Setup.kt) · [TestControllerEnrollmentRelay](../../../internal/worker/agent/app_controller_unix_test.go)

<!-- transition {"id":"android-controller-setup.adopt","from":"android-controller-setup.adoption-review","to":"android-controller-setup.adoption-pending","actor":"controller","event":"stage-adoption","outcome":"pending","expect":{"statement_relayed":true,"pending_root_authorizes_jobs":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/Setup.kt","op:device_handsoff","cli:device_handsoff"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerService.kt","android/controller/src/main/kotlin/cc/nasz/minion/controller/Statements.kt","android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerKey.kt","android/app/src/main/kotlin/cc/nasz/minion/ControllerRelay.kt"],"test":"internal/worker/agent/app_controller_unix_test.go::TestControllerEnrollmentRelay","via":["test"],"logs":[],"noLog":"The relay fixture checks the signed statement handoff. The pending-root condition is in Controller setup source."} -->

#### Scenario: Activate only a signed enrollment confirmation for this Controller

- **WHEN** the Controller receives a signed confirmation identifying its pending Hub root and its own key under the enrollment operation
- **THEN** the pending adoption becomes committed and the Controller exits setup mode

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/Setup.kt) · [theEnrollmentConfirmationHasItsExactShape](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/HandsOffTest.kt)

<!-- transition {"id":"android-controller-setup.confirm-adoption","from":"android-controller-setup.adoption-pending","to":"controller.ready","actor":"controller","event":"confirm-adoption","outcome":"committed","requires":["committed","rejected"],"expect":{"matching_enrollment_scope":true,"committed":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/Setup.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/Authorization.kt","android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerService.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/HandsOffTest.kt::theEnrollmentConfirmationHasItsExactShape","via":["test"],"logs":[],"noLog":"The fixture verifies the typed confirmation shape. Setup source anchors its transition."} -->

#### Scenario: Keep authorization inactive after an invalid confirmation

- **WHEN** a pending Controller adoption receives a confirmation with a different signature root, key binding or wrong operation
- **THEN** the signed confirmation is refused and the pending root cannot authorize managed jobs

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/Setup.kt) · [anotherRootAKeyTimeOrByteIsRefused](../../../android/controller/src/test/kotlin/cc/nasz/minion/controller/AuthorizationTest.kt)

<!-- transition {"id":"android-controller-setup.confirm-refused","from":"android-controller-setup.adoption-pending","to":"android-controller-setup.adoption-pending","actor":"controller","event":"confirm-adoption","outcome":"rejected","stay":"Only a matching valid confirmation can commit this pending enrollment.","expect":{"adoption_committed":false},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/Setup.kt"],"paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/Authorization.kt"],"test":"android/controller/src/test/kotlin/cc/nasz/minion/controller/AuthorizationTest.kt::anotherRootAKeyTimeOrByteIsRefused","via":["test"],"logs":[],"noLog":"The verification test exercises invalid roots, key bindings and signature changes."} -->

#### Scenario: Require the Worker app identity on the Controller binder

- **WHEN** an app attempts a Controller service call
- **THEN** the service requires the signature permission and checks that the Binder caller UID belongs to the intended Worker package before dispatch

[Source](../../../android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerService.kt) · [android-dedicated-devices.md](../../../docs/guides/android-dedicated-devices.md)

<!-- transition {"id":"android-controller-setup.binder-boundary","from":"controller.ready","to":"controller.ready","actor":"controller","event":"binder-dispatch","outcome":"identity-checked","stay":"The scoped Binder service remains available to the expected Worker package.","expect":{"signature_permission_required":true,"worker_uid_matches_package":true},"source":["code:android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerService.kt","android:controller/main/ControllerService"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/ControllerLinkService.kt","android/controller/src/main/AndroidManifest.xml"],"test":"docs/guides/android-dedicated-devices.md","via":["manual"],"logs":[],"noLog":"The service and manifest anchor the device identity check. The provisioning guide describes this boundary."} -->
