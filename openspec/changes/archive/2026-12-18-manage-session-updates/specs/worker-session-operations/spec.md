## ADDED Requirements

### Requirement: Maintain a shared release without disrupting other panes

An authorized update SHALL preserve previously running native images, companion resources, the other profiles and all drafts. A verified shared launcher MAY advance after a fresh owner and policy check. A staged installation MUST NOT be called a running restart without a proven native handoff.

#### Scenario: Stage shared claude

- **WHEN** two isolated sessions share an approved Claude release
- **THEN** the selected update can stage and activate one verified image. A matching safe native restart is scoped to the chosen session. A conflicting peer, digest failure or policy change blocks activation

[Source](../../../../../../internal/worker/agent/usage_maintenance_linux.go) · [TestUsageMaintenanceClaudeSharedWorkbenchTmux](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"worker-session-operations.stage-shared-claude","actor":"worker","event":"stage-shared-claude","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"siblingRestarted":false},"source":["code:internal/worker/agent/usage_maintenance_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/agent/usage_maintenance_linux_test.go","internal/worker/agent/testdata/usage-maintenance/main.go"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceClaudeSharedWorkbenchTmux","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->

#### Scenario: Stage shared codex

- **WHEN** two isolated ordinary sessions use one signed standalone Codex distribution
- **THEN** only the verified package is promoted. Both foreground programs and old resources remain usable. The second session can recognize the new installation without reinstalling it or starting a model turn

[Source](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux.go) · [TestUsageMaintenanceSharedStandaloneCodexPreservesBothPanes](../../../../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"worker-session-operations.stage-shared-codex","actor":"worker","event":"stage-shared-codex","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"siblingRestarted":false,"modelTurns":0},"source":["code:internal/worker/agent/usage_maintenance_standalone_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/agent/testdata/usage-maintenance/main.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceSharedStandaloneCodexPreservesBothPanes","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->

#### Scenario: Resume verified download

- **WHEN** a transfer stops before receiving the declared asset size
- **THEN** the Worker may retain one bounded non-executable partial file for this installation and digest. A later authorized attempt validates the response range and entire file before activation. A mismatch or cancellation cannot publish a partial image

[Source](../../../../../../internal/worker/agent/usage_maintenance_download_linux.go) · [TestMaintenanceResumesOnlyVerifiedBytes](../../../../../../internal/worker/agent/usage_maintenance_download_linux_test.go)

<!-- transition {"id":"worker-session-operations.resume-verified-download","actor":"worker","event":"resume-verified-download","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"executablePartial":false},"source":["code:internal/worker/agent/usage_maintenance_download_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/agent/usage_maintenance_standalone_linux.go"],"test":"internal/worker/agent/usage_maintenance_download_linux_test.go::TestMaintenanceResumesOnlyVerifiedBytes","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.claimed","to":"maintenance.claimed"} -->
