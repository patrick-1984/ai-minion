# ESP32 Thin Worker adapter Specification

## Purpose

The ESP32 adapter runs the Thin Worker with device-local configuration, network and persistent state. It serves bounded console, log and optional serial sessions through the current Hub connection.

## Requirements

### Requirement: Use device-local state, connection prerequisites and bounded resources

The device SHALL initialise its dedicated persistent state and network before running the native Thin Worker task, wait for a configured Hub and usable wall clock, and preserve its identity partition across an application-only flash.

#### Scenario: Device boots from its dedicated Minion state partition

- **WHEN** the ESP32 boots with its dedicated Minion partition available
- **THEN** it initializes local configuration, starts the networking path and then can start the configured Worker task.

[Source](../../../clients/esp32/main/app_main.c) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-esp32.boot-state","from":"thin-worker-esp32.device-boot","to":"thin-worker-esp32.device-ready","actor":"device","event":"boot","outcome":"ready","entry":true,"requires":["ready","invalid-state"],"expect":{"workerTaskStarted":true},"source":["code:clients/esp32/main/app_main.c"],"paths":["clients/esp32/main/cfg.c","clients/esp32/partitions.csv"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"This source path prepares the local device and does not create an enrollment."} -->

#### Scenario: Missing or broken state partition prevents the Worker task

- **WHEN** device startup cannot initialise its Minion state partition
- **THEN** the local startup diagnostic reports the failure and the Worker task does not start.

[Source](../../../clients/esp32/main/app_main.c) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-esp32.invalid-state","from":"thin-worker-esp32.device-boot","to":"thin-worker-esp32.state-refused","actor":"device","event":"boot","outcome":"invalid-state","end":true,"expect":{"workerTaskStarted":false,"stateDiagnosticPresent":true},"source":["code:clients/esp32/main/app_main.c"],"paths":["clients/esp32/main/cfg.c"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"No Hub operation starts because the machine lacks usable local state."} -->

#### Scenario: Connection waits for a usable device clock

- **WHEN** the Worker has a Hub URL but no sufficiently valid wall clock
- **THEN** it waits instead of initiating a certificate-dependent connection.

[Source](../../../clients/esp32/main/net.c) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-esp32.wait-clock","from":"thin-worker-esp32.device-ready","to":"thin-worker-esp32.time-wait","actor":"device","event":"start-work-connection","outcome":"wait-for-time","expect":{"connectionStarted":false,"clockRequired":true},"source":["code:clients/esp32/main/net.c"],"paths":["clients/esp32/main/platform.c","clients/core/mt_worker.c"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"The connection guard waits before the Hub gets an enrollment attempt."} -->

#### Scenario: Delayed network time may use the persisted time floor

- **WHEN** the network is up, time synchronization has not answered after 30 seconds, and a valid time floor exists
- **THEN** the adapter sets the wall clock to the remembered floor and schedules a fresh network generation.

[Source](../../../clients/esp32/main/net.c) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-esp32.time-floor","from":"thin-worker-esp32.time-wait","to":"thin-worker-esp32.device-ready","actor":"device","event":"restore-clock","outcome":"floor","expect":{"fallbackAtSeconds":30,"clockFloorApplied":true},"source":["code:clients/esp32/main/net.c"],"paths":["clients/esp32/main/cfg.c"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"The local time transition emits a device diagnostic and performs no local enrollment write."} -->

#### Scenario: Successful network time synchronization enables current certificate checks

- **WHEN** network time synchronization delivers a usable time to the device
- **THEN** the Worker's clock is available for certificate validation and the floor can be persisted.

[Source](../../../clients/esp32/main/net.c) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-esp32.sync-clock","from":"thin-worker-esp32.time-wait","to":"thin-worker-esp32.device-ready","actor":"device","event":"restore-clock","outcome":"synchronized","requires":["floor","synchronized"],"expect":{"connectionClockAvailable":true},"source":["code:clients/esp32/main/net.c"],"paths":["clients/esp32/main/platform.c"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"The time setting is local to the device."} -->

#### Scenario: Serial console stages an eligible invitation

- **WHEN** an operator physically enters a valid small-device invitation on the local serial console
- **THEN** the device records it privately for the Worker to consume when Hub, network and clock are ready.

[Source](../../../clients/esp32/main/cmds.c) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-esp32.device-join","from":"thin-worker-esp32.device-ready","to":"thin-worker-esp32.device-staged","actor":"local-operator","event":"submit-device-invitation","outcome":"staged","expect":{"invitationStored":true,"secretEchoed":false},"source":["code:clients/esp32/main/cmds.c"],"paths":["clients/esp32/main/cfg.c","clients/core/mt_worker.c"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"The local result reports only that the invitation was accepted."} -->

#### Scenario: Ready device consumes the staged invitation

- **WHEN** the configured Hub is reachable and usable wall time is available to the staged ESP32 Worker
- **THEN** the core can persist the verified welcome and remove the staged invitation.

[Source](../../../clients/esp32/main/app_main.c) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-esp32.device-enrollment","from":"thin-worker-esp32.device-staged","to":"thin.enrolled","actor":"device","event":"complete-device-enrollment","outcome":"paired","expect":{"pendingWorkerEnrolled":true,"stagedInvitePresent":false},"source":["code:clients/esp32/main/app_main.c"],"paths":["clients/esp32/main/cfg.c","clients/core/mt_worker.c"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"The workflow uses a private invitation rather than displaying its value."} -->

#### Scenario: Application-only replacement preserves the device state partition

- **WHEN** an application image is written to the configured factory application address without erasing the separate Minion state partition
- **THEN** the partition holding enrollment and settings lies outside the application range.

[Source](../../../clients/esp32/partitions.csv) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-esp32.flash-layout","from":"thin-worker-esp32.device-ready","to":"thin-worker-esp32.device-ready","actor":"operator","event":"replace-device-application","outcome":"preserved-range","stay":"The same state partition is available after the app replacement.","expect":{"appOffset":"0x10000","stateOffset":"0x3f0000","regionsOverlap":false},"source":["code:clients/esp32/partitions.csv"],"paths":["clients/esp32/sdkconfig.defaults","clients/esp32/main/cfg.c"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"The address comparison inspects the flash layout without executing a flash."} -->

#### Scenario: Device configures bounded operation and record resources

- **WHEN** the ESP32 Worker task initialises its portable core
- **THEN** it configures a 2 KiB operation frame buffer, 8 KiB result buffer, four streams and 16 cached write outcomes.

[Source](../../../clients/esp32/main/app_main.c) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-esp32.bounded","from":"thin-worker-esp32.device-ready","to":"thin-worker-esp32.device-ready","actor":"device","event":"configure-device-capacity","outcome":"bounded","stay":"The configured limits continue to apply on reconnect.","expect":{"frameBufferBytes":2048,"resultBufferBytes":8192,"streamSlots":4,"replayEntries":16},"source":["code:clients/esp32/main/app_main.c"],"paths":["clients/core/mt_worker.c"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"These are source-defined capacity values, with no side effect claimed by the capacity read."} -->

### Requirement: Keep administrative actions local and constrain hardware access

The device SHALL expose the console and read-only log and enable its optional serial bridge only when configured. It SHALL refuse remote administrative configuration and reject unavailable or reserved pins. Pin permission and local presence SHALL be checked at the relevant adapter boundary.

#### Scenario: Console and read-only log are always prepared, with serial optional

- **WHEN** the adapter initializes its session definitions
- **THEN** it prepares command console and read-only log sessions and adds the serial bridge only when enabled with local configuration.

[Source](../../../clients/esp32/main/sessions.c) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-esp32.session-list","from":"thin.connected","to":"thin.connected","actor":"device","event":"publish-device-sessions","outcome":"advertised","stay":"Session availability follows the loaded local configuration.","expect":{"consolePresent":true,"logReadOnly":true,"uartOptional":true},"source":["code:clients/esp32/main/sessions.c"],"paths":["clients/esp32/main/app_main.c"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"Advertising the existing session set makes no identity change."} -->

#### Scenario: Remote console cannot change Hub, credentials or identity configuration

- **WHEN** a Hub console session asks to enroll, change connection configuration or perform factory reset
- **THEN** the remote handler reports local-console-only and does not apply the requested mutation.

[Source](../../../clients/esp32/main/cmds.c) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-esp32.remote-config-refused","from":"thin-worker-esp32.device-ready","to":"thin-worker-esp32.device-ready","actor":"remote-user","event":"change-device-configuration","outcome":"local-only","stay":"The remote session can still use functions expressly available through its console.","expect":{"configurationChanged":false,"localOnlyError":true},"source":["code:clients/esp32/main/cmds.c"],"paths":["clients/esp32/main/sessions.c"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"The local-presence check returns before committing the administrative request."} -->

#### Scenario: Pin use requires a board-supported allowed pin

- **WHEN** a device console requests a pin operation on a reserved, unsupported or unlisted pin
- **THEN** the pin guard reports refusal without applying output to that pin.

[Source](../../../clients/esp32/main/cmds.c) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-esp32.pin-guard","from":"thin-worker-esp32.device-ready","to":"thin-worker-esp32.device-ready","actor":"device","event":"check-pin-access","outcome":"refused","stay":"An eligible board-supported pin can pass a separate request.","requires":["refused","allowed"],"expect":{"pinOperationApplied":false},"source":["code:clients/esp32/main/cmds.c"],"paths":["clients/esp32/main/sessions.c"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"The pin guard returns before hardware output is attempted."} -->

#### Scenario: Eligible local pin configuration permits the checked operation class

- **WHEN** a valid supported pin is locally allowed and meets direction and any board-specific acknowledgment requirements
- **THEN** the common guard admits the pin for the requested operation class.

[Source](../../../clients/esp32/main/cmds.c) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-esp32.pin-allowed","from":"thin-worker-esp32.device-ready","to":"thin-worker-esp32.device-ready","actor":"device","event":"check-pin-access","outcome":"allowed","stay":"The command still applies its own interface limits.","expect":{"pinGuardAccepted":true},"source":["code:clients/esp32/main/cmds.c"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"The guard result only authorizes the operation and does not assert hardware output."} -->

#### Scenario: Explicit local reset removes Worker state and restarts

- **WHEN** the local operator executes the confirmed device factory-reset action
- **THEN** the device stops the current Worker before erasing its identity state and restarts. The full reset variant also erases device configuration.

[Source](../../../clients/esp32/main/cmds.c) · [README.md](../../../clients/esp32/README.md)

<!-- transition {"id":"thin-worker-esp32.reset","from":"thin-worker-esp32.device-ready","to":"thin-worker-esp32.device-boot","actor":"local-operator","event":"reset-device","outcome":"restarting","expect":{"stopBeforeErase":true,"restarted":true},"source":["code:clients/esp32/main/cmds.c"],"paths":["clients/esp32/main/cfg.c","clients/esp32/main/app_main.c"],"test":"clients/esp32/README.md","via":["manual"],"logs":[],"noLog":"The local reset does not directly tell the Hub to remove its previous Worker record."} -->
