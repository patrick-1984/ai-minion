# Hub Session Access Specification

## Purpose

The Hub authorizes people, scoped API keys and Worker sessions over explicitly selected resources. Session grants represent cross-Worker reach with an authority, a revision and a source identity.

## Requirements

### Requirement: Create and edit grants with live authority

A browser session SHALL be required to create, edit, approve or bind a grant. Owners may grant across their own approved Workers. A live administrator role is required for cross-owner and Everyone grants. The Hub SHALL validate scope and current authority in the write transaction, and compare the current revision for updates.

#### Scenario: Create an active grant between Workers of one owner

- **WHEN** a browser user owns both approved Workers and creates a View grant between them
- **THEN** the stored grant is active with owner authority and a nonzero revision

[Source](../../../internal/hub/api/h_grants.go) · [TestGrantOwnerCreatesBetweenOwnWorkersAndOthersSeeNothing](../../../internal/hub/api/h_grants_test.go)

<!-- transition {"id":"hub-session-access.owner-create","from":"hub.signed-in","to":"hub-session-access.grant-active","actor":"browser-user","event":"create-grant","outcome":"created","requires":["created","forbidden","unapproved"],"expect":{"authority":"owner","state":"active","level":"view","revisionPresent":true},"source":["code:internal/hub/api/h_grants.go","op:grant_set","hub:grants","migration:hub/0032_session_grant"],"paths":["internal/hub/store/session_grant.go"],"test":"internal/hub/api/h_grants_test.go::TestGrantOwnerCreatesBetweenOwnWorkersAndOthersSeeNothing","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Refuse creation across different owners by a regular user

- **WHEN** a regular user tries to grant from their Worker to another person’s Worker
- **THEN** the Hub returns forbidden and persists zero grant rows

[Source](../../../internal/hub/api/h_grants.go) · [TestGrantBetweenUsersTakesAnAdministrator](../../../internal/hub/api/h_grants_test.go)

<!-- transition {"id":"hub-session-access.cross-owner-refused","from":"hub.signed-in","to":"hub-session-access.grant-absent","actor":"browser-user","event":"create-grant","outcome":"forbidden","end":true,"expect":{"status":403,"grantRows":0},"source":["code:internal/hub/api/h_grants.go","op:grant_set"],"paths":["internal/hub/store/session_grant.go"],"test":"internal/hub/api/h_grants_test.go::TestGrantBetweenUsersTakesAnAdministrator","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Require approved Workers as grant endpoints

- **WHEN** a proposed source or target Worker is still pending approval
- **THEN** grant creation is refused and approved endpoints remain required

[Source](../../../internal/hub/api/h_grants.go) · [TestGrantUnapprovedWorkerIsRefused](../../../internal/hub/api/h_grants_test.go)

<!-- transition {"id":"hub-session-access.pending-refused","from":"hub.signed-in","to":"hub-session-access.grant-absent","actor":"browser-user","event":"create-grant","outcome":"unapproved","end":true,"expect":{"grantCreated":false},"source":["code:internal/hub/api/h_grants.go","op:grant_set"],"paths":["internal/hub/store/session_grant.go"],"test":"internal/hub/api/h_grants_test.go::TestGrantUnapprovedWorkerIsRefused","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Record administrator authority for cross-owner grants

- **WHEN** an administrator creates a grant between Workers owned by two different people
- **THEN** the grant is recorded under that administrator’s authority

[Source](../../../internal/hub/api/h_grants.go) · [TestGrantBetweenUsersTakesAnAdministrator](../../../internal/hub/api/h_grants_test.go)

<!-- transition {"id":"hub-session-access.admin-create","from":"hub.signed-in","to":"hub-session-access.grant-active","actor":"administrator","event":"create-grant","outcome":"created","expect":{"authority":"admin","actorRecorded":true},"source":["code:internal/hub/api/h_grants.go","op:grant_set"],"paths":["internal/hub/store/session_grant.go"],"test":"internal/hub/api/h_grants_test.go::TestGrantBetweenUsersTakesAnAdministrator","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Save scoped multi-target grants together

- **WHEN** an authorized administrator selects multiple targets and submits the Add access form
- **THEN** the form saves the selected grants through the real handler with their selected scopes and permissions

[Source](../../../internal/hub/web/page_access_grants.go) · [TestGrantAddManyTargetsInstallAndEveryoneThroughTheRealHandler](../../../internal/hub/web/page_access_grants_real_test.go)

<!-- transition {"id":"hub-session-access.bulk-create","from":"hub.signed-in","to":"hub-session-access.grant-active","actor":"administrator","event":"save-access-form","outcome":"created","expect":{"multipleGrants":true,"selectedPermissionsPersisted":true},"source":["code:internal/hub/web/page_access_grants.go","op:grant_set","web:GET /access","web:GET /access/grants","web:POST /access/grants/{action}"],"paths":["internal/hub/api/h_grants.go","internal/hub/store/session_grant.go"],"test":"internal/hub/web/page_access_grants_real_test.go::TestGrantAddManyTargetsInstallAndEveryoneThroughTheRealHandler","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Refuse stale edits using the displayed revision

- **WHEN** the grant changed before another authorized edit arrives with an old revision
- **THEN** the Hub returns conflict and the previous revision remains current

[Source](../../../internal/hub/api/h_grants.go) · [TestGrantOwnerCreatesBetweenOwnWorkersAndOthersSeeNothing](../../../internal/hub/api/h_grants_test.go)

<!-- transition {"id":"hub-session-access.update-conflict","from":"hub-session-access.grant-active","to":"hub-session-access.grant-active","actor":"browser-user","event":"edit-grant","outcome":"conflict","stay":"Reload the grant before applying the intended change.","requires":["conflict","updated"],"expect":{"code":"conflict","staleWriteCommitted":false},"source":["code:internal/hub/api/h_grants.go","op:grant_set"],"paths":["internal/hub/store/session_grant.go"],"test":"internal/hub/api/h_grants_test.go::TestGrantOwnerCreatesBetweenOwnWorkersAndOthersSeeNothing","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Advance the revision on an authorized edit

- **WHEN** the owner requests a higher grant level with the current revision
- **THEN** the Hub stores the new level and increments the grant revision

[Source](../../../internal/hub/api/h_grants.go) · [TestGrantOwnerCreatesBetweenOwnWorkersAndOthersSeeNothing](../../../internal/hub/api/h_grants_test.go)

<!-- transition {"id":"hub-session-access.update","from":"hub-session-access.grant-active","to":"hub-session-access.grant-active","actor":"browser-user","event":"edit-grant","outcome":"updated","stay":"Subsequent grant decisions use the new revision.","expect":{"level":"control","revisionAdvanced":true},"source":["code:internal/hub/api/h_grants.go","op:grant_set"],"paths":["internal/hub/store/session_grant.go"],"test":"internal/hub/api/h_grants_test.go::TestGrantOwnerCreatesBetweenOwnWorkersAndOthersSeeNothing","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Keep grant reach bounded to the chosen caller and capabilities

The Hub SHALL distinguish a session name asserted by its Worker from a grant bound to one live, prepared terminal incarnation. Grant levels and optional pipe, command-shell, file and app permissions SHALL be evaluated independently where applicable. A grant SHALL remain subject to the receiver’s feature and sharing rules.

#### Scenario: Bind to the live prepared source terminal

- **WHEN** the grant owner requests binding with the current revision and a live prepared terminal
- **THEN** the grant becomes verified, persists the source incarnation and renews the source connection’s lease view

[Source](../../../internal/hub/api/h_grant_bind.go) · [TestGrantBindAndUnbindWithConflicts](../../../internal/hub/api/h_grant_bind_test.go)

<!-- transition {"id":"hub-session-access.tie","from":"hub-session-access.grant-active","to":"hub-session-access.grant-bound","actor":"browser-user","event":"bind","outcome":"verified","requires":["verified","conflict"],"expect":{"sourceProof":"verified","incarnationStored":true,"revisionAdvanced":true},"source":["code:internal/hub/api/h_grant_bind.go","op:grant_bind","hub:grant_bind","migration:hub/0045_grant_source_scope"],"paths":["internal/hub/store/session_grant_bound.go"],"test":"internal/hub/api/h_grant_bind_test.go::TestGrantBindAndUnbindWithConflicts","via":["test"],"logs":["grant.bind@audit"]} -->

#### Scenario: Keep the claimed grant when no prepared terminal is active

- **WHEN** the owner asks to bind to a source that is not running a prepared terminal
- **THEN** the Hub returns conflict without changing the existing grant

[Source](../../../internal/hub/api/h_grant_bind.go) · [TestGrantBindAndUnbindWithConflicts](../../../internal/hub/api/h_grant_bind_test.go)

<!-- transition {"id":"hub-session-access.tie-missing","from":"hub-session-access.grant-active","to":"hub-session-access.grant-active","actor":"browser-user","event":"bind","outcome":"conflict","stay":"Prepare a terminal or keep the claimed source.","expect":{"code":"conflict","grantChanged":false},"source":["code:internal/hub/api/h_grant_bind.go","op:grant_bind"],"paths":["internal/hub/store/session_grant_bound.go"],"test":"internal/hub/api/h_grant_bind_test.go::TestGrantBindAndUnbindWithConflicts","via":["test"],"logs":["grant.bind@audit"]} -->

#### Scenario: Return a bound grant to a claimed source

- **WHEN** the owner unties the grant with the current revision
- **THEN** the Hub advances the revision and the response reports the claimed source proof

[Source](../../../internal/hub/api/h_grant_bind.go) · [TestGrantBindAndUnbindWithConflicts](../../../internal/hub/api/h_grant_bind_test.go)

<!-- transition {"id":"hub-session-access.untie","from":"hub-session-access.grant-bound","to":"hub-session-access.grant-active","actor":"browser-user","event":"unbind","outcome":"claimed","expect":{"sourceProof":"claimed","revisionAdvanced":true},"source":["code:internal/hub/api/h_grant_bind.go","op:grant_bind"],"paths":["internal/hub/store/session_grant_bound.go"],"test":"internal/hub/api/h_grant_bind_test.go::TestGrantBindAndUnbindWithConflicts","via":["test"],"logs":["grant.unbind@audit"]} -->

#### Scenario: Keep the Pipe box narrower than Control

- **WHEN** a grant editor tries to add Pipe to a grant with an ineligible level, source, binding or actor
- **THEN** only the eligible administrator operation on a named and untied Control source stores Pipe

[Source](../../../internal/hub/api/h_grants.go) · [TestGrantSetPipeBox](../../../internal/hub/api/h_grants_pipe_test.go)

<!-- transition {"id":"hub-session-access.pipe-box","from":"hub-session-access.grant-active","to":"hub-session-access.grant-active","actor":"administrator","event":"set-pipe-box","outcome":"guarded","stay":"Use the valid Control grant for a target covered by its Pipe box.","expect":{"validPipeStored":true,"ineligiblePipeStored":false},"source":["code:internal/hub/api/h_grants.go","op:grant_set"],"paths":["internal/hub/store/session_grant.go"],"test":"internal/hub/api/h_grants_pipe_test.go::TestGrantSetPipeBox","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Allow a bound Message grant to send an agent-only prompt

- **WHEN** a verified terminal submits a prompt to a target with its feature advertised and an active Message grant
- **THEN** the result is delivered, the write audit names the grant and one use is counted

[Source](../../../internal/hub/workers/master_calls.go) · [TestVerifiedPromptNamesItsGrantAndCountsItsUse](../../../internal/hub/workers/final_admission_test.go)

<!-- transition {"id":"hub-session-access.prompt","from":"hub-session-access.grant-bound","to":"hub-session-access.grant-bound","actor":"worker-session","event":"verified-call","outcome":"delivered","stay":"The same live terminal can make another independently authorized call.","requires":["delivered","target-replaced"],"expect":{"outcome":"delivered","grantAuditPresent":true,"grantUses":1},"source":["code:internal/hub/workers/master_calls.go","op:send_text","hub:bound_master"],"paths":["internal/hub/workers/grant_use.go"],"test":"internal/hub/workers/final_admission_test.go::TestVerifiedPromptNamesItsGrantAndCountsItsUse","via":["test"],"logs":["send_text@audit"]} -->

#### Scenario: Fence a bound call if the target terminal was replaced

- **WHEN** the target restarts and a different terminal takes the original name before the call opens
- **THEN** the old grant cannot open a stream to that replacement terminal

[Source](../../../internal/hub/workers/master_calls.go) · [TestVerifiedGrantDoesNotReachTheReplacementOfItsTarget](../../../internal/hub/workers/final_admission_test.go)

<!-- transition {"id":"hub-session-access.replacement-target","from":"hub-session-access.grant-bound","to":"hub-session-access.grant-call-ended","actor":"worker-session","event":"verified-call","outcome":"target-replaced","end":true,"expect":{"targetStreamOpened":false},"source":["code:internal/hub/workers/master_calls.go"],"paths":["internal/hub/workers/final_admission_test.go"],"test":"internal/hub/workers/final_admission_test.go::TestVerifiedGrantDoesNotReachTheReplacementOfItsTarget","via":["test"],"logs":[],"noLog":"The test checks the final route fence before any target operation is sent."} -->

#### Scenario: Enforce submitted agent prompts on the Message path

- **WHEN** a source only has Message and its target advertises agent-only sends
- **THEN** the routed prompt includes the agent guard and submit behavior matching Message authority

[Source](../../../internal/hub/workers/callserver.go) · [TestSessionGrantMessageSubmitIsSetByTheHub](../../../internal/hub/workers/session_grant_gate_test.go)

<!-- transition {"id":"hub-session-access.message-submit","from":"hub-session-access.grant-active","to":"hub-session-access.grant-call-open","actor":"worker-session","event":"claimed-call","outcome":"message","requires":["message","expired"],"expect":{"agentOnly":true,"submit":true},"source":["code:internal/hub/workers/callserver.go","op:send_text","feature:send_text.agent_only","migration:hub/0040_grant_command_shell"],"paths":["internal/hub/workers/session_control_calls.go"],"test":"internal/hub/workers/session_grant_gate_test.go::TestSessionGrantMessageSubmitIsSetByTheHub","via":["test"],"logs":[],"noLog":"The probe checks the forwarded prompt envelope. Grant use auditing is exercised separately."} -->

#### Scenario: Refuse when the grant expires during stream opening

- **WHEN** the grant expires after planning and before any request frame reaches the Worker
- **THEN** the Hub returns forbidden and transmits zero frames on the target stream

[Source](../../../internal/hub/workers/callserver.go) · [TestSessionGrantExpiredBeforeDispatchIsRefused](../../../internal/hub/workers/session_grant_gate_test.go)

<!-- transition {"id":"hub-session-access.expiry-before-write","from":"hub-session-access.grant-active","to":"hub-session-access.grant-call-ended","actor":"worker-session","event":"claimed-call","outcome":"expired","end":true,"expect":{"code":"forbidden","framesWritten":0},"source":["code:internal/hub/workers/callserver.go"],"paths":["internal/hub/workers/route.go"],"test":"internal/hub/workers/session_grant_gate_test.go::TestSessionGrantExpiredBeforeDispatchIsRefused","via":["test"],"logs":[],"noLog":"The tests assert the final work fence and confirm no target action was dispatched."} -->

#### Scenario: End a running grant call at its recheck after expiry

- **WHEN** a previously valid read continues past the grant expiry
- **THEN** the recheck cancels it with forbidden

[Source](../../../internal/hub/workers/callserver.go) · [TestSessionGrantExpiryEndsARunningCall](../../../internal/hub/workers/session_grant_gate_test.go)

<!-- transition {"id":"hub-session-access.expiry-in-flight","from":"hub-session-access.grant-call-open","to":"hub-session-access.grant-call-ended","actor":"hub","event":"recheck-grant","outcome":"expired","end":true,"expect":{"code":"forbidden","callCancelled":true},"source":["code:internal/hub/workers/callserver.go"],"test":"internal/hub/workers/session_grant_gate_test.go::TestSessionGrantExpiryEndsARunningCall","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Withdraw effective reach on current facts

Loss of authority, terminal replacement, end of sharing and Worker removal or reassignment SHALL withdraw the affected reach. A suspended grant SHALL require a fresh authorized approval. A grant revoke SHALL check current revision and the caller’s scoped authority.

#### Scenario: Suspend grants that depended on a demoted administrator

- **WHEN** the administrator on whose authority a cross-owner grant rests loses that role
- **THEN** the persisted grant is suspended and an ordinary user cannot reapprove it

[Source](../../../internal/hub/store/session_grant.go) · [TestGrantApproveAfterTheGrantorWasDemoted](../../../internal/hub/api/h_grants_test.go)

<!-- transition {"id":"hub-session-access.suspend","from":"hub-session-access.grant-active","to":"hub-session-access.grant-suspended","actor":"hub","event":"role-lost","outcome":"suspended","expect":{"suspended":true,"ordinaryApprovalStatus":403},"source":["code:internal/hub/store/session_grant.go"],"paths":["internal/hub/api/h_grants.go"],"test":"internal/hub/api/h_grants_test.go::TestGrantApproveAfterTheGrantorWasDemoted","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Restore a suspended grant by authorized approval

- **WHEN** a current administrator approves a suspended grant using its current revision
- **THEN** the response marks it active and records the new administrator as the grantor

[Source](../../../internal/hub/api/h_grants.go) · [TestGrantApproveAfterTheGrantorWasDemoted](../../../internal/hub/api/h_grants_test.go)

<!-- transition {"id":"hub-session-access.reapprove","from":"hub-session-access.grant-suspended","to":"hub-session-access.grant-active","actor":"administrator","event":"approve","outcome":"restored","expect":{"status":200,"suspended":false,"grantorChanged":true},"source":["code:internal/hub/api/h_grants.go","op:grant_approve"],"paths":["internal/hub/store/session_grant.go"],"test":"internal/hub/api/h_grants_test.go::TestGrantApproveAfterTheGrantorWasDemoted","via":["test"],"logs":["grant.approve@audit"]} -->

#### Scenario: Allow revocation by an API key scoped to an applicable Worker

- **WHEN** an API key with the required scope on a Worker of the grant requests revocation with the current revision
- **THEN** the grant is removed and a key restricted to an unrelated Worker is refused

[Source](../../../internal/hub/api/h_grants.go) · [TestGrantRevokeByScopedKeyAndRefusals](../../../internal/hub/api/h_grants_test.go)

<!-- transition {"id":"hub-session-access.revoke","from":"hub-session-access.grant-active","to":"hub-session-access.grant-revoked","actor":"api-key","event":"revoke","outcome":"removed","end":true,"expect":{"validStatus":200,"unrelatedKeyRevokedGrant":false,"grantRemoved":true},"source":["code:internal/hub/api/h_grants.go","op:grant_revoke","cli:grant_revoke"],"paths":["internal/hub/store/session_grant.go"],"test":"internal/hub/api/h_grants_test.go::TestGrantRevokeByScopedKeyAndRefusals","via":["test"],"logs":["grant.revoke@audit"]} -->

#### Scenario: Protect session names across grant ownership boundaries

- **WHEN** a non-admin grant viewer owns one Worker of a grant across two owners
- **THEN** the Hub masks the other owner’s named session while retaining the visible grant identifier and effective level

[Source](../../../internal/hub/api/h_grants.go) · [TestGrantListMasksTheOtherOwnersSessionName](../../../internal/hub/api/h_grants_test.go)

<!-- transition {"id":"hub-session-access.mask","from":"hub-session-access.grant-active","to":"hub-session-access.grant-active","actor":"browser-user","event":"list-grants","outcome":"masked","stay":"The viewer can inspect visible facts without gaining authority to edit the other side.","expect":{"otherSideMasked":true,"grantIdVisible":true,"levelVisible":true},"source":["code:internal/hub/api/h_grants.go","op:grant_list","cli:grant_list","web:GET /access/grants"],"test":"internal/hub/api/h_grants_test.go::TestGrantListMasksTheOtherOwnersSessionName","via":["test"],"logs":[],"noLog":"Grant listing is read-only."} -->

#### Scenario: Show each covering grant and its effect

- **WHEN** an authorized viewer asks why a particular source can reach a target
- **THEN** the response lists every applicable covering grant and supports explaining the effective decision

[Source](../../../internal/hub/api/h_access.go) · [TestAccessExplainListsEveryCoveringGrant](../../../internal/hub/api/h_access_unify_test.go)

<!-- transition {"id":"hub-session-access.explain","from":"hub-session-access.grant-active","to":"hub-session-access.grant-active","actor":"browser-user","event":"explain","outcome":"shown","stay":"The caller can compare the current evidence and inspect or revoke an authorized grant.","expect":{"allCoveringGrantsListed":true},"source":["code:internal/hub/api/h_access.go","op:access_explain","cli:access_explain","web:GET /access/why"],"paths":["internal/hub/store/session_grant.go"],"test":"internal/hub/api/h_access_unify_test.go::TestAccessExplainListsEveryCoveringGrant","via":["test"],"logs":[],"noLog":"Explanation reads current effective reach without changing policy."} -->

#### Scenario: Convert old nominations and acceptances at Hub startup

- **WHEN** the Hub starts with a database that still contains the legacy control model
- **THEN** conversion produces the equivalent grants before normal serving and finishes the schema upgrade

[Source](../../../internal/hub/accessconv/start.go) · [TestHubStartConvertsTheMasterSessions](../../../internal/hub/server/mod_store_convert_test.go)

<!-- transition {"id":"hub-session-access.converted","from":"hub-session-access.legacy-database","to":"hub.ready","actor":"hub","event":"start-conversion","outcome":"converted","entry":true,"requires":["converted","refused"],"expect":{"legacyConverted":true,"grantRowsPresent":true},"source":["code:internal/hub/accessconv/start.go","migration:hub/0024_session_control","migration:hub/0053_access_unify"],"paths":["internal/hub/store/access_convert.go","internal/hub/store/migrations/0054_access_removal.sql"],"test":"internal/hub/server/mod_store_convert_test.go::TestHubStartConvertsTheMasterSessions","via":["test"],"logs":["grant.create@audit"]} -->

#### Scenario: Refuse deferred startup with an unconverted access database

- **WHEN** startup requests legacy conversion deferral while the obsolete schema still needs conversion
- **THEN** startup fails before normal routes serve and the pending conversion remains available for a correctly configured startup

[Source](../../../internal/hub/accessconv/start.go) · [TestHubStartRefusesADeferredConversion](../../../internal/hub/server/mod_store_convert_test.go)

<!-- transition {"id":"hub-session-access.defer-unconverted","from":"hub-session-access.legacy-database","to":"hub-session-access.conversion-blocked","actor":"hub","event":"start-conversion","outcome":"refused","end":true,"expect":{"started":false},"source":["code:internal/hub/accessconv/start.go","migration:hub/0054_access_removal","setting:access_conversion"],"paths":["internal/hub/server/mod_store.go"],"test":"internal/hub/server/mod_store_convert_test.go::TestHubStartRefusesADeferredConversion","via":["test"],"logs":[],"noLog":"No grant rows are converted because the startup guard rejects the deferral."} -->
