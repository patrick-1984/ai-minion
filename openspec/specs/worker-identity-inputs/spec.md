# Worker identity input and display Specification

## Purpose

The shared identity library accepts supported human-readable public fingerprints and enrollment credential forms. Display and log rendering expose public identity comparisons while suppressing credential values.

## Requirements

### Requirement: Normalize supported public identity comparisons

Fingerprint input SHALL accept the full public fingerprint or supported six-word comparison form. Invalid text SHALL return a safe error, and the shorter comparison SHALL retain its lower precision.

#### Scenario: Full fingerprint or six words yields a matcher for the same public identity

- **WHEN** a user enters a public fingerprint or its six supported comparison words with allowed case or separator differences
- **THEN** the matcher recognizes that public identity and renders the canonical word representation.

[Source](../../../internal/identity/words.go) · [TestParseFingerprintInputRoundTrip](../../../internal/identity/words_test.go)

<!-- transition {"id":"worker-identity-inputs.fingerprint-words","from":"worker-identity-inputs.identity-input","to":"worker-identity-inputs.identity-matched","actor":"operator","event":"parse-fingerprint","outcome":"matched","entry":true,"requires":["matched","invalid"],"expect":{"matchingPublicKeyAccepted":true,"normalizedWords":true},"source":["code:internal/identity/words.go"],"paths":["internal/identity/fingerprint.go"],"test":"internal/identity/words_test.go::TestParseFingerprintInputRoundTrip","via":["test"],"logs":[],"noLog":"Parsing a public identity does not authorize or mutate enrollment."} -->

#### Scenario: Unsafe or invalid fingerprint input yields a safe error

- **WHEN** the input contains the wrong word count, unknown symbols or unsafe display controls
- **THEN** the parser rejects it without surfacing terminal control characters in the returned error text.

[Source](../../../internal/identity/words.go) · [TestParseFingerprintInputErrors](../../../internal/identity/words_test.go)

<!-- transition {"id":"worker-identity-inputs.fingerprint-invalid","from":"worker-identity-inputs.identity-input","to":"worker-identity-inputs.identity-input","actor":"operator","event":"parse-fingerprint","outcome":"invalid","stay":"The operator can provide a correct fingerprint form.","expect":{"matcherReturned":false,"terminalControlsInError":false},"source":["code:internal/identity/words.go"],"paths":["internal/identity/fingerprint.go"],"test":"internal/identity/words_test.go::TestParseFingerprintInputErrors","via":["test"],"logs":[],"noLog":"Input parsing fails before a link or enrollment is attempted."} -->

#### Scenario: Word matcher preserves its limited comparison precision

- **WHEN** the program checks the precision of a matcher made from the six words
- **THEN** the report distinguishes word comparison from the full fingerprint matcher.

[Source](../../../internal/identity/words.go) · [TestFingerprintMatcherZeroAndPrecision](../../../internal/identity/words_test.go)

<!-- transition {"id":"worker-identity-inputs.partial-precision","from":"worker-identity-inputs.identity-matched","to":"worker-identity-inputs.identity-matched","actor":"operator","event":"review-fingerprint-precision","outcome":"classified","stay":"The caller selects the required strength for its trust operation.","expect":{"wordMatcherReportedAsFull":false,"fullMatcherReportedAsFull":true},"source":["code:internal/identity/words.go"],"paths":["internal/worker/agent/hubexpect.go"],"test":"internal/identity/words_test.go::TestFingerprintMatcherZeroAndPrecision","via":["test"],"logs":[],"noLog":"The comparison matches a public value without disclosing a credential."} -->

### Requirement: Validate enrollment credential forms and redact them when formatted

A pairing code SHALL be normalized only under the supported alphabet, length and display rules. A structured join token SHALL validate its Hub field and invitation credential and SHALL redact secret data from ordinary formatting.

#### Scenario: Pairing code input has a canonical representation

- **WHEN** a user enters a supported pairing code using allowed spacing, case or common visual aliases
- **THEN** the parser produces the same canonical code for that supported identity.

[Source](../../../internal/identity/paircode.go) · [TestParsePairingCodeAliases](../../../internal/identity/paircode_test.go)

<!-- transition {"id":"worker-identity-inputs.code-normalized","from":"worker-identity-inputs.credential-input","to":"worker-identity-inputs.credential-valid","actor":"operator","event":"parse-pairing-code","outcome":"valid","entry":true,"requires":["valid","invalid"],"expect":{"confusableAliasesNormalized":true},"source":["code:internal/identity/paircode.go"],"paths":["internal/cli/worker_code_input.go"],"test":"internal/identity/paircode_test.go::TestParsePairingCodeAliases","via":["test"],"logs":[],"noLog":"Only the intended enrollment path may consume the normalized credential."} -->

#### Scenario: Malformed pairing code is rejected before use

- **WHEN** the supplied pairing code uses disallowed symbols or an unsupported length
- **THEN** parsing fails with the pairing-code error.

[Source](../../../internal/identity/paircode.go) · [TestParsePairingCodeRejects](../../../internal/identity/paircode_test.go)

<!-- transition {"id":"worker-identity-inputs.code-invalid","from":"worker-identity-inputs.credential-input","to":"worker-identity-inputs.credential-input","actor":"operator","event":"parse-pairing-code","outcome":"invalid","stay":"A valid short or long form can be entered again.","expect":{"accepted":false},"source":["code:internal/identity/paircode.go"],"test":"internal/identity/paircode_test.go::TestParsePairingCodeRejects","via":["test"],"logs":[],"noLog":"The invalid parse does not start a connection."} -->

#### Scenario: Long pairing code preserves its full length after round trip

- **WHEN** a long pairing code is formatted for use and parsed with the allowed differences
- **THEN** its canonical representation contains twelve characters and represents the same code.

[Source](../../../internal/identity/paircode.go) · [TestLongCode](../../../internal/identity/paircode_test.go)

<!-- transition {"id":"worker-identity-inputs.code-long","from":"worker-identity-inputs.credential-valid","to":"worker-identity-inputs.credential-valid","actor":"operator","event":"check-long-code","outcome":"matched","stay":"The accepted code remains available for enrollment use.","expect":{"canonicalLength":12,"roundTripMatches":true},"source":["code:internal/identity/paircode.go"],"test":"internal/identity/paircode_test.go::TestLongCode","via":["test"],"logs":[],"noLog":"The probe checks synthetic code round trips without emitting credential values."} -->

#### Scenario: Malformed structured join token is rejected

- **WHEN** a join token has malformed encoding, unsupported Hub URL or invalid credential fields
- **THEN** the parser refuses it without completing a join request.

[Source](../../../internal/identity/jointoken.go) · [TestParseJoinTokenIsStrict](../../../internal/identity/jointoken_test.go)

<!-- transition {"id":"worker-identity-inputs.join-invalid","from":"worker-identity-inputs.credential-input","to":"worker-identity-inputs.credential-input","actor":"operator","event":"parse-join-token","outcome":"refused","stay":"A valid token with the intended Hub can be used.","requires":["refused","parsed"],"expect":{"joinTokenAccepted":false},"source":["code:internal/identity/jointoken.go"],"paths":["internal/identity/invite.go"],"test":"internal/identity/jointoken_test.go::TestParseJoinTokenIsStrict","via":["test"],"logs":[],"noLog":"Parsing refuses before use of the credential."} -->

#### Scenario: Structured join token keeps Hub and invitation together

- **WHEN** the supplied join token carries the supported encoding and valid Hub and invitation fields
- **THEN** the parser gives the same Hub and invitation when the value is decoded and encoded again.

[Source](../../../internal/identity/jointoken.go) · [TestJoinTokenRoundTrip](../../../internal/identity/jointoken_test.go)

<!-- transition {"id":"worker-identity-inputs.join-valid","from":"worker-identity-inputs.credential-input","to":"worker-identity-inputs.credential-valid","actor":"operator","event":"parse-join-token","outcome":"parsed","expect":{"hubAndCredentialRoundTrip":true},"source":["code:internal/identity/jointoken.go"],"paths":["internal/identity/invite.go"],"test":"internal/identity/jointoken_test.go::TestJoinTokenRoundTrip","via":["test"],"logs":[],"noLog":"The successful parse returns a protected value to its caller."} -->

#### Scenario: Ordinary formatting of join token hides the credential

- **WHEN** the program formats a parsed join token for display or structured logging
- **THEN** the result shows public Hub and fingerprint fields and omits the invitation secret and encoded token.

[Source](../../../internal/identity/jointoken.go) · [TestJoinTokenNeverPrintsTheSecret](../../../internal/identity/jointoken_test.go)

<!-- transition {"id":"worker-identity-inputs.join-redacted","from":"worker-identity-inputs.credential-valid","to":"worker-identity-inputs.credential-valid","actor":"caller","event":"format-join-token","outcome":"redacted","stay":"The original token is available only through the explicit credential path.","expect":{"publicAddressPresent":true,"publicFingerprintPresent":true,"secretPresent":false,"encodedTokenPresent":false},"source":["code:internal/identity/jointoken.go"],"paths":["internal/identity/invite.go"],"test":"internal/identity/jointoken_test.go::TestJoinTokenNeverPrintsTheSecret","via":["test"],"logs":[],"noLog":"The test verifies that formatting and log output omit the protected values."} -->
