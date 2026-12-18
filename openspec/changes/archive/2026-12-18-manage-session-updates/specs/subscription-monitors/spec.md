## ADDED Requirements

### Requirement: Recheck a previously unsupported installation on reconnect

The Hub SHALL give an already selected, update-enabled session an earlier opportunity after a capable Worker reconnects and supplies a complete report. No reconnect can change owner settings, override a hold or replay an interrupted installation.

#### Scenario: Reconsider blocked installation

- **WHEN** a capable Worker returns after an earlier installation or host-layout refusal
- **THEN** the next check can run after a bounded five-minute minimum interval. The normal owner, binding and maintenance lease checks still apply. Current, deliberately managed, stopped and uncertain sessions keep their own schedules

[Source](../../../../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceRechecksBlockedInstallAfterReconnect](../../../../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.reconsider-blocked-installation","actor":"hub","event":"reconsider-blocked-installation","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"retryFloorSeconds":300},"source":["code:internal/hub/store/usage_maintenance.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/hub/server/usage_collection.go"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceRechecksBlockedInstallAfterReconnect","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.selected","to":"maintenance.selected"} -->
