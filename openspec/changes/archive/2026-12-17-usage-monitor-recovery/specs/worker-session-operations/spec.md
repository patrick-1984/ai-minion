## ADDED Requirements

### Requirement: Constrain maintenance to the selected local harness and work boundary

The Worker MUST recheck the selected enrollment, process, account and safe pane state before a maintenance effect. Installation SHALL use a verified supported user-local distribution. A reported restart MUST verify the actual process, conversation or reader, and running release. Incomplete evidence SHALL preserve existing work or record uncertainty.

#### Scenario: Resume only a verified native Claude conversation

- **WHEN** the current native Linux Claude installation, live account, idle editor and same-conversation restart offer are verified
- **THEN** the Worker installs and verifies the supported release, uses the native restart path and reports a confirmed running release and matching binding

[Source](../../../../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"maintain-native-claude","outcome":"resumed","expect":{"runningReleaseConfirmed":true,"matchingConversation":true,"repeatEffect":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","migration:worker/0021_usage_maintenance"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/store/usage_maintenance.go","internal/worker/term/tmux/monitor_linux.go","internal/ops/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Keep an unsafe or busy Claude pane intact

- **WHEN** the terminal has a draft, acquires an attachment, lacks a safe restart offer, or installation scope is shared or restricted
- **THEN** the Worker reports installed, busy or unsupported as appropriate and withholds unsafe restart input

[Source](../../../../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude-defer","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-native-claude","outcome":"deferred","expect":{"attachedRestartSent":false,"draftPreserved":true,"sharedInstallChanged":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/term/tmux/monitor_linux.go","internal/worker/store/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Honor a process or administrator policy restricting updates

- **WHEN** the active harness disables updates, is under managed settings, or uses an established proxy policy outside the supported installation path
- **THEN** the Worker returns unsupported without overriding the local policy or starting an installer

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-local-policy","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-native-claude","outcome":"local-policy-refused","expect":{"disabledUpdateHonored":true,"proxyPolicyHonored":true,"unsupportedInstallerStarted":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Reject a replacement conversation or account and preserve uncertainty

- **WHEN** the original receipt is missing, the running version cannot be confirmed, or the account or conversation has changed
- **THEN** the Worker withholds a verified handoff and does not issue another potentially completed update or restart

[Source](../../../../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-claude-proof","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-native-claude","outcome":"unconfirmed","expect":{"wrongConversationPromoted":false,"replacementAccountAccepted":false,"uncertainRestartRepeated":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","migration:worker/0021_usage_maintenance"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/store/usage_maintenance.go","internal/ops/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep the running release when the offered channel has no upgrade

- **WHEN** the remote vendor channel resolves to the same or an older stable release
- **THEN** the Worker reports current and leaves the installed and running releases alone

[Source](../../../../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-no-downgrade","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-native-claude","outcome":"current","expect":{"downgradeInstalled":false,"sameVersionReinstalled":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/store/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep an ordinary Codex conversation running

- **WHEN** the selected ordinary Codex conversation uses a supported user-local package with a newer version but has no verified dedicated reader handoff
- **THEN** the Worker can stage the package and report installed, while its ordinary conversation and existing process binding remain in place

[Source](../../../../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestUsageMaintenanceCodexPackagesStayOnTheirRunningThread](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.maintain-codex-installed","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"maintain-ordinary-codex","outcome":"installed-only","expect":{"packageInstalled":true,"originalThreadActive":true,"unverifiedBindingCommitted":false},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceCodexPackagesStayOnTheirRunningThread","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/store/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep one durable maintenance effect across restart and ownership changes

- **WHEN** overlapping attempts present one prior Worker receipt, or the enrollment that owned it is withdrawn
- **THEN** one valid receipt transition wins and the old owner cannot recreate or reuse a receipt after transfer

[Source](../../../../../../internal/worker/store/usage_maintenance.go) · [TestUsageMaintenanceReceiptSurvivesRestartAndFencesConcurrentChanges](../../../../../../internal/worker/store/usage_maintenance_test.go)

<!-- transition {"id":"worker-session-operations.maintain-worker-receipt","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"advance-maintenance-receipt","outcome":"one-current-transition","expect":{"receiptRecovered":true,"concurrentTransitions":1,"transferredGrantCanWrite":false},"source":["code:internal/worker/store/usage_maintenance.go","scheduler:usage_maintenance","migration:worker/0021_usage_maintenance"],"test":"internal/worker/store/usage_maintenance_test.go::TestUsageMaintenanceReceiptSurvivesRestartAndFencesConcurrentChanges","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

### Requirement: Maintain a dedicated Codex reader through its local foreground lease

The Linux Worker SHALL bind a dedicated Codex account reader to a verified same-user foreground caller, pane, profile and enrollment. It MUST restrict the owned child to a private metadata exchange and verify a compatible replacement before reporting a restart. Ending the lease SHALL release the selected foreground session.

#### Scenario: Open one local account reader from a verified foreground pane

- **WHEN** the operator starts worker codex-monitor in an eligible enrolled Linux tmux pane
- **THEN** the Worker holds a private foreground lease on that exact profile and reports its native subscription metadata through the approved usage channel

[Source](../../../../../../internal/worker/agent/codex_monitor_linux.go) · [TestDedicatedCodexMonitorLease](../../../../../../internal/worker/agent/codex_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.dedicated-codex-lease","from":"worker.ready","to":"worker.ready","actor":"worker","event":"open-dedicated-reader","outcome":"verified-lease","expect":{"profileVerified":true,"leaseForeground":true,"profilePathDisclosed":false},"source":["code:internal/worker/agent/codex_monitor_linux.go","cli:worker codex-monitor","local:worker_codex_monitor","op:worker_usage"],"test":"internal/worker/agent/codex_monitor_linux_test.go::TestDedicatedCodexMonitorLease","via":["test","worker"],"logs":[],"paths":["internal/cli/worker_codex_monitor_linux.go","internal/worker/agent/mod_localapi.go","internal/worker/agent/usage.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Read a detached Codex account through bounded private standard streams

- **WHEN** the dedicated reader is active and the Worker requests an approved subscription measurement
- **THEN** the child can perform the allowed metadata RPCs without initiating an interactive thread or exposing a control endpoint

[Source](../../../../../../internal/worker/agent/codex_monitor_linux.go) · [TestDedicatedCodexMonitorLease](../../../../../../internal/worker/agent/codex_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.dedicated-codex-metadata","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"read-dedicated-account","outcome":"metadata-only","expect":{"onlyApprovedRPCs":true,"matchingAccountRead":true},"source":["code:internal/worker/agent/codex_monitor_linux.go","cli:worker codex-monitor","local:worker_codex_monitor","op:worker_usage"],"test":"internal/worker/agent/codex_monitor_linux_test.go::TestDedicatedCodexMonitorLease","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_accounts.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Replace only the selected dedicated reader

- **WHEN** an opted-in dedicated monitor is detached and a compatible newer reader passes the stdio, remote-control and account checks
- **THEN** the Worker gracefully stops only its child and verifies the new release and matching subscription, keeping the foreground pane and its selection

[Source](../../../../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestDedicatedCodexMonitorLease](../../../../../../internal/worker/agent/codex_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.dedicated-codex-resume","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"replace-dedicated-reader","outcome":"new-reader-verified","expect":{"childPIDChanged":true,"expectedRunningRelease":true,"originalBindingPreserved":true,"renominationRequired":false},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","cli:worker codex-monitor","local:worker_codex_monitor"],"test":"internal/worker/agent/codex_monitor_linux_test.go::TestDedicatedCodexMonitorLease","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/codex_monitor_linux.go","internal/worker/store/usage_maintenance.go","internal/ops/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Leave a dedicated reader intact when preflight cannot prove safety

- **WHEN** an attached pane, withdrawn grant, unsuitable replacement or inconsistent account makes the handoff unsafe
- **THEN** the Worker withholds the effect or reports uncertainty without claiming an unverified restart

[Source](../../../../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestDedicatedCodexMonitorLease](../../../../../../internal/worker/agent/codex_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.dedicated-codex-refusal","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"replace-dedicated-reader","outcome":"handoff-refused","expect":{"attachedRestartDelivered":false,"withdrawnGrantStartsChild":false,"unsafePreflightDisturbsReader":false,"wrongAccountVerified":false},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","cli:worker codex-monitor","local:worker_codex_monitor"],"test":"internal/worker/agent/codex_monitor_linux_test.go::TestDedicatedCodexMonitorLease","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/codex_monitor_linux.go","internal/worker/store/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Finish only a committed dedicated reader handoff under the local lease

- **WHEN** the old dedicated reader has started graceful shutdown after final admission and the Hub caller is lost
- **THEN** the Worker finishes the already verified account-bound replacement under the current foreground lease, or returns the foreground to the shell when it cannot verify a replacement. It performs no second installation and does not report an unverified resume

[Source](../../../../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestDedicatedCodexMonitorLease](../../../../../../internal/worker/agent/codex_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.dedicated-committed-handoff","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"replace-dedicated-reader","outcome":"committed-local-handoff","expect":{"localLeaseCompletesReplacement":true,"packageInstallations":1,"failedReplacementReleasesShell":true},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance","local:worker_codex_monitor","cli:worker codex-monitor","migration:worker/0021_usage_maintenance"],"test":"internal/worker/agent/codex_monitor_linux_test.go::TestDedicatedCodexMonitorLease","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/codex_monitor_linux.go","internal/worker/store/usage_maintenance.go","internal/hub/server/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Release the local foreground lease on cancellation

- **WHEN** the operator presses Ctrl-C on the dedicated monitor command
- **THEN** the Worker closes its private reader and leaves the original shell available for ordinary interactive use

[Source](../../../../../../internal/cli/worker_codex_monitor_linux.go) · [TestDedicatedCodexMonitorLease](../../../../../../internal/worker/agent/codex_monitor_linux_test.go)

<!-- transition {"id":"worker-session-operations.dedicated-codex-close","from":"worker.ready","to":"worker.ready","actor":"operator","event":"close-dedicated-reader","outcome":"shell-restored","expect":{"originalShellAvailable":true,"leaseReleased":true},"source":["code:internal/cli/worker_codex_monitor_linux.go","cli:worker codex-monitor","local:worker_codex_monitor"],"test":"internal/worker/agent/codex_monitor_linux_test.go::TestDedicatedCodexMonitorLease","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/codex_monitor_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->
