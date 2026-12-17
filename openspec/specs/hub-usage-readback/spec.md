# Hub Usage Sharing and Readback Specification

## Purpose

Owners select aggregate meters for their own Workers or, when authorized, for a Hub-wide audience. The Hub computes those aggregates from current publication permissions and delivers leased snapshots to eligible recipients.

## Requirements

### Requirement: Authorize the audience and source of an aggregate

The Hub SHALL keep ordinary buckets private by default, enforce the chosen publication scope and compute a shared meter from currently publishable sources. Viewer access to a shared aggregate does not grant access to its source rows.

#### Scenario: Nominate a bucket into the permitted slot

- **WHEN** an eligible owner nominates their bucket for their personal meters, or an authorized administrator selects a domain nomination
- **THEN** the relevant slot references the intended bucket. A member attempting a domain nomination is refused

[Source](../../../internal/hub/server/mod_usage.go) · [TestUsageNominationAuthority](../../../internal/hub/server/usage_nomination_http_test.go)

<!-- transition {"id":"hub-usage-readback.nominate","from":"hub.signed-in","to":"hub-usage-readback.nominated","actor":"member","event":"nominate","outcome":"scope-checked","entry":true,"expect":{"personal_nomination_supported":true,"domain_requires_admin":true},"source":["code:internal/hub/server/mod_usage.go","op:usage_nomination_set","op:usage_nomination_list","cli:usage_nomination_list","cli:usage_nomination_set","migration:hub/0030_usage_nominations"],"paths":["internal/hub/store/usage_nominations.go","internal/hub/web/page_usage_readback.go"],"test":"internal/hub/server/usage_nomination_http_test.go::TestUsageNominationAuthority","via":["test"],"logs":[],"noLog":"The HTTP test checks the status and nomination list."} -->

#### Scenario: Replace a domain slot with current authority

- **WHEN** a second current administrator replaces the domain nomination for the same kind
- **THEN** the domain slot contains the new nominated bucket. Clearing from the old bucket cannot remove the replacement

[Source](../../../internal/hub/store/usage_nominations.go) · [TestUsageNominationWithdrawalOfAReplacedBucketIsRefused](../../../internal/hub/server/usage_readback_r2_test.go)

<!-- transition {"id":"hub-usage-readback.domain-replace","from":"hub-usage-readback.nominated","to":"hub-usage-readback.nominated","actor":"administrator","event":"replace-nomination","outcome":"replaced","stay":"The replacement slot can be previewed, delivered or cleared by current authority.","expect":{"stale_clear_rejected":true,"new_bucket_retained":true},"source":["code:internal/hub/store/usage_nominations.go"],"paths":["internal/hub/server/usage_readback.go"],"test":"internal/hub/server/usage_readback_r2_test.go::TestUsageNominationWithdrawalOfAReplacedBucketIsRefused","via":["test"],"logs":[],"noLog":"The probe reads the replacement slot after the stale clear attempt."} -->

#### Scenario: Record source-owner republication consent and actor

- **WHEN** the source owner changes republication consent with an eligible API key or as their own browser identity
- **THEN** the consent stores the chosen value and the audit row identifies the actual key or owner that changed it

[Source](../../../internal/hub/store/usage_nominations.go) · [TestReadbackAuditNamesTheKey](../../../internal/hub/store/usage_readback_gate_test.go)

<!-- transition {"id":"hub-usage-readback.publication-consent","from":"hub-usage-readback.nominated","to":"hub-usage-readback.nominated","actor":"member","event":"set-publication","outcome":"recorded","stay":"The owner can later change consent and affected aggregates are recomputed.","expect":{"key_actor_attributed":true,"owner_actor_attributed":true},"source":["code:internal/hub/store/usage_nominations.go","op:usage_publication_set","cli:usage_publication_set"],"paths":["internal/hub/server/mod_usage.go"],"test":"internal/hub/store/usage_readback_gate_test.go::TestReadbackAuditNamesTheKey","via":["test"],"logs":["usage.publication.set@audit"]} -->

#### Scenario: Expose shared slots without identifying private sources

- **WHEN** a bucket owner changes a private bucket to Hub visibility and another entitled user lists shared buckets
- **THEN** the viewer sees the authorized aggregate slot and its label, with private owner identifiers and bucket IDs omitted. Private bucket lists remain owner-scoped

[Source](../../../internal/hub/server/usage_shared.go) · [TestUsageSharedBuckets](../../../internal/hub/server/usage_shared_http_test.go)

<!-- transition {"id":"hub-usage-readback.shared-list","from":"hub.signed-in","to":"hub-usage-readback.shared-view","actor":"member","event":"list-shared","outcome":"visible","entry":true,"end":true,"expect":{"default_private":true,"shared_label_visible":true,"owner_id_disclosed":false,"bucket_id_disclosed":false},"source":["code:internal/hub/server/usage_shared.go","op:usage_shared_list","cli:usage_shared_list","migration:hub/0052_usage_bucket_visibility"],"paths":["internal/hub/store/usage_shared.go","internal/hub/store/usage_buckets.go","internal/hub/web/page_usage.go"],"test":"internal/hub/server/usage_shared_http_test.go::TestUsageSharedBuckets","via":["test"],"logs":[],"noLog":"The response is inspected for aggregate fields and omitted identifiers."} -->

#### Scenario: Recompute shared values after source permission changes

- **WHEN** a shared slot draws on data from a Worker visible to its publisher and the source owner changes republication consent
- **THEN** the next aggregate includes only the contributions that remain publishable under the publisher’s current access and source-owner consent

[Source](../../../internal/hub/server/usage_shared.go) · [TestUsageSharedBucketAggregateFollowsPublisherAndConsent](../../../internal/hub/server/usage_shared_http_test.go)

<!-- transition {"id":"hub-usage-readback.shared-scope","from":"hub-usage-readback.nominated","to":"hub-usage-readback.nominated","actor":"hub","event":"aggregate","outcome":"scope-rechecked","stay":"Each read reevaluates whether the slot has eligible data.","expect":{"publisher_scope_used":true,"consent_required":true},"source":["code:internal/hub/server/usage_shared.go"],"paths":["internal/hub/store/usage_shared.go","internal/hub/store/usage_nominations.go"],"test":"internal/hub/server/usage_shared_http_test.go::TestUsageSharedBucketAggregateFollowsPublisherAndConsent","via":["test"],"logs":[],"noLog":"The HTTP test compares aggregate results before and after consent changes."} -->

#### Scenario: Stop serving a cached meter at its expiry

- **WHEN** a meter preview uses a cached document and one meter reaches expiry
- **THEN** the preview is refreshed or expires the meter so stale data does not remain present as current

[Source](../../../internal/hub/server/usage_readback.go) · [TestUsageReadbackCacheStopsAtMeterExpiry](../../../internal/hub/server/usage_readback_http_test.go)

<!-- transition {"id":"hub-usage-readback.preview-expiry","from":"hub-usage-readback.nominated","to":"hub-usage-readback.preview","actor":"member","event":"preview","outcome":"current","end":true,"expect":{"expired_meter_current":false},"source":["code:internal/hub/server/usage_readback.go","op:usage_readback","cli:usage_readback"],"paths":["internal/hub/web/page_usage_readback.go"],"test":"internal/hub/server/usage_readback_http_test.go::TestUsageReadbackCacheStopsAtMeterExpiry","via":["test"],"logs":[],"noLog":"The test advances the clock and inspects the preview document."} -->

#### Scenario: Discard a document computed across a consent change

- **WHEN** source publication consent changes while the Hub builds a document
- **THEN** the old calculation is not sent as the current aggregate

[Source](../../../internal/hub/server/usage_readback.go) · [TestUsageReadbackDiscardsADocumentBuiltAcrossAConsentChange](../../../internal/hub/server/usage_readback_r2_test.go)

<!-- transition {"id":"hub-usage-readback.build-consent-race","from":"hub-usage-readback.nominated","to":"hub-usage-readback.nominated","actor":"hub","event":"preview","outcome":"rebuild","stay":"Build again against the current consent generation.","expect":{"obsolete_document_accepted":false},"source":["code:internal/hub/server/usage_readback.go"],"paths":["internal/hub/store/usage_read.go"],"test":"internal/hub/server/usage_readback_r2_test.go::TestUsageReadbackDiscardsADocumentBuiltAcrossAConsentChange","via":["test"],"logs":[],"noLog":"The race fixture checks the resulting aggregate."} -->

### Requirement: Deliver leased and revisioned readback to eligible Workers

The Hub SHALL bind a readback snapshot to the Hub identity, recipient Worker and current owner. It SHALL reconcile eligibility and keep lost-ack retries safe, clear a recipient’s prior document when appropriate and fence a replaced owner connection.

#### Scenario: Send the scoped document when a Worker becomes eligible

- **WHEN** a Worker with the required capability and current reporting entitlement connects
- **THEN** the Hub sends the document with the matching owner, Worker and Hub binding. An invalidation with unchanged content does not immediately resend it

[Source](../../../internal/hub/server/usage_readback_delivery.go) · [TestDeliverySendsOnAdmissionThenStaysQuietUntilTheContentChanges](../../../internal/hub/server/usage_readback_delivery_test.go)

<!-- transition {"id":"hub-usage-readback.deliver","from":"hub.online","to":"hub-usage-readback.document-active","actor":"hub","event":"deliver","outcome":"applied","entry":true,"requires":["applied","not-eligible"],"expect":{"initial_revision":1,"recipient_binding_present":true,"unchanged_extra_frames":0},"source":["code:internal/hub/server/usage_readback_delivery.go"],"paths":["internal/hub/workers/readback.go"],"test":"internal/hub/server/usage_readback_delivery_test.go::TestDeliverySendsOnAdmissionThenStaysQuietUntilTheContentChanges","via":["test"],"logs":[],"noLog":"The fixture asserts transmitted frames, not a local event."} -->

#### Scenario: Recheck delivery eligibility after building the document

- **WHEN** a Worker is deactivated while the Hub prepares the readback snapshot
- **THEN** the Hub sends no document to that Worker

[Source](../../../internal/hub/server/usage_readback_delivery.go) · [TestDeliveryDeactivationWhileBuildingSendsNoDocument](../../../internal/hub/server/usage_readback_delivery_gateb_test.go)

<!-- transition {"id":"hub-usage-readback.ineligible","from":"hub.online","to":"hub-usage-readback.document-withheld","actor":"hub","event":"deliver","outcome":"not-eligible","end":true,"expect":{"frames_sent":0},"source":["code:internal/hub/server/usage_readback_delivery.go"],"paths":["internal/hub/workers/readback.go","internal/hub/store/usage_read.go"],"test":"internal/hub/server/usage_readback_delivery_gateb_test.go::TestDeliveryDeactivationWhileBuildingSendsNoDocument","via":["test"],"logs":[],"noLog":"The test inspects the sender after deactivation."} -->

#### Scenario: Refresh the lease and reconcile unannounced changes

- **WHEN** the recipient stays eligible and the document changes without an explicit invalidation, or its lease needs renewal
- **THEN** the reconcile cycle sends the changed content and the refresh sends the current content under a newer revision when due

[Source](../../../internal/hub/server/usage_readback_delivery.go) · [TestDeliveryReconcilesWithoutAnInvalidationAndRefreshesTheLease](../../../internal/hub/server/usage_readback_delivery_test.go)

<!-- transition {"id":"hub-usage-readback.renew","from":"hub-usage-readback.document-active","to":"hub-usage-readback.document-active","actor":"hub","event":"reconcile","outcome":"renewed","stay":"The recipient retains its eligible lease until the next update or withdrawal.","expect":{"new_content_delivered":true,"refresh_revision_advances":true},"source":["code:internal/hub/server/usage_readback_delivery.go"],"paths":["internal/hub/server/usage_readback.go"],"test":"internal/hub/server/usage_readback_delivery_test.go::TestDeliveryReconcilesWithoutAnInvalidationAndRefreshesTheLease","via":["test"],"logs":[],"noLog":"The test compares frame bytes and revision numbers."} -->

#### Scenario: Retry a lost acknowledgment without changing the document

- **WHEN** the Worker may have applied the document but the Hub loses its first acknowledgment
- **THEN** the Hub retries the same document bytes and revision until the Worker acknowledges and then stops retrying that revision

[Source](../../../internal/hub/server/usage_readback_delivery.go) · [TestDeliveryRetriesALostAckWithTheSameRevisionAndBytes](../../../internal/hub/server/usage_readback_delivery_test.go)

<!-- transition {"id":"hub-usage-readback.lost-ack","from":"hub-usage-readback.document-active","to":"hub-usage-readback.document-active","actor":"hub","event":"retry","outcome":"same-revision","stay":"Maintain the current document after acknowledgment.","requires":["same-revision","stale-revision"],"expect":{"bytes_same":true,"revision_same":true,"retry_after_ack":false},"source":["code:internal/hub/server/usage_readback_delivery.go"],"paths":["internal/hub/workers/readback.go"],"test":"internal/hub/server/usage_readback_delivery_test.go::TestDeliveryRetriesALostAckWithTheSameRevisionAndBytes","via":["test"],"logs":[],"noLog":"The sender fixture compares repeated frames and the count after the ACK."} -->

#### Scenario: Advance when the Worker already has a higher revision

- **WHEN** the Worker refuses the snapshot as stale because it already has a more recent revision
- **THEN** the Hub advances revision until the recipient acknowledges

[Source](../../../internal/hub/server/usage_readback_delivery.go) · [TestDeliveryContinuesAboveARevisionTheWorkerHoldsAlready](../../../internal/hub/server/usage_readback_delivery_test.go)

<!-- transition {"id":"hub-usage-readback.stale-revision","from":"hub-usage-readback.document-active","to":"hub-usage-readback.document-active","actor":"hub","event":"retry","outcome":"stale-revision","stay":"A successful newer revision becomes the active readback document.","expect":{"revision_advances":true,"eventual_ack":true},"source":["code:internal/hub/server/usage_readback_delivery.go"],"test":"internal/hub/server/usage_readback_delivery_test.go::TestDeliveryContinuesAboveARevisionTheWorkerHoldsAlready","via":["test"],"logs":[],"noLog":"The test changes the returned status by revision and inspects the resulting frames."} -->

#### Scenario: Clear a recipient that loses eligibility

- **WHEN** a currently connected recipient loses its reporting grant while ownership stays the same
- **THEN** the Hub sends a clear on the existing connection. Once eligibility returns it can deliver a current document again

[Source](../../../internal/hub/server/usage_readback_delivery.go) · [TestDeliveryWithdrawsFromAnIneligibleRecipientAndResumesWhenEligible](../../../internal/hub/server/usage_readback_delivery_gateb_test.go)

<!-- transition {"id":"hub-usage-readback.withdraw","from":"hub-usage-readback.document-active","to":"hub-usage-readback.cleared","actor":"hub","event":"recheck","outcome":"withdrawn","requires":["withdrawn","owner-mismatch"],"expect":{"clear_sent":true,"resumes_when_eligible":true},"source":["code:internal/hub/server/usage_readback_delivery.go"],"paths":["internal/hub/workers/readback.go"],"test":"internal/hub/server/usage_readback_delivery_gateb_test.go::TestDeliveryWithdrawsFromAnIneligibleRecipientAndResumesWhenEligible","via":["test"],"logs":[],"noLog":"The test observes clear and later delivery frames."} -->

#### Scenario: Resume delivery after eligibility returns

- **WHEN** a cleared recipient regains the required permission and remains under the same owner
- **THEN** it receives a new current document

[Source](../../../internal/hub/server/usage_readback_delivery.go) · [TestDeliveryWithdrawsFromAnIneligibleRecipientAndResumesWhenEligible](../../../internal/hub/server/usage_readback_delivery_gateb_test.go)

<!-- transition {"id":"hub-usage-readback.resume","from":"hub-usage-readback.cleared","to":"hub-usage-readback.document-active","actor":"hub","event":"deliver","outcome":"restored","expect":{"new_document_sent":true},"source":["code:internal/hub/server/usage_readback_delivery.go"],"paths":["internal/hub/workers/readback.go"],"test":"internal/hub/server/usage_readback_delivery_gateb_test.go::TestDeliveryWithdrawsFromAnIneligibleRecipientAndResumesWhenEligible","via":["test"],"logs":[],"noLog":"The sender records the new delivery after the grant is restored."} -->

#### Scenario: Fence a previous owner connection

- **WHEN** the recipient Worker changes owner while a connection still belongs to the old owner
- **THEN** the old connection ends without sending the prior owner’s document

[Source](../../../internal/hub/server/usage_readback_delivery.go) · [TestDeliveryEndsTheStaleConnectionOnAnOwnerMismatch](../../../internal/hub/server/usage_readback_delivery_gateb_test.go)

<!-- transition {"id":"hub-usage-readback.owner-fence","from":"hub-usage-readback.document-active","to":"hub-usage-readback.fenced","actor":"hub","event":"recheck","outcome":"owner-mismatch","end":true,"expect":{"stale_connection_ended":true,"old_owner_document_sent":false},"source":["code:internal/hub/server/usage_readback_delivery.go"],"paths":["internal/hub/workers/readback.go"],"test":"internal/hub/server/usage_readback_delivery_gateb_test.go::TestDeliveryEndsTheStaleConnectionOnAnOwnerMismatch","via":["test"],"logs":[],"noLog":"The test observes cancellation and absence of a stale delivery frame."} -->
