## ADDED Requirements

### Requirement: Save a desktop as a Hub-hosted desktop Worker

The owner's direct browser session SHALL save a desktop definition (address, user name, domain, size, generated name) as a desktop Worker with a fixed owner, also while unreachable, idempotently under the client's save key. The Hub MUST NOT store any password or credential digest. A live save SHALL commit only with the transfer of the live desktop its key names, under a fresh lease ID without its shares or receipts.

#### Scenario: Save an unreachable desktop without a connection attempt

- **WHEN** an administrator saves a desktop whose server cannot be reached and then asks the Hub to review it
- **THEN** the desktop Worker is listed with sign_in_needed, the review reports unreachable, no connection is attempted with a credential, and a repeated save with the same key returns the same desktop Worker

[Source](../../../../../../internal/hub/server/rdp_saved.go) · [TestRDPDesktopWorkerSaveWhileUnreachable](../../../../../../internal/hub/server/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.save-offline","from":"rdp.workbench","to":"rdp.saved","actor":"administrator","event":"save-desktop","outcome":"saved-unreachable","expect":{"state":"unreachable","credentialAttempts":0,"registrations":1},"source":["code:internal/hub/server/rdp_saved.go","op:rdp_manage","migration:hub/0072_rdp_desktop_workers"],"test":"internal/hub/server/rdp_desktop_test.go::TestRDPDesktopWorkerSaveWhileUnreachable","via":["test"],"logs":["rdp.save@hub-audit"],"paths":["internal/hub/store/rdp_desktops.go","internal/hub/server/rdp_connect.go","internal/ops/rdp.go"]} -->

#### Scenario: Generate one valid name per saved desktop

- **WHEN** the same owner saves the same host twice, an IPv6 address with a port, or a host whose name an enrolled Worker of the owner already uses, or retries a save with the same key
- **THEN** each desktop Worker gets a distinct valid Worker name, a retry creates no second registration, a different definition under the same key is refused, and the tables have no column that could hold a credential

[Source](../../../../../../internal/hub/store/rdp_desktops.go) · [TestRDPDesktopSaveIsIdempotentAndNamed](../../../../../../internal/hub/store/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.save-name","from":"rdp.workbench","to":"rdp.saved","actor":"administrator","event":"save-desktop","outcome":"named","expect":{"sameHostDistinct":true,"ipv6NameValid":true,"secretColumns":0},"source":["code:internal/hub/store/rdp_desktops.go","migration:hub/0072_rdp_desktop_workers","op:rdp_manage"],"test":"internal/hub/store/rdp_desktop_test.go::TestRDPDesktopSaveIsIdempotentAndNamed","via":["test"],"logs":[],"paths":["internal/hub/store/worker_names.go","internal/hub/server/rdp_saved.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs."} -->

#### Scenario: Save a live desktop in one action

- **WHEN** the owner chooses Save as Worker on a live desktop opened from this browser, possibly twice after a lost answer
- **THEN** the running connection belongs to one new desktop Worker under a fresh desktop ID with the retained user name, no password is asked, live shares do not carry over, and the lease stays up after the browser sign-in ends

[Source](../../../../../../internal/hub/server/rdp_saved.go) · [TestRDPDesktopWorkerLiveSaveIsOneAction](../../../../../../internal/hub/server/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.save-live","from":"rdp.connected","to":"rdp.saved-online","actor":"administrator","event":"save-live-desktop","outcome":"promoted","expect":{"newConnection":false,"freshDesktopID":true,"sharesCarried":false,"survivesBrowserSignOut":true},"source":["code:internal/hub/server/rdp_saved.go","op:rdp_manage","op:rdp_observe"],"test":"internal/hub/server/rdp_desktop_test.go::TestRDPDesktopWorkerLiveSaveIsOneAction","via":["test"],"logs":["rdp.save@hub-audit"],"paths":["internal/hub/server/rdp_access.go","internal/hub/server/rdp_effects.go","internal/hub/store/rdp_desktops.go"]} -->

#### Scenario: Save from the connection form without sending a password

- **WHEN** the administrator fills the New connection form and chooses Save as Worker
- **THEN** the save request carries the address, user name, domain and size but no password; when a password was entered, the credential-free review of the saved desktop follows and the password is sent only with its connect

[Source](../../../../../../internal/hub/web/static/rdp.js) · [TestRDPScripts](../../../../../../internal/hub/web/page_rdp_test.go)

<!-- transition {"id":"rdp-desktops.save-form","from":"rdp.workbench","to":"rdp.saved","actor":"browser","event":"save-desktop","outcome":"credential-free","expect":{"passwordInSave":false,"inspectHasPassword":false},"source":["code:internal/hub/web/static/rdp.js","web:GET /rdp","op:rdp_manage"],"test":"internal/hub/web/page_rdp_test.go::TestRDPScripts","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/rdp.html","internal/hub/web/testdata/rdp_test.js"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs."} -->

#### Scenario: Commit a live save only with its transfer

- **WHEN** the owner saves a live desktop while an admitted effect keeps its effect lane busy, then retries with the same save key
- **THEN** the first request commits no definition and keeps the live desktop, and the retry saves one desktop Worker and transfers the lease

[Source](../../../../../../internal/hub/server/rdp_saved.go) · [TestRDPDesktopLiveSaveIsAllOrNothing](../../../../../../internal/hub/server/rdp_desktop_fix_test.go)

<!-- transition {"id":"rdp-desktops.save-live-atomic","from":"rdp.connected","to":"rdp.connected","actor":"administrator","event":"save-live-desktop","outcome":"not-transferred","expect":{"definitionCommitted":false,"liveDesktopKept":true,"retrySameKey":true},"source":["code:internal/hub/server/rdp_saved.go","op:rdp_manage"],"test":"internal/hub/server/rdp_desktop_fix_test.go::TestRDPDesktopLiveSaveIsAllOrNothing","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_access.go","internal/hub/store/rdp_desktops.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

### Requirement: Run a saved desktop under its own lease and lifecycle

A saved desktop's lease SHALL belong to the desktop, not the signing browser, valid only while its definition revision and owner authority generation are unchanged and the owner is an active administrator. Demotion, deactivation or a credential change SHALL advance the generation for good. Publication (replacing the old lease at once), promotion, pause, delete and trust changes SHALL share one fence rechecking review, slot, revision, authority and pin. Nothing SHALL reconnect automatically.

#### Scenario: Fence the lease on owner demotion with a surviving user role

- **WHEN** the owner's administrator role is removed while a user role remains, and later restored
- **THEN** the authority generation advances, the lease is no longer current, a granted Worker's next call is refused, and the restored role does not revive the old lease

[Source](../../../../../../internal/hub/store/rdp_desktops.go) · [TestRDPDesktopOwnerAuthorityIsFenced](../../../../../../internal/hub/store/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-authority","from":"rdp.saved-online","to":"rdp.saved","actor":"hub","event":"check-owner-authority","outcome":"fenced","expect":{"demotedCurrent":false,"repromotedRevived":false,"reassignmentAccepted":false},"source":["code:internal/hub/store/rdp_desktops.go","migration:hub/0072_rdp_desktop_workers","op:rdp_manage"],"test":"internal/hub/store/rdp_desktop_test.go::TestRDPDesktopOwnerAuthorityIsFenced","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_access.go","internal/hub/store/rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs."} -->

#### Scenario: Delete a desktop during its opening attempt

- **WHEN** the owner deletes a saved desktop while its sign-in waits for the server, then pauses another signed-in desktop, then the owner is demoted, and the Hub restarts
- **THEN** the deleted desktop releases no password and gets no lease, the paused one is retired and shows offline, the demoted owner's desktop serves no Worker, and after the restart the desktop shows sign_in_needed with no connection attempt

[Source](../../../../../../internal/hub/server/rdp_saved.go) · [TestRDPDesktopLifecycleAndAuthorityFences](../../../../../../internal/hub/server/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-lifecycle","from":"rdp.saved-online","to":"rdp.saved","actor":"administrator","event":"delete-or-pause","outcome":"withdrawn","expect":{"passwordReleased":false,"leaseAfterDelete":0,"reconnectAfterRestart":0},"source":["code:internal/hub/server/rdp_saved.go","op:rdp_manage","migration:hub/0072_rdp_desktop_workers"],"test":"internal/hub/server/rdp_desktop_test.go::TestRDPDesktopLifecycleAndAuthorityFences","via":["test"],"logs":["rdp.delete@hub-audit","rdp.pause@hub-audit"],"paths":["internal/hub/server/rdp_connect.go","internal/hub/server/rdp_access.go","internal/hub/store/rdp_desktops.go"]} -->

#### Scenario: Keep deletions and revocations through a restore

- **WHEN** a database copy taken while a desktop grant existed is restored after that grant was revoked and another desktop was deleted
- **THEN** the withdrawal list removes the revoked grant and the deleted desktop again at start, and the restored Hub reopens nothing

[Source](../../../../../../internal/hub/store/withdrawals.go) · [TestRDPDesktopGrantRules](../../../../../../internal/hub/store/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-restore","from":"rdp.saved","to":"rdp.saved","actor":"hub","event":"restore-database","outcome":"withdrawals-kept","expect":{"revokedGrantRevived":false,"deletedDesktopRevived":false},"source":["code:internal/hub/store/withdrawals.go","migration:hub/0072_rdp_desktop_workers"],"test":"internal/hub/store/rdp_desktop_test.go::TestRDPDesktopGrantRules","via":["test"],"logs":[],"paths":["internal/hub/store/rdp_desktops.go","internal/hub/server/mod_store.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep grants ended by a source reassignment through a restore

- **WHEN** a desktop grant's source Worker is reassigned, or its owner's credentials change, and an older database copy holding the grant is restored
- **THEN** the end of each grant is in the withdrawal list (written with the reassignment, back-filled from the audit at start) and the restored Hub does not revive it

[Source](../../../../../../internal/hub/store/withdrawals.go) · [TestRDPDesktopGrantEndedBySourceReassignmentStaysEnded](../../../../../../internal/hub/store/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-restore-source","from":"rdp.saved","to":"rdp.saved","actor":"hub","event":"restore-database","outcome":"source-ends-kept","expect":{"reassignedGrantRevived":false,"endsJournaled":true},"source":["code:internal/hub/store/withdrawals.go","migration:hub/0072_rdp_desktop_workers"],"test":"internal/hub/store/rdp_desktop_test.go::TestRDPDesktopGrantEndedBySourceReassignmentStaysEnded","via":["test"],"logs":[],"paths":["internal/hub/store/trust.go","internal/hub/store/rdp_desktops.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

### Requirement: Grant durable desktop access to one approved Worker

The owner's direct browser session, rechecked in the write transaction, SHALL grant one approved Worker View or Control with separate clipboard read and write choices that default off. Other authorities, session scope, Everyone and desktop sources MUST be refused. Grants SHALL survive reconnects. Admission MUST bind to the exact grant (both for a copy), the chosen source enrollment, owner authority and lease, rechecked at dispatch and reply and audited; revocation MUST stop pending work.

#### Scenario: Drive two saved desktops from two Workers at once

- **WHEN** two saved desktops are granted to two different source Workers and both drive their desktop concurrently, one Worker then drives both, and the two Workers share one desktop
- **THEN** each Worker lists only its own desktop with worker_id and worker_name, observes and controls it in parallel, cannot reach the other, one Worker drives two desktops at once, and two Workers on one desktop take turns through the writer lane

[Source](../../../../../../internal/hub/server/rdp_access.go) · [TestRDPDesktopWorkersRunInParallel](../../../../../../internal/hub/server/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-parallel","from":"rdp.saved-online","to":"rdp.saved-online","actor":"worker","event":"call-desktop","outcome":"parallel","expect":{"crossDesktopWrites":0,"secondWriterError":"writer_busy"},"source":["code:internal/hub/server/rdp_access.go","op:rdp_list","op:rdp_observe","op:rdp_input","feature:rdp.forward.v1"],"test":"internal/hub/server/rdp_desktop_test.go::TestRDPDesktopWorkersRunInParallel","via":["test","worker"],"logs":[],"paths":["internal/hub/server/rdp_effects.go","internal/hub/server/mod_rdp.go","internal/hub/store/rdp_desktops.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep clipboard read and write separate from control

- **WHEN** a Worker has Control without clipboard, then View with clipboard read, then Control with clipboard write only
- **THEN** control types but neither reads nor offers clipboard text, read-only access reads but cannot offer, write-only access offers but cannot read, and clipboard write without Control is refused

[Source](../../../../../../internal/hub/server/rdp_effects.go) · [TestRDPDesktopClipboardNeedsItsOwnGrant](../../../../../../internal/hub/server/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-clipboard","from":"rdp.saved-online","to":"rdp.saved-online","actor":"worker","event":"use-clipboard","outcome":"separately-granted","expect":{"controlReadsClipboard":false,"readOnlyOffers":false,"writeOnlyReads":false},"source":["code:internal/hub/server/rdp_effects.go","op:rdp_clipboard_get","op:rdp_clipboard_set","op:rdp_manage"],"test":"internal/hub/server/rdp_desktop_test.go::TestRDPDesktopClipboardNeedsItsOwnGrant","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_access.go","internal/hub/store/rdp_desktops.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Drain pending work when a desktop grant is revoked

- **WHEN** a grant is revoked or replaced while an observation waits, while a clipboard copy reads its source, and while a write waits for the effect lane
- **THEN** no pixels, clipboard text or input are delivered under the old grant, an admitted transfer finishes before the revocation returns, the next call is refused, another desktop keeps working without reconnect, a reconnect keeps the grant, and the audit names the grant without content

[Source](../../../../../../internal/hub/server/rdp_saved.go) · [TestRDPDesktopGrantRevocationDrainsPendingWork](../../../../../../internal/hub/server/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-revoke","from":"rdp.saved-online","to":"rdp.saved-online","actor":"administrator","event":"revoke-grant","outcome":"drained","expect":{"oldGrantDelivered":false,"otherDesktopAffected":false,"grantAfterReconnect":true},"source":["code:internal/hub/server/rdp_saved.go","op:rdp_manage","op:rdp_observe","op:rdp_input","op:rdp_clipboard_copy"],"test":"internal/hub/server/rdp_desktop_test.go::TestRDPDesktopGrantRevocationDrainsPendingWork","via":["test"],"logs":["rdp.grant@hub-audit","rdp.revoke@hub-audit"],"paths":["internal/hub/server/rdp_effects.go","internal/hub/server/rdp_access.go","internal/hub/server/rdp_drag.go"],"stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Refuse desktop management by any other authority

- **WHEN** a Worker, another administrator, an act-as browser session or a request naming the desktop itself as the source tries to grant, pause, delete or inspect a saved desktop
- **THEN** each is refused with not_found or forbidden and the desktop, its grants and its leases are unchanged

[Source](../../../../../../internal/hub/server/rdp_saved.go) · [TestRDPDesktopManagementRefusesOtherAuthorities](../../../../../../internal/hub/server/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-refused","from":"rdp.saved","to":"rdp.saved","actor":"caller","event":"manage-desktop","outcome":"refused","expect":{"foreignAdminChanged":false,"actAsWidened":false,"desktopSource":false},"source":["code:internal/hub/server/rdp_saved.go","op:rdp_manage"],"test":"internal/hub/server/rdp_desktop_test.go::TestRDPDesktopManagementRefusesOtherAuthorities","via":["test"],"logs":[],"paths":["internal/hub/store/rdp_desktops.go","internal/hub/server/mod_rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

### Requirement: List a desktop Worker without terminal Worker authority

A saved desktop SHALL be listed to its owner's own browser session on the Workers page and in workers_list with kind desktop, online false and an additive desktop state (online, offline, sign_in_needed, review_certificate, unreachable). It MUST NOT be a row of the enrolled Worker table, so handshake, enrollment, reassignment, policy and access maps, key bindings, session grants, usage, retention, updates and enrolled-Worker pages never see it; a real Worker beside it keeps its map and retention.

#### Scenario: Show a desktop Worker apart from enrolled Workers

- **WHEN** the owner opens the Workers list with enrolled Workers and desktop Workers
- **THEN** desktop Workers appear in their own section with their state and a link to RDP Desktops, without New session, Forget or Update, and do not change the Worker counts

[Source](../../../../../../internal/hub/web/desktop_workers.go) · [TestWorkersListShowsDesktopWorkersApart](../../../../../../internal/hub/web/desktop_workers_test.go)

<!-- transition {"id":"rdp-desktops.saved-inventory","from":"hub.signed-in","to":"hub.signed-in","actor":"administrator","event":"open-workers","outcome":"desktop-listed","expect":{"newSessionOffered":false,"workerCountChanged":false},"source":["code:internal/hub/web/desktop_workers.go","web:GET /workers","op:workers_list"],"test":"internal/hub/web/desktop_workers_test.go::TestWorkersListShowsDesktopWorkersApart","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/_lists.html","internal/hub/web/page_sessions.go","internal/hub/server/rdp_saved.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep a real Worker's boundaries unchanged beside desktop rows

- **WHEN** desktop Workers with grants exist next to an approved enrolled Worker
- **THEN** the routing inventory, the access map and the retention candidates contain the enrolled Worker and no desktop, and a desktop has no Worker last-seen time

[Source](../../../../../../internal/hub/store/rdp_desktops.go) · [TestRDPDesktopsStayOutOfWorkerBoundaries](../../../../../../internal/hub/store/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-boundaries","from":"rdp.saved","to":"rdp.saved","actor":"hub","event":"read-worker-inventory","outcome":"excluded","expect":{"desktopInAccessMap":false,"desktopRetentionCandidate":false,"realWorkerListed":true},"source":["code:internal/hub/store/rdp_desktops.go","migration:hub/0072_rdp_desktop_workers"],"test":"internal/hub/store/rdp_desktop_test.go::TestRDPDesktopsStayOutOfWorkerBoundaries","via":["test"],"logs":[],"paths":["internal/hub/store/access_map_read.go","internal/hub/store/worker_last_seen.go","internal/hub/store/workers_list.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

## MODIFIED Requirements

### Requirement: Keep active desktop content bound to its current leases

Only the creating administrator browser session SHALL manage an unsaved live desktop; the owner's direct browser session manages a saved desktop. An enrolled Worker MUST have a current explicit grant for that desktop. View, control and clipboard permissions SHALL be evaluated separately. The Hub MUST recheck relevant browser authority, enrollment and the exact delegation revision before returning content or dispatching an effect. Closing the desktop ends its transient grants and receipts.

#### Scenario: Refuse callers without the administrator browser authority

- **WHEN** an ordinary browser user or a signed-in request without the administrator’s matching CSRF header tries to use desktop management
- **THEN** the Hub withholds the management operation. Only an administrator can open its page

[Source](../../../../../../internal/hub/server/mod_rdp.go) · [TestRDPDesktopBrowserBoundary](../../../../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.browser-boundary","from":"hub.signed-in","to":"hub.signed-in","actor":"caller","event":"open-rdp","outcome":"denied","expect":{"memberStatus":403,"noCSRFStatus":403},"source":["code:internal/hub/server/mod_rdp.go","web:GET /rdp","op:rdp_manage","http:/api/v1/ops/{name}"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopBrowserBoundary","via":["test","api"],"logs":[],"paths":["internal/hub/web/page_rdp.go","internal/hub/api/dispatch.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Require an active browser sign-in

- **WHEN** a caller without a valid browser session submits a desktop management operation
- **THEN** the Hub returns unauthenticated and there is no connection or trust change

[Source](../../../../../../internal/hub/server/mod_rdp.go) · [TestRDPDesktopBrowserBoundary](../../../../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.unauthenticated","from":"rdp.anonymous","to":"rdp.anonymous","actor":"caller","event":"manage-rdp","outcome":"unauthenticated","expect":{"httpStatus":401},"source":["code:internal/hub/server/mod_rdp.go","op:rdp_manage","http:/api/v1/ops/{name}"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopBrowserBoundary","via":["test","api"],"logs":[],"paths":["internal/hub/web/page_rdp.go","internal/hub/api/dispatch.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","entry":true,"stay":"An administrator must sign in as themselves before using desktop management."} -->

#### Scenario: Keep a live desktop tied to its creating browser session

- **WHEN** the same administrator signs in from a second browser session and requests the private desktop created by the first session
- **THEN** the Hub treats the desktop as unavailable to the second session

[Source](../../../../../../internal/hub/server/rdp_access.go) · [TestRDPDesktopLoopback](../../../../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.owner-session","from":"rdp.connected","to":"rdp.connected","actor":"administrator","event":"observe-other-session","outcome":"not-found","expect":{"error":"not_found","imageReturned":false},"source":["code:internal/hub/server/rdp_access.go","op:rdp_observe","http:/api/v1/ops/{name}"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","api"],"logs":[],"paths":["internal/hub/server/mod_rdp.go","internal/hub/store/rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Close access when the creating sign-in is no longer current

- **WHEN** the administrator’s session expires, enters act-as, or the account requires a password change
- **THEN** that browser session no longer authorizes desktop use

[Source](../../../../../../internal/hub/store/rdp.go) · [TestRDPActiveChecksCurrentAdminSession](../../../../../../internal/hub/store/rdp_test.go)

<!-- transition {"id":"rdp-desktops.owner-expiry","from":"rdp.connected","to":"rdp.connected","actor":"hub","event":"check-owner-session","outcome":"inactive","expect":{"expiredActive":false,"actAsActive":false,"mustChangeActive":false},"source":["code:internal/hub/store/rdp.go","op:rdp_manage","op:rdp_list"],"test":"internal/hub/store/rdp_test.go::TestRDPActiveChecksCurrentAdminSession","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_access.go","internal/hub/server/mod_rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep automatic observations from refreshing the owner sign-in

- **WHEN** the Hub browser polls the desktop list or live graphics without operator input
- **THEN** the reads are marked as background and do not extend the session idle lifetime. Deliberate actions use their own authorization

[Source](../../../../../../internal/hub/web/static/rdp.js) · [TestRDPScripts](../../../../../../internal/hub/web/page_rdp_test.go)

<!-- transition {"id":"rdp-desktops.poll-idle","from":"rdp.connected","to":"rdp.connected","actor":"browser","event":"poll","outcome":"background","expect":{"listBackground":true,"observeBackground":true,"workerListBackground":true,"connectBackground":false},"source":["code:internal/hub/web/static/rdp.js","web:GET /rdp","op:rdp_list","op:rdp_observe"],"test":"internal/hub/web/page_rdp_test.go::TestRDPScripts","via":["test","browser"],"logs":[],"paths":["internal/hub/web/static/rdp-screen.js","internal/hub/web/page_login.go","internal/hub/auth/session/middleware.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Grant one enrolled Worker a defined desktop permission

- **WHEN** the owning administrator grants view or control on a desktop and makes a separate clipboard choice
- **THEN** an approved Worker can discover and use the granted desktop, while a second Worker without that grant cannot use it

[Source](../../../../../../internal/hub/server/rdp_connect.go) · [TestRDPDesktopLoopback](../../../../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.delegate","from":"rdp.connected","to":"rdp.shared","actor":"administrator","event":"share","outcome":"granted","expect":{"grantedDesktopCount":1,"unsharedError":"not_found"},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage","op:rdp_list","op:rdp_observe","feature:rdp.forward.v1"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","worker","api"],"logs":["rdp.share@hub-audit"],"paths":["internal/hub/server/rdp_access.go","internal/hub/server/mod_rdp.go","internal/hub/web/static/rdp.js"]} -->

#### Scenario: Keep clipboard permission separate from the screen

- **WHEN** a Worker with view-only access and no clipboard grant requests clipboard text
- **THEN** the Hub denies the read without returning clipboard contents

[Source](../../../../../../internal/hub/server/rdp_effects.go) · [TestRDPContentRechecksAuthority](../../../../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.no-implicit-clipboard","from":"rdp.shared","to":"rdp.shared","actor":"worker","event":"read-clipboard","outcome":"denied","expect":{"implicitClipboardGrant":false},"source":["code:internal/hub/server/rdp_effects.go","op:rdp_clipboard_get","op:rdp_manage"],"test":"internal/hub/server/rdp_test.go::TestRDPContentRechecksAuthority","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_access.go","internal/hub/server/mod_rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Recheck after reading graphics or clipboard data

- **WHEN** a grant is revoked and recreated while an observation waits, an enrolled owner is deactivated during a clipboard read, or the owning browser session expires
- **THEN** the pending result contains no pixels or clipboard text and the former grant does not revive after ownership or account changes

[Source](../../../../../../internal/hub/server/rdp_effects.go) · [TestRDPContentRechecksAuthority](../../../../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.late-content-fence","from":"rdp.shared","to":"rdp.shared","actor":"hub","event":"return-content","outcome":"withdrawn","expect":{"oldReplyReleased":false,"disabledPrincipalReceivedText":false,"oldGrantRevived":false},"source":["code:internal/hub/server/rdp_effects.go","op:rdp_observe","op:rdp_clipboard_get","op:rdp_manage"],"test":"internal/hub/server/rdp_test.go::TestRDPContentRechecksAuthority","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_access.go","internal/hub/store/rdp.go","internal/desktop/process.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Withdraw control while retaining selected viewing access

- **WHEN** the owner downgrades a control grant to view and removes clipboard permission
- **THEN** the Worker’s following input and clipboard requests are refused and the observation stays unchanged

[Source](../../../../../../internal/hub/server/rdp_effects.go) · [TestRDPDesktopLoopback](../../../../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.downgrade","from":"rdp.shared","to":"rdp.shared","actor":"administrator","event":"share","outcome":"downgraded","expect":{"inputError":"forbidden","clipboardError":"forbidden","imageChanged":false},"source":["code:internal/hub/server/rdp_effects.go","op:rdp_manage","op:rdp_input","op:rdp_clipboard_get"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","worker","api"],"logs":[],"paths":["internal/hub/server/rdp_connect.go","internal/hub/server/rdp_access.go","internal/desktop/canvas/canvas.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Revoke the Worker grant

- **WHEN** the owner removes a Worker’s grant
- **THEN** the Worker no longer lists or observes that desktop

[Source](../../../../../../internal/hub/server/rdp_connect.go) · [TestRDPDesktopLoopback](../../../../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.revoke","from":"rdp.shared","to":"rdp.connected","actor":"administrator","event":"share","outcome":"revoked","expect":{"revokedListCount":0,"observeError":"not_found"},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage","op:rdp_list","op:rdp_observe"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","worker","api"],"logs":["rdp.share@hub-audit"],"paths":["internal/hub/server/rdp_access.go","internal/hub/server/mod_rdp.go"]} -->

#### Scenario: Disconnect one desktop and end its grants

- **WHEN** the owner disconnects a live desktop
- **THEN** the Hub closes the connection and Workers that could see it receive not_found on further requests

[Source](../../../../../../internal/hub/server/rdp_access.go) · [TestRDPDesktopLoopback](../../../../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.disconnect","from":"rdp.shared","to":"rdp.closed","actor":"administrator","event":"disconnect","outcome":"closed","expect":{"workerObserveError":"not_found","certificateStillPinned":true},"source":["code:internal/hub/server/rdp_access.go","op:rdp_manage","op:rdp_observe"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","worker","api"],"logs":["rdp.disconnect@hub-audit"],"paths":["internal/hub/server/rdp_connect.go","internal/hub/server/mod_rdp.go","internal/desktop/process.go"],"end":true} -->
