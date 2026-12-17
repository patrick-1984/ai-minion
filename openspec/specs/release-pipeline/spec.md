# Release Build, Verification and Promotion Specification

## Purpose

The release workflow plans exact-tag artifacts, builds or verifies each payload, and constructs a signed draft. A separate promotion workflow proves the tested draft and updates the public release and eligible channels.

## Requirements

### Requirement: Plan explicit artifacts for the tagged source

A full release SHALL use the tagged tree and the explicit artifact selection in its committed release plan or authorized dispatch input. A first release with no compatible carry baseline SHALL build every required artifact. Later releases SHALL refuse stale, unknown or empty plans and shall require a published predecessor when carrying.

#### Scenario: Read the exact tag’s explicit component list

- **WHEN** a final or candidate full release workflow starts for a validated tag
- **THEN** the planner emits the selected build set and carried artifact set from the exact committed instructions

[Source](../../../scripts/release/select.sh) · [TestReleaseSelectUsesExplicitArtifactList](../../../scripts/releasecheck/plan_test.go)

<!-- transition {"id":"release-pipeline.plan","from":"release-pipeline.source-selected","to":"release-pipeline.artifact-plan","actor":"release-runner","event":"plan-release","outcome":"selected","entry":true,"requires":["selected","invalid","missing-predecessor","first-full"],"expect":{"onlyNamedBuilds":true,"remainingArtifactsCarried":true},"source":["code:scripts/release/select.sh","workflow:release.yml"],"paths":["release/ARTIFACTS",".github/workflows/release.yml"],"test":"scripts/releasecheck/plan_test.go::TestReleaseSelectUsesExplicitArtifactList","via":["test"],"logs":[],"noLog":"Planning computes the build matrix and does not publish artifacts."} -->

#### Scenario: Refuse missing, malformed or stale release instructions

- **WHEN** the tag differs from the committed version or the artifact selection is missing or unknown
- **THEN** planning fails before emitting a build set

[Source](../../../scripts/release/select.sh) · [TestReleaseSelectRejectsInvalidOrMissingInstructions](../../../scripts/releasecheck/plan_test.go)

<!-- transition {"id":"release-pipeline.invalid-plan","from":"release-pipeline.source-selected","to":"release-pipeline.plan-refused","actor":"release-runner","event":"plan-release","outcome":"invalid","end":true,"expect":{"planEmitted":false},"source":["code:scripts/release/select.sh"],"paths":[".github/workflows/release.yml"],"test":"scripts/releasecheck/plan_test.go::TestReleaseSelectRejectsInvalidOrMissingInstructions","via":["test"],"logs":[],"noLog":"Invalid plans do not start draft assembly."} -->

#### Scenario: Stop when an intervening stable predecessor is unpublished

- **WHEN** the selected release depends on a nearer stable tag or draft that has not been published
- **THEN** the planner refuses to carry a baseline across that unresolved release

[Source](../../../scripts/release/select.sh) · [TestReleaseSelectRejectsAnUnpublishedPredecessor](../../../scripts/releasecheck/plan_test.go)

<!-- transition {"id":"release-pipeline.missing-previous","from":"release-pipeline.source-selected","to":"release-pipeline.plan-refused","actor":"release-runner","event":"plan-release","outcome":"missing-predecessor","end":true,"expect":{"planEmitted":false},"source":["code:scripts/release/select.sh"],"paths":["scripts/release/carry.sh"],"test":"scripts/releasecheck/plan_test.go::TestReleaseSelectRejectsAnUnpublishedPredecessor","via":["test"],"logs":[],"noLog":"The release planner does not change tags or draft assets."} -->

#### Scenario: Allow the first release to build the complete set

- **WHEN** there is no previous stable release and the operator explicitly selects all
- **THEN** the planner emits a full build plan with no carried set

[Source](../../../scripts/release/select.sh) · [TestReleaseSelectAllAllowsFirstRelease](../../../scripts/releasecheck/plan_test.go)

<!-- transition {"id":"release-pipeline.first-full","from":"release-pipeline.source-selected","to":"release-pipeline.artifact-plan","actor":"release-runner","event":"plan-release","outcome":"first-full","expect":{"allBuilt":true,"carryCount":0},"source":["code:scripts/release/select.sh"],"paths":[".github/workflows/release.yml"],"test":"scripts/releasecheck/plan_test.go::TestReleaseSelectAllAllowsFirstRelease","via":["test"],"logs":[],"noLog":"A full build plan avoids reading payloads from a nonexistent predecessor."} -->

### Requirement: Require CI, integration and platform evidence for the exact release tree

The release workflow SHALL accept an eligible successful run for the exact checkout or a PR run whose tested commit tree and second parent prove equivalent source. Suitable pending runs may be awaited within a bound. Missing reusable evidence SHALL select fresh workflows, and failed trusted runs SHALL stop the release.

#### Scenario: Reuse successful checks for the exact tagged checkout

- **WHEN** a successful qualifying CI and end-to-end attempt reported the exact tagged SHA
- **THEN** the release trusts the matching test evidence without requiring another equivalent run

[Source](../../../scripts/release/ci-evidence.sh) · [TestCIEvidenceAcceptsExactSHA](../../../scripts/releasecheck/ci_evidence_test.go)

<!-- transition {"id":"release-pipeline.ci-exact","from":"release-pipeline.artifact-plan","to":"release-pipeline.tested-source","actor":"release-runner","event":"evaluate-ci","outcome":"exact","requires":["exact","pr-tree","rerun","required-windows"],"expect":{"ciTrusted":true,"e2eTrusted":true},"source":["code:scripts/release/ci-evidence.sh","workflow:ci.yml","workflow:e2e.yml"],"paths":[".github/workflows/release.yml"],"test":"scripts/releasecheck/ci_evidence_test.go::TestCIEvidenceAcceptsExactSHA","via":["test"],"logs":[],"noLog":"Evidence selection reads hosted run metadata without changing runs."} -->

#### Scenario: Reuse PR evidence only for the equivalent source tree

- **WHEN** a successful PR check reports its actual tested merge commit for the recorded run attempt
- **THEN** the verifier checks that merge’s tree and PR parent against the release tree before trusting it

[Source](../../../scripts/release/ci-evidence.sh) · [TestCIEvidenceChecksPRTreeBeforeReusingIt](../../../scripts/releasecheck/ci_evidence_test.go)

<!-- transition {"id":"release-pipeline.ci-pr-tree","from":"release-pipeline.artifact-plan","to":"release-pipeline.tested-source","actor":"release-runner","event":"evaluate-ci","outcome":"pr-tree","expect":{"sameTreeRequired":true,"wrongTreeTrusted":false},"source":["code:scripts/release/ci-evidence.sh"],"paths":[".github/workflows/release.yml"],"test":"scripts/releasecheck/ci_evidence_test.go::TestCIEvidenceChecksPRTreeBeforeReusingIt","via":["test"],"logs":[],"noLog":"The evidence gate checks the hosted attempt and Git object without editing either."} -->

#### Scenario: Run fresh checks when suitable evidence is missing

- **WHEN** the tagged source has no successful, reusable exact-tree evidence
- **THEN** the plan keeps the required checks enabled for the release workflow and distinguishes unavailable evidence from API failure

[Source](../../../scripts/release/ci-evidence.sh) · [TestCIEvidenceSeparatesMissingRunsFromAPIErrors](../../../scripts/releasecheck/ci_evidence_test.go)

<!-- transition {"id":"release-pipeline.ci-missing","from":"release-pipeline.artifact-plan","to":"release-pipeline.checks-needed","actor":"release-runner","event":"evaluate-ci","outcome":"rerun","expect":{"missingChecksTrusted":false,"apiFailureAcceptedAsMissing":false},"source":["code:scripts/release/ci-evidence.sh"],"paths":[".github/workflows/release.yml"],"test":"scripts/releasecheck/ci_evidence_test.go::TestCIEvidenceSeparatesMissingRunsFromAPIErrors","via":["test"],"logs":[],"noLog":"The gate reports eligibility for reuse. Separate jobs run required checks."} -->

#### Scenario: Require native Windows release evidence for Windows artifacts

- **WHEN** the release plan selects a Windows Worker or tray artifact
- **THEN** the release gate includes native Windows evidence for the candidate

[Source](../../../scripts/release/ci-evidence.sh) · [TestReleaseWorkflowRequiresNativeWindowsEvidence](../../../scripts/releasecheck/workflow_test.go)

<!-- transition {"id":"release-pipeline.windows-checks","from":"release-pipeline.artifact-plan","to":"release-pipeline.checks-needed","actor":"release-runner","event":"evaluate-ci","outcome":"required-windows","expect":{"windowsEvidenceRequiredWhenSelected":true},"source":["code:scripts/release/ci-evidence.sh","workflow:windows.yml"],"paths":[".github/workflows/release.yml",".github/workflows/windows.yml"],"test":"scripts/releasecheck/workflow_test.go::TestReleaseWorkflowRequiresNativeWindowsEvidence","via":["test"],"logs":[],"noLog":"The release checks job eligibility before attaching any Windows artifact."} -->

#### Scenario: Gate draft on required checks and assembled same-run outputs

- **WHEN** fresh required checks and selected build jobs run on the release candidate
- **THEN** the workflow cannot assemble the draft unless its accepted test and output dependencies succeed

[Source](../../../.github/workflows/release.yml) · [TestReleaseWorkflowGatesDraftAssemblyOnTheE2EJobs](../../../scripts/releasecheck/e2e_workflow_test.go)

<!-- transition {"id":"release-pipeline.ci-new-pass","from":"release-pipeline.checks-needed","to":"release-pipeline.tested-source","actor":"release-runner","event":"finish-ci","outcome":"green","expect":{"e2eGatePresent":true},"source":["code:.github/workflows/release.yml","workflow:e2e.yml"],"paths":[".github/workflows/e2e.yml"],"test":"scripts/releasecheck/e2e_workflow_test.go::TestReleaseWorkflowGatesDraftAssemblyOnTheE2EJobs","via":["test"],"logs":[],"noLog":"The check outcome is a release prerequisite before upload."} -->

### Requirement: Assemble and verify every draft payload before publication

The release SHALL carry exact bytes only from verified prior signed metadata and payloads, and identify effective component builds in the new signed manifest. It SHALL attach signatures and a complete checksum inventory to a draft. It SHALL refuse to replace a published release.

#### Scenario: Carry and verify the predecessor’s exact payloads

- **WHEN** the plan leaves one or more already-built components unchanged
- **THEN** the workflow verifies the predecessor’s signature and checksums, and uses the identical payload bytes

[Source](../../../scripts/release/carry.sh) · [TestReleaseCarryVerifiesExactPriorPayloads](../../../scripts/releasecheck/assets_test.go)

<!-- transition {"id":"release-pipeline.verified-carry","from":"release-pipeline.tested-source","to":"release-pipeline.draft-staging","actor":"release-runner","event":"assemble-artifacts","outcome":"carried","expect":{"carriedBytesEqual":true,"unsignedCarryAccepted":false},"source":["code:scripts/release/carry.sh"],"paths":["scripts/release/carry-lib.sh"],"test":"scripts/releasecheck/assets_test.go::TestReleaseCarryVerifiesExactPriorPayloads","via":["test"],"logs":[],"noLog":"The carry operation stages payload bytes for the candidate and changes no channel."} -->

#### Scenario: Record each built or carried component version

- **WHEN** the release contains distinct build versions across rebuilt and carried components
- **THEN** the generated manifest associates each component and exact asset digest with the effective build origin

[Source](../../../scripts/release-manifest.sh) · [TestReleaseManifestRecordsMixedBuildTags](../../../scripts/releasecheck/manifest_test.go)

<!-- transition {"id":"release-pipeline.current-manifest","from":"release-pipeline.draft-staging","to":"release-pipeline.draft-staging","actor":"release-runner","event":"write-manifest","outcome":"recorded","stay":"Use these recorded components when verifying the draft and selecting install checks.","expect":{"mixedComponentsRecorded":true},"source":["code:scripts/release-manifest.sh"],"paths":["scripts/release/checksums.sh"],"test":"scripts/releasecheck/manifest_test.go::TestReleaseManifestRecordsMixedBuildTags","via":["test"],"logs":[],"noLog":"Manifest generation writes release files without publishing them."} -->

#### Scenario: Refuse an incomplete signed payload inventory

- **WHEN** one expected platform payload is missing from assembled build or carry output
- **THEN** checksum generation refuses the incomplete result before the draft can be signed

[Source](../../../scripts/release/checksums.sh) · [TestReleaseChecksumsRequireEveryPayload](../../../scripts/releasecheck/checksums_test.go)

<!-- transition {"id":"release-pipeline.complete-checksums","from":"release-pipeline.draft-staging","to":"release-pipeline.draft-blocked","actor":"release-runner","event":"prepare-draft","outcome":"missing-payload","end":true,"requires":["missing-payload","draft","already-public"],"expect":{"incompletePayloadAccepted":false},"source":["code:scripts/release/checksums.sh"],"paths":[".github/workflows/release.yml"],"test":"scripts/releasecheck/checksums_test.go::TestReleaseChecksumsRequireEveryPayload","via":["test"],"logs":[],"noLog":"Checksum validation does not start draft upload."} -->

#### Scenario: Attach same-run selected outputs and assemble a draft only

- **WHEN** required checks and exact build, signature and carried payload checks pass
- **THEN** the release workflow attaches the signed material to a draft and leaves publication to its separate gate

[Source](../../../.github/workflows/release.yml) · [TestReleaseWorkflowIsPinnedAndNeverPublishes](../../../scripts/releasecheck/workflow_test.go)

<!-- transition {"id":"release-pipeline.draft","from":"release-pipeline.draft-staging","to":"release-pipeline.draft-ready","actor":"release-runner","event":"prepare-draft","outcome":"draft","expect":{"draftPath":true,"releasedByBuildWorkflow":false},"source":["code:.github/workflows/release.yml","workflow:release.yml"],"paths":["scripts/release/publish-draft.sh","scripts/release/sign.sh"],"test":"scripts/releasecheck/workflow_test.go::TestReleaseWorkflowIsPinnedAndNeverPublishes","via":["test"],"logs":[],"noLog":"The build workflow creates a draft and leaves the public channel unmodified."} -->

#### Scenario: Protect an existing public version from draft replacement

- **WHEN** an operator reruns draft assembly for a tag whose release is already public
- **THEN** the draft helper refuses to delete or replace that published release

[Source](../../../scripts/release/publish-draft.sh) · [TestReleaseDraftReplacementNeverDeletesPublicRelease](../../../scripts/releasecheck/draft_test.go)

<!-- transition {"id":"release-pipeline.retain-public","from":"release-pipeline.draft-staging","to":"release-pipeline.draft-blocked","actor":"release-runner","event":"prepare-draft","outcome":"already-public","end":true,"expect":{"publicReleaseDeleted":false},"source":["code:scripts/release/publish-draft.sh"],"paths":[".github/workflows/release.yml"],"test":"scripts/releasecheck/draft_test.go::TestReleaseDraftReplacementNeverDeletesPublicRelease","via":["test"],"logs":[],"noLog":"The replacement check exits before changing the published release."} -->

### Requirement: Promote only a pinned verified draft under the publication locks

Promotion SHALL pin the same release files and image digest proved by smoke tests. It SHALL verify signature, asset completeness and bytes before and after publication. Candidate promotion SHALL publish a prerelease without moving stable channels. A final promotion SHALL advance eligible channels monotonically and attempt rollback if its publication phase fails.

#### Scenario: Require only the planned smoke jobs and bootstrap

- **WHEN** a signed draft contains an explicitly rebuilt subset with carried components
- **THEN** the smoke plan checks rebuilt platforms and bootstrap and accepts only the expected job results

[Source](../../../.github/workflows/smoke.yml) · [TestSmokeGateOnlyAllowsThePlannedResults](../../../test/smoke/scripts_test.go)

<!-- transition {"id":"release-pipeline.smoke-plan","from":"release-pipeline.draft-ready","to":"release-pipeline.smoke-passed","actor":"release-runner","event":"smoke-release","outcome":"green","expect":{"plannedJobsRequired":true,"unplannedSkipsAccepted":true},"source":["code:.github/workflows/smoke.yml","workflow:smoke.yml"],"paths":["test/smoke/common.sh"],"test":"test/smoke/scripts_test.go::TestSmokeGateOnlyAllowsThePlannedResults","via":["test"],"logs":[],"noLog":"Smoke verifies installation and leaves the publication state unchanged."} -->

#### Scenario: Recheck the tested release inventory and exact image

- **WHEN** the promotion workflow acquires its locks after smoke passes
- **THEN** the gate rechecks the signed release inventory and pinned image digest before any public transition

[Source](../../../.github/workflows/publish.yml) · [TestPublishPinsTheTestedArtifacts](../../../test/smoke/workflows_test.go)

<!-- transition {"id":"release-pipeline.pin","from":"release-pipeline.smoke-passed","to":"release-pipeline.promotion-ready","actor":"release-runner","event":"pin-tested-artifacts","outcome":"pinned","expect":{"testArtifactPinRequired":true},"source":["code:.github/workflows/publish.yml","workflow:publish.yml"],"paths":["test/smoke/pin.sh"],"test":"test/smoke/workflows_test.go::TestPublishPinsTheTestedArtifacts","via":["test"],"logs":[],"noLog":"Pinning verifies the payloads and changes no channels."} -->

#### Scenario: Refuse a moved or replaced artifact

- **WHEN** a candidate payload differs from the verified signed bytes before promotion
- **THEN** the release fails verification without becoming a valid promoted payload

[Source](../../../test/smoke/common.sh) · [TestVerifyRejectsATamperedAsset](../../../test/smoke/scripts_test.go)

<!-- transition {"id":"release-pipeline.mutated-payload","from":"release-pipeline.smoke-passed","to":"release-pipeline.draft-blocked","actor":"release-runner","event":"pin-tested-artifacts","outcome":"refused","end":true,"requires":["pinned","refused"],"expect":{"changedPayloadAccepted":false},"source":["code:test/smoke/common.sh"],"paths":["test/smoke/pin.sh"],"test":"test/smoke/scripts_test.go::TestVerifyRejectsATamperedAsset","via":["test"],"logs":[],"noLog":"Verification fails before publication can move a channel."} -->

#### Scenario: Publish a release candidate without moving stable channels

- **WHEN** an authorized promotion uses a verified release-candidate tag
- **THEN** the release becomes a prerelease and the stable image channels keep their prior values

[Source](../../../test/smoke/promote.sh) · [TestPromoteCandidateMovesNothing](../../../test/smoke/promote_test.go)

<!-- transition {"id":"release-pipeline.candidate","from":"release-pipeline.promotion-ready","to":"release.public-candidate","actor":"release-runner","event":"promote-release","outcome":"candidate","requires":["candidate","stable","rolled-back","rollback-incomplete"],"expect":{"prerelease":true,"stableChannelsMoved":false},"source":["code:test/smoke/promote.sh"],"paths":["test/smoke/channels.sh"],"test":"test/smoke/promote_test.go::TestPromoteCandidateMovesNothing","via":["test"],"logs":[],"noLog":"The promotion record changes the candidate release flag while leaving stable aliases alone."} -->

#### Scenario: Publish the chosen final release and move eligible channels

- **WHEN** the verified final release’s promotion plan permits advancing channel pointers
- **THEN** the release is public and the eligible image channels point at the tested digest

[Source](../../../test/smoke/promote.sh) · [TestPromoteFinalPublishesAndMovesChannels](../../../test/smoke/promote_test.go)

<!-- transition {"id":"release-pipeline.stable","from":"release-pipeline.promotion-ready","to":"release.public-stable","actor":"release-runner","event":"promote-release","outcome":"stable","expect":{"public":true,"movedChannelsUseTestedDigest":true},"source":["code:test/smoke/promote.sh"],"paths":["test/smoke/channels.sh"],"test":"test/smoke/promote_test.go::TestPromoteFinalPublishesAndMovesChannels","via":["test"],"logs":[],"noLog":"Platform state and checksum records are the public transition outputs."} -->

#### Scenario: Restore the earlier public state after a partial promotion failure

- **WHEN** a failure occurs after this run changed release or channel state
- **THEN** the helper restores what it changed where supported and reports the failed promotion

[Source](../../../test/smoke/promote.sh) · [TestPromoteFailuresRestoreThePreviousState](../../../test/smoke/promote_test.go)

<!-- transition {"id":"release-pipeline.restore","from":"release-pipeline.promotion-ready","to":"release-pipeline.promotion-failed","actor":"release-runner","event":"promote-release","outcome":"rolled-back","end":true,"expect":{"promotionSucceeded":false,"previousStateRestored":true},"source":["code:test/smoke/promote.sh"],"paths":[".github/workflows/publish.yml"],"test":"test/smoke/promote_test.go::TestPromoteFailuresRestoreThePreviousState","via":["test"],"logs":[],"noLog":"The script reports its attempted rollback and returns the original nonzero failure."} -->

#### Scenario: Report a rollback failure or an unremovable new tag

- **WHEN** a registry or release restoration operation cannot reverse a promotion effect
- **THEN** the helper reports the remaining state and returns nonzero

[Source](../../../test/smoke/promote.sh) · [TestPromoteReportsAnIncompleteRollback](../../../test/smoke/promote_test.go)

<!-- transition {"id":"release-pipeline.incomplete","from":"release-pipeline.promotion-ready","to":"release-pipeline.promotion-failed","actor":"release-runner","event":"promote-release","outcome":"rollback-incomplete","end":true,"expect":{"rollbackIncompleteReported":true,"success":false},"source":["code:test/smoke/promote.sh"],"test":"test/smoke/promote_test.go::TestPromoteReportsAnIncompleteRollback","via":["test"],"logs":[],"noLog":"The script reports the incomplete restoration on its own error output."} -->

#### Scenario: Keep newer channels when an older release also promotes

- **WHEN** overlapping promotion attempts include releases from different stable versions
- **THEN** the later decision uses current public channel state and does not move an eligible channel backward

[Source](../../../test/smoke/promote.sh) · [TestOverlappingPromotionsNeverMoveChannelsBackwards](../../../test/smoke/promote_test.go)

<!-- transition {"id":"release-pipeline.monotonic","from":"release-pipeline.promotion-ready","to":"release-pipeline.promotion-ready","actor":"release-runner","event":"replan-channel","outcome":"monotonic","stay":"Promote only the channels still eligible under current public releases.","expect":{"newerChannelPreserved":true},"source":["code:test/smoke/promote.sh"],"paths":["test/smoke/channels.sh"],"test":"test/smoke/promote_test.go::TestOverlappingPromotionsNeverMoveChannelsBackwards","via":["test"],"logs":[],"noLog":"The channel plan reads and compares versions while holding publication locks."} -->
