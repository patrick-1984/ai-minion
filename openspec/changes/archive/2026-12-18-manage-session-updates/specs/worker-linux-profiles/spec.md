## MODIFIED Requirements

### Requirement: Resolve native Claude maintenance paths from the selected profile

The Linux Worker SHALL obtain HOME and `CLAUDE_CONFIG_DIR` from the verified process. It MAY pass one trusted absolute `XDG_DATA_HOME` under that owned HOME or profile into the account probe and installer. Restart proof SHALL retain that override. Maintenance SHALL require the owned launcher symlink at `${HOME}/.local/bin/claude` for the same native versions directory, either directly or through a verified user-owned common launcher. The Worker SHALL preserve any custom launcher at that path.

#### Scenario: Preserve the isolated Claude profile through maintenance

- **WHEN** a selected native Claude process uses its own HOME, `CLAUDE_CONFIG_DIR` and an owned `XDG_DATA_HOME` with a canonical native launcher
- **THEN** the Worker checks the same account, installs into the verified data directory and can confirm the resumed conversation under the same profile

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [Native XDG case in TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.maintenance-claude-xdg","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-claude-maintenance-profile","outcome":"isolated-profile","requires":["isolated-profile","launch-config-refused","custom-launcher-refused"],"expect":{"dataDirectoryPreserved":true,"configurationDirectoryPreserved":true,"status":"resumed","selectedAccountVerified":true},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/testdata/usage-maintenance/main.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"noLog":"The synthetic installer and account probe verify the selected environment through their effects.","stay":"Subsequent checks can verify the same profile again."} -->

#### Scenario: Refuse unsafe Claude data directory overrides

- **WHEN** the process supplies an empty, repeated or relative data override, an override outside the selected HOME and profile, or a symbolic link as the data directory
- **THEN** the Worker rejects the override. An absent override continues to permit the normal user-local data directory

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeDataHome](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.maintenance-claude-data-root","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"validate-claude-data-root","outcome":"unsafe-root-refused","expect":{"emptyOverrideAccepted":false,"relativeOverrideAccepted":false,"duplicateOverrideAccepted":false,"unrelatedDirectoryAccepted":false,"symlinkAccepted":false,"absentOverrideAccepted":true},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeDataHome","via":["test"],"logs":[],"noLog":"The directory probe observes the validation result without invoking an installer.","stay":"A later selection with a supported directory can be checked."} -->

#### Scenario: Explain a relative or unrelated Claude data directory

- **WHEN** maintenance reaches a selected Claude process whose data override is relative or outside the selected HOME and profile
- **THEN** the Worker returns `unsupported` with `launch_config` and leaves the installation and running conversation intact

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [Rejected XDG cases in TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.maintenance-claude-data-refusal","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-claude-maintenance-profile","outcome":"launch-config-refused","expect":{"status":"unsupported","detail":"launch_config","installerStarted":false,"restartSent":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_linux.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"noLog":"The fixture reads the typed result and checks that neither action recorded an effect.","stay":"A supported process layout can be checked after the operator corrects the launch configuration."} -->

#### Scenario: Leave an operator-managed canonical Claude launcher intact

- **WHEN** policy allows an otherwise eligible local check and the canonical launcher is a custom script or copied executable, even if a script started a native version from the selected data directory
- **THEN** the Worker returns `unsupported` with `installer_layout`, leaves the launcher in place and withholds install and restart

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [Custom and copied launcher cases in TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.maintenance-claude-custom-launcher","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-claude-maintenance-profile","outcome":"custom-launcher-refused","expect":{"status":"unsupported","detail":"installer_layout","customLauncherChanged":false,"installerStarted":false,"restartSent":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_linux.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"noLog":"The fixture compares the custom launcher contents and checks the absence of maintenance effects.","stay":"The operator retains control of the launcher and may later choose an eligible installation."} -->

### Requirement: Associate standalone Codex maintenance with the exact selected profile

The Linux Worker SHALL resolve the standalone Codex package from the selected process's `CODEX_HOME` or a separately verified same-user common installation. Its account lookup MUST remain bound to the selected profile. The launcher and native package MUST resolve to one eligible installation for that profile. Custom provider routes and a locally pinned installation SHALL continue to block automatic updates.

#### Scenario: Resolve an independently located standalone Codex launcher

- **WHEN** an owned launcher directory under the same attested HOME or profile selects the verified standalone package belonging to that `CODEX_HOME`
- **THEN** the Worker can identify the installation from its exact launcher. A launcher associated with another profile or an explicitly pinned package path does not qualify as the writable launcher

[Source](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestCodexStandaloneSelectionMustBelongToExactProfile](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.maintenance-codex-launcher-binding","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-codex-maintenance-profile","outcome":"exact-standalone-install","requires":["exact-standalone-install","local-selection-refused"],"expect":{"independentLauncherRecognized":true,"otherProfileLauncherAccepted":false,"pinnedPackageAcceptedAsLauncher":false},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestCodexStandaloneSelectionMustBelongToExactProfile","via":["test"],"logs":[],"noLog":"The fixture compares the eligible launcher to explicit and cross-profile alternatives locally.","stay":"The exact selected installation may proceed to the separate package verification checks."} -->

#### Scenario: Report a pin or unsupported provider route for standalone Codex

- **WHEN** the selected standalone Codex installation is locally pinned or its configuration routes to an unsupported provider
- **THEN** maintenance responds with `unsupported`, reports `managed` for the pinned installation or `launch_config` for the unsupported route, and downloads no package

[Source](../../../../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestUsageMaintenanceStandaloneCodexPreservesRunningProfile](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.maintenance-codex-local-settings","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-codex-maintenance-profile","outcome":"local-selection-refused","expect":{"status":"unsupported","pinnedInstallDetail":"managed","customRouteDetail":"launch_config","downloads":0},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_standalone_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceStandaloneCodexPreservesRunningProfile","via":["test","worker"],"logs":[],"noLog":"The typed refusal and the synthetic release request counter capture the effects.","stay":"The existing profile and its ordinary conversation remain available."} -->

## ADDED Requirements

### Requirement: Identify a supported user-owned workspace installation

The Worker SHALL distinguish a normal interactive job that inherits a workspace marker from the service that hosts it. It MUST prove the selected pane, process lifetime, foreground job, ownership, account and trusted native installation. It SHALL preserve local routing and update restrictions.

#### Scenario: Verify workspace foreground

- **WHEN** a workspace marker appears on an ordinary Claude or Codex session
- **THEN** a verified same-user foreground job remains eligible. A service, nested agent, unsupported shell ancestry, root or unverified group does not inherit eligibility

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.verify-workspace-foreground","actor":"worker","event":"verify-workspace-foreground","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"inheritedOnly":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->

#### Scenario: Check claude startup policy

- **WHEN** a native Claude invocation includes additional startup settings
- **THEN** the Worker permits only the recognized policy-preserving launch forms. Unknown, redirected and untrusted settings remain unsupported

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeStartupSettings](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.check-claude-startup-policy","actor":"worker","event":"check-claude-startup-policy","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"arbitrarySettings":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeStartupSettings","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->

#### Scenario: Respect explicit update policy

- **WHEN** the selected profile has a positive, negative or malformed update setting
- **THEN** the Worker honors actual restrictions and treats only the documented explicit negative forms as false

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeDisablePolicy](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.respect-explicit-update-policy","actor":"worker","event":"respect-explicit-update-policy","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"policyEnforced":true},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeDisablePolicy","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->

#### Scenario: Check default codex route

- **WHEN** a selected Codex launch sets ordinary model, reasoning or sandbox preferences with the default provider
- **THEN** the Worker can verify the exact native subscription without invoking an extension or inheriting a different provider route. Custom or ambiguous routing still prevents maintenance

[Source](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestCodexMonitorAllowsSandboxAndMCPConfig](../../../../../../internal/worker/agent/usage_profiles_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.check-default-codex-route","actor":"worker","event":"check-default-codex-route","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"changedIdentity":false},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_access_unix.go","internal/worker/agent/usage_monitor_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"test":"internal/worker/agent/usage_profiles_linux_test.go::TestCodexMonitorAllowsSandboxAndMCPConfig","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->

#### Scenario: Verify common codex launcher

- **WHEN** an isolated profile uses a common Codex selector
- **THEN** the exact owned launcher and release chain is eligible. A custom redirect, pin or mismatched profile cannot nominate a different package

[Source](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestCodexSharedStandaloneSelectionRequiresExactLaunchers](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.verify-common-codex-launcher","actor":"worker","event":"verify-common-codex-launcher","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"permitsRedirect":false},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestCodexSharedStandaloneSelectionRequiresExactLaunchers","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->
