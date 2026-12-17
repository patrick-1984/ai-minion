## ADDED Requirements

### Requirement: Bind a supported packaged Codex runtime to its pane

A Linux Worker SHALL identify the native runtime of a supported Codex npm launcher only when process ancestry, package path, forwarded arguments and pane foreground evidence agree. It SHALL withhold a verified foreground binding when a launcher alone, a different terminal or competing runtime leaves the pane identity uncertain.

#### Scenario: Select the exact native child beneath a supported npm launcher

- **WHEN** the direct native child of a supported Codex npm launcher uses the matching package path and arguments and runs in the pane's foreground group
- **THEN** foreground verification and usage attribution identify the native child

[Source](../../../../../../internal/worker/agentdetect/detect.go) · [TestLinuxCodexNPMForegroundNativeChild](../../../../../../internal/worker/agentdetect/detect_test.go)

<!-- transition {"id":"worker-agent-detection.codex-native-foreground","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"resolve-codex-foreground","outcome":"native-child","expect":{"nativeChildSelected":true,"usageAndForegroundAgree":true},"source":["code:internal/worker/agentdetect/detect.go","op:worker_usage"],"paths":["internal/worker/agentdetect/procsource.go","internal/worker/agent/usage_profiles_linux.go"],"test":"internal/worker/agentdetect/detect_test.go::TestLinuxCodexNPMForegroundNativeChild","via":["test"],"logs":[],"requires":["native-child","ambiguous"],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Withhold a binding for competing or mismatched processes

- **WHEN** the launcher has no verified native child or the candidate path, arguments, parent, foreground terminal or competing process evidence conflicts
- **THEN** foreground verification withholds a monitor binding

[Source](../../../../../../internal/worker/agentdetect/detect.go) · [TestLinuxCodexNPMForegroundNativeChild](../../../../../../internal/worker/agentdetect/detect_test.go)

<!-- transition {"id":"worker-agent-detection.codex-native-foreground-ambiguous","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"resolve-codex-foreground","outcome":"ambiguous","expect":{"launcherAloneBound":false,"anotherTerminalBound":false,"competingRuntimeBound":false},"source":["code:internal/worker/agentdetect/detect.go","op:worker_usage"],"paths":["internal/worker/agentdetect/procsource.go","internal/worker/agent/usage_monitor.go"],"test":"internal/worker/agentdetect/detect_test.go::TestLinuxCodexNPMForegroundNativeChild","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->
