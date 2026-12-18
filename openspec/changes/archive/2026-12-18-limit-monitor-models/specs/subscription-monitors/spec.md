## MODIFIED Requirements

### Requirement: Treat detached Claude measurements as quota evidence

A current native Claude account measurement SHALL participate in subscription monitoring for the identical account. Missing, rejected and cached replies MUST NOT advance the quota watermark or independently authorize a prompt. Any permitted fallback MUST use the isolated model check and remain subject to its own authorization.

#### Scenario: Read eligible Claude quota without preparing a prompt

- **WHEN** a compatible current Claude profile returns verified detached subscription windows on its account lease
- **THEN** the Hub can use the actual measurement and its provider time without issuing terminal input or changing the console grant

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn](../../../../../../test/e2e/usage_claude_quota_linux_test.go)

<!-- transition {"id":"subscription-monitors.claude-nonconsole-quota","from":"monitor.checking","to":"monitor.marked","actor":"hub","event":"record-detached-quota","outcome":"measured","expect":{"freshQuotaAvailable":true,"consoleCaptureDenied":true,"turnsSent":0},"source":["code:internal/hub/store/usage_monitor_prompt.go","op:worker_usage","feature:usage.claude_quota.v1","feature:usage.monitor.v1"],"test":"test/e2e/usage_claude_quota_linux_test.go::TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn","via":["test","worker","api"],"logs":[],"paths":["internal/hub/server/usage_collection.go","internal/hub/store/usage_collector.go","internal/worker/agent/usage_claude_quota.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Keep an identical detached reply from advancing the monitor watermark

- **WHEN** a later Claude query repeats the same canonical window values from the same account and plan
- **THEN** the Hub preserves the earlier measurement time. The cached reply cannot substitute for a new observation

[Source](../../../../../../internal/hub/store/usage_collector.go) · [TestClaudeQuotaLeaseAndFreshness](../../../../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"subscription-monitors.claude-cached-watermark","from":"monitor.waiting","to":"monitor.waiting","actor":"hub","event":"record-detached-quota","outcome":"cached","expect":{"measurementTimeAdvanced":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1","feature:usage.monitor.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeQuotaLeaseAndFreshness","via":["test"],"logs":[],"paths":["internal/hub/store/usage_monitor_prompt.go","internal/hub/store/usage_claude.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"Only changed verified provider evidence or existing owner actions can release a held prompt."} -->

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
- **THEN** the row offers Resume monitoring, Select account or the separate update control as appropriate. Missing process or account evidence has a visible reason

[Source](../../../../../../internal/hub/web/page_usage_monitors.go) · [TestMonitorPrivateActionsAndRecovery](../../../../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.monitor-actions","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"review-session-actions","outcome":"current-authority","expect":{"crossAccountResume":false,"activeUpdateVisible":true},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage"],"test":"internal/hub/web/page_usage_monitors_test.go::TestMonitorPrivateActionsAndRecovery","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Recover the original monitor when its session falls on another results page

- **WHEN** a private monitor view would omit the live session because the candidate list has more than one page
- **THEN** the Hub resolves up to four owned live session records from its store. A focused review takes priority. A different incarnation with an identical name cannot supply the process or grant

[Source](../../../../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorPaginatedSavedSelections](../../../../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.monitor-session-pagination","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"review-paginated-selection","outcome":"exact-identity","expect":{"maximumLookups":4,"unpaginatedLookups":0,"substitutionAccepted":false},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_monitors_test.go::TestUsageMonitorPaginatedSavedSelections","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Explain the Codex restart boundary before opt-in

- **WHEN** the owner compares an active Codex selection with its harness update setting off
- **THEN** the row explains that only a dedicated reader restarts automatically. An installed update cannot claim that a conversation restarted

[Source](../../../../../../internal/hub/web/templates/usage.html) · [TestMonitorShowsCodexRestartBoundaryBeforeOptIn](../../../../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.codex-restart-disclosure","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"inspect-codex-updates","outcome":"handoff-disclosed","expect":{"ordinaryConversationRestarted":false,"privateClaudePromptOffered":false},"source":["code:internal/hub/web/templates/usage.html","web:GET /usage"],"test":"internal/hub/web/page_usage_monitors_test.go::TestMonitorShowsCodexRestartBoundaryBeforeOptIn","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/web/static/usage.css"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Keep monitor and maintenance choices distinct

- **WHEN** the owner extends an older read-only subscription selection with Allow Haiku
- **THEN** the form submits only the reviewed identity and prompt permission. The saved update setting does not change

[Source](../../../../../../internal/hub/web/page_usage_monitors.go) · [TestUsageMonitorAllowRefreshPreservesUpdates](../../../../../../internal/hub/web/page_usage_monitors_test.go)

<!-- transition {"id":"subscription-monitors.review-read-only","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"allow-private-form","outcome":"independent-choice","expect":{"updateFieldSent":false,"privatePrompt":true},"source":["code:internal/hub/web/page_usage_monitors.go","web:POST /usage/{action}"],"test":"internal/hub/web/page_usage_monitors_test.go::TestUsageMonitorAllowRefreshPreservesUpdates","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

## ADDED Requirements

### Requirement: Compare saved settings and actual monitor outcomes

The Hub SHALL show active and paused counts, distinguish an update preference from its result and offer an explicit resume with optional updates for each eligible saved monitor. It MUST distinguish native checks, private Haiku permission and a blocked installation.

#### Scenario: Compare four saved monitors

- **WHEN** the owner sees three paused verified sessions and one active monitor with a blocked update
- **THEN** the Hub distinguishes the active and paused rows, offers a direct update choice for all four and keeps a blocked result visible

[Source](../../../../../../internal/hub/web/usage_monitor_status.go) · [TestMonitorDashboardDistinguishesIntentAndOutcome](../../../../../../internal/hub/web/usage_monitor_status_test.go)

<!-- transition {"id":"subscription-monitors.monitor-rows","actor":"owner","event":"compare-monitor-jobs","outcome":"comparable","expect":{"active":1,"paused":3,"updateControls":4},"source":["code:internal/hub/web/usage_monitor_status.go","web:GET /usage","op:usage_list"],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"test":"internal/hub/web/usage_monitor_status_test.go::TestMonitorDashboardDistinguishesIntentAndOutcome","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["comparable","explained"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Explain incomplete updates

- **WHEN** an opted-in harness reports an incompatible layout, policy or launch configuration
- **THEN** the row distinguishes the blocked result from a disabled preference and Details describes the supported next action

[Source](../../../../../../internal/hub/web/usage_monitor_status.go) · [TestMonitorMaintenanceExplainsBlockedPreferences](../../../../../../internal/hub/web/usage_monitor_status_test.go)

<!-- transition {"id":"subscription-monitors.monitor-reasons","actor":"owner","event":"compare-monitor-jobs","outcome":"explained","expect":{"rawCommand":false,"actionableHelp":true},"source":["code:internal/hub/web/usage_monitor_status.go","web:GET /usage","op:usage_list"],"paths":["internal/hub/web/page_usage_monitors.go","internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"test":"internal/hub/web/usage_monitor_status_test.go::TestMonitorMaintenanceExplainsBlockedPreferences","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["comparable","explained"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

### Requirement: Apply explicit settings to several saved sessions

A signed-in owner SHALL be able to resume verified saved sessions with or without automatic updates and enable updates on current active sessions. A selection MUST carry the displayed Worker, session, subscription, binding and saved revision. The Hub SHALL validate the request before dispatch, commit each selection independently and report partial results. A bulk action MUST NOT grant new private refresh permission.

#### Scenario: Bind an action to the displayed process

- **WHEN** a saved row can resume on the same verified subscription
- **THEN** the submitted tuple names the displayed live binding. Anonymous first-account choices stay individual

[Source](../../../../../../internal/hub/web/usage_monitor_group.go) · [TestUsageSavedMonitorTargetUsesExactBinding](../../../../../../internal/hub/web/usage_monitor_group_test.go)

<!-- transition {"id":"subscription-monitors.group-selection","actor":"owner","event":"apply-saved-selection","outcome":"verified","expect":{"reviewed":true},"source":["code:internal/hub/web/usage_monitor_group.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/ops/usage_monitor.go"],"test":"internal/hub/web/usage_monitor_group_test.go::TestUsageSavedMonitorTargetUsesExactBinding","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["verified","invalid","bounded","partial","scoped"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Validate the request before any change

- **WHEN** a list mixes incompatible actions, duplicates a target or crosses the selected Worker filter
- **THEN** the complete submission is rejected before any row changes

[Source](../../../../../../internal/hub/web/usage_monitor_group.go) · [TestUsageSavedMonitorApplyRejectsMixedOrMalformedSelections](../../../../../../internal/hub/web/usage_monitor_group_test.go)

<!-- transition {"id":"subscription-monitors.group-input","actor":"owner","event":"apply-saved-selection","outcome":"invalid","expect":{"changes":0},"source":["code:internal/hub/web/usage_monitor_group.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/ops/usage_monitor.go"],"test":"internal/hub/web/usage_monitor_group_test.go::TestUsageSavedMonitorApplyRejectsMixedOrMalformedSelections","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["verified","invalid","bounded","partial","scoped"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Limit a group operation

- **WHEN** the owner submits 50 or more selections
- **THEN** the Hub accepts the 50-row boundary and refuses a longer list

[Source](../../../../../../internal/hub/web/usage_monitor_group.go) · [TestUsageSavedMonitorApplyFiftyTargetLimit](../../../../../../internal/hub/web/usage_monitor_group_test.go)

<!-- transition {"id":"subscription-monitors.group-bound","actor":"owner","event":"apply-saved-selection","outcome":"bounded","expect":{"limit":50},"source":["code:internal/hub/web/usage_monitor_group.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/ops/usage_monitor.go"],"test":"internal/hub/web/usage_monitor_group_test.go::TestUsageSavedMonitorApplyFiftyTargetLimit","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["verified","invalid","bounded","partial","scoped"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Report mixed outcomes

- **WHEN** some valid saved rows change while others return a conflict or denial
- **THEN** only confirmed changes count. A scoped reload preserves the visible conflict notice without exposing private error details

[Source](../../../../../../internal/hub/web/usage_monitor_group.go) · [TestUsageSavedMonitorApplyReportsPartialResults](../../../../../../internal/hub/web/usage_monitor_group_test.go)

<!-- transition {"id":"subscription-monitors.group-result","actor":"owner","event":"apply-saved-selection","outcome":"partial","expect":{"confirmed":2,"submitted":5,"privatePromptGranted":false},"source":["code:internal/hub/web/usage_monitor_group.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/ops/usage_monitor.go"],"test":"internal/hub/web/usage_monitor_group_test.go::TestUsageSavedMonitorApplyReportsPartialResults","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["verified","invalid","bounded","partial","scoped"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Preserve the acting viewer and filter

- **WHEN** a native form is submitted or an acting administrator tries to manage saved rows
- **THEN** the ordinary form returns to its Worker and an acting session cannot submit monitoring changes

[Source](../../../../../../internal/hub/web/usage_monitor_group.go) · [TestUsageSavedMonitorApplyNativeRedirectAndDeniedScope](../../../../../../internal/hub/web/usage_monitor_group_test.go)

<!-- transition {"id":"subscription-monitors.group-viewer","actor":"owner","event":"apply-saved-selection","outcome":"scoped","expect":{"actAs":false,"keepsFilter":true},"source":["code:internal/hub/web/usage_monitor_group.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/ops/usage_monitor.go"],"test":"internal/hub/web/usage_monitor_group_test.go::TestUsageSavedMonitorApplyNativeRedirectAndDeniedScope","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["verified","invalid","bounded","partial","scoped"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Resume and enable updates together

- **WHEN** the owner selects a current verified row with updates
- **THEN** the Hub applies that choice in one audited transaction and preserves refresh holds, cooldowns and neighboring selections

[Source](../../../../../../internal/hub/store/usage_monitor_saved.go) · [TestSetSavedUsageMonitorResumeAndUpdate](../../../../../../internal/hub/store/usage_monitor_saved_test.go)

<!-- transition {"id":"subscription-monitors.saved-atomic","actor":"owner","event":"commit-saved-monitor","outcome":"changed","expect":{"privateEscalation":false,"atomic":true},"source":["code:internal/hub/store/usage_monitor_saved.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/store/usage_maintenance.go","internal/hub/store/usage_monitor.go","internal/ops/usage_monitor.go"],"test":"internal/hub/store/usage_monitor_saved_test.go::TestSetSavedUsageMonitorResumeAndUpdate","via":["test"],"logs":["usage_monitor.resume_and_update@hub-audit"],"requires":["changed","refused","routed","closed"],"from":"monitor.marked","to":"monitor.marked","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Refuse an unseen replacement

- **WHEN** the displayed identity or revision has changed, the Worker is no longer authorized, or the row was withdrawn
- **THEN** neither setting can be inherited or recreated from the submitted tuple

[Source](../../../../../../internal/hub/store/usage_monitor_saved.go) · [TestSetSavedUsageMonitorFencesTargetsAndPermissions](../../../../../../internal/hub/store/usage_monitor_saved_test.go)

<!-- transition {"id":"subscription-monitors.saved-conflict","actor":"owner","event":"commit-saved-monitor","outcome":"refused","expect":{"inherited":false},"source":["code:internal/hub/store/usage_monitor_saved.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/store/usage_maintenance.go","internal/hub/store/usage_monitor.go","internal/ops/usage_monitor.go"],"test":"internal/hub/store/usage_monitor_saved_test.go::TestSetSavedUsageMonitorFencesTargetsAndPermissions","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["changed","refused","routed","closed"],"from":"monitor.marked","to":"monitor.marked","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Authorize and wake the correct job

- **WHEN** the selection is submitted to the Hub operation
- **THEN** the operation accepts only a current browser owner and compatible online Worker. The Hub audits the choice in the same transaction and wakes the applicable schedulers

[Source](../../../../../../internal/hub/store/usage_monitor_saved.go) · [TestUsageMonitorHTTPSavedActions](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.saved-auth","actor":"owner","event":"commit-saved-monitor","outcome":"routed","expect":{"browserOwner":true,"activeWorker":true},"source":["code:internal/hub/store/usage_monitor_saved.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/store/usage_maintenance.go","internal/hub/store/usage_monitor.go","internal/ops/usage_monitor.go"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorHTTPSavedActions","via":["test"],"logs":["usage_monitor.resume_and_update@hub-audit"],"requires":["changed","refused","routed","closed"],"from":"monitor.marked","to":"monitor.marked","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Validate single-row intent

- **WHEN** a saved action is combined with an ambiguous or additional permission
- **THEN** the typed validator refuses intent beyond resuming or enabling updates on that selected row

[Source](../../../../../../internal/hub/store/usage_monitor_saved.go) · [TestSavedUsageMonitorStrictChoices](../../../../../../internal/ops/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.saved-vocabulary","actor":"owner","event":"commit-saved-monitor","outcome":"closed","expect":{"allowPrivatePrompt":false},"source":["code:internal/hub/store/usage_monitor_saved.go","op:usage_monitor_set","web:POST /usage/{action}"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/store/usage_maintenance.go","internal/hub/store/usage_monitor.go","internal/ops/usage_monitor.go"],"test":"internal/ops/usage_monitor_test.go::TestSavedUsageMonitorStrictChoices","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["changed","refused","routed","closed"],"from":"monitor.marked","to":"monitor.marked","stay":"Allow only the next action under the current selection and authority."} -->

### Requirement: Wait for a proven restart without inheriting a different process

The Hub MUST pause both jobs during an acknowledged restart until the expected successor is visible. A late observation of the exact preceding process SHALL be tolerated for a maximum of five minutes. A different account, unrelated process, actual stop, expiry or withdrawal MUST NOT acquire the pending authority.

#### Scenario: Await the verified successor

- **WHEN** the Worker has verified the new process but the Hub still has the preceding inventory
- **THEN** the Hub holds dispatch until the exact successor arrives, then preserves the original nomination and its independent permissions

[Source](../../../../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceWaitsForVerifiedHandoffInventory](../../../../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.restart-confirm","actor":"hub","event":"reconcile-restart","outcome":"confirmed","expect":{"graceSeconds":300,"verifiedReplacement":true},"source":["code:internal/hub/store/usage_maintenance.go","migration:hub/0070_usage_monitor_handoff","scheduler:usage_maintenance"],"paths":["internal/hub/store/usage_monitor.go","internal/hub/store/migrations/0070_usage_monitor_handoff.sql","internal/hub/web/page_usage_monitors.go"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceWaitsForVerifiedHandoffInventory","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["confirmed","retired"],"from":"maintenance.selected","to":"maintenance.selected","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Retire incompatible or expired handoffs

- **WHEN** the prior binding persists to the deadline, another process or account appears, or the selection is withdrawn or restored
- **THEN** no unexpected process can obtain the prior permissions. Disabling maintenance alone cannot authorize a second update

[Source](../../../../../../internal/hub/store/usage_maintenance.go) · [TestUsageMaintenanceWaitsForVerifiedHandoffInventory](../../../../../../internal/hub/store/usage_maintenance_test.go)

<!-- transition {"id":"subscription-monitors.restart-fence","actor":"hub","event":"reconcile-restart","outcome":"retired","expect":{"unverifiedAdoption":false},"source":["code:internal/hub/store/usage_maintenance.go","migration:hub/0070_usage_monitor_handoff","scheduler:usage_maintenance"],"paths":["internal/hub/store/usage_monitor.go","internal/hub/store/migrations/0070_usage_monitor_handoff.sql","internal/hub/web/page_usage_monitors.go"],"test":"internal/hub/store/usage_maintenance_test.go::TestUsageMaintenanceWaitsForVerifiedHandoffInventory","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["confirmed","retired"],"from":"maintenance.selected","to":"maintenance.selected","stay":"Allow only the next action under the current selection and authority."} -->

### Requirement: Keep the quota collector independent of model delivery

The Hub SHALL handle native no-turn success, a skipped model and possible delivery separately. An eligible measurement request MUST use the existing collector, lease and provider schedule. It MUST NOT invent usage from a model receipt.

#### Scenario: Reconcile an eligible native account

- **WHEN** a verified native no-turn response or successful isolated turn can be followed by a regular read
- **THEN** the Hub requests the current eligible collector without moving a passive source or shortening a lease or provider cooldown

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestMonitorRechecksOnlyAnEligibleNativeCollector](../../../../../../internal/hub/store/usage_monitor_model_test.go)

<!-- transition {"id":"subscription-monitors.native-recheck","actor":"hub","event":"settle-isolated-check","outcome":"eligible","expect":{"inferredReading":false,"providerCooldown":true},"source":["code:internal/hub/store/usage_monitor_prompt.go","feature:usage.monitor.model.v1","op:send_text"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/store/usage_monitor_model_test.go::TestMonitorRechecksOnlyAnEligibleNativeCollector","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["eligible","classified"],"from":"monitor.waiting","to":"monitor.waiting","stay":"Allow only the next action under the current selection and authority."} -->

#### Scenario: Distinguish a refused turn from uncertain delivery

- **WHEN** an isolated operation reports no send, a possible send or a positive receipt
- **THEN** the scheduler accepts only known reason codes, retains uncertain holds and does not infer a balance from a reply

[Source](../../../../../../internal/hub/store/usage_monitor_prompt.go) · [TestUsageMonitorDeliveryEvidence](../../../../../../internal/hub/server/usage_monitor_test.go)

<!-- transition {"id":"subscription-monitors.model-receipt","actor":"hub","event":"settle-isolated-check","outcome":"classified","expect":{"unconfirmedHeld":true},"source":["code:internal/hub/store/usage_monitor_prompt.go","feature:usage.monitor.model.v1","op:send_text"],"paths":["internal/hub/server/usage_monitor.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/server/usage_monitor_test.go::TestUsageMonitorDeliveryEvidence","via":["test"],"logs":[],"noLog":"This check reads the scoped result or exercises a local refusal. It adds no separate log record.","requires":["eligible","classified"],"from":"monitor.waiting","to":"monitor.waiting","stay":"Allow only the next action under the current selection and authority."} -->
