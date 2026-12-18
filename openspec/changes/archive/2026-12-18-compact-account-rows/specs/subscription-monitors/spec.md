## MODIFIED Requirements

### Requirement: Confirm a recovered selection without sharing its terminal

The Hub SHALL suspend operations during temporary loss of a session or its process proof. The owner MAY activate a verified current selection using its exact revision. An owner MAY authorize a fixed private Claude refresh independently of automatic maintenance. No upgrade or observation alone SHALL create that authority. A different identified account or an unrelated session MUST NOT inherit a selection.

#### Scenario: Defer a monitor during a brief omission

- **WHEN** a complete scan omits a session with a verified start time but no explicit stop
- **THEN** the Hub blocks input and maintenance for up to two monitor intervals while awaiting the identical incarnation. A sustained absence or confirmed end retires it

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorInferredSessionAbsence](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.absent-session-grace","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"defer-unseen-session","outcome":"await-return","expect":{"graceSeconds":600,"effectWhileMissing":false},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorInferredSessionAbsence","via":["test"],"logs":[],"paths":["internal/hub/store/usage.go","internal/hub/store/usage_maintenance.go","internal/hub/store/usage_monitor_prompt.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Preserve an active choice during a process lookup gap

- **WHEN** a known harness temporarily loses its process proof
- **THEN** neither updates nor refresh can run. The Hub preserves the selection and waits for current evidence

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorWaitsForCurrentBinding](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.wait-process-proof","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"inspect-monitor-binding","outcome":"waiting","expect":{"status":"unavailable","newBindingAssumed":false},"source":["code:internal/hub/store/usage_monitor.go","op:worker_usage"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorWaitsForCurrentBinding","via":["test"],"logs":[],"paths":["internal/hub/store/usage_maintenance.go","internal/hub/store/usage_monitor_prompt.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Allow explicit confirmation after process recovery

- **WHEN** the owner confirms a current process on a previously unbound selection of the same verified subscription
- **THEN** the Hub rechecks the account and session, rotates the revision and keeps automatic maintenance off

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorResumeFirstBinding](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.first-binding","from":"hub-usage.usage-visible","to":"monitor.marked","actor":"owner","event":"confirm-first-process","outcome":"bound","expect":{"autoUpdate":false,"revisionChanged":true},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorResumeFirstBinding","via":["test"],"logs":["usage_monitor.resume@hub-audit"],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/server/usage_monitor.go"]} -->

#### Scenario: Distinguish a returned original from a reused name

- **WHEN** an older Hub retired a selection after a session disappeared and the current process is verified again
- **THEN** an owner can review the surviving process with its original subscription and start evidence. A different process on a formerly ended session or a stale submission cannot reactivate it

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorResumeFencesSelection](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.returned-process","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"confirm-returned-process","outcome":"original-required","expect":{"oldRevisionReplay":false,"changedIncarnationAccepted":false},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorResumeFencesSelection","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/server/usage_monitor.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Choose the first verified account on an anonymous monitor

- **WHEN** an owner selects the current subscription shown beside an earlier stopped session that never proved an account
- **THEN** the Hub requires the displayed current identity, recent Worker scan, matching session and revision. It preserves any uncertain prompt hold and rejects a different account or replay

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorSelectFirstVerifiedAccount](../../../../../../internal/hub/store/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.first-subscription","from":"hub-usage.usage-visible","to":"monitor.marked","actor":"owner","event":"confirm-first-subscription","outcome":"selected","expect":{"verifiedLabelRequired":true,"otherAccountAccepted":false,"autoUpdate":false},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}"],"test":"internal/hub/store/usage_monitor_test.go::TestUsageMonitorSelectFirstVerifiedAccount","via":["test"],"logs":["usage_monitor.resume@hub-audit"],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/web/templates/usage.html","internal/hub/server/usage_monitor.go"]} -->

#### Scenario: Upgrade older selections without private paid input

- **WHEN** a saved selection with an existing update preference is migrated
- **THEN** its selection and update preference persist. Private prompt permission starts off

[Source](../../../../../../internal/hub/store/migrations/0069_usage_private_prompt.sql) · [TestUsageMonitorPrivatePromptMigration](../../../../../../internal/hub/store/usage_monitor_private_test.go)

<!-- transition {"id":"subscription-monitors.legacy-private-default","from":"monitor.marked","to":"monitor.marked","actor":"hub","event":"upgrade-monitor-permissions","outcome":"no-new-grant","expect":{"privatePrompt":false,"updatePreferencePreserved":true},"source":["code:internal/hub/store/migrations/0069_usage_private_prompt.sql","migration:hub/0069_usage_private_prompt"],"test":"internal/hub/store/usage_monitor_private_test.go::TestUsageMonitorPrivatePromptMigration","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Scope private refresh to the chosen Claude monitor

- **WHEN** an owner reviews the fixed refresh behavior and chooses an eligible Claude subscription on a compatible Worker
- **THEN** a new or reviewed selection records only the private refresh scope on that session. An anonymous profile, passive endpoint or different login cannot receive it

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorPrivatePromptSelection](../../../../../../internal/hub/store/usage_monitor_private_test.go)

<!-- transition {"id":"subscription-monitors.private-selection","from":"hub-usage.usage-visible","to":"monitor.marked","actor":"owner","event":"select-private-refresh","outcome":"bound-approval","expect":{"privatePrompt":true,"automaticUpdateGranted":false},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}","feature:usage.monitor.private.v1","feature:usage.monitor.v1","migration:hub/0069_usage_private_prompt"],"test":"internal/hub/store/usage_monitor_private_test.go::TestUsageMonitorPrivatePromptSelection","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/page_usage_monitors.go","internal/hub/server/usage_monitor.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test."} -->

#### Scenario: Keep the update preference while allowing a private refresh

- **WHEN** the owner chooses Allow Haiku on a verified active read-only Claude monitor with a current revision and no in-flight work
- **THEN** the Hub preserves the independent update setting, check history, prompt holds and cooldowns. Only the confirmed selection receives the new permission and revision

[Source](../../../../../../internal/hub/store/usage_monitor.go) · [TestUsageMonitorAllowPrivateRefreshOnActiveSelection](../../../../../../internal/hub/store/usage_monitor_private_test.go)

<!-- transition {"id":"subscription-monitors.extend-legacy-selection","from":"monitor.marked","to":"monitor.marked","actor":"owner","event":"allow-existing-refresh","outcome":"allowed","expect":{"revisionChanged":true,"maintenanceChanged":false,"holdReleased":false},"source":["code:internal/hub/store/usage_monitor.go","op:usage_monitor_set","web:POST /usage/{action}","feature:usage.monitor.private.v1","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_monitor_private_test.go::TestUsageMonitorAllowPrivateRefreshOnActiveSelection","via":["test"],"logs":["usage_monitor.resume@hub-audit"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/page_usage_monitors.go","internal/hub/server/usage_monitor.go"],"stay":"Retain the current context for a later verified request."} -->

#### Scenario: Remove private prompt authority on retirement

- **WHEN** the monitor is retired or restored from backup
- **THEN** its previous private refresh permission expires. An ordinary update preference cannot re-enable it

[Source](../../../../../../internal/hub/store/migrations/0069_usage_private_prompt.sql) · [TestUsageMonitorPrivatePromptLifecycle](../../../../../../internal/hub/store/usage_monitor_private_test.go)

<!-- transition {"id":"subscription-monitors.withdraw-private-selection","from":"monitor.marked","to":"hub-usage.usage-visible","actor":"hub","event":"withdraw-private-refresh","outcome":"permission-revoked","expect":{"privatePrompt":false},"source":["code:internal/hub/store/migrations/0069_usage_private_prompt.sql","migration:hub/0069_usage_private_prompt"],"test":"internal/hub/store/usage_monitor_private_test.go::TestUsageMonitorPrivatePromptLifecycle","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor.go","internal/hub/store/usage_maintenance.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test."} -->

#### Scenario: Show the next valid owner action in the session row

- **WHEN** the owner compares active, missing, verified, unverified and stopped selections
- **THEN** the row offers Resume managing, Manage this account or the separate update control as appropriate. The native login is visible. A retired selection that cannot be recovered shows the reason

[Source](../../../../../../internal/hub/web/page_usage_monitors.go) · [TestMonitorPrivateActionsAndRecovery](../../../../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.monitor-actions","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"review-session-actions","outcome":"current-authority","expect":{"crossAccountResume":false,"activeUpdateVisible":true},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage"],"test":"internal/hub/web/page_usage_monitors_test.go::TestMonitorPrivateActionsAndRecovery","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Recover the original monitor when its session falls on another results page

- **WHEN** a private monitor view would omit the live session because the candidate list has more than one page
- **THEN** the Hub resolves up to four owned live session records from its store. A focused review takes priority. A different incarnation with an identical name cannot supply the process or grant

[Source](../../../../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorPaginatedSavedSelections](../../../../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.monitor-session-pagination","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"review-paginated-selection","outcome":"exact-identity","expect":{"maximumLookups":4,"unpaginatedLookups":0,"substitutionAccepted":false},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_monitors_test.go::TestUsageMonitorPaginatedSavedSelections","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Explain the Codex restart boundary before opt-in

- **WHEN** the owner compares an active Codex selection with its harness update setting off
- **THEN** Details explains that only a dedicated reader restarts automatically. An installed update cannot claim that a conversation restarted

[Source](../../../../../../internal/hub/web/templates/usage.html) · [TestMonitorShowsCodexRestartBoundaryBeforeOptIn](../../../../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.codex-restart-disclosure","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"inspect-codex-updates","outcome":"handoff-disclosed","expect":{"ordinaryConversationRestarted":false,"privateClaudePromptOffered":false},"source":["code:internal/hub/web/templates/usage.html","web:GET /usage"],"test":"internal/hub/web/page_usage_monitors_test.go::TestMonitorShowsCodexRestartBoundaryBeforeOptIn","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/web/static/usage.css"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Keep monitor and maintenance choices distinct

- **WHEN** the owner extends an older read-only subscription selection with Allow Haiku
- **THEN** the form submits only the reviewed identity and prompt permission. The saved update setting does not change

[Source](../../../../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorAllowRefreshPreservesUpdates](../../../../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.review-read-only","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"allow-private-form","outcome":"independent-choice","expect":{"updateFieldSent":false,"privatePrompt":true},"source":["code:internal/hub/web/page_usage_monitors.go","web:POST /usage/{action}"],"test":"internal/hub/web/page_usage_monitors_test.go::TestUsageMonitorAllowRefreshPreservesUpdates","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

### Requirement: Compare saved settings and actual monitor outcomes

The Hub SHALL present the owner’s session choices in one list with a direct management action and a separate automatic update choice. It MUST distinguish a saved preference from the result. Routine activity belongs in Details. A new private paid permission MUST require a separate explicit choice.

#### Scenario: Compare four saved monitors

- **WHEN** the owner sees three paused verified sessions and one active monitor with a blocked update
- **THEN** the Hub distinguishes managed and paused rows, offers one resume action for eligible selections and keeps an update failure visible. Secondary group actions remain available

[Source](../../../../../../internal/hub/web/usage_monitor_status.go) · [TestMonitorDashboardDistinguishesIntentAndOutcome](../../../../../../internal/hub/web/usage_monitor_status_test.go)

<!-- transition {"id":"subscription-monitors.monitor-rows","actor":"owner","event":"compare-monitor-jobs","outcome":"comparable","expect":{"active":1,"paused":3,"updateControls":4},"source":["code:internal/hub/web/usage_monitor_status.go","web:GET /usage","op:usage_list"],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"test":"internal/hub/web/usage_monitor_status_test.go::TestMonitorDashboardDistinguishesIntentAndOutcome","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["comparable","explained"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Explain incomplete updates

- **WHEN** an opted-in harness reports an incompatible layout, policy or launch configuration
- **THEN** the row gives the issue separately from the checkbox. Details describes the supported next action and the result of the last attempt

[Source](../../../../../../internal/hub/web/usage_monitor_status.go) · [TestMonitorMaintenanceExplainsBlockedPreferences](../../../../../../internal/hub/web/usage_monitor_status_test.go)

<!-- transition {"id":"subscription-monitors.monitor-reasons","actor":"owner","event":"compare-monitor-jobs","outcome":"explained","expect":{"rawCommand":false,"actionableHelp":true},"source":["code:internal/hub/web/usage_monitor_status.go","web:GET /usage","op:usage_list"],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"test":"internal/hub/web/usage_monitor_status_test.go::TestMonitorMaintenanceExplainsBlockedPreferences","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["comparable","explained"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->
