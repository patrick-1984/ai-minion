## ADDED Requirements

### Requirement: Verify the native Claude foreground process before maintenance

The Linux Worker SHALL verify the same-user native process, its pane and process birth before maintenance. It MAY recognize an exec wrapper that delegates to the canonical native launcher or a direct child of a supported shell in its own foreground process group on the same terminal when tmux confirms Claude. It MUST withhold maintenance for protected environments or unverifiable foreground, ownership and launch configuration.

#### Scenario: Follow a transparent exec wrapper or verified foreground Claude child

- **WHEN** a wrapper delegates through the canonical native launcher or a supported waiting shell has one verified direct foreground Claude child on the same terminal
- **THEN** the Worker checks the actual native process and uses the selected account and pane for the verified maintenance path

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [Exec wrapper and foreground child cases in TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-agent-detection.maintenance-claude-foreground","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-claude-maintenance-process","outcome":"native-foreground","requires":["native-foreground","foreground-refused","protected-process"],"expect":{"execWrapperNativeProcessVerified":true,"foregroundChildVerified":true,"status":"resumed","consoleSharingGranted":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/usage_monitor_linux.go","internal/worker/agentdetect/procsource.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"noLog":"The synthetic pane checks the native result and independently verifies that the console remains private.","stay":"Maintenance still rechecks the verified process before an effect."} -->

#### Scenario: Refuse an unverifiable Claude foreground or invocation

- **WHEN** a waiting shell cannot distinguish the selected Claude process as its foreground job or the invocation uses an unsupported startup option
- **THEN** the Worker returns `unsupported` with `launch_config` and leaves the process and pane intact

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [Job control and unsupported flag cases in TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-agent-detection.maintenance-claude-foreground-refused","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-claude-maintenance-process","outcome":"foreground-refused","expect":{"status":"unsupported","detail":"launch_config","installerStarted":false,"restartSent":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agentdetect/procsource.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"noLog":"The fixture reads the typed result and verifies that maintenance left no install or restart effect.","stay":"An explicitly supported foreground configuration can be checked later."} -->

#### Scenario: Refuse a protected foreground Claude process

- **WHEN** the selected foreground Claude process passes launch configuration checks and belongs to a protected workspace or service
- **THEN** the Worker returns `unsupported` with `protected` and withholds installer execution and terminal restart

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [Protected child case in TestUsageMaintenanceClaudeNativeTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-agent-detection.maintenance-protected-process","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"verify-claude-maintenance-process","outcome":"protected-process","expect":{"status":"unsupported","detail":"protected","installerStarted":false,"restartSent":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_linux.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeNativeTmux","via":["test","worker"],"logs":[],"noLog":"The fixture checks the structured refusal and absence of install and restart effects.","stay":"The protected workspace continues to run under its existing owner policy."} -->

#### Scenario: Preserve the exact packaged Worker service boundary

- **WHEN** a selected harness runs in a Linux system service and the Worker checks its cgroup
- **THEN** only the same supported per-user Worker unit on cgroup v2 can qualify under the service rule. A sibling or nested service, unknown hierarchy or protected launch marker blocks maintenance

[Source](../../../../../../internal/worker/agent/usage_maintenance_install_linux.go) · [TestUsageMaintenanceWorkerService](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-agent-detection.maintenance-worker-service-boundary","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"check-maintenance-process-custody","outcome":"service-boundary","expect":{"exactWorkerUnitAccepted":true,"otherWorkerUnitAccepted":false,"nestedUnitAccepted":false,"unknownHierarchyAccepted":false,"protectedLaunchAccepted":false},"source":["code:internal/worker/agent/usage_maintenance_install_linux.go","scheduler:usage_maintenance"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceWorkerService","via":["test"],"logs":[],"noLog":"The fixture checks service matching and protected launch refusals without taking a maintenance action.","stay":"Eligible service ownership is still subject to the normal process and account checks."} -->
