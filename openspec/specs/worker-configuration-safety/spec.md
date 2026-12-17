# Worker configuration sources and credential intake Specification

## Purpose

Worker startup resolves configuration for a particular local profile. Settings resolution, file publication, and CLI code intake preserve that profile’s current trust and its setup choices.

## Requirements

### Requirement: Resolve the effective Worker profile consistently

The effective Worker configuration SHALL use explicit flags before environment, the private profile file and defaults. Unusable inputs SHALL fail or apply an explicitly defined fallback. The resolved socket path SHALL be usable independently of the caller's working directory.

#### Scenario: Worker flags win over environment and saved profile

- **WHEN** the same Worker setting is supplied from multiple sources
- **THEN** flag, environment, file and default participate in that order. The selected terminal socket becomes absolute.

[Source](../../../internal/config/settings_worker_core.go) · [TestResolveWorkerCorePrecedenceAndAbsolute](../../../internal/config/settings_worker_core_test.go)

<!-- transition {"id":"worker-configuration-safety.worker-precedence","from":"worker-configuration-safety.profile-read","to":"worker-configuration-safety.profile-resolved","actor":"worker","event":"resolve-profile","outcome":"resolved","entry":true,"expect":{"selectedNameSource":"flag","shareRuleSource":"environment","terminalSocketAbsolute":true},"source":["code:internal/config/settings_worker_core.go"],"paths":["internal/config/precedence.go"],"test":"internal/config/settings_worker_core_test.go::TestResolveWorkerCorePrecedenceAndAbsolute","via":["test"],"logs":[],"noLog":"Resolution reads configuration without changing the saved profile."} -->

#### Scenario: Bad core settings prevent an effective profile

- **WHEN** the profile supplies an invalid share mode, preview value or Worker name
- **THEN** resolution returns a validation failure rather than choosing an unvalidated value.

[Source](../../../internal/config/settings_worker_core.go) · [TestResolveWorkerCoreRejectsBadValues](../../../internal/config/settings_worker_core_test.go)

<!-- transition {"id":"worker-configuration-safety.worker-invalid","from":"worker-configuration-safety.profile-read","to":"worker-configuration-safety.profile-read","actor":"worker","event":"resolve-profile","outcome":"invalid","stay":"The operator can correct the failing input and resolve again.","requires":["resolved","invalid"],"expect":{"effectiveProfileResolved":false},"source":["code:internal/config/settings_worker_core.go"],"paths":["internal/config/precedence.go"],"test":"internal/config/settings_worker_core_test.go::TestResolveWorkerCoreRejectsBadValues","via":["test"],"logs":[],"noLog":"The startup resolver returns before applying the invalid configuration."} -->

#### Scenario: Profile directories follow platform path conventions

- **WHEN** the Worker resolves cache, runtime and state paths for a supported operating-system profile
- **THEN** the resulting paths use the convention and base directories for that profile.

[Source](../../../internal/config/paths.go) · [TestPathsPerOS](../../../internal/config/paths_test.go)

<!-- transition {"id":"worker-configuration-safety.path-posix","from":"worker-configuration-safety.profile-resolved","to":"worker-configuration-safety.profile-resolved","actor":"worker","event":"resolve-platform-paths","outcome":"selected","stay":"Further local I/O resolves against these directories.","expect":{"configuredPlatformDirectoriesSelected":true},"source":["code:internal/config/paths.go"],"paths":["internal/config/settings_worker_core.go"],"test":"internal/config/paths_test.go::TestPathsPerOS","via":["test"],"logs":[],"noLog":"The test examines path strings without creating any profile state."} -->

#### Scenario: Explicit Solo clears the saved Hub address

- **WHEN** setup selects Solo explicitly for an unpaired profile with a saved Hub address
- **THEN** the saved server address is absent when setup state is reopened.

[Source](../../../internal/cli/worker_setup.go) · [TestWorkerSetupExplicitSoloFlagRemovesASavedAddress](../../../internal/cli/worker_setup_test.go)

<!-- transition {"id":"worker-configuration-safety.explicit-solo","from":"worker-configuration-safety.profile-resolved","to":"worker-configuration-safety.profile-resolved","actor":"operator","event":"select-solo","outcome":"saved","stay":"The profile can operate locally until another Hub is configured.","expect":{"savedHubAddressPresent":false},"source":["code:internal/cli/worker_setup.go"],"paths":["internal/config/file.go","internal/worker/setup/terminal.go"],"test":"internal/cli/worker_setup_test.go::TestWorkerSetupExplicitSoloFlagRemovesASavedAddress","via":["test"],"logs":[],"noLog":"The profile change does not connect to a Hub."} -->

### Requirement: Read a protected file and commit only a complete configuration snapshot

The Worker SHALL reject an unsafe local configuration file, persist a complete bounded update with protected permissions and serialize snapshots. A wizard transaction SHALL restore its prior configuration if its related Worker-store write fails.

#### Scenario: Owner-only configuration loads into the resolver

- **WHEN** the Worker opens its private profile JSON file containing a valid setting
- **THEN** the resolver reports the file value and its file source.

[Source](../../../internal/config/file.go) · [TestFileAsWorkerSource](../../../internal/config/file_test.go)

<!-- transition {"id":"worker-configuration-safety.profile-file-open","from":"worker-configuration-safety.profile-read","to":"worker-configuration-safety.profile-resolved","actor":"worker","event":"load-profile-file","outcome":"loaded","expect":{"fileSettingApplied":true,"source":"file"},"source":["code:internal/config/file.go"],"paths":["internal/config/precedence.go","internal/identity/perm.go"],"test":"internal/config/file_test.go::TestFileAsWorkerSource","via":["test"],"logs":[],"noLog":"Reading profile data does not write a replacement file."} -->

#### Scenario: Loose configuration permissions are refused

- **WHEN** the Unix profile file is readable by other users
- **THEN** loading the profile returns a permission error.

[Source](../../../internal/config/file.go) · [TestLoadFileRejectsLoosePermissions](../../../internal/config/file_test.go)

<!-- transition {"id":"worker-configuration-safety.profile-file-mode","from":"worker-configuration-safety.profile-read","to":"worker-configuration-safety.profile-read","actor":"worker","event":"load-profile-file","outcome":"unsafe","stay":"Restore owner-only permissions before retrying.","requires":["loaded","unsafe"],"expect":{"loaded":false},"source":["code:internal/config/file.go"],"paths":["internal/identity/perm_unix.go"],"test":"internal/config/file_test.go::TestLoadFileRejectsLoosePermissions","via":["test"],"logs":[],"noLog":"The refused file is never applied to the resolver."} -->

#### Scenario: Concurrent writes leave the final configuration snapshot on disk

- **WHEN** several writers save settings through the same configuration object
- **THEN** opening the file afterwards reads the last in-memory snapshot, without a partially written document.

[Source](../../../internal/config/file.go) · [TestSaveConcurrentKeepsLatestSnapshot](../../../internal/config/file_test.go)

<!-- transition {"id":"worker-configuration-safety.atomic-file","from":"worker-configuration-safety.profile-resolved","to":"worker-configuration-safety.profile-resolved","actor":"worker","event":"save-profile-file","outcome":"saved","stay":"The fully saved snapshot can be used again by a new process.","expect":{"persistedValueMatchesFinalSnapshot":true},"source":["code:internal/config/file.go"],"paths":["internal/identity/privatetemp.go"],"test":"internal/config/file_test.go::TestSaveConcurrentKeepsLatestSnapshot","via":["test"],"logs":[],"noLog":"The commit guard operates on the local private file."} -->

#### Scenario: Oversized configuration update preserves previously saved state

- **WHEN** the proposed saved profile exceeds its maximum file size
- **THEN** saving fails and reopening reads the previous complete value.

[Source](../../../internal/config/file.go) · [TestSaveRejectsOversizedFileAndKeepsOld](../../../internal/config/file_test.go)

<!-- transition {"id":"worker-configuration-safety.file-too-large","from":"worker-configuration-safety.profile-resolved","to":"worker-configuration-safety.profile-resolved","actor":"worker","event":"save-profile-file","outcome":"over-limit","stay":"A smaller valid configuration can be saved later.","requires":["saved","over-limit"],"expect":{"previousSnapshotRetained":true},"source":["code:internal/config/file.go"],"test":"internal/config/file_test.go::TestSaveRejectsOversizedFileAndKeepsOld","via":["test"],"logs":[],"noLog":"The file size guard refuses before renaming a new snapshot over the old file."} -->

#### Scenario: Failed Worker store update restores the previous configuration file

- **WHEN** the setup wizard saves its profile file and the matching database operation fails
- **THEN** both persistence layers retain the previous effective setup.

[Source](../../../internal/cli/worker_setup.go) · [TestSetupPersisterPutsTheFileBackWhenTheDatabaseRefuses](../../../internal/cli/worker_setup_test.go)

<!-- transition {"id":"worker-configuration-safety.setup-store-failure","from":"worker-configuration-safety.profile-resolved","to":"worker-configuration-safety.profile-resolved","actor":"operator","event":"commit-setup-profile","outcome":"rolled-back","stay":"The setup can be attempted again once storage is available.","expect":{"fileRestored":true,"databaseChangeCommitted":false},"source":["code:internal/cli/worker_setup.go"],"paths":["internal/worker/setup/terminal.go","internal/config/file.go"],"test":"internal/cli/worker_setup_test.go::TestSetupPersisterPutsTheFileBackWhenTheDatabaseRefuses","via":["test"],"logs":[],"noLog":"The failure returns without a completed setup acknowledgment."} -->

#### Scenario: Canceled wait for the profile lock does not save changes

- **WHEN** setup is canceled while another process holds the profile configuration lock
- **THEN** the tool returns cancellation and leaves saved profile state unchanged.

[Source](../../../internal/cli/worker_config_lock_unix.go) · [TestWorkerSetupCancelWhileWaitingForTheConfigLockPersistsNothing](../../../internal/cli/worker_setup_review_test.go)

<!-- transition {"id":"worker-configuration-safety.setup-lock-cancel","from":"worker-configuration-safety.profile-resolved","to":"worker-configuration-safety.profile-resolved","actor":"operator","event":"wait-for-setup-lock","outcome":"cancelled","stay":"Retry requires a new invocation after obtaining the lock.","expect":{"configChanged":false,"storeChanged":false},"source":["code:internal/cli/worker_config_lock_unix.go"],"paths":["internal/cli/worker_setup.go"],"test":"internal/cli/worker_setup_review_test.go::TestWorkerSetupCancelWhileWaitingForTheConfigLockPersistsNothing","via":["test"],"logs":[],"noLog":"Cancellation happens before either configuration layer is written."} -->

### Requirement: Intake credentials without leaking or rebinding them

Secret environment configuration SHALL require the permitted file-based form except for explicit supported bootstrap inputs. The CLI SHALL accept pairing code from its allowed local entry points, preserve a caller's private input file, and omit code from restart arguments.

#### Scenario: Allowed file reference provides the configured secret value

- **WHEN** a setting's allowed file variable names readable private secret input
- **THEN** the configuration resolves the secret from that file without returning it in formatted state.

[Source](../../../internal/config/secretfile.go) · [TestSecretFromFileEnv](../../../internal/config/precedence_test.go)

<!-- transition {"id":"worker-configuration-safety.secret-file","from":"worker-configuration-safety.profile-resolved","to":"worker-configuration-safety.profile-resolved","actor":"worker","event":"resolve-profile-secret","outcome":"loaded","stay":"The caller can resolve again if its credential rotates.","expect":{"source":"file-environment","secretResolved":true},"source":["code:internal/config/secretfile.go"],"paths":["internal/config/precedence.go"],"test":"internal/config/precedence_test.go::TestSecretFromFileEnv","via":["test"],"logs":[],"noLog":"The secret read does not publish its contents."} -->

#### Scenario: Disallowed literal secret environment value fails configuration

- **WHEN** the caller sets a protected secret in its ordinary environment variable
- **THEN** the resolver refuses it and points to the configured file source.

[Source](../../../internal/config/precedence.go) · [TestPlainSecretEnvRejectedEvenWithFileEnv](../../../internal/config/precedence_test.go)

<!-- transition {"id":"worker-configuration-safety.raw-env-secret","from":"worker-configuration-safety.profile-resolved","to":"worker-configuration-safety.profile-resolved","actor":"worker","event":"resolve-profile-secret","outcome":"literal-refused","stay":"Remove the literal and use the permitted file variable.","requires":["loaded","literal-refused"],"expect":{"literalAccepted":false},"source":["code:internal/config/precedence.go"],"paths":["internal/config/secretfile.go"],"test":"internal/config/precedence_test.go::TestPlainSecretEnvRejectedEvenWithFileEnv","via":["test"],"logs":[],"noLog":"The error identifies the configuration source without disclosing the value."} -->

#### Scenario: Pairing code from an explicit private file is read without consuming that file

- **WHEN** an operator supplies a private regular file containing the pairing code
- **THEN** the CLI reads its code for the intended join and leaves the input file available to its owner.

[Source](../../../internal/cli/worker_code_input.go) · [TestWorkerCodeInputFromAPrivateFileThatStays](../../../internal/cli/worker_code_input_test.go)

<!-- transition {"id":"worker-configuration-safety.code-private-file","from":"worker-configuration-safety.profile-resolved","to":"worker-configuration-safety.join-input-ready","actor":"operator","event":"read-join-code","outcome":"ready","expect":{"enrollmentCalled":true,"inputFilePresentAfterRead":true},"source":["code:internal/cli/worker_code_input.go"],"paths":["internal/identity/paircode.go"],"test":"internal/cli/worker_code_input_test.go::TestWorkerCodeInputFromAPrivateFileThatStays","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Noninteractive code flow reports the available safe input methods

- **WHEN** the CLI needs a pairing code and has neither an explicit value nor a usable terminal
- **THEN** it stops before enrollment and reports the available input forms.

[Source](../../../internal/cli/worker_code_input.go) · [TestWorkerCodeInputWithoutTerminalStopsAndNamesTheWays](../../../internal/cli/worker_code_input_test.go)

<!-- transition {"id":"worker-configuration-safety.code-missing","from":"worker-configuration-safety.profile-resolved","to":"worker-configuration-safety.profile-resolved","actor":"operator","event":"read-join-code","outcome":"input-required","stay":"The operator can provide an allowed code source on the next invocation.","requires":["ready","input-required"],"expect":{"enrollmentCalled":false,"inputMethodsShown":true},"source":["code:internal/cli/worker_code_input.go"],"test":"internal/cli/worker_code_input_test.go::TestWorkerCodeInputWithoutTerminalStopsAndNamesTheWays","via":["test"],"logs":[],"noLog":"The missing input fails before connecting to the Hub."} -->

#### Scenario: Restart arguments omit the credential-bearing code flag

- **WHEN** a Worker start forwards arguments to another invocation after accepting its code
- **THEN** the forwarded argument vector omits that code while retaining other arguments.

[Source](../../../internal/cli/worker_code_input.go) · [TestWorkerCodeInputNotInRestartArguments](../../../internal/cli/worker_code_input_test.go)

<!-- transition {"id":"worker-configuration-safety.restart-args","from":"worker-configuration-safety.join-input-ready","to":"worker.ready","actor":"worker-cli","event":"prepare-worker-arguments","outcome":"sanitized","expect":{"codeInForwardedArguments":false,"otherArgumentsRetained":true},"source":["code:internal/cli/worker_code_input.go"],"paths":["internal/cli/worker_up_newkey.go"],"test":"internal/cli/worker_code_input_test.go::TestWorkerCodeInputNotInRestartArguments","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->
