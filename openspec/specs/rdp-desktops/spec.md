# RDP Desktops Specification

## Purpose

An administrator opens a certificate-bound RDP desktop from the Hub and can give an enrolled Worker limited access to its visible pixels, input and text clipboard. Each observation, effect and grant belongs to one live connection.

## Requirements

### Requirement: Review the exact RDP server before authenticating

A current administrator browser session SHALL review the endpoint without credentials. The Hub MUST bind the subsequent login to that browser session, the current trust decision, the reviewed numeric route and the exact TLS leaf fingerprint. It SHALL preserve a saved network-level authentication requirement.

#### Scenario: Open the desktop work area

- **WHEN** a signed-in administrator opens RDP Desktops
- **THEN** the Hub serves the viewer and connection controls in the current browser session

[Source](../../../internal/hub/web/page_rdp.go) · [TestRDPPage](../../../internal/hub/web/page_rdp_test.go)

<!-- transition {"id":"rdp-desktops.enter","from":"hub.signed-in","to":"rdp.workbench","actor":"administrator","event":"open-rdp","outcome":"visible","expect":{"httpStatus":200,"visible":true},"source":["code:internal/hub/web/page_rdp.go","web:GET /rdp","hub:web","hub:rdp"],"test":"internal/hub/web/page_rdp_test.go::TestRDPPage","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/rdp.html","internal/hub/web/static/rdp.js","internal/hub/server/mod_rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs."} -->

#### Scenario: Normalize a host and port

- **WHEN** an administrator enters a hostname, IPv4 address or IPv6 address and an optional port
- **THEN** the Hub normalizes the endpoint, defaults the port to 3389 and accepts a username with a single domain declaration

[Source](../../../internal/hub/server/rdp_connect.go) · [TestRDPEndpointAndLogin](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.endpoint","from":"rdp.workbench","to":"rdp.workbench","actor":"administrator","event":"address","outcome":"normalized","expect":{"defaultPort":3389,"domainPreserved":true},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage","http:/api/v1/ops/{name}"],"test":"internal/hub/server/rdp_test.go::TestRDPEndpointAndLogin","via":["test"],"logs":[],"paths":["internal/desktop/rdpclient/client.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Refuse addresses outside the endpoint form

- **WHEN** a destination is empty, a URL, a user-qualified or malformed address, a link-local address, or has an invalid port or zone
- **THEN** the Hub rejects the endpoint before a login or routing attempt

[Source](../../../internal/hub/server/rdp_connect.go) · [TestRDPEndpointAndLogin](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.endpoint-refused","from":"rdp.workbench","to":"rdp.workbench","actor":"administrator","event":"address","outcome":"invalid","expect":{"accepted":false},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage","http:/api/v1/ops/{name}"],"test":"internal/hub/server/rdp_test.go::TestRDPEndpointAndLogin","via":["test"],"logs":[],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Preview the server certificate without credentials

- **WHEN** the administrator starts a connection to a server with a self-signed leaf
- **THEN** the Hub reports the endpoint, full SHA-256 leaf fingerprint, certificate facts and an expiring trust challenge. The browser asks for approval before submitting login credentials

[Source](../../../internal/hub/server/rdp_connect.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.review","from":"rdp.workbench","to":"rdp.review","actor":"administrator","event":"inspect","outcome":"trust-required","expect":{"state":"trust_required","fullFingerprint":true},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage","http:/api/v1/ops/{name}","web:GET /rdp"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","api"],"logs":[],"paths":["internal/desktop/rdpclient/peer.go","internal/hub/web/static/rdp.js","internal/hub/web/templates/rdp.html"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs."} -->

#### Scenario: Keep credentials out of the preview request

- **WHEN** the browser submits the connection form for a new server
- **THEN** the initial POST contains the address and inspect action. Password and username are only sent after a ready or explicitly approved review

[Source](../../../internal/hub/web/static/rdp.js) · [TestRDPScripts](../../../internal/hub/web/page_rdp_test.go)

<!-- transition {"id":"rdp-desktops.preview-request","from":"rdp.review","to":"rdp.review","actor":"administrator","event":"inspect-request","outcome":"credential-free","expect":{"action":"inspect","passwordSent":false,"usernameSent":false},"source":["code:internal/hub/web/static/rdp.js","op:rdp_manage","web:GET /rdp"],"test":"internal/hub/web/page_rdp_test.go::TestRDPScripts","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/rdp.html","internal/ops/rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep TLS identity and numeric routing distinct

- **WHEN** the inspected host has a name and a resolved numeric destination
- **THEN** the RDP client dials the pinned numeric host and port while checking the advertised certificate against the original endpoint

[Source](../../../internal/desktop/rdpclient/client.go) · [TestRDPNumericRouteKeepsCertificateEndpoint](../../../internal/desktop/rdpclient/client_test.go)

<!-- transition {"id":"rdp-desktops.numeric-route","from":"rdp.review","to":"rdp.review","actor":"hub","event":"resolve-inspection","outcome":"numeric-route","expect":{"routeIsNumeric":true,"certificateNamePreserved":true},"source":["code:internal/desktop/rdpclient/client.go","op:rdp_manage"],"test":"internal/desktop/rdpclient/client_test.go::TestRDPNumericRouteKeepsCertificateEndpoint","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_connect.go","internal/desktop/rdpclient/peer.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Connect after explicit certificate approval

- **WHEN** the same administrator confirms the displayed fingerprint and supplies an ordinary login
- **THEN** the Hub saves the reviewed leaf and opens an isolated TLS or NLA connection with its own desktop identity

[Source](../../../internal/hub/server/rdp_connect.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.approve","from":"rdp.review","to":"rdp.connected","actor":"administrator","event":"connect","outcome":"connected","expect":{"state":"connected","pinSaved":true,"desktopOwner":true},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage","http:/api/v1/ops/{name}"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","api"],"logs":["rdp.trust@hub-audit","rdp.connect@hub-audit"],"paths":["internal/hub/store/rdp.go","internal/desktop/process.go","internal/desktop/rdpclient/client.go"],"requires":["connected","unapproved","stale"]} -->

#### Scenario: Withhold sign-in when approval is missing

- **WHEN** the administrator attempts to connect to the reviewed untrusted server without approving its leaf
- **THEN** the Hub returns trust_required without authenticating or creating a desktop

[Source](../../../internal/hub/server/rdp_connect.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.unapproved","from":"rdp.review","to":"rdp.review","actor":"administrator","event":"connect","outcome":"unapproved","expect":{"reason":"trust_required","authenticated":false,"activeDesktops":0},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage","http:/api/v1/ops/{name}"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","api"],"logs":[],"paths":["internal/desktop/process.go","internal/hub/store/rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","requires":["connected","unapproved","stale"],"stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Refuse a stale or borrowed server review

- **WHEN** a challenge expires, has already been consumed, is used from another browser session or no longer identifies the current reviewed trust revision
- **THEN** the Hub rejects the request and a fresh review is required

[Source](../../../internal/hub/server/rdp_connect.go) · [TestRDPPinConfirmationRotationAndExpiry](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.stale-challenge","from":"rdp.review","to":"rdp.review","actor":"administrator","event":"connect","outcome":"stale","expect":{"staleAccepted":false,"crossSessionAccepted":false},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage"],"test":"internal/hub/server/rdp_test.go::TestRDPPinConfirmationRotationAndExpiry","via":["test"],"logs":[],"paths":["internal/hub/store/rdp.go","internal/ops/rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","requires":["connected","unapproved","stale"],"stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Reuse a matching saved certificate

- **WHEN** the owner inspects the same endpoint and the required security mode and leaf fingerprint still match
- **THEN** the Hub reports ready and accepts an ordinary login without asking for a second trust decision

[Source](../../../internal/hub/server/rdp_connect.go) · [TestRDPPinConfirmationRotationAndExpiry](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.match","from":"rdp.connected","to":"rdp.review","actor":"administrator","event":"inspect-again","outcome":"ready","expect":{"state":"ready","pinRevisionChanges":0},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage","migration:hub/0067_rdp_pins"],"test":"internal/hub/server/rdp_test.go::TestRDPPinConfirmationRotationAndExpiry","via":["test"],"logs":[],"paths":["internal/hub/store/rdp.go","internal/hub/web/static/rdp.js"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs."} -->

#### Scenario: Retain the saved decision through Hub storage restart

- **WHEN** the Hub closes and reopens its database after an owner has approved a leaf
- **THEN** the exact pin remains available to that owner and remains hidden from other owners

[Source](../../../internal/hub/store/rdp.go) · [TestRDPPinSurvivesRestartWithAuditAndOwnerFences](../../../internal/hub/store/rdp_test.go)

<!-- transition {"id":"rdp-desktops.reopen-trust","from":"rdp.review","to":"rdp.review","actor":"hub","event":"restart-pin-store","outcome":"retained","expect":{"ownerPinCount":1,"otherOwnerPinCount":0},"source":["code:internal/hub/store/rdp.go","migration:hub/0067_rdp_pins"],"test":"internal/hub/store/rdp_test.go::TestRDPPinSurvivesRestartWithAuditAndOwnerFences","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_connect.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Review a replacement leaf even when it passes normal verification

- **WHEN** the server presents a different leaf for an already pinned endpoint
- **THEN** the Hub reports certificate_changed and the old and new fingerprints. Explicit replacement ends connections made with the old pin

[Source](../../../internal/hub/server/rdp_connect.go) · [TestRDPPinConfirmationRotationAndExpiry](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.changed-certificate","from":"rdp.connected","to":"rdp.review","actor":"administrator","event":"inspect-replacement","outcome":"certificate-changed","expect":{"state":"certificate_changed","oldConnectionRetired":true,"verifiedLeafBypassesReview":false},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage","migration:hub/0067_rdp_pins"],"test":"internal/hub/server/rdp_test.go::TestRDPPinConfirmationRotationAndExpiry","via":["test"],"logs":[],"paths":["internal/hub/web/templates/rdp.html","internal/hub/web/static/rdp.js","internal/hub/store/rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs."} -->

#### Scenario: Keep the reviewed network-level authentication requirement

- **WHEN** an already pinned server previously negotiated network-level authentication and now offers only TLS
- **THEN** the Hub refuses that connection instead of quietly weakening its saved security mode

[Source](../../../internal/hub/server/rdp_connect.go) · [TestRDPPinConfirmationRotationAndExpiry](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.security-downgrade","from":"rdp.review","to":"rdp.review","actor":"hub","event":"inspect-security","outcome":"downgrade-refused","expect":{"nlaToTlsAccepted":false},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage","migration:hub/0067_rdp_pins"],"test":"internal/hub/server/rdp_test.go::TestRDPPinConfirmationRotationAndExpiry","via":["test"],"logs":[],"paths":["internal/hub/store/rdp.go","internal/desktop/rdpclient/client.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Forget the specified current certificate

- **WHEN** an owner explicitly removes the current fingerprint for an endpoint
- **THEN** the Hub removes the pin, closes its affected connections and invalidates outstanding handshakes. A stale fingerprint leaves newer trust in place

[Source](../../../internal/hub/server/rdp_connect.go) · [TestRDPPinConfirmationRotationAndExpiry](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.forget","from":"rdp.connected","to":"rdp.closed","actor":"administrator","event":"forget","outcome":"withdrawn","expect":{"remainingPins":0,"staleForgetAccepted":false,"affectedConnections":0},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage","migration:hub/0067_rdp_pins"],"test":"internal/hub/server/rdp_test.go::TestRDPPinConfirmationRotationAndExpiry","via":["test"],"logs":["rdp.untrust@hub-audit"],"paths":["internal/hub/store/rdp.go","internal/desktop/process.go"],"end":true} -->

#### Scenario: Keep trust and its audit decision atomic

- **WHEN** the Hub cannot record the audit event for a new pin
- **THEN** the stored pin remains unchanged and another owner cannot authorize the change

[Source](../../../internal/hub/store/rdp.go) · [TestRDPPinSurvivesRestartWithAuditAndOwnerFences](../../../internal/hub/store/rdp_test.go)

<!-- transition {"id":"rdp-desktops.pin-audit","from":"rdp.review","to":"rdp.review","actor":"hub","event":"commit-trust","outcome":"audit-refused","expect":{"unauditedPinCommitted":false},"source":["code:internal/hub/store/rdp.go","migration:hub/0067_rdp_pins","op:rdp_manage"],"test":"internal/hub/store/rdp_test.go::TestRDPPinSurvivesRestartWithAuditAndOwnerFences","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_connect.go"],"noLog":"The transaction and stored pin are observed after an injected audit failure.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Withhold the password on a changed live TLS socket

- **WHEN** the live peer does not match the reviewed leaf fingerprint
- **THEN** the isolated RDP client returns certificate_changed without asking for the password

[Source](../../../internal/desktop/rdpclient/client.go) · [TestLoopbackDesktop](../../../internal/desktop/rdpclient/client_test.go)

<!-- transition {"id":"rdp-desktops.peer-before-password","from":"rdp.review","to":"rdp.review","actor":"rdp-client","event":"verify-live-peer","outcome":"certificate-changed","expect":{"error":"certificate_changed","passwordRequests":0},"source":["code:internal/desktop/rdpclient/client.go","op:rdp_manage"],"test":"internal/desktop/rdpclient/client_test.go::TestLoopbackDesktop","via":["test","api"],"logs":[],"paths":["internal/desktop/rdpclient/peer.go","internal/desktop/process.go","internal/desktop/child.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Supply credentials once to the matching pending child

- **WHEN** the verified child requests the password after checking the actual server socket and the pending browser authorization is still current
- **THEN** the Hub sends it once on the private pipe for that opening request. Canceled, mismatched and preview requests receive no password

[Source](../../../internal/desktop/process.go) · [TestRDPPasswordReleaseIsBoundToOneOpen](../../../internal/desktop/process_test.go)

<!-- transition {"id":"rdp-desktops.credential-release","from":"rdp.review","to":"rdp.review","actor":"hub","event":"supply-credential","outcome":"bound-once","expect":{"initialOpenHasPassword":false,"validCredentialFrames":1,"lateCredentialFrames":0},"source":["code:internal/desktop/process.go","cli:_rdp-worker","op:rdp_manage"],"test":"internal/desktop/process_test.go::TestRDPPasswordReleaseIsBoundToOneOpen","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_connect.go","internal/desktop/child.go","internal/desktop/rdpclient/client.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Recheck authority at the password boundary

- **WHEN** the owner signs out or withdraws trust after a login begins but before the child requests the password
- **THEN** the Hub releases no credential and publishes no desktop for the withdrawn login

[Source](../../../internal/hub/server/rdp_connect.go) · [TestRDPRevokeBeforePasswordRelease](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.revoke-handshake","from":"rdp.review","to":"rdp.review","actor":"hub","event":"supply-credential","outcome":"withdrawn","expect":{"passwordReleased":false,"activeDesktops":0},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage","migration:hub/0067_rdp_pins"],"test":"internal/hub/server/rdp_test.go::TestRDPRevokeBeforePasswordRelease","via":["test"],"logs":[],"paths":["internal/hub/store/rdp.go","internal/desktop/process.go","internal/desktop/child.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

### Requirement: Keep active desktop content bound to its current leases

Only the creating administrator browser session SHALL manage an unsaved live desktop; the owner's direct browser session manages a saved desktop. An enrolled Worker MUST have a current explicit grant for that desktop. View, control and clipboard permissions SHALL be evaluated separately. The Hub MUST recheck relevant browser authority, enrollment and the exact delegation revision before returning content or dispatching an effect. Closing the desktop ends its transient grants and receipts.

#### Scenario: Refuse callers without the administrator browser authority

- **WHEN** an ordinary browser user or a signed-in request without the administrator’s matching CSRF header tries to use desktop management
- **THEN** the Hub withholds the management operation. Only an administrator can open its page

[Source](../../../internal/hub/server/mod_rdp.go) · [TestRDPDesktopBrowserBoundary](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.browser-boundary","from":"hub.signed-in","to":"hub.signed-in","actor":"caller","event":"open-rdp","outcome":"denied","expect":{"memberStatus":403,"noCSRFStatus":403},"source":["code:internal/hub/server/mod_rdp.go","web:GET /rdp","op:rdp_manage","http:/api/v1/ops/{name}"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopBrowserBoundary","via":["test","api"],"logs":[],"paths":["internal/hub/web/page_rdp.go","internal/hub/api/dispatch.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Require an active browser sign-in

- **WHEN** a caller without a valid browser session submits a desktop management operation
- **THEN** the Hub returns unauthenticated and there is no connection or trust change

[Source](../../../internal/hub/server/mod_rdp.go) · [TestRDPDesktopBrowserBoundary](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.unauthenticated","from":"rdp.anonymous","to":"rdp.anonymous","actor":"caller","event":"manage-rdp","outcome":"unauthenticated","expect":{"httpStatus":401},"source":["code:internal/hub/server/mod_rdp.go","op:rdp_manage","http:/api/v1/ops/{name}"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopBrowserBoundary","via":["test","api"],"logs":[],"paths":["internal/hub/web/page_rdp.go","internal/hub/api/dispatch.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","entry":true,"stay":"An administrator must sign in as themselves before using desktop management."} -->

#### Scenario: Keep a live desktop tied to its creating browser session

- **WHEN** the same administrator signs in from a second browser session and requests the private desktop created by the first session
- **THEN** the Hub treats the desktop as unavailable to the second session

[Source](../../../internal/hub/server/rdp_access.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.owner-session","from":"rdp.connected","to":"rdp.connected","actor":"administrator","event":"observe-other-session","outcome":"not-found","expect":{"error":"not_found","imageReturned":false},"source":["code:internal/hub/server/rdp_access.go","op:rdp_observe","http:/api/v1/ops/{name}"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","api"],"logs":[],"paths":["internal/hub/server/mod_rdp.go","internal/hub/store/rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Close access when the creating sign-in is no longer current

- **WHEN** the administrator’s session expires, enters act-as, or the account requires a password change
- **THEN** that browser session no longer authorizes desktop use

[Source](../../../internal/hub/store/rdp.go) · [TestRDPActiveChecksCurrentAdminSession](../../../internal/hub/store/rdp_test.go)

<!-- transition {"id":"rdp-desktops.owner-expiry","from":"rdp.connected","to":"rdp.connected","actor":"hub","event":"check-owner-session","outcome":"inactive","expect":{"expiredActive":false,"actAsActive":false,"mustChangeActive":false},"source":["code:internal/hub/store/rdp.go","op:rdp_manage","op:rdp_list"],"test":"internal/hub/store/rdp_test.go::TestRDPActiveChecksCurrentAdminSession","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_access.go","internal/hub/server/mod_rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep automatic observations from refreshing the owner sign-in

- **WHEN** the Hub browser polls the desktop list or live graphics without operator input
- **THEN** the reads are marked as background and do not extend the session idle lifetime. Deliberate actions use their own authorization

[Source](../../../internal/hub/web/static/rdp.js) · [TestRDPScripts](../../../internal/hub/web/page_rdp_test.go)

<!-- transition {"id":"rdp-desktops.poll-idle","from":"rdp.connected","to":"rdp.connected","actor":"browser","event":"poll","outcome":"background","expect":{"listBackground":true,"observeBackground":true,"workerListBackground":true,"connectBackground":false},"source":["code:internal/hub/web/static/rdp.js","web:GET /rdp","op:rdp_list","op:rdp_observe"],"test":"internal/hub/web/page_rdp_test.go::TestRDPScripts","via":["test","browser"],"logs":[],"paths":["internal/hub/web/static/rdp-screen.js","internal/hub/web/page_login.go","internal/hub/auth/session/middleware.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Grant one enrolled Worker a defined desktop permission

- **WHEN** the owning administrator grants view or control on a desktop and makes a separate clipboard choice
- **THEN** an approved Worker can discover and use the granted desktop, while a second Worker without that grant cannot use it

[Source](../../../internal/hub/server/rdp_connect.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.delegate","from":"rdp.connected","to":"rdp.shared","actor":"administrator","event":"share","outcome":"granted","expect":{"grantedDesktopCount":1,"unsharedError":"not_found"},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage","op:rdp_list","op:rdp_observe","feature:rdp.forward.v1"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","worker","api"],"logs":["rdp.share@hub-audit"],"paths":["internal/hub/server/rdp_access.go","internal/hub/server/mod_rdp.go","internal/hub/web/static/rdp.js"]} -->

#### Scenario: Keep clipboard permission separate from the screen

- **WHEN** a Worker with view-only access and no clipboard grant requests clipboard text
- **THEN** the Hub denies the read without returning clipboard contents

[Source](../../../internal/hub/server/rdp_effects.go) · [TestRDPContentRechecksAuthority](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.no-implicit-clipboard","from":"rdp.shared","to":"rdp.shared","actor":"worker","event":"read-clipboard","outcome":"denied","expect":{"implicitClipboardGrant":false},"source":["code:internal/hub/server/rdp_effects.go","op:rdp_clipboard_get","op:rdp_manage"],"test":"internal/hub/server/rdp_test.go::TestRDPContentRechecksAuthority","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_access.go","internal/hub/server/mod_rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Recheck after reading graphics or clipboard data

- **WHEN** a grant is revoked and recreated while an observation waits, an enrolled owner is deactivated during a clipboard read, or the owning browser session expires
- **THEN** the pending result contains no pixels or clipboard text and the former grant does not revive after ownership or account changes

[Source](../../../internal/hub/server/rdp_effects.go) · [TestRDPContentRechecksAuthority](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.late-content-fence","from":"rdp.shared","to":"rdp.shared","actor":"hub","event":"return-content","outcome":"withdrawn","expect":{"oldReplyReleased":false,"disabledPrincipalReceivedText":false,"oldGrantRevived":false},"source":["code:internal/hub/server/rdp_effects.go","op:rdp_observe","op:rdp_clipboard_get","op:rdp_manage"],"test":"internal/hub/server/rdp_test.go::TestRDPContentRechecksAuthority","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_access.go","internal/hub/store/rdp.go","internal/desktop/process.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Withdraw control while retaining selected viewing access

- **WHEN** the owner downgrades a control grant to view and removes clipboard permission
- **THEN** the Worker’s following input and clipboard requests are refused and the observation stays unchanged

[Source](../../../internal/hub/server/rdp_effects.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.downgrade","from":"rdp.shared","to":"rdp.shared","actor":"administrator","event":"share","outcome":"downgraded","expect":{"inputError":"forbidden","clipboardError":"forbidden","imageChanged":false},"source":["code:internal/hub/server/rdp_effects.go","op:rdp_manage","op:rdp_input","op:rdp_clipboard_get"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","worker","api"],"logs":[],"paths":["internal/hub/server/rdp_connect.go","internal/hub/server/rdp_access.go","internal/desktop/canvas/canvas.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Revoke the Worker grant

- **WHEN** the owner removes a Worker’s grant
- **THEN** the Worker no longer lists or observes that desktop

[Source](../../../internal/hub/server/rdp_connect.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.revoke","from":"rdp.shared","to":"rdp.connected","actor":"administrator","event":"share","outcome":"revoked","expect":{"revokedListCount":0,"observeError":"not_found"},"source":["code:internal/hub/server/rdp_connect.go","op:rdp_manage","op:rdp_list","op:rdp_observe"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","worker","api"],"logs":["rdp.share@hub-audit"],"paths":["internal/hub/server/rdp_access.go","internal/hub/server/mod_rdp.go"]} -->

#### Scenario: Disconnect one desktop and end its grants

- **WHEN** the owner disconnects a live desktop
- **THEN** the Hub closes the connection and Workers that could see it receive not_found on further requests

[Source](../../../internal/hub/server/rdp_access.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.disconnect","from":"rdp.shared","to":"rdp.closed","actor":"administrator","event":"disconnect","outcome":"closed","expect":{"workerObserveError":"not_found","certificateStillPinned":true},"source":["code:internal/hub/server/rdp_access.go","op:rdp_manage","op:rdp_observe"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","worker","api"],"logs":["rdp.disconnect@hub-audit"],"paths":["internal/hub/server/rdp_connect.go","internal/hub/server/mod_rdp.go","internal/desktop/process.go"],"end":true} -->

### Requirement: Deliver bounded graphics with an independent viewer baseline

The Hub SHALL keep a complete framebuffer and bounded damage history per desktop. Each viewer supplies an independent baseline bound to its identity, layout, revision, region and scale. The Hub MUST return only relevant damage, a bounded keyframe or unchanged metadata. Geometry SHALL use native pixels even when image data is scaled.

#### Scenario: Open a live display with a bounded keyframe

- **WHEN** a connected desktop supplies its first image and the browser has no usable observation baseline
- **THEN** the Hub returns a keyframe with current layout, revision, native display size and an independent baseline

[Source](../../../internal/desktop/canvas/canvas.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.keyframe","from":"rdp.connected","to":"rdp.viewing","actor":"browser","event":"observe","outcome":"keyframe","expect":{"keyframe":true,"nonemptyBaseline":true,"positiveRevision":true},"source":["code:internal/desktop/canvas/canvas.go","op:rdp_observe","http:/api/v1/ops/{name}"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","api"],"logs":[],"paths":["internal/desktop/child.go","internal/desktop/canvas/encode.go","internal/hub/web/static/rdp-screen.js"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs."} -->

#### Scenario: Keep displayed pixels on an unchanged screen

- **WHEN** a viewer presents its acknowledged baseline and no pixels change in its current view during the wait
- **THEN** the response is unchanged metadata with no image, and the browser keeps the displayed pixels

[Source](../../../internal/desktop/canvas/canvas.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.idle","from":"rdp.viewing","to":"rdp.viewing","actor":"viewer","event":"observe","outcome":"unchanged","expect":{"unchanged":true,"encodedImageBytes":0,"revisionUnchanged":true},"source":["code:internal/desktop/canvas/canvas.go","op:rdp_observe","http:/api/v1/ops/{name}"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","api"],"logs":[],"paths":["internal/hub/web/static/rdp-screen.js","internal/desktop/canvas/encode.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Reduce polling work for an unchanged browser view

- **WHEN** a browser observation reports that the visible desktop area is unchanged
- **THEN** the browser increases its long-poll wait from 1200 to 5000 milliseconds while keeping the acknowledged layout, revision, baseline and crop

[Source](../../../internal/hub/web/static/rdp-screen.js) · [TestRDPScripts](../../../internal/hub/web/page_rdp_test.go)

<!-- transition {"id":"rdp-desktops.adaptive-wait","from":"rdp.viewing","to":"rdp.viewing","actor":"browser","event":"adjust-observation-wait","outcome":"idle-adapted","expect":{"activeWaitMS":1200,"idleWaitMS":5000,"baselinePreserved":true},"source":["code:internal/hub/web/static/rdp-screen.js","web:GET /rdp","op:rdp_observe"],"test":"internal/hub/web/page_rdp_test.go::TestRDPScripts","via":["test","browser"],"logs":[],"paths":["internal/desktop/canvas/canvas.go","internal/hub/web/static/rdp.js"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Update only the changed area of a live view

- **WHEN** an authorized pointer or keyboard action causes a small region of the remote desktop to change
- **THEN** the observation contains the changed graphics for the existing layout and a new observed revision

[Source](../../../internal/desktop/canvas/canvas.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.damage","from":"rdp.viewing","to":"rdp.viewing","actor":"viewer","event":"observe","outcome":"damage","expect":{"keyframe":false,"boundedDamage":true,"pixelVerified":true},"source":["code:internal/desktop/canvas/canvas.go","op:rdp_observe","op:rdp_input"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","api","worker"],"logs":[],"paths":["internal/desktop/rdpclient/client.go","internal/hub/web/static/rdp-screen.js","internal/desktop/canvas/encode.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Observe a selected native screen region

- **WHEN** the operator selects a fixed screen rectangle and begins a focused observation
- **THEN** the returned image covers only that rectangle, with its native origin and a separate baseline

[Source](../../../internal/desktop/canvas/canvas.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.focus","from":"rdp.viewing","to":"rdp.focused","actor":"viewer","event":"set-region","outcome":"keyframe","expect":{"cropBounded":true,"independentBaseline":true},"source":["code:internal/desktop/canvas/canvas.go","op:rdp_observe","web:GET /rdp"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","api"],"logs":[],"paths":["internal/hub/web/static/rdp-screen.js","internal/desktop/canvas/encode.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs."} -->

#### Scenario: Map a displayed point to the remote desktop

- **WHEN** the focused screen image is scaled in the browser and the operator uses the enabled pointer controls
- **THEN** the browser maps the position into the absolute native pixels of the crop and clamps the edges

[Source](../../../internal/hub/web/static/rdp-screen.js) · [TestRDPScripts](../../../internal/hub/web/page_rdp_test.go)

<!-- transition {"id":"rdp-desktops.focus-offset","from":"rdp.focused","to":"rdp.focused","actor":"browser","event":"map-pointer","outcome":"native-position","expect":{"zoomAdjusted":true,"cropOffsetApplied":true,"edgeClamped":true},"source":["code:internal/hub/web/static/rdp-screen.js","web:GET /rdp","op:rdp_observe","op:rdp_input"],"test":"internal/hub/web/page_rdp_test.go::TestRDPScripts","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/rdp.html"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Ignore changes outside a focused view

- **WHEN** only pixels outside an active crop change during an observation
- **THEN** the crop reports no pixels for that change and can advance the acknowledgement safely

[Source](../../../internal/desktop/canvas/canvas.go) · [TestCanvasObserveWaitsOnlyForRelevantChanges](../../../internal/desktop/canvas/canvas_test.go)

<!-- transition {"id":"rdp-desktops.focus-outside-change","from":"rdp.focused","to":"rdp.focused","actor":"viewer","event":"observe","outcome":"outside-view","expect":{"unrelatedDamageReturned":false,"waitHonorsCrop":true},"source":["code:internal/desktop/canvas/canvas.go","op:rdp_observe"],"test":"internal/desktop/canvas/canvas_test.go::TestCanvasObserveWaitsOnlyForRelevantChanges","via":["test"],"logs":[],"paths":["internal/desktop/canvas/encode.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Reset a crop after the remote layout changes

- **WHEN** a viewer presents a crop from a different display layout
- **THEN** the Hub reports reset and new geometry without returning old pixels. The browser returns to the full desktop and allows a new selection

[Source](../../../internal/desktop/canvas/canvas.go) · [TestCanvasResetsLayoutAndRebasesStaleObservers](../../../internal/desktop/canvas/canvas_test.go)

<!-- transition {"id":"rdp-desktops.resize","from":"rdp.focused","to":"rdp.viewing","actor":"viewer","event":"observe","outcome":"layout-reset","expect":{"reset":true,"imageReturned":false},"source":["code:internal/desktop/canvas/canvas.go","op:rdp_observe","web:GET /rdp"],"test":"internal/desktop/canvas/canvas_test.go::TestCanvasResetsLayoutAndRebasesStaleObservers","via":["test"],"logs":[],"paths":["internal/hub/web/static/rdp-screen.js","internal/desktop/canvas/encode.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs."} -->

#### Scenario: Rebase stale or incomparable observations

- **WHEN** a viewer changes its rectangle or scale or supplies an unrelated, expired or future baseline
- **THEN** the Hub sends a fresh bounded keyframe for the current request without treating the incompatible acknowledgement as an incremental baseline

[Source](../../../internal/desktop/canvas/canvas.go) · [TestCanvasBaselineBoundToRevisionAreaAndScale](../../../internal/desktop/canvas/canvas_test.go)

<!-- transition {"id":"rdp-desktops.baseline","from":"rdp.viewing","to":"rdp.viewing","actor":"viewer","event":"observe","outcome":"rebased","expect":{"incompatibleBaselineForcesKeyframe":true},"source":["code:internal/desktop/canvas/canvas.go","op:rdp_observe"],"test":"internal/desktop/canvas/canvas_test.go::TestCanvasBaselineBoundToRevisionAreaAndScale","via":["test"],"logs":[],"paths":["internal/desktop/canvas/encode.go","internal/hub/web/static/rdp-screen.js"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Acknowledge rendered graphics only

- **WHEN** a browser image is decoding while the user changes views or the current observation is replaced
- **THEN** the late reply cannot paint or advance the new viewer’s acknowledgement. Current replies become acknowledged after they are decoded and drawn

[Source](../../../internal/hub/web/static/rdp-screen.js) · [TestRDPScripts](../../../internal/hub/web/page_rdp_test.go)

<!-- transition {"id":"rdp-desktops.async-paint","from":"rdp.viewing","to":"rdp.viewing","actor":"browser","event":"acknowledge-image","outcome":"paint-guarded","expect":{"ackAfterDraw":true,"lateImagePainted":false,"lateImageResizedCanvas":false},"source":["code:internal/hub/web/static/rdp-screen.js","web:GET /rdp","op:rdp_observe"],"test":"internal/hub/web/page_rdp_test.go::TestRDPScripts","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/rdp.html","internal/hub/web/static/rdp.js"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep layout and revision monotonic across concurrent reads

- **WHEN** a delayed child observation carries an earlier layout, or a status reply carries an earlier revision for the current layout
- **THEN** the process preserves the newest geometry and revision and excludes stale graphics from the reply

[Source](../../../internal/desktop/process.go) · [TestRDPChildRevisionMonotonicAcrossConcurrentObservations](../../../internal/desktop/process_test.go)

<!-- transition {"id":"rdp-desktops.stale-reply","from":"rdp.viewing","to":"rdp.viewing","actor":"hub","event":"receive-child-reply","outcome":"stale-refused","expect":{"revisionRegressed":false,"staleImageReturned":false},"source":["code:internal/desktop/process.go","cli:_rdp-worker","op:rdp_observe"],"test":"internal/desktop/process_test.go::TestRDPChildRevisionMonotonicAcrossConcurrentObservations","via":["test"],"logs":[],"paths":["internal/desktop/child.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Recheck a queued observation after resize or closure

- **WHEN** an observation waits for an encoder slot while its desktop resizes or closes
- **THEN** the Hub revalidates the observation and returns a reset or closure rather than encoding an obsolete image

[Source](../../../internal/desktop/canvas/encode.go) · [TestCanvasEncodingWaitHonorsResizeAndClose](../../../internal/desktop/canvas/canvas_test.go)

<!-- transition {"id":"rdp-desktops.encoder-recheck","from":"rdp.viewing","to":"rdp.viewing","actor":"hub","event":"obtain-encoder","outcome":"revalidated","expect":{"obsoleteImageReturned":false,"closeObserved":true},"source":["code:internal/desktop/canvas/encode.go","op:rdp_observe"],"test":"internal/desktop/canvas/canvas_test.go::TestCanvasEncodingWaitHonorsResizeAndClose","via":["test"],"logs":[],"paths":["internal/desktop/canvas/canvas.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Read display geometry without pixels

- **WHEN** an authorized caller requests metadata-only observation
- **THEN** the Hub reports the current layout, revision and geometry with no image or image baseline

[Source](../../../internal/desktop/canvas/canvas.go) · [TestCanvasValidation](../../../internal/desktop/canvas/canvas_test.go)

<!-- transition {"id":"rdp-desktops.metadata","from":"rdp.viewing","to":"rdp.viewing","actor":"viewer","event":"observe","outcome":"metadata-only","expect":{"imageReturned":false,"baselineReturned":false,"geometryAvailable":true},"source":["code:internal/desktop/canvas/canvas.go","op:rdp_observe"],"test":"internal/desktop/canvas/canvas_test.go::TestCanvasValidation","via":["test"],"logs":[],"paths":["internal/ops/rdp.go","internal/desktop/canvas/encode.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep encoded graphics inside the response budget

- **WHEN** a complex desktop image would exceed the allowed 450 KiB encoded-image payload before base64 transport encoding
- **THEN** the Hub falls back to bounded JPEG and scales when needed while retaining the original native rectangle

[Source](../../../internal/desktop/canvas/encode.go) · [TestCanvasSceneFitsImageBudget](../../../internal/desktop/canvas/canvas_test.go)

<!-- transition {"id":"rdp-desktops.image-budget","from":"rdp.viewing","to":"rdp.viewing","actor":"hub","event":"encode","outcome":"within-budget","expect":{"maxImageBytes":460800,"format":"jpeg","nativeRectanglePreserved":true},"source":["code:internal/desktop/canvas/encode.go","op:rdp_observe"],"test":"internal/desktop/canvas/canvas_test.go::TestCanvasSceneFitsImageBudget","via":["test"],"logs":[],"paths":["internal/desktop/canvas/canvas.go","internal/ops/rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Bound decoder surfaces before retaining them

- **WHEN** the remote server supplies an excessive aggregate graphics allocation across surfaces, tiles or glyphs
- **THEN** the child rejects the allocation rather than growing the retained graphics past its budget

[Source](../../../internal/desktop/rdpclient/graphics.go) · [TestRDPAggregateGraphicsBudget](../../../internal/desktop/rdpclient/client_test.go)

<!-- transition {"id":"rdp-desktops.graphics-budget","from":"rdp.viewing","to":"rdp.viewing","actor":"rdp-client","event":"retain-graphics","outcome":"budget-refused","expect":{"overflowAllocationAccepted":false},"source":["code:internal/desktop/rdpclient/graphics.go","op:rdp_observe","cli:_rdp-worker"],"test":"internal/desktop/rdpclient/client_test.go::TestRDPAggregateGraphicsBudget","via":["test"],"logs":[],"paths":["internal/desktop/rdpclient/client.go","internal/desktop/memory.go","internal/desktop/process.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Expand the viewer and keep its controls available

- **WHEN** the operator expands the browser viewer and opens its additional controls
- **THEN** the same viewer can occupy the available viewport and Escape returns to the main page after active control or selection is released

[Source](../../../internal/hub/web/static/rdp.js) · [TestRDPScripts](../../../internal/hub/web/page_rdp_test.go)

<!-- transition {"id":"rdp-desktops.view-modes","from":"rdp.viewing","to":"rdp.viewing","actor":"browser","event":"expand","outcome":"expanded","expect":{"expanded":true,"moreControlsAvailable":true,"escapeCloses":true},"source":["code:internal/hub/web/static/rdp.js","web:GET /rdp"],"test":"internal/hub/web/page_rdp_test.go::TestRDPScripts","via":["test","browser"],"logs":[],"paths":["internal/hub/web/static/rdp-screen.js","internal/hub/web/templates/rdp.html","internal/hub/web/static/rdp.css"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

### Requirement: Serialize native input and preserve its delivery outcome

The Hub SHALL serialize effects on one desktop and temporarily hold the writer lane for the acting principal. Keyboard and pointer writes MUST carry a current layout and a request identity. A drag SHALL keep its own writer and button until release, timeout or revocation. A repeated request with the same intent and current authority SHALL return the recorded outcome inside the bounded receipt lifetime. A caller MUST NOT automatically replay uncertain input.

#### Scenario: Validate native input and request bounds

- **WHEN** a caller supplies a supported physical key, Unicode text, pointer event or wheel step within the typed bounds
- **THEN** the operation accepts valid coordinates and supported input forms. Invalid keys, malformed or oversized texts, unsupported rectangles and force are rejected

[Source](../../../internal/ops/rdp.go) · [TestRDPInputAndObservationBounds](../../../internal/ops/rdp_test.go)

<!-- transition {"id":"rdp-desktops.input-bounds","from":"rdp.viewing","to":"rdp.viewing","actor":"caller","event":"validate-input","outcome":"typed","expect":{"forceAllowed":false,"invalidKeyAccepted":false,"invalidRectangleAccepted":false,"waitOverTenSecondsAccepted":false},"source":["code:internal/ops/rdp.go","op:rdp_input","op:rdp_observe"],"test":"internal/ops/rdp_test.go::TestRDPInputAndObservationBounds","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_effects.go","internal/desktop/rdpclient/input.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Make keyboard capture an explicit focused browser state

- **WHEN** the operator takes control in a live desktop viewer
- **THEN** supported deliberate keys run on the chosen desktop. Tab and Escape remain browser controls, and reserved browser shortcuts, repeats and modifier-only events do not turn into remote keys

[Source](../../../internal/hub/web/static/rdp-screen.js) · [TestRDPScripts](../../../internal/hub/web/page_rdp_test.go)

<!-- transition {"id":"rdp-desktops.keyboard-control","from":"rdp.viewing","to":"rdp.viewing","actor":"browser","event":"send-key","outcome":"focus-scoped","expect":{"escapeCapturedByRemote":false,"tabCapturedByRemote":false,"repeatForwarded":false},"source":["code:internal/hub/web/static/rdp-screen.js","web:GET /rdp","op:rdp_input"],"test":"internal/hub/web/page_rdp_test.go::TestRDPScripts","via":["test","browser"],"logs":[],"paths":["internal/hub/web/static/rdp.js","internal/hub/web/templates/rdp.html"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Deliver real keyboard, Unicode and pointer input

- **WHEN** an authorized operator sends a supported key, text, click, drag or wheel event over the desktop connection
- **THEN** the RDP server receives the corresponding event and the viewer can observe the resulting bounded graphics update

[Source](../../../internal/desktop/rdpclient/input.go) · [Loopback fixture harness](../../../test/rdp/run.sh)

<!-- transition {"id":"rdp-desktops.real-native-control","from":"rdp.viewing","to":"rdp.viewing","actor":"rdp-client","event":"send-input","outcome":"delivered","expect":{"pointerVerified":true,"keyboardVerified":true,"unicodeVerified":true,"wheelVerified":true,"dragVerified":true},"source":["code:internal/desktop/rdpclient/input.go","op:rdp_input","op:rdp_observe"],"test":"test/rdp/run.sh","via":["test","api"],"logs":[],"paths":["internal/desktop/rdpclient/client.go","internal/desktop/rdpclient/graphics.go","test/rdp/server.c"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep a pressed button bound to its original writer

- **WHEN** another principal tries to send input after the normal writer window while the first principal still holds a drag
- **THEN** the Hub reports writer_busy and the original principal can still move or release its own pointer

[Source](../../../internal/hub/server/rdp_effects.go) · [TestRDPDragReleaseAndWriterHandoff](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.drag-hold","from":"rdp.viewing","to":"rdp.viewing","actor":"hub","event":"admit-input","outcome":"held-by-original-writer","expect":{"otherWriterError":"writer_busy","originalMoveDelivered":true},"source":["code:internal/hub/server/rdp_effects.go","op:rdp_input","op:rdp_manage"],"test":"internal/hub/server/rdp_test.go::TestRDPDragReleaseAndWriterHandoff","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_drag.go","internal/hub/server/rdp_access.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Release a withdrawn or abandoned drag

- **WHEN** a grant is revoked during a drag or the drag deadline passes
- **THEN** the Hub attempts one release at the original location and geometry. A late release cannot affect a different writer and an uncertain layout ends the connection

[Source](../../../internal/hub/server/rdp_drag.go) · [TestRDPDragReleaseAndWriterHandoff](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.drag-release","from":"rdp.viewing","to":"rdp.viewing","actor":"hub","event":"finish-drag","outcome":"released-or-retired","expect":{"revocationReleaseCount":1,"timeoutReleaseCount":1,"lateReleaseDelivered":false,"retiredOnLayoutChange":true},"source":["code:internal/hub/server/rdp_drag.go","op:rdp_input","op:rdp_manage"],"test":"internal/hub/server/rdp_test.go::TestRDPDragReleaseAndWriterHandoff","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_effects.go","internal/hub/server/rdp_access.go","internal/hub/web/static/rdp-screen.js"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Release browser pointer capture on leaving control

- **WHEN** focus leaves the browser control surface or pointer capture is lost during a drag
- **THEN** the browser stops capture and binds its best-effort cleanup request to the original desktop and layout

[Source](../../../internal/hub/web/static/rdp-screen.js) · [TestRDPScripts](../../../internal/hub/web/page_rdp_test.go)

<!-- transition {"id":"rdp-desktops.browser-capture-release","from":"rdp.viewing","to":"rdp.viewing","actor":"browser","event":"leave-control","outcome":"bound-release","expect":{"releasedOriginalDesktop":true,"releasedOriginalLayout":true,"releaseCount":1},"source":["code:internal/hub/web/static/rdp-screen.js","web:GET /rdp","op:rdp_input"],"test":"internal/hub/web/page_rdp_test.go::TestRDPScripts","via":["test","browser"],"logs":[],"paths":["internal/hub/web/static/rdp.js","internal/hub/server/rdp_drag.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Preserve uncertainty and retire the affected input connection

- **WHEN** the remote input outcome is unknown after an attempted press
- **THEN** the Hub reports uncertainty and retires the affected connection so a pending button or modifier cannot leak into a later action. Other desktops remain available

[Source](../../../internal/hub/server/rdp_effects.go) · [TestRDPUnknownInputRetiresOnlyThatConnection](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.unknown-write","from":"rdp.viewing","to":"rdp.closed","actor":"hub","event":"input-receipt","outcome":"uncertain","expect":{"outcome":"unknown","attempts":1,"otherDesktopAvailable":true},"source":["code:internal/hub/server/rdp_effects.go","op:rdp_input","op:rdp_observe"],"test":"internal/hub/server/rdp_test.go::TestRDPUnknownInputRetiresOnlyThatConnection","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_drag.go","internal/hub/server/rdp_access.go","internal/desktop/process.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","end":true} -->

#### Scenario: Bind duplicate receipts to the exact effect

- **WHEN** a live writer repeats a completed request ID, changes its intent under the same ID, or presents that ID under another principal
- **THEN** the Hub returns the cached receipt only for the same current authority and intent. A conflicting request is refused without executing it

[Source](../../../internal/hub/server/rdp_effects.go) · [TestRDPDirectClipboardAndReceiptBoundaries](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.request-receipts","from":"rdp.viewing","to":"rdp.viewing","actor":"hub","event":"match-request-id","outcome":"same-intent-only","expect":{"sameRequestReplayed":false,"changedIntentAccepted":false,"crossPrincipalAccepted":false},"source":["code:internal/hub/server/rdp_effects.go","op:rdp_clipboard_copy","op:rdp_clipboard_set","op:rdp_input"],"test":"internal/hub/server/rdp_test.go::TestRDPDirectClipboardAndReceiptBoundaries","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_access.go","internal/hub/store/rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

### Requirement: Exchange Unicode clipboard text only on explicit request

The Hub SHALL require an explicit clipboard operation and the corresponding grant. A clipboard offer is a separate effect from sending paste input. The RDP client SHALL bound Unicode clipboard text to 128 KiB and refuse unavailable or stale clipboard data. Desktop-to-desktop transfer MUST recheck source and destination authority before offering text to the destination and return only the effect outcome.

#### Scenario: Read the current remote text clipboard explicitly

- **WHEN** an authorized reader requests Unicode clipboard text on a desktop with a negotiated clipboard channel
- **THEN** the Hub returns the current text and preserves its content

[Source](../../../internal/hub/server/rdp_effects.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.clipboard-get","from":"rdp.shared","to":"rdp.shared","actor":"caller","event":"read-clipboard","outcome":"read","expect":{"explicitRead":true,"unicodePreserved":true},"source":["code:internal/hub/server/rdp_effects.go","op:rdp_clipboard_get","http:/api/v1/ops/{name}","feature:rdp.forward.v1"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","worker","api"],"logs":["rdp_clipboard_get@hub-audit"],"paths":["internal/desktop/rdpclient/clipboard.go","internal/hub/server/rdp_access.go","internal/hub/server/mod_rdp.go"],"stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Offer clipboard text before the operator pastes

- **WHEN** an authorized caller sends Unicode text for the selected desktop clipboard
- **THEN** the RDP client offers that text without pressing keys or claiming that any application pasted it

[Source](../../../internal/desktop/rdpclient/clipboard.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.clipboard-offer","from":"rdp.shared","to":"rdp.shared","actor":"caller","event":"offer-clipboard","outcome":"delivered","expect":{"outcome":"delivered","exactTextVerifiedOnServer":true,"implicitPaste":false},"source":["code:internal/desktop/rdpclient/clipboard.go","op:rdp_clipboard_set","feature:rdp.forward.v1","http:/api/v1/ops/{name}"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","worker","api"],"logs":[],"paths":["internal/hub/server/rdp_effects.go","internal/hub/web/static/rdp-screen.js","internal/hub/web/static/rdp.js"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Copy text directly between two authorized desktops

- **WHEN** the caller can read the source clipboard and control the destination with clipboard permission
- **THEN** the Hub passes Unicode text directly to the destination and returns only a write receipt. A separately authorized reader can verify the destination clipboard

[Source](../../../internal/hub/server/rdp_effects.go) · [TestRDPDesktopLoopback](../../../test/e2e/rdp_desktop_linux_test.go)

<!-- transition {"id":"rdp-desktops.clipboard-transfer","from":"rdp.shared","to":"rdp.shared","actor":"caller","event":"transfer-clipboard","outcome":"delivered","expect":{"outcome":"delivered","destinationTextVerified":true,"textInReceipt":false},"source":["code:internal/hub/server/rdp_effects.go","op:rdp_clipboard_copy","op:rdp_clipboard_get","op:rdp_list"],"test":"test/e2e/rdp_desktop_linux_test.go::TestRDPDesktopLoopback","via":["test","worker","api"],"logs":[],"paths":["internal/desktop/rdpclient/clipboard.go","internal/hub/server/rdp_access.go","internal/hub/server/mod_rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Stop a transfer when source authority changes

- **WHEN** source clipboard permission is revoked after the transfer has begun but before its destination offer
- **THEN** the destination clipboard stays unchanged

[Source](../../../internal/hub/server/rdp_effects.go) · [TestRDPDirectClipboardAndReceiptBoundaries](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.clipboard-revocation","from":"rdp.shared","to":"rdp.shared","actor":"hub","event":"transfer-clipboard","outcome":"withdrawn","expect":{"destinationChanged":false},"source":["code:internal/hub/server/rdp_effects.go","op:rdp_clipboard_copy","op:rdp_manage"],"test":"internal/hub/server/rdp_test.go::TestRDPDirectClipboardAndReceiptBoundaries","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_access.go","internal/desktop/rdpclient/clipboard.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Refuse clipboard actions when the channel is unavailable

- **WHEN** the RDP server has disabled the text clipboard channel
- **THEN** the client reports clipboard_unavailable and the read or offer does not complete

[Source](../../../internal/desktop/rdpclient/clipboard.go) · [Loopback fixture harness](../../../test/rdp/run.sh)

<!-- transition {"id":"rdp-desktops.clipboard-unavailable","from":"rdp.shared","to":"rdp.shared","actor":"rdp-client","event":"exchange-clipboard","outcome":"unavailable","expect":{"clipboardAdvertised":false,"offerOutcome":"failed_not_sent","reason":"clipboard_unavailable"},"source":["code:internal/desktop/rdpclient/clipboard.go","op:rdp_clipboard_get","op:rdp_clipboard_set"],"test":"test/rdp/run.sh","via":["test"],"logs":[],"paths":["internal/desktop/rdpclient/client.go","test/rdp/server.c"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Do not substitute old text for an unavailable offer

- **WHEN** a previous clipboard text request did not produce text and a new offer later becomes available
- **THEN** the expired request returns no stale text. A separate explicit read obtains the new offer

[Source](../../../internal/desktop/rdpclient/clipboard.go) · [Loopback fixture harness](../../../test/rdp/run.sh)

<!-- transition {"id":"rdp-desktops.clipboard-stale","from":"rdp.shared","to":"rdp.shared","actor":"rdp-client","event":"read-clipboard","outcome":"fresh-offer-required","expect":{"timedOutReadReturnedText":false,"newExplicitReadVerified":true},"source":["code:internal/desktop/rdpclient/clipboard.go","op:rdp_clipboard_get"],"test":"test/rdp/run.sh","via":["test"],"logs":[],"paths":["internal/desktop/rdpclient/client.go","test/rdp/server.c"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Reject invalid Unicode clipboard arguments

- **WHEN** a caller offers invalid UTF-8, an empty value, a NUL character or more than 128 KiB, or requests a copy onto the source itself
- **THEN** the operation is refused without clipboard delivery

[Source](../../../internal/ops/rdp.go) · [TestRDPInputAndObservationBounds](../../../internal/ops/rdp_test.go)

<!-- transition {"id":"rdp-desktops.clipboard-limits","from":"rdp.shared","to":"rdp.shared","actor":"caller","event":"validate-clipboard","outcome":"invalid","expect":{"oversizeAccepted":false,"nulAccepted":false,"invalidUTF8Accepted":false,"selfCopyAccepted":false},"source":["code:internal/ops/rdp.go","op:rdp_clipboard_set","op:rdp_clipboard_copy"],"test":"internal/ops/rdp_test.go::TestRDPInputAndObservationBounds","via":["test"],"logs":[],"paths":["internal/desktop/rdpclient/clipboard.go","internal/hub/server/rdp_effects.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep clipboard transfer deliberate in the browser

- **WHEN** the person explicitly loads, edits, copies or offers text in the clipboard panel
- **THEN** the browser preserves unedited line endings in the draft and discards the panel’s temporary content when closed

[Source](../../../internal/hub/web/static/rdp.js) · [TestRDPScripts](../../../internal/hub/web/page_rdp_test.go)

<!-- transition {"id":"rdp-desktops.clipboard-browser","from":"rdp.viewing","to":"rdp.viewing","actor":"browser","event":"edit-clipboard","outcome":"transient","expect":{"rawLineEndingsPreserved":true,"draftCleared":true},"source":["code:internal/hub/web/static/rdp.js","web:GET /rdp","op:rdp_clipboard_get","op:rdp_clipboard_set"],"test":"internal/hub/web/page_rdp_test.go::TestRDPScripts","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/rdp.html"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

### Requirement: Isolate desktop processing and keep its private material out of diagnostics

The Hub SHALL run each active desktop decoder as a private child of the published executable with bounded framed requests and replies. The child MUST reject invalid messages and hold passwords only for the authorized handshake. Credentials, screenshots, clipboard text and typed input MUST be excluded from persistent trust metadata, diagnostics and the audit log. Trust changes and calls may record their authorized scope and result without recording that material.

#### Scenario: Keep the same-executable desktop child on its private transport

- **WHEN** the Hub starts certificate preview or a live connection
- **THEN** the private child receives bounded typed requests over pipe I/O, and invalid or unexpected frames do not reflect their material in replies

[Source](../../../internal/desktop/child.go) · [TestRDPChildIsStrictAndSilent](../../../internal/desktop/process_test.go)

<!-- transition {"id":"rdp-desktops.private-child","from":"rdp.review","to":"rdp.review","actor":"hub","event":"start-child","outcome":"private-pipe","expect":{"inputMarkerReflected":false},"source":["code:internal/desktop/child.go","cli:_rdp-worker","hub:rdp"],"test":"internal/desktop/process_test.go::TestRDPChildIsStrictAndSilent","via":["test"],"logs":[],"paths":["internal/desktop/process.go","internal/desktop/rdpclient/client.go"],"noLog":"The child test inspects the private error response for a synthetic input marker.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Record effects without remote content or credentials

- **WHEN** the administrator opens a desktop and a delegated Worker reads or copies clipboard text
- **THEN** audit rows exist, but the password and clipboard text do not appear in persisted audit records

[Source](../../../internal/hub/server/mod_rdp.go) · [TestRDPDirectClipboardAndReceiptBoundaries](../../../internal/hub/server/rdp_test.go)

<!-- transition {"id":"rdp-desktops.audit-content","from":"rdp.shared","to":"rdp.shared","actor":"hub","event":"record-effect","outcome":"redacted","expect":{"auditRowsPresent":true,"passwordInAudit":false,"clipboardInAudit":false},"source":["code:internal/hub/server/mod_rdp.go","op:rdp_manage","op:rdp_clipboard_copy","op:rdp_clipboard_get"],"test":"internal/hub/server/rdp_test.go::TestRDPDirectClipboardAndReceiptBoundaries","via":["test"],"logs":["rdp.connect@hub-audit","rdp_clipboard_get@hub-audit"],"paths":["internal/hub/server/rdp_effects.go","internal/hub/server/rdp_connect.go","internal/hub/store/rdp.go"],"stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Expose sign-in arguments only on the private management contract

- **WHEN** a caller tries to attach login fields to inspection or another operation
- **THEN** typed validation refuses the mismatched fields. Management remains browser-session-only and outside delegated Worker tools

[Source](../../../internal/ops/rdp.go) · [TestRDPOnlyPrivateManagementCanCarryLogin](../../../internal/ops/rdp_test.go)

<!-- transition {"id":"rdp-desktops.management-shape","from":"rdp.workbench","to":"rdp.workbench","actor":"caller","event":"validate-login-fields","outcome":"strict-shape","expect":{"inspectAllowsPassword":false,"workerManagementExposed":false},"source":["code:internal/ops/rdp.go","op:rdp_manage","http:/api/v1/ops/{name}"],"test":"internal/ops/rdp_test.go::TestRDPOnlyPrivateManagementCanCarryLogin","via":["test"],"logs":[],"paths":["internal/hub/server/mod_rdp.go","internal/ops/strict.go","internal/hub/api/dispatch.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

### Requirement: Use a private local Worker command for desktop operations

The CLI SHALL send typed desktop client operations through the enrolled local Worker. The CLI MUST keep login management in the administrator browser and accept typed text or clipboard offers from standard input. The CLI SHALL preserve raw exports when required and avoid displaying another copy of saved image data.

#### Scenario: Use the enrolled local Worker command family

- **WHEN** the operator uses the desktop list, observation, input or clipboard CLI command
- **THEN** the program uses its local Worker and does not consult the Hub API-key backend. The browser-only management operation is unavailable on the CLI

[Source](../../../internal/cli/rdp_ops.go) · [TestRDPCLIUsesLocalWorkerWithPrivateText](../../../internal/cli/rdp_ops_test.go)

<!-- transition {"id":"rdp-desktops.cli-contract","from":"rdp.shared","to":"rdp.shared","actor":"cli","event":"select-desktop-backend","outcome":"local-worker","expect":{"hubKeyRead":false,"managementCommandAvailable":false},"source":["code:internal/cli/rdp_ops.go","cli:rdp_list","cli:rdp_observe","cli:rdp_input","cli:rdp_clipboard_get","cli:rdp_clipboard_set","cli:rdp_clipboard_copy","op:rdp_list","op:rdp_observe","op:rdp_input","op:rdp_clipboard_get","op:rdp_clipboard_set","op:rdp_clipboard_copy","feature:rdp.forward.v1"],"test":"internal/cli/rdp_ops_test.go::TestRDPCLIUsesLocalWorkerWithPrivateText","via":["test"],"logs":[],"paths":["internal/cli/ops_cmds.go","internal/cli/ops_flags.go","internal/worker/agent/local_forward.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Send private Unicode text through standard input

- **WHEN** an operator supplies text for input or a clipboard offer
- **THEN** the CLI refuses a literal command-line value without echoing it, rejects invalid UTF-8 before dispatch and preserves valid input including final line breaks

[Source](../../../internal/cli/rdp_ops.go) · [TestRDPCLIUsesLocalWorkerWithPrivateText](../../../internal/cli/rdp_ops_test.go)

<!-- transition {"id":"rdp-desktops.cli-stdin","from":"rdp.shared","to":"rdp.shared","actor":"cli","event":"read-private-input","outcome":"stdin-only","expect":{"literalAccepted":false,"literalEchoed":false,"invalidUtf8Dispatched":false,"validTextPreserved":true},"source":["code:internal/cli/rdp_ops.go","cli:rdp_input","cli:rdp_clipboard_set","op:rdp_input","op:rdp_clipboard_set"],"test":"internal/cli/rdp_ops_test.go::TestRDPCLIUsesLocalWorkerWithPrivateText","via":["test"],"logs":[],"paths":["internal/ops/rdp.go","internal/cli/ops_flags.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Quote clipboard output and protect a newly created file

- **WHEN** the operator reads a clipboard containing control characters or saves the raw text to a named output file
- **THEN** terminal output escapes control characters. The explicit file contains the exact text with private creation permissions and an existing file cannot be overwritten

[Source](../../../internal/cli/rdp_ops.go) · [TestRDPCLIClipboardResultQuotingAndPrivateFile](../../../internal/cli/rdp_ops_test.go)

<!-- transition {"id":"rdp-desktops.cli-safe-clipboard","from":"rdp.shared","to":"rdp.shared","actor":"cli","event":"export-clipboard","outcome":"private-output","expect":{"terminalControlsEscaped":true,"rawFilePreserved":true,"existingFileReplaced":false},"source":["code:internal/cli/rdp_ops.go","cli:rdp_clipboard_get","op:rdp_clipboard_get"],"test":"internal/cli/rdp_ops_test.go::TestRDPCLIClipboardResultQuotingAndPrivateFile","via":["test"],"logs":[],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Save a private image without printing its payload

- **WHEN** the operator asks the CLI to save a view to an image file
- **THEN** the CLI creates the requested private file and returns the observation metadata without echoing its image bytes

[Source](../../../internal/cli/rdp_ops.go) · [TestRDPCLIObservationSavesImageWithoutEchoingPixels](../../../internal/cli/rdp_ops_test.go)

<!-- transition {"id":"rdp-desktops.cli-save-image","from":"rdp.viewing","to":"rdp.viewing","actor":"cli","event":"export-image","outcome":"metadata-only-output","expect":{"imageFileMatches":true,"stdoutHasEncodedPixels":false,"revisionPresent":true},"source":["code:internal/cli/rdp_ops.go","cli:rdp_observe","op:rdp_observe"],"test":"internal/cli/rdp_ops_test.go::TestRDPCLIObservationSavesImageWithoutEchoingPixels","via":["test"],"logs":[],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

### Requirement: Save a desktop as a Hub-hosted desktop Worker

The owner's direct browser session SHALL save a desktop definition (address, user name, domain, size, generated name) as a desktop Worker with a fixed owner, also while unreachable, idempotently under the client's save key. The Hub MUST NOT store any password or credential digest. A live save SHALL commit only with the transfer of the live desktop its key names, under a fresh lease ID without its shares or receipts.

#### Scenario: Save an unreachable desktop without a connection attempt

- **WHEN** an administrator saves a desktop whose server cannot be reached and then asks the Hub to review it
- **THEN** the desktop Worker is listed with sign_in_needed, the review reports unreachable, no connection is attempted with a credential, and a repeated save with the same key returns the same desktop Worker

[Source](../../../internal/hub/server/rdp_saved.go) · [TestRDPDesktopWorkerSaveWhileUnreachable](../../../internal/hub/server/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.save-offline","from":"rdp.workbench","to":"rdp.saved","actor":"administrator","event":"save-desktop","outcome":"saved-unreachable","expect":{"state":"unreachable","credentialAttempts":0,"registrations":1},"source":["code:internal/hub/server/rdp_saved.go","op:rdp_manage","migration:hub/0072_rdp_desktop_workers"],"test":"internal/hub/server/rdp_desktop_test.go::TestRDPDesktopWorkerSaveWhileUnreachable","via":["test"],"logs":["rdp.save@hub-audit"],"paths":["internal/hub/store/rdp_desktops.go","internal/hub/server/rdp_connect.go","internal/ops/rdp.go"]} -->

#### Scenario: Generate one valid name per saved desktop

- **WHEN** the same owner saves the same host twice, an IPv6 address with a port, or a host whose name an enrolled Worker of the owner already uses, or retries a save with the same key
- **THEN** each desktop Worker gets a distinct valid Worker name, a retry creates no second registration, a different definition under the same key is refused, and the tables have no column that could hold a credential

[Source](../../../internal/hub/store/rdp_desktops.go) · [TestRDPDesktopSaveIsIdempotentAndNamed](../../../internal/hub/store/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.save-name","from":"rdp.workbench","to":"rdp.saved","actor":"administrator","event":"save-desktop","outcome":"named","expect":{"sameHostDistinct":true,"ipv6NameValid":true,"secretColumns":0},"source":["code:internal/hub/store/rdp_desktops.go","migration:hub/0072_rdp_desktop_workers","op:rdp_manage"],"test":"internal/hub/store/rdp_desktop_test.go::TestRDPDesktopSaveIsIdempotentAndNamed","via":["test"],"logs":[],"paths":["internal/hub/store/worker_names.go","internal/hub/server/rdp_saved.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs."} -->

#### Scenario: Save a live desktop in one action

- **WHEN** the owner chooses Save as Worker on a live desktop opened from this browser, possibly twice after a lost answer
- **THEN** the running connection belongs to one new desktop Worker under a fresh desktop ID with the retained user name, no password is asked, live shares do not carry over, and the lease stays up after the browser sign-in ends

[Source](../../../internal/hub/server/rdp_saved.go) · [TestRDPDesktopWorkerLiveSaveIsOneAction](../../../internal/hub/server/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.save-live","from":"rdp.connected","to":"rdp.saved-online","actor":"administrator","event":"save-live-desktop","outcome":"promoted","expect":{"newConnection":false,"freshDesktopID":true,"sharesCarried":false,"survivesBrowserSignOut":true},"source":["code:internal/hub/server/rdp_saved.go","op:rdp_manage","op:rdp_observe"],"test":"internal/hub/server/rdp_desktop_test.go::TestRDPDesktopWorkerLiveSaveIsOneAction","via":["test"],"logs":["rdp.save@hub-audit"],"paths":["internal/hub/server/rdp_access.go","internal/hub/server/rdp_effects.go","internal/hub/store/rdp_desktops.go"]} -->

#### Scenario: Save from the connection form without sending a password

- **WHEN** the administrator fills the New connection form and chooses Save as Worker
- **THEN** the save request carries the address, user name, domain and size but no password; when a password was entered, the credential-free review of the saved desktop follows and the password is sent only with its connect

[Source](../../../internal/hub/web/static/rdp.js) · [TestRDPScripts](../../../internal/hub/web/page_rdp_test.go)

<!-- transition {"id":"rdp-desktops.save-form","from":"rdp.workbench","to":"rdp.saved","actor":"browser","event":"save-desktop","outcome":"credential-free","expect":{"passwordInSave":false,"inspectHasPassword":false},"source":["code:internal/hub/web/static/rdp.js","web:GET /rdp","op:rdp_manage"],"test":"internal/hub/web/page_rdp_test.go::TestRDPScripts","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/rdp.html","internal/hub/web/testdata/rdp_test.js"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs."} -->

#### Scenario: Commit a live save only with its transfer

- **WHEN** the owner saves a live desktop while an admitted effect keeps its effect lane busy, then retries with the same save key
- **THEN** the first request commits no definition and keeps the live desktop, and the retry saves one desktop Worker and transfers the lease

[Source](../../../internal/hub/server/rdp_saved.go) · [TestRDPDesktopLiveSaveIsAllOrNothing](../../../internal/hub/server/rdp_desktop_fix_test.go)

<!-- transition {"id":"rdp-desktops.save-live-atomic","from":"rdp.connected","to":"rdp.connected","actor":"administrator","event":"save-live-desktop","outcome":"not-transferred","expect":{"definitionCommitted":false,"liveDesktopKept":true,"retrySameKey":true},"source":["code:internal/hub/server/rdp_saved.go","op:rdp_manage"],"test":"internal/hub/server/rdp_desktop_fix_test.go::TestRDPDesktopLiveSaveIsAllOrNothing","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_access.go","internal/hub/store/rdp_desktops.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

### Requirement: Run a saved desktop under its own lease and lifecycle

A saved desktop's lease SHALL belong to the desktop, not the signing browser, valid only while its definition revision and owner authority generation are unchanged and the owner is an active administrator. Demotion, deactivation or a credential change SHALL advance the generation for good. Publication (replacing the old lease at once), promotion, pause, delete and trust changes SHALL share one fence rechecking review, slot, revision, authority and pin. Nothing SHALL reconnect automatically.

#### Scenario: Fence the lease on owner demotion with a surviving user role

- **WHEN** the owner's administrator role is removed while a user role remains, and later restored
- **THEN** the authority generation advances, the lease is no longer current, a granted Worker's next call is refused, and the restored role does not revive the old lease

[Source](../../../internal/hub/store/rdp_desktops.go) · [TestRDPDesktopOwnerAuthorityIsFenced](../../../internal/hub/store/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-authority","from":"rdp.saved-online","to":"rdp.saved","actor":"hub","event":"check-owner-authority","outcome":"fenced","expect":{"demotedCurrent":false,"repromotedRevived":false,"reassignmentAccepted":false},"source":["code:internal/hub/store/rdp_desktops.go","migration:hub/0072_rdp_desktop_workers","op:rdp_manage"],"test":"internal/hub/store/rdp_desktop_test.go::TestRDPDesktopOwnerAuthorityIsFenced","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_access.go","internal/hub/store/rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs."} -->

#### Scenario: Delete a desktop during its opening attempt

- **WHEN** the owner deletes a saved desktop while its sign-in waits for the server, then pauses another signed-in desktop, then the owner is demoted, and the Hub restarts
- **THEN** the deleted desktop releases no password and gets no lease, the paused one is retired and shows offline, the demoted owner's desktop serves no Worker, and after the restart the desktop shows sign_in_needed with no connection attempt

[Source](../../../internal/hub/server/rdp_saved.go) · [TestRDPDesktopLifecycleAndAuthorityFences](../../../internal/hub/server/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-lifecycle","from":"rdp.saved-online","to":"rdp.saved","actor":"administrator","event":"delete-or-pause","outcome":"withdrawn","expect":{"passwordReleased":false,"leaseAfterDelete":0,"reconnectAfterRestart":0},"source":["code:internal/hub/server/rdp_saved.go","op:rdp_manage","migration:hub/0072_rdp_desktop_workers"],"test":"internal/hub/server/rdp_desktop_test.go::TestRDPDesktopLifecycleAndAuthorityFences","via":["test"],"logs":["rdp.delete@hub-audit","rdp.pause@hub-audit"],"paths":["internal/hub/server/rdp_connect.go","internal/hub/server/rdp_access.go","internal/hub/store/rdp_desktops.go"]} -->

#### Scenario: Keep deletions and revocations through a restore

- **WHEN** a database copy taken while a desktop grant existed is restored after that grant was revoked and another desktop was deleted
- **THEN** the withdrawal list removes the revoked grant and the deleted desktop again at start, and the restored Hub reopens nothing

[Source](../../../internal/hub/store/withdrawals.go) · [TestRDPDesktopGrantRules](../../../internal/hub/store/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-restore","from":"rdp.saved","to":"rdp.saved","actor":"hub","event":"restore-database","outcome":"withdrawals-kept","expect":{"revokedGrantRevived":false,"deletedDesktopRevived":false},"source":["code:internal/hub/store/withdrawals.go","migration:hub/0072_rdp_desktop_workers"],"test":"internal/hub/store/rdp_desktop_test.go::TestRDPDesktopGrantRules","via":["test"],"logs":[],"paths":["internal/hub/store/rdp_desktops.go","internal/hub/server/mod_store.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep grants ended by a source reassignment through a restore

- **WHEN** a desktop grant's source Worker is reassigned, or its owner's credentials change, and an older database copy holding the grant is restored
- **THEN** the end of each grant is in the withdrawal list (written with the reassignment, back-filled from the audit at start) and the restored Hub does not revive it

[Source](../../../internal/hub/store/withdrawals.go) · [TestRDPDesktopGrantEndedBySourceReassignmentStaysEnded](../../../internal/hub/store/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-restore-source","from":"rdp.saved","to":"rdp.saved","actor":"hub","event":"restore-database","outcome":"source-ends-kept","expect":{"reassignedGrantRevived":false,"endsJournaled":true},"source":["code:internal/hub/store/withdrawals.go","migration:hub/0072_rdp_desktop_workers"],"test":"internal/hub/store/rdp_desktop_test.go::TestRDPDesktopGrantEndedBySourceReassignmentStaysEnded","via":["test"],"logs":[],"paths":["internal/hub/store/trust.go","internal/hub/store/rdp_desktops.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

### Requirement: Grant durable desktop access to one approved Worker

The owner's direct browser session, rechecked in the write transaction, SHALL grant one approved Worker View or Control with separate clipboard read and write choices that default off. Other authorities, session scope, Everyone and desktop sources MUST be refused. Grants SHALL survive reconnects. Admission MUST bind to the exact grant (both for a copy), the chosen source enrollment, owner authority and lease, rechecked at dispatch and reply and audited; revocation MUST stop pending work.

#### Scenario: Drive two saved desktops from two Workers at once

- **WHEN** two saved desktops are granted to two different source Workers and both drive their desktop concurrently, one Worker then drives both, and the two Workers share one desktop
- **THEN** each Worker lists only its own desktop with worker_id and worker_name, observes and controls it in parallel, cannot reach the other, one Worker drives two desktops at once, and two Workers on one desktop take turns through the writer lane

[Source](../../../internal/hub/server/rdp_access.go) · [TestRDPDesktopWorkersRunInParallel](../../../internal/hub/server/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-parallel","from":"rdp.saved-online","to":"rdp.saved-online","actor":"worker","event":"call-desktop","outcome":"parallel","expect":{"crossDesktopWrites":0,"secondWriterError":"writer_busy"},"source":["code:internal/hub/server/rdp_access.go","op:rdp_list","op:rdp_observe","op:rdp_input","feature:rdp.forward.v1"],"test":"internal/hub/server/rdp_desktop_test.go::TestRDPDesktopWorkersRunInParallel","via":["test","worker"],"logs":[],"paths":["internal/hub/server/rdp_effects.go","internal/hub/server/mod_rdp.go","internal/hub/store/rdp_desktops.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep clipboard read and write separate from control

- **WHEN** a Worker has Control without clipboard, then View with clipboard read, then Control with clipboard write only
- **THEN** control types but neither reads nor offers clipboard text, read-only access reads but cannot offer, write-only access offers but cannot read, and clipboard write without Control is refused

[Source](../../../internal/hub/server/rdp_effects.go) · [TestRDPDesktopClipboardNeedsItsOwnGrant](../../../internal/hub/server/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-clipboard","from":"rdp.saved-online","to":"rdp.saved-online","actor":"worker","event":"use-clipboard","outcome":"separately-granted","expect":{"controlReadsClipboard":false,"readOnlyOffers":false,"writeOnlyReads":false},"source":["code:internal/hub/server/rdp_effects.go","op:rdp_clipboard_get","op:rdp_clipboard_set","op:rdp_manage"],"test":"internal/hub/server/rdp_desktop_test.go::TestRDPDesktopClipboardNeedsItsOwnGrant","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_access.go","internal/hub/store/rdp_desktops.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Drain pending work when a desktop grant is revoked

- **WHEN** a grant is revoked or replaced while an observation waits, while a clipboard copy reads its source, and while a write waits for the effect lane
- **THEN** no pixels, clipboard text or input are delivered under the old grant, an admitted transfer finishes before the revocation returns, the next call is refused, another desktop keeps working without reconnect, a reconnect keeps the grant, and the audit names the grant without content

[Source](../../../internal/hub/server/rdp_saved.go) · [TestRDPDesktopGrantRevocationDrainsPendingWork](../../../internal/hub/server/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-revoke","from":"rdp.saved-online","to":"rdp.saved-online","actor":"administrator","event":"revoke-grant","outcome":"drained","expect":{"oldGrantDelivered":false,"otherDesktopAffected":false,"grantAfterReconnect":true},"source":["code:internal/hub/server/rdp_saved.go","op:rdp_manage","op:rdp_observe","op:rdp_input","op:rdp_clipboard_copy"],"test":"internal/hub/server/rdp_desktop_test.go::TestRDPDesktopGrantRevocationDrainsPendingWork","via":["test"],"logs":["rdp.grant@hub-audit","rdp.revoke@hub-audit"],"paths":["internal/hub/server/rdp_effects.go","internal/hub/server/rdp_access.go","internal/hub/server/rdp_drag.go"],"stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Refuse desktop management by any other authority

- **WHEN** a Worker, another administrator, an act-as browser session or a request naming the desktop itself as the source tries to grant, pause, delete or inspect a saved desktop
- **THEN** each is refused with not_found or forbidden and the desktop, its grants and its leases are unchanged

[Source](../../../internal/hub/server/rdp_saved.go) · [TestRDPDesktopManagementRefusesOtherAuthorities](../../../internal/hub/server/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-refused","from":"rdp.saved","to":"rdp.saved","actor":"caller","event":"manage-desktop","outcome":"refused","expect":{"foreignAdminChanged":false,"actAsWidened":false,"desktopSource":false},"source":["code:internal/hub/server/rdp_saved.go","op:rdp_manage"],"test":"internal/hub/server/rdp_desktop_test.go::TestRDPDesktopManagementRefusesOtherAuthorities","via":["test"],"logs":[],"paths":["internal/hub/store/rdp_desktops.go","internal/hub/server/mod_rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

### Requirement: List a desktop Worker without terminal Worker authority

A saved desktop SHALL be listed to its owner's own browser session on the Workers page and in workers_list with kind desktop, online false and an additive desktop state (online, offline, sign_in_needed, review_certificate, unreachable). It MUST NOT be a row of the enrolled Worker table, so handshake, enrollment, reassignment, policy and access maps, key bindings, session grants, usage, retention, updates and enrolled-Worker pages never see it; a real Worker beside it keeps its map and retention.

#### Scenario: Show a desktop Worker apart from enrolled Workers

- **WHEN** the owner opens the Workers list with enrolled Workers and desktop Workers
- **THEN** desktop Workers appear in their own section with their state and a link to RDP Desktops, without New session, Forget or Update, and do not change the Worker counts

[Source](../../../internal/hub/web/desktop_workers.go) · [TestWorkersListShowsDesktopWorkersApart](../../../internal/hub/web/desktop_workers_test.go)

<!-- transition {"id":"rdp-desktops.saved-inventory","from":"hub.signed-in","to":"hub.signed-in","actor":"administrator","event":"open-workers","outcome":"desktop-listed","expect":{"newSessionOffered":false,"workerCountChanged":false},"source":["code:internal/hub/web/desktop_workers.go","web:GET /workers","op:workers_list"],"test":"internal/hub/web/desktop_workers_test.go::TestWorkersListShowsDesktopWorkersApart","via":["test","browser"],"logs":[],"paths":["internal/hub/web/templates/_lists.html","internal/hub/web/page_sessions.go","internal/hub/server/rdp_saved.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Keep a real Worker's boundaries unchanged beside desktop rows

- **WHEN** desktop Workers with grants exist next to an approved enrolled Worker
- **THEN** the routing inventory, the access map and the retention candidates contain the enrolled Worker and no desktop, and a desktop has no Worker last-seen time

[Source](../../../internal/hub/store/rdp_desktops.go) · [TestRDPDesktopsStayOutOfWorkerBoundaries](../../../internal/hub/store/rdp_desktop_test.go)

<!-- transition {"id":"rdp-desktops.saved-boundaries","from":"rdp.saved","to":"rdp.saved","actor":"hub","event":"read-worker-inventory","outcome":"excluded","expect":{"desktopInAccessMap":false,"desktopRetentionCandidate":false,"realWorkerListed":true},"source":["code:internal/hub/store/rdp_desktops.go","migration:hub/0072_rdp_desktop_workers"],"test":"internal/hub/store/rdp_desktop_test.go::TestRDPDesktopsStayOutOfWorkerBoundaries","via":["test"],"logs":[],"paths":["internal/hub/store/access_map_read.go","internal/hub/store/worker_last_seen.go","internal/hub/store/workers_list.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->
