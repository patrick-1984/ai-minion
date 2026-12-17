## MODIFIED Requirements

### Requirement: Publish the catalog through the configured read or write surface

The server SHALL expose catalog-backed tools on stdio with derived schemas and structured results. Mutating tools SHALL be absent by default. Write opt-in or an applicable standing-rule entry point SHALL enable only the eligible write set. Browser-session-only operations stay available through browser paths. Scheduler-only operations SHALL be omitted from all MCP tool listings.

#### Scenario: Start a read-only MCP session by default

- **WHEN** a client starts minion mcp without write opt-in or standing write rules
- **THEN** eligible read tools are visible and write tools are absent

[Source](../../../../../../internal/cli/mcp_cmd.go) · [TestMCPIsReadOnlyByDefault](../../../../../../internal/cli/mcp_cmd_test.go)

<!-- transition {"id":"mcp-tools.readonly","from":"worker.ready","to":"mcp-tools.mcp-ready","actor":"harness","event":"start-mcp","outcome":"read-only","requires":["read-only","writes-enabled","bad-config"],"expect":{"writesVisible":false,"readsVisible":true},"source":["code:internal/cli/mcp_cmd.go","cli:mcp"],"paths":["internal/mcp/server.go"],"test":"internal/cli/mcp_cmd_test.go::TestMCPIsReadOnlyByDefault","via":["test"],"logs":[],"noLog":"The tool listing reads the catalog without invoking backend operations."} -->

#### Scenario: Expose write tools only on the configured opt-in

- **WHEN** the owner starts the server with its write switch or environment setting
- **THEN** eligible write tools appear with the read tools

[Source](../../../../../../internal/cli/mcp_cmd.go) · [TestMCPAllowWritesBySwitchOrEnvironment](../../../../../../internal/cli/mcp_cmd_test.go)

<!-- transition {"id":"mcp-tools.enable-writes","from":"worker.ready","to":"mcp-tools.mcp-ready","actor":"harness","event":"start-mcp","outcome":"writes-enabled","expect":{"writesVisible":true},"source":["code:internal/cli/mcp_cmd.go","setting:mcp_allow_writes"],"paths":["internal/mcp/server.go"],"test":"internal/cli/mcp_cmd_test.go::TestMCPAllowWritesBySwitchOrEnvironment","via":["test"],"logs":[],"noLog":"Tool enumeration submits no backend operation. Startup also emits its configured write-mode warning."} -->

#### Scenario: Reject an invalid write-intent setting

- **WHEN** the startup configuration contains an invalid allow-writes value
- **THEN** the command refuses before creating an MCP server

[Source](../../../../../../internal/cli/mcp_cmd.go) · [TestMCPInvalidSettingIsRefused](../../../../../../internal/cli/mcp_cmd_test.go)

<!-- transition {"id":"mcp-tools.invalid-write-mode","from":"worker.ready","to":"mcp-tools.mcp-start-refused","actor":"harness","event":"start-mcp","outcome":"bad-config","end":true,"expect":{"serverStarted":false},"source":["code:internal/cli/mcp_cmd.go"],"test":"internal/cli/mcp_cmd_test.go::TestMCPInvalidSettingIsRefused","via":["test"],"logs":[],"noLog":"Startup validation exits before creating tools."} -->

#### Scenario: Derive tool input from the operation argument type

- **WHEN** the MCP client requests its tool list after initialization
- **THEN** the tool schema describes the typed operation arguments and avoids CLI-only flag syntax

[Source](../../../../../../internal/mcp/tools.go) · [TestInputSchemaDerivedFromArgumentType](../../../../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.catalog-schema","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"model","event":"list-tools","outcome":"schema","stay":"Use the published schema for tool calls.","expect":{"argumentSchemaDerived":true},"source":["code:internal/mcp/tools.go"],"paths":["internal/mcp/schema.go"],"test":"internal/mcp/server_test.go::TestInputSchemaDerivedFromArgumentType","via":["test"],"logs":[],"noLog":"Catalog enumeration is read-only and does not run a tool."} -->

#### Scenario: Exchange MCP requests and results on stdio

- **WHEN** a client initializes and calls tools over the stdio transport
- **THEN** the server communicates using MCP messages and returns structured tool results

[Source](../../../../../../internal/mcp/server.go) · [TestServeOverStdio](../../../../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.stdio","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"harness","event":"stdio-round-trip","outcome":"served","stay":"The session can continue with further tool calls.","expect":{"stdioProtocolWorking":true},"source":["code:internal/mcp/server.go"],"paths":["internal/mcp/tools.go"],"test":"internal/mcp/server_test.go::TestServeOverStdio","via":["test"],"logs":[],"noLog":"The test exercises protocol traffic and catalog replies."} -->

#### Scenario: Keep scheduler maintenance outside the model tool list

- **WHEN** a client enumerates the MCP catalog with writes either enabled or disabled
- **THEN** the private maintenance operation is absent, so tool configuration cannot authorize installation or restart

[Source](../../../../../../internal/mcp/tools.go) · [TestOneToolPerWorkerOpWithCatalogDescription](../../../../../../internal/mcp/server_test.go)

<!-- transition {"id":"mcp-tools.private-maintenance-mcp","from":"mcp-tools.mcp-ready","to":"mcp-tools.mcp-ready","actor":"model","event":"list-scheduler-tool","outcome":"absent","expect":{"schedulerToolPresent":false},"source":["code:internal/mcp/tools.go","scheduler:usage_maintenance","cli:mcp"],"test":"internal/mcp/server_test.go::TestOneToolPerWorkerOpWithCatalogDescription","via":["test"],"logs":[],"paths":["internal/mcp/server.go","internal/ops/usage_maintenance.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->
