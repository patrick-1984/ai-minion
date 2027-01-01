# Subscription Monitors Specification

## Purpose

A Worker owner can use an ordinary session to monitor a subscription. The Hub evaluates current account evidence, identifies confirmed login problems and requests a guarded refresh only where that session can safely provide a new observation.

## Requirements

### Requirement: Designate a monitor without changing console grants

The Hub SHALL allow an authenticated owner acting as themselves to add or remove a monitoring role for one identified session. It SHALL preserve the existing share mode, grant, account selection and ordinary use of the session. The owner SHALL see the costs and limitations before enabling it. An old designation SHALL NOT transfer to another owner, account, harness or place; it follows its own session through a restart (see "Follow the selected session through a restart").

#### Scenario: Mark a session for an additional purpose

- **WHEN** the owner marks a current usage session
- **THEN** the Hub persists the choice for that Worker, incarnation and account and shows the monitoring state without changing the session’s console permissions

[Source](../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorHTTPPrivateOwner](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.mark","from":"hub-usage.usage-visible","to":"monitor.marked","actor":"owner","event":"mark","outcome":"saved","expect":{"enabled":true,"revisionPresent":true,"sessionUsable":true},"source":["code:internal/hub/server/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}","migration:hub/0066_usage_monitors"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorHTTPPrivateOwner","via":["test","api"],"logs":["usage_monitor.enable@hub-audit"],"paths":["internal/hub/store/usage_monitor.go","internal/hub/web/page_usage_monitors.go","internal/ops/usage_monitor.go","internal/ops/strict.go","internal/hub/web/page_usage.go"],"requires":["saved","denied","stale"]} -->

#### Scenario: Refuse another principal

- **WHEN** another user, an impersonating administrator, a scoped credential or a Worker identity tries to change the designation
- **THEN** the operation cannot create a monitor or reveal another owner’s private selection

[Source](../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorHTTPPrivateOwner](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.refuse","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"mark","outcome":"denied","expect":{"enabled":false,"privateSelectionVisible":false},"source":["code:internal/hub/server/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorHTTPPrivateOwner","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/server/mod_usage.go","internal/hub/api/dispatch.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","requires":["saved","denied","stale"],"stay":"An authorized owner can select their own current session.","guard":"key, act-as, other owner or Worker"} -->

#### Scenario: Stop future checks

- **WHEN** the owner removes the current designation
- **THEN** a subsequent eligibility check cannot dispatch a prompt under that designation and a stale removal cannot remove a new selection

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorBoundedChecks](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.remove","from":"monitor.marked","to":"monitor.stopped","actor":"owner","event":"remove","outcome":"withdrawn","expect":{"futureWriteCount":0,"designationPresent":false},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorBoundedChecks","via":["test"],"logs":["usage_monitor.disable@hub-audit"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/workers/usage_monitor.go"],"end":true} -->

#### Scenario: Require the displayed selection

- **WHEN** an owner submits a different account, process binding or stale removal revision
- **THEN** the Hub refuses the change and keeps any newer designation

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorOwnerAndRevisionFence](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.stale-selection","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"mark","outcome":"stale","expect":{"conflict":true,"existingRevisionPreserved":true},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorOwnerAndRevisionFence","via":["test"],"logs":[],"paths":["internal/ops/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","requires":["saved","denied","stale"],"stay":"Reload the current session and revision to try again."} -->

#### Scenario: Keep unsupported sources passive

- **WHEN** a monitor names API access, a custom endpoint or an older Worker without the negotiated capability
- **THEN** the owner sees the limitation and no automatic message is sent

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorPassiveDesignationsCannotReserve](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.passive","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"check-compatibility","outcome":"passive","expect":{"eligible":false,"reserved":false},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorPassiveDesignationsCannotReserve","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/server/usage_monitor.go","internal/hub/web/page_usage_monitors.go","internal/worker/agent/usage_monitor_other.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"Existing passive collection and owner removal remain available."} -->

#### Scenario: Pause after restore

- **WHEN** a backup contains an active designation
- **THEN** the restored Hub retains it for inspection but schedules nothing until the owner stops and selects it again

[Source](../../../internal/hub/store/backup_identity.go) · [TestUsageMonitorRestoreSuspendsActiveSelection](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.restore","from":"monitor.marked","to":"monitor.held","actor":"hub","event":"restore","outcome":"paused","expect":{"nextCheck":0,"status":"paused"},"source":["code:internal/hub/store/backup_identity.go","migration:hub/0066_usage_monitors"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorRestoreSuspendsActiveSelection","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Leave earlier installations inactive

- **WHEN** an older Hub backup with usage data is migrated
- **THEN** the existing accounts remain readable and no monitor is inferred from them

[Source](../../../internal/hub/store/migrations/0066_usage_monitors.sql) · [TestUsageMonitorLegacyRestoreDoesNotCreateDesignations](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.migrate","from":"hub.online","to":"hub-usage.usage-visible","actor":"hub","event":"upgrade-monitor-schema","outcome":"no-selection","expect":{"monitors":0,"accountPreserved":true},"source":["code:internal/hub/store/migrations/0066_usage_monitors.sql","migration:hub/0066_usage_monitors"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorLegacyRestoreDoesNotCreateDesignations","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Withdraw owner authority

- **WHEN** a Worker changes owner or the owner loses access during a check
- **THEN** the old selection cannot authorize a dispatch for the new owner or for a suspended account

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorReassignmentFencesCurrentAttempt](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.owner-changed","from":"monitor.checking","to":"monitor.stopped","actor":"hub","event":"withdraw-authority","outcome":"withdrawn","expect":{"currentAttempt":false,"oldOwnerCanSubmit":false},"source":["code:internal/hub/store/usage_monitor.go","migration:hub/0066_usage_monitors"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorReassignmentFencesCurrentAttempt","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor_prompt.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","end":true} -->

#### Scenario: Retire a suspended selection

- **WHEN** the owner removes a changed or restored designation
- **THEN** the old revision can no longer run and a new selection must identify a current session

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorRestoreSuspendsActiveSelection](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.retire-held","from":"monitor.held","to":"monitor.stopped","actor":"owner","event":"remove","outcome":"withdrawn","expect":{"oldAttemptCurrent":false},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorRestoreSuspendsActiveSelection","via":["test"],"logs":["usage_monitor.disable@hub-audit"],"paths":["internal/hub/server/usage_monitor.go"],"end":true} -->

#### Scenario: Stop waiting for a measurement

- **WHEN** the owner stops monitoring after an uncertain submission
- **THEN** the saved designation disappears and any existing cooldown survives

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorRearmPreservesAccountCooldown](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.retire-waiting","from":"monitor.waiting","to":"monitor.stopped","actor":"owner","event":"remove","outcome":"withdrawn","expect":{"removed":true,"cooldownRetained":true},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorRearmPreservesAccountCooldown","via":["test"],"logs":["usage_monitor.disable@hub-audit"],"paths":["internal/hub/store/usage_monitor_prompt.go"],"end":true} -->

#### Scenario: Remove a signed-out monitor

- **WHEN** the owner selects Stop monitoring while the profile requires sign-in
- **THEN** the saved choice is removed without authenticating or interacting with the console

[Source](../../../internal/hub/store/usage_monitor.go) · [TestLinuxUsageMonitorPrivateOwner](../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.retire-login","from":"monitor.sign-in","to":"monitor.stopped","actor":"owner","event":"remove","outcome":"withdrawn","expect":{"removed":true,"terminalInputBytes":0},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorPrivateOwner","via":["test"],"logs":["usage_monitor.disable@hub-audit"],"paths":["internal/hub/web/page_usage_monitors.go"],"end":true} -->

### Requirement: Check the chosen account independently of incidental activity

The Hub SHALL evaluate active designations on a five-minute cadence. It SHALL prefer a supported native quota reader and suppress paid input while the same account has fresh quota evidence or recent real use. Eligibility for a paid prompt SHALL require a unique account, a matching live session, current owner authority and a durable account-level reservation.

#### Scenario: Share freshness across sessions

- **WHEN** a different session provides a fresh reading for the selected subscription
- **THEN** the next evaluation suppresses the refresh prompt for that account

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorFreshnessAndLateEvidence](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.fresh","from":"monitor.eligible","to":"monitor.marked","actor":"hub","event":"qualify","outcome":"fresh","expect":{"status":"fresh","reserved":false},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorFreshnessAndLateEvidence","via":["test"],"logs":[],"paths":["internal/hub/store/usage_collector.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","requires":["fresh","recent","reserved","held","paced"]} -->

#### Scenario: Avoid duplicate work

- **WHEN** two scheduled monitors for the same stale account become eligible at once
- **THEN** at most one prompt can be reserved and dispatched for that interval, including across restart

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorConcurrentReservationsAndUncertainAcrossRestart](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.duplicate","from":"monitor.eligible","to":"monitor.marked","actor":"hub","event":"qualify","outcome":"held","expect":{"accountReservations":1,"duplicateAfterRestart":false},"source":["code:internal/hub/store/usage_monitor_prompt.go","migration:hub/0066_usage_monitors"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorConcurrentReservationsAndUncertainAcrossRestart","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Use a native reader

- **WHEN** the selected account has a supported native Codex quota reader
- **THEN** the existing background path supplies the quota without typing into the terminal

[Source](../../../internal/hub/server/usage_monitor.go) · [TestLinuxUsageMonitorPrivateOwner](../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.native","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"inspect","outcome":"native","expect":{"status":"native","terminalInputBytes":0,"usedPercent":37},"source":["code:internal/hub/server/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorPrivateOwner","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_monitor_linux.go","internal/hub/store/usage_collector.go","internal/worker/agent/usage_accounts.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Keep uncertain input separate from fresh data

- **WHEN** delivery is partial, uncertain or not followed by new usage evidence
- **THEN** the Hub does not claim a fresh measurement or automatically repeat the potentially delivered prompt

[Source](../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorDeliveryEvidence](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.uncertain","from":"monitor.dispatched","to":"monitor.waiting","actor":"hub","event":"settle","outcome":"uncertain","expect":{"status":"uncertain","retry":false},"source":["code:internal/hub/server/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorDeliveryEvidence","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/store/usage_monitor_prompt.go"],"requires":["uncertain","delivered","refused","partial"]} -->

#### Scenario: Claim a scheduled check

- **WHEN** a new selection wakes the scheduler or the saved five-minute check falls due
- **THEN** the scheduler claims a limited attempt for that revision, with no network request inside the write transaction

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorConcurrentReservationsAndUncertainAcrossRestart](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.claim","from":"monitor.marked","to":"monitor.checking","actor":"hub","event":"due","outcome":"claimed","expect":{"attemptPresent":true,"checkIntervalSeconds":300,"leaseSeconds":60},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorConcurrentReservationsAndUncertainAcrossRestart","via":["test"],"logs":[],"paths":["internal/hub/server/usage_monitor.go","internal/hub/server/usage_collection.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Defer a disconnected Worker

- **WHEN** a selected Worker is offline
- **THEN** the monitor remains visible and the Hub schedules another check without an input attempt

[Source](../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorHTTPPrivateOwner](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.offline","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"inspect","outcome":"offline","expect":{"status":"offline","promptAttempts":0,"recheck":true},"source":["code:internal/hub/server/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorHTTPPrivateOwner","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","requires":["offline","login-required","native","old-worker","eligible","unknown","replaced"]} -->

#### Scenario: Observe other Workers despite display preferences

- **WHEN** another Worker supplies a current observation for a subscription whose display source is pinned elsewhere
- **THEN** the observation prevents paid work without changing the displayed collector or disclosing the other owner’s reading time

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorPreferredDisplayDoesNotDiscardOtherActivity](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.other-reading","from":"monitor.eligible","to":"monitor.marked","actor":"hub","event":"observe-other-source","outcome":"skip","expect":{"status":"fresh","reserved":false,"otherOwnerTimeDisclosed":false},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:usage_collector_set"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorPreferredDisplayDoesNotDiscardOtherActivity","via":["test"],"logs":[],"paths":["internal/hub/store/usage_collector.go","internal/hub/store/migrations/0066_usage_monitors.sql"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Ignore a cached status-line redraw

- **WHEN** a status line repeats a limit with unchanged or missing API counters, or carries forward old windows
- **THEN** the measured time stays at the last actual reading until new evidence arrives

[Source](../../../internal/worker/store/usage_native.go) · [TestNativeUsageClaudeRedrawWithoutWindowsKeepsObservationTime](../../../internal/worker/store/usage_native_limits_test.go)

<!-- transition {"id":"subscription-monitors.redraw","from":"monitor.marked","to":"monitor.marked","actor":"worker","event":"receive-status","outcome":"unchanged","expect":{"readingPreserved":true},"source":["code:internal/worker/store/usage_native.go","op:worker_usage"],"test":"internal/worker/store/usage_native_limits_test.go::TestNativeUsageClaudeRedrawWithoutWindowsKeepsObservationTime","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor_prompt.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","equal":[["priorObservation","observationAfterRedraw"]],"stay":"A changed account limit or genuine API activity can establish a later reading."} -->

#### Scenario: Respect known limits and recent turns

- **WHEN** the selected account has recent turn, task or subagent activity
- **THEN** the Hub defers paid input without treating a completed turn as a quota reading

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorFreshnessAndLateEvidence](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.activity","from":"monitor.eligible","to":"monitor.marked","actor":"hub","event":"qualify","outcome":"recent","expect":{"reserved":false,"activityCountsAsQuota":false},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorFreshnessAndLateEvidence","via":["test"],"logs":[],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","guard":"recent account activity"} -->

#### Scenario: Reserve the stale account before input

- **WHEN** the exact login, profile and idle session match and a prior usable reading is stale without newer use, exhaustion or an outstanding hold
- **THEN** the Hub records the account reservation and cooldown before attempting the single fixed message

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestLinuxUsageMonitorStaleClaude](../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.reserve","from":"monitor.eligible","to":"monitor.reserved","actor":"hub","event":"qualify","outcome":"reserved","expect":{"reservationPresent":true,"cooldownSeconds":900},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/store/migrations/0066_usage_monitors.sql"]} -->

#### Scenario: Cancel on late evidence

- **WHEN** a genuine reading or real use of the account arrives after reservation, before final admission or while the Worker still prepares the message
- **THEN** the Hub closes the attempt without delivering a write, or withdraws the running request and keeps its hold when the message may have left already

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorFreshnessAndLateEvidence](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.late-reading","from":"monitor.reserved","to":"monitor.marked","actor":"hub","event":"admit","outcome":"fresh","expect":{"routed":false,"status":"fresh"},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorFreshnessAndLateEvidence","via":["test"],"logs":[],"paths":["internal/hub/server/usage_monitor.go","internal/hub/workers/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","requires":["fresh","connection-changed","guarded"]} -->

#### Scenario: Recheck the opened connection

- **WHEN** the destination reconnects, changes owner, loses its capability or is no longer approved between lookup and dispatch
- **THEN** the existing attempt cannot send any frame to the replacement connection and an ordinary same-owner reconnect allows a later check

[Source](../../../internal/hub/workers/usage_monitor.go) · [TestUsageMonitorFinalAdmission](../../../internal/hub/workers/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.reconnect","from":"monitor.reserved","to":"monitor.marked","actor":"hub","event":"admit","outcome":"connection-changed","expect":{"framesWritten":0,"refused":true,"reconnectRetryable":true},"source":["code:internal/hub/workers/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/workers/usage_monitor_test.go::TestUsageMonitorFinalAdmission","via":["test"],"logs":[],"paths":["internal/hub/workers/route.go","internal/hub/workers/features.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Hold after an unmeasured turn

- **WHEN** the refresh itself produces a turn event or a windowless redraw without a new quota reading
- **THEN** the marker can suppress more work while active but cannot release a potentially delivered prompt for automatic repetition

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorTurnCannotReleaseAnUnmeasuredPrompt](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.self-turn","from":"monitor.waiting","to":"monitor.waiting","actor":"hub","event":"measurement","outcome":"unchanged","expect":{"additionalMessages":0,"quotaTimeAdvanced":false},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorTurnCannotReleaseAnUnmeasuredPrompt","via":["test"],"logs":[],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","requires":["unchanged","measured"],"stay":"A later measured quota can release the hold. The owner can also withdraw this selection."} -->

#### Scenario: Recover on a later reading

- **WHEN** a usable quota value arrives that the provider returned, or a session received, after the reservation
- **THEN** that measurement releases the uncertainty hold and the account remains protected by freshness and cooldown

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorTurnCannotReleaseAnUnmeasuredPrompt](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.measured","from":"monitor.waiting","to":"monitor.marked","actor":"hub","event":"measurement","outcome":"measured","expect":{"status":"fresh","nextAttemptSuppressed":true},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorTurnCannotReleaseAnUnmeasuredPrompt","via":["test"],"logs":[],"paths":["internal/hub/store/usage_collector.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Retry a definite refusal after cooldown

- **WHEN** a reserved operation proves it never delivered input, also when the session was started again meanwhile
- **THEN** the hold ends, the account remains paced for fifteen minutes and can become eligible again after the cooldown

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorKnownRefusalKeepsCooldownWithoutUncertainty](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.cooldown","from":"monitor.eligible","to":"monitor.marked","actor":"hub","event":"qualify","outcome":"paced","expect":{"status":"cooldown","retryAfterCooldown":true},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorKnownRefusalKeepsCooldownWithoutUncertainty","via":["test"],"logs":[],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Record a delivered attempt

- **WHEN** the Worker confirms delivery of the fixed input
- **THEN** the Hub reports that it is waiting for new usage data and keeps the previous observation time

[Source](../../../internal/hub/server/usage_monitor.go) · [TestLinuxUsageMonitorStaleClaude](../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.acknowledge","from":"monitor.submitted","to":"monitor.waiting","actor":"hub","event":"receive-receipt","outcome":"awaiting","expect":{"status":"awaiting","loginRequired":false,"submittedCount":1},"source":["code:internal/hub/server/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/store/usage_monitor_prompt.go"],"equal":[["priorObservation","lastEvidence"]]} -->

#### Scenario: Defer an exhausted account

- **WHEN** a quota window is exhausted
- **THEN** the Hub withholds the prompt and identifies the condition until that window resets or a later reading of the same window says otherwise; a reading of another window changes nothing

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorMeasurementBoundaries](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.capacity","from":"monitor.eligible","to":"monitor.marked","actor":"hub","event":"qualify","outcome":"insufficient","expect":{"inputAttempts":0,"reserved":false},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorMeasurementBoundaries","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Ask once for a first reading

- **WHEN** a permitted monitor has checked its account and no usable reading of it exists at all
- **THEN** the Hub reserves exactly one refresh message; a second one waits until that message was followed by a measurement, and the row says that the delivery is uncertain

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorSendsOneMessageForAFirstReading](../../../internal/hub/store/usage_monitor_follow_test.go)

<!-- transition {"id":"subscription-monitors.first-reading","from":"monitor.eligible","to":"monitor.reserved","actor":"hub","event":"qualify","outcome":"first-message","expect":{"messagesWithoutMeasurement":1},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_follow_test.go::TestUsageMonitorSendsOneMessageForAFirstReading","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/store/usage_monitor.go"]} -->

#### Scenario: Prevent a retry loop after loss of a reply

- **WHEN** delivery is uncertain and the owner deliberately stops and reselects the same monitor
- **THEN** the owner can clear that hold without bypassing the account cooldown or reviving an obsolete revision

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorRearmPreservesAccountCooldown](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.rearm","from":"monitor.waiting","to":"monitor.marked","actor":"owner","event":"reselect","outcome":"paced","expect":{"status":"cooldown","previousRevisionCurrent":false},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorRearmPreservesAccountCooldown","via":["test"],"logs":["usage_monitor.disable@hub-audit","usage_monitor.enable@hub-audit"],"paths":["internal/hub/store/usage_monitor_prompt.go"]} -->

#### Scenario: Stop before writing when the reservation cannot be audited

- **WHEN** the Hub cannot record its reservation in the audit log
- **THEN** the Hub withholds the message and marks the attempt as failed

[Source](../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorBoundedChecks](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.no-audit","from":"monitor.reserved","to":"monitor.marked","actor":"hub","event":"admit","outcome":"audit-refused","expect":{"status":"failed","writes":0},"source":["code:internal/hub/server/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorBoundedChecks","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor_prompt.go"],"noLog":"The sink is unavailable. The observed refusal is the absence of a terminal dispatch and the durable failed status."} -->

#### Scenario: Keep a legacy redraw from rearming a prompt

- **WHEN** a Worker without a matching process-bound source supplies a later cached Claude window, or a bound source one whose age is not known
- **THEN** the Hub may defer additional work but neither can release a potentially delivered prompt, and the old source cannot establish a paid baseline

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorLegacyRedrawCannotAuthorizeInput](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.legacy-redraw","from":"monitor.waiting","to":"monitor.waiting","actor":"hub","event":"measurement","outcome":"legacy","expect":{"status":"uncertain","additionalPrompts":0},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorLegacyRedrawCannotAuthorizeInput","via":["test"],"logs":[],"paths":["internal/hub/store/usage.go","internal/hub/store/usage_collector.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"A bound provider measurement or owner re-selection can release the hold."} -->

### Requirement: Signal an authentication problem without handling credentials

A monitor SHALL identify a verified login requirement privately to the owner, maintain the warning while evidence is missing, and distinguish unknown status from a positive authentication failure. It SHALL NOT attempt sign-in or report private prompt text, terminal contents or credentials.

#### Scenario: Detect sign-out

- **WHEN** a matching monitored profile positively reports that sign-in is required
- **THEN** the Hub shows the affected Worker and session, suppresses prompting and explains how to restore sign-in

[Source](../../../internal/worker/agent/usage_monitor_linux.go) · [TestLinuxUsageMonitorPrivateOwner](../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.sign-out","from":"monitor.checking","to":"monitor.sign-in","actor":"hub","event":"inspect","outcome":"login-required","expect":{"status":"signed_out","loginRequired":true,"terminalInputBytes":0},"source":["code:internal/worker/agent/usage_monitor_linux.go","op:worker_usage","feature:usage.monitor.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorPrivateOwner","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go","internal/hub/server/usage_monitor.go","internal/hub/store/usage_monitor.go","internal/hub/web/page_usage_monitors.go","internal/worker/agent/usage_accounts.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Avoid guessing on timeout

- **WHEN** the profile probe cannot establish the account status
- **THEN** the Hub defers refresh without manufacturing a sign-out or clearing an earlier confirmed warning

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorSignOutSurvivesBlankAccountAndUnavailableCheck](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.unknown","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"inspect","outcome":"unknown","expect":{"status":"unavailable","warningUnchanged":true},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorSignOutSurvivesBlankAccountAndUnavailableCheck","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/server/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Require the expected account

- **WHEN** the profile reports a different account
- **THEN** the old monitoring authorization cannot send a prompt to the new account

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorChangedProfileRequiresNewDesignation](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.changed","from":"monitor.checking","to":"monitor.held","actor":"hub","event":"inspect","outcome":"replaced","expect":{"nextCheck":0,"willDispatch":false},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorChangedProfileRequiresNewDesignation","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor_linux.go","internal/worker/agent/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Recognize a structured rejection

- **WHEN** the active Claude Code process reports an authentication failure for its current conversation
- **THEN** the typed failure takes precedence over a configured local login and persists through unrelated failures and heartbeats

[Source](../../../internal/worker/store/harness_state.go) · [TestUsageMonitorAuthenticationEvidenceSurvivesOnlyUntilSuccess](../../../internal/worker/store/harness_state_test.go)

<!-- transition {"id":"subscription-monitors.rejected-login","from":"monitor.checking","to":"monitor.sign-in","actor":"worker","event":"project-auth-result","outcome":"rejected","expect":{"authentication":"failed","persistsThroughHeartbeat":true},"source":["code:internal/worker/store/harness_state.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/worker/store/harness_state_test.go::TestUsageMonitorAuthenticationEvidenceSurvivesOnlyUntilSuccess","via":["test"],"logs":[],"paths":["internal/cli/harness_claude.go","internal/worker/agent/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","absent":["errorDetails","assistantText"]} -->

#### Scenario: Clear an authentication warning

- **WHEN** the Worker verifies the selected account again, and any prior structured rejection has a subsequent successful turn or is older than the stored login that was just verified
- **THEN** the owner’s warning clears even if local activity still precludes input

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorSignOutSurvivesBlankAccountAndUnavailableCheck](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.recover-login","from":"monitor.sign-in","to":"monitor.marked","actor":"hub","event":"check-again","outcome":"confirmed","expect":{"loginRequired":false,"sameAccountVerified":true},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorSignOutSurvivesBlankAccountAndUnavailableCheck","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/store/harness_state.go","internal/hub/store/usage_monitor_prompt.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Distinguish a missing account field

- **WHEN** a Codex account response is incomplete or does not require OpenAI authentication
- **THEN** the Worker does not infer a sign-out from that response

[Source](../../../internal/worker/agent/usage_accounts.go) · [TestUsageMonitorCodexNeedsPositiveSignOut](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.missing-login","from":"monitor.sign-in","to":"monitor.sign-in","actor":"worker","event":"inspect-codex","outcome":"inconclusive","expect":{"positiveSignOut":false,"confirmedRecovery":false},"source":["code:internal/worker/agent/usage_accounts.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorCodexNeedsPositiveSignOut","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor_linux.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"The saved warning awaits a positive same-account response."} -->

#### Scenario: Display monitoring state privately

- **WHEN** marked sessions require login or no longer appear on the current page
- **THEN** the owner sees a warning naming the affected session and Worker and can remove a saved choice without enabling a console

[Source](../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorOwnerControlsAndSignInAlert](../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.notice","from":"monitor.sign-in","to":"monitor.sign-in","actor":"owner","event":"read-status","outcome":"notice","expect":{"alertVisible":true,"stopVisible":true,"otherOwnerCanMark":false},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_monitors_test.go::TestUsageMonitorOwnerControlsAndSignInAlert","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css","internal/hub/server/mod_usage.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"Sign in on the Worker or stop monitoring in the Hub."} -->

#### Scenario: Preserve the distinction between rejected and unavailable

- **WHEN** the hook reports a billing, rate limit or service error instead of authentication_failed
- **THEN** the Worker retains no raw provider message and reports no new login requirement from this hook

[Source](../../../internal/cli/harness_claude.go) · [TestClaudeStopFailureProjectsOnlyTypedAuthentication](../../../internal/cli/harness_claude_test.go)

<!-- transition {"id":"subscription-monitors.typed-failure","from":"monitor.checking","to":"monitor.checking","actor":"worker","event":"project-auth-result","outcome":"unrelated","expect":{"authenticationRejected":false},"source":["code:internal/cli/harness_claude.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/cli/harness_claude_test.go::TestClaudeStopFailureProjectsOnlyTypedAuthentication","via":["test"],"logs":[],"paths":["internal/worker/store/harness_state.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","absent":["rawDiagnostic"],"stay":"Check the current profile independently of unrelated failures."} -->

#### Scenario: Give the current profile precedence

- **WHEN** a prior unresolved authentication failure is still on record and the selected profile explicitly reports a logout or a different account
- **THEN** the Worker reports the current sign-out or replacement and does not clear a prior rejection merely because a saved login exists. Only a login stored after the rejection and verified as the selected account ends it

[Source](../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.auth-precedence","from":"monitor.checking","to":"monitor.checking","actor":"worker","event":"reconcile-login","outcome":"native-first","expect":{"logoutRecognized":true,"replacementRecognized":true},"source":["code:internal/worker/agent/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor_linux.go","internal/worker/store/harness_state.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"The Hub can now apply the typed login or replacement disposition."} -->

#### Scenario: Explain a retired selection

- **WHEN** authentication was previously required but that session has ended, changed or been suspended on restore
- **THEN** the Hub offers removal or re-selection instead of asking the owner to sign in to a retired session

[Source](../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorRetiredSelectionDoesNotAskForSignIn](../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.retired-selection","from":"monitor.held","to":"monitor.held","actor":"owner","event":"read-status","outcome":"remove-or-reselect","expect":{"signInRequest":false,"selectionRemovable":true},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_monitors_test.go::TestUsageMonitorRetiredSelectionDoesNotAskForSignIn","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"The owner can remove this designation before marking a new session."} -->

### Requirement: Maintain only a nominated harness

Automatic harness maintenance SHALL require a separate current owner opt-in attached to one monitor revision and verified subscription binding. It SHALL have independent scheduling and visible outcomes. A Worker MUST verify any resumed running release before the Hub records a successful handoff.

#### Scenario: Leave ordinary monitoring independent from maintenance

- **WHEN** an owner starts ordinary subscription monitoring or an existing selection is migrated
- **THEN** the selection is retained with automatic maintenance off until the owner deliberately enables it

[Source](../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal](../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-off","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"read-maintenance-choice","outcome":"off-by-default","expect":{"initialAutoUpdate":false,"ordinaryMonitoringPreserved":true},"source":["code:internal/hub/store/usage_maintenance.go","migration:hub/0068_usage_maintenance","op:usage_monitor_set"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/web/page_usage_monitors.go","internal/hub/web/templates/usage.html"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Enable automatic updates on one current selection

- **WHEN** the owner turns on automatic updates for a current monitor with an exact verified subscription and revision
- **THEN** the Hub commits an independent audited preference and changes the selection revision. The setting does not follow a new session or account

[Source](../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal](../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-choice","from":"monitor.marked","to":"maintenance.selected","actor":"owner","event":"set-maintenance","outcome":"enabled","expect":{"autoUpdate":true,"revisionChanged":true,"otherAccountSelected":false},"source":["code:internal/hub/store/usage_maintenance.go","op:usage_monitor_set","web:POST /usage/{action}","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal","via":["test"],"logs":["usage_monitor.updates_on@hub-audit"],"paths":["internal/hub/store/usage_monitor.go","internal/hub/server/usage_monitor.go","internal/ops/usage_monitor.go"],"requires":["enabled","refused"]} -->

#### Scenario: Refuse a stale, foreign or unauditable maintenance choice

- **WHEN** a different owner, stale tab, unmatched binding, or failed audit attempts to change maintenance
- **THEN** the Hub leaves the current selection and preference unchanged

[Source](../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal](../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-choice-refused","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"set-maintenance","outcome":"refused","expect":{"foreignChoiceAccepted":false,"staleChoiceAccepted":false,"unauditedChoiceCommitted":false},"source":["code:internal/hub/store/usage_maintenance.go","op:usage_monitor_set","web:POST /usage/{action}","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/server/usage_monitor.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change.","requires":["enabled","refused"]} -->

#### Scenario: Expose maintenance separately from quota and verify the submitted choice

- **WHEN** the owner reads a monitored session and changes its automatic maintenance control
- **THEN** the page shows running versus available release and the maintenance disposition. Saving sends the current revision, account and binding, and a stale save cannot claim success

[Source](../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorMaintenancePreference](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-view","from":"maintenance.selected","to":"maintenance.selected","actor":"owner","event":"save-maintenance-ui","outcome":"revisioned","expect":{"exactRevisionSent":true,"installedMeansRestartPending":true,"staleSuccessAnnounced":false},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage","web:POST /usage/{action}","op:usage_monitor_set"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageMonitorMaintenancePreference","via":["test","browser"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/hub/web/static/usage.js"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Withdraw maintenance while preserving quota monitoring

- **WHEN** the owner turns off updates while a current maintenance attempt is staged or dispatched
- **THEN** the Hub invalidates that attempt, retains the ordinary quota selection, and a late outcome cannot change the binding

[Source](../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal](../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-withdraw","from":"maintenance.selected","to":"monitor.marked","actor":"owner","event":"withdraw-maintenance","outcome":"off","expect":{"autoUpdate":false,"activeAttempt":false,"lateBindingChanged":false,"quotaStillScheduled":true},"source":["code:internal/hub/store/usage_maintenance.go","op:usage_monitor_set","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal","via":["test"],"logs":["usage_monitor.updates_off@hub-audit"],"paths":["internal/hub/server/usage_maintenance.go","internal/hub/store/usage_monitor.go"]} -->

#### Scenario: Claim and dispatch at most one current maintenance job for the Worker

- **WHEN** an enabled selection is due on its current enrolled Worker
- **THEN** the Hub reserves maintenance separately from quota checks, excludes overlapping input for that selection and admits only one matching dispatch

[Source](../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceSingleDispatchAndInterruptedRecovery](../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-claim","from":"maintenance.selected","to":"maintenance.claimed","actor":"hub","event":"claim-maintenance","outcome":"exclusive","expect":{"matchingDispatchCount":1,"duplicateClaimAccepted":false},"source":["code:internal/hub/store/usage_maintenance.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceSingleDispatchAndInterruptedRecovery","via":["test"],"logs":[],"paths":["internal/hub/server/usage_maintenance.go","internal/hub/store/usage_monitor.go","internal/hub/store/usage_monitor_prompt.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Recheck Worker authority and audit before maintenance dispatch

- **WHEN** a due selection reaches scheduler admission
- **THEN** the Hub requires the same approved Worker and capabilities, the current owner selection and a recorded reservation before releasing its typed request

[Source](../../../internal/hub/server/usage_maintenance.go) · [TestUsageMaintenanceRechecksAndRecordsEvidence](../../../internal/hub/server/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-guard","from":"maintenance.claimed","to":"maintenance.claimed","actor":"hub","event":"admit-maintenance","outcome":"current-only","expect":{"oldWorkerDispatched":false,"wrongOwnerDispatched":false,"unauditedDispatch":false},"source":["code:internal/hub/server/usage_maintenance.go","scheduler:usage_maintenance","feature:usage.maintenance.v1","feature:usage.monitor.v1"],"test":"internal/hub/server/usage_maintenance_test.go::TestUsageMaintenanceRechecksAndRecordsEvidence","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"],"paths":["internal/hub/store/usage_maintenance.go","internal/hub/workers/usage_monitor.go","internal/ops/usage_maintenance.go"],"stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Cancel an in-flight call when maintenance is withdrawn

- **WHEN** the owner removes the permission while the authenticated Worker call is active
- **THEN** the Hub cancels the call and does not commit its late result against the withdrawn selection

[Source](../../../internal/hub/server/usage_maintenance.go) · [TestUsageMaintenanceRechecksAndRecordsEvidence](../../../internal/hub/server/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-cancel","from":"maintenance.claimed","to":"monitor.marked","actor":"hub","event":"withdraw-in-flight","outcome":"cancelled","expect":{"inflightCancelled":true,"oldBindingRestored":false},"source":["code:internal/hub/server/usage_maintenance.go","op:usage_monitor_set","scheduler:usage_maintenance","migration:hub/0068_usage_maintenance"],"test":"internal/hub/server/usage_maintenance_test.go::TestUsageMaintenanceRechecksAndRecordsEvidence","via":["test"],"logs":[],"paths":["internal/hub/store/usage_maintenance.go","internal/hub/workers/usage_monitor.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Hold maintenance after an interrupted dispatch

- **WHEN** the Hub loses a reply after dispatch or restarts with a previously dispatched attempt whose lease has expired
- **THEN** the selected maintenance check becomes uncertain and does not automatically retry the effect

[Source](../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceSingleDispatchAndInterruptedRecovery](../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-uncertain","from":"maintenance.claimed","to":"maintenance.held","actor":"hub","event":"settle-maintenance","outcome":"uncertain","expect":{"state":"uncertain","nextUpdate":0,"automaticReplay":false},"source":["code:internal/hub/store/usage_maintenance.go","migration:hub/0068_usage_maintenance","scheduler:usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceSingleDispatchAndInterruptedRecovery","via":["test"],"logs":[],"paths":["internal/hub/server/usage_maintenance.go","internal/worker/store/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Keep on-disk installation separate from a running restart

- **WHEN** the Worker confirms that a newer release was installed but an eligible running handoff was not verified
- **THEN** the Hub reports installed and retains the old running version and process binding

[Source](../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceVerifiedHandoffOrInstalledOnly](../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-installed","from":"maintenance.claimed","to":"maintenance.selected","actor":"hub","event":"settle-maintenance","outcome":"installed","expect":{"state":"installed","originalBindingPreserved":true,"installedVersionEqualsRunning":false},"source":["code:internal/hub/store/usage_maintenance.go","scheduler:usage_maintenance","op:usage_monitor_set","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceVerifiedHandoffOrInstalledOnly","via":["test"],"logs":[],"paths":["internal/hub/server/usage_maintenance.go","internal/hub/web/page_usage_monitors.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Record a verified safe restart

- **WHEN** the Worker confirms the authorized subscription’s resumed process and reports the same running and available release with its binding
- **THEN** the Hub rechecks the selection and observed session before updating the binding and readback. The ordinary quota monitor continues on the verified handoff

[Source](../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceVerifiedHandoffOrInstalledOnly](../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-handoff","from":"maintenance.claimed","to":"maintenance.selected","actor":"hub","event":"settle-maintenance","outcome":"resumed","expect":{"state":"resumed","bindingReadBack":true,"ordinaryCheckResumes":true,"wrongProcessAdopted":false},"source":["code:internal/hub/store/usage_maintenance.go","scheduler:usage_maintenance","op:usage_monitor_set","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceVerifiedHandoffOrInstalledOnly","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"],"paths":["internal/hub/server/usage_maintenance.go","internal/hub/store/usage_monitor.go","internal/ops/usage_maintenance.go"]} -->

#### Scenario: Require fresh owner review after a held attempt or backup restore

- **WHEN** a backup carrying automatic maintenance is restored
- **THEN** the selection remains inspectable with maintenance off and the restored installation cannot rearm itself

[Source](../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceBackupNeverRearmsInstallation](../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-restore","from":"maintenance.held","to":"monitor.marked","actor":"hub","event":"restore-maintenance","outcome":"disabled","expect":{"autoUpdateAfterRestore":false,"scheduledAfterRestore":false},"source":["code:internal/hub/store/usage_maintenance.go","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceBackupNeverRearmsInstallation","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/store/backup_identity.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Withdraw a held maintenance setting deliberately

- **WHEN** a monitor is still selected after an uncertain effect and the owner explicitly withdraws its update permission
- **THEN** ordinary monitoring can continue while the held installation and restart are left alone

[Source](../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal](../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.maintenance-recover-choice","from":"maintenance.held","to":"monitor.marked","actor":"owner","event":"withdraw-maintenance","outcome":"off","expect":{"autoUpdate":false,"quotaStillScheduled":true},"source":["code:internal/hub/store/usage_maintenance.go","op:usage_monitor_set","migration:hub/0068_usage_maintenance"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/web/page_usage_monitors.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

### Requirement: Treat detached Claude measurements as quota evidence

A current native Claude account measurement SHALL participate in subscription monitoring for the identical account. Missing, rejected and cached replies MUST NOT advance the quota watermark or independently authorize a prompt. Any permitted fallback MUST use the isolated model check and remain subject to its own authorization.

#### Scenario: Read eligible Claude quota without preparing a prompt

- **WHEN** a compatible current Claude profile returns verified detached subscription windows on its account lease
- **THEN** the Hub can use the actual measurement and its provider time without issuing terminal input or changing the console grant

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn](../../../test/e2e/usage_claude_quota_linux_test.go)

<!-- transition {"id":"subscription-monitors.claude-nonconsole-quota","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"record-detached-quota","outcome":"measured","expect":{"freshQuotaAvailable":true,"consoleCaptureDenied":true,"turnsSent":0},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage","feature:usage.claude_quota.v1","feature:usage.monitor.v1"],"test":"test/e2e/usage_claude_quota_linux_test.go::TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn","via":["test","worker","api"],"logs":[],"paths":["internal/hub/server/usage_collection.go","internal/hub/store/usage_collector.go","internal/worker/agent/usage_claude_quota.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Keep an identical detached reply from advancing the monitor watermark

- **WHEN** a later Claude query repeats the same canonical window values from the same account and plan
- **THEN** the Hub preserves the earlier measurement time. The cached reply cannot substitute for a new observation

[Source](../../../internal/hub/store/usage_collector.go) · [TestClaudeQuotaLeaseAndFreshness](../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"subscription-monitors.claude-cached-watermark","from":"monitor.waiting","to":"monitor.waiting","actor":"hub","event":"record-detached-quota","outcome":"cached","expect":{"measurementTimeAdvanced":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeQuotaLeaseAndFreshness","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor_prompt.go","internal/hub/store/usage_claude.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"Only changed verified provider evidence or existing owner actions can release a held prompt."} -->

### Requirement: Distinguish a missing observation from a replaced monitor

The Hub SHALL defer work on an unrecognized harness without removing the current selection. A confirmed replacement that is not the restart of the selected session MUST stop the prior selection. An owner MAY explicitly resume a stopped selection for the same verified account and session. The Hub MUST preserve prompt holds and require a separate opt-in for automatic updates.

#### Scenario: Wait for the same verified process

- **WHEN** a current session temporarily lacks a recognized harness at claim or before input
- **THEN** the Hub withholds work, preserves the original authority and checks the same selection later

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorDefersMissingHarness](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.missing-harness","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"verify-monitor-snapshot","outcome":"deferred","expect":{"promptReserved":false,"retryScheduled":true,"revisionPreserved":true},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorDefersMissingHarness","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor_prompt.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Retire a positive contradiction

- **WHEN** a different account, binding, harness or provider is reported, even alongside missing information
- **THEN** the Hub stops the previous selection and never grants authority to the replacement, unless the report is the restart of the selected session in its own place

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorStillRetiresConfirmedReplacement](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.identity-conflict","from":"monitor.marked","to":"monitor.stopped","actor":"hub","event":"verify-monitor-snapshot","outcome":"retired","expect":{"nextCheck":0,"adoptedReplacement":false},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorStillRetiresConfirmedReplacement","via":["test"],"logs":[],"paths":["internal/hub/store/usage_maintenance.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test."} -->

#### Scenario: Defer maintenance through an observation gap

- **WHEN** an update-enabled selection temporarily loses harness evidence
- **THEN** no maintenance action is sent and the unchanged selection can resume checking once the original binding returns

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMaintenancePreservesOptInWhenHarnessIsMissing](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.defer-maintenance","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"check-monitor-availability","outcome":"maintenance-deferred","expect":{"dispatchedDuringGap":false,"consentPreserved":true},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMaintenancePreservesOptInWhenHarnessIsMissing","via":["test"],"logs":[],"paths":["internal/hub/store/usage_maintenance.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Explicitly resume the verified account on the current process

- **WHEN** the owner confirms the current binding of the same Worker, session, harness, provider and subscription using the current stopped revision
- **THEN** the Hub issues a new selection revision in an audited transaction without transferring maintenance permission or clearing a held prompt

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorResumeFencesSelection](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.resume-saved","from":"hub-usage.usage-visible","to":"monitor.marked","actor":"owner","event":"resume-monitor","outcome":"resumed","expect":{"revisionChanged":true,"autoUpdate":false,"holdPreserved":true,"cooldownPreserved":true},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorResumeFencesSelection","via":["test"],"logs":["usage_monitor.resume@hub-audit"],"paths":["internal/ops/usage_monitor.go","internal/hub/server/usage_monitor.go"]} -->

#### Scenario: Reject a stale or unrelated selection

- **WHEN** a stale browser, different account, unsupported session or unauthorized reader attempts to resume a monitor
- **THEN** the Hub rejects the request without changing the saved selection

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorResumeFencesSelection](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.reject-resume","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"resume-monitor","outcome":"refused","expect":{"updated":false,"revisionPreserved":true},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorResumeFencesSelection","via":["test"],"logs":[],"paths":["internal/ops/usage_monitor.go","internal/hub/server/usage_monitor.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Keep resume private to the signed-in owner

- **WHEN** a scoped key, impersonating operator or unavailable Worker is involved in a resume request
- **THEN** the Hub refuses to open a new selection and does not change the stored revision

[Source](../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorHTTPPrivateOwner](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.resume-private","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"hub","event":"admit-monitor-resume","outcome":"denied","expect":{"staleSelectionReplaced":false,"impersonationAllowed":false},"source":["code:internal/hub/server/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorHTTPPrivateOwner","via":["test"],"logs":[],"paths":["internal/ops/usage_monitor.go","internal/hub/store/usage_monitor.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Offer a single action with observable session status

- **WHEN** the owner compares matching and unverified stopped selections with a prompt-restricted or temporarily unavailable session
- **THEN** the Hub offers one resume action for eligible current evidence, keeps removal available and explains that prompt access and quota reporting are independent

[Source](../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorResumeCurrentSelection](../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.resume-view","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"view-monitor-actions","outcome":"eligible-only","expect":{"extraConfirmation":false,"autoUpdate":false,"wrongAccountOffered":false},"source":["code:internal/hub/web/page_usage_monitors.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/web/page_usage_monitors_test.go::TestUsageMonitorResumeCurrentSelection","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/page_usage.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

### Requirement: Follow the selected session through a restart

The Hub SHALL move a selection with its preferences and holds to the process that replaces the selected one in the same attested place (terminal, harness and account profile) once the same subscription is verified. A selection whose session is gone SHALL wait up to 24 hours and authorize nothing meanwhile. A name alone, another place, another account or a restored backup SHALL move nothing.

#### Scenario: Continue after the harness was started again

- **WHEN** the harness of a selected session ends, reports its end or is started again in the same terminal, by a person, by an update or by the Worker, also right after an upgrade or when a report in between saw only the shell
- **THEN** the selection waits, takes the new process once its account is verified, gets a new revision and an audit entry, and keeps the update, context and private refresh choices

[Source](../../../internal/hub/store/usage_monitor_follow.go) · [TestUsageMonitorFollowsARestartInItsPane](../../../internal/hub/store/usage_monitor_follow_test.go)

<!-- transition {"id":"subscription-monitors.follow-restart","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"verify-monitor-snapshot","outcome":"followed","guard":"the same seat, harness and verified account","expect":{"revisionRotated":true,"preferencesKept":true,"ownerAction":false},"source":["code:internal/hub/store/usage_monitor_follow.go","op:worker_usage","migration:hub/0077_usage_monitor_follow"],"test":"internal/hub/store/usage_monitor_follow_test.go::TestUsageMonitorFollowsARestartInItsPane","via":["test"],"logs":["usage_monitor.follow@hub-audit"],"paths":["internal/hub/store/usage_monitor.go","internal/hub/server/usage_monitor.go","internal/worker/agent/usage_monitor_linux.go","internal/ops/usage.go"],"stay":"Checks and updates continue with the new process."} -->

#### Scenario: Move nothing to another place or account

- **WHEN** the new process has another terminal, harness, account profile, account or access type, or the selection was restored from a backup or withdrawn
- **THEN** the selection does not move and the owner sees why

[Source](../../../internal/hub/store/usage_monitor_follow.go) · [TestUsageMonitorDoesNotFollowAnotherPlaceOrAccount](../../../internal/hub/store/usage_monitor_follow_test.go)

<!-- transition {"id":"subscription-monitors.follow-refused","from":"monitor.marked","to":"monitor.stopped","actor":"hub","event":"verify-monitor-snapshot","outcome":"not-followed","guard":"another seat, harness, account or access type","expect":{"adoptedReplacement":false},"source":["code:internal/hub/store/usage_monitor_follow.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_follow_test.go::TestUsageMonitorDoesNotFollowAnotherPlaceOrAccount","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"Verified by reading the saved state in the named test."} -->

#### Scenario: Continue after the host restarted

- **WHEN** the terminals of a host were created again and exactly one of them holds the conversation last reported in the place of the selected process, by it or by the one that replaced it, under the same name and account
- **THEN** the selection moves to it; a session that only has the name, or a conversation left before, does not get it. A process that was followed without naming its conversation has none

[Source](../../../internal/hub/store/usage_monitor_follow.go) · [TestUsageMonitorFollowsItsConversationAfterAHostRestart](../../../internal/hub/store/usage_monitor_follow_test.go)

<!-- transition {"id":"subscription-monitors.follow-conversation","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"verify-monitor-snapshot","outcome":"followed-conversation","guard":"one live session with the same process-proven conversation","expect":{"nameAloneFollowed":false,"waitHours":24},"source":["code:internal/hub/store/usage_monitor_follow.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_follow_test.go::TestUsageMonitorFollowsItsConversationAfterAHostRestart","via":["test"],"logs":["usage_monitor.follow@hub-audit"],"paths":["internal/hub/store/usage_monitor.go"],"stay":"Checks and updates continue with the new process."} -->

#### Scenario: Show that a selection waits for its session

- **WHEN** the owner looks at a selection whose session is closed or was started again
- **THEN** its row says what it waits for and when the limits were last read, and asks for no action

[Source](../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorResumeCurrentSelection](../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.follow-shown","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"compare-monitors","outcome":"waiting-shown","expect":{"ownerAction":false,"lastReadingVisible":true},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage"],"test":"internal/hub/web/page_usage_monitors_test.go::TestUsageMonitorResumeCurrentSelection","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html"],"noLog":"Verified by reading the rendered row in the named test.","stay":"The selection stays saved."} -->

### Requirement: Confirm a recovered selection without sharing its terminal

The Hub SHALL suspend operations during temporary loss of a session or its process proof. The owner MAY activate a verified current selection using its exact revision. An owner MAY authorize a fixed private Claude refresh independently of automatic maintenance. No upgrade or observation alone SHALL create that authority. A different identified account or an unrelated session MUST NOT inherit a selection.

#### Scenario: Defer a monitor during a brief omission

- **WHEN** a complete scan omits a session with a verified start time but no explicit stop
- **THEN** the Hub blocks input and maintenance for up to two monitor intervals while awaiting the identical incarnation, which counts as live again whatever the age of its metrics. A sustained absence or confirmed end retires a selection without an attested seat; one with a seat waits as described for a restart

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorInferredSessionAbsence](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.absent-session-grace","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"defer-unseen-session","outcome":"await-return","expect":{"graceSeconds":600,"effectWhileMissing":false},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorInferredSessionAbsence","via":["test"],"logs":[],"paths":["internal/hub/store/usage.go","internal/hub/store/usage_maintenance.go","internal/hub/store/usage_monitor_prompt.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Preserve an active choice during a process lookup gap

- **WHEN** a known harness temporarily loses its process proof
- **THEN** neither updates nor refresh can run. The Hub preserves the selection and waits for current evidence

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorWaitsForCurrentBinding](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.wait-process-proof","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"inspect-monitor-binding","outcome":"waiting","expect":{"status":"unavailable","newBindingAssumed":false},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorWaitsForCurrentBinding","via":["test"],"logs":[],"paths":["internal/hub/store/usage_maintenance.go","internal/hub/store/usage_monitor_prompt.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Allow explicit confirmation after process recovery

- **WHEN** the owner confirms a current process on a previously unbound selection of the same verified subscription
- **THEN** the Hub rechecks the account and session, rotates the revision and keeps automatic maintenance off

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorResumeFirstBinding](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.first-binding","from":"hub-usage.usage-visible","to":"monitor.marked","actor":"owner","event":"confirm-first-process","outcome":"bound","expect":{"autoUpdate":false,"revisionChanged":true},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorResumeFirstBinding","via":["test"],"logs":["usage_monitor.resume@hub-audit"],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/server/usage_monitor.go"]} -->

#### Scenario: Distinguish a returned original from a reused name

- **WHEN** an older Hub retired a selection after a session disappeared and the current process is verified again
- **THEN** an owner can review the surviving process with its original subscription and start evidence. A different process on a formerly ended session or a stale submission cannot reactivate it

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorResumeFencesSelection](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.returned-process","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"confirm-returned-process","outcome":"original-required","expect":{"oldRevisionReplay":false,"changedIncarnationAccepted":false},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorResumeFencesSelection","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/server/usage_monitor.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Choose the first verified account on an anonymous monitor

- **WHEN** an owner selects the current subscription shown beside an earlier stopped session that never proved an account
- **THEN** the Hub requires the displayed current identity, recent Worker scan, matching session and revision. It preserves any uncertain prompt hold and rejects a different account or replay

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorSelectFirstVerifiedAccount](../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.first-subscription","from":"hub-usage.usage-visible","to":"monitor.marked","actor":"owner","event":"confirm-first-subscription","outcome":"selected","expect":{"verifiedLabelRequired":true,"otherAccountAccepted":false,"autoUpdate":false},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorSelectFirstVerifiedAccount","via":["test"],"logs":["usage_monitor.resume@hub-audit"],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/web/templates/usage.html","internal/hub/server/usage_monitor.go"]} -->

#### Scenario: Upgrade older selections without private paid input

- **WHEN** a saved selection with an existing update preference is migrated
- **THEN** its selection and update preference persist. Private prompt permission starts off

[Source](../../../internal/hub/store/migrations/0069_usage_private_prompt.sql) · [TestUsageMonitorPrivatePromptMigration](../../../internal/hub/store/usage_monitor_private_test.go)

<!-- transition {"id":"subscription-monitors.legacy-private-default","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"upgrade-monitor-permissions","outcome":"no-new-grant","expect":{"privatePrompt":false,"updatePreferencePreserved":true},"source":["code:internal/hub/store/migrations/0069_usage_private_prompt.sql","migration:hub/0069_usage_private_prompt"],"test":"internal/hub/store/usage_monitor_private_test.go::TestUsageMonitorPrivatePromptMigration","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Scope private refresh to the chosen Claude monitor

- **WHEN** an owner reviews the fixed refresh behavior and chooses an eligible Claude subscription on a compatible Worker
- **THEN** a new or reviewed selection records only the private refresh scope on that session. An anonymous profile, passive endpoint or different login cannot receive it

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorPrivatePromptSelection](../../../internal/hub/store/usage_monitor_private_test.go)

<!-- transition {"id":"subscription-monitors.private-selection","from":"hub-usage.usage-visible","to":"monitor.marked","actor":"owner","event":"select-private-refresh","outcome":"bound-approval","expect":{"privatePrompt":true,"automaticUpdateGranted":false},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}","feature:usage.monitor.private.v1","feature:usage.monitor.v1","migration:hub/0069_usage_private_prompt"],"test":"internal/hub/store/usage_monitor_private_test.go::TestUsageMonitorPrivatePromptSelection","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/page_usage_monitors.go","internal/hub/server/usage_monitor.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test."} -->

#### Scenario: Keep the update preference while allowing a private refresh

- **WHEN** the owner chooses Allow Haiku on a verified active read-only Claude monitor with a current revision and no in-flight work
- **THEN** the Hub preserves the independent update setting, check history, prompt holds and cooldowns. Only the confirmed selection receives the new permission and revision

[Source](../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorAllowPrivateRefreshOnActiveSelection](../../../internal/hub/store/usage_monitor_private_test.go)

<!-- transition {"id":"subscription-monitors.extend-legacy-selection","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"allow-existing-refresh","outcome":"allowed","expect":{"revisionChanged":true,"maintenanceChanged":false,"holdReleased":false},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}","feature:usage.monitor.private.v1","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_private_test.go::TestUsageMonitorAllowPrivateRefreshOnActiveSelection","via":["test"],"logs":["usage_monitor.resume@hub-audit"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/page_usage_monitors.go","internal/hub/server/usage_monitor.go"],"stay":"Retain the current context for a later verified request."} -->

#### Scenario: Remove private prompt authority on retirement

- **WHEN** the monitor is retired or restored from backup
- **THEN** its previous private refresh permission expires. An ordinary update preference cannot re-enable it

[Source](../../../internal/hub/store/migrations/0069_usage_private_prompt.sql) · [TestUsageMonitorPrivatePromptLifecycle](../../../internal/hub/store/usage_monitor_private_test.go)

<!-- transition {"id":"subscription-monitors.withdraw-private-selection","from":"monitor.marked","to":"hub-usage.usage-visible","actor":"hub","event":"withdraw-private-refresh","outcome":"permission-revoked","expect":{"privatePrompt":false},"source":["code:internal/hub/store/migrations/0069_usage_private_prompt.sql","migration:hub/0069_usage_private_prompt"],"test":"internal/hub/store/usage_monitor_private_test.go::TestUsageMonitorPrivatePromptLifecycle","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/store/usage_maintenance.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test."} -->

#### Scenario: Show the next valid owner action in the session row

- **WHEN** the owner compares active, missing, verified, unverified and stopped selections
- **THEN** the row offers Resume managing, Manage this account or the separate update control as appropriate. The native login is visible. A retired selection that cannot be recovered shows the reason

[Source](../../../internal/hub/web/page_usage_monitors.go) · [TestMonitorPrivateActionsAndRecovery](../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.monitor-actions","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"review-session-actions","outcome":"current-authority","expect":{"crossAccountResume":false,"activeUpdateVisible":true},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage"],"test":"internal/hub/web/page_usage_monitors_test.go::TestMonitorPrivateActionsAndRecovery","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Recover the original monitor when its session falls on another results page

- **WHEN** a private monitor view would omit the live session because the candidate list has more than one page
- **THEN** the Hub resolves up to four owned live session records from its store. A focused review takes priority. A different incarnation with an identical name cannot supply the process or grant

[Source](../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorPaginatedSavedSelections](../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.monitor-session-pagination","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"review-paginated-selection","outcome":"exact-identity","expect":{"maximumLookups":4,"unpaginatedLookups":0,"substitutionAccepted":false},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_monitors_test.go::TestUsageMonitorPaginatedSavedSelections","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Explain the Codex restart boundary before opt-in

- **WHEN** the owner compares an active Codex selection with its harness update setting off
- **THEN** Details explains that only a dedicated reader restarts automatically. An installed update cannot claim that a conversation restarted

[Source](../../../internal/hub/web/templates/usage.html) · [TestMonitorShowsCodexRestartBoundaryBeforeOptIn](../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.codex-restart-disclosure","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"inspect-codex-updates","outcome":"handoff-disclosed","expect":{"ordinaryConversationRestarted":false,"privateClaudePromptOffered":false},"source":["code:internal/hub/web/templates/usage.html","web:GET /usage"],"test":"internal/hub/web/page_usage_monitors_test.go::TestMonitorShowsCodexRestartBoundaryBeforeOptIn","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/web/static/usage.css"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Keep monitor and maintenance choices distinct

- **WHEN** the owner extends an older read-only subscription selection with Allow Haiku
- **THEN** the form submits only the reviewed identity and prompt permission. The saved update setting does not change

[Source](../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorAllowRefreshPreservesUpdates](../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.review-read-only","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"allow-private-form","outcome":"independent-choice","expect":{"updateFieldSent":false,"privatePrompt":true},"source":["code:internal/hub/web/page_usage_monitors.go","web:POST /usage/{action}"],"test":"internal/hub/web/page_usage_monitors_test.go::TestUsageMonitorAllowRefreshPreservesUpdates","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

### Requirement: Compare saved settings and actual monitor outcomes

The Hub SHALL present the owner’s session choices in one list with a direct management action and a separate automatic update choice. It MUST distinguish a saved preference from the result. Routine activity belongs in Details. A new private paid permission MUST require a separate explicit choice.

#### Scenario: Compare four saved monitors

- **WHEN** the owner sees three paused verified sessions and one active monitor with a blocked update
- **THEN** the Hub distinguishes managed and paused rows, offers one resume action for eligible selections and keeps an update failure visible. Secondary group actions remain available

[Source](../../../internal/hub/web/usage_monitor_status.go) · [TestMonitorDashboardDistinguishesIntentAndOutcome](../../../internal/hub/web/usage_monitor_status_test.go)

<!-- transition {"id":"subscription-monitors.monitor-rows","actor":"owner","event":"compare-monitor-jobs","outcome":"comparable","expect":{"active":1,"paused":3,"updateControls":4},"source":["code:internal/hub/web/usage_monitor_status.go","web:GET /usage","op:usage_list"],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"test":"internal/hub/web/usage_monitor_status_test.go::TestMonitorDashboardDistinguishesIntentAndOutcome","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["comparable","explained"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Explain incomplete updates

- **WHEN** an opted-in harness reports an incompatible layout, policy or launch configuration
- **THEN** the row gives the issue separately from the checkbox. Details describes the supported next action and the result of the last attempt

[Source](../../../internal/hub/web/usage_monitor_status.go) · [TestMonitorMaintenanceExplainsBlockedPreferences](../../../internal/hub/web/usage_monitor_status_test.go)

<!-- transition {"id":"subscription-monitors.monitor-reasons","actor":"owner","event":"compare-monitor-jobs","outcome":"explained","expect":{"rawCommand":false,"actionableHelp":true},"source":["code:internal/hub/web/usage_monitor_status.go","web:GET /usage","op:usage_list"],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"test":"internal/hub/web/usage_monitor_status_test.go::TestMonitorMaintenanceExplainsBlockedPreferences","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["comparable","explained"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

### Requirement: Apply explicit settings to several saved sessions

A signed-in owner SHALL be able to resume verified saved sessions with or without automatic updates and enable updates on current active sessions. A selection MUST carry the displayed Worker, session, subscription, binding and saved revision. The Hub SHALL validate the request before dispatch, commit each selection independently and report partial results. A bulk action MUST NOT grant new private refresh permission.

#### Scenario: Bind an action to the displayed process

- **WHEN** a saved row can resume on the same verified subscription
- **THEN** the submitted tuple names the displayed live binding. Anonymous first-account choices stay individual

[Source](../../../internal/hub/web/usage_monitor_group.go) · [TestUsageSavedMonitorTargetUsesExactBinding](../../../internal/hub/web/usage_monitor_group_test.go)

<!-- transition {"id":"subscription-monitors.group-selection","actor":"owner","event":"apply-saved-selection","outcome":"verified","expect":{"reviewed":true},"source":["code:internal/hub/web/usage_monitor_group.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/ops/usage_monitor.go"],"test":"internal/hub/web/usage_monitor_group_test.go::TestUsageSavedMonitorTargetUsesExactBinding","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["verified","invalid","bounded","partial","scoped"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Validate the request before any change

- **WHEN** a list mixes incompatible actions, duplicates a target or crosses the selected Worker filter
- **THEN** the complete submission is rejected before any row changes

[Source](../../../internal/hub/web/usage_monitor_group.go) · [TestUsageSavedMonitorApplyRejectsMixedOrMalformedSelections](../../../internal/hub/web/usage_monitor_group_test.go)

<!-- transition {"id":"subscription-monitors.group-input","actor":"owner","event":"apply-saved-selection","outcome":"invalid","expect":{"changes":0},"source":["code:internal/hub/web/usage_monitor_group.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/ops/usage_monitor.go"],"test":"internal/hub/web/usage_monitor_group_test.go::TestUsageSavedMonitorApplyRejectsMixedOrMalformedSelections","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["verified","invalid","bounded","partial","scoped"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Limit a group operation

- **WHEN** the owner submits 50 or more selections
- **THEN** the Hub accepts the 50-row boundary and refuses a longer list

[Source](../../../internal/hub/web/usage_monitor_group.go) · [TestUsageSavedMonitorApplyFiftyTargetLimit](../../../internal/hub/web/usage_monitor_group_test.go)

<!-- transition {"id":"subscription-monitors.group-bound","actor":"owner","event":"apply-saved-selection","outcome":"bounded","expect":{"limit":50},"source":["code:internal/hub/web/usage_monitor_group.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/ops/usage_monitor.go"],"test":"internal/hub/web/usage_monitor_group_test.go::TestUsageSavedMonitorApplyFiftyTargetLimit","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["verified","invalid","bounded","partial","scoped"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Report mixed outcomes

- **WHEN** some valid saved rows change while others return a conflict or denial
- **THEN** only confirmed changes count. A scoped reload preserves the visible conflict notice without exposing private error details

[Source](../../../internal/hub/web/usage_monitor_group.go) · [TestUsageSavedMonitorApplyReportsPartialResults](../../../internal/hub/web/usage_monitor_group_test.go)

<!-- transition {"id":"subscription-monitors.group-result","actor":"owner","event":"apply-saved-selection","outcome":"partial","expect":{"confirmed":2,"submitted":5,"privatePromptGranted":false},"source":["code:internal/hub/web/usage_monitor_group.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/ops/usage_monitor.go"],"test":"internal/hub/web/usage_monitor_group_test.go::TestUsageSavedMonitorApplyReportsPartialResults","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["verified","invalid","bounded","partial","scoped"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Preserve the acting viewer and filter

- **WHEN** a native form is submitted or an acting administrator tries to manage saved rows
- **THEN** the ordinary form returns to its Worker and an acting session cannot submit monitoring changes

[Source](../../../internal/hub/web/usage_monitor_group.go) · [TestUsageSavedMonitorApplyNativeRedirectAndDeniedScope](../../../internal/hub/web/usage_monitor_group_test.go)

<!-- transition {"id":"subscription-monitors.group-viewer","actor":"owner","event":"apply-saved-selection","outcome":"scoped","expect":{"actAs":false,"keepsFilter":true},"source":["code:internal/hub/web/usage_monitor_group.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/ops/usage_monitor.go"],"test":"internal/hub/web/usage_monitor_group_test.go::TestUsageSavedMonitorApplyNativeRedirectAndDeniedScope","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["verified","invalid","bounded","partial","scoped"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Resume and enable updates together

- **WHEN** the owner selects a current verified row with updates
- **THEN** the Hub applies that choice in one audited transaction and preserves refresh holds, cooldowns and neighboring selections

[Source](../../../internal/hub/store/usage_monitor_saved.go) · [TestSetSavedUsageMonitorResumeAndUpdate](../../../internal/hub/store/usage_monitor_saved_test.go)

<!-- transition {"id":"subscription-monitors.saved-atomic","actor":"owner","event":"commit-saved-monitor","outcome":"changed","expect":{"privateEscalation":false,"atomic":true},"source":["code:internal/hub/store/usage_monitor_saved.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/store/usage_maintenance.go","internal/hub/store/usage_monitor.go","internal/ops/usage_monitor.go"],"test":"internal/hub/store/usage_monitor_saved_test.go::TestSetSavedUsageMonitorResumeAndUpdate","via":["test"],"logs":["usage_monitor.resume_and_update@hub-audit"],"requires":["changed","refused","routed","closed"],"from":"monitor.marked","to":"monitor.marked","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Refuse an unseen replacement

- **WHEN** the displayed identity or revision has changed, the Worker is no longer authorized, or the row was withdrawn
- **THEN** neither setting can be inherited or recreated from the submitted tuple

[Source](../../../internal/hub/store/usage_monitor_saved.go) · [TestSetSavedUsageMonitorFencesTargetsAndPermissions](../../../internal/hub/store/usage_monitor_saved_test.go)

<!-- transition {"id":"subscription-monitors.saved-conflict","actor":"owner","event":"commit-saved-monitor","outcome":"refused","expect":{"inherited":false},"source":["code:internal/hub/store/usage_monitor_saved.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/store/usage_maintenance.go","internal/hub/store/usage_monitor.go","internal/ops/usage_monitor.go"],"test":"internal/hub/store/usage_monitor_saved_test.go::TestSetSavedUsageMonitorFencesTargetsAndPermissions","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["changed","refused","routed","closed"],"from":"monitor.marked","to":"monitor.marked","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Authorize and wake the correct job

- **WHEN** the selection is submitted to the Hub operation
- **THEN** the operation accepts only a current browser owner and compatible online Worker. The Hub audits the choice in the same transaction and wakes the applicable schedulers

[Source](../../../internal/hub/store/usage_monitor_saved.go) · [TestUsageMonitorHTTPSavedActions](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.saved-auth","actor":"owner","event":"commit-saved-monitor","outcome":"routed","expect":{"browserOwner":true,"activeWorker":true},"source":["code:internal/hub/store/usage_monitor_saved.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/store/usage_maintenance.go","internal/hub/store/usage_monitor.go","internal/ops/usage_monitor.go"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorHTTPSavedActions","via":["test"],"logs":["usage_monitor.resume_and_update@hub-audit"],"requires":["changed","refused","routed","closed"],"from":"monitor.marked","to":"monitor.marked","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Validate single-row intent

- **WHEN** a saved action is combined with an ambiguous or additional permission
- **THEN** the typed validator refuses intent beyond resuming or enabling updates on that selected row

[Source](../../../internal/hub/store/usage_monitor_saved.go) · [TestSavedUsageMonitorStrictChoices](../../../internal/ops/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.saved-vocabulary","actor":"owner","event":"commit-saved-monitor","outcome":"closed","expect":{"allowPrivatePrompt":false},"source":["code:internal/hub/store/usage_monitor_saved.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/store/usage_maintenance.go","internal/hub/store/usage_monitor.go","internal/ops/usage_monitor.go"],"test":"internal/ops/usage_monitor_test.go::TestSavedUsageMonitorStrictChoices","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["changed","refused","routed","closed"],"from":"monitor.marked","to":"monitor.marked","stay":"Allow only the next action under the current selection and authority."} -->

### Requirement: Wait for a proven restart without inheriting a different process

The Hub MUST pause both jobs during an acknowledged restart until the expected successor is visible. A late observation of the exact preceding process SHALL be tolerated for a maximum of five minutes. A different account, unrelated process, actual stop, expiry or withdrawal MUST NOT acquire the pending authority.

#### Scenario: Await the verified successor

- **WHEN** the Worker has verified the new process but the Hub still has the preceding inventory
- **THEN** the Hub holds dispatch until the exact successor arrives, then preserves the original nomination and its independent permissions

[Source](../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceWaitsForVerifiedHandoffInventory](../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.restart-confirm","actor":"hub","event":"reconcile-restart","outcome":"confirmed","expect":{"graceSeconds":300,"verifiedReplacement":true},"source":["code:internal/hub/store/usage_maintenance.go","migration:hub/0070_usage_monitor_handoff","scheduler:usage_maintenance"],"paths":["internal/hub/store/usage_monitor.go","internal/hub/store/migrations/0070_usage_monitor_handoff.sql","internal/hub/web/page_usage_monitors.go"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceWaitsForVerifiedHandoffInventory","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["confirmed","retired"],"from":"maintenance.selected","to":"maintenance.selected","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Retire incompatible or expired handoffs

- **WHEN** the prior binding persists to the deadline, another process or account appears, the successor is gone again, or the selection is withdrawn or restored
- **THEN** no unexpected process can obtain the prior permissions, and a selection whose successor is gone waits like any other whose session ended. Disabling maintenance alone cannot authorize a second update

[Source](../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceWaitsForVerifiedHandoffInventory](../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.restart-fence","actor":"hub","event":"reconcile-restart","outcome":"retired","expect":{"unverifiedAdoption":false},"source":["code:internal/hub/store/usage_maintenance.go","migration:hub/0070_usage_monitor_handoff","scheduler:usage_maintenance"],"paths":["internal/hub/store/usage_monitor.go","internal/hub/store/migrations/0070_usage_monitor_handoff.sql","internal/hub/web/page_usage_monitors.go"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceWaitsForVerifiedHandoffInventory","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["confirmed","retired"],"from":"maintenance.selected","to":"maintenance.selected","stay":"Allow only the next action under the current selection and authority."} -->

### Requirement: Keep the quota collector independent of model delivery

The Hub SHALL handle native no-turn success, a skipped model and possible delivery separately. An eligible measurement request MUST use the existing collector, lease and provider schedule. It MUST NOT invent usage from a model receipt.

#### Scenario: Reconcile an eligible native account

- **WHEN** a verified native no-turn response or successful isolated turn can be followed by a regular read
- **THEN** the Hub requests the current eligible collector without moving a passive source or shortening a lease or provider cooldown

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestMonitorRechecksOnlyAnEligibleNativeCollector](../../../internal/hub/store/usage_monitor_model_test.go)

<!-- transition {"id":"subscription-monitors.native-recheck","actor":"hub","event":"settle-isolated-check","outcome":"eligible","expect":{"inferredReading":false,"providerCooldown":true},"source":["code:internal/hub/store/usage_monitor_prompt.go","feature:usage.monitor.model.v1","op:send_text"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/store/usage_monitor_model_test.go::TestMonitorRechecksOnlyAnEligibleNativeCollector","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["eligible","classified"],"from":"monitor.waiting","to":"monitor.waiting","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Distinguish a refused turn from uncertain delivery

- **WHEN** an isolated operation reports no send, a possible send or a positive receipt
- **THEN** the scheduler accepts only known reason codes, retains uncertain holds and does not infer a balance from a reply

[Source](../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorDeliveryEvidence](../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.model-receipt","actor":"hub","event":"settle-isolated-check","outcome":"classified","expect":{"unconfirmedHeld":true},"source":["code:internal/hub/store/usage_monitor_prompt.go","feature:usage.monitor.model.v1","op:send_text"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorDeliveryEvidence","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["eligible","classified"],"from":"monitor.waiting","to":"monitor.waiting","stay":"Allow only the next action under the current selection and authority."} -->

### Requirement: Recheck a previously unsupported installation on reconnect

The Hub SHALL give an already selected, update-enabled session an earlier opportunity after a capable Worker reconnects and supplies a complete report. No reconnect can change owner settings, override a hold or replay an interrupted installation.

#### Scenario: Reconsider blocked installation

- **WHEN** a capable Worker returns after an earlier installation or host-layout refusal
- **THEN** the next check can run after a bounded five-minute minimum interval. The normal owner, binding and maintenance lease checks still apply. Current, deliberately managed, stopped and uncertain sessions keep their own schedules

[Source](../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceRechecksBlockedInstallAfterReconnect](../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.reconsider-blocked-installation","actor":"hub","event":"reconsider-blocked-installation","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"retryFloorSeconds":300},"source":["code:internal/hub/store/usage_maintenance.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/hub/server/usage_collection.go"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceRechecksBlockedInstallAfterReconnect","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"maintenance.selected","to":"maintenance.selected"} -->

### Requirement: Keep the context of a managed conversation small

The Hub SHALL keep a default-on preference to clear the conversation of a managed Claude Code session, switchable in Details without changing another permission. It SHALL schedule at most one clear per selection every 12 hours, independently of other monitor work, and send it only to the owner's capable Linux Worker after an audited reservation. An unconfirmed outcome MUST NOT be repeated before the next interval.

#### Scenario: Keep a managed conversation small by default

- **WHEN** the owner manages a session or an earlier selection is upgraded
- **THEN** the selection keeps its context small with the first clear due one interval later, and Details shows the setting with one passive line that says how to switch it off

[Source](../../../internal/hub/store/usage_context_clear.go) · [TestUsageContextClearPreferenceDefaultAndOwnerChoice](../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-default","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"read-context-choice","outcome":"on-by-default","expect":{"keepSmall":true,"intervalSeconds":43200,"passiveLines":1,"confirmationSteps":0},"source":["code:internal/hub/store/usage_context_clear.go","op:usage_monitor_set","migration:hub/0072_usage_context_clear","web:GET /usage"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearPreferenceDefaultAndOwnerChoice","via":["test","browser"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/web/usage_monitor_context.go","internal/hub/web/templates/usage.html","internal/ops/usage_context_clear.go"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"The owner can switch the preference off in Details."} -->

#### Scenario: Change the preference of the displayed selection

- **WHEN** the owner switches Keep context small on or off with the current revision, also while the Worker is offline
- **THEN** the Hub audits and saves only that preference, keeps the revision, update and private refresh settings, ends an attempt that was not yet sent and starts a new interval when switched on. A clear already sent to the Worker cannot be recalled: switching off or stopping reports it as unresolved and its outcome is recorded when known

[Source](../../../internal/hub/store/usage_context_clear.go) · [TestUsageContextClearPreferenceDefaultAndOwnerChoice](../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-choice","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"set-context-choice","outcome":"saved","expect":{"revisionChanged":false,"otherPermissionChanged":false,"inFlightEnded":true},"source":["code:internal/hub/store/usage_context_clear.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearPreferenceDefaultAndOwnerChoice","via":["test"],"logs":["usage_monitor.context_on@hub-audit","usage_monitor.context_off@hub-audit"],"paths":["internal/hub/store/usage_monitor.go","internal/hub/server/usage_monitor.go","internal/hub/web/page_usage_monitors.go","internal/hub/web/page_usage.go","internal/ops/usage_monitor.go"],"requires":["saved","refused"],"stay":"The scheduler uses the saved preference for the next due attempt."} -->

#### Scenario: Refuse a stale, foreign or unauditable preference change

- **WHEN** another owner, a stale tab or a failed audit tries to change the preference
- **THEN** the Hub leaves the selection and its preference unchanged

[Source](../../../internal/hub/store/usage_context_clear.go) · [TestUsageContextClearPreferenceDefaultAndOwnerChoice](../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-choice-refused","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"set-context-choice","outcome":"refused","expect":{"foreignChoiceAccepted":false,"staleChoiceAccepted":false,"unauditedChoiceCommitted":false},"source":["code:internal/hub/store/usage_context_clear.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearPreferenceDefaultAndOwnerChoice","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/web/page_usage_monitors.go"],"requires":["saved","refused"],"noLog":"A refused change commits no audit record. The named test reads the unchanged selection.","stay":"The owner can reload the page and choose again."} -->

#### Scenario: Claim a due clear without overlapping other work

- **WHEN** the selection's clear falls due
- **THEN** the scheduler claims one attempt only after the interval, only for a Claude selection with the same identity and binding, and never while a quota check, harness update, restart handoff or another clear of the Worker is open. An edit of another preference keeps the attempt and its verified result

[Source](../../../internal/hub/store/usage_context_clear.go) · [TestUsageContextClearExclusionAndRetirement](../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-claim","from":"monitor.marked","to":"context.claimed","actor":"hub","event":"claim-context-clear","outcome":"claimed","expect":{"claimedBeforeInterval":false,"overlappingClaims":0,"codexClaimed":false},"source":["code:internal/hub/store/usage_context_clear.go","scheduler:usage_context_clear","migration:hub/0072_usage_context_clear"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearExclusionAndRetirement","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/store/usage_maintenance.go","internal/hub/server/usage_context_clear.go"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged."} -->

#### Scenario: Restore the time of a clear after a selection was taken up again

- **WHEN** an active Claude selection that keeps its context small has no time for its next clear, because it was retired over an unconfirmed restart and taken up again
- **THEN** the Hub makes the clear due now, though never sooner than one interval after the last clear, confirmed or not

[Source](../../../internal/hub/store/usage_context_clear.go) · [TestUsageContextClearRestoresALostDueTime](../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-due-restored","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"restore-context-due","outcome":"due","expect":{"lostDueTimeRestored":true,"dueBeforeInterval":false},"source":["code:internal/hub/store/usage_context_clear.go","scheduler:usage_context_clear"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearRestoresALostDueTime","via":["test"],"logs":[],"paths":["internal/hub/store/usage_maintenance.go"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"The selection stays managed; only the missing time of its next clear is set, and the scheduler claims it when due."} -->

#### Scenario: Send nothing to a Worker without the capability

- **WHEN** the claimed selection's Worker is offline, belongs to another owner or does not announce the clear capability
- **THEN** the Hub records the reason without a call or reservation audit and tries again later

[Source](../../../internal/hub/server/usage_context_clear.go) · [TestUsageContextClearSchedulesAndRecordsOutcome](../../../internal/hub/server/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-worker-update","from":"context.claimed","to":"monitor.marked","actor":"hub","event":"settle-context-clear","outcome":"not-sent","expect":{"calls":0,"status":"worker_update","retrySeconds":3600},"source":["code:internal/hub/server/usage_context_clear.go","scheduler:usage_context_clear","feature:usage.context_clear.v1","feature:usage.monitor.v1"],"test":"internal/hub/server/usage_context_clear_test.go::TestUsageContextClearSchedulesAndRecordsOutcome","via":["test"],"logs":[],"paths":["internal/hub/workers/usage_monitor.go","internal/hub/store/usage_context_clear.go"],"requires":["not-sent","recorded","uncertain","refused-before-input"],"noLog":"No reservation is audited for a Worker that cannot receive the request."} -->

#### Scenario: Record the Worker outcome after an audited reservation

- **WHEN** a capable Worker of the same owner answers the scheduled clear
- **THEN** the Hub audits the reservation before sending and the closed outcome afterwards, records a verified clear with its time and sets the next attempt from the outcome

[Source](../../../internal/hub/server/usage_context_clear.go) · [TestUsageContextClearSchedulesAndRecordsOutcome](../../../internal/hub/server/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-recorded","from":"context.claimed","to":"monitor.marked","actor":"hub","event":"settle-context-clear","outcome":"recorded","expect":{"auditBeforeSend":true,"lastClearRecorded":true,"nextAfterClearSeconds":43200,"nextAfterBusySeconds":600},"source":["code:internal/hub/server/usage_context_clear.go","scheduler:usage_context_clear","feature:usage.context_clear.v1"],"test":"internal/hub/server/usage_context_clear_test.go::TestUsageContextClearSchedulesAndRecordsOutcome","via":["test"],"logs":["usage_monitor.context_clear@hub-audit"],"paths":["internal/hub/store/usage_context_clear.go","internal/hub/workers/usage_monitor.go","internal/ops/usage_context_clear.go"],"requires":["not-sent","recorded","uncertain","refused-before-input"]} -->

#### Scenario: Do not repeat an unconfirmed clear early

- **WHEN** the reply is lost, malformed, a withdrawal of access interrupts the running request or the lease expires after the request may have been written
- **THEN** the selection shows the clear as uncertain and the next one is due a full interval later, also when an update waits for a used conversation

[Source](../../../internal/hub/store/usage_context_clear.go) · [TestUsageContextClearHoldsAnUnansweredDispatch](../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-uncertain","from":"context.claimed","to":"context.held","actor":"hub","event":"settle-context-clear","outcome":"uncertain","expect":{"status":"uncertain","intervalSeconds":43200,"earlyRetry":false},"source":["code:internal/hub/store/usage_context_clear.go","scheduler:usage_context_clear"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearHoldsAnUnansweredDispatch","via":["test"],"logs":["usage_monitor.context_clear@hub-audit"],"paths":["internal/hub/server/usage_context_clear.go"],"requires":["not-sent","recorded","uncertain","refused-before-input"]} -->

#### Scenario: Record a refusal that proves nothing was typed

- **WHEN** the Worker answers the sent request with a refusal issued before the clear could run, such as a preview-only Worker, an unshared session or no free operation slot
- **THEN** the Hub records the typed no-input outcome and tries again later without waiting for the full interval

[Source](../../../internal/hub/server/usage_context_clear.go) · [TestUsageContextClearSchedulesAndRecordsOutcome](../../../internal/hub/server/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-refused-before-input","from":"context.claimed","to":"monitor.marked","actor":"hub","event":"settle-context-clear","outcome":"refused-before-input","expect":{"status":"not_shared","held":false,"retrySeconds":3600},"source":["code:internal/hub/server/usage_context_clear.go","scheduler:usage_context_clear","feature:usage.context_clear.v1"],"test":"internal/hub/server/usage_context_clear_test.go::TestUsageContextClearSchedulesAndRecordsOutcome","via":["test"],"logs":["usage_monitor.context_clear@hub-audit"],"paths":["internal/hub/store/usage_context_clear.go","internal/worker/agent/opserver.go"],"requires":["not-sent","recorded","uncertain","refused-before-input"]} -->

#### Scenario: Resume after reviewing an unconfirmed clear

- **WHEN** the owner switches the preference off and on again after an uncertain clear
- **THEN** the uncertain outcome disappears and the next clear is due one interval later

[Source](../../../internal/hub/store/usage_context_clear.go) · [TestUsageContextClearSchedulesAndRecordsOutcome](../../../internal/hub/server/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-review","from":"context.held","to":"monitor.marked","actor":"owner","event":"review-context-hold","outcome":"rescheduled","expect":{"status":"","intervalSeconds":43200},"source":["code:internal/hub/store/usage_context_clear.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/server/usage_context_clear_test.go::TestUsageContextClearSchedulesAndRecordsOutcome","via":["test"],"logs":["usage_monitor.context_off@hub-audit","usage_monitor.context_on@hub-audit"],"paths":["internal/hub/store/usage_monitor.go"]} -->

#### Scenario: End clearing with the selection

- **WHEN** the monitor is stopped, retired or restored from a backup while a clear is claimed
- **THEN** the attempt stops being current, its late outcome is ignored and no clear is scheduled

[Source](../../../internal/hub/store/migrations/0072_usage_context_clear.sql) · [TestUsageContextClearExclusionAndRetirement](../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-retire","from":"context.claimed","to":"monitor.stopped","actor":"hub","event":"retire-context-clear","outcome":"withdrawn","expect":{"attemptCurrent":false,"lateOutcomeRecorded":false,"nextClear":0},"source":["code:internal/hub/store/migrations/0072_usage_context_clear.sql","migration:hub/0072_usage_context_clear"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearExclusionAndRetirement","via":["test"],"logs":[],"paths":["internal/hub/store/usage_context_clear.go","internal/hub/store/backup_identity.go"],"noLog":"The trigger only withdraws scheduled work. The named test reads the durable selection.","end":true} -->

#### Scenario: Upgrade existing selections without an immediate clear

- **WHEN** a Hub with active, overdue, stopped and Codex selections is upgraded
- **THEN** all keep their context small. Only an active Claude selection is due, one interval after the later of the upgrade and its next quota check

[Source](../../../internal/hub/store/migrations/0072_usage_context_clear.sql) · [TestUsageContextClearMigrationSchedulesExistingSelections](../../../internal/hub/store/usage_context_clear_test.go)

<!-- transition {"id":"subscription-monitors.context-upgrade","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"upgrade-context-schema","outcome":"scheduled-later","expect":{"keepSmall":true,"immediateClear":false},"source":["code:internal/hub/store/migrations/0072_usage_context_clear.sql","migration:hub/0072_usage_context_clear"],"test":"internal/hub/store/usage_context_clear_test.go::TestUsageContextClearMigrationSchedulesExistingSelections","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"The first clear waits for its due time."} -->

#### Scenario: Explain when the context cannot be cleared automatically

- **WHEN** the owner opens Details for a selection on an older Worker, a Codex session, a session that does not allow input, a held clear or a switched-off preference
- **THEN** Details says why the context is not cleared automatically and offers no other action than the preference

[Source](../../../internal/hub/web/usage_monitor_context.go) · [TestUsageMonitorContextExplainsWhyNot](../../../internal/hub/web/usage_monitor_context_test.go)

<!-- transition {"id":"subscription-monitors.context-explain","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"read-context-status","outcome":"explained","expect":{"olderWorkerExplained":true,"watchedOnlyExplained":true,"codexExplained":true},"source":["code:internal/hub/web/usage_monitor_context.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/usage_monitor_context_test.go::TestUsageMonitorContextExplainsWhyNot","via":["test","browser"],"logs":[],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/web/templates/usage.html"],"noLog":"The page reads the saved selection. No log record is added.","stay":"The owner can keep or switch off the preference."} -->

#### Scenario: Clear a real Linux Worker's managed session only when safe

- **WHEN** the Hub scheduler reaches a real Linux Worker with two synthetic Claude sessions while one is managed
- **THEN** only the managed, idle, shared session with an empty editor receives the fixed command once, and each fresh, recent, running, draft and unshared outcome is recorded and audited without session content

[Source](../../../internal/hub/server/usage_context_clear.go) · [TestLinuxUsageContextClearScheduler](../../../test/e2e/usage_context_clear_linux_test.go)

<!-- transition {"id":"subscription-monitors.context-linux","from":"context.claimed","to":"monitor.marked","actor":"hub","event":"run-context-clear","outcome":"guarded","expect":{"clearCommands":1,"otherSessionInput":0,"draftSubmitted":false},"source":["code:internal/hub/server/usage_context_clear.go","scheduler:usage_context_clear","feature:usage.context_clear.v1"],"test":"test/e2e/usage_context_clear_linux_test.go::TestLinuxUsageContextClearScheduler","via":["test","worker","api"],"logs":["usage_monitor.context_clear@hub-audit"],"paths":["internal/worker/agent/usage_context_clear_linux.go","internal/worker/term/tmux/monitor_linux.go","internal/hub/store/usage_context_clear.go"]} -->

#### Scenario: Clear a session that was left alone

- **WHEN** the clear is due for a Claude Code process at least an hour old whose terminal recorded no lifecycle event for an hour and keeps no open work from an older one, and Claude Code's own record of exactly this process names its conversation and calls it idle
- **THEN** the Worker clears it under every other condition of a clear and confirms it by the hook's report or, when the process stays silent, by that record naming another conversation; a conversation the last clear began and nobody used is left alone, an earlier conversation that was opened again is cleared although it had no turn since, and a missing, foreign or busy record types nothing

[Source](../../../internal/worker/agent/usage_context_clear_linux.go) · [TestUsageContextClearSessionLeftAlone](../../../internal/worker/agent/usage_context_clear_alone_linux_test.go)

<!-- transition {"id":"subscription-monitors.context-left-alone","from":"context.claimed","to":"monitor.marked","actor":"worker","event":"run-context-clear","outcome":"cleared-by-record","guard":"the session recorded no lifecycle event for an hour","expect":{"evidenceRequired":false,"clearsOfAnUnusedConversation":0},"source":["code:internal/worker/agent/usage_context_clear_linux.go","scheduler:usage_context_clear","feature:usage.context_clear.v1"],"test":"internal/worker/agent/usage_context_clear_alone_linux_test.go::TestUsageContextClearSessionLeftAlone","via":["test"],"logs":["usage_monitor.context_clear@hub-audit"],"paths":["internal/worker/agent/usage_maintenance_claude_registry_linux.go","internal/worker/agent/usage_maintenance_codex_restart_linux.go","internal/worker/store/usage_maintenance.go"]} -->

### Requirement: Install a monitored Codex update with the vendor's updater

The maintenance of a managed Codex monitor SHALL ask for the vendor's updater (`codex update`) after the existing identity, policy, account and authority checks instead of staging the package itself. The updater runs in the background with its own bound and reports busy until done; a later pass restarts. Sessions never delay it; a pinned installation, a withdrawal or a switched-off Worker installs nothing.

#### Scenario: Install beside the running process

- **WHEN** maintenance of a managed Codex finds a newer release while the vendor's installation lock is held, another pane runs the same installation, or its own pane is busy
- **THEN** the vendor updater installs it once, the Worker downloads nothing itself, the running processes keep their release, and the result is installed

[Source](../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestUsageMaintenanceStandaloneCodexPreservesRunningProfile](../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"subscription-monitors.vendor-install","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"install-update","outcome":"installed","requires":["installed","withdrawn"],"stay":"The Hub records installed and a verified restart may follow.","expect":{"workerDownloads":0,"updaterRuns":1,"runningProcessKept":true},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/agent/harness_updates.go","internal/worker/agent/harness_updates_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceStandaloneCodexPreservesRunningProfile","via":["test"],"logs":[],"noLog":"The named test reads the selected release and the updater's record."} -->

#### Scenario: Install nothing after a withdrawal

- **WHEN** the Worker becomes preview-only or is paused, the session is no longer shared, the connection to the Hub ends, or the monitor is withdrawn before the updater starts, also after the request got its answer
- **THEN** no updater runs and the visible executable is unchanged

[Source](../../../internal/worker/agent/usage_maintenance_codex_linux.go) · [TestUsageMaintenanceStandaloneCodexPreservesRunningProfile](../../../internal/worker/agent/usage_maintenance_standalone_linux_test.go)

<!-- transition {"id":"subscription-monitors.vendor-install-withdrawn","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"install-update","outcome":"withdrawn","requires":["installed","withdrawn"],"stay":"A later current selection may install.","expect":{"updaterRuns":0,"selectorChanged":false},"source":["code:internal/worker/agent/usage_maintenance_codex_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_linux.go"],"test":"internal/worker/agent/usage_maintenance_standalone_linux_test.go::TestUsageMaintenanceStandaloneCodexPreservesRunningProfile","via":["test"],"logs":[],"noLog":"The named test reads the selector and the updater's record."} -->

### Requirement: Restart an idle managed Codex on the installed version

A managed Codex on an older release SHALL be restarted only when provably idle in an unattended, shared, single-pane session with an empty editor and lifecycle evidence of the same conversation, under the store write lock. It leaves with /quit; a shell resumes the conversation (an interactive bash or zsh, only at its prompt, with the verified launcher, or the login shell a fresh start script execs with that script's own invocation), or tmux reruns a start command that resumes it.

#### Scenario: Resume the same conversation on the new version

- **WHEN** a managed, idle Codex in an unattended shared pane runs the older release after the install
- **THEN** Codex receives /quit once, the shell starts the same launcher with resume and the id of the conversation Codex holds (also after /new, /clear or /resume in it), and the Worker reports resumed with the new release and binding, by the release proof it verified before the exit and without the network

[Source](../../../internal/worker/agent/usage_maintenance_codex_restart_linux.go) · [TestUsageMaintenanceCodexRestartsIdleManagedSession](../../../internal/worker/agent/usage_maintenance_codex_restart_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-restart","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"restart-codex","outcome":"resumed","requires":["resumed","kept"],"expect":{"sameConversation":true,"runningVersion":"new","quitTyped":1},"source":["code:internal/worker/agent/usage_maintenance_codex_restart_linux.go","scheduler:usage_maintenance","feature:usage.maintenance.v1"],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/worker/agent/usage_maintenance_codex_linux.go"],"test":"internal/worker/agent/usage_maintenance_codex_restart_linux_test.go::TestUsageMaintenanceCodexRestartsIdleManagedSession","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"]} -->

#### Scenario: Type nothing when the restart cannot be proven

- **WHEN** the conversation cannot be established, the evidence names another conversation or a running turn, the editor holds a draft, a client is attached, the session does not allow ordinary input, or no interactive shell would remain
- **THEN** nothing is typed, the update stays installed and the result is installed

[Source](../../../internal/worker/agent/usage_maintenance_codex_restart_linux.go) · [TestUsageMaintenanceCodexRestartsIdleManagedSession](../../../internal/worker/agent/usage_maintenance_codex_restart_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-restart-refused","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"restart-codex","outcome":"kept","requires":["resumed","kept"],"stay":"The owner's next start or a later idle check uses the new version.","expect":{"quitTyped":0,"status":"installed"},"source":["code:internal/worker/agent/usage_maintenance_codex_restart_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/term/tmux/monitor_linux.go"],"test":"internal/worker/agent/usage_maintenance_codex_restart_linux_test.go::TestUsageMaintenanceCodexRestartsIdleManagedSession","via":["test"],"logs":[],"noLog":"The fixture records every typed line; the test reads it."} -->

#### Scenario: Rerun a pane start command that resumes the same conversation

- **WHEN** a managed, idle Codex was started by its pane's own shell -c start command that resumes exactly this conversation once, and leaves after /quit
- **THEN** tmux reruns the start command in the same pane; the Worker confirms the new process on the new release with the same conversation and reports resumed. Two resumes in the start command or a process launched for another conversation than its start command names report installed with a manual-restart reason; a quit that does not end Codex respawns nothing and is uncertain

[Source](../../../internal/worker/agent/usage_maintenance_codex_restart_linux.go) · [TestUsageMaintenanceCodexRespawnsWrappedPane](../../../internal/worker/agent/usage_maintenance_codex_respawn_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-respawn","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"respawn-codex","outcome":"resumed","expect":{"samePane":true,"sameConversation":true,"respawnWithoutExit":false},"source":["code:internal/worker/agent/usage_maintenance_codex_restart_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/ops/usage_maintenance.go","internal/hub/store/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_codex_respawn_linux_test.go::TestUsageMaintenanceCodexRespawnsWrappedPane","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"]} -->

#### Scenario: Rerun a pane start command for the conversation Codex holds

- **WHEN** a managed, idle Codex was started by its pane's own start command for one conversation and holds another one open since /new, /clear or /resume
- **THEN** after /quit tmux runs the start command with the held conversation in place of the old one and the Worker confirms that conversation; lifecycle evidence of another conversation, a Codex that holds none open, or a start command that cannot be changed to resume only the held one types nothing and names what the restart waits for

[Source](../../../internal/worker/agent/usage_maintenance_codex_restart_linux.go) · [TestUsageMaintenanceCodexRespawnsHeldConversation](../../../internal/worker/agent/usage_maintenance_codex_respawn_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-respawn-held","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"respawn-codex","outcome":"resumed-held","guard":"the start command names a conversation that was left","expect":{"samePane":true,"heldConversationResumed":true,"leftConversationResumed":false,"waitingReasonNamed":true},"source":["code:internal/worker/agent/usage_maintenance_codex_restart_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/worker/agent/usage_maintenance_claude_registry_linux.go"],"test":"internal/worker/agent/usage_maintenance_codex_respawn_linux_test.go::TestUsageMaintenanceCodexRespawnsHeldConversation","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"]} -->

#### Scenario: Type nothing into an unverified, replaced or differently scoped Codex

- **WHEN** the installed release fails its signature check, the Codex process is replaced between the checks and the keys, the original launch set a profile the shell would not set again, the shell runs a background job, or it has no line editor
- **THEN** nothing is typed and the result is installed, with the manual-restart reason for the scoped launch; a bash or zsh that after /quit is not at its prompt (canonical mode and echo off, for example a read builtin) gets no further keys and the result is uncertain

[Source](../../../internal/worker/agent/usage_maintenance_codex_restart_linux.go) · [TestUsageMaintenanceCodexRestartRefusesUnverifiedReplacedOrScoped](../../../internal/worker/agent/usage_maintenance_codex_restart_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-restart-guarded","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"restart-codex","outcome":"refused","stay":"The update stays installed for the next start or pass.","expect":{"quitTyped":0},"source":["code:internal/worker/agent/usage_maintenance_codex_restart_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_codex_linux.go"],"test":"internal/worker/agent/usage_maintenance_codex_restart_linux_test.go::TestUsageMaintenanceCodexRestartRefusesUnverifiedReplacedOrScoped","via":["test"],"logs":[],"noLog":"The fixture records every typed line; the test reads it."} -->

#### Scenario: Name why a Codex restart is left to the owner

- **WHEN** a Codex restart is refused because the launch cannot be repeated (Codex is the pane's own program, another program in between, a prompt, an option or value that cannot be typed, options around resume, launcher, directory, profile, conversation, the start command, or no terminal support)
- **THEN** a Hub that asked for details receives installed with restart_manual and a closed reason code naming at most an option; it stores the code and monitor Details show one plain sentence for it; an older Hub ignores the code and an older Worker's result keeps the generic sentence

[Source](../../../internal/worker/agent/usage_maintenance_codex_restart_linux.go) · [TestCodexRestartReasonsNameTheRefusingCheck](../../../internal/worker/agent/usage_maintenance_restart_reasons_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-restart-reason","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"restart-codex","outcome":"reason-named","stay":"The update stays installed for the owner's next start.","expect":{"quitTyped":0,"valuesInReason":false,"olderHubDetail":"restart_manual"},"source":["code:internal/worker/agent/usage_maintenance_codex_restart_linux.go","scheduler:usage_maintenance","migration:hub/0075_usage_update_reason"],"paths":["internal/ops/usage_maintenance.go","internal/hub/store/usage_maintenance.go","internal/hub/web/page_usage_monitors.go","internal/worker/agent/usage_maintenance_respawn_linux.go"],"test":"internal/worker/agent/usage_maintenance_restart_reasons_linux_test.go::TestCodexRestartReasonsNameTheRefusingCheck","via":["test"],"logs":[],"noLog":"The result and the stored row carry the code; the tests read both."} -->

#### Scenario: Resume a Codex that its start script started fresh

- **WHEN** the pane's start script ran Codex once without a conversation, directly or through a nested login shell, and ends in exec of a login shell, and the idle Codex holds exactly one conversation that the lifecycle evidence confirms
- **THEN** after /quit the login shell runs the script's invocation with resume and that conversation, through the user's own shell setup, and the Worker confirms it; a prompt (also one the user's shell adds), an assignment or wrapper before the command, env -S, two invocations, a nested string with two commands or a login shell other than bash or zsh type nothing, a Codex that does not leave, a busy shell or one that is not at its prompt get no further keys, and a new Codex with other launch options than the old one stays uncertain

[Source](../../../internal/worker/agent/usage_maintenance_codex_restart_linux.go) · [TestUsageMaintenanceCodexFreshStartPane](../../../internal/worker/agent/usage_maintenance_codex_fresh_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-fresh-restart","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"restart-codex","outcome":"resumed","guard":"the start script started Codex fresh","expect":{"sameConversation":true,"typedThroughUserShell":true,"keysAfterFailedExit":0},"source":["code:internal/worker/agent/usage_maintenance_codex_restart_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_respawn_linux.go","internal/worker/term/tmux/monitor_linux.go"],"test":"internal/worker/agent/usage_maintenance_codex_fresh_linux_test.go::TestUsageMaintenanceCodexFreshStartPane","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"]} -->

#### Scenario: Restart a Codex session that was left alone

- **WHEN** an update is installed for a managed Codex whose process is at least an hour old and whose pane recorded no lifecycle event for an hour and keeps no open work from an older one, its launch can be repeated, and the process holds exactly the conversation that would resume open
- **THEN** the Worker restarts it under the same conditions as a session with recent evidence (nobody typed for 10 minutes, ordinary input allowed, empty editor, screen at rest) and confirms the new process by the conversation it holds open when it reports no lifecycle event; an event within the hour that does not show a finished turn, another conversation, a draft, a recent key or an unshared console type nothing, and the result names what the restart waits for

[Source](../../../internal/worker/agent/usage_maintenance_codex_restart_linux.go) · [TestUsageMaintenanceCodexRestartsIdleManagedSession](../../../internal/worker/agent/usage_maintenance_codex_restart_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-alone-restart","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"restart-codex","outcome":"resumed","guard":"the session recorded no lifecycle event for an hour","expect":{"sameConversation":true,"evidenceRequired":false,"waitingReasonNamed":true},"source":["code:internal/worker/agent/usage_maintenance_codex_restart_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/store/harness_state.go","internal/ops/usage_maintenance.go","internal/hub/web/page_usage_monitors.go","internal/hub/store/usage_monitor.go"],"test":"internal/worker/agent/usage_maintenance_codex_restart_linux_test.go::TestUsageMaintenanceCodexRestartsIdleManagedSession","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"]} -->

#### Scenario: Restart a Claude Code session that was left alone

- **WHEN** an update is installed for a managed Claude Code whose process is at least an hour old and whose pane recorded no lifecycle event for an hour and keeps no open work from an older one, and Claude Code's own session record of exactly this process (same pid and start time, a file of the user in the profile) names its conversation and says it is idle
- **THEN** the Worker restarts it without lifecycle evidence, under every other condition of a restart (nobody typed for 10 minutes, ordinary input allowed, empty editor, screen at rest, Claude Code's own restart offer, verified installation and account), and confirms a restart that began without evidence by the new process's session record; a missing, foreign or stale record, or a record that is not idle, types nothing

[Source](../../../internal/worker/agent/usage_maintenance_claude_registry_linux.go) · [TestClaudeRegisteredConversation](../../../internal/worker/agent/usage_maintenance_claude_registry_linux_test.go)

<!-- transition {"id":"subscription-monitors.claude-alone-restart","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"restart-claude","outcome":"resumed","guard":"the session recorded no lifecycle event for an hour","expect":{"sameConversation":true,"evidenceRequired":false,"staleRecordAccepted":false},"source":["code:internal/worker/agent/usage_maintenance_claude_registry_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/keep/tools.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_claude_registry_linux_test.go::TestClaudeRegisteredConversation","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"]} -->

#### Scenario: Restart a Claude Code session into the conversation it holds after a clear

- **WHEN** the process of a managed Claude Code holds another conversation than its terminal's start command names, and its own session record names that conversation
- **THEN** a restart in place resumes the held conversation, and when Claude Code leaves, the terminal's start command runs again with the held conversation in place of the old one, exactly once; a start command that cannot be rewritten to resume only that conversation types nothing

[Source](../../../internal/worker/agent/usage_maintenance_claude_registry_linux.go) · [TestClaudeStartCommandForHeldConversation](../../../internal/worker/agent/usage_maintenance_claude_registry_linux_test.go)

<!-- transition {"id":"subscription-monitors.claude-cleared-restart","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"restart-claude","outcome":"resumed","guard":"the process holds another conversation than its start command","expect":{"heldConversationResumed":true,"startsOnNewRelease":1},"source":["code:internal/worker/agent/usage_maintenance_claude_registry_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_respawn_linux.go","internal/worker/term/tmux/monitor_linux.go"],"test":"internal/worker/agent/usage_maintenance_claude_registry_linux_test.go::TestClaudeStartCommandForHeldConversation","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"]} -->

#### Scenario: Keep the selection while a sent restart is not confirmed

- **WHEN** a restart was sent and the Worker could not confirm it in time, and the session then reports another process with the same name, harness, provider and account
- **THEN** for two hours the Hub does not retire the monitor or switch its updates off; the follow-up is dispatched with the earlier selection, only the Worker's verified answer moves the monitor to the new process, any other answer or the end of the two hours restores the ordinary rule, and a monitor that was retired this way within a day is taken up once for one such follow-up

[Source](../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceUnconfirmedRestartKeepsSelectionOverReplacedProcess](../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.unconfirmed-restart-hold","from":"maintenance.claimed","to":"maintenance.claimed","actor":"hub","event":"session-reports-new-process","outcome":"selection-kept","stay":"The monitor keeps its selection for the Worker's follow-up.","expect":{"retiredWhileHeld":false,"otherAccountRetired":true,"holdHours":2},"source":["code:internal/hub/store/usage_maintenance.go","migration:hub/0076_usage_update_hold","scheduler:usage_maintenance"],"paths":["internal/hub/store/usage_monitor.go"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceUnconfirmedRestartKeepsSelectionOverReplacedProcess","via":["test"],"logs":[],"noLog":"The test reads the stored monitor after each report and answer."} -->

#### Scenario: Start Claude Code again with the model and effort it had

- **WHEN** a managed Claude Code without a restart offer leaves through its exit command so that its terminal's start command runs again
- **THEN** the start command names the model and effort shown in the session's status row directly after the resumed conversation, exactly once and in place of others it names (an alias stays an alias; an explicit id stays only while it is the version shown, otherwise the id of that version takes its place), and the new process is confirmed only with these; a status row that cannot be read types nothing. The same holds when Claude Code leaves after its own restart command: without the permission mode, model and effort of the session the terminal is not started again. The mode is that of the start command and the settings, or `auto` when only the running process's own command line names it, read again right before the start

[Source](../../../internal/worker/agent/usage_maintenance_claude_registry_linux.go) · [TestClaudeStartCommandKeepsModelAndEffort](../../../internal/worker/agent/usage_maintenance_claude_registry_linux_test.go)

<!-- transition {"id":"subscription-monitors.claude-exit-keeps-model","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"restart-claude","outcome":"resumed","guard":"no restart offer; the start command resumes the conversation","expect":{"modelKept":true,"modelNamedTimes":1,"keysOnUnreadableStatus":0},"source":["code:internal/worker/agent/usage_maintenance_claude_registry_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/usage_maintenance_respawn_linux.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_claude_registry_linux_test.go::TestClaudeStartCommandKeepsModelAndEffort","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"]} -->

#### Scenario: Send Codex its exit command and Enter apart

- **WHEN** the Worker makes an idle managed Codex leave
- **THEN** the command and Enter are sent apart, each under the guard of the editor row, because Codex reads a burst of keys as pasted text; when Enter is refused the typed command is removed again and the restart counts as not started only once the empty editor is seen

[Source](../../../internal/worker/term/tmux/monitor_linux.go) · [TestUsageMaintenanceCodexRestartsIdleManagedSession](../../../internal/worker/agent/usage_maintenance_codex_restart_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-exit-paced","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"restart-codex","outcome":"resumed","guard":"the exit command and Enter are sent apart","expect":{"commandLeftInEditor":false,"submittedOnce":true},"source":["code:internal/worker/term/tmux/monitor_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_codex_restart_linux.go"],"test":"internal/worker/agent/usage_maintenance_codex_restart_linux_test.go::TestUsageMaintenanceCodexRestartsIdleManagedSession","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"]} -->

#### Scenario: Remove the Worker's own exit command left in the Codex editor

- **WHEN** a managed Codex restart waits only for its editor, the editor holds exactly the exit command, either alone (the editor row with the cursor after the command and Codex's own command row for it directly above or one rule row above) or followed by a line break (the editor row, then a blank row with the cursor at the start of the text, with Codex's rules directly above and below, or without rules an empty row above and only empty rows down to the status row; read once more right before the keys), in the layout with rules or without, and this Worker's receipt shows that an earlier attempt typed it into this very Codex process (same binding, pane and conversation) and never saw Codex leave
- **THEN** the command is removed under the guard of the exit command (one BSpace per character, one more for the line break) and the restart goes on in the same attempt once the editor is empty; a third row of text, text after the command, another cursor position, or the same command without that receipt (typed by a person) stays and the restart waits for the editor

[Source](../../../internal/worker/agent/usage_maintenance_codex_restart_linux.go) · [TestUsageMaintenanceCodexRemovesOwnQuitDraft](../../../internal/worker/agent/usage_maintenance_codex_restart_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-own-quit-removed","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"restart-codex","outcome":"resumed","guard":"the editor holds exactly the exit command an earlier unconfirmed restart of this Worker typed","expect":{"leftoverRemoved":true,"lineBreakRemoved":true,"personsCommandKept":true,"submittedOnce":true},"source":["code:internal/worker/agent/usage_maintenance_codex_restart_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/worker/agent/usage_maintenance_late_linux.go","internal/worker/store/usage_maintenance.go"],"test":"internal/worker/agent/usage_maintenance_codex_restart_linux_test.go::TestUsageMaintenanceCodexRemovesOwnQuitDraft","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"]} -->

#### Scenario: Set a stuck second restart back once when its exit command is still in the editor

- **WHEN** a "restarting" receipt that was already set back once (Rearmed) names the Codex process still running the old release in the same pane, idle in the receipt's conversation, in an unattended session that allows ordinary input, and its editor holds exactly the Worker's own exit command
- **THEN** that try never reached Codex: the receipt goes back to "installed" once per process (marked with its binding), the command is removed and Codex restarts in the same attempt; with an empty editor, or for a process that was set back this way before, the receipt is only observed and nothing is typed

[Source](../../../internal/worker/agent/usage_maintenance_late_linux.go) · [TestUsageMaintenanceCodexReopensOwnStuckQuit](../../../internal/worker/agent/usage_maintenance_codex_restart_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-stuck-quit-reopened","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"late-codex-restart","outcome":"resumed","guard":"a rearmed restart whose own exit command is still in the editor","expect":{"reopenedOncePerProcess":true,"keysWithEmptyEditor":0,"submittedOnce":true},"source":["code:internal/worker/agent/usage_maintenance_late_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_codex_restart_linux.go","internal/worker/store/usage_maintenance.go","internal/worker/agent/usage_maintenance_linux.go"],"test":"internal/worker/agent/usage_maintenance_codex_restart_linux_test.go::TestUsageMaintenanceCodexReopensOwnStuckQuit","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"]} -->

#### Scenario: Accept only launch options that can be typed unchanged

- **WHEN** the running Codex was started with a prompt, an argument after --, a value that needs quoting, shell syntax, an unaccepted or routing option, or by a non-interactive shell
- **THEN** no restart line is built

[Source](../../../internal/worker/agent/usage_maintenance_codex_restart_linux.go) · [TestCodexRestartOptionsRefuseUntypedLaunches](../../../internal/worker/agent/usage_maintenance_codex_restart_linux_test.go)

<!-- transition {"id":"subscription-monitors.codex-restart-options","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"build-restart","outcome":"refused","stay":"The update stays installed.","expect":{"promptReplayed":false},"source":["code:internal/worker/agent/usage_maintenance_codex_restart_linux.go"],"paths":["internal/worker/agent/usage_maintenance_standalone_linux.go"],"test":"internal/worker/agent/usage_maintenance_codex_restart_linux_test.go::TestCodexRestartOptionsRefuseUntypedLaunches","via":["test"],"logs":[],"noLog":"A pure function; the test reads its result."} -->

### Requirement: Restart a managed Claude Code that its pane start command resumes

A managed Claude Code SHALL also get the verified native restart when its pane start command, a shell -c script ending in exec of a shell, invokes Claude once resuming the conversation the lifecycle evidence holds, and Claude runs below the pane through system shells in the foreground group. If Claude leaves, tmux SHALL rerun the start command in the same pane only once that shell holds the terminal and runs nothing.

#### Scenario: Restart a wrapped Claude in place or through its start command

- **WHEN** the scheduled updater installed a newer Claude Code and a managed, idle Claude in a wrapped pane restarts in place, leaves (also at once after the keys), names another conversation than its start command, shares the start command with a second invocation, runs from a script that does not end in a shell, holds another conversation after /clear, leaves a shell that runs a program, or neither restarts nor leaves
- **THEN** the Worker reports resumed (same pane, a new pane process when it left); launch_config for the mismatched shapes; installed with no keys after /clear; uncertain without a respawn for the last two. Once Claude Code left, nothing is fetched, and a lost connection to the Hub does not stop the start: the owner, the pause, the sharing and the enrollment still do

[Source](../../../internal/worker/agent/usage_maintenance_respawn_linux.go) · [TestUsageMaintenanceClaudeWrappedPane](../../../internal/worker/agent/usage_maintenance_claude_wrapped_linux_test.go)

<!-- transition {"id":"subscription-monitors.claude-wrapped-restart","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"restart-claude","outcome":"resumed","expect":{"samePane":true,"sameConversation":true,"respawnWithoutExit":false},"source":["code:internal/worker/agent/usage_maintenance_respawn_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/agent/usage_maintenance_install_linux.go","internal/worker/term/tmux/monitor_linux.go"],"test":"internal/worker/agent/usage_maintenance_claude_wrapped_linux_test.go::TestUsageMaintenanceClaudeWrappedPane","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"]} -->

#### Scenario: Start Claude Code again from the plain shell it was typed into

- **WHEN** a managed Claude Code without a restart offer is the job of its pane's own interactive bash or zsh (the start command is empty or names only that shell), directly below it and leading the foreground group, in the shell's directory, started as `claude` or by an absolute path to it with options the maintenance types
- **THEN** Claude Code leaves by its exit command and, once the terminal is in the shell's line-editor mode (canonical mode and echo off), the same shell gets the program as it was started with its settings and permission mode, for the conversation, model and effort the session holds now (a --model, --effort or --resume of the command line takes the held value, an explicit model id that of the shown version, --continue goes, a missing one is added) and in the profile it was started with (named again when it was given to that one command), typed once; a prompt or an option the maintenance does not type, a word that cannot be typed literally, another shell, a shell in another directory or a wrapper between them types nothing and names its waiting reason, and a shell that reads a line itself after Claude Code left gets nothing and the restart is uncertain

[Source](../../../internal/worker/agent/usage_maintenance_claude_fresh_linux.go) · [TestUsageMaintenanceClaudePlainShell](../../../internal/worker/agent/usage_maintenance_claude_fresh_linux_test.go)

<!-- transition {"id":"subscription-monitors.claude-plain-shell-restart","from":"maintenance.claimed","to":"maintenance.selected","actor":"worker","event":"restart-claude","outcome":"resumed","guard":"no restart offer; Claude Code is a job of the pane's interactive shell","expect":{"samePaneProcess":true,"sameConversation":true,"lineTypedTimes":1,"keysOnOtherConversation":0},"source":["code:internal/worker/agent/usage_maintenance_claude_fresh_linux.go","scheduler:usage_maintenance"],"paths":["internal/worker/agent/usage_maintenance_linux.go","internal/worker/term/tmux/monitor_linux.go"],"test":"internal/worker/agent/usage_maintenance_claude_fresh_linux_test.go::TestUsageMaintenanceClaudePlainShell","via":["test"],"logs":["usage_monitor.maintenance@hub-audit"]} -->

#### Scenario: Read the measured workbench start scripts and editors

- **WHEN** a restored workbench pane's start script looks the harness up with command -v and clears a variable with env -u before resuming, tmux shows it quoted, and Claude Code draws a visible caret, a labelled upper rule and its restart offer above the editor
- **THEN** the shape is accepted with exactly one invocation, an invocation behind env -u or command is still counted, and a draft or rules of different width refuse

[Source](../../../internal/worker/agent/usage_maintenance_respawn_linux.go) · [TestMeasuredWorkbenchStartScripts](../../../internal/worker/agent/usage_maintenance_live_shapes_linux_test.go)

<!-- transition {"id":"subscription-monitors.measured-workbench-shapes","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"plan-restart","outcome":"read","stay":"The restart continues with its idle and evidence checks.","expect":{"invocations":1,"hiddenInvocationCounted":true},"source":["code:internal/worker/agent/usage_maintenance_respawn_linux.go"],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/agent/usage_maintenance_linux.go","internal/worker/term/tmux/monitor_linux.go"],"test":"internal/worker/agent/usage_maintenance_live_shapes_linux_test.go::TestMeasuredWorkbenchStartScripts","via":["test"],"logs":[],"noLog":"A pure reading; the test reads its result."} -->

### Requirement: Treat a quiet attached session as unattended for guarded monitor input

Guarded monitor input (context clear, quota prompt, harness restart) SHALL treat a session as unattended when no client is attached or its clients sent no key input for 10 minutes, checked again in the terminal host's own command queue with the keys. A tmux that cannot compare formats SHALL keep the detached-only rule. All other evidence stays required.

#### Scenario: Accept a quiet attached client and refuse recent typing

- **WHEN** a client attached to the monitored session typed recently, stayed quiet for the period, or typed between the check and the send
- **THEN** the send is refused, accepted, and refused in the same command queue, respectively; a refused line never reaches the pane

[Source](../../../internal/worker/term/tmux/monitor_linux.go) · [TestUsageMonitorUnattendedFollowsClientInput](../../../internal/worker/term/tmux/monitor_unattended_tmux_test.go)

<!-- transition {"id":"subscription-monitors.unattended-input","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"check-unattended","outcome":"guarded","stay":"Every guarded send repeats the rule in its own command queue.","expect":{"recentTypingRefused":true,"quietAttachedAccepted":true,"typingBeforeSendRefused":true},"source":["code:internal/worker/term/tmux/monitor_linux.go"],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/term/host.go"],"test":"internal/worker/term/tmux/monitor_unattended_tmux_test.go::TestUsageMonitorUnattendedFollowsClientInput","via":["test"],"logs":[],"noLog":"The test reads the pane and the refusal."} -->

#### Scenario: Keep the detached rule while a control-mode client is attached

- **WHEN** a control-mode client is attached to the monitored session, however long it has been quiet
- **THEN** the session does not count as unattended and the send is refused

[Source](../../../internal/worker/term/tmux/monitor_linux.go) · [TestUsageMonitorUnattendedRefusesControlClients](../../../internal/worker/term/tmux/monitor_unattended_tmux_test.go)

<!-- transition {"id":"subscription-monitors.unattended-control-client","from":"maintenance.claimed","to":"maintenance.claimed","actor":"worker","event":"check-unattended","outcome":"refused","stay":"The send waits for the client to detach.","expect":{"controlClientAccepted":false},"source":["code:internal/worker/term/tmux/monitor_linux.go"],"paths":["internal/worker/agent/usage_monitor.go"],"test":"internal/worker/term/tmux/monitor_unattended_tmux_test.go::TestUsageMonitorUnattendedRefusesControlClients","via":["test"],"logs":[],"noLog":"The test reads the pane and the refusal."} -->
