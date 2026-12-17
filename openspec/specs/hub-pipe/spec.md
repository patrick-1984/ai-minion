# Hub Pipe Conversations Specification

## Purpose

The Hub stores messages and Worker turns for an authorized, current session. It routes delivery, enforces resource limits, and presents conversation history and readiness to allowed callers.

## Requirements

### Requirement: Authorize and settle a message send

The Hub SHALL resolve the current session, applicable message or operate grant and Worker readiness before delivering a message. The Hub issues and retains the message identity and reports an explicit delivery result.

#### Scenario: Store the Hub-issued message before routing

- **WHEN** an authorized caller sends a message to the selected session
- **THEN** the Hub stores the message under its own identifier and routes that identifier through the Worker write operation

[Source](../../../internal/hub/workers/pipe.go) · [TestSendIsStoredAndRoutedAsAWriteOp](../../../internal/hub/workers/pipe_test.go)

<!-- transition {"id":"hub-pipe.send","from":"session.selected","to":"hub-pipe.sent","actor":"member","event":"send","outcome":"routed","entry":true,"requires":["routed","denied","refused","unknown"],"expect":{"durable_message":true,"routed_stored_id":true},"source":["code:internal/hub/workers/pipe.go","hub:pipe","op:pipe_send","web:POST /s/{worker}/{session}/pipe","cli:pipe_send","migration:hub/0010_pipe"],"paths":["internal/hub/api/h_pipe.go","internal/hub/store/pipe.go"],"test":"internal/hub/workers/pipe_test.go::TestSendIsStoredAndRoutedAsAWriteOp","via":["test"],"logs":[],"noLog":"The test inspects broker storage and its Worker dispatch."} -->

#### Scenario: Restrict send to message or operate permission

- **WHEN** a caller has only the session read action
- **THEN** the send is forbidden before the Worker receives it

[Source](../../../internal/hub/api/h_pipe.go) · [TestPipeSendIsAuthorisedBeforeTheService](../../../internal/hub/api/h_pipe_test.go)

<!-- transition {"id":"hub-pipe.send-denied","from":"session.selected","to":"hub-pipe.send-denied","actor":"member","event":"send","outcome":"denied","end":true,"expect":{"error":"forbidden","service_called":false},"source":["code:internal/hub/api/h_pipe.go"],"paths":["internal/hub/workers/pipe_grant.go"],"test":"internal/hub/api/h_pipe_test.go::TestPipeSendIsAuthorisedBeforeTheService","via":["test"],"logs":[],"noLog":"The test verifies denial ahead of the broker call."} -->

#### Scenario: Retract and refund a definitively refused send

- **WHEN** the Worker definitively refuses delivery and the Hub removes the undelivered message
- **THEN** the refusal is returned and a failed send does not consume the hourly allowance

[Source](../../../internal/hub/workers/pipe.go) · [TestRefusedSendsDoNotConsumeTheHourlyQuota](../../../internal/hub/workers/pipe_quota_test.go)

<!-- transition {"id":"hub-pipe.send-refused","from":"session.selected","to":"hub-pipe.send-refused","actor":"member","event":"send","outcome":"refused","end":true,"expect":{"message_removed":true,"hourly_charge_retained":false},"source":["code:internal/hub/workers/pipe.go"],"paths":["internal/hub/workers/pipe_quota.go"],"test":"internal/hub/workers/pipe_quota_test.go::TestRefusedSendsDoNotConsumeTheHourlyQuota","via":["test"],"logs":[],"noLog":"The quota probe checks the next admitted message after the refusal."} -->

#### Scenario: Show an unknown result after delivery is uncertain

- **WHEN** a browser message send loses a definitive Worker answer
- **THEN** the page presents delivery as unknown and does not label the message delivered

[Source](../../../internal/hub/web/page_pipe.go) · [TestWebConversationUnknownOutcomeIsNeverShownAsDelivered](../../../internal/hub/server/mod_pipe_web_test.go)

<!-- transition {"id":"hub-pipe.send-unknown","from":"session.selected","to":"hub-pipe.unknown","actor":"member","event":"send","outcome":"unknown","expect":{"outcome":"unknown","shown_delivered":false},"source":["code:internal/hub/web/page_pipe.go"],"paths":["internal/hub/workers/pipe.go"],"test":"internal/hub/server/mod_pipe_web_test.go::TestWebConversationUnknownOutcomeIsNeverShownAsDelivered","via":["test"],"logs":[],"noLog":"The browser response and bounded history show the unknown state."} -->

#### Scenario: Reuse the recorded response for the same request

- **WHEN** a caller retries the same request identity after the Worker replay cache has expired and the Hub has a recorded result
- **THEN** the Hub returns that result without another Worker dispatch or stored message

[Source](../../../internal/hub/workers/pipe.go) · [TestRetryAfterTheWorkerCacheExpiredIsReplayedNotRouted](../../../internal/hub/workers/pipe_lifecycle_test.go)

<!-- transition {"id":"hub-pipe.retry-known","from":"hub-pipe.sent","to":"hub-pipe.sent","actor":"member","event":"retry","outcome":"replayed","stay":"The caller may read or wait for the linked turn.","expect":{"same_message":true,"additional_dispatches":0},"source":["code:internal/hub/workers/pipe.go"],"paths":["internal/hub/store/pipe.go"],"test":"internal/hub/workers/pipe_lifecycle_test.go::TestRetryAfterTheWorkerCacheExpiredIsReplayedNotRouted","via":["test"],"logs":[],"noLog":"The test measures dispatch and recorded result."} -->

#### Scenario: Reconcile an unrecorded response inside the replay window

- **WHEN** a message has no recorded outcome and the caller retries inside the Worker replay window
- **THEN** the Hub can route the same message identifier again. After the window, the Hub leaves the outcome unknown and skips a new dispatch

[Source](../../../internal/hub/workers/pipe.go) · [TestSendWithoutARecordedOutcomeIsRoutedAgainOnlyInsideTheWorkerWindow](../../../internal/hub/workers/pipe_lifecycle_test.go)

<!-- transition {"id":"hub-pipe.retry-unknown-window","from":"hub-pipe.unknown","to":"hub-pipe.unknown","actor":"member","event":"retry","outcome":"window-checked","stay":"The caller keeps the uncertain outcome and may consult history.","expect":{"same_message_inside_window":true,"dispatched_after_window":false},"source":["code:internal/hub/workers/pipe.go"],"paths":["internal/hub/store/pipe.go"],"test":"internal/hub/workers/pipe_lifecycle_test.go::TestSendWithoutARecordedOutcomeIsRoutedAgainOnlyInsideTheWorkerWindow","via":["test"],"logs":[],"noLog":"The test uses the clock and counts the Worker dispatches."} -->

#### Scenario: Keep the charge if retraction failed

- **WHEN** a refused dispatch cannot safely retract the recorded message
- **THEN** the Hub does not refund the charge and does not route another copy for a retry of the same request

[Source](../../../internal/hub/workers/pipe.go) · [TestRefusedSendWithFailedDeleteIsNotRefundedNorRerouted](../../../internal/hub/workers/pipe_quota_test.go)

<!-- transition {"id":"hub-pipe.retry-refund-fails","from":"hub-pipe.unknown","to":"hub-pipe.retry-held","actor":"hub","event":"reconcile","outcome":"retained","end":true,"expect":{"charge_retained":true,"new_dispatch":false},"source":["code:internal/hub/workers/pipe.go"],"paths":["internal/hub/workers/pipe_quota.go"],"test":"internal/hub/workers/pipe_quota_test.go::TestRefusedSendWithFailedDeleteIsNotRefundedNorRerouted","via":["test"],"logs":[],"noLog":"The fixture checks the charge and route counts after failed deletion."} -->

### Requirement: Accept only correlated Worker turns

The Hub SHALL associate an accepted turn with the authenticated Worker, session and outstanding delivery. Duplicate acknowledgments SHALL be idempotent. Incoming frames and retained data are subject to configured limits.

#### Scenario: Record the one correlated reply

- **WHEN** the authenticated target Worker replies to the outstanding delivery for its session
- **THEN** the Hub stores the turn once. A repeated turn receives the stored acknowledgment

[Source](../../../internal/hub/workers/pipe.go) · [TestAReplyAnswersItsDeliveryOnce](../../../internal/hub/workers/pipe_quota_test.go)

<!-- transition {"id":"hub-pipe.turn","from":"hub-pipe.sent","to":"hub-pipe.turn-stored","actor":"worker","event":"reply","outcome":"stored","requires":["stored","uncorrelated","busy"],"expect":{"stored_replies":1,"duplicate_ack":"stored"},"source":["code:internal/hub/workers/pipe.go","frame:turn","migration:hub/0016_pipe_turn_quota"],"paths":["internal/hub/store/pipe_turns.go"],"test":"internal/hub/workers/pipe_quota_test.go::TestAReplyAnswersItsDeliveryOnce","via":["test"],"logs":[],"noLog":"The test reads both the ACK and the committed turn."} -->

#### Scenario: Reject a reply to another Worker delivery

- **WHEN** the incoming turn names another Worker delivery
- **THEN** the Hub refuses it and the named Worker capacity remains unchanged

[Source](../../../internal/hub/workers/pipe.go) · [TestATurnCannotAnswerAnotherWorkersDeliveryOrSpendItsCapacity](../../../internal/hub/workers/pipe_quota_test.go)

<!-- transition {"id":"hub-pipe.turn-unbound","from":"hub-pipe.sent","to":"hub-pipe.sent","actor":"worker","event":"reply","outcome":"uncorrelated","stay":"The matching Worker can still reply to the outstanding delivery.","expect":{"stored":false,"foreign_capacity_spent":false},"source":["code:internal/hub/workers/pipe.go"],"paths":["internal/hub/store/pipe_turns.go"],"test":"internal/hub/workers/pipe_quota_test.go::TestATurnCannotAnswerAnotherWorkersDeliveryOrSpendItsCapacity","via":["test"],"logs":[],"noLog":"The test checks refusal, empty storage and untouched capacity."} -->

#### Scenario: Bound the rate and allow a later compliant reply

- **WHEN** an authenticated Worker reaches the inbound turn rate before a new turn is stored
- **THEN** the Hub returns busy with a retry interval and stores no new turn in that attempt. The Worker can retry after the interval

[Source](../../../internal/hub/workers/pipe.go) · [TestTurnRateIsBusyNotStoredAndRecovers](../../../internal/hub/workers/pipe_quota_test.go)

<!-- transition {"id":"hub-pipe.turn-busy","from":"hub-pipe.sent","to":"hub-pipe.sent","actor":"worker","event":"reply","outcome":"busy","stay":"Wait the requested interval before another reply.","expect":{"ack":"busy","retry_after":true,"stored_while_busy":false},"source":["code:internal/hub/workers/pipe.go"],"paths":["internal/hub/workers/pipe_quota.go"],"test":"internal/hub/workers/pipe_quota_test.go::TestTurnRateIsBusyNotStoredAndRecovers","via":["test"],"logs":[],"noLog":"The fixture advances its clock and checks receipt states."} -->

#### Scenario: Acknowledge an already stored turn during pressure

- **WHEN** a Worker resends a turn already stored while it is over quota
- **THEN** the existing turn is acknowledged as stored without adding a second copy

[Source](../../../internal/hub/workers/pipe.go) · [TestARepeatedTurnIsAckedWhileTheWorkerIsOverItsQuotas](../../../internal/hub/workers/pipe_quota_test.go)

<!-- transition {"id":"hub-pipe.turn-busy-replay","from":"hub-pipe.turn-stored","to":"hub-pipe.turn-stored","actor":"worker","event":"reply","outcome":"duplicate","stay":"The caller may read the committed turn.","expect":{"ack":"stored","new_rows":0},"source":["code:internal/hub/workers/pipe.go"],"paths":["internal/hub/store/pipe_turns.go"],"test":"internal/hub/workers/pipe_quota_test.go::TestARepeatedTurnIsAckedWhileTheWorkerIsOverItsQuotas","via":["test"],"logs":[],"noLog":"The assertions inspect the acknowledgment and retained row count."} -->

#### Scenario: Recover turn storage capacity after retention

- **WHEN** the Hub prunes expired turn records and checkpoints a database under pressure
- **THEN** retired rows free capacity and a current valid turn can be accepted again

[Source](../../../internal/hub/workers/pipe.go) · [TestPressureRecoversAfterRetentionAndCheckpoint](../../../internal/hub/workers/pipe_quota_test.go)

<!-- transition {"id":"hub-pipe.prune","from":"hub-pipe.turn-stored","to":"hub-pipe.pruned","actor":"hub","event":"prune","outcome":"recovered","end":true,"expect":{"expired_removed":true,"new_turn_accepted":true},"source":["code:internal/hub/workers/pipe.go"],"paths":["internal/hub/workers/pipe_quota.go","internal/hub/store/pipe_turns.go"],"test":"internal/hub/workers/pipe_quota_test.go::TestPressureRecoversAfterRetentionAndCheckpoint","via":["test"],"logs":[],"noLog":"The probe observes retention, checkpointing and the next ACK."} -->

### Requirement: Page and stream only currently visible history

The Hub SHALL page conversation entries by durable commit position within the resolved session. It SHALL apply current sharing and trust at read and delivery time to history, wait streams and queued change notices.

#### Scenario: Page every eligible entry once in commit order

- **WHEN** a caller pages a mixed session history using the cursor returned by the prior page
- **THEN** each committed message or turn appears once even when events share a timestamp

[Source](../../../internal/hub/workers/pipe.go) · [TestPagingAMixedHistoryOneEntryAtATimeSeesEveryEntryOnce](../../../internal/hub/workers/pipe_paging_test.go)

<!-- transition {"id":"hub-pipe.history","from":"session.selected","to":"hub-pipe.paged","actor":"member","event":"history","outcome":"page","end":true,"requires":["page","cursor-absent","unshared"],"expect":{"ordered_by_commit":true,"duplicate_entries":0,"skipped_entries":0},"source":["code:internal/hub/workers/pipe.go","op:pipe_read","web:GET /s/{worker}/{session}/pipe/turns","migration:hub/0015_pipe_commit_pos"],"paths":["internal/hub/store/pipe.go","internal/hub/web/page_pipe.go"],"test":"internal/hub/workers/pipe_paging_test.go::TestPagingAMixedHistoryOneEntryAtATimeSeesEveryEntryOnce","via":["test"],"logs":[],"noLog":"A history read measures the returned cursor and ordered page."} -->

#### Scenario: Treat an unknown or foreign cursor as absent

- **WHEN** a read uses an unknown cursor or one that belongs to a different session
- **THEN** the Hub returns not found for that cursor and exposes no other session history

[Source](../../../internal/hub/workers/pipe.go) · [TestACursorOfAnotherPeerOrAnUnknownEntryIsNotFound](../../../internal/hub/workers/pipe_paging_test.go)

<!-- transition {"id":"hub-pipe.cursor-foreign","from":"session.selected","to":"hub-pipe.history-absent","actor":"member","event":"history","outcome":"cursor-absent","end":true,"expect":{"error":"not_found","foreign_history_returned":false},"source":["code:internal/hub/workers/pipe.go"],"paths":["internal/hub/store/pipe.go"],"test":"internal/hub/workers/pipe_paging_test.go::TestACursorOfAnotherPeerOrAnUnknownEntryIsNotFound","via":["test"],"logs":[],"noLog":"The probe verifies the read response for both cursor types."} -->

#### Scenario: Withhold history after the Worker unshares the session

- **WHEN** the caller tries to read history for a session whose current share no longer grants that visibility
- **THEN** the Hub refuses to serve the session history

[Source](../../../internal/hub/workers/pipe.go) · [TestPipeHistoryOfAnUnsharedSessionIsNotServed](../../../internal/hub/workers/pipe_share_test.go)

<!-- transition {"id":"hub-pipe.history-unshared","from":"session.selected","to":"hub-pipe.history-absent","actor":"member","event":"history","outcome":"unshared","expect":{"history_served":false},"source":["code:internal/hub/workers/pipe.go"],"paths":["internal/hub/workers/events_share.go"],"test":"internal/hub/workers/pipe_share_test.go::TestPipeHistoryOfAnUnsharedSessionIsNotServed","via":["test"],"logs":[],"noLog":"No historical rows are returned by the refused read."} -->

#### Scenario: Open an authorized wait from the latest position

- **WHEN** a caller opens an authorized wait and a new turn is committed for the selected session
- **THEN** the wait emits the next visible turn. A wait with no matching turn can expire without a fabricated result

[Source](../../../internal/hub/workers/pipe.go) · [TestWaitDeliversTheNextTurnAndTimesOutWithoutOne](../../../internal/hub/workers/pipe_test.go)

<!-- transition {"id":"hub-pipe.wait","from":"session.selected","to":"hub-pipe.waiting","actor":"member","event":"wait","outcome":"opened","expect":{"new_visible_turn_delivered":true,"empty_wait_result":false},"source":["code:internal/hub/workers/pipe.go","op:pipe_wait","cli:pipe_wait"],"paths":["internal/hub/api/h_pipe.go"],"test":"internal/hub/workers/pipe_test.go::TestWaitDeliversTheNextTurnAndTimesOutWithoutOne","via":["test"],"logs":[],"noLog":"The test asserts emitted frames and the timeout outcome."} -->

#### Scenario: Stop a live wait after its final grant is revoked

- **WHEN** the owner loses the last grant while a batch of turns is being emitted
- **THEN** the wait stops emitting any remaining turns that are no longer authorized

[Source](../../../internal/hub/workers/pipe.go) · [TestWaitStopsEmittingWhenTheOwnersLastGrantIsRevokedMidBatch](../../../internal/hub/workers/pipe_share_test.go)

<!-- transition {"id":"hub-pipe.wait-revoked","from":"hub-pipe.waiting","to":"hub-pipe.wait-closed","actor":"hub","event":"recheck","outcome":"revoked","end":true,"expect":{"after_revocation_emissions":0},"source":["code:internal/hub/workers/pipe.go"],"paths":["internal/hub/workers/pipe_grant.go"],"test":"internal/hub/workers/pipe_share_test.go::TestWaitStopsEmittingWhenTheOwnersLastGrantIsRevokedMidBatch","via":["test"],"logs":[],"noLog":"The fixture checks which turn frames were delivered before and after the change."} -->

#### Scenario: Recheck permission for a queued browser change notice

- **WHEN** a change notice queues while the session is visible and the Worker then removes local sharing
- **THEN** the browser event stream drops the queued notice for the now hidden session

[Source](../../../internal/hub/api/events.go) · [TestEventsPipeChangedQueuedBeforeAConnectedLocalUnshareIsDropped](../../../internal/hub/api/events_pipe_current_test.go)

<!-- transition {"id":"hub-pipe.queued-notice","from":"hub-pipe.turn-stored","to":"hub-pipe.notice-withheld","actor":"hub","event":"notify","outcome":"unshared","end":true,"expect":{"notice_emitted":false},"source":["code:internal/hub/api/events.go"],"paths":["internal/hub/workers/events_share.go"],"test":"internal/hub/api/events_pipe_current_test.go::TestEventsPipeChangedQueuedBeforeAConnectedLocalUnshareIsDropped","via":["test"],"logs":[],"noLog":"The SSE test verifies that the notice never appears on that stream."} -->
