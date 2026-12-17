# Hub Browser Session Inspector Specification

## Purpose

The browser inspector opens a compact, same-origin session view beside an authorized list. It keeps per-session frames separate and re-verifies their current context before exposing retained input and operations.

## Requirements

### Requirement: Open only a current and matching session frame

The inspector SHALL treat the selected Worker and session as the frame identity. It SHALL preserve native link behavior and wait for a current ready signal before treating the frame as operational.

#### Scenario: Open the canonical session from a quiet primary row click

- **WHEN** a member plainly selects an ordinary session row or its inspector link
- **THEN** the list stays in place and the same-origin frame opens based on canonical Worker ID and session name, even if Worker display names are duplicated

[Source](../../../internal/hub/web/static/inspector.js) · [TestInspectorScripts](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.open","from":"hub.signed-in","to":"hub-interface-inspector.inspector-opening","actor":"member","event":"select-row","outcome":"opened","entry":true,"requires":["opened","native-link"],"expect":{"list_preserved":true,"identity":"worker-id-and-session"},"source":["code:internal/hub/web/static/inspector.js"],"paths":["internal/hub/web/templates/_inspector.html","internal/hub/web/templates/_session_row.html"],"test":"internal/hub/web/inspector_test.go::TestInspectorScripts","via":["test"],"logs":[],"noLog":"The DOM fixture checks row selection and frames with duplicate display names."} -->

#### Scenario: Leave click behavior native on links and interactive controls

- **WHEN** the click is modified, middle-button, on another interactive control or part of text selection
- **THEN** the inspector does not open a second or unintended session, and native links and controls keep their normal action

[Source](../../../internal/hub/web/static/inspector.js) · [TestInspectorScripts](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.native-click","from":"hub.signed-in","to":"hub-interface-inspector.native-navigation","actor":"member","event":"select-row","outcome":"native-link","end":true,"expect":{"intercepted_modified_click":false,"opens_on_text_selection":false},"source":["code:internal/hub/web/static/inspector.js"],"paths":["internal/hub/web/templates/_session_row.html"],"test":"internal/hub/web/inspector_test.go::TestInspectorScripts","via":["test"],"logs":[],"noLog":"The DOM fixtures vary pointer, controls, selection and modifiers."} -->

#### Scenario: Wait for readiness from the current frame document

- **WHEN** the compact view loads and its terminal controller reports ready for the verified session
- **THEN** the inspector accepts readiness only from that exact document, matching origin and canonical target

[Source](../../../internal/hub/web/static/inspector.js) · [TestInspectorScripts](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.frame-ready","from":"hub-interface-inspector.inspector-opening","to":"hub-interface-inspector.inspector-active","actor":"member","event":"prepare-frame","outcome":"ready","requires":["ready","ready-missing"],"expect":{"current_document_required":true,"same_origin_required":true,"target_matches":true},"source":["code:internal/hub/web/static/inspector.js"],"paths":["internal/hub/web/static/frame-child.js","internal/hub/web/page_inspector_context.go"],"test":"internal/hub/web/inspector_test.go::TestInspectorScripts","via":["test"],"logs":[],"noLog":"The host and child fixture changes document identity and readiness order."} -->

#### Scenario: Treat an error or nonresponsive frame as unavailable

- **WHEN** the frame reaches an error page or does not respond with the current document’s readiness before the deadline
- **THEN** the inspector removes the unusable view and offers its normal navigation fallback rather than enabling controls in the frame

[Source](../../../internal/hub/web/static/inspector.js) · [TestInspectorScripts](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.frame-unready","from":"hub-interface-inspector.inspector-opening","to":"hub-interface-inspector.inspector-unavailable","actor":"member","event":"prepare-frame","outcome":"ready-missing","end":true,"expect":{"operational_before_ready":false,"fallback_link":true},"source":["code:internal/hub/web/static/inspector.js"],"paths":["internal/hub/web/static/frame-child.js"],"test":"internal/hub/web/inspector_test.go::TestInspectorScripts","via":["test"],"logs":[],"noLog":"The DOM fixture advances the readiness timeout and inspects the fallback."} -->

#### Scenario: Respect authorization and framing for compact mode

- **WHEN** a browser opens the session with the supported embed option
- **THEN** the compact view uses same-origin framing and the normal session access check. Embedding does not bypass login or session permissions

[Source](../../../internal/hub/web/web.go) · [TestEmbedFlagBypassesNoAuthenticationAuthorisationOrFraming](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.frame-embed","from":"hub-interface-inspector.inspector-active","to":"hub-interface-inspector.inspector-active","actor":"member","event":"open-compact","outcome":"authorized","stay":"The selected compact session remains governed by the live access context.","expect":{"authorization_bypassed":false,"foreign_framing_allowed":false},"source":["code:internal/hub/web/web.go"],"paths":["internal/hub/web/page_session.go","internal/hub/web/templates/layout.html","internal/hub/web/static/frame-child.js"],"test":"internal/hub/web/inspector_test.go::TestEmbedFlagBypassesNoAuthenticationAuthorisationOrFraming","via":["test"],"logs":[],"noLog":"The route test submits allowed and refused compact requests."} -->

### Requirement: Maintain each session frame and its unsubmitted state independently

The inspector SHALL keep each retained frame bound to its own session. It SHALL preserve unsubmitted, pending and unknown input until the user can resolve it, and shall accept cross-frame messages only for the current permitted frame protocol.

#### Scenario: Keep the earlier session input on switch

- **WHEN** the user switches from session A to B while A has unsubmitted text or a pending or unknown delivery
- **THEN** the inspector suspends A and leaves its DOM and input in A. Returning to A resumes the same verified frame

[Source](../../../internal/hub/web/static/inspector.js) · [TestInspectorScripts](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.switch-frame","from":"hub-interface-inspector.inspector-active","to":"hub-interface-inspector.inspector-active","actor":"member","event":"switch-session","outcome":"retained","stay":"The user can move between retained sessions without moving their drafts.","expect":{"draft_retargeted":false,"prior_frame_retained":true},"source":["code:internal/hub/web/static/inspector.js"],"paths":["internal/hub/web/static/frame-child.js","internal/hub/web/static/terminal-input.js"],"test":"internal/hub/web/inspector_test.go::TestInspectorScripts","via":["test"],"logs":[],"noLog":"The DOM fixture checks frame identity and input handling across A and B."} -->

#### Scenario: Evict an eligible hidden clean frame when capacity is full

- **WHEN** the user opens another session at the cache limit and a hidden frame confirms that it is currently clean
- **THEN** the cache can retire that least recently shown eligible frame and leaves the shown frame untouched

[Source](../../../internal/hub/web/static/inspector.js) · [TestInspectorScripts](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.cache-clean","from":"hub-interface-inspector.inspector-active","to":"hub-interface-inspector.inspector-active","actor":"member","event":"open-at-capacity","outcome":"clean-slot","stay":"The inspector can reuse that cache capacity for the new selection.","requires":["clean-slot","all-held"],"expect":{"shown_frame_evicted":false,"clean_hidden_frame_evicted":true},"source":["code:internal/hub/web/static/inspector.js"],"paths":["internal/hub/web/static/frame-child.js"],"test":"internal/hub/web/inspector_test.go::TestInspectorScripts","via":["test"],"logs":[],"noLog":"The DOM test exercises LRU selection and a fresh clean response."} -->

#### Scenario: Ask the user when every cached frame may hold input

- **WHEN** all potential victims are dirty, pending, unknown or unable to attest they are clean
- **THEN** the inspector offers an explicit choice without discarding a frame automatically

[Source](../../../internal/hub/web/static/inspector.js) · [TestInspectorScripts](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.cache-held","from":"hub-interface-inspector.inspector-active","to":"hub-interface-inspector.capacity-held","actor":"member","event":"open-at-capacity","outcome":"all-held","expect":{"automatic_discard":false,"capacity_dialog":true},"source":["code:internal/hub/web/static/inspector.js"],"paths":["internal/hub/web/templates/_inspector.html","internal/hub/web/static/frame-child.js"],"test":"internal/hub/web/inspector_test.go::TestInspectorScripts","via":["test"],"logs":[],"noLog":"The fixture tests dirty, unanswered and unknown frame states."} -->

#### Scenario: Keep the existing cache after the user cancels

- **WHEN** the user cancels the capacity dialog
- **THEN** the existing frame set and drafts remain available under their own current permissions

[Source](../../../internal/hub/web/static/inspector.js) · [TestInspectorScripts](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.capacity-cancel","from":"hub-interface-inspector.capacity-held","to":"hub-interface-inspector.inspector-active","actor":"member","event":"cancel-capacity","outcome":"kept","expect":{"cached_drafts_discarded":false},"source":["code:internal/hub/web/static/inspector.js"],"paths":["internal/hub/web/templates/_inspector.html"],"test":"internal/hub/web/inspector_test.go::TestInspectorScripts","via":["test"],"logs":[],"noLog":"The test checks the unchanged frame cache after cancel."} -->

#### Scenario: Accept only matching frame observations and commands

- **WHEN** a frame message arrives from a different origin, window, target or document, or uses a type outside the inspector protocol
- **THEN** the inspector ignores it. Valid frame observations contain flags and counts and exclude draft or session text

[Source](../../../internal/hub/web/static/inspector.js) · [TestInspectorScripts](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.message-scope","from":"hub-interface-inspector.inspector-active","to":"hub-interface-inspector.inspector-active","actor":"member","event":"receive-frame-state","outcome":"scoped","stay":"A fresh authenticated state from the real frame may update the display.","expect":{"invalid_frames_accepted":false,"draft_text_in_messages":false},"source":["code:internal/hub/web/static/inspector.js"],"paths":["internal/hub/web/static/frame-child.js"],"test":"internal/hub/web/inspector_test.go::TestInspectorScripts","via":["test"],"logs":[],"noLog":"The DOM fixture checks parent and child protocol messages."} -->

#### Scenario: Ignore a late response to an overtaken session selection

- **WHEN** a context check completes after another row was selected or the inspector was closed
- **THEN** the stale answer cannot expose its frame or take keyboard focus

[Source](../../../internal/hub/web/static/inspector.js) · [TestInspectorScripts](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.stale-choice","from":"hub-interface-inspector.inspector-active","to":"hub-interface-inspector.inspector-active","actor":"member","event":"settle-selection","outcome":"obsolete","stay":"The current selection remains eligible for its own check.","expect":{"stale_selection_shown":false,"stale_focus_taken":false},"source":["code:internal/hub/web/static/inspector.js"],"paths":["internal/hub/web/page_inspector_context.go"],"test":"internal/hub/web/inspector_test.go::TestInspectorScripts","via":["test"],"logs":[],"noLog":"The fixture resolves a prior asynchronous check out of order."} -->

### Requirement: Conceal an inspector whose current identity or access is uncertain

The inspector SHALL recheck the signed-in context and session access before exposing a retained frame. It SHALL distinguish a pause for the same context from a proven different identity.

#### Scenario: Conceal retained frames when the current sign-in becomes idle or unavailable

- **WHEN** the inspector can no longer verify the current browser session after idle expiry or a temporary outage
- **THEN** retained frames are concealed and their drafts stay in memory pending recovery under the same context

[Source](../../../internal/hub/web/static/inspector.js) · [TestInspectorScripts](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.pause-signin","from":"hub-interface-inspector.inspector-active","to":"hub-interface-inspector.inspector-concealed","actor":"member","event":"check-principal","outcome":"unavailable","requires":["unavailable","different-principal"],"expect":{"retained_frames_visible":false,"drafts_erased":false},"source":["code:internal/hub/web/static/inspector.js"],"paths":["internal/hub/web/static/frame-child.js","internal/hub/web/page_inspector_context.go"],"test":"internal/hub/web/inspector_test.go::TestInspectorScripts","via":["test"],"logs":[],"noLog":"The fixture exercises idle, outage and uncertain responses."} -->

#### Scenario: Clear retained frames when a different principal is verified

- **WHEN** the inspector verifies a different current user or delegated identity while it has cached frames
- **THEN** those retained frames are cleared before the new context has access to the page state

[Source](../../../internal/hub/web/static/inspector.js) · [TestInspectorScripts](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.different-signin","from":"hub-interface-inspector.inspector-active","to":"hub-interface-inspector.inspector-cleared","actor":"member","event":"check-principal","outcome":"different-principal","end":true,"expect":{"prior_identity_frames_retained":false},"source":["code:internal/hub/web/static/inspector.js"],"paths":["internal/hub/web/page_inspector_context.go"],"test":"internal/hub/web/inspector_test.go::TestInspectorScripts","via":["test"],"logs":[],"noLog":"The fixture changes current principal or act-as context and inspects the cache."} -->

#### Scenario: Recheck the current resource before resuming the same context

- **WHEN** a suspended inspector recovers its browser sign-in under the same context
- **THEN** the browser verifies current resource access before exposing the kept frame and does not replay its prior input

[Source](../../../internal/hub/web/static/inspector.js) · [TestInspectorScripts](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.resume-context","from":"hub-interface-inspector.inspector-concealed","to":"hub-interface-inspector.inspector-active","actor":"member","event":"recheck","outcome":"resumed","expect":{"resource_checked_before_show":true,"prior_input_replayed":false},"source":["code:internal/hub/web/static/inspector.js"],"paths":["internal/hub/web/static/frame-child.js","internal/hub/web/page_inspector_context.go"],"test":"internal/hub/web/inspector_test.go::TestInspectorScripts","via":["test"],"logs":[],"noLog":"The fixture forces separate principal and resource checks."} -->

#### Scenario: Keep focus inside a narrow inspector and return it on close

- **WHEN** a narrow layout presents the inspector as a modal drawer
- **THEN** outside focusable content is inert while the drawer is active. Closing restores focus to the opener or a safe fallback

[Source](../../../internal/hub/web/static/inspector.js) · [TestEveryFocusableElementOutsideTheInspectorIsInertWhileTheDrawerIsModal](../../../internal/hub/web/inspector_test.go)

<!-- transition {"id":"hub-interface-inspector.narrow-drawer","from":"hub-interface-inspector.inspector-active","to":"hub-interface-inspector.inspector-active","actor":"member","event":"use-drawer","outcome":"focused","stay":"When the drawer closes, the surrounding controls become reachable again.","expect":{"outside_focus_allowed":false,"modal_role_applied":true},"source":["code:internal/hub/web/static/inspector.js"],"paths":["internal/hub/web/templates/_inspector.html","internal/hub/web/static/minion.css"],"test":"internal/hub/web/inspector_test.go::TestEveryFocusableElementOutsideTheInspectorIsInertWhileTheDrawerIsModal","via":["test"],"logs":[],"noLog":"The template and DOM checks inspect focusability outside the drawer."} -->
