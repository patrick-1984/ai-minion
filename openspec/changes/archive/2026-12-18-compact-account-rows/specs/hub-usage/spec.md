## MODIFIED Requirements

### Requirement: Distinguish usage actions and identities

The Hub SHALL present comparable Usage rows and distinguish subscription monitoring, native account identity and bucket assignment by name. Authorized readers SHALL retain existing filtering, sorting, secondary details and bucket actions. Automatic list refresh MUST preserve in-progress selections and edits.

#### Scenario: Distinguish the logged-in provider from the Hub owner and alias

- **WHEN** an authorized browser reads usage for sessions with a verified native subscription account, an unverified profile, or an account display alias
- **THEN** session and monitoring rows show the exact harness and verified login where known. An unresolved login is unknown. A renamed account row keeps the verified login in Details. Neither a custom name nor a Hub owner supplies the native identity

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageTablesSeparateNativeAccountsAndBucketActions](../../../../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.native-label-display","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"member","event":"read-session-identity","outcome":"native-or-unknown","expect":{"nativeLabelPresent":true,"aliasUsedAsNative":false,"ownerUsedAsNative":false,"unknownExplicit":true},"source":["code:internal/hub/web/page_usage.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageTablesSeparateNativeAccountsAndBucketActions","via":["test","browser"],"logs":[],"paths":["internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/web/page_usage_monitors.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep nomination outside the bucket selection workflow

- **WHEN** an owner moves between Sessions, Accounts and Subscription monitors
- **THEN** the menu exposes Subscription monitors by name. Saved monitors and eligible candidates appear in their own rows without bucket checkboxes or a second confirmation for marking

[Source](../../../../../../internal/hub/web/page_usage_monitors.go) · [TestUsageTablesSeparateNativeAccountsAndBucketActions](../../../../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.monitor-view-navigation","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"open-monitor-view","outcome":"independent-controls","expect":{"startVisible":true,"nominationHasRequiredTick":false,"bucketModePresentOnMonitors":false},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage","op:usage_monitor_set"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageTablesSeparateNativeAccountsAndBucketActions","via":["test","browser"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Assign accounts to a bucket in their own workflow

- **WHEN** a user enters Move to bucket on Accounts or Sessions
- **THEN** the user can explicitly choose the destination and rows, see a matching selection count, and apply or cancel without changing nominations

[Source](../../../../../../internal/hub/web/static/usage.js) · [TestUsageInteractionScript](../../../../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.bucket-mode","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"move-usage-rows","outcome":"counted-batch","expect":{"selectionHiddenByDefault":true,"requiresDestination":true,"countMatches":true,"cancelClearsSelection":true},"source":["code:internal/hub/web/static/usage.js","web:GET /usage","web:POST /usage/{action}","op:usage_bucket_set"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageInteractionScript","via":["test","browser"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Translate the explicit unassigned bucket choice

- **WHEN** an owner submits selected account rows to Unassigned in the named batch workflow
- **THEN** the browser form creates only a bucket assignment operation and retains the Accounts view

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageBucketNamedRowMoveDoesNotNominate](../../../../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.move-unassigned","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"submit-bucket-move","outcome":"assignment-only","expect":{"assignmentCalls":1,"nominationCalls":0,"displayValueExposed":false},"source":["code:internal/hub/web/page_usage.go","web:POST /usage/{action}","op:usage_bucket_set"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageBucketNamedRowMoveDoesNotNominate","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.js"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep a selection or detail editor through automatic refresh

- **WHEN** a timed read begins while the named bucket workflow is active or a detail editor opens before the response returns
- **THEN** the page defers replacement and applies deferred data when it can keep the current controls and draft safe

[Source](../../../../../../internal/hub/web/static/usage.js) · [TestUsageInteractionScript](../../../../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.protect-edit","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"browser","event":"refresh-usage","outcome":"draft-protected","expect":{"selectionPreserved":true,"staleSwapRefused":true,"cancelResumesRead":true},"source":["code:internal/hub/web/static/usage.js","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageInteractionScript","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/ui-extras.js"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Preserve search and focus after a nomination

- **WHEN** the confirmed monitor result moves the session from available to saved rows
- **THEN** the current search remains applied and a missing prior control falls back to the same row instead of focusing another action

[Source](../../../../../../internal/hub/web/static/usage.js) · [TestUsageInteractionScript](../../../../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.monitor-focus","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"browser","event":"refresh-usage","outcome":"same-row-focus","expect":{"searchPreserved":true,"usesSameRow":true},"source":["code:internal/hub/web/static/usage.js","web:GET /usage","web:POST /usage/{action}","op:usage_monitor_set"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageInteractionScript","via":["test","browser"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Compare usage in wide and narrow views

- **WHEN** the reader changes screen width or theme
- **THEN** usage is presented in sortable tables with row identities and labelled access to secondary details

[Source](../../../../../../internal/hub/web/templates/usage.html) · [TestUsageTablesSeparateNativeAccountsAndBucketActions](../../../../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.responsive-rows","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"member","event":"compare-usage","outcome":"responsive-tables","expect":{"tableRendered":true,"sortable":true,"legacyGridAbsent":true},"source":["code:internal/hub/web/templates/usage.html","web:GET /usage"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageTablesSeparateNativeAccountsAndBucketActions","via":["test","browser"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/static/usage.css"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Show active provider profiles within authorized Worker inventory

- **WHEN** an entitled browser opens the Usage Workers view
- **THEN** the Hub groups current subscription sessions by that Worker and their native harness and account. Missing identity remains unresolved and inventory actions remain separate

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageWorkerShowsVerifiedProfiles](../../../../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.worker-profile-rows","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"member","event":"read-worker-inventory","outcome":"profile-summary","expect":{"nativeAccountVisible":true,"ownerUsedAsNative":false},"source":["code:internal/hub/web/page_usage.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageWorkerShowsVerifiedProfiles","via":["test","browser"],"logs":[],"paths":["internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/server/mod_usage.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep Worker inventory profile summaries bounded and scoped

- **WHEN** a read covers several Workers or an account no longer has a current subscription session
- **THEN** only authorized current sessions for that Worker can supply its bounded profile rows, and omitted rows are counted

[Source](../../../../../../internal/hub/store/usage_read.go) · [TestUsageWorkerProfilesAreBoundedCurrentAndWorkerScoped](../../../../../../internal/hub/store/usage_test.go)

<!-- transition {"id":"hub-usage.worker-profile-scope","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"hub","event":"project-worker-inventory","outcome":"bounded-profiles","expect":{"currentOnly":true,"workerLocal":true,"profileListBounded":true,"omittedCountReported":true},"source":["code:internal/hub/store/usage_read.go","op:usage_list"],"test":"internal/hub/store/usage_test.go::TestUsageWorkerProfilesAreBoundedCurrentAndWorkerScoped","via":["test"],"logs":[],"paths":["internal/hub/server/mod_usage.go","internal/ops/hub_usage.go","internal/hub/web/templates/usage.html"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

### Requirement: Arrange the viewer’s account lists

The Hub SHALL expose editing of private account names and numeric positions on both Subscriptions and Accounts. A renamed Account cell SHALL use the private name alone as its text. The verified login SHALL remain available in Details and the editor. A compact Worker identifier MUST expose the full authorized name. Numeric order applies before pagination and a temporary header sort can be cleared.

#### Scenario: Rename or number an account from either list

- **WHEN** a signed-in viewer saves a private display name or order
- **THEN** both lists return to the saved numeric order and show only a nonempty private name in the renamed Account cell. Clearing the name restores the original presentation. The editable order remains numeric and private. Other viewers do not receive this preference

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageAccountDisplaySettingsOnBothPages](../../../../../../internal/hub/web/usage_display_order_test.go)

<!-- transition {"id":"hub-usage.edit-display","actor":"member","event":"arrange-accounts","outcome":"saved","expect":{"viewerScoped":true,"consoleGrants":0},"source":["code:internal/hub/web/page_usage.go","op:usage_account_set","web:POST /usage/{action}"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css","internal/hub/store/usage_buckets.go","internal/hub/web/static/ui-extras.js"],"test":"internal/hub/web/usage_display_order_test.go::TestUsageAccountDisplaySettingsOnBothPages","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["saved","paged"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Page through numbered accounts before automatic ones

- **WHEN** a list contains positive positions, ties, zeros and unset positions
- **THEN** the Hub sorts ascending by position with account ID ties. Zero and unset rows follow numbered rows and the same ordering applies to every page

[Source](../../../../../../internal/hub/store/usage_read.go) · [TestUsageAccountDisplayOrderCursor](../../../../../../internal/hub/web/usage_display_order_test.go)

<!-- transition {"id":"hub-usage.order-accounts","actor":"member","event":"arrange-accounts","outcome":"paged","expect":{"unsetLast":true,"maxPosition":1000000},"source":["code:internal/hub/store/usage_read.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go"],"test":"internal/hub/web/usage_display_order_test.go::TestUsageAccountDisplayOrderCursor","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["saved","paged"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Clear a temporary header sort

- **WHEN** a viewer returns to saved account order after a temporary column sort
- **THEN** the explicit restore button affects only its own table. A successful account display edit restores both account lists to saved order. Unrelated sorts, canceled edits and failed saves are unaffected. A later refresh keeps the selected order

[Source](../../../../../../internal/hub/web/static/ui-extras.js) · [TestUsageRestoreSavedAccountOrder](../../../../../../internal/hub/web/usage_display_order_test.go)

<!-- transition {"id":"hub-usage.restore-account-order","actor":"member","event":"restore-order","outcome":"restored","expect":{"scope":"one-table"},"source":["code:internal/hub/web/static/ui-extras.js","web:GET /usage"],"paths":["internal/hub/web/testdata/usage_saved_order_test.js","internal/hub/web/templates/usage.html"],"test":"internal/hub/web/usage_display_order_test.go::TestUsageRestoreSavedAccountOrder","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["restored"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

## ADDED Requirements

### Requirement: Keep the pace comparison compact

The Hub SHALL keep the conditional estimate indicator on the rate line in both Usage lists. A wide display SHALL accommodate the rate and budget gap on the same line for ordinary values. Narrow screens MAY wrap the two phrases. The full qualification MUST remain accessible.

#### Scenario: Compare a conditional rate beside a measured rate

- **WHEN** an earlier allowance has a recent matching reply and another allowance has a current measurement
- **THEN** only the conditional rate gets a compact estimate cue. Both rows keep the computed pace and gap. The text equivalent and Details explain the assumption without an extra label line

[Source](../../../../../../internal/hub/web/templates/usage.html) · [TestUsageCompactConditionalPace](../../../../../../internal/hub/web/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.compact-pace","actor":"member","event":"compare-pace","outcome":"compact","requires":["compact"],"stay":"Keep quota amounts, history and the current source unchanged.","expect":{"estimateTextAccessible":true,"addsLabelRow":false},"source":["code:internal/hub/web/templates/usage.html","web:GET /usage"],"paths":["internal/hub/web/static/usage.css","internal/hub/web/usage_forecast.go"],"test":"internal/hub/web/usage_native_check_test.go::TestUsageCompactConditionalPace","via":["test","browser"],"logs":[],"noLog":"The rendered rate and details provide the evidence. No new event is needed.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Explain the signed budget comparison in context

Account Details on both lists SHALL explain the calculation, the meaning of the sign, the relative pace and the limits of the data. A displayed example SHALL use the correct allowance and evidence time.

#### Scenario: Explain the comparison at its measurement

- **WHEN** the operator inspects current, conditional or older quota in Details
- **THEN** the Hub describes the even budget, gap in percentage points, relative rate and target tolerance. History uses each actual interval. A missing input produces no invented calculation

[Source](../../../../../../internal/hub/web/templates/usage.html) · [TestUsagePaceExplanation](../../../../../../internal/hub/web/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.pace-arithmetic","actor":"member","event":"pace-arithmetic","outcome":"visible","requires":["visible"],"stay":"Preserve the original report and every visibility rule.","expect":{"usesMeasurementClock":true,"relativeRateDistinct":true},"source":["code:internal/hub/web/templates/usage.html","web:GET /usage","op:usage_list"],"paths":["internal/hub/web/usage_forecast.go","internal/hub/web/page_usage.go","internal/hub/quota/history.go"],"test":"internal/hub/web/usage_native_check_test.go::TestUsagePaceExplanation","via":["test"],"logs":[],"noLog":"The scoped response and account details are directly testable.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Identify known subscription tiers

For recognized first-party subscription reports the Hub SHALL present the provider's tier alongside its explanation in Details and the authorized account response. It MUST preserve the raw value, source identity and all quota calculations. It MUST distinguish a tier name from an allowance multiplier.

#### Scenario: Map only supported provider plan identifiers

- **WHEN** the account belongs to a known subscription provider
- **THEN** a known identifier has the appropriate tier name. A legacy or ambiguous label cannot invent a multiplier for an account. Unknown and custom plans retain their native values

[Source](../../../../../../internal/hub/quota/insights.go) · [TestUsagePlanDisplay](../../../../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.plan-names","actor":"member","event":"plan-names","outcome":"visible","requires":["visible"],"stay":"Preserve the original report and every visibility rule.","expect":{"rawPlanChanged":false},"source":["code:internal/hub/quota/insights.go","web:GET /usage","op:usage_list"],"paths":["internal/hub/store/usage_insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/quota/insights_test.go::TestUsagePlanDisplay","via":["test"],"logs":[],"noLog":"The scoped response and account details are directly testable.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Preserve account scope on tier reads

- **WHEN** an authorized viewer lists subscriptions with a private alias and a Worker filter
- **THEN** the API returns the same tier information used by the dashboard without modifying the raw plan or revealing accounts outside that scope

[Source](../../../../../../internal/hub/store/usage_insights.go) · [TestUsageHTTPPlanDisplay](../../../../../../internal/hub/server/usage_http_verification_test.go)

<!-- transition {"id":"hub-usage.plan-readback","actor":"member","event":"plan-readback","outcome":"visible","requires":["visible"],"stay":"Preserve the original report and every visibility rule.","expect":{"authorizedOnly":true,"aliasChangesPlan":false},"source":["code:internal/hub/store/usage_insights.go","web:GET /usage","op:usage_list"],"paths":["internal/ops/hub_usage.go","internal/hub/web/templates/usage.html"],"test":"internal/hub/server/usage_http_verification_test.go::TestUsageHTTPPlanDisplay","via":["test"],"logs":[],"noLog":"The scoped response and account details are directly testable.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->
