# Worker Usage Meter Readback Specification

## Purpose

An eligible Worker accepts scoped meter documents over its current authenticated Hub link. It publishes only validated, revisioned data to the local presence location and removes it when entitlement ends.

## Requirements

### Requirement: Validate the recipient binding and publish as an atomic change

The Worker SHALL validate the document shape, live Hub link, Hub identity, Worker ID, owner and enrollment generation before acknowledging publication. Readback SHALL be reachable only through its dedicated authenticated frame.

#### Scenario: Publish the scoped document and acknowledge its revision

- **WHEN** the current approved link sends a valid new document for the enrolled Worker and owner
- **THEN** the Worker publishes the document bytes unchanged and acknowledges the same revision

[Source](../../../internal/worker/agent/readback.go) · [TestReadbackPublishesVerbatimAndAcknowledgesTheRevision](../../../internal/worker/agent/readback_test.go)

<!-- transition {"id":"worker-usage-readback.publish","from":"worker.connected","to":"worker-usage-readback.meters-active","actor":"hub","event":"apply-readback","outcome":"published","entry":true,"requires":["published","binding-refused","publisher-unavailable"],"expect":{"published_bytes_match":true,"ack_revision_matches":true},"source":["code:internal/worker/agent/readback.go"],"paths":["internal/worker/presence/publisher.go","internal/worker/presence/usage.go"],"test":"internal/worker/agent/readback_test.go::TestReadbackPublishesVerbatimAndAcknowledgesTheRevision","via":["test"],"logs":[],"noLog":"The test reads the published file and acknowledgment."} -->

#### Scenario: Refuse mismatched Hub, Worker or owner scope

- **WHEN** the incoming meter document is for another Hub key, Worker or owner
- **THEN** the Worker refuses the frame and publishes no document from it

[Source](../../../internal/worker/agent/readback.go) · [TestReadbackRefusesEveryMismatchedBindingAndPublishesNothing](../../../internal/worker/agent/readback_test.go)

<!-- transition {"id":"worker-usage-readback.wrong-binding","from":"worker.connected","to":"worker-usage-readback.meters-refused","actor":"hub","event":"apply-readback","outcome":"binding-refused","end":true,"expect":{"published":false,"refusal":"fenced"},"source":["code:internal/worker/agent/readback.go"],"test":"internal/worker/agent/readback_test.go::TestReadbackRefusesEveryMismatchedBindingAndPublishesNothing","via":["test"],"logs":[],"noLog":"The fixture probes the mismatched fields and reads back the publish location."} -->

#### Scenario: Report temporary unavailability before a publisher attaches

- **WHEN** a readback frame arrives before local presence can publish its document
- **THEN** the early frame receives busy, while a permanently unavailable publisher returns unsupported

[Source](../../../internal/worker/agent/readback.go) · [TestReadbackReadinessBeforeAndWithoutAPublisher](../../../internal/worker/agent/readback_test.go)

<!-- transition {"id":"worker-usage-readback.not-ready","from":"worker.connected","to":"worker-usage-readback.meters-refused","actor":"hub","event":"apply-readback","outcome":"publisher-unavailable","expect":{"starting_error":"busy","unsupported_error":"unsupported_op"},"source":["code:internal/worker/agent/readback.go"],"paths":["internal/worker/agent/mod_presence.go"],"test":"internal/worker/agent/readback_test.go::TestReadbackReadinessBeforeAndWithoutAPublisher","via":["test"],"logs":[],"noLog":"The test checks both timing and unsupported outcomes."} -->

#### Scenario: Keep readback outside ordinary operations

- **WHEN** a caller tries to invoke readback as an ordinary catalog operation instead of an authenticated frame
- **THEN** the local executor refuses it and the usage document remains unchanged

[Source](../../../internal/worker/agent/readback.go) · [TestReadbackIsNotAnOpAndTheExecutorRefusesIt](../../../internal/worker/agent/readback_test.go)

<!-- transition {"id":"worker-usage-readback.dedicated-frame","from":"worker.connected","to":"worker-usage-readback.meters-refused","actor":"hub","event":"call-readback-as-op","outcome":"unsupported","expect":{"ordinary_op_accepted":false},"source":["code:internal/worker/agent/readback.go","feature:usage_readback_v1","frame:readback.apply"],"paths":["internal/worker/agent/mod_localapi.go"],"test":"internal/worker/agent/readback_test.go::TestReadbackIsNotAnOpAndTheExecutorRefusesIt","via":["test"],"logs":[],"noLog":"The test checks the ordinary executor result."} -->

#### Scenario: Check the enrollment again immediately before publication

- **WHEN** the current link or enrollment ends while a document waits for permission to commit
- **THEN** the Worker publishes and records nothing for that expired authorization

[Source](../../../internal/worker/agent/readback.go) · [TestReadbackFenceEndingDuringTheWaitPublishesNothingAndRecordsNothing](../../../internal/worker/agent/readback_gateb_test.go)

<!-- transition {"id":"worker-usage-readback.link-fence","from":"worker.connected","to":"worker-usage-readback.meters-refused","actor":"worker","event":"commit-readback","outcome":"fenced","expect":{"document_published":false,"revision_recorded":false},"source":["code:internal/worker/agent/readback.go"],"paths":["internal/worker/presence/publisher.go"],"test":"internal/worker/agent/readback_gateb_test.go::TestReadbackFenceEndingDuringTheWaitPublishesNothingAndRecordsNothing","via":["test"],"logs":[],"noLog":"The fixture closes the fence before inspecting local state."} -->

### Requirement: Maintain revisions and withdraw local meter data

The Worker SHALL acknowledge exact repeats safely, refuse stale or reordered content, and clear the local document when its binding or entitlement is withdrawn. Cleanup retries must leave a newer valid snapshot intact.

#### Scenario: Repeat the ACK only for the same revision and bytes

- **WHEN** the Hub repeats the exact published revision after an acknowledgment was lost
- **THEN** the Worker returns that revision again. Different bytes at the same or earlier revision are refused

[Source](../../../internal/worker/agent/readback.go) · [TestReadbackRejectsStaleAndReorderedRevisionsAndRepeatsALostAck](../../../internal/worker/agent/readback_test.go)

<!-- transition {"id":"worker-usage-readback.replay","from":"worker-usage-readback.meters-active","to":"worker-usage-readback.meters-active","actor":"hub","event":"retry-readback","outcome":"exact-replay","stay":"The currently published revision remains visible.","expect":{"exact_repeat_acknowledged":true,"different_same_revision_accepted":false},"source":["code:internal/worker/agent/readback.go"],"test":"internal/worker/agent/readback_test.go::TestReadbackRejectsStaleAndReorderedRevisionsAndRepeatsALostAck","via":["test"],"logs":[],"noLog":"The test checks ACKs and published bytes across retries."} -->

#### Scenario: Keep the document over same-binding reconnect

- **WHEN** the Worker reconnects to the same Hub and owner scope
- **THEN** the current document remains available and the new connection can restart its revision sequence

[Source](../../../internal/worker/agent/readback.go) · [TestReadbackSameBindingReconnectKeepsTheDocumentAndRestartsRevisions](../../../internal/worker/agent/readback_test.go)

<!-- transition {"id":"worker-usage-readback.same-binding","from":"worker-usage-readback.meters-active","to":"worker-usage-readback.meters-active","actor":"worker","event":"reconnect","outcome":"same-binding","stay":"The same binding may refresh the document through the new link.","expect":{"current_document_kept":true,"new_link_revisions":true},"source":["code:internal/worker/agent/readback.go"],"paths":["internal/worker/agent/mod_presence.go"],"test":"internal/worker/agent/readback_test.go::TestReadbackSameBindingReconnectKeepsTheDocumentAndRestartsRevisions","via":["test"],"logs":[],"noLog":"The fixture reconnects and reads the accepted revisions."} -->

#### Scenario: Remove the document on an authenticated withdrawal

- **WHEN** the current entitled link sends a clear for the document
- **THEN** the local meter document disappears and the Worker acknowledges the clear revision

[Source](../../../internal/worker/agent/readback.go) · [TestReadbackClearFrame](../../../internal/worker/agent/readback_gateb_test.go)

<!-- transition {"id":"worker-usage-readback.clear","from":"worker-usage-readback.meters-active","to":"worker-usage-readback.meters-cleared","actor":"hub","event":"withdraw","outcome":"cleared","end":true,"expect":{"document_removed":true,"ack_revision_matches":true},"source":["code:internal/worker/agent/readback.go"],"paths":["internal/worker/presence/publisher.go"],"test":"internal/worker/agent/readback_gateb_test.go::TestReadbackClearFrame","via":["test"],"logs":[],"noLog":"The test reads the disappearance of the file and the ACK."} -->

#### Scenario: Remove the previous owner document before accepting new scope

- **WHEN** the next persisted welcome belongs to another owner
- **THEN** the previous meter file for that Worker is cleared before a document for the new owner can become visible

[Source](../../../internal/worker/agent/readback.go) · [TestReadbackWelcomeOfAnotherOwnerClearsBeforeConsent](../../../internal/worker/agent/readback_gateb_test.go)

<!-- transition {"id":"worker-usage-readback.owner-change","from":"worker-usage-readback.meters-active","to":"worker-usage-readback.meters-cleared","actor":"worker","event":"owner-change","outcome":"cleared","expect":{"prior_owner_document_visible":false},"source":["code:internal/worker/agent/readback.go"],"paths":["internal/worker/agent/enrollment_epoch.go"],"test":"internal/worker/agent/readback_gateb_test.go::TestReadbackWelcomeOfAnotherOwnerClearsBeforeConsent","via":["test"],"logs":[],"noLog":"The fixture reads the local file across the ownership transition."} -->

#### Scenario: Remove a document if the fence ends during publication

- **WHEN** the active enrollment or connection ends while the Worker is writing the readback snapshot
- **THEN** the Worker removes the just-written document and refuses the update

[Source](../../../internal/worker/agent/readback.go) · [TestReadbackFenceEndingDuringTheWriteRemovesTheDocument](../../../internal/worker/agent/readback_gateb_test.go)

<!-- transition {"id":"worker-usage-readback.write-race","from":"worker-usage-readback.meters-active","to":"worker-usage-readback.meters-cleared","actor":"worker","event":"commit-readback","outcome":"fenced","expect":{"snapshot_retained":false,"apply_acknowledged":false},"source":["code:internal/worker/agent/readback.go"],"paths":["internal/worker/presence/publisher.go"],"test":"internal/worker/agent/readback_gateb_test.go::TestReadbackFenceEndingDuringTheWriteRemovesTheDocument","via":["test"],"logs":[],"noLog":"The test invalidates the fence during the write and inspects the local result."} -->

#### Scenario: Retry delayed deletion without touching a replacement

- **WHEN** an open reader blocks deletion of an old meter file while a newer publication can appear
- **THEN** the pending removal may be retried and does not delete a newer snapshot

[Source](../../../internal/worker/presence/publisher.go) · [TestPendingRemovalNeverDeletesANewerSnapshot](../../../internal/worker/presence/gate_unix_test.go)

<!-- transition {"id":"worker-usage-readback.blocked-removal","from":"worker-usage-readback.meters-active","to":"worker-usage-readback.meters-active","actor":"worker","event":"clean-pending","outcome":"newer-kept","stay":"The new valid publication remains eligible for normal refresh.","expect":{"newer_snapshot_deleted":false},"source":["code:internal/worker/presence/publisher.go"],"paths":["internal/worker/presence/fs_windows.go"],"test":"internal/worker/presence/gate_unix_test.go::TestPendingRemovalNeverDeletesANewerSnapshot","via":["test"],"logs":[],"noLog":"The test simulates a blocked unlink and checks the replacement."} -->
