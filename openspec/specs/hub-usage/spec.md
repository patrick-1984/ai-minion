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

The Hub SHALL preserve missing observations as unknown, merge comparable windows for the matching account, and schedule native quota pulls only for an attested source with current authority and an available lease.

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
