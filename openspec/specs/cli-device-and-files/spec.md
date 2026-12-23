# CLI Device and File Commands Specification

## Purpose

The CLI supplies specialized commands for files, Android app jobs, managed package operations and local device control. These wrappers validate user inputs and preserve the underlying route, proof and outcome.

## Requirements

### Requirement: Prepare file operations against the selected local and remote roots

The CLI SHALL use the specialized file client for listing and transfer, resolve the specified Worker and target scope, and reject a local destination outside the caller’s working root before network activity.

#### Scenario: Select the specialized file command aliases

- **WHEN** an operator requests file listing, pull or push through the CLI
- **THEN** the specialized commands replace the generated aliases and use the file-specific arguments and data client

[Source](../../../internal/cli/files.go) · [TestFilesCommandsReplaceTheDerivedOnes](../../../internal/cli/files_test.go)

<!-- transition {"id":"cli-device-and-files.file-commands","from":"worker.ready","to":"cli-device-and-files.file-cli","actor":"operator","event":"open-file-command","outcome":"selected","expect":{"specializedCommandsRegistered":true},"source":["code:internal/cli/files.go","cli:files","cli:files ls","cli:files pull","cli:files push"],"test":"internal/cli/files_test.go::TestFilesCommandsReplaceTheDerivedOnes","via":["test"],"logs":[],"noLog":"Selecting a CLI command does not create a transfer."} -->

#### Scenario: Allow an explicit Worker target for Minion files

- **WHEN** an operator supplies a Worker without a session for a compatible Minion files operation
- **THEN** the wrapper constructs the Worker-scoped file area for list, pull or push and preserves it when calling through the local session daemon

[Source](../../../internal/cli/files.go) · [TestFilesWorkerTarget](../../../internal/cli/files_test.go)

<!-- transition {"id":"cli-device-and-files.file-area","from":"cli-device-and-files.file-cli","to":"cli-device-and-files.file-cli","actor":"operator","event":"resolve-files-target","outcome":"worker-area","stay":"Use the explicitly selected Worker and area.","expect":{"workerAreaSelected":true},"source":["code:internal/cli/files.go"],"test":"internal/cli/files_test.go::TestFilesWorkerTarget","via":["test"],"logs":[],"noLog":"Target parsing constructs the request before opening a file transfer."} -->

#### Scenario: Refuse a pull destination outside the working root

- **WHEN** the operator gives a local output path beyond the permitted folder
- **THEN** the CLI refuses before making a network request or publishing a file

[Source](../../../internal/cli/files.go) · [TestFilesPullRefusesADestinationOutsideTheFolderBeforeTheNetwork](../../../internal/cli/files_test.go)

<!-- transition {"id":"cli-device-and-files.root-validation","from":"cli-device-and-files.file-cli","to":"cli-device-and-files.file-cli","actor":"operator","event":"pull-file","outcome":"local-refusal","stay":"Choose a path inside the caller’s working folder.","expect":{"networkRequests":0,"destinationPublished":false},"source":["code:internal/cli/files.go","cli:files pull"],"test":"internal/cli/files_test.go::TestFilesPullRefusesADestinationOutsideTheFolderBeforeTheNetwork","via":["test"],"logs":[],"noLog":"Local validation fails before requesting transfer admission."} -->

#### Scenario: Accept a relative local source in the push plan

- **WHEN** an operator names a file under the working folder with a relative spelling
- **THEN** the wrapper builds its verified source plan and maps the intended remote destination

[Source](../../../internal/cli/files.go) · [TestFilesPushPlanCommandWithDotSlash](../../../internal/cli/files_test.go)

<!-- transition {"id":"cli-device-and-files.file-push","from":"cli-device-and-files.file-cli","to":"cli-device-and-files.file-cli","actor":"operator","event":"push-file","outcome":"planned","stay":"Submit the plan through the selected transfer route.","expect":{"relativeSourceAccepted":true},"source":["code:internal/cli/files.go","cli:files push"],"test":"internal/cli/files_test.go::TestFilesPushPlanCommandWithDotSlash","via":["test"],"logs":[],"noLog":"The plan describes the source before final destination publication."} -->

### Requirement: Use explicit app intent, digest and job completion semantics

The app wrapper SHALL preserve the requested install intent and resolve the target Worker. It SHALL populate the expected file digest where applicable, preserve strict unattended intent, and poll a job by its ID before claiming completion when wait was requested.

#### Scenario: Map install, update-only and reinstall flags to distinct intents

- **WHEN** an operator runs apps install with one supported intent selection
- **THEN** the CLI forwards the corresponding install intent and refuses conflicting flag combinations

[Source](../../../internal/cli/apps.go) · [TestAppsInstallIntents](../../../internal/cli/apps_test.go)

<!-- transition {"id":"cli-device-and-files.app-intent","from":"hub.cli-authenticated","to":"cli-device-and-files.app-cli","actor":"operator","event":"open-app-install","outcome":"intent","expect":{"distinctIntents":true,"conflictingFlagsAccepted":false},"source":["code:internal/cli/apps.go","cli:apps","cli:apps install","op:app_install","cli:app_install"],"test":"internal/cli/apps_test.go::TestAppsInstallIntents","via":["test"],"logs":[],"noLog":"The wrapper constructs the intended action. The Worker owns its result."} -->

#### Scenario: Encode strict unattended intent without a legacy interactive path

- **WHEN** the operator selects unattended installation for a managed Worker
- **THEN** the CLI places the APK under unattended_path and sets the explicit unattended intent and expected digest

[Source](../../../internal/cli/apps.go) · [TestAppsInstallUnattended](../../../internal/cli/device_test.go)

<!-- transition {"id":"cli-device-and-files.app-unattended","from":"cli-device-and-files.app-cli","to":"cli-device-and-files.app-job","actor":"operator","event":"start-app-job","outcome":"unattended","requires":["unattended","digest-lookup"],"expect":{"strictIntent":true,"ordinaryPathPresent":false,"digestPresent":true},"source":["code:internal/cli/apps.go","cli:apps install"],"test":"internal/cli/device_test.go::TestAppsInstallUnattended","via":["test"],"logs":[],"noLog":"The wrapper forwards the strict request. The Hub or Worker owns admission and audit."} -->

#### Scenario: Ask for the chosen file digest before submission when omitted

- **WHEN** a strict install has no explicit SHA-256 flag
- **THEN** the CLI queries the selected APK and submits the same path bound to that reported digest

[Source](../../../internal/cli/apps.go) · [TestAppsInstallAsksForTheDigest](../../../internal/cli/device_test.go)

<!-- transition {"id":"cli-device-and-files.app-digest","from":"cli-device-and-files.app-cli","to":"cli-device-and-files.app-job","actor":"operator","event":"start-app-job","outcome":"digest-lookup","expect":{"fileDigestResolved":true,"submissionBoundToDigest":true},"source":["code:internal/cli/apps.go"],"test":"internal/cli/device_test.go::TestAppsInstallAsksForTheDigest","via":["test"],"logs":[],"noLog":"The read-before-write digest probe does not change file contents."} -->

#### Scenario: Wait for the actual job outcome

- **WHEN** apps install was started with wait and the target job remains in progress
- **THEN** the CLI polls that job and translates its final phase into the appropriate result and exit status

[Source](../../../internal/cli/apps.go) · [TestAppsInstallWait](../../../internal/cli/apps_test.go)

<!-- transition {"id":"cli-device-and-files.app-wait","from":"cli-device-and-files.app-job","to":"cli-device-and-files.app-cli","actor":"operator","event":"wait-app-job","outcome":"settled","expect":{"jobIdPreserved":true,"waitsForTerminalOutcome":true},"source":["code:internal/cli/apps.go"],"test":"internal/cli/apps_test.go::TestAppsInstallWait","via":["test"],"logs":[],"noLog":"The wrapper polls the saved job until it returns an outcome."} -->

#### Scenario: Resolve a job status or cancellation by ID

- **WHEN** an operator names a job for status or cancellation
- **THEN** the wrapper directs the operation to the stated Worker and job

[Source](../../../internal/cli/apps.go) · [TestAppsStatusByIDAndCancel](../../../internal/cli/apps_test.go)

<!-- transition {"id":"cli-device-and-files.app-status-cancel","from":"cli-device-and-files.app-cli","to":"cli-device-and-files.app-cli","actor":"operator","event":"manage-app-job","outcome":"targeted","stay":"Follow the same job identifier for additional status requests.","expect":{"jobIdPreserved":true},"source":["code:internal/cli/apps.go","cli:apps status","cli:apps cancel","feature:app.install.cancel.forward"],"test":"internal/cli/apps_test.go::TestAppsStatusByIDAndCancel","via":["test"],"logs":[],"noLog":"The test checks request mapping. The Hub and Worker own job authorization and audit."} -->

### Requirement: Distinguish verified managed device results from local device-control calls

Managed device package and power commands SHALL resolve an explicit Worker target and report verified success only. The local Android adb wrapper SHALL use the local Worker route with strict input bounds and keep process exit status separate from Minion-side errors.

#### Scenario: Require a verified outcome for managed device commands

- **WHEN** the operator invokes a managed package or power command on an explicit Worker
- **THEN** the wrapper reports the effective package or power state, returns success only on verification, and maps unsupported actions to exit 3. The device-owner backend supports hide and unhide for eligible packages with an effective-state check. Enable and disable return unsupported on this backend. Power reads status only.

[Source](../../../internal/cli/device.go) · [TestDevicePackagesCommand](../../../internal/cli/device_test.go)

<!-- transition {"id":"cli-device-and-files.managed-device","from":"hub.cli-authenticated","to":"cli-device-and-files.device-cli-result","actor":"operator","event":"manage-device","outcome":"verified","end":true,"expect":{"unverifiedSuccessExit":1,"unsupportedExit":3,"targetRequired":true},"source":["code:internal/cli/device.go","cli:device","cli:device packages","cli:device packages list","cli:device packages hide","cli:device packages unhide","cli:device packages disable","cli:device packages enable","cli:device power","op:device_packages","cli:device_packages"],"test":"internal/cli/device_test.go::TestDevicePackagesCommand","via":["test"],"logs":[],"noLog":"The client renders server-verified outcomes.","paths":["android/controller/src/main/kotlin/cc/nasz/minion/controller/ControllerJobs.kt"]} -->

#### Scenario: Show local device control state and transport

- **WHEN** the operator runs adb status on the Android Worker
- **THEN** the wrapper reads and displays the actual reported local device-control transport and readiness

[Source](../../../internal/cli/adb.go) · [TestAdbStatusShowsTheTransport](../../../internal/cli/adb_test.go)

<!-- transition {"id":"cli-device-and-files.adb-status","from":"worker.ready","to":"cli-device-and-files.adb-cli","actor":"operator","event":"read-adb-status","outcome":"visible","expect":{"transportShown":true},"source":["code:internal/cli/adb.go","cli:adb","cli:adb status","op:adb_status"],"test":"internal/cli/adb_test.go::TestAdbStatusShowsTheTransport","via":["test"],"logs":[],"noLog":"Reading local device status performs no control action."} -->

#### Scenario: Keep remote program and Minion failure exit codes distinct

- **WHEN** the operator submits a valid local adb shell command or receives a Worker refusal
- **THEN** the wrapper uses the remote exit code for a completed program, 255 for Minion-side failure and 2 for bad arguments

[Source](../../../internal/cli/adb.go) · [TestAdbShellExitCodes](../../../internal/cli/adb_test.go)

<!-- transition {"id":"cli-device-and-files.adb-exit","from":"cli-device-and-files.adb-cli","to":"cli-device-and-files.adb-cli","actor":"operator","event":"run-adb-shell","outcome":"rendered","stay":"Use the reported class to decide whether to correct input or inspect device readiness.","expect":{"remoteExitPreserved":true,"minionFailure":255,"invalidArgs":2},"source":["code:internal/cli/adb.go","cli:adb shell","op:adb_shell"],"test":"internal/cli/adb_test.go::TestAdbShellExitCodes","via":["test"],"logs":[],"noLog":"The client returns the existing result from the authorized local Worker."} -->

#### Scenario: Validate typed device input before the local Worker call

- **WHEN** the operator supplies an invalid key or input argument
- **THEN** the wrapper returns usage error before calling the Worker

[Source](../../../internal/cli/adb.go) · [TestAdbInputRefusedLocally](../../../internal/cli/adb_test.go)

<!-- transition {"id":"cli-device-and-files.adb-input","from":"cli-device-and-files.adb-cli","to":"cli-device-and-files.adb-cli","actor":"operator","event":"run-adb-input","outcome":"invalid","stay":"Use a supported typed input value.","expect":{"status":2,"workerCalls":0},"source":["code:internal/cli/adb.go","cli:adb input","op:adb_input"],"test":"internal/cli/adb_test.go::TestAdbInputRefusedLocally","via":["test"],"logs":[],"noLog":"Local argument validation occurs before the device operation."} -->

#### Scenario: Write a valid screenshot only inside the working folder

- **WHEN** the local adb transport returns screenshot bytes for a relative output path
- **THEN** the CLI publishes a valid PNG inside the working directory and leaves no output for invalid image data

[Source](../../../internal/cli/adb.go) · [TestAdbScreencapWritesInsideTheCwd](../../../internal/cli/adb_test.go)

<!-- transition {"id":"cli-device-and-files.adb-capture","from":"cli-device-and-files.adb-cli","to":"cli-device-and-files.adb-cli","actor":"operator","event":"run-adb-capture","outcome":"checked","stay":"Use a valid local path and repeat only by explicit request.","expect":{"outsideDestinationAccepted":false,"invalidPngPublished":false},"source":["code:internal/cli/adb.go","cli:adb screencap","op:adb_screencap"],"test":"internal/cli/adb_test.go::TestAdbScreencapWritesInsideTheCwd","via":["test"],"logs":[],"noLog":"The adapted screenshot read does not modify Android device state."} -->

#### Scenario: Report local readiness checks and permission gates

- **WHEN** the operator runs adb selftest
- **THEN** the output names the observed gate state and the actual local capability result

[Source](../../../internal/cli/adb_selftest.go) · [TestAdbSelftestGateReport](../../../internal/cli/adb_test.go)

<!-- transition {"id":"cli-device-and-files.adb-selftest","from":"cli-device-and-files.adb-cli","to":"cli-device-and-files.adb-cli","actor":"operator","event":"check-adb","outcome":"reported","stay":"Resolve the reported missing prerequisite before running a device operation.","expect":{"readinessGatesReported":true},"source":["code:internal/cli/adb_selftest.go","cli:adb selftest"],"paths":["internal/cli/adb.go"],"test":"internal/cli/adb_test.go::TestAdbSelftestGateReport","via":["test"],"logs":[],"noLog":"The fixture returns simulated device results. The command writes its local gate report with owner-only permissions."} -->

#### Scenario: Use the local Worker route for a compatible app job

- **WHEN** apps install supplies a suitable Worker target while the CLI has no direct Hub configuration
- **THEN** the app request goes to the local Worker using the target and intent supplied by the operator

[Source](../../../internal/cli/apps.go) · [TestAppsInstallWithoutAHubUsesTheLocalWorker](../../../internal/cli/apps_test.go)

<!-- transition {"id":"cli-device-and-files.app-local","from":"worker.ready","to":"cli-device-and-files.app-cli","actor":"operator","event":"open-local-app-install","outcome":"intent","expect":{"backend":"local"},"source":["code:internal/cli/apps.go","feature:app.install.forward"],"test":"internal/cli/apps_test.go::TestAppsInstallWithoutAHubUsesTheLocalWorker","via":["test"],"logs":[],"noLog":"The wrapper selects the local Worker. Its app job and eligibility are decided after selection."} -->
