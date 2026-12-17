# Worker Pipe Delivery and Reply Tracking Specification

## Purpose

The Worker routes pipe calls locally in Solo or through the authenticated Hub. Terminal message delivery is a guarded write, while a later replayable reply requires independent, bounded terminal evidence.

## Requirements

### Requirement: Route the pipe by entry point and current enrollment

For a local call, the Worker SHALL use the Solo broker only when it has no enrollment. With an enrollment, it SHALL forward to the Hub on the current authenticated link and retain the result from that broker. A disconnected or unreadable enrollment SHALL fail without Solo fallback. A Hub-origin pipe write SHALL do local terminal delivery without re-entering either broker.

#### Scenario: Store and deliver through the Solo broker

- **WHEN** an authorized local process calls pipe_send on a Worker without Hub enrollment
- **THEN** the Worker stores one message, performs guarded delivery to the local pane and exposes the entry through its local pipe read

[Source](../../../internal/worker/agent/pipe_solo.go) · [TestSoloPipeSendStoresDeliversAndReadsBack](../../../internal/worker/agent/exec_pipe_test.go)

<!-- transition {"id":"worker-pipe-delivery.solo-route","from":"worker.ready","to":"worker-pipe-delivery.solo-routed","actor":"client","event":"pipe-send","outcome":"solo","requires":["solo","forwarded","offline","enrollment-failed"],"expect":{"messageStored":true,"localDelivery":true,"readbackVisible":true},"source":["code:internal/worker/agent/pipe_solo.go","op:pipe_send","op:pipe_read","migration:worker/0004_pipe"],"paths":["internal/worker/agent/exec_pipe.go"],"test":"internal/worker/agent/exec_pipe_test.go::TestSoloPipeSendStoresDeliversAndReadsBack","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Forward a local pipe send to the Hub when enrolled

- **WHEN** an authorized local process calls pipe_send on an enrolled Worker with a current link
- **THEN** the Worker forwards it to the Hub and avoids queuing it in the Solo broker or directly writing a local pane

[Source](../../../internal/worker/agent/pipe_solo.go) · [TestHubModeLocalPipeSendIsForwardedAndNeverUsesTheLocalBrokerOrPane](../../../internal/worker/agent/exec_pipe_test.go)

<!-- transition {"id":"worker-pipe-delivery.hub-route","from":"worker.ready","to":"worker-pipe-delivery.hub-routed","actor":"client","event":"pipe-send","outcome":"forwarded","expect":{"hubCallForwarded":true,"soloWrites":0,"localPastes":0},"source":["code:internal/worker/agent/pipe_solo.go","op:pipe_send"],"paths":["internal/worker/agent/call.go"],"test":"internal/worker/agent/exec_pipe_test.go::TestHubModeLocalPipeSendIsForwardedAndNeverUsesTheLocalBrokerOrPane","via":["test"],"logs":[],"noLog":"The local entry only forwards this write. Broker and delivery audits have their own owners."} -->

#### Scenario: Return offline with no local fallback

- **WHEN** the Worker is enrolled but has no Hub connection to forward the local pipe operation
- **THEN** the operation returns worker_offline, with nothing queued or run in Solo

[Source](../../../internal/worker/agent/pipe_solo.go) · [TestHubModeWithoutAConnectionFailsAtOnceAndFallsBackToNothing](../../../internal/worker/agent/exec_pipe_test.go)

<!-- transition {"id":"worker-pipe-delivery.hub-offline","from":"worker.ready","to":"worker.ready","actor":"client","event":"pipe-send","outcome":"offline","stay":"Retry after the authenticated Worker link returns.","expect":{"code":"worker_offline","soloWrites":0},"source":["code:internal/worker/agent/pipe_solo.go"],"test":"internal/worker/agent/exec_pipe_test.go::TestHubModeWithoutAConnectionFailsAtOnceAndFallsBackToNothing","via":["test"],"logs":[],"noLog":"The unconnected route exits before admitting the send."} -->

#### Scenario: Refuse when enrollment lookup fails

- **WHEN** the local pipe cannot read the Worker’s enrollment state
- **THEN** the operation fails without writing to the local broker or pane

[Source](../../../internal/worker/agent/pipe_solo.go) · [TestEnrollmentReadFailureNeverFallsBackToSolo](../../../internal/worker/agent/exec_pipe_test.go)

<!-- transition {"id":"worker-pipe-delivery.unknown-enrollment","from":"worker.ready","to":"worker.ready","actor":"client","event":"pipe-send","outcome":"enrollment-failed","stay":"Resolve local enrollment state before another request.","expect":{"soloWrites":0,"localPastes":0},"source":["code:internal/worker/agent/pipe_solo.go"],"test":"internal/worker/agent/exec_pipe_test.go::TestEnrollmentReadFailureNeverFallsBackToSolo","via":["test"],"logs":[],"noLog":"No broker is selected when enrollment lookup fails."} -->

#### Scenario: Keep a lost forwarded write result unknown

- **WHEN** the Worker loses its authenticated Hub link after forwarding a local pipe send
- **THEN** the caller sees unknown and the Worker does not retransmit the write

[Source](../../../internal/worker/agent/pipe_solo.go) · [TestHubModeLostWriteIsUnknownAndNotRepeated](../../../internal/worker/agent/exec_pipe_test.go)

<!-- transition {"id":"worker-pipe-delivery.hub-uncertain","from":"worker-pipe-delivery.hub-routed","to":"worker.ready","actor":"worker","event":"await-pipe-result","outcome":"unknown","expect":{"outcome":"unknown","forwardAttempts":1},"source":["code:internal/worker/agent/pipe_solo.go"],"paths":["internal/worker/agent/call.go"],"test":"internal/worker/agent/exec_pipe_test.go::TestHubModeLostWriteIsUnknownAndNotRepeated","via":["test"],"logs":[],"noLog":"This Worker receives the inconclusive outcome. The Hub owns the broker’s audit."} -->

#### Scenario: Accept the Hub delivery as a terminal write only

- **WHEN** an authenticated Hub-origin pipe write carries the broker message identity
- **THEN** the Worker operates on its target pane and does not enqueue a new broker message or call the Hub again

[Source](../../../internal/worker/agent/exec_pipe.go) · [TestHubOriginWriteDoesLocalDeliveryOnlyAndNeverTouchesBrokerStoreOrCallClient](../../../internal/worker/agent/exec_pipe_test.go)

<!-- transition {"id":"worker-pipe-delivery.hub-local","from":"worker.connected","to":"worker-pipe-delivery.pane-delivery","actor":"hub","event":"deliver-pipe","outcome":"local-only","expect":{"paneWrite":true,"brokerCalls":0,"outboundCalls":0},"source":["code:internal/worker/agent/exec_pipe.go","op:pipe_send"],"paths":["internal/worker/agent/pipe_solo.go"],"test":"internal/worker/agent/exec_pipe_test.go::TestHubOriginWriteDoesLocalDeliveryOnlyAndNeverTouchesBrokerStoreOrCallClient","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Reject a Hub delivery without its broker message identity

- **WHEN** the Hub-origin write omits the message ID it must have from the broker
- **THEN** the Worker rejects it before any session or broker effect

[Source](../../../internal/worker/agent/exec_pipe.go) · [TestPipeSendFromAHubWithoutAMessageIDFailsBeforeAnyEffect](../../../internal/worker/agent/exec_pipe_test.go)

<!-- transition {"id":"worker-pipe-delivery.hub-missing-id","from":"worker.connected","to":"worker.connected","actor":"hub","event":"deliver-pipe","outcome":"message-id-required","stay":"Use the brokered operation with its allocated message identity.","requires":["local-only","message-id-required"],"expect":{"paneWrites":0,"brokerWrites":0},"source":["code:internal/worker/agent/exec_pipe.go"],"test":"internal/worker/agent/exec_pipe_test.go::TestPipeSendFromAHubWithoutAMessageIDFailsBeforeAnyEffect","via":["test"],"logs":[],"noLog":"Argument validation fails before reserving or executing a pipe send."} -->

### Requirement: Maintain delivery and budget consistency in Solo

The Worker SHALL apply per-peer budgets and keep a durable message only when its effect is possible or successful. A definite refusal SHALL retract the staged message where safe. Duplicate request IDs SHALL answer without a second send or charge.

#### Scenario: Retract a definitively refused send and retain budget

- **WHEN** the Solo broker stages a message and its terminal guards refuse before input
- **THEN** no message remains and no budget is consumed by that refused send

[Source](../../../internal/worker/agent/pipe_solo.go) · [TestSoloPipeSendRefusedByTheGuardsStoresNothingAndKeepsTheBudget](../../../internal/worker/agent/exec_pipe_test.go)

<!-- transition {"id":"worker-pipe-delivery.solo-refusal","from":"worker-pipe-delivery.solo-routed","to":"worker.ready","actor":"worker","event":"finish-solo-send","outcome":"refused","requires":["refused","unknown","readback","replayed"],"expect":{"messagesStored":0,"budgetConsumed":0},"source":["code:internal/worker/agent/pipe_solo.go"],"paths":["internal/worker/agent/exec_pipe.go"],"test":"internal/worker/agent/exec_pipe_test.go::TestSoloPipeSendRefusedByTheGuardsStoresNothingAndKeepsTheBudget","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Keep the message when delivery is uncertain

- **WHEN** Solo terminal delivery becomes unknown after staging the message
- **THEN** the durable message remains available for reconciliation

[Source](../../../internal/worker/agent/pipe_solo.go) · [TestSoloPipeSendKeepsAMessageWhoseOutcomeIsUnknown](../../../internal/worker/agent/exec_pipe_test.go)

<!-- transition {"id":"worker-pipe-delivery.solo-unknown","from":"worker-pipe-delivery.solo-routed","to":"worker.ready","actor":"worker","event":"finish-solo-send","outcome":"unknown","expect":{"outcome":"unknown","messageStored":true},"source":["code:internal/worker/agent/pipe_solo.go"],"paths":["internal/worker/agent/exec_pipe.go"],"test":"internal/worker/agent/exec_pipe_test.go::TestSoloPipeSendKeepsAMessageWhoseOutcomeIsUnknown","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Deduplicate the send and budget charge

- **WHEN** the local caller repeats the exact pipe request ID and payload
- **THEN** the stored send is used again without another message delivery or budget charge

[Source](../../../internal/worker/agent/pipe_solo.go) · [TestSoloPipeSendRequestIDIsOneSendAndOneCharge](../../../internal/worker/agent/exec_pipe_test.go)

<!-- transition {"id":"worker-pipe-delivery.solo-replay","from":"worker-pipe-delivery.solo-routed","to":"worker.ready","actor":"worker","event":"finish-solo-send","outcome":"replayed","expect":{"terminalWrites":1,"charges":1},"source":["code:internal/worker/agent/pipe_solo.go","setting:pipe_budget_per_day"],"paths":["internal/worker/agent/exec_write.go"],"test":"internal/worker/agent/exec_pipe_test.go::TestSoloPipeSendRequestIDIsOneSendAndOneCharge","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Return the next reply over the local pipe wait

- **WHEN** a delivered Solo message gets a supported reply and the local caller waits
- **THEN** the Worker returns the reply correlated to the target session

[Source](../../../internal/worker/agent/pipe_solo.go) · [TestTmuxSoloPipeSendThenPipeWaitOverTheLocalSocket](../../../internal/worker/agent/exec_pipe_tmux_unix_test.go)

<!-- transition {"id":"worker-pipe-delivery.solo-reply","from":"worker-pipe-delivery.solo-routed","to":"worker-pipe-delivery.turn-available","actor":"worker","event":"finish-solo-send","outcome":"readback","expect":{"replyReturned":true},"source":["code:internal/worker/agent/pipe_solo.go","op:pipe_wait"],"paths":["internal/worker/agent/pipe_follow.go"],"test":"internal/worker/agent/exec_pipe_tmux_unix_test.go::TestTmuxSoloPipeSendThenPipeWaitOverTheLocalSocket","via":["test"],"logs":[],"noLog":"The selected probe observes a turn returned by a read operation."} -->

### Requirement: Require causal terminal evidence before publishing a reply

The Worker SHALL report terminal message delivery independently of turn extraction. Reliable extraction SHALL use the atomic guarded delivery mark and the supported tmux history counters. Incomplete, ambiguous or invalidated evidence SHALL stop capture or wait for fresh evidence. Captured turns SHALL observe current sharing and use the persisted outbox for Hub delivery.

#### Scenario: Track an anchored delivery with verbatim bytes

- **WHEN** a supported tmux host records the guarded pipe paste and its mark
- **THEN** the delivered bytes match the message and the mark provides evidence for a distinct reply follower

[Source](../../../internal/worker/agent/exec_pipe.go) · [TestPasteMarkedDeliversBytesVerbatim](../../../internal/worker/term/tmux/anchor_tmux_test.go)

<!-- transition {"id":"worker-pipe-delivery.begin-follow","from":"worker-pipe-delivery.pane-delivery","to":"worker-pipe-delivery.awaiting-turn","actor":"worker","event":"observe-delivery","outcome":"tracked","requires":["tracked","no-evidence"],"expect":{"textPreserved":true,"markObserved":true},"source":["code:internal/worker/agent/exec_pipe.go","feature:pipe.causal","frame:turns.open"],"paths":["internal/worker/term/tmux/anchor.go"],"test":"internal/worker/term/tmux/anchor_tmux_test.go::TestPasteMarkedDeliversBytesVerbatim","via":["test"],"logs":[],"noLog":"The adapter evidence is read with the paste. The pipe executor performs its own audit."} -->

#### Scenario: Keep delivery on older tmux with an explicit turn limitation

- **WHEN** tmux lacks the counters required to anchor a reply
- **THEN** the Worker reports the message delivered and no turn with tmux_too_old

[Source](../../../internal/worker/agent/exec_pipe.go) · [TestPipeSendOnOldTmuxIsDeliveredWithAnExplicitReasonAndNoTurn](../../../internal/worker/agent/exec_pipe_test.go)

<!-- transition {"id":"worker-pipe-delivery.older-no-turn","from":"worker-pipe-delivery.pane-delivery","to":"worker-pipe-delivery.turn-unavailable","actor":"worker","event":"observe-delivery","outcome":"no-evidence","end":true,"expect":{"outcome":"delivered","turnAvailable":false,"reason":"tmux_too_old"},"source":["code:internal/worker/agent/exec_pipe.go"],"paths":["internal/worker/agentdetect/turns.go"],"test":"internal/worker/agent/exec_pipe_test.go::TestPipeSendOnOldTmuxIsDeliveredWithAnExplicitReasonAndNoTurn","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Wait through a busy frame and emit one proven reply when settled

- **WHEN** the reply follower has a surviving delivery anchor and the visible reply is still changing
- **THEN** the busy frame emits no complete reply, then the supported stable evidence completes it once

[Source](../../../internal/worker/agentdetect/turns.go) · [TestSettleRidesOverShortPause](../../../internal/worker/agentdetect/turns_test.go)

<!-- transition {"id":"worker-pipe-delivery.settle","from":"worker-pipe-delivery.awaiting-turn","to":"worker-pipe-delivery.turn-available","actor":"worker","event":"follow-reply","outcome":"complete","requires":["complete","ambiguous","invalidated"],"expect":{"settlesBeforeEmission":true,"turnCount":1},"source":["code:internal/worker/agentdetect/turns.go","frame:turn.ack"],"paths":["internal/worker/agentdetect/turnanchor.go"],"test":"internal/worker/agentdetect/turns_test.go::TestSettleRidesOverShortPause","via":["test"],"logs":[],"noLog":"The follower observes terminal output."} -->

#### Scenario: Retire a repeated echo that cannot be uniquely anchored

- **WHEN** the same message echo appears to satisfy multiple anchors after a redraw
- **THEN** the extractor reports ambiguity and publishes no turn

[Source](../../../internal/worker/agentdetect/turnanchor.go) · [TestRepeatedMessageWithARedrawIsAmbiguous](../../../internal/worker/agentdetect/turns_anchor_test.go)

<!-- transition {"id":"worker-pipe-delivery.ambiguous","from":"worker-pipe-delivery.awaiting-turn","to":"worker-pipe-delivery.turn-unavailable","actor":"worker","event":"follow-reply","outcome":"ambiguous","end":true,"expect":{"turnCount":0,"reason":"echo_ambiguous"},"source":["code:internal/worker/agentdetect/turnanchor.go"],"paths":["internal/worker/agentdetect/turns.go"],"test":"internal/worker/agentdetect/turns_anchor_test.go::TestRepeatedMessageWithARedrawIsAmbiguous","via":["test"],"logs":[],"noLog":"The extractor reports a bounded observation failure, without another terminal action."} -->

#### Scenario: Retire the turn once pane evidence no longer names the original request

- **WHEN** the observed pane respawns or a width change invalidates the indices used by the delivery mark
- **THEN** the follower retires that delivery without emitting an attributed reply

[Source](../../../internal/worker/agentdetect/turnanchor.go) · [TestRespawnAndWidth](../../../internal/worker/agentdetect/turns_anchor_test.go)

<!-- transition {"id":"worker-pipe-delivery.invalidated","from":"worker-pipe-delivery.awaiting-turn","to":"worker-pipe-delivery.turn-unavailable","actor":"worker","event":"follow-reply","outcome":"invalidated","end":true,"expect":{"turnCount":0,"deliveryRetired":true},"source":["code:internal/worker/agentdetect/turnanchor.go"],"paths":["internal/worker/agent/pipe_follow.go"],"test":"internal/worker/agentdetect/turns_anchor_test.go::TestRespawnAndWidth","via":["test"],"logs":[],"noLog":"Unusable evidence suppresses reply publication."} -->

#### Scenario: Keep an unshared session reply out of the Hub feed

- **WHEN** a Hub-origin delivery produced a reply which is no longer shared at emission
- **THEN** the reply stays on its Worker and is withheld from the Hub

[Source](../../../internal/worker/agent/pipe_follow.go) · [TestPipeModuleHubModeKeepsAnUnsharedSessionsReplyOnTheWorker](../../../internal/worker/agent/mod_pipe_unix_test.go)

<!-- transition {"id":"worker-pipe-delivery.unshared-turn","from":"worker-pipe-delivery.turn-available","to":"worker-pipe-delivery.turn-local","actor":"worker","event":"publish-turn","outcome":"withheld","end":true,"requires":["withheld","resent"],"expect":{"hubTurnVisible":false},"source":["code:internal/worker/agent/pipe_follow.go","worker:pipe"],"paths":["internal/worker/agent/exec_pipe.go"],"test":"internal/worker/agent/mod_pipe_unix_test.go::TestPipeModuleHubModeKeepsAnUnsharedSessionsReplyOnTheWorker","via":["test"],"logs":[],"noLog":"The sharing gate suppresses transport publication of the captured turn."} -->

#### Scenario: Resend an unacknowledged turn from durable outbox after restart

- **WHEN** the Worker restarts with a previously persisted pending turn
- **THEN** the emitter resends the same turn identity and removes it when confirmed

[Source](../../../internal/worker/agent/pipe_outbox.go) · [TestTurnEmitterOverTheStoreOutboxResendsAfterARestart](../../../internal/worker/agent/pipe_outbox_test.go)

<!-- transition {"id":"worker-pipe-delivery.outbox","from":"worker-pipe-delivery.turn-available","to":"worker-pipe-delivery.turn-confirmed","actor":"worker","event":"publish-turn","outcome":"resent","end":true,"expect":{"turnIdPreserved":true,"pendingAfterAck":0},"source":["code:internal/worker/agent/pipe_outbox.go","migration:worker/0006_pipe_outbox_message"],"paths":["internal/worker/agent/pipe_follow.go"],"test":"internal/worker/agent/pipe_outbox_test.go::TestTurnEmitterOverTheStoreOutboxResendsAfterARestart","via":["test"],"logs":[],"noLog":"The outbox publishes an already captured turn and never resends terminal input."} -->

#### Scenario: Use the current private call-key file for permitted cross-Worker client calls

- **WHEN** a CLI or MCP caller uses the local Worker to reach an authorized cross-Worker target
- **THEN** the Worker loads its configured scoped call-key file on its Hub lane and the receiver still applies its own trust and permissions

[Source](../../../internal/worker/agent/mod_hubpipe.go) · [TestLocalCLIAndMCPCrossWorkerCallsUseTheCallKeyFile](../../../internal/worker/agent/call_key_cli_mcp_unix_test.go)

<!-- transition {"id":"worker-pipe-delivery.call-key-local","from":"worker.connected","to":"worker.connected","actor":"client","event":"call-with-worker-key","outcome":"forwarded","stay":"Later calls revalidate their active key and scope.","expect":{"scopedWorkerKeyUsed":true},"source":["code:internal/worker/agent/mod_hubpipe.go","desktop:hubpipe","setting:call_api_key_file","worker:hubpipe"],"paths":["internal/worker/agent/call.go"],"test":"internal/worker/agent/call_key_cli_mcp_unix_test.go::TestLocalCLIAndMCPCrossWorkerCallsUseTheCallKeyFile","via":["test"],"logs":[],"noLog":"This case probes the configured authentication path. Operation audit belongs to the invoked action."} -->
