# Hub Worker and session access Specification

## Purpose

The Hub decides Worker and session access from current ownership, caller kind, sharing state and grants. Worker lifecycle changes withdraw prior authority and synchronise policy with the connected Worker.

## Requirements

### Requirement: Decide by authenticated principal and current resource

The Hub SHALL map each operation to its current resource and accepted actions, and mask foreign resources from callers lacking every action on them. An API key SHALL hold the intersection of its configured scope and current owner rights. A Worker identity's default rights SHALL be limited to its own Worker and sessions.

#### Scenario: Owner can read resources it owns

- **WHEN** a user requests a read action on its own Worker with active user rights
- **THEN** the Hub allows the owner decision for that Worker.

[Source](../../../internal/hub/authz/decide.go) · [TestDecideUserOwnResource](../../../internal/hub/authz/authz_test.go)

<!-- transition {"id":"hub-access.owner-read","from":"hub-access.authority-request","to":"hub-access.authority-request","actor":"caller","event":"decide-resource","outcome":"allowed","entry":true,"stay":"The next operation gets a new current-resource decision.","expect":{"allowed":true},"source":["code:internal/hub/authz/decide.go","hub:authz"],"paths":["internal/hub/authz/resource.go"],"test":"internal/hub/authz/authz_test.go::TestDecideUserOwnResource","via":["test"],"logs":[],"noLog":"The pure authorization decision runs before any operation or audit handler."} -->

#### Scenario: Foreign resource is masked from an ordinary user

- **WHEN** a user asks for an action on another user's Worker without a grant or matching owner
- **THEN** the Hub reports not_found.

[Source](../../../internal/hub/authz/decide.go) · [TestDecideForeignResource](../../../internal/hub/authz/authz_test.go)

<!-- transition {"id":"hub-access.foreign-resource","from":"hub-access.authority-request","to":"hub-access.authority-request","actor":"caller","event":"decide-resource","outcome":"masked","stay":"An authorized resource can still be resolved within this caller's scope.","expect":{"code":"not_found"},"source":["code:internal/hub/authz/decide.go"],"paths":["internal/hub/authz/resource.go"],"test":"internal/hub/authz/authz_test.go::TestDecideForeignResource","via":["test"],"logs":[],"noLog":"The test invokes the authorizer before application audit."} -->

#### Scenario: An API key cannot use an action excluded from its effective scope

- **WHEN** an API key can read a resource and its actions are reduced by owner permissions
- **THEN** the authorizer permits only the scope and owner actions held in common.

[Source](../../../internal/hub/authz/decide.go) · [TestScopeIntersectsOwnerPermissions](../../../internal/hub/authz/authz_test.go)

<!-- transition {"id":"hub-access.partial-actions","from":"hub-access.authority-request","to":"hub-access.authority-request","actor":"caller","event":"decide-resource","outcome":"scope-intersection","stay":"The key retains its other current actions.","expect":{"unscopedActionGranted":false},"source":["code:internal/hub/authz/decide.go"],"paths":["internal/hub/auth/apikey/scope.go"],"test":"internal/hub/authz/authz_test.go::TestScopeIntersectsOwnerPermissions","via":["test"],"logs":[],"noLog":"No state-changing handler is involved in this scope comparison."} -->

#### Scenario: A failed resource lookup fails closed

- **WHEN** the current resource or authority lookup fails during a decision
- **THEN** the authorizer returns the failure and does not authorize dispatch.

[Source](../../../internal/hub/authz/decide.go) · [TestLookupFailureDenies](../../../internal/hub/authz/authz_test.go)

<!-- transition {"id":"hub-access.lookup-failure","from":"hub-access.authority-request","to":"hub-access.authority-request","actor":"caller","event":"decide-resource","outcome":"lookup-failed","stay":"A new decision can run after lookups recover.","requires":["allowed","masked","scope-intersection","lookup-failed"],"expect":{"allowed":false},"source":["code:internal/hub/authz/decide.go"],"paths":["internal/hub/authz/resource.go"],"test":"internal/hub/authz/authz_test.go::TestLookupFailureDenies","via":["test"],"logs":[],"noLog":"The authorization lookup returns before the proposed operation runs."} -->

#### Scenario: Administrator-owned Worker has only Worker identity rights

- **WHEN** a Worker owned by an administrator asks for access under its own Worker identity
- **THEN** it cannot exercise Hub-wide administrator actions by virtue of the ownership.

[Source](../../../internal/hub/authz/decide.go) · [TestWorkerPrincipalOfAdminOwnerHasNoHubWideReach](../../../internal/hub/authz/authz_test.go)

<!-- transition {"id":"hub-access.worker-not-admin","from":"hub-access.authority-request","to":"hub-access.authority-request","actor":"worker","event":"use-native-identity","outcome":"worker-scoped","stay":"The Worker maintains its own-resource actions.","expect":{"hubWideReach":false},"source":["code:internal/hub/authz/decide.go"],"paths":["internal/hub/authz/principal.go"],"test":"internal/hub/authz/authz_test.go::TestWorkerPrincipalOfAdminOwnerHasNoHubWideReach","via":["test"],"logs":[],"noLog":"The role table is evaluated without sending any operation."} -->

#### Scenario: Access matrix scopes the Worker list

- **WHEN** an ordinary signed-in user opens the access matrix
- **THEN** it shows the caller's own Worker facts without listing other users' Workers.

[Source](../../../internal/hub/api/h_access.go) · [TestAccessMatrixOpShowsAUserOnlyTheirOwnWorkers](../../../internal/hub/api/h_access_test.go)

<!-- transition {"id":"hub-access.matrix","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"inspect-access","outcome":"scoped","stay":"The caller can inspect access for a different visible Worker.","expect":{"foreignWorkersListed":false},"source":["code:internal/hub/api/h_access.go","migration:hub/0019_effective_grants","op:access_matrix"],"paths":["internal/hub/store/access_read.go","internal/hub/web/page_access.go"],"test":"internal/hub/api/h_access_test.go::TestAccessMatrixOpShowsAUserOnlyTheirOwnWorkers","via":["test"],"logs":[],"noLog":"The matrix operation reads scoped facts without changing them."} -->

#### Scenario: Access explanation names the blockers and covering grants

- **WHEN** the caller requests the explanation of a visible source and target
- **THEN** the result exposes the permission blockers for that case and uses the same access facts as the matrix.

[Source](../../../internal/hub/api/h_access.go) · [TestAccessExplainOwnersCaseNamesEveryBlocker](../../../internal/hub/api/h_access_unify_test.go)

<!-- transition {"id":"hub-access.explain","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"explain-access","outcome":"explained","stay":"Explanation can be repeated after an ownership or sharing change.","expect":{"blockersEnumerated":true},"source":["code:internal/hub/api/h_access.go","web:GET /access/why"],"paths":["internal/hub/api/h_worker_access.go","internal/hub/web/page_access_why.go"],"test":"internal/hub/api/h_access_unify_test.go::TestAccessExplainOwnersCaseNamesEveryBlocker","via":["test"],"logs":[],"noLog":"Explaining access issues no grant mutation."} -->

### Requirement: Apply grants with pinned enrollment, authority and revision

An owner may grant within its eligible Workers and an administrator may grant across owners. The Hub SHALL validate current owners, source scope, actor and expected revision inside the write. It SHALL preserve explicit bind, approval and revoke semantics and withhold unavailable endpoint details in reads.

#### Scenario: One invalid target aborts a grant batch

- **WHEN** a batch request includes valid grants and a grant that fails storage constraints
- **THEN** the transaction leaves no part of the batch committed.

[Source](../../../internal/hub/store/session_grant.go) · [TestPutSessionGrantsAllOrNothing](../../../internal/hub/store/session_grant_scope_test.go)

<!-- transition {"id":"hub-access.batch-rollback","from":"hub-session-access.grant-active","to":"hub-session-access.grant-active","actor":"browser-user","event":"create-grant-batch","outcome":"rolled-back","stay":"Previously valid grants remain usable and a corrected batch can be attempted.","expect":{"partialBatchCommitted":false},"source":["code:internal/hub/store/session_grant.go"],"paths":["internal/hub/api/h_grants.go"],"test":"internal/hub/store/session_grant_scope_test.go::TestPutSessionGrantsAllOrNothing","via":["test"],"logs":[],"noLog":"The rejected batch writes no successful per-grant audit within the rolled-back transaction."} -->

#### Scenario: Session, Worker and everyone sources remain distinguishable

- **WHEN** an eligible caller lists access matrix effects for grants issued to Worker-wide and everyone sources
- **THEN** the matrix lists explicit source scopes and their applicable permissions without requiring a named source session for those scopes.

[Source](../../../internal/hub/api/h_access.go) · [TestAccessMatrixListsWorkerWideAndEveryoneSources](../../../internal/hub/api/h_access_unify_test.go)

<!-- transition {"id":"hub-access.grant-scope","from":"hub-session-access.grant-active","to":"hub-session-access.grant-active","actor":"browser-user","event":"inspect-grant-effects","outcome":"scoped","stay":"The current view can be refreshed without mutating grants.","expect":{"workerScopeListed":true,"everyoneScopeListed":true},"source":["code:internal/hub/api/h_access.go","hub:grants"],"paths":["internal/hub/store/access_read.go","internal/hub/store/session_grant.go"],"test":"internal/hub/api/h_access_unify_test.go::TestAccessMatrixListsWorkerWideAndEveryoneSources","via":["test"],"logs":[],"noLog":"The access matrix reads current grant scopes only."} -->

#### Scenario: Bind write rechecks current actor authority

- **WHEN** the caller loses authority between the initial bind decision and the store write
- **THEN** the attempted incarnation binding is refused and does not take effect.

[Source](../../../internal/hub/api/h_grant_bind.go) · [TestGrantBindAuthorityIsReadInTheWritingTransaction](../../../internal/hub/api/h_grant_bind_test.go)

<!-- transition {"id":"hub-access.bind-authority-lost","from":"hub-session-access.grant-active","to":"hub-session-access.grant-active","actor":"browser-user","event":"bind-grant","outcome":"refused","stay":"The existing grant continues without the unauthorized change.","expect":{"incarnationBound":false},"source":["code:internal/hub/api/h_grant_bind.go","hub:grant_bind"],"paths":["internal/hub/store/session_grant_bound.go"],"test":"internal/hub/api/h_grant_bind_test.go::TestGrantBindAuthorityIsReadInTheWritingTransaction","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Revocation uses the current grant revision

- **WHEN** a caller attempts to revoke using the grant revision it read before a concurrent edit
- **THEN** the Hub returns conflict and preserves the grant.

[Source](../../../internal/hub/api/h_grants.go) · [TestGrantRevokeNeedsTheRevision](../../../internal/hub/api/h_grants_test.go)

<!-- transition {"id":"hub-access.revoke-revision-conflict","from":"hub-session-access.grant-active","to":"hub-session-access.grant-active","actor":"browser-user","event":"revoke-grant","outcome":"conflict","stay":"The caller can reread its current revision.","expect":{"status":409,"grantStillExists":true},"source":["code:internal/hub/api/h_grants.go"],"paths":["internal/hub/store/session_grant.go"],"test":"internal/hub/api/h_grants_test.go::TestGrantRevokeNeedsTheRevision","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Current endpoint owner can revoke a grant

- **WHEN** the target owner revokes the grant at the current revision
- **THEN** the Hub removes it and an unrelated repeat of that revoke finds no grant.

[Source](../../../internal/hub/api/h_grants.go) · [TestGrantBetweenUsersTakesAnAdministrator](../../../internal/hub/api/h_grants_test.go)

<!-- transition {"id":"hub-access.revoke","from":"hub-session-access.grant-active","to":"hub-access.grant-ended","actor":"browser-user","event":"revoke-grant","outcome":"revoked","end":true,"requires":["conflict","revoked"],"expect":{"status":200,"grantStillExists":false,"nextCode":"not_found"},"source":["code:internal/hub/api/h_grants.go"],"paths":["internal/hub/store/session_grant.go","internal/hub/store/withdrawals.go"],"test":"internal/hub/api/h_grants_test.go::TestGrantBetweenUsersTakesAnAdministrator","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Failed replacement persistence is recoverable

- **WHEN** persisting a newly detected session replacement temporarily fails
- **THEN** the Hub retries replacing the old session instance and the old grant remains unusable for the replacement.

[Source](../../../internal/hub/workers/events.go) · [TestFailedReplacementIsRetried](../../../internal/hub/workers/session_replace_restart_test.go)

<!-- transition {"id":"hub-access.incarnation-retry","from":"hub-session-access.grant-active","to":"hub-access.grant-ended","actor":"hub","event":"observe-session-replacement","outcome":"retried","end":true,"expect":{"retryPersistsReplacement":true},"source":["code:internal/hub/workers/events.go","hub:session_purge"],"paths":["internal/hub/store/session_instance.go","internal/hub/store/session_grant.go"],"test":"internal/hub/workers/session_replace_restart_test.go::TestFailedReplacementIsRetried","via":["test"],"logs":[],"noLog":"The recovery retry is driven by observed Worker session state."} -->

### Requirement: Fence grant-backed calls and apply current share policy

The Hub SHALL resolve the current source identity, target session incarnation, grant and requested action before opening a Worker call and SHALL recheck running calls. It SHALL persist a restrictive share change before dispatch and preserve its restriction until authoritative evidence resolves an unknown outcome.

#### Scenario: Verified prompt records its grant use

- **WHEN** the Hub admits a verified prompt backed by an effective current grant
- **THEN** the routed operation names the grant and the Hub counts use for that grant.

[Source](../../../internal/hub/workers/master_calls.go) · [TestVerifiedPromptNamesItsGrantAndCountsItsUse](../../../internal/hub/workers/final_admission_test.go)

<!-- transition {"id":"hub-access.grant-call","from":"hub-session-access.grant-active","to":"hub-access.call-running","actor":"worker","event":"open-grant-call","outcome":"admitted","expect":{"grantAttributed":true,"grantUseCounted":true},"source":["code:internal/hub/workers/master_calls.go","hub:bound_master"],"paths":["internal/hub/workers/grant_use.go","internal/hub/workers/route.go"],"test":"internal/hub/workers/final_admission_test.go::TestVerifiedPromptNamesItsGrantAndCountsItsUse","via":["test"],"logs":["send_text@audit"]} -->

#### Scenario: Late owner deactivation blocks final dispatch

- **WHEN** the source grant caller's owner is deactivated while a call waits before its final admission
- **THEN** the Hub refuses to open the target operation stream.

[Source](../../../internal/hub/workers/master_calls.go) · [TestVerifiedGrantDoesNotDispatchAfterTheOwnerIsDeactivated](../../../internal/hub/workers/final_admission_test.go)

<!-- transition {"id":"hub-access.grant-call-demoted","from":"hub-session-access.grant-active","to":"hub-session-access.grant-active","actor":"worker","event":"open-grant-call","outcome":"owner-inactive","stay":"The next call must pass a new current-owner decision.","requires":["admitted","owner-inactive"],"expect":{"targetDispatches":0},"source":["code:internal/hub/workers/master_calls.go"],"paths":["internal/hub/workers/route.go","internal/hub/store/session_grant_bound.go"],"test":"internal/hub/workers/final_admission_test.go::TestVerifiedGrantDoesNotDispatchAfterTheOwnerIsDeactivated","via":["test"],"logs":[],"noLog":"Final admission aborts before the target handles the call."} -->

#### Scenario: Revoked action stops the live read

- **WHEN** an active verified grant is changed to exclude the read already running
- **THEN** reauthorization ends that read.

[Source](../../../internal/hub/workers/master_calls.go) · [TestVerifiedReadEndsWhenAChangedGrantNoLongerGivesRead](../../../internal/hub/workers/final_admission_test.go)

<!-- transition {"id":"hub-access.lost-running-grant","from":"hub-access.call-running","to":"hub-access.call-ended","actor":"hub","event":"recheck-grant-call","outcome":"withdrawn","end":true,"expect":{"readContinues":false},"source":["code:internal/hub/workers/master_calls.go"],"paths":["internal/hub/workers/route.go"],"test":"internal/hub/workers/final_admission_test.go::TestVerifiedReadEndsWhenAChangedGrantNoLongerGivesRead","via":["test"],"logs":[],"noLog":"This stream probe observes termination at the authorization boundary."} -->

#### Scenario: Older or foreign evidence cannot weaken current restrictions

- **WHEN** a response from an earlier request or connection arrives after a newer rule
- **THEN** the currently applied rule remains effective.

[Source](../../../internal/hub/workers/events_share.go) · [TestAnOlderOrForeignAnswerCannotUndoANewerRule](../../../internal/hub/workers/events_share_authority_test.go)

<!-- transition {"id":"hub-access.share-old-observation","from":"hub-session-events.restriction-pending","to":"hub-session-events.restriction-pending","actor":"hub","event":"confirm-share-policy","outcome":"superseded","stay":"Wait for proof causally tied to the pending restriction.","expect":{"currentRestrictionPreserved":true},"source":["code:internal/hub/workers/events_share.go"],"paths":["internal/hub/workers/events.go"],"test":"internal/hub/workers/events_share_authority_test.go::TestAnOlderOrForeignAnswerCannotUndoANewerRule","via":["test"],"logs":[],"noLog":"The superseded response is discarded before changing the recorded share state."} -->

### Requirement: Preserve trust and ownership boundaries across Worker lifecycle changes

The Hub SHALL evaluate Worker trust for the receiving identity under the current owner. Reassignment SHALL require an eligible infrastructure Worker and an authorized administrator. Removal and automatic retention SHALL withdraw authorization and recheck current ownership or liveness before committing.

#### Scenario: Trust is established only within readable Worker scope

- **WHEN** an eligible human caller sets trust for a visible session
- **THEN** the receiver can list the resulting trust under its scope.

[Source](../../../internal/hub/api/h_trust.go) · [TestTrustSetAndListThroughTheDispatcher](../../../internal/hub/api/h_workers_kind_test.go)

<!-- transition {"id":"hub-access.trust-set","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"set-trust","outcome":"set","stay":"The caller can later withdraw the trust mark.","expect":{"trustListed":true},"source":["code:internal/hub/api/h_trust.go","cli:trust_list","cli:trust_set","migration:hub/0009_trust_kinds","op:trust_list","op:trust_set"],"paths":["internal/hub/authz/trust.go","internal/hub/store/trust.go"],"test":"internal/hub/api/h_workers_kind_test.go::TestTrustSetAndListThroughTheDispatcher","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Trust cannot survive a reassignment that wins the race

- **WHEN** the Hub sees a different current Worker owner when it attempts to write trust
- **THEN** the old decision stores no trust on the reassigned Worker.

[Source](../../../internal/hub/api/h_trust.go) · [TestTrustSetCannotOutliveAReassignmentThatLandsMidRequest](../../../internal/hub/api/h_workers_kind_test.go)

<!-- transition {"id":"hub-access.late-trust-owner","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"set-trust","outcome":"owner-changed","stay":"The next request must decide against the current owner.","requires":["set","owner-changed"],"expect":{"trustStored":false},"source":["code:internal/hub/api/h_trust.go"],"paths":["internal/hub/authz/trust.go","internal/hub/store/trust.go"],"test":"internal/hub/api/h_workers_kind_test.go::TestTrustSetCannotOutliveAReassignmentThatLandsMidRequest","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Changing connected Worker policy fences the old link

- **WHEN** the owner applies preview-only to a connected Worker
- **THEN** the existing connection closes and its next welcome carries preview-only.

[Source](../../../internal/hub/workers/restrict.go) · [TestRestrictDeliversPreviewOnlyInWelcomeAndClosesTheOnlineConnection](../../../internal/hub/workers/restrict_test.go)

<!-- transition {"id":"hub-access.preview-only","from":"hub.online","to":"hub.approved","actor":"worker-owner","event":"set-restriction","outcome":"reconnect","expect":{"oldConnectionClosed":true,"newWelcomePreviewOnly":true},"source":["code:internal/hub/workers/restrict.go","cli:worker_restrict","op:worker_restrict"],"paths":["internal/hub/workers/connect.go","internal/hub/api/h_worker_ops.go"],"test":"internal/hub/workers/restrict_test.go::TestRestrictDeliversPreviewOnlyInWelcomeAndClosesTheOnlineConnection","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Reassignment atomically withdraws earlier trust and bound keys

- **WHEN** an administrator reassigns an eligible infrastructure Worker to another active user
- **THEN** the owner changes, old trust and Worker-bound keys are withdrawn in one transaction, and any active connection can reconnect under the new owner.

[Source](../../../internal/hub/workers/reassign.go) · [TestReassignChangesOwnerDropsTrustRevokesBoundKeysInOneStep](../../../internal/hub/workers/reassign_test.go)

<!-- transition {"id":"hub-access.reassign","from":"hub.online","to":"hub.approved","actor":"admin","event":"reassign-worker","outcome":"transferred","expect":{"ownerChanged":true,"oldTrustRemoved":true,"boundKeysRevoked":true},"source":["code:internal/hub/workers/reassign.go","cli:worker_reassign","hub:worker_kinds","op:worker_reassign"],"paths":["internal/hub/store/worker_names.go","internal/hub/workers/connect.go"],"test":"internal/hub/workers/reassign_test.go::TestReassignChangesOwnerDropsTrustRevokesBoundKeysInOneStep","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: A private Worker cannot be reassigned

- **WHEN** an administrator requests reassignment of a private Worker
- **THEN** the service returns forbidden and preserves the current owner.

[Source](../../../internal/hub/workers/reassign.go) · [TestReassignOfAPrivateWorkerIsForbiddenForEveryone](../../../internal/hub/workers/reassign_test.go)

<!-- transition {"id":"hub-access.reassign-private","from":"hub.online","to":"hub.online","actor":"admin","event":"reassign-worker","outcome":"private-worker","stay":"The private Worker's original ownership remains in force.","requires":["transferred","private-worker"],"expect":{"code":"forbidden","ownerChanged":false},"source":["code:internal/hub/workers/reassign.go"],"paths":["internal/hub/store/worker_names.go"],"test":"internal/hub/workers/reassign_test.go::TestReassignOfAPrivateWorkerIsForbiddenForEveryone","via":["test"],"logs":[],"noLog":"The eligibility guard refuses before committing a reassign event."} -->

#### Scenario: Owner removal tombstones the Worker and revokes its bound key

- **WHEN** an authorized owner removes its Worker
- **THEN** the Hub removes the active record, records the revoked Worker key and revokes the attached bound key.

[Source](../../../internal/hub/api/h_workers_remove.go) · [TestWorkerRemoveByTheOwnerTombstonesTheWorkerAndRevokesItsBoundKey](../../../internal/hub/server/mod_workers_remove_test.go)

<!-- transition {"id":"hub-access.remove","from":"hub.online","to":"hub-access.worker-withdrawn","actor":"worker-owner","event":"remove-worker","outcome":"removed","end":true,"expect":{"workerPresent":false,"tombstonePresent":true,"boundKeyRevoked":true},"source":["code:internal/hub/api/h_workers_remove.go","cli:worker_remove","hub:workers_remove","op:worker_remove","web:POST /workers/{worker}/remove"],"paths":["internal/hub/workers/remove.go","internal/hub/store/workers.go"],"test":"internal/hub/server/mod_workers_remove_test.go::TestWorkerRemoveByTheOwnerTombstonesTheWorkerAndRevokesItsBoundKey","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Default policy never removes Workers solely by age

- **WHEN** the Hub sweeps an old disconnected Worker with automatic removal disabled
- **THEN** the Worker record remains.

[Source](../../../internal/hub/workers/autoremove.go) · [TestAutoRemoveIsOffByDefault](../../../internal/hub/workers/autoremove_test.go)

<!-- transition {"id":"hub-access.auto-remove-off","from":"hub-access.offline-worker","to":"hub-access.offline-worker","actor":"hub","event":"sweep-retention","outcome":"disabled","entry":true,"stay":"The Worker may reconnect or be removed explicitly.","expect":{"workerPresent":true},"source":["code:internal/hub/workers/autoremove.go"],"paths":["internal/hub/server/mod_workers_remove.go"],"test":"internal/hub/workers/autoremove_test.go::TestAutoRemoveIsOffByDefault","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Automatic removal retires an eligible old offline Worker

- **WHEN** the Worker is disconnected beyond the configured age and still meets retention when removal commits
- **THEN** the Hub removes it and records the retirement.

[Source](../../../internal/hub/workers/autoremove.go) · [TestAutoRemoveRemovesAWorkerOfflineLongerThanTheSetting](../../../internal/hub/workers/autoremove_test.go)

<!-- transition {"id":"hub-access.auto-remove-due","from":"hub-access.offline-worker","to":"hub-access.worker-withdrawn","actor":"hub","event":"sweep-retention","outcome":"removed","expect":{"workerPresent":false},"source":["code:internal/hub/workers/autoremove.go","setting:worker_auto_remove_offline_days"],"paths":["internal/hub/server/mod_workers_remove.go","internal/hub/store/worker_last_seen.go"],"test":"internal/hub/workers/autoremove_test.go::TestAutoRemoveRemovesAWorkerOfflineLongerThanTheSetting","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Reconnected Worker survives a stale retention candidate

- **WHEN** the Worker reconnects before the retention sweep makes its final conditional removal
- **THEN** the Hub keeps the Worker after checking current liveness again.

[Source](../../../internal/hub/workers/autoremove.go) · [TestAutoRemoveChecksAgainBeforeItRemoves](../../../internal/hub/workers/autoremove_test.go)

<!-- transition {"id":"hub-access.auto-remove-reconnected","from":"hub-access.offline-worker","to":"hub.online","actor":"hub","event":"sweep-retention","outcome":"reconnected","requires":["disabled","removed","reconnected"],"expect":{"workerPresent":true},"source":["code:internal/hub/workers/autoremove.go"],"paths":["internal/hub/workers/registry.go","internal/hub/store/worker_last_seen.go"],"test":"internal/hub/workers/autoremove_test.go::TestAutoRemoveChecksAgainBeforeItRemoves","via":["test"],"logs":[],"noLog":"The final check cancels removal before any committed removal event."} -->

#### Scenario: Converted Hub still supports per-Worker People and API keys control

- **WHEN** an administrator changes the People and API keys choice for an eligible Worker on the converted access model
- **THEN** the supported choice is persisted and the retired accept-all argument is rejected.

[Source](../../../internal/hub/api/h_minion_control.go) · [TestMinionControlOnAConvertedHub](../../../internal/hub/server/mod_minion_control_test.go)

<!-- transition {"id":"hub-access.people-control","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"set-people-control","outcome":"saved","stay":"The individual Worker's live session authorization uses its current choice.","expect":{"supportedStatus":200,"retiredMemberStatus":400},"source":["code:internal/hub/api/h_minion_control.go","hub:minion_control","migration:hub/0025_minion_control","op:control_set_worker","web:POST /access/workers/people"],"paths":["internal/hub/server/mod_minion_control.go","internal/hub/store/worker_control.go"],"test":"internal/hub/server/mod_minion_control_test.go::TestMinionControlOnAConvertedHub","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Control list reflects the stored per-Worker choice

- **WHEN** a Hub-wide administrator lists Worker control after updating the People and API keys setting
- **THEN** the administrator can list current control, and disabling the choice denies access to that Worker's sessions.

[Source](../../../internal/hub/api/h_minion_control.go) · [TestMinionControlOnTheRealHub](../../../internal/hub/server/mod_minion_control_test.go)

<!-- transition {"id":"hub-access.people-control-list","from":"hub.signed-in","to":"hub.signed-in","actor":"admin","event":"read-people-control","outcome":"listed","stay":"The administrator may change the choice through its scoped setter.","expect":{"adminListStatus":200,"ordinaryListStatus":403,"disabledWorkerCode":"forbidden"},"source":["code:internal/hub/api/h_minion_control.go","op:control_list"],"paths":["internal/hub/server/mod_minion_control.go","internal/hub/store/worker_control.go"],"test":"internal/hub/server/mod_minion_control_test.go::TestMinionControlOnTheRealHub","via":["test"],"logs":[],"noLog":"Listing Worker control does not alter it."} -->

#### Scenario: Grant history survives the terminal session state

- **WHEN** an owner queries the authorized history of a grant after its session was lost
- **THEN** the original create and session-gone end events are returned for that grant. Unrelated grants remain absent.

[Source](../../../internal/hub/api/h_grant_history.go) · [TestGrantHistoryForOwnerAndAdministrator](../../../internal/hub/api/h_grant_history_test.go)

<!-- transition {"id":"hub-access.grant-history","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"read-grant-history","outcome":"listed","stay":"The history stays queryable under its authorized scope.","expect":{"historyRows":2,"cause":"session_gone","foreignEventsIncluded":false},"source":["code:internal/hub/api/h_grant_history.go","hub:grant_history","migration:hub/0034_grant_audit","op:grant_history"],"paths":["internal/hub/store/session_grant_audit.go"],"test":"internal/hub/api/h_grant_history_test.go::TestGrantHistoryForOwnerAndAdministrator","via":["test"],"logs":[],"noLog":"The history query reads existing events without writing one."} -->

#### Scenario: Worker rights panel reports current caller's allowed controls

- **WHEN** the signed-in caller opens its granted Worker's access or rights panel
- **THEN** the page shows the caller's effective permissions and the appropriate automation-key action.

[Source](../../../internal/hub/api/h_worker_rights.go) · [TestWorkerPageShowsYourRightsAndOneAutomationKeyAction](../../../internal/hub/web/page_worker_access_map_test.go)

<!-- transition {"id":"hub-access.worker-rights-view","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"read-worker-rights","outcome":"listed","stay":"The caller can refresh the visual summary after access changes.","expect":{"rightsDisplayed":true,"automationKeyActions":1},"source":["code:internal/hub/api/h_worker_rights.go","cli:worker_rights_get","op:worker_rights_get"],"paths":["internal/hub/web/page_worker.go","internal/hub/web/page_session_access.go"],"test":"internal/hub/web/page_worker_access_map_test.go::TestWorkerPageShowsYourRightsAndOneAutomationKeyAction","via":["test"],"logs":[],"noLog":"Displaying permissions does not create an API key."} -->

#### Scenario: Hidden-session policy is scoped to the currently owned Worker

- **WHEN** the owner or an administrator updates one Worker's threshold for handling hidden sessions
- **THEN** the current Worker record's policy changes, and a stranger's change is refused.

[Source](../../../internal/hub/api/h_worker_hidden_sessions.go) · [TestWorkerHiddenSessionsSetIsTheOwnersOrAnAdmins](../../../internal/hub/api/h_worker_hidden_sessions_test.go)

<!-- transition {"id":"hub-access.worker-hidden-policy","from":"hub.online","to":"hub.online","actor":"browser-user","event":"set-hidden-sessions","outcome":"stored","stay":"The setting applies to the selected Worker and can be changed through current authority.","expect":{"ownerAllowed":true,"adminAllowed":true,"strangerAllowed":false},"source":["code:internal/hub/api/h_worker_hidden_sessions.go","migration:hub/0038_worker_hidden_sessions","op:worker_hidden_sessions_set","web:GET /w/{worker}/hidden-sessions","web:POST /w/{worker}/hidden-sessions"],"paths":["internal/hub/store/worker_hidden_sessions.go","internal/hub/web/page_worker_hidden.go"],"test":"internal/hub/api/h_worker_hidden_sessions_test.go::TestWorkerHiddenSessionsSetIsTheOwnersOrAnAdmins","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Worker rename preserves owner-local uniqueness

- **WHEN** an authorized owner chooses a name already taken by another one of their Workers
- **THEN** the conflicting rename is refused and the original Worker name is retained.

[Source](../../../internal/hub/workers/reassign.go) · [TestRenameUniqueWithinTheOwnersSpace](../../../internal/hub/workers/reassign_test.go)

<!-- transition {"id":"hub-access.worker-rename","from":"hub.online","to":"hub.online","actor":"worker-owner","event":"rename-worker","outcome":"name-conflict","stay":"A unique label remains available for a later rename.","expect":{"duplicateNameAccepted":false,"nameChanged":false},"source":["code:internal/hub/workers/reassign.go","cli:worker_rename","op:worker_rename","web:POST /workers/{worker}/rename"],"paths":["internal/hub/store/worker_names.go","internal/hub/api/h_worker_ops.go"],"test":"internal/hub/workers/reassign_test.go::TestRenameUniqueWithinTheOwnersSpace","via":["test"],"logs":[],"noLog":"The uniqueness constraint prevents a successful rename record."} -->

#### Scenario: Access map view denies a grant holder without map administration

- **WHEN** the Worker owner, administrator or a non-owner grant holder requests Worker access-map information
- **THEN** owner and administrator receive the current map and acknowledgment facts, while the other grant holder is refused.

[Source](../../../internal/hub/api/h_worker_access.go) · [TestAccessViewOperation](../../../internal/hub/api/h_worker_access_test.go)

<!-- transition {"id":"hub-access.worker-map-view","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"inspect-worker-map","outcome":"scoped","stay":"The view may be refreshed after a map change.","expect":{"ownerAllowed":true,"administratorAllowed":true,"otherGrantHolderAllowed":false,"ackSerial":9},"source":["code:internal/hub/api/h_worker_access.go","op:worker_access_get","web:GET /w/{worker}/access"],"paths":["internal/hub/workers/policy_push.go","internal/hub/web/page_worker.go"],"test":"internal/hub/api/h_worker_access_test.go::TestAccessViewOperation","via":["test"],"logs":[],"noLog":"Reading the map observes its currently recorded delivery state."} -->

### Requirement: Create Android app sessions without an account opt-in

The Hub SHALL allow new sessions in the private tmux server of the Minion Android app under the user-controlled default when the Worker has no explicit choice, whatever the caller's account preference. The allowed and disabled Hub settings and an explicit Worker choice SHALL retain precedence.

#### Scenario: An owner creates the first Android terminal

- **WHEN** an authorized owner who never changed the account preference creates a terminal on the Minion Android app under the default policy
- **THEN** the Hub routes the creation to the app's private tmux and the Worker list offers the command.

[Source](../../../internal/hub/workers/hidden.go) · [TestFreshOwnerCanCreateSessionOnManagedAndroid](../../../internal/hub/workers/hidden_test.go)

<!-- transition {"id":"hub-access.android-default-create","from":"hub.online","to":"hub.online","actor":"owner","event":"create-android-session","outcome":"routed","stay":"The Worker continues to report its private session host.","expect":{"sessionCreateRouted":true,"sessionsHidden":true,"newSessionRefused":false},"source":["code:internal/hub/workers/hidden.go","op:session_create"],"paths":["internal/hub/workers/route.go"],"test":"internal/hub/workers/hidden_test.go::TestFreshOwnerCanCreateSessionOnManagedAndroid","via":["test"],"logs":[],"noLog":"The Router fixture observes the dispatch and Worker list."} -->

### Requirement: Admit Android device operations at their actual scope

Verified Android app operations SHALL be able to use a current wildcard Control grant with the app-install flag independently of target terminal sharing. Terminal reads SHALL continue to require a shared session.

#### Scenario: A verified app grant reaches an Android Worker that has no shared terminal

- **WHEN** a verified caller requests app installation with a current wildcard Control grant with Install apps
- **THEN** the Android Worker can be discovered and the request is routed without a target session. Terminal reads continue to require a shared session.

[Source](../../../internal/hub/workers/master_calls.go) · [TestVerifiedAppInstallOnEmptyAndroidWorker](../../../internal/hub/workers/master_app_install_test.go)

<!-- transition {"id":"hub-access.android-app-grant","from":"hub.online","to":"hub.online","actor":"worker","event":"install-on-empty-android","outcome":"routed","stay":"Device admission leaves terminal sharing in force.","expect":{"appInstallRouted":true,"unsharedTerminalRead":false},"source":["code:internal/hub/workers/master_calls.go","op:app_install"],"paths":["internal/hub/store/session_grant_bound.go"],"test":"internal/hub/workers/master_app_install_test.go::TestVerifiedAppInstallOnEmptyAndroidWorker","via":["test"],"logs":[],"noLog":"The fixture observes routing and terminal refusal; it does not install an application."} -->

#### Scenario: An app status is decided again before it is answered

- **WHEN** a verified caller's app_install_status succeeds on the Android Worker after its Install apps flag was cleared
- **THEN** the Hub decides the status again on the current authority, at the scope chosen at admission, and refuses the answer; app installs and cancels keep the decision of their final admission.

[Source](../../../internal/hub/workers/master_calls.go) · [TestVerifiedAppStatusIsDecidedAgainAtReply](../../../internal/hub/workers/master_app_install_test.go)

<!-- transition {"id":"hub-access.android-app-status-recheck","from":"hub.online","to":"hub.online","actor":"worker","event":"app-status-reply","outcome":"refused","stay":"The status answer is withheld; nothing changes on the device.","expect":{"statusWithFlag":true,"statusAfterFlagCleared":false},"source":["code:internal/hub/workers/master_calls.go","op:app_install_status"],"paths":["internal/hub/workers/route.go"],"test":"internal/hub/workers/master_app_install_test.go::TestVerifiedAppStatusIsDecidedAgainAtReply","via":["test"],"logs":[],"noLog":"The fixture gates the reply and reads the call's answer."} -->
