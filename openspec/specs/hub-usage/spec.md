# Hub Usage Monitoring Specification

## Purpose

The Hub collects authorized Worker metadata and presents session activity, account observations and quota windows. Personal buckets organize the caller’s view within current Worker scope.

## Requirements

### Requirement: Collect and reconcile authorized reports

The Hub SHALL sample enrolled Workers through the current owner and Worker scope, preserve the age and source of each observation, and reconcile liveness only from an eligible complete report.

#### Scenario: Collect inventory through the approved Worker

- **WHEN** a reporting-capable Worker connects with a current enrollment and the Hub samples it
- **THEN** the Hub stores the report under that Worker and current owner. Inventory can be requested afresh without opening a console

[Source](../../../internal/hub/server/usage_collection.go) · [TestUsageWebScansRequestFreshInventoryOnWorkerWire](../../../internal/hub/server/usage_inventory_refresh_test.go)

<!-- transition {"id":"hub-usage.collect","from":"hub.online","to":"hub-usage.report-stored","actor":"hub","event":"sample","outcome":"stored","entry":true,"requires":["stored","owner-changed"],"expect":{"inventory":true,"fresh":true},"source":["code:internal/hub/server/usage_collection.go","hub:usage","op:worker_usage","migration:hub/0028_usage"],"paths":["internal/hub/store/usage.go","internal/hub/server/mod_usage.go"],"test":"internal/hub/server/usage_inventory_refresh_test.go::TestUsageWebScansRequestFreshInventoryOnWorkerWire","via":["test"],"logs":[],"noLog":"The test records the scoped inventory request and refreshed result."} -->

#### Scenario: Reject a report after Worker reassignment

- **WHEN** a Worker report names an owner who has lost that Worker
- **THEN** the store refuses the stale owner and the prior visibility list no longer returns the Worker’s usage

[Source](../../../internal/hub/store/usage.go) · [TestUsageAuthorizationAndPrivateAssignment](../../../internal/hub/store/usage_test.go)

<!-- transition {"id":"hub-usage.stale-owner","from":"hub.online","to":"hub-usage.sample-refused","actor":"hub","event":"sample","outcome":"owner-changed","end":true,"expect":{"saved":false,"prior_owner_rows":0},"source":["code:internal/hub/store/usage.go"],"paths":["internal/hub/store/usage_read.go"],"test":"internal/hub/store/usage_test.go::TestUsageAuthorizationAndPrivateAssignment","via":["test"],"logs":[],"noLog":"The assertions read the authorization error and scoped view."} -->

#### Scenario: Preserve live sessions across an incomplete scan

- **WHEN** a newer report omits a known session and marks its enumeration incomplete
- **THEN** the Hub retains the previous observation and does not mark the omitted session stopped

[Source](../../../internal/hub/store/usage.go) · [TestUsageReplaysAndIncompleteEnumeration](../../../internal/hub/store/usage_test.go)

<!-- transition {"id":"hub-usage.incomplete","from":"hub-usage.report-stored","to":"hub-usage.report-stored","actor":"hub","event":"reconcile","outcome":"incomplete","stay":"A later complete scan can settle session liveness.","requires":["incomplete","complete"],"expect":{"stopped_at":null,"last_seen_unchanged":true},"source":["code:internal/hub/store/usage.go"],"paths":["internal/hub/store/usage_read.go"],"test":"internal/hub/store/usage_test.go::TestUsageReplaysAndIncompleteEnumeration","via":["test"],"logs":[],"noLog":"The test reads the retained live session."} -->

#### Scenario: Close a missing session only on a complete scan

- **WHEN** a newer complete report omits a prior live session and an older report subsequently replays
- **THEN** the session retains the stop time of the complete report and the older replay leaves it closed

[Source](../../../internal/hub/store/usage.go) · [TestUsageReplaysAndIncompleteEnumeration](../../../internal/hub/store/usage_test.go)

<!-- transition {"id":"hub-usage.complete","from":"hub-usage.report-stored","to":"hub-usage.session-ended","actor":"hub","event":"reconcile","outcome":"complete","end":true,"expect":{"stop_time_from_newer_report":true,"replay_reopened":false},"source":["code:internal/hub/store/usage.go"],"paths":["internal/hub/store/usage_read.go"],"test":"internal/hub/store/usage_test.go::TestUsageReplaysAndIncompleteEnumeration","via":["test"],"logs":[],"noLog":"The test reads the unchanged stop timestamp after replay."} -->

#### Scenario: Trim expired data in bounded batches

- **WHEN** the usage retention job finds more than one batch of expired usage events
- **THEN** it drains the expired event backlog and keeps current events. Hourly rollups and ended session rows have separate cutoffs

[Source](../../../internal/hub/store/usage.go) · [TestUsageRetentionDrainsBusyMinuteInBoundedBatches](../../../internal/hub/store/usage_test.go)

<!-- transition {"id":"hub-usage.retention","from":"hub-usage.report-stored","to":"hub-usage.history-trimmed","actor":"hub","event":"trim","outcome":"pruned","end":true,"expect":{"expired_events":0,"recent_events":1},"source":["code:internal/hub/store/usage.go"],"paths":["internal/hub/server/usage_collection.go"],"test":"internal/hub/store/usage_test.go::TestUsageRetentionDrainsBusyMinuteInBoundedBatches","via":["test"],"logs":[],"noLog":"The test counts retained database events directly."} -->

#### Scenario: Check sooner when a Claude exporter is absent

- **WHEN** the collected inventory shows an installed Claude harness whose exporter state is absent
- **THEN** the Hub selects a shorter inventory refresh interval than it uses for an installed exporter

[Source](../../../internal/hub/server/usage_collection.go) · [TestInventoryRefreshAsksAgainWhileTheExporterIsAbsent](../../../internal/hub/server/usage_inventory_refresh_test.go)

<!-- transition {"id":"hub-usage.inventory-refresh","from":"hub-usage.report-stored","to":"hub-usage.report-stored","actor":"hub","event":"schedule","outcome":"earlier-inventory","stay":"Continue collecting metadata while exporter setup can change.","expect":{"absent_interval_seconds":60,"normal_interval_seconds":600},"source":["code:internal/hub/server/usage_collection.go"],"test":"internal/hub/server/usage_inventory_refresh_test.go::TestInventoryRefreshAsksAgainWhileTheExporterIsAbsent","via":["test"],"logs":[],"noLog":"The scheduler test checks the selected intervals."} -->

### Requirement: Apply viewer scope to usage and personal organization

The Hub SHALL filter usage metadata by current authorized Workers and keep personal definitions and assignments private. A session or account may be unassigned or belong to one bucket of the corresponding type per owner.

#### Scenario: Show authorized session metadata without opening a console

- **WHEN** an authorized viewer lists usage for a Worker with shared and unshared sessions
- **THEN** the report includes in-scope usage rows, while terminal access continues to require its own permission

[Source](../../../internal/hub/server/mod_usage.go) · [TestUsageHTTPPrivateBucketsAndSessionMetadata](../../../internal/hub/server/usage_http_verification_test.go)

<!-- transition {"id":"hub-usage.scoped-view","from":"hub.signed-in","to":"hub-usage.usage-visible","actor":"member","event":"view","outcome":"scoped","entry":true,"expect":{"usage_scope_checked":true,"console_right_granted":false},"source":["code:internal/hub/server/mod_usage.go","op:usage_list","web:GET /usage","cli:usage_list"],"paths":["internal/hub/store/usage_read.go","internal/hub/web/page_usage.go"],"test":"internal/hub/server/usage_http_verification_test.go::TestUsageHTTPPrivateBucketsAndSessionMetadata","via":["test"],"logs":[],"noLog":"The test distinguishes the metadata result and terminal access response."} -->

#### Scenario: Return stored usage for an offline console

- **WHEN** an authorized viewer opens recorded usage for an offline Worker
- **THEN** the Hub returns recorded metadata without dispatching a console operation

[Source](../../../internal/hub/server/mod_usage.go) · [TestUsageHTTPMetadataDoesNotRouteOfflineConsole](../../../internal/hub/server/usage_http_verification_test.go)

<!-- transition {"id":"hub-usage.offline-read","from":"hub-usage.usage-visible","to":"hub-usage.offline-usage","actor":"member","event":"view-history","outcome":"stored","end":true,"expect":{"stored_usage":true,"console_dispatch":false},"source":["code:internal/hub/server/mod_usage.go"],"paths":["internal/hub/store/usage_read.go"],"test":"internal/hub/server/usage_http_verification_test.go::TestUsageHTTPMetadataDoesNotRouteOfflineConsole","via":["test"],"logs":[],"noLog":"The probe measures stored metadata and absence of an outbound console call."} -->

#### Scenario: Keep bucket ownership and exclusive membership

- **WHEN** the owner bulk-assigns authorized sessions to one bucket, then moves one into another bucket
- **THEN** the item leaves its previous bucket. Clearing the destination makes that item unassigned, and another owner cannot delete the first owner’s bucket

[Source](../../../internal/hub/store/usage_buckets.go) · [TestUsageAuthorizationAndPrivateAssignment](../../../internal/hub/store/usage_test.go)

<!-- transition {"id":"hub-usage.buckets","from":"hub-usage.usage-visible","to":"hub-usage.buckets-edited","actor":"member","event":"organize","outcome":"exclusive","end":true,"expect":{"previous_bucket_count":1,"new_bucket_count":1,"unassign_supported":true,"foreign_delete":"not_found"},"source":["code:internal/hub/store/usage_buckets.go","op:usage_bucket_set","op:usage_bucket_list","web:POST /usage/{action}","cli:usage_bucket_list","cli:usage_bucket_set"],"paths":["internal/hub/store/usage_read.go","internal/hub/web/page_usage.go"],"test":"internal/hub/store/usage_test.go::TestUsageAuthorizationAndPrivateAssignment","via":["test"],"logs":[],"noLog":"The fixture reads the assignments and tests deletion under the wrong owner."} -->

#### Scenario: Apply the bucket and Worker scopes together

- **WHEN** a viewer filters a report by one of their buckets and the set of currently authorized Workers
- **THEN** the returned sessions and account aggregations use eligible members within both scopes

[Source](../../../internal/hub/store/usage_read.go) · [TestUsageBucketProjectionUsesMembersAndAuthorizedWorkerScope](../../../internal/hub/store/usage_scope_boundary_test.go)

<!-- transition {"id":"hub-usage.filtered-bucket","from":"hub-usage.usage-visible","to":"hub-usage.filtered-view","actor":"member","event":"filter","outcome":"scoped","end":true,"expect":{"scope":"bucket-and-worker","scoped_totals":true},"source":["code:internal/hub/store/usage_read.go"],"paths":["internal/hub/store/usage_buckets.go"],"test":"internal/hub/store/usage_scope_boundary_test.go::TestUsageBucketProjectionUsesMembersAndAuthorizedWorkerScope","via":["test"],"logs":[],"noLog":"This read verifies counts and aggregation after filtering."} -->

#### Scenario: Withhold personal controls during delegated viewing

- **WHEN** an administrator views usage while acting as another person
- **THEN** the page omits private bucket reads and writes for the delegated view

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageActAsSuppressesPrivateReadsAndWrites](../../../internal/hub/web/page_usage_test.go)

<!-- transition {"id":"hub-usage.act-as","from":"hub-usage.usage-visible","to":"hub-usage.delegated-view","actor":"administrator","event":"delegate-view","outcome":"private-controls-hidden","end":true,"expect":{"private_bucket_controls":false,"private_bucket_requests":false},"source":["code:internal/hub/web/page_usage.go"],"paths":["internal/hub/server/mod_usage.go"],"test":"internal/hub/web/page_usage_test.go::TestUsageActAsSuppressesPrivateReadsAndWrites","via":["test"],"logs":[],"noLog":"The web test inspects exposed controls and called operations."} -->

#### Scenario: Preserve session page order after deletion

- **WHEN** a later page is read after the cursor row disappears and two Workers share a display name
- **THEN** the cursor still advances with deterministic Worker, name and session identity ordering without duplicating a row

[Source](../../../internal/hub/store/usage_read.go) · [TestUsageSessionCursorSurvivesADisappearingRowAndDuplicateWorkerNames](../../../internal/hub/store/usage_test.go)

<!-- transition {"id":"hub-usage.session-pagination","from":"hub-usage.usage-visible","to":"hub-usage.usage-paged","actor":"member","event":"page","outcome":"advanced","end":true,"expect":{"cursor_survives":true,"duplicate_rows":0},"source":["code:internal/hub/store/usage_read.go"],"paths":["internal/hub/web/page_usage.go"],"test":"internal/hub/store/usage_test.go::TestUsageSessionCursorSurvivesADisappearingRowAndDuplicateWorkerNames","via":["test"],"logs":[],"noLog":"The test compares ordered session pages."} -->

#### Scenario: Keep a native login label across quota refreshes

- **WHEN** subsequent quota snapshots omit the account label
- **THEN** the Hub retains the previously verified native label for the same account

[Source](../../../internal/hub/store/usage_collector.go) · [TestUsageAccountKeepsLoginLabelThroughConsecutiveQuotaSamples](../../../internal/hub/store/usage_test.go)

<!-- transition {"id":"hub-usage.account-labels","from":"hub-usage.usage-visible","to":"hub-usage.account-labeled","actor":"hub","event":"merge-label","outcome":"retained","end":true,"expect":{"label_retained":true,"account_identity_preserved":true},"source":["code:internal/hub/store/usage_collector.go","op:usage_account_set","cli:usage_account_set"],"paths":["internal/hub/store/usage_read.go"],"test":"internal/hub/store/usage_test.go::TestUsageAccountKeepsLoginLabelThroughConsecutiveQuotaSamples","via":["test"],"logs":[],"noLog":"The record is read back after consecutive refreshes."} -->

### Requirement: Keep quota capability, freshness and account identity distinct

The Hub SHALL preserve missing observations as unknown, merge comparable windows for the matching account, and schedule native quota pulls only for an attested source with current authority and an available lease. Login discovery and successful poll time SHALL remain distinct from each window’s measurement time.

#### Scenario: Merge quota observations per account and window

- **WHEN** two authorized Workers report the same subscription account with overlapping and distinct quota windows
- **THEN** the account keeps newer window information and retains an eligible other window omitted by one report

[Source](../../../internal/hub/store/usage_collector.go) · [TestUsageAccountLimitsMergePerWindowOnSaveAndAcrossWorkers](../../../internal/hub/store/usage_limits_test.go)

<!-- transition {"id":"hub-usage.quota-windows","from":"hub-usage.usage-visible","to":"hub-usage.quota-visible","actor":"hub","event":"merge-window","outcome":"merged","expect":{"merged_by_window":true,"retained_other_window":true},"source":["code:internal/hub/store/usage_collector.go"],"paths":["internal/hub/store/usage_read.go"],"test":"internal/hub/store/usage_limits_test.go::TestUsageAccountLimitsMergePerWindowOnSaveAndAcrossWorkers","via":["test"],"logs":[],"noLog":"The fixture checks the returned windows and usage values."} -->

#### Scenario: Display missing quota and pace without inventing a value

- **WHEN** a subscription report includes real zero usage on one window and leaves another window unavailable
- **THEN** the display distinguishes zero usage from an unavailable window and computes pace only where the activity and time data support it

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageMidweekPaceLabelsAndNullableDisplay](../../../internal/hub/web/usage_quota_boundary_test.go)

<!-- transition {"id":"hub-usage.quota-missing","from":"hub-usage.quota-visible","to":"hub-usage.quota-displayed","actor":"member","event":"inspect-window","outcome":"honest","end":true,"expect":{"unknown_is_zero":false,"pace_uses_window_elapsed":true},"source":["code:internal/hub/web/page_usage.go"],"paths":["internal/hub/web/templates/usage.html"],"test":"internal/hub/web/usage_quota_boundary_test.go::TestUsageMidweekPaceLabelsAndNullableDisplay","via":["test"],"logs":[],"noLog":"The page fixture checks visible quota and pace text."} -->

#### Scenario: Keep API totals separate from subscription account windows

- **WHEN** a report includes both API-account and subscription-account sessions
- **THEN** the API account totals use the matching API sessions and do not include subscription usage

[Source](../../../internal/hub/store/usage_read.go) · [TestUsageAccountsTotalsSumApiKeySessionsOnly](../../../internal/hub/store/usage_test.go)

<!-- transition {"id":"hub-usage.api-totals","from":"hub-usage.usage-visible","to":"hub-usage.api-totals","actor":"hub","event":"aggregate-account","outcome":"scoped","end":true,"expect":{"includes_api_sessions":true,"includes_subscription_sessions":false},"source":["code:internal/hub/store/usage_read.go"],"paths":["internal/hub/web/page_usage.go"],"test":"internal/hub/store/usage_test.go::TestUsageAccountsTotalsSumApiKeySessionsOnly","via":["test"],"logs":[],"noLog":"The account view is compared with known session counters."} -->

#### Scenario: Start only an attested native quota collector

- **WHEN** an authorized caller starts a collector for a compatible account and Worker attested by native discovery
- **THEN** the Hub returns the native background collector and its preferred Worker. An incompatible or passive-only account receives a conflict

[Source](../../../internal/hub/server/mod_usage.go) · [TestUsageHTTPStartRespectsNativeAttestationAndCooldown](../../../internal/hub/server/usage_collector_boundary_test.go)

<!-- transition {"id":"hub-usage.quota-collect-start","from":"hub-usage.quota-visible","to":"hub-usage.collector-ready","actor":"member","event":"start-collector","outcome":"eligible","expect":{"mode":"native_background","incompatible_status":409,"preferred_worker_preserved":true},"source":["code:internal/hub/server/mod_usage.go","op:usage_collector_set","cli:usage_collector_set"],"paths":["internal/hub/store/usage_collector.go","internal/hub/server/usage_collection.go"],"test":"internal/hub/server/usage_collector_boundary_test.go::TestUsageHTTPStartRespectsNativeAttestationAndCooldown","via":["test"],"logs":[],"noLog":"The HTTP probe and lease readback verify collector eligibility."} -->

#### Scenario: Coalesce native collectors and honor retry-after

- **WHEN** multiple Workers report one eligible account and its native collector receives a rate limit
- **THEN** one lease owns the pull. A repeated request before Retry-After spends no second lease, and late completion of an expired lease is refused

[Source](../../../internal/hub/server/usage_collection.go) · [TestUsageCollectorDedupAndBackoff](../../../internal/hub/store/usage_test.go)

<!-- transition {"id":"hub-usage.quota-lease","from":"hub-usage.collector-ready","to":"hub-usage.collector-ready","actor":"hub","event":"poll","outcome":"backoff","stay":"The selected collector may claim a fresh lease after its due time.","expect":{"concurrent_leases_per_account":1,"retry_after_honored":true,"expired_lease_rejected":true},"source":["code:internal/hub/server/usage_collection.go"],"paths":["internal/hub/store/usage_collector.go"],"test":"internal/hub/store/usage_test.go::TestUsageCollectorDedupAndBackoff","via":["test"],"logs":[],"noLog":"The test measures claims, backoff and expiration in the store."} -->

#### Scenario: Refuse selection of a reassigned collector

- **WHEN** a caller tries to redirect an account’s native polling to a Worker after losing access to it
- **THEN** the operation cannot reveal or select that Worker

[Source](../../../internal/hub/server/mod_usage.go) · [TestUsageHTTPCollectorChangeCannotRevealReassignedWorker](../../../internal/hub/server/usage_collector_boundary_test.go)

<!-- transition {"id":"hub-usage.quota-current-owner","from":"hub-usage.collector-ready","to":"hub-usage.collector-refused","actor":"member","event":"set-collector","outcome":"unavailable","end":true,"expect":{"reassigned_selected":false,"foreign_worker_disclosed":false},"source":["code:internal/hub/server/mod_usage.go"],"paths":["internal/hub/store/usage_collector.go"],"test":"internal/hub/server/usage_collector_boundary_test.go::TestUsageHTTPCollectorChangeCannotRevealReassignedWorker","via":["test"],"logs":[],"noLog":"The HTTP response is checked after reassignment."} -->

#### Scenario: Keep passive quota freshness tied to its source sample

- **WHEN** a passive collector reports limits once, then idle Worker scans repeat inventory without a new quota sample
- **THEN** the quota observation keeps its earlier freshness timestamp

[Source](../../../internal/hub/store/usage_collector.go) · [TestUsagePassiveCollectorFreshnessSurvivesIdleWorkerScans](../../../internal/hub/store/usage_scope_boundary_test.go)

<!-- transition {"id":"hub-usage.passive-freshness","from":"hub-usage.quota-visible","to":"hub-usage.passive-freshness","actor":"hub","event":"refresh-inventory","outcome":"unchanged","end":true,"expect":{"quota_freshness_advanced":false},"source":["code:internal/hub/store/usage_collector.go"],"paths":["internal/hub/store/usage_read.go"],"test":"internal/hub/store/usage_scope_boundary_test.go::TestUsagePassiveCollectorFreshnessSurvivesIdleWorkerScans","via":["test"],"logs":[],"noLog":"The assertion compares the old and new reported observation timestamps."} -->

#### Scenario: Treat a discovered account without limits as unmeasured

- **WHEN** a signed-in Anthropic account appears without a usable quota window
- **THEN** the Hub can show the account and its native source, but quota remains unavailable or awaiting measurement and is not labelled fresh

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageQuotaSeparatesIdentityFromMeasurement](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.quota-unmeasured","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible","actor":"member","event":"inspect-window","outcome":"unmeasured","expect":{"identityAvailable":true,"quotaFresh":false,"unknownIsZero":false},"source":["code:internal/hub/web/page_usage.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageQuotaSeparatesIdentityFromMeasurement","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/store/usage_collector.go","internal/hub/store/usage_read.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep genuine, stale and exhausted quota distinguishable

- **WHEN** a subscription has actual zero usage, a full measured window, or only an older observation
- **THEN** the Usage page keeps those states distinct from pending and missing quota, including the scope of any current grouped coverage

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageQuotaSeparatesIdentityFromMeasurement](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.quota-truthful","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible","actor":"member","event":"inspect-window","outcome":"measured","expect":{"measuredZeroPresent":true,"exhaustedVisible":true,"staleVisible":true},"source":["code:internal/hub/web/page_usage.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageQuotaSeparatesIdentityFromMeasurement","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/store/usage_read.go","internal/ops/usage_windows_merge.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Schedule a Claude quota reader under the verified account lease

- **WHEN** a compatible current Worker reports a live first-party Claude subscription profile
- **THEN** the Hub schedules an isolated account read under its lease, coalesces competing readers and skips a Worker lacking the negotiated feature

[Source](../../../internal/hub/store/usage_collector.go) · [TestClaudeQuotaLeaseAndFreshness](../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.claude-native-lease","from":"hub-usage.collector-ready","to":"hub-usage.collector-ready","actor":"hub","event":"poll","outcome":"claude-lease","expect":{"singleAccountLease":true,"featureRequired":true,"providerBound":true},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeQuotaLeaseAndFreshness","via":["test"],"logs":[],"paths":["internal/hub/server/usage_collection.go","internal/hub/store/usage_claude.go","internal/worker/agent/usage.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Receive measured Claude quota without console sharing or a model turn

- **WHEN** the current Worker completes a detached native read of the exact first-party Claude account
- **THEN** the Hub records actual usable limits and returns them for its authorized account view without changing console grants or injecting a user message

[Source](../../../internal/hub/server/usage_collection.go) · [TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn](../../../test/e2e/usage_claude_quota_linux_test.go)

<!-- transition {"id":"hub-usage.claude-window","from":"hub-usage.collector-ready","to":"hub-usage.quota-visible","actor":"hub","event":"poll","outcome":"claude-measured","expect":{"positiveWindows":true,"consoleCaptureDenied":true,"turnsSent":0,"matchingAccount":true},"source":["code:internal/hub/server/usage_collection.go","op:worker_usage","op:usage_list","feature:usage.claude_quota.v1"],"test":"test/e2e/usage_claude_quota_linux_test.go::TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn","via":["test","worker","api"],"logs":[],"paths":["internal/hub/store/usage_collector.go","internal/hub/store/usage_claude.go","internal/worker/agent/usage_claude_quota.go","internal/hub/store/usage_monitor_prompt.go"],"noLog":"The named test observes the request, result or durable state independently."} -->

#### Scenario: Show the latest measurement, also when it is lower

- **WHEN** the provider's own answer reports less usage than an earlier reading of the same window, or readings of several Workers and sources disagree
- **THEN** the reading measured last is shown for each window, by the provider's measurement time where it gives one, and a cached or passive repetition cannot replace it

[Source](../../../internal/ops/usage_windows_merge.go) · [TestClaudeCorrectedBalanceReplacesTheOldOne](../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.latest-measurement","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible","actor":"hub","event":"poll","outcome":"lower-accepted","expect":{"lowerBalanceShown":true,"olderHigherReadingWins":false},"source":["code:internal/ops/usage_windows_merge.go","op:worker_usage","op:usage_list"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeCorrectedBalanceReplacesTheOldOne","via":["test"],"logs":[],"paths":["internal/hub/store/usage_collector.go","internal/hub/store/usage_claude.go","internal/worker/store/usage_native.go"],"noLog":"The named test observes the stored and returned windows.","stay":"A later measurement replaces it."} -->

#### Scenario: Keep observation age after failed or identical reads

- **WHEN** a failed, empty or identical cached Claude result follows a usable quota measurement, also when a session reported another amount in between
- **THEN** the previous usable windows retain their measurement age and the latest query status remains a separate fact

[Source](../../../internal/hub/store/usage_collector.go) · [TestClaudeQuotaLeaseAndFreshness](../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.claude-freshness","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible","actor":"hub","event":"poll","outcome":"claude-no-new-measurement","expect":{"identicalResultRestamped":false,"failedReadErasedMeasurement":false,"lastProbeSeparate":true},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeQuotaLeaseAndFreshness","via":["test"],"logs":[],"paths":["internal/hub/store/usage_claude.go","internal/hub/store/usage_read.go","internal/ops/usage_windows_merge.go","internal/hub/store/usage_monitor_prompt.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Count a reading of a fast Worker clock from its arrival

- **WHEN** a Worker whose clock is ahead of the Hub, within the accepted two minutes, dates a session reading or a native answer after its arrival
- **THEN** the Hub saves it with the time of its first arrival, also when later reports repeat it, so it replaces older readings at once and no newer ones. An answer the Hub refuses ends its check as unavailable and is logged

[Source](../../../internal/hub/store/usage_collector.go) · [TestClaudeQuotaOfAWorkerWithAFastClock](../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.claude-fast-clock","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible","actor":"hub","event":"poll","outcome":"dated-by-arrival","expect":{"answerLost":false,"measuredAfterArrival":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","op:usage_list","feature:usage.claude_quota.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeQuotaOfAWorkerWithAFastClock","via":["test"],"logs":[],"paths":["internal/ops/usage_windows_merge.go","internal/hub/server/usage_collection.go"],"noLog":"The named test observes the stored and returned windows.","stay":"A later measurement replaces it."} -->

#### Scenario: Prefer measured Claude quota over later discovery alone

- **WHEN** an older valid status-line measurement or compatible current read provides limits after login discovery
- **THEN** a valid measurement takes precedence over a later discovery-only record

[Source](../../../internal/hub/store/usage_collector.go) · [TestClaudeQuotaOlderReadingOutranksDiscoveryOnly](../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.claude-fallback-measurement","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible","actor":"hub","event":"compare-quota-sources","outcome":"measurement-retained","expect":{"discoveryHidesExistingMeasurement":false,"measurementSourcePreserved":true},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","op:usage_list","feature:usage.claude_quota.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeQuotaOlderReadingOutranksDiscoveryOnly","via":["test"],"logs":[],"paths":["internal/hub/store/usage_claude.go","internal/hub/store/usage_read.go","internal/ops/usage_windows_merge.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep independent measurement ages when Claude returns only one window

- **WHEN** a weekly-only response follows a combined weekly and five-hour measurement
- **THEN** an identical weekly reply refreshes neither age. A changed weekly value updates only that window, and the older five-hour window remains stale in grouped coverage

[Source](../../../internal/hub/store/usage_collector.go) · [TestClaudePartialQuotaPreservesIndependentAges](../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.claude-partial-window-age","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible","actor":"hub","event":"compare-quota-sources","outcome":"per-window-freshness","expect":{"weeklyMeasurementAdvanced":true,"fiveHourMeasurementAdvanced":false,"staleWindowContributesToMean":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","op:usage_list","feature:usage.claude_quota.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudePartialQuotaPreservesIndependentAges","via":["test"],"logs":[],"paths":["internal/hub/store/usage_claude.go","internal/hub/store/usage_read.go","internal/ops/usage_windows_merge.go","internal/ops/usage_overview.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Apply the browser gate before projecting Worker profiles

- **WHEN** the Hub reads Worker inventory without the browser-only profile projection or a Worker is offline
- **THEN** the Worker row can retain its ordinary inventory but does not publish active account summaries through that path

[Source](../../../internal/hub/store/usage_read.go) · [TestUsageWorkerProfilesAreBoundedCurrentAndWorkerScoped](../../../internal/hub/store/usage_test.go)

<!-- transition {"id":"hub-usage.worker-profiles-private","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"hub","event":"project-worker-inventory","outcome":"profile-projection-withheld","expect":{"withoutProjectionProfiles":0,"offlineProfiles":0,"staleOwnerRows":0},"source":["code:internal/hub/store/usage_read.go","op:usage_list"],"test":"internal/hub/store/usage_test.go::TestUsageWorkerProfilesAreBoundedCurrentAndWorkerScoped","via":["test"],"logs":[],"paths":["internal/hub/server/mod_usage.go","internal/ops/hub_usage.go","internal/hub/web/templates/usage.html"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

### Requirement: Distinguish usage actions and identities

The Hub SHALL present comparable Usage rows and distinguish subscription monitoring, native account identity and bucket assignment by name. Authorized readers SHALL retain existing filtering, sorting, secondary details and bucket actions. Automatic list refresh MUST preserve in-progress selections and edits.

#### Scenario: Distinguish the logged-in provider from the Hub owner and alias

- **WHEN** an authorized browser reads usage for sessions with a verified native subscription account, an unverified profile, or a named account
- **THEN** session and monitoring rows show the exact harness and the name of the account, or its verified login where no name is set. An unresolved login is unknown. A named account keeps the verified login in Details of every list. Neither a custom name nor a Hub owner supplies the native identity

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

### Requirement: Recover a verified Ultra profile after a previous identity rejection

The Hub SHALL allow one recovery attempt for a newly verified active Ultra subscription after a previous identity refusal. The ordinary minimum interval, source permissions and provider cooldowns MUST remain in force. A retry MUST NOT replace a measurement until new data arrives.

#### Scenario: Allow a corrected reader to recover an earlier identity refusal

- **WHEN** the same approved Worker reports an active Ultra account in its current inventory after an identity rejection and the minimum interval has elapsed
- **THEN** the Hub can issue one native lease and keeps earlier measurements and their ages intact until it receives a valid result

[Source](../../../internal/hub/store/usage_collector.go) · [TestClaudeUltraRecoveryAfterIdentityRejection](../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.ultra-recovery","from":"hub-usage.collector-ready","to":"hub-usage.collector-ready","actor":"hub","event":"recover-claude-collector","outcome":"one-retry","expect":{"minimumIntervalSeconds":300,"earlyLeases":1,"measurementInvented":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeUltraRecoveryAfterIdentityRejection","via":["test"],"logs":[],"paths":["internal/hub/server/usage_collection.go","internal/hub/store/usage_read.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Preserve cooldowns and source restrictions

- **WHEN** an account lacks fresh matching evidence or its lease, provider delay or source policy forbids an early check
- **THEN** the Hub does not accelerate the collector or assign its deadline to another Worker

[Source](../../../internal/hub/store/usage_collector.go) · [TestClaudeUltraRecoveryBoundaries](../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.ultra-recovery-refused","from":"hub-usage.collector-ready","to":"hub-usage.collector-ready","actor":"hub","event":"recover-claude-collector","outcome":"unchanged","expect":{"earlyLease":false,"sourceOverridden":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeUltraRecoveryBoundaries","via":["test"],"logs":[],"paths":["internal/hub/server/usage_collection.go","internal/hub/store/usage_read.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

### Requirement: Recover a native reader and compare each allowance in its own time window

A temporary Claude quota failure with no provider restriction SHALL retain the ordinary five-minute native cadence. Explicit provider waits, existing leases, current ownership, source choices and measurement ages MUST be preserved. Usage SHALL distinguish model-specific limits from the general allowance and display human-readable dates in Warsaw time.

#### Scenario: Recover after an empty native response

- **WHEN** a Claude reader returns no usable measurements without a provider delay
- **THEN** the next eligible native lease can run after five minutes and ordinary jitter even after earlier failures. Only actual returned windows establish quota

[Source](../../../internal/hub/store/usage_collector.go) · [TestClaudeTemporaryFailureRecovery](../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.retry-temporary","from":"hub-usage.collector-ready","to":"hub-usage.collector-ready","actor":"hub","event":"complete-temporary-native-query","outcome":"ordinary-cadence","expect":{"minimumSeconds":300,"duplicateLease":false,"returnsVerifiedWindows":true},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeTemporaryFailureRecovery","via":["test"],"logs":[],"paths":["internal/hub/store/usage_claude.go","internal/hub/server/usage_collection.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Recover a long local delay on a newly verified profile

- **WHEN** a currently eligible first-party Claude profile on the failed Worker is observed again while an old unavailable delay remains
- **THEN** a current matching subscription can recover after the minimum interval. An absent session, stale proof, cached display label, custom route, passive source or different subscription cannot qualify

[Source](../../../internal/hub/store/usage_collector.go) · [TestClaudeLegacyUnavailableCollectorRecoversOnCurrentInventory](../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.recover-legacy-delay","from":"hub-usage.collector-ready","to":"hub-usage.collector-ready","actor":"hub","event":"check-local-retry-proof","outcome":"current-reader-required","expect":{"legacyDelayRecoverable":true,"retainedLabelSufficient":false,"providerHoldShortened":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeLegacyUnavailableCollectorRecoversOnCurrentInventory","via":["test"],"logs":[],"paths":["internal/hub/store/usage.go","internal/hub/store/usage_read.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Retain the provider deadline on fresh activity

- **WHEN** an otherwise eligible Claude reader returns an explicit retry delay or rate limit and the owner chooses Refresh
- **THEN** a profile update or immediate refresh cannot cause an earlier native request

[Source](../../../internal/hub/store/usage_collector.go) · [TestClaudeTemporaryFailureRecovery](../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.respect-retry","from":"hub-usage.collector-ready","to":"hub-usage.collector-ready","actor":"hub","event":"honor-native-wait","outcome":"deferred","expect":{"earlyLease":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1","op:usage_collector_set"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeTemporaryFailureRecovery","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Ask for fresh profile information without starting a turn

- **WHEN** an owner refreshes Subscriptions, Accounts or Subscription monitors
- **THEN** the Hub requests current local profile information and keeps quota leases separate from the session sample. Refresh never designates a monitor or types into a console

[Source](../../../internal/hub/web/page_usage.go) · [TestSubscriptionsRefreshQueuesQueriesAndScanReportsCached](../../../internal/hub/web/status_checked_test.go)

<!-- transition {"id":"hub-usage.refresh-local-inventory","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"refresh-account-pages","outcome":"separate-queries","expect":{"fresh":true,"inventory":true,"monitor":false},"source":["code:internal/hub/web/page_usage.go","web:POST /usage/{action}","op:usage_collector_set"],"test":"internal/hub/web/status_checked_test.go::TestSubscriptionsRefreshQueuesQueriesAndScanReportsCached","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/server/usage_collection.go"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Show a recovered limit on an open Accounts page

- **WHEN** a measurement arrives after the Accounts page has been opened
- **THEN** one protected read every minute refreshes both the displayed account table and its notices. It leaves edits in progress alone and does not request another native quota probe

[Source](../../../internal/hub/web/templates/usage.html) · [TestAccountsRefreshesStoredLimitsWithoutAProbe](../../../internal/hub/web/status_checked_test.go)

<!-- transition {"id":"hub-usage.accounts-live-recovery","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"member","event":"read-recovered-account-table","outcome":"observations-only","expect":{"intervalSeconds":60,"nativeRequests":0,"monitorWrites":0},"source":["code:internal/hub/web/templates/usage.html","web:GET /usage"],"test":"internal/hub/web/status_checked_test.go::TestAccountsRefreshesStoredLimitsWithoutAProbe","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/static/usage.js"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Distinguish a scheduled check from rate limiting

- **WHEN** the next account read is in the future
- **THEN** the response shows the eligible time in Warsaw and distinguishes the ordinary schedule from an explicit rate limit

[Source](../../../internal/hub/web/page_usage.go) · [TestAccountRefreshQueuesTheNativeQuotaQuery](../../../internal/hub/web/status_checked_test.go)

<!-- transition {"id":"hub-usage.quota-check-time","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"refresh-one-account","outcome":"schedule-explained","expect":{"ordinaryDelayLabelledRateLimit":false},"source":["code:internal/hub/web/page_usage.go","web:POST /usage/{action}"],"test":"internal/hub/web/status_checked_test.go::TestAccountRefreshQueuesTheNativeQuotaQuery","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Keep a model limit alongside the general limit

- **WHEN** the same account reports a general weekly window and a weekly window for a named model
- **THEN** Subscriptions and Accounts show independent labels and percentages. Each limit keeps its own remaining value, reset and pace. Extra windows remain accessible from Details

[Source](../../../internal/hub/web/templates/usage.html) · [TestUsageQuotaRowsKeepScopeAndValuesTogether](../../../internal/hub/web/usage_limit_rows_test.go)

<!-- transition {"id":"hub-usage.aligned-allowances","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"member","event":"compare-limits","outcome":"separate-scopes","expect":{"generalUsed":7,"modelUsed":2,"generalRemaining":93,"modelRemaining":98},"source":["code:internal/hub/web/templates/usage.html","web:GET /usage"],"test":"internal/hub/web/usage_limit_rows_test.go::TestUsageQuotaRowsKeepScopeAndValuesTogether","via":["test"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/static/usage.css"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Display both occurrences of an autumn clock hour

- **WHEN** the user compares readings across midnight or either Warsaw daylight saving transition
- **THEN** local time has the correct date and seasonal offset. The two repeated clock readings remain distinguishable and missing dates stay unknown

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageShowsWarsawClock](../../../internal/hub/web/page_usage_test.go)

<!-- transition {"id":"hub-usage.warsaw-clock","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"member","event":"read-usage-date","outcome":"warsaw-civil-time","expect":{"winter":"CET","summer":"CEST","repeatedHourDistinguishable":true},"source":["code:internal/hub/web/page_usage.go","web:GET /usage"],"test":"internal/hub/web/page_usage_test.go::TestUsageShowsWarsawClock","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/ui-extras.js"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

### Requirement: Show the current position in each subscription week

The Hub SHALL overlay a small red vertical marker on every visible weekly subscription bar whose reported duration and reset define a current seven-day window. The marker SHALL represent elapsed time independently of consumed quota. The Hub MUST preserve the usage values and status of each allowance.

#### Scenario: Locate the current instant on each weekly bar

- **WHEN** a member compares weekly allowances with distinct reset times in Subscriptions or Accounts
- **THEN** the red marker is positioned at the elapsed fraction of each allowance's own seven days using the Hub clock. A later page refresh moves the marker independently of the measured fill

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageWeeklyMarkersFollowEachAllowance](../../../internal/hub/web/usage_limit_rows_test.go)

<!-- transition {"id":"hub-usage.week-position","actor":"member","event":"compare-weekly-position","outcome":"position","expect":{"windowHours":168,"perAllowance":true,"consumedValueUnchanged":true},"source":["code:internal/hub/web/page_usage.go","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css","internal/ops/usage.go"],"test":"internal/hub/web/usage_limit_rows_test.go::TestUsageWeeklyMarkersFollowEachAllowance","via":["test"],"logs":[],"noLog":"The browser presents existing usage data and a calculated time position. No new event is emitted.","stay":"Keep the allowance visible while the next page refresh is pending.","requires":["position","unavailable"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Omit markers without a current weekly window

- **WHEN** a displayed allowance has no known reset or duration, starts in the future, has expired or covers a different period
- **THEN** the Hub draws no weekly marker for that allowance and retains the ordinary eligibility and labels for its usage bar

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageWeeklyMarkersFollowEachAllowance](../../../internal/hub/web/usage_limit_rows_test.go)

<!-- transition {"id":"hub-usage.week-unavailable","actor":"member","event":"compare-weekly-position","outcome":"unavailable","expect":{"markerVisible":false},"source":["code:internal/hub/web/page_usage.go","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css","internal/ops/usage.go"],"test":"internal/hub/web/usage_limit_rows_test.go::TestUsageWeeklyMarkersFollowEachAllowance","via":["test"],"logs":[],"noLog":"The browser presents existing usage data and a calculated time position. No new event is emitted.","stay":"Keep the allowance visible while the next page refresh is pending.","requires":["position","unavailable"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Compare time and forecast consumption for each allowance

The authorized Hub account read SHALL expose elapsed time, time until reset, a relative rate against a uniform budget, and separate consumption forecasts for the next 6, 12 and 24 hours. Each window SHALL keep its own identity, measurement age and reset. The dashboard MUST display the Hub values without recalculating them in the browser.

#### Scenario: Compare predictions with a subscription account read

- **WHEN** a visible subscription has a sufficiently established, measured allowance
- **THEN** the account result and the two account lists show the same countdown, position, relative pace and forecast levels. Green is within budget, amber exceeds the tolerance and red means exhaustion

[Source](../../../internal/hub/store/usage_read.go) · [TestUsageHTTPWindowInsights](../../../internal/hub/server/usage_http_verification_test.go)

<!-- transition {"id":"hub-usage.forecast-reading","actor":"member","event":"compare-allowance-forecast","outcome":"estimate","expect":{"horizons":[6,12,24],"serverCalculated":true},"source":["code:internal/hub/store/usage_read.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/page_usage.go","internal/hub/web/static/usage.css","internal/hub/quota/insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/server/usage_http_verification_test.go::TestUsageHTTPWindowInsights","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["estimate","withheld"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Avoid forecasts across a reset or without evidence

- **WHEN** a horizon reaches a reset, a reading is stale, too early or missing, or timing is invalid
- **THEN** the measurement-based forecast gives the reason and no numeric estimate. Any estimate from a repeated native check is a separate, labelled assumption. No zero is inferred. A full valid window stays exhausted until reset

[Source](../../../internal/hub/quota/insights.go) · [TestInsightBoundaries](../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.forecast-held","actor":"member","event":"compare-allowance-forecast","outcome":"withheld","expect":{"crossesReset":false,"inferredValues":0},"source":["code:internal/hub/quota/insights.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/quota/insights_test.go::TestInsightBoundaries","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["estimate","withheld"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Adapt projections to recent consumption

- **WHEN** a second measurement belongs to the same source, plan and allowance cycle
- **THEN** the Hub combines the rate over the cycle with a bounded recent trend. A single burst influences the nearer horizon most

[Source](../../../internal/hub/quota/insights.go) · [TestRecentTrendDampensBursts](../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.forecast-trend","actor":"member","event":"measure-quota-trend","outcome":"updated","expect":{"rawHistory":false,"decayHours":6},"source":["code:internal/hub/quota/insights.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/quota/insights_test.go::TestRecentTrendDampensBursts","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["updated","isolated"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Reset the trend at an evidence boundary

- **WHEN** the account, plan, source, measurement sequence or reset changes incompatibly
- **THEN** the next valid forecast uses the new cycle average without carrying a trend from other observations. An answer about another window changes neither an unchanged reading nor its trend

[Source](../../../internal/hub/quota/insights.go) · [TestTrendIsolation](../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.forecast-isolation","actor":"member","event":"measure-quota-trend","outcome":"isolated","expect":{"crossAccount":false,"crossWindow":false},"source":["code:internal/hub/quota/insights.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/quota/insights_test.go::TestTrendIsolation","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["updated","isolated"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Give a dated fallback for account averages

An average SHALL include only fresh reported percentages when any are available. With no fresh reading in a group, the Hub SHALL present a separately identified last-known mean, count and measurement dates from valid observations in still-open cycles. It MUST preserve the coverage counts.

#### Scenario: Offer a separate last-known mean

- **WHEN** every usable reading in a comparable group is stale
- **THEN** the authorized overview exposes the last-known mean with its own contributors and the page labels their dates in Warsaw time. Fresh data remains separate and hidden accounts stay hidden

[Source](../../../internal/ops/usage_overview.go) · [TestUsageHTTPLastKnownAveragesKeepScopeAndFreshMean](../../../internal/hub/server/usage_http_verification_test.go)

<!-- transition {"id":"hub-usage.mean-last-known","actor":"member","event":"read-allowance-mean","outcome":"dated","expect":{"label":"Last known","freshOnly":true},"source":["code:internal/ops/usage_overview.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/page_usage.go","internal/hub/web/static/usage.css","internal/hub/store/usage_read.go"],"test":"internal/hub/server/usage_http_verification_test.go::TestUsageHTTPLastKnownAveragesKeepScopeAndFreshMean","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["dated","absent"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Omit readings from an earlier allowance

- **WHEN** all old observations lack a usable current interval
- **THEN** no last-known mean is supplied. Expired synthetic zeros and missing values stay out of the computation

[Source](../../../internal/ops/usage_overview.go) · [TestUsageSummaryLastKnownWithinMeasuredCycle](../../../internal/ops/usage_overview_test.go)

<!-- transition {"id":"hub-usage.mean-no-current","actor":"member","event":"read-allowance-mean","outcome":"absent","expect":{"inferredValues":0},"source":["code:internal/ops/usage_overview.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/store/usage_read.go"],"test":"internal/ops/usage_overview_test.go::TestUsageSummaryLastKnownWithinMeasuredCycle","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["dated","absent"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Give every account one name

An individual provider account SHALL have one name, the same text for everyone who can see the account and on every list and API read that shows it. Only the person who set up the account MAY change it: the owner of the approved Worker that first reported it to this Hub, or, when they have none with the account any more, the owner of the earliest registered approved Worker that has it. Buckets shared with the Hub or published to Workers, and metrics, MUST NOT carry the name.

#### Scenario: Show one name to everyone who can see the account

- **WHEN** the person who set up the account saves or clears its name
- **THEN** every other person who can see the account reads the same text on accounts, sessions, Worker profiles and monitors, also where the Worker of a session does not report the account itself but another visible Worker does. Each keeps their own order. A form opened before the last change that saves only the order leaves the newer name

[Source](../../../internal/hub/store/usage_buckets.go) · [TestUsageAccountDescriptionIsSharedAndOwned](../../../internal/hub/store/usage_account_descriptions_test.go)

<!-- transition {"id":"hub-usage.account-name-shared","actor":"member","event":"name-account","outcome":"shared","expect":{"sameTextForEveryone":true,"orderPrivate":true,"staleFormOverwrites":false},"source":["code:internal/hub/store/usage_buckets.go","op:usage_account_set","op:usage_list","web:POST /usage/{action}","migration:hub/0078_usage_account_descriptions"],"paths":["internal/hub/store/usage_read.go","internal/hub/store/usage_monitor.go","internal/hub/web/page_usage.go","internal/hub/web/page_usage_monitors.go","internal/hub/web/templates/usage.html","internal/ops/hub_usage.go"],"test":"internal/hub/store/usage_account_descriptions_test.go::TestUsageAccountDescriptionIsSharedAndOwned","via":["test"],"logs":[],"noLog":"The assertion examines stored values and their authorized readback. No new usage event is emitted.","stay":"The person who set up the account can change the name again.","requires":["shared","refused","passed-on"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Refuse a name from anyone else

- **WHEN** a person who did not set up the account sends another name, or an older client sends a new private label for it
- **THEN** the Hub answers forbidden, or invalid argument for a label sent without the shared name, and changes neither the name nor the order. An unchanged text is accepted. A restricted key and an act-as read return the shared name and cannot change it

[Source](../../../internal/hub/server/mod_usage.go) · [TestUsageHTTPPrivateBucketsAndSessionMetadata](../../../internal/hub/server/usage_http_verification_test.go)

<!-- transition {"id":"hub-usage.account-name-refused","actor":"member","event":"name-account","outcome":"refused","expect":{"nameChanged":false,"status":403},"source":["code:internal/hub/server/mod_usage.go","op:usage_account_set","op:usage_list"],"paths":["internal/hub/store/usage_buckets.go","internal/ops/hub_usage.go"],"test":"internal/hub/server/usage_http_verification_test.go::TestUsageHTTPPrivateBucketsAndSessionMetadata","via":["test"],"logs":[],"noLog":"The assertion examines stored values and their authorized readback. No new usage event is emitted.","stay":"The person can still save their own order.","requires":["shared","refused","passed-on"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Pass the account on when its owner has left

- **WHEN** the last approved Worker of the recorded owner with this account is removed, or that person is deactivated or deleted
- **THEN** the name stays and the owner of the earliest registered approved Worker that still reports the account can change it. A person who only signed out of the account still set it up and keeps the name. The name is deleted with the last observation of the account

[Source](../../../internal/hub/store/usage_buckets.go) · [TestUsageAccountDescriptionPassesToTheNextOwner](../../../internal/hub/store/usage_account_descriptions_test.go)

<!-- transition {"id":"hub-usage.account-name-passed-on","actor":"member","event":"name-account","outcome":"passed-on","expect":{"nameKept":true,"nextOwnerEdits":true},"source":["code:internal/hub/store/usage_buckets.go","op:usage_account_set","migration:hub/0078_usage_account_descriptions"],"paths":["internal/hub/store/usage_read.go"],"test":"internal/hub/store/usage_account_descriptions_test.go::TestUsageAccountDescriptionPassesToTheNextOwner","via":["test"],"logs":[],"noLog":"The assertion examines stored values and their authorized readback. No new usage event is emitted.","stay":"The next owner can change the name.","guard":"the recorded owner has no approved Worker with the account","requires":["shared","refused","passed-on"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Put the name first on every list

- **WHEN** a browser reads Sessions, Workers or Subscription monitors with a named account
- **THEN** the row shows the name in place of the login, and its details show the login as well

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageAccountNameOnEveryList](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.account-name-rows","actor":"member","event":"read-named-account","outcome":"name-first","expect":{"nameInRow":true,"loginInDetails":true},"source":["code:internal/hub/web/page_usage.go","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/page_usage_monitors.go"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageAccountNameOnEveryList","via":["test"],"logs":[],"noLog":"The assertion examines stored values and their authorized readback. No new usage event is emitted.","stay":"The rows keep their filters, sorting and actions.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Keep private account labels private

A label that was saved as private MUST NOT be shown to anyone but its author. A row that groups the sessions of several people SHALL keep one private label per person.

#### Scenario: Keep labels from before the upgrade private

- **WHEN** a Hub with private account labels is upgraded
- **THEN** nobody but the author reads an old label. The person who set up the account, by the earliest retained observation and then the earliest registered Worker, still sees their own until they save a changed or empty name or choose **Show this name to everyone**. Saving the order publishes nothing

[Source](../../../internal/hub/store/usage_buckets.go) · [TestUsageAccountDescriptionsMigrationKeepsLabelsPrivate](../../../internal/hub/store/usage_account_descriptions_test.go)

<!-- transition {"id":"hub-usage.account-old-label-private","actor":"member","event":"read-old-account-label","outcome":"kept-private","expect":{"disclosedLabels":0,"ownerStillSeesOwn":true},"source":["code:internal/hub/store/usage_buckets.go","migration:hub/0078_usage_account_descriptions","op:usage_list"],"paths":["internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html"],"test":"internal/hub/store/usage_account_descriptions_test.go::TestUsageAccountDescriptionsMigrationKeepsLabelsPrivate","via":["test"],"logs":[],"noLog":"The assertion examines stored values and their authorized readback. No new usage event is emitted.","stay":"The person who set up the account can save a name for everyone.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Keep the label of grouped API sessions private

- **WHEN** a person names a row that groups the API-key or custom-endpoint sessions of several people
- **THEN** only that person reads the label. A name for everyone is refused for such a row

[Source](../../../internal/hub/store/usage_buckets.go) · [TestUsageAggregateAccountLabelStaysPrivate](../../../internal/hub/store/usage_account_descriptions_test.go)

<!-- transition {"id":"hub-usage.account-group-label","actor":"member","event":"label-session-group","outcome":"private","expect":{"viewerScoped":true,"sharedNameAccepted":false},"source":["code:internal/hub/store/usage_buckets.go","op:usage_account_set"],"paths":["internal/hub/store/usage_read.go","internal/worker/store/usage_access_account.go"],"test":"internal/hub/store/usage_account_descriptions_test.go::TestUsageAggregateAccountLabelStaysPrivate","via":["test"],"logs":[],"noLog":"The assertion examines stored values and their authorized readback. No new usage event is emitted.","stay":"Each person can change their own label.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Arrange the viewer’s account lists

The Hub SHALL expose the account name and the viewer's numeric position on both Subscriptions and Accounts. A named Account cell SHALL use the name alone as its text. The verified login SHALL remain available in Details and the editor. A compact Worker identifier MUST expose the full authorized name. Numeric order is private to the viewer, applies before pagination, and a temporary header sort can be cleared.

#### Scenario: Rename or number an account from either list

- **WHEN** the person who set up an account saves its display name or order
- **THEN** both lists return to the saved numeric order and show only a nonempty name in the renamed Account cell. Clearing the name restores the original presentation. The editable order remains numeric and private. Another viewer sees the name as plain text and edits only their own order

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageAccountDisplaySettingsOnBothPages](../../../internal/hub/web/usage_display_order_test.go)

<!-- transition {"id":"hub-usage.edit-display","actor":"member","event":"arrange-accounts","outcome":"saved","expect":{"viewerScoped":true,"consoleGrants":0},"source":["code:internal/hub/web/page_usage.go","op:usage_account_set","web:POST /usage/{action}"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css","internal/hub/store/usage_buckets.go","internal/hub/web/static/ui-extras.js"],"test":"internal/hub/web/usage_display_order_test.go::TestUsageAccountDisplaySettingsOnBothPages","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["saved","paged"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Page through numbered accounts before automatic ones

- **WHEN** a list contains positive positions, ties, zeros and unset positions
- **THEN** the Hub sorts ascending by position with account ID ties. Zero and unset rows follow numbered rows and the same ordering applies to every page

[Source](../../../internal/hub/store/usage_read.go) · [TestUsageAccountDisplayOrderCursor](../../../internal/hub/web/usage_display_order_test.go)

<!-- transition {"id":"hub-usage.order-accounts","actor":"member","event":"arrange-accounts","outcome":"paged","expect":{"unsetLast":true,"maxPosition":1000000},"source":["code:internal/hub/store/usage_read.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go"],"test":"internal/hub/web/usage_display_order_test.go::TestUsageAccountDisplayOrderCursor","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["saved","paged"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Clear a temporary header sort

- **WHEN** a viewer returns to saved account order after a temporary column sort
- **THEN** the explicit restore button affects only its own table. A successful account display edit restores both account lists to saved order. Unrelated sorts, canceled edits and failed saves are unaffected. A later refresh keeps the selected order

[Source](../../../internal/hub/web/static/ui-extras.js) · [TestUsageRestoreSavedAccountOrder](../../../internal/hub/web/usage_display_order_test.go)

<!-- transition {"id":"hub-usage.restore-account-order","actor":"member","event":"restore-order","outcome":"restored","expect":{"scope":"one-table"},"source":["code:internal/hub/web/static/ui-extras.js","web:GET /usage"],"paths":["internal/hub/web/testdata/usage_saved_order_test.js","internal/hub/web/templates/usage.html"],"test":"internal/hub/web/usage_display_order_test.go::TestUsageRestoreSavedAccountOrder","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["restored"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Refresh visible readings without losing the comparison

The Hub SHALL reload the requested Usage data in place after manual refresh and retain open read-only account averages. A delayed collector response SHALL have bounded follow-up reads. Refresh MUST protect an unfinished edit and keep the query filters.

#### Scenario: Refresh expanded account averages

- **WHEN** a viewer requests a refresh while comparing expanded averages
- **THEN** the data reloads after the action settles and the comparison stays open. Older responses cannot overwrite it and any follow-up reads use the stored results

[Source](../../../internal/hub/web/static/usage.js) · [TestUsageInteractionScript](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.refresh-visible","actor":"member","event":"reload-usage","outcome":"updated","expect":{"reloadNeeded":false,"maxFollowUps":3},"source":["code:internal/hub/web/static/usage.js","web:POST /usage/{action}","web:GET /usage"],"paths":["internal/hub/web/testdata/usage_table_test.js","internal/hub/web/templates/usage.html","internal/hub/web/page_usage.go"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageInteractionScript","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["updated","limited"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Wait only for accepted quota requests

- **WHEN** a native collector reports a future eligibility deadline
- **THEN** the response shows when to try again, reloads the latest stored measurements and does not initiate a follow-up series

[Source](../../../internal/hub/web/page_usage.go) · [TestAccountRefreshQueuesTheNativeQuotaQuery](../../../internal/hub/web/status_checked_test.go)

<!-- transition {"id":"hub-usage.refresh-eligibility","actor":"member","event":"reload-usage","outcome":"limited","expect":{"extraCollectorCalls":0},"source":["code:internal/hub/web/page_usage.go","web:POST /usage/{action}"],"paths":["internal/hub/web/static/usage.js","internal/hub/web/templates/usage.html"],"test":"internal/hub/web/status_checked_test.go::TestAccountRefreshQueuesTheNativeQuotaQuery","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["updated","limited"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Separate current position, prior spending and aggregate coverage

For each authorized subscription the Hub SHALL supply a signed point difference and relative rate at the measurement. It MUST use only observations from the same allowance and source for historical spending. The overview SHALL count each account once and report running-session input and output tokens independently with coverage. The web view MUST distinguish an older measurement from an expired cycle.

#### Scenario: Count each subscription once by its most pressing allowance

- **WHEN** a filtered overview contains accounts with several limits
- **THEN** each account contributes one status across the entire scope, independently of account paging. The Worker identifier remains unambiguous

[Source](../../../internal/hub/quota/history.go) · [TestBudgetSummaryCountsOnlyOnce](../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.budget-snapshot","actor":"member","event":"read-usage-budget","outcome":"scoped","expect":{"oneStatusPerAccount":true},"source":["code:internal/hub/quota/history.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/quota/worker.go","internal/ops/usage_overview.go"],"test":"internal/hub/quota/insights_test.go::TestBudgetSummaryCountsOnlyOnce","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["scoped","paged"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Include the projection in the account page budget

- **WHEN** a list with many allowance comparisons exceeds the response budget
- **THEN** the Hub includes complete account rows only, returning the last included cursor so no account is lost

[Source](../../../internal/hub/store/usage_insights.go) · [TestUsageInsightsByteLimitCursorIncludesEveryAccount](../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.budget-pages","actor":"member","event":"read-usage-budget","outcome":"paged","expect":{"completeRows":true},"source":["code:internal/hub/store/usage_insights.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/store/usage_read.go","internal/hub/quota/insights.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageInsightsByteLimitCursorIncludesEveryAccount","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["scoped","paged"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Measure the preceding hours separately

- **WHEN** a valid reading has a comparable earlier endpoint within ten minutes of the requested start
- **THEN** the Hub reports the actual measurement times, observed and expected changes, signed difference in percentage points and relative rate for the measured span. A positive difference means faster consumption

[Source](../../../internal/hub/quota/history.go) · [TestLookbacksUseMeasuredIntervals](../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.budget-hours","actor":"member","event":"read-usage-history","outcome":"observed","expect":{"hours":[1,6,12,24],"toleranceMinutes":10,"maximumPoints":146},"source":["code:internal/hub/quota/history.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/store/usage_insights.go","internal/hub/quota/insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/quota/insights_test.go::TestLookbacksUseMeasuredIntervals","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["observed","gap","redraw"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Do not invent a baseline from a carried allowance

- **WHEN** the first report in a new source session carries an older reading belonging to the prior one
- **THEN** the previous source cannot seed its history. Two genuine current-source measurements establish a new comparison

[Source](../../../internal/hub/quota/insights.go) · [TestUsageInsightsCarriedWindowCannotSeedAnotherSession](../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.budget-gap","actor":"member","event":"read-usage-history","outcome":"gap","expect":{"crossSource":false},"source":["code:internal/hub/quota/insights.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/history.go","internal/hub/store/usage_insights.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageInsightsCarriedWindowCannotSeedAnotherSession","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["observed","gap","redraw"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Withhold forecasts after an unverified status line redraw

- **WHEN** an older status line simply repeats the last value without a matching process binding
- **THEN** the Hub keeps the observation date, supplies no artificial zero-spend interval and withholds a live estimate

[Source](../../../internal/ops/usage_windows_merge.go) · [TestUsageInsightsLegacyRedrawKeepsMeasurementAge](../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.budget-redraw","actor":"member","event":"read-usage-history","outcome":"redraw","expect":{"freshened":false},"source":["code:internal/ops/usage_windows_merge.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/history.go","internal/hub/store/usage_collector.go","internal/hub/quota/insights.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageInsightsLegacyRedrawKeepsMeasurementAge","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["observed","gap","redraw"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Label older observations and the time of prior spending

- **WHEN** a more recent general allowance arrives while another model allowance ages
- **THEN** both lists and the account API keep the measurement clocks separate. The older measurement shows its age and the general allowance has matching signed differences, risk levels and times

[Source](../../../internal/hub/web/usage_forecast.go) · [TestUsageHTTPWindowInsights](../../../internal/hub/server/usage_http_verification_test.go)

<!-- transition {"id":"hub-usage.budget-labels","actor":"member","event":"distinguish-usage-age","outcome":"older","expect":{"perWindow":true,"observedVsPredicted":true},"source":["code:internal/hub/web/usage_forecast.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/page_usage.go","internal/hub/web/static/usage.css","internal/hub/quota/history.go","internal/hub/store/usage_insights.go"],"test":"internal/hub/server/usage_http_verification_test.go::TestUsageHTTPWindowInsights","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["older","reset","future"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Label an expired allowance separately

- **WHEN** the reported reset is at or before the Hub time
- **THEN** Details identifies the reset, and the old reading contributes no current pace or projection

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageMidweekPaceLabelsAndNullableDisplay](../../../internal/hub/web/usage_quota_boundary_test.go)

<!-- transition {"id":"hub-usage.budget-reset","actor":"member","event":"distinguish-usage-age","outcome":"reset","expect":{"rollForward":false},"source":["code:internal/hub/web/page_usage.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/quota/history.go"],"test":"internal/hub/web/usage_quota_boundary_test.go::TestUsageMidweekPaceLabelsAndNullableDisplay","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["older","reset","future"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Treat clock skew as unknown

- **WHEN** a stored measurement lies ahead of the Hub clock
- **THEN** the measurement receives no pace, does not contribute to a fresh mean and does not displace a reading of known age

[Source](../../../internal/hub/quota/history.go) · [TestFutureReadingHasNoBudgetOrMean](../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.budget-future","actor":"member","event":"distinguish-usage-age","outcome":"future","expect":{"known":false},"source":["code:internal/hub/quota/history.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/usage_overview.go","internal/hub/web/page_usage.go"],"test":"internal/hub/quota/insights_test.go::TestFutureReadingHasNoBudgetOrMean","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["older","reset","future"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Count reported tokens in scope

- **WHEN** the member filters a Usage overview by Worker or bucket
- **THEN** the latest cumulative input and output counters of the selected running sessions contribute once each. The result names the contributing counts, with no sum of hourly snapshots

[Source](../../../internal/hub/store/usage_tokens.go) · [TestUsageOverviewTokensFollowLiveSessionScope](../../../internal/hub/store/usage_tokens_test.go)

<!-- transition {"id":"hub-usage.budget-tokens","actor":"member","event":"summarize-active-tokens","outcome":"reported","expect":{"endedIncluded":false},"source":["code:internal/hub/store/usage_tokens.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage_tokens.go","internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html"],"test":"internal/hub/store/usage_tokens_test.go::TestUsageOverviewTokensFollowLiveSessionScope","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["reported","unknown"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Keep missing counters and overflow separate from zero

- **WHEN** one direction is unreported or exceeds the counter range
- **THEN** that total stays null with its own coverage and overflow flag while a reported zero remains visible

[Source](../../../internal/hub/store/usage_tokens.go) · [TestUsageOverviewTokensKeepZeroMissingAndOverflowDistinct](../../../internal/hub/store/usage_tokens_test.go)

<!-- transition {"id":"hub-usage.budget-absent","actor":"member","event":"summarize-active-tokens","outcome":"unknown","expect":{"unknownIsZero":false},"source":["code:internal/hub/store/usage_tokens.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage_tokens.go","internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html"],"test":"internal/hub/store/usage_tokens_test.go::TestUsageOverviewTokensKeepZeroMissingAndOverflowDistinct","via":["test"],"logs":[],"noLog":"The assertion examines scoped stored values or their authorized readback. No new usage event is emitted.","stay":"Keep access limited to the caller’s existing scope.","requires":["reported","unknown"],"from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Distinguish an unchanged native allowance from an absent reading

The Hub SHALL keep recent matching native replies separate from measured quota. Only the active authorized source and exact returned allowance may supply a conditional estimate. An ordinary report, redraw or login MUST NOT create this evidence. A repeat MUST NOT advance the measurement time, coverage, measured history, prompt authority, collector schedule or delivery hold.

#### Scenario: Remember only the returned allowances

- **WHEN** a successful native check repeats a weekly limit but omits another allowance
- **THEN** the Hub keeps a separate check for the matching weekly amount only. A matching passive redraw can retain that evidence but cannot create it. A missing, failed or different balance cannot confirm usage

[Source](../../../internal/hub/store/usage_native_checks.go) · [TestUsageNativeChecksTrackOnlyReturnedWindows](../../../internal/hub/store/usage_native_checks_test.go)

<!-- transition {"id":"hub-usage.native-recheck","actor":"hub","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible","event":"native-balance-reply","outcome":"matched","requires":["matched","invalid","source"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"advancesMeasurement":false,"omittedConfirmed":false},"source":["code:internal/hub/store/usage_native_checks.go","migration:hub/0071_usage_native_checks","feature:usage.claude_quota.v1","op:worker_usage"],"paths":["internal/hub/store/usage_collector.go","internal/hub/store/migrations/0071_usage_native_checks.sql","internal/hub/quota/native.go","internal/hub/store/usage_read.go","internal/hub/store/usage_insights.go"],"test":"internal/hub/store/usage_native_checks_test.go::TestUsageNativeChecksTrackOnlyReturnedWindows","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Reject an unsuitable native response

- **WHEN** the reply has the wrong timing, comes from an expired claim or lacks the original measurement contract
- **THEN** the Hub does not infer a recent check from its own clock, an ordinary Worker report or the account probe timestamp

[Source](../../../internal/hub/store/usage_native_checks.go) · [TestUsageNativeChecksRejectInvalidReceipts](../../../internal/hub/store/usage_native_checks_test.go)

<!-- transition {"id":"hub-usage.native-receipt","actor":"hub","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible","event":"native-balance-reply","outcome":"invalid","requires":["matched","invalid","source"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"reconstructed":false},"source":["code:internal/hub/store/usage_native_checks.go","migration:hub/0071_usage_native_checks","feature:usage.claude_quota.v1","op:worker_usage"],"paths":["internal/hub/store/usage_collector.go","internal/hub/store/migrations/0071_usage_native_checks.sql","internal/hub/quota/native.go","internal/hub/store/usage_read.go","internal/hub/store/usage_insights.go"],"test":"internal/hub/store/usage_native_checks_test.go::TestUsageNativeChecksRejectInvalidReceipts","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Constrain evidence to the current source

- **WHEN** a Worker changes owner, an owner changes their preferred source or a Worker filter excludes the native reader
- **THEN** evidence from the unavailable or former source cannot be used. The existing account visibility and ordinary passive readings remain independently scoped

[Source](../../../internal/hub/store/usage_native_checks.go) · [TestUsageNativeChecksFollowAuthorizedActiveSource](../../../internal/hub/store/usage_native_checks_test.go)

<!-- transition {"id":"hub-usage.native-provenance","actor":"hub","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible","event":"native-balance-reply","outcome":"source","requires":["matched","invalid","source"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"crossOwner":false,"crossWorkerHistory":false},"source":["code:internal/hub/store/usage_native_checks.go","migration:hub/0071_usage_native_checks","feature:usage.claude_quota.v1","op:worker_usage"],"paths":["internal/hub/store/usage_collector.go","internal/hub/store/migrations/0071_usage_native_checks.sql","internal/hub/quota/native.go","internal/hub/store/usage_read.go","internal/hub/store/usage_insights.go"],"test":"internal/hub/store/usage_native_checks_test.go::TestUsageNativeChecksFollowAuthorizedActiveSource","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Compare an unchanged balance on its own clock

- **WHEN** an exact current native response repeats a value measured more than fifteen minutes ago
- **THEN** the conditional projection assumes the reported balance at check time and stops at reset. Its timeline stays separate from the measured forecast, quota watermark and fresh mean

[Source](../../../internal/hub/quota/native.go) · [TestNativeCheckIsSeparateFromAQuotaMeasurement](../../../internal/hub/quota/native_test.go)

<!-- transition {"id":"hub-usage.native-conditional","actor":"hub","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","event":"native-balance-estimate","outcome":"estimated","requires":["estimated","withheld","reported"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"conditional":true,"activeMinutes":15},"source":["code:internal/hub/quota/native.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/quota/history.go","internal/hub/store/usage_insights.go","internal/hub/store/usage_native_checks.go","internal/ops/usage_overview.go"],"test":"internal/hub/quota/native_test.go::TestNativeCheckIsSeparateFromAQuotaMeasurement","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Refuse a projection when its support changes

- **WHEN** an account, plan, cycle, scope, amount, unit or source differs, or the check is too old or in the future
- **THEN** the response supplies no conditional estimate for that allowance

[Source](../../../internal/hub/quota/native.go) · [TestNativeCheckCannotCrossEvidenceBoundaries](../../../internal/hub/quota/native_test.go)

<!-- transition {"id":"hub-usage.native-conditional-absent","actor":"hub","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","event":"native-balance-estimate","outcome":"withheld","requires":["estimated","withheld","reported"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"unverifiedEstimate":false},"source":["code:internal/hub/quota/native.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/quota/history.go","internal/hub/store/usage_insights.go","internal/hub/store/usage_native_checks.go","internal/ops/usage_overview.go"],"test":"internal/hub/quota/native_test.go::TestNativeCheckCannotCrossEvidenceBoundaries","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Compare only like native checks

- **WHEN** an authorized pair of returned balances is available for a previous-hour interval
- **THEN** the Hub can compare reported values over their true interval. An identical balance indicates no reported change and never establishes zero actual spending. Newly introduced or missing windows have no transferred history

[Source](../../../internal/hub/quota/native.go) · [TestNativeHistoryUsesOnlyMatchingReports](../../../internal/hub/quota/native_test.go)

<!-- transition {"id":"hub-usage.native-comparisons","actor":"hub","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","event":"native-balance-estimate","outcome":"reported","requires":["estimated","withheld","reported"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"observedZeroInferred":false},"source":["code:internal/hub/quota/native.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/quota/history.go","internal/hub/store/usage_insights.go","internal/hub/store/usage_native_checks.go","internal/ops/usage_overview.go"],"test":"internal/hub/quota/native_test.go::TestNativeHistoryUsesOnlyMatchingReports","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Keep the check and measurement visible

- **WHEN** a native recheck provides estimates and historical comparisons across a clock change
- **THEN** both dates follow Warsaw time and the forecast identifies its assumption. A repeated balance has no measured zero. When matching evidence disappears the older measurement remains visible

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageConditionalEstimateKeepsBothDates](../../../internal/hub/web/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.native-explanation","actor":"hub","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","event":"read-native-balance","outcome":"labelled","requires":["labelled","resumed","scoped","hidden"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"zone":"Europe/Warsaw","independentClocks":true},"source":["code:internal/hub/web/page_usage.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/quota/native.go","internal/hub/store/usage_native_checks.go","internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/web/usage_forecast.go","internal/hub/web/static/usage.css"],"test":"internal/hub/web/usage_native_check_test.go::TestUsageConditionalEstimateKeepsBothDates","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Retain the reported comparison after a new measurement

- **WHEN** a new measured balance lacks a measured comparison for one of the previous-hour intervals
- **THEN** the dashboard can use a labelled comparison from that allowance’s native replies for the missing interval. A measured comparison takes precedence. The API keeps both sources distinct

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageReactivatedBalanceKeepsReportedHistory](../../../internal/hub/web/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.native-reactivated","actor":"hub","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","event":"read-native-balance","outcome":"resumed","requires":["labelled","resumed","scoped","hidden"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"preferMeasured":true,"markReported":true},"source":["code:internal/hub/web/page_usage.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/quota/native.go","internal/hub/store/usage_native_checks.go","internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/web/usage_forecast.go","internal/hub/web/static/usage.css"],"test":"internal/hub/web/usage_native_check_test.go::TestUsageReactivatedBalanceKeepsReportedHistory","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Keep authorized readback consistent with the dashboard

- **WHEN** an owner compares a recently repeated allowance, an omitted one and an old redraw
- **THEN** only the matching allowance has a separate native check. The dashboard identifies the same conditional pace and risk. Existing measured history, coverage and monitor state are unchanged

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageHTTPNativeCheckKeepsMeasurementAndForecastSeparate](../../../internal/hub/server/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.native-readback","actor":"hub","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","event":"read-native-balance","outcome":"scoped","requires":["labelled","resumed","scoped","hidden"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"apiAndViews":true,"updatesMonitor":false},"source":["code:internal/hub/web/page_usage.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/quota/native.go","internal/hub/store/usage_native_checks.go","internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/web/usage_forecast.go","internal/hub/web/static/usage.css"],"test":"internal/hub/server/usage_native_check_test.go::TestUsageHTTPNativeCheckKeepsMeasurementAndForecastSeparate","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

#### Scenario: Withhold information from a hidden native checker

- **WHEN** an account appears on several Workers and the current viewer or filter excludes the Worker reporting a native balance
- **THEN** the returned account can retain its visible measurement but no check or private history from the other Worker

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageHTTPNativeCheckFollowsAuthorizedWorker](../../../internal/hub/server/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.native-filter","actor":"hub","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","event":"read-native-balance","outcome":"hidden","requires":["labelled","resumed","scoped","hidden"],"stay":"Keep the original quota evidence and all existing permissions unchanged.","expect":{"privateSourceLeaked":false},"source":["code:internal/hub/web/page_usage.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","internal/hub/quota/native.go","internal/hub/store/usage_native_checks.go","internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/web/usage_forecast.go","internal/hub/web/static/usage.css"],"test":"internal/hub/server/usage_native_check_test.go::TestUsageHTTPNativeCheckFollowsAuthorizedWorker","via":["test"],"logs":[],"noLog":"The existing collection or scoped read provides the evidence. No new event or permissions are required."} -->

### Requirement: Preserve comparable subscription readings across automatic polls

The Hub SHALL give the last successful automatic Worker the first fifteen seconds to claim an ordinary due check. It MUST retain account-wide exclusivity, eligibility, explicit selections, minimum polling intervals and source isolation. No comparison may splice readings from two Workers. Inventory updates MUST invalidate the corresponding provider only.

#### Scenario: Preserve history through competing claims

- **WHEN** a second Worker asks first at the next ordinary deadline
- **THEN** the last successful reader can claim without any earlier duplicate, keeping its prior-hour comparison intact

[Source](../../../internal/hub/store/usage_collector.go) · [TestUsageAutomaticReaderKeepsHistory](../../../internal/hub/store/usage_poll_order_test.go)

<!-- transition {"id":"hub-usage.poll-priority","actor":"hub","event":"select-native-collector","outcome":"steady","requires":["steady","failover","selection","source-ended","inventory"],"stay":"Preserve authorization and all source-specific observation times.","expect":{"preferredSeconds":15,"sharedHistory":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","op:usage_list"],"paths":["internal/hub/store/usage.go","internal/hub/store/usage_native_checks.go","internal/hub/server/usage_collection.go"],"test":"internal/hub/store/usage_poll_order_test.go::TestUsageAutomaticReaderKeepsHistory","via":["test"],"logs":[],"noLog":"The collector lease and authorized account read provide the evidence. No new log is needed.","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible"} -->

#### Scenario: Limit the cost of a disconnected reader

- **WHEN** the previous automatic reader misses the next slot
- **THEN** a second eligible Worker can take over at fifteen seconds and only one lease is issued. An unrelated due account can still be claimed during the wait

[Source](../../../internal/hub/store/usage_collector.go) · [TestUsageAutomaticReaderCanFailOver](../../../internal/hub/store/usage_poll_order_test.go)

<!-- transition {"id":"hub-usage.poll-handoff","actor":"hub","event":"select-native-collector","outcome":"failover","requires":["steady","failover","selection","source-ended","inventory"],"stay":"Preserve authorization and all source-specific observation times.","expect":{"retrySeconds":15,"blocksOthers":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","op:usage_list"],"paths":["internal/hub/store/usage.go","internal/hub/store/usage_native_checks.go","internal/hub/server/usage_collection.go"],"test":"internal/hub/store/usage_poll_order_test.go::TestUsageAutomaticReaderCanFailOver","via":["test"],"logs":[],"noLog":"The collector lease and authorized account read provide the evidence. No new log is needed.","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible"} -->

#### Scenario: Preserve explicit source choices and cooldowns

- **WHEN** an owner requests a check, selects a Worker or the provider instructs the collector to wait
- **THEN** the normal waiting or selected rule applies and no reader can claim before the authorized deadline

[Source](../../../internal/hub/store/usage_collector.go) · [TestUsageAutomaticReaderRespectsSelection](../../../internal/hub/store/usage_poll_order_test.go)

<!-- transition {"id":"hub-usage.poll-choice","actor":"hub","event":"select-native-collector","outcome":"selection","requires":["steady","failover","selection","source-ended","inventory"],"stay":"Preserve authorization and all source-specific observation times.","expect":{"overridesSelection":false,"ignoresRetry":false},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","op:usage_list"],"paths":["internal/hub/store/usage.go","internal/hub/store/usage_native_checks.go","internal/hub/server/usage_collection.go"],"test":"internal/hub/store/usage_poll_order_test.go::TestUsageAutomaticReaderRespectsSelection","via":["test"],"logs":[],"noLog":"The collector lease and authorized account read provide the evidence. No new log is needed.","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible"} -->

#### Scenario: Return to the native readers when the chosen session has ended

- **WHEN** the session chosen as the only source of an account ended, went back to its shell, or signed in to another account, more than 15 minutes ago and has not named the account again since
- **THEN** the choice of that session and its Worker ends and any eligible Worker with the account can claim the next check. A Worker chosen without a session stays chosen

[Source](../../../internal/hub/store/usage_collector.go) · [TestClaudeEndedSourceSessionFreesTheOtherWorkers](../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.poll-source-ended","actor":"hub","event":"select-native-collector","outcome":"source-ended","requires":["steady","failover","selection","source-ended","inventory"],"stay":"Preserve authorization and all source-specific observation times.","expect":{"accountLeftUnpolled":false,"workerChoiceKept":true},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","op:usage_list"],"paths":["internal/hub/store/usage.go","internal/hub/server/usage_collection.go"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeEndedSourceSessionFreesTheOtherWorkers","via":["test"],"logs":[],"noLog":"The collector lease and authorized account read provide the evidence. No new log is needed.","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible"} -->

#### Scenario: Keep independent provider evidence through inventory refresh

- **WHEN** a Worker refreshes the Codex inventory while reporting an active Claude subscription
- **THEN** the Hub updates Codex eligibility without erasing the corresponding Claude comparison. A signed-out Codex account loses polling eligibility

[Source](../../../internal/hub/store/usage.go) · [TestUsageCodexInventoryPreservesClaudeChecks](../../../internal/hub/store/usage_native_checks_test.go)

<!-- transition {"id":"hub-usage.poll-inventory","actor":"hub","event":"select-native-collector","outcome":"inventory","requires":["steady","failover","selection","source-ended","inventory"],"stay":"Preserve authorization and all source-specific observation times.","expect":{"crossProviderInvalidation":false},"source":["code:internal/hub/store/usage.go","op:worker_usage","op:usage_list"],"paths":["internal/hub/store/usage_collector.go","internal/hub/store/usage_native_checks.go","internal/hub/server/usage_collection.go"],"test":"internal/hub/store/usage_native_checks_test.go::TestUsageCodexInventoryPreservesClaudeChecks","via":["test"],"logs":[],"noLog":"The collector lease and authorized account read provide the evidence. No new log is needed.","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible"} -->

### Requirement: Preserve a valid conditional balance while refreshing

A refresh request MUST NOT invalidate an otherwise eligible recent return from the same authorized native reader during its wait or an unexpired successor query. It SHALL NOT extend the fifteen-minute age limit, promote a cached value to a measurement or present a new query start as a completed check. A source change, failed query, expired or superseded lease or omitted allowance MUST NOT carry that reply forward.

#### Scenario: Retain the same reader through a pending check

- **WHEN** the owner refreshes a repeated allowance before its deadline and the same Worker subsequently starts its query
- **THEN** both reads can show the last still-valid reply at its original time. The pending request changes neither the measured reading nor the successful check

[Source](../../../internal/hub/store/usage_native_checks.go) · [TestUsageQueuedCheckPreservesRecentEvidence](../../../internal/hub/store/usage_native_checks_test.go)

<!-- transition {"id":"hub-usage.queued-retain","actor":"hub","event":"retain-queued-check","outcome":"pending","requires":["pending","invalid","visible","labelled"],"stay":"Keep original consumption evidence, owner scope and collector deadlines.","expect":{"newMeasurement":false,"checkTimeChanged":false},"source":["code:internal/hub/store/usage_native_checks.go","op:usage_list","op:usage_collector_set","web:GET /usage","web:POST /usage/{action}"],"paths":["internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go","internal/hub/web/page_usage.go"],"test":"internal/hub/store/usage_native_checks_test.go::TestUsageQueuedCheckPreservesRecentEvidence","via":["test"],"logs":[],"noLog":"The existing scoped usage read exposes the current state. No additional event or log is necessary.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Withhold an unconfirmed or ineligible reply

- **WHEN** the query fails, expires, is superseded or changes its authorized source, or the evidence ages out
- **THEN** the old check can no longer qualify that allowance. The ordinary measurement retains its own original date

[Source](../../../internal/hub/store/usage_native_checks.go) · [TestUsageQueuedCheckInvalidation](../../../internal/hub/store/usage_native_checks_test.go)

<!-- transition {"id":"hub-usage.queued-invalidate","actor":"hub","event":"retain-queued-check","outcome":"invalid","requires":["pending","invalid","visible","labelled"],"stay":"Keep original consumption evidence, owner scope and collector deadlines.","expect":{"renewReceipt":false},"source":["code:internal/hub/store/usage_native_checks.go","op:usage_list","op:usage_collector_set","web:GET /usage","web:POST /usage/{action}"],"paths":["internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go","internal/hub/web/page_usage.go"],"test":"internal/hub/store/usage_native_checks_test.go::TestUsageQueuedCheckInvalidation","via":["test"],"logs":[],"noLog":"The existing scoped usage read exposes the current state. No additional event or log is necessary.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Preserve the owner’s comparison on Refresh

- **WHEN** an owner requests a native check while a recent reply is still valid for an older measurement
- **THEN** the authorized overview and account rows retain their conditional estimates. An allowance omitted from the original response stays unconfirmed. Refresh cannot bypass the next eligible time

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageHTTPRefreshRetainsPreviousCheck](../../../internal/hub/server/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.queued-http","actor":"hub","event":"retain-queued-check","outcome":"visible","requires":["pending","invalid","visible","labelled"],"stay":"Keep original consumption evidence, owner scope and collector deadlines.","expect":{"earlierPoll":false,"confirmsOmission":false},"source":["code:internal/hub/web/page_usage.go","op:usage_list","op:usage_collector_set","web:GET /usage","web:POST /usage/{action}"],"paths":["internal/hub/store/usage_native_checks.go","internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/server/usage_native_check_test.go::TestUsageHTTPRefreshRetainsPreviousCheck","via":["test"],"logs":[],"noLog":"The existing scoped usage read exposes the current state. No additional event or log is necessary.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Keep the completed check clock separate

- **WHEN** a successor attempt is underway and an earlier valid native reply is being displayed
- **THEN** the comparison still uses the completed check time. Starting a request cannot make an older balance appear newly confirmed

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageQueryStartDoesNotRedateCheck](../../../internal/hub/web/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.queued-clock","actor":"hub","event":"retain-queued-check","outcome":"labelled","requires":["pending","invalid","visible","labelled"],"stay":"Keep original consumption evidence, owner scope and collector deadlines.","expect":{"datesDistinct":true},"source":["code:internal/hub/web/page_usage.go","op:usage_list","op:usage_collector_set","web:GET /usage","web:POST /usage/{action}"],"paths":["internal/hub/store/usage_native_checks.go","internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/web/usage_native_check_test.go::TestUsageQueryStartDoesNotRedateCheck","via":["test"],"logs":[],"noLog":"The existing scoped usage read exposes the current state. No additional event or log is necessary.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Keep the pace comparison compact

The Hub SHALL keep the conditional estimate indicator on the rate line in both Usage lists. A wide display SHALL accommodate the rate and budget gap on the same line for ordinary values. Narrow screens MAY wrap the two phrases. The full qualification MUST remain accessible.

#### Scenario: Compare a conditional rate beside a measured rate

- **WHEN** an earlier allowance has a recent matching reply and another allowance has a current measurement
- **THEN** only the conditional rate gets a compact estimate cue. Both rows keep the computed pace and gap. The text equivalent and Details explain the assumption without an extra label line

[Source](../../../internal/hub/web/templates/usage.html) · [TestUsageCompactConditionalPace](../../../internal/hub/web/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.compact-pace","actor":"member","event":"compare-pace","outcome":"compact","requires":["compact"],"stay":"Keep quota amounts, history and the current source unchanged.","expect":{"estimateTextAccessible":true,"addsLabelRow":false},"source":["code:internal/hub/web/templates/usage.html","web:GET /usage"],"paths":["internal/hub/web/static/usage.css","internal/hub/web/usage_forecast.go"],"test":"internal/hub/web/usage_native_check_test.go::TestUsageCompactConditionalPace","via":["test","browser"],"logs":[],"noLog":"The rendered rate and details provide the evidence. No new event is needed.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Explain the signed budget comparison in context

Account Details on both lists SHALL explain the calculation, the meaning of the sign, the relative pace and the limits of the data. A displayed example SHALL use the correct allowance and evidence time.

#### Scenario: Explain the comparison at its measurement

- **WHEN** the operator inspects current, conditional or older quota in Details
- **THEN** the Hub describes the even budget, gap in percentage points, relative rate and target tolerance. History uses each actual interval. A missing input produces no invented calculation

[Source](../../../internal/hub/web/templates/usage.html) · [TestUsagePaceExplanation](../../../internal/hub/web/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.pace-arithmetic","actor":"member","event":"pace-arithmetic","outcome":"visible","requires":["visible"],"stay":"Preserve the original report and every visibility rule.","expect":{"usesMeasurementClock":true,"relativeRateDistinct":true},"source":["code:internal/hub/web/templates/usage.html","web:GET /usage","op:usage_list"],"paths":["internal/hub/web/usage_forecast.go","internal/hub/web/page_usage.go","internal/hub/quota/history.go"],"test":"internal/hub/web/usage_native_check_test.go::TestUsagePaceExplanation","via":["test"],"logs":[],"noLog":"The scoped response and account details are directly testable.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Identify known subscription tiers

For recognized first-party subscription reports the Hub SHALL present the provider's tier alongside its explanation in Details and the authorized account response. It MUST preserve the raw value, source identity and all quota calculations. It MUST distinguish a tier name from an allowance multiplier.

#### Scenario: Map only supported provider plan identifiers

- **WHEN** the account belongs to a known subscription provider
- **THEN** a known identifier has the appropriate tier name. A legacy or ambiguous label cannot invent a multiplier for an account. Unknown and custom plans retain their native values

[Source](../../../internal/hub/quota/insights.go) · [TestUsagePlanDisplay](../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.plan-names","actor":"member","event":"plan-names","outcome":"visible","requires":["visible"],"stay":"Preserve the original report and every visibility rule.","expect":{"rawPlanChanged":false},"source":["code:internal/hub/quota/insights.go","web:GET /usage","op:usage_list"],"paths":["internal/hub/store/usage_insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/quota/insights_test.go::TestUsagePlanDisplay","via":["test"],"logs":[],"noLog":"The scoped response and account details are directly testable.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Preserve account scope on tier reads

- **WHEN** an authorized viewer lists subscriptions with a named account and a Worker filter
- **THEN** the API returns the same tier information used by the dashboard without modifying the raw plan or revealing accounts outside that scope

[Source](../../../internal/hub/store/usage_insights.go) · [TestUsageHTTPPlanDisplay](../../../internal/hub/server/usage_http_verification_test.go)

<!-- transition {"id":"hub-usage.plan-readback","actor":"member","event":"plan-readback","outcome":"visible","requires":["visible"],"stay":"Preserve the original report and every visibility rule.","expect":{"authorizedOnly":true,"aliasChangesPlan":false},"source":["code:internal/hub/store/usage_insights.go","web:GET /usage","op:usage_list"],"paths":["internal/ops/hub_usage.go","internal/hub/web/templates/usage.html"],"test":"internal/hub/server/usage_http_verification_test.go::TestUsageHTTPPlanDisplay","via":["test"],"logs":[],"noLog":"The scoped response and account details are directly testable.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Restrict subscription telemetry and identifier readback

The Hub SHALL export only a bounded deduplicated projection of authorized approved subscription sources. Its key lookup SHALL be available to a non-impersonating administrator with full authority when the actual usage pipeline is active. A restricted API key or ordinary account response MUST NOT expose the link between a real account and its telemetry series.

#### Scenario: Bound usage snapshots

- **WHEN** multiple Workers report a subscription and other subscriptions exceed the projection limit
- **THEN** a read-only snapshot deduplicates approved sources with a finite account budget, preserving each allowance’s own evidence and avoiding a write lock

[Source](../../../internal/hub/store/usage_insights.go) · [TestUsageTelemetrySnapshotApprovalAndBound](../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.bound-usage-snapshots","actor":"hub","event":"bound-usage-snapshots","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"maxAccounts":128},"source":["code:internal/hub/store/usage_insights.go","setting:otel_metrics","setting:otel"],"paths":["internal/hub/store/usage_read.go","internal/hub/store/usage_native_checks.go","internal/obs/otel/usage.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageTelemetrySnapshotApprovalAndBound","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Skip reset candidates

- **WHEN** recently reset account records outnumber the evaluation budget
- **THEN** the Hub excludes exhausted historical cycles from that candidate budget while retaining genuine zero readings and authorized current peer allowances. An exported account shows the same reading as Accounts, a running cycle before one that has ended

[Source](../../../internal/hub/store/usage_insights.go) · [TestUsageTelemetryExpiredAccountsDoNotUseExportBudget](../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.skip-reset-candidates","actor":"hub","event":"skip-reset-candidates","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"resetConsumesBudget":false},"source":["code:internal/hub/store/usage_insights.go","setting:otel_metrics","setting:otel"],"paths":["internal/hub/store/usage_read.go","internal/obs/otel/usage.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageTelemetryExpiredAccountsDoNotUseExportBudget","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Match usage series

- **WHEN** an authorized administrator opens account details with the exporter running
- **THEN** the returned account and allowance keys match the collector. No restricted, impersonated or inactive read can reveal them

[Source](../../../internal/hub/server/mod_usage.go) · [TestUsageHTTPMetricKeysRequireDomainAdminAndActiveExport](../../../internal/hub/server/mod_usage_metrics_test.go)

<!-- transition {"id":"hub-usage.match-usage-series","actor":"hub","event":"match-usage-series","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"rawIdentityExported":false},"source":["code:internal/hub/server/mod_usage.go","setting:otel_metrics","setting:otel","op:usage_list"],"paths":["internal/obs/otel/usage.go","internal/ops/hub_usage.go","internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/web/page_usage.go","internal/hub/web/static/usage.css"],"test":"internal/hub/server/mod_usage_metrics_test.go::TestUsageHTTPMetricKeysRequireDomainAdminAndActiveExport","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Page usage series

- **WHEN** the metric identifiers increase an account response size
- **THEN** the Hub counts the final byte cost before selecting the cursor so that paging neither duplicates nor skips a subscription

[Source](../../../internal/hub/store/usage_insights.go) · [TestUsageInsightsByteLimitCursorIncludesEveryAccount](../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.page-usage-series","actor":"hub","event":"page-usage-series","outcome":"checked","requires":["checked"],"stay":"Preserve the verified account, owner scope and the original evidence.","expect":{"paginationPreserved":true},"source":["code:internal/hub/store/usage_insights.go","op:usage_list"],"paths":["internal/hub/server/mod_usage.go","internal/hub/store/usage_read.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageInsightsByteLimitCursorIncludesEveryAccount","via":["test"],"logs":[],"noLog":"The scoped result, observed output or durable selection provides the evidence. No additional content is logged.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Show how the last three hours used a subscription

The usage overview SHALL draw the balance of every allowance of an authorized subscription account over the last three hours in slots of five minutes. A change of one percentage point MUST be visible, and a slot checked without a change MUST differ from one that was not checked. The estimated price of the work of the visible Claude Code sessions has a scale of its own. Only Workers the caller may see contribute.

#### Scenario: Tell movement, no change and no reading apart

- **WHEN** a member opens the overview
- **THEN** each slot shows whether the allowance moved, was checked and stayed the same, began a new cycle or was not checked. A repeated answer counts as a check and does not undo a newer correction. A lower balance within a cycle is a correction and not a use. Nothing is assumed between a reset and the first reading after it

[Source](../../../internal/hub/quota/recent.go) · [TestRecentShowsMovedUnchangedAndUnread](../../../internal/hub/quota/recent_test.go)

<!-- transition {"id":"hub-usage.recent-hours","actor":"member","event":"view-recent-hours","outcome":"drawn","requires":["drawn","counted"],"stay":"Keep access limited to the caller’s existing scope.","expect":{"slotMinutes":5,"hours":3,"repeatedAnswerIsACheck":true},"source":["code:internal/hub/quota/recent.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/web/usage_recent.go","internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css","internal/hub/web/static/usage.js","internal/ops/hub_usage.go"],"test":"internal/hub/quota/recent_test.go::TestRecentShowsMovedUnchangedAndUnread","via":["test"],"logs":[],"noLog":"Stored values, readback and rendering prove this result. No usage event is emitted.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Count the work of the visible sessions

- **WHEN** a Claude Code session of the account reports a higher estimated price than before
- **THEN** the difference counts in the slot of that report. The first report of a session, or of another conversation in it, only sets the starting point, and another person's Worker never adds to it. The slots are deleted after a few hours and when the Worker changes its owner

[Source](../../../internal/hub/store/usage_recent.go) · [TestUsageRecentHoursOfAnAccount](../../../internal/hub/store/usage_recent_test.go)

<!-- transition {"id":"hub-usage.recent-work","actor":"member","event":"view-recent-hours","outcome":"counted","requires":["drawn","counted"],"stay":"Keep access limited to the caller’s existing scope.","expect":{"firstReportCounts":false,"crossScope":false},"source":["code:internal/hub/store/usage_recent.go","op:usage_list","web:GET /usage","migration:hub/0079_usage_recent"],"paths":["internal/hub/store/usage.go","internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go","internal/hub/store/migrations/0079_usage_recent.sql"],"test":"internal/hub/store/usage_recent_test.go::TestUsageRecentHoursOfAnAccount","via":["test"],"logs":[],"noLog":"Stored values, readback and rendering prove this result. No usage event is emitted.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Show the recent use in the row of an allowance

- **WHEN** a member reads the table of the subscription accounts on the overview
- **THEN** every allowance draws these hours between its reset and its pace: use within a slot is a peak, no change is a flat line and a slot that was not checked is dotted. Rows for all models show the reported Claude Code work behind the line, and its figures are in the text of the chart

[Source](../../../internal/hub/web/usage_recent.go) · [TestUsageAllowanceRowDrawsTheLastThreeHours](../../../internal/hub/web/usage_recent_test.go)

<!-- transition {"id":"hub-usage.recent-row","actor":"member","event":"view-allowance-row","outcome":"drawn","stay":"Keep access limited to the caller’s existing scope.","expect":{"chartPerAllowance":true,"betweenResetAndPace":true,"uncheckedDrawnAsNoChange":false},"source":["code:internal/hub/web/usage_recent.go","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"test":"internal/hub/web/usage_recent_test.go::TestUsageAllowanceRowDrawsTheLastThreeHours","via":["test"],"logs":[],"noLog":"Stored values, readback and rendering prove this result. No usage event is emitted.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Project consumption immediately before the current reset

The Hub SHALL calculate a separate end-of-period estimate for each authorized subscription allowance. It MUST prefer the most recent comparable six hours, then the nearest other interval, then the cycle average, and name the basis. It MUST retain the existing three forward horizons and their reset rules. The reset target is the instant just before the provider starts a new period. Never carry a rate between accounts, sources, plans, allowances or cycles.

#### Scenario: Extrapolate the last six hours through the reset

- **WHEN** two fresh or historical readings establish a six-hour rate ending at a current balance
- **THEN** the current share plus the change in percentage points times the time from the later observation to reset divided by the observed interval gives the projected demand. Calculation uses unrounded inputs and the actual endpoints. Usage stops at 100%, while demand may exceed 100%

[Source](../../../internal/hub/quota/history.go) · [TestResetForecastMeasured](../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.reset-projection","actor":"member","event":"estimate-before-reset","outcome":"computed","requires":["computed","substituted","withheld","qualified","isolated"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"lookbackHours":6,"capsUsage":true,"includesUncappedDemand":true},"source":["code:internal/hub/quota/history.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/quota/insights_test.go::TestResetForecastMeasured","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Substitute the nearest interval or the cycle average when six hours are missing

- **WHEN** a current balance has no checkpoint within ten minutes of six hours back, because the allowance is short, the source is new or reporting paused
- **THEN** the estimate uses the retained earlier reading of the same cycle whose distance from the endpoint is closest to six hours as a ratio, shorter or longer, at least one hour or 5% of the cycle apart. The longer interval wins an equal ratio. Without any such reading it uses the current balance divided by the time since the cycle started. The result is marked as not six hours, names its basis as nearest interval or cycle average, and reports the actual start, end and coverage. An allowance that shows fixed-horizon forecasts from its own reading therefore also shows a value at reset. A balance that the merge took from another source keeps its history there, so the merged row withholds a measured cycle average for it

[Source](../../../internal/hub/quota/history.go) · [TestResetForecastNearestInterval](../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.reset-fallback","actor":"member","event":"estimate-before-reset","outcome":"substituted","requires":["computed","substituted","withheld","qualified","isolated"],"guard":"No checkpoint lies within ten minutes of six hours before the reading.","stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"bases":["six_hours","nearest_interval","cycle_average"],"marksOtherBasis":true,"inferredZeros":0},"source":["code:internal/hub/quota/history.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/insights.go","internal/ops/hub_usage.go","internal/hub/web/usage_forecast.go"],"test":"internal/hub/quota/insights_test.go::TestResetForecastNearestInterval","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Bound the evidence and withhold misleading estimates

- **WHEN** the reading falls in the first hour or first 5% of its cycle, whichever is shorter, the period has ended, the reading is too old or evidence is invalid
- **THEN** the nearest valid checkpoint within ten minutes of the six-hour target may establish full coverage. An earlier point from another cycle, with a higher balance or closer than the minimum interval never supplies a rate. Early, stale, expired or unknown evidence gives a reason without a number. A current exhausted allowance without a comparable interval stays at 100% without a fabricated interval

[Source](../../../internal/hub/quota/history.go) · [TestResetForecastBoundaries](../../../internal/hub/quota/insights_test.go)

<!-- transition {"id":"hub-usage.reset-bounds","actor":"member","event":"estimate-before-reset","outcome":"withheld","requires":["computed","substituted","withheld","qualified","isolated"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"boundaryToleranceMinutes":10,"usesActualCoverage":true,"inferredZeros":0},"source":["code:internal/hub/quota/history.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/quota/insights_test.go::TestResetForecastBoundaries","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Keep reported changes and assumptions distinct from measurements

- **WHEN** the same allowance has a qualifying native reading and a measured history, possibly with different coverage
- **THEN** six-hour intervals take priority over other intervals, and any interval over the cycle average. Comparable direct measurements win ties. Between two other intervals the one nearer to six hours provides the input. A cached reply can support only a conditional forecast. Neither the measurement clock nor the measured comparisons change

[Source](../../../internal/hub/quota/native.go) · [TestResetForecastSelectsQualifiedEvidence](../../../internal/hub/quota/native_test.go)

<!-- transition {"id":"hub-usage.reset-qualified","actor":"member","event":"estimate-before-reset","outcome":"qualified","requires":["computed","substituted","withheld","qualified","isolated"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"preservesMeasurement":true,"conditionalMarked":true},"source":["code:internal/hub/quota/native.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/quota/history.go","internal/hub/quota/insights.go","internal/ops/hub_usage.go"],"test":"internal/hub/quota/native_test.go::TestResetForecastSelectsQualifiedEvidence","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Resolve only authorized data for each allowance

- **WHEN** stored observations are merged for a permitted account and source
- **THEN** the Hub resolves the forecast from that allowance's own comparable history and any matching authorized native check. Another Worker or unrelated period cannot supply the rate

[Source](../../../internal/hub/store/usage_insights.go) · [TestUsageResetForecastStoredSelection](../../../internal/hub/store/usage_insights_test.go)

<!-- transition {"id":"hub-usage.reset-isolation","actor":"member","event":"estimate-before-reset","outcome":"isolated","requires":["computed","substituted","withheld","qualified","isolated"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"borrowsHistory":false},"source":["code:internal/hub/store/usage_insights.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/store/usage_native_checks.go","internal/hub/quota/insights.go"],"test":"internal/hub/store/usage_insights_test.go::TestUsageResetForecastStoredSelection","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

### Requirement: Compare the same reset result in the dashboard and the account API

An authorized account response SHALL expose the resolved reset forecast separately from the forward forecasts. Both lists MUST display this value without a browser-side projection or extra provider request. Details SHALL distinguish the endpoint, the time covered and the limits of the estimate.

#### Scenario: Read a projected finish even when every fixed horizon crosses the reset

- **WHEN** the allowance went from 20% to 32% over six hours and resets ninety minutes after the later reading
- **THEN** the scoped account API and both lists report 35% at reset. Each ordinary horizon reports a reset. A different owner without qualifying history cannot read the first owner's forecast. No new Worker request is opened

[Source](../../../internal/hub/store/usage_insights.go) · [TestUsageHTTPResetForecast](../../../internal/hub/server/usage_http_verification_test.go)

<!-- transition {"id":"hub-usage.reset-readback","actor":"member","event":"compare-reset-forecast","outcome":"returned","requires":["returned","displayed","explained"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"usedPercent":35,"horizons":[6,12,24],"workerCalls":0},"source":["code:internal/hub/store/usage_insights.go","op:usage_list","web:GET /usage"],"paths":["internal/ops/hub_usage.go","docs/api/openapi.json","research/minion-usage/openapi.json","internal/hub/web/templates/usage.html"],"test":"internal/hub/server/usage_http_verification_test.go::TestUsageHTTPResetForecast","via":["test"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: See the estimate in both account lists

- **WHEN** the member scans Subscriptions or Accounts with more than one allowance
- **THEN** each forecast has a separate At reset value adjacent to the existing estimates. Over-cap demand is distinguishable from available usage. Details retains each allowance's own explanation

[Source](../../../internal/hub/web/templates/usage.html) · [TestUsageResetForecastListsAndDetails](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.reset-visible","actor":"member","event":"compare-reset-forecast","outcome":"displayed","requires":["returned","displayed","explained"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"hasResetColumn":true,"extraActions":0},"source":["code:internal/hub/web/templates/usage.html","op:usage_list","web:GET /usage"],"paths":["internal/hub/web/static/usage.css","internal/hub/web/page_usage.go","internal/hub/web/usage_forecast.go"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageResetForecastListsAndDetails","via":["test","browser"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Understand uncertainty without guessing a balance

- **WHEN** an estimate depends on a shorter interval or cached response, or there is no usable estimate
- **THEN** the list and Details distinguish partial coverage, conditional assumptions and absence. Unavailable data cannot look like zero percent used

[Source](../../../internal/hub/web/usage_forecast.go) · [TestUsageResetForecastDisclosesEvidenceAndUnavailableStates](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.reset-explanation","actor":"member","event":"compare-reset-forecast","outcome":"explained","requires":["returned","displayed","explained"],"stay":"Retain the authorized reading, account, scope and evidence time.","expect":{"conditionalDistinct":true,"missingIsZero":false},"source":["code:internal/hub/web/usage_forecast.go","op:usage_list","web:GET /usage"],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.css"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageResetForecastDisclosesEvidenceAndUnavailableStates","via":["test","browser"],"logs":[],"noLog":"Rendering, readback and receiver tests verify this result. No new usage event or extra log is required.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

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
