# Worker Agent Detection Specification

## Purpose

The Worker classifies a pane using foreground process evidence and a sanitized view of its visible terminal. It reports lifecycle information and dialogue options without using display-only evidence to authorize input.

## Requirements

### Requirement: Distinguish foreground input authority from display hints

The Worker SHALL use the bounded process tree and the terminal’s own foreground job to identify an agent receiving input. It SHALL preserve a distinct display-only hint on platforms where foreground cannot be proved. Missing or contradictory evidence SHALL produce a conservative classification.

#### Scenario: Identify a foreground agent beneath a shell wrapper

- **WHEN** a Claude CLI descendant owns foreground input on the pane’s terminal and the screen shows an idle prompt
- **THEN** the detector reports agent:claude and stable even when the host reports the wrapper as the command

[Source](../../../internal/worker/agentdetect/detect.go) · [TestIdleAgentUnderBashIsReady](../../../internal/worker/agentdetect/detect_test.go)

<!-- transition {"id":"worker-agent-detection.foreground-agent","from":"worker.selected","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"classify-process","outcome":"agent","requires":["agent","shell","display-only","unknown"],"expect":{"kind":"agent:claude","state":"stable"},"source":["code:internal/worker/agentdetect/detect.go"],"paths":["internal/worker/agentdetect/procsource.go"],"test":"internal/worker/agentdetect/detect_test.go::TestIdleAgentUnderBashIsReady","via":["test"],"logs":[],"noLog":"The classifier reads observations without sending keys or text."} -->

#### Scenario: Treat a suspended job as shell input

- **WHEN** the agent has stopped under job control and the shell owns the terminal
- **THEN** the pane is treated as shell and has no agent-only input authority

[Source](../../../internal/worker/agentdetect/detect.go) · [TestSuspendedAgentIsShellInTmux](../../../internal/worker/agentdetect/detect_unix_test.go)

<!-- transition {"id":"worker-agent-detection.stopped-agent","from":"worker.selected","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"classify-process","outcome":"shell","expect":{"inputKind":"shell"},"source":["code:internal/worker/agentdetect/detect.go"],"paths":["internal/worker/agentdetect/procsource.go"],"test":"internal/worker/agentdetect/detect_unix_test.go::TestSuspendedAgentIsShellInTmux","via":["test"],"logs":[],"noLog":"Process inspection does not submit terminal input."} -->

#### Scenario: Keep a nested terminal from granting agent input authority to its outer pane

- **WHEN** a descendant agent is foreground on a nested pseudoterminal while the pane input belongs to a different process
- **THEN** the Worker does not treat the outer pane as an agent input target

[Source](../../../internal/worker/agentdetect/detect.go) · [TestNestedPtyAgentInTmux](../../../internal/worker/agentdetect/detect_unix_test.go)

<!-- transition {"id":"worker-agent-detection.nested-pty","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"check-terminal","outcome":"other-tty","stay":"Use current foreground evidence from the pane itself.","expect":{"outerAgentInputAllowed":false},"source":["code:internal/worker/agentdetect/detect.go"],"paths":["internal/worker/agentdetect/procsource.go"],"test":"internal/worker/agentdetect/detect_unix_test.go::TestNestedPtyAgentInTmux","via":["test"],"logs":[],"noLog":"No remote terminal input is attempted by classification."} -->

#### Scenario: Keep a Windows command hint display-only

- **WHEN** the host reports an agent-like current command without proving foreground input
- **THEN** the agent may be shown in the UI while the strict input kind continues to be shell

[Source](../../../internal/worker/agentdetect/detect.go) · [TestCommandHintNeverAuthorizesInput](../../../internal/worker/agentdetect/procsource_win_test.go)

<!-- transition {"id":"worker-agent-detection.command-hint","from":"worker.selected","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"classify-process","outcome":"display-only","expect":{"displayHintAvailable":true,"agentInputAllowed":false},"source":["code:internal/worker/agentdetect/detect.go"],"paths":["internal/worker/agentdetect/procsource_win.go"],"test":"internal/worker/agentdetect/procsource_win_test.go::TestCommandHintNeverAuthorizesInput","via":["test"],"logs":[],"noLog":"A command hint changes only presentation."} -->

#### Scenario: Return unknown without usable process or screen evidence

- **WHEN** neither available command nor process evidence identifies the pane input
- **THEN** the classification reports unknown without assuming a ready agent

[Source](../../../internal/worker/agentdetect/detect.go) · [TestNoEvidenceIsUnknown](../../../internal/worker/agentdetect/detect_test.go)

<!-- transition {"id":"worker-agent-detection.unknown","from":"worker.selected","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"classify-process","outcome":"unknown","expect":{"kind":"unknown","state":"unknown"},"source":["code:internal/worker/agentdetect/detect.go"],"test":"internal/worker/agentdetect/detect_test.go::TestNoEvidenceIsUnknown","via":["test"],"logs":[],"noLog":"Unknown classification reports uncertainty without taking an action."} -->

### Requirement: Derive busy, idle and dialog from the current sanitized screen

The detector SHALL inspect evidence meaningful to the recognized harness and distinguish stable, busy, dialog and unknown. Parsed options SHALL preserve the key sequence for their actual interface. The digest for a reviewed dialog SHALL bind meaningful visible contents and option identity.

#### Scenario: Interpret current prompts across supported harness renderers

- **WHEN** the recognized harness has a known idle, busy or approval rendering in the visible frame
- **THEN** the detector classifies the frame according to that harness’s markers

[Source](../../../internal/worker/agentdetect/state.go) · [TestGoldenScreens](../../../internal/worker/agentdetect/detect_test.go)

<!-- transition {"id":"worker-agent-detection.screen-marker","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"classify-screen","outcome":"recognized","stay":"Classify later frames with their current markers.","requires":["recognized","stale-marker","unmarked","background"],"expect":{"fixtureClassificationsMatch":true},"source":["code:internal/worker/agentdetect/state.go"],"paths":["internal/worker/agentdetect/agents.go"],"test":"internal/worker/agentdetect/detect_test.go::TestGoldenScreens","via":["test"],"logs":[],"noLog":"Screen classification does not interact with the foreground process."} -->

#### Scenario: Ignore a stale busy marker outside the current prompt region

- **WHEN** the earlier transcript still contains a busy marker while the current prompt is idle
- **THEN** the Worker reports the current idle state

[Source](../../../internal/worker/agentdetect/state.go) · [TestStaleBusyMarkerIgnored](../../../internal/worker/agentdetect/detect_test.go)

<!-- transition {"id":"worker-agent-detection.stale-marker","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"classify-screen","outcome":"stale-marker","stay":"Continue to observe the latest frame.","expect":{"state":"stable"},"source":["code:internal/worker/agentdetect/state.go"],"test":"internal/worker/agentdetect/detect_test.go::TestStaleBusyMarkerIgnored","via":["test"],"logs":[],"noLog":"The classifier ignores historical output without sending anything."} -->

#### Scenario: Keep unknown state on an empty or unmarked screen

- **WHEN** the Worker recognizes the process but finds no reliable state marker in the visible frame
- **THEN** its kind is preserved and its readiness is unknown

[Source](../../../internal/worker/agentdetect/state.go) · [TestEmptyOrUnmarkedScreenIsUnknown](../../../internal/worker/agentdetect/detect_test.go)

<!-- transition {"id":"worker-agent-detection.unmarked-screen","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"classify-screen","outcome":"unmarked","stay":"A later marked frame can refine the state.","expect":{"state":"unknown","knownKindPreserved":true},"source":["code:internal/worker/agentdetect/state.go"],"test":"internal/worker/agentdetect/detect_test.go::TestEmptyOrUnmarkedScreenIsUnknown","via":["test"],"logs":[],"noLog":"Reporting unknown readiness does not modify the terminal."} -->

#### Scenario: Report background work without treating it as foreground turn lock

- **WHEN** Claude shows an idle input prompt and an evidenced background shell or subagent
- **THEN** the pane is reported busy with a background reason and the ordinary input line can still take text

[Source](../../../internal/worker/agentdetect/state.go) · [TestClaudeBackgroundWorkIsReported](../../../internal/worker/agent/report_state_test.go)

<!-- transition {"id":"worker-agent-detection.background-busy","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"classify-screen","outcome":"background","stay":"Use fresh foreground evidence for input restrictions.","expect":{"state":"busy","background":true,"inputLineAvailable":true},"source":["code:internal/worker/agentdetect/state.go"],"paths":["internal/worker/agentdetect/background.go","internal/worker/agent/report_state.go"],"test":"internal/worker/agent/report_state_test.go::TestClaudeBackgroundWorkIsReported","via":["test"],"logs":[],"noLog":"The observation reads metadata. The test separately checks subsequent input readiness."} -->

#### Scenario: Expose ordered choices with their real input sequences

- **WHEN** a recognized interactive frame contains readable approval choices
- **THEN** the classifier exposes the choices and their actual numbered, character or navigation keys

[Source](../../../internal/worker/agentdetect/state.go) · [TestDialogChoices](../../../internal/worker/agentdetect/detect_test.go)

<!-- transition {"id":"worker-agent-detection.dialog-options","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.observed-dialog","actor":"worker-observer","event":"read-dialog","outcome":"choices","requires":["choices","unreadable"],"expect":{"classifiedAsDialog":true,"keysForOptionsPresent":true},"source":["code:internal/worker/agentdetect/state.go"],"test":"internal/worker/agentdetect/detect_test.go::TestDialogChoices","via":["test"],"logs":[],"noLog":"Parsing options creates no terminal write."} -->

#### Scenario: Withhold choices when the arrow selection cannot be read safely

- **WHEN** an OpenCode dialog has a menu but no reliable selected option evidence
- **THEN** the detector reports dialog without making up an actionable choice list

[Source](../../../internal/worker/agentdetect/state.go) · [TestOpenCodeUnreadableSelectionOffersNoChoices](../../../internal/worker/agentdetect/detect_test.go)

<!-- transition {"id":"worker-agent-detection.dialog-unreadable","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.observed-dialog","actor":"worker-observer","event":"read-dialog","outcome":"unreadable","expect":{"state":"dialog","choiceCount":0},"source":["code:internal/worker/agentdetect/state.go"],"test":"internal/worker/agentdetect/detect_test.go::TestOpenCodeUnreadableSelectionOffersNoChoices","via":["test"],"logs":[],"noLog":"Missing choice evidence is reported without sending navigation keys."} -->

#### Scenario: Change the digest when meaningful review content changes

- **WHEN** the visible command, labels, choices or surrounding text of a reviewed dialog changes
- **THEN** the new digest differs and the prior decision cannot authorize that changed dialog

[Source](../../../internal/worker/agentdetect/digest.go) · [TestDialogDigestChangesWithTheMeaning](../../../internal/worker/agentdetect/digest_test.go)

<!-- transition {"id":"worker-agent-detection.digest-change","from":"worker-agent-detection.observed-dialog","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"bind-dialog","outcome":"changed","requires":["changed","selection-only"],"expect":{"digestChanged":true},"source":["code:internal/worker/agentdetect/digest.go"],"paths":["internal/worker/agentdetect/state.go"],"test":"internal/worker/agentdetect/digest_test.go::TestDialogDigestChangesWithTheMeaning","via":["test"],"logs":[],"noLog":"Computing a digest only reads the sanitized dialog."} -->

#### Scenario: Keep the digest stable for selection decoration alone

- **WHEN** the selection marker moves between identifiable options and meaningful content stays the same
- **THEN** the digest remains the same while it still covers meaningful changes elsewhere on the screen

[Source](../../../internal/worker/agentdetect/digest.go) · [TestDialogDigestIgnoresOnlyTheSelectionMarkerOfAnOption](../../../internal/worker/agentdetect/digest_test.go)

<!-- transition {"id":"worker-agent-detection.digest-selection","from":"worker-agent-detection.observed-dialog","to":"worker-agent-detection.observed-dialog","actor":"worker-observer","event":"bind-dialog","outcome":"selection-only","stay":"Review the same dialog or wait for fresh evidence.","expect":{"digestChanged":false},"source":["code:internal/worker/agentdetect/digest.go"],"test":"internal/worker/agentdetect/digest_test.go::TestDialogDigestIgnoresOnlyTheSelectionMarkerOfAnOption","via":["test"],"logs":[],"noLog":"Selection decoration is observed without sending any keys."} -->

### Requirement: Report native lifecycle facts only when bound to the current pane

Native reports SHALL match their harness, session, pane and current process evidence before enriching the Worker inventory. They SHALL preserve screen dialog identity used for answers. With insufficient native evidence, the Worker SHALL retain applicable screen evidence or report unknown.

#### Scenario: Prefer a matching native observation with current process evidence

- **WHEN** native hook activity from the same foreground process and session supplies a current state
- **THEN** the Worker reports the native state source and time and preserves strict input classification

[Source](../../../internal/worker/agent/report_state.go) · [TestClaudeBackgroundWorkIsReported](../../../internal/worker/agent/report_state_test.go)

<!-- transition {"id":"worker-agent-detection.native-bound","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"merge-lifecycle","outcome":"native","stay":"Continue checking current process identity and observation freshness.","requires":["native","fallback","dialog-protected"],"expect":{"nativeSourceUsed":true,"boundProcessRequired":true},"source":["code:internal/worker/agent/report_state.go","migration:worker/0013_harness_events"],"paths":["internal/worker/agentdetect/detect.go"],"test":"internal/worker/agent/report_state_test.go::TestClaudeBackgroundWorkIsReported","via":["test"],"logs":[],"noLog":"Lifecycle reporting enriches the pane read model without changing permissions."} -->

#### Scenario: Use screen evidence when the reported process is different

- **WHEN** a native report cannot be bound to the current foreground harness PID
- **THEN** the report does not override the matching current screen classification

[Source](../../../internal/worker/agent/report_state.go) · [TestClaudeBackgroundWorkIsReported](../../../internal/worker/agent/report_state_test.go)

<!-- transition {"id":"worker-agent-detection.native-foreign","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"merge-lifecycle","outcome":"fallback","stay":"Use current matching reports when they arrive.","expect":{"foreignNativeStateApplied":false},"source":["code:internal/worker/agent/report_state.go"],"paths":["internal/worker/agentdetect/detect.go"],"test":"internal/worker/agent/report_state_test.go::TestClaudeBackgroundWorkIsReported","via":["test"],"logs":[],"noLog":"The rejected metadata is consumed only as a read-model input."} -->

#### Scenario: Keep the screen’s reviewed dialogue binding

- **WHEN** a current native lifecycle report conflicts with an open screen dialog
- **THEN** the observed dialog and its digest remain the screen values

[Source](../../../internal/worker/agent/report_state.go) · [TestReportedDialogKeepsScreenBinding](../../../internal/worker/agent/report_state_test.go)

<!-- transition {"id":"worker-agent-detection.native-dialog","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.observed-dialog","actor":"worker-observer","event":"merge-lifecycle","outcome":"dialog-protected","expect":{"state":"dialog","screenDigestPreserved":true},"source":["code:internal/worker/agent/report_state.go"],"paths":["internal/worker/agentdetect/digest.go"],"test":"internal/worker/agent/report_state_test.go::TestReportedDialogKeepsScreenBinding","via":["test"],"logs":[],"noLog":"Reporting dialog state does not grant or invoke the answer operation."} -->

#### Scenario: Publish a state event when native detail changes without a new screen

- **WHEN** a visible pane’s state reason, source or native event time changes while its high-level state stays unchanged
- **THEN** the Worker emits state_changed with the updated observation fields

[Source](../../../internal/worker/agent/report_state.go) · [TestNativeStateReasonOnlyChangePublishes](../../../internal/worker/agent/report_state_test.go)

<!-- transition {"id":"worker-agent-detection.report-only-change","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"publish-lifecycle","outcome":"state-changed","stay":"Subscribers can refresh based on the observed facts.","expect":{"event":"state_changed","stateSourceIncluded":true,"lastEventIncluded":true},"source":["code:internal/worker/agent/report_state.go"],"paths":["internal/worker/agent/events.go"],"test":"internal/worker/agent/report_state_test.go::TestNativeStateReasonOnlyChangePublishes","via":["test"],"logs":[],"noLog":"The emitted lifecycle event is read-model metadata, independent of local action audit."} -->

#### Scenario: Apply the configured terminal state polling interval

- **WHEN** a Worker starts state publishing with a configured interval
- **THEN** the Worker resolves the polling interval or rejects an invalid value

[Source](../../../internal/worker/agent/events.go) · [TestPollIntervalSetting](../../../internal/worker/agent/events_test.go)

<!-- transition {"id":"worker-agent-detection.poll-setting","from":"worker.ready","to":"worker.ready","actor":"worker-observer","event":"configure-state-poll","outcome":"bounded","stay":"Use the valid interval while the publisher runs.","expect":{"pollSettingValidated":true},"source":["code:internal/worker/agent/events.go","setting:session_poll_interval"],"test":"internal/worker/agent/events_test.go::TestPollIntervalSetting","via":["test"],"logs":[],"noLog":"The interval controls how often a read-only observation is made."} -->

### Requirement: Bind a supported packaged Codex runtime to its pane

A Linux Worker SHALL identify the native runtime of a supported Codex npm launcher only when process ancestry, package path, forwarded arguments and pane foreground evidence agree. It SHALL withhold a verified foreground binding when a launcher alone, a different terminal or competing runtime leaves the pane identity uncertain.

#### Scenario: Select the exact native child beneath a supported npm launcher

- **WHEN** the direct native child of a supported Codex npm launcher uses the matching package path and arguments and runs in the pane's foreground group
- **THEN** foreground verification and usage attribution identify the native child

[Source](../../../internal/worker/agentdetect/detect.go) · [TestLinuxCodexNPMForegroundNativeChild](../../../internal/worker/agentdetect/detect_test.go)

<!-- transition {"id":"worker-agent-detection.codex-native-foreground","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"resolve-codex-foreground","outcome":"native-child","expect":{"nativeChildSelected":true,"usageAndForegroundAgree":true},"source":["code:internal/worker/agentdetect/detect.go","op:worker_usage"],"paths":["internal/worker/agentdetect/procsource.go","internal/worker/agent/usage_profiles_linux.go"],"test":"internal/worker/agentdetect/detect_test.go::TestLinuxCodexNPMForegroundNativeChild","via":["test"],"logs":[],"requires":["native-child","ambiguous"],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->

#### Scenario: Withhold a binding for competing or mismatched processes

- **WHEN** the launcher has no verified native child or the candidate path, arguments, parent, foreground terminal or competing process evidence conflicts
- **THEN** foreground verification withholds a monitor binding

[Source](../../../internal/worker/agentdetect/detect.go) · [TestLinuxCodexNPMForegroundNativeChild](../../../internal/worker/agentdetect/detect_test.go)

<!-- transition {"id":"worker-agent-detection.codex-native-foreground-ambiguous","from":"worker-agent-detection.classified-pane","to":"worker-agent-detection.classified-pane","actor":"worker-observer","event":"resolve-codex-foreground","outcome":"ambiguous","expect":{"launcherAloneBound":false,"anotherTerminalBound":false,"competingRuntimeBound":false},"source":["code:internal/worker/agentdetect/detect.go","op:worker_usage"],"paths":["internal/worker/agentdetect/procsource.go","internal/worker/agent/usage_monitor.go"],"test":"internal/worker/agentdetect/detect_test.go::TestLinuxCodexNPMForegroundNativeChild","via":["test"],"logs":[],"noLog":"The fixture observes the operation result and affected local state directly.","stay":"The current context remains available for a later verified request."} -->
