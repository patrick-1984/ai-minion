# Native, Device and Client Distributions Specification

## Purpose

Minion’s distribution forms have their own platform sets, selection rules and verification evidence. The effective version of a carried artifact remains its original build version.

## Requirements

### Requirement: Build platform artifacts with their recorded component versions

Worker archives and packages SHALL cover the platforms declared by the release builders. Builds SHALL embed the selected source and version metadata. Native packages and image smoke checks SHALL use the actual component build from the signed manifest.

#### Scenario: Build declared Worker archives for native platform families

- **WHEN** the selected release includes Linux, macOS or Windows Worker archives
- **THEN** the builders retain their supported CPU combinations, injected version and source metadata and archive layout

[Source](../../../scripts/release/build-worker-linux.sh) · [TestWorkerBuildersPreservePlatformsAndVersionMetadata](../../../scripts/releasecheck/config_test.go)

<!-- transition {"id":"distribution-artifacts.worker-archives","from":"distribution-artifacts.native-release-input","to":"distribution-artifacts.native-payload","actor":"release-runner","event":"build-native","outcome":"archives","entry":true,"requires":["archives","packages"],"expect":{"platformMatrixPreserved":true,"versionMetadataInjected":true},"source":["code:scripts/release/build-worker-linux.sh"],"paths":["scripts/release/build-worker-macos.sh","scripts/release/build-worker-windows.sh","scripts/release/worker-lib.sh"],"test":"scripts/releasecheck/config_test.go::TestWorkerBuildersPreservePlatformsAndVersionMetadata","via":["test"],"logs":[],"noLog":"The component scripts stage archive outputs before any draft assembly."} -->

#### Scenario: Build Debian and RPM packages with their install metadata

- **WHEN** the release selects the Linux package component
- **THEN** the package builder produces packages from the native binaries with their expected dependency and service recipe

[Source](../../../scripts/release/build-worker-packages.sh) · [TestWorkerPackageRecipe](../../../scripts/releasecheck/config_test.go)

<!-- transition {"id":"distribution-artifacts.worker-packages","from":"distribution-artifacts.native-release-input","to":"distribution-artifacts.native-payload","actor":"release-runner","event":"build-native","outcome":"packages","expect":{"debAndRpmPlanned":true,"serviceRecipePreserved":true},"source":["code:scripts/release/build-worker-packages.sh"],"paths":["deploy/nfpm/nfpm.yaml","deploy/systemd/minion-worker@.service"],"test":"scripts/releasecheck/config_test.go::TestWorkerPackageRecipe","via":["test"],"logs":[],"noLog":"Package construction writes release files and does not start a system service."} -->

#### Scenario: Test carried packages against the component version they contain

- **WHEN** smoke tests examine a package copied from an earlier release
- **THEN** the package assertions use the signed Worker component version

[Source](../../../test/smoke/deb.sh) · [TestPackagesUseTheWorkerComponentVersion](../../../test/smoke/containers_test.go)

<!-- transition {"id":"distribution-artifacts.carried-package","from":"distribution-artifacts.native-payload","to":"distribution-artifacts.artifact-verified","actor":"release-runner","event":"verify-native","outcome":"component-version","end":true,"expect":{"effectiveComponentVersionUsed":true},"source":["code:test/smoke/deb.sh"],"paths":["test/smoke/rpm.sh","scripts/release-manifest.sh"],"test":"test/smoke/containers_test.go::TestPackagesUseTheWorkerComponentVersion","via":["test"],"logs":[],"noLog":"The smoke test checks actual installed version without changing published channels."} -->

#### Scenario: Build a platform-complete Hub image under the exact version tag

- **WHEN** a Hub image is selected for building
- **THEN** the builder checks the configured platforms and initially publishes the exact version tag while channel aliases wait for promotion

[Source](../../../scripts/release/build-hub-image.sh) · [TestHubImageBuilderPublishesOnlyTheExactTag](../../../scripts/releasecheck/config_test.go)

<!-- transition {"id":"distribution-artifacts.exact-image","from":"distribution-artifacts.image-release-input","to":"distribution-artifacts.artifact-verified","actor":"release-runner","event":"build-hub-image","outcome":"exact-tag","entry":true,"end":true,"expect":{"exactTagOnly":true},"source":["code:scripts/release/build-hub-image.sh"],"paths":["scripts/assert-image-platforms.sh",".github/workflows/release.yml"],"test":"scripts/releasecheck/config_test.go::TestHubImageBuilderPublishesOnlyTheExactTag","via":["test"],"logs":[],"noLog":"The exact tag is the release staging identity."} -->

### Requirement: Keep Android Worker and controller artifacts independent

The Android Worker APK release SHALL retain its distinct Worker package, supported native ABIs and signing certificate. The controller SHALL be selected and verified as its own APK. APK-only release tags SHALL verify their exact tree, run required checks, sign only after the unsigned build and tests pass, and publish exactly the signed Worker APK and checksum evidence without selecting latest.

#### Scenario: Compile the Android native Worker before packaging

- **WHEN** CI is configured to build the Android native components
- **THEN** the native job builds and verifies the supported ARM ABIs for the Worker APK build

[Source](../../../.github/workflows/android-native.yml) · [Build and sign](../../../android/README.md)

<!-- transition {"id":"distribution-artifacts.android-native","from":"distribution-artifacts.android-ready","to":"distribution-artifacts.unsigned-apk","actor":"release-runner","event":"assemble-android","outcome":"worker","entry":true,"requires":["worker","controller"],"expect":{"arm64Built":true,"armv7Built":true},"source":["code:.github/workflows/android-native.yml","workflow:android-native.yml"],"paths":["scripts/android/build-native.sh","scripts/android/verify-elf.sh"],"test":"android/README.md::Build and sign","via":["manual"],"logs":[],"noLog":"The native job stages APK inputs without opening publication."} -->

#### Scenario: Select the controller independently of the Worker APK

- **WHEN** a full release lists android-controller in its plan
- **THEN** the plan selects controller build without forcing the Worker APK, and the controller has its own output verification

[Source](../../../scripts/release/build-android-controller.sh) · [TestReleaseSelectControllerIndependently](../../../scripts/releasecheck/plan_test.go)

<!-- transition {"id":"distribution-artifacts.controller-selection","from":"distribution-artifacts.android-ready","to":"distribution-artifacts.unsigned-apk","actor":"release-runner","event":"assemble-android","outcome":"controller","expect":{"controllerIndependentlySelected":true},"source":["code:scripts/release/build-android-controller.sh","workflow:android-apk.yml"],"paths":["scripts/release/select.sh","scripts/android/verify-apk.sh"],"test":"scripts/releasecheck/plan_test.go::TestReleaseSelectControllerIndependently","via":["test"],"logs":[],"noLog":"The selected controller build remains independent of the Worker version."} -->

#### Scenario: Require vet and exact-tree race evidence for APK-only publication

- **WHEN** an Android-specific tag begins a standalone release
- **THEN** vet remains scheduled and full race fallback runs when there is no verified matching CI tree

[Source](../../../.github/workflows/android-release.yml) · [TestAndroidTagKeepsVetAndRaceFallback](../../../scripts/releasecheck/workflow_test.go)

<!-- transition {"id":"distribution-artifacts.android-tag-evidence","from":"distribution-artifacts.unsigned-apk","to":"distribution-artifacts.android-tested","actor":"release-runner","event":"check-android-tag","outcome":"verified","expect":{"vetRequired":true,"raceFallbackRequiredWhenMissing":true},"source":["code:.github/workflows/android-release.yml","workflow:android-release.yml"],"paths":["scripts/release/ci-evidence.sh"],"test":"scripts/releasecheck/workflow_test.go::TestAndroidTagKeepsVetAndRaceFallback","via":["test"],"logs":[],"noLog":"The Android test gate runs before signing."} -->

#### Scenario: Require checks and the exact unsigned build before APK signing

- **WHEN** the Android release reaches its signing step
- **THEN** the workflow’s signing job depends on successful exact evidence, required tests and the unsigned APK build

[Source](../../../.github/workflows/android-release.yml) · [TestAndroidReleaseWaitsForTheUnsignedBuildAndTestsBeforeSigning](../../../scripts/releasecheck/workflow_test.go)

<!-- transition {"id":"distribution-artifacts.android-sign-gate","from":"distribution-artifacts.android-tested","to":"distribution-artifacts.signed-apk","actor":"release-runner","event":"sign-android","outcome":"verified","expect":{"signNeedsUnsignedBuild":true,"signNeedsTests":true},"source":["code:.github/workflows/android-release.yml","workflow:android-sign.yml","workflow:android-apk.yml"],"paths":[".github/workflows/android-apk.yml",".github/workflows/android-sign.yml","scripts/android/verify-apk.sh"],"test":"scripts/releasecheck/workflow_test.go::TestAndroidReleaseWaitsForTheUnsignedBuildAndTestsBeforeSigning","via":["test"],"logs":[],"noLog":"APK signing produces authenticated bytes before release."} -->

#### Scenario: Verify carried Android Worker and controller with independent signed digests

- **WHEN** a component release carries Android package bytes forward
- **THEN** carry verification checks each APK against the applicable signed checksums and packaging evidence

[Source](../../../scripts/release/carry.sh) · [TestReleaseCarryChecksBothSignedAPKDigests](../../../scripts/releasecheck/assets_test.go)

<!-- transition {"id":"distribution-artifacts.signed-controller","from":"distribution-artifacts.signed-apk","to":"distribution-artifacts.signed-apk","actor":"release-runner","event":"verify-apk-carry","outcome":"pinned","stay":"Use its independently verified component build in the signed release manifest.","expect":{"workerApkDigestChecked":true,"controllerApkDigestChecked":true},"source":["code:scripts/release/carry.sh"],"paths":["scripts/android/verify-apk.sh",".github/workflows/android-sign.yml"],"test":"scripts/releasecheck/assets_test.go::TestReleaseCarryChecksBothSignedAPKDigests","via":["test"],"logs":[],"noLog":"Verification reads the selected APKs and emits candidate integrity evidence."} -->

#### Scenario: Publish only the Android Worker APK and checksum evidence

- **WHEN** an APK-only tag succeeds through the unsigned build, test and signing gates
- **THEN** the public release contains exactly the Worker APK, checksums and signature bundle with latest disabled

[Source](../../../.github/workflows/android-release.yml) · [Build and sign](../../../android/README.md)

<!-- transition {"id":"distribution-artifacts.android-only-public","from":"distribution-artifacts.signed-apk","to":"distribution-artifacts.artifact-verified","actor":"release-runner","event":"publish-android","outcome":"published","end":true,"expect":{"payloadCount":3,"latest":false},"source":["code:.github/workflows/android-release.yml","workflow:android-release.yml"],"test":"android/README.md::Build and sign","via":["manual"],"logs":[],"noLog":"Standalone APK publication uses its own tag family."} -->

### Requirement: Keep reduced and optional distributions on their own lifecycle

Thin Worker preview releases SHALL use their separately validated platform payloads, checksum list and prerelease flags. Tray builds SHALL remain optional desktop binaries. The packaged harness guidance SHALL match the public CLI and MCP integration guide.

#### Scenario: Gate thin preview on core and device build jobs

- **WHEN** a thin-v tag is submitted for the thin Worker preview
- **THEN** the workflow builds the selected thin platforms and attaches the computed SHA256SUMS to a non-latest prerelease

[Source](../../../.github/workflows/thin-workers.yml) · [Build and test](../../../clients/README.md)

<!-- transition {"id":"distribution-artifacts.thin-preview","from":"distribution-artifacts.thin-distribution","to":"distribution-artifacts.thin-public","actor":"release-runner","event":"publish-thin","outcome":"prerelease","entry":true,"end":true,"expect":{"prerelease":true,"latest":false,"checksumsPresent":true},"source":["code:.github/workflows/thin-workers.yml","workflow:thin-workers.yml"],"paths":["clients/RELEASE_NOTES.md"],"test":"clients/README.md::Build and test","via":["manual"],"logs":[],"noLog":"The workflow publishes the separately named preview tag."} -->

#### Scenario: Offer a separately packaged desktop tray

- **WHEN** the selected release includes an optional tray component
- **THEN** tray packages remain separate from the headless Worker archives and the client runs its version’s desktop checks

[Source](../../../.github/workflows/tray.yml) · [Build it yourself](../../../docs/guides/tray.md)

<!-- transition {"id":"distribution-artifacts.tray-artifact","from":"distribution-artifacts.desktop-distribution","to":"distribution-artifacts.tray-tested","actor":"release-runner","event":"build-tray","outcome":"separate","entry":true,"end":true,"expect":{"separateTrayArtifact":true,"headlessWorkerUnaffected":true},"source":["code:.github/workflows/tray.yml","workflow:tray.yml"],"paths":["scripts/tray-package.sh","scripts/check-headless.sh"],"test":"docs/guides/tray.md::Build it yourself","via":["manual"],"logs":[],"noLog":"The optional tray artifact does not instruct a Worker to start a GUI."} -->

#### Scenario: Keep packaged Claude and Codex plugin metadata valid

- **WHEN** a distribution includes the bundled Minion harness integration assets
- **THEN** the checked manifests describe the shipped skill and setup command package

[Source](../../../plugins/minion/.claude-plugin/plugin.json) · [TestManifestsAreValid](../../../internal/llmguide/llmguide_test.go)

<!-- transition {"id":"distribution-artifacts.mcp-plugin","from":"distribution-artifacts.desktop-distribution","to":"distribution-artifacts.plugin-checked","actor":"release-runner","event":"check-plugin","outcome":"manifest-valid","entry":true,"end":true,"expect":{"manifestsValid":true},"source":["code:plugins/minion/.claude-plugin/plugin.json"],"paths":["plugins/minion/.codex-plugin/plugin.json","plugins/minion/commands/setup.md"],"test":"internal/llmguide/llmguide_test.go::TestManifestsAreValid","via":["test"],"logs":[],"noLog":"The manifest test verifies packaged metadata without installing a plugin from an external marketplace."} -->

#### Scenario: Run scoped federation integration cases against Keycloak

- **WHEN** the repository OIDC workflow starts its ephemeral configured Keycloak test service
- **THEN** the round-trip tests check that mapped identity-provider roles confer the expected Hub actor role

[Source](../../../.github/workflows/oidc.yml) · [TestKeycloakAdminGroupGivesAdminRole](../../../test/oidc/keycloak_test.go)

<!-- transition {"id":"distribution-artifacts.oidc-check","from":"distribution-artifacts.federation-candidate","to":"distribution-artifacts.federation-tested","actor":"release-runner","event":"test-oidc","outcome":"verified","entry":true,"end":true,"expect":{"adminRoleMapped":true},"source":["code:.github/workflows/oidc.yml","workflow:oidc.yml"],"paths":["test/oidc/realm.json"],"test":"test/oidc/keycloak_test.go::TestKeycloakAdminGroupGivesAdminRole","via":["test"],"logs":[],"noLog":"The workflow tests an isolated fixture identity provider."} -->
