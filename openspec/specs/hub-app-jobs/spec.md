# Application jobs and controller authority Specification

## Purpose

Keep the authority for one Android application job, the staged bytes and the verifiable result correlated across routing, reconnects and controller handoff.

## Requirements

### Requirement: Bind controller provisioning to one Worker

A dedicated-device code SHALL bind a controller enrollment to the intended Worker and pinned Hub. The binding SHALL be consumed once. The Hub SHALL verify managed facts and results against the enrolled key.

#### Scenario: Provision a dedicated device

- **WHEN** an administrator requests a provisioning code for a dedicated Android Worker
- **THEN** the Hub returns a provisioning QR with the intended association. A displayed QR alone does not establish enrollment.

[Source](../../../internal/hub/web/page_dedicated_device.go) · [TestAddWorkerDedicatedAndroid](../../../internal/hub/web/page_dedicated_device_test.go)

<!-- transition {"id":"hub-app-jobs.qr","from":"hub.signed-in","to":"hub-app-jobs.issued","actor":"administrator","event":"provision","outcome":"issued","expect":{"enrolled":false},"source":["code:internal/hub/web/page_dedicated_device.go","web:POST /workers/add/dedicated-android"],"paths":["internal/hub/workers/controller_provisioning.go"],"test":"internal/hub/web/page_dedicated_device_test.go::TestAddWorkerDedicatedAndroid","via":["test"],"logs":[],"noLog":"The enrollment audit belongs to the later verified binding."} -->

#### Scenario: Bind a controller key

- **WHEN** the intended Worker relays a valid controller enrollment statement with the one-time binding secret
- **THEN** the Hub records the controller key for this enrollment and consumes the secret.

[Source](../../../internal/hub/workers/app_jobs_controller.go) · [TestControllerEnrollAuthorizeAndVerify](../../../internal/hub/workers/app_jobs_controller_test.go)

<!-- transition {"id":"hub-app-jobs.enroll","from":"hub-app-jobs.issued","to":"hub-app-jobs.controller-bound","actor":"hub","event":"bind","outcome":"accepted","requires":["accepted","replayed"],"expect":{"bound":true,"singleUse":true},"source":["code:internal/hub/workers/app_jobs_controller.go","migration:hub/0061_android_controllers"],"paths":["internal/hub/store/android_controllers.go"],"test":"internal/hub/workers/app_jobs_controller_test.go::TestControllerEnrollAuthorizeAndVerify","via":["test"],"logs":["controller_enroll@audit"]} -->

#### Scenario: Refuse reuse of a consumed binding

- **WHEN** another enrollment presents the consumed secret
- **THEN** the Hub refuses a new binding and preserves the earlier association.

[Source](../../../internal/hub/store/android_controllers.go) · [TestControllerBindingIsSingleUse](../../../internal/hub/store/android_controllers_test.go)

<!-- transition {"id":"hub-app-jobs.replay","from":"hub-app-jobs.issued","to":"hub-app-jobs.refused","actor":"hub","event":"bind","outcome":"replayed","end":true,"expect":{"secondBinding":false},"source":["code:internal/hub/store/android_controllers.go"],"test":"internal/hub/store/android_controllers_test.go::TestControllerBindingIsSingleUse","via":["test"],"logs":[],"noLog":"The store-level replay test records no second successful enrollment."} -->

#### Scenario: Verify a device package inventory

- **WHEN** a managed Worker relays the controller’s package inventory
- **THEN** the Hub checks the signed canonical facts against the enrolled controller before treating them as verified.

[Source](../../../internal/hub/workers/app_jobs_controller.go) · [TestDevicePackagesSignedForTheController](../../../internal/hub/workers/app_jobs_controller_test.go)

<!-- transition {"id":"hub-app-jobs.packages","from":"hub-app-jobs.controller-bound","to":"hub-app-jobs.controller-bound","actor":"hub","event":"inventory","outcome":"verified","stay":"Package inventory can be refreshed independently of an app install.","expect":{"signedFacts":true},"source":["code:internal/hub/workers/app_jobs_controller.go","op:device_packages","web:GET /w/{worker}/packages","web:POST /w/{worker}/packages"],"paths":["internal/hub/web/page_worker_packages.go"],"test":"internal/hub/workers/app_jobs_controller_test.go::TestDevicePackagesSignedForTheController","via":["test"],"logs":[],"noLog":"This verification reads the controller facts without changing package state."} -->

#### Scenario: Verify a hands-off confirmation

- **WHEN** the controller reports a confirmation for the selected Worker
- **THEN** the Hub checks the controller-bound code and confirmation before allowing the handoff.

[Source](../../../internal/hub/workers/app_jobs_controller.go) · [TestControllerHandsoffCodeAndConfirmation](../../../internal/hub/workers/app_jobs_controller_test.go)

<!-- transition {"id":"hub-app-jobs.handoff","from":"hub-app-jobs.controller-bound","to":"hub-app-jobs.controller-bound","actor":"hub","event":"handoff","outcome":"confirmed","stay":"The controller remains bound for the next authorized operation.","expect":{"confirmationBound":true},"source":["code:internal/hub/workers/app_jobs_controller.go","op:device_handsoff","web:GET /w/{worker}/handsoff","web:POST /w/{worker}/handsoff"],"paths":["internal/hub/web/page_worker_handsoff.go"],"test":"internal/hub/workers/app_jobs_controller_test.go::TestControllerHandsoffCodeAndConfirmation","via":["test"],"logs":[],"noLog":"The evidence here covers verification of the signed confirmation."} -->

### Requirement: Persist the original actor before forwarding

A queued install SHALL retain its Worker enrollment, original principal or session grant, submission ID and APK digest. A later authorization request SHALL be checked against those facts and the current authority. A managed grant SHALL additionally bind freshly verified controller facts and the exact operation.

#### Scenario: Submit a staged APK

- **WHEN** an authorized caller requests app_install for the target Worker
- **THEN** the Hub retains the authority, submission identifier and digest before forwarding. A route acknowledgement alone cannot prove installation.

[Source](../../../internal/hub/workers/app_jobs.go) · [TestAppInstallAuthorityRecordedBeforeTheForward](../../../internal/hub/workers/app_jobs_test.go)

<!-- transition {"id":"hub-app-jobs.create","from":"hub.online","to":"app.submitted","actor":"caller","event":"submit","outcome":"recorded","expect":{"persistBeforeForward":true},"source":["code:internal/hub/workers/app_jobs.go","op:app_install","hub:app_jobs","web:POST /w/{worker}/apps","migration:hub/0044_apps_install"],"paths":["internal/hub/store/app_install_jobs.go"],"test":"internal/hub/workers/app_jobs_test.go::TestAppInstallAuthorityRecordedBeforeTheForward","via":["test"],"logs":[],"noLog":"The final result has its own later audit transaction."} -->

#### Scenario: Recheck a queued job

- **WHEN** the Worker asks to hand the job to Android or recreate a lost installer session
- **THEN** the Hub checks the owner, digest, job and caller’s current rights before allowing execution.

[Source](../../../internal/hub/workers/app_jobs.go) · [TestAppJobsAuthorizeAndResults](../../../internal/hub/workers/app_jobs_test.go)

<!-- transition {"id":"hub-app-jobs.authorize","from":"app.submitted","to":"hub-app-jobs.authorized","actor":"hub","event":"authorize","outcome":"allowed","requires":["allowed","revoked","managed"],"expect":{"recheck":true},"source":["code:internal/hub/workers/app_jobs.go"],"paths":["internal/hub/server/mod_app_jobs.go"],"test":"internal/hub/workers/app_jobs_test.go::TestAppJobsAuthorizeAndResults","via":["test"],"logs":[],"noLog":"A permission decision alone is not a final installation result."} -->

#### Scenario: Withdraw a previously sufficient grant

- **WHEN** the initiating grant, key or actor loses authority before the Worker asks to execute
- **THEN** the Hub refuses that request even though the earlier submission was accepted.

[Source](../../../internal/hub/server/mod_app_jobs.go) · [TestAppAuthorityRedecidesTheActor](../../../internal/hub/server/mod_app_jobs_test.go)

<!-- transition {"id":"hub-app-jobs.revoke","from":"app.submitted","to":"hub-app-jobs.refused","actor":"hub","event":"authorize","outcome":"revoked","expect":{"authorized":false},"source":["code:internal/hub/server/mod_app_jobs.go"],"paths":["internal/hub/workers/app_jobs.go"],"test":"internal/hub/server/mod_app_jobs_test.go::TestAppAuthorityRedecidesTheActor","via":["test"],"logs":[],"noLog":"The current-authority probe checks refusal independently of outcome delivery."} -->

#### Scenario: Sign the managed action

- **WHEN** an enrolled controller supplies signed artifact facts matching the intended operation and the original actor is still authorized
- **THEN** the Hub issues a short-lived operational authorization bound to the exact controller, enrollment, job and verified bytes.

[Source](../../../internal/hub/workers/app_jobs_controller.go) · [TestManagedAuthorizeBeforeTheRoutedAnswer](../../../internal/hub/workers/app_jobs_controller_test.go)

<!-- transition {"id":"hub-app-jobs.sign","from":"app.submitted","to":"hub-app-jobs.authorized","actor":"hub","event":"authorize","outcome":"managed","expect":{"signed":true,"boundToJob":true},"source":["code:internal/hub/workers/app_jobs_controller.go","migration:hub/0063_app_install_controller"],"paths":["internal/hub/workers/app_jobs.go"],"test":"internal/hub/workers/app_jobs_controller_test.go::TestManagedAuthorizeBeforeTheRoutedAnswer","via":["test"],"logs":[],"noLog":"Grant creation does not assert an installation result."} -->

#### Scenario: Refresh a job panel

- **WHEN** the operator views an active install job
- **THEN** the apps panel shows the state of that job and can refresh while the job remains active.

[Source](../../../internal/hub/web/page_worker_apps.go) · [TestWorkerAppsPanelJobs](../../../internal/hub/web/page_worker_apps_test.go)

<!-- transition {"id":"hub-app-jobs.status","from":"hub-app-jobs.authorized","to":"hub-app-jobs.authorized","actor":"hub","event":"read","outcome":"pending","stay":"The panel polls for a subsequent result or a cancellation request.","expect":{"jobScoped":true},"source":["code:internal/hub/web/page_worker_apps.go","op:app_install_status","web:GET /w/{worker}/apps","cli:app_install_status"],"test":"internal/hub/web/page_worker_apps_test.go::TestWorkerAppsPanelJobs","via":["test"],"logs":[],"noLog":"Status polling does not write an install result."} -->

### Requirement: Acknowledge durable outcomes and later corrections

The Hub SHALL audit each distinct outcome revision once per enrollment and job under the original actor. A result SHALL be acknowledged only after the outcome and audit commit together. Replayed results SHALL be safe and higher revisions SHALL remain able to correct an earlier terminal report.

#### Scenario: Commit the final outcome

- **WHEN** the Worker delivers the first valid terminal revision
- **THEN** the Hub records the result and audit row together, then acknowledges the revision.

[Source](../../../internal/hub/workers/app_jobs.go) · [TestAppJobsOutcomeAuditIsAtomic](../../../internal/hub/workers/app_jobs_test.go)

<!-- transition {"id":"hub-app-jobs.result","from":"hub-app-jobs.authorized","to":"hub-app-jobs.acknowledged","actor":"hub","event":"deliver","outcome":"committed","requires":["committed","audit-failed"],"expect":{"committed":true,"ack":true},"source":["code:internal/hub/workers/app_jobs.go","migration:hub/0057_app_install_jobs"],"paths":["internal/hub/store/app_install_jobs.go"],"test":"internal/hub/workers/app_jobs_test.go::TestAppJobsOutcomeAuditIsAtomic","via":["test"],"logs":["app_install_result@audit"]} -->

#### Scenario: Retry after an audit failure

- **WHEN** the audit record fails during outcome storage
- **THEN** the transaction cannot advance the acknowledged revision. The Worker can deliver the result again after reconnect.

[Source](../../../internal/hub/workers/app_jobs.go) · [TestAppJobsOutcomeAuditIsAtomic](../../../internal/hub/workers/app_jobs_test.go)

<!-- transition {"id":"hub-app-jobs.retry","from":"hub-app-jobs.authorized","to":"hub-app-jobs.authorized","actor":"hub","event":"deliver","outcome":"audit-failed","stay":"Retry the same revision against the unadvanced receipt.","expect":{"ack":false,"committed":false},"source":["code:internal/hub/workers/app_jobs.go"],"test":"internal/hub/workers/app_jobs_test.go::TestAppJobsOutcomeAuditIsAtomic","via":["test"],"logs":[],"noLog":"The failed transaction leaves no durable success event."} -->

#### Scenario: Acknowledge a redelivery

- **WHEN** the same acknowledged outcome is submitted a second time
- **THEN** the Hub avoids a second result audit for that revision.

[Source](../../../internal/hub/workers/app_jobs.go) · [TestAppJobsAuthorizeAndResults](../../../internal/hub/workers/app_jobs_test.go)

<!-- transition {"id":"hub-app-jobs.duplicate","from":"hub-app-jobs.acknowledged","to":"hub-app-jobs.acknowledged","actor":"hub","event":"redeliver","outcome":"duplicate","stay":"The recorded outcome remains queryable.","expect":{"newAudits":0},"source":["code:internal/hub/workers/app_jobs.go"],"test":"internal/hub/workers/app_jobs_test.go::TestAppJobsAuthorizeAndResults","via":["test"],"logs":[],"noLog":"The revision has already been audited.","requires":["duplicate","corrected"]} -->

#### Scenario: Record a late success

- **WHEN** the Worker supplies a newer result revision correcting a previously terminal outcome
- **THEN** the correction is recorded under the original actor and receives its own acknowledgement.

[Source](../../../internal/hub/workers/app_jobs.go) · [TestAppJobsAuthorizeAndResults](../../../internal/hub/workers/app_jobs_test.go)

<!-- transition {"id":"hub-app-jobs.correction","from":"hub-app-jobs.acknowledged","to":"hub-app-jobs.acknowledged","actor":"hub","event":"redeliver","outcome":"corrected","stay":"A later revision can still supersede this recorded result.","expect":{"ack":true,"newAudits":1},"source":["code:internal/hub/workers/app_jobs.go"],"test":"internal/hub/workers/app_jobs_test.go::TestAppJobsAuthorizeAndResults","via":["test"],"logs":["app_install_result@audit"]} -->
