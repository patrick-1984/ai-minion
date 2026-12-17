# Hub Session Console Specification

## Purpose

The browser console shows authorized Worker and session lists, opens a particular live terminal or inspector, and submits actions through the same operation catalog and resource checks as other clients.

## Requirements

### Requirement: Show an authorized overview and open the selected session

The Hub SHALL resolve the Worker and session on the server, preserve the current signed-in or delegated context, and render live reachability separately from the reported terminal state. View-only sessions SHALL omit write controls while HTTP subroutes remain independently authorized.

#### Scenario: Show actual Control center counts

- **WHEN** a signed-in user opens Control center
- **THEN** the view counts only the real Workers and sessions in the authorized snapshot and presents actual states needing attention

[Source](../../../internal/hub/web/page_sessions.go) · [TestControlCenterShowsRealCountsAndOnlyRealAttention](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-session-console.overview","from":"hub.signed-in","to":"hub-session-console.overview","actor":"browser-user","event":"open-overview","outcome":"visible","expect":{"countsFromSnapshot":true,"attentionFromSnapshot":true},"source":["code:internal/hub/web/page_sessions.go","web:GET /{$}","http:GET /{$}","hub:web"],"paths":["internal/hub/web/web.go"],"test":"internal/hub/web/workbench_test.go::TestControlCenterShowsRealCountsAndOnlyRealAttention","via":["test"],"logs":[],"noLog":"Opening Control center reads scope-filtered facts."} -->

#### Scenario: Apply list filters on the server

- **WHEN** a signed-in user filters Workers or sessions by their visible attributes
- **THEN** the renderer preserves filter values and the server applies the current request scope

[Source](../../../internal/hub/web/page_sessions.go) · [TestListScopeStaysServerSideAndOwnerFilterNeedsTheAllScope](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-session-console.filter","from":"hub-session-console.overview","to":"hub-session-console.overview","actor":"browser-user","event":"filter","outcome":"applied","stay":"Use the filtered result to select a Worker or session.","expect":{"serverScopeApplied":true,"ownerFilterNeedsAll":true},"source":["code:internal/hub/web/page_sessions.go","web:GET /workers","web:GET /sessions"],"paths":["internal/hub/web/page_worker.go"],"test":"internal/hub/web/workbench_test.go::TestListScopeStaysServerSideAndOwnerFilterNeedsTheAllScope","via":["test"],"logs":[],"noLog":"Applying read filters does not mutate Worker visibility."} -->

#### Scenario: Open the named session with current owner and access

- **WHEN** a browser user selects a visible live session
- **THEN** the Hub names the selected session and Worker, reports owner and access, and renders connection state and terminal state separately

[Source](../../../internal/hub/web/page_session.go) · [TestSessionWorkspaceIdentifiesTargetOwnerAccessAndConnection](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-session-console.open-session","from":"hub-session-console.overview","to":"session.selected","actor":"browser-user","event":"open-session","outcome":"opened","requires":["opened","offline","unreadable"],"expect":{"targetShown":true,"ownerShown":true,"connectionSeparateFromState":true},"source":["code:internal/hub/web/page_session.go","web:GET /s/{worker}/{session}","op:session_snapshot","migration:hub/0039_session_codes"],"paths":["internal/hub/web/templates/session.html"],"test":"internal/hub/web/workbench_test.go::TestSessionWorkspaceIdentifiesTargetOwnerAccessAndConnection","via":["test"],"logs":[],"noLog":"The initial page fetch reads the selected session snapshot."} -->

#### Scenario: Show the offline condition for a known Worker

- **WHEN** the selected Worker is offline when its terminal page is opened
- **THEN** the browser shows that the terminal is offline

[Source](../../../internal/hub/web/page_session.go) · [TestSessionPageOfAnOfflineWorkerShowsANotice](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.offline-page","from":"hub-session-console.overview","to":"hub-session-console.session-unavailable","actor":"browser-user","event":"open-session","outcome":"offline","expect":{"offlineNotice":true,"liveScreen":false},"source":["code:internal/hub/web/page_session.go","web:GET /s/{worker}/{session}"],"paths":["internal/hub/web/templates/session.html"],"test":"internal/hub/web/page_session_test.go::TestSessionPageOfAnOfflineWorkerShowsANotice","via":["test"],"logs":[],"noLog":"The page cannot read a live screen and has submitted no terminal action."} -->

#### Scenario: Mask a terminal snapshot the principal cannot see

- **WHEN** the terminal snapshot operation refuses read access to a selected session
- **THEN** the session page shows a missing resource and carries no refused screen

[Source](../../../internal/hub/web/page_session.go) · [TestSessionPageRefusedSnapshotLooksLikeAMissingPage](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.unreadable-session","from":"hub-session-console.overview","to":"hub-session-console.session-unavailable","actor":"browser-user","event":"open-session","outcome":"unreadable","expect":{"status":404,"screenShown":false},"source":["code:internal/hub/web/page_session.go","web:GET /s/{worker}/{session}"],"test":"internal/hub/web/page_session_test.go::TestSessionPageRefusedSnapshotLooksLikeAMissingPage","via":["test"],"logs":[],"noLog":"The read route masks the resource before rendering terminal content."} -->

#### Scenario: Allow choosing a reachable session after failure

- **WHEN** the browser returns to the authorized Sessions list
- **THEN** the list includes links for available matching sessions

[Source](../../../internal/hub/web/page_sessions.go) · [TestSessionsListLinksToTheSessionAndFiltersByStateKindAndWorker](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-session-console.return-overview","from":"hub-session-console.session-unavailable","to":"hub-session-console.overview","actor":"browser-user","event":"open-overview","outcome":"visible","expect":{"matchingLinksVisible":true},"source":["code:internal/hub/web/page_sessions.go","web:GET /sessions"],"test":"internal/hub/web/workbench_test.go::TestSessionsListLinksToTheSessionAndFiltersByStateKindAndWorker","via":["test"],"logs":[],"noLog":"The retry returns to the list and reads its authorized resources."} -->

#### Scenario: Expose read access and omit the writing dock

- **WHEN** the selected session is visible with view-only permission
- **THEN** the page labels view-only access and does not render terminal input controls

[Source](../../../internal/hub/web/page_session.go) · [TestSessionViewOnlyUserSeesAccessAndNoDock](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-session-console.view-only","from":"session.selected","to":"hub-session-console.read-only-view","actor":"browser-user","event":"render-dock","outcome":"view-only","requires":["view-only","operate"],"expect":{"viewOnly":true,"inputDock":false},"source":["code:internal/hub/web/page_session.go","web:GET /s/{worker}/{session}"],"paths":["internal/hub/web/templates/session.html"],"test":"internal/hub/web/workbench_test.go::TestSessionViewOnlyUserSeesAccessAndNoDock","via":["test"],"logs":[],"noLog":"The read-only renderer does not invoke a mutation."} -->

#### Scenario: Show explicit input actions for an operator

- **WHEN** the selected session allows terminal input
- **THEN** the page offers Send, Paste without Enter, named keys and a distinct task label action

[Source](../../../internal/hub/web/page_session.go) · [TestSessionInputDockIsSafeByDefault](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-session-console.operator-dock","from":"session.selected","to":"hub-session-console.operator-dock","actor":"browser-user","event":"render-dock","outcome":"operate","expect":{"inputDock":true,"separatePasteButton":true,"separateTaskForm":true},"source":["code:internal/hub/web/page_session.go","web:GET /s/{worker}/{session}"],"paths":["internal/hub/web/templates/session.html","internal/hub/web/static/terminal-input.js"],"test":"internal/hub/web/workbench_test.go::TestSessionInputDockIsSafeByDefault","via":["test"],"logs":[],"noLog":"Rendering forms reads current permissions. Terminal changes require a subsequent post."} -->

#### Scenario: Resolve inspector context from the current authorized snapshot

- **WHEN** a browser requests inspector context for a Worker and session
- **THEN** the context resolves only when the resource exists in that request’s authorized snapshot

[Source](../../../internal/hub/web/page_inspector_context.go) · [TestSessionContextRouteChecksTheResourceAgainstTheAuthorisedSnapshot](../../../internal/hub/web/inspector_context_test.go)

<!-- transition {"id":"hub-session-console.inspector-scope","from":"session.selected","to":"session.selected","actor":"browser-user","event":"open-inspector","outcome":"scoped","stay":"Inspector changes retain the selected identity while permission remains current.","expect":{"authorizedResourceRequired":true},"source":["code:internal/hub/web/page_inspector_context.go","web:GET /s/{worker}/{session}/context"],"paths":["internal/hub/web/page_session.go"],"test":"internal/hub/web/inspector_context_test.go::TestSessionContextRouteChecksTheResourceAgainstTheAuthorisedSnapshot","via":["test"],"logs":[],"noLog":"The inspector context endpoint reads the caller’s authorized snapshot."} -->

#### Scenario: Keep writes independently gated for the view-only caller

- **WHEN** a view-only principal sends a post directly to a hidden write route
- **THEN** the operation path still makes the authority decision

[Source](../../../internal/hub/web/page_session.go) · [TestSessionPageHidesControlsWithoutOperateButTheAPIStillDecides](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.no-hidden-write","from":"hub-session-console.read-only-view","to":"hub-session-console.read-only-view","actor":"browser-user","event":"post-input","outcome":"denied","stay":"View the terminal while the scope remains readable.","expect":{"hiddenControls":true,"apiStillDecides":true},"source":["code:internal/hub/web/page_session.go"],"paths":["internal/hub/api/dispatch.go"],"test":"internal/hub/web/page_session_test.go::TestSessionPageHidesControlsWithoutOperateButTheAPIStillDecides","via":["test"],"logs":[],"noLog":"The fixture confirms the refusal boundary before terminal input."} -->

### Requirement: Submit guarded terminal operations and preserve outcomes

The browser SHALL send explicit text, key, task, keep and creation requests using the selected target. A submitted text write SHALL carry submit and its request ID in one operation. Unknown or partial delivery SHALL preserve enough submitted input for review without automatic resend.

#### Scenario: Submit text and Enter as one operation

- **WHEN** the operator chooses Send for nonempty text
- **THEN** one send_text call with submit true and a fresh request ID is issued, and the delivered reply marks the input sent

[Source](../../../internal/hub/web/page_session.go) · [TestSendTextWithEnterIsOneAtomicSubmit](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.send","from":"hub-session-console.operator-dock","to":"hub-session-console.operator-dock","actor":"browser-user","event":"send-text","outcome":"submitted","stay":"The operator can continue after a new screen refresh.","requires":["submitted","unknown","partial","busy","forceable"],"expect":{"sendTextCalls":1,"sendKeysCalls":0,"submit":true,"requestIdValid":true},"source":["code:internal/hub/web/page_session.go","web:POST /s/{worker}/{session}/text","op:send_text"],"paths":["internal/hub/web/static/terminal-input.js"],"test":"internal/hub/web/page_session_test.go::TestSendTextWithEnterIsOneAtomicSubmit","via":["test"],"logs":[],"noLog":"The form probe checks the one forwarded operation. Dispatch owns its write audit."} -->

#### Scenario: Paste without pressing Enter

- **WHEN** the operator chooses Paste without Enter or posts text without the submit control’s value
- **THEN** the Hub forwards send_text without submit and reports that the text was typed and Enter was not pressed

[Source](../../../internal/hub/web/page_session.go) · [TestSendTextCallsSendTextWithAFreshRequestID](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.paste","from":"hub-session-console.operator-dock","to":"hub-session-console.operator-dock","actor":"browser-user","event":"paste-text","outcome":"typed","stay":"The text stays in the terminal input line for inspection.","expect":{"submit":false,"sendKeysCalls":0,"freshIds":true},"source":["code:internal/hub/web/page_session.go","web:POST /s/{worker}/{session}/text","op:send_text"],"paths":["internal/hub/web/templates/session.html"],"test":"internal/hub/web/page_session_test.go::TestSendTextCallsSendTextWithAFreshRequestID","via":["test"],"logs":[],"noLog":"The form fixture does not exercise the downstream write auditor."} -->

#### Scenario: Retain the submitted text when delivery is unknown

- **WHEN** the Worker result has unknown outcome
- **THEN** the response identifies the target and time and keeps the submitted text visible without offering Send anyway

[Source](../../../internal/hub/web/page_session.go) · [TestWriteResultsNameTheTargetTimeAndKeepTheSubmittedTextWhenUnknown](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-session-console.unknown","from":"hub-session-console.operator-dock","to":"hub-session-console.operator-dock","actor":"browser-user","event":"send-text","outcome":"unknown","stay":"Inspect the latest screen before deciding whether to initiate another action.","expect":{"outcome":"unknown","submittedTextRetained":true,"forceOffered":false},"source":["code:internal/hub/web/page_session.go"],"paths":["internal/hub/web/static/terminal-input.js"],"test":"internal/hub/web/workbench_test.go::TestWriteResultsNameTheTargetTimeAndKeepTheSubmittedTextWhenUnknown","via":["test"],"logs":[],"noLog":"The test checks presentation of the supplied result. Dispatch handles the write audit."} -->

#### Scenario: Warn about partial delivery without resubmitting text

- **WHEN** the Worker reports a partially submitted result
- **THEN** the browser shows the partial outcome, does not clear the input as delivered and offers no automatic resend

[Source](../../../internal/hub/web/page_session.go) · [TestPartialSubmitIsShownAndNeverOffersAResend](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.partial","from":"hub-session-console.operator-dock","to":"hub-session-console.operator-dock","actor":"browser-user","event":"send-text","outcome":"partial","stay":"Inspect the current terminal before any follow-up.","expect":{"outcome":"partial","clearAsDelivered":false,"forceOffered":false},"source":["code:internal/hub/web/page_session.go"],"paths":["internal/hub/web/static/terminal-input.js"],"test":"internal/hub/web/page_session_test.go::TestPartialSubmitIsShownAndNeverOffersAResend","via":["test"],"logs":[],"noLog":"The form probe presents the partial result it received."} -->

#### Scenario: Display draft-only text on a busy agent

- **WHEN** the Worker reports that busy-agent text was typed without automatic submission
- **THEN** the browser uses an informational notice and retains the partial draft for inspection

[Source](../../../internal/hub/web/page_session.go) · [TestBusySendShowsAnInfoNotice](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.busy","from":"hub-session-console.operator-dock","to":"hub-session-console.operator-dock","actor":"browser-user","event":"send-text","outcome":"busy","stay":"The operator may inspect the existing draft before taking another action.","expect":{"notice":"info","forceOffered":false,"partialDraftRetained":true},"source":["code:internal/hub/web/page_session.go"],"paths":["internal/hub/web/static/terminal-input.js"],"test":"internal/hub/web/page_session_test.go::TestBusySendShowsAnInfoNotice","via":["test"],"logs":[],"noLog":"The tested UI reflects the Worker outcome and leaves any further action to the operator."} -->

#### Scenario: Offer an explicit, target-labeled force action when allowed

- **WHEN** the Worker reports a definite failure that is explicitly forceable
- **THEN** the page offers a named Send anyway action while continuing to omit it for unknown, non-forceable or stale-dialog outcomes

[Source](../../../internal/hub/web/page_session.go) · [TestForceIsOnlyOfferedByTheBackendAndAsksWithTheNamedTarget](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-session-console.forceable","from":"hub-session-console.operator-dock","to":"hub-session-console.force-offered","actor":"browser-user","event":"send-text","outcome":"forceable","expect":{"definiteRefusalForceOffered":true,"unknownForceOffered":false,"dialogForceOffered":false},"source":["code:internal/hub/web/page_session.go"],"paths":["internal/hub/web/templates/session.html"],"test":"internal/hub/web/workbench_test.go::TestForceIsOnlyOfferedByTheBackendAndAsksWithTheNamedTarget","via":["test"],"logs":[],"noLog":"Rendering the optional action does not itself resend any input."} -->

#### Scenario: Send the authorized force action as one explicit retry

- **WHEN** the operator invokes Send anyway for a forceable result
- **THEN** the Hub sends the same requested terminal action with force as one operation

[Source](../../../internal/hub/web/page_session.go) · [TestForceFlowOfASubmitRepeatsOneCall](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.force-submit","from":"hub-session-console.force-offered","to":"hub-session-console.operator-dock","actor":"browser-user","event":"force-input","outcome":"sent","expect":{"force":true,"submit":true,"automaticRetry":false},"source":["code:internal/hub/web/page_session.go"],"test":"internal/hub/web/page_session_test.go::TestForceFlowOfASubmitRepeatsOneCall","via":["test"],"logs":[],"noLog":"The fixture checks the explicit second user action. The downstream dispatcher records its audit."} -->

#### Scenario: Send requested named keys to the selected pane

- **WHEN** the operator selects one of the remote key controls
- **THEN** the Hub forwards its terminal key spelling and requests a screen refresh without clearing typed text

[Source](../../../internal/hub/web/page_session.go) · [TestEveryKeyButtonIsSentAsItsTmuxName](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.keys","from":"hub-session-console.operator-dock","to":"hub-session-console.operator-dock","actor":"browser-user","event":"send-key","outcome":"sent","stay":"The screen may refresh and the draft remains available.","expect":{"namedKeysPreserved":true},"source":["code:internal/hub/web/page_session.go","web:POST /s/{worker}/{session}/keys","op:send_keys"],"paths":["internal/hub/web/static/terminal-input.js"],"test":"internal/hub/web/page_session_test.go::TestEveryKeyButtonIsSentAsItsTmuxName","via":["test"],"logs":[],"noLog":"The fixture checks key mapping at the form boundary."} -->

#### Scenario: Save the task label independently of terminal input

- **WHEN** the operator saves a task on the selected session
- **THEN** the browser reports the task saved and emits the task event without the input-sent event

[Source](../../../internal/hub/web/page_session.go) · [TestTaskSaveSaysItSentNoTerminalInputAndTellsTheScript](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-session-console.task","from":"hub-session-console.operator-dock","to":"hub-session-console.operator-dock","actor":"browser-user","event":"save-task","outcome":"saved","stay":"The selected session keeps its terminal input draft independent of the task label.","expect":{"taskSavedEvent":true,"inputSentEvent":false},"source":["code:internal/hub/web/page_session.go","web:POST /s/{worker}/{session}/task","op:set_task","cli:set_task"],"paths":["internal/hub/web/static/terminal-input.js"],"test":"internal/hub/web/workbench_test.go::TestTaskSaveSaysItSentNoTerminalInputAndTellsTheScript","via":["test"],"logs":[],"noLog":"The form maps to set_task and the test checks its feedback."} -->

#### Scenario: Render the updated Keep state returned by the Worker

- **WHEN** the operator changes Keep after restart on a session that advertises support
- **THEN** the answer renders the actual returned keep state

[Source](../../../internal/hub/web/page_session.go) · [TestSessionKeepAnswerCarriesTheRealState](../../../internal/hub/web/page_session_keep_test.go)

<!-- transition {"id":"hub-session-console.keep","from":"hub-session-console.operator-dock","to":"hub-session-console.operator-dock","actor":"browser-user","event":"set-keep","outcome":"updated","stay":"Later toggles again use the selected session and current operation response.","expect":{"actualKeepRendered":true},"source":["code:internal/hub/web/page_session.go","web:POST /s/{worker}/{session}/keep","op:session_keep_set"],"test":"internal/hub/web/page_session_keep_test.go::TestSessionKeepAnswerCarriesTheRealState","via":["test"],"logs":[],"noLog":"The form probe reads the real state from a response. The retained-session audit belongs downstream."} -->

#### Scenario: Open the actual new session after creation

- **WHEN** the permitted New session action returns a newly created session name
- **THEN** the Hub redirects to that session on the selected Worker

[Source](../../../internal/hub/web/page_session.go) · [TestNewSessionCreatesAndOpensTheSession](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.create","from":"hub-session-console.operator-dock","to":"session.selected","actor":"browser-user","event":"create-session","outcome":"created","requires":["created","refused"],"expect":{"redirectedToReturnedTarget":true},"source":["code:internal/hub/web/page_session.go","web:POST /w/{worker}/sessions","op:session_create"],"test":"internal/hub/web/page_session_test.go::TestNewSessionCreatesAndOpensTheSession","via":["test"],"logs":[],"noLog":"This fixture checks the redirect. Resource creation auditing is at operation dispatch."} -->

#### Scenario: Keep the page available after a creation refusal

- **WHEN** the Worker refuses the new session request
- **THEN** the Hub shows the refusal and the browser remains on the current view

[Source](../../../internal/hub/web/page_session.go) · [TestNewSessionFailuresShowTheResultAndDoNotRedirect](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.create-refused","from":"hub-session-console.operator-dock","to":"hub-session-console.operator-dock","actor":"browser-user","event":"create-session","outcome":"refused","stay":"The user can choose another available Worker or correct the stated limitation.","expect":{"redirected":false,"refusalShown":true},"source":["code:internal/hub/web/page_session.go"],"test":"internal/hub/web/page_session_test.go::TestNewSessionFailuresShowTheResultAndDoNotRedirect","via":["test"],"logs":[],"noLog":"The test checks the refusal UI and does not inspect the operation audit sink."} -->

### Requirement: Tie an answer to the dialog the operator reviewed

The answer form SHALL carry the reviewed pane identity, process identity, session creation value and dialog digest. An ambiguous choice, absent identity or changed dialog SHALL prevent delivery. A stale response SHALL drive a fresh view and SHALL require another explicit choice.

#### Scenario: Render choices and a separate explicit answer submit

- **WHEN** the operator sees a Worker-reported active dialog with its identity
- **THEN** the panel offers choices and an explicit Send answer button without sending on selection

[Source](../../../internal/hub/web/page_session.go) · [TestSessionPanelOffersChoicesAsRadiosAndASeparateSendAnswer](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-session-console.dialog-present","from":"hub-session-console.operator-dock","to":"hub-session-console.reviewed-dialog","actor":"browser-user","event":"inspect-dialog","outcome":"ready","requires":["ready","missing-identity"],"expect":{"separateAnswerButton":true,"preselectedChoice":false},"source":["code:internal/hub/web/page_session.go","web:GET /s/{worker}/{session}/screen"],"paths":["internal/hub/web/templates/session.html"],"test":"internal/hub/web/workbench_test.go::TestSessionPanelOffersChoicesAsRadiosAndASeparateSendAnswer","via":["test"],"logs":[],"noLog":"Displaying available dialog choices sends no terminal input."} -->

#### Scenario: Withhold answering if the Worker cannot identify the dialog

- **WHEN** the snapshot reports a dialog without the required identity fields
- **THEN** the panel explains the condition and omits the answer form

[Source](../../../internal/hub/web/page_session.go) · [TestPanelOffersNoAnswerFormWhenTheWorkerReportsNoDialogIdentity](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.dialog-no-identity","from":"hub-session-console.operator-dock","to":"hub-session-console.operator-dock","actor":"browser-user","event":"inspect-dialog","outcome":"missing-identity","stay":"Use a newer capable Worker for a guarded dialog answer.","expect":{"answerForm":false},"source":["code:internal/hub/web/page_session.go"],"test":"internal/hub/web/page_session_test.go::TestPanelOffersNoAnswerFormWhenTheWorkerReportsNoDialogIdentity","via":["test"],"logs":[],"noLog":"The form is omitted before any answer request."} -->

#### Scenario: Send the reviewed dialog identity with the output choice

- **WHEN** the operator submits one unambiguous answer with the listed dialog identity
- **THEN** the Hub routes an answer carrying the exact pane, process and dialog identity from that form

[Source](../../../internal/hub/web/page_session.go) · [TestAnswerCarriesTheReviewedDialogOfTheForm](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.dialog-sent","from":"hub-session-console.reviewed-dialog","to":"hub-session-console.operator-dock","actor":"browser-user","event":"answer-dialog","outcome":"guarded","requires":["guarded","stale","invalid"],"expect":{"reviewedIdentityPreserved":true,"answerCalls":1},"source":["code:internal/hub/web/page_session.go","web:POST /s/{worker}/{session}/answer","op:answer"],"paths":["internal/hub/web/static/terminal-input.js"],"test":"internal/hub/web/page_session_test.go::TestAnswerCarriesTheReviewedDialogOfTheForm","via":["test"],"logs":[],"noLog":"The form fixture checks the exact operation envelope."} -->

#### Scenario: Refuse an answer that lacks the reviewed identity

- **WHEN** the posted answer omits a required field in the reviewed dialog identity
- **THEN** the Hub submits no answer and marks the displayed dialog stale

[Source](../../../internal/hub/web/page_session.go) · [TestAnswerWithoutTheReviewedDialogCallsNothing](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.dialog-invalid","from":"hub-session-console.reviewed-dialog","to":"hub-session-console.operator-dock","actor":"browser-user","event":"answer-dialog","outcome":"invalid","expect":{"answerCalls":0,"snapshotCalls":0,"dialogStale":true},"source":["code:internal/hub/web/page_session.go"],"paths":["internal/hub/web/static/terminal-input.js"],"test":"internal/hub/web/page_session_test.go::TestAnswerWithoutTheReviewedDialogCallsNothing","via":["test"],"logs":[],"noLog":"Form validation rejects the request before dispatching an action."} -->

#### Scenario: Refresh the screen and require renewed review after a stale answer

- **WHEN** the Worker refuses because the reviewed dialog or pane changed
- **THEN** the browser refreshes the screen, discards the stale answer and presents no forced resend

[Source](../../../internal/hub/web/page_session.go) · [TestStaleAnswerIsRefusedWithoutResendAndRefreshesTheScreen](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-session-console.dialog-stale","from":"hub-session-console.reviewed-dialog","to":"hub-session-console.operator-dock","actor":"browser-user","event":"answer-dialog","outcome":"stale","expect":{"answerCalls":1,"refreshScreen":true,"forceOffered":false},"source":["code:internal/hub/web/page_session.go"],"paths":["internal/hub/web/static/terminal-input.js"],"test":"internal/hub/web/page_session_test.go::TestStaleAnswerIsRefusedWithoutResendAndRefreshesTheScreen","via":["test"],"logs":[],"noLog":"The refusal is displayed and no retry is attempted by the form handler."} -->
