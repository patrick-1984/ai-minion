# Native Worker updates Specification

## Purpose

Resolve an eligible component, verify exactly the bytes to install and distinguish a request accepted by a running Worker from a successful start of its replacement.

## Requirements

### Requirement: Resolve a local update safely

The local updater SHALL use the requested exact version or eligible channel and honor saved settings. An exact release candidate may be selected explicitly. Automatic channel selection SHALL skip prereleases. Offline mode SHALL consult verified local cache entries without contacting the source.

#### Scenario: Choose a channel build

- **WHEN** the operator selects a channel with both prerelease and stable candidates
- **THEN** the newest eligible stable release in that channel becomes the candidate.

[Source](../../../internal/version/update.go) · [TestUpdateChannelsPickNewestNonPrerelease](../../../internal/version/update_test.go)

<!-- transition {"id":"worker-update.select","from":"worker-update.selection","to":"worker-update.candidate","actor":"operator","event":"select","outcome":"stable","entry":true,"requires":["stable","exact","offline","no-match"],"expect":{"prerelease":false},"source":["code:internal/version/update.go","cli:update","setting:channel","setting:update_api_url"],"test":"internal/version/update_test.go::TestUpdateChannelsPickNewestNonPrerelease","via":["test"],"logs":[],"noLog":"Version selection is separate from changing the executable."} -->

#### Scenario: Pin an exact release candidate

- **WHEN** the operator names an exact release candidate using the version option
- **THEN** the candidate can be selected explicitly without treating it as a stable channel result.

[Source](../../../internal/cli/update.go) · [TestUpdateCommandVersionFlagInstallsAnExactRC](../../../internal/cli/update_test.go)

<!-- transition {"id":"worker-update.exact","from":"worker-update.selection","to":"worker-update.candidate","actor":"operator","event":"select","outcome":"exact","expect":{"exactVersion":true},"source":["code:internal/cli/update.go"],"paths":["internal/version/update.go"],"test":"internal/cli/update_test.go::TestUpdateCommandVersionFlagInstallsAnExactRC","via":["test"],"logs":[],"noLog":"The CLI selects one version before replacing any file."} -->

#### Scenario: Select from cache without a network

- **WHEN** offline mode finds a matching verified entry
- **THEN** the updater uses the local entry without asking the source for releases or archives.

[Source](../../../internal/version/update.go) · [TestUpdateOfflineNeverTouchesTheSource](../../../internal/version/update_test.go)

<!-- transition {"id":"worker-update.offline","from":"worker-update.selection","to":"worker-update.candidate","actor":"operator","event":"select","outcome":"offline","expect":{"sourceCalls":0},"source":["code:internal/version/update.go","setting:update_cache_dir"],"paths":["internal/version/cache.go"],"test":"internal/version/update_test.go::TestUpdateOfflineNeverTouchesTheSource","via":["test"],"logs":[],"noLog":"The offline probe checks the source call count."} -->

#### Scenario: Fail when nothing verified matches

- **WHEN** the offline cache contains no usable matching candidate
- **THEN** the operator receives a no-match error and the installed file remains intact.

[Source](../../../internal/version/update.go) · [TestUpdateOfflineNoMatch](../../../internal/version/update_test.go)

<!-- transition {"id":"worker-update.empty","from":"worker-update.selection","to":"worker-update.refused","actor":"operator","event":"select","outcome":"no-match","end":true,"expect":{"installedChanged":false},"source":["code:internal/version/update.go"],"test":"internal/version/update_test.go::TestUpdateOfflineNoMatch","via":["test"],"logs":[],"noLog":"The offline CLI reports the selection error to its caller."} -->

### Requirement: Authorize a remote request before disruption

A remote request SHALL come from the connected Hub for this Worker and pass the current access decision. It SHALL name an exact release and respect the Worker veto, installation method, version order, protocol compatibility and exclusion of concurrent updates. Force can override the lost-session warning only within the supported update path.

#### Scenario: Update only the displayed scope

- **WHEN** an administrator updates all from a filtered Worker page
- **THEN** the page preserves the displayed scope instead of targeting unrelated Workers.

[Source](../../../internal/hub/web/page_worker_update.go) · [TestUpdateAllKeepsThePageScope](../../../internal/hub/web/page_worker_update_test.go)

<!-- transition {"id":"worker-update.scope","from":"hub.signed-in","to":"worker-update.requested","actor":"administrator","event":"update-workers","outcome":"scoped","expect":{"scopePreserved":true},"source":["code:internal/hub/web/page_worker_update.go","web:POST /workers/update-all"],"test":"internal/hub/web/page_worker_update_test.go::TestUpdateAllKeepsThePageScope","via":["test"],"logs":[],"noLog":"The page selection test observes dispatch targets before individual update results.","requires":["scoped","unpublished","single"]} -->

#### Scenario: Refuse an unpublished target

- **WHEN** the page knows the selected release is unpublished
- **THEN** no update operation is dispatched.

[Source](../../../internal/hub/web/page_worker_update.go) · [TestUpdateNeverDispatchesAKnownUnpublishedRelease](../../../internal/hub/web/page_worker_update_test.go)

<!-- transition {"id":"worker-update.publish","from":"hub.signed-in","to":"worker-update.refused","actor":"administrator","event":"update-workers","outcome":"unpublished","expect":{"dispatch":false},"source":["code:internal/hub/web/page_worker_update.go"],"test":"internal/hub/web/page_worker_update_test.go::TestUpdateNeverDispatchesAKnownUnpublishedRelease","via":["test"],"logs":[],"noLog":"No remote operation is attempted."} -->

#### Scenario: Request a build for one Worker

- **WHEN** the operator chooses an available update for a selected Worker
- **THEN** the page submits a version scoped to that Worker.

[Source](../../../internal/hub/web/page_worker_update.go) · [TestWorkerUpdatePostsTheHubRelease](../../../internal/hub/web/page_worker_update_test.go)

<!-- transition {"id":"worker-update.target","from":"hub.signed-in","to":"worker-update.requested","actor":"administrator","event":"update-workers","outcome":"single","expect":{"workerScoped":true},"source":["code:internal/hub/web/page_worker_update.go","web:POST /workers/{worker}/update"],"test":"internal/hub/web/page_worker_update_test.go::TestWorkerUpdatePostsTheHubRelease","via":["test"],"logs":[],"noLog":"The form probe checks the request, independent of the update result."} -->

#### Scenario: Reject a mismatched caller or target

- **WHEN** a local caller or a Hub request for a different Worker asks for replacement
- **THEN** the recipient refuses the request before launching the updater.

[Source](../../../internal/worker/agent/selfupdate.go) · [TestWorkerUpdateIsHubOnlyAndForThisWorker](../../../internal/worker/agent/selfupdate_test.go)

<!-- transition {"id":"worker-update.caller","from":"worker-update.requested","to":"worker-update.refused","actor":"worker","event":"admit","outcome":"wrong-target","requires":["wrong-target","inexact","veto","same-version","accepted"],"expect":{"started":false},"source":["code:internal/worker/agent/selfupdate.go","op:worker_update","cli:worker_update"],"test":"internal/worker/agent/selfupdate_test.go::TestWorkerUpdateIsHubOnlyAndForThisWorker","via":["test"],"logs":[],"noLog":"The origin and target checks precede updater creation."} -->

#### Scenario: Reject a channel in a remote call

- **WHEN** the Hub names a moving channel instead of a canonical exact version
- **THEN** argument validation fails before download.

[Source](../../../internal/worker/agent/selfupdate.go) · [TestWorkerUpdateAcceptsOnlyAnExactVersion](../../../internal/worker/agent/selfupdate_test.go)

<!-- transition {"id":"worker-update.version","from":"worker-update.requested","to":"worker-update.refused","actor":"worker","event":"admit","outcome":"inexact","expect":{"code":"invalid_argument"},"source":["code:internal/worker/agent/selfupdate.go"],"test":"internal/worker/agent/selfupdate_test.go::TestWorkerUpdateAcceptsOnlyAnExactVersion","via":["test"],"logs":[],"noLog":"Argument validation has no installation effect."} -->

#### Scenario: Respect local installation ownership

- **WHEN** remote updates are off, or the executable belongs to the package manager, a managed image or an unwritable installation
- **THEN** the Worker returns the blocking reason. A packaged Worker is upgraded through its package manager.

[Source](../../../internal/worker/agent/selfupdate_block.go) · [TestUpdateBlockReasons](../../../internal/worker/agent/selfupdate_test.go)

<!-- transition {"id":"worker-update.veto","from":"worker-update.requested","to":"worker-update.refused","actor":"worker","event":"admit","outcome":"veto","expect":{"started":false,"reasonPresent":true},"source":["code:internal/worker/agent/selfupdate_block.go","setting:remote_update"],"paths":["internal/worker/agent/selfupdate.go"],"test":"internal/worker/agent/selfupdate_test.go::TestUpdateBlockReasons","via":["test"],"logs":[],"noLog":"The eligibility probe returns a reason before replacement."} -->

#### Scenario: Keep the previous job status

- **WHEN** the target equals the running version
- **THEN** the Worker answers up to date without starting a new job or erasing an earlier status.

[Source](../../../internal/worker/agent/selfupdate.go) · [TestWorkerUpdateUpToDate](../../../internal/worker/agent/selfupdate_test.go)

<!-- transition {"id":"worker-update.unchanged","from":"worker-update.requested","to":"worker-update.unchanged","actor":"worker","event":"admit","outcome":"same-version","end":true,"expect":{"upToDate":true,"newJob":false},"source":["code:internal/worker/agent/selfupdate.go"],"test":"internal/worker/agent/selfupdate_test.go::TestWorkerUpdateUpToDate","via":["test"],"logs":[],"noLog":"The no-op is a response to the requester."} -->

#### Scenario: Exclude new sessions during replacement

- **WHEN** the Worker can update and the request has passed its current authorization, veto and session-loss checks
- **THEN** the updater holds session creation and snapshots the requesting Hub’s protocol range for verification. A simultaneous update cannot own the same job.

[Source](../../../internal/worker/agent/selfupdate.go) · [TestWorkerUpdateHoldsSessionCreation](../../../internal/worker/agent/selfupdate_test.go)

<!-- transition {"id":"worker-update.start","from":"worker-update.requested","to":"worker-update.candidate","actor":"worker","event":"admit","outcome":"accepted","expect":{"sessionCreationHeld":true},"source":["code:internal/worker/agent/selfupdate.go","feature:self.update"],"test":"internal/worker/agent/selfupdate_test.go::TestWorkerUpdateHoldsSessionCreation","via":["test"],"logs":[],"noLog":"Holding session creation does not by itself establish an install."} -->

### Requirement: Authenticate the component and the extracted bytes

The updater SHALL verify signed manifest and checksum metadata, component identity, permitted version direction, platform and overlapping protocol range before replacing the executable. It SHALL use the authenticated archive bytes even if a pathname changes. A carried build equal to the running build SHALL be a no-op.

#### Scenario: Reject a bad signature

- **WHEN** signature verification fails for release metadata
- **THEN** the updater leaves the existing executable untouched.

[Source](../../../internal/version/update.go) · [TestUpdateRejectsBadSignatures](../../../internal/version/update_test.go)

<!-- transition {"id":"worker-update.auth","from":"worker-update.candidate","to":"worker-update.refused","actor":"worker","event":"verify","outcome":"untrusted","requires":["untrusted","disagreement","incompatible","downgrade","carried","verified"],"expect":{"replaced":false},"source":["code:internal/version/update.go"],"paths":["internal/version/verify.go"],"test":"internal/version/update_test.go::TestUpdateRejectsBadSignatures","via":["test"],"logs":[],"noLog":"The verifier rejects metadata before replacement."} -->

#### Scenario: Require signed documents to agree

- **WHEN** the manifest and checksums disagree about the archive digest
- **THEN** installation stops even if both documents were individually signed.

[Source](../../../internal/version/update.go) · [TestUpdateManifestAndChecksumsMustAgree](../../../internal/version/update_test.go)

<!-- transition {"id":"worker-update.conflict","from":"worker-update.candidate","to":"worker-update.refused","actor":"worker","event":"verify","outcome":"disagreement","expect":{"replaced":false},"source":["code:internal/version/update.go"],"test":"internal/version/update_test.go::TestUpdateManifestAndChecksumsMustAgree","via":["test"],"logs":[],"noLog":"The metadata consistency check is local."} -->

#### Scenario: Avoid disconnecting the Worker permanently

- **WHEN** the requesting Hub and selected build have disjoint protocol ranges
- **THEN** the updater refuses the candidate before replacing the running installation.

[Source](../../../internal/version/update.go) · [TestUpdateProtocolOverlap](../../../internal/version/update_test.go)

<!-- transition {"id":"worker-update.range","from":"worker-update.candidate","to":"worker-update.refused","actor":"worker","event":"verify","outcome":"incompatible","expect":{"overlap":false,"installed":false},"source":["code:internal/version/update.go"],"test":"internal/version/update_test.go::TestUpdateProtocolOverlap","via":["test"],"logs":[],"noLog":"Compatibility comparison stops the local update."} -->

#### Scenario: Keep the newer executable by default

- **WHEN** the selected component is older and the local operator has not explicitly allowed downgrade
- **THEN** the updater does not download the archive or replace the executable. Remote requests cannot permit downgrade.

[Source](../../../internal/version/update.go) · [TestUpdateDowngrade](../../../internal/version/update_test.go)

<!-- transition {"id":"worker-update.downgrade","from":"worker-update.candidate","to":"worker-update.refused","actor":"worker","event":"verify","outcome":"downgrade","expect":{"archiveRequests":0,"installedChanged":false},"source":["code:internal/version/update.go"],"paths":["internal/worker/agent/selfupdate.go"],"test":"internal/version/update_test.go::TestUpdateDowngrade","via":["test"],"logs":[],"noLog":"Version comparison fails before installation."} -->

#### Scenario: Skip an unchanged component

- **WHEN** the selected release carries the already installed Worker component
- **THEN** the updater leaves the running build in place.

[Source](../../../internal/version/update.go) · [TestUpdateSkipsCarriedWorker](../../../internal/version/update_test.go)

<!-- transition {"id":"worker-update.carried","from":"worker-update.candidate","to":"worker-update.unchanged","actor":"worker","event":"verify","outcome":"carried","expect":{"executableChanged":false},"source":["code:internal/version/update.go","feature:self.update.component.v1"],"paths":["internal/version/manifest.go"],"test":"internal/version/update_test.go::TestUpdateSkipsCarriedWorker","via":["test"],"logs":[],"noLog":"The selection result reports the carried component."} -->

#### Scenario: Use the authenticated file handle

- **WHEN** the downloaded archive matches both signed digests and another file replaces its pathname
- **THEN** the installer cannot install the substitute. Only bytes from the verified archive can reach the executable.

[Source](../../../internal/version/update.go) · [TestUpdateOnlineInstallsNothingSwappedAfterVerification](../../../internal/version/update_cache_trust_unix_test.go)

<!-- transition {"id":"worker-update.verified","from":"worker-update.candidate","to":"worker-update.verified","actor":"worker","event":"verify","outcome":"verified","expect":{"substituteInstalled":false},"source":["code:internal/version/update.go"],"paths":["internal/version/archive.go"],"test":"internal/version/update_cache_trust_unix_test.go::TestUpdateOnlineInstallsNothingSwappedAfterVerification","via":["test"],"logs":[],"noLog":"The archive boundary test checks the actual extracted bytes."} -->

#### Scenario: Finish a local installation

- **WHEN** a compatible exact build is verified during a local update
- **THEN** the updater installs the requested executable at the trusted target.

[Source](../../../internal/version/update.go) · [TestUpdateInstallsExactVersion](../../../internal/version/update_test.go)

<!-- transition {"id":"worker-update.local-install","from":"worker-update.verified","to":"worker-update.installed","actor":"operator","event":"install","outcome":"local","end":true,"expect":{"installed":true},"source":["code:internal/version/update.go"],"paths":["internal/version/replace.go"],"test":"internal/version/update_test.go::TestUpdateInstallsExactVersion","via":["test"],"logs":[],"noLog":"The fixture verifies the installed file directly."} -->

### Requirement: Guard the next start and recover a failed trial

A remote update SHALL report a promptly known failure or expose later progress via status. It SHALL protect the previous binary and record a pending trial before restarting. Three unsuccessful starts within ten minutes SHALL trigger recovery at the next guard check. Clean stops SHALL NOT count as failures.

#### Scenario: Let the answer leave before restarting

- **WHEN** the remote installation completes quickly
- **THEN** the Worker schedules a restart after allowing the result to be written. The pending trial survives process exit.

[Source](../../../internal/worker/agent/selfupdate.go) · [TestWorkerUpdateAnswersBeforeTheRestartOfAFastInstall](../../../internal/worker/agent/selfupdate_test.go)

<!-- transition {"id":"worker-update.restart","from":"worker-update.verified","to":"worker-update.trial","actor":"worker","event":"install","outcome":"remote","requires":["remote","failed"],"expect":{"pendingTrial":true,"replyBeforeRestart":true},"source":["code:internal/worker/agent/selfupdate.go"],"test":"internal/worker/agent/selfupdate_test.go::TestWorkerUpdateAnswersBeforeTheRestartOfAFastInstall","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Report a delayed installation error

- **WHEN** the asynchronous job fails after the initial answer
- **THEN** status retains the failure and the running Worker is not claimed to be updated.

[Source](../../../internal/worker/agent/selfupdate.go) · [TestWorkerUpdateLateFailureStaysInTheStatus](../../../internal/worker/agent/selfupdate_test.go)

<!-- transition {"id":"worker-update.late-failure","from":"worker-update.verified","to":"worker-update.refused","actor":"worker","event":"install","outcome":"failed","expect":{"failureVisible":true},"source":["code:internal/worker/agent/selfupdate.go","op:worker_update_status","cli:worker_update_status"],"test":"internal/worker/agent/selfupdate_test.go::TestWorkerUpdateLateFailureStaysInTheStatus","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Commit a healthy trial

- **WHEN** the replacement maintains the required healthy connection for five minutes
- **THEN** the guard clears the pending update. The previous binary is no longer needed for crash recovery.

[Source](../../../internal/worker/agent/selfupdate.go) · [TestCrashGuardCommitsAfterAStableConnection](../../../internal/worker/agent/selfupdate_test.go)

<!-- transition {"id":"worker-update.stable","from":"worker-update.trial","to":"worker-update.installed","actor":"worker","event":"check","outcome":"stable","requires":["stable","disconnected","clean-stop","quarantine","rollback","recovery-blocked"],"expect":{"pending":false},"source":["code:internal/worker/agent/selfupdate.go"],"test":"internal/worker/agent/selfupdate_test.go::TestCrashGuardCommitsAfterAStableConnection","via":["test"],"logs":[],"noLog":"The guard probe checks its durable pending record."} -->

#### Scenario: Do not count mere uptime as health

- **WHEN** an enrolled replacement cannot reach the Hub
- **THEN** the guard remains pending despite elapsed time.

[Source](../../../internal/worker/agent/selfupdate.go) · [TestCrashGuardDoesNotCommitWhileTheHubIsUnreachable](../../../internal/worker/agent/selfupdate_test.go)

<!-- transition {"id":"worker-update.unreachable","from":"worker-update.trial","to":"worker-update.trial","actor":"worker","event":"check","outcome":"disconnected","stay":"Another check can observe restored connectivity.","expect":{"pending":true},"source":["code:internal/worker/agent/selfupdate.go"],"test":"internal/worker/agent/selfupdate_test.go::TestCrashGuardDoesNotCommitWhileTheHubIsUnreachable","via":["test"],"logs":[],"noLog":"Waiting does not settle the trial."} -->

#### Scenario: Discount a deliberate shutdown

- **WHEN** a trial ends through a clean stop before reaching its health threshold
- **THEN** the guard excludes that start from crash accounting.

[Source](../../../internal/worker/agent/selfupdate.go) · [TestCrashGuardIgnoresCleanStops](../../../internal/worker/agent/selfupdate_test.go)

<!-- transition {"id":"worker-update.clean","from":"worker-update.trial","to":"worker-update.trial","actor":"worker","event":"check","outcome":"clean-stop","stay":"A future launch can resume the trial.","expect":{"countsAsCrash":false},"source":["code:internal/worker/agent/selfupdate.go"],"test":"internal/worker/agent/selfupdate_test.go::TestCrashGuardIgnoresCleanStops","via":["test"],"logs":[],"noLog":"The test reads the pending start history."} -->

#### Scenario: Distinguish a running quarantined Worker from a crash

- **WHEN** the replacement remains healthy but the connection is in the recognized quarantine state
- **THEN** the guard can commit the trial without granting terminal access.

[Source](../../../internal/worker/agent/selfupdate.go) · [TestCrashGuardCommitsWhileQuarantined](../../../internal/worker/agent/selfupdate_test.go)

<!-- transition {"id":"worker-update.quarantine","from":"worker-update.trial","to":"worker-update.installed","actor":"worker","event":"check","outcome":"quarantine","expect":{"committed":true},"source":["code:internal/worker/agent/selfupdate.go"],"test":"internal/worker/agent/selfupdate_test.go::TestCrashGuardCommitsWhileQuarantined","via":["test"],"logs":[],"noLog":"The crash guard has no authority to alter access policy."} -->

#### Scenario: Restore the previous executable

- **WHEN** three prior failed starts fall inside the guard window
- **THEN** the guard restores the previous executable before ordinary modules start, and preserves rollback information for status.

[Source](../../../internal/worker/agent/selfupdate.go) · [TestCrashGuardRestoresThePreviousBinary](../../../internal/worker/agent/selfupdate_test.go)

<!-- transition {"id":"worker-update.rollback","from":"worker-update.trial","to":"worker-update.restored","actor":"worker","event":"check","outcome":"rollback","end":true,"expect":{"oldBinaryRestored":true},"source":["code:internal/worker/agent/selfupdate.go"],"paths":["internal/worker/agent/selfupdate_wire.go"],"test":"internal/worker/agent/selfupdate_test.go::TestCrashGuardRestoresThePreviousBinary","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Do not start against an incompatible database

- **WHEN** recovery requires a datastore restore and the previous database cannot be recovered
- **THEN** rollback stops with an error before the old executable can run against incompatible state.

[Source](../../../internal/worker/agent/selfupdate.go) · [TestRollbackStopsWhenTheDatabaseCannotBeRestored](../../../internal/worker/agent/selfupdate_test.go)

<!-- transition {"id":"worker-update.stopped","from":"worker-update.trial","to":"worker-update.recovery","actor":"worker","event":"check","outcome":"recovery-blocked","end":true,"expect":{"oldBinaryStarted":false},"source":["code:internal/worker/agent/selfupdate.go"],"test":"internal/worker/agent/selfupdate_test.go::TestRollbackStopsWhenTheDatabaseCannotBeRestored","via":["test"],"logs":[],"noLog":"A startup error is returned before the normal Worker runtime."} -->
