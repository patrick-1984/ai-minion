# Hub Worker enrollment Specification

## Purpose

The Hub enrolls Worker identities through invitations or sign-in registration. Its durable use and approval records determine what an authenticated Worker can do on subsequent connections.

## Requirements

### Requirement: Issue and disclose invitation credentials only under their current policy

The Hub SHALL choose invitation terms within the issuer's current authority, scope listing to authorized viewers, and disclose invitation credentials only through eligible creation or reauthentication flows. Revocation and root rotation SHALL prevent further use where the credential is no longer valid.

#### Scenario: Create a scoped invitation code

- **WHEN** an eligible signed-in person submits a valid invitation-code request
- **THEN** the Hub returns the new code, expiry and useful setup instructions and stores its invitation metadata.

[Source](../../../internal/hub/api/h_invitation_codes.go) · [TestInvitationOpsCreate](../../../internal/hub/api/h_invitation_codes_test.go)

<!-- transition {"id":"hub-enrollment.create-code","from":"hub.signed-in","to":"hub-enrollment.code-available","actor":"browser-user","event":"create-invitation","outcome":"created","expect":{"status":200,"codeReturned":true,"expiresAtPresent":true},"source":["code:internal/hub/api/h_invitation_codes.go","cli:invitation_create","hub:invitations","migration:hub/0046_invitation_codes","op:invitation_create","web:GET /workers/add","web:POST /workers/add/code"],"paths":["internal/hub/workers/invitations.go","internal/hub/store/invitation_codes.go"],"test":"internal/hub/api/h_invitation_codes_test.go::TestInvitationOpsCreate","via":["test"],"logs":["invitation.create@audit"]} -->

#### Scenario: Ordinary callers cannot issue administrator-only invitation terms

- **WHEN** a non-administrator requests a code with administrator-only kind or use terms
- **THEN** the Hub rejects the unauthorized request.

[Source](../../../internal/hub/api/h_invitation_codes.go) · [TestInvitationOpsKindAndUsesByRole](../../../internal/hub/api/h_invitation_codes_test.go)

<!-- transition {"id":"hub-enrollment.invalid-role","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"create-invitation","outcome":"refused","stay":"The issuer can choose invitation terms within its role.","requires":["created","refused"],"expect":{"unauthorizedTermsAccepted":false},"source":["code:internal/hub/api/h_invitation_codes.go"],"paths":["internal/hub/workers/invitations.go"],"test":"internal/hub/api/h_invitation_codes_test.go::TestInvitationOpsKindAndUsesByRole","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Key issuance stores only the key hash

- **WHEN** an authorized issuer creates an enrollment key
- **THEN** the Hub returns its secret once and retains only its hash for redemption.

[Source](../../../internal/hub/api/h_invitations.go) · [TestCreateReturnsTheKeyOnceAndStoresOnlyTheSecretHash](../../../internal/hub/workers/invitations_test.go)

<!-- transition {"id":"hub-enrollment.create-key","from":"hub.signed-in","to":"hub-enrollment.key-available","actor":"browser-user","event":"create-enrollment-key","outcome":"created","expect":{"keyReturned":true,"storedHashMatches":true,"plaintextStored":false},"source":["code:internal/hub/api/h_invitations.go","migration:hub/0005_invitations","migration:hub/0037_invitation_worker_name","web:POST /workers/add/key"],"paths":["internal/hub/workers/invitations.go","internal/hub/store/invitations.go"],"test":"internal/hub/workers/invitations_test.go::TestCreateReturnsTheKeyOnceAndStoresOnlyTheSecretHash","via":["test"],"logs":["invitation.create@audit"]} -->

#### Scenario: Revoking an enrollment key prevents further enrollment

- **WHEN** the authorized owner or administrator revokes an enrollment key
- **THEN** the stored invitation is marked revoked and no longer usable.

[Source](../../../internal/hub/api/h_invitations.go) · [TestRevoke](../../../internal/hub/workers/invitations_test.go)

<!-- transition {"id":"hub-enrollment.key-revoke","from":"hub-enrollment.key-available","to":"hub-enrollment.invitation-ended","actor":"browser-user","event":"revoke-invitation","outcome":"revoked","end":true,"expect":{"revoked":true},"source":["code:internal/hub/api/h_invitations.go","web:POST /invitations/keys/{id}/revoke"],"paths":["internal/hub/workers/invitations.go","internal/hub/store/invitations.go"],"test":"internal/hub/workers/invitations_test.go::TestRevoke","via":["test"],"logs":["invitation.revoke@audit"]} -->

#### Scenario: Current issuer or administrator can reveal the unused code

- **WHEN** the creator or an administrator verifies the required live browser session and reveals an eligible unused code
- **THEN** the Hub supplies that invitation's original code.

[Source](../../../internal/hub/api/h_invitation_codes.go) · [TestInvitationOpsRevealShowsAnUnusedCodeToItsCreatorOrAnAdmin](../../../internal/hub/workers/invitation_reveal_test.go)

<!-- transition {"id":"hub-enrollment.reveal","from":"hub-enrollment.code-available","to":"hub-enrollment.code-available","actor":"browser-user","event":"reveal-invitation","outcome":"revealed","stay":"The reveal leaves invitation redemption available.","expect":{"originalCodeReturned":true},"source":["code:internal/hub/api/h_invitation_codes.go","op:invitation_reveal","web:POST /invitations/{id}/reveal"],"paths":["internal/hub/workers/invitation_reveal.go"],"test":"internal/hub/workers/invitation_reveal_test.go::TestInvitationOpsRevealShowsAnUnusedCodeToItsCreatorOrAnAdmin","via":["test"],"logs":["invitation.reveal@audit"]} -->

#### Scenario: Unavailable credentials cannot be revealed

- **WHEN** a user requests a code that is already used, expired, revoked or retired
- **THEN** the Hub sends no invitation secret.

[Source](../../../internal/hub/api/h_invitation_codes.go) · [TestInvitationOpsRevealNeverShowsAUsedExpiredRevokedOrRetiredCode](../../../internal/hub/workers/invitation_reveal_test.go)

<!-- transition {"id":"hub-enrollment.reveal-used","from":"hub-enrollment.code-available","to":"hub-enrollment.invitation-ended","actor":"browser-user","event":"reveal-invitation","outcome":"unavailable","requires":["revealed","unavailable"],"expect":{"codeReturned":false},"source":["code:internal/hub/api/h_invitation_codes.go"],"paths":["internal/hub/workers/invitation_reveal.go","internal/hub/store/invitation_codes.go"],"test":"internal/hub/workers/invitation_reveal_test.go::TestInvitationOpsRevealNeverShowsAUsedExpiredRevokedOrRetiredCode","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Revocation removes an available invitation code

- **WHEN** an authorized user revokes an available code from the invitation page
- **THEN** the code is no longer offered as an active invitation.

[Source](../../../internal/hub/web/page_invitation_codes.go) · [TestWebInvitationCodeRevoke](../../../internal/hub/web/page_invitation_codes_test.go)

<!-- transition {"id":"hub-enrollment.code-revoke","from":"hub-enrollment.code-available","to":"hub-enrollment.invitation-ended","actor":"browser-user","event":"revoke-invitation","outcome":"revoked","expect":{"activeCodeRevoked":true},"source":["code:internal/hub/web/page_invitation_codes.go","cli:invitation_revoke","op:invitation_revoke","web:POST /invitations/{id}/revoke"],"paths":["internal/hub/api/h_invitation_codes.go","internal/hub/workers/invitations.go"],"test":"internal/hub/web/page_invitation_codes_test.go::TestWebInvitationCodeRevoke","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: An invitation reveal includes a scannable join link

- **WHEN** an authorized invitation reveal provides a current code and its Hub address
- **THEN** the display offers a QR representation of that join link and the matching invitation.

[Source](../../../internal/hub/web/page_invite_qr.go) · [TestInvitationRevealShowsTheQRCode](../../../internal/hub/web/page_invite_qr_test.go)

<!-- transition {"id":"hub-enrollment.qr","from":"hub-enrollment.code-available","to":"hub-enrollment.code-available","actor":"browser-user","event":"display-join-qr","outcome":"displayed","stay":"Displaying the join instructions does not redeem the code.","expect":{"qrPresent":true,"joinLinkPresent":true},"source":["code:internal/hub/web/page_invite_qr.go"],"paths":["internal/hub/web/page_invitation_codes.go"],"test":"internal/hub/web/page_invite_qr_test.go::TestInvitationRevealShowsTheQRCode","via":["test"],"logs":[],"noLog":"Rendering an already authorized reveal response adds no Worker enrollment."} -->

#### Scenario: Public join page can be opened before sign-in

- **WHEN** a visitor opens the public join landing page
- **THEN** the Hub renders join and scanner instructions.

[Source](../../../internal/hub/web/page_invite_qr.go) · [TestJoinPage](../../../internal/hub/web/page_invite_qr_test.go)

<!-- transition {"id":"hub-enrollment.public-join","from":"hub-enrollment.public-visitor","to":"hub-enrollment.public-visitor","actor":"visitor","event":"open-join-page","outcome":"shown","entry":true,"stay":"The visitor can continue through the device's join flow.","expect":{"status":200,"publicPage":true,"scanInstructionsPresent":true},"source":["code:internal/hub/web/page_invite_qr.go","web:GET /join"],"paths":["internal/hub/web/templates/join.html"],"test":"internal/hub/web/page_invite_qr_test.go::TestJoinPage","via":["test"],"logs":[],"noLog":"The landing page renders instructions without a registration mutation."} -->

### Requirement: Bind credential redemption to the Worker identity

The Hub SHALL rate-limit enrollment, bind code claims to the authenticated peer and current Hub root, and persist the enrollment and credential use before acknowledging. Repeating an eligible redemption with the same key SHALL resume the previously committed identity.

#### Scenario: Regular code enrolls a pending private Worker

- **WHEN** a new Worker proves an ordinary valid code under the current Hub identity
- **THEN** the welcome and stored Worker row identify the code owner, mark the Worker pending and record one use by its authenticated key.

[Source](../../../internal/hub/workers/enroll.go) · [TestEnrollCodeHandlerEnrollsAPendingWorker](../../../internal/hub/workers/enroll_code_test.go)

<!-- transition {"id":"hub-enrollment.code-pending","from":"hub-enrollment.code-available","to":"hub-enrollment.enrolled-pending","actor":"worker","event":"redeem-code","outcome":"pending","expect":{"pending":true,"kind":"private","codeUses":1,"codeInAudit":false},"source":["code:internal/hub/workers/enroll.go"],"paths":["internal/hub/workers/connect.go","internal/hub/store/invitation_codes.go"],"test":"internal/hub/workers/enroll_code_test.go::TestEnrollCodeHandlerEnrollsAPendingWorker","via":["test"],"logs":["worker.enroll@audit"]} -->

#### Scenario: An administrator's approve-at-once code creates an approved Worker

- **WHEN** a new Worker proves a current code that an administrator explicitly configured to approve at once
- **THEN** the welcome and stored Worker are approved and approval attribution points to the invitation.

[Source](../../../internal/hub/workers/enroll.go) · [TestEnrollCodeHandlerApprovesAtOnceForAnAdminsInvitation](../../../internal/hub/workers/enroll_code_test.go)

<!-- transition {"id":"hub-enrollment.code-preapproved","from":"hub-enrollment.code-available","to":"hub.approved","actor":"worker","event":"redeem-code","outcome":"approved","expect":{"pending":false,"approvalSource":"invitation","enrollmentAuditRows":1},"source":["code:internal/hub/workers/enroll.go"],"paths":["internal/hub/store/invitation_codes.go"],"test":"internal/hub/workers/enroll_code_test.go::TestEnrollCodeHandlerApprovesAtOnceForAnAdminsInvitation","via":["test"],"logs":["worker.enroll@audit"]} -->

#### Scenario: Wrong proof on a single-use code retires it

- **WHEN** the Worker attempts a wrong code proof against the single-use invitation
- **THEN** the Hub returns pairing_code_invalid, erases the redeemable secret and creates no Worker.

[Source](../../../internal/hub/workers/enroll.go) · [TestEnrollCodeHandlerWrongCodeRetiresTheCode](../../../internal/hub/workers/enroll_code_test.go)

<!-- transition {"id":"hub-enrollment.code-invalid","from":"hub-enrollment.code-available","to":"hub-enrollment.invitation-ended","actor":"worker","event":"redeem-code","outcome":"wrong-proof","requires":["pending","approved","wrong-proof","busy","identity-changed"],"expect":{"code":"pairing_code_invalid","workerCreated":false,"invitationRetired":true},"source":["code:internal/hub/workers/enroll.go"],"paths":["internal/hub/store/invitation_codes.go"],"test":"internal/hub/workers/enroll_code_test.go::TestEnrollCodeHandlerWrongCodeRetiresTheCode","via":["test"],"logs":["worker.enroll@audit"]} -->

#### Scenario: Concurrent outstanding claim cannot redeem the same code

- **WHEN** another connection claims a code already in use by a handshake
- **THEN** the Hub indicates the code is busy and preserves its ability to be redeemed after the outstanding claim ends.

[Source](../../../internal/hub/workers/enroll.go) · [TestEnrollCodeHandlerBusy](../../../internal/hub/workers/enroll_code_test.go)

<!-- transition {"id":"hub-enrollment.code-busy","from":"hub-enrollment.code-available","to":"hub-enrollment.code-available","actor":"worker","event":"redeem-code","outcome":"busy","stay":"The next valid claim can retry after the first connection releases it.","expect":{"secondClaimAccepted":false},"source":["code:internal/hub/workers/enroll.go"],"paths":["internal/hub/workers/connect.go"],"test":"internal/hub/workers/enroll_code_test.go::TestEnrollCodeHandlerBusy","via":["test"],"logs":[],"noLog":"The second claim is refused before a Worker enrollment commits."} -->

#### Scenario: Root rotation fences a provisional redemption

- **WHEN** the Hub root changes between a successful initial code claim and final enrollment
- **THEN** the obsolete claim enrolls no Worker and consumes no use.

[Source](../../../internal/hub/workers/enroll.go) · [TestEnrollCodeHandlerRotationDuringRedemption](../../../internal/hub/workers/enroll_code_test.go)

<!-- transition {"id":"hub-enrollment.code-root-rotated","from":"hub-enrollment.code-available","to":"hub-enrollment.invitation-ended","actor":"worker","event":"redeem-code","outcome":"identity-changed","expect":{"workerCreated":false,"codeUses":0},"source":["code:internal/hub/workers/enroll.go"],"paths":["internal/hub/workers/connect.go","internal/hub/hubid/activate.go"],"test":"internal/hub/workers/enroll_code_test.go::TestEnrollCodeHandlerRotationDuringRedemption","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Lost welcome repeats the same Worker identity

- **WHEN** a Worker retries with the same key after a saved enrollment welcome was lost and the code is still valid
- **THEN** the Hub returns the same Worker identifier and does not add another enrollment use or audit.

[Source](../../../internal/hub/workers/enroll.go) · [TestEnrollCodeHandlerLostReply](../../../internal/hub/workers/enroll_code_test.go)

<!-- transition {"id":"hub-enrollment.same-key-replay","from":"hub-enrollment.enrolled-pending","to":"hub-enrollment.enrolled-pending","actor":"worker","event":"resume-enrollment","outcome":"resumed","stay":"The same pending Worker continues to await approval.","expect":{"sameWorkerID":true,"additionalUses":0,"enrollmentAuditRows":1},"source":["code:internal/hub/workers/enroll.go"],"paths":["internal/hub/store/invitation_codes.go","internal/hub/store/policy_marks.go"],"test":"internal/hub/workers/enroll_code_test.go::TestEnrollCodeHandlerLostReply","via":["test"],"logs":[],"noLog":"The test checks that replay adds no second enrollment audit."} -->

#### Scenario: Different key cannot resume consumed single-use code

- **WHEN** a second Worker key attempts redemption of a previously used single-use code
- **THEN** the Hub refuses before key work and leaves the original use association in force.

[Source](../../../internal/hub/workers/enroll.go) · [TestEnrollCodeHandlerUsedByOtherKey](../../../internal/hub/workers/enroll_code_test.go)

<!-- transition {"id":"hub-enrollment.other-key-replay","from":"hub-enrollment.enrolled-pending","to":"hub-enrollment.enrolled-pending","actor":"worker","event":"resume-enrollment","outcome":"foreign-key","stay":"The original Worker may still continue its approval flow.","requires":["resumed","foreign-key"],"expect":{"code":"pairing_code_invalid","newWorkerCreated":false,"originalUseUnchanged":true},"source":["code:internal/hub/workers/enroll.go"],"paths":["internal/hub/store/invitation_codes.go"],"test":"internal/hub/workers/enroll_code_test.go::TestEnrollCodeHandlerUsedByOtherKey","via":["test"],"logs":[],"noLog":"This early refusal cannot commit another Worker enrollment."} -->

#### Scenario: Enrollment repair is bound to the existing Worker key

- **WHEN** an authorized owner or administrator requests reissue for an eligible unreachable Worker
- **THEN** the Hub creates a repair code bound to the existing Worker key so its authenticated retry may resume the same Worker.

[Source](../../../internal/hub/workers/enrollment_reissue.go) · [TestInvitationOpsReissueBindsTheNewCodeToTheWorkerKey](../../../internal/hub/workers/invitation_reveal_test.go)

<!-- transition {"id":"hub-enrollment.repair-code","from":"hub-enrollment.enrolled-pending","to":"hub-enrollment.enrolled-pending","actor":"browser-user","event":"reissue-enrollment","outcome":"issued","stay":"The original Worker can redeem the repair code.","expect":{"boundToExistingWorkerKey":true},"source":["code:internal/hub/workers/enrollment_reissue.go","cli:worker_enrollment_reissue","op:worker_enrollment_reissue"],"paths":["internal/hub/store/invitation_codes.go","internal/hub/api/h_invitation_codes.go"],"test":"internal/hub/workers/invitation_reveal_test.go::TestInvitationOpsReissueBindsTheNewCodeToTheWorkerKey","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Approve an enrolled device through the current named record

- **WHEN** an authorized approver approves an enrolled pending Worker, followed by its runtime reconnect
- **THEN** the approved Worker may open supported operations and call streams after reconnect.

[Source](../../../internal/hub/workers/approve.go) · [TestApprovalEnablesOpsAndCallsAfterTheReconnect](../../../internal/hub/workers/pending_test.go)

<!-- transition {"id":"hub-enrollment.approve-pending","from":"hub-enrollment.enrolled-pending","to":"hub.approved","actor":"browser-user","event":"approve-enrolled-worker","outcome":"approved","expect":{"pending":false,"opsAfterReconnect":true,"callsAfterReconnect":true},"source":["code:internal/hub/workers/approve.go","cli:worker_approve","migration:hub/0020_worker_approval","op:worker_approve","web:POST /invitations/{id}/devices/{worker}/approve","web:POST /workers/{worker}/approve"],"paths":["internal/hub/api/h_workers_approve.go","internal/hub/workers/connect.go"],"test":"internal/hub/workers/pending_test.go::TestApprovalEnablesOpsAndCallsAfterTheReconnect","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Authenticate registration separately from Worker approval

The Hub SHALL authenticate the requested identity under current registration policy, file a request for the corresponding Worker key and require approval before runtime operation. A linked user confirms their own request using the device code. An administrator may decide by matching fingerprint and current request identity.

#### Scenario: Public preregistration returns a code without a browser session

- **WHEN** an eligible visitor from the public registration page completes allowed identity-provider authentication
- **THEN** the Hub responds with the enrollment code and setup instructions, and replay cannot file a second request.

[Source](../../../internal/hub/auth/oidc/preregister.go) · [TestPreRegistrationSignInShowsTheCode](../../../internal/hub/auth/oidc/preregister_test.go)

<!-- transition {"id":"hub-enrollment.preregister","from":"hub-enrollment.public-visitor","to":"hub-enrollment.code-available","actor":"visitor","event":"preregister","outcome":"code-issued","expect":{"status":200,"sessionIssued":false,"filedRequests":1,"replayStatus":400},"source":["code:internal/hub/auth/oidc/preregister.go","web:GET /register"],"paths":["internal/hub/web/page_register.go","internal/hub/workers/registrations.go"],"test":"internal/hub/auth/oidc/preregister_test.go::TestPreRegistrationSignInShowsTheCode","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Public preregistration rejects unverified or disallowed email

- **WHEN** the provider asserts an unverified email or an address outside the allowed registration domains
- **THEN** the Hub shows registration refusal without a code, session or filed request.

[Source](../../../internal/hub/auth/oidc/preregister.go) · [TestPreRegistrationSignInRefusals](../../../internal/hub/auth/oidc/preregister_test.go)

<!-- transition {"id":"hub-enrollment.preregister-refusal","from":"hub-enrollment.public-visitor","to":"hub-enrollment.public-visitor","actor":"visitor","event":"preregister","outcome":"refused","stay":"The visitor can initiate another allowed registration.","requires":["code-issued","refused"],"expect":{"status":403,"codeReturned":false,"sessionIssued":false,"filedRequests":0},"source":["code:internal/hub/auth/oidc/preregister.go"],"paths":["internal/hub/auth/oidc/registration.go"],"test":"internal/hub/auth/oidc/preregister_test.go::TestPreRegistrationSignInRefusals","via":["test"],"logs":["login@audit"]} -->

#### Scenario: Authenticated device registration waits for approval

- **WHEN** a Worker initiates an enabled registration and completes a valid provider device sign-in
- **THEN** the Hub files a pending approval request for that Worker identity.

[Source](../../../internal/hub/workers/register.go) · [TestRegistrationServiceDeviceSignIn](../../../internal/hub/workers/registrations_test.go)

<!-- transition {"id":"hub-enrollment.register-sign-in","from":"hub-enrollment.unregistered-worker","to":"hub-enrollment.request-wait","actor":"worker","event":"register-with-provider","outcome":"waiting","entry":true,"expect":{"requestAwaitingApproval":true},"source":["code:internal/hub/workers/register.go","hub:registration"],"paths":["internal/hub/workers/registrations.go","internal/hub/store/registrations.go"],"test":"internal/hub/workers/registrations_test.go::TestRegistrationServiceDeviceSignIn","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Device sign-in failure offers browser sign-in

- **WHEN** a pending registration's provider device polling fails
- **THEN** the same pending registration gets the browser sign-in method and the browser page ceases waiting after a valid sign-in files it.

[Source](../../../internal/hub/workers/register.go) · [TestRegisterPageSignIn](../../../internal/hub/workers/registrations_test.go)

<!-- transition {"id":"hub-enrollment.register-fallback","from":"hub-enrollment.unregistered-worker","to":"hub-enrollment.request-wait","actor":"worker","event":"register-with-provider","outcome":"browser-fallback","requires":["waiting","browser-fallback"],"expect":{"methodAfterFailure":"page","waitingForSignInAfterFiling":false},"source":["code:internal/hub/workers/register.go","web:POST /register/{id}/signin"],"paths":["internal/hub/workers/registrations.go","internal/hub/web/page_register.go"],"test":"internal/hub/workers/registrations_test.go::TestRegisterPageSignIn","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Public request page hides request details until sign-in

- **WHEN** an anonymous browser opens the waiting registration page before the relevant sign-in
- **THEN** it sees the permitted sign-in surface without request approval controls or private details.

[Source](../../../internal/hub/web/page_register.go) · [TestRegisterPageShowsNothingBeforeTheSignIn](../../../internal/hub/web/page_register_test.go)

<!-- transition {"id":"hub-enrollment.anonymous-status","from":"hub-enrollment.request-wait","to":"hub-enrollment.request-wait","actor":"visitor","event":"inspect-registration","outcome":"gated","stay":"The request remains pending while the visitor signs in.","expect":{"privateDetailsVisible":false,"approvalControlsVisible":false},"source":["code:internal/hub/web/page_register.go","web:GET /register/{id}"],"paths":["internal/hub/workers/registrations.go"],"test":"internal/hub/web/page_register_test.go::TestRegisterPageShowsNothingBeforeTheSignIn","via":["test"],"logs":[],"noLog":"Reading the public pre-authentication view changes no registration record."} -->

#### Scenario: Administrator approval checks the expected Worker key

- **WHEN** an administrator approves the waiting request with the matching fingerprint
- **THEN** the Hub persists an approved Worker, links the resolved owner and delivers its identity to the waiting Worker.

[Source](../../../internal/hub/workers/registration_approve.go) · [TestRegistrationApprovalAdminClick](../../../internal/hub/workers/registration_approve_test.go)

<!-- transition {"id":"hub-enrollment.register-root-approve","from":"hub-enrollment.request-wait","to":"hub.approved","actor":"approver","event":"decide-registration","outcome":"admin-approved","expect":{"approved":true,"welcomeMatchesStoredWorker":true},"source":["code:internal/hub/workers/registration_approve.go","cli:registration_request_approve","op:registration_request_approve","web:POST /registrations/{id}/approve"],"paths":["internal/hub/store/registrations.go","internal/hub/api/h_registration_requests.go"],"test":"internal/hub/workers/registration_approve_test.go::TestRegistrationApprovalAdminClick","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Linked user approves the same device with its shown code

- **WHEN** the linked account supplies the expected fingerprint and valid confirmation code
- **THEN** the Hub approves the request with that linked user as the Worker owner.

[Source](../../../internal/hub/workers/registration_approve.go) · [TestRegistrationApprovalTypedCode](../../../internal/hub/workers/registration_approve_test.go)

<!-- transition {"id":"hub-enrollment.register-self-approve","from":"hub-enrollment.request-wait","to":"hub.approved","actor":"approver","event":"decide-registration","outcome":"self-approved","expect":{"approved":true,"linkedUserIsOwner":true},"source":["code:internal/hub/workers/registration_approve.go","web:POST /register/{id}/approve"],"paths":["internal/hub/store/registrations.go"],"test":"internal/hub/workers/registration_approve_test.go::TestRegistrationApprovalTypedCode","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Wrong codes eventually close typed approval

- **WHEN** the linked user reaches five incorrect typed confirmation codes
- **THEN** the request stays waiting, the attempts-left count reaches zero and even the correct typed code is then forbidden.

[Source](../../../internal/hub/workers/registration_approve.go) · [TestRegistrationApprovalFiveWrongCodes](../../../internal/hub/workers/registration_approve_test.go)

<!-- transition {"id":"hub-enrollment.register-typed-lock","from":"hub-enrollment.request-wait","to":"hub-enrollment.request-typed-locked","actor":"approver","event":"decide-registration","outcome":"typed-locked","requires":["admin-approved","self-approved","typed-locked","rejected"],"expect":{"wrongCodes":5,"attemptsLeft":0,"requestAwaitingApproval":true,"correctCodeStillAccepted":false},"source":["code:internal/hub/workers/registration_approve.go"],"paths":["internal/hub/store/registrations.go"],"test":"internal/hub/workers/registration_approve_test.go::TestRegistrationApprovalFiveWrongCodes","via":["test"],"logs":[],"noLog":"The code-lock probe occurs before a successful approval audit row is written."} -->

#### Scenario: Administrator can approve after typed attempts are exhausted

- **WHEN** a Hub administrator matches the original Worker fingerprint of a typed-locked request
- **THEN** approval succeeds with the original linked user as owner and the waiting Worker receives the new identifier.

[Source](../../../internal/hub/workers/registration_approve.go) · [TestRegistrationApprovalFiveWrongCodes](../../../internal/hub/workers/registration_approve_test.go)

<!-- transition {"id":"hub-enrollment.register-admin-after-lock","from":"hub-enrollment.request-typed-locked","to":"hub.approved","actor":"approver","event":"decide-registration","outcome":"admin-approved","expect":{"approved":true,"linkedUserIsOwner":true,"welcomeMatchesStoredWorker":true},"source":["code:internal/hub/workers/registration_approve.go"],"paths":["internal/hub/store/registrations.go"],"test":"internal/hub/workers/registration_approve_test.go::TestRegistrationApprovalFiveWrongCodes","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Rejection ends the waiting request and informs the device

- **WHEN** an authorized approver rejects a registration that is still open
- **THEN** the Hub records the rejection and the waiting Worker receives the rejection result.

[Source](../../../internal/hub/workers/registration_approve.go) · [TestRegistrationApprovalReject](../../../internal/hub/workers/registration_approve_test.go)

<!-- transition {"id":"hub-enrollment.register-reject","from":"hub-enrollment.request-wait","to":"hub-enrollment.request-rejected","actor":"approver","event":"decide-registration","outcome":"rejected","end":true,"expect":{"state":"rejected","workerApproved":false},"source":["code:internal/hub/workers/registration_approve.go","cli:registration_request_reject","op:registration_request_reject","web:POST /register/{id}/reject","web:POST /registrations/{id}/reject"],"paths":["internal/hub/workers/register.go","internal/hub/store/registrations.go"],"test":"internal/hub/workers/registration_approve_test.go::TestRegistrationApprovalReject","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Simultaneous registration decisions yield one terminal decision

- **WHEN** concurrent approvers race to decide the same open registration
- **THEN** exactly one committed decision wins and the other observes that it is no longer waiting.

[Source](../../../internal/hub/store/registrations.go) · [TestRegistrationApprovalStoreRaces](../../../internal/hub/store/registrations_approve_test.go)

<!-- transition {"id":"hub-enrollment.approval-contention","from":"hub-enrollment.request-wait","to":"hub-enrollment.request-wait","actor":"store","event":"check-decision-serialization","outcome":"one-winner","stay":"The store comparison leaves the actual decision on its approved or rejected branch.","expect":{"committedDecisions":1},"source":["code:internal/hub/store/registrations.go"],"paths":["internal/hub/workers/registration_approve.go"],"test":"internal/hub/store/registrations_approve_test.go::TestRegistrationApprovalStoreRaces","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Invitation inventory follows issuer and administrator visibility

- **WHEN** a human caller lists enrollment invitations
- **THEN** the ordinary issuer sees its own records, while an administrator can also request the wider inventory.

[Source](../../../internal/hub/workers/invitations.go) · [TestListShowsOwnKeysAndAdminsCanSeeAll](../../../internal/hub/workers/invitations_test.go)

<!-- transition {"id":"hub-enrollment.list-invitations","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"list-invitations","outcome":"listed","stay":"The listed states can be refreshed without consuming an invitation.","expect":{"ordinaryListOwnerScoped":true,"administratorAllSupported":true},"source":["code:internal/hub/workers/invitations.go","cli:invitation_list","op:invitation_list","web:GET /invitations"],"paths":["internal/hub/api/h_invitation_codes.go","internal/hub/web/page_invitations.go"],"test":"internal/hub/workers/invitations_test.go::TestListShowsOwnKeysAndAdminsCanSeeAll","via":["test"],"logs":[],"noLog":"The inventory operation changes no enrollment credential."} -->

#### Scenario: Invitation devices panel lists current eligible rows

- **WHEN** an eligible user opens the devices panel for the invitation
- **THEN** it lists devices enrolled using the requested invitation and supplies approval controls according to current state.

[Source](../../../internal/hub/web/page_invite_qr.go) · [TestInvitationDevicesPanel](../../../internal/hub/web/page_invite_qr_test.go)

<!-- transition {"id":"hub-enrollment.invite-device-list","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"inspect-invitation-devices","outcome":"listed","stay":"The user can choose a pending device for approval or rejection.","expect":{"invitationScoped":true,"pendingApprovalControlsPresent":true},"source":["code:internal/hub/web/page_invite_qr.go","web:GET /invitations/{id}/devices"],"paths":["internal/hub/api/h_workers_list.go"],"test":"internal/hub/web/page_invite_qr_test.go::TestInvitationDevicesPanel","via":["test"],"logs":[],"noLog":"Listing the invitation's devices does not decide any approval."} -->

#### Scenario: Invitation-device reject uses pending-only removal

- **WHEN** a person uses the rejection control for a pending invitation device
- **THEN** the web action sends its Worker identity to the pending-only Worker removal operation.

[Source](../../../internal/hub/web/page_invite_qr.go) · [TestInvitationDevicePosts](../../../internal/hub/web/page_invite_qr_test.go)

<!-- transition {"id":"hub-enrollment.invite-device-reject","from":"hub-enrollment.enrolled-pending","to":"hub-enrollment.request-rejected","actor":"browser-user","event":"reject-invitation-device","outcome":"rejected","expect":{"pendingOnlyRequested":true},"source":["code:internal/hub/web/page_invite_qr.go","web:POST /invitations/{id}/devices/{worker}/reject"],"paths":["internal/hub/api/h_workers_remove.go","internal/hub/workers/remove.go"],"test":"internal/hub/web/page_invite_qr_test.go::TestInvitationDevicePosts","via":["test"],"logs":[],"noLog":"The web fixture verifies dispatch arguments without mutating a real Worker store."} -->

#### Scenario: Registration list and live badge reflect recipient scope

- **WHEN** an administrator or a linked user opens registration requests
- **THEN** the Hub shows the requests visible to that caller and supplies admin-only confirmation information only for the administrator view.

[Source](../../../internal/hub/workers/registration_approve.go) · [TestRegistrationsMenuListByRole](../../../internal/hub/web/page_registrations_test.go)

<!-- transition {"id":"hub-enrollment.registration-list","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"list-registrations","outcome":"listed","stay":"Subsequent approved or rejected requests can update the visible list.","expect":{"ordinaryListOwnerScoped":true,"adminConfirmationVisible":true},"source":["code:internal/hub/workers/registration_approve.go","cli:registration_request_list","migration:hub/0047_registration","op:registration_request_list","web:GET /registrations"],"paths":["internal/hub/api/h_registration_requests.go","internal/hub/web/page_registrations.go"],"test":"internal/hub/web/page_registrations_test.go::TestRegistrationsMenuListByRole","via":["test"],"logs":[],"noLog":"The registration list does not approve any record."} -->

#### Scenario: Pending registration changes refresh the authorized page

- **WHEN** an eligible registration exists and the Hub publishes a registration-menu event
- **THEN** the browser's live registrations path refreshes the applicable registration list.

[Source](../../../internal/hub/web/page_registrations.go) · [TestRegistrationsMenuEvent](../../../internal/hub/web/page_registrations_test.go)

<!-- transition {"id":"hub-enrollment.registration-live","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"refresh-registration-list","outcome":"updated","stay":"The list continues to follow registrations within current scope.","expect":{"registrationChangeDelivered":true},"source":["code:internal/hub/web/page_registrations.go","web:GET /live/registrations"],"paths":["internal/hub/api/events.go","internal/hub/workers/events.go"],"test":"internal/hub/web/page_registrations_test.go::TestRegistrationsMenuEvent","via":["test"],"logs":[],"noLog":"The live event refresh reads current state."} -->

#### Scenario: Infrastructure file key enrolls for its configured or default owner

- **WHEN** a Worker authenticates an eligible infrastructure key loaded from the Hub's private configuration
- **THEN** the Hub records a pending infrastructure Worker under the bootstrap administrator by default or the configured active owner.

[Source](../../../internal/hub/workers/enroll.go) · [TestInfrastructureKeyFileEnrollsForTheDefaultOwner](../../../internal/hub/workers/enroll_test.go)

<!-- transition {"id":"hub-enrollment.infrastructure-owner","from":"hub-enrollment.key-available","to":"hub-enrollment.enrolled-pending","actor":"worker","event":"use-infrastructure-key","outcome":"pending","expect":{"kind":"infrastructure","pending":true,"defaultAndConfiguredOwnerSupported":true},"source":["code:internal/hub/workers/enroll.go","setting:infra_default_owner"],"paths":["internal/hub/server/mod_invitations.go","internal/hub/store/invitations.go"],"test":"internal/hub/workers/enroll_test.go::TestInfrastructureKeyFileEnrollsForTheDefaultOwner","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Infrastructure file key expires based on its first load

- **WHEN** a Worker tries the original file key after its default validity has elapsed
- **THEN** the Hub refuses with invite_expired even though the same file is still present.

[Source](../../../internal/hub/workers/enroll.go) · [TestInfrastructureKeyFileEnrollsForTheDefaultOwner](../../../internal/hub/workers/enroll_test.go)

<!-- transition {"id":"hub-enrollment.infrastructure-expiry","from":"hub-enrollment.key-available","to":"hub-enrollment.invitation-ended","actor":"worker","event":"use-infrastructure-key","outcome":"expired","requires":["pending","expired"],"expect":{"code":"invite_expired","configuredFileStillPresent":true},"source":["code:internal/hub/workers/enroll.go","setting:infra_invite_key_days"],"paths":["internal/hub/server/mod_invitations.go","internal/hub/store/invitations.go"],"test":"internal/hub/workers/enroll_test.go::TestInfrastructureKeyFileEnrollsForTheDefaultOwner","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Invitation and API key pages load onboarding behavior from the Hub origin

- **WHEN** a signed-in user requests the onboarding script and inspects a page loading it
- **THEN** the Hub serves the script as JavaScript with no-sniff and the page loads it from its own origin.

[Source](../../../internal/hub/web/page_invitations.go) · [TestOnboardingScriptRoute](../../../internal/hub/web/page_onboarding_test.go)

<!-- transition {"id":"hub-enrollment.onboarding-script","from":"hub.signed-in","to":"hub.signed-in","actor":"browser-user","event":"load-onboarding-script","outcome":"served","stay":"The script enables the page's disclosed copy control.","expect":{"status":200,"noSniff":true,"sameOriginSource":true},"source":["code:internal/hub/web/page_invitations.go","web:GET /onboarding.js"],"paths":["internal/hub/web/templates/invitations.html","internal/hub/web/templates/apikeys.html"],"test":"internal/hub/web/page_onboarding_test.go::TestOnboardingScriptRoute","via":["test"],"logs":[],"noLog":"The asset request consumes no invitation or API key."} -->
