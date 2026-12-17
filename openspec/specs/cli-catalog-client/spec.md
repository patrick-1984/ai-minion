# CLI Operation Client Specification

## Purpose

The minion and mn commands render the eligible typed operation catalog and route calls to the selected local Worker or Hub. The adapter preserves request identity, structured results and scriptable exit status.

## Requirements

### Requirement: Derive commands and input from the operation catalog

The CLI SHALL register the eligible catalog operations in minion and mn and derive typed flags with validation. It SHALL preserve a supplied request ID or assign the required ID and accept bounded standard input where supported. Secret inputs that require a file or stdin SHALL stay off argv. Scheduler-only operations SHALL stay out of public command registration.

#### Scenario: Expose the same eligible operation catalog to both entry points

- **WHEN** a user asks minion or mn for an operation from the catalog
- **THEN** the command registration contains its command and derives the same typed arguments

[Source](../../../internal/cli/ops_cmds.go) · [TestEveryCatalogOpHasACommandInMinionAndMn](../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.catalog","from":"worker.ready","to":"cli-catalog-client.cli-ready","actor":"operator","event":"open-cli","outcome":"catalog","expect":{"minionCatalogPresent":true,"mnCatalogPresent":true},"source":["code:internal/cli/ops_cmds.go"],"paths":["internal/cli/mn.go"],"test":"internal/cli/ops_cmds_test.go::TestEveryCatalogOpHasACommandInMinionAndMn","via":["test"],"logs":[],"noLog":"Command discovery reads metadata."} -->

#### Scenario: Keep flag parsing typed and validate before the backend

- **WHEN** a user enters a flag value incompatible with the argument schema
- **THEN** the CLI returns a usage error without a backend call

[Source](../../../internal/cli/ops_cmds.go) · [TestBadFlagValuesAreUsageErrors](../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.flags","from":"cli-catalog-client.cli-ready","to":"cli-catalog-client.cli-ready","actor":"operator","event":"build-cli-request","outcome":"invalid","stay":"Fix the invalid flag before retrying.","requires":["invalid","stdin","id-preserved","secret-refused"],"expect":{"usageError":true,"backendCalls":0},"source":["code:internal/cli/ops_cmds.go"],"paths":["internal/cli/ops_flags.go"],"test":"internal/cli/ops_cmds_test.go::TestBadFlagValuesAreUsageErrors","via":["test"],"logs":[],"noLog":"The bad flag is detected before any operation request can run."} -->

#### Scenario: Read an allowed field from bounded standard input

- **WHEN** a command uses the documented stdin flag form for a text field
- **THEN** the CLI reads its text once, subject to the input bound

[Source](../../../internal/cli/ops_cmds.go) · [TestStdinCanBeUsedOnceAndHasALimit](../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.stdin","from":"cli-catalog-client.cli-ready","to":"cli-catalog-client.cli-request","actor":"operator","event":"build-cli-request","outcome":"stdin","expect":{"oneStdinConsumer":true,"bounded":true},"source":["code:internal/cli/ops_cmds.go"],"paths":["internal/cli/ops_flags.go"],"test":"internal/cli/ops_cmds_test.go::TestStdinCanBeUsedOnceAndHasALimit","via":["test"],"logs":[],"noLog":"Reading command input builds a request without performing an operation."} -->

#### Scenario: Preserve an explicit request ID

- **WHEN** a user passes a valid request ID for a write
- **THEN** the operation receives the same ID

[Source](../../../internal/cli/ops_cmds.go) · [TestRequestIDFlagIsUsed](../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.explicit-id","from":"cli-catalog-client.cli-ready","to":"cli-catalog-client.cli-request","actor":"operator","event":"build-cli-request","outcome":"id-preserved","expect":{"requestIdPreserved":true},"source":["code:internal/cli/ops_cmds.go"],"paths":["internal/cli/ops_flags.go"],"test":"internal/cli/ops_cmds_test.go::TestRequestIDFlagIsUsed","via":["test"],"logs":[],"noLog":"The request builder keeps the operation identity."} -->

#### Scenario: Refuse literal arguments for protected secret flags

- **WHEN** a command uses a literal secret where its field requires a file or stdin
- **THEN** the command refuses without sending the value to the backend

[Source](../../../internal/cli/ops_cmds.go) · [TestSecretFlagsRefuseALiteralValue](../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.secret-literal","from":"cli-catalog-client.cli-ready","to":"cli-catalog-client.cli-ready","actor":"operator","event":"build-cli-request","outcome":"secret-refused","stay":"Provide secret material only through the supported input.","expect":{"literalAccepted":false},"source":["code:internal/cli/ops_cmds.go"],"paths":["internal/cli/ops_flags.go"],"test":"internal/cli/ops_cmds_test.go::TestSecretFlagsRefuseALiteralValue","via":["test"],"logs":[],"noLog":"Validation halts before the backend receives any value."} -->

#### Scenario: Omit the scheduler-only operation from the public command catalog

- **WHEN** an operator enumerates public minion and mn commands
- **THEN** the CLI leaves the private maintenance action out of the eligible command list

[Source](../../../internal/cli/ops_cmds.go) · [TestEveryCatalogOpHasACommandInMinionAndMn](../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.private-maintenance-cli","from":"cli-catalog-client.cli-ready","to":"cli-catalog-client.cli-ready","actor":"operator","event":"enumerate-scheduler-command","outcome":"absent","expect":{"publicMaintenanceCommand":false},"source":["code:internal/cli/ops_cmds.go","scheduler:usage_maintenance"],"test":"internal/cli/ops_cmds_test.go::TestEveryCatalogOpHasACommandInMinionAndMn","via":["test"],"logs":[],"paths":["internal/ops/usage_maintenance.go","internal/cli/worker_codex_monitor_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

### Requirement: Route to the caller’s selected backend and terminal

A configured Hub SHALL take precedence over a local Worker. Its transport errors SHALL stay with that route. Without Hub configuration the command SHALL use the local Worker where eligible. An implicit tmux target SHALL be confirmed on the same server through the dedicated probe before sending a terminal operation.

#### Scenario: Honor explicit Hub configuration in the presence of a local Worker

- **WHEN** an operation command has a configured Hub and an available local Worker
- **THEN** the operation invokes the Hub with the selected arguments and does not invoke the local backend

[Source](../../../internal/cli/hub_client.go) · [TestCommandEntrypointChoosesTheHubOverAPresentLocalWorker](../../../internal/cli/hub_client_test.go)

<!-- transition {"id":"cli-catalog-client.hub-route","from":"hub.cli-authenticated","to":"cli-catalog-client.cli-request","actor":"operator","event":"choose-cli-backend","outcome":"hub","requires":["hub","hub-failed"],"expect":{"backend":"hub","localCalls":0},"source":["code:internal/cli/hub_client.go"],"paths":["internal/client/select.go"],"test":"internal/cli/hub_client_test.go::TestCommandEntrypointChoosesTheHubOverAPresentLocalWorker","via":["test"],"logs":[],"noLog":"The selected route determines the backend. The operation provides its audit."} -->

#### Scenario: Preserve the Hub choice when it fails

- **WHEN** the caller’s configured Hub answers with a connection failure
- **THEN** the command reports that failure and leaves local terminals untouched

[Source](../../../internal/cli/hub_client.go) · [TestCommandHubFailureNeverFallsBackToTheLocalWorker](../../../internal/cli/hub_client_test.go)

<!-- transition {"id":"cli-catalog-client.hub-no-fallback","from":"hub.cli-authenticated","to":"cli-catalog-client.cli-refused","actor":"operator","event":"choose-cli-backend","outcome":"hub-failed","end":true,"expect":{"localCalls":0,"hubFailureReturned":true},"source":["code:internal/cli/hub_client.go"],"paths":["internal/client/select.go"],"test":"internal/cli/hub_client_test.go::TestCommandHubFailureNeverFallsBackToTheLocalWorker","via":["test"],"logs":[],"noLog":"The failure never falls through to a local operation."} -->

#### Scenario: Use a present local Worker when no Hub is configured

- **WHEN** the user does not configure a Hub and starts an eligible local command
- **THEN** the command uses the local control route and reports how to configure a backend if no Worker is running

[Source](../../../internal/cli/hub_client.go) · [TestCommandWithoutAHubUsesTheLocalWorkerAndSaysWhatIsMissingWhenThereIsNone](../../../internal/cli/hub_client_test.go)

<!-- transition {"id":"cli-catalog-client.local-route","from":"cli-catalog-client.cli-ready","to":"cli-catalog-client.cli-request","actor":"operator","event":"choose-local-backend","outcome":"local","expect":{"backend":"local","missingWorkerHint":true},"source":["code:internal/cli/hub_client.go"],"paths":["internal/client/select.go"],"test":"internal/cli/hub_client_test.go::TestCommandWithoutAHubUsesTheLocalWorkerAndSaysWhatIsMissingWhenThereIsNone","via":["test"],"logs":[],"noLog":"The test checks route choice and read-path failure."} -->

#### Scenario: Require a confirmed tmux server for implicit selection

- **WHEN** a command without a target runs from inside a tmux pane
- **THEN** the command uses the current session only after a Worker echoes its dedicated same-server probe

[Source](../../../internal/cli/ops_target.go) · [TestImplicitTargetNeedsAConfirmedServer](../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.implicit-target","from":"cli-catalog-client.cli-request","to":"cli-catalog-client.cli-target","actor":"operator","event":"resolve-cli-target","outcome":"confirmed","requires":["confirmed","unknown"],"expect":{"sameServerProofRequired":true},"source":["code:internal/cli/ops_target.go"],"paths":["internal/worker/term/tmux/list.go"],"test":"internal/cli/ops_cmds_test.go::TestImplicitTargetNeedsAConfirmedServer","via":["test"],"logs":[],"noLog":"The probe identifies the exact terminal server without modifying its task label."} -->

#### Scenario: Require explicit target outside tmux or without proof

- **WHEN** a terminal operation has no explicit target and no local tmux context
- **THEN** the command returns a usage error without routing a write

[Source](../../../internal/cli/ops_target.go) · [TestNoTargetOutsideTmuxIsAUsageError](../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.implicit-unavailable","from":"cli-catalog-client.cli-request","to":"cli-catalog-client.cli-refused","actor":"operator","event":"resolve-cli-target","outcome":"unknown","end":true,"expect":{"usageError":true,"backendCalls":0},"source":["code:internal/cli/ops_target.go"],"test":"internal/cli/ops_cmds_test.go::TestNoTargetOutsideTmuxIsAUsageError","via":["test"],"logs":[],"noLog":"No session target is available."} -->

#### Scenario: Delegate an explicit foreign Worker target through the current local Worker

- **WHEN** the selected backend is the local Worker and the operation names a different Worker
- **THEN** the local Worker receives the exact foreign target on the operation request

[Source](../../../internal/cli/ops_cmds.go) · [TestForeignWorkerTargetIsDelegatedToTheLocalWorker](../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.delegated-worker","from":"cli-catalog-client.cli-request","to":"cli-catalog-client.cli-target","actor":"operator","event":"resolve-foreign-target","outcome":"delegated","expect":{"foreignTargetPreserved":true},"source":["code:internal/cli/ops_cmds.go"],"paths":["internal/cli/ops_target.go"],"test":"internal/cli/ops_cmds_test.go::TestForeignWorkerTargetIsDelegatedToTheLocalWorker","via":["test"],"logs":[],"noLog":"The local Worker later applies its own routed authorization."} -->

### Requirement: Preserve transport and result distinctions for scripts

The CLI SHALL render human output or a structured JSON result while retaining outcome-specific exit status. Reads and streams SHALL preserve typed protocol errors. An interrupted or unreadable write reply SHALL remain unknown when the operation may have run, without automatic replay or cross-route fallback.

#### Scenario: Render the result directly with its outcome-specific exit status

- **WHEN** the user invokes an operation with JSON output
- **THEN** the structured result reaches stdout without a wrapping presentation object and the exit code still reflects the outcome

[Source](../../../internal/cli/ops_cmds.go) · [TestJSONOutputIsTheResultAndKeepsTheExitCode](../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.render-json","from":"cli-catalog-client.cli-target","to":"cli-catalog-client.cli-result","actor":"operator","event":"read-cli-result","outcome":"json","end":true,"requires":["json","unknown","api-error"],"expect":{"structuredResultOnStdout":true,"exitStatusPreserved":true},"source":["code:internal/cli/ops_cmds.go"],"paths":["internal/cli/output.go"],"test":"internal/cli/ops_cmds_test.go::TestJSONOutputIsTheResultAndKeepsTheExitCode","via":["test"],"logs":[],"noLog":"The formatter renders the returned operation result without initiating another action."} -->

#### Scenario: Keep a write with no response unknown and sent only once

- **WHEN** the CLI’s selected Hub receives the write but its answer is lost
- **THEN** the CLI reports unknown and makes no second request or local fallback

[Source](../../../internal/cli/hub_client.go) · [TestCommandWriteThroughTheHubWhoseAnswerIsLostIsUnknownAndSentOnce](../../../internal/cli/hub_client_test.go)

<!-- transition {"id":"cli-catalog-client.write-lost","from":"cli-catalog-client.cli-target","to":"cli-catalog-client.cli-result","actor":"operator","event":"read-cli-result","outcome":"unknown","end":true,"expect":{"outcome":"unknown","attempts":1},"source":["code:internal/cli/hub_client.go"],"paths":["internal/client/hub.go"],"test":"internal/cli/hub_client_test.go::TestCommandWriteThroughTheHubWhoseAnswerIsLostIsUnknownAndSentOnce","via":["test"],"logs":[],"noLog":"The client renders the inconclusive outcome. The server owns write audit."} -->

#### Scenario: Keep the typed API code in command failures

- **WHEN** the selected Hub or local Worker returns a catalog error
- **THEN** the command reports the same error code for either route

[Source](../../../internal/cli/hub_client.go) · [TestCommandHubRefusalMapsToTheSameCodeAsTheLocalSocket](../../../internal/cli/hub_client_test.go)

<!-- transition {"id":"cli-catalog-client.api-error","from":"cli-catalog-client.cli-target","to":"cli-catalog-client.cli-refused","actor":"operator","event":"read-cli-result","outcome":"api-error","end":true,"expect":{"sameCodeAcrossRoutes":true},"source":["code:internal/cli/hub_client.go"],"paths":["internal/cli/ops_cmds.go"],"test":"internal/cli/hub_client_test.go::TestCommandHubRefusalMapsToTheSameCodeAsTheLocalSocket","via":["test"],"logs":[],"noLog":"The command passes through the refusal."} -->

#### Scenario: Flush streamed results as they arrive

- **WHEN** the selected Hub returns progress records for a streaming command
- **THEN** the command yields them as they arrive and preserves their order

[Source](../../../internal/cli/ops_cmds.go) · [TestCommandStreamThroughTheHubPrintsElementsAsTheyArrive](../../../internal/cli/hub_client_test.go)

<!-- transition {"id":"cli-catalog-client.stream-output","from":"cli-catalog-client.cli-request","to":"cli-catalog-client.cli-result","actor":"operator","event":"stream-cli-result","outcome":"streamed","end":true,"expect":{"incrementalOutput":true,"orderPreserved":true},"source":["code:internal/cli/ops_cmds.go"],"paths":["internal/client/hub.go"],"test":"internal/cli/hub_client_test.go::TestCommandStreamThroughTheHubPrintsElementsAsTheyArrive","via":["test"],"logs":[],"noLog":"Stream rendering issues no extra command."} -->

#### Scenario: Cancel the stream if stdout cannot take further records

- **WHEN** a streamed callback cannot write to its destination
- **THEN** the CLI stops the underlying wait

[Source](../../../internal/cli/ops_cmds.go) · [TestPipeWaitStopsWhenTheWriterFailsInTheCallback](../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.stdout-lost","from":"cli-catalog-client.cli-request","to":"cli-catalog-client.cli-refused","actor":"operator","event":"stream-cli-result","outcome":"output-failed","end":true,"requires":["streamed","output-failed"],"expect":{"streamStopped":true},"source":["code:internal/cli/ops_cmds.go"],"test":"internal/cli/ops_cmds_test.go::TestPipeWaitStopsWhenTheWriterFailsInTheCallback","via":["test"],"logs":[],"noLog":"Stopping the read stream starts no further operation."} -->

### Requirement: Protect Hub credentials at the selected transport

The Hub client SHALL read the credential from its protected local source and apply its configured CA or certificate pin. It SHALL keep the credential bound to the selected Hub, refuse redirects, and redact sensitive response/error content.

#### Scenario: Verify the private key source on every request

- **WHEN** an API-key file is replaced or made accessible after Hub client creation
- **THEN** the client revalidates the file at use and refuses the unprotected source

[Source](../../../internal/client/hub.go) · [TestHubAPIKeyFileIsCheckedOnEveryRequest](../../../internal/client/hub_private_unix_test.go)

<!-- transition {"id":"cli-catalog-client.protected-key","from":"cli-catalog-client.cli-target","to":"cli-catalog-client.cli-target","actor":"hub-client","event":"load-auth","outcome":"verified","stay":"Use a currently protected key file before sending.","expect":{"privacyRechecked":true},"source":["code:internal/client/hub.go"],"test":"internal/client/hub_private_unix_test.go::TestHubAPIKeyFileIsCheckedOnEveryRequest","via":["test"],"logs":[],"noLog":"The credential is checked before performing the selected request."} -->

#### Scenario: Keep credentials on the selected Hub when it redirects

- **WHEN** the Hub returns an HTTP redirect during an authenticated command
- **THEN** the redirect is refused and the other endpoint receives no authenticated call

[Source](../../../internal/client/hub.go) · [TestHubRedirectIsNeverFollowedAndTheKeyStaysHome](../../../internal/client/hub_test.go)

<!-- transition {"id":"cli-catalog-client.redirect","from":"cli-catalog-client.cli-target","to":"cli-catalog-client.cli-refused","actor":"hub-client","event":"request-http","outcome":"redirect-refused","end":true,"expect":{"redirectFollowed":false,"credentialSentToOtherEndpoint":false},"source":["code:internal/client/hub.go"],"test":"internal/client/hub_test.go::TestHubRedirectIsNeverFollowedAndTheKeyStaysHome","via":["test"],"logs":[],"noLog":"The redirect refusal ends the request without running a different backend."} -->

#### Scenario: Refuse a mismatched pinned Hub certificate

- **WHEN** the presented TLS key does not match the configured pin
- **THEN** the client reports a hard mismatch and withholds the authenticated request

[Source](../../../internal/client/hub.go) · [TestHubTLSPinMismatchIsAHardErrorThatShowsBothValues](../../../internal/client/hubpin_test.go)

<!-- transition {"id":"cli-catalog-client.tls","from":"cli-catalog-client.cli-target","to":"cli-catalog-client.cli-refused","actor":"hub-client","event":"request-http","outcome":"pin-mismatch","end":true,"requires":["redirect-refused","pin-mismatch"],"expect":{"pinnedMismatchRefused":true,"authenticatedCallSent":false},"source":["code:internal/client/hub.go"],"paths":["internal/client/hubpin.go"],"test":"internal/client/hubpin_test.go::TestHubTLSPinMismatchIsAHardErrorThatShowsBothValues","via":["test"],"logs":[],"noLog":"The TLS failure returns before credentials go to the server."} -->

#### Scenario: Use the selected private CA only for trusted Hub certificates

- **WHEN** the CLI is configured with a private Hub authority
- **THEN** a server certified by that CA is accepted while a different untrusted server is refused

[Source](../../../internal/client/hub.go) · [TestHubTLSPrivateCAAcceptsItsHubAndRejectsOthers](../../../internal/client/hub_test.go)

<!-- transition {"id":"cli-catalog-client.client-ca","from":"cli-catalog-client.cli-target","to":"cli-catalog-client.cli-target","actor":"hub-client","event":"check-private-ca","outcome":"verified","stay":"Keep the protected credential bound to the verified Hub address.","expect":{"configuredCaAccepted":true,"untrustedServerAccepted":false},"source":["code:internal/client/hub.go","setting:hub_ca_file"],"test":"internal/client/hub_test.go::TestHubTLSPrivateCAAcceptsItsHubAndRejectsOthers","via":["test"],"logs":[],"noLog":"The client proves the selected TLS trust before authorizing a request."} -->

#### Scenario: Scope a deliberately relaxed certificate check to one client

- **WHEN** the operator starts a supported Hub command with its insecure option
- **THEN** the client warns and applies the setting only to that command’s backend

[Source](../../../internal/client/hub.go) · [TestCommandInsecureHubWarnsOnEveryRunAndChangesNothingElse](../../../internal/cli/hub_client_test.go)

<!-- transition {"id":"cli-catalog-client.client-insecure","from":"cli-catalog-client.cli-target","to":"cli-catalog-client.cli-target","actor":"hub-client","event":"check-insecure","outcome":"warned","stay":"Later commands resolve their own TLS policy.","expect":{"warningEmitted":true,"globalTlsChanged":false},"source":["code:internal/client/hub.go","setting:hub_insecure"],"paths":["internal/cli/hub_client.go"],"test":"internal/cli/hub_client_test.go::TestCommandInsecureHubWarnsOnEveryRunAndChangesNothingElse","via":["test"],"logs":[],"noLog":"The configuration warning is separate from application mutation audit."} -->

#### Scenario: Keep the plugin’s packaged guidance aligned with the CLI guide

- **WHEN** a harness or operator reads the exposed Minion guidance
- **THEN** the installed skill body matches the canonical CLI operational guide

[Source](../../../internal/cli/llm_help.go) · [TestSkillBodyIsTheGuide](../../../internal/llmguide/llmguide_test.go)

<!-- transition {"id":"cli-catalog-client.llm-help","from":"cli-catalog-client.cli-ready","to":"cli-catalog-client.cli-ready","actor":"operator","event":"open-cli-guidance","outcome":"shown","stay":"Use the instructions applicable to the selected client and Worker.","expect":{"guideMatchesSkill":true},"source":["code:internal/cli/llm_help.go","cli:llm-help"],"paths":["plugins/minion/skills/minion/SKILL.md"],"test":"internal/llmguide/llmguide_test.go::TestSkillBodyIsTheGuide","via":["test"],"logs":[],"noLog":"Guidance is read-only."} -->

#### Scenario: Use a private explicit API key for the configured Hub

- **WHEN** the operator configures a Hub address and a private API-key file for an eligible command
- **THEN** the CLI authenticates the API call against the selected Hub independently of a browser login

[Source](../../../internal/cli/hub_client.go) · [TestCommandEntrypointChoosesTheHubOverAPresentLocalWorker](../../../internal/cli/hub_client_test.go)

<!-- transition {"id":"cli-catalog-client.explicit-credential","from":"cli-catalog-client.cli-ready","to":"hub.cli-authenticated","actor":"operator","event":"configure-api-client","outcome":"authenticated","expect":{"authenticatedApiCall":true,"browserSessionRequired":false},"source":["code:internal/cli/hub_client.go"],"paths":["internal/client/hub.go"],"test":"internal/cli/hub_client_test.go::TestCommandEntrypointChoosesTheHubOverAPresentLocalWorker","via":["test"],"logs":[],"noLog":"File-backed API authentication does not create a browser session."} -->
