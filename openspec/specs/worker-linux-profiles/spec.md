# Linux Isolated Harness Profiles Specification

## Purpose

A Linux Worker can associate a verified active Claude Code or Codex pane with its own configured profile, even when the Worker starts with a different default HOME. Profile paths and credentials remain local.

## Requirements

### Requirement: Discover owned and safely located profile directories

A Linux Worker SHALL obtain active profile paths from its own verified terminal process metadata. It SHALL preserve the distinction between an explicit configuration override and the fallback to that process’s HOME.

#### Scenario: Resolve multiple active profile homes from Worker panes

- **WHEN** owned, active Claude Code and Codex processes run in the Worker’s panes with their own absolute HOME or profile overrides
- **THEN** the Worker discovers the corresponding paths, keeps distinct ones separate and ignores processes outside the verified pane set

[Source](../../../internal/worker/agent/usage_profiles_linux.go) · [TestActiveUsageProfilesFromWorkerPanes](../../../internal/worker/agent/usage_profiles_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.discover","from":"worker.ready","to":"worker-linux-profiles.profiles-found","actor":"worker","event":"discover-profiles","outcome":"owned","entry":true,"requires":["owned","unsafe"],"expect":{"uses_process_home":true,"uses_profile_override":true,"non_pane_process_reported":false},"source":["code:internal/worker/agent/usage_profiles_linux.go"],"paths":["internal/worker/agent/usage_access_unix.go","internal/worker/term/tmux/list.go"],"test":"internal/worker/agent/usage_profiles_linux_test.go::TestActiveUsageProfilesFromWorkerPanes","via":["test"],"logs":[],"noLog":"The test checks the eligible profile set with synthetic process metadata."} -->

#### Scenario: Refuse an unsafe active profile location

- **WHEN** an active profile path is relative, traverses an unsafe ancestor, uses a symbolic link, belongs to a checkout or has unsafe ownership or permissions
- **THEN** the Worker excludes the path from active discovery and does not create an integration in that path

[Source](../../../internal/worker/agent/usage_profiles_linux.go) · [TestSafeUsageProfileRejectsUnsafeDirectoriesAndConfig](../../../internal/worker/agent/usage_profiles_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.unsafe-path","from":"worker.ready","to":"worker-linux-profiles.profiles-filtered","actor":"worker","event":"discover-profiles","outcome":"unsafe","end":true,"expect":{"unsafe_path_selected":false},"source":["code:internal/worker/agent/usage_profiles_linux.go"],"paths":["internal/cli/usage_autoinstall.go"],"test":"internal/worker/agent/usage_profiles_linux_test.go::TestSafeUsageProfileRejectsUnsafeDirectoriesAndConfig","via":["test"],"logs":[],"noLog":"The fixture verifies the validation result of each unsafe path."} -->

#### Scenario: Read Claude login using its selected profile mode

- **WHEN** a Claude pane explicitly selects a directory named .claude while its parent HOME has separate default login metadata
- **THEN** the isolated probe looks up the explicit profile without borrowing the neighboring HOME login. A pane that selected HOME still resolves that default login

[Source](../../../internal/worker/agent/usage_profiles_linux.go) · [TestActiveClaudeAccountsRespectProfileSelection](../../../internal/worker/agent/usage_profiles_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.explicit-claude","from":"worker-linux-profiles.profiles-found","to":"worker-linux-profiles.claude-mode-bound","actor":"worker","event":"resolve-claude","outcome":"matched","requires":["matched","ambiguous"],"expect":{"borrowed_home_login":false,"implicit_home_still_supported":true},"source":["code:internal/worker/agent/usage_profiles_linux.go"],"paths":["internal/worker/agent/usage_accounts.go"],"test":"internal/worker/agent/usage_profiles_linux_test.go::TestActiveClaudeAccountsRespectProfileSelection","via":["test"],"logs":[],"noLog":"The synthetic native command distinguishes separate login metadata files."} -->

#### Scenario: Hold automatic attribution when both modes share one path

- **WHEN** active Claude panes use the same settings directory via both implicit HOME and explicit profile override
- **THEN** the Worker withholds automatic account attribution for that ambiguous active path and skips new integration setup for it

[Source](../../../internal/worker/agent/usage_profiles_linux.go) · [TestActiveClaudeAccountsRespectProfileSelection](../../../internal/worker/agent/usage_profiles_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.ambiguous-claude","from":"worker-linux-profiles.profiles-found","to":"worker-linux-profiles.claude-mode-held","actor":"worker","event":"resolve-claude","outcome":"ambiguous","end":true,"expect":{"ambiguous_session_binding":false},"source":["code:internal/worker/agent/usage_profiles_linux.go"],"paths":["internal/worker/agent/usage_accounts.go","internal/cli/usage_autoinstall.go"],"test":"internal/worker/agent/usage_profiles_linux_test.go::TestActiveClaudeAccountsRespectProfileSelection","via":["test"],"logs":[],"noLog":"The test confirms that active ambiguity prevents inheritance of an ambient account binding."} -->

### Requirement: Keep profile attribution tied to the verified account and current reporting grant

The Worker SHALL use the native profile-specific account identity when requesting quota or attaching native subscription metrics. Local paths and raw credential material SHALL remain outside usage reports.

#### Scenario: Report separate profile usage with console sharing disabled

- **WHEN** a reporting Worker sees independently logged-in Claude and Codex profiles while console sharing is none
- **THEN** the Hub receives separate detected session and account metadata and each Codex quota belongs to its matching account. Ordinary capture remains forbidden and profile paths do not leave the Worker

[Source](../../../internal/worker/agent/usage.go) · [TestLinuxIsolatedProfileUsage](../../../test/e2e/usage_profile_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.multi-profile-report","from":"worker-linux-profiles.profiles-found","to":"worker-linux-profiles.profiles-reported","actor":"worker","event":"report-profiles","outcome":"scoped","expect":{"isolated_accounts":3,"distinct_codex_limit_values":true,"console_capture_status":403,"profile_paths_disclosed":false},"source":["code:internal/worker/agent/usage.go"],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage_profiles_linux.go"],"test":"test/e2e/usage_profile_linux_test.go::TestLinuxIsolatedProfileUsage","via":["test"],"logs":[],"noLog":"The local Hub integration test reads the authorized reports and denied console paths."} -->

#### Scenario: Invalidate only the stale Codex profile binding

- **WHEN** the Worker requests native limits for a known account and the selected profile has since logged into another account
- **THEN** the request returns account_changed before issuing a quota request to that profile. The stale mapping is removed without invalidating the other profile’s account

[Source](../../../internal/worker/agent/usage.go) · [TestUsageIsolatedAccountsAndTargetedLimits](../../../internal/worker/agent/usage_probe_unix_test.go)

<!-- transition {"id":"worker-linux-profiles.switch-account","from":"worker-linux-profiles.profiles-reported","to":"worker-linux-profiles.profiles-reported","actor":"worker","event":"check-account","outcome":"changed","stay":"A fresh eligible scan can discover the changed identity.","expect":{"error":"account_changed","quota_called_for_new_login":false,"other_binding_preserved":true},"source":["code:internal/worker/agent/usage.go"],"paths":["internal/worker/agent/usage_accounts.go"],"test":"internal/worker/agent/usage_probe_unix_test.go::TestUsageIsolatedAccountsAndTargetedLimits","via":["test"],"logs":[],"noLog":"The fixture checks the quota call count, invalidated mapping, and independent second profile."} -->

#### Scenario: Discover native integration targets only after acceptance

- **WHEN** a Worker without default native profiles has active isolated profiles and then receives explicit native integration acceptance
- **THEN** it can install into the known active profiles after acceptance. Earlier baseline reporting leaves the settings unchanged and repeated integration preserves the first status line

[Source](../../../internal/cli/usage_autoinstall.go) · [TestActiveProfileInstallWithoutWorkerProfiles](../../../internal/cli/usage_active_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.profile-setup","from":"worker-linux-profiles.profiles-reported","to":"worker-linux-profiles.profiles-integrated","actor":"worker","event":"install-active","outcome":"accepted","expect":{"preaccept_files_changed":false,"postaccept_hooks_installed":true,"duplicate_hooks":0},"source":["code:internal/cli/usage_autoinstall.go"],"paths":["internal/cli/usage_codex.go","internal/cli/usage_integrate.go"],"test":"internal/cli/usage_active_linux_test.go::TestActiveProfileInstallWithoutWorkerProfiles","via":["test"],"logs":[],"noLog":"The test compares profile files before and after acceptance."} -->

#### Scenario: Attach a Claude account only to a matching profile-mode callback

- **WHEN** a status line emits subscription counters from a profile whose mode matches its new automatic manifest binding
- **THEN** the account and limits can be attached. A different mode using the same directory leaves that automatic account unattributed. Existing explicit and older manifest bindings retain their behavior

[Source](../../../internal/cli/usage_integrate_export.go) · [TestActiveClaudeCallbackKeepsProfileModesSeparate](../../../internal/cli/usage_active_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.callback","from":"worker-linux-profiles.profiles-integrated","to":"worker-linux-profiles.callback-classified","actor":"harness","event":"status-line","outcome":"profile-checked","end":true,"expect":{"matching_modes_attributed":true,"mismatching_modes_attributed":false,"legacy_behavior_preserved":true},"source":["code:internal/cli/usage_integrate_export.go"],"paths":["internal/cli/usage_integrate.go","internal/cli/usage_autoinstall.go"],"test":"internal/cli/usage_active_linux_test.go::TestActiveClaudeCallbackKeepsProfileModesSeparate","via":["test"],"logs":[],"noLog":"The fixture reads both matching and mismatching native samples from the Worker store."} -->

#### Scenario: Keep Claude attribution scoped while collecting the session

- **WHEN** a reporting snapshot observes the active Claude profile selection and the cache contains the same verified profile mode and account
- **THEN** the corresponding session can be linked to that account without re-attesting a cached subscription as a new provider observation

[Source](../../../internal/worker/agent/usage.go) · [TestUsageIsolatedAccountsAndTargetedLimits](../../../internal/worker/agent/usage_probe_unix_test.go)

<!-- transition {"id":"worker-linux-profiles.claude-mode-reported","from":"worker-linux-profiles.claude-mode-bound","to":"worker-linux-profiles.profiles-reported","actor":"worker","event":"report-profiles","outcome":"matched","expect":{"session_linked":true,"cached_subscription_reattested":false},"source":["code:internal/worker/agent/usage.go"],"paths":["internal/worker/agent/usage_access.go","internal/worker/agent/usage_accounts.go"],"test":"internal/worker/agent/usage_probe_unix_test.go::TestUsageIsolatedAccountsAndTargetedLimits","via":["test"],"logs":[],"noLog":"The test compares the linked session and emitted account list."} -->

### Requirement: Require current native identity for the observed profile

The Worker SHALL resolve the account from the actual same-user process and supported profile selection. A bounded current proof SHALL tie eligible profile attribution to the process and account. When that proof is missing or conflicts with another source, the Worker MUST leave the account unresolved.

#### Scenario: Resolve each active account in its own profile

- **WHEN** one Worker observes Claude Code and Codex sessions using distinct supported profiles with console sharing disabled
- **THEN** each attested account name appears with the corresponding current session and quota remains bound to that profile

[Source](../../../internal/worker/agent/usage_profiles_linux.go) · [TestLinuxIsolatedProfileUsage](../../../test/e2e/usage_profile_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.independent-native-labels","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"attest-native-profile","outcome":"isolated-accounts","expect":{"distinctNativeAccounts":true,"consoleCaptureDenied":true,"profilePathsDisclosed":false},"source":["code:internal/worker/agent/usage_profiles_linux.go","op:worker_usage","op:usage_list"],"test":"test/e2e/usage_profile_linux_test.go::TestLinuxIsolatedProfileUsage","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go","internal/hub/store/usage_read.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep ambient authentication out of a selected Claude profile probe

- **WHEN** a running Claude process uses its own HOME or explicit configuration directory while the Worker has a different ambient authentication environment
- **THEN** the probe uses the selected process profile and excludes the Worker’s unrelated provider selectors

[Source](../../../internal/worker/agent/usage_accounts.go) · [TestActiveClaudeProbeUsesProcessHomeWithoutAmbientAuthentication](../../../internal/worker/agent/usage_profiles_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.claude-probe-environment","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"attest-native-profile","outcome":"clean-environment","expect":{"processHomeUsed":true,"ambientAuthenticationInherited":false},"source":["code:internal/worker/agent/usage_accounts.go","op:worker_usage"],"test":"internal/worker/agent/usage_profiles_linux_test.go::TestActiveClaudeProbeUsesProcessHomeWithoutAmbientAuthentication","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_profiles_linux.go","internal/worker/agent/usage_access_unix.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Refuse to borrow the default Codex account for an ambiguous invocation

- **WHEN** the running Codex invocation includes an identity-affecting option outside the supported profile proof
- **THEN** the Worker withholds the default profile account for that session

[Source](../../../internal/worker/agent/usage_profiles_linux.go) · [TestCodexInvocationOverrideCannotBorrowTheDefaultProfileAccount](../../../internal/worker/agent/usage_profiles_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.codex-override","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"attest-native-profile","outcome":"unsupported-override","expect":{"defaultAccountBorrowed":false},"source":["code:internal/worker/agent/usage_profiles_linux.go","op:worker_usage"],"test":"internal/worker/agent/usage_profiles_linux_test.go::TestCodexInvocationOverrideCannotBorrowTheDefaultProfileAccount","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Respect supported settings sources for provider authentication

- **WHEN** a Claude invocation supplies a verified settings argument or selects a supported configuration source
- **THEN** the Worker classifies access from the applicable process settings rather than attaching the ambient subscription

[Source](../../../internal/worker/agent/usage_access.go) · [TestClaudeSettingsArgumentFromVerifiedProcessAndExporterAncestor](../../../internal/worker/agent/usage_access_safety_test.go)

<!-- transition {"id":"worker-linux-profiles.claude-settings-source","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"classify-profile-access","outcome":"process-settings","expect":{"selectedSettingsUsed":true,"exporterUsesVerifiedAncestor":true},"source":["code:internal/worker/agent/usage_access.go","op:worker_usage"],"test":"internal/worker/agent/usage_access_safety_test.go::TestClaudeSettingsArgumentFromVerifiedProcessAndExporterAncestor","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_profiles_linux.go","internal/worker/agent/usage_access_unix.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

### Requirement: Attest isolated profiles across routine launcher behavior

A Linux Worker SHALL preserve the selected process home and provider identity while observing ordinary launcher options and native login bookkeeping. It MAY recheck Claude inventory once under an unchanged credential anchor. It SHALL withhold a native Codex binding when the invocation or configuration can choose another account or provider.

#### Scenario: Discover a stable login after an auth status metadata rewrite

- **WHEN** a Claude status command rewrites profile metadata while the same credential anchor remains present and unchanged
- **THEN** the Worker repeats the account check once and binds the profile only when the login and observed files remain stable on that retry

[Source](../../../internal/worker/agent/usage_accounts.go) · [TestActiveClaudeDiscoveryRechecksBookkeeping](../../../internal/worker/agent/usage_claude_recovery_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.claude-discovery-bookkeeping","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"attest-claude-inventory","outcome":"bookkeeping-rechecked","expect":{"stableAnchorRequired":true,"metadataRechecked":true,"separateProfiles":2},"source":["code:internal/worker/agent/usage_accounts.go","op:worker_usage"],"paths":["internal/worker/agent/usage_claude_quota.go","internal/worker/agent/usage_profiles_linux.go"],"test":"internal/worker/agent/usage_claude_recovery_linux_test.go::TestActiveClaudeDiscoveryRechecksBookkeeping","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Keep a supported sandbox override on the selected subscription

- **WHEN** a Linux Codex process supplies a supported sandbox mode while its profile and provider route remain unambiguous
- **THEN** the monitor can use that process's verified subscription and ordinary tool configuration leaves the existing binding rules in force

[Source](../../../internal/worker/agent/usage_access_unix.go) · [TestCodexInvocationOverrideCannotBorrowTheDefaultProfileAccount](../../../internal/worker/agent/usage_profiles_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.codex-sandbox-eligible","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"check-codex-launch-route","outcome":"sandbox-eligible","expect":{"sandboxPreservesSubscription":true,"correctProfileBound":true},"source":["code:internal/worker/agent/usage_access_unix.go","op:worker_usage","feature:usage.monitor.v1"],"paths":["internal/worker/agent/usage_monitor_linux.go","internal/worker/agent/usage_profiles_linux.go"],"test":"internal/worker/agent/usage_profiles_linux_test.go::TestCodexInvocationOverrideCannotBorrowTheDefaultProfileAccount","via":["test"],"logs":[],"requires":["sandbox-eligible","alternate-route-withheld"],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Hold monitor authority for a different provider route

- **WHEN** a Codex invocation or profile selects a different provider, login workspace, remote runtime or an unknown configuration override
- **THEN** the Worker withholds the native monitor binding and does not use a separate default account for that profile

[Source](../../../internal/worker/agent/usage_monitor_linux.go) · [TestCodexMonitorAllowsSandboxAndMCPConfig](../../../internal/worker/agent/usage_profiles_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.codex-routed-monitor-refused","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"check-codex-launch-route","outcome":"alternate-route-withheld","expect":{"alternateRouteBound":false,"unrelatedMCPAllowed":true},"source":["code:internal/worker/agent/usage_monitor_linux.go","op:worker_usage","feature:usage.monitor.v1"],"paths":["internal/worker/agent/usage_access_unix.go","internal/worker/agent/usage_profiles_linux_test.go"],"test":"internal/worker/agent/usage_profiles_linux_test.go::TestCodexMonitorAllowsSandboxAndMCPConfig","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

### Requirement: Resolve native Claude maintenance paths from the selected profile

The Linux Worker SHALL obtain HOME and `CLAUDE_CONFIG_DIR` from the verified process. It MAY pass one trusted absolute `XDG_DATA_HOME` under that owned HOME or profile into the account probe and installer. Restart proof SHALL retain that override. Maintenance SHALL require the owned launcher symlink at `${HOME}/.local/bin/claude` for the same native versions directory, either directly or through a verified user-owned common launcher. The Worker SHALL preserve any custom launcher at that path.

#### Scenario: Preserve the isolated Claude profile through maintenance

- **WHEN** a selected native Claude process uses its own HOME, `CLAUDE_CONFIG_DIR` and an owned `XDG_DATA_HOME` with a canonical native launcher
- **THEN** the Worker checks the same account, installs into the verified data directory and can confirm the resumed conversation under the same profile

[Source](../../../internal/worker/agent/usage_maintenance_install_linux.go) · [Native XDG case in TestUsageMaintenanceClaudeNativeTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.maintenance-claude-xdg","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-claude-maintenance-profile","outcome":"isolated-profile","requires":["isolated-profile","launch-config-refused","custom-launcher-refused"],"expect":{"dataDirectoryPreserved":true,"configurationDirectoryPreserved":true,"status":"resumed","selectedAccountVerified":true},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/testdata/usage-maintenance/main.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"noLog":"The synthetic installer and account probe verify the selected environment through their effects.","stay":"Subsequent checks can verify the same profile again."} -->

#### Scenario: Refuse unsafe Claude data directory overrides

- **WHEN** the process supplies an empty, repeated or relative data override, an override outside the selected HOME and profile, or a symbolic link as the data directory
- **THEN** the Worker rejects the override. An absent override continues to permit the normal user-local data directory

[Source](../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeDataHome](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.maintenance-claude-data-root","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"validate-claude-data-root","outcome":"unsafe-root-refused","expect":{"emptyOverrideAccepted":false,"relativeOverrideAccepted":false,"duplicateOverrideAccepted":false,"unrelatedDirectoryAccepted":false,"symlinkAccepted":false,"absentOverrideAccepted":true},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeDataHome","via":["test"],"logs":[],"noLog":"The directory probe observes the validation result without invoking an installer.","stay":"A later selection with a supported directory can be checked."} -->

#### Scenario: Explain a relative or unrelated Claude data directory

- **WHEN** maintenance reaches a selected Claude process whose data override is relative or outside the selected HOME and profile
- **THEN** the Worker returns `unsupported` with `launch_config` and leaves the installation and running conversation intact

[Source](../../../internal/worker/agent/usage_maintenance_install_linux.go) · [Rejected XDG cases in TestUsageMaintenanceClaudeNativeTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.maintenance-claude-data-refusal","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-claude-maintenance-profile","outcome":"launch-config-refused","expect":{"status":"unsupported","detail":"launch_config","installerStarted":false,"restartSent":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_linux.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"noLog":"The fixture reads the typed result and checks that neither action recorded an effect.","stay":"A supported process layout can be checked after the operator corrects the launch configuration."} -->

#### Scenario: Leave an operator-managed canonical Claude launcher intact

- **WHEN** policy allows an otherwise eligible local check and the canonical launcher is a custom script or copied executable, even if a script started a native version from the selected data directory
- **THEN** the Worker returns `unsupported` with `installer_layout`, leaves the launcher in place and withholds install and restart

[Source](../../../internal/worker/agent/usage_maintenance_install_linux.go) · [Custom and copied launcher cases in TestUsageMaintenanceClaudeNativeTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.maintenance-claude-custom-launcher","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-claude-maintenance-profile","outcome":"custom-launcher-refused","expect":{"status":"unsupported","detail":"installer_layout","customLauncherChanged":false,"installerStarted":false,"restartSent":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_linux.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"noLog":"The fixture compares the custom launcher contents and checks the absence of maintenance effects.","stay":"The operator retains control of the launcher and may later choose an eligible installation."} -->

### Requirement: Associate standalone Codex maintenance with the exact selected profile

The Linux Worker SHALL resolve the standalone Codex package from the selected process's `CODEX_HOME` or a separately verified same-user common installation. Its account lookup MUST remain bound to the selected profile. The launcher and native package MUST resolve to one eligible installation for that profile. Custom provider routes and a locally pinned installation SHALL continue to block automatic updates.

#### Scenario: Resolve an independently located standalone Codex launcher

- **WHEN** an owned launcher directory under the same attested HOME or profile selects the verified standalone package belonging to that `CODEX_HOME`
- **THEN** the Worker can identify the installation from its exact launcher. A launcher associated with another profile or an explicitly pinned package path does not qualify as the writable launcher

[Source](../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestCodexStandaloneSelectionMustBelongToExactProfile](../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.maintenance-codex-launcher-binding","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-codex-maintenance-profile","outcome":"exact-standalone-install","requires":["exact-standalone-install","local-selection-refused"],"expect":{"independentLauncherRecognized":true,"otherProfileLauncherAccepted":false,"pinnedPackageAcceptedAsLauncher":false},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestCodexStandaloneSelectionMustBelongToExactProfile","via":["test"],"logs":[],"noLog":"The fixture compares the eligible launcher to explicit and cross-profile alternatives locally.","stay":"The exact selected installation may proceed to the separate package verification checks."} -->

#### Scenario: Report a pin or unsupported provider route for standalone Codex

- **WHEN** the selected standalone Codex installation is locally pinned or its configuration routes to an unsupported provider
- **THEN** maintenance responds with `unsupported`, reports `managed` for the pinned installation or `launch_config` for the unsupported route, and downloads no package

[Source](../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestUsageMaintenanceStandaloneCodexPreservesRunningProfile](../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.maintenance-codex-local-settings","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-codex-maintenance-profile","outcome":"local-selection-refused","expect":{"status":"unsupported","pinnedInstallDetail":"managed","customRouteDetail":"launch_config","downloads":0},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_standalone_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceStandaloneCodexPreservesRunningProfile","via":["test","worker"],"logs":[],"noLog":"The typed refusal and the synthetic release request counter capture the effects.","stay":"The existing profile and its ordinary conversation remain available."} -->

### Requirement: Keep profile-specific maintenance refusals within a closed vocabulary

The maintenance result MAY carry an optional detail when its status is `unsupported`. The detail MUST be one of `managed`, `protected`, `launch_config` or `installer_layout`. The Worker MUST keep personal paths, credentials, environment contents and diagnostic text out of the result.

#### Scenario: Validate a structured maintenance refusal

- **WHEN** a maintenance reply contains an absent or bounded refusal detail, arbitrary text, or a detail on a different status
- **THEN** validation accepts the supported refusal shapes and rejects all other detail values and statuses carrying a detail

[Source](../../../internal/ops/usage_maintenance.go) · [TestUsageMaintenanceDetailIsClosed](../../../internal/ops/usage_maintenance_test.go)

<!-- transition {"id":"worker-linux-profiles.maintenance-detail-vocabulary","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"validate-maintenance-profile-detail","outcome":"closed-vocabulary","expect":{"absentDetailAccepted":true,"allowedDetailsAccepted":true,"arbitraryDetailAccepted":false,"otherStatusDetailAccepted":false},"source":["code:internal/ops/usage_maintenance.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"test":"internal/ops/usage_maintenance_test.go::TestUsageMaintenanceDetailIsClosed","via":["test"],"logs":[],"noLog":"The fixture verifies the typed result directly with synthetic diagnostic strings.","stay":"The Hub can present an accepted refusal without receiving local profile data."} -->

### Requirement: Identify a supported user-owned workspace installation

The Worker SHALL distinguish a normal interactive job that inherits a workspace marker from the service that hosts it. It MUST prove the selected pane, process lifetime, foreground job, ownership, account and trusted native installation. It SHALL preserve local routing and update restrictions.

#### Scenario: Verify workspace foreground

- **WHEN** a workspace marker appears on an ordinary Claude or Codex session
- **THEN** a verified same-user foreground job remains eligible. A service, nested agent, unsupported shell ancestry, root or unverified group does not inherit eligibility

[Source](../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.verify-workspace-foreground","actor":"worker","event":"verify-workspace-foreground","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"inheritedOnly":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->

#### Scenario: Check claude startup policy

- **WHEN** a native Claude invocation includes additional startup settings
- **THEN** the Worker permits only the recognized policy-preserving launch forms. Unknown, redirected and untrusted settings remain unsupported

[Source](../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeStartupSettings](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.check-claude-startup-policy","actor":"worker","event":"check-claude-startup-policy","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"arbitrarySettings":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeStartupSettings","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->

#### Scenario: Respect explicit update policy

- **WHEN** the selected profile has a positive, negative or malformed update setting
- **THEN** the Worker honors actual restrictions and treats only the documented explicit negative forms as false

[Source](../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeDisablePolicy](../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.respect-explicit-update-policy","actor":"worker","event":"respect-explicit-update-policy","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"policyEnforced":true},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeDisablePolicy","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->

#### Scenario: Check default codex route

- **WHEN** a selected Codex launch sets ordinary model, reasoning or sandbox preferences with the default provider
- **THEN** the Worker can verify the exact native subscription without invoking an extension or inheriting a different provider route. Custom or ambiguous routing still prevents maintenance

[Source](../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestCodexMonitorAllowsSandboxAndMCPConfig](../../../internal/worker/agent/usage_profiles_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.check-default-codex-route","actor":"worker","event":"check-default-codex-route","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"changedIdentity":false},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_access_unix.go","internal/worker/agent/usage_monitor_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"test":"internal/worker/agent/usage_profiles_linux_test.go::TestCodexMonitorAllowsSandboxAndMCPConfig","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->

#### Scenario: Verify common codex launcher

- **WHEN** an isolated profile uses a common Codex selector
- **THEN** the exact owned launcher and release chain is eligible. A custom redirect, pin or mismatched profile cannot nominate a different package

[Source](../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestCodexSharedStandaloneSelectionRequiresExactLaunchers](../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.verify-common-codex-launcher","actor":"worker","event":"verify-common-codex-launcher","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"permitsRedirect":false},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestCodexSharedStandaloneSelectionRequiresExactLaunchers","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->
