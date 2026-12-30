# Harness Updates Specification

## Purpose

A Linux Worker keeps the Claude Code and Codex installations of its own user current with the vendors' own updaters on a schedule, without touching any session. The owner switches it per Worker on the Hub or locally, and sees each outcome on the Harnesses page.

## Requirements

### Requirement: Keep the Worker's harness installations current with the vendors' updaters

A Linux Worker SHALL check the Claude Code and Codex installations of its own user every 6 hours with jitter and run each vendor's updater for an installation it identified with the existing checks, with a minimal environment, closed input and a 10-minute timeout, keeping only exit status and output length. Sessions and other processes of the installation MUST NOT hold the install back. It SHALL record the outcome locally and for the Hub, needs no monitor and is on by default.

#### Scenario: Install on schedule beside running sessions

- **WHEN** a scheduled check finds a newer version while sessions of the same installation run, one of them with an attached client and one with a draft in its editor
- **THEN** the vendor updater installs it, the running processes keep their release and their screens, and the record says updated from the old to the new version

[Source](../../../internal/worker/agent/harness_updates.go) · [TestHarnessUpdatesInstallBesideRunningProcesses](../../../internal/worker/agent/harness_updates_linux_test.go)

<!-- transition {"id":"harness-updates.install","entry":true,"from":"harness.scheduled","to":"harness.scheduled","actor":"worker","event":"scheduled-check","outcome":"updated","requires":["updated","skipped","failed"],"stay":"The next check is planned one interval later.","expect":{"outcome":"updated","runningProcessesKept":true,"keysTyped":false},"source":["code:internal/worker/agent/harness_updates.go","worker:harness_updates","setting:harness_updates","migration:worker/0022_harness_updates"],"paths":["internal/worker/agent/harness_updates_linux.go","internal/worker/agent/mod_harness_updates.go","internal/worker/store/harness_updates.go","internal/worker/store/migrations/0022_harness_updates.sql"],"test":"internal/worker/agent/harness_updates_linux_test.go::TestHarnessUpdatesInstallBesideRunningProcesses","via":["test"],"logs":[],"noLog":"The Worker log line carries only harness, outcome, exit status and output length; the named test reads the record."} -->

#### Scenario: Type nothing into any session during a scheduled check

- **WHEN** a scheduled check installs an update while a session has an attached client and another has a draft
- **THEN** no key reaches either session and both screens stay as they were

[Source](../../../internal/worker/agent/harness_updates_linux.go) · [TestHarnessUpdatesScheduledInstallTypesNothing](../../../internal/worker/agent/harness_updates_linux_test.go)

<!-- transition {"id":"harness-updates.no-input","from":"harness.scheduled","to":"harness.scheduled","actor":"worker","event":"scheduled-check","outcome":"untouched","guard":"a session is attached or busy","stay":"The sessions keep running their release until they are started again.","expect":{"screenChanged":false,"installed":true},"source":["code:internal/worker/agent/harness_updates_linux.go"],"paths":["internal/worker/agent/harness_updates.go"],"test":"internal/worker/agent/harness_updates_linux_test.go::TestHarnessUpdatesScheduledInstallTypesNothing","via":["test"],"logs":[],"noLog":"The test compares the terminal screens before and after the check."} -->

#### Scenario: Skip an installation the Worker cannot verify

- **WHEN** no installation exists, the launcher is not a standard verified layout, the environment carries a network or update policy, the settings disable updates, or a managed Codex background server would be restarted
- **THEN** no updater runs and the record names the reason

[Source](../../../internal/worker/agent/harness_updates_linux.go) · [TestHarnessUpdatesIdentifyOnlyVerifiedInstallations](../../../internal/worker/agent/harness_updates_linux_test.go)

<!-- transition {"id":"harness-updates.skip","from":"harness.scheduled","to":"harness.scheduled","actor":"worker","event":"scheduled-check","outcome":"skipped","requires":["updated","skipped","failed"],"stay":"The next check identifies the installation again.","expect":{"updaterRun":false,"reasonReported":true},"source":["code:internal/worker/agent/harness_updates_linux.go"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go","internal/worker/agent/usage_maintenance_install_linux.go"],"test":"internal/worker/agent/harness_updates_linux_test.go::TestHarnessUpdatesIdentifyOnlyVerifiedInstallations","via":["test"],"logs":[],"noLog":"The named test reads the identification result."} -->

#### Scenario: Skip a pinned installation and stop a queued or interrupted check

- **WHEN** a standalone Codex has no auto-update marker, a switch goes off while a check waits for the running updater, the Worker stops in the middle of a sweep, or the updater cannot be started
- **THEN** no updater runs for the pinned or queued installation, the interrupted sweep records no completed check, and canceled, not started and failed runs are reported apart. A run that a monitor asks for never queues behind another updater: it answers busy, and only a later pass of a current selection asks again

[Source](../../../internal/worker/agent/harness_updates.go) · [TestHarnessUpdatesPinnedQueuedInterruptedOutcomes](../../../internal/worker/agent/harness_updates_linux_test.go)

<!-- transition {"id":"harness-updates.queued-off","from":"harness.scheduled","to":"harness.scheduled","actor":"worker","event":"scheduled-check","outcome":"stopped","stay":"The next check runs when the switches allow it.","expect":{"pinnedUpdaterRuns":0,"queuedUpdaterRuns":0,"interruptedRecorded":false},"source":["code:internal/worker/agent/harness_updates.go"],"paths":["internal/worker/agent/harness_updates_linux.go"],"test":"internal/worker/agent/harness_updates_linux_test.go::TestHarnessUpdatesPinnedQueuedInterruptedOutcomes","via":["test"],"logs":[],"noLog":"The named test counts updater runs and reads the record."} -->

#### Scenario: Deliver the Hub switch to a preview-only Worker

- **WHEN** the Hub sends its switch to a Worker that is preview-only
- **THEN** the Worker accepts it, since the switch reaches no session, and the page shows a change as pending until the Worker confirms it

[Source](../../../internal/worker/agent/opserver.go) · [TestHarnessUpdatesSwitchReachesPreviewOnlyWorker](../../../internal/worker/agent/usage_maintenance_codex_restart_linux_test.go)

<!-- transition {"id":"harness-updates.preview-only","from":"harness.scheduled","to":"harness.off","actor":"hub","event":"sync-switch","outcome":"off-delivered","expect":{"refused":false,"hubEnabled":false},"source":["code:internal/worker/agent/opserver.go","scheduler:harness_updates"],"paths":["internal/worker/agent/mod_harness_updates.go","internal/hub/web/page_harnesses.go"],"test":"internal/worker/agent/usage_maintenance_codex_restart_linux_test.go::TestHarnessUpdatesSwitchReachesPreviewOnlyWorker","via":["test"],"logs":[],"noLog":"The named test reads the switch after the call."} -->

#### Scenario: Report a failed or hanging updater and retry at the next check

- **WHEN** the vendor updater exits with an error or does not finish within the timeout
- **THEN** the record says failed with the exit status or timed out, holds no output, and the updater runs again only at the next scheduled check

[Source](../../../internal/worker/agent/harness_updates.go) · [TestHarnessUpdatesReportFailureAndTimeout](../../../internal/worker/agent/harness_updates_linux_test.go)

<!-- transition {"id":"harness-updates.fail","from":"harness.scheduled","to":"harness.scheduled","actor":"worker","event":"scheduled-check","outcome":"failed","requires":["updated","skipped","failed"],"stay":"The next check is planned one interval later; there is no tight retry.","expect":{"exitCodeReported":true,"outputKept":false},"source":["code:internal/worker/agent/harness_updates.go"],"paths":["internal/worker/agent/harness_updates_linux.go"],"test":"internal/worker/agent/harness_updates_linux_test.go::TestHarnessUpdatesReportFailureAndTimeout","via":["test"],"logs":[],"noLog":"The named test reads the record."} -->

### Requirement: Turn scheduled harness updates off locally or from the Hub

The scheduled updates SHALL be on by default. The Worker's local setting `harness_updates` and the Hub's per-Worker switch SHALL each stop them; the local switch is a veto the Hub cannot lift. Only the current owner's Hub scheduler on the authenticated link MAY set the Hub's switch on the Worker, and only the Worker's owner or an administrator acting as themselves MAY change it on the Hub. A switch of a previous Hub enrollment MUST NOT follow the Worker.

#### Scenario: Run every six hours and stop while a switch is off

- **WHEN** two days pass with the switches on, with the local switch off, or with the Hub's switch off
- **THEN** the updater runs about every 6 hours and never in a loop after a failure, or not at all while a switch is off, and the record shows no next check while off

[Source](../../../internal/worker/agent/harness_updates.go) · [TestHarnessUpdatesScheduleAndSwitches](../../../internal/worker/agent/harness_updates_linux_test.go)

<!-- transition {"id":"harness-updates.switch-off","from":"harness.scheduled","to":"harness.off","actor":"owner","event":"set-switch","outcome":"off","expect":{"updaterRuns":0,"nextCheck":null},"source":["code:internal/worker/agent/harness_updates.go","setting:harness_updates"],"paths":["internal/config/settings_harness_updates.go","internal/worker/agent/mod_harness_updates.go"],"test":"internal/worker/agent/harness_updates_linux_test.go::TestHarnessUpdatesScheduleAndSwitches","via":["test"],"logs":[],"noLog":"The named test counts updater runs over a simulated clock."} -->

#### Scenario: Refuse the Hub switch from any other caller

- **WHEN** a call without the authenticated link, from another user, for another Worker or in an act-as session tries to set the Hub's switch
- **THEN** the Worker refuses it and the switch stays as it was

[Source](../../../internal/worker/agent/mod_harness_updates.go) · [TestHarnessUpdatesOpRefusesOtherCallers](../../../internal/worker/agent/harness_updates_linux_test.go)

<!-- transition {"id":"harness-updates.op-refused","from":"harness.scheduled","to":"harness.scheduled","actor":"hub","event":"sync-switch","outcome":"refused","requires":["refused","synced"],"stay":"The current switch stays in force.","expect":{"switchChanged":false},"source":["code:internal/worker/agent/mod_harness_updates.go","scheduler:harness_updates","feature:harness.updates.v1"],"paths":["internal/worker/agent/opserver.go","internal/worker/agent/mod_localapi.go","internal/ops/harness_updates.go"],"test":"internal/worker/agent/harness_updates_linux_test.go::TestHarnessUpdatesOpRefusesOtherCallers","via":["test"],"logs":[],"noLog":"The named test reads the switch after each refusal."} -->

#### Scenario: Send the stored switch to a capable Worker and keep its record

- **WHEN** the Hub synchronizes a connected Worker at connect, after a change or every 10 minutes
- **THEN** only a Worker announcing the feature receives the stored switch, and the Hub keeps the Worker's valid record for its pages

[Source](../../../internal/hub/server/harness_updates.go) · [TestHarnessUpdatesSchedulerSendsTheSwitch](../../../internal/hub/server/harness_updates_test.go)

<!-- transition {"id":"harness-updates.sync","from":"harness.scheduled","to":"harness.scheduled","actor":"hub","event":"sync-switch","outcome":"synced","requires":["refused","synced"],"stay":"The next synchronization repeats it.","expect":{"olderWorkerCalled":false,"switchSent":true},"source":["code:internal/hub/server/harness_updates.go","scheduler:harness_updates","feature:harness.updates.v1","migration:hub/0074_worker_harness_updates"],"paths":["internal/hub/workers/harness_updates.go","internal/hub/workers/usage_monitor.go","internal/hub/store/worker_harness_updates.go"],"test":"internal/hub/server/harness_updates_test.go::TestHarnessUpdatesSchedulerSendsTheSwitch","via":["test"],"logs":[],"noLog":"The named test reads the call and the stored record."} -->

#### Scenario: Store the Hub switch and the Worker's record

- **WHEN** the owner turns a Worker's updates off or on and the Worker reports its record
- **THEN** the Hub keeps the switch (on without a row), refuses an unknown Worker and an invalid record, and shows both on the owner's usage rows

[Source](../../../internal/hub/store/worker_harness_updates.go) · [TestWorkerHarnessUpdatesSwitchAndRecord](../../../internal/hub/store/worker_harness_updates_test.go)

<!-- transition {"id":"harness-updates.hub-store","from":"harness.off","to":"harness.scheduled","actor":"owner","event":"set-switch","outcome":"on","expect":{"defaultOn":true,"invalidRecordKept":false},"source":["code:internal/hub/store/worker_harness_updates.go","op:worker_harness_updates_set","cli:worker_harness_updates_set","migration:hub/0074_worker_harness_updates"],"paths":["internal/hub/store/usage_read.go","internal/hub/store/worker_control_clean.go","internal/hub/store/migrations/0074_worker_harness_updates.sql"],"test":"internal/hub/store/worker_harness_updates_test.go::TestWorkerHarnessUpdatesSwitchAndRecord","via":["test"],"logs":["worker_harness_updates_set@hub-audit"]} -->

#### Scenario: Admit only the owner or an administrator to the Hub switch

- **WHEN** a person with only a grant on the Worker, a stranger, a Worker identity or an act-as session sets the switch
- **THEN** the Hub refuses it; the owner and an administrator are admitted

[Source](../../../internal/hub/server/harness_updates.go) · [TestHarnessUpdatesSwitchIsOwnerOrAdministrator](../../../internal/hub/server/harness_updates_test.go)

<!-- transition {"id":"harness-updates.hub-refused","from":"harness.scheduled","to":"harness.scheduled","actor":"owner","event":"set-switch","outcome":"refused","guard":"the caller is neither the owner nor an administrator","stay":"The stored switch stays in force.","expect":{"granteeAllowed":false,"ownerAllowed":true},"source":["code:internal/hub/server/harness_updates.go","op:worker_harness_updates_set"],"paths":["internal/ops/harness_updates.go"],"test":"internal/hub/server/harness_updates_test.go::TestHarnessUpdatesSwitchIsOwnerOrAdministrator","via":["test"],"logs":[],"noLog":"A refused call writes the dispatcher's own refusal row; the test reads the decision."} -->

### Requirement: Show scheduled harness updates where Workers and harnesses are listed

The Harnesses page SHALL show per Worker and harness the last scheduled outcome in plain words, the next check, one passive line on when running sessions get the new version, and a one-click switch per Worker without confirmation. A Worker without the feature SHALL show passively that it needs a newer Linux Worker.

#### Scenario: Read outcomes and switch a Worker in one click

- **WHEN** the owner opens the Harnesses page with an updated, an older and a switched-off Worker and turns one Worker's updates off
- **THEN** the page shows each outcome, the next check, the passive lines and the switch, and one click sends the switch for that Worker

[Source](../../../internal/hub/web/page_harnesses.go) · [TestHarnessesShowScheduledUpdates](../../../internal/hub/web/page_harnesses_test.go)

<!-- transition {"id":"harness-updates.page","from":"harness.scheduled","to":"harness.scheduled","actor":"owner","event":"read-harnesses","outcome":"visible","stay":"The page refreshes every 30 seconds.","expect":{"updatedLine":true,"newerWorkerLine":true,"oneClickSwitch":true},"source":["code:internal/hub/web/page_harnesses.go","web:GET /harnesses","web:POST /harnesses/{action}","op:worker_harness_updates_set"],"paths":["internal/hub/web/templates/harnesses.html","internal/ops/hub_usage.go"],"test":"internal/hub/web/page_harnesses_test.go::TestHarnessesShowScheduledUpdates","via":["test"],"logs":[],"noLog":"The named test reads the rendered page and the switch call."} -->
