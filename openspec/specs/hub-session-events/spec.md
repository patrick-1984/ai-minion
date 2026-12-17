# Hub Session Lists and Events Specification

## Purpose

The Hub maintains Worker-reported session facts, returns filtered session lists, and publishes readable live changes through API events and web fragments.

## Requirements

### Requirement: Ingest the current Worker generation as one ordered feed

The Hub SHALL accept session facts from the current authenticated Worker generation. The first snapshot SHALL establish its complete view. Valid subsequent changes SHALL apply in order, and malformed, stale or superseded input SHALL leave the current generation protected.

#### Scenario: Establish the Worker’s current session state

- **WHEN** a current authenticated Worker publishes a snapshot followed by ordered state changes
- **THEN** the Hub exposes the updated session facts that match the most recent valid delta

[Source](../../../internal/hub/workers/events.go) · [TestSnapshotAndEventsKeepTheLatestState](../../../internal/hub/workers/events_test.go)

<!-- transition {"id":"hub-session-events.feed-snapshot","from":"hub.online","to":"hub-session-events.feed-current","actor":"worker","event":"start-feed","outcome":"applied","requires":["applied","invalid"],"expect":{"latestStateVisible":true},"source":["code:internal/hub/workers/events.go","frame:events.snapshot","hub:events"],"test":"internal/hub/workers/events_test.go::TestSnapshotAndEventsKeepTheLatestState","via":["test"],"logs":[],"noLog":"Session-state ingest updates read models without recording an operator write."} -->

#### Scenario: Reset a feed that violates its protocol

- **WHEN** the feed delivers an invalid frame or invalid sequence
- **THEN** the Hub resets the affected feed and rejects that update

[Source](../../../internal/hub/workers/events.go) · [TestServeFeedResetsOnProtocolErrors](../../../internal/hub/workers/events_test.go)

<!-- transition {"id":"hub-session-events.invalid-feed","from":"hub.online","to":"hub-session-events.feed-reset","actor":"worker","event":"start-feed","outcome":"invalid","expect":{"feedReset":true},"source":["code:internal/hub/workers/events.go"],"paths":["internal/hub/workers/streams.go"],"test":"internal/hub/workers/events_test.go::TestServeFeedResetsOnProtocolErrors","via":["test"],"logs":[],"noLog":"Invalid state frames end the feed before applying a session action."} -->

#### Scenario: Rebuild the feed with one atomic reconnect snapshot

- **WHEN** a reconnect establishes a fresh snapshot after the previous feed ended
- **THEN** the complete current view replaces the previous snapshot and subsequent deltas apply to that new view

[Source](../../../internal/hub/workers/events.go) · [TestReconnectSnapshotReplacesStateAtomically](../../../internal/hub/workers/events_test.go)

<!-- transition {"id":"hub-session-events.fresh-snapshot","from":"hub-session-events.feed-reset","to":"hub-session-events.feed-current","actor":"worker","event":"resnapshot","outcome":"replaced","expect":{"atomicReplacement":true},"source":["code:internal/hub/workers/events.go"],"test":"internal/hub/workers/events_test.go::TestReconnectSnapshotReplacesStateAtomically","via":["test"],"logs":[],"noLog":"Snapshot replacement updates current facts, independent of operator audit."} -->

#### Scenario: Ignore changes from a superseded feed handle

- **WHEN** an older feed sends data after a replacement connection or feed is current
- **THEN** the Hub keeps the current generation’s state unchanged by the old handle

[Source](../../../internal/hub/workers/events.go) · [TestSupersededHandlesChangeNothing](../../../internal/hub/workers/events_test.go)

<!-- transition {"id":"hub-session-events.superseded-feed","from":"hub-session-events.feed-current","to":"hub-session-events.feed-current","actor":"worker","event":"send-delta","outcome":"superseded","stay":"Wait for an update from the current feed.","expect":{"oldFeedApplied":false},"source":["code:internal/hub/workers/events.go"],"test":"internal/hub/workers/events_test.go::TestSupersededHandlesChangeNothing","via":["test"],"logs":[],"noLog":"The old feed is fenced before it can change facts."} -->

#### Scenario: Persist a new terminal instance and retire the previous grant

- **WHEN** a current snapshot reports different instance identity for a previously known session name
- **THEN** the Hub persists the new instance and ends grants to the replaced instance together, including after a restart

[Source](../../../internal/hub/workers/events.go) · [TestReplacedSessionGrantDoesNotComeBackAfterARestart](../../../internal/hub/workers/session_replace_restart_test.go)

<!-- transition {"id":"hub-session-events.replaced-session","from":"hub-session-events.feed-current","to":"hub-session-events.feed-current","actor":"worker","event":"replace-session","outcome":"new-instance","stay":"Use grants made for the current terminal instance.","expect":{"oldGrantRowsAfterRestart":0,"endAuditRows":1,"newInstanceRetained":true},"source":["code:internal/hub/workers/events.go","feature:session.instance_id.list.v1","frame:event","hub:session_purge","migration:hub/0041_session_instance"],"paths":["internal/hub/store/session_instance.go"],"test":"internal/hub/workers/session_replace_restart_test.go::TestReplacedSessionGrantDoesNotComeBackAfterARestart","via":["test"],"logs":["grant.end@audit"]} -->

#### Scenario: Label retained session facts as offline

- **WHEN** a previously observed Worker disconnects while still enrolled
- **THEN** a scoped session list can retain its last state with online false, and online filters distinguish it from connected Workers

[Source](../../../internal/hub/api/h_sessions.go) · [TestSessionsOfflineWorkersKeepTheirLastState](../../../internal/hub/api/events_test.go)

<!-- transition {"id":"hub-session-events.offline-copy","from":"hub-session-events.feed-current","to":"hub.approved","actor":"worker","event":"disconnect-feed","outcome":"offline","expect":{"retained":true,"online":false},"source":["code:internal/hub/api/h_sessions.go"],"paths":["internal/hub/workers/events.go"],"test":"internal/hub/api/events_test.go::TestSessionsOfflineWorkersKeepTheirLastState","via":["test"],"logs":[],"noLog":"Disconnect updates the read model, independent of any approval or removal audit."} -->

### Requirement: Filter session data by the current authenticated audience

The Hub SHALL intersect its current readable resources with listing filters and credential scope. An administrator’s default list and feed SHALL include their own Workers. Broader explicitly selected access SHALL remain subject to the live principal and its actual scope.

#### Scenario: Default the administrator’s session list to their Workers

- **WHEN** an administrator requests the session list with no all parameter
- **THEN** only the caller’s sessions appear, and explicit all=true includes additional authorized sessions

[Source](../../../internal/hub/api/h_sessions.go) · [TestSessionsAdminDefaultIsMine](../../../internal/hub/api/events_test.go)

<!-- transition {"id":"hub-session-events.admin-list","from":"hub.signed-in","to":"hub-session-events.listed","actor":"administrator","event":"list-sessions","outcome":"mine","end":true,"expect":{"defaultMine":true,"explicitAllExpanded":true},"source":["code:internal/hub/api/h_sessions.go","op:sessions_list","http:/api/v1/sessions"],"paths":["internal/hub/api/events.go"],"test":"internal/hub/api/events_test.go::TestSessionsAdminDefaultIsMine","via":["test"],"logs":[],"noLog":"The list reads authorized session facts."} -->

#### Scenario: Intersect API key resource scope and owner authority

- **WHEN** a user’s API key requests sessions in its configured scope
- **THEN** the response excludes sessions outside the intersection of credential scope and the owner’s current access

[Source](../../../internal/hub/api/h_sessions.go) · [TestSessionsAreFilteredByKeyScope](../../../internal/hub/api/events_test.go)

<!-- transition {"id":"hub-session-events.key-scope","from":"hub.ready","to":"hub-session-events.listed","actor":"api-key","event":"list-sessions","outcome":"filtered","end":true,"expect":{"scopeApplied":true,"ownerAuthorityApplied":true},"source":["code:internal/hub/api/h_sessions.go"],"paths":["internal/hub/api/events.go"],"test":"internal/hub/api/events_test.go::TestSessionsAreFilteredByKeyScope","via":["test"],"logs":[],"noLog":"The query reads authorized facts without changing shares or grants."} -->

#### Scenario: Start the API feed with a readable snapshot and deltas

- **WHEN** an authorized client opens the API event stream
- **THEN** the first event supplies the readable session snapshot and subsequent events follow the same permission gate

[Source](../../../internal/hub/api/events.go) · [TestEventsStartWithASnapshotAndDeliverOnlyReadableEvents](../../../internal/hub/api/events_test.go)

<!-- transition {"id":"hub-session-events.sse-snapshot","from":"hub.signed-in","to":"hub-session-events.subscription-open","actor":"client","event":"subscribe","outcome":"snapshot","requires":["snapshot","refused"],"expect":{"firstEvent":"snapshot","unreadableEventsDelivered":false},"source":["code:internal/hub/api/events.go","http:/api/v1/events"],"paths":["internal/hub/workers/events.go"],"test":"internal/hub/api/events_test.go::TestEventsStartWithASnapshotAndDeliverOnlyReadableEvents","via":["test"],"logs":[],"noLog":"Subscribing establishes a filtered read feed."} -->

#### Scenario: Refuse a subscription for a Worker outside scope

- **WHEN** a signed-in client requests a Worker feed it cannot read
- **THEN** the Hub returns an HTTP refusal before starting the event stream

[Source](../../../internal/hub/api/events.go) · [TestEventsOpenErrors](../../../internal/hub/api/events_test.go)

<!-- transition {"id":"hub-session-events.sse-refused","from":"hub.signed-in","to":"hub-session-events.subscription-closed","actor":"client","event":"subscribe","outcome":"refused","end":true,"expect":{"streamStarted":false},"source":["code:internal/hub/api/events.go"],"test":"internal/hub/api/events_test.go::TestEventsOpenErrors","via":["test"],"logs":[],"noLog":"Subscription authorization fails before SSE headers and content."} -->

### Requirement: Recheck live visibility and terminate invalid subscriptions

The Hub SHALL apply current visibility at emission, including when a queued event was once readable. Credential loss, reassignment, stream backpressure, shutdown and end of feed SHALL have bounded termination or resynchronization behavior.

#### Scenario: Drop an event queued before a share restriction

- **WHEN** a session’s state or screen event was queued before a share change removes that session
- **THEN** the queued content is withheld, a removal marker may clear the client view, and a fresh snapshot excludes the session

[Source](../../../internal/hub/api/events.go) · [TestEventsQueuedBeforeShareSetAreNotDeliveredAfterIt](../../../internal/hub/api/events_share_test.go)

<!-- transition {"id":"hub-session-events.queued-unshare","from":"hub-session-events.subscription-open","to":"hub-session-events.subscription-open","actor":"hub","event":"emit","outcome":"withheld","stay":"Other shared sessions retain their readable feeds.","expect":{"queuedContentDelivered":false,"removalVisible":true,"snapshotContainsUnshared":false},"source":["code:internal/hub/api/events.go"],"paths":["internal/hub/workers/events_share.go"],"test":"internal/hub/api/events_share_test.go::TestEventsQueuedBeforeShareSetAreNotDeliveredAfterIt","via":["test"],"logs":[],"noLog":"Emission checks the current share rule without changing it."} -->

#### Scenario: End a feed after credential revocation

- **WHEN** the credential for an open event feed is revoked
- **THEN** the subscriber receives access_lost and the feed closes

[Source](../../../internal/hub/api/events.go) · [TestEventsEndWhenTheCredentialIsRevoked](../../../internal/hub/api/events_test.go)

<!-- transition {"id":"hub-session-events.credential-revoked","from":"hub-session-events.subscription-open","to":"hub-session-events.subscription-closed","actor":"hub","event":"reauthorize","outcome":"revoked","end":true,"requires":["revoked","permissions-changed","worker-reassigned"],"expect":{"lastEvent":"access_lost","streamClosed":true},"source":["code:internal/hub/api/events.go"],"test":"internal/hub/api/events_test.go::TestEventsEndWhenTheCredentialIsRevoked","via":["test"],"logs":[],"noLog":"The event reports invalid access on the feed. Credential revocation is audited where it commits."} -->

#### Scenario: Drop permissions that no longer hold on a broad feed

- **WHEN** a Worker on a broad event feed moves to an owner the subscriber cannot see
- **THEN** events for that Worker stop while authorized current resources can still send events

[Source](../../../internal/hub/api/events.go) · [TestEventsReauthorisationDropsStalePermissions](../../../internal/hub/api/events_test.go)

<!-- transition {"id":"hub-session-events.scope-recheck","from":"hub-session-events.subscription-open","to":"hub-session-events.subscription-open","actor":"hub","event":"reauthorize","outcome":"permissions-changed","stay":"Continue to follow the caller’s current readable scopes.","expect":{"previousWorkerEventsDelivered":false,"feedStillOpen":true},"source":["code:internal/hub/api/events.go"],"test":"internal/hub/api/events_test.go::TestEventsReauthorisationDropsStalePermissions","via":["test"],"logs":[],"noLog":"Access filtering changes the subscriber view without mutating resources."} -->

#### Scenario: Close a Worker-specific feed after reassignment

- **WHEN** the Worker explicitly selected by a subscription is reassigned away from the caller
- **THEN** the scoped stream ends with access_lost

[Source](../../../internal/hub/api/events.go) · [TestEventsEndWhenTheSelectedWorkerIsReassigned](../../../internal/hub/api/events_test.go)

<!-- transition {"id":"hub-session-events.selected-owner-changed","from":"hub-session-events.subscription-open","to":"hub-session-events.subscription-closed","actor":"hub","event":"reauthorize","outcome":"worker-reassigned","end":true,"expect":{"lastEvent":"access_lost","streamClosed":true},"source":["code:internal/hub/api/events.go"],"test":"internal/hub/api/events_test.go::TestEventsEndWhenTheSelectedWorkerIsReassigned","via":["test"],"logs":[],"noLog":"The reassignment has its own audit. This case checks feed termination."} -->

#### Scenario: Keep an idle API feed alive with a heartbeat comment

- **WHEN** no application event occurs before the heartbeat interval
- **THEN** the API stream emits an SSE comment

[Source](../../../internal/hub/api/events.go) · [TestEventsHeartbeat](../../../internal/hub/api/events_test.go)

<!-- transition {"id":"hub-session-events.heartbeat","from":"hub-session-events.subscription-open","to":"hub-session-events.subscription-open","actor":"hub","event":"idle-tick","outcome":"heartbeat","stay":"Continue to wait for the next event or recheck.","expect":{"sseComment":true},"source":["code:internal/hub/api/events.go"],"test":"internal/hub/api/events_test.go::TestEventsHeartbeat","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Reset a slow event consumer

- **WHEN** the subscription can no longer keep up with queued changes
- **THEN** the Hub resets that feed so a new subscription can fetch a fresh snapshot

[Source](../../../internal/hub/api/events.go) · [TestEventsSlowConsumerIsReset](../../../internal/hub/api/events_test.go)

<!-- transition {"id":"hub-session-events.slow-feed","from":"hub-session-events.subscription-open","to":"hub-session-events.subscription-closed","actor":"hub","event":"buffer-pressure","outcome":"reset","end":true,"expect":{"lastEvent":"reset","streamClosed":true},"source":["code:internal/hub/api/events.go"],"paths":["internal/hub/workers/events.go"],"test":"internal/hub/api/events_test.go::TestEventsSlowConsumerIsReset","via":["test"],"logs":[],"noLog":"The feed emits reset without mutating session data."} -->

#### Scenario: End the event stream during Hub shutdown

- **WHEN** the Hub shuts down while a client has a stream open
- **THEN** the feed emits reset with the shutdown reason and closes

[Source](../../../internal/hub/api/events.go) · [TestEventsHubShutdownEndsStreams](../../../internal/hub/api/events_test.go)

<!-- transition {"id":"hub-session-events.shutdown-feed","from":"hub-session-events.subscription-open","to":"hub-session-events.subscription-closed","actor":"hub","event":"shutdown","outcome":"reset","end":true,"expect":{"lastEvent":"reset","reason":"shutdown","streamClosed":true},"source":["code:internal/hub/api/events.go"],"paths":["internal/hub/workers/events.go"],"test":"internal/hub/api/events_test.go::TestEventsHubShutdownEndsStreams","via":["test"],"logs":[],"noLog":"The stream trailer reports shutdown. No application write is submitted."} -->

### Requirement: Retain a narrower sharing rule until a causal answer settles it

The Hub SHALL record a proposed restrictive visibility change before sending it. A known refusal SHALL leave prior valid visibility. With an unknown result, the restriction SHALL survive restart and an older report until causal evidence permits a current rule.

#### Scenario: Record pending restriction before dispatch

- **WHEN** an operator requests a narrower sharing rule from an approved Worker
- **THEN** the Hub persists one pending restriction before dispatch and excludes affected private history even after a crash and reconnect

[Source](../../../internal/hub/workers/events_share.go) · [TestAPendingRestrictionIsDurableBeforeDispatchAndSurvivesARestart](../../../internal/hub/workers/events_share_residual_test.go)

<!-- transition {"id":"hub-session-events.pending-share","from":"hub-session-events.feed-current","to":"hub-session-events.restriction-pending","actor":"operator","event":"restrict-share","outcome":"recorded","requires":["recorded","store-failed"],"expect":{"pendingRowsBeforeDispatch":1,"historyReadableAfterRestart":false},"source":["code:internal/hub/workers/events_share.go","op:share_set","cli:share_set","hub:share","migration:hub/0018_worker_share_pending","web:POST /w/{worker}/share"],"paths":["internal/hub/workers/route.go"],"test":"internal/hub/workers/events_share_residual_test.go::TestAPendingRestrictionIsDurableBeforeDispatchAndSurvivesARestart","via":["test"],"logs":[],"noLog":"The probe records the pending visibility change before the eventual operation audit."} -->

#### Scenario: Leave current policy in place when pending restriction cannot be written

- **WHEN** the Hub cannot persist the proposed restriction
- **THEN** the pending request fails before being sent and the existing rule remains in effect

[Source](../../../internal/hub/workers/events_share.go) · [TestARestrictionThatCannotBeRecordedIsNotSent](../../../internal/hub/workers/events_share_residual_test.go)

<!-- transition {"id":"hub-session-events.failed-share-save","from":"hub-session-events.feed-current","to":"hub-session-events.feed-current","actor":"operator","event":"restrict-share","outcome":"store-failed","stay":"The operator may retry once storage recovers.","expect":{"successReported":false,"heldRuleChanged":false},"source":["code:internal/hub/workers/events_share.go","op:share_set"],"paths":["internal/hub/workers/route.go"],"test":"internal/hub/workers/events_share_residual_test.go::TestARestrictionThatCannotBeRecordedIsNotSent","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Settle an unknown restriction only with current proof

- **WHEN** a current Worker provides a proof that covers the pending request’s sequence
- **THEN** the Hub adopts the proved rule and clears only the covered pending restrictions

[Source](../../../internal/hub/workers/events_share.go) · [TestOnlyCausalEvidenceSettlesAnUnknownRestriction](../../../internal/hub/workers/events_share_residual_test.go)

<!-- transition {"id":"hub-session-events.causal-proof","from":"hub-session-events.restriction-pending","to":"hub-session-events.feed-current","actor":"worker","event":"share-proof","outcome":"settled","expect":{"causalProofRequired":true},"source":["code:internal/hub/workers/events_share.go","frame:share.probe"],"test":"internal/hub/workers/events_share_residual_test.go::TestOnlyCausalEvidenceSettlesAnUnknownRestriction","via":["test"],"logs":[],"noLog":"The reconciliation probe reads and settles pending visibility. It does not issue another share request."} -->

### Requirement: Render scoped browser feeds with bounded reconciliation

Each browser list stream SHALL retain the query and scope of its own request and update keyed rows. The Hub SHALL reconcile catalog changes even without an immediate event, and a blocked consumer SHALL be cut at its write deadline.

#### Scenario: Retain the filter of each browser stream

- **WHEN** two authorized browsers open the live list with different filters
- **THEN** each stream returns only the rows matching its own request

[Source](../../../internal/hub/web/page_sessions.go) · [TestListLiveStreamsCarryTheFilterOfTheirOwnRequest](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-session-events.web-filter","from":"hub.signed-in","to":"hub-session-events.web-feed","actor":"browser-user","event":"open-live-list","outcome":"filtered","expect":{"filterIsolatedPerStream":true},"source":["code:internal/hub/web/page_sessions.go","web:GET /live/sessions","web:GET /live/workers"],"paths":["internal/hub/web/static/live-list.js"],"test":"internal/hub/web/workbench_test.go::TestListLiveStreamsCarryTheFilterOfTheirOwnRequest","via":["test"],"logs":[],"noLog":"The live view renders rows from authorized read models."} -->

#### Scenario: Reconcile browser list state without an event

- **WHEN** the catalog changes while the browser stream receives no change event
- **THEN** the next reconcile detects and renders the current list

[Source](../../../internal/hub/web/page_sessions.go) · [TestLiveStreamReconcilesCatalogChangesWithoutEvents](../../../internal/hub/web/page_sessions_live_test.go)

<!-- transition {"id":"hub-session-events.web-reconcile","from":"hub-session-events.web-feed","to":"hub-session-events.web-feed","actor":"hub","event":"reconcile-list","outcome":"updated","stay":"Continue reconciling and listening for live changes.","expect":{"catalogChangeRendered":true},"source":["code:internal/hub/web/page_sessions.go","web:GET /live/dashboard"],"paths":["internal/hub/web/sse.go"],"test":"internal/hub/web/page_sessions_live_test.go::TestLiveStreamReconcilesCatalogChangesWithoutEvents","via":["test"],"logs":[],"noLog":"Catalog reconciliation renders the existing read state."} -->

#### Scenario: Cut a blocked HTTP/2 feed at its write deadline

- **WHEN** the browser cannot receive a live fragment through HTTP/2
- **THEN** the write timeout ends the stream so it can reconnect

[Source](../../../internal/hub/web/page_sessions.go) · [TestLiveStreamH2StalledClientIsCutAtTheWriteTimeout](../../../internal/hub/web/page_sessions_h2_test.go)

<!-- transition {"id":"hub-session-events.web-blocked","from":"hub-session-events.web-feed","to":"hub-session-events.subscription-closed","actor":"hub","event":"flush-fragment","outcome":"timed-out","end":true,"expect":{"streamClosed":true},"source":["code:internal/hub/web/page_sessions.go"],"paths":["internal/hub/web/sse.go"],"test":"internal/hub/web/page_sessions_h2_test.go::TestLiveStreamH2StalledClientIsCutAtTheWriteTimeout","via":["test"],"logs":[],"noLog":"The assertion is transport teardown of a read-only HTML feed."} -->
