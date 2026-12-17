# Worker Session Hosts Specification

## Purpose

The Worker binds a session host and uses it to list, resolve and operate on terminal panes. It exposes platform-specific capabilities while maintaining common pane identity, output and input expectations.

## Requirements

### Requirement: Bind the host to the selected socket or platform implementation

A Unix tmux Worker SHALL consistently address the configured absolute socket. A managed tmux Worker SHALL use its configured executable and private configuration. A host error SHALL be distinguishable from a running host with no sessions.

#### Scenario: Use the same configured socket on every tmux command

- **WHEN** the Worker enumerates and addresses terminal sessions using its configured tmux adapter
- **THEN** each command uses the selected absolute socket

[Source](../../../internal/worker/term/tmux/host.go) · [TestEveryInvocationPassesSocket](../../../internal/worker/term/tmux/read_test.go)

<!-- transition {"id":"worker-session-host.tmux-socket","from":"worker.ready","to":"worker-session-host.tmux-bound","actor":"worker","event":"select-host","outcome":"tmux","requires":["tmux","managed-tmux","socket-refused","conpty","psmux","desktop"],"expect":{"configuredSocketAlwaysUsed":true},"source":["code:internal/worker/term/tmux/host.go"],"paths":["internal/worker/term/tmux/list.go"],"test":"internal/worker/term/tmux/read_test.go::TestEveryInvocationPassesSocket","via":["test"],"logs":[],"noLog":"Host selection does not run an operator action."} -->

#### Scenario: Use the managed tmux runtime and configuration

- **WHEN** the Worker uses a supervisor-managed tmux host
- **THEN** its invocations include the fixed configuration and avoid automatically starting a replacement server

[Source](../../../internal/worker/term/tmux/host.go) · [TestManagedHostPassesNoServerAndFixedConfig](../../../internal/worker/term/tmux/managed_test.go)

<!-- transition {"id":"worker-session-host.managed-tmux","from":"worker.ready","to":"worker-session-host.tmux-bound","actor":"worker","event":"select-host","outcome":"managed-tmux","expect":{"fixedConfig":true,"preventsImplicitServer":true},"source":["code:internal/worker/term/tmux/host.go","setting:tmux_binary","setting:tmux_config"],"paths":["internal/worker/term/tmux/managed.go"],"test":"internal/worker/term/tmux/managed_test.go::TestManagedHostPassesNoServerAndFixedConfig","via":["test"],"logs":[],"noLog":"Host binding selects the supervisor-owned server without starting a terminal action."} -->

#### Scenario: Reject a missing or relative tmux socket

- **WHEN** the caller tries to instantiate the tmux host with empty or relative socket configuration
- **THEN** construction fails before the adapter starts issuing tmux commands

[Source](../../../internal/worker/term/tmux/host.go) · [TestNewRejectsRelativeOrEmptySocket](../../../internal/worker/term/tmux/read_test.go)

<!-- transition {"id":"worker-session-host.socket-invalid","from":"worker.ready","to":"worker-session-host.host-unavailable","actor":"worker","event":"select-host","outcome":"socket-refused","end":true,"expect":{"adapterCreated":false},"source":["code:internal/worker/term/tmux/host.go"],"test":"internal/worker/term/tmux/read_test.go::TestNewRejectsRelativeOrEmptySocket","via":["test"],"logs":[],"noLog":"The configuration check fails before any host command."} -->

#### Scenario: Report a down managed server separately from an empty list

- **WHEN** the private managed tmux server is unavailable
- **THEN** the adapter returns a host-down failure

[Source](../../../internal/worker/term/tmux/list.go) · [TestManagedServerOutageIsNotAnEmptyList](../../../internal/worker/term/tmux/managed_test.go)

<!-- transition {"id":"worker-session-host.managed-outage","from":"worker-session-host.tmux-bound","to":"worker-session-host.tmux-bound","actor":"worker","event":"list-host","outcome":"down","stay":"Wait for the supervisor to recover and read again.","requires":["down","listed","bad-rows"],"expect":{"hostDown":true,"emptySuccess":false},"source":["code:internal/worker/term/tmux/list.go"],"paths":["internal/worker/term/tmux/managed.go"],"test":"internal/worker/term/tmux/managed_test.go::TestManagedServerOutageIsNotAnEmptyList","via":["test"],"logs":[],"noLog":"The adapter reports an unavailable read-only host."} -->

#### Scenario: Decode literal session names and task labels

- **WHEN** the configured tmux server returns a valid session listing with structured separators and free-form text
- **THEN** the adapter preserves literal names and task text separately from the dedicated identity probe

[Source](../../../internal/worker/term/tmux/list.go) · [TestListSessionsReadsProbeSeparatelyFromTask](../../../internal/worker/term/tmux/read_test.go)

<!-- transition {"id":"worker-session-host.tmux-list","from":"worker-session-host.tmux-bound","to":"worker-session-host.tmux-listed","actor":"worker","event":"list-host","outcome":"listed","expect":{"probeIndependentOfTask":true},"source":["code:internal/worker/term/tmux/list.go"],"paths":["internal/worker/term/host.go"],"test":"internal/worker/term/tmux/read_test.go::TestListSessionsReadsProbeSeparatelyFromTask","via":["test"],"logs":[],"noLog":"A read of the host does not change task or probe options."} -->

#### Scenario: Reject malformed listing records

- **WHEN** the terminal host returns rows outside the expected framing
- **THEN** the listing parser rejects the malformed response before decoding session records

[Source](../../../internal/worker/term/tmux/list.go) · [TestParseRejectsMalformedFraming](../../../internal/worker/term/tmux/read_test.go)

<!-- transition {"id":"worker-session-host.tmux-malformed","from":"worker-session-host.tmux-bound","to":"worker-session-host.tmux-bound","actor":"worker","event":"list-host","outcome":"bad-rows","stay":"Read another listing after confirming the host is healthy.","expect":{"malformedAccepted":false},"source":["code:internal/worker/term/tmux/list.go"],"test":"internal/worker/term/tmux/read_test.go::TestParseRejectsMalformedFraming","via":["test"],"logs":[],"noLog":"No reported state is accepted from malformed records."} -->

### Requirement: Resolve one pane and distinguish stable identifiers from display names

The host SHALL choose the active pane or the explicitly requested pane of the exact session. It SHALL preserve a proven terminal instance identity when supported. A recreated name with a different instance SHALL remain a different terminal.

#### Scenario: Resolve active and explicit panes on the exact session

- **WHEN** a client selects a known tmux session and optionally gives a window and pane
- **THEN** the default identifies the active pane, and an explicit pane identifies that exact target

[Source](../../../internal/worker/term/tmux/resolve.go) · [TestIntegrationResolveActiveVsExplicit](../../../internal/worker/term/tmux/resolve_test.go)

<!-- transition {"id":"worker-session-host.resolve-pane","from":"worker-session-host.tmux-listed","to":"worker.selected","actor":"worker","event":"select-pane","outcome":"resolved","requires":["resolved","missing"],"expect":{"activeDefault":true,"explicitTargetPreserved":true},"source":["code:internal/worker/term/tmux/resolve.go"],"paths":["internal/worker/term/host.go"],"test":"internal/worker/term/tmux/resolve_test.go::TestIntegrationResolveActiveVsExplicit","via":["test"],"logs":[],"noLog":"Pane resolution reads host state without writing input."} -->

#### Scenario: Reject an invalid or absent target

- **WHEN** a pane or session cannot be resolved on the selected server
- **THEN** the adapter rejects the request during target validation

[Source](../../../internal/worker/term/tmux/resolve.go) · [TestResolvePaneValidatesTarget](../../../internal/worker/term/tmux/resolve_test.go)

<!-- transition {"id":"worker-session-host.pane-missing","from":"worker-session-host.tmux-listed","to":"worker-session-host.tmux-listed","actor":"worker","event":"select-pane","outcome":"missing","stay":"Choose a target that appears in the current terminal list.","expect":{"invalidTargetAccepted":false},"source":["code:internal/worker/term/tmux/resolve.go"],"test":"internal/worker/term/tmux/resolve_test.go::TestResolvePaneValidatesTarget","via":["test"],"logs":[],"noLog":"No pane is selected for input when target validation fails."} -->

#### Scenario: Report the host-attested instance consistently

- **WHEN** the Linux tmux host can derive the session’s complete stable identity
- **THEN** the reported session carries one instance across its panes and keeps display naming separate

[Source](../../../internal/worker/term/tmux/list.go) · [TestListSessionsOneInstancePerSession](../../../internal/worker/term/tmux/instance_test.go)

<!-- transition {"id":"worker-session-host.tmux-instance","from":"worker-session-host.tmux-listed","to":"worker-session-host.tmux-listed","actor":"worker","event":"list-instance","outcome":"attested","stay":"Use its stable instance for the latest listed session.","expect":{"oneInstancePerSession":true},"source":["code:internal/worker/term/tmux/list.go","feature:session.instance.v1"],"paths":["internal/worker/term/tmux/instance.go"],"test":"internal/worker/term/tmux/instance_test.go::TestListSessionsOneInstancePerSession","via":["test"],"logs":[],"noLog":"The listing derives an identity without modifying the terminal."} -->

#### Scenario: Leave unavailable instance evidence empty until another listing proves it

- **WHEN** a tmux listing cannot obtain the complete identity fields for a session
- **THEN** the Worker returns that instance as unknown and can recover the value on the next complete listing

[Source](../../../internal/worker/term/tmux/list.go) · [TestInstanceGapHealsWithTheNextListing](../../../internal/worker/term/tmux/instance_test.go)

<!-- transition {"id":"worker-session-host.instance-gap","from":"worker-session-host.tmux-listed","to":"worker-session-host.tmux-listed","actor":"worker","event":"list-instance","outcome":"missing-evidence","stay":"Wait for a complete listing before relying on instance identity.","requires":["attested","missing-evidence"],"expect":{"firstInstanceEmpty":true,"laterInstancePresent":true},"source":["code:internal/worker/term/tmux/list.go"],"paths":["internal/worker/term/tmux/instance.go"],"test":"internal/worker/term/tmux/instance_test.go::TestInstanceGapHealsWithTheNextListing","via":["test"],"logs":[],"noLog":"The identity gap is reported without modifying host state."} -->

### Requirement: Respect platform-specific availability and advertised host features

Windows SHALL use the selected working psmux host in the intended user context, with ConPTY as the automatic fallback. ConPTY sessions SHALL be treated as Worker-process-owned. The managed Claude desktop host SHALL expose harness visits and state while refusing operations that need a real terminal.

#### Scenario: Use ConPTY when the host selection calls for a private Windows console

- **WHEN** automatic selection has no usable psmux in the current context or ConPTY is explicitly chosen
- **THEN** the Worker reports a private ConPTY host and an observable reason

[Source](../../../internal/worker/agent/host_windows.go) · [TestDecideWindowsHost](../../../internal/worker/agent/sessionhost_info_test.go)

<!-- transition {"id":"worker-session-host.conpty","from":"worker.ready","to":"worker-session-host.conpty-bound","actor":"worker","event":"select-host","outcome":"conpty","expect":{"host":"conpty","visible":false,"reasonPresent":true},"source":["code:internal/worker/agent/host_windows.go"],"paths":["internal/worker/agent/sessionhost_info.go"],"test":"internal/worker/agent/sessionhost_info_test.go::TestDecideWindowsHost","via":["test"],"logs":[],"noLog":"Host selection reports status without sending terminal input."} -->

#### Scenario: Capture ConPTY screen and scrollback within bounds

- **WHEN** the ConPTY process writes pseudoconsole output
- **THEN** the host offers a sanitized snapshot and a bounded capture of scrollback

[Source](../../../internal/worker/term/conpty/host.go) · [TestCaptureIncludesScrollback](../../../internal/worker/term/conpty/host_test.go)

<!-- transition {"id":"worker-session-host.conpty-output","from":"worker-session-host.conpty-bound","to":"worker.selected","actor":"worker","event":"read-host","outcome":"captured","expect":{"scrollbackIncluded":true},"source":["code:internal/worker/term/conpty/host.go"],"paths":["internal/worker/term/conpty/vt.go"],"test":"internal/worker/term/conpty/host_test.go::TestCaptureIncludesScrollback","via":["test"],"logs":[],"noLog":"Capturing terminal state does not perform input."} -->

#### Scenario: Start without the previous process-owned ConPTY sessions

- **WHEN** the Worker hosting ConPTY restarts
- **THEN** the replacement host has no sessions from the prior process

[Source](../../../internal/worker/term/conpty/host.go) · [TestWindowsRestartHasNoSessions](../../../internal/worker/term/conpty/host_windows_test.go)

<!-- transition {"id":"worker-session-host.conpty-restart","from":"worker-session-host.conpty-bound","to":"worker.ready","actor":"worker","event":"restart-host","outcome":"empty","expect":{"sessionsAfterRestart":0},"source":["code:internal/worker/term/conpty/host.go"],"paths":["internal/worker/term/conpty/host_windows.go"],"test":"internal/worker/term/conpty/host_windows_test.go::TestWindowsRestartHasNoSessions","via":["test"],"logs":[],"noLog":"The previous host is process-bound. The probe verifies listing after replacement."} -->

#### Scenario: Select a working psmux host in the current user namespace

- **WHEN** the Windows host uses a supported psmux in an eligible user context
- **THEN** the adapter selects the default psmux namespace of that user and supported version

[Source](../../../internal/worker/agent/host_windows.go) · [TestPsmuxDefaultNamespaceAndVersionFloor](../../../internal/worker/term/tmux/psmux_test.go)

<!-- transition {"id":"worker-session-host.psmux","from":"worker.ready","to":"worker-session-host.psmux-bound","actor":"worker","event":"select-host","outcome":"psmux","expect":{"defaultUserNamespace":true,"unsupportedVersionRefused":true},"source":["code:internal/worker/agent/host_windows.go","setting:psmux_offer"],"paths":["internal/worker/term/tmux/host.go"],"test":"internal/worker/term/tmux/psmux_test.go::TestPsmuxDefaultNamespaceAndVersionFloor","via":["test"],"logs":[],"noLog":"Host configuration does not by itself create or write a terminal."} -->

#### Scenario: Qualify pane IDs by their psmux session

- **WHEN** the same pane ID occurs in different psmux sessions
- **THEN** the adapter addresses the requested pane within its own session

[Source](../../../internal/worker/term/tmux/resolve.go) · [TestPsmuxAddressesPanesThroughTheirSession](../../../internal/worker/term/tmux/psmux_test.go)

<!-- transition {"id":"worker-session-host.psmux-target","from":"worker-session-host.psmux-bound","to":"worker.selected","actor":"worker","event":"select-pane","outcome":"qualified","expect":{"sessionQualifiedTarget":true},"source":["code:internal/worker/term/tmux/resolve.go"],"paths":["internal/worker/term/tmux/host.go"],"test":"internal/worker/term/tmux/psmux_test.go::TestPsmuxAddressesPanesThroughTheirSession","via":["test"],"logs":[],"noLog":"Pane resolution binds the later operation without sending input."} -->

#### Scenario: Reopen psmux sessions after Worker restart

- **WHEN** a new Worker host attaches to the same psmux namespace
- **THEN** the earlier psmux session remains listed in that namespace

[Source](../../../internal/worker/term/tmux/host.go) · [TestPsmuxSessionSurvivesANewHost](../../../internal/worker/term/tmux/psmux_windows_test.go)

<!-- transition {"id":"worker-session-host.psmux-restart","from":"worker-session-host.psmux-bound","to":"worker-session-host.psmux-bound","actor":"worker","event":"restart-host","outcome":"retained","stay":"Select the same external psmux session if still present.","expect":{"priorSessionListed":true},"source":["code:internal/worker/term/tmux/host.go"],"paths":["internal/worker/agent/host_windows.go"],"test":"internal/worker/term/tmux/psmux_windows_test.go::TestPsmuxSessionSurvivesANewHost","via":["test"],"logs":[],"noLog":"The new adapter observes a terminal kept alive by psmux."} -->

#### Scenario: Represent one desktop session per authenticated harness attachment

- **WHEN** a managed desktop harness attaches with a valid connection token
- **THEN** its synthetic host lists a session for the connection and the registered tool state

[Source](../../../internal/worker/term/claude/host.go) · [TestAttachListsOneSessionPerConnection](../../../internal/worker/term/claude/host_test.go)

<!-- transition {"id":"worker-session-host.desktop-attach","from":"worker.ready","to":"worker-session-host.desktop-bound","actor":"worker","event":"select-host","outcome":"desktop","expect":{"oneSessionPerConnection":true},"source":["code:internal/worker/term/claude/host.go"],"paths":["internal/worker/term/host.go"],"test":"internal/worker/term/claude/host_test.go::TestAttachListsOneSessionPerConnection","via":["test"],"logs":[],"noLog":"The attach probe registers the existing harness and does not send terminal input."} -->

#### Scenario: Expose harness state without a terminal screen

- **WHEN** the managed desktop host reports an active harness session
- **THEN** the Worker exposes its status card and leaves unsupported terminal operations unavailable

[Source](../../../internal/worker/term/claude/host.go) · [TestNoTerminalOperations](../../../internal/worker/term/claude/host_test.go)

<!-- transition {"id":"worker-session-host.desktop-status","from":"worker-session-host.desktop-bound","to":"worker-session-host.desktop-status","actor":"worker","event":"read-host","outcome":"status","end":true,"expect":{"terminalOpsAvailable":false},"source":["code:internal/worker/term/claude/host.go"],"paths":["internal/worker/term/host.go"],"test":"internal/worker/term/claude/host_test.go::TestNoTerminalOperations","via":["test"],"logs":[],"noLog":"Reading synthetic state does not invoke a terminal action."} -->

### Requirement: Bound screen content and keep verbatim input capability explicit

Adapters SHALL sanitize output and identify incomplete views. A host advertising verbatim text SHALL preserve LF and TAB, avoid implicit submission, and refuse prohibited control input before writing. Where a host cannot prove a capability, the Worker SHALL omit that feature.

#### Scenario: Normalize unsafe terminal output into a readable screen

- **WHEN** the terminal contains control sequences unsuitable for remote presentation
- **THEN** the screen model retains supported visible content and strips unsafe sequences

[Source](../../../internal/worker/term/sanitize.go) · [TestBuildScreenDropsHostileSequences](../../../internal/worker/term/sanitize_test.go)

<!-- transition {"id":"worker-session-host.screen-safe","from":"worker.selected","to":"worker.selected","actor":"worker","event":"build-screen","outcome":"sanitized","stay":"Read later screen frames with the same sanitization rules.","expect":{"unsafeSequencesInScreen":false},"source":["code:internal/worker/term/sanitize.go"],"paths":["internal/worker/term/screen_builder.go"],"test":"internal/worker/term/sanitize_test.go::TestBuildScreenDropsHostileSequences","via":["test"],"logs":[],"noLog":"Screen building is a read operation."} -->

#### Scenario: Expose an incomplete snapshot without fabricating a full capture

- **WHEN** the terminal screen exceeds the supported width or capture bounds
- **THEN** the adapter reports an incomplete snapshot and fails a capture that cannot faithfully contain the requested rows

[Source](../../../internal/worker/term/tmux/read.go) · [TestSnapshotOfAWidePaneIsReportedIncomplete](../../../internal/worker/term/tmux/complete_test.go)

<!-- transition {"id":"worker-session-host.screen-incomplete","from":"worker.selected","to":"worker.selected","actor":"worker","event":"build-screen","outcome":"incomplete","stay":"Choose a supported capture extent or use the marked incomplete view.","requires":["sanitized","incomplete"],"expect":{"complete":false},"source":["code:internal/worker/term/tmux/read.go"],"paths":["internal/worker/term/screen_builder.go"],"test":"internal/worker/term/tmux/complete_test.go::TestSnapshotOfAWidePaneIsReportedIncomplete","via":["test"],"logs":[],"noLog":"Read bounds prevent any terminal action from being attempted."} -->

#### Scenario: Paste exact allowed bytes with no implicit submission

- **WHEN** a tmux pane receives supported multiline paste text
- **THEN** LF and TAB arrive unchanged and the paste does not synthesize Enter

[Source](../../../internal/worker/term/tmux/anchor.go) · [TestPasteTextDeliversBytesVerbatim](../../../internal/worker/term/tmux/paste_text_tmux_test.go)

<!-- transition {"id":"worker-session-host.verbatim","from":"worker.selected","to":"worker.selected","actor":"worker","event":"adapter-paste","outcome":"verbatim","stay":"Explicit typed control operations remain separate.","requires":["verbatim","invalid-input"],"expect":{"bytesPreserved":true,"implicitEnter":false},"source":["code:internal/worker/term/tmux/anchor.go","feature:text.verbatim"],"paths":["internal/worker/term/tmux/write.go"],"test":"internal/worker/term/tmux/paste_text_tmux_test.go::TestPasteTextDeliversBytesVerbatim","via":["test"],"logs":[],"noLog":"The direct adapter probe checks bytes. The executor supplies operation audit."} -->

#### Scenario: Refuse prohibited controls before invoking the adapter

- **WHEN** a requested paste contains a disallowed control character
- **THEN** the adapter returns invalid argument before issuing a terminal paste

[Source](../../../internal/worker/term/tmux/write.go) · [TestPasteTextRefusesControlsWithoutRunningTmux](../../../internal/worker/term/tmux/paste_text_test.go)

<!-- transition {"id":"worker-session-host.invalid-text","from":"worker.selected","to":"worker.selected","actor":"worker","event":"adapter-paste","outcome":"invalid-input","stay":"Submit valid text or an explicit supported key action.","expect":{"tmuxCalls":0,"textSent":false},"source":["code:internal/worker/term/tmux/write.go"],"paths":["internal/worker/term/host.go"],"test":"internal/worker/term/tmux/paste_text_test.go::TestPasteTextRefusesControlsWithoutRunningTmux","via":["test"],"logs":[],"noLog":"Validation exits before calling tmux."} -->
