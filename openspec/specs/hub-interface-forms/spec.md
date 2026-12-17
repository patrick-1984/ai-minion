# Hub Browser Forms and Feedback Specification

## Purpose

The browser sends explicit same-origin forms for Hub operations. Each form presents its own failures and preserves the edit state until it receives evidence of a committed change.

## Requirements

### Requirement: Submit the intended form with request scope and repeat protection

The browser SHALL send the selected form’s data and current CSRF value to its same-origin Hub operation. Password fields and confirmation values SHALL be handled according to the form’s declared validation.

#### Scenario: Send the matching password form fields with the CSRF header

- **WHEN** the two password fields match in a browser password-change form
- **THEN** the script sends one JSON POST with the primary credentials, fresh request ID and CSRF header, omitting the duplicate password field

[Source](../../../internal/hub/web/static/forms.js) · [TestChangePasswordFormPayloadValidates](../../../internal/hub/web/web_test.go)

<!-- transition {"id":"hub-interface-forms.submit-password","from":"hub.signed-in","to":"hub-interface-forms.form-inflight","actor":"member","event":"submit-password","outcome":"submitted","entry":true,"requires":["submitted","mismatch"],"expect":{"method":"POST","request_id_kind":"uuidv7","csrf_header":true,"duplicate_confirmation_sent":false},"source":["code:internal/hub/web/static/forms.js"],"paths":["internal/hub/web/templates/change_password.html","internal/hub/web/web.go"],"test":"internal/hub/web/web_test.go::TestChangePasswordFormPayloadValidates","via":["test"],"logs":[],"noLog":"The script probe inspects the body and headers."} -->

#### Scenario: Focus a mismatched password confirmation without submitting

- **WHEN** the confirmation differs from the intended new password
- **THEN** the browser reports the mismatch and prevents sending the change

[Source](../../../internal/hub/web/static/forms.js) · [TestChangePasswordFormPayloadValidates](../../../internal/hub/web/web_test.go)

<!-- transition {"id":"hub-interface-forms.mismatch","from":"hub.signed-in","to":"hub-interface-forms.form-refused","actor":"member","event":"submit-password","outcome":"mismatch","end":true,"expect":{"password_change_sent":false},"source":["code:internal/hub/web/static/forms.js"],"paths":["internal/hub/web/static/ui-extras.js","internal/hub/web/templates/change_password.html"],"test":"internal/hub/web/web_test.go::TestChangePasswordFormPayloadValidates","via":["test"],"logs":[],"noLog":"The form fixture checks the validation failure before a request."} -->

#### Scenario: Expose a failed sign-out with the page still usable

- **WHEN** the browser sends sign-out and the Hub returns a failure
- **THEN** the shared error area reports the failure and the form can be tried again. The browser does not claim successful sign-out

[Source](../../../internal/hub/web/static/forms.js) · [TestFormsJSReportsFailedLogout](../../../internal/hub/web/web_test.go)

<!-- transition {"id":"hub-interface-forms.failed-logout","from":"hub.signed-in","to":"hub-interface-forms.form-inflight","actor":"member","event":"submit-sign-out","outcome":"submitted","expect":{"failure_visible":true,"success_navigation":false,"controls_reenabled":true},"source":["code:internal/hub/web/static/forms.js"],"paths":["internal/hub/web/templates/layout.html"],"test":"internal/hub/web/web_test.go::TestFormsJSReportsFailedLogout","via":["test"],"logs":[],"noLog":"The JS fixture inspects the recorded failed response."} -->

#### Scenario: Restore a busy action control after a failed browser request

- **WHEN** a form request fails, times out or is aborted
- **THEN** its busy feedback settles without replacing the original action label or control identity for the next legitimate attempt

[Source](../../../internal/hub/web/static/ui-extras.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-forms.settle","from":"hub-interface-forms.form-inflight","to":"hub-interface-forms.form-refused","actor":"member","event":"settle-form","outcome":"failed","expect":{"busy_remains_after_failure":false,"original_action_restored":true},"source":["code:internal/hub/web/static/ui-extras.js"],"paths":["internal/hub/web/static/forms.js"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The client registers failure settlements. Native browser timing remains a manual probe."} -->

#### Scenario: Mask an explicitly shown password before sending its form

- **WHEN** the user temporarily shows a password and then initiates form submission
- **THEN** the browser restores masked display before finishing submission processing so secret-clearing handlers can still recognize the field

[Source](../../../internal/hub/web/static/ui-extras.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-forms.mask-password","from":"hub.signed-in","to":"hub-interface-forms.form-masked","actor":"member","event":"submit-visible-password","outcome":"masked","end":true,"expect":{"field_type_on_submit":"password","clear_handler_preserved":true},"source":["code:internal/hub/web/static/ui-extras.js"],"paths":["internal/hub/web/static/identity.js","internal/hub/web/static/forms.js"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The source defines type reset before identity handlers. Rendering and event order remain a browser probe."} -->

#### Scenario: Present an explicit proxy confirmation after the targeted identity refusal

- **WHEN** the Hub returns a trusted proxy confirmation requirement on an identity form
- **THEN** the browser exposes the separate confirmation action for that form and does not send it until the operator explicitly chooses it

[Source](../../../internal/hub/web/static/identity.js) · [TestIdentityPageOffersTheTrustedProxyConfirmation](../../../internal/hub/web/page_identity_test.go)

<!-- transition {"id":"hub-interface-forms.identity-proxy","from":"hub.signed-in","to":"hub-interface-forms.identity-confirm","actor":"administrator","event":"operate-identity","outcome":"confirmation-offered","end":true,"expect":{"proxy_confirmation_explicit":true},"source":["code:internal/hub/web/static/identity.js"],"paths":["internal/hub/web/templates/identity.html","internal/hub/web/page_identity.go"],"test":"internal/hub/web/page_identity_test.go::TestIdentityPageOffersTheTrustedProxyConfirmation","via":["test"],"logs":[],"noLog":"The page and script fixture check the confirmation affordance and its operation parameter."} -->

### Requirement: Preserve edits and required choices during status updates

The browser SHALL keep local edits and real pending choices separate from replaceable results. It SHALL represent an idle session as paused and defer continuation to the user.

#### Scenario: Preserve the visible page when a background read reports idle expiry

- **WHEN** a background request returns the Hub’s idle-session indication
- **THEN** the shell preserves the page and adds one Continue control without automatically resending the prior form

[Source](../../../internal/hub/web/static/forms.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-forms.idle","from":"hub-interface-forms.form-inflight","to":"hub-interface-forms.idle-paused","actor":"member","event":"settle-form","outcome":"idle","requires":["idle","failed"],"expect":{"page_replaced":false,"automatic_replay":false,"continue_offered":true},"source":["code:internal/hub/web/static/forms.js"],"paths":["internal/hub/web/templates/layout.html","internal/hub/web/web.go"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The script defines the idle marker and single notice. Browser activation of Continue is a manual probe."} -->

#### Scenario: Reload continuation only after explicit user action

- **WHEN** the user chooses Continue from the idle notice
- **THEN** the browser reloads its current page through the ordinary sign-in path instead of trying to replay the prior mutation

[Source](../../../internal/hub/web/static/forms.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-forms.continue","from":"hub-interface-forms.idle-paused","to":"hub-interface-forms.form-continuing","actor":"member","event":"continue","outcome":"reload","end":true,"expect":{"ordinary_reload":true,"prior_mutation_replayed":false},"source":["code:internal/hub/web/static/forms.js"],"paths":["internal/hub/web/web.go","internal/hub/web/page_login.go"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The handler reloads its page on the explicit click."} -->

#### Scenario: Keep an edited setting unsaved after an unrelated or failed response

- **WHEN** the user edits a setting after sending an earlier value, and the request later settles
- **THEN** only a successful save response with the committed refresh indication updates the saved baseline. The differently edited current value stays unsaved

[Source](../../../internal/hub/web/static/ui-extras.js) · [hub-ui-map.md](../../../docs/architecture/hub-ui-map.md)

<!-- transition {"id":"hub-interface-forms.settings-draft","from":"hub.signed-in","to":"hub-interface-forms.settings-edit","actor":"administrator","event":"edit-setting","outcome":"preserved","end":true,"expect":{"later_edit_preserved":true,"success_marker_required":true},"source":["code:internal/hub/web/static/ui-extras.js"],"paths":["internal/hub/web/static/settings-filter.js","internal/hub/web/templates/settings.html"],"test":"docs/architecture/hub-ui-map.md","via":["manual"],"logs":[],"noLog":"The script compares the submitted and current field values. This needs a browser event-order probe."} -->

#### Scenario: Keep an owner choice only while that same owner remains eligible

- **WHEN** the live registration view replaces a row after the administrator has chosen an owner
- **THEN** the choice is restored if the option still exists. If it disappeared, approval is disabled until a fresh eligible owner is chosen

[Source](../../../internal/hub/web/static/live-list.js) · [TestRegistrationsMenuKeepsTheChosenOwner](../../../internal/hub/web/page_registrations_test.go)

<!-- transition {"id":"hub-interface-forms.registration-owner","from":"hub.signed-in","to":"hub-interface-forms.owner-choice-checked","actor":"administrator","event":"refresh-approval","outcome":"reconciled","end":true,"expect":{"eligible_owner_retained":true,"missing_owner_auto_replaced":false,"missing_owner_blocks_approval":true},"source":["code:internal/hub/web/static/live-list.js"],"paths":["internal/hub/web/page_registrations.go","internal/hub/web/templates/registrations.html"],"test":"internal/hub/web/page_registrations_test.go::TestRegistrationsMenuKeepsTheChosenOwner","via":["test"],"logs":[],"noLog":"The DOM fixture replaces the eligible option set."} -->

#### Scenario: Ask before leaving a browser page that holds unsent or unresolved input

- **WHEN** the user signs out or leaves while a terminal or inspector draft or unknown delivery remains unresolved
- **THEN** the browser requires an explicit confirmation to leave and keeps the available input if it is cancelled

[Source](../../../internal/hub/web/static/shell.js) · [TestWorkbenchScripts](../../../internal/hub/web/workbench_test.go)

<!-- transition {"id":"hub-interface-forms.sign-out-draft","from":"hub.signed-in","to":"hub-interface-forms.leave-held","actor":"member","event":"leave-with-input","outcome":"confirmation","end":true,"expect":{"draft_requests_confirmation":true,"unknown_requests_confirmation":true},"source":["code:internal/hub/web/static/shell.js"],"paths":["internal/hub/web/static/terminal-input.js","internal/hub/web/static/inspector.js"],"test":"internal/hub/web/workbench_test.go::TestWorkbenchScripts","via":["test"],"logs":[],"noLog":"The DOM fixture checks native navigation and sign-out event cancellation."} -->
