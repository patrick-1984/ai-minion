# CLI Hub Sign-In Specification

## Purpose

The command line can retain a Hub-issued user credential from a browser-backed approval. The credential remains bound to that Hub and can be explicitly revoked without changing credentials on other machines. It permits scoped API actions. Browser-session-only actions require a browser session.

## Requirements

### Requirement: Use a verified Hub and current sign-in choice

The CLI SHALL require a verified HTTPS Hub for login. It SHALL show a provider device or Hub browser approval path when offered, poll its own attempt and distinguish approval, refusal and an unsupported Hub.

#### Scenario: Request an approval from the selected verified Hub

- **WHEN** the operator starts CLI sign-in against a Hub that supports the flow
- **THEN** the CLI shows the Hub-provided approval address and code and polls until the user signs in

[Source](../../../internal/cli/login.go) · [TestLoginWritesAPrivateFileAndNeverPrintsTheKey](../../../internal/cli/login_test.go)

<!-- transition {"id":"cli-hub-login.start","from":"cli-hub-login.login-request","to":"cli-hub-login.awaiting-approval","actor":"operator","event":"login","outcome":"pending","entry":true,"requires":["pending","insecure"],"expect":{"approvalAddressShown":true,"pollsForApproval":true},"source":["code:internal/cli/login.go","cli:login","http:POST /api/v1/auth/cli/start"],"test":"internal/cli/login_test.go::TestLoginWritesAPrivateFileAndNeverPrintsTheKey","via":["test"],"logs":[],"noLog":"The initial command displays an approval request without printing a login credential."} -->

#### Scenario: Refuse sign-in without verified HTTPS

- **WHEN** the selected Hub URL is HTTP, requests insecure TLS or does not offer CLI login
- **THEN** the command reports a refusal without writing a credential file

[Source](../../../internal/cli/login.go) · [TestLoginNeedsVerifiedTLSAndAHubThatOffersIt](../../../internal/cli/login_test.go)

<!-- transition {"id":"cli-hub-login.verified-only","from":"cli-hub-login.login-request","to":"cli-hub-login.login-refused","actor":"operator","event":"login","outcome":"insecure","end":true,"expect":{"credentialSaved":false},"source":["code:internal/cli/login.go","cli:login"],"test":"internal/cli/login_test.go::TestLoginNeedsVerifiedTLSAndAHubThatOffersIt","via":["test"],"logs":[],"noLog":"The CLI rejects the sign-in before persisting a credential."} -->

#### Scenario: Show the selected provider or Hub-page alternative

- **WHEN** the Hub advertises multiple sign-in options or reports device sign-in unavailable
- **THEN** the CLI offers the appropriate choices and can present the Hub-page path

[Source](../../../internal/cli/login.go) · [TestLoginDeviceSignInFallbackAndProviderChoice](../../../internal/cli/login_test.go)

<!-- transition {"id":"cli-hub-login.provider-choice","from":"cli-hub-login.awaiting-approval","to":"cli-hub-login.awaiting-approval","actor":"operator","event":"choose-provider","outcome":"browser-offered","stay":"Complete sign-in on the chosen verified browser path.","expect":{"providerChoiceAvailable":true,"hubPageAlternative":true},"source":["code:internal/cli/login.go","cli:login"],"test":"internal/cli/login_test.go::TestLoginDeviceSignInFallbackAndProviderChoice","via":["test"],"logs":[],"noLog":"Choosing a provider does not expose a credential."} -->

### Requirement: Persist a private credential only after completed approval

On completed approval the CLI SHALL write the login credential privately and omit its value from outputs. Later eligible commands SHALL use it only for the Hub it names. A refused, interrupted or unsaved sign-in SHALL leave no misleading new local login state.

#### Scenario: Persist the issued key without printing it on approval

- **WHEN** the selected Hub completes the operator’s sign-in
- **THEN** the CLI stores the address and issued login key in a private file and never prints the key

[Source](../../../internal/cli/login.go) · [TestLoginWritesAPrivateFileAndNeverPrintsTheKey](../../../internal/cli/login_test.go)

<!-- transition {"id":"cli-hub-login.save","from":"hub-login.key-delivered","to":"hub.cli-authenticated","actor":"operator","event":"finish-login","outcome":"saved","requires":["saved","failed"],"expect":{"privateFile":true,"credentialPrinted":false},"source":["code:internal/cli/login.go","cli:login","http:POST /api/v1/auth/cli/poll"],"paths":["internal/client/hub.go"],"test":"internal/cli/login_test.go::TestLoginWritesAPrivateFileAndNeverPrintsTheKey","via":["test"],"logs":[],"noLog":"The CLI writes a local credential file. The Hub owns completion audit."} -->

#### Scenario: Leave the new credential absent if sign-in cannot finish

- **WHEN** the Hub refuses the approval
- **THEN** the CLI reports failure without claiming a new saved sign-in

[Source](../../../internal/cli/login.go) · [TestLoginRefusedOrNotSaved](../../../internal/cli/login_test.go)

<!-- transition {"id":"cli-hub-login.refused-login","from":"cli-hub-login.awaiting-approval","to":"cli-hub-login.login-refused","actor":"operator","event":"finish-login","outcome":"refused","end":true,"expect":{"newCredentialSaved":false},"source":["code:internal/cli/login.go","cli:login"],"paths":["internal/client/hub.go"],"test":"internal/cli/login_test.go::TestLoginRefusedOrNotSaved","via":["test"],"logs":[],"noLog":"No new local sign-in is recorded as successful."} -->

#### Scenario: Bind the saved sign-in to its Hub

- **WHEN** a client attempts to use a login credential file with a different Hub address
- **THEN** the client refuses the mismatched destination without forwarding the key elsewhere

[Source](../../../internal/client/hub.go) · [TestLoginKeyGoesOnlyToTheHubOfTheSignIn](../../../internal/client/login_test.go)

<!-- transition {"id":"cli-hub-login.bound-file","from":"hub.cli-authenticated","to":"hub.cli-authenticated","actor":"operator","event":"read-login","outcome":"selected-hub","stay":"Use the Hub that issued this credential or start a separate sign-in.","expect":{"credentialSentToOtherHub":false},"source":["code:internal/client/hub.go"],"test":"internal/client/login_test.go::TestLoginKeyGoesOnlyToTheHubOfTheSignIn","via":["test"],"logs":[],"noLog":"Credential selection refuses before authenticating to an unintended target."} -->

### Requirement: Revoke only the local sign-in under its stored trust

Replacing a successful login SHALL revoke the previously stored CLI key with its own Hub trust before installing the replacement. Logout SHALL delete local state only after the issuing Hub confirms revocation. Failed or uncertain revocation SHALL preserve the credential record for recovery.

#### Scenario: Replace the current login without affecting other machines

- **WHEN** the operator completes a replacement sign-in
- **THEN** the command signs out the only key referenced by its earlier local record and saves the new login

[Source](../../../internal/cli/login.go) · [TestLoginAgainSignsOutTheKeyOfItsOwnFileAndNoOther](../../../internal/cli/login_test.go)

<!-- transition {"id":"cli-hub-login.replace","from":"hub.cli-authenticated","to":"hub.cli-authenticated","actor":"operator","event":"replace-login","outcome":"replaced","stay":"Continue using the new private login record.","expect":{"earlierLocalKeyRevoked":true,"unrelatedKeysRevoked":false},"source":["code:internal/cli/login.go","cli:login"],"paths":["internal/client/hub.go"],"test":"internal/cli/login_test.go::TestLoginAgainSignsOutTheKeyOfItsOwnFileAndNoOther","via":["test"],"logs":[],"noLog":"The CLI revokes by authenticated Hub request. The Hub owns audit."} -->

#### Scenario: Keep the earlier trust settings when replacing a login at another Hub

- **WHEN** the new verified login is for a different Hub
- **THEN** the earlier stored Hub trust is used to sign out the earlier key at its original address

[Source](../../../internal/cli/login.go) · [TestLoginAgainAtAnotherHubKeepsTheTrustOfTheEarlierHub](../../../internal/cli/login_twohubs_test.go)

<!-- transition {"id":"cli-hub-login.two-hubs","from":"hub.cli-authenticated","to":"hub.cli-authenticated","actor":"operator","event":"replace-login","outcome":"different-hub","stay":"Use the new Hub after successful replacement.","requires":["replaced","different-hub"],"expect":{"earlierHubTrustPreserved":true,"credentialSentToWrongHub":false},"source":["code:internal/cli/login.go","cli:login"],"paths":["internal/client/hub.go"],"test":"internal/cli/login_twohubs_test.go::TestLoginAgainAtAnotherHubKeepsTheTrustOfTheEarlierHub","via":["test"],"logs":[],"noLog":"Each credential action uses one selected Hub. Its Hub audit is outside the CLI test."} -->

#### Scenario: Revoke the current key and delete its local file on confirmation

- **WHEN** the user logs out and the issuing Hub confirms the key revocation
- **THEN** the CLI deletes only its local login record after the confirmed remote result

[Source](../../../internal/cli/login.go) · [TestLoginLogoutRevokesAndDeletesTheFile](../../../internal/cli/login_test.go)

<!-- transition {"id":"cli-hub-login.logout","from":"hub.cli-authenticated","to":"cli-hub-login.logged-out","actor":"operator","event":"logout","outcome":"revoked","end":true,"requires":["revoked","uncertain"],"expect":{"remoteRevoked":true,"fileExists":false},"source":["code:internal/cli/login.go","cli:logout"],"paths":["internal/client/hub.go"],"test":"internal/cli/login_test.go::TestLoginLogoutRevokesAndDeletesTheFile","via":["test"],"logs":[],"noLog":"The CLI checks remote confirmation before deletion. The revocation audit belongs to the Hub."} -->

#### Scenario: Keep the file if the Hub does not confirm revocation

- **WHEN** the issuing Hub no longer accepts the key and does not confirm revocation
- **THEN** the CLI leaves the local record for a later definitive logout

[Source](../../../internal/cli/login.go) · [TestLoginLogoutOfAKeyTheHubEnded](../../../internal/cli/login_test.go)

<!-- transition {"id":"cli-hub-login.logout-uncertain","from":"hub.cli-authenticated","to":"hub.cli-authenticated","actor":"operator","event":"logout","outcome":"uncertain","stay":"Retry after the Hub can give a definitive answer.","expect":{"fileExists":true},"source":["code:internal/cli/login.go","cli:logout"],"paths":["internal/client/hub.go"],"test":"internal/cli/login_test.go::TestLoginLogoutOfAKeyTheHubEnded","via":["test"],"logs":[],"noLog":"No confirmed remote state change exists to justify deleting the credential."} -->
