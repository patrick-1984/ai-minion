## ADDED Requirements

### Requirement: Keep the context of a managed conversation small

The Hub SHALL keep a default-on preference to clear the conversation of a managed Claude Code session, switchable in Details without changing another permission. It SHALL schedule at most one clear per selection every 12 hours, independently of other monitor work, and send it only to the owner's capable Linux Worker after an audited reservation. An unconfirmed outcome MUST be held for owner review.

#### Scenario: Keep a managed conversation small by default

- **WHEN** the owner manages a session or an earlier selection is upgraded
- **THEN** the selection keeps its context small with the first clear due one interval later, and Details shows the setting with one passive line that says how to switch it off

[Source](../../../../../../internal/hub/store/usage_context_clear.go) · [TestUsageContextClearPreferenceDefaultAndOwnerChoice](../../../../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-default","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"read-context-choice","outcome":"on-by-default","expect":{"keepSmall":true,"intervalSeconds":43200,"passiveLines":1,"confirmationSteps":0},"source":["code:internal/hub/store/usage_context_clear.go","op:usage_monitor_set","migration:hub/0072_usage_context_clear","web:GET /usage"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearPreferenceDefaultAndOwnerChoice","via":["test","browser"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/web/usage_monitor_context.go","internal/hub/web/templates/usage.html","internal/ops/usage_context_clear.go"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"The owner can switch the preference off in Details."} -->

#### Scenario: Change the preference of the displayed selection

- **WHEN** the owner switches Keep context small on or off with the current revision, also while the Worker is offline
- **THEN** the Hub audits and saves only that preference, keeps the revision, update and private refresh settings, ends an attempt that was not yet sent and starts a new interval when switched on. A clear already sent to the Worker cannot be recalled: switching off or stopping reports it as unresolved and its outcome is recorded when known

[Source](../../../../../../internal/hub/store/usage_context_clear.go) · [TestUsageContextClearPreferenceDefaultAndOwnerChoice](../../../../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-choice","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"set-context-choice","outcome":"saved","expect":{"revisionChanged":false,"otherPermissionChanged":false,"inFlightEnded":true},"source":["code:internal/hub/store/usage_context_clear.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearPreferenceDefaultAndOwnerChoice","via":["test"],"logs":["usage_monitor.context_on@hub-audit","usage_monitor.context_off@hub-audit"],"paths":["internal/hub/store/usage_monitor.go","internal/hub/server/usage_monitor.go","internal/hub/web/page_usage_monitors.go","internal/hub/web/page_usage.go","internal/ops/usage_monitor.go"],"requires":["saved","refused"],"stay":"The scheduler uses the saved preference for the next due attempt."} -->

#### Scenario: Refuse a stale, foreign or unauditable preference change

- **WHEN** another owner, a stale tab or a failed audit tries to change the preference
- **THEN** the Hub leaves the selection and its preference unchanged

[Source](../../../../../../internal/hub/store/usage_context_clear.go) · [TestUsageContextClearPreferenceDefaultAndOwnerChoice](../../../../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-choice-refused","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"set-context-choice","outcome":"refused","expect":{"foreignChoiceAccepted":false,"staleChoiceAccepted":false,"unauditedChoiceCommitted":false},"source":["code:internal/hub/store/usage_context_clear.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearPreferenceDefaultAndOwnerChoice","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/web/page_usage_monitors.go"],"requires":["saved","refused"],"noLog":"A refused change commits no audit record. The named test reads the unchanged selection.","stay":"The owner can reload the page and choose again."} -->

#### Scenario: Claim a due clear without overlapping other work

- **WHEN** the selection's clear falls due
- **THEN** the scheduler claims one attempt only after the interval, only for a Claude selection with the same identity and binding, and never while a quota check, harness update, restart handoff or another clear of the Worker is open. An edit of another preference keeps the attempt and its verified result

[Source](../../../../../../internal/hub/store/usage_context_clear.go) · [TestUsageContextClearExclusionAndRetirement](../../../../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-claim","from":"monitor.marked","to":"context.claimed","actor":"hub","event":"claim-context-clear","outcome":"claimed","expect":{"claimedBeforeInterval":false,"overlappingClaims":0,"codexClaimed":false},"source":["code:internal/hub/store/usage_context_clear.go","scheduler:usage_context_clear","migration:hub/0072_usage_context_clear"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearExclusionAndRetirement","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/store/usage_maintenance.go","internal/hub/server/usage_context_clear.go"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged."} -->

#### Scenario: Send nothing to a Worker without the capability

- **WHEN** the claimed selection's Worker is offline, belongs to another owner or does not announce the clear capability
- **THEN** the Hub records the reason without a call or reservation audit and tries again later

[Source](../../../../../../internal/hub/server/usage_context_clear.go) · [TestUsageContextClearSchedulesAndRecordsOutcome](../../../../../../internal/hub/server/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-worker-update","from":"context.claimed","to":"monitor.marked","actor":"hub","event":"settle-context-clear","outcome":"not-sent","expect":{"calls":0,"status":"worker_update","retrySeconds":3600},"source":["code:internal/hub/server/usage_context_clear.go","scheduler:usage_context_clear","feature:usage.context_clear.v1","feature:usage.monitor.v1"],"test":"internal/hub/server/usage_context_clear_test.go::TestUsageContextClearSchedulesAndRecordsOutcome","via":["test"],"logs":[],"paths":["internal/hub/workers/usage_monitor.go","internal/hub/store/usage_context_clear.go"],"requires":["not-sent","recorded","uncertain","refused-before-input"],"noLog":"No reservation is audited for a Worker that cannot receive the request."} -->

#### Scenario: Record the Worker outcome after an audited reservation

- **WHEN** a capable Worker of the same owner answers the scheduled clear
- **THEN** the Hub audits the reservation before sending and the closed outcome afterwards, records a verified clear with its time and sets the next attempt from the outcome

[Source](../../../../../../internal/hub/server/usage_context_clear.go) · [TestUsageContextClearSchedulesAndRecordsOutcome](../../../../../../internal/hub/server/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-recorded","from":"context.claimed","to":"monitor.marked","actor":"hub","event":"settle-context-clear","outcome":"recorded","expect":{"auditBeforeSend":true,"lastClearRecorded":true,"nextAfterClearSeconds":43200,"nextAfterBusySeconds":600},"source":["code:internal/hub/server/usage_context_clear.go","scheduler:usage_context_clear","feature:usage.context_clear.v1"],"test":"internal/hub/server/usage_context_clear_test.go::TestUsageContextClearSchedulesAndRecordsOutcome","via":["test"],"logs":["usage_monitor.context_clear@hub-audit"],"paths":["internal/hub/store/usage_context_clear.go","internal/hub/workers/usage_monitor.go","internal/ops/usage_context_clear.go"],"requires":["not-sent","recorded","uncertain","refused-before-input"]} -->

#### Scenario: Hold an unconfirmed clear

- **WHEN** the reply is lost, malformed, a withdrawal of access interrupts the running request or the lease expires after the request may have been written
- **THEN** the selection is held as uncertain with nothing scheduled until the owner switches the preference off and on

[Source](../../../../../../internal/hub/store/usage_context_clear.go) · [TestUsageContextClearHoldsAnUnansweredDispatch](../../../../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-uncertain","from":"context.claimed","to":"context.held","actor":"hub","event":"settle-context-clear","outcome":"uncertain","expect":{"status":"uncertain","nextClear":0,"automaticRetry":false},"source":["code:internal/hub/store/usage_context_clear.go","scheduler:usage_context_clear"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearHoldsAnUnansweredDispatch","via":["test"],"logs":["usage_monitor.context_clear@hub-audit"],"paths":["internal/hub/server/usage_context_clear.go"],"requires":["not-sent","recorded","uncertain","refused-before-input"]} -->

#### Scenario: Record a refusal that proves nothing was typed

- **WHEN** the Worker answers the sent request with a refusal issued before the clear could run, such as a preview-only Worker, an unshared session or no free operation slot
- **THEN** the Hub records the typed no-input outcome and tries again later instead of holding the selection

[Source](../../../../../../internal/hub/server/usage_context_clear.go) · [TestUsageContextClearSchedulesAndRecordsOutcome](../../../../../../internal/hub/server/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-refused-before-input","from":"context.claimed","to":"monitor.marked","actor":"hub","event":"settle-context-clear","outcome":"refused-before-input","expect":{"status":"not_shared","held":false,"retrySeconds":3600},"source":["code:internal/hub/server/usage_context_clear.go","scheduler:usage_context_clear","feature:usage.context_clear.v1"],"test":"internal/hub/server/usage_context_clear_test.go::TestUsageContextClearSchedulesAndRecordsOutcome","via":["test"],"logs":["usage_monitor.context_clear@hub-audit"],"paths":["internal/hub/store/usage_context_clear.go","internal/worker/agent/opserver.go"],"requires":["not-sent","recorded","uncertain","refused-before-input"]} -->

#### Scenario: Resume after reviewing an unconfirmed clear

- **WHEN** the owner switches the preference off and on again after an uncertain clear
- **THEN** the hold is released and the next clear is due one interval later

[Source](../../../../../../internal/hub/store/usage_context_clear.go) · [TestUsageContextClearSchedulesAndRecordsOutcome](../../../../../../internal/hub/server/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-review","from":"context.held","to":"monitor.marked","actor":"owner","event":"review-context-hold","outcome":"rescheduled","expect":{"status":"","intervalSeconds":43200},"source":["code:internal/hub/store/usage_context_clear.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/server/usage_context_clear_test.go::TestUsageContextClearSchedulesAndRecordsOutcome","via":["test"],"logs":["usage_monitor.context_off@hub-audit","usage_monitor.context_on@hub-audit"],"paths":["internal/hub/store/usage_monitor.go"]} -->

#### Scenario: End clearing with the selection

- **WHEN** the monitor is stopped, retired or restored from a backup while a clear is claimed
- **THEN** the attempt stops being current, its late outcome is ignored and no clear is scheduled

[Source](../../../../../../internal/hub/store/migrations/0072_usage_context_clear.sql) · [TestUsageContextClearExclusionAndRetirement](../../../../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-retire","from":"context.claimed","to":"monitor.stopped","actor":"hub","event":"retire-context-clear","outcome":"withdrawn","expect":{"attemptCurrent":false,"lateOutcomeRecorded":false,"nextClear":0},"source":["code:internal/hub/store/migrations/0072_usage_context_clear.sql","migration:hub/0072_usage_context_clear"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearExclusionAndRetirement","via":["test"],"logs":[],"paths":["internal/hub/store/usage_context_clear.go","internal/hub/store/backup_identity.go"],"noLog":"The trigger only withdraws scheduled work. The named test reads the durable selection.","end":true} -->

#### Scenario: Upgrade existing selections without an immediate clear

- **WHEN** a Hub with active, overdue, stopped and Codex selections is upgraded
- **THEN** all keep their context small. Only an active Claude selection is due, one interval after the later of the upgrade and its next quota check

[Source](../../../../../../internal/hub/store/migrations/0072_usage_context_clear.sql) · [TestUsageContextClearMigrationSchedulesExistingSelections](../../../../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-upgrade","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"upgrade-context-schema","outcome":"scheduled-later","expect":{"keepSmall":true,"immediateClear":false},"source":["code:internal/hub/store/migrations/0072_usage_context_clear.sql","migration:hub/0072_usage_context_clear"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearMigrationSchedulesExistingSelections","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"The first clear waits for its due time."} -->

#### Scenario: Explain when the context cannot be cleared automatically

- **WHEN** the owner opens Details for a selection on an older Worker, a Codex session, a session that does not allow input, a held clear or a switched-off preference
- **THEN** Details says why the context is not cleared automatically and offers no other action than the preference

[Source](../../../../../../internal/hub/web/usage_monitor_context.go) · [TestUsageMonitorContextExplainsWhyNot](../../../../../../internal/hub/web/usage_monitor_context_test.go)

<!-- transition {"id":"subscription-monitors.context-explain","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"read-context-status","outcome":"explained","expect":{"olderWorkerExplained":true,"watchedOnlyExplained":true,"codexExplained":true},"source":["code:internal/hub/web/usage_monitor_context.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/usage_monitor_context_test.go::TestUsageMonitorContextExplainsWhyNot","via":["test","browser"],"logs":[],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/web/templates/usage.html"],"noLog":"The page reads the saved selection. No log record is added.","stay":"The owner can keep or switch off the preference."} -->

#### Scenario: Clear a real Linux Worker's managed session only when safe

- **WHEN** the Hub scheduler reaches a real Linux Worker with two synthetic Claude sessions while one is managed
- **THEN** only the managed, idle, shared session with an empty editor receives the fixed command once, and each fresh, recent, running, draft and unshared outcome is recorded and audited without session content

[Source](../../../../../../internal/hub/server/usage_context_clear.go) · [TestLinuxUsageContextClearScheduler](../../../../../../test/e2e/usage_context_clear_linux_test.go)

<!-- transition {"id":"subscription-monitors.context-linux","from":"context.claimed","to":"monitor.marked","actor":"hub","event":"run-context-clear","outcome":"guarded","expect":{"clearCommands":1,"otherSessionInput":0,"draftSubmitted":false},"source":["code:internal/hub/server/usage_context_clear.go","scheduler:usage_context_clear","feature:usage.context_clear.v1"],"test":"test/e2e/usage_context_clear_linux_test.go::TestLinuxUsageContextClearScheduler","via":["test","worker","api"],"logs":["usage_monitor.context_clear@hub-audit"],"paths":["internal/worker/agent/usage_context_clear_linux.go","internal/worker/term/tmux/monitor_linux.go","internal/hub/store/usage_context_clear.go"]} -->
