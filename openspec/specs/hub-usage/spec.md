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

#### Scenario: Keep observation age after failed or identical reads

- **WHEN** a failed, empty or identical cached Claude result follows a usable quota measurement
- **THEN** the previous usable windows retain their measurement age and the latest query status remains a separate fact

[Source](../../../internal/hub/store/usage_collector.go) · [TestClaudeQuotaLeaseAndFreshness](../../../internal/hub/store/usage_claude_test.go)

<!-- transition {"id":"hub-usage.claude-freshness","from":"hub-usage.quota-visible","to":"hub-usage.quota-visible","actor":"hub","event":"poll","outcome":"claude-no-new-measurement","expect":{"identicalResultRestamped":false,"failedReadErasedMeasurement":false,"lastProbeSeparate":true},"source":["code:internal/hub/store/usage_collector.go","op:worker_usage","feature:usage.claude_quota.v1"],"test":"internal/hub/store/usage_claude_test.go::TestClaudeQuotaLeaseAndFreshness","via":["test"],"logs":[],"paths":["internal/hub/store/usage_claude.go","internal/hub/store/usage_read.go","internal/ops/usage_windows_merge.go","internal/hub/store/usage_monitor_prompt.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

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

- **WHEN** an authorized browser reads usage for sessions with a verified native subscription account, an unverified profile, or an account display alias
- **THEN** the page shows the exact harness and verified native identity where known, labels an unresolved account as unknown, and presents the Hub owner and alias separately

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageTablesSeparateNativeAccountsAndBucketActions](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.native-label-display","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"member","event":"read-session-identity","outcome":"native-or-unknown","expect":{"nativeLabelPresent":true,"aliasUsedAsNative":false,"ownerUsedAsNative":false,"unknownExplicit":true},"source":["code:internal/hub/web/page_usage.go","web:GET /usage","op:usage_list"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageTablesSeparateNativeAccountsAndBucketActions","via":["test","browser"],"logs":[],"paths":["internal/hub/store/usage_read.go","internal/hub/web/templates/usage.html","internal/hub/web/page_usage_monitors.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep nomination outside the bucket selection workflow

- **WHEN** an owner moves between Sessions, Accounts and Subscription monitors
- **THEN** the menu exposes Subscription monitors by name. Saved monitors and eligible candidates appear in their own rows without bucket checkboxes or a second confirmation for marking

[Source](../../../internal/hub/web/page_usage_monitors.go) · [TestUsageTablesSeparateNativeAccountsAndBucketActions](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.monitor-view-navigation","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"open-monitor-view","outcome":"independent-controls","expect":{"startVisible":true,"nominationHasRequiredTick":false,"bucketModePresentOnMonitors":false},"source":["code:internal/hub/web/page_usage_monitors.go","web:GET /usage","op:usage_monitor_set"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageTablesSeparateNativeAccountsAndBucketActions","via":["test","browser"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Assign accounts to a bucket in their own workflow

- **WHEN** a user enters Move to bucket on Accounts or Sessions
- **THEN** the user can explicitly choose the destination and rows, see a matching selection count, and apply or cancel without changing nominations

[Source](../../../internal/hub/web/static/usage.js) · [TestUsageInteractionScript](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.bucket-mode","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"move-usage-rows","outcome":"counted-batch","expect":{"selectionHiddenByDefault":true,"requiresDestination":true,"countMatches":true,"cancelClearsSelection":true},"source":["code:internal/hub/web/static/usage.js","web:GET /usage","web:POST /usage/{action}","op:usage_bucket_set"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageInteractionScript","via":["test","browser"],"logs":[],"paths":["internal/hub/web/page_usage.go","internal/hub/web/templates/usage.html"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Translate the explicit unassigned bucket choice

- **WHEN** an owner submits selected account rows to Unassigned in the named batch workflow
- **THEN** the browser form creates only a bucket assignment operation and retains the Accounts view

[Source](../../../internal/hub/web/page_usage.go) · [TestUsageBucketNamedRowMoveDoesNotNominate](../../../internal/hub/web/page_usage_table_test.go)

<!-- transition {"id":"hub-usage.move-unassigned","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"owner","event":"submit-bucket-move","outcome":"assignment-only","expect":{"assignmentCalls":1,"nominationCalls":0,"displayValueExposed":false},"source":["code:internal/hub/web/page_usage.go","web:POST /usage/{action}","op:usage_bucket_set"],"test":"internal/hub/web/page_usage_table_test.go::TestUsageBucketNamedRowMoveDoesNotNominate","via":["test"],"logs":[],"paths":["internal/hub/web/templates/usage.html","internal/hub/web/static/usage.js"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep a selection or detail editor through automatic refresh

- **WHEN** a timed read begins while the named bucket workflow is active or a detail editor opens before the response returns
- **THEN** the page defers replacement and applies deferred data when it can keep the current controls and draft safe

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
