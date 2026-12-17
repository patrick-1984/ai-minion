## ADDED Requirements

### Requirement: Keep remote desktop tools scoped and economical

The local Worker MCP backend SHALL expose only authorized desktop client operations. Input and all clipboard tools MUST require independent explicit MCP write enablement, including clipboard reads, and remain subject to the desktop grant. The tool layer SHALL return bounded images as image content with separate observation metadata, and label explicitly requested clipboard text as untrusted remote data.

#### Scenario: Expose desktop listing and observation only on a compatible local backend

- **WHEN** a Model Context Protocol client enables the local Worker backend or configures a Hub API-key backend
- **THEN** the local backend can list and observe granted desktops. A Hub key backend omits desktop tools and desktop management is absent from both

[Source](../../../../../../internal/mcp/desktop.go) · [TestRDPToolsRequireLocalWorkerAndExplicitWrites](../../../../../../internal/mcp/desktop_test.go)

<!-- transition {"id":"mcp-tools.desktop-tool-scope","from":"rdp.shared","to":"rdp.shared","actor":"model-client","event":"enumerate-desktop-tools","outcome":"local-reads","expect":{"localReadToolsPresent":true,"hubKeyToolsPresent":false,"managementToolPresent":false},"source":["code:internal/mcp/desktop.go","cli:mcp","op:rdp_list","op:rdp_observe","op:rdp_manage","feature:rdp.forward.v1"],"test":"internal/mcp/desktop_test.go::TestRDPToolsRequireLocalWorkerAndExplicitWrites","via":["test"],"logs":[],"paths":["internal/mcp/tools.go","internal/cli/mcp_cmd.go","internal/ops/rdp.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Require explicit permission for desktop control and clipboard tools

- **WHEN** the local MCP server is read-only or has only standing terminal rules
- **THEN** desktop input and clipboard tools are absent. An explicit MCP write opt-in can enable them subject to per-desktop control and clipboard grants

[Source](../../../../../../internal/mcp/tools.go) · [TestRDPToolsRequireLocalWorkerAndExplicitWrites](../../../../../../internal/mcp/desktop_test.go)

<!-- transition {"id":"mcp-tools.desktop-tool-opt-in","from":"rdp.shared","to":"rdp.shared","actor":"model-client","event":"enumerate-desktop-tools","outcome":"explicit-writes-required","expect":{"terminalRuleEnablesDesktopWrites":false,"explicitWritesEnablesTools":true,"rawClipboardReadNeedsExplicitOptIn":true},"source":["code:internal/mcp/tools.go","cli:mcp","op:rdp_input","op:rdp_clipboard_get","op:rdp_clipboard_set","op:rdp_clipboard_copy"],"test":"internal/mcp/desktop_test.go::TestRDPToolsRequireLocalWorkerAndExplicitWrites","via":["test"],"logs":[],"paths":["internal/cli/mcp_cmd.go","internal/mcp/desktop.go","internal/hub/server/rdp_access.go","internal/hub/server/rdp_effects.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Return one bounded image and separate observation metadata

- **WHEN** an authorized model client requests a changed area or a fresh view and the Hub returns an image
- **THEN** the MCP tool emits the image in its own content item and retains geometry and revision in metadata without a second base64 image in text or structured content

[Source](../../../../../../internal/mcp/desktop.go) · [TestRDPObservationReturnsImageAndSeparateMetadata](../../../../../../internal/mcp/desktop_test.go)

<!-- transition {"id":"mcp-tools.desktop-tool-image","from":"rdp.shared","to":"rdp.shared","actor":"model-client","event":"observe-desktop","outcome":"one-image","expect":{"imageItems":1,"revisionPresent":true,"duplicateImageInText":false,"duplicateImageInStructuredContent":false},"source":["code:internal/mcp/desktop.go","cli:mcp","op:rdp_observe"],"test":"internal/mcp/desktop_test.go::TestRDPObservationReturnsImageAndSeparateMetadata","via":["test"],"logs":[],"paths":["internal/desktop/canvas/encode.go","internal/mcp/server.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Expose one bounded and explicitly requested clipboard value

- **WHEN** an authorized model client with explicitly enabled clipboard tools requests remote text
- **THEN** the tool returns one content item marked as untrusted remote data. Oversized responses fail without returning their text

[Source](../../../../../../internal/mcp/desktop.go) · [TestRDPClipboardToModelIsOneExplicitUntrustedValue](../../../../../../internal/mcp/desktop_test.go)

<!-- transition {"id":"mcp-tools.desktop-tool-clipboard","from":"rdp.shared","to":"rdp.shared","actor":"model-client","event":"read-desktop-clipboard","outcome":"untrusted-text","expect":{"clipboardCopies":1,"untrustedLabel":true,"oversizedClipboardEchoed":false},"source":["code:internal/mcp/desktop.go","cli:mcp","op:rdp_clipboard_get"],"test":"internal/mcp/desktop_test.go::TestRDPClipboardToModelIsOneExplicitUntrustedValue","via":["test"],"logs":[],"paths":["internal/hub/server/rdp_effects.go","internal/mcp/server.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->
