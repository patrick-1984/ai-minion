## ADDED Requirements

### Requirement: Keep scheduled maintenance on its exact authenticated Worker connection

The Hub SHALL route usage maintenance only through the private scheduler with the current owner selection and negotiated Worker capabilities. Routing MUST reject stale, substituted or indirect authority before dispatch. Ordinary terminal and key-based routes retain their own scope.

#### Scenario: Dispatch the private operation through an enrolled native Worker

- **WHEN** an authorized owner enables maintenance and the scheduler selects that matching Worker
- **THEN** the Worker receives typed target, monitor revision and attempt values on its authenticated operation stream, and the Hub records the result without sending terminal input

[Source](../../../../../../internal/hub/workers/usage_monitor.go) · [TestLinuxUsageMaintenanceSchedulerOwnsTheWorkerCall](../../../../../../test/e2e/usage_maintenance_linux_test.go)

<!-- transition {"id":"hub-worker-routing.maintenance-wire","from":"maintenance.claimed","to":"maintenance.claimed","actor":"hub","event":"route-maintenance","outcome":"owner-scheduled","expect":{"scheduledWireCall":true,"ownerAuthorityPreserved":true,"typedResultReturned":true,"terminalInputBytes":0},"source":["code:internal/hub/workers/usage_monitor.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","feature:usage.monitor.v1"],"test":"test/e2e/usage_maintenance_linux_test.go::TestLinuxUsageMaintenanceSchedulerOwnsTheWorkerCall","via":["test","worker","api"],"logs":["usage_monitor.maintenance@hub-audit"],"paths":["internal/hub/server/usage_maintenance.go","internal/ops/usage_maintenance.go","internal/worker/agent/opserver.go"],"stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Recheck the current negotiated Worker link before opening maintenance

- **WHEN** the prepared target loses approval, changes connection or lacks a required feature
- **THEN** the Hub refuses to open or use another Worker link for the attempt

[Source](../../../../../../internal/hub/workers/usage_monitor.go) · [TestUsageMaintenanceOnlyScheduledOnOneWorkerLink](../../../../../../internal/hub/workers/usage_monitor_test.go)

<!-- transition {"id":"hub-worker-routing.maintenance-link","from":"maintenance.claimed","to":"maintenance.claimed","actor":"hub","event":"route-maintenance","outcome":"stale-link","expect":{"replacementConnectionUsed":false,"unscheduledCallDelivered":false},"source":["code:internal/hub/workers/usage_monitor.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","feature:usage.monitor.v1"],"test":"internal/hub/workers/usage_monitor_test.go::TestUsageMaintenanceOnlyScheduledOnOneWorkerLink","via":["test"],"logs":[],"paths":["internal/hub/server/usage_maintenance.go","internal/hub/workers/route.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Reject a maintenance request carrying user, key or forwarded authority outside its private route

- **WHEN** a local or relayed caller tries to use the internal maintenance operation with injectable authority or mismatched provenance
- **THEN** the Worker refuses before the operation handler can install or restart anything

[Source](../../../../../../internal/worker/agent/opserver.go) · [TestUsageMaintenanceWireRefusesIndirectCallers](../../../../../../internal/worker/agent/usage_maintenance_linux_test.go)

<!-- transition {"id":"hub-worker-routing.maintenance-indirect","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"admit-maintenance-wire","outcome":"indirect-refused","expect":{"indirectCallsDelivered":false,"localCallDelivered":false},"source":["code:internal/worker/agent/opserver.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"test":"internal/worker/agent/usage_maintenance_linux_test.go::TestUsageMaintenanceWireRefusesIndirectCallers","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/mod_localapi.go","internal/hub/workers/usage_monitor.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Reject malformed private maintenance arguments and handoffs

- **WHEN** a scheduler request gives an arbitrary pane, mismatched subscription or revision, or a reply claims a completed restart without verified matching release and binding
- **THEN** typed validation refuses the input or reply before it can change an active selection

[Source](../../../../../../internal/ops/usage_maintenance.go) · [TestUsageMaintenanceIsPrivateAndTyped](../../../../../../internal/ops/usage_maintenance_test.go)

<!-- transition {"id":"hub-worker-routing.maintenance-typed-contract","from":"maintenance.claimed","to":"maintenance.claimed","actor":"hub","event":"validate-maintenance-contract","outcome":"private-typed","expect":{"arbitraryPaneAccepted":false,"mismatchedReleaseAccepted":false,"installedOnlyBindingAccepted":false},"source":["code:internal/ops/usage_maintenance.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","feature:usage.monitor.v1"],"test":"internal/ops/usage_maintenance_test.go::TestUsageMaintenanceIsPrivateAndTyped","via":["test"],"logs":[],"paths":["internal/hub/store/usage_maintenance.go","internal/hub/workers/usage_monitor.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->
