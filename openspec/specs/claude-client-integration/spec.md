# Claude Client Integrations Specification

## Purpose

Minion provides an ordinary Claude Code MCP integration, an explicitly prepared Linux terminal, and a distinct managed Claude desktop Worker. Each path exposes its own identity and permissions.

## Requirements

### Requirement: Require local operator approval for standing Claude Code permission

Standing rules SHALL be created only after the local operator reviews concrete operations and Worker/session scope. The MCP client SHALL reread the rules for each gated operation, deny attempts from outside the configured scope and fail closed on a malformed allowlist.

#### Scenario: Require an affirmative local reply before saving a standing rule

- **WHEN** the operator starts claude allow with an eligible operation and concrete target
- **THEN** the rule is presented for approval and nothing is saved without the required affirmative reply

[Source](../../../internal/cli/claude_allow.go) · [TestClaudeAllowAsksAndWritesNothingWithoutYes](../../../internal/cli/claude_allow_test.go)

<!-- transition {"id":"claude-client-integration.allow-review","from":"worker.ready","to":"claude-client-integration.standing-review","actor":"operator","event":"review-standing-rule","outcome":"reviewed","expect":{"ruleWrittenWithoutYes":false},"source":["code:internal/cli/claude_allow.go","cli:claude allow","cli:claude"],"paths":["internal/claudeallow/gate.go"],"test":"internal/cli/claude_allow_test.go::TestClaudeAllowAsksAndWritesNothingWithoutYes","via":["test"],"logs":[],"noLog":"The preview precedes writing the local rule file."} -->

#### Scenario: Refuse creating a standing rule from inside Claude Code

- **WHEN** a shell controlled by Claude Code invokes the standing allow command
- **THEN** the command rejects approval through that environment before changing the allowlist

[Source](../../../internal/cli/claude_allow.go) · [TestClaudeAllowRefusesInsideClaudeCode](../../../internal/cli/claude_allow_test.go)

<!-- transition {"id":"claude-client-integration.forbid-harness-allow","from":"worker.ready","to":"worker.ready","actor":"harness","event":"review-standing-rule","outcome":"refused","stay":"Use the operator’s own local terminal for permission review.","expect":{"ruleWritten":false},"source":["code:internal/cli/claude_allow.go","cli:claude allow"],"test":"internal/cli/claude_allow_test.go::TestClaudeAllowRefusesInsideClaudeCode","via":["test"],"logs":[],"noLog":"The command refuses before writing local configuration."} -->

#### Scenario: Save and display an approved target and operation rule

- **WHEN** the operator accepts the proposed standing rule in their own terminal
- **THEN** the local status shows it and its restriction remains limited to the approved targets and operations

[Source](../../../internal/cli/claude_allow.go) · [TestClaudeAllowStatusRevokeRoundTrip](../../../internal/cli/claude_allow_test.go)

<!-- transition {"id":"claude-client-integration.allow-save","from":"claude-client-integration.standing-review","to":"claude-client-integration.standing-rule","actor":"operator","event":"approve-standing-rule","outcome":"saved","expect":{"ruleVisibleInStatus":true},"source":["code:internal/cli/claude_allow.go","cli:claude allow","cli:claude status"],"paths":["internal/claudeallow/gate.go"],"test":"internal/cli/claude_allow_test.go::TestClaudeAllowStatusRevokeRoundTrip","via":["test"],"logs":[],"noLog":"This approval is a local allowlist file change, separate from a Hub grant."} -->

#### Scenario: Evaluate the current selected target against the standing rule

- **WHEN** MCP receives a write or rule-restricted read for a Worker and session named by the effective backend
- **THEN** the gate allows only covered targets before calling the backend

[Source](../../../internal/claudeallow/gate.go) · [TestMCPGateJudgesSoloTargetsOnTheHubWorkerItIsForwardedTo](../../../internal/cli/claude_allow_gate_test.go)

<!-- transition {"id":"claude-client-integration.match","from":"claude-client-integration.standing-rule","to":"claude-client-integration.standing-rule","actor":"model","event":"apply-standing-rule","outcome":"scoped","stay":"Each future tool call rereads current rules and the target.","requires":["scoped","broken"],"expect":{"actualDestinationChecked":true},"source":["code:internal/claudeallow/gate.go"],"paths":["internal/cli/mcp_cmd.go"],"test":"internal/cli/claude_allow_gate_test.go::TestMCPGateJudgesSoloTargetsOnTheHubWorkerItIsForwardedTo","via":["test"],"logs":[],"noLog":"The rule check by itself neither sends input nor creates a Hub grant."} -->

#### Scenario: Fail closed if an existing allowlist cannot be parsed

- **WHEN** the gate reads a malformed allowlist during a call
- **THEN** the gated call is refused before it reaches the Worker or Hub

[Source](../../../internal/claudeallow/gate.go) · [TestGateFailsClosedOnABrokenAllowlist](../../../internal/claudeallow/allow_test.go)

<!-- transition {"id":"claude-client-integration.broken-rule","from":"claude-client-integration.standing-rule","to":"claude-client-integration.standing-rule","actor":"model","event":"apply-standing-rule","outcome":"broken","stay":"Correct the local allowlist before retrying.","expect":{"backendCalls":0},"source":["code:internal/claudeallow/gate.go"],"test":"internal/claudeallow/allow_test.go::TestGateFailsClosedOnABrokenAllowlist","via":["test"],"logs":[],"noLog":"The error is returned during rule loading."} -->

#### Scenario: Disable rule-only write access as soon as the last rule is revoked

- **WHEN** the operator revokes the final write rule while a tool session is open
- **THEN** the MCP gate refuses later writes even if the tool was offered at startup

[Source](../../../internal/claudeallow/gate.go) · [TestMCPWritesOnlyForRulesFailClosedAfterTheLastRevoke](../../../internal/cli/claude_allow_gate_test.go)

<!-- transition {"id":"claude-client-integration.revoke","from":"claude-client-integration.standing-rule","to":"claude-client-integration.standing-revoked","actor":"operator","event":"revoke-standing-rule","outcome":"revoked","end":true,"expect":{"writeAllowedAfterRevoke":false},"source":["code:internal/claudeallow/gate.go","cli:claude revoke"],"paths":["internal/cli/claude_allow.go","internal/cli/mcp_cmd.go"],"test":"internal/cli/claude_allow_gate_test.go::TestMCPWritesOnlyForRulesFailClosedAfterTheLastRevoke","via":["test"],"logs":[],"noLog":"The revocation changes local rules and blocks before tool execution."} -->

### Requirement: Bound prepared terminal tooling to the verified process

The Linux launcher SHALL start the prepared Claude Code process with its inline scoped server and preserve unrelated CLI configuration. The MCP session SHALL refresh its catalog when the Worker lease generation changes. Unsupported host conditions SHALL fail as an explicit startup or lease error.

#### Scenario: Start Claude Code with only its scoped inline tool server

- **WHEN** an operator launches a supported prepared terminal
- **THEN** the launched command adds its inline Minion MCP server without changing the user’s other MCP configuration

[Source](../../../internal/cli/master_linux.go) · [TestMasterClaudeLaunchAddsOnlyItsInlineServer](../../../internal/cli/master_linux_test.go)

<!-- transition {"id":"claude-client-integration.master-launch","from":"worker.connected","to":"claude-client-integration.prepared-client","actor":"operator","event":"launch-prepared-cli","outcome":"started","expect":{"inlineServerAdded":true,"unrelatedConfigChanged":false},"source":["code:internal/cli/master_linux.go","cli:master","cli:master claude"],"paths":["internal/mcp/master.go"],"test":"internal/cli/master_linux_test.go::TestMasterClaudeLaunchAddsOnlyItsInlineServer","via":["test"],"logs":[],"noLog":"The launcher constructs the scoped invocation. Terminal authority requires a later verified lease."} -->

#### Scenario: Refresh prepared tools when the lease or catalog generation changes

- **WHEN** the Worker provides a replacement permitted tool catalog to its prepared terminal
- **THEN** the MCP server advertises the current tools and removes entries from the prior generation

[Source](../../../internal/mcp/master.go) · [TestMasterToolsFollowCatalogGeneration](../../../internal/mcp/master_test.go)

<!-- transition {"id":"claude-client-integration.master-tools","from":"claude-client-integration.prepared-client","to":"claude-client-integration.prepared-client","actor":"harness","event":"refresh-prepared-tools","outcome":"updated","stay":"Subsequent calls are restricted to the active scoped tool set.","expect":{"catalogGenerationTracked":true,"oldToolsRetired":true},"source":["code:internal/mcp/master.go","cli:master mcp"],"test":"internal/mcp/master_test.go::TestMasterToolsFollowCatalogGeneration","via":["test"],"logs":[],"noLog":"Tool discovery changes the current catalog view without sending a terminal operation."} -->

### Requirement: Keep managed Claude desktop separate from ordinary MCP

The desktop integration SHALL use its own installation state and managed Worker. Running server-process attachments SHALL have their own synthetic session names and status. The limited desktop catalog SHALL offer status and optional connect, and protect operations until the managed Worker is ready.

#### Scenario: Attach each desktop surface to its managed Worker

- **WHEN** a managed desktop tool server starts with valid installation state
- **THEN** it starts or reuses the Worker of that installation and attaches one synthetic session

[Source](../../../internal/cli/mcp_claude.go) · [TestClaudeEndpointStartsAndAttachesToTheWorkerOfItsInstallation](../../../internal/cli/mcp_claude_unix_test.go)

<!-- transition {"id":"claude-client-integration.desktop-attach","from":"claude-client-integration.desktop-launch","to":"claude-client-integration.desktop-attached","actor":"harness","event":"start-desktop","outcome":"attached","entry":true,"requires":["attached","missing-address"],"expect":{"managedWorkerSelected":true,"attachmentPresent":true},"source":["code:internal/cli/mcp_claude.go","setting:managed_host"],"paths":["internal/cli/mcp_claude_connect.go"],"test":"internal/cli/mcp_claude_unix_test.go::TestClaudeEndpointStartsAndAttachesToTheWorkerOfItsInstallation","via":["test"],"logs":[],"noLog":"Attachment prepares the managed client identity before terminal tool calls."} -->

#### Scenario: Expose setup status before a desktop Hub is configured

- **WHEN** the desktop server starts for an installation that has no Hub address
- **THEN** minion_status reports no_hub_address and the connect action can take the intended Hub address

[Source](../../../internal/cli/mcp_claude.go) · [TestClaudeMCPWithoutAHubAddress](../../../internal/cli/mcp_claude_test.go)

<!-- transition {"id":"claude-client-integration.missing-address","from":"claude-client-integration.desktop-launch","to":"claude-client-integration.desktop-configure","actor":"harness","event":"start-desktop","outcome":"missing-address","expect":{"status":"no_hub_address"},"source":["code:internal/cli/mcp_claude.go"],"paths":["internal/mcp/server.go"],"test":"internal/cli/mcp_claude_test.go::TestClaudeMCPWithoutAHubAddress","via":["test"],"logs":[],"noLog":"Status reads the unconfigured managed state."} -->

#### Scenario: Use the approved managed Hub address

- **WHEN** the user invokes minion_connect with the intended Hub address
- **THEN** the stored managed configuration and startup attempt stay associated with that installation

[Source](../../../internal/cli/mcp_claude_connect.go) · [TestClaudeConnect](../../../internal/cli/mcp_claude_connect_test.go)

<!-- transition {"id":"claude-client-integration.connect","from":"claude-client-integration.desktop-configure","to":"claude-client-integration.desktop-attached","actor":"harness","event":"connect-desktop","outcome":"configured","expect":{"installationScoped":true},"source":["code:internal/cli/mcp_claude_connect.go"],"paths":["internal/cli/mcp_claude.go"],"test":"internal/cli/mcp_claude_connect_test.go::TestClaudeConnect","via":["test"],"logs":[],"noLog":"The later Hub enrollment has its own approval and audit path."} -->

#### Scenario: Keep desktop calls local until the managed Worker is ready

- **WHEN** a desktop tool attempts a session operation before its managed attachment is ready
- **THEN** the tool returns the current readiness reason and sends no backend operation

[Source](../../../internal/cli/mcp_claude.go) · [TestReadyRefusesBeforeAnythingIsSent](../../../internal/mcp/claude_app_test.go)

<!-- transition {"id":"claude-client-integration.desktop-ready-gate","from":"claude-client-integration.desktop-attached","to":"claude-client-integration.desktop-attached","actor":"model","event":"call-desktop-tool","outcome":"not-ready","stay":"Follow the status hint and wait for the intended attachment.","expect":{"backendCalls":0},"source":["code:internal/cli/mcp_claude.go"],"paths":["internal/mcp/server.go"],"test":"internal/mcp/claude_app_test.go::TestReadyRefusesBeforeAnythingIsSent","via":["test"],"logs":[],"noLog":"A failed ready check occurs before dispatch to a terminal."} -->

#### Scenario: Share one managed Worker at concurrent desktop startup

- **WHEN** two tool servers in one installation start concurrently
- **THEN** one Worker is retained and both permitted process attachments get their own session

[Source](../../../internal/cli/mcp_claude.go) · [TestTwoClaudeEndpointsStartingAtOnceShareOneWorker](../../../internal/cli/mcp_claude_unix_test.go)

<!-- transition {"id":"claude-client-integration.surfaces","from":"claude-client-integration.desktop-attached","to":"claude-client-integration.desktop-attached","actor":"harness","event":"attach-surface","outcome":"shared-worker","stay":"Each later call stays scoped to its process session.","expect":{"workerCount":1,"distinctAttachments":true},"source":["code:internal/cli/mcp_claude.go"],"paths":["internal/worker/term/claude/host.go"],"test":"internal/cli/mcp_claude_unix_test.go::TestTwoClaudeEndpointsStartingAtOnceShareOneWorker","via":["test"],"logs":[],"noLog":"The concurrency test checks shared lifecycle and local attachment, independent of Hub access grants."} -->

#### Scenario: Expose only the intended managed desktop tool set

- **WHEN** the desktop harness requests tools from its MCP server
- **THEN** the response excludes unsupported terminal creation, files, apps and pipe features

[Source](../../../internal/mcp/server.go) · [TestClaudeAppToolList](../../../internal/mcp/claude_app_test.go)

<!-- transition {"id":"claude-client-integration.limited-catalog","from":"claude-client-integration.desktop-attached","to":"claude-client-integration.desktop-attached","actor":"model","event":"list-desktop-tools","outcome":"limited","stay":"Use a granted operation from the supported desktop catalog.","expect":{"limitedCatalog":true,"statusVisible":true},"source":["code:internal/mcp/server.go"],"paths":["internal/cli/mcp_claude.go"],"test":"internal/mcp/claude_app_test.go::TestClaudeAppToolList","via":["test"],"logs":[],"noLog":"Listing tools does not run an operation."} -->

#### Scenario: Retire an older attachment after incompatible managed settings change

- **WHEN** a newer desktop surface advertises a different Hub setting for the same installation
- **THEN** the earlier attachment ends and the retained managed configuration follows the newer valid setting

[Source](../../../internal/cli/mcp_claude_connect.go) · [TestClaudeReloadEndsTheAttachmentOfAnotherHub](../../../internal/cli/mcp_claude_connect_test.go)

<!-- transition {"id":"claude-client-integration.changed-hub","from":"claude-client-integration.desktop-attached","to":"claude-client-integration.desktop-attached","actor":"harness","event":"reload-desktop","outcome":"changed","stay":"Use a current tool process with the selected settings.","expect":{"earlierAttachmentUsable":false},"source":["code:internal/cli/mcp_claude_connect.go"],"paths":["internal/cli/mcp_claude.go"],"test":"internal/cli/mcp_claude_connect_test.go::TestClaudeReloadEndsTheAttachmentOfAnotherHub","via":["test"],"logs":[],"noLog":"Attachment replacement does not transfer the earlier terminal permission."} -->
