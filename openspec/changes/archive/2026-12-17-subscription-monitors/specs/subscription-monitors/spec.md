## ADDED Requirements

### Requirement: Designate a monitor without changing console grants

The Hub SHALL allow an authenticated owner acting as themselves to add or remove a monitoring role for one identified session. It SHALL preserve the existing share mode, grant, account selection and ordinary use of the session. The owner SHALL see the costs and limitations before enabling it. An old designation SHALL NOT transfer to a replacement session or owner.

#### Scenario: Mark a session for an additional purpose

- **WHEN** the owner marks a current usage session
- **THEN** the Hub persists the choice for that Worker, incarnation and account and shows the monitoring state without changing the session’s console permissions

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorHTTPPrivateOwner](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.mark","from":"hub-usage.usage-visible","to":"monitor.marked","actor":"owner","event":"mark","outcome":"saved","expect":{"enabled":true,"revisionPresent":true,"sessionUsable":true},"source":["code:internal/hub/server/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}","migration:hub/0066_usage_monitors"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorHTTPPrivateOwner","via":["test","api"],"logs":["usage_monitor.enable@hub-audit"],"paths":["internal/hub/store/usage_monitor.go","internal/hub/web/page_usage_monitors.go","internal/ops/usage_monitor.go","internal/ops/strict.go","internal/hub/web/page_usage.go"],"requires":["saved","denied","stale"]} -->

#### Scenario: Refuse another principal

- **WHEN** another user, an impersonating administrator, a scoped credential or a Worker identity tries to change the designation
- **THEN** the operation cannot create a monitor or reveal another owner’s private selection

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorHTTPPrivateOwner](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.refuse","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"mark","outcome":"denied","expect":{"enabled":false,"privateSelectionVisible":false},"source":["code:internal/hub/server/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorHTTPPrivateOwner","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/server/mod_usage.go","internal/hub/api/dispatch.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","requires":["saved","denied","stale"],"stay":"An authorized owner can select their own current session.","guard":"key, act-as, other owner or Worker"} -->

#### Scenario: Stop future checks

- **WHEN** the owner removes the current designation
- **THEN** a subsequent eligibility check cannot dispatch a prompt under that designation and a stale removal cannot remove a new selection

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorBoundedChecks](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.remove","from":"monitor.marked","to":"monitor.stopped","actor":"owner","event":"remove","outcome":"withdrawn","expect":{"futureWriteCount":0,"designationPresent":false},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorBoundedChecks","via":["test"],"logs":["usage_monitor.disable@hub-audit"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/workers/usage_monitor.go"],"end":true} -->

#### Scenario: Require the displayed selection

- **WHEN** an owner submits a different account, process binding or stale removal revision
- **THEN** the Hub refuses the change and keeps any newer designation

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorOwnerAndRevisionFence](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.stale-selection","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"mark","outcome":"stale","expect":{"conflict":true,"existingRevisionPreserved":true},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorOwnerAndRevisionFence","via":["test"],"logs":[],"paths":["internal/ops/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","requires":["saved","denied","stale"],"stay":"Reload the current session and revision to try again."} -->

#### Scenario: Keep unsupported sources passive

- **WHEN** a monitor names API access, a custom endpoint or an older Worker without the negotiated capability
- **THEN** the owner sees the limitation and no automatic message is sent

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorPassiveDesignationsCannotReserve](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.passive","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"check-compatibility","outcome":"passive","expect":{"eligible":false,"reserved":false},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorPassiveDesignationsCannotReserve","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/server/usage_monitor.go","internal/hub/web/page_usage_monitors.go","internal/worker/agent/usage_monitor_other.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"Existing passive collection and owner removal remain available."} -->

#### Scenario: Pause after restore

- **WHEN** a backup contains an active designation
- **THEN** the restored Hub retains it for inspection but schedules nothing until the owner stops and selects it again

[Source](../../../../../../internal/hub/store/backup_identity.go) · [TestUsageMonitorRestoreSuspendsActiveSelection](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.restore","from":"monitor.marked","to":"monitor.held","actor":"hub","event":"restore","outcome":"paused","expect":{"nextCheck":0,"status":"paused"},"source":["code:internal/hub/store/backup_identity.go","migration:hub/0066_usage_monitors"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorRestoreSuspendsActiveSelection","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Leave earlier installations inactive

- **WHEN** an older Hub backup with usage data is migrated
- **THEN** the existing accounts remain readable and no monitor is inferred from them

[Source](../../../../../../internal/hub/store/migrations/0066_usage_monitors.sql) · [TestUsageMonitorLegacyRestoreDoesNotCreateDesignations](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.migrate","from":"hub.online","to":"hub-usage.usage-visible","actor":"hub","event":"upgrade-monitor-schema","outcome":"no-selection","expect":{"monitors":0,"accountPreserved":true},"source":["code:internal/hub/store/migrations/0066_usage_monitors.sql","migration:hub/0066_usage_monitors"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorLegacyRestoreDoesNotCreateDesignations","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Withdraw owner authority

- **WHEN** a Worker changes owner or the owner loses access during a check
- **THEN** the old selection cannot authorize a dispatch for the new owner or for a suspended account

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorReassignmentFencesCurrentAttempt](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.owner-changed","from":"monitor.checking","to":"monitor.stopped","actor":"hub","event":"withdraw-authority","outcome":"withdrawn","expect":{"currentAttempt":false,"oldOwnerCanSubmit":false},"source":["code:internal/hub/store/usage_monitor.go","migration:hub/0066_usage_monitors"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorReassignmentFencesCurrentAttempt","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor_prompt.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","end":true} -->

#### Scenario: Retire a suspended selection

- **WHEN** the owner removes a changed or restored designation
- **THEN** the old revision can no longer run and a new selection must identify a current session

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorRestoreSuspendsActiveSelection](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.retire-held","from":"monitor.held","to":"monitor.stopped","actor":"owner","event":"remove","outcome":"withdrawn","expect":{"oldAttemptCurrent":false},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorRestoreSuspendsActiveSelection","via":["test"],"logs":["usage_monitor.disable@hub-audit"],"paths":["internal/hub/server/usage_monitor.go"],"end":true} -->

#### Scenario: Stop waiting for a measurement

- **WHEN** the owner stops monitoring after an uncertain submission
- **THEN** the saved designation disappears and any existing cooldown survives

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorRearmPreservesAccountCooldown](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.retire-waiting","from":"monitor.waiting","to":"monitor.stopped","actor":"owner","event":"remove","outcome":"withdrawn","expect":{"removed":true,"cooldownRetained":true},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorRearmPreservesAccountCooldown","via":["test"],"logs":["usage_monitor.disable@hub-audit"],"paths":["internal/hub/store/usage_monitor_prompt.go"],"end":true} -->

#### Scenario: Remove a signed-out monitor

- **WHEN** the owner selects Stop monitoring while the profile requires sign-in
- **THEN** the saved choice is removed without authenticating or interacting with the console

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestLinuxUsageMonitorPrivateOwner](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.retire-login","from":"monitor.sign-in","to":"monitor.stopped","actor":"owner","event":"remove","outcome":"withdrawn","expect":{"removed":true,"terminalInputBytes":0},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorPrivateOwner","via":["test"],"logs":["usage_monitor.disable@hub-audit"],"paths":["internal/hub/web/page_usage_monitors.go"],"end":true} -->

### Requirement: Check the chosen account independently of incidental activity

The Hub SHALL evaluate active designations on a five-minute cadence. It SHALL prefer a supported native quota reader and suppress paid input while the same account has fresh quota evidence or recent real use. Eligibility for a paid prompt SHALL require a unique account, a matching live session, current owner authority and a durable account-level reservation.

#### Scenario: Share freshness across sessions

- **WHEN** a different session provides a fresh reading for the selected subscription
- **THEN** the next evaluation suppresses the refresh prompt for that account

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorFreshnessAndLateEvidence](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.fresh","from":"monitor.eligible","to":"monitor.marked","actor":"hub","event":"qualify","outcome":"fresh","expect":{"status":"fresh","reserved":false},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorFreshnessAndLateEvidence","via":["test"],"logs":[],"paths":["internal/hub/store/usage_collector.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","requires":["fresh","recent","reserved","held","paced"]} -->

#### Scenario: Avoid duplicate work

- **WHEN** two scheduled monitors for the same stale account become eligible at once
- **THEN** at most one prompt can be reserved and dispatched for that interval, including across restart

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorConcurrentReservationsAndUncertainAcrossRestart](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.duplicate","from":"monitor.eligible","to":"monitor.marked","actor":"hub","event":"qualify","outcome":"held","expect":{"accountReservations":1,"duplicateAfterRestart":false},"source":["code:internal/hub/store/usage_monitor_prompt.go","migration:hub/0066_usage_monitors"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorConcurrentReservationsAndUncertainAcrossRestart","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Use a native reader

- **WHEN** the selected account has a supported native Codex quota reader
- **THEN** the existing background path supplies the quota without typing into the terminal

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestLinuxUsageMonitorPrivateOwner](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.native","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"inspect","outcome":"native","expect":{"status":"native","terminalInputBytes":0,"usedPercent":37},"source":["code:internal/hub/server/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorPrivateOwner","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_monitor_linux.go","internal/hub/store/usage_collector.go","internal/worker/agent/usage_accounts.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Keep uncertain input separate from fresh data

- **WHEN** delivery is partial, uncertain or not followed by new usage evidence
- **THEN** the Hub does not claim a fresh measurement or automatically repeat the potentially delivered prompt

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorDeliveryEvidence](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.uncertain","from":"monitor.dispatched","to":"monitor.waiting","actor":"hub","event":"settle","outcome":"uncertain","expect":{"status":"uncertain","retry":false},"source":["code:internal/hub/server/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorDeliveryEvidence","via":["test"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/store/usage_monitor_prompt.go"],"requires":["uncertain","delivered","refused","partial"]} -->

#### Scenario: Claim a scheduled check

- **WHEN** a new selection wakes the scheduler or the saved five-minute check falls due
- **THEN** the scheduler claims a limited attempt for that revision, with no network request inside the write transaction

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorConcurrentReservationsAndUncertainAcrossRestart](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.claim","from":"monitor.marked","to":"monitor.checking","actor":"hub","event":"due","outcome":"claimed","expect":{"attemptPresent":true,"checkIntervalSeconds":300,"leaseSeconds":60},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorConcurrentReservationsAndUncertainAcrossRestart","via":["test"],"logs":[],"paths":["internal/hub/server/usage_monitor.go","internal/hub/server/usage_collection.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Defer a disconnected Worker

- **WHEN** a selected Worker is offline
- **THEN** the monitor remains visible and the Hub schedules another check without an input attempt

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorHTTPPrivateOwner](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.offline","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"inspect","outcome":"offline","expect":{"status":"offline","promptAttempts":0,"recheck":true},"source":["code:internal/hub/server/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorHTTPPrivateOwner","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","requires":["offline","login-required","native","old-worker","eligible","unknown","replaced"]} -->

#### Scenario: Observe other Workers despite display preferences

- **WHEN** another Worker supplies a current observation for a subscription whose display source is pinned elsewhere
- **THEN** the observation prevents paid work without changing the displayed collector or disclosing the other owner’s reading time

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorPreferredDisplayDoesNotDiscardOtherActivity](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.other-reading","from":"monitor.eligible","to":"monitor.marked","actor":"hub","event":"observe-other-source","outcome":"skip","expect":{"status":"fresh","reserved":false,"otherOwnerTimeDisclosed":false},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:usage_collector_set"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorPreferredDisplayDoesNotDiscardOtherActivity","via":["test"],"logs":[],"paths":["internal/hub/store/usage_collector.go","internal/hub/store/migrations/0066_usage_monitors.sql"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Ignore a cached status-line redraw

- **WHEN** a status line repeats a limit with unchanged or missing API counters, or carries forward old windows
- **THEN** the measured time stays at the last actual reading until new evidence arrives

[Source](../../../../../../internal/worker/store/usage_native.go) · [TestNativeUsageClaudeRedrawWithoutWindowsKeepsObservationTime](../../../../../../internal/worker/store/usage_native_limits_test.go)

<!-- transition {"id":"subscription-monitors.redraw","from":"monitor.marked","to":"monitor.marked","actor":"worker","event":"receive-status","outcome":"unchanged","expect":{"readingPreserved":true},"source":["code:internal/worker/store/usage_native.go","op:worker_usage"],"test":"internal/worker/store/usage_native_limits_test.go::TestNativeUsageClaudeRedrawWithoutWindowsKeepsObservationTime","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor_prompt.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","equal":[["priorObservation","observationAfterRedraw"]],"stay":"A changed account limit or genuine API activity can establish a later reading."} -->

#### Scenario: Respect known limits and recent turns

- **WHEN** the selected account has recent turn, task or subagent activity
- **THEN** the Hub defers paid input without treating a completed turn as a quota reading

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorFreshnessAndLateEvidence](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.activity","from":"monitor.eligible","to":"monitor.marked","actor":"hub","event":"qualify","outcome":"recent","expect":{"reserved":false,"activityCountsAsQuota":false},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorFreshnessAndLateEvidence","via":["test"],"logs":[],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","guard":"recent account activity"} -->

#### Scenario: Reserve the stale account before input

- **WHEN** the exact login, profile and idle session match and a prior usable reading is stale without newer use, exhaustion or an outstanding hold
- **THEN** the Hub records the account reservation and cooldown before attempting the single fixed message

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestLinuxUsageMonitorStaleClaude](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.reserve","from":"monitor.eligible","to":"monitor.reserved","actor":"hub","event":"qualify","outcome":"reserved","expect":{"reservationPresent":true,"cooldownSeconds":900},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/store/migrations/0066_usage_monitors.sql"]} -->

#### Scenario: Cancel on late evidence

- **WHEN** a genuine reading arrives after reservation and before final admission
- **THEN** the Hub closes the attempt as fresh without delivering a write

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorFreshnessAndLateEvidence](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.late-reading","from":"monitor.reserved","to":"monitor.marked","actor":"hub","event":"admit","outcome":"fresh","expect":{"routed":false,"status":"fresh"},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorFreshnessAndLateEvidence","via":["test"],"logs":[],"paths":["internal/hub/server/usage_monitor.go","internal/hub/workers/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","requires":["fresh","connection-changed","guarded"]} -->

#### Scenario: Recheck the opened connection

- **WHEN** the destination reconnects, changes owner, loses its capability or is no longer approved between lookup and dispatch
- **THEN** the existing attempt cannot send any frame to the replacement connection and an ordinary same-owner reconnect allows a later check

[Source](../../../../../../internal/hub/workers/usage_monitor.go) · [TestUsageMonitorFinalAdmission](../../../../../../internal/hub/workers/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.reconnect","from":"monitor.reserved","to":"monitor.marked","actor":"hub","event":"admit","outcome":"connection-changed","expect":{"framesWritten":0,"refused":true,"reconnectRetryable":true},"source":["code:internal/hub/workers/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/workers/usage_monitor_test.go::TestUsageMonitorFinalAdmission","via":["test"],"logs":[],"paths":["internal/hub/workers/route.go","internal/hub/workers/features.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Hold after an unmeasured turn

- **WHEN** the refresh itself produces a turn event or a windowless redraw without a new quota reading
- **THEN** the marker can suppress more work while active but cannot release a potentially delivered prompt for automatic repetition

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorTurnCannotReleaseAnUnmeasuredPrompt](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.self-turn","from":"monitor.waiting","to":"monitor.waiting","actor":"hub","event":"measurement","outcome":"unchanged","expect":{"additionalMessages":0,"quotaTimeAdvanced":false},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorTurnCannotReleaseAnUnmeasuredPrompt","via":["test"],"logs":[],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","requires":["unchanged","measured"],"stay":"A later measured quota can release the hold. The owner can also withdraw this selection."} -->

#### Scenario: Recover on a later reading

- **WHEN** a usable quota measurement newer than the reservation arrives
- **THEN** that measurement releases the uncertainty hold and the account remains protected by freshness and cooldown

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorTurnCannotReleaseAnUnmeasuredPrompt](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.measured","from":"monitor.waiting","to":"monitor.marked","actor":"hub","event":"measurement","outcome":"measured","expect":{"status":"fresh","nextAttemptSuppressed":true},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorTurnCannotReleaseAnUnmeasuredPrompt","via":["test"],"logs":[],"paths":["internal/hub/store/usage_collector.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Retry a definite refusal after cooldown

- **WHEN** a reserved operation proves it never delivered input
- **THEN** the account remains paced for fifteen minutes and can become eligible again after the cooldown

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorKnownRefusalKeepsCooldownWithoutUncertainty](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.cooldown","from":"monitor.eligible","to":"monitor.marked","actor":"hub","event":"qualify","outcome":"paced","expect":{"status":"cooldown","retryAfterCooldown":true},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorKnownRefusalKeepsCooldownWithoutUncertainty","via":["test"],"logs":[],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Record a delivered attempt

- **WHEN** the Worker confirms delivery of the fixed input
- **THEN** the Hub reports that it is waiting for new usage data and keeps the previous observation time

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestLinuxUsageMonitorStaleClaude](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.acknowledge","from":"monitor.submitted","to":"monitor.waiting","actor":"hub","event":"receive-receipt","outcome":"awaiting","expect":{"status":"awaiting","loginRequired":false,"submittedCount":1},"source":["code:internal/hub/server/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorStaleClaude","via":["test","worker","api"],"logs":["usage_monitor.prompt@hub-audit"],"paths":["internal/hub/store/usage_monitor_prompt.go"],"equal":[["priorObservation","lastEvidence"]]} -->

#### Scenario: Defer an exhausted or unmeasured account

- **WHEN** a quota window is exhausted or no usable initial reading exists
- **THEN** the Hub withholds the prompt and identifies the condition without charging the account to establish a baseline

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorMeasurementBoundaries](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.capacity","from":"monitor.eligible","to":"monitor.marked","actor":"hub","event":"qualify","outcome":"insufficient","expect":{"inputAttempts":0,"reserved":false},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorMeasurementBoundaries","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Prevent a retry loop after loss of a reply

- **WHEN** delivery is uncertain and the owner deliberately stops and reselects the same monitor
- **THEN** the owner can clear that hold without bypassing the account cooldown or reviving an obsolete revision

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorRearmPreservesAccountCooldown](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.rearm","from":"monitor.waiting","to":"monitor.marked","actor":"owner","event":"reselect","outcome":"paced","expect":{"status":"cooldown","previousRevisionCurrent":false},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorRearmPreservesAccountCooldown","via":["test"],"logs":["usage_monitor.disable@hub-audit","usage_monitor.enable@hub-audit"],"paths":["internal/hub/store/usage_monitor_prompt.go"]} -->

#### Scenario: Stop before writing when the reservation cannot be audited

- **WHEN** the Hub cannot record its reservation in the audit log
- **THEN** the Hub withholds the message and marks the attempt as failed

[Source](../../../../../../internal/hub/server/usage_monitor.go) · [TestUsageMonitorBoundedChecks](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.no-audit","from":"monitor.reserved","to":"monitor.marked","actor":"hub","event":"admit","outcome":"audit-refused","expect":{"status":"failed","writes":0},"source":["code:internal/hub/server/usage_monitor.go","op:send_text","feature:usage.monitor.v1","feature:send_text.agent_only","feature:send_text.submit"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorBoundedChecks","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor_prompt.go"],"noLog":"The sink is unavailable. The observed refusal is the absence of a terminal dispatch and the durable failed status."} -->

#### Scenario: Keep a legacy redraw from rearming a prompt

- **WHEN** a Worker without a matching process-bound source supplies a later cached Claude window
- **THEN** the Hub may defer additional work but the old source cannot establish a paid baseline or release a potentially delivered prompt

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorLegacyRedrawCannotAuthorizeInput](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.legacy-redraw","from":"monitor.waiting","to":"monitor.waiting","actor":"hub","event":"measurement","outcome":"legacy","expect":{"status":"uncertain","additionalPrompts":0},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorLegacyRedrawCannotAuthorizeInput","via":["test"],"logs":[],"paths":["internal/hub/store/usage.go","internal/hub/store/usage_collector.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"A bound provider measurement or owner re-selection can release the hold."} -->

### Requirement: Signal an authentication problem without handling credentials

A monitor SHALL identify a verified login requirement privately to the owner, maintain the warning while evidence is missing, and distinguish unknown status from a positive authentication failure. It SHALL NOT attempt sign-in or report private prompt text, terminal contents or credentials.

#### Scenario: Detect sign-out

- **WHEN** a matching monitored profile positively reports that sign-in is required
- **THEN** the Hub shows the affected Worker and session, suppresses prompting and explains how to restore sign-in

[Source](../../../../../../internal/worker/agent/usage_monitor_linux.go) · [TestLinuxUsageMonitorPrivateOwner](../../../../../../test/e2e/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.sign-out","from":"monitor.checking","to":"monitor.sign-in","actor":"hub","event":"inspect","outcome":"login-required","expect":{"status":"signed_out","loginRequired":true,"terminalInputBytes":0},"source":["code:internal/worker/agent/usage_monitor_linux.go","op:worker_usage","feature:usage.monitor.v1"],"test":"test/e2e/usage_monitor_linux_test.go::TestLinuxUsageMonitorPrivateOwner","via":["test","worker","api"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go","internal/hub/server/usage_monitor.go","internal/hub/store/usage_monitor.go","internal/hub/web/page_usage_monitors.go","internal/worker/agent/usage_accounts.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Avoid guessing on timeout

- **WHEN** the profile probe cannot establish the account status
- **THEN** the Hub defers refresh without manufacturing a sign-out or clearing an earlier confirmed warning

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorSignOutSurvivesBlankAccountAndUnavailableCheck](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.unknown","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"inspect","outcome":"unknown","expect":{"status":"unavailable","warningUnchanged":true},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorSignOutSurvivesBlankAccountAndUnavailableCheck","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/server/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Require the expected account

- **WHEN** the profile reports a different account
- **THEN** the old monitoring authorization cannot send a prompt to the new account

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorChangedProfileRequiresNewDesignation](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.changed","from":"monitor.checking","to":"monitor.held","actor":"hub","event":"inspect","outcome":"replaced","expect":{"nextCheck":0,"willDispatch":false},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorChangedProfileRequiresNewDesignation","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor_linux.go","internal/worker/agent/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Recognize a structured rejection

- **WHEN** the active Claude Code process reports an authentication failure for its current conversation
- **THEN** the typed failure takes precedence over a configured local login and persists through unrelated failures and heartbeats

[Source](../../../../../../internal/worker/store/harness_state.go) · [TestUsageMonitorAuthenticationEvidenceSurvivesOnlyUntilSuccess](../../../../../../internal/worker/store/harness_state_test.go)

<!-- transition {"id":"subscription-monitors.rejected-login","from":"monitor.checking","to":"monitor.sign-in","actor":"worker","event":"project-auth-result","outcome":"rejected","expect":{"authentication":"failed","persistsThroughHeartbeat":true},"source":["code:internal/worker/store/harness_state.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/worker/store/harness_state_test.go::TestUsageMonitorAuthenticationEvidenceSurvivesOnlyUntilSuccess","via":["test"],"logs":[],"paths":["internal/cli/harness_claude.go","internal/worker/agent/usage_monitor.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","absent":["errorDetails","assistantText"]} -->

#### Scenario: Clear an authentication warning

- **WHEN** the Worker verifies the selected account again and any prior structured rejection has a subsequent successful turn
- **THEN** the owner’s warning clears even if local activity still precludes input

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorSignOutSurvivesBlankAccountAndUnavailableCheck](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.recover-login","from":"monitor.sign-in","to":"monitor.marked","actor":"hub","event":"check-again","outcome":"confirmed","expect":{"loginRequired":false,"sameAccountVerified":true},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorSignOutSurvivesBlankAccountAndUnavailableCheck","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/store/harness_state.go","internal/hub/store/usage_monitor_prompt.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result."} -->

#### Scenario: Distinguish a missing account field

- **WHEN** a Codex account response is incomplete or does not require OpenAI authentication
- **THEN** the Worker does not infer a sign-out from that response

[Source](../../../../../../internal/worker/agent/usage_accounts.go) · [TestUsageMonitorCodexNeedsPositiveSignOut](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.missing-login","from":"monitor.sign-in","to":"monitor.sign-in","actor":"worker","event":"inspect-codex","outcome":"inconclusive","expect":{"positiveSignOut":false,"confirmedRecovery":false},"source":["code:internal/worker/agent/usage_accounts.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorCodexNeedsPositiveSignOut","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor_linux.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"The saved warning awaits a positive same-account response."} -->

#### Scenario: Display monitoring state privately

- **WHEN** marked sessions require login or no longer appear on the current page
- **THEN** the owner sees a warning naming the affected session and Worker and can remove a saved choice without enabling a console

[Source](../../../../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorOwnerControlsAndSignInAlert](../../../../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.notice","from":"monitor.sign-in","to":"monitor.sign-in","actor":"owner","event":"read-status","outcome":"notice","expect":{"alertVisible":true,"stopVisible":true,"otherOwnerCanMark":false},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_monitors_test.go::TestUsageMonitorOwnerControlsAndSignInAlert","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css","internal/hub/server/mod_usage.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"Sign in on the Worker or stop monitoring in the Hub."} -->

#### Scenario: Preserve the distinction between rejected and unavailable

- **WHEN** the hook reports a billing, rate limit or service error instead of authentication_failed
- **THEN** the Worker retains no raw provider message and reports no new login requirement from this hook

[Source](../../../../../../internal/cli/harness_claude.go) · [TestClaudeStopFailureProjectsOnlyTypedAuthentication](../../../../../../internal/cli/harness_claude_test.go)

<!-- transition {"id":"subscription-monitors.typed-failure","from":"monitor.checking","to":"monitor.checking","actor":"worker","event":"project-auth-result","outcome":"unrelated","expect":{"authenticationRejected":false},"source":["code:internal/cli/harness_claude.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/cli/harness_claude_test.go::TestClaudeStopFailureProjectsOnlyTypedAuthentication","via":["test"],"logs":[],"paths":["internal/worker/store/harness_state.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","absent":["rawDiagnostic"],"stay":"Check the current profile independently of unrelated failures."} -->

#### Scenario: Give the current profile precedence

- **WHEN** a prior unresolved authentication failure is still on record and the selected profile explicitly reports a logout or a different account
- **THEN** the Worker reports the current sign-out or replacement and does not clear a prior rejection merely because a saved login exists

[Source](../../../../../../internal/worker/agent/usage_monitor.go) · [TestUsageMonitorTmux](../../../../../../internal/worker/agent/usage_monitor_linux_test.go)

<!-- transition {"id":"subscription-monitors.auth-precedence","from":"monitor.checking","to":"monitor.checking","actor":"worker","event":"reconcile-login","outcome":"native-first","expect":{"logoutRecognized":true,"replacementRecognized":true},"source":["code:internal/worker/agent/usage_monitor.go","op:worker_usage","feature:usage.monitor.v1"],"test":"internal/worker/agent/usage_monitor_linux_test.go::TestUsageMonitorTmux","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_monitor_linux.go","internal/worker/store/harness_state.go"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"The Hub can now apply the typed login or replacement disposition."} -->

#### Scenario: Explain a retired selection

- **WHEN** authentication was previously required but that session has ended, changed or been suspended on restore
- **THEN** the Hub offers removal or re-selection instead of asking the owner to sign in to a retired session

[Source](../../../../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorRetiredSelectionDoesNotAskForSignIn](../../../../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.retired-selection","from":"monitor.held","to":"monitor.held","actor":"owner","event":"read-status","outcome":"remove-or-reselect","expect":{"signInRequest":false,"selectionRemovable":true},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_monitors_test.go::TestUsageMonitorRetiredSelectionDoesNotAskForSignIn","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html"],"noLog":"The monitor stores a closed disposition. No terminal text or provider diagnostic is part of the monitor result.","stay":"The owner can remove this designation before marking a new session."} -->
