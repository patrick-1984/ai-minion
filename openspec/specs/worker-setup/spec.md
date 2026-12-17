# Worker Setup and Configuration Specification

## Purpose

The Worker CLI resolves a local profile, prepares enrollment and persistent settings, and hands startup to the chosen foreground, external supervisor or service path.

## Requirements

### Requirement: Prepare the selected Worker profile before startup

The setup command SHALL preserve the selected state directory and account, validate settings and run required pre-start hooks before altering the managed service. Secret inputs are transient.

#### Scenario: Save the profile for an external supervisor

- **WHEN** an operator runs Worker setup with configure-only
- **THEN** the command saves the resolved settings and returns without installing or starting a local service

[Source](../../../internal/cli/worker_up.go) · [TestWorkerUpConfigureOnlySavesSettingsWithoutStarting](../../../internal/cli/worker_up_configure_test.go)

<!-- transition {"id":"worker-setup.configure-only","from":"worker-setup.setup","to":"worker-setup.configured","actor":"operator","event":"up","outcome":"configured","entry":true,"requires":["configured","foreground","hook-refused"],"expect":{"config_saved":true,"service_started":false},"source":["code:internal/cli/worker_up.go","cli:worker up"],"paths":["internal/cli/worker_up_state.go","internal/cli/worker_up_summary.go"],"test":"internal/cli/worker_up_configure_test.go::TestWorkerUpConfigureOnlySavesSettingsWithoutStarting","via":["test"],"logs":[],"noLog":"The CLI harness checks written settings and service calls."} -->

#### Scenario: Run on the foreground terminal when requested

- **WHEN** the operator starts worker up with foreground and the required preparation succeeds
- **THEN** the command enters Worker run without touching a service manager

[Source](../../../internal/cli/worker_up.go) · [TestWorkerUpForegroundFlagRunsTheWorkerWithoutAService](../../../internal/cli/worker_up_test.go)

<!-- transition {"id":"worker-setup.foreground","from":"worker-setup.setup","to":"worker-setup.foreground","actor":"operator","event":"up","outcome":"foreground","end":true,"expect":{"foreground_runner_called":true,"service_installed":false},"source":["code:internal/cli/worker_up.go","setting:server"],"paths":["internal/cli/worker_run.go"],"test":"internal/cli/worker_up_test.go::TestWorkerUpForegroundFlagRunsTheWorkerWithoutAService","via":["test"],"logs":[],"noLog":"The CLI fixture inspects its foreground runner."} -->

#### Scenario: Leave the service untouched after pre-start failure

- **WHEN** a pre-start hook fails while Worker setup runs
- **THEN** the command reports the failure and makes no service change

[Source](../../../internal/cli/worker_up.go) · [TestWorkerUpFailedHookAbortsBeforeAnyServiceChange](../../../internal/cli/worker_up_test.go)

<!-- transition {"id":"worker-setup.pre-start-refusal","from":"worker-setup.setup","to":"worker-setup.setup-refused","actor":"operator","event":"up","outcome":"hook-refused","end":true,"expect":{"service_changed":false,"reported_error":true},"source":["code:internal/cli/worker_up.go"],"paths":["internal/worker/agent/runtime.go"],"test":"internal/cli/worker_up_test.go::TestWorkerUpFailedHookAbortsBeforeAnyServiceChange","via":["test"],"logs":[],"noLog":"The fixture confirms the absence of service actions."} -->

#### Scenario: Persist effective nonsecret settings

- **WHEN** the operator supplies a mix of flags, environment-backed values and earlier saved settings
- **THEN** the supported nonsecret values are saved with earlier unrelated settings intact. Secret arguments do not appear in the saved file

[Source](../../../internal/cli/worker_up.go) · [TestWorkerUpSavesEnvironmentSettingsAndKeepsTheRest](../../../internal/cli/worker_up_test.go)

<!-- transition {"id":"worker-setup.saved-settings","from":"worker-setup.configured","to":"worker-setup.configured","actor":"operator","event":"save-settings","outcome":"saved","stay":"The selected profile remains eligible for supervised startup.","expect":{"environment_settings_saved":true,"unrelated_settings_retained":true},"source":["code:internal/cli/worker_up.go","cli:worker config","setting:name"],"paths":["internal/cli/worker_up_state.go","internal/cli/worker_up_owner.go"],"test":"internal/cli/worker_up_test.go::TestWorkerUpSavesEnvironmentSettingsAndKeepsTheRest","via":["test"],"logs":[],"noLog":"The test reads the resulting configuration file."} -->

#### Scenario: Keep literal invitation data out of configuration and warnings

- **WHEN** an operator supplies a literal secret on the command line for a setup that needs it
- **THEN** the command warns that command-line arguments can be visible without repeating the value and leaves the secret out of the config file

[Source](../../../internal/cli/worker_up.go) · [TestWorkerUpDoesNotWriteSecretsAndWarnsAboutArgv](../../../internal/cli/worker_up_test.go)

<!-- transition {"id":"worker-setup.secret-input","from":"worker-setup.setup","to":"worker-setup.secret-handled","actor":"operator","event":"supply-invitation","outcome":"transient","end":true,"expect":{"secret_saved":false,"value_in_warning":false,"argv_warning":true},"source":["code:internal/cli/worker_up.go"],"paths":["internal/cli/worker_up_state.go"],"test":"internal/cli/worker_up_test.go::TestWorkerUpDoesNotWriteSecretsAndWarnsAboutArgv","via":["test"],"logs":[],"noLog":"The test looks for a synthetic canary in the persisted file and warnings."} -->

#### Scenario: Save the resolved terminal socket explicitly

- **WHEN** setup supplies a terminal socket using a path that needs local resolution
- **THEN** the command resolves and saves its absolute path for the service and pre-start hooks

[Source](../../../internal/cli/worker_up_state.go) · [TestWorkerUpSavesTheTmuxSocketAsAnAbsolutePath](../../../internal/cli/worker_up_test.go)

<!-- transition {"id":"worker-setup.pin-socket","from":"worker-setup.configured","to":"worker-setup.socket-pinned","actor":"operator","event":"resolve-socket","outcome":"absolute","end":true,"expect":{"saved_socket_absolute":true},"source":["code:internal/cli/worker_up_state.go"],"paths":["internal/cli/worker_up.go","internal/cli/worker_run.go"],"test":"internal/cli/worker_up_test.go::TestWorkerUpSavesTheTmuxSocketAsAnAbsolutePath","via":["test"],"logs":[],"noLog":"The fixture reads the resolved socket path from the saved profile."} -->

#### Scenario: Use setup values without prompting again

- **WHEN** the caller supplies all required Worker setup choices
- **THEN** the setup flow uses the supplied values and does not read from a terminal

[Source](../../../internal/worker/setup/terminal.go) · [TestTerminalAllValuesProvidedAsksNothingAndReadsNothing](../../../internal/worker/setup/terminal_test.go)

<!-- transition {"id":"worker-setup.wizard-answers","from":"worker-setup.setup","to":"worker-setup.configured","actor":"operator","event":"wizard","outcome":"answers-provided","requires":["answers-provided","cancelled"],"expect":{"questions_asked":0,"provided_values_saved":true},"source":["code:internal/worker/setup/terminal.go","cli:worker setup"],"paths":["internal/worker/setup/wizard.go"],"test":"internal/worker/setup/terminal_test.go::TestTerminalAllValuesProvidedAsksNothingAndReadsNothing","via":["test"],"logs":[],"noLog":"The terminal test checks input consumption and saved values."} -->

#### Scenario: Leave configuration unchanged on interruption

- **WHEN** the operator cancels the setup wizard before saving
- **THEN** the wizard leaves the previous settings alone

[Source](../../../internal/worker/setup/terminal.go) · [TestTerminalCancelledContextBeforeSaveChangesNothing](../../../internal/worker/setup/terminal_test.go)

<!-- transition {"id":"worker-setup.wizard-cancel","from":"worker-setup.setup","to":"worker-setup.setup-refused","actor":"operator","event":"wizard","outcome":"cancelled","expect":{"config_saved":false},"source":["code:internal/worker/setup/terminal.go"],"paths":["internal/worker/setup/wizard.go"],"test":"internal/worker/setup/terminal_test.go::TestTerminalCancelledContextBeforeSaveChangesNothing","via":["test"],"logs":[],"noLog":"The fixture checks the save call count."} -->

### Requirement: Update live configuration through its effective owner

The Worker configuration CLI SHALL validate a requested value, preserve the current configuration on refusal and address the running Worker when the setting requires live application.

#### Scenario: Send the setting to the running Worker

- **WHEN** a local operator changes a setting while the Worker is running
- **THEN** the CLI hands the change to that Worker’s local endpoint and reports the result

[Source](../../../internal/cli/worker_config.go) · [TestConfigSetHandsTheChangeToARunningWorker](../../../internal/cli/worker_config_test.go)

<!-- transition {"id":"worker-setup.config-live","from":"worker.ready","to":"worker-setup.config-updated","actor":"operator","event":"set-config","outcome":"applied","entry":true,"end":true,"requires":["applied","invalid"],"expect":{"local_worker_called":true},"source":["code:internal/cli/worker_config.go","cli:worker config set","cli:worker config unset"],"paths":["internal/worker/agent/mod_localapi.go"],"test":"internal/cli/worker_config_test.go::TestConfigSetHandsTheChangeToARunningWorker","via":["test"],"logs":[],"noLog":"The test observes the configuration request to the running process."} -->

#### Scenario: Keep the earlier value on invalid input

- **WHEN** the local operator provides an invalid Hub URL
- **THEN** the config command refuses the input and preserves the earlier configuration file

[Source](../../../internal/cli/worker_config.go) · [TestConfigSetServerRefusesABadURLAndKeepsTheFile](../../../internal/cli/worker_config_test.go)

<!-- transition {"id":"worker-setup.config-invalid","from":"worker.ready","to":"worker-setup.config-refused","actor":"operator","event":"set-config","outcome":"invalid","end":true,"expect":{"previous_file_preserved":true,"update_applied":false},"source":["code:internal/cli/worker_config.go"],"test":"internal/cli/worker_config_test.go::TestConfigSetServerRefusesABadURLAndKeepsTheFile","via":["test"],"logs":[],"noLog":"The test compares the file before and after the rejection."} -->

#### Scenario: Explain a saved value masked by the environment

- **WHEN** a supported setting is saved while a higher-priority environment value remains in force
- **THEN** the operator receives a precedence warning for the affected value

[Source](../../../internal/cli/worker_config.go) · [TestConfigSetWarnsWhenTheEnvironmentWins](../../../internal/cli/worker_config_test.go)

<!-- transition {"id":"worker-setup.config-env-wins","from":"worker-setup.configured","to":"worker-setup.config-shadowed","actor":"operator","event":"set-config","outcome":"shadowed","end":true,"expect":{"environment_precedence_reported":true},"source":["code:internal/cli/worker_config.go"],"test":"internal/cli/worker_config_test.go::TestConfigSetWarnsWhenTheEnvironmentWins","via":["test"],"logs":[],"noLog":"The test inspects the CLI precedence message."} -->
