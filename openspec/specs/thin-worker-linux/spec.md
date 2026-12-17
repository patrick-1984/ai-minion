# Linux Thin Worker adapter Specification

## Purpose

The Linux adapter runs the portable Thin Worker as a native process with protected filesystem state, a socket transport and configured PTY-backed sessions.

## Requirements

### Requirement: Start with valid configuration and a private state directory

The Linux Thin Worker SHALL validate connection and terminal arguments, use protected persistent state, and import provided invitation credentials through a file. Accepted state SHALL survive a process restart.

#### Scenario: Configured Worker starts under its selected Hub and state directory

- **WHEN** the Linux command receives a valid Hub URL, stable state directory and shell session configuration
- **THEN** it starts the portable core with the requested session and connects after enrollment and approval.

[Source](../../../clients/linux/main.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-linux.startup","from":"thin-worker-linux.linux-configured","to":"thin.enrolled","actor":"operator","event":"start-linux-worker","outcome":"started","entry":true,"expect":{"configuredSession":"shell","pendingWorkerObserved":true},"source":["code:clients/linux/main.c"],"paths":["clients/core/mt_platform.h"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The startup probe checks the instructed state and finds the enrolled Worker through the Hub."} -->

#### Scenario: Invalid terminal dimensions refuse Linux startup before connection

- **WHEN** the command is started with columns below 20 or rows below 5
- **THEN** it exits with a usage error without creating a Worker.

[Source](../../../clients/linux/main.c) · [README.md](../../../clients/README.md)

<!-- transition {"id":"thin-worker-linux.invalid-startup","from":"thin-worker-linux.linux-configured","to":"thin-worker-linux.linux-configured","actor":"operator","event":"start-linux-worker","outcome":"invalid-arguments","stay":"The operator can provide valid dimensions in the next invocation.","requires":["started","invalid-arguments"],"expect":{"exitCode":2,"stateCreated":false},"source":["code:clients/linux/main.c"],"test":"clients/README.md","via":["manual"],"logs":[],"noLog":"Argument validation returns before starting the private store or connection."} -->

#### Scenario: Local invitation file is moved into protected state before consumption

- **WHEN** a first launch uses an invitation file and the private store can save it
- **THEN** the supplied file is removed after import, then the stored invitation is cleared by successful enrollment.

[Source](../../../clients/linux/main.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-linux.import-key","from":"thin.enrolled","to":"thin.enrolled","actor":"thin-worker","event":"consume-linux-invitation","outcome":"cleared","stay":"The enrollment can be reused without the original secret.","expect":{"suppliedFilePresent":false,"storedInvitePresent":false},"source":["code:clients/linux/main.c"],"paths":["clients/core/mt_worker.c"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The fixture checks the import and consume boundaries by inspecting both paths."} -->

#### Scenario: TLS-capable Linux Worker connects with the authenticated Hub protocol

- **WHEN** the TLS build connects to the configured HTTPS test Hub with its generated self-signed TLS certificate
- **THEN** it completes the authenticated Worker enrollment and serves operations under the pinned protocol identity.

[Source](../../../clients/linux/main.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-linux.tls-adapter","from":"thin.connected","to":"thin.connected","actor":"thin-worker","event":"use-linux-tls-adapter","outcome":"connected","stay":"Application trust remains bound to the Hub's authenticated Worker-protocol identity.","expect":{"tlsConnectionWorked":true,"normalInteropFlowSucceeded":true},"source":["code:clients/linux/main.c"],"paths":["clients/linux/Makefile","clients/core/mt_worker.c"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The interoperability fixture checks authenticated channel use, without requiring the test TLS certificate to be trusted by the host."} -->

#### Scenario: Replacement process uses the same persisted Linux enrollment

- **WHEN** the Linux process stops and is launched again against the same directory without a new invitation
- **THEN** the Hub sees the same Worker identifier and a working shell session.

[Source](../../../clients/linux/main.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-linux.restart","from":"thin.connected","to":"thin.connected","actor":"operator","event":"restart-linux-worker","outcome":"resumed","stay":"The next connection reuses durable local state.","expect":{"sameWorkerId":true,"sessionAvailable":true},"source":["code:clients/linux/main.c"],"paths":["clients/core/mt_worker.c"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The restart is a connect-mode reuse."} -->

### Requirement: Bridge authorized terminal operations through the Linux PTY

The adapter SHALL provide one PTY per configured session, read output into its screen, and bound writes to the native session. An ended session SHALL be retried after the adapter's respawn delay.

#### Scenario: Native shell output is reflected in the remote pane

- **WHEN** the Hub submits an authorized command into the configured Linux shell session
- **THEN** the PTY receives input and the snapshot of that session contains the expected output.

[Source](../../../clients/linux/main.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-linux.pty-output","from":"thin.connected","to":"thin.connected","actor":"hub","event":"interact-linux-pty","outcome":"delivered","stay":"The PTY and screen remain available for more input.","expect":{"snapshotContainsCommandResult":true},"source":["code:clients/linux/main.c"],"paths":["clients/core/mt_vt.c","clients/core/mt_worker.c"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Ended PTY process becomes eligible for respawn

- **WHEN** the configured shell process terminates during normal operation
- **THEN** the adapter clears the old descriptor and later starts a replacement process for the configured session.

[Source](../../../clients/linux/main.c) · [README.md](../../../clients/README.md)

<!-- transition {"id":"thin-worker-linux.pty-restart","from":"thin.connected","to":"thin.connected","actor":"thin-worker","event":"observe-child-exit","outcome":"respawned","stay":"The session persists under its configured name.","expect":{"oldPtyClosed":true,"newPtyStarted":true},"source":["code:clients/linux/main.c"],"test":"clients/README.md","via":["manual"],"logs":[],"noLog":"The local process respawn does not update the Hub's enrollment."} -->

#### Scenario: Revoked Linux Worker exits with its dedicated status

- **WHEN** the active process receives a valid authenticated revoke from the Hub
- **THEN** the restored local state has no enrollment, the old key is retired, and the process exits with status 3.

[Source](../../../clients/linux/main.c) · [main](../../../clients/tests/e2e.py)

<!-- transition {"id":"thin-worker-linux.exit-revoke","from":"thin.connected","to":"thin-worker-linux.linux-revoked","actor":"thin-worker","event":"apply-linux-revoke","outcome":"exited","end":true,"expect":{"exitCode":3,"enrollmentPresent":false,"oldKeyInUse":false},"source":["code:clients/linux/main.c"],"paths":["clients/core/mt_worker.c"],"test":"clients/tests/e2e.py::main","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->
