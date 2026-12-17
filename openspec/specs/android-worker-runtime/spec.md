# Android Worker App Lifecycle Specification

## Purpose

The Android app supervises its private native Worker and terminal server, exposes local status, and applies Android’s foreground, boot and power rules. Device approval and console access are still controlled independently.

## Requirements

### Requirement: Start and supervise the native pair in the app identity

The app SHALL keep the Worker and its terminal server in the app’s private execution context. It SHALL distinguish Worker unavailability, terminal server failure, and Hub connectivity.

#### Scenario: Start the Worker under the foreground service

- **WHEN** a configured Android Worker is requested by the user or restored under its saved policy, and Android permits foreground service start
- **THEN** the non-exported Worker service starts the native terminal server before launching a Worker against its ready private socket

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt) · [README.md](../../../android/README.md)

<!-- transition {"id":"android-worker-runtime.foreground","from":"android-worker-runtime.start","to":"android.running","actor":"operator","event":"start-worker","outcome":"running","entry":true,"expect":{"terminal_host":"managed-tmux","private_socket":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt","android:app/main/WorkerService"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/NativeWorker.kt","android/app/src/main/AndroidManifest.xml","internal/worker/agent/host_managed.go"],"test":"android/README.md","via":["manual"],"logs":[],"noLog":"The app lifecycle and setup guide anchor this scenario. On-device supervisor timing remains a manual probe."} -->

#### Scenario: Show an early or unavailable report as starting

- **WHEN** the app is running and the native Worker has not returned a usable status report
- **THEN** the UI reports starting and keeps the configured Hub address rather than describing the Worker as unconfigured

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/WorkerStatusLine.kt) · [unavailableOrEarlyStatusIsStartingNeverNotConfigured](../../../android/app/src/test/kotlin/cc/nasz/minion/WorkerStatusLineTest.kt)

<!-- transition {"id":"android-worker-runtime.early-status","from":"android.running","to":"android.running","actor":"app","event":"read-status","outcome":"starting","stay":"A usable native status report can update the view.","requires":["starting","verified","stale-link"],"expect":{"status":"starting","unconfigured_claimed":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/WorkerStatusLine.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt","android/app/src/main/kotlin/cc/nasz/minion/NativeWorker.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/WorkerStatusLineTest.kt::unavailableOrEarlyStatusIsStartingNeverNotConfigured","via":["test"],"logs":[],"noLog":"The Kotlin fixture checks the status classifier for absent and early replies."} -->

#### Scenario: Show Connected only for a recent verification

- **WHEN** the app reads a recent verified native Worker link
- **THEN** the status line reports Connected using that live evidence

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/WorkerStatusLine.kt) · [connectedAndRecentlyVerifiedIsConnected](../../../android/app/src/test/kotlin/cc/nasz/minion/WorkerStatusLineTest.kt)

<!-- transition {"id":"android-worker-runtime.verified-status","from":"android.running","to":"android.running","actor":"app","event":"read-status","outcome":"verified","stay":"The app continues refreshing status from the native Worker.","expect":{"status":"connected","recent_verification":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/WorkerStatusLine.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/WorkerStatusLineTest.kt::connectedAndRecentlyVerifiedIsConnected","via":["test"],"logs":[],"noLog":"The unit test checks the label against verified fixtures."} -->

#### Scenario: Show a stale link as reconnecting

- **WHEN** the native report still claims a connection but its last verification has aged out
- **THEN** the app reports reconnecting until current verification arrives

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/WorkerStatusLine.kt) · [connectedButNotVerifiedRecentlyIsReconnecting](../../../android/app/src/test/kotlin/cc/nasz/minion/WorkerStatusLineTest.kt)

<!-- transition {"id":"android-worker-runtime.stale-status","from":"android.running","to":"android.running","actor":"app","event":"read-status","outcome":"stale-link","stay":"A verified reconnect can restore the Connected state.","expect":{"status":"reconnecting","connected_claimed":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/WorkerStatusLine.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/WorkerStatusLineTest.kt::connectedButNotVerifiedRecentlyIsReconnecting","via":["test"],"logs":[],"noLog":"The classifier probe varies age while preserving the apparent connection flag."} -->

#### Scenario: Tie native child lifetime to the supervising app process

- **WHEN** the service launches a native program through its bundled launcher
- **THEN** the launcher arms parent-death termination, checks the expected parent before executing the absolute binary and refuses if it has already lost that parent

[Source](../../../android/native/launch.c) · [README.md](../../../android/native/README.md)

<!-- transition {"id":"android-worker-runtime.native-parent","from":"android.running","to":"android.running","actor":"app","event":"launch-child","outcome":"parent-bound","stay":"The supervisor can start a replacement native process after a recoverable failure.","expect":{"parent_rechecked":true,"absolute_program_required":true},"source":["code:android/native/launch.c"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/NativeWorker.kt","scripts/android/build-native.sh"],"test":"android/native/README.md","via":["manual"],"logs":[],"noLog":"This guarantee is supported by C source and packaged-executable verification. An Android parent-death execution probe remains open."} -->

#### Scenario: Record bounded evidence about a child process exit

- **WHEN** the supervised Worker or terminal server exits
- **THEN** the service records a bounded redacted error tail and can distinguish the exited child in local diagnostic state

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt) · [summaryKeepsTheLastLinesRedactedAndBounded](../../../android/app/src/test/kotlin/cc/nasz/minion/ExitEvidenceTest.kt)

<!-- transition {"id":"android-worker-runtime.child-exit","from":"android.running","to":"android.running","actor":"app","event":"observe-exit","outcome":"recorded","stay":"The supervisor can retry using its delayed restart path.","expect":{"diagnostic_tail_bounded":true,"credential_canary_present":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/NativeWorker.kt","android/app/src/main/kotlin/cc/nasz/minion/ExitEvidence.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/ExitEvidenceTest.kt::summaryKeepsTheLastLinesRedactedAndBounded","via":["test"],"logs":[],"noLog":"The test checks the redacted summary rather than running a real Android supervisor."} -->

### Requirement: Respect boot, power and explicit stop policy

The app SHALL apply saved startup and pause choices, handle restricted Android startup with bounded deferral, and hold a renewable wake lock only when its configured power policy permits it.

#### Scenario: Resume a configured Worker after boot when allowed

- **WHEN** the normal boot event arrives for a set-up Worker with automatic startup enabled
- **THEN** the app requests a foreground restart under the saved policy rather than dropping the Worker’s configuration

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt) · [bootStartsWheneverEnabled](../../../android/app/src/test/kotlin/cc/nasz/minion/AutostartTest.kt)

<!-- transition {"id":"android-worker-runtime.boot-auto","from":"android-worker-runtime.booted","to":"android-worker-runtime.start","actor":"android","event":"restore","outcome":"request-start","entry":true,"requires":["request-start","paused-by-owner"],"expect":{"autostart_requested":true,"requires_saved_config":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt","android:app/main/BootReceiver"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/Autostart.kt","android/app/src/main/AndroidManifest.xml"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AutostartTest.kt::bootStartsWheneverEnabled","via":["test"],"logs":[],"noLog":"The unit test evaluates startup policy. Android still determines whether it accepts the request."} -->

#### Scenario: Preserve an explicit stop during automatic retries

- **WHEN** an automatic retry occurs after the user deliberately stopped the Worker
- **THEN** the app leaves it stopped and does not reopen the foreground service for that retry

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/Autostart.kt) · [retryStartsUnlessStoppedByUser](../../../android/app/src/test/kotlin/cc/nasz/minion/AutostartTest.kt)

<!-- transition {"id":"android-worker-runtime.boot-disabled","from":"android-worker-runtime.booted","to":"android-worker-runtime.stopped","actor":"android","event":"restore","outcome":"paused-by-owner","end":true,"expect":{"automatic_restart":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/Autostart.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AutostartTest.kt::retryStartsUnlessStoppedByUser","via":["test"],"logs":[],"noLog":"The fixture checks the saved stop intent."} -->

#### Scenario: Bound the retry of an Android startup refusal

- **WHEN** the app needs to retry startup after Android refused a foreground service start
- **THEN** the app uses its defined bounded retry schedule and stops requesting after the limit

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/PowerPolicy.kt) · [startupRetryIsBounded](../../../android/app/src/test/kotlin/cc/nasz/minion/PowerPolicyTest.kt)

<!-- transition {"id":"android-worker-runtime.boot-deferred","from":"android-worker-runtime.booted","to":"android-worker-runtime.booted","actor":"app","event":"retry-start","outcome":"bounded","stay":"The eligible device can start later from its own app action.","expect":{"retry_count_bounded":true,"delay_bounded":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/PowerPolicy.kt","android:app/main/StartRetryReceiver"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt","android/app/src/main/AndroidManifest.xml"],"test":"android/app/src/test/kotlin/cc/nasz/minion/PowerPolicyTest.kt::startupRetryIsBounded","via":["test"],"logs":[],"noLog":"The policy fixture tests the retry schedule."} -->

#### Scenario: Acquire and renew a wake lock only for eligible service state

- **WHEN** the device is eligible under the Worker power policy and otherwise ready to stay connected
- **THEN** one wake lock can be acquired or renewed. A hard pause, stop or ineligible policy releases it

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt) · [keeperAcquiresRenewsAndReleasesBalanced](../../../android/app/src/test/kotlin/cc/nasz/minion/PowerPolicyTest.kt)

<!-- transition {"id":"android-worker-runtime.wake-lock","from":"android.running","to":"android.running","actor":"app","event":"evaluate-power","outcome":"applied","stay":"The service reevaluates its power eligibility when facts change.","expect":{"balanced_acquire_release":true,"one_active_lock":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/PowerPolicy.kt","android/app/src/main/AndroidManifest.xml"],"test":"android/app/src/test/kotlin/cc/nasz/minion/PowerPolicyTest.kt::keeperAcquiresRenewsAndReleasesBalanced","via":["test"],"logs":[],"noLog":"The fixture checks wake-lock operations with a fake handle."} -->

#### Scenario: Nudge reconnect for allowed network transitions

- **WHEN** the network becomes usable or an existing link becomes stale
- **THEN** the service can request a reconnect while rate-limiting repeated nudges and preserving the normal Worker reconnect fallback

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt) · [staleLinkWatchdogNudgesOnlyAStaleLinkAndIsDebounced](../../../android/app/src/test/kotlin/cc/nasz/minion/PowerPolicyTest.kt)

<!-- transition {"id":"android-worker-runtime.reconnect","from":"android.running","to":"android.running","actor":"app","event":"network-change","outcome":"debounced","stay":"The native Worker can reconnect through normal keepalive and backoff.","expect":{"stale_link_nudged":true,"duplicate_nudges_throttled":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/WorkerStatusLine.kt","android/app/src/main/kotlin/cc/nasz/minion/PowerPolicy.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/PowerPolicyTest.kt::staleLinkWatchdogNudgesOnlyAStaleLinkAndIsDebounced","via":["test"],"logs":[],"noLog":"The unit test measures the debounce decision."} -->

#### Scenario: Keep work pause and disconnect as separate actions

- **WHEN** the operator opens the pause controls for a running Android Worker
- **THEN** the UI offers the explicit actions allowed for the reported mode. Work pause can retain a live link, and unattended policy can restrict which pause actions appear

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/PauseControls.kt) · [separateCommandsFollowTheReportedMode](../../../android/app/src/test/kotlin/cc/nasz/minion/PauseControlsTest.kt)

<!-- transition {"id":"android-worker-runtime.pause-controls","from":"android.running","to":"android.running","actor":"operator","event":"choose-pause","outcome":"explicit","stay":"The controller refreshes actual mode after command completion.","expect":{"work_pause_distinct_from_disconnect":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/PauseControls.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/MainActivity.kt","android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt","android/app/src/main/kotlin/cc/nasz/minion/HubPolicy.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/PauseControlsTest.kt::separateCommandsFollowTheReportedMode","via":["test"],"logs":[],"noLog":"The unit test checks the available commands for each mode."} -->

#### Scenario: Keep resume available for an unattended Worker

- **WHEN** the Worker reports unattended policy and is already paused
- **THEN** the app hides unavailable pause actions and leaves the appropriate resume action available

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/PauseControls.kt) · [unattendedHasNoPauseButKeepsResume](../../../android/app/src/test/kotlin/cc/nasz/minion/PauseControlsTest.kt)

<!-- transition {"id":"android-worker-runtime.unattended-pause","from":"android.running","to":"android.running","actor":"operator","event":"inspect-unattended","outcome":"resume-available","stay":"The operator can still resume the prior paused state.","expect":{"pause_offered":false,"resume_offered":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/PauseControls.kt"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/MainActivity.kt","android/app/src/main/kotlin/cc/nasz/minion/HubPolicy.kt"],"test":"android/app/src/test/kotlin/cc/nasz/minion/PauseControlsTest.kt::unattendedHasNoPauseButKeepsResume","via":["test"],"logs":[],"noLog":"The unit test checks the visible control model."} -->

#### Scenario: Restore the configured Worker after package replacement

- **WHEN** Android replaces the Worker app package and the saved policy allows startup or the old run was interrupted
- **THEN** the package receiver requests the normal restore path for the same configuration

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/Autostart.kt) · [updateStartsWhenEnabledOrInterrupted](../../../android/app/src/test/kotlin/cc/nasz/minion/AutostartTest.kt)

<!-- transition {"id":"android-worker-runtime.upgrade-restore","from":"android-worker-runtime.booted","to":"android-worker-runtime.start","actor":"android","event":"package-replaced","outcome":"restore-requested","expect":{"normal_restore_requested":true},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/Autostart.kt","android:app/main/PackageReplacedReceiver"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt","android/app/src/main/AndroidManifest.xml"],"test":"android/app/src/test/kotlin/cc/nasz/minion/AutostartTest.kt::updateStartsWhenEnabledOrInterrupted","via":["test"],"logs":[],"noLog":"The test checks the package replacement policy across saved states."} -->

#### Scenario: Record locked boot and wait for normal startup

- **WHEN** Android delivers its locked-boot notification before the owner can unlock credential-protected state
- **THEN** the direct-boot receiver records timing in device-protected storage and leaves the normal Worker start to the ordinary boot path

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt) · [README.md](../../../android/README.md)

<!-- transition {"id":"android-worker-runtime.locked-boot","from":"android-worker-runtime.booted","to":"android-worker-runtime.booted","actor":"android","event":"locked-boot","outcome":"recorded","stay":"The normal boot receiver can restore the Worker after credential state is available.","expect":{"worker_started_before_unlock":false},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt","android:app/main/LockedBootReceiver"],"paths":["android/app/src/main/AndroidManifest.xml"],"test":"android/README.md","via":["manual"],"logs":[],"noLog":"The source defines direct-boot behavior. A physical pre-unlock boot test remains open."} -->

#### Scenario: Send eligible device facts on the current negotiated connection

- **WHEN** the native Worker attaches its current Android supervisor status to a connection that negotiated device status reporting
- **THEN** the Hub records the initial status and newer facts for that connection. If it disconnects, the retained facts become last known

[Source](../../../android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt) · [TestDiagThroughTheConnectHandler](../../../internal/hub/workers/diag_connect_test.go)

<!-- transition {"id":"android-worker-runtime.device-status","from":"android.running","to":"android-worker-runtime.device-status-read","actor":"worker","event":"report-device-status","outcome":"current-scope","end":true,"expect":{"status_during_connection":"live","status_after_disconnect":"last-known"},"source":["code:android/app/src/main/kotlin/cc/nasz/minion/WorkerService.kt","feature:android.status.v1"],"paths":["android/app/src/main/kotlin/cc/nasz/minion/DeviceStatus.kt","internal/worker/agent/mod_connector.go","internal/hub/workers/diag.go"],"test":"internal/hub/workers/diag_connect_test.go::TestDiagThroughTheConnectHandler","via":["test"],"logs":[],"noLog":"The transport fixture verifies initial facts, updates and offline last-known status."} -->

### Requirement: Respect policy on the managed terminal host

The embedded Worker SHALL apply the current Hub policy when using the managed terminal host.

#### Scenario: Use the hidden managed terminal host for policy-authorized context

- **WHEN** the native Worker runs with the Android managed host enabled and authorized session creation
- **THEN** it creates the session through the managed terminal host under the current Hub policy

[Source](../../../internal/worker/agent/mod_core.go) · [TestAndroidManagedWorkerCreatesSessionsUnderHubPolicy](../../../test/e2e/android_managed_unix_test.go)

<!-- transition {"id":"android-worker-runtime.native-managed-policy","from":"android.running","to":"android.running","actor":"worker","event":"managed-terminal","outcome":"policy-checked","stay":"The Android service can continue to supervise the private Worker and terminal.","expect":{"managed_creation_allowed":true},"source":["code:internal/worker/agent/mod_core.go"],"paths":["internal/worker/agent/host_managed.go","android/app/src/main/kotlin/cc/nasz/minion/NativeWorker.kt"],"test":"test/e2e/android_managed_unix_test.go::TestAndroidManagedWorkerCreatesSessionsUnderHubPolicy","via":["test"],"logs":[],"noLog":"The Go fixture exercises the managed policy on its isolated terminal host."} -->
