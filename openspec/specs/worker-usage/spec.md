# Worker Usage Collection and Native Integration Specification

## Purpose

The Worker reports approved session and account metadata independently of console sharing. Native producers add source-attributed counters and limits after their own availability and setup checks.

## Requirements

### Requirement: Bind reporting and profile changes to the current enrollment

The Worker SHALL distinguish baseline usage reporting from permission to write native profile settings. Approval of the current enrollment does not expand terminal console permissions.

#### Scenario: Report baseline usage after approval

- **WHEN** an authenticated approval enables baseline monitoring for the current enrolled Worker
- **THEN** the Worker can report usage for in-scope sessions and local acceptance still reads false until separately recorded

[Source](../../../internal/worker/agent/usage.go) · [TestUsageEnrollmentReportsAllSessionsAfterApprovalWithoutRecordingAcceptance](../../../internal/worker/agent/usage_enrollment_verification_test.go)

<!-- transition {"id":"worker-usage.baseline","from":"worker.connected","to":"worker-usage.baseline","actor":"worker","event":"enable-usage","outcome":"default-on","entry":true,"requires":["default-on","unsupported-policy"],"expect":{"enabled":true,"source":"default_on","explicit_acceptance":false},"source":["code:internal/worker/agent/usage.go","op:worker_usage","cli:worker_usage","migration:worker/0020_usage_baseline"],"paths":["internal/worker/store/usage.go","internal/cli/worker_config_usage.go"],"test":"internal/worker/agent/usage_enrollment_verification_test.go::TestUsageEnrollmentReportsAllSessionsAfterApprovalWithoutRecordingAcceptance","via":["test"],"logs":[],"noLog":"The enrollment fixture checks the resulting grant and session projection."} -->

#### Scenario: Decline an unsupported newer usage policy

- **WHEN** the connected Hub supplies a policy version the Worker does not understand
- **THEN** usage is not enabled under that unknown policy

[Source](../../../internal/worker/agent/connector.go) · [TestUsageEnrollmentRejectsUnknownNewerPolicy](../../../internal/worker/agent/usage_enrollment_verification_test.go)

<!-- transition {"id":"worker-usage.policy-unknown","from":"worker.connected","to":"worker-usage.policy-unavailable","actor":"worker","event":"enable-usage","outcome":"unsupported-policy","expect":{"enabled":false},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/worker/store/usage.go"],"test":"internal/worker/agent/usage_enrollment_verification_test.go::TestUsageEnrollmentRejectsUnknownNewerPolicy","via":["test"],"logs":[],"noLog":"The test checks the Worker response under the unsupported policy."} -->

#### Scenario: Report usage without sharing terminal content

- **WHEN** the Hub asks for usage metadata while the Worker uses an unshared console
- **THEN** the usage report contains the eligible session metadata and a normal console access attempt remains denied

[Source](../../../internal/worker/agent/usage.go) · [TestUsageTelemetryPreservesUnsharedConsoleRestrictions](../../../internal/worker/agent/usage_acl_verification_test.go)

<!-- transition {"id":"worker-usage.unshared","from":"worker-usage.baseline","to":"worker-usage.baseline","actor":"hub","event":"sample-usage","outcome":"metadata-only","stay":"The same console ACL continues to govern terminal access.","expect":{"session_metadata_reported":true,"console_read_allowed":false},"source":["code:internal/worker/agent/usage.go"],"paths":["internal/worker/term/tmux/list.go"],"test":"internal/worker/agent/usage_acl_verification_test.go::TestUsageTelemetryPreservesUnsharedConsoleRestrictions","via":["test"],"logs":[],"noLog":"The test compares metadata and terminal operation responses."} -->

#### Scenario: Keep the supported older Hub connection functional

- **WHEN** an approved Worker reconnects to an older compatible Hub that sends no usage policy
- **THEN** the connection remains usable with usage reporting off. The Worker does not record explicit permission to edit profiles.

[Source](../../../internal/worker/store/usage.go) · [TestUsageEnrollmentKeepsLegacyHubLinkWithoutOptIn](../../../internal/worker/agent/usage_enrollment_verification_test.go)

<!-- transition {"id":"worker-usage.legacy-link","from":"worker.connected","to":"worker.connected","actor":"worker","event":"enable-legacy-usage","outcome":"compatible","expect":{"link_usable":true,"explicit_acceptance":false,"usageEnabled":false},"source":["code:internal/worker/store/usage.go"],"paths":["internal/worker/agent/usage.go"],"test":"internal/worker/agent/usage_enrollment_verification_test.go::TestUsageEnrollmentKeepsLegacyHubLinkWithoutOptIn","via":["test"],"logs":[],"noLog":"The compatibility assertion reads approval and usage acceptance.","stay":"A compatible Hub can later announce a supported usage policy."} -->

#### Scenario: Record native integration acceptance for the reviewed enrollment

- **WHEN** the owner reviews usage disclosure and accepts for the current Worker and Hub
- **THEN** the Worker records explicit acceptance for that enrollment. A review identifying a different Worker, owner or Hub cannot accept for this one

[Source](../../../internal/cli/worker_config_usage.go) · [TestUsageCLILocalReviewAndAcceptance](../../../internal/cli/usage_hub_client_test.go)

<!-- transition {"id":"worker-usage.accept","from":"worker-usage.baseline","to":"worker-usage.integration-accepted","actor":"operator","event":"accept-native","outcome":"recorded","expect":{"explicit_acceptance":true,"current_enrollment_required":true},"source":["code:internal/cli/worker_config_usage.go","cli:worker config usage","migration:worker/0012_usage_registration"],"paths":["internal/worker/store/usage.go"],"test":"internal/cli/usage_hub_client_test.go::TestUsageCLILocalReviewAndAcceptance","via":["test"],"logs":[],"noLog":"The CLI test checks enrollment fields and the resulting acceptance."} -->

#### Scenario: Require authenticated welcome to establish baseline after migration

- **WHEN** the Worker opens state migrated from before baseline reporting
- **THEN** the saved enrollment remains available. The Worker can establish baseline reporting after a matching authenticated welcome

[Source](../../../internal/worker/store/usage.go) · [TestUsageBaselineMigrationWaitsForAuthenticatedWelcome](../../../internal/worker/store/usage_migration_verification_test.go)

<!-- transition {"id":"worker-usage.migration","from":"worker-usage.baseline","to":"worker-usage.baseline","actor":"worker","event":"migrate-usage","outcome":"welcome-gated","stay":"Subsequent reports use the current enrollment grant.","expect":{"grant_before_welcome":false,"grant_after_welcome":true},"source":["code:internal/worker/store/usage.go","migration:worker/0018_usage_intent_registration","migration:worker/0019_usage_intent_registration_end"],"paths":["internal/worker/store/migrations/0020_usage_baseline.sql"],"test":"internal/worker/store/usage_migration_verification_test.go::TestUsageBaselineMigrationWaitsForAuthenticatedWelcome","via":["test"],"logs":[],"noLog":"The migration fixture compares grants before and after the matching welcome."} -->

### Requirement: Detect and bound observed session usage

The Worker SHALL collect session metadata from the terminal host and verified harness evidence. Secrets, command arguments, task text and raw endpoints do not enter the usage report.

#### Scenario: Project usage metadata without command arguments or task text

- **WHEN** a reporting snapshot includes a session with a command, task text and a detectable harness
- **THEN** the outgoing report carries the supported session and harness metadata without the command arguments or task text

[Source](../../../internal/worker/agent/usage.go) · [TestUsageProjectionDropsTaskTextAndCommandArguments](../../../internal/worker/agent/usage_test.go)

<!-- transition {"id":"worker-usage.session-summary","from":"worker-usage.baseline","to":"worker-usage.usage-reported","actor":"worker","event":"snapshot","outcome":"sanitized","expect":{"harness_reported":true,"command_arguments_reported":false,"task_text_reported":false},"source":["code:internal/worker/agent/usage.go"],"paths":["internal/worker/term/tmux/list.go"],"test":"internal/worker/agent/usage_test.go::TestUsageProjectionDropsTaskTextAndCommandArguments","via":["test"],"logs":[],"noLog":"The test checks serialized report fields."} -->

#### Scenario: Read only approved environment evidence from an owned process

- **WHEN** the Worker examines a located harness process to classify its access
- **THEN** it verifies process ownership and reduces credential evidence to presence and safe category information

[Source](../../../internal/worker/agent/usage_access.go) · [TestReadProcessEnvKeepsNoSecretAndOnlyOwnProcesses](../../../internal/worker/agent/usage_access_safety_test.go)

<!-- transition {"id":"worker-usage.owner-process","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"classify-access","outcome":"sanitized","stay":"Later snapshots can update the access category using current process evidence.","requires":["sanitized","unverified"],"expect":{"foreign_process_evidence":false,"credential_values_returned":false},"source":["code:internal/worker/agent/usage_access.go"],"paths":["internal/worker/agent/usage_access_unix.go"],"test":"internal/worker/agent/usage_access_safety_test.go::TestReadProcessEnvKeepsNoSecretAndOnlyOwnProcesses","via":["test"],"logs":[],"noLog":"The test checks projected process data for credential canaries."} -->

#### Scenario: Leave access unknown without verified process evidence

- **WHEN** the Worker cannot verify the process supplying a session’s credentials
- **THEN** the usage report leaves the access mode unknown instead of guessing its account

[Source](../../../internal/worker/agent/usage_access.go) · [TestSessionWithoutVerifiedProcessHasUnknownAccess](../../../internal/worker/agent/usage_access_safety_test.go)

<!-- transition {"id":"worker-usage.access-unknown","from":"worker-usage.usage-reported","to":"worker-usage.access-unverified","actor":"worker","event":"classify-access","outcome":"unverified","end":true,"expect":{"mode":"unknown","account_guessed":false},"source":["code:internal/worker/agent/usage_access.go"],"paths":["internal/worker/agent/usage.go"],"test":"internal/worker/agent/usage_access_safety_test.go::TestSessionWithoutVerifiedProcessHasUnknownAccess","via":["test"],"logs":[],"noLog":"The fixture checks the absent attribution on unverified input."} -->

#### Scenario: Keep a usable report when optional quota detail is too large

- **WHEN** a usage projection would exceed its encoding limit because of optional quota detail
- **THEN** the Worker trims optional detail and retains the usable in-scope session report

[Source](../../../internal/worker/agent/usage.go) · [TestFitUsageReportDropsOversizedQuotaDetailNotTheReport](../../../internal/worker/agent/usage_snapshot_test.go)

<!-- transition {"id":"worker-usage.bounded","from":"worker-usage.usage-reported","to":"worker-usage.report-bounded","actor":"worker","event":"fit-report","outcome":"trimmed","end":true,"expect":{"report_retained":true,"optional_details_trimmed":true},"source":["code:internal/worker/agent/usage.go"],"paths":["internal/ops/usage.go"],"test":"internal/worker/agent/usage_snapshot_test.go::TestFitUsageReportDropsOversizedQuotaDetailNotTheReport","via":["test"],"logs":[],"noLog":"The test checks the bounded serialized report."} -->

#### Scenario: Coalesce inventory and bound manual refreshes

- **WHEN** an authorized Hub asks for fresh inventory while a prior scan is cached or another scan is running
- **THEN** the Worker allows an eligible refresh within its cooldown policy. A cancelled scan cannot consume the refresh cooldown

[Source](../../../internal/worker/agent/usage.go) · [TestUsageCancelledForcedScanDoesNotSpendTheCooldown](../../../internal/worker/agent/usage_probe_unix_test.go)

<!-- transition {"id":"worker-usage.inventory-refresh","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"refresh-inventory","outcome":"bounded","stay":"Another eligible request can refresh the inventory.","expect":{"cancelled_refresh_consumes_cooldown":false},"source":["code:internal/worker/agent/usage.go"],"paths":["internal/worker/agent/usage_accounts.go"],"test":"internal/worker/agent/usage_probe_unix_test.go::TestUsageCancelledForcedScanDoesNotSpendTheCooldown","via":["test"],"logs":[],"noLog":"The test measures inventory calls and cooldown after cancellation."} -->

#### Scenario: Use the native read-only Codex account interface

- **WHEN** the Worker needs subscription identity or native quota from Codex
- **THEN** an independent local app-server connection reads account identity and, for the matching requested account, its supported quota windows. It sends no prompt and opens no coding thread

[Source](../../../internal/worker/agent/usage_accounts.go) · [TestUsageNativeReadOnlyCodexRPC](../../../internal/worker/agent/usage_accounts_test.go)

<!-- transition {"id":"worker-usage.codex-native-query","from":"worker-usage.usage-reported","to":"worker-usage.native-account","actor":"worker","event":"probe-account","outcome":"read-only","end":true,"expect":{"identity_before_quota":true,"thread_opened":false,"prompt_sent":false},"source":["code:internal/worker/agent/usage_accounts.go"],"paths":["internal/worker/agent/usage.go"],"test":"internal/worker/agent/usage_accounts_test.go::TestUsageNativeReadOnlyCodexRPC","via":["test"],"logs":[],"noLog":"The fixture inspects the native JSON-RPC operation sequence."} -->

#### Scenario: Represent API credentials through safe identity and labels

- **WHEN** the Worker observes API access with a recognizable provider and credential
- **THEN** the usage report uses the scoped credential identity and a bounded masked hint without the raw key or endpoint host

[Source](../../../internal/worker/agent/usage_accounts.go) · [TestUsageCredentialProjectionKeepsAuthorityOutOfSafeLabels](../../../internal/worker/agent/usage_credential_boundary_test.go)

<!-- transition {"id":"worker-usage.api-identity","from":"worker-usage.usage-reported","to":"worker-usage.api-account","actor":"worker","event":"identify-api","outcome":"masked","end":true,"expect":{"raw_credential_reported":false,"unsafe_endpoint_in_label":false},"source":["code:internal/worker/agent/usage_accounts.go"],"paths":["internal/worker/store/usage_access_account.go"],"test":"internal/worker/agent/usage_credential_boundary_test.go::TestUsageCredentialProjectionKeepsAuthorityOutOfSafeLabels","via":["test"],"logs":[],"noLog":"The test scans the usage projection for authority material."} -->

### Requirement: Install and preserve supported native producers

Native integration SHALL require explicit enrollment acceptance and current local policy. Installation SHALL preserve supported existing settings and leave managed or unsafe settings alone.

#### Scenario: Add the Claude producer beside the existing status line

- **WHEN** a permitted Worker installs its Claude usage producer in a usable profile
- **THEN** the integration preserves other settings and the previous status-line command. Repeating the installation does not add another managed instance

[Source](../../../internal/cli/usage_integrate.go) · [TestUsageIntegrateClaudePreservesProfileSettingsAndIsIdempotent](../../../internal/cli/usage_integrate_test.go)

<!-- transition {"id":"worker-usage.install-claude","from":"worker-usage.integration-accepted","to":"worker-usage.claude-integrated","actor":"operator","event":"install-claude","outcome":"installed","requires":["installed","refused","conflict"],"expect":{"existing_settings_preserved":true,"duplicate_hooks":0},"source":["code:internal/cli/usage_integrate.go","cli:worker config usage integrate claude","setting:usage_claude_exporter","worker:exporter","cli:worker config usage integrate"],"paths":["internal/cli/usage_autoinstall.go"],"test":"internal/cli/usage_integrate_test.go::TestUsageIntegrateClaudePreservesProfileSettingsAndIsIdempotent","via":["test"],"logs":[],"noLog":"The test rereads the settings and manifest after two installs."} -->

#### Scenario: Renew a Claude usage producer that holds an older registration token

- **WHEN** the producer's manifest holds the registration token of the older formula for the same Worker enrollment, and its binary, state directory and shell are the Worker's own
- **THEN** the Worker rewrites the manifest with the current token at its next installation pass and the producer's samples and events are recorded again without restarting Claude Code; a manifest of another setup stays a conflict, is not rewritten, and the conflict is logged once

[Source](../../../internal/cli/usage_integrate.go) · [TestUsageIntegrateClaudeRefreshesOlderGrantToken](../../../internal/cli/usage_integrate_grant_test.go)

<!-- transition {"id":"worker-usage.claude-renew-token","from":"worker-usage.claude-integrated","to":"worker-usage.claude-integrated","actor":"worker","event":"install-claude","outcome":"token-renewed","stay":"The producer stays installed with the current token.","expect":{"manifest_rewritten":true,"foreign_manifest_rewritten":false,"samples_recorded_after":true},"source":["code:internal/cli/usage_integrate.go"],"paths":["internal/cli/usage_autoinstall.go","internal/worker/store/usage.go"],"test":"internal/cli/usage_integrate_grant_test.go::TestUsageIntegrateClaudeRefreshesOlderGrantToken","via":["test"],"logs":[],"noLog":"The test reads the manifest and the recorded samples."} -->

#### Scenario: Leave unsafe settings and unaccepted profiles unchanged

- **WHEN** a Claude profile cannot be safely edited
- **THEN** the CLI refuses integration and leaves the existing profile unchanged

[Source](../../../internal/cli/usage_integrate.go) · [TestUsageIntegrateClaudeRefusesUnsafeSettingsAndMissingConsent](../../../internal/cli/usage_integrate_test.go)

<!-- transition {"id":"worker-usage.claude-refuse","from":"worker-usage.integration-accepted","to":"worker-usage.integration-refused","actor":"operator","event":"install-claude","outcome":"refused","end":true,"expect":{"profile_modified":false,"new_manifest":false},"source":["code:internal/cli/usage_integrate.go"],"paths":["internal/cli/usage_autoinstall.go"],"test":"internal/cli/usage_integrate_test.go::TestUsageIntegrateClaudeRefusesUnsafeSettingsAndMissingConsent","via":["test"],"logs":[],"noLog":"The test compares the profile files after refusal."} -->

#### Scenario: Keep a concurrent settings save

- **WHEN** another process writes Claude settings while the Worker installs its exporter
- **THEN** the Worker detects the conflict, does not overwrite the user’s newer settings and does not leave an invalid integration manifest

[Source](../../../internal/cli/usage_integrate.go) · [TestInstallKeepsAConcurrentClaudeSaveAndReportsAConflict](../../../internal/cli/usage_exporter_safety_test.go)

<!-- transition {"id":"worker-usage.claude-conflict","from":"worker-usage.integration-accepted","to":"worker-usage.integration-refused","actor":"operator","event":"install-claude","outcome":"conflict","expect":{"new_settings_overwritten":false,"conflict_reported":true},"source":["code:internal/cli/usage_integrate.go"],"test":"internal/cli/usage_exporter_safety_test.go::TestInstallKeepsAConcurrentClaudeSaveAndReportsAConflict","via":["test"],"logs":[],"noLog":"The fixture compares the new settings and integration manifest."} -->

#### Scenario: Restore the previous Claude status line on removal

- **WHEN** an operator removes Minion’s Claude integration from its installed profile
- **THEN** the prior status line is restored and only the integration’s own hooks and manifest are retired. Repeating removal is harmless

[Source](../../../internal/cli/usage_integrate.go) · [TestUsageIntegrateClaudeRemoveRestoresPreviousStatusLineAndIsIdempotent](../../../internal/cli/usage_integrate_test.go)

<!-- transition {"id":"worker-usage.claude-remove","from":"worker-usage.claude-integrated","to":"worker-usage.claude-removed","actor":"operator","event":"remove-claude","outcome":"removed","end":true,"expect":{"previous_line_restored":true,"manifest_removed":true,"second_remove_safe":true},"source":["code:internal/cli/usage_integrate.go"],"test":"internal/cli/usage_integrate_test.go::TestUsageIntegrateClaudeRemoveRestoresPreviousStatusLineAndIsIdempotent","via":["test"],"logs":[],"noLog":"The test reads the final profile state after repeated removal."} -->

#### Scenario: Add supported Codex activity hooks without replacing user hooks

- **WHEN** the eligible Worker with explicit acceptance configures a supported Codex release for activity export
- **THEN** existing user hooks remain, managed hooks are merged once and the hook payload yields lifecycle metadata

[Source](../../../internal/cli/usage_codex.go) · [TestCodexHookMergePreservesUserHooksAndIsIdempotent](../../../internal/cli/usage_codex_test.go)

<!-- transition {"id":"worker-usage.codex-hooks","from":"worker-usage.integration-accepted","to":"worker-usage.codex-integrated","actor":"worker","event":"install-codex","outcome":"installed","expect":{"user_hooks_preserved":true,"reinstall_duplicates":0},"source":["code:internal/cli/usage_codex.go","setting:usage_codex_exporter","cli:worker config usage integrate _codex-export"],"paths":["internal/cli/usage_autoinstall.go"],"test":"internal/cli/usage_codex_test.go::TestCodexHookMergePreservesUserHooksAndIsIdempotent","via":["test"],"logs":[],"noLog":"The fixture compares the managed and user hooks across installs."} -->

#### Scenario: Skip edits to Codex hooks without explicit acceptance

- **WHEN** Codex is present but the local enrollment has not accepted native integration
- **THEN** the profile hook file is left unchanged

[Source](../../../internal/cli/usage_codex.go) · [TestCodexExporterRequiresAcceptedUsage](../../../internal/cli/usage_codex_test.go)

<!-- transition {"id":"worker-usage.codex-no-consent","from":"worker-usage.baseline","to":"worker-usage.integration-refused","actor":"worker","event":"install-codex","outcome":"consent-missing","expect":{"hooks_written":false},"source":["code:internal/cli/usage_codex.go"],"paths":["internal/cli/worker_config_usage.go"],"test":"internal/cli/usage_codex_test.go::TestCodexExporterRequiresAcceptedUsage","via":["test"],"logs":[],"noLog":"The fixture compares the hook configuration before and after the attempted setup."} -->

### Requirement: Normalize native counters, costs, quota and lifecycle observations

The Worker SHALL preserve the source, age and presence of supported measurements. Session cost, token counters, provider subscription windows and gateway limits remain separate facts.

#### Scenario: Project the native status line with measurement units

- **WHEN** a configured Claude session provides native status-line counters, an estimated cost and context usage
- **THEN** the Worker preserves the estimate as USD, durations in milliseconds, and the latest response token counts separately from session totals

[Source](../../../internal/worker/agent/usage_native.go) · [TestClaudeStatuslineGolden](../../../internal/worker/agent/usage_native_test.go)

<!-- transition {"id":"worker-usage.claude-native","from":"worker-usage.claude-integrated","to":"worker-usage.native-sample","actor":"harness","event":"status-line","outcome":"normalized","expect":{"cost_kind":"estimated-usd","duration_unit":"milliseconds","latest_response_separate":true},"source":["code:internal/worker/agent/usage_native.go","cli:worker config usage integrate _claude-export","cli:worker config usage record","migration:worker/0014_harness_titles"],"paths":["internal/cli/usage_integrate_export.go"],"test":"internal/worker/agent/usage_native_test.go::TestClaudeStatuslineGolden","via":["test"],"logs":[],"noLog":"The golden report compares the normalized fields."} -->

#### Scenario: Keep gateway budgets out of subscription quota

- **WHEN** a native status line reports gateway spend or an upstream quota for a custom endpoint
- **THEN** the budget stays on the session. It does not become a subscription quota window

[Source](../../../internal/worker/agent/usage_native.go) · [TestClaudeGatewayBudgetDoesNotBecomeSubscriptionQuota](../../../internal/worker/agent/usage_native_test.go)

<!-- transition {"id":"worker-usage.gateway-budget","from":"worker-usage.native-sample","to":"worker-usage.native-sample","actor":"worker","event":"classify-budget","outcome":"session-only","stay":"Later subscription limits require their own eligible source evidence.","expect":{"source":"session","subscription_window_from_budget":false},"source":["code:internal/worker/agent/usage_native.go"],"paths":["internal/worker/store/usage_native.go"],"test":"internal/worker/agent/usage_native_test.go::TestClaudeGatewayBudgetDoesNotBecomeSubscriptionQuota","via":["test"],"logs":[],"noLog":"The fixture identifies the exact report location of the budget."} -->

#### Scenario: Keep observed quota freshness across repeated idle snapshots

- **WHEN** a status line repeats a previously seen limit while the session is idle, also with a reset time that differs by a second
- **THEN** the store keeps the prior effective quota observation without making it appear newly sampled. Without API counters only a window that says something new is dated anew, every other window keeps its age

[Source](../../../internal/worker/store/usage_native.go) · [TestNativeUsageIdleResendDoesNotFlipAccountLimits](../../../internal/worker/store/usage_native_limits_test.go)

<!-- transition {"id":"worker-usage.idle-limits","from":"worker-usage.native-sample","to":"worker-usage.native-sample","actor":"worker","event":"save-limits","outcome":"freshness-preserved","stay":"A new qualifying observation can update the quota window.","expect":{"idle_resend_refreshes_sample":false},"source":["code:internal/worker/store/usage_native.go"],"paths":["internal/worker/agent/usage_native.go"],"test":"internal/worker/store/usage_native_limits_test.go::TestNativeUsageIdleResendDoesNotFlipAccountLimits","via":["test"],"logs":[],"noLog":"The fixture reads the merged window and timestamp."} -->

#### Scenario: Deduplicate native writes under the current enrollment

- **WHEN** a native producer retries an observation or the enrollment generation changes before its write
- **THEN** a repeated eligible sample is deduplicated and a stale enrollment cannot commit newer activity

[Source](../../../internal/worker/store/usage_native.go) · [TestNativeUsageRetriesAndGenerationFence](../../../internal/worker/store/usage_native_test.go)

<!-- transition {"id":"worker-usage.native-retry","from":"worker-usage.native-sample","to":"worker-usage.native-sample","actor":"worker","event":"save-sample","outcome":"fenced","stay":"The current enrollment may submit a new eligible observation.","expect":{"duplicate_observations":0,"stale_write_accepted":false},"source":["code:internal/worker/store/usage_native.go"],"paths":["internal/worker/agent/usage_native.go"],"test":"internal/worker/store/usage_native_test.go::TestNativeUsageRetriesAndGenerationFence","via":["test"],"logs":[],"noLog":"The test checks row counts and a fenced write."} -->

#### Scenario: Record Codex lifecycle metadata without session counters

- **WHEN** trusted Codex hooks emit a configured lifecycle event from the local session
- **THEN** the Worker records the supported event identity and timing without deriving token or cost counters from absent telemetry

[Source](../../../internal/cli/usage_codex.go) · [TestCodexLifecycleMetadata](../../../internal/cli/usage_codex_test.go)

<!-- transition {"id":"worker-usage.codex-lifecycle","from":"worker-usage.codex-integrated","to":"worker-usage.codex-sample","actor":"harness","event":"lifecycle","outcome":"metadata","end":true,"expect":{"event_recorded":true,"token_numbers_invented":false},"source":["code:internal/cli/usage_codex.go"],"paths":["internal/worker/agent/usage_native.go"],"test":"internal/cli/usage_codex_test.go::TestCodexLifecycleMetadata","via":["test"],"logs":[],"noLog":"The fixture reads the projected native observation."} -->

#### Scenario: Treat an explicit Claude SessionEnd as stopped

- **WHEN** a Claude session emits SessionEnd while the containing terminal remains present
- **THEN** its harness run becomes stopped while terminal existence remains separate. A harness process attested in the same report stays live, whatever run the last status line named

[Source](../../../internal/worker/store/usage_native.go) · [TestNativeUsageMarksAClaudeRunStoppedBySessionEnd](../../../internal/worker/store/usage_native_limits_test.go)

<!-- transition {"id":"worker-usage.session-end","from":"worker-usage.native-sample","to":"worker-usage.harness-ended","actor":"harness","event":"lifecycle","outcome":"stopped","end":true,"expect":{"harness_run_stopped":true,"terminal_gone_required":false},"source":["code:internal/worker/store/usage_native.go"],"paths":["internal/cli/usage_integrate_export.go"],"test":"internal/worker/store/usage_native_limits_test.go::TestNativeUsageMarksAClaudeRunStoppedBySessionEnd","via":["test"],"logs":[],"noLog":"The test reads the final native run status."} -->

### Requirement: Preserve verified account attribution and genuine exporter measurements

A Worker SHALL keep the native subscription label distinct from presentation metadata and report it only when verified. A cached exporter sample MUST NOT replace another current account. A redraw without quota SHALL preserve the previous measured windows and time only within their matching identity scope. Where no process access is readable, an explicit attribution SHALL survive unknown session access.

#### Scenario: Project verified provider labels without spilling credential material

- **WHEN** the native account query returns an account address in a supported subscription profile
- **THEN** the Worker presents a bounded native label and keeps raw authentication and profile material out of the report

[Source](../../../internal/worker/agent/usage_accounts.go) · [TestNativeLoginLabelLongAddressStaysWithinTheWireBound](../../../internal/worker/agent/usage_accounts_test.go)

<!-- transition {"id":"worker-usage.native-label-bounds","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"project-native-account","outcome":"bounded-label","expect":{"nativeLabelWithinWireBound":true},"source":["code:internal/worker/agent/usage_accounts.go","op:worker_usage"],"test":"internal/worker/agent/usage_accounts_test.go::TestNativeLoginLabelLongAddressStaysWithinTheWireBound","via":["test"],"logs":[],"paths":["internal/ops/usage.go","internal/worker/agent/usage.go","internal/hub/store/usage_read.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Refuse stale exporter account attribution

- **WHEN** a native exporter record for an earlier account conflicts with the newly verified active subscription in the same terminal session
- **THEN** the current native identity retains precedence and the earlier account cannot replace the session binding

[Source](../../../internal/worker/store/usage_native.go) · [TestNativeUsageCannotReplaceTheActiveSubscription](../../../internal/worker/store/usage_native_test.go)

<!-- transition {"id":"worker-usage.exporter-account-conflict","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"merge-native-session","outcome":"verified-account-wins","expect":{"staleAccountSelected":false,"currentAccountPreserved":true},"source":["code:internal/worker/store/usage_native.go","op:worker_usage"],"test":"internal/worker/store/usage_native_test.go::TestNativeUsageCannotReplaceTheActiveSubscription","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_profiles_linux.go","internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep measurement time on an empty exporter redraw

- **WHEN** a compatible Claude status line supplies measured quota and later redraws without windows for the same scope
- **THEN** the Worker retains the measured windows with their prior observation time

[Source](../../../internal/worker/store/usage_native.go) · [TestNativeUsageClaudeRedrawWithoutWindowsKeepsObservationTime](../../../internal/worker/store/usage_native_limits_test.go)

<!-- transition {"id":"worker-usage.exporter-same-scope","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"merge-exporter-windows","outcome":"previous-time","expect":{"previousWindowsPreserved":true,"quotaTimeAdvanced":false},"source":["code:internal/worker/store/usage_native.go","op:worker_usage"],"test":"internal/worker/store/usage_native_limits_test.go::TestNativeUsageClaudeRedrawWithoutWindowsKeepsObservationTime","via":["test"],"logs":[],"paths":["internal/cli/usage_integrate_export.go","internal/ops/usage_windows_merge.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Stop carrying exporter windows after an identity change

- **WHEN** an automatic Claude exporter redraw follows a change of verified process scope or provider account
- **THEN** the Worker keeps old windows with their original evidence and gives no earlier windows to the new scope

[Source](../../../internal/cli/usage_integrate_export.go) · [TestAutoClaudeExporterKeepsMeasuredWindowsOnlyInCurrentScope](../../../internal/cli/usage_active_linux_test.go)

<!-- transition {"id":"worker-usage.exporter-scope-change","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"merge-exporter-windows","outcome":"scope-changed","expect":{"oldQuotaImported":false,"sameScopePreservesQuota":true},"source":["code:internal/cli/usage_integrate_export.go","op:worker_usage"],"test":"internal/cli/usage_active_linux_test.go::TestAutoClaudeExporterKeepsMeasuredWindowsOnlyInCurrentScope","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_profiles_linux.go","internal/worker/store/usage_native.go","internal/worker/agent/usage.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep an explicit attribution on a Worker without process access

- **WHEN** a Worker on a platform without process access (Windows) reports a Claude or Codex session whose access is unknown, and a subscription observation the operator attributed (a manual record or an exporter bound to an account or profile) was recorded for it
- **THEN** the session keeps that account and its account row as in v0.35.15, unless another run of the same host session observed API access or another subscription. An auto-discovered or unmarked account is not kept, and a queued event keeps only its own matching account or none. On a platform with process access the same session drops the attribution; API access, a different verified account or a subscription without its verified account win on both

[Source](../../../internal/worker/store/usage_native.go) · [TestNativeUsageAttributionFollowsTheProcessAccessCapability](../../../internal/worker/store/usage_native_access_test.go)

<!-- transition {"id":"worker-usage.attribution-without-process-access","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"merge-native-session","outcome":"explicit-attribution-kept","guard":"platform without process access","expect":{"attributedAccountKept":true,"autoDiscoveredAccountKept":false,"ambiguousHostSessionAttributed":false,"eventMovedToAnotherAccount":false,"apiAccessWins":true,"otherVerifiedAccountWins":true,"linuxRuleUnchanged":true},"source":["code:internal/worker/store/usage_native.go","op:worker_usage"],"paths":["internal/worker/agent/usage.go","internal/worker/agent/usage_access.go","internal/worker/agent/usage_access_other.go","internal/worker/agent/usage_access_unix.go"],"test":"internal/worker/store/usage_native_access_test.go::TestNativeUsageAttributionFollowsTheProcessAccessCapability","via":["test"],"logs":[],"noLog":"The named tests read the merged report; the merge writes no log.","stay":"Later snapshots and native observations update the session under the same rule."} -->

### Requirement: Read Claude Code quota without a user turn

A compatible Worker SHALL obtain structured Claude Code quota only for a current verified first-party subscription account. It MUST use a bounded, isolated, metadata-only exchange with no user turn, deferred work or behavior analysis. Output SHALL exclude credentials, tool content and raw provider diagnostics.

#### Scenario: Make an isolated Claude quota control exchange

- **WHEN** a compatible Linux Worker receives an account-specific Claude usage request for a currently active verified profile
- **THEN** the Worker verifies the profile login around the request, initializes the restricted CLI, and sends only the supported quota control command with behavior analysis disabled

[Source](../../../internal/worker/agent/usage_claude_quota.go) · [TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn](../../../test/e2e/usage_claude_quota_linux_test.go)

<!-- transition {"id":"worker-usage.claude-detached-control","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"read-claude-quota","outcome":"metadata-only","expect":{"initializes":true,"behaviorAnalysisDisabled":true,"userTurns":0,"backgroundEndpointOnly":true},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"test/e2e/usage_claude_quota_linux_test.go::TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage.go","internal/worker/agent/usage_accounts.go","internal/worker/agent/usage_profiles_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Project only usable subscription windows

- **WHEN** the detached response provides recognized subscription windows with zero, exhausted or unknown-reset readings
- **THEN** the Worker keeps measured percentages and usable future resets, leaves missing resets and pace unknown, and drops other provider content. A provider date that is still to come counts as two minutes old, and one from before the cycle of a window as the start of that cycle

[Source](../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaControlExchange](../../../internal/worker/agent/usage_claude_quota_test.go)

<!-- transition {"id":"worker-usage.claude-projection","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"decode-claude-quota","outcome":"usable-windows","expect":{"actualZeroPreserved":true,"exhaustionPreserved":true,"missingResetPreserved":true,"unknownResetPace":"unknown","rawProviderContent":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/worker/agent/usage_claude_quota_test.go::TestClaudeQuotaControlExchange","via":["test"],"logs":[],"paths":["internal/ops/usage.go","internal/ops/usage_windows_merge.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Decline unsupported, mismatched and unavailable quota responses

- **WHEN** the CLI lacks the detached capability, requests deferred work, has the wrong provider identity or returns no usable quota
- **THEN** the Worker reports a content-free refusal without supplying a user message or inventing a measurement

[Source](../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaControlExchange](../../../internal/worker/agent/usage_claude_quota_test.go)

<!-- transition {"id":"worker-usage.claude-incompatible","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"decode-claude-quota","outcome":"unavailable-or-unsupported","expect":{"userTurns":0,"unknownReadInventsMeasurement":false,"wrongAccountAccepted":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/worker/agent/usage_claude_quota_test.go::TestClaudeQuotaControlExchange","via":["test"],"logs":[],"paths":["internal/worker/agent/usage.go","internal/worker/agent/usage_accounts.go","internal/ops/usage_monitor.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Stop a detached exchange on excess or unexpected messages

- **WHEN** the child exceeds the bounded response or emits a tool request or unrelated message
- **THEN** the Worker stops the read before requesting further quota and returns a fixed error without reflecting that message

[Source](../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaProtocolRefusesExcessAndOtherRequests](../../../internal/worker/agent/usage_claude_quota_test.go)

<!-- transition {"id":"worker-usage.claude-protocol-bounds","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"decode-claude-quota","outcome":"invalid-protocol","expect":{"quotaQuerySent":false,"rawErrorReflected":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/worker/agent/usage_claude_quota_test.go::TestClaudeQuotaProtocolRefusesExcessAndOtherRequests","via":["test"],"logs":[],"paths":["internal/worker/agent/usage.go","internal/ops/usage.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Recheck the detached reader’s account, organization and plan

- **WHEN** a detached initialization or quota reply identifies a different token source, organization, account or plan or fails to identify the plan
- **THEN** the Worker discards the reply without attaching quota to the earlier verified account

[Source](../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaControlExchange](../../../internal/worker/agent/usage_claude_quota_test.go)

<!-- transition {"id":"worker-usage.claude-subscription-proof","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"decode-claude-quota","outcome":"subscription-mismatch","expect":{"mismatchedAccountAccepted":false,"mismatchedOrganizationAccepted":false,"missingOrReplacementPlanAccepted":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/worker/agent/usage_claude_quota_test.go::TestClaudeQuotaControlExchange","via":["test"],"logs":[],"paths":["internal/worker/agent/usage.go","internal/worker/agent/usage_accounts.go","internal/worker/agent/usage_profiles_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

### Requirement: Reconcile Claude plan labels without changing subscription identity

The Linux Worker SHALL recognize compatible labels for the verified Max 20x tier. It MUST still verify the current account and active profile before and after the read and MUST withhold quota whenever that verification fails.

#### Scenario: Read weekly-only quota for separate Ultra profiles

- **WHEN** two isolated profiles identify Max 20x as max and initialize with the Claude Ultra title
- **THEN** the Worker reports the two independent Ultra accounts and their measured weekly windows without a fabricated five-hour window, console sharing or a model turn

[Source](../../../internal/worker/agent/usage_claude_quota.go) · [TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn](../../../test/e2e/usage_claude_quota_linux_test.go)

<!-- transition {"id":"worker-usage.ultra-weekly","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"reconcile-claude-plan","outcome":"verified-ultra","expect":{"ultraAccounts":2,"weeklyObserved":true,"syntheticFiveHour":false,"sharedConsoles":0,"userTurns":0},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"test/e2e/usage_claude_quota_linux_test.go::TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go"],"noLog":"The assertion compares the native control exchange or the independently observed report.","stay":"The current profile remains subject to a new check on a later lease."} -->

#### Scenario: Reject conflicting tiers and identities

- **WHEN** a title or a generic family contradicts the selected subscription tier, account or organization
- **THEN** the Worker refuses that evidence and does not publish quota for the selection

[Source](../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeUltraQuotaBoundary](../../../internal/worker/agent/usage_claude_quota_test.go)

<!-- transition {"id":"worker-usage.ultra-guard","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"reconcile-claude-plan","outcome":"incompatible-evidence","expect":{"wrongAccountAccepted":false,"wrongTierAccepted":false,"ordinaryMaxRelabeled":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/worker/agent/usage_claude_quota_test.go::TestClaudeUltraQuotaBoundary","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go"],"noLog":"The assertion compares the native control exchange or the independently observed report.","stay":"The current profile remains subject to a new check on a later lease."} -->

#### Scenario: Distinguish a missing profile from a changed login

- **WHEN** a lookup loses the current profile, times out or has only insufficient login evidence
- **THEN** the Worker reports temporary unavailability and publishes no reading or invented identity change

[Source](../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaEvidenceGap](../../../internal/worker/agent/usage_claude_quota_test.go)

<!-- transition {"id":"worker-usage.claude-proof-gap","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"reconcile-claude-plan","outcome":"unavailable-evidence","expect":{"temporary":true,"reportedReplacement":false,"quotaPublished":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/worker/agent/usage_claude_quota_test.go::TestClaudeQuotaEvidenceGap","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go"],"noLog":"The assertion compares the native control exchange or the independently observed report.","stay":"The current profile remains subject to a new check on a later lease."} -->

#### Scenario: Recheck a profile after ordinary startup bookkeeping

- **WHEN** only the metadata file changes and the credential file remains present and unchanged
- **THEN** a detached reader can recheck the native identity while a different credential generation or a missing credential anchor cannot use this exception

[Source](../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaBookkeepingGuard](../../../internal/worker/agent/usage_claude_quota_test.go)

<!-- transition {"id":"worker-usage.claude-bookkeeping","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"reconcile-claude-plan","outcome":"native-recheck","expect":{"metadataOnlyRecheck":true,"changedCredentialAccepted":false,"unanchoredRewriteAccepted":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/worker/agent/usage_claude_quota_test.go::TestClaudeQuotaBookkeepingGuard","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go"],"noLog":"The assertion compares the native control exchange or the independently observed report.","stay":"The current profile remains subject to a new check on a later lease."} -->

### Requirement: Recover a detached quota lease after a profile change

A Linux Worker SHALL obtain fresh proof for the exact known active Claude profile before collecting quota from a changed credential generation. It MUST verify the current account and subscription throughout the exchange. A change during the read SHALL withhold that reading. A later eligible lease MAY independently verify the same account on a stable generation.

#### Scenario: Recover the same subscription before the next inventory scan

- **WHEN** the credential generation of an already verified and currently active Claude profile has changed and becomes stable before a later quota lease
- **THEN** the Worker verifies the native account on that exact profile and returns its usable windows when available, while the independent profile and its measurements remain separate

[Source](../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaRecoversVerifiedProfileAfterRotation](../../../internal/worker/agent/usage_claude_recovery_linux_test.go)

<!-- transition {"id":"worker-usage.claude-recover-generation","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"prove-claude-quota-generation","outcome":"recovered","expect":{"sameAccountVerified":true,"independentlyBoundProfiles":2,"inventoryScanRequired":false,"userTurns":0},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go"],"test":"internal/worker/agent/usage_claude_recovery_linux_test.go::TestClaudeQuotaRecoversVerifiedProfileAfterRotation","via":["test"],"logs":[],"requires":["recovered","withheld"],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Withhold quota that spans a credential change

- **WHEN** the credential generation changes during native initialization or quota measurement, or the native login identifies a different account
- **THEN** the Worker withholds the reading, keeps uncertainty distinct from a confirmed account replacement and does not request quota if the proof changes during initialization

[Source](../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaRecoversVerifiedProfileAfterRotation](../../../internal/worker/agent/usage_claude_recovery_linux_test.go)

<!-- transition {"id":"worker-usage.claude-generation-withheld","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"prove-claude-quota-generation","outcome":"withheld","expect":{"unstableMeasurementPublished":false,"queryAfterInitializationChange":false,"replacementAccountAccepted":false},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"paths":["internal/worker/agent/usage_accounts.go"],"test":"internal/worker/agent/usage_claude_recovery_linux_test.go::TestClaudeQuotaRecoversVerifiedProfileAfterRotation","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Accept genuine quota when the provider resumes

- **WHEN** the same verified Claude login first has no usable quota and a later eligible native lease receives usable subscription windows
- **THEN** the Worker reports the new measurement on that lease without inventing limits during the gap

[Source](../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaRecoversVerifiedProfileAfterRotation](../../../internal/worker/agent/usage_claude_recovery_linux_test.go)

<!-- transition {"id":"worker-usage.claude-recover-empty-quota","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"read-native-quota-after-gap","outcome":"measured","expect":{"falseQuotaDuringGap":false,"nextEligibleLeaseSucceeds":true,"userTurns":0},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"paths":["internal/worker/agent/usage.go"],"test":"internal/worker/agent/usage_claude_recovery_linux_test.go::TestClaudeQuotaRecoversVerifiedProfileAfterRotation","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Read past a profile that hangs

- **WHEN** several active Claude profiles hold the requested account and the first one hangs in its login check or its quota query
- **THEN** the login check takes only its share of the lease while others wait, and the next lease begins with another profile, or with the one that answered

[Source](../../../internal/worker/agent/usage_claude_quota.go) · [TestClaudeQuotaReadsPastASlowProfile](../../../internal/worker/agent/usage_claude_recovery_linux_test.go)

<!-- transition {"id":"worker-usage.claude-slow-profile","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"read-native-quota-past-slow-profile","outcome":"measured","expect":{"healthyProfileReadWithinLeases":2,"userTurns":0},"source":["code:internal/worker/agent/usage_claude_quota.go","op:worker_usage","feature:usage.claude_quota.v1"],"paths":["internal/worker/agent/usage.go"],"test":"internal/worker/agent/usage_claude_recovery_linux_test.go::TestClaudeQuotaReadsPastASlowProfile","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

### Requirement: Announce only the usage features the platform implements

A Worker SHALL announce a usage feature in its signed hello only when its platform and session host implement it. A Windows Worker MUST NOT announce the subscription monitor, private monitor, monitor model, Claude quota or usage maintenance features on either session host, and SHALL still serve the ordinary worker_usage report.

#### Scenario: Announce no Linux-only usage feature on Windows

- **WHEN** a Windows Worker with the ConPTY or the psmux session host registers its usage operations
- **THEN** its feature list contains none of usage.monitor.v1, usage.monitor.private.v1, usage.monitor.model.v1, usage.claude_quota.v1 and usage.maintenance.v1, and worker_usage returns a report

[Source](../../../internal/worker/agent/mod_connector.go) · [TestWindowsWorkerAnnouncesNoLinuxUsageFeatures](../../../internal/worker/agent/usage_windows_test.go)

<!-- transition {"id":"worker-usage.windows-features","from":"worker.connected","to":"worker.connected","actor":"worker","event":"announce-usage-features","outcome":"platform-only","expect":{"monitorAnnounced":false,"claudeQuotaAnnounced":false,"maintenanceAnnounced":false,"workerUsageServed":true},"source":["code:internal/worker/agent/mod_connector.go","op:worker_usage"],"paths":["internal/worker/agent/usage_maintenance_other.go","internal/worker/agent/usage_monitor_other.go"],"test":"internal/worker/agent/usage_windows_test.go::TestWindowsWorkerAnnouncesNoLinuxUsageFeatures","via":["test"],"logs":[],"noLog":"The test reads the feature list and the report directly.","stay":"The Worker announces the same list on every hello until its build changes."} -->
