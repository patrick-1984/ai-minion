## MODIFIED Requirements

### Requirement: Distinguish usage actions and identities

The Hub SHALL present comparable Usage rows and distinguish subscription monitoring, native account identity and bucket assignment by name. Authorized readers SHALL retain existing filtering, sorting, secondary details and bucket actions. Automatic list refresh MUST preserve in-progress selections and edits.

#### Scenario: Distinguish the logged-in provider from the Hub owner and alias

- **WHEN** an authorized browser reads usage for sessions with a verified native subscription account, an unverified profile, or an account display alias
- **THEN** session and monitoring rows show the exact harness and verified login where known. An unresolved login is unknown. A renamed account row keeps the verified login in Details. Neither a custom name nor a Hub owner supplies the native identity

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageTablesSeparateNativeAccountsAndBucketActions](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.native-label-display","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"member","event":"read-session-identity","outcome":"native-or-unknown","expect":{"nativeLabelPresent":true,"aliasUsedAsNative":false,"ownerUsedAsNative":false,"unknownExplicit":true},"source":["code:internal/hub/web/page_usage.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageTablesSeparateNativeAccountsAndBucketActions","via":["test","browser"],"logs":[],"paths":["internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/web/page_usage_monitors.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep nomination outside the bucket selection workflow

- **WHEN** an owner moves between Sessions, Accounts and Subscription monitors
- **THEN** the menu exposes Subscription monitors by name. Saved monitors and eligible candidates appear in their own rows without bucket checkboxes or a second confirmation for marking

[Source](../../../internal/hub/web/page_usage_monitors.go) · [TestUsageTablesSeparateNativeAccountsAndBucketActions](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.monitor-view-navigation","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"open-monitor-view","outcome":"independent-controls","expect":{"startVisible":true,"nominationHasRequiredTick":false,"bucketModePresentOnMonitors":false},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage","op:usage_monitor_set"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageTablesSeparateNativeAccountsAndBucketActions","via":["test","browser"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Assign accounts to a bucket in their own workflow

- **WHEN** the owner ticks one or more rows on Subscriptions, Accounts or Sessions, whose checkboxes are always shown in the owner's own view
- **THEN** the move bar appears at once with a matching selection count. The owner chooses the destination and applies, or cancels with Cancel or Escape, without a mode button and without changing nominations. A tap anywhere in the checkbox cell toggles that row and never opens Details. With no row ticked the bar is hidden. Each Subscriptions row carries one checkbox for its provider account, however many allowances it shows

[Source](../../../internal/hub/web/static/usage.js) · [TestUsageInteractionScript](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.bucket-mode","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"move-usage-rows","outcome":"counted-batch","expect":{"checkboxesAlwaysVisible":true,"modeButton":false,"barHiddenWithoutTicks":true,"requiresDestination":true,"countMatches":true,"cancelClearsSelection":true},"source":["code:internal/hub/web/static/usage.js","web:GET /usage","web:POST /usage/{action}","op:usage_bucket_set"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageInteractionScript","via":["test","browser"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Translate the explicit unassigned bucket choice

- **WHEN** an owner submits ticked account rows to Unassigned from the move bar of Accounts or Subscriptions
- **THEN** the browser form creates only a bucket assignment operation and retains the view it came from

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageBucketNamedRowMoveDoesNotNominate](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.move-unassigned","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"submit-bucket-move","outcome":"assignment-only","expect":{"assignmentCalls":1,"nominationCalls":0,"displayValueExposed":false},"source":["code:internal/hub/web/page_usage.go","web:POST /usage/{action}","op:usage_bucket_set"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageBucketNamedRowMoveDoesNotNominate","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.js"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep a selection or detail editor through automatic refresh

- **WHEN** a timed read begins while at least one row is ticked for a bucket move or a detail editor opens before the response returns
- **THEN** the page defers replacement and keeps the ticks. It applies deferred data once no row is ticked and no editor is open

[Source](../../../internal/hub/web/static/usage.js) · [TestUsageInteractionScript](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.protect-edit","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"browser","event":"refresh-usage","outcome":"draft-protected","expect":{"selectionPreserved":true,"staleSwapRefused":true,"cancelResumesRead":true},"source":["code:internal/hub/web/static/usage.js","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageInteractionScript","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/ui-extras.js"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Preserve search and focus after a nomination

- **WHEN** the confirmed monitor result moves the session from available to saved rows
- **THEN** the current search remains applied and a missing prior control falls back to the same row instead of focusing another action

[Source](../../../internal/hub/web/static/usage.js) · [TestUsageInteractionScript](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.monitor-focus","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"browser","event":"refresh-usage","outcome":"same-row-focus","expect":{"searchPreserved":true,"usesSameRow":true},"source":["code:internal/hub/web/static/usage.js","web:GET /usage","web:POST /usage/{action}","op:usage_monitor_set"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageInteractionScript","via":["test","browser"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Compare usage in wide and narrow views

- **WHEN** the reader changes screen width or theme
- **THEN** usage is presented in sortable tables with row identities and labelled access to secondary details

[Source](../../../internal/hub/web/templates/usage.html) · [TestUsageTablesSeparateNativeAccountsAndBucketActions](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.responsive-rows","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"member","event":"compare-usage","outcome":"responsive-tables","expect":{"tableRendered":true,"sortable":true,"legacyGridAbsent":true},"source":["code:internal/hub/web/templates/usage.html","web:GET /usage"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageTablesSeparateNativeAccountsAndBucketActions","via":["test","browser"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/static/usage.css"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Show active provider profiles within authorized Worker inventory

- **WHEN** an entitled browser opens the Usage Workers view
- **THEN** the Hub groups current subscription sessions by that Worker and their native harness and account. Missing identity remains unresolved and inventory actions remain separate

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageWorkerShowsVerifiedProfiles](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.worker-profile-rows","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"member","event":"read-worker-inventory","outcome":"profile-summary","expect":{"nativeAccountVisible":true,"ownerUsedAsNative":false},"source":["code:internal/hub/web/page_usage.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageWorkerShowsVerifiedProfiles","via":["test","browser"],"logs":[],"paths":["internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/server/mod_usage.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep Worker inventory profile summaries bounded and scoped

- **WHEN** a read covers several Workers or an account no longer has a current subscription session
- **THEN** only authorized current sessions for that Worker can supply its bounded profile rows, and omitted rows are counted

[Source](../../../internal/hub/store/usage_read.go) · [TestUsageWorkerProfilesAreBoundedCurrentAndWorkerScoped](../../../internal/hub/store/usage_test.go)

<!-- transition {"id":"hub-usage.worker-profile-scope","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"hub","event":"project-worker-inventory","outcome":"bounded-profiles","expect":{"currentOnly":true,"workerLocal":true,"profileListBounded":true,"omittedCountReported":true},"source":["code:internal/hub/store/usage_read.go","op:usage_list"],"test":"internal/hub/store/usage_test.go::TestUsageWorkerProfilesAreBoundedCurrentAndWorkerScoped","via":["test"],"logs":[],"paths":["internal/hub/server/mod_usage.go","internal/ops/hub_usage.go","internal/hub/web/templates/usage.html"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

### Requirement: Open Usage details from the row

A primary click or tap on the noninteractive part of a Usage row with a detail opener SHALL invoke that row's existing panel. The explicit button and table semantics SHALL remain available for keyboard users. Row activation MUST NOT submit a form, change selections or bypass access. Ticked rows SHALL still open their Details.

#### Scenario: Open the current row after sorting or refresh

- **WHEN** a member activates ordinary text or whitespace in a Usage row with a detail button, including a replacement row or while rows are ticked for a bucket move
- **THEN** the associated panel opens once via that row's own button and every tick stays. It retains its keyboard path and its existing close action

[Source](../../../internal/hub/web/static/usage.js) · [TestUsageInteractionScript](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.row-details","actor":"member","event":"activate-usage-row","outcome":"opened","requires":["opened","preserved"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"opensCurrentRow":true,"extraActions":0},"source":["code:internal/hub/web/static/usage.js","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css","internal/hub/web/testdata/usage_table_test.js"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageInteractionScript","via":["test","browser"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Preserve independent actions

- **WHEN** the member selects text, uses a modified click, activates a link, editor, help control, checkbox or checkbox cell, or interacts inside an open panel
- **THEN** only the original interaction applies and no row shortcut is invoked. Rows without a detail action stay inert

[Source](../../../internal/hub/web/static/usage.js) · [TestUsageInteractionScript](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.row-controls","actor":"member","event":"activate-usage-row","outcome":"preserved","requires":["opened","preserved"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"extraActivations":0,"writes":0},"source":["code:internal/hub/web/static/usage.js","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/testdata/usage_table_test.js"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageInteractionScript","via":["test","browser"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->
