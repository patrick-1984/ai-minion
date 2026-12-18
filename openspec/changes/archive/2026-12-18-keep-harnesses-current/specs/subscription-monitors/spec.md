## ADDED Requirements

### Requirement: Install a monitored Codex update with the vendor's updater

The maintenance of a managed Codex monitor SHALL install a newer release with the vendor's updater (`codex update`) after the existing identity, policy, account and authority checks, instead of staging the package itself. An attached client, another process of the installation or a busy session MUST NOT delay the install; a withdrawal before the updater runs installs nothing.

#### Scenario: Install beside the running process

- **WHEN** maintenance of a managed Codex finds a newer release while the vendor's installation lock is held, another pane runs the same installation, or its own pane is busy
- **THEN** the vendor updater installs it once, the Worker downloads nothing itself, the running processes keep their release, and the result is installed

[Source](../../../../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestUsageMaintenanceStandaloneCodexPreservesRunningProfile](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"subscription-monitors.vendor-install","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"install-update","outcome":"installed","requires":["installed","withdrawn"],"stay":"The Hub records installed and a verified restart may follow.","expect":{"workerDownloads":0,"updaterRuns":1,"runningProcessKept":true},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/harness_updates.go","internal/worker/agent/harness_updates_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceStandaloneCodexPreservesRunningProfile","via":["test"],"logs":[],"noLog":"The named test reads the selected release and the updater's record."} -->

#### Scenario: Install nothing after a withdrawal

- **WHEN** the Worker becomes preview-only or the monitor is withdrawn before the updater runs
- **THEN** no updater runs and the visible executable is unchanged

[Source](../../../../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestUsageMaintenanceStandaloneCodexPreservesRunningProfile](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"subscription-monitors.vendor-install-withdrawn","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"install-update","outcome":"withdrawn","requires":["installed","withdrawn"],"stay":"A later current selection may install.","expect":{"updaterRuns":0,"selectorChanged":false},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceStandaloneCodexPreservesRunningProfile","via":["test"],"logs":[],"noLog":"The named test reads the selector and the updater's record."} -->

### Requirement: Restart an idle managed Codex on the installed version

A managed Codex on an older release SHALL be restarted only when provably idle in a detached, shared, single-pane session started from an interactive shell, with an empty editor and lifecycle evidence of the same conversation, holding the store write lock across the last checks and keys. It leaves with /quit and the verified launcher resumes the same conversation with accepted options only. Without a known conversation nothing is typed; an unconfirmed restart is uncertain.

#### Scenario: Resume the same conversation on the new version

- **WHEN** a managed, idle Codex in a detached shared pane runs the older release after the install
- **THEN** Codex receives /quit once, the shell starts the same launcher with resume and the same conversation id, and the Worker reports resumed with the new release and binding

[Source](../../../../../../internal/worker/agent/usage_maintenance_codex_restart_linux.go) · [TestUsageMaintenanceCodexRestartsIdleManagedSession](../../../../../../internal/worker/agent/usage_maintenance_codex_restart_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-restart","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"restart-codex","outcome":"resumed","requires":["resumed","kept"],"expect":{"sameConversation":true,"runningVersion":"new","quitTyped":1},"source":["code:internal/worker/agent/usage_maintenance_codex_restart_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"test":"internal/worker/agent/usage_maintenance_codex_restart_linux_test.go::TestUsageMaintenanceCodexRestartsIdleManagedSession","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"]} -->

#### Scenario: Type nothing when the restart cannot be proven

- **WHEN** the conversation cannot be established, the evidence names another conversation or a running turn, the editor holds a draft, a client is attached, the session does not allow ordinary input, or no interactive shell would remain
- **THEN** nothing is typed, the update stays installed and the result is installed

[Source](../../../../../../internal/worker/agent/usage_maintenance_codex_restart_linux.go) · [TestUsageMaintenanceCodexRestartsIdleManagedSession](../../../../../../internal/worker/agent/usage_maintenance_codex_restart_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-restart-refused","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"restart-codex","outcome":"kept","requires":["resumed","kept"],"stay":"The owner's next start or a later idle check uses the new version.","expect":{"quitTyped":0,"status":"installed"},"source":["code:internal/worker/agent/usage_maintenance_codex_restart_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/term/tmux/monitor_linux.go"],"test":"internal/worker/agent/usage_maintenance_codex_restart_linux_test.go::TestUsageMaintenanceCodexRestartsIdleManagedSession","via":["test"],"logs":[],"noLog":"The fixture records every typed line; the test reads it."} -->

#### Scenario: Accept only launch options that can be typed unchanged

- **WHEN** the running Codex was started with a prompt, an argument after --, a value that needs quoting, shell syntax, an unaccepted or routing option, or by a non-interactive shell
- **THEN** no restart line is built

[Source](../../../../../../internal/worker/agent/usage_maintenance_codex_restart_linux.go) · [TestCodexRestartOptionsRefuseUntypedLaunches](../../../../../../internal/worker/agent/usage_maintenance_codex_restart_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-restart-options","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"build-restart","outcome":"refused","stay":"The update stays installed.","expect":{"promptReplayed":false},"source":["code:internal/worker/agent/usage_maintenance_codex_restart_linux.go"],"paths":["internal/worker/agent/usage_maintenance_standalone_linux.go"],"test":"internal/worker/agent/usage_maintenance_codex_restart_linux_test.go::TestCodexRestartOptionsRefuseUntypedLaunches","via":["test"],"logs":[],"noLog":"A pure function; the test reads its result."} -->
