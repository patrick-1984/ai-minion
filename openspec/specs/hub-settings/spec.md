# Configuration and Hub settings Specification

## Purpose

Operators can tell which source owns a setting, update related fields together and distinguish saved configuration from the configuration currently in effect.

## Requirements

### Requirement: Resolve declared values by role

A resolver SHALL reject unknown and out-of-scope keys. The Hub SHALL resolve the environment before stored panel values and defaults. Workers SHALL check explicitly supplied eligible flags, then the environment, eligible file values and defaults. Supervisor-only keys SHALL bypass the saved Worker file.

#### Scenario: Read the effective value

- **WHEN** the same Hub key exists in the environment and in the panel
- **THEN** the environment wins. The list identifies that source and makes the value read-only.

[Source](../../../internal/hub/server/mod_settings.go) · [TestEnvWinsOverAStoredPanelValue](../../../internal/hub/server/mod_settings_test.go)

<!-- transition {"id":"hub-settings.resolve","from":"hub.signed-in","to":"hub-settings.panel","actor":"administrator","event":"read-settings","outcome":"listed","expect":{"source":"env","readOnly":true},"source":["code:internal/hub/server/mod_settings.go","op:settings_list","hub:settings","web:GET /admin/settings","cli:settings_list"],"paths":["internal/config/precedence.go"],"test":"internal/hub/server/mod_settings_test.go::TestEnvWinsOverAStoredPanelValue","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Resolve a Worker flag

- **WHEN** a Worker passes an eligible flag and also has an environment and file value for that key
- **THEN** the explicit flag wins. A flag default cannot override the next source.

[Source](../../../internal/config/precedence.go) · [TestWorkerPrecedenceMatrix](../../../internal/config/precedence_test.go)

<!-- transition {"id":"hub-settings.worker","from":"hub-settings.worker-config","to":"hub-settings.worker-value","actor":"worker","event":"resolve","outcome":"flag","entry":true,"end":true,"expect":{"source":"flag"},"source":["code:internal/config/precedence.go"],"test":"internal/config/precedence_test.go::TestWorkerPrecedenceMatrix","via":["test"],"logs":[],"noLog":"The resolver returns the value locally without recording its content."} -->

#### Scenario: Hide a secret in the panel

- **WHEN** a secret is supplied by the file environment variable
- **THEN** the panel indicates a configured, environment-owned setting without returning the secret.

[Source](../../../internal/hub/server/mod_settings.go) · [TestSecretFromEnvFileIsMaskedAndReadOnly](../../../internal/hub/server/mod_settings_test.go)

<!-- transition {"id":"hub-settings.mask","from":"hub-settings.panel","to":"hub-settings.panel","actor":"administrator","event":"inspect","outcome":"redacted","stay":"The operator can identify the owning source before changing it externally.","expect":{"readOnly":true,"secretVisible":false},"source":["code:internal/hub/server/mod_settings.go"],"test":"internal/hub/server/mod_settings_test.go::TestSecretFromEnvFileIsMaskedAndReadOnly","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured.","requires":["redacted","repair","empty-field"]} -->

#### Scenario: Expose an invalid persisted value for repair

- **WHEN** the stored value fails current validation
- **THEN** the panel identifies its source and the need for repair. The operator can replace the bad value.

[Source](../../../internal/hub/server/mod_settings.go) · [TestInvalidStoredValueIsListedAsPanelWithPendingRepair](../../../internal/hub/server/mod_settings_test.go)

<!-- transition {"id":"hub-settings.invalid","from":"hub-settings.panel","to":"hub-settings.panel","actor":"administrator","event":"inspect","outcome":"repair","stay":"The invalid row remains editable when no environment source owns it.","expect":{"source":"panel","repair":true},"source":["code:internal/hub/server/mod_settings.go"],"test":"internal/hub/server/mod_settings_test.go::TestInvalidStoredValueIsListedAsPanelWithPendingRepair","via":["test"],"logs":[],"noLog":"The list operation diagnoses the row without changing it."} -->

#### Scenario: Keep an unchanged secret out of the form

- **WHEN** an administrator opens a section with a configured secret
- **THEN** the browser receives an empty password control and no secret value.

[Source](../../../internal/hub/web/page_settings.go) · [TestSettingsSecretRowsPostAnEmptyPasswordAndRenderNoValue](../../../internal/hub/web/page_settings_test.go)

<!-- transition {"id":"hub-settings.secret-form","from":"hub-settings.panel","to":"hub-settings.panel","actor":"administrator","event":"inspect","outcome":"empty-field","stay":"An administrator may replace a secret deliberately.","expect":{"passwordValue":""},"source":["code:internal/hub/web/page_settings.go"],"test":"internal/hub/web/page_settings_test.go::TestSettingsSecretRowsPostAnEmptyPasswordAndRenderNoValue","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Save the intended revision atomically

A settings change SHALL name an actor and valid Hub keys. The panel SHALL refuse to set the data directory or any environment-owned value. The production service SHALL serialize revisions, validate the proposed overlay and commit each batch with its key-only audit records in the same transaction. An explicit unset or an empty value at the operation boundary SHALL remove the stored entry.

#### Scenario: Submit one coherent section

- **WHEN** an administrator saves several controls in a section
- **THEN** the page submits one batch with the applicable revision expectations. Settings from unrelated sections are excluded.

[Source](../../../internal/hub/web/page_settings.go) · [TestSettingsSectionSavesOneBatch](../../../internal/hub/web/page_settings_batch_test.go)

<!-- transition {"id":"hub-settings.batch","from":"hub-settings.panel","to":"hub-settings.submitted","actor":"administrator","event":"submit","outcome":"batch","expect":{"requests":1},"source":["code:internal/hub/web/page_settings.go","web:POST /admin/settings-section"],"paths":["internal/ops/hub_settings.go"],"test":"internal/hub/web/page_settings_batch_test.go::TestSettingsSectionSavesOneBatch","via":["test"],"logs":[],"noLog":"Form construction precedes persistence.","requires":["batch","row"]} -->

#### Scenario: Submit one row

- **WHEN** the administrator submits a single row form
- **THEN** only the controls owned by that row travel with the request.

[Source](../../../internal/hub/web/page_settings.go) · [TestSettingsEachRowIsOneFormOwningOnlyItsControls](../../../internal/hub/web/page_settings_test.go)

<!-- transition {"id":"hub-settings.row","from":"hub-settings.panel","to":"hub-settings.submitted","actor":"administrator","event":"submit","outcome":"row","expect":{"unrelatedControls":false},"source":["code:internal/hub/web/page_settings.go","web:POST /admin/settings/{key}"],"test":"internal/hub/web/page_settings_test.go::TestSettingsEachRowIsOneFormOwningOnlyItsControls","via":["test"],"logs":[],"noLog":"The form probe checks ownership before the change handler runs."} -->

#### Scenario: Do not override an environment setting

- **WHEN** the proposed edit includes a key owned by the environment
- **THEN** the service reports a conflict and records the refused key. No member of the batch changes.

[Source](../../../internal/hub/server/mod_settings.go) · [TestEnvSettingIsReadOnlyAndSetConflicts](../../../internal/hub/server/mod_settings_test.go)

<!-- transition {"id":"hub-settings.conflict","from":"hub-settings.submitted","to":"hub-settings.panel","actor":"administrator","event":"save","outcome":"owned","requires":["owned","stale","invalid","audit-failed","saved","unset"],"expect":{"code":"conflict","writes":0},"source":["code:internal/hub/server/mod_settings.go","op:settings_set","cli:settings_set"],"test":"internal/hub/server/mod_settings_test.go::TestEnvSettingIsReadOnlyAndSetConflicts","via":["test"],"logs":["settings.set@audit"]} -->

#### Scenario: Reject a stale dependent secret

- **WHEN** a secret named in the form expectations changed after the administrator loaded the form
- **THEN** the service reports conflict without overwriting the newer value. The administrator must reload.

[Source](../../../internal/hub/server/mod_settings.go) · [TestExpectedSecretRevisionGuardsAStaleSave](../../../internal/hub/server/mod_settings_batch_test.go)

<!-- transition {"id":"hub-settings.stale","from":"hub-settings.submitted","to":"hub-settings.panel","actor":"administrator","event":"save","outcome":"stale","expect":{"code":"conflict","overwritten":false},"source":["code:internal/hub/server/mod_settings.go"],"test":"internal/hub/server/mod_settings_batch_test.go::TestExpectedSecretRevisionGuardsAStaleSave","via":["test"],"logs":[],"noLog":"Revision comparison exits before the transactional audit step."} -->

#### Scenario: Reject an inconsistent batch

- **WHEN** one validator rejects the overlay of all proposed changes
- **THEN** neither stored values nor successful change records are added.

[Source](../../../internal/hub/server/mod_settings.go) · [TestFailingValidatorLeavesStoreAndAuditUntouched](../../../internal/hub/server/mod_settings_batch_test.go)

<!-- transition {"id":"hub-settings.validation","from":"hub-settings.submitted","to":"hub-settings.panel","actor":"administrator","event":"save","outcome":"invalid","expect":{"writes":0,"audits":0},"source":["code:internal/hub/server/mod_settings.go"],"test":"internal/hub/server/mod_settings_batch_test.go::TestFailingValidatorLeavesStoreAndAuditUntouched","via":["test"],"logs":[],"noLog":"Overlay validation runs before any audit or store writes."} -->

#### Scenario: Stop when audit storage fails

- **WHEN** recording a required successful change fails
- **THEN** the attempted settings write fails and leaves the previous configuration in place.

[Source](../../../internal/hub/server/mod_settings.go) · [TestAuditFailureIsReported](../../../internal/hub/server/mod_settings_test.go)

<!-- transition {"id":"hub-settings.audit","from":"hub-settings.submitted","to":"hub-settings.panel","actor":"administrator","event":"save","outcome":"audit-failed","expect":{"committed":false},"source":["code:internal/hub/server/mod_settings.go"],"test":"internal/hub/server/mod_settings_test.go::TestAuditFailureIsReported","via":["test"],"logs":[],"noLog":"The audit failure prevents a durable success record."} -->

#### Scenario: Commit a validated batch

- **WHEN** authorization, ownership, revision and validator checks pass
- **THEN** the production store commits the settings and corresponding key-only audit records together. Secret values are encrypted under a key-specific binding.

[Source](../../../internal/hub/server/mod_settings.go) · [TestBatchIsStoredAndAuditedTogether](../../../internal/hub/server/mod_settings_batch_test.go)

<!-- transition {"id":"hub-settings.commit","from":"hub-settings.submitted","to":"hub-settings.saved","actor":"administrator","event":"save","outcome":"saved","expect":{"atomic":true,"committed":true},"source":["code:internal/hub/server/mod_settings.go","migration:hub/0002_settings"],"paths":["internal/hub/store/settings.go"],"test":"internal/hub/server/mod_settings_batch_test.go::TestBatchIsStoredAndAuditedTogether","via":["test"],"logs":["settings.set@audit"]} -->

#### Scenario: Fall back to the next value

- **WHEN** an editable setting is sent with an empty value
- **THEN** the service deletes the panel value and records the unset action.

[Source](../../../internal/hub/server/mod_settings.go) · [TestEmptyValueIsAnUnset](../../../internal/hub/server/mod_settings_test.go)

<!-- transition {"id":"hub-settings.unset","from":"hub-settings.submitted","to":"hub-settings.saved","actor":"administrator","event":"save","outcome":"unset","expect":{"stored":false},"source":["code:internal/hub/server/mod_settings.go"],"test":"internal/hub/server/mod_settings_test.go::TestEmptyValueIsAnUnset","via":["test"],"logs":["settings.unset@audit"]} -->

### Requirement: Separate commitment from activation

For a successful change the Hub SHALL apply live settings through their hooks and mark non-live changes as requiring restart. A failed apply hook SHALL return a warning and preserve the committed update.

#### Scenario: Observe a live setting

- **WHEN** an administrator saves a live setting whose apply hooks succeed
- **THEN** the resolver exposes the new effective value before restart.

[Source](../../../internal/hub/server/mod_settings.go) · [TestLiveSettingIsEffectiveWithoutRestart](../../../internal/hub/server/mod_settings_test.go)

<!-- transition {"id":"hub-settings.live","from":"hub-settings.saved","to":"hub-settings.visible","actor":"administrator","event":"activate","outcome":"live","end":true,"requires":["live","restart","warning"],"expect":{"restartRequired":false},"source":["code:internal/hub/server/mod_settings.go"],"test":"internal/hub/server/mod_settings_test.go::TestLiveSettingIsEffectiveWithoutRestart","via":["test"],"logs":[],"noLog":"Activation uses the already audited change."} -->

#### Scenario: Report delayed activation

- **WHEN** a saved batch includes a non-live setting
- **THEN** the response indicates restart is necessary and the active configuration retains the earlier value until restart.

[Source](../../../internal/hub/server/mod_settings.go) · [TestNonLiveSettingAppliesAfterRestart](../../../internal/hub/server/mod_settings_test.go)

<!-- transition {"id":"hub-settings.restart","from":"hub-settings.saved","to":"hub-settings.visible","actor":"administrator","event":"activate","outcome":"restart","expect":{"restartRequired":true},"source":["code:internal/hub/server/mod_settings.go"],"test":"internal/hub/server/mod_settings_test.go::TestNonLiveSettingAppliesAfterRestart","via":["test"],"logs":[],"noLog":"Restart status travels in the response to the already audited save."} -->

#### Scenario: Preserve a committed change when activation fails

- **WHEN** an apply hook fails after the transaction commits
- **THEN** the response remains delivered and includes an apply warning. The administrator can inspect and repair the stored configuration.

[Source](../../../internal/hub/server/mod_settings.go) · [TestApplyFailureIsAWarning](../../../internal/hub/server/mod_settings_batch_test.go)

<!-- transition {"id":"hub-settings.apply","from":"hub-settings.saved","to":"hub-settings.panel","actor":"administrator","event":"activate","outcome":"warning","expect":{"outcome":"delivered","warning":true},"source":["code:internal/hub/server/mod_settings.go"],"test":"internal/hub/server/mod_settings_batch_test.go::TestApplyFailureIsAWarning","via":["test"],"logs":[],"noLog":"The warning describes a prior commit and does not create another write."} -->
