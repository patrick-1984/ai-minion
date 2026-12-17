## ADDED Requirements

### Requirement: Place the complete fingerprint in the navigation line

The signed-in header SHALL present the complete Hub fingerprint in its first navigation line while keeping it comparable, readable and copyable at narrow widths.

#### Scenario: Place the fingerprint before the theme control

- **WHEN** a member opens a full signed-in page with the Hub fingerprint
- **THEN** the first navigation line includes the complete words and the identity popover remains available. A narrow display may wrap words without truncating them

[Source](../../../../../../internal/hub/web/templates/layout.html) · [TestTopBarShowsTheHubWords](../../../../../../internal/hub/web/page_trust_test.go)

<!-- transition {"id":"hub-interface-shell.fingerprint-inline","from":"hub-interface-shell.shell-visible","to":"hub-interface-shell.shell-visible","actor":"member","event":"read-header-words","outcome":"complete","expect":{"fingerprintComplete":true,"copyAvailable":true},"source":["code:internal/hub/web/templates/layout.html"],"test":"internal/hub/web/page_trust_test.go::TestTopBarShowsTheHubWords","via":["test"],"logs":[],"paths":["internal/hub/web/static/minion.css"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->

#### Scenario: Fit the comparison text at different widths

- **WHEN** the member resizes the navigation line
- **THEN** the key words are still available in full without an ellipsis, hidden text or a separate horizontal scroller

[Source](../../../../../../internal/hub/web/static/minion.css) · [TestHubKeyWordsAreNeverCutOrHidden](../../../../../../internal/hub/web/page_trust_test.go)

<!-- transition {"id":"hub-interface-shell.fingerprint-responsive","from":"hub-interface-shell.shell-visible","to":"hub-interface-shell.shell-visible","actor":"member","event":"resize-fingerprint","outcome":"no-truncation","expect":{"fingerprintClipped":false},"source":["code:internal/hub/web/static/minion.css"],"test":"internal/hub/web/page_trust_test.go::TestHubKeyWordsAreNeverCutOrHidden","via":["test"],"logs":[],"paths":["internal/hub/web/templates/layout.html"],"noLog":"Verified by reading the saved state, response or rendered controls in the named test.","stay":"Retain the current context for a later verified request."} -->
