# Hub Browser Shell and Navigation Specification

## Purpose

The Hub renders a role-scoped browser shell with keyboard navigation, local presentation preferences and explicit fallbacks for its compact and anonymous pages.

## Requirements

### Requirement: Render accessible navigation from current session scope

The browser shell SHALL preserve real links and navigation landmarks. It SHALL show the destinations supplied for the effective signed-in role while the server independently checks requests.

#### Scenario: Render matching navigation groups for the current role

- **WHEN** a signed-in member or administrator loads the Hub shell
- **THEN** Workspace and Access destinations use the session’s rendered navigation roles, and the Administration group appears for the administrator role. Delegated views still require authorization for each destination

[Source](../../../internal/hub/web/templates/layout.html) · [TestNavigationGroupsFollowTheRoleAndKeepEveryDestination](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-shell.nav-role","from":"hub.signed-in","to":"hub-interface-shell.shell-visible","actor":"member","event":"load-shell","outcome":"scoped","entry":true,"expect":{"scoped_nav":true,"native_links":true},"source":["code:internal/hub/web/templates/layout.html"],"paths":["internal/hub/web/layout.go","internal/hub/web/web.go"],"test":"internal/hub/web/workbench_test.go::TestNavigationGroupsFollowTheRoleAndKeepEveryDestination","via":["test"],"logs":[],"noLog":"The test checks the rendered role-specific links and groups."} -->

#### Scenario: Keep direct page authorization when navigation hides it

- **WHEN** a regular member enters an administrator page address directly
- **THEN** the server checks authorization independently of the visible menu and denies the request

[Source](../../../internal/hub/web/web.go) · [TestHiddenNavigationIsNotTheBoundary](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-shell.nav-direct-refusal","from":"hub-interface-shell.shell-visible","to":"hub-interface-shell.page-denied","actor":"member","event":"open-admin","outcome":"denied","end":true,"expect":{"administrator_page_rendered":false},"source":["code:internal/hub/web/web.go"],"paths":["internal/hub/web/layout.go","internal/hub/web/templates/layout.html"],"test":"internal/hub/web/workbench_test.go::TestHiddenNavigationIsNotTheBoundary","via":["test"],"logs":[],"noLog":"The test checks both link absence and a direct request."} -->

#### Scenario: Open the narrow navigation rail as a keyboard-contained menu

- **WHEN** a signed-in user opens Menu in the narrow shell
- **THEN** focus enters the rail and stays inside it while it is open. Escape or Close closes it and restores focus to the opener

[Source](../../../internal/hub/web/static/shell.js) · [TestWorkbenchScripts](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-shell.menu","from":"hub-interface-shell.shell-visible","to":"hub-interface-shell.menu-open","actor":"member","event":"open-menu","outcome":"focused","expect":{"expanded":true,"focus_contained":true,"restores_opener":true},"source":["code:internal/hub/web/static/shell.js"],"paths":["internal/hub/web/templates/layout.html","internal/hub/web/static/minion.css"],"test":"internal/hub/web/workbench_test.go::TestWorkbenchScripts","via":["test"],"logs":[],"noLog":"The DOM fixture drives Menu, Tab, Escape and focus restoration."} -->

#### Scenario: Return from Menu without stealing an open dialog’s Escape

- **WHEN** the navigation rail and a local dialog are open and the user presses Escape
- **THEN** the dialog gets the first Escape. Menu dismissal later returns focus to its opening control

[Source](../../../internal/hub/web/static/shell.js) · [TestWorkbenchScripts](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-shell.menu-close","from":"hub-interface-shell.menu-open","to":"hub-interface-shell.shell-visible","actor":"member","event":"close-menu","outcome":"dismissed","expect":{"escape_closes_top_dialog_first":true,"restore_menu_focus":true},"source":["code:internal/hub/web/static/shell.js"],"paths":["internal/hub/web/templates/layout.html"],"test":"internal/hub/web/workbench_test.go::TestWorkbenchScripts","via":["test"],"logs":[],"noLog":"The DOM fixture checks Escape ordering."} -->

#### Scenario: Keep focus on the active input during page navigation

- **WHEN** navigation originates inside the Hub or loads a compact session frame
- **THEN** a full page can focus its main heading when appropriate. An autofocus field or a compact frame keeps the existing focus owner

[Source](../../../internal/hub/web/static/shell.js) · [TestWorkbenchScripts](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-shell.local-navigation","from":"hub-interface-shell.shell-visible","to":"hub-interface-shell.focus-restored","actor":"member","event":"navigate-page","outcome":"focused","end":true,"expect":{"compact_frame_takes_focus":false,"autofocus_preserved":true},"source":["code:internal/hub/web/static/shell.js"],"paths":["internal/hub/web/templates/layout.html"],"test":"internal/hub/web/workbench_test.go::TestWorkbenchScripts","via":["test"],"logs":[],"noLog":"The DOM fixture varies the referrer, autofocus and compact mode."} -->

#### Scenario: Search current navigation and visible page headings

- **WHEN** the user opens top search and enters a query
- **THEN** the result list uses the rendered navigation and visible named sections of this page. Arrow keys move through results and Enter opens the selected link

[Source](../../../internal/hub/web/static/ui-extras.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-shell.search-scope","from":"hub-interface-shell.shell-visible","to":"hub-interface-shell.shell-visible","actor":"member","event":"search","outcome":"opened-result","stay":"Escape or moving focus away closes the suggestions.","expect":{"uses_rendered_navigation":true,"hidden_sections_suggested":false,"arrow_selection_supported":true},"source":["code:internal/hub/web/static/ui-extras.js"],"paths":["internal/hub/web/templates/layout.html"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"Search interaction is present in the client script. Browser and keyboard execution remain a manual probe."} -->

#### Scenario: Respect editable fields and active dialogs when opening search

- **WHEN** a user presses the search shortcut while typing in an editable field or interacting with an open dialog
- **THEN** the slash shortcut leaves ordinary typing alone and search does not interrupt an active dialog or mobile rail

[Source](../../../internal/hub/web/static/ui-extras.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-shell.search-shortcut","from":"hub-interface-shell.shell-visible","to":"hub-interface-shell.shell-visible","actor":"member","event":"search-shortcut","outcome":"kept-local","stay":"The user may open search directly when it is available.","expect":{"slash_intercepts_editable":false,"opens_over_dialog":false},"source":["code:internal/hub/web/static/ui-extras.js"],"paths":["internal/hub/web/templates/layout.html"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The script checks its edit and modal guard. Keyboard execution remains a manual probe."} -->

### Requirement: Keep presentation preferences local and safe to compare

The shell SHALL apply available local theme preferences, keep real text legible in supported built-in themes, and serve its linked assets from the Hub origin.

#### Scenario: Apply Light, Dark or System without changing server state

- **WHEN** the user changes the theme in the shell or another document of the same origin updates it
- **THEN** the current and other live documents use the chosen display theme. System clears the explicit theme override

[Source](../../../internal/hub/web/static/theme.js) · [TestWorkbenchScripts](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-shell.theme","from":"hub-interface-shell.shell-visible","to":"hub-interface-shell.shell-visible","actor":"member","event":"choose-theme","outcome":"applied","stay":"Changing themes can be repeated while other settings remain intact.","expect":{"theme_scope":"browser","system_clears_override":true,"storage_event_updates_document":true},"source":["code:internal/hub/web/static/theme.js"],"paths":["internal/hub/web/static/shell.js","internal/hub/web/templates/layout.html"],"test":"internal/hub/web/workbench_test.go::TestWorkbenchScripts","via":["test"],"logs":[],"noLog":"The DOM fixtures check storage and document theme attributes."} -->

#### Scenario: Keep selected real text and action pairs readable in all built-in themes

- **WHEN** the light, dark or system dark stylesheet route applies to real text and danger-action roles
- **THEN** the verified theme colors meet the test’s text contrast thresholds

[Source](../../../internal/hub/web/static/minion.css) · [TestSolidDangerButtonTextHasContrastOnEveryThemeRoute](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-shell.contrast","from":"hub-interface-shell.shell-visible","to":"hub-interface-shell.theme-checked","actor":"member","event":"render-theme","outcome":"contrast-checked","end":true,"expect":{"theme_routes_pass_contrast":true},"source":["code:internal/hub/web/static/minion.css"],"paths":["internal/hub/web/templates/layout.html"],"test":"internal/hub/web/workbench_test.go::TestSolidDangerButtonTextHasContrastOnEveryThemeRoute","via":["test"],"logs":[],"noLog":"The CSS evaluator checks actual style tokens without rendering a browser."} -->

#### Scenario: Serve the shell assets locally under browser content policy

- **WHEN** the Hub renders one of its browser pages
- **THEN** the shell uses local linked assets and content policy instead of inline styles or a third-party asset origin

[Source](../../../internal/hub/web/web.go) · [TestNoPageUsesInlineStylesOrAThirdPartyOrigin](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-shell.asset-origin","from":"hub-interface-shell.shell-visible","to":"hub-interface-shell.asset-checked","actor":"member","event":"load-assets","outcome":"same-origin","end":true,"expect":{"third_party_asset_origin":false,"inline_styles":false},"source":["code:internal/hub/web/web.go"],"paths":["internal/hub/web/templates/layout.html","internal/hub/web/static/htmx.min.js","internal/hub/web/static/sse.js","internal/hub/web/static/favicon.svg"],"test":"internal/hub/web/workbench_test.go::TestNoPageUsesInlineStylesOrAThirdPartyOrigin","via":["test"],"logs":[],"noLog":"The rendered page source is checked for origin and inline styles."} -->

#### Scenario: Display the named Hub fingerprint and its copy control

- **WHEN** a signed-in user opens the Hub identity popover in the header
- **THEN** the Hub fingerprint is presented as trustworthy comparison text with an explicit copy affordance

[Source](../../../internal/hub/web/templates/layout.html) · [TestTopBarShowsTheHubWords](../../../internal/hub/web/page_trust_test.go)

<!-- transition {"id":"hub-interface-shell.fingerprint-copy","from":"hub-interface-shell.shell-visible","to":"hub-interface-shell.fingerprint-visible","actor":"member","event":"inspect-fingerprint","outcome":"shown","end":true,"expect":{"fingerprint_words_visible":true},"source":["code:internal/hub/web/templates/layout.html"],"paths":["internal/hub/web/layout.go","internal/hub/web/static/ui-extras.js"],"test":"internal/hub/web/page_trust_test.go::TestTopBarShowsTheHubWords","via":["test"],"logs":[],"noLog":"The page fixture checks the rendered fingerprint and associated markup."} -->

#### Scenario: Keep copyable values complete when clipboard access fails

- **WHEN** the user activates a copy control for a Hub value and clipboard mechanisms are unavailable
- **THEN** the browser selects the complete value and shows a manual-copy hint rather than presenting success

[Source](../../../internal/hub/web/static/ui-extras.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-shell.copy-fallback","from":"hub-interface-shell.shell-visible","to":"hub-interface-shell.shell-visible","actor":"member","event":"copy-value","outcome":"selection-fallback","stay":"The user can copy using the operating-system shortcut.","expect":{"full_value_selected":true,"copied_claimed_on_failure":false},"source":["code:internal/hub/web/static/ui-extras.js"],"paths":["internal/hub/web/templates/layout.html","internal/hub/web/page_invitations.go"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The browser fallback branches are source-backed and need a clipboard environment probe."} -->

### Requirement: Place the complete fingerprint in the navigation line

The signed-in header SHALL present the complete Hub fingerprint in its first navigation line while keeping it comparable, readable and copyable at narrow widths.

#### Scenario: Place the fingerprint before the theme control

- **WHEN** a member opens a full signed-in page with the Hub fingerprint
- **THEN** the first navigation line includes the complete words and the identity popover remains available. A narrow display may wrap words without truncating them

[Source](../../../internal/hub/web/templates/layout.html) · [TestTopBarShowsTheHubWords](../../../internal/hub/web/page_trust_test.go)

<!-- transition {"id":"hub-interface-shell.fingerprint-inline","from":"hub-interface-shell.shell-visible","to":"hub-interface-shell.shell-visible","actor":"member","event":"read-header-words","outcome":"complete","expect":{"fingerprintComplete":true,"copyAvailable":true},"source":["code:internal/hub/web/templates/layout.html"],"test":"internal/hub/web/page_trust_test.go::TestTopBarShowsTheHubWords","via":["test"],"logs":[],"paths":["internal/hub/web/static/minion.css"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Fit the comparison text at different widths

- **WHEN** the member resizes the navigation line
- **THEN** the key words are still available in full without an ellipsis, hidden text or a separate horizontal scroller

[Source](../../../internal/hub/web/static/minion.css) · [TestHubKeyWordsAreNeverCutOrHidden](../../../internal/hub/web/page_trust_test.go)

<!-- transition {"id":"hub-interface-shell.fingerprint-responsive","from":"hub-interface-shell.shell-visible","to":"hub-interface-shell.shell-visible","actor":"member","event":"resize-fingerprint","outcome":"no-truncation","expect":{"fingerprintClipped":false},"source":["code:internal/hub/web/static/minion.css"],"test":"internal/hub/web/page_trust_test.go::TestHubKeyWordsAreNeverCutOrHidden","via":["test"],"logs":[],"paths":["internal/hub/web/templates/layout.html"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->
