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
