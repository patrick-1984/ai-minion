# Local Android device control Specification

## Purpose

Device control is a separate, optional local capability. An enabled local bridge does not turn a remote Hub or a shared terminal into a device console.

## Requirements

### Requirement: Restrict active device control to a dedicated local Worker

Shell, input and screenshot operations SHALL require a local caller, Android support, an enabled bridge and the unshared mode. The authorized Hub path SHALL be limited to status and disable. It SHALL NOT remotely enable this bridge.

#### Scenario: Attach the local service

- **WHEN** the Android supervisor provides a device-control bridge for this Worker launch
- **THEN** the Worker can report its state locally. A configured service may still be disabled or unavailable.

[Source](../../../internal/worker/agent/exec_adb.go) · [TestDeviceControlInLocalStatus](../../../internal/worker/agent/exec_adb_test.go)

<!-- transition {"id":"worker-device-control.attach","from":"worker.ready","to":"worker-device-control.attached","actor":"worker","event":"attach-control","outcome":"available","expect":{"localStatus":true},"source":["code:internal/worker/agent/exec_adb.go","worker:devctl"],"paths":["internal/worker/devctl/service.go"],"test":"internal/worker/agent/exec_adb_test.go::TestDeviceControlInLocalStatus","via":["test"],"logs":[],"noLog":"The passive local Worker summary is separate from an explicit status call."} -->

#### Scenario: Reject a remote shell request

- **WHEN** a Hub-originated request asks to run a shell command
- **THEN** the Worker refuses the request before using the bridge.

[Source](../../../internal/worker/agent/exec_adb.go) · [TestAdbShellRefusedFromTheHub](../../../internal/worker/agent/exec_adb_test.go)

<!-- transition {"id":"worker-device-control.remote","from":"worker-device-control.attached","to":"worker-device-control.attached","actor":"worker","event":"request","outcome":"remote","stay":"An authorized operator can inspect or disable the feature.","requires":["remote","status","local","bad-input"],"expect":{"forwarded":false},"source":["code:internal/worker/agent/exec_adb.go","op:adb_shell","cli:adb_shell"],"test":"internal/worker/agent/exec_adb_test.go::TestAdbShellRefusedFromTheHub","via":["test"],"logs":[],"noLog":"The origin filter returns before the local bridge call."} -->

#### Scenario: Inspect availability

- **WHEN** an authorized Hub caller requests device status
- **THEN** the Worker reports the bridge state and sharing restrictions. Status cannot turn on device control.

[Source](../../../internal/worker/agent/exec_adb.go) · [TestAdbStatusAndDisableFromTheHub](../../../internal/worker/agent/exec_adb_test.go)

<!-- transition {"id":"worker-device-control.status","from":"worker-device-control.attached","to":"worker-device-control.attached","actor":"worker","event":"request","outcome":"status","stay":"Status leaves the existing mode in place.","expect":{"enabledByRequest":false},"source":["code:internal/worker/agent/exec_adb.go","op:adb_status","web:GET /w/{worker}/device-control","cli:adb_status"],"paths":["internal/worker/devctl/service.go"],"test":"internal/worker/agent/exec_adb_test.go::TestAdbStatusAndDisableFromTheHub","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Relay an authorized local operation

- **WHEN** a local caller on an unshared enabled Android Worker requests shell output
- **THEN** the Worker forwards the stream through the bridge and preserves the command exit status.

[Source](../../../internal/worker/agent/exec_adb.go) · [TestAdbShellStreamsOutputLocally](../../../internal/worker/agent/exec_adb_test.go)

<!-- transition {"id":"worker-device-control.run","from":"worker-device-control.attached","to":"worker-device-control.streaming","actor":"worker","event":"request","outcome":"local","expect":{"localOnly":true,"exitStatusPreserved":true},"source":["code:internal/worker/agent/exec_adb.go"],"paths":["internal/worker/devctl/service.go"],"test":"internal/worker/agent/exec_adb_test.go::TestAdbShellStreamsOutputLocally","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Reject an invalid input action

- **WHEN** the local input request contains unsupported arguments
- **THEN** the Worker fails validation before sending input to the bridge.

[Source](../../../internal/worker/agent/exec_adb.go) · [TestAdbInputValidatedBeforeSending](../../../internal/worker/agent/exec_adb_test.go)

<!-- transition {"id":"worker-device-control.input","from":"worker-device-control.attached","to":"worker-device-control.attached","actor":"worker","event":"request","outcome":"bad-input","stay":"A valid local request may be submitted separately.","expect":{"sent":false},"source":["code:internal/worker/agent/exec_adb.go","op:adb_input","cli:adb_input"],"test":"internal/worker/agent/exec_adb_test.go::TestAdbInputValidatedBeforeSending","via":["test"],"logs":[],"noLog":"Argument validation precedes accepted bridge operations."} -->

#### Scenario: Bound the screenshot relay

- **WHEN** the local caller obtains a screenshot larger than one bridge chunk
- **THEN** the bridge streams chunks and reconstructs the complete image without placing it in the audit record.

[Source](../../../internal/worker/devctl/service.go) · [TestLargeScreencapStreamsInChunks](../../../internal/worker/devctl/service_test.go)

<!-- transition {"id":"worker-device-control.image","from":"worker-device-control.attached","to":"worker-device-control.attached","actor":"worker","event":"capture","outcome":"chunks","stay":"The completed local capture leaves control available.","expect":{"chunked":true,"imageLogged":false},"source":["code:internal/worker/devctl/service.go","op:adb_screencap","cli:adb_screencap"],"paths":["internal/worker/devctl/audit.go"],"test":"internal/worker/devctl/service_test.go::TestLargeScreencapStreamsInChunks","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Preserve operational evidence without content

- **WHEN** a device operation finishes
- **THEN** the local record identifies operation class, caller, session, timing, transport and result. No command, output, screenshot or pairing material appears in the audit entry.

[Source](../../../internal/worker/devctl/audit.go) · [TestAuditRedaction](../../../internal/worker/devctl/service_test.go)

<!-- transition {"id":"worker-device-control.log","from":"worker-device-control.streaming","to":"worker-device-control.attached","actor":"worker","event":"finish","outcome":"recorded","expect":{"contentLogged":false},"source":["code:internal/worker/devctl/audit.go"],"paths":["internal/worker/devctl/service.go"],"test":"internal/worker/devctl/service_test.go::TestAuditRedaction","via":["test"],"logs":["shell@device-audit"]} -->

### Requirement: Stop streams on disable or sharing

The Worker SHALL guard a share-mode change while device control is enabled. If a change bypasses that guard, the service SHALL disable control when it observes sharing. Disable SHALL cancel active streams and request bridge shutdown.

#### Scenario: Refuse sharing while control is active

- **WHEN** an operator attempts to make the dedicated Worker shared with the bridge active
- **THEN** the guarded change is refused. The existing share mode is preserved.

[Source](../../../internal/worker/agent/exec_adb.go) · [TestShareSetRefusedWhileDeviceControlIsOn](../../../internal/worker/agent/exec_adb_test.go)

<!-- transition {"id":"worker-device-control.guard","from":"worker-device-control.attached","to":"worker-device-control.attached","actor":"worker","event":"share","outcome":"refused","stay":"Disable control before changing the sharing mode.","expect":{"shareModeChanged":false},"source":["code:internal/worker/agent/exec_adb.go"],"paths":["internal/worker/devctl/service.go"],"test":"internal/worker/agent/exec_adb_test.go::TestShareSetRefusedWhileDeviceControlIsOn","via":["test"],"logs":[],"noLog":"The sharing guard refuses before committing the change.","requires":["refused","revoked"]} -->

#### Scenario: React to a sharing change outside the guard

- **WHEN** the periodic watcher observes a committed mode other than none
- **THEN** the service disables control even though its normal guard did not see the change.

[Source](../../../internal/worker/devctl/service.go) · [TestWatchDisablesWhenSharedBehindItsBack](../../../internal/worker/devctl/service_test.go)

<!-- transition {"id":"worker-device-control.watch","from":"worker-device-control.attached","to":"worker-device-control.disabled","actor":"worker","event":"share","outcome":"revoked","end":true,"expect":{"enabled":false},"source":["code:internal/worker/devctl/service.go"],"test":"internal/worker/devctl/service_test.go::TestWatchDisablesWhenSharedBehindItsBack","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Close in-flight streams

- **WHEN** the user or an authorized Hub action disables control while a request is running
- **THEN** tracked streams are cancelled and the bridge is asked to disable.

[Source](../../../internal/worker/devctl/service.go) · [TestDisableClosesStreams](../../../internal/worker/devctl/service_test.go)

<!-- transition {"id":"worker-device-control.disable","from":"worker-device-control.streaming","to":"worker-device-control.disabled","actor":"worker","event":"disable","outcome":"closed","expect":{"activeStreams":0},"source":["code:internal/worker/devctl/service.go","op:adb_disable","web:POST /w/{worker}/device-control","cli:adb_disable"],"paths":["internal/worker/agent/exec_adb.go"],"test":"internal/worker/devctl/service_test.go::TestDisableClosesStreams","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->
