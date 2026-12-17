# MCP Tools Specification

## Purpose

Minion serves its eligible operation catalog to a model over stdio. The selected backend, tool publication gate, standing rules and pipe trust policy each limit what a call can do or return.

## Requirements

### Requirement: Publish the catalog through the configured read or write surface

The server SHALL expose catalog-backed tools on stdio with derived schemas and structured results. Mutating tools SHALL be absent by default. Write opt-in or an applicable standing-rule entry point SHALL enable only the eligible write set. Browser-session-only operations stay available through browser paths. Scheduler-only operations SHALL be omitted from all MCP tool listings.

#### Scenario: Start a read-only MCP session by default

- **WHEN** a client starts minion mcp without write opt-in or standing write rules
- **THEN** eligible read tools are visible and write tools are absent

[Source](../../../internal/cli/mcp_cmd.go) · [TestMCPIsReadOnlyByDefault](../../../internal/cli/mcp_cmd_test.go)

<!-- transition {"id":"mcp-tools.readonly","from":"worker.ready","to":"mcp-tools.mcp-ready","actor":"harness","event":"start-mcp","outcome":"read-only","requires":["read-only","writes-enabled","bad-config"],"expect":{"writesVisible":false,"readsVisible":true},"source":["code:internal/cli/mcp_cmd.go","cli:mcp"],"paths":["internal/mcp/server.go"],"test":"internal/cli/mcp_cmd_test.go::TestMCPIsReadOnlyByDefault","via":["test"],"logs":[],"noLog":"The tool listing reads the catalog without invoking backend operations."} -->

#### Scenario: Expose write tools only on the configured opt-in

- **WHEN** the owner starts the server with its write switch or environment setting
- **THEN** eligible write tools appear with the read tools

[Source](../../../internal/cli/mcp_cmd.go) · [TestMCPAllowWritesBySwitchOrEnvironment](../../../internal/cli/mcp_cmd_test.go)

<!-- transition {"id":"mcp-tools.enable-writes","from":"worker.ready","to":"mcp-tools.mcp-ready","actor":"harness","event":"start-mcp","outcome":"writes-enabled","expect":{"writesVisible":true},"source":["code:internal/cli/mcp_cmd.go","setting:mcp_allow_writes"],"paths":["internal/mcp/server.go"],"test":"internal/cli/mcp_cmd_test.go::TestMCPAllowWritesBySwitchOrEnvironment","via":["test"],"logs":[],"noLog":"Tool enumeration submits no backend operation. Startup also emits its configured write-mode warning."} -->

#### Scenario: Reject an invalid write-intent setting

- **WHEN** the startup configuration contains an invalid allow-writes value
- **THEN** the command refuses before creating an MCP server

[Source](../../../internal/cli/mcp_cmd.go) · [TestMCPInvalidSettingIsRefused](../../../internal/cli/mcp_cmd_test.go)

<!-- transition {"id":"mcp-tools.invalid-write-mode","from":"worker.ready","to":"mcp-tools.mcp-start-refused","actor":"harness","event":"start-mcp","outcome":"bad-config","end":true,"expect":{"serverStarted":false},"source":["code:internal/cli/mcp_cmd.go"],"test":"internal/cli/mcp_cmd_test.go::TestMCPInvalidSettingIsRefused","via":["test"],"logs":[],"noLog":"Startup validation exits before creating tools."} -->

#### Scenario: Derive tool input from the operation argument type

- **WHEN** the MCP client requests its tool list after initialization
- **THEN** the tool schema describes the typed operation arguments and avoids CLI-only flag syntax

[Source](../../../internal/mcp/tools.go) · [TestInputSchemaDerivedFromArgumentType](../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.catalog-schema","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"model","event":"list-tools","outcome":"schema","stay":"Use the published schema for tool calls.","expect":{"argumentSchemaDerived":true},"source":["code:internal/mcp/tools.go"],"paths":["internal/mcp/schema.go"],"test":"internal/mcp/server_test.go::TestInputSchemaDerivedFromArgumentType","via":["test"],"logs":[],"noLog":"Catalog enumeration is read-only and does not run a tool."} -->

#### Scenario: Exchange MCP requests and results on stdio

- **WHEN** a client initializes and calls tools over the stdio transport
- **THEN** the server communicates using MCP messages and returns structured tool results

[Source](../../../internal/mcp/server.go) · [TestServeOverStdio](../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.stdio","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"harness","event":"stdio-round-trip","outcome":"served","stay":"The session can continue with further tool calls.","expect":{"stdioProtocolWorking":true},"source":["code:internal/mcp/server.go"],"paths":["internal/mcp/tools.go"],"test":"internal/mcp/server_test.go::TestServeOverStdio","via":["test"],"logs":[],"noLog":"The test exercises protocol traffic and catalog replies."} -->

#### Scenario: Keep scheduler maintenance outside the model tool list

- **WHEN** a client enumerates the MCP catalog with writes either enabled or disabled
- **THEN** the private maintenance operation is absent, so tool configuration cannot authorize installation or restart

[Source](../../../internal/mcp/tools.go) · [TestOneToolPerWorkerOpWithCatalogDescription](../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.private-maintenance-mcp","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"model","event":"list-scheduler-tool","outcome":"absent","expect":{"schedulerToolPresent":false},"source":["code:internal/mcp/tools.go","scheduler:usage_maintenance","cli:mcp"],"test":"internal/mcp/server_test.go::TestOneToolPerWorkerOpWithCatalogDescription","via":["test"],"logs":[],"paths":["internal/mcp/server.go","internal/ops/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

### Requirement: Keep the selected route throughout each tool call

A configured Hub SHALL take precedence over a local Worker for ordinary MCP. If the configured Hub is inaccessible, the server SHALL report that route’s failure without trying a different Worker. Without Hub configuration the stdio server can start and return a clear tool error until a local Worker is available.

#### Scenario: Use the configured Hub for MCP and include scoped usage reads

- **WHEN** the MCP command has a valid Hub configuration while a local Worker is available
- **THEN** the selected backend is the Hub and its applicable read tools include usage

[Source](../../../internal/cli/mcp_cmd.go) · [TestMCPEntrypointChoosesTheHubAndAddsReadOnlyUsageTools](../../../internal/cli/hub_client_test.go)

<!-- transition {"id":"mcp-tools.hub-preferred","from":"hub.cli-authenticated","to":"mcp-tools.mcp-ready","actor":"harness","event":"connect-mcp-hub","outcome":"selected","expect":{"backend":"hub","usageReadToolsVisible":true},"source":["code:internal/cli/mcp_cmd.go"],"paths":["internal/client/select.go"],"test":"internal/cli/hub_client_test.go::TestMCPEntrypointChoosesTheHubAndAddsReadOnlyUsageTools","via":["test"],"logs":[],"noLog":"Backend setup changes no Worker or Hub permissions."} -->

#### Scenario: Refuse an invalid Hub configuration without local fallback

- **WHEN** the MCP command is configured for a Hub but cannot construct that backend
- **THEN** startup reports the Hub failure and does not call the local Worker

[Source](../../../internal/cli/mcp_cmd.go) · [TestMCPHubFailureEndsTheCommandInsteadOfUsingTheLocalWorker](../../../internal/cli/hub_client_test.go)

<!-- transition {"id":"mcp-tools.hub-broken","from":"hub.cli-authenticated","to":"mcp-tools.mcp-start-refused","actor":"harness","event":"connect-mcp-hub","outcome":"refused","end":true,"requires":["selected","refused"],"expect":{"localCalls":0,"startedWithLocalFallback":false},"source":["code:internal/cli/mcp_cmd.go"],"paths":["internal/client/select.go"],"test":"internal/cli/hub_client_test.go::TestMCPHubFailureEndsTheCommandInsteadOfUsingTheLocalWorker","via":["test"],"logs":[],"noLog":"The selected Hub configuration fails before serving tool calls."} -->

#### Scenario: Return a tool error while a local Worker is absent

- **WHEN** a model calls a tool with no Hub configuration and no running local Worker
- **THEN** the MCP server returns a tool error that names the missing Worker and remains able to serve the session

[Source](../../../internal/cli/mcp_cmd.go) · [TestMCPWithoutWorkerAnswersWithAToolError](../../../internal/cli/mcp_cmd_test.go)

<!-- transition {"id":"mcp-tools.missing-worker","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"model","event":"call-tool","outcome":"worker-missing","stay":"Use the same tool session after the intended Worker starts.","requires":["worker-missing","invalid","read","refused","unknown","allowed-write"],"expect":{"toolError":true,"missingWorkerReported":true},"source":["code:internal/cli/mcp_cmd.go"],"paths":["internal/mcp/tools.go"],"test":"internal/cli/mcp_cmd_test.go::TestMCPWithoutWorkerAnswersWithAToolError","via":["test"],"logs":[],"noLog":"The call cannot reach a backend to perform a mutation."} -->

### Requirement: Validate tool arguments and preserve the typed operation outcome

MCP SHALL validate before dispatch and preserve a caller-supplied request ID or generate one for a write. It SHALL preserve structured refusal and uncertainty details, including the request ID and Worker note, independently of model-readable text.

#### Scenario: Return a tool error before sending invalid arguments

- **WHEN** tool arguments violate the schema or operation validation
- **THEN** the caller receives a tool error and zero backend calls occur

[Source](../../../internal/mcp/tools.go) · [TestInvalidArgumentsNeverReachTheBackend](../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.invalid-args","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"model","event":"call-tool","outcome":"invalid","stay":"Correct the tool arguments before trying again.","expect":{"toolError":true,"backendCalls":0},"source":["code:internal/mcp/tools.go"],"paths":["internal/mcp/schema.go"],"test":"internal/mcp/server_test.go::TestInvalidArgumentsNeverReachTheBackend","via":["test"],"logs":[],"noLog":"Argument validation prevents backend invocation."} -->

#### Scenario: Return a typed session list as structured content

- **WHEN** the model calls sessions_list with valid arguments
- **THEN** the operation result is represented as structured MCP content

[Source](../../../internal/mcp/tools.go) · [TestCallRoundTripSessionsList](../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.read-shape","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"model","event":"call-tool","outcome":"read","stay":"The server can serve further scoped calls.","expect":{"structuredResult":true},"source":["code:internal/mcp/tools.go","op:sessions_list","cli:sessions_list"],"test":"internal/mcp/server_test.go::TestCallRoundTripSessionsList","via":["test"],"logs":[],"noLog":"The probe calls a catalog read."} -->

#### Scenario: Use the caller’s write request ID unchanged

- **WHEN** a model uses an enabled write tool and supplies a valid request ID
- **THEN** the backend receives the same request ID

[Source](../../../internal/mcp/tools.go) · [TestWriteKeepsACallerRequestID](../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.existing-id","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"model","event":"call-tool","outcome":"allowed-write","stay":"The same ID remains available for an appropriate same-request check.","expect":{"requestIdPreserved":true},"source":["code:internal/mcp/tools.go","op:send_text","cli:send_text"],"test":"internal/mcp/server_test.go::TestWriteKeepsACallerRequestID","via":["test"],"logs":[],"noLog":"The tool test spies on the backend. The backend owns terminal write auditing."} -->

#### Scenario: Keep a refused write result structured

- **WHEN** an enabled write reaches the backend and comes back refused
- **THEN** MCP reports the full write contract in a structured tool error and keeps the protocol session available

[Source](../../../internal/mcp/tools.go) · [TestRefusedWriteIsAnErrorResultWithTheFullContract](../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.refused-result","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"model","event":"call-tool","outcome":"refused","stay":"Inspect the typed refusal and follow only its available recovery options.","expect":{"toolError":true,"structuredResult":true,"outcome":"failed_not_sent"},"source":["code:internal/mcp/tools.go"],"test":"internal/mcp/server_test.go::TestRefusedWriteIsAnErrorResultWithTheFullContract","via":["test"],"logs":[],"noLog":"MCP translates the backend result. Audit belongs to the backend’s operation scope."} -->

#### Scenario: Keep an undecodable write reply unknown

- **WHEN** an enabled write reaches the backend but the reply cannot be decoded into a valid write result
- **THEN** MCP returns a structured unknown outcome

[Source](../../../internal/mcp/tools.go) · [TestUndecodableWriteResultHasAnUnknownOutcome](../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.unknown-result","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"model","event":"call-tool","outcome":"unknown","stay":"Inspect the selected session before deciding on a new operation.","expect":{"outcome":"unknown"},"source":["code:internal/mcp/tools.go"],"test":"internal/mcp/server_test.go::TestUndecodableWriteResultHasAnUnknownOutcome","via":["test"],"logs":[],"noLog":"MCP reports the indeterminate backend result without retrying the write."} -->

### Requirement: Limit pipe replies to the applicable trust policy

MCP SHALL treat each peer’s trust separately for pipe reads and waits. It SHALL withhold untrusted reply bodies and preserve the Hub’s prior withholding metadata. Stopping stdio SHALL cancel active backend calls.

#### Scenario: Return reply bodies from a trusted pipe peer

- **WHEN** a model reads a pipe whose configured peer is trusted
- **THEN** MCP returns the readable turns with their structured result

[Source](../../../internal/mcp/tools.go) · [TestPipeReadTrustedPeerReturnsTurns](../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.trusted-reply","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"model","event":"read-pipe","outcome":"trusted","stay":"The next pipe read checks the applicable trust policy again.","requires":["trusted","withheld","hub-withheld"],"expect":{"turnsVisible":true},"source":["code:internal/mcp/tools.go","op:pipe_read","cli:pipe_read"],"paths":["internal/mcp/trust.go"],"test":"internal/mcp/server_test.go::TestPipeReadTrustedPeerReturnsTurns","via":["test"],"logs":[],"noLog":"Pipe reading does not submit terminal input."} -->

#### Scenario: Withhold replies to a model when the peer is untrusted

- **WHEN** the peer’s reply is available to the backend but falls outside MCP trust
- **THEN** MCP keeps the turn text out of the result and supplies the withholding notice

[Source](../../../internal/mcp/tools.go) · [TestPipeReadUntrustedPeerWithholdsTurnsWithANotice](../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.untrusted-reply","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"model","event":"read-pipe","outcome":"withheld","stay":"The model receives the reason and can continue with other permitted operations.","expect":{"turnsVisible":false,"noticePresent":true},"source":["code:internal/mcp/tools.go"],"paths":["internal/mcp/trust.go"],"test":"internal/mcp/server_test.go::TestPipeReadUntrustedPeerWithholdsTurnsWithANotice","via":["test"],"logs":[],"noLog":"The reply filter only changes the read presented to the model."} -->

#### Scenario: Carry forward turns already withheld by the Hub

- **WHEN** the Hub backend returns a read with withheld turns and their reason
- **THEN** MCP retains the Hub withholding in its result without restoring reply bodies

[Source](../../../internal/mcp/tools.go) · [TestPipeReadCarriesWhatTheHubWithheld](../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.hub-withheld","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"model","event":"read-pipe","outcome":"hub-withheld","stay":"Use the filtered result from the chosen backend.","expect":{"hubWithholdingPreserved":true},"source":["code:internal/mcp/tools.go","op:pipe_read"],"test":"internal/mcp/server_test.go::TestPipeReadCarriesWhatTheHubWithheld","via":["test"],"logs":[],"noLog":"The client passes through existing reply filtering metadata."} -->

#### Scenario: Cancel an active backend call when stdio shuts down

- **WHEN** the harness closes the MCP server while a backend call is in progress
- **THEN** server shutdown cancels the call and ends the stdio session

[Source](../../../internal/mcp/server.go) · [TestShutdownCancelsAnActiveBackendCall](../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.stdio-end","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-closed","actor":"harness","event":"stop-mcp","outcome":"closed","end":true,"expect":{"callCancelled":true},"source":["code:internal/mcp/server.go"],"paths":["internal/mcp/tools.go"],"test":"internal/mcp/server_test.go::TestShutdownCancelsAnActiveBackendCall","via":["test"],"logs":[],"noLog":"Shutdown cancels in-flight calls and submits no retry."} -->

### Requirement: Keep remote desktop tools scoped and economical

The local Worker MCP backend SHALL expose only authorized desktop client operations. Input and all clipboard tools MUST require independent explicit MCP write enablement, including clipboard reads, and remain subject to the desktop grant. The tool layer SHALL return bounded images as image content with separate observation metadata, and label explicitly requested clipboard text as untrusted remote data.

#### Scenario: Expose desktop listing and observation only on a compatible local backend

- **WHEN** a Model Context Protocol client enables the local Worker backend or configures a Hub API-key backend
- **THEN** the local backend can list and observe granted desktops. A Hub key backend omits desktop tools and desktop management is absent from both

[Source](../../../internal/mcp/desktop.go) · [TestRDPToolsRequireLocalWorkerAndExplicitWrites](../../../internal/mcp/desktop_test.go)

<!-- transition {"id":"mcp-tools.desktop-tool-scope","from":"rdp.shared","to":"rdp.shared","actor":"model-client","event":"enumerate-desktop-tools","outcome":"local-reads","expect":{"localReadToolsPresent":true,"hubKeyToolsPresent":false,"managementToolPresent":false},"source":["code:internal/mcp/desktop.go","cli:mcp","op:rdp_list","op:rdp_observe","op:rdp_manage","feature:rdp.forward.v1"],"test":"internal/mcp/desktop_test.go::TestRDPToolsRequireLocalWorkerAndExplicitWrites","via":["test"],"logs":[],"paths":["internal/mcp/tools.go","internal/cli/mcp_cmd.go","internal/ops/rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Require explicit permission for desktop control and clipboard tools

- **WHEN** the local MCP server is read-only or has only standing terminal rules
- **THEN** desktop input and clipboard tools are absent. An explicit MCP write opt-in can enable them subject to per-desktop control and clipboard grants

[Source](../../../internal/mcp/tools.go) · [TestRDPToolsRequireLocalWorkerAndExplicitWrites](../../../internal/mcp/desktop_test.go)

<!-- transition {"id":"mcp-tools.desktop-tool-opt-in","from":"rdp.shared","to":"rdp.shared","actor":"model-client","event":"enumerate-desktop-tools","outcome":"explicit-writes-required","expect":{"terminalRuleEnablesDesktopWrites":false,"explicitWritesEnablesTools":true,"rawClipboardReadNeedsExplicitOptIn":true},"source":["code:internal/mcp/tools.go","cli:mcp","op:rdp_input","op:rdp_clipboard_get","op:rdp_clipboard_set","op:rdp_clipboard_copy"],"test":"internal/mcp/desktop_test.go::TestRDPToolsRequireLocalWorkerAndExplicitWrites","via":["test"],"logs":[],"paths":["internal/cli/mcp_cmd.go","internal/mcp/desktop.go","internal/hub/server/rdp_access.go","internal/hub/server/rdp_effects.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Return one bounded image and separate observation metadata

- **WHEN** an authorized model client requests a changed area or a fresh view and the Hub returns an image
- **THEN** the MCP tool emits the image in its own content item and retains geometry and revision in metadata without a second base64 image in text or structured content

[Source](../../../internal/mcp/desktop.go) · [TestRDPObservationReturnsImageAndSeparateMetadata](../../../internal/mcp/desktop_test.go)

<!-- transition {"id":"mcp-tools.desktop-tool-image","from":"rdp.shared","to":"rdp.shared","actor":"model-client","event":"observe-desktop","outcome":"one-image","expect":{"imageItems":1,"revisionPresent":true,"duplicateImageInText":false,"duplicateImageInStructuredContent":false},"source":["code:internal/mcp/desktop.go","cli:mcp","op:rdp_observe"],"test":"internal/mcp/desktop_test.go::TestRDPObservationReturnsImageAndSeparateMetadata","via":["test"],"logs":[],"paths":["internal/desktop/canvas/encode.go","internal/mcp/server.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Expose one bounded and explicitly requested clipboard value

- **WHEN** an authorized model client with explicitly enabled clipboard tools requests remote text
- **THEN** the tool returns one content item marked as untrusted remote data. Oversized responses fail without returning their text

[Source](../../../internal/mcp/desktop.go) · [TestRDPClipboardToModelIsOneExplicitUntrustedValue](../../../internal/mcp/desktop_test.go)

<!-- transition {"id":"mcp-tools.desktop-tool-clipboard","from":"rdp.shared","to":"rdp.shared","actor":"model-client","event":"read-desktop-clipboard","outcome":"untrusted-text","expect":{"clipboardCopies":1,"untrustedLabel":true,"oversizedClipboardEchoed":false},"source":["code:internal/mcp/desktop.go","cli:mcp","op:rdp_clipboard_get"],"test":"internal/mcp/desktop_test.go::TestRDPClipboardToModelIsOneExplicitUntrustedValue","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_effects.go","internal/mcp/server.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->
