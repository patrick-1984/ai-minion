# Hub Browser Access Views Specification

## Purpose

The Access browser page combines Worker settings, grant management, reachability and explanations under the current authority. Its display controls keep the chosen grant and revision attached across filtering and refresh.

## Requirements

### Requirement: Present current Access controls without confusing visible and eligible choices

The browser SHALL use the server’s delivered scope. Filtered or stale controls SHALL not silently change the intended set of grants or act on a different row.

#### Scenario: Open the unified Access sections and retire former page choices

- **WHEN** a signed-in member follows the Access navigation or a former Access address
- **THEN** the current Access page presents Workers, Grants, the reachability matrix and Why, and former addresses lead to their matching current sections

[Source](../../../internal/hub/web/page_access.go) · [TestAccessPageOldAddressesRedirect](../../../internal/hub/web/page_access_one_test.go)

<!-- transition {"id":"hub-interface-access.access-current","from":"hub.signed-in","to":"hub-interface-access.access-page","actor":"member","event":"open-access","outcome":"current","entry":true,"expect":{"old_addresses_redirect":true,"current_access_page_used":true},"source":["code:internal/hub/web/page_access.go"],"paths":["internal/hub/web/templates/access.html","internal/hub/web/templates/_access_workers.html","internal/hub/web/templates/_access_grants.html","internal/hub/web/templates/_access_why.html"],"test":"internal/hub/web/page_access_one_test.go::TestAccessPageOldAddressesRedirect","via":["test"],"logs":[],"noLog":"The route test checks the actual redirect destinations."} -->

#### Scenario: Refresh the matrix on the explicit relevant action

- **WHEN** the user filters or reads the displayed matrix, then explicitly requests Refresh
- **THEN** only the Refresh control fetches the matrix fragment. Updated pair states are compared with the displayed matrix, and the typed filter is preserved

[Source](../../../internal/hub/web/static/access.js) · [TestAccessPageRefreshOnlyFromTheButton](../../../internal/hub/web/page_access_test.go)

<!-- transition {"id":"hub-interface-access.refresh-matrix","from":"hub-interface-access.access-page","to":"hub-interface-access.access-page","actor":"member","event":"refresh-matrix","outcome":"explicit","stay":"The current matrix can be filtered, compared or refreshed again.","expect":{"matrix_get_triggers":1,"typed_filter_preserved":true,"persistent_matrix_storage":false},"source":["code:internal/hub/web/static/access.js"],"paths":["internal/hub/web/templates/access.html","internal/hub/web/page_access.go"],"test":"internal/hub/web/page_access_test.go::TestAccessPageRefreshOnlyFromTheButton","via":["test"],"logs":[],"noLog":"The test checks actual request hooks and static script contracts."} -->

#### Scenario: Carry the chosen Worker group state through refresh and CSV

- **WHEN** the viewer collapses one Worker group in the reachability matrix
- **THEN** that group shows its aggregate and its collapsed state travels with the matrix refresh and CSV links. Other eligible groups remain independent

[Source](../../../internal/hub/web/page_access.go) · [TestAccessPageCollapsesWorkerGroups](../../../internal/hub/web/page_access_test.go)

<!-- transition {"id":"hub-interface-access.collapse-groups","from":"hub-interface-access.access-page","to":"hub-interface-access.access-page","actor":"member","event":"toggle-group","outcome":"collapsed","stay":"The same group can be opened again by its own accessible toggle.","expect":{"selected_group_collapsed":true,"other_groups_preserved":true,"refresh_query_matches_view":true},"source":["code:internal/hub/web/page_access.go"],"paths":["internal/hub/web/templates/access.html","internal/hub/web/static/access.js","internal/hub/web/static/access-matrix2.css"],"test":"internal/hub/web/page_access_test.go::TestAccessPageCollapsesWorkerGroups","via":["test"],"logs":[],"noLog":"The page fixture compares links, references and rendered group state."} -->

#### Scenario: Keep the Add Access form usable with or without a modal

- **WHEN** the viewer opens the current Add Access form
- **THEN** the interactive browser can move the same form into a dialog. Where native modal support is absent, the inline form remains usable

[Source](../../../internal/hub/web/static/access-grants.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-access.add-dialog","from":"hub-interface-access.access-page","to":"hub-interface-access.grant-form","actor":"member","event":"open-add","outcome":"shown","expect":{"one_form":true,"inline_form_exists":true},"source":["code:internal/hub/web/static/access-grants.js"],"paths":["internal/hub/web/templates/_access_grants.html","internal/hub/web/page_access.go","internal/hub/web/page_access_grants.go"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The form and modal fallback are source-backed. Native dialog behavior remains a browser probe."} -->

#### Scenario: Present only supplemental controls matching the selected grant scope

- **WHEN** a viewer chooses a source, level and target for a grant
- **THEN** the client disables incompatible controls and clears their submitted values. It exposes app installation only for an eligible Control selection on Android targets

[Source](../../../internal/hub/web/static/access-grants.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-access.conditional-permission","from":"hub-interface-access.grant-form","to":"hub-interface-access.grant-form","actor":"member","event":"choose-grant","outcome":"bounded","stay":"The selected form can be adjusted before submitting to the authoritative Hub validation.","expect":{"incompatible_control_submitted":false,"install_target_class_checked":true},"source":["code:internal/hub/web/static/access-grants.js"],"paths":["internal/hub/web/templates/_access_grants.html","internal/hub/web/templates/_grant_row.html","internal/hub/web/page_files_grants.go"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The source defines field gating and disabled control handling. Mode interleaving needs a browser probe."} -->

#### Scenario: Hold the row’s actions after a write whose readback failed

- **WHEN** the Hub sends a grant change but its subsequent current list read fails
- **THEN** the browser keeps that row in view, exposes the unconfirmed result and disables the same row’s actions until a successful reload

[Source](../../../internal/hub/web/page_access_grants.go) · [TestAccessGrantFailedReadbackKeepsTheRow](../../../internal/hub/web/page_access_grants_test.go)

<!-- transition {"id":"hub-interface-access.failed-readback","from":"hub-interface-access.access-page","to":"hub-interface-access.grant-held","actor":"member","event":"settle-grant-row","outcome":"unconfirmed","expect":{"row_replaced_on_failure":false,"reload_available":true,"held_row_identity":"current-grant-id"},"source":["code:internal/hub/web/page_access_grants.go"],"paths":["internal/hub/web/static/access-grants.js","internal/hub/web/templates/_grant_row.html"],"test":"internal/hub/web/page_access_grants_test.go::TestAccessGrantFailedReadbackKeepsTheRow","via":["test"],"logs":[],"noLog":"The test checks the exact retarget and event for the unconfirmed grant."} -->

#### Scenario: Reload the list before exposing refreshed grant actions

- **WHEN** the viewer requests a list reload after a grant result could not be confirmed
- **THEN** the browser makes its normal current list request and disables in-flight row actions until that refresh settles

[Source](../../../internal/hub/web/static/access-grants.js) · [TestAccessGrantFailedReadbackKeepsTheRow](../../../internal/hub/web/page_access_grants_test.go)

<!-- transition {"id":"hub-interface-access.grant-reload","from":"hub-interface-access.grant-held","to":"hub-interface-access.access-page","actor":"member","event":"reload-grants","outcome":"requested","expect":{"reload_action_present":true,"row_actions_available_mid_swap":false},"source":["code:internal/hub/web/static/access-grants.js"],"paths":["internal/hub/web/templates/_access_grants.html","internal/hub/web/page_access_grants.go"],"test":"internal/hub/web/page_access_grants_test.go::TestAccessGrantFailedReadbackKeepsTheRow","via":["test"],"logs":[],"noLog":"The test checks the reload affordance and browser source guards."} -->

#### Scenario: Refuse a queued Tie All when its selected grants are no longer in scope

- **WHEN** the user starts Tie All and an intervening filter hides one of the selected grant rows before dispatch
- **THEN** the queued request is prevented instead of applying an invisible subset or hidden grant

[Source](../../../internal/hub/web/static/access-grants.js) · [TestAccessGrantFailedReadbackKeepsTheRow](../../../internal/hub/web/page_access_grants_test.go)

<!-- transition {"id":"hub-interface-access.filtered-tie","from":"hub-interface-access.access-page","to":"hub-interface-access.grant-held","actor":"member","event":"tie-selection","outcome":"hidden-row","expect":{"filtered_request_dispatched":false},"source":["code:internal/hub/web/static/access-grants.js"],"paths":["internal/hub/web/templates/_grant_row.html","internal/hub/web/page_access_grants.go"],"test":"internal/hub/web/page_access_grants_test.go::TestAccessGrantFailedReadbackKeepsTheRow","via":["test"],"logs":[],"noLog":"The test inspects the exact before-request check for hidden grant rows."} -->

### Requirement: Tell a Worker without sessions from a Worker that shares none

The Access page SHALL describe an online Worker whose share rule includes new sessions, that lists no session and that has no pending share restriction as having no session yet, with the instruction to start one, and SHALL keep the wording "shares no session" for a Worker whose rule excludes its sessions.

#### Scenario: A freshly joined Worker has no session yet

- **WHEN** the Access page lists an online Worker that shares every session and has none running
- **THEN** its row, its warning and the grant pickers say that it has no session yet and that New session on its Worker page starts one.

[Source](../../../internal/hub/web/templates/_access_workers.html) · [TestAccessPageWorkersSection](../../../internal/hub/web/page_access_one_test.go)

<!-- transition {"id":"hub-interface-access.no-session-yet","from":"hub-interface-access.access-page","to":"hub-interface-access.access-page","actor":"member","event":"read-empty-worker","outcome":"explained","stay":"The page only describes the Worker; nothing is changed.","expect":{"says_no_session_yet":true,"says_shares_no_session":false},"source":["code:internal/hub/web/templates/_access_workers.html"],"paths":["internal/hub/api/h_access.go","internal/hub/web/page_access_grants.go"],"test":"internal/hub/web/page_access_one_test.go::TestAccessPageWorkersSection","via":["test"],"logs":[],"noLog":"A rendered page; the test reads its text."} -->

#### Scenario: A pending share restriction is not reported as no session

- **WHEN** an online Worker that shares every session lists none while a share restriction of that Worker is still pending
- **THEN** the access facts do not report it as having no session yet, since its sessions may be hidden rather than absent.

[Source](../../../internal/hub/api/h_access.go) · [TestAccessMatrixNoSessionsWaitsForPendingShare](../../../internal/hub/api/h_access_test.go)

<!-- transition {"id":"hub-interface-access.no-session-pending-share","from":"hub-interface-access.access-page","to":"hub-interface-access.access-page","actor":"member","event":"read-worker-pending-share","outcome":"explained","stay":"The page only describes the Worker; nothing is changed.","expect":{"noSessionsWithoutPending":true,"noSessionsWithPending":false},"source":["code:internal/hub/api/h_access.go"],"paths":["internal/hub/web/page_access_grants.go"],"test":"internal/hub/api/h_access_test.go::TestAccessMatrixNoSessionsWaitsForPendingShare","via":["test"],"logs":[],"noLog":"The test reads the computed access facts."} -->
