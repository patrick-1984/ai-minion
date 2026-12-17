# Windows Worker User Supervisor Specification

## Purpose

The Windows Go Worker normally runs in the interactive user’s logon context through a user supervisor and authenticated named pipe. Compatibility code handles retirement of old services.

## Requirements

### Requirement: Install Windows startup under the current user

Windows setup SHALL refuse LocalSystem or an elevated startup context and verify the existing service and logon-entry state before replacing a running Worker. A successful replacement must respond for the selected state directory.

#### Scenario: Write the current user’s logon entry and launch

- **WHEN** an ordinary non-elevated user installs a Windows Worker with no legacy service conflict
- **THEN** setup writes the current user’s logon startup entry, launches its supervisor and waits for the local Worker endpoint

[Source](../../../internal/cli/worker_up_winuser.go) · [TestWorkerUpWindowsInstallsTheLogonAutostart](../../../internal/cli/worker_up_winuser_test.go)

<!-- transition {"id":"worker-windows-service.logon-install","from":"worker-windows-service.install","to":"worker-windows-service.supervised","actor":"operator","event":"install","outcome":"logon-started","entry":true,"requires":["logon-started","elevated","legacy-unverified","did-not-start"],"expect":{"registry_scope":"current-user","supervisor_started":true},"source":["code:internal/cli/worker_up_winuser.go"],"paths":["internal/worker/service/autostart_windows.go","internal/worker/service/supervisor_windows.go"],"test":"internal/cli/worker_up_winuser_test.go::TestWorkerUpWindowsInstallsTheLogonAutostart","via":["test"],"logs":[],"noLog":"The fixture records the Run entry, launcher and local status requests."} -->

#### Scenario: Refuse elevated or LocalSystem startup

- **WHEN** Windows setup runs from an elevated administrator terminal
- **THEN** the Worker refuses to start with that token and directs the caller to a normal terminal

[Source](../../../internal/cli/worker_up_winuser.go) · [TestWorkerUpWindowsRefusesAnElevatedPrompt](../../../internal/cli/worker_up_winuser_test.go)

<!-- transition {"id":"worker-windows-service.windows-elevated","from":"worker-windows-service.install","to":"worker-windows-service.install-refused","actor":"operator","event":"install","outcome":"elevated","end":true,"expect":{"new_worker_started":false,"normal_terminal_hint":true},"source":["code:internal/cli/worker_up_winuser.go"],"paths":["internal/worker/service/system_windows.go"],"test":"internal/cli/worker_up_winuser_test.go::TestWorkerUpWindowsRefusesAnElevatedPrompt","via":["test"],"logs":[],"noLog":"The command fixture observes refusal before launch."} -->

#### Scenario: Stop setup when the prior service cannot be queried

- **WHEN** Windows reports an error while querying the prior service during preflight
- **THEN** setup fails closed before saving new startup settings or launching the Worker

[Source](../../../internal/cli/worker_up_winuser.go) · [TestWorkerUpWindowsFailsClosedWhenTheServiceQueryFails](../../../internal/cli/worker_up_winuser_test.go)

<!-- transition {"id":"worker-windows-service.legacy-unverified","from":"worker-windows-service.install","to":"worker-windows-service.install-refused","actor":"operator","event":"install","outcome":"legacy-unverified","expect":{"registry_write":false,"worker_launched":false},"source":["code:internal/cli/worker_up_winuser.go"],"paths":["internal/worker/service/legacy.go"],"test":"internal/cli/worker_up_winuser_test.go::TestWorkerUpWindowsFailsClosedWhenTheServiceQueryFails","via":["test"],"logs":[],"noLog":"The fixture checks failed preflight and absence of startup writes."} -->

#### Scenario: Report that local readiness did not arrive

- **WHEN** the launcher starts but no Worker accepts local status before the startup deadline
- **THEN** the command reports a startup failure and identifies the local log for diagnosis

[Source](../../../internal/cli/worker_up_winuser.go) · [TestWorkerUpWindowsReportsAWorkerThatDoesNotStart](../../../internal/cli/worker_up_winuser_test.go)

<!-- transition {"id":"worker-windows-service.launch-timeout","from":"worker-windows-service.install","to":"worker-windows-service.install-refused","actor":"operator","event":"install","outcome":"did-not-start","expect":{"reported_started":false,"local_log_hint":true},"source":["code:internal/cli/worker_up_winuser.go"],"paths":["internal/cli/worker_launch.go"],"test":"internal/cli/worker_up_winuser_test.go::TestWorkerUpWindowsReportsAWorkerThatDoesNotStart","via":["test"],"logs":[],"noLog":"The fixture ends the configured polls without an answering Worker."} -->

#### Scenario: Keep the current process when the logon entry cannot be written

- **WHEN** the user wants to replace a running Worker but cannot update the user Run key
- **THEN** setup fails before signaling the current Worker to stop

[Source](../../../internal/cli/worker_up_winuser.go) · [TestWorkerUpWindowsChecksTheRunKeyBeforeStopping](../../../internal/cli/worker_up_winuser_test.go)

<!-- transition {"id":"worker-windows-service.preflight-run-key","from":"worker-windows-service.supervised","to":"worker-windows-service.supervised","actor":"operator","event":"replace","outcome":"registry-refused","stay":"The current Worker can continue while the registry policy is corrected.","requires":["registry-refused","replaced","wrong-state"],"expect":{"old_worker_stopped":false,"new_entry_written":false},"source":["code:internal/cli/worker_up_winuser.go"],"paths":["internal/worker/service/autostart_windows.go"],"test":"internal/cli/worker_up_winuser_test.go::TestWorkerUpWindowsChecksTheRunKeyBeforeStopping","via":["test"],"logs":[],"noLog":"The test checks the ordering of preflight and stop requests."} -->

#### Scenario: Replace the old supervisor before starting another

- **WHEN** a Windows user replaces a Worker whose supervisor is still running or backing off
- **THEN** setup signals the old supervisor and waits for it to leave before starting the new process

[Source](../../../internal/cli/worker_up_winuser.go) · [TestWorkerUpWindowsWaitsForTheOldSupervisor](../../../internal/cli/worker_up_winuser_test.go)

<!-- transition {"id":"worker-windows-service.replace-supervisor","from":"worker-windows-service.supervised","to":"worker-windows-service.supervised","actor":"operator","event":"replace","outcome":"replaced","stay":"The new supervisor owns startup for this user.","expect":{"old_supervisor_exits_before_launch":true},"source":["code:internal/cli/worker_up_winuser.go"],"paths":["internal/worker/service/supervisor_windows.go"],"test":"internal/cli/worker_up_winuser_test.go::TestWorkerUpWindowsWaitsForTheOldSupervisor","via":["test"],"logs":[],"noLog":"The mock local owner and supervisor track the replacement sequence."} -->

#### Scenario: Reject readiness from a different Worker directory

- **WHEN** the newly polled local pipe answers for another state directory
- **THEN** setup refuses to report the requested profile ready

[Source](../../../internal/cli/worker_up_winuser.go) · [TestWorkerUpWindowsChecksTheStateDirectoryOfTheAnsweringWorker](../../../internal/cli/worker_up_winuser_test.go)

<!-- transition {"id":"worker-windows-service.wrong-state","from":"worker-windows-service.supervised","to":"worker-windows-service.install-refused","actor":"operator","event":"replace","outcome":"wrong-state","expect":{"other_profile_accepted":false},"source":["code:internal/cli/worker_up_winuser.go"],"paths":["internal/worker/agent/status_local.go"],"test":"internal/cli/worker_up_winuser_test.go::TestWorkerUpWindowsChecksTheStateDirectoryOfTheAnsweringWorker","via":["test"],"logs":[],"noLog":"The fixture supplies a valid response for a different directory."} -->

#### Scenario: Stop a supervisor even while its Worker is between runs

- **WHEN** the operator stops a Windows Worker while its supervisor backs off and there is no answering Worker pipe
- **THEN** the command signals the supervisor directly and the pending restart is stopped

[Source](../../../internal/cli/worker_down.go) · [TestWorkerDownStopsTheSupervisorDuringBackoff](../../../internal/cli/worker_down_test.go)

<!-- transition {"id":"worker-windows-service.stop-backoff","from":"worker-windows-service.supervised","to":"worker-windows-service.supervisor-stopped","actor":"operator","event":"stop","outcome":"stopped","end":true,"expect":{"stop_signal_sent":true,"pipe_required":false},"source":["code:internal/cli/worker_down.go"],"paths":["internal/worker/service/supervisor_windows.go"],"test":"internal/cli/worker_down_test.go::TestWorkerDownStopsTheSupervisorDuringBackoff","via":["test"],"logs":[],"noLog":"The test verifies the supervisor stop signal without a local pipe."} -->
