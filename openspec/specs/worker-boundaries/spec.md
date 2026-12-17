# Worker policy and caller boundaries Specification

## Purpose

The caller can choose a target Worker. Its identity, membership of the active session host and the target’s local vetoes must still agree at execution time.

## Requirements

### Requirement: Resolve caller sessions on the actual local server

The Worker SHALL keep a request for its own session on the local path. For a foreign session-control target it SHALL use the authenticated Hub connection and include a derived source session only when the pane and supported server evidence match. It SHALL NOT queue work for later execution when this route is unavailable.

#### Scenario: Keep a self-targeted read local

- **WHEN** a client names its own Worker as the target
- **THEN** the request stays on the local endpoint and does not create a second routed call.

[Source](../../../internal/worker/agent/local_forward.go) · [TestSameWorkerTargetStaysLocal](../../../internal/worker/agent/local_forward_test.go)

<!-- transition {"id":"worker-boundaries.local","from":"worker.ready","to":"worker-boundaries.local","actor":"worker","event":"resolve","outcome":"self","entry":true,"end":true,"requires":["self","foreign","unbound","offline"],"expect":{"hubCalls":0},"source":["code:internal/worker/agent/local_forward.go"],"test":"internal/worker/agent/local_forward_test.go::TestSameWorkerTargetStaysLocal","via":["test"],"logs":[],"noLog":"The routing choice makes no remote request."} -->

#### Scenario: Carry an established source session

- **WHEN** a local caller names a foreign Worker and its pane resolves on the current session server
- **THEN** the Worker attaches the derived source session to the forwarded call. The Hub still decides whether that session has a grant.

[Source](../../../internal/worker/agent/local_forward.go) · [TestForeignTargetIsForwardedWithTheSourceSession](../../../internal/worker/agent/local_forward_test.go)

<!-- transition {"id":"worker-boundaries.forward","from":"worker.ready","to":"worker-boundaries.routed","actor":"worker","event":"resolve","outcome":"foreign","end":true,"expect":{"sourceSessionAttached":true},"source":["code:internal/worker/agent/local_forward.go","feature:session.forward"],"test":"internal/worker/agent/local_forward_test.go::TestForeignTargetIsForwardedWithTheSourceSession","via":["test"],"logs":[],"noLog":"The forwarding probe observes the call envelope before execution."} -->

#### Scenario: Reject a stale server association

- **WHEN** a client presents a pane ID from a restarted or different tmux server
- **THEN** the Worker cannot borrow a session of the replacement server to establish a grant.

[Source](../../../internal/worker/agent/local_forward.go) · [TestSourceSessionOfAPaneOfARestartedTmuxServerIsNone](../../../internal/worker/agent/local_forward_test.go)

<!-- transition {"id":"worker-boundaries.stale","from":"worker.ready","to":"worker-boundaries.routed","actor":"worker","event":"resolve","outcome":"unbound","expect":{"sourceSessionAttached":false},"source":["code:internal/worker/agent/local_forward.go"],"test":"internal/worker/agent/local_forward_test.go::TestSourceSessionOfAPaneOfARestartedTmuxServerIsNone","via":["test"],"logs":[],"noLog":"Missing evidence creates no grant binding."} -->

#### Scenario: Do not retain a command while offline

- **WHEN** the request needs another Worker and there is no Hub connection
- **THEN** the caller receives worker_offline and no operation waits for the next reconnect.

[Source](../../../internal/worker/agent/local_forward.go) · [TestForeignTargetWithoutAHubConnectionIsAClearError](../../../internal/worker/agent/local_forward_test.go)

<!-- transition {"id":"worker-boundaries.offline","from":"worker.ready","to":"worker-boundaries.refused","actor":"worker","event":"resolve","outcome":"offline","end":true,"expect":{"code":"worker_offline","queued":false},"source":["code:internal/worker/agent/local_forward.go"],"test":"internal/worker/agent/local_forward_test.go::TestForeignTargetWithoutAHubConnectionIsAClearError","via":["test"],"logs":[],"noLog":"The Worker has no authenticated route on which to deliver the call."} -->

### Requirement: Intersect remote permission with local control

A Worker SHALL apply its own preview, sharing, message-origin, new-session and file-transfer limits even when the Hub authorizes a request. A valid grant can replace the source allowlist check for the granted call. It SHALL NOT lift preview-only or share selection. An administrator cannot widen local restrictions through Hub policy.

#### Scenario: Default to no peer messages

- **WHEN** an ordinary peer Worker sends a message to a target with its default acceptance rule
- **THEN** the target refuses that peer source. Local messages and direct user operations are evaluated separately.

[Source](../../../internal/worker/agent/opserver.go) · [TestPipeAcceptFromNoneRefusesOtherWorkersButNotUsersOrItself](../../../internal/worker/agent/opserver_origin_test.go)

<!-- transition {"id":"worker-boundaries.pipe","from":"worker.connected","to":"worker-boundaries.refused","actor":"worker","event":"check-origin","outcome":"peer","expect":{"peerAllowed":false},"source":["code:internal/worker/agent/opserver.go","setting:pipe_accept_from"],"paths":["internal/config/settings_worker_core.go"],"test":"internal/worker/agent/opserver_origin_test.go::TestPipeAcceptFromNoneRefusesOtherWorkersButNotUsersOrItself","via":["test"],"logs":[],"noLog":"This policy probe checks admission before writing terminal bytes.","requires":["peer","grant","preview"]} -->

#### Scenario: Limit the exception for session grants

- **WHEN** a valid session origin would otherwise fail the peer acceptance list
- **THEN** that list may be bypassed for the grant. The remaining preview and sharing checks still apply.

[Source](../../../internal/worker/agent/opserver.go) · [TestGrantOriginBypassesPipeAcceptFromOnly](../../../internal/worker/agent/opserver_origin_test.go)

<!-- transition {"id":"worker-boundaries.grant","from":"worker.connected","to":"worker-boundaries.guarded","actor":"worker","event":"check-origin","outcome":"grant","end":true,"expect":{"otherGuardsRemain":true},"source":["code:internal/worker/agent/opserver.go"],"test":"internal/worker/agent/opserver_origin_test.go::TestGrantOriginBypassesPipeAcceptFromOnly","via":["test"],"logs":[],"noLog":"The source check alone is not delivery evidence."} -->

#### Scenario: Preserve local preview-only mode

- **WHEN** a write arrives with a grant while local preview-only mode or the target share rule prohibits it
- **THEN** no input is sent to the session.

[Source](../../../internal/worker/agent/opserver.go) · [TestGrantOriginDoesNotLiftPreviewOnlyOrTheShareSelection](../../../internal/worker/agent/opserver_origin_test.go)

<!-- transition {"id":"worker-boundaries.preview","from":"worker.connected","to":"worker-boundaries.refused","actor":"worker","event":"check-origin","outcome":"preview","expect":{"sent":false},"source":["code:internal/worker/agent/opserver.go","setting:preview_only"],"paths":["internal/worker/agent/exec_write.go"],"test":"internal/worker/agent/opserver_origin_test.go::TestGrantOriginDoesNotLiftPreviewOnlyOrTheShareSelection","via":["test"],"logs":[],"noLog":"The guard probe observes absence of input on the target."} -->

#### Scenario: Apply the local session-creation veto

- **WHEN** a caller requests a new session while the Worker disallows creation
- **THEN** the Worker refuses regardless of whether the operation originated at the Hub, CLI or MCP. Existing sessions remain available under their own policy.

[Source](../../../internal/worker/agent/exec_sessions.go) · [TestNewSessionsBlockHoldsForEveryOrigin](../../../internal/worker/agent/newsessions_test.go)

<!-- transition {"id":"worker-boundaries.create","from":"worker.ready","to":"worker-boundaries.refused","actor":"worker","event":"check-local","outcome":"creation","expect":{"newSession":false},"source":["code:internal/worker/agent/exec_sessions.go","setting:allow_new_sessions"],"paths":["internal/config/settings_worker_core.go"],"test":"internal/worker/agent/newsessions_test.go::TestNewSessionsBlockHoldsForEveryOrigin","via":["test"],"logs":[],"noLog":"The policy decision precedes a session allocation.","requires":["creation","files","sensitive","share-lock"]} -->

#### Scenario: Keep the more restrictive local file choice

- **WHEN** a saved file policy is narrower than the environment configuration
- **THEN** the Worker does not widen transfers on the basis of the environment alone.

[Source](../../../internal/config/settings_worker_files.go) · [TestResolveFileTransferFileNarrowsEnv](../../../internal/config/settings_worker_files_test.go)

<!-- transition {"id":"worker-boundaries.narrow","from":"worker.ready","to":"worker-boundaries.guarded","actor":"worker","event":"check-local","outcome":"files","expect":{"widened":false},"source":["code:internal/config/settings_worker_files.go"],"test":"internal/config/settings_worker_files_test.go::TestResolveFileTransferFileNarrowsEnv","via":["test"],"logs":[],"noLog":"The resolver combines local policy before any transfer request."} -->

#### Scenario: Keep sensitive names separate from project protections

- **WHEN** a receiver decides whether a push may target a sensitive location
- **THEN** the sensitive-name refusal still applies if the configurable protection of project files is disabled.

[Source](../../../internal/filexfer/path.go) · [TestProtectedAndSensitiveNames](../../../internal/filexfer/path_test.go)

<!-- transition {"id":"worker-boundaries.protect","from":"worker.ready","to":"worker-boundaries.refused","actor":"worker","event":"check-local","outcome":"sensitive","expect":{"sensitiveAllowed":false},"source":["code:internal/filexfer/path.go","setting:file_transfer_protected"],"paths":["internal/config/settings_worker_files.go"],"test":"internal/filexfer/path_test.go::TestProtectedAndSensitiveNames","via":["test"],"logs":[],"noLog":"Name classification does not stage bytes."} -->

#### Scenario: Reject a remote sharing change

- **WHEN** a caller asks to modify sharing while the Worker enforces share_lock
- **THEN** the selection is not changed. Preview-only also prevents the write.

[Source](../../../internal/worker/agent/exec_share.go) · [TestShareSetRefusedByTheLocalLockAndByPreviewOnly](../../../internal/worker/agent/exec_share_test.go)

<!-- transition {"id":"worker-boundaries.lock","from":"worker.ready","to":"worker-boundaries.refused","actor":"worker","event":"check-local","outcome":"share-lock","expect":{"selectionChanged":false},"source":["code:internal/worker/agent/exec_share.go","setting:share_lock"],"test":"internal/worker/agent/exec_share_test.go::TestShareSetRefusedByTheLocalLockAndByPreviewOnly","via":["test"],"logs":[],"noLog":"This test checks the unchanged selection."} -->

### Requirement: Separate local visibility from remote sharing

The Worker SHALL report whether a new session would be visible to the person on that host. Visibility depends on the selected backend, account and socket. It SHALL NOT imply that the Hub can inspect an unshared session, or disclose the local socket and account detail in the greeting.

#### Scenario: Use the effective session host

- **WHEN** the Worker determines visibility for a tmux session
- **THEN** the decision distinguishes the user’s default server from a private server and honors the supported visibility setting.

[Source](../../../internal/worker/agent/sessionhost_info.go) · [TestDecideTmuxHost](../../../internal/worker/agent/sessionhost_info_test.go)

<!-- transition {"id":"worker-boundaries.visibility","from":"worker.ready","to":"worker-boundaries.guarded","actor":"worker","event":"describe","outcome":"tmux","expect":{"socketSensitive":true},"source":["code:internal/worker/agent/sessionhost_info.go","setting:sessions_visible"],"paths":["internal/config/settings_session_host.go"],"test":"internal/worker/agent/sessionhost_info_test.go::TestDecideTmuxHost","via":["test"],"logs":[],"noLog":"The handshake reports a fixed reason code and keeps local detail separate.","requires":["tmux","conpty"]} -->

#### Scenario: Identify an internal console

- **WHEN** the Windows Worker uses its in-process ConPTY host
- **THEN** a new session is reported as hidden and the Worker restart semantics differ from psmux.

[Source](../../../internal/worker/agent/sessionhost_info.go) · [TestDecideWindowsHost](../../../internal/worker/agent/sessionhost_info_test.go)

<!-- transition {"id":"worker-boundaries.windows","from":"worker.ready","to":"worker-boundaries.guarded","actor":"worker","event":"describe","outcome":"conpty","expect":{"hidden":true},"source":["code:internal/worker/agent/sessionhost_info.go"],"test":"internal/worker/agent/sessionhost_info_test.go::TestDecideWindowsHost","via":["test"],"logs":[],"noLog":"The decision is returned in a host capability report."} -->

#### Scenario: Persist an explicit local choice

- **WHEN** the owner changes the saved share selection with worker config share
- **THEN** the Worker saves the requested mode and keeps the configured share choice consistent with its state.

[Source](../../../internal/cli/worker_config.go) · [TestConfigShareKeepsTheShareExistingKeyOfTheConfigFileInStep](../../../internal/cli/worker_config_test.go)

<!-- transition {"id":"worker-boundaries.share","from":"worker.ready","to":"worker-boundaries.guarded","actor":"operator","event":"configure","outcome":"shared","expect":{"sourcesAligned":true},"source":["code:internal/cli/worker_config.go","cli:worker config share","setting:share_existing","migration:worker/0002_share_selection"],"test":"internal/cli/worker_config_test.go::TestConfigShareKeepsTheShareExistingKeyOfTheConfigFileInStep","via":["test"],"logs":[],"noLog":"The local configuration probe checks file and store values.","requires":["shared","reconnect","running"]} -->

#### Scenario: Nudge a running Worker

- **WHEN** the operator requests a reconnect from the local command
- **THEN** the command directs its request to the running Worker without replacing the enrollment.

[Source](../../../internal/cli/worker_reconnect.go) · [TestWorkerReconnectAsksTheRunningWorker](../../../internal/cli/worker_reconnect_test.go)

<!-- transition {"id":"worker-boundaries.reconnect","from":"worker.ready","to":"worker-boundaries.guarded","actor":"operator","event":"configure","outcome":"reconnect","expect":{"newEnrollment":false},"source":["code:internal/cli/worker_reconnect.go","cli:worker reconnect"],"test":"internal/cli/worker_reconnect_test.go::TestWorkerReconnectAsksTheRunningWorker","via":["test"],"logs":[],"noLog":"A reconnect request has no enrollment mutation."} -->

#### Scenario: Refuse reset after a concurrent start

- **WHEN** the Worker starts while an operator is responding to the reset prompt
- **THEN** the reset rechecks ownership of the lifecycle boundary and leaves the running Worker’s state intact.

[Source](../../../internal/cli/worker_reset.go) · [TestWorkerResetRefusesAWorkerThatStartsWhileTheQuestionWaits](../../../internal/cli/worker_reset_test.go)

<!-- transition {"id":"worker-boundaries.reset","from":"worker.ready","to":"worker-boundaries.refused","actor":"operator","event":"configure","outcome":"running","expect":{"stateCleared":false},"source":["code:internal/cli/worker_reset.go","cli:worker reset"],"test":"internal/cli/worker_reset_test.go::TestWorkerResetRefusesAWorkerThatStartsWhileTheQuestionWaits","via":["test"],"logs":[],"noLog":"No enrollment is removed by a refused reset."} -->
