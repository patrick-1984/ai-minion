# Hub Browser Status and Supplementary Views Specification

## Purpose

Auxiliary browser panels display information that is current for the chosen resource and keep row-level actions separate from their surrounding UI.

## Requirements

### Requirement: Keep supplemental views and refresh indicators accurate

Supplementary views SHALL use the selected resource’s readback and preserve distinct loading, no-change and failed states.

#### Scenario: Poll the selected app job when the page is visible

- **WHEN** a Worker’s browser panel displays an active installation and the page is visible
- **THEN** the browser polls by that job ID. An unchanged response preserves the display and a failed poll backs off

[Source](../../../internal/hub/web/static/apps-poll.js) · [TestAppsPollScript](../../../internal/hub/web/page_worker_apps_test.go)

<!-- transition {"id":"hub-interface-feedback.app-poll","from":"hub.online","to":"hub-interface-feedback.app-job-viewed","actor":"member","event":"observe-job","outcome":"selected","entry":true,"end":true,"expect":{"selected_job_id_used":true,"hidden_page_polls":false,"failure_backoff":true},"source":["code:internal/hub/web/static/apps-poll.js"],"paths":["internal/hub/web/templates/worker_apps.html","internal/hub/web/page_worker_apps.go"],"test":"internal/hub/web/page_worker_apps_test.go::TestAppsPollScript","via":["test"],"logs":[],"noLog":"The DOM fixture checks polling, unchanged responses, visibility and backoff."} -->

#### Scenario: Keep a full audit timestamp when changing the input mode

- **WHEN** the user switches between a calendar date and a timestamp in the audit filter
- **THEN** the browser preserves a value that does not fit the calendar-date input by keeping the text field available

[Source](../../../internal/hub/web/static/ui-extras.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-feedback.date-mode","from":"hub.signed-in","to":"hub-interface-feedback.audit-filter-viewed","actor":"administrator","event":"change-date-mode","outcome":"preserved","entry":true,"end":true,"expect":{"timestamp_truncated_on_mode_switch":false},"source":["code:internal/hub/web/static/ui-extras.js"],"paths":["internal/hub/web/templates/audit.html","internal/hub/web/page_audit.go"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The mode guard is present in the browser script. Calendar implementation details require browser validation."} -->

#### Scenario: Show an absolute time and its local relative age

- **WHEN** the page includes a valid timestamp with an explicit timezone
- **THEN** the browser can show a relative label while preserving the original precise UTC time in its readable label. A value with no explicit timezone is left unguessed

[Source](../../../internal/hub/web/static/ui-extras.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-feedback.relative-time","from":"hub.signed-in","to":"hub-interface-feedback.timestamp-described","actor":"member","event":"read-time","outcome":"relative","entry":true,"end":true,"expect":{"explicit_timezone_required":true,"subsecond_precision_retained":true},"source":["code:internal/hub/web/static/ui-extras.js"],"paths":["internal/hub/web/templates/layout.html"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The timestamp parser and formatting are source-backed. Browser presentation is a manual probe."} -->

#### Scenario: Preserve complete long values when the user expands a row field

- **WHEN** the browser shortens a long field for display in a table
- **THEN** the user can focus or explicitly expand the field to see its complete text, while links and controls inside it retain their own actions

[Source](../../../internal/hub/web/static/ui-extras.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-feedback.reading-hints","from":"hub.signed-in","to":"hub-interface-feedback.long-value-open","actor":"member","event":"expand-field","outcome":"expanded","entry":true,"end":true,"expect":{"complete_text_available":true,"nested_control_intercepted":false},"source":["code:internal/hub/web/static/ui-extras.js"],"paths":["internal/hub/web/static/minion.css","internal/hub/web/templates/layout.html"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The script and CSS define expansion with keyboard and focus. A native browser probe remains open."} -->
