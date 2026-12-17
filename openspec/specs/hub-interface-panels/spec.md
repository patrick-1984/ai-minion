# Hub Browser Workspace Panels Specification

## Purpose

Workspace panels render current selection, progress and scoped outcomes for conversation, file and sharing actions. Installer command presentation stays tied to the selected platform and verified availability.

## Requirements

### Requirement: Preserve the reader’s conversation position when refreshing

The conversation panel SHALL preserve the reader’s scroll position when they are reading earlier turns. It SHALL coalesce reads and reject responses from an earlier suspended view.

#### Scenario: Follow the latest conversation only while the reader is at the bottom

- **WHEN** new turns arrive while the user is at the latest turn or has scrolled upward
- **THEN** the panel follows only the bottom view. Else it keeps the reader’s place and offers a polite unread count and jump control

[Source](../../../internal/hub/web/static/pipe-chat.js) · [TestPipeChatScript](../../../internal/hub/web/page_pipe_test.go)

<!-- transition {"id":"hub-interface-panels.pipe-follow","from":"session.selected","to":"hub-interface-panels.conversation-visible","actor":"member","event":"read-conversation","outcome":"position-preserved","entry":true,"expect":{"nonbottom_scroll_preserved":true,"unread_jump_available":true,"focus_taken":false},"source":["code:internal/hub/web/static/pipe-chat.js"],"paths":["internal/hub/web/templates/_pipe_panel.html","internal/hub/web/page_pipe.go"],"test":"internal/hub/web/page_pipe_test.go::TestPipeChatScript","via":["test"],"logs":[],"noLog":"The JS fixture varies scroll position when the response arrives."} -->

#### Scenario: Drop late conversation reads from a hidden view

- **WHEN** a conversation read starts, then its view is suspended before the response returns
- **THEN** the response cannot replace the retained display and no additional read runs while it is suspended. Resume requests fresh visible turns

[Source](../../../internal/hub/web/static/pipe-chat.js) · [TestPipeChatScript](../../../internal/hub/web/page_pipe_test.go)

<!-- transition {"id":"hub-interface-panels.pipe-hidden","from":"hub-interface-panels.conversation-visible","to":"hub-interface-panels.conversation-visible","actor":"member","event":"refresh-conversation","outcome":"fresh-only","stay":"The resumed conversation remains eligible for later scoped updates.","expect":{"hidden_response_applied":false,"refresh_on_resume":true},"source":["code:internal/hub/web/static/pipe-chat.js"],"paths":["internal/hub/web/static/terminal-input.js"],"test":"internal/hub/web/page_pipe_test.go::TestPipeChatScript","via":["test"],"logs":[],"noLog":"The JS fixture resolves reads across suspension and reopening."} -->

### Requirement: Keep transfer and sharing controls tied to the selected session

Browser file and sharing actions SHALL preserve their selected scope and present their actual result without disclosing relay credentials.

#### Scenario: Admit a file download and use its issued data leg

- **WHEN** an authorized user chooses Download for a file in the session Files pane
- **THEN** the page admits the file pull and connects to the returned data leg. Relay credentials travel in the required request header rather than in a navigation URL

[Source](../../../internal/hub/web/page_session_files.go) · [TestFilesPullAdmitsAndAnswersTheLeg](../../../internal/hub/web/page_session_files_test.go)

<!-- transition {"id":"hub-interface-panels.file-download","from":"session.selected","to":"hub-interface-panels.file-downloading","actor":"member","event":"download-file","outcome":"admitted","entry":true,"expect":{"direction":"pull","leg_not_in_query":true},"source":["code:internal/hub/web/page_session_files.go","web:POST /s/{worker}/{session}/files/pull"],"paths":["internal/hub/web/static/session-files.js","internal/hub/web/templates/_session_files.html"],"test":"internal/hub/web/page_session_files_test.go::TestFilesPullAdmitsAndAnswersTheLeg","via":["test"],"logs":[],"noLog":"The route test verifies the returned admission. The browser header use is anchored in the script."} -->

#### Scenario: Offer an eligible resume for an interrupted individual file

- **WHEN** the browser was downloading one file and its source provides a valid resumable response
- **THEN** the download attempts to continue only with a matching range and validator and presents failure when that evidence no longer matches

[Source](../../../internal/hub/web/static/session-files.js) · [TestFilesResumeOfASingleFileWithRangeAndIfRange](../../../test/e2e/files_resume_revoke_unix_test.go)

<!-- transition {"id":"hub-interface-panels.file-resume","from":"hub-interface-panels.file-downloading","to":"hub-interface-panels.file-settled","actor":"member","event":"resume-download","outcome":"validated","end":true,"expect":{"range_validator_required":true},"source":["code:internal/hub/web/static/session-files.js"],"paths":["internal/hub/files/relay.go","internal/hub/web/templates/_session_files.html"],"test":"test/e2e/files_resume_revoke_unix_test.go::TestFilesResumeOfASingleFileWithRangeAndIfRange","via":["test"],"logs":[],"noLog":"The transfer fixture proves range handling. Browser save-picker behavior is a separate manual probe."} -->

#### Scenario: Keep share mode aligned with the selected set

- **WHEN** the user clears all session choices in the Worker sharing panel or selects one or more sessions
- **THEN** the client represents an empty selection as None and a nonempty selection as Select, and shows the number selected before saving

[Source](../../../internal/hub/web/static/share-bulk.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-panels.share-selection","from":"hub.online","to":"hub-interface-panels.share-edited","actor":"member","event":"edit-share-set","outcome":"mode-synced","entry":true,"end":true,"expect":{"empty_mode":"none","nonempty_mode":"select","selected_count_visible":true},"source":["code:internal/hub/web/static/share-bulk.js"],"paths":["internal/hub/web/static/ui-extras.js","internal/hub/web/templates/share.html","internal/hub/web/page_share.go"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The script and template define the selection rules. Browser dispatch and form-save interaction remain a manual probe."} -->

#### Scenario: Choose a Worker or session from the current breadcrumb scope

- **WHEN** the user opens the breadcrumb switcher in a full session view and begins typing
- **THEN** the switcher filters eligible named targets, supports keyboard selection and opens the actual chosen link without issuing a terminal write

[Source](../../../internal/hub/web/page_session_crumbs.go) · [TestWorkbenchScripts](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-panels.switcher","from":"session.selected","to":"hub-interface-panels.switcher-used","actor":"member","event":"switch-target","outcome":"navigated","end":true,"expect":{"filtering_available":true,"keyboard_opens_selected_target":true,"terminal_write":false},"source":["code:internal/hub/web/page_session_crumbs.go"],"paths":["internal/hub/web/static/session-ui.js","internal/hub/web/templates/layout.html"],"test":"internal/hub/web/workbench_test.go::TestWorkbenchScripts","via":["test"],"logs":[],"noLog":"The DOM fixture checks entry filtering, arrow keys and navigation result."} -->

### Requirement: Present only supported setup command paths

The onboarding view SHALL expose the current setup choices for the selected platform. It SHALL retain unverified release states and keep a complete command available when its display is folded.

#### Scenario: Prefer the currently verified one-line Worker installer

- **WHEN** the authenticated Add worker page has current verified installer evidence
- **THEN** the verified command is offered with a complete copy value and the applicable setup choices for this platform

[Source](../../../internal/hub/web/page_addworker.go) · [TestAddWorkerShowsTheVerifiedOneLinerAtTheTop](../../../internal/hub/web/page_addworker_oneliner_test.go)

<!-- transition {"id":"hub-interface-panels.installer-command","from":"hub.signed-in","to":"hub-interface-panels.setup-commands","actor":"member","event":"view-install","outcome":"verified","entry":true,"requires":["verified","manual-only"],"expect":{"verified_command_prioritized":true},"source":["code:internal/hub/web/page_addworker.go"],"paths":["internal/hub/web/installer.go","internal/hub/web/fold.go","internal/hub/web/templates/addworker.html"],"test":"internal/hub/web/page_addworker_oneliner_test.go::TestAddWorkerShowsTheVerifiedOneLinerAtTheTop","via":["test"],"logs":[],"noLog":"The render fixture checks the available command and placement."} -->

#### Scenario: Use explicit manual commands without verified installer availability

- **WHEN** the Add worker page has no currently usable verified installer record
- **THEN** the page retains the applicable manual commands and does not present an unverified one-line installer as verified

[Source](../../../internal/hub/web/page_addworker.go) · [TestAddWorkerWithoutAKnownInstallerShowsTheManualCommands](../../../internal/hub/web/page_addworker_oneliner_test.go)

<!-- transition {"id":"hub-interface-panels.installer-manual","from":"hub.signed-in","to":"hub-interface-panels.setup-commands","actor":"member","event":"view-install","outcome":"manual-only","expect":{"verified_installer_shown":false,"manual_commands_available":true},"source":["code:internal/hub/web/page_addworker.go"],"paths":["internal/hub/web/installer.go","internal/hub/web/templates/addworker.html"],"test":"internal/hub/web/page_addworker_oneliner_test.go::TestAddWorkerWithoutAKnownInstallerShowsTheManualCommands","via":["test"],"logs":[],"noLog":"The fixture removes the verified build and checks the rendered fallback."} -->

#### Scenario: Keep a long setup command complete and copyable

- **WHEN** the full setup command is too long to show as an ordinary compact one-liner
- **THEN** the page offers a folded presentation while keeping an explicit copy action for the complete command

[Source](../../../internal/hub/web/fold.go) · [TestAddWorkerFoldsLongCommandsAndKeepsCopyVisible](../../../internal/hub/web/page_addworker_oneliner_test.go)

<!-- transition {"id":"hub-interface-panels.fold-command","from":"hub-interface-panels.setup-commands","to":"hub-interface-panels.command-presented","actor":"member","event":"view-command","outcome":"copy-ready","end":true,"expect":{"copy_control_visible":true,"command_truncated_in_copy":false},"source":["code:internal/hub/web/fold.go"],"paths":["internal/hub/web/templates/addworker.html","internal/hub/web/static/ui-extras.js"],"test":"internal/hub/web/page_addworker_oneliner_test.go::TestAddWorkerFoldsLongCommandsAndKeepsCopyVisible","via":["test"],"logs":[],"noLog":"The render test checks both the folded view and the full copy value."} -->

#### Scenario: Preserve the selected Worker name when opening browser preregistration

- **WHEN** the user supplies a Worker name and follows an eligible preregistration link
- **THEN** the same name is transferred to that intended link, and an empty value leaves the original destination intact

[Source](../../../internal/hub/web/static/ui-extras.js) · [TestPreRegistrationLinksCarryTheName](../../../internal/hub/web/page_preregister_test.go)

<!-- transition {"id":"hub-interface-panels.name-link","from":"hub-interface-panels.setup-commands","to":"hub-interface-panels.preregister-link-ready","actor":"member","event":"select-preregister","outcome":"named","end":true,"expect":{"entered_name_preserved":true,"empty_name_forces_value":false},"source":["code:internal/hub/web/static/ui-extras.js"],"paths":["internal/hub/web/page_addworker.go","internal/hub/web/templates/addworker.html"],"test":"internal/hub/web/page_preregister_test.go::TestPreRegistrationLinksCarryTheName","via":["test"],"logs":[],"noLog":"The JS fixture checks the composed preregistration URLs."} -->
