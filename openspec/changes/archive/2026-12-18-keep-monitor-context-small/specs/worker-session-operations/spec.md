## ADDED Requirements

### Requirement: Clear only a verified idle managed conversation

A Linux Worker SHALL accept a scheduled clear only from the owner's authenticated scheduler link and type only the fixed Claude Code `/clear`. It MUST first prove the nominated pane, process and login, input permission, 10 idle minutes and no pending work in one lifecycle snapshot, no attached client and an empty editor, again after its receipt. It MUST confirm a start reported as the clear in the same process or report a closed reason.

#### Scenario: Clear an idle conversation once

- **WHEN** a due clear reaches the managed Claude session, which has been idle for the minimum time with an empty editor
- **THEN** the Worker types `/clear` once in the same tmux command queue as the final check of the editor and the session name, confirms the conversation start that the harness reports as its clear in the same process, keeps a local record and answers a repeated attempt from that record

[Source](../../../../../../internal/worker/agent/usage_context_clear_linux.go) · [TestUsageContextClearClaudeTmux](../../../../../../internal/worker/agent/usage_context_clear_linux_test.go)

<!-- transition {"id":"worker-session-operations.context-clear","from":"context.claimed","to":"context.claimed","actor":"worker","event":"clear-context","outcome":"cleared","expect":{"clearCommands":1,"newConversationConfirmed":true,"repeatTyped":false},"source":["code:internal/worker/agent/usage_context_clear_linux.go","scheduler:usage_context_clear","feature:usage.context_clear.v1"],"test":"internal/worker/agent/usage_context_clear_linux_test.go::TestUsageContextClearClaudeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/term/tmux/monitor_linux.go","internal/worker/store/harness_state.go","internal/worker/store/usage_maintenance.go","internal/worker/agent/testdata/usage-maintenance/main.go"],"requires":["cleared","refused","uncertain"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"The Hub records the outcome of the attempt."} -->

#### Scenario: Refuse a busy, private or different session without typing

- **WHEN** the editor has a draft, a turn is running or begins while the receipt is written, a wakeup is pending, a client is attached, the session is unshared, preview-only or renamed to an unshared name before the keys, the profile is signed out or reports another login, or the request names another session or binding
- **THEN** the Worker types nothing and answers busy, not shared, signed out or changed. A share change or hook event that arrives during the final checks waits for the store's write lock and lands after the keys

[Source](../../../../../../internal/worker/agent/usage_context_clear_linux.go) · [TestUsageContextClearClaudeTmux](../../../../../../internal/worker/agent/usage_context_clear_linux_test.go)

<!-- transition {"id":"worker-session-operations.context-refuse","from":"context.claimed","to":"context.claimed","actor":"worker","event":"clear-context","outcome":"refused","expect":{"clearCommands":0,"draftPreserved":true,"privateSessionTyped":false},"source":["code:internal/worker/agent/usage_context_clear_linux.go","scheduler:usage_context_clear"],"test":"internal/worker/agent/usage_context_clear_linux_test.go::TestUsageContextClearClaudeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/agent/usage_monitor.go","internal/worker/agent/usage_monitor_linux.go","internal/worker/agent/exec_write.go"],"requires":["cleared","refused","uncertain"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"A later due attempt checks the session again."} -->

#### Scenario: Leave a new or recently active conversation alone

- **WHEN** the conversation has had no turn since it started, or its last lifecycle event is younger than the idle minimum
- **THEN** the Worker answers fresh or recent without typing

[Source](../../../../../../internal/worker/agent/usage_context_clear_linux.go) · [TestUsageContextClearClaudeTmux](../../../../../../internal/worker/agent/usage_context_clear_linux_test.go)

<!-- transition {"id":"worker-session-operations.context-skip","from":"context.claimed","to":"context.claimed","actor":"worker","event":"inspect-context","outcome":"skipped","expect":{"clearCommands":0,"idleMinimumSeconds":600},"source":["code:internal/worker/agent/usage_context_clear_linux.go","scheduler:usage_context_clear"],"test":"internal/worker/agent/usage_context_clear_linux_test.go::TestUsageContextClearClaudeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/store/harness_state.go"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"A later due attempt checks the session again."} -->

#### Scenario: Report an unconfirmed clear as uncertain

- **WHEN** the command was typed but no conversation start that the harness reports as its clear follows in the same process generation in time, for example only a launch or resume
- **THEN** the Worker answers uncertain and a repeated attempt types nothing

[Source](../../../../../../internal/worker/agent/usage_context_clear_linux.go) · [TestUsageContextClearClaudeTmux](../../../../../../internal/worker/agent/usage_context_clear_linux_test.go)

<!-- transition {"id":"worker-session-operations.context-unconfirmed","from":"context.claimed","to":"context.claimed","actor":"worker","event":"clear-context","outcome":"uncertain","expect":{"status":"uncertain","clearCommands":1,"otherProcessAccepted":false},"source":["code:internal/worker/agent/usage_context_clear_linux.go","scheduler:usage_context_clear"],"test":"internal/worker/agent/usage_context_clear_linux_test.go::TestUsageContextClearClaudeTmux","via":["test","worker"],"logs":[],"paths":["internal/worker/store/usage_maintenance.go"],"requires":["cleared","refused","uncertain"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"Only the owner's review on the Hub releases the hold."} -->

#### Scenario: Refuse an indirect caller

- **WHEN** the request arrives without the current enrollment's scheduler link, from another user, an acting administrator, an API key, a source Worker, a pending Worker, with a caller proof or through the local API
- **THEN** the Worker refuses it before the handler runs

[Source](../../../../../../internal/worker/agent/opserver.go) · [TestUsageContextClearWireRefusesIndirectCallers](../../../../../../internal/worker/agent/usage_context_clear_linux_test.go)

<!-- transition {"id":"worker-session-operations.context-indirect","from":"context.claimed","to":"context.claimed","actor":"worker","event":"admit-context-clear","outcome":"forbidden","expect":{"handlerReached":false},"source":["code:internal/worker/agent/opserver.go","scheduler:usage_context_clear"],"test":"internal/worker/agent/usage_context_clear_linux_test.go::TestUsageContextClearWireRefusesIndirectCallers","via":["test"],"logs":[],"paths":["internal/worker/agent/mod_localapi.go","internal/worker/agent/usage_context_clear_linux.go"],"noLog":"The refusal is the error frame observed by the test.","stay":"Only the Hub scheduler on the authenticated link can retry."} -->

#### Scenario: Report Codex as unsupported

- **WHEN** a scheduled clear names a Codex selection
- **THEN** the Worker answers unsupported without inspecting or typing into the session

[Source](../../../../../../internal/worker/agent/usage_context_clear_linux.go) · [TestUsageContextClearRefusesCodex](../../../../../../internal/worker/agent/usage_context_clear_linux_test.go)

<!-- transition {"id":"worker-session-operations.context-codex","from":"context.claimed","to":"context.claimed","actor":"worker","event":"inspect-context-harness","outcome":"unsupported","expect":{"status":"unsupported","clearCommands":0},"source":["code:internal/worker/agent/usage_context_clear_linux.go","scheduler:usage_context_clear"],"test":"internal/worker/agent/usage_context_clear_linux_test.go::TestUsageContextClearRefusesCodex","via":["test"],"logs":[],"paths":["internal/worker/agent/usage_context_clear_other.go"],"noLog":"The named test observes the durable selection, the Worker request or the terminal input independently. No session content is logged.","stay":"The Hub does not schedule a Codex selection."} -->
