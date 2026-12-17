# Release discovery and Hub replacement Specification

## Purpose

Operators need to know which component actually changes, whether a request was queued or applied, and when reverting to a checkpoint would discard newly acknowledged writes.

## Requirements

### Requirement: Keep release discovery distinct from installability

The Hub SHALL choose eligible published releases within the configured channel and distinguish the release tag from each verified component build. A listing may announce an unverified tag. It SHALL NOT authorize an install on that basis. A failed check SHALL preserve the last verified targets without claiming a fresh result.

#### Scenario: Request an immediate check

- **WHEN** an administrator selects Check now while no refresh is active or cooling down
- **THEN** the Hub starts bounded background work. The panel refreshes while checking and the job can outlive the requesting page.

[Source](../../../internal/hub/updates/checker.go) · [TestStartRefreshReturnsAtOnce](../../../internal/hub/updates/checker_test.go)

<!-- transition {"id":"hub-updates.start","from":"hub.signed-in","to":"hub-updates.checking","actor":"administrator","event":"refresh","outcome":"started","requires":["started","cooldown"],"expect":{"background":true},"source":["code:internal/hub/updates/checker.go","op:hub_update_refresh","web:POST /admin/updates/check","web:GET /admin/updates","cli:hub_update_refresh"],"paths":["internal/hub/web/page_updates.go"],"test":"internal/hub/updates/checker_test.go::TestStartRefreshReturnsAtOnce","via":["test"],"logs":[],"noLog":"Starting a discovery request is separate from the replacement audit."} -->

#### Scenario: Avoid duplicate checks

- **WHEN** an administrator requests another check during the cooldown
- **THEN** the page shows the wait condition without starting another fetch.

[Source](../../../internal/hub/web/page_updates.go) · [TestUpdatesCheckNowCooldownNotice](../../../internal/hub/web/page_updates_test.go)

<!-- transition {"id":"hub-updates.cooldown","from":"hub.signed-in","to":"hub.signed-in","actor":"administrator","event":"refresh","outcome":"cooldown","stay":"After cooldown the administrator can issue a new refresh.","expect":{"additionalFetch":false},"source":["code:internal/hub/web/page_updates.go"],"paths":["internal/hub/updates/checker.go"],"test":"internal/hub/web/page_updates_test.go::TestUpdatesCheckNowCooldownNotice","via":["test"],"logs":[],"noLog":"No replacement or write request is sent."} -->

#### Scenario: Synchronize on the active channel

- **WHEN** background checking is enabled and a scheduled check is due
- **THEN** the checker queries the selected channel and limits its search to eligible published releases.

[Source](../../../internal/hub/updates/checker.go) · [TestChannelsPickTheNewestReleaseInsideTheChannel](../../../internal/hub/updates/checker_test.go)

<!-- transition {"id":"hub-updates.periodic","from":"hub.ready","to":"hub-updates.checking","actor":"hub","event":"schedule","outcome":"enabled","requires":["enabled","disabled"],"expect":{"channelFilter":true},"source":["code:internal/hub/updates/checker.go","hub:updates","setting:update_check","setting:update_channel"],"test":"internal/hub/updates/checker_test.go::TestChannelsPickTheNewestReleaseInsideTheChannel","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Turn discovery off

- **WHEN** the effective update-check setting is off when the scheduler runs
- **THEN** the scheduled pass makes no release request.

[Source](../../../internal/hub/updates/checker.go) · [TestFailureKeepsTheLastAnswerAndOffMakesNoCall](../../../internal/hub/updates/checker_test.go)

<!-- transition {"id":"hub-updates.off","from":"hub.ready","to":"hub.ready","actor":"hub","event":"schedule","outcome":"disabled","stay":"The live configuration can re-enable future checks.","expect":{"requests":0},"source":["code:internal/hub/updates/checker.go"],"test":"internal/hub/updates/checker_test.go::TestFailureKeepsTheLastAnswerAndOffMakesNoCall","via":["test"],"logs":[],"noLog":"The disabled path starts no network attempt."} -->

#### Scenario: Use a component-compatible Worker target

- **WHEN** a newer signed release carries the installed Hub and a newer Worker build
- **THEN** the checker can offer the newer matching Worker build without claiming a Hub image upgrade.

[Source](../../../internal/hub/updates/checker.go) · [TestWorkerTargetsUseNewestVerifiedReleaseCarryingThisHub](../../../internal/hub/updates/checker_test.go)

<!-- transition {"id":"hub-updates.verify","from":"hub-updates.checking","to":"hub-updates.known","actor":"hub","event":"resolve","outcome":"verified","requires":["verified","incomplete","channel-changed"],"expect":{"hubUpgrade":false,"workerTarget":true},"source":["code:internal/hub/updates/checker.go","op:hub_update_check","cli:hub_update_check"],"paths":["internal/hub/updates/components.go"],"test":"internal/hub/updates/checker_test.go::TestWorkerTargetsUseNewestVerifiedReleaseCarryingThisHub","via":["test"],"logs":[],"noLog":"Target resolution does not start a self-update."} -->

#### Scenario: Retain the last verified answer

- **WHEN** a new manifest cannot be verified
- **THEN** the previous verified targets remain available and no install target is promoted from the failed check.

[Source](../../../internal/hub/updates/checker.go) · [TestCheckKeepsVerifiedTargetsWhenVerificationFails](../../../internal/hub/updates/checker_test.go)

<!-- transition {"id":"hub-updates.failure","from":"hub-updates.checking","to":"hub-updates.incomplete","actor":"hub","event":"resolve","outcome":"incomplete","expect":{"lastVerifiedRetained":true,"promoted":false},"source":["code:internal/hub/updates/checker.go"],"test":"internal/hub/updates/checker_test.go::TestCheckKeepsVerifiedTargetsWhenVerificationFails","via":["test"],"logs":[],"noLog":"This check covers target selection, without making a claim about transport diagnostics."} -->

#### Scenario: Return from a failed check

- **WHEN** the manual refresh fails
- **THEN** the administrator stays on the update page with failure information and a way to try again.

[Source](../../../internal/hub/web/page_updates.go) · [TestUpdatesCheckNowFailureStaysOnThePage](../../../internal/hub/web/page_updates_test.go)

<!-- transition {"id":"hub-updates.failure-view","from":"hub-updates.incomplete","to":"hub-updates.retryable-view","actor":"hub","event":"report","outcome":"retryable","expect":{"failureVisible":true},"source":["code:internal/hub/web/page_updates.go"],"test":"internal/hub/web/page_updates_test.go::TestUpdatesCheckNowFailureStaysOnThePage","via":["test"],"logs":[],"noLog":"The page renders a failed read without changing update policy.","end":true,"guard":"existing administrator in the updates panel"} -->

#### Scenario: Discard stale channel notices

- **WHEN** the selected channel changes while old results remain available
- **THEN** the updates page stops presenting the previous channel as current.

[Source](../../../internal/hub/web/page_updates.go) · [TestUpdatesPageDoesNotShowTheOldChannelsAnswer](../../../internal/hub/web/page_updates_test.go)

<!-- transition {"id":"hub-updates.channel","from":"hub-updates.checking","to":"hub.ready","actor":"hub","event":"resolve","outcome":"channel-changed","expect":{"oldNoticeVisible":false},"source":["code:internal/hub/web/page_updates.go"],"paths":["internal/hub/updates/checker.go"],"test":"internal/hub/web/page_updates_test.go::TestUpdatesPageDoesNotShowTheOldChannelsAnswer","via":["test"],"logs":[],"noLog":"The notice is a read projection of the active channel."} -->

### Requirement: Choose a supported replacement path

Only an administrator acting as themselves in an authenticated browser session SHALL be able to request Hub replacement. The Hub SHALL distinguish a queued host request, a Docker helper start and a refusal. A carried Hub build SHALL NOT trigger replacement.

#### Scenario: Reject delegated replacement

- **WHEN** an API key or impersonated session requests replacement
- **THEN** the request is forbidden. No helper starts and no request is queued.

[Source](../../../internal/hub/server/mod_selfupdate.go) · [TestOnlyABrowserSessionActingAsItselfReplacesTheHub](../../../internal/hub/server/mod_selfupdate_test.go)

<!-- transition {"id":"hub-updates.deny","from":"hub-updates.known","to":"hub-updates.declined","actor":"caller","event":"replace","outcome":"forbidden","end":true,"requires":["forbidden","unchanged","docker","host","stale-host"],"expect":{"code":"forbidden","started":false},"source":["code:internal/hub/server/mod_selfupdate.go","op:hub_update","hub:self-update","web:POST /admin/updates/hub","cli:hub_update"],"test":"internal/hub/server/mod_selfupdate_test.go::TestOnlyABrowserSessionActingAsItselfReplacesTheHub","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Keep the current image

- **WHEN** the selected release carries the existing Hub build
- **THEN** no replacement container starts even when the release tag is newer.

[Source](../../../internal/hub/server/mod_selfupdate.go) · [TestDockerUpdateSkipsCarriedImage](../../../internal/hub/server/mod_selfupdate_test.go)

<!-- transition {"id":"hub-updates.carried","from":"hub-updates.known","to":"hub-updates.declined","actor":"caller","event":"replace","outcome":"unchanged","expect":{"started":false},"source":["code:internal/hub/server/mod_selfupdate.go"],"test":"internal/hub/server/mod_selfupdate_test.go::TestDockerUpdateSkipsCarriedImage","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Admit a Docker helper

- **WHEN** the eligible Hub uses the configured moving channel tag or a matching previous digest and the update is authorized
- **THEN** the replacement path checks container identity, data mounts and lock ownership before disruption. An exact pinned release tag cannot follow a moving channel.

[Source](../../../internal/hub/selfupdate/start.go) · [TestOnlyTheConfiguredChannelTagSelfUpdates](../../../internal/hub/selfupdate/selfupdate_test.go)

<!-- transition {"id":"hub-updates.docker","from":"hub-updates.known","to":"hub-updates.docker","actor":"caller","event":"replace","outcome":"docker","expect":{"pinnedTagEligible":false},"source":["code:internal/hub/selfupdate/start.go","cli:hub upgrade-helper","setting:self_update"],"paths":["internal/hub/server/mod_selfupdate.go"],"test":"internal/hub/selfupdate/selfupdate_test.go::TestOnlyTheConfiguredChannelTagSelfUpdates","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Queue a host-managed replacement

- **WHEN** a compatible host updater has fresh status and the administrator requests a one-shot update
- **THEN** the Hub writes a request bound to the baseline and reports queued. Installation still requires host execution.

[Source](../../../internal/hub/server/mod_selfupdate_host.go) · [TestHostUpdaterPolicyAndQueue](../../../internal/hub/server/mod_selfupdate_host_test.go)

<!-- transition {"id":"hub-updates.host","from":"hub-updates.known","to":"host-update.requested","actor":"caller","event":"replace","outcome":"host","expect":{"queued":true,"installed":false},"source":["code:internal/hub/server/mod_selfupdate_host.go"],"paths":["internal/hub/server/mod_selfupdate.go"],"test":"internal/hub/server/mod_selfupdate_host_test.go::TestHostUpdaterPolicyAndQueue","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Reject a stale host report

- **WHEN** host status is too old to attest the current installation
- **THEN** the Hub refuses to queue the update.

[Source](../../../internal/hub/server/mod_selfupdate_host.go) · [TestHostUpdaterRefusesStaleStatus](../../../internal/hub/server/mod_selfupdate_host_test.go)

<!-- transition {"id":"hub-updates.stale","from":"hub-updates.known","to":"hub-updates.declined","actor":"caller","event":"replace","outcome":"stale-host","expect":{"queued":false},"source":["code:internal/hub/server/mod_selfupdate_host.go"],"test":"internal/hub/server/mod_selfupdate_host_test.go::TestHostUpdaterRefusesStaleStatus","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Save host policy separately

- **WHEN** the administrator sends a supported host-updater policy
- **THEN** the request is recorded and the panel shows its state separately from a completed upgrade.

[Source](../../../internal/hub/server/mod_selfupdate_host.go) · [TestUpdatesPageHostPolicyAndQueuedResult](../../../internal/hub/web/page_updates_test.go)

<!-- transition {"id":"hub-updates.policy","from":"hub.signed-in","to":"hub.signed-in","actor":"administrator","event":"update-policy","outcome":"queued","stay":"The host must consume the request and report its result.","expect":{"policyRequestVisible":true},"source":["code:internal/hub/server/mod_selfupdate_host.go","op:hub_update_policy","web:POST /admin/updates/policy","cli:hub_update_policy"],"paths":["internal/hub/web/page_updates.go"],"test":"internal/hub/web/page_updates_test.go::TestUpdatesPageHostPolicyAndQueuedResult","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Preserve the Docker installation across failure

A Docker replacement SHALL require persistent data visible to the helper, keep the old container available during the trial, copy data before candidate startup and preserve the effective mounts and network configuration. Failed verification SHALL restore the prior installation.

#### Scenario: Reject ephemeral data

- **WHEN** a nested tmpfs shadows the persistent data mount
- **THEN** the helper refuses to replace the Hub before stopping it.

[Source](../../../internal/hub/selfupdate/start.go) · [TestDataOnANestedTmpfsIsRefused](../../../internal/hub/selfupdate/selfupdate_test.go)

<!-- transition {"id":"hub-updates.mount","from":"hub-updates.docker","to":"hub-updates.declined","actor":"hub","event":"prepare","outcome":"unshared","requires":["unshared","backed-up","copy-failed"],"expect":{"oldStopped":false},"source":["code:internal/hub/selfupdate/start.go"],"test":"internal/hub/selfupdate/selfupdate_test.go::TestDataOnANestedTmpfsIsRefused","via":["test"],"logs":[],"noLog":"Eligibility checks stop before the helper copies data."} -->

#### Scenario: Save the old data and runtime shape

- **WHEN** the replacement lock is held, the database is present and backup succeeds
- **THEN** the candidate starts with the replacement image and the existing runtime configuration, including resolved volume identities.

[Source](../../../internal/hub/selfupdate/replace.go) · [TestReplacePinsDeclaredAnonymousMounts](../../../internal/hub/selfupdate/selfupdate_test.go)

<!-- transition {"id":"hub-updates.snapshot","from":"hub-updates.docker","to":"hub-updates.candidate","actor":"hub","event":"prepare","outcome":"backed-up","expect":{"volumeIdentityPreserved":true},"source":["code:internal/hub/selfupdate/replace.go"],"test":"internal/hub/selfupdate/selfupdate_test.go::TestReplacePinsDeclaredAnonymousMounts","via":["test"],"logs":[],"noLog":"The helper validates the replacement configuration outside the application audit store."} -->

#### Scenario: Do not restore an incomplete backup

- **WHEN** copying the stopped Hub data fails
- **THEN** the helper restarts the previous Hub without restoring the incomplete copy.

[Source](../../../internal/hub/selfupdate/replace.go) · [TestReplaceBackupFailureRestartsTheOldHubWithoutRestoring](../../../internal/hub/selfupdate/selfupdate_test.go)

<!-- transition {"id":"hub-updates.copy-failed","from":"hub-updates.docker","to":"hub-updates.recovered","actor":"hub","event":"prepare","outcome":"copy-failed","end":true,"expect":{"oldRestarted":true,"restoredPartialCopy":false},"source":["code:internal/hub/selfupdate/replace.go"],"test":"internal/hub/selfupdate/selfupdate_test.go::TestReplaceBackupFailureRestartsTheOldHubWithoutRestoring","via":["test"],"logs":[],"noLog":"Recovery occurs while the Hub is stopped, outside its audit path."} -->

#### Scenario: Verify the new listener

- **WHEN** the replacement container answers the readiness probe on its configured port
- **THEN** the replacement is retained and the previous runtime configuration remains in effect.

[Source](../../../internal/hub/selfupdate/replace.go) · [TestReplaceSwapsTheContainerAndKeepsItsConfiguration](../../../internal/hub/selfupdate/selfupdate_test.go)

<!-- transition {"id":"hub-updates.commit","from":"hub-updates.candidate","to":"hub-updates.installed","actor":"hub","event":"probe","outcome":"ready","end":true,"requires":["ready","failed"],"expect":{"ready":true,"configurationPreserved":true},"source":["code:internal/hub/selfupdate/replace.go"],"test":"internal/hub/selfupdate/selfupdate_test.go::TestReplaceSwapsTheContainerAndKeepsItsConfiguration","via":["test"],"logs":[],"noLog":"The isolated Docker adapter records container calls instead of a Hub audit event."} -->

#### Scenario: Recover a failed Docker trial

- **WHEN** readiness fails after the candidate started
- **THEN** the helper removes the candidate, restores the prior data and restarts the old container.

[Source](../../../internal/hub/selfupdate/replace.go) · [TestReplaceRollsBack](../../../internal/hub/selfupdate/selfupdate_test.go)

<!-- transition {"id":"hub-updates.rollback","from":"hub-updates.candidate","to":"hub-updates.recovered","actor":"hub","event":"probe","outcome":"failed","expect":{"oldRestarted":true,"dataRestored":true},"source":["code:internal/hub/selfupdate/replace.go"],"test":"internal/hub/selfupdate/selfupdate_test.go::TestReplaceRollsBack","via":["test"],"logs":[],"noLog":"The offline helper tests validate the recovered files and container calls."} -->
