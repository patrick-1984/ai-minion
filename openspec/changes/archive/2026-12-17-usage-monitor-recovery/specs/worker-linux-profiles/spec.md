## ADDED Requirements

### Requirement: Require current native identity for the observed profile

The Worker SHALL resolve the account from the actual same-user process and supported profile selection. A bounded current proof SHALL tie eligible profile attribution to the process and account. When that proof is missing or conflicts with another source, the Worker MUST leave the account unresolved.

#### Scenario: Resolve each active account in its own profile

- **WHEN** one Worker observes Claude Code and Codex sessions using distinct supported profiles with console sharing disabled
- **THEN** each attested account name appears with the corresponding current session and quota remains bound to that profile

[Source](../../../../../../internal/worker/agent/usage_profiles_linux.go) · [TestLinuxIsolatedProfileUsage](../../../../../../test/e2e/usage_profile_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.independent-native-labels","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"attest-native-profile","outcome":"isolated-accounts","expect":{"distinctNativeAccounts":true,"consoleCaptureDenied":true,"profilePathsDisclosed":false},"source":["code:internal/worker/agent/usage_profiles_linux.go","op:worker_usage","op:usage_list"],"test":"test/e2e/usage_profile_linux_test.go::TestLinuxIsolatedProfileUsage","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go","internal/hub/store/usage_read.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep ambient authentication out of a selected Claude profile probe

- **WHEN** a running Claude process uses its own HOME or explicit configuration directory while the Worker has a different ambient authentication environment
- **THEN** the probe uses the selected process profile and excludes the Worker’s unrelated provider selectors

[Source](../../../../../../internal/worker/agent/usage_accounts.go) · [TestActiveClaudeProbeUsesProcessHomeWithoutAmbientAuthentication](../../../../../../internal/worker/agent/usage_profiles_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.claude-probe-environment","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"attest-native-profile","outcome":"clean-environment","expect":{"processHomeUsed":true,"ambientAuthenticationInherited":false},"source":["code:internal/worker/agent/usage_accounts.go","op:worker_usage"],"test":"internal/worker/agent/usage_profiles_linux_test.go::TestActiveClaudeProbeUsesProcessHomeWithoutAmbientAuthentication","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_profiles_linux.go","internal/worker/agent/usage_access_unix.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Refuse to borrow the default Codex account for an ambiguous invocation

- **WHEN** the running Codex invocation includes an identity-affecting option outside the supported profile proof
- **THEN** the Worker withholds the default profile account for that session

[Source](../../../../../../internal/worker/agent/usage_profiles_linux.go) · [TestCodexInvocationOverrideCannotBorrowTheDefaultProfileAccount](../../../../../../internal/worker/agent/usage_profiles_linux_test.go)

<!-- transition {"id":"worker-linux-profiles.codex-override","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"attest-native-profile","outcome":"unsupported-override","expect":{"defaultAccountBorrowed":false},"source":["code:internal/worker/agent/usage_profiles_linux.go","op:worker_usage"],"test":"internal/worker/agent/usage_profiles_linux_test.go::TestCodexInvocationOverrideCannotBorrowTheDefaultProfileAccount","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Respect supported settings sources for provider authentication

- **WHEN** a Claude invocation supplies a verified settings argument or selects a supported configuration source
- **THEN** the Worker classifies access from the applicable process settings rather than attaching the ambient subscription

[Source](../../../../../../internal/worker/agent/usage_access.go) · [TestClaudeSettingsArgumentFromVerifiedProcessAndExporterAncestor](../../../../../../internal/worker/agent/usage_access_safety_test.go)

<!-- transition {"id":"worker-linux-profiles.claude-settings-source","from":"worker-usage.usage-reported","to":"worker-usage.usage-reported","actor":"worker","event":"classify-profile-access","outcome":"process-settings","expect":{"selectedSettingsUsed":true,"exporterUsesVerifiedAncestor":true},"source":["code:internal/worker/agent/usage_access.go","op:worker_usage"],"test":"internal/worker/agent/usage_access_safety_test.go::TestClaudeSettingsArgumentFromVerifiedProcessAndExporterAncestor","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_profiles_linux.go","internal/worker/agent/usage_access_unix.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->
