## Why

A Minion operator needs to observe and work on a permitted Windows or Linux RDP desktop, including a desktop without outbound Internet access. The Hub needs a live view, and an enrolled Minion needs a bounded way to request graphics and deliberately exchange text. The operator must be able to recognize a reviewed server before sending ordinary login credentials.

The reviewed base is `7d694661428850591054831ed318bc5a11f6ebb6`.

## What Changes

- Open an approved RDP connection from the administrator's Hub browser session. Inspect the certificate without credentials, remember exact trust by administrator and endpoint, and require a fresh review when the leaf changes.
- Run each desktop in a separate child of the Minion executable. Show the live framebuffer with a fixed-region view, incremental images, independent viewer baselines and native-coordinate control.
- Give an enrolled Worker explicit permission for a single active desktop. Keep view, input and clipboard options distinct from terminal sharing. Offer direct Unicode clipboard transfer through the Hub.
- Expose the local Worker commands and MCP observation tools. Return a bounded image separately from its metadata and keep desktop content out of Hub audit records and diagnostics.

## Capabilities

### New Capabilities

- `rdp-desktops` describes server identity, browser ownership, delegation, bounded observation, input, clipboard, private child isolation and CLI use.

### Modified Capabilities

- `hub-worker-routing` describes authenticated Worker desktop calls, feature negotiation and cancellation independently of terminal grants.
- `mcp-tools` describes local backend eligibility, explicit desktop write opt-in and separate image and clipboard content.

## Impact

The Hub and participating native Workers need compatible builds. The Minion binary, Hub web pages, operation catalog and OpenAPI, client forwarding, MCP, operator guidance and integration fixtures are in scope. Pin storage is durable. Active desktops and grants end with the originating sign-in or connection, including on Hub restart. Existing installations begin with empty pin storage.
