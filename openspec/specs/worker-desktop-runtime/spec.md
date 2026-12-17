# Desktop Integration Worker Runtime Specification

## Purpose

The desktop integration runs a limited Worker for one installation. It binds local attachments to that installation and stops after the last app connection remains detached.

## Requirements

### Requirement: Bind local app connections to the installation Worker

The desktop Worker SHALL serve its private installation endpoint and present only its supported session and local operations. An older extension cannot replace the running Worker’s newer settings.

#### Scenario: Provide a private per-installation endpoint and bounded operation set

- **WHEN** the desktop integration Worker starts for the selected installation
- **THEN** it serves the installation-local endpoint and exposes the restricted desktop Worker operation set. It does not create the ordinary per-user endpoint for that run

[Source](../../../internal/worker/agent/claude_endpoint.go) · [TestClaudeWorkerServesItsInstallationSocket](../../../internal/worker/agent/claude_endpoint_unix_test.go)

<!-- transition {"id":"worker-desktop-runtime.installation-endpoint","from":"worker-desktop-runtime.start","to":"worker-desktop-runtime.desktop-ready","actor":"worker","event":"start-desktop","outcome":"ready","entry":true,"expect":{"ordinary_socket_created":false,"restricted_ops_advertised":true},"source":["code:internal/worker/agent/claude_endpoint.go","desktop:core","desktop:localapi"],"paths":["internal/worker/agent/mod_localapi.go","internal/worker/agent/mod_core.go","internal/worker/localapi/endpoint.go"],"test":"internal/worker/agent/claude_endpoint_unix_test.go::TestClaudeWorkerServesItsInstallationSocket","via":["test"],"logs":[],"noLog":"The fixture checks the socket, operation inventory and terminal host."} -->

#### Scenario: Attach one connection to the installation host

- **WHEN** a valid desktop connection opens its attachment stream on that installation’s endpoint
- **THEN** the Worker returns its session name. The session remains attached while that connection is live

[Source](../../../internal/worker/agent/claude_endpoint.go) · [TestClaudeWorkerServesItsInstallationSocket](../../../internal/worker/agent/claude_endpoint_unix_test.go)

<!-- transition {"id":"worker-desktop-runtime.attach","from":"worker-desktop-runtime.desktop-ready","to":"worker-desktop-runtime.desktop-attached","actor":"operator","event":"attach","outcome":"named","expect":{"attachment_has_session_name":true,"attached_session_listed":true},"source":["code:internal/worker/agent/claude_endpoint.go","local:claude_attach"],"paths":["internal/worker/term/claude/host.go"],"test":"internal/worker/agent/claude_endpoint_unix_test.go::TestClaudeWorkerServesItsInstallationSocket","via":["test"],"logs":[],"noLog":"The test reads the progress reply and the resulting session listing."} -->

#### Scenario: Stop the installation Worker after its idle interval

- **WHEN** the last desktop connection detaches and no new one attaches during the idle interval
- **THEN** the runtime requests stop after the idle window. A fresh attachment disarms the pending stop

[Source](../../../internal/worker/agent/claude_endpoint.go) · [TestClaudeIdleStop](../../../internal/worker/agent/claude_endpoint_test.go)

<!-- transition {"id":"worker-desktop-runtime.idle","from":"worker-desktop-runtime.desktop-attached","to":"worker-desktop-runtime.desktop-idle-stop","actor":"worker","event":"detach-final","outcome":"stopped","end":true,"expect":{"idle_stop_when_empty":true,"attach_disarms_stop":true},"source":["code:internal/worker/agent/claude_endpoint.go","desktop:claude_idle"],"paths":["internal/worker/agent/runtime.go"],"test":"internal/worker/agent/claude_endpoint_test.go::TestClaudeIdleStop","via":["test"],"logs":[],"noLog":"The unit test controls the idle timer and attachment count."} -->
