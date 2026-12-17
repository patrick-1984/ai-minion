# Hub Browser Live Lists and Session Controls Specification

## Purpose

Browser views consume live snapshots without moving the user’s selection, keyboard focus or unsaved input to another row. Session and conversation controls apply fresh evidence before enabling writes.

## Requirements

### Requirement: Reconcile live list presentation by stable identity

Live list updates SHALL preserve the selected control, open disclosure and scroll when their keyed identity survives. Removed controls SHALL fall back safely, and dynamic status shall reflect the actual evidence.

#### Scenario: Keep focus and scroll on the same row across a live update

- **WHEN** the Hub replaces the live list fragment while focus is on one row control
- **THEN** focus and scroll return to that same control when its identity still exists, even after sorting or a changed row position

[Source](../../../internal/hub/web/static/live-list.js) · [TestWorkbenchScripts](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-live.live-focus","from":"hub.signed-in","to":"hub-interface-live.live-list","actor":"member","event":"load-live-list","outcome":"shown","entry":true,"expect":{"focus_follows_identity":true,"scroll_preserved":true},"source":["code:internal/hub/web/static/live-list.js"],"paths":["internal/hub/web/templates/_lists.html","internal/hub/web/templates/_session_row.html"],"test":"internal/hub/web/workbench_test.go::TestWorkbenchScripts","via":["test"],"logs":[],"noLog":"The DOM fixture moves rows and checks stable identity, focus and scroll."} -->

#### Scenario: Fall back safely when the earlier focused control disappears

- **WHEN** a live Worker detail refresh removes the exact focused control
- **THEN** focus goes to a safe fallback instead of a different control occupying the old position

[Source](../../../internal/hub/web/static/live-list.js) · [TestWorkbenchScripts](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-live.live-fallback","from":"hub-interface-live.live-list","to":"hub-interface-live.live-list","actor":"member","event":"refresh-list","outcome":"control-removed","stay":"The operator can continue navigating the current fragment.","requires":["control-removed","disclosure-kept"],"expect":{"wrong_replacement_control_focused":false,"safe_focus_fallback":true},"source":["code:internal/hub/web/static/live-list.js"],"paths":["internal/hub/web/templates/worker.html"],"test":"internal/hub/web/workbench_test.go::TestWorkbenchScripts","via":["test"],"logs":[],"noLog":"The DOM fixture checks keyed focus after a removed control."} -->

#### Scenario: Preserve an open live list disclosure

- **WHEN** a fragment refresh still contains the open disclosure under the same stored identity
- **THEN** the disclosure is reopened and focus can return to its summary

[Source](../../../internal/hub/web/static/live-list.js) · [TestWorkbenchScripts](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-live.keep-disclosure","from":"hub-interface-live.live-list","to":"hub-interface-live.live-list","actor":"member","event":"refresh-list","outcome":"disclosure-kept","stay":"The open disclosure is still usable in the refreshed list.","expect":{"disclosure_kept_open":true,"summary_focus_preserved":true},"source":["code:internal/hub/web/static/live-list.js"],"paths":["internal/hub/web/templates/_lists.html"],"test":"internal/hub/web/workbench_test.go::TestWorkbenchScripts","via":["test"],"logs":[],"noLog":"The DOM fixture records the disclosure identity and focus after swap."} -->

#### Scenario: Apply a per-table sort without replacing row controls

- **WHEN** the user chooses a sortable column and a live fragment subsequently refreshes
- **THEN** the browser reuses the saved column and sort direction for that table and keeps the focused row’s control stable when it still exists

[Source](../../../internal/hub/web/static/ui-extras.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-live.sort","from":"hub-interface-live.live-list","to":"hub-interface-live.live-list","actor":"member","event":"sort-table","outcome":"local-sort","stay":"The user may change the column or direction locally.","expect":{"sort_scope":"current-table","sort_direction_announced":true,"focused_row_detached":false},"source":["code:internal/hub/web/static/ui-extras.js"],"paths":["internal/hub/web/static/live-list.js","internal/hub/web/templates/_lists.html"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The script defines the sorting and focus preservation branches. A browser interaction probe remains open."} -->

#### Scenario: Display actual list connection and refresh facts

- **WHEN** the list EventSource opens, receives a message or closes
- **THEN** the status distinguishes live, reconnecting and disconnected. The update time advances when the list receives a message

[Source](../../../internal/hub/web/static/ui-extras.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-live.live-badge","from":"hub-interface-live.live-list","to":"hub-interface-live.live-list","actor":"member","event":"observe-stream","outcome":"described","stay":"A later stream event can update the status again.","expect":{"message_advances_updated_time":true,"closed_stream_claimed_live":false},"source":["code:internal/hub/web/static/ui-extras.js"],"paths":["internal/hub/web/static/sse.js","internal/hub/web/static/live-list.js"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The browser badge mapping is source-backed and needs a live DOM probe."} -->

### Requirement: Keep session actions stable through panel and connection changes

The session controller SHALL preserve input per form, disable writes while the view is paused, suspended or reconnecting, and require a new current screen read before restoring writes.

#### Scenario: Switch the session dock controls using the keyboard tab pattern

- **WHEN** the user navigates the dock using arrow keys or Home and End
- **THEN** the script updates the selected tab, focus and current panel without sending terminal input

[Source](../../../internal/hub/web/static/session-ui.js) · [TestWorkbenchScripts](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-live.tab-dock","from":"session.selected","to":"hub-interface-live.dock-visible","actor":"member","event":"change-dock-tab","outcome":"selected","entry":true,"expect":{"keyboard_tab_selection":true,"remote_terminal_write":false},"source":["code:internal/hub/web/static/session-ui.js"],"paths":["internal/hub/web/templates/session.html","internal/hub/web/static/minion.css"],"test":"internal/hub/web/workbench_test.go::TestWorkbenchScripts","via":["test"],"logs":[],"noLog":"The DOM fixture exercises the dock keyboard interactions."} -->

#### Scenario: Keep editing state when the narrow details view is opened or closed

- **WHEN** a user opens the Details pane in a narrow session layout
- **THEN** the pane is modal, contains focus and closes with Escape after any active local dialog. It uses the same content without replacing the draft

[Source](../../../internal/hub/web/static/session-ui.js) · [TestWorkbenchScripts](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-live.detail-drawer","from":"hub-interface-live.dock-visible","to":"hub-interface-live.dock-visible","actor":"member","event":"toggle-details","outcome":"drawer","stay":"The session page retains its composer and screen when Details closes.","requires":["drawer","docked"],"expect":{"modal_focus_contained":true,"drawer_preference_persisted":false,"remote_escape_sent":false},"source":["code:internal/hub/web/static/session-ui.js"],"paths":["internal/hub/web/static/minion.css","internal/hub/web/templates/session.html"],"test":"internal/hub/web/workbench_test.go::TestWorkbenchScripts","via":["test"],"logs":[],"noLog":"The DOM fixture checks drawer, keyboard and modal behavior."} -->

#### Scenario: Restore the details preference only in the docked layout

- **WHEN** a wide viewport gives Details room beside the screen
- **THEN** the side pane follows its local open preference and avoids modal focus containment

[Source](../../../internal/hub/web/static/session-ui.js) · [TestWorkbenchScripts](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-live.detail-docked","from":"hub-interface-live.dock-visible","to":"hub-interface-live.dock-visible","actor":"member","event":"toggle-details","outcome":"docked","stay":"The same content can switch responsive modes without discarding input.","expect":{"docked_preference_stored":true,"modal_focus_containment":false},"source":["code:internal/hub/web/static/session-ui.js"],"paths":["internal/hub/web/static/minion.css","internal/hub/web/templates/session.html"],"test":"internal/hub/web/workbench_test.go::TestWorkbenchScripts","via":["test"],"logs":[],"noLog":"The DOM fixture tests persistence and width transitions."} -->

#### Scenario: Pause the visible terminal screen and hold writes

- **WHEN** the operator pauses the screen view
- **THEN** the page freezes its displayed terminal content and disables writes while paused

[Source](../../../internal/hub/web/static/terminal-input.js) · [TestTerminalInputScriptLiveRefresh](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-interface-live.pause-screen","from":"hub-interface-live.dock-visible","to":"hub-interface-live.screen-paused","actor":"member","event":"pause-view","outcome":"paused","expect":{"screen_frozen":true,"writes_enabled":false},"source":["code:internal/hub/web/static/terminal-input.js"],"paths":["internal/hub/web/templates/session.html"],"test":"internal/hub/web/page_session_test.go::TestTerminalInputScriptLiveRefresh","via":["test"],"logs":[],"noLog":"The DOM fixture tries writes while paused and inspects the screen state."} -->

#### Scenario: Use only a fresh current screen before restoring controls

- **WHEN** the operator resumes or reopens the session view while an earlier screen read is unresolved
- **THEN** the old or previous-resume result cannot re-enable writes. A successful current read is required to restore the permitted controls

[Source](../../../internal/hub/web/static/terminal-input.js) · [TestTerminalInputScriptLiveRefresh](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-interface-live.resume-screen","from":"hub-interface-live.screen-paused","to":"hub-interface-live.dock-visible","actor":"member","event":"resume-view","outcome":"validated","expect":{"earlier_response_unlocks":false,"current_read_required":true},"source":["code:internal/hub/web/static/terminal-input.js"],"paths":["internal/hub/web/static/frame-child.js","internal/hub/web/page_session.go"],"test":"internal/hub/web/page_session_test.go::TestTerminalInputScriptLiveRefresh","via":["test"],"logs":[],"noLog":"The DOM fixture delivers stale and current requests in different orders."} -->

#### Scenario: Forward named keys only from the focused keyboard box

- **WHEN** an operator uses the explicit remote keyboard surface in the permitted active session
- **THEN** each eligible press sends its named key through the selected control. Keys typed elsewhere, repeated held presses and paused states are not queued or forwarded

[Source](../../../internal/hub/web/static/terminal-input.js) · [TestTerminalInputScriptLiveRefresh](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-interface-live.remote-keys-focus","from":"hub-interface-live.dock-visible","to":"hub-interface-live.dock-visible","actor":"member","event":"press-remote-key","outcome":"focus-scoped","stay":"The operator can leave the keyboard surface and resume ordinary local keyboard use.","expect":{"global_keys_forwarded":false,"duplicate_held_keys_sent":0,"unfocused_keys_sent":0},"source":["code:internal/hub/web/static/terminal-input.js"],"paths":["internal/hub/web/templates/session.html"],"test":"internal/hub/web/page_session_test.go::TestTerminalInputScriptLiveRefresh","via":["test"],"logs":[],"noLog":"The fixture varies focus, held keys and paused state."} -->

#### Scenario: Keep a newer answer draft when an earlier dialog result arrives

- **WHEN** a late refusal for dialog A arrives after the view has switched to dialog B
- **THEN** the browser keeps dialog B’s current reviewed choice and unsent typed input intact

[Source](../../../internal/hub/web/static/terminal-input.js) · [TestTerminalInputScriptLiveRefresh](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-interface-live.stale-dialog","from":"hub-interface-live.dock-visible","to":"hub-interface-live.dock-visible","actor":"member","event":"settle-dialog","outcome":"earlier-ignored","stay":"The operator can still review and answer the current dialog.","expect":{"new_dialog_cleared":false,"unrelated_input_resubmitted":false},"source":["code:internal/hub/web/static/terminal-input.js"],"paths":["internal/hub/web/static/session-ui.js","internal/hub/web/templates/session.html"],"test":"internal/hub/web/page_session_test.go::TestTerminalInputScriptLiveRefresh","via":["test"],"logs":[],"noLog":"The DOM probe submits dialog A then types into dialog B before settlement."} -->

#### Scenario: Retain the exact unresolved input beside newer edits

- **WHEN** a write loses its acknowledgment while the operator later edits the same composer
- **THEN** the browser keeps the unresolved submitted payload separately and preserves the newer draft until explicitly resolved

[Source](../../../internal/hub/web/static/terminal-input.js) · [TestTerminalInputScriptLiveRefresh](../../../internal/hub/web/page_session_test.go)

<!-- transition {"id":"hub-interface-live.unknown-edit","from":"hub-interface-live.dock-visible","to":"hub-interface-live.dock-visible","actor":"member","event":"settle-write","outcome":"unknown-preserved","stay":"The explicit unresolved entry can be dismissed or reviewed.","expect":{"original_payload_kept":true,"later_draft_kept":true,"write_replayed":false},"source":["code:internal/hub/web/static/terminal-input.js"],"paths":["internal/hub/web/static/shell.js","internal/hub/web/templates/session.html"],"test":"internal/hub/web/page_session_test.go::TestTerminalInputScriptLiveRefresh","via":["test"],"logs":[],"noLog":"The DOM fixture compares the saved submitted value with the later edit."} -->

#### Scenario: Scope an unasked-send preference to this browser and chosen target

- **WHEN** an operator enables sending without asking for one session or its entire Worker on this browser
- **THEN** the browser uses its chosen Worker or session scope for the applicable request controls. A transient visit-only choice ends when the view is suspended

[Source](../../../internal/hub/web/static/send-unasked.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-live.local-force-preference","from":"hub-interface-live.dock-visible","to":"hub-interface-live.dock-visible","actor":"member","event":"set-send-preference","outcome":"local","stay":"The operator can reverse the local preference without changing Hub permissions.","expect":{"preference_persisted_server_side":false,"browser_target_scoped":true,"visit_permission_survives_suspend":false},"source":["code:internal/hub/web/static/send-unasked.js"],"paths":["internal/hub/web/templates/session.html","internal/hub/web/templates/worker.html"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The source defines opt-in namespaces and visit reset. Browser storage behavior is a manual probe."} -->
