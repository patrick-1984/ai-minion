# Client endpoint and operation boundaries Specification

## Purpose

The CLI and MCP clients use the selected Hub or trusted local Worker endpoint. Their bounded exchange, trust and credential handling preserve request identity and the final meaning of local or remote results.

## Requirements

### Requirement: Trust the selected remote endpoint under its own origin

The command client SHALL bind accepted TLS pins to the intended Hub origin, require an exact manual pin from an interactive user for an optional initial trust offer, and prohibit trust prompts during unattended operation. Sign-in record updates SHALL serialize with sign-out.

#### Scenario: Exact typed pin retries the original untrusted connection once

- **WHEN** the interactive command receives an untrusted Hub certificate with a public pin and the user types that exact pin
- **THEN** the command persists the normalized origin's pin and sends one authenticated request using it.

[Source](../../../internal/cli/hub_pin_offer.go) · [TestHubPinOfferSavesOnlyTheExactPinAndTriesOnceMore](../../../internal/cli/hub_pin_offer_test.go)

<!-- transition {"id":"client-endpoint-safety.interactive-pin","from":"client-endpoint-safety.remote-selected","to":"client-endpoint-safety.remote-trusted","actor":"operator","event":"review-remote-certificate","outcome":"accepted","entry":true,"requires":["accepted","declined","unattended"],"expect":{"authorizedRequests":1,"originPinSaved":true,"exitCode":0},"source":["code:internal/cli/hub_pin_offer.go"],"paths":["internal/config/settings_client.go","internal/client/hub.go"],"test":"internal/cli/hub_pin_offer_test.go::TestHubPinOfferSavesOnlyTheExactPinAndTriesOnceMore","via":["test"],"logs":[],"noLog":"The client trust decision does not send an operation until after pin acceptance."} -->

#### Scenario: Generic confirmation does not accept a presented pin

- **WHEN** the interactive user responds yes rather than entering the exact public key pin
- **THEN** the client preserves the trust setting and sends no authenticated request.

[Source](../../../internal/cli/hub_pin_offer.go) · [TestHubPinOfferSavesOnlyTheExactPinAndTriesOnceMore](../../../internal/cli/hub_pin_offer_test.go)

<!-- transition {"id":"client-endpoint-safety.typed-pin-declined","from":"client-endpoint-safety.remote-selected","to":"client-endpoint-safety.remote-selected","actor":"operator","event":"review-remote-certificate","outcome":"declined","stay":"The operator can verify the exact trust value separately.","expect":{"authorizedRequests":0,"originPinSaved":false},"source":["code:internal/cli/hub_pin_offer.go"],"paths":["internal/client/hub.go"],"test":"internal/cli/hub_pin_offer_test.go::TestHubPinOfferSavesOnlyTheExactPinAndTriesOnceMore","via":["test"],"logs":[],"noLog":"Refusal happens before sending the operation request."} -->

#### Scenario: Unattended command reports trust failure without prompting

- **WHEN** a command without a usable interactive terminal receives an unknown certificate
- **THEN** it errors with the presented public pin and sends no authorized request.

[Source](../../../internal/cli/hub_pin_offer.go) · [TestHubPinOfferIsNotMadeWithoutATerminal](../../../internal/cli/hub_pin_offer_test.go)

<!-- transition {"id":"client-endpoint-safety.unattended-pin","from":"client-endpoint-safety.remote-selected","to":"client-endpoint-safety.remote-selected","actor":"operator","event":"review-remote-certificate","outcome":"unattended","stay":"A subsequent client may select supported explicit trust.","expect":{"authorizedRequests":0,"prompted":false,"originPinSaved":false},"source":["code:internal/cli/hub_pin_offer.go"],"paths":["internal/client/hub.go"],"test":"internal/cli/hub_pin_offer_test.go::TestHubPinOfferIsNotMadeWithoutATerminal","via":["test"],"logs":[],"noLog":"No key-bearing request crosses the unverified transport."} -->

#### Scenario: Stored pin covers its own origin and leaves other Hub trust decisions independent

- **WHEN** the configured client has a pin for one Hub and a request selects another origin
- **THEN** the saved pin still works for its original Hub and does not authorize the different endpoint.

[Source](../../../internal/cli/hub_pin_offer.go) · [TestHubPinSavedByTheOfferIsBoundToItsHubURL](../../../internal/cli/hub_pin_offer_test.go)

<!-- transition {"id":"client-endpoint-safety.pin-origin-scope","from":"client-endpoint-safety.remote-trusted","to":"client-endpoint-safety.remote-trusted","actor":"operator","event":"change-hub-origin","outcome":"scoped","stay":"Each Hub has its own origin trust settings.","expect":{"originalHubRequests":1,"otherHubRequests":0},"source":["code:internal/cli/hub_pin_offer.go"],"paths":["internal/config/settings_client.go"],"test":"internal/cli/hub_pin_offer_test.go::TestHubPinSavedByTheOfferIsBoundToItsHubURL","via":["test"],"logs":[],"noLog":"The changed endpoint must pass its own verification before request dispatch."} -->

#### Scenario: Concurrent login and logout share the same local credential lock

- **WHEN** logout starts while sign-in holds its local credential-file lock
- **THEN** the command waits for the paired operation before changing the credential record.

[Source](../../../internal/cli/login_lock.go) · [TestLoginLogoutWaitsForTheLockOfTheLoginFile](../../../internal/cli/login_twohubs_test.go)

<!-- transition {"id":"client-endpoint-safety.credential-serializer","from":"client-endpoint-safety.remote-trusted","to":"client-endpoint-safety.remote-trusted","actor":"operator","event":"change-client-login","outcome":"serialized","stay":"The two operations finish without racing the same file.","expect":{"logoutBeforeLockReleased":false},"source":["code:internal/cli/login_lock.go"],"paths":["internal/cli/login_lock_flock.go","internal/cli/login.go"],"test":"internal/cli/login_twohubs_test.go::TestLoginLogoutWaitsForTheLockOfTheLoginFile","via":["test"],"logs":[],"noLog":"The waiting step sends no logout request until it obtains the credential lock."} -->

#### Scenario: Default Worker fills an omitted Worker and respects explicit targets and session codes

- **WHEN** the API client sends an operation with a default Worker configured
- **THEN** only requests missing a Worker where a default is applicable gain that default. The other explicit Worker or session code is left intact.

[Source](../../../internal/client/hub.go) · [TestHubDefaultWorkerIsAddedOnlyWhereTheArgumentsNameNone](../../../internal/client/hub_test.go)

<!-- transition {"id":"client-endpoint-safety.preserve-target","from":"client-endpoint-safety.remote-trusted","to":"client-endpoint-safety.remote-trusted","actor":"caller","event":"complete-worker-target","outcome":"scoped","stay":"The original target or scoped default determines the next operation.","expect":{"defaultFillsMissingWorker":true,"explicitWorkerPreserved":true,"sessionCodePreserved":true},"source":["code:internal/client/hub.go"],"paths":["internal/ops/target.go"],"test":"internal/client/hub_test.go::TestHubDefaultWorkerIsAddedOnlyWhereTheArgumentsNameNone","via":["test"],"logs":[],"noLog":"Target completion prepares request arguments without changing any Worker state."} -->

### Requirement: Discover only trusted live local endpoints

The native local client SHALL check each candidate's ownership and permissions before sending operation data. A stale or absent candidate SHALL permit fallback to another eligible local endpoint.

#### Scenario: Client can find Worker started with no user runtime directory

- **WHEN** the Linux login environment has a normal runtime socket path and the Worker actually listens on the trusted fallback
- **THEN** the local client obtains the response from the fallback socket.

[Source](../../../internal/client/local.go) · [TestLocalFindsAWorkerThatStartedWithoutXDGRuntimeDir](../../../internal/client/local_test.go)

<!-- transition {"id":"client-endpoint-safety.socket-fallback","from":"client-endpoint-safety.local-selected","to":"client-endpoint-safety.local-live","actor":"caller","event":"discover-local-endpoint","outcome":"found-fallback","entry":true,"requires":["found-fallback","stale-first","unsafe","not-running"],"expect":{"responseFromFallback":true},"source":["code:internal/client/local.go"],"paths":["internal/client/local_unix.go","internal/worker/localapi/server.go"],"test":"internal/client/local_test.go::TestLocalFindsAWorkerThatStartedWithoutXDGRuntimeDir","via":["test"],"logs":[],"noLog":"A read probe locates the Worker without altering its state."} -->

#### Scenario: Stale preferred socket does not hide an eligible answering Worker

- **WHEN** the first local socket file is stale and the next trusted local candidate is live
- **THEN** the client skips the stale file and uses the live answering socket.

[Source](../../../internal/client/local.go) · [TestLocalSkipsAStaleCandidate](../../../internal/client/local_test.go)

<!-- transition {"id":"client-endpoint-safety.socket-stale","from":"client-endpoint-safety.local-selected","to":"client-endpoint-safety.local-live","actor":"caller","event":"discover-local-endpoint","outcome":"stale-first","expect":{"liveFallbackUsed":true},"source":["code:internal/client/local.go"],"paths":["internal/client/local_unix.go"],"test":"internal/client/local_test.go::TestLocalSkipsAStaleCandidate","via":["test"],"logs":[],"noLog":"The stale-file probe performs no operation on the stale endpoint."} -->

#### Scenario: Socket candidate beneath a publicly accessible directory is refused

- **WHEN** the local client is pointed at a socket whose directory permits other users
- **THEN** the client reports permission denied and sends no connection to that endpoint.

[Source](../../../internal/client/local.go) · [TestLocalRefusesASocketInADirectoryOpenToOthers](../../../internal/client/local_test.go)

<!-- transition {"id":"client-endpoint-safety.socket-unsafe","from":"client-endpoint-safety.local-selected","to":"client-endpoint-safety.local-selected","actor":"caller","event":"discover-local-endpoint","outcome":"unsafe","stay":"Use a trusted owner-only local endpoint.","expect":{"endpointConnections":0,"permissionDenied":true},"source":["code:internal/client/local.go"],"paths":["internal/worker/localapi/socket_unix.go"],"test":"internal/client/local_test.go::TestLocalRefusesASocketInADirectoryOpenToOthers","via":["test"],"logs":[],"noLog":"The path guard prevents sending any caller content to the unsafe socket."} -->

#### Scenario: Absent local Worker error lists the attempted paths

- **WHEN** no candidate local Worker responds
- **THEN** the client reports that the Worker is not running and lists the attempted paths.

[Source](../../../internal/client/local.go) · [TestNoDefaultWorkerNamesEveryPathTried](../../../internal/client/local_test.go)

<!-- transition {"id":"client-endpoint-safety.socket-not-running","from":"client-endpoint-safety.local-selected","to":"client-endpoint-safety.local-selected","actor":"caller","event":"discover-local-endpoint","outcome":"not-running","stay":"Start the intended local Worker before repeating the command.","expect":{"notRunning":true,"attemptedPathsListed":true},"source":["code:internal/client/local.go"],"paths":["internal/worker/localapi/server.go"],"test":"internal/client/local_test.go::TestNoDefaultWorkerNamesEveryPathTried","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Local socket loss before result is an exchange failure

- **WHEN** the local Worker endpoint closes before delivering its final frame
- **THEN** the caller receives the incomplete exchange error rather than a successful result.

[Source](../../../internal/client/local.go) · [TestConnectionLostBeforeTheResultIsReported](../../../internal/client/local_test.go)

<!-- transition {"id":"client-endpoint-safety.local-no-result","from":"client-endpoint-safety.local-live","to":"client-endpoint-safety.local-selected","actor":"caller","event":"wait-local-result","outcome":"lost","expect":{"successfulResultReceived":false},"source":["code:internal/client/local.go"],"paths":["internal/client/client.go"],"test":"internal/client/local_test.go::TestConnectionLostBeforeTheResultIsReported","via":["test"],"logs":[],"noLog":"The transport reports no affirmative operation completion."} -->

### Requirement: Bound untrusted answers and preserve the call admission label

Clients SHALL bound protocol bodies and error text and redact saved bearer credentials from returned details. A configured MCP standing allow rule SHALL gate its matching writes before the remote backend and provide a non-authorizing attribution label.

#### Scenario: Oversized and malformed Hub answers are protocol failures

- **WHEN** the selected Hub returns an oversized or malformed result
- **THEN** the client refuses the result, limits body consumption and returns a bounded error.

[Source](../../../internal/client/hub.go) · [TestHubBoundsTheAnswers](../../../internal/client/hub_test.go)

<!-- transition {"id":"client-endpoint-safety.large-answer","from":"client-endpoint-safety.remote-trusted","to":"client-endpoint-safety.remote-trusted","actor":"caller","event":"read-hub-answer","outcome":"invalid-result","stay":"A later correctly shaped response can be accepted.","expect":{"protocolError":true,"errorTextBounded":true},"source":["code:internal/client/hub.go"],"paths":["internal/client/client.go"],"test":"internal/client/hub_test.go::TestHubBoundsTheAnswers","via":["test"],"logs":[],"noLog":"The client bounds inputs locally without retrying the original operation."} -->

#### Scenario: Decoded remote error redacts bearer values from nested details

- **WHEN** the selected Hub's decoded error happens to contain the configured key text
- **THEN** the client's error replaces that sensitive content before it can reach output.

[Source](../../../internal/client/hub.go) · [TestHubErrorDetailsAreRedactedAfterDecoding](../../../internal/client/hub_redact_test.go)

<!-- transition {"id":"client-endpoint-safety.credential-redaction","from":"client-endpoint-safety.remote-trusted","to":"client-endpoint-safety.remote-trusted","actor":"caller","event":"read-hub-answer","outcome":"redacted-error","stay":"The caller retains an error result with safe fields.","requires":["invalid-result","redacted-error"],"expect":{"bearerInError":false},"source":["code:internal/client/hub.go"],"paths":["internal/client/client.go"],"test":"internal/client/hub_redact_test.go::TestHubErrorDetailsAreRedactedAfterDecoding","via":["test"],"logs":[],"noLog":"The decoded error path has no application write of its own."} -->

#### Scenario: Standing rule gate rejects an unrelated MCP write before the backend

- **WHEN** an MCP request tries to write to a target outside its applicable standing rule
- **THEN** the model receives a tool error and the configured client backend sees no request.

[Source](../../../internal/mcp/server.go) · [TestGateRefusesBeforeSendingAndLabelsAllowedWrites](../../../internal/mcp/gate_test.go)

<!-- transition {"id":"client-endpoint-safety.mcp-rule-denied","from":"client-endpoint-safety.remote-trusted","to":"client-endpoint-safety.remote-trusted","actor":"mcp-client","event":"validate-standing-rule","outcome":"denied","stay":"The client can still send an eligible request.","requires":["denied","labeled"],"expect":{"backendRequests":0,"toolError":true},"source":["code:internal/mcp/server.go"],"paths":["internal/mcp/tools.go","internal/client/client_rule.go"],"test":"internal/mcp/gate_test.go::TestGateRefusesBeforeSendingAndLabelsAllowedWrites","via":["test"],"logs":[],"noLog":"The rule gate stops the write before the backend receives it."} -->

#### Scenario: Eligible MCP write carries the exact non-authorizing rule label

- **WHEN** an MCP request matches a configured standing allow rule
- **THEN** the backend receives the write and the identifier of the matched client rule for attribution.

[Source](../../../internal/mcp/tools.go) · [TestGateRefusesBeforeSendingAndLabelsAllowedWrites](../../../internal/mcp/gate_test.go)

<!-- transition {"id":"client-endpoint-safety.mcp-rule-allowed","from":"client-endpoint-safety.remote-trusted","to":"client-endpoint-safety.remote-trusted","actor":"mcp-client","event":"validate-standing-rule","outcome":"labeled","stay":"Subsequent writes are checked against current standing rules.","expect":{"backendRequests":1,"ruleIDMatches":true},"source":["code:internal/mcp/tools.go"],"paths":["internal/client/client_rule.go","internal/client/hub.go"],"test":"internal/mcp/gate_test.go::TestGateRefusesBeforeSendingAndLabelsAllowedWrites","via":["test"],"logs":[],"noLog":"The fixture checks the pre-dispatch rule context. It does not run remote authorization or auditing."} -->
