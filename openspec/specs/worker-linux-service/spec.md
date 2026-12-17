# Linux Worker Installation and Supervision Specification

## Purpose

Linux can launch the Go Worker from a systemd user unit, a system unit bound to a selected account, or a login-started process when systemd is absent.

## Requirements

### Requirement: Install and verify the intended Linux service

A Linux setup SHALL select the appropriate service scope, keep the target user and state directory consistent, and verify a sustained manager state before reporting the unit running.

#### Scenario: Install a system unit for the selected Unix user

- **WHEN** the operator runs Worker setup through sudo on a host with systemd and selects the invoking user’s Worker
- **THEN** the system service uses the selected account and saved settings, and the service manager starts and checks the corresponding unit

[Source](../../../internal/cli/worker_up.go) · [TestWorkerUpSystemServiceUnderSudo](../../../internal/cli/worker_up_test.go)

<!-- transition {"id":"worker-linux-service.install-system","from":"worker-linux-service.install","to":"worker-linux-service.unit-running","actor":"operator","event":"install","outcome":"system-unit","entry":true,"requires":["system-unit","user-unit","no-systemd"],"expect":{"target_account_preserved":true,"unit_scope":"system"},"source":["code:internal/cli/worker_up.go"],"paths":["internal/worker/service/systemd.go","internal/worker/service/target.go","deploy/systemd/minion-worker@.service"],"test":"internal/cli/worker_up_test.go::TestWorkerUpSystemServiceUnderSudo","via":["test"],"logs":[],"noLog":"The fixture inspects the generated unit, target and manager calls."} -->

#### Scenario: Install and verify a user unit without sudo

- **WHEN** the non-root operator uses the systemd user manager and the required user session is available
- **THEN** setup enables and starts the user unit under that account and waits for active state

[Source](../../../internal/worker/service/systemd.go) · [TestWorkerUpUserServiceWithoutSudo](../../../internal/cli/worker_up_test.go)

<!-- transition {"id":"worker-linux-service.install-user","from":"worker-linux-service.install","to":"worker-linux-service.unit-running","actor":"operator","event":"install","outcome":"user-unit","expect":{"unit_scope":"user","active_verified":true},"source":["code:internal/worker/service/systemd.go"],"paths":["internal/cli/worker_up.go"],"test":"internal/cli/worker_up_test.go::TestWorkerUpUserServiceWithoutSudo","via":["test"],"logs":[],"noLog":"The mock manager verifies user-scope commands and status."} -->

#### Scenario: Start the background Worker when no manager is available

- **WHEN** Linux setup completes on a host without a service manager
- **THEN** after the configuration and preparation steps it launches the background Worker and installs the login startup path

[Source](../../../internal/cli/worker_up.go) · [TestWorkerUpWithoutServiceManagerStartsAfterEnrollmentAndSave](../../../internal/cli/worker_up_test.go)

<!-- transition {"id":"worker-linux-service.fallback","from":"worker-linux-service.install","to":"worker-linux-service.login-running","actor":"operator","event":"install","outcome":"no-systemd","expect":{"service_manager_used":false,"background_started_after_save":true},"source":["code:internal/cli/worker_up.go","cli:worker install-login"],"paths":["internal/cli/worker_login_linux.go"],"test":"internal/cli/worker_up_test.go::TestWorkerUpWithoutServiceManagerStartsAfterEnrollmentAndSave","via":["test"],"logs":[],"noLog":"The fixture observes setup order and the background launch."} -->

#### Scenario: Pin a nondefault state directory in the service

- **WHEN** the selected Worker profile uses a custom state directory
- **THEN** the system unit’s user-specific configuration points to the same directory where setup wrote the profile

[Source](../../../internal/worker/service/systemd.go) · [TestWorkerUpServiceUsesACustomStateDirAndPinsItInTheService](../../../internal/cli/worker_up_test.go)

<!-- transition {"id":"worker-linux-service.system-state-pin","from":"worker-linux-service.unit-running","to":"worker-linux-service.unit-running","actor":"operator","event":"pin-state","outcome":"pinned","stay":"Future launches keep using the selected location.","expect":{"unit_state_matches_saved_state":true},"source":["code:internal/worker/service/systemd.go"],"paths":["internal/cli/worker_up_state.go"],"test":"internal/cli/worker_up_test.go::TestWorkerUpServiceUsesACustomStateDirAndPinsItInTheService","via":["test"],"logs":[],"noLog":"The fixture reads the generated service configuration."} -->

#### Scenario: Replace a foreground Worker with the managed unit

- **WHEN** an operator switches an existing foreground Worker to systemd under the same owner
- **THEN** setup stops the foreground instance and transitions to a unit for that profile

[Source](../../../internal/cli/worker_up_migrate.go) · [TestWorkerUpMigratesForegroundToSystemd](../../../internal/cli/worker_up_migrate_unix_test.go)

<!-- transition {"id":"worker-linux-service.systemd-migrate","from":"worker-linux-service.login-running","to":"worker-linux-service.unit-running","actor":"operator","event":"migrate","outcome":"systemd","expect":{"foreground_stopped":true,"matching_unit_started":true},"source":["code:internal/cli/worker_up_migrate.go"],"paths":["internal/worker/service/systemd.go","internal/cli/worker_up.go"],"test":"internal/cli/worker_up_migrate_unix_test.go::TestWorkerUpMigratesForegroundToSystemd","via":["test"],"logs":[],"noLog":"The test records the old-instance stop before service installation."} -->

#### Scenario: Start once at login without shell job output

- **WHEN** a supported Linux interactive shell reads the installed login block
- **THEN** the block starts the Worker in the background without shell job-control messages

[Source](../../../internal/cli/worker_login_linux.go) · [TestLoginBlockInteractiveShellsPrintNoJobs](../../../internal/cli/worker_login_shell_linux_test.go)

<!-- transition {"id":"worker-linux-service.login-silent","from":"worker-linux-service.login-running","to":"worker-linux-service.login-running","actor":"operator","event":"login","outcome":"silent","stay":"The Worker remains background-supervised by its launch path.","expect":{"job_lines":0},"source":["code:internal/cli/worker_login_linux.go"],"test":"internal/cli/worker_login_shell_linux_test.go::TestLoginBlockInteractiveShellsPrintNoJobs","via":["test"],"logs":[],"noLog":"The shell fixture captures terminal output."} -->

#### Scenario: Reject a service that briefly reports active and then fails

- **WHEN** a newly started unit reports active but fails the sustained readiness check
- **THEN** the installer reports failure with the journal diagnostic location rather than claiming success

[Source](../../../internal/worker/service/systemd.go) · [TestInstallSystemdCrashLoopIsNotActive](../../../internal/worker/service/systemd_test.go)

<!-- transition {"id":"worker-linux-service.systemd-crash-loop","from":"worker-linux-service.unit-running","to":"worker-linux-service.unit-failure","actor":"operator","event":"verify-unit","outcome":"failed","end":true,"expect":{"reported_running":false,"journal_hint":true},"source":["code:internal/worker/service/systemd.go"],"test":"internal/worker/service/systemd_test.go::TestInstallSystemdCrashLoopIsNotActive","via":["test"],"logs":[],"noLog":"The simulated manager sequences its active and failed states."} -->

#### Scenario: Report when the user service cannot persist after logout

- **WHEN** the user unit can be configured but setup cannot enable required lingering
- **THEN** the command exposes the missing prerequisite and its repair command

[Source](../../../internal/worker/service/systemd.go) · [TestWorkerUpUserServiceLingerMissingPrintsTheCommandAndFails](../../../internal/cli/worker_up_test.go)

<!-- transition {"id":"worker-linux-service.linger","from":"worker-linux-service.install","to":"worker-linux-service.linger-unavailable","actor":"operator","event":"install-linger","outcome":"requires-action","end":true,"expect":{"success":false,"linger_command_reported":true},"source":["code:internal/worker/service/systemd.go"],"paths":["internal/cli/worker_up.go"],"test":"internal/cli/worker_up_test.go::TestWorkerUpUserServiceLingerMissingPrintsTheCommandAndFails","via":["test"],"logs":[],"noLog":"The CLI test checks the failure message and actions attempted."} -->

#### Scenario: Start the correct installed systemd unit

- **WHEN** an operator restarts a Worker that has an installed user or system unit
- **THEN** the start command asks the matching manager for that unit and uses the selected user or system scope

[Source](../../../internal/cli/worker_start.go) · [TestStartLinuxUserAndSystemUnit](../../../internal/cli/worker_start_test.go)

<!-- transition {"id":"worker-linux-service.installed-start","from":"worker-linux-service.unit-running","to":"worker-linux-service.unit-running","actor":"operator","event":"start-unit","outcome":"selected","stay":"The selected unit remains the profile’s configured startup path.","expect":{"scope_matches_installed_unit":true},"source":["code:internal/cli/worker_start.go","cli:worker start"],"paths":["internal/worker/service/systemd.go"],"test":"internal/cli/worker_start_test.go::TestStartLinuxUserAndSystemUnit","via":["test"],"logs":[],"noLog":"The runner fixture checks the systemctl arguments."} -->

#### Scenario: Give the privileged stop command for a system unit

- **WHEN** an unprivileged operator requests stop while a system-managed Worker is running
- **THEN** the command identifies the intended system unit and reports the sudo stop command instead of assuming it stopped

[Source](../../../internal/cli/worker_down.go) · [TestWorkerDownPrintsTheSudoCommandForASystemService](../../../internal/cli/worker_down_test.go)

<!-- transition {"id":"worker-linux-service.stop-system","from":"worker-linux-service.unit-running","to":"worker-linux-service.stop-command-shown","actor":"operator","event":"stop-unit","outcome":"needs-privilege","end":true,"expect":{"privileged_command_reported":true,"stop_claimed":false},"source":["code:internal/cli/worker_down.go","cli:worker down"],"paths":["internal/worker/service/systemd.go"],"test":"internal/cli/worker_down_test.go::TestWorkerDownPrintsTheSudoCommandForASystemService","via":["test"],"logs":[],"noLog":"The test reads the operator-facing stop instruction."} -->

#### Scenario: Refuse an archive with a mismatching digest

- **WHEN** the Linux installer downloads an archive whose digest differs from its expected checksums
- **THEN** installation fails before the binary is written or the Worker join runs

[Source](../../../deploy/install.sh) · [install_test.sh](../../../deploy/install_test.sh)

<!-- transition {"id":"worker-linux-service.archive-integrity","from":"worker-linux-service.archive-install","to":"worker-linux-service.archive-refused","actor":"operator","event":"verify-archive","outcome":"digest-mismatch","entry":true,"end":true,"expect":{"binary_written":false,"join_started":false},"source":["code:deploy/install.sh"],"test":"deploy/install_test.sh","via":["test"],"logs":[],"noLog":"The shell fixture checks failure and the destination filesystem."} -->
