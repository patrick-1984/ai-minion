# Native Worker enrollment and registration Specification

## Purpose

A native Worker joins using an invitation credential or an authorized registration flow. It protects pending join material and resumes an interrupted join with the same Worker identity.

## Requirements

### Requirement: Complete invitation enrollment only against the authenticated current Hub

The Worker SHALL persist the Worker key before contacting the Hub, verify the expected Hub root before using an invitation secret, and commit its paired identity only after an eligible authenticated welcome. A retry SHALL preserve the existing Worker key.

#### Scenario: Invitation enrollment stores the Worker identity after welcome

- **WHEN** the Worker starts with a valid invitation for the authenticated Hub
- **THEN** it persists the Worker key, performs enrollment, and records the Hub root and certificate with the welcomed Worker identifier.

[Source](../../../internal/worker/agent/enroll_invite.go) · [TestInvitationEnrollmentCommitsRootPinChainZeroAndTheCertificateRatchetOnlyAfterWelcome](../../../internal/worker/agent/enroll_invite_cert_test.go)

<!-- transition {"id":"worker-enrollment.invite-enroll","from":"worker.ready","to":"worker-enrollment.enrolled-local","actor":"worker","event":"use-invitation","outcome":"enrolled","entry":true,"expect":{"enrollmentSaved":true,"rootSequence":0,"certificateMemorySaved":true},"source":["code:internal/worker/agent/enroll_invite.go","migration:worker/0005_enrollment","prestart:enroll_invite","setting:invite_key"],"paths":["internal/worker/agent/enrollment.go","internal/worker/store/enrollment.go"],"test":"internal/worker/agent/enroll_invite_cert_test.go::TestInvitationEnrollmentCommitsRootPinChainZeroAndTheCertificateRatchetOnlyAfterWelcome","via":["test"],"logs":[],"noLog":"The client acceptance probe tracks the local enrollment commit."} -->

#### Scenario: Wrong Hub root prevents invitation disclosure

- **WHEN** the configured Hub presents an authenticated root different from the one named by the invitation
- **THEN** the Worker rejects the connection before sending the secret and reports the expected and observed public fingerprints.

[Source](../../../internal/worker/agent/enroll_invite.go) · [TestHookWithAWrongHubIdentityAbortsBeforeSendingTheSecretAndNamesBothFingerprints](../../../internal/worker/agent/enroll_invite_test.go)

<!-- transition {"id":"worker-enrollment.invite-wrong-root","from":"worker.ready","to":"worker.ready","actor":"worker","event":"use-invitation","outcome":"hub-mismatch","stay":"The operator can provide the intended Hub address.","expect":{"inviteSecretSent":false,"bothFingerprintsShown":true},"source":["code:internal/worker/agent/enroll_invite.go"],"paths":["internal/transport/handshake.go"],"test":"internal/worker/agent/enroll_invite_test.go::TestHookWithAWrongHubIdentityAbortsBeforeSendingTheSecretAndNamesBothFingerprints","via":["test"],"logs":[],"noLog":"The local refusal prevents the remote enrollment operation."} -->

#### Scenario: Invitation welcome at expiration does not create pairing

- **WHEN** the authenticated Hub sends its welcome at or after the serving certificate deadline
- **THEN** the Worker refuses the welcome and leaves its enrollment uncommitted.

[Source](../../../internal/worker/agent/enroll_invite.go) · [TestInviteEnrollerDoesNotCommitAWelcomeThatCameInAfterTheDeadline](../../../internal/worker/agent/enroll_expiry_test.go)

<!-- transition {"id":"worker-enrollment.invite-late-welcome","from":"worker.ready","to":"worker.ready","actor":"worker","event":"use-invitation","outcome":"expired","stay":"A new attempt requires a current valid certificate.","requires":["enrolled","hub-mismatch","expired","interrupted"],"expect":{"enrollmentSaved":false},"source":["code:internal/worker/agent/enroll_invite.go"],"paths":["internal/worker/agent/enroll_admission.go"],"test":"internal/worker/agent/enroll_expiry_test.go::TestInviteEnrollerDoesNotCommitAWelcomeThatCameInAfterTheDeadline","via":["test"],"logs":[],"noLog":"The deadline guard stops the enrollment commit."} -->

#### Scenario: Interrupted invitation attempt leaves a stable local key

- **WHEN** enrollment stops after creating the native Worker key and before a welcome is committed
- **THEN** the next invocation can reuse that same key to complete the enrollment.

[Source](../../../internal/worker/agent/enroll_invite.go) · [TestEnrollRetryAfterACrashKeepsTheSameKeyPair](../../../internal/worker/agent/enroll_invite_test.go)

<!-- transition {"id":"worker-enrollment.invite-interrupted","from":"worker.ready","to":"worker-enrollment.invite-resume","actor":"worker","event":"use-invitation","outcome":"interrupted","expect":{"firstEnrollmentCommitted":false,"retryReusesWorkerKey":true},"source":["code:internal/worker/agent/enroll_invite.go"],"paths":["internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/enroll_invite_test.go::TestEnrollRetryAfterACrashKeepsTheSameKeyPair","via":["test"],"logs":[],"noLog":"No completed local enrollment is recorded by the interrupted operation."} -->

#### Scenario: A retry after interrupted invitation commits the original identity

- **WHEN** the Worker repeats a valid invitation after recovering an interruption
- **THEN** it commits using the same persisted Worker public key.

[Source](../../../internal/worker/agent/enroll_invite.go) · [TestEnrollRetryAfterACrashKeepsTheSameKeyPair](../../../internal/worker/agent/enroll_invite_test.go)

<!-- transition {"id":"worker-enrollment.invite-resume","from":"worker-enrollment.invite-resume","to":"worker-enrollment.enrolled-local","actor":"worker","event":"retry-invitation","outcome":"enrolled","expect":{"sameWorkerPublicKey":true,"enrollmentSaved":true},"source":["code:internal/worker/agent/enroll_invite.go"],"paths":["internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/enroll_invite_test.go::TestEnrollRetryAfterACrashKeepsTheSameKeyPair","via":["test"],"logs":[],"noLog":"The probe checks local key and enrollment persistence."} -->

#### Scenario: Successful enrollment erases the stored invitation setting

- **WHEN** initial enrollment succeeds using the invitation from the Worker configuration file
- **THEN** the Worker removes the consumed setting from that file.

[Source](../../../internal/worker/agent/enroll_invite.go) · [TestHookRemovesAnInviteKeyStoredInTheConfigFileAfterEnrollment](../../../internal/worker/agent/enroll_invite_test.go)

<!-- transition {"id":"worker-enrollment.invite-config-cleanup","from":"worker-enrollment.enrolled-local","to":"worker-enrollment.enrolled-local","actor":"worker","event":"clear-invitation-setting","outcome":"cleared","stay":"The committed enrollment can start without the secret.","expect":{"configuredInvitePresent":false},"source":["code:internal/worker/agent/enroll_invite.go"],"test":"internal/worker/agent/enroll_invite_test.go::TestHookRemovesAnInviteKeyStoredInTheConfigFileAfterEnrollment","via":["test"],"logs":[],"noLog":"Erasing a consumed local config setting makes no second enrollment request."} -->

#### Scenario: Interrupted explicit join can recover its Hub address

- **WHEN** the Worker has a pending join and no overriding configured Hub URL
- **THEN** the connector recovers the matching pending join's Hub address.

[Source](../../../internal/worker/agent/enroll_invite.go) · [TestConnectorRecoversTheHubOfAnInterruptedJoin](../../../internal/worker/agent/enroll_recover_test.go)

<!-- transition {"id":"worker-enrollment.recover-hub","from":"worker-enrollment.invite-resume","to":"worker-enrollment.invite-resume","actor":"worker","event":"resolve-pending-hub","outcome":"recovered","stay":"The recovered URL points to the same enrollment being resumed.","expect":{"pendingHubRecovered":true},"source":["code:internal/worker/agent/enroll_invite.go"],"paths":["internal/worker/agent/mod_connector.go"],"test":"internal/worker/agent/enroll_recover_test.go::TestConnectorRecoversTheHubOfAnInterruptedJoin","via":["test"],"logs":[],"noLog":"Address recovery reads protected local join state."} -->

### Requirement: Keep code proof and resume state scoped to the current enrollment

The Worker SHALL use code proof under the selected Hub identity and preserve resumable enrollment state without persisting the code. A cleared or changed local enrollment generation SHALL prevent stale completion.

#### Scenario: Enrollment code is used without storing the code text

- **WHEN** a Worker completes a valid pairing-code exchange and receives its welcome
- **THEN** the Worker stores the welcomed identity while the provided code remains absent from persisted state.

[Source](../../../internal/worker/agent/enroll_code.go) · [TestWorkerEnrollCodeKeepsTheCodeInMemoryOnly](../../../internal/worker/agent/enroll_code_test.go)

<!-- transition {"id":"worker-enrollment.code-remember","from":"worker.ready","to":"worker-enrollment.enrolled-local","actor":"worker","event":"use-pairing-code","outcome":"enrolled","expect":{"enrollmentSaved":true,"codePersisted":false},"source":["code:internal/worker/agent/enroll_code.go","feature:enroll.code"],"paths":["internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/enroll_code_test.go::TestWorkerEnrollCodeKeepsTheCodeInMemoryOnly","via":["test"],"logs":[],"noLog":"The probe checks the files and excludes code text from Worker output."} -->

#### Scenario: Interrupted code exchange can be resumed after process restart

- **WHEN** the code exchange reached the protected resume step and the welcome was lost
- **THEN** reopening the Worker retains the same key and root for its next attempt.

[Source](../../../internal/worker/agent/enroll_code.go) · [TestWorkerEnrollCodeResumesAfterARestart](../../../internal/worker/agent/enroll_code_test.go)

<!-- transition {"id":"worker-enrollment.code-interrupted","from":"worker.ready","to":"worker-enrollment.code-resume","actor":"worker","event":"use-pairing-code","outcome":"interrupted","requires":["enrolled","interrupted"],"expect":{"sameKeyOnRetry":true,"resumePresent":true},"source":["code:internal/worker/agent/enroll_code.go"],"paths":["internal/worker/store/enroll_resume.go"],"test":"internal/worker/agent/enroll_code_test.go::TestWorkerEnrollCodeResumesAfterARestart","via":["test"],"logs":[],"noLog":"The resume row records the tentative identity and is not final enrollment."} -->

#### Scenario: Code retry for the recorded root completes pairing

- **WHEN** the Worker repeats the code through the same authenticated Hub after restart
- **THEN** the original identity completes enrollment and the temporary resume state is cleaned up.

[Source](../../../internal/worker/agent/enroll_code.go) · [TestWorkerEnrollCodeResumesAfterARestart](../../../internal/worker/agent/enroll_code_test.go)

<!-- transition {"id":"worker-enrollment.code-resume","from":"worker-enrollment.code-resume","to":"worker-enrollment.enrolled-local","actor":"worker","event":"resume-code-enrollment","outcome":"enrolled","expect":{"enrollmentSaved":true,"sameWorkerKey":true},"source":["code:internal/worker/agent/enroll_code.go","migration:worker/0015_enroll_resume"],"paths":["internal/worker/store/enroll_resume.go"],"test":"internal/worker/agent/enroll_code_test.go::TestWorkerEnrollCodeResumesAfterARestart","via":["test"],"logs":[],"noLog":"The verification checks completion of the already pending local enrollment."} -->

#### Scenario: A foreign root cannot claim an existing resume record

- **WHEN** a code retry reaches a Hub root different from its saved attempt
- **THEN** the Worker rejects the peer and keeps the original pending root.

[Source](../../../internal/worker/agent/enroll_code.go) · [TestWorkerEnrollCodeRefusesAnotherRootOnARetry](../../../internal/worker/agent/enroll_code_test.go)

<!-- transition {"id":"worker-enrollment.code-wrong-resume-root","from":"worker-enrollment.code-resume","to":"worker-enrollment.code-resume","actor":"worker","event":"resume-code-enrollment","outcome":"hub-mismatch","stay":"Retry remains possible with the original authenticated Hub.","requires":["enrolled","hub-mismatch"],"expect":{"foreignEnrollmentSaved":false,"previousRootPreserved":true},"source":["code:internal/worker/agent/enroll_code.go"],"paths":["internal/worker/agent/enrollment.go","internal/transport/handshake.go"],"test":"internal/worker/agent/enroll_code_test.go::TestWorkerEnrollCodeRefusesAnotherRootOnARetry","via":["test"],"logs":[],"noLog":"The foreign peer cannot complete the pending enrollment."} -->

#### Scenario: Lost browser preregistration answer retains a recovery route

- **WHEN** a browser preregistered Worker has admitted the code exchange and loses the subsequent answer
- **THEN** it can resume by using the stored preregistration record for the same Hub and Worker key.

[Source](../../../internal/worker/agent/register.go) · [TestPreRegistrationWorkerAfterLostAnswer](../../../internal/worker/agent/register_test.go)

<!-- transition {"id":"worker-enrollment.prereg-recovery","from":"worker-enrollment.code-resume","to":"worker-enrollment.registration-wait","actor":"worker","event":"recover-preregistration","outcome":"resumed","expect":{"originalRegistrationResumed":true},"source":["code:internal/worker/agent/register.go"],"paths":["internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/register_test.go::TestPreRegistrationWorkerAfterLostAnswer","via":["test"],"logs":[],"noLog":"The recovery uses a local protected record without creating a different Worker key."} -->

### Requirement: Wait for the selected registration and its final approval

The Worker SHALL authenticate the intended Hub, constrain approval page addresses to the checked endpoint, and persist the pending registration of one Hub. Provider choice and browser sign-in may continue the request, while confirmation or rejection ends that request's waiting phase.

#### Scenario: Device sign-in instructions reflect the active registration

- **WHEN** a Worker starts registration with a Hub that supports a provider's device sign-in
- **THEN** the Worker shows the provided authorization instruction and counts that request as waiting.

[Source](../../../internal/worker/agent/register.go) · [TestWorkerRegisterDeviceSignIn](../../../internal/worker/agent/register_test.go)

<!-- transition {"id":"worker-enrollment.register-start","from":"worker.ready","to":"worker-enrollment.registration-wait","actor":"worker","event":"register-with-hub","outcome":"waiting","expect":{"deviceSignInDisplayed":true,"pendingRegistration":true},"source":["code:internal/worker/agent/register.go","feature:register","frame:register.pending"],"paths":["internal/transport/handshake.go"],"test":"internal/worker/agent/register_test.go::TestWorkerRegisterDeviceSignIn","via":["test"],"logs":[],"noLog":"The pending instructions are read before final local enrollment."} -->

#### Scenario: Unverified Hub page address is refused

- **WHEN** the remote registration response points to a different or unverified Hub browser endpoint
- **THEN** the Worker refuses to direct the user to the unverified registration page.

[Source](../../../internal/worker/agent/register.go) · [TestWorkerRegisterHubPageOnTheCheckedAddress](../../../internal/worker/agent/register_test.go)

<!-- transition {"id":"worker-enrollment.register-foreign-page","from":"worker.ready","to":"worker.ready","actor":"worker","event":"register-with-hub","outcome":"address-refused","stay":"An operator can reconnect to the originally checked Hub.","requires":["waiting","address-refused"],"expect":{"foreignPageAccepted":false},"source":["code:internal/worker/agent/register.go"],"paths":["internal/transport/ws.go"],"test":"internal/worker/agent/register_test.go::TestWorkerRegisterHubPageOnTheCheckedAddress","via":["test"],"logs":[],"noLog":"The unverified address does not result in a completed local enrollment."} -->

#### Scenario: A pending device flow can change to browser sign-in

- **WHEN** the Hub changes its pending registration reply from device sign-in to the Hub page
- **THEN** the Worker presents the browser instructions for that request.

[Source](../../../internal/worker/agent/register.go) · [TestWorkerRegisterChangeToPage](../../../internal/worker/agent/register_test.go)

<!-- transition {"id":"worker-enrollment.register-change-mode","from":"worker-enrollment.registration-wait","to":"worker-enrollment.registration-wait","actor":"worker","event":"update-registration","outcome":"browser","stay":"The user can continue authentication on the indicated checked page.","expect":{"method":"page"},"source":["code:internal/worker/agent/register.go"],"paths":["internal/proto/register.go"],"test":"internal/worker/agent/register_test.go::TestWorkerRegisterChangeToPage","via":["test"],"logs":[],"noLog":"Switching pending instructions does not commit the Worker enrollment."} -->

#### Scenario: Provider selection is sent for the pending request

- **WHEN** the Worker is offered multiple registration identity providers and the user chooses one
- **THEN** the choice drives the next sign-in instructions for that request.

[Source](../../../internal/worker/agent/register.go) · [TestWorkerRegisterProviderChoice](../../../internal/worker/agent/register_test.go)

<!-- transition {"id":"worker-enrollment.register-provider-choice","from":"worker-enrollment.registration-wait","to":"worker-enrollment.registration-wait","actor":"worker","event":"update-registration","outcome":"provider-chosen","stay":"The request remains pending during authorization.","requires":["browser","provider-chosen","resumed"],"expect":{"providerSelectionForwarded":true},"source":["code:internal/worker/agent/register.go","feature:register.page_choice","frame:register.choose","local:worker_register_choose"],"paths":["internal/proto/register.go"],"test":"internal/worker/agent/register_test.go::TestWorkerRegisterProviderChoice","via":["test"],"logs":[],"noLog":"Selecting a provider does not complete the underlying registration."} -->

#### Scenario: Reconnect resumes the same pending approval

- **WHEN** the Worker process restarts with a protected pending registration record
- **THEN** the Worker resumes the same registration rather than filing a second request.

[Source](../../../internal/worker/agent/register.go) · [TestWorkerRegisterResume](../../../internal/worker/agent/register_test.go)

<!-- transition {"id":"worker-enrollment.register-resume","from":"worker-enrollment.registration-wait","to":"worker-enrollment.registration-wait","actor":"worker","event":"update-registration","outcome":"resumed","stay":"The original approval can still arrive.","expect":{"samePendingRequest":true},"source":["code:internal/worker/agent/register.go","migration:worker/0016_register_resume"],"paths":["internal/worker/store/enroll_resume.go"],"test":"internal/worker/agent/register_test.go::TestWorkerRegisterResume","via":["test"],"logs":[],"noLog":"Resuming pending state does not create a second registration mutation."} -->

#### Scenario: Approved welcome commits the local registration

- **WHEN** a registered Worker's pending request receives an approved welcome from the authenticated Hub
- **THEN** the Worker saves the corresponding enrollment and drops its pending registration.

[Source](../../../internal/worker/agent/register.go) · [TestWorkerRegisterDeviceSignIn](../../../internal/worker/agent/register_test.go)

<!-- transition {"id":"worker-enrollment.register-approved","from":"worker-enrollment.registration-wait","to":"hub.approved","actor":"worker","event":"resolve-registration","outcome":"approved","expect":{"enrollmentSaved":true,"approvedWelcome":true},"source":["code:internal/worker/agent/register.go","feature:register.check"],"paths":["internal/worker/agent/enrollment.go"],"test":"internal/worker/agent/register_test.go::TestWorkerRegisterDeviceSignIn","via":["test"],"logs":[],"noLog":"The proof checks the Worker's adoption of the Hub's already-approved identity."} -->

#### Scenario: Refused sign-in ends the current waiting flow

- **WHEN** the Hub returns a terminal registration sign-in refusal
- **THEN** the Worker reports the reason and does not commit an enrollment.

[Source](../../../internal/worker/agent/register.go) · [TestWorkerRegisterRefusedSignIn](../../../internal/worker/agent/register_test.go)

<!-- transition {"id":"worker-enrollment.register-refused","from":"worker-enrollment.registration-wait","to":"worker-enrollment.registration-refused","actor":"worker","event":"resolve-registration","outcome":"refused","end":true,"requires":["approved","refused"],"expect":{"enrollmentSaved":false,"terminalRefusalReported":true},"source":["code:internal/worker/agent/register.go"],"paths":["internal/proto/register.go"],"test":"internal/worker/agent/register_test.go::TestWorkerRegisterRefusedSignIn","via":["test"],"logs":[],"noLog":"A terminal refusal creates no enrollment row."} -->

#### Scenario: Committed invitation enrollment starts a native connection

- **WHEN** the Worker starts its regular connector after completing enrollment
- **THEN** it uses connect mode and the committed Hub pin.

[Source](../../../internal/worker/agent/connector.go) · [TestConnectsInConnectModeWithTheStoredPin](../../../internal/worker/agent/connector_test.go)

<!-- transition {"id":"worker-enrollment.connect-enrolled","from":"worker-enrollment.enrolled-local","to":"worker.connected","actor":"worker","event":"start-regular-connection","outcome":"connected","expect":{"mode":"connect","usesStoredPin":true},"source":["code:internal/worker/agent/connector.go"],"paths":["internal/worker/agent/connector_transport.go"],"test":"internal/worker/agent/connector_test.go::TestConnectsInConnectModeWithTheStoredPin","via":["test"],"logs":[],"noLog":"The connector fixture verifies the stored enrollment is used without a new invitation."} -->
