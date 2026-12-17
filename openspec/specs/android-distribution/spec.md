# Android Component Build and Verification Specification

## Purpose

Worker and Controller Android artifacts are built and verified as separate components. Each artifact’s native contents and manifest describe only the authority applicable to that package.

## Requirements

### Requirement: Verify the selected package and native artifacts before signing

The release pipeline SHALL build the selected Android component, validate package structure and reject mismatches before signing. Controller-only management and pairing code shall remain outside the Worker APK.

#### Scenario: Verify the Worker’s pinned native build for both supported ABIs

- **WHEN** the native build workflow compiles the bundled Worker, launcher and terminal server from the pinned inputs
- **THEN** the build emits a hash manifest and runs the ELF checks for the selected ABI before artifacts are accepted

[Source](../../../.github/workflows/android-native.yml) · [verify-elf.sh](../../../scripts/android/verify-elf.sh)

<!-- transition {"id":"android-distribution.native-build","from":"android-distribution.build","to":"android-distribution.native-verified","actor":"runner","event":"native-build","outcome":"verified","entry":true,"expect":{"elf_checks_required":true,"native_manifest_written":true},"source":["code:.github/workflows/android-native.yml","workflow:android-native.yml"],"paths":["scripts/android/build-native.sh","scripts/android/verify-elf.sh","android/native/versions.lock"],"test":"scripts/android/verify-elf.sh","via":["test"],"logs":[],"noLog":"The build gate relies on the native verifier and does not run a device."} -->

#### Scenario: Check the unsigned Worker APK contents

- **WHEN** the Worker APK pipeline packages the verified Worker native build
- **THEN** the Worker carries the launcher, console server and native Worker for the supported ABIs. The verifier rejects a Worker APK with the Controller management receiver or pairing provider

[Source](../../../.github/workflows/android-apk.yml) · [verify-apk.sh](../../../scripts/android/verify-apk.sh)

<!-- transition {"id":"android-distribution.unsigned-worker-apk","from":"android-distribution.native-verified","to":"android-distribution.worker-unsigned-checked","actor":"runner","event":"verify-apk","outcome":"worker-checked","expect":{"worker_abis_checked":true,"controller_admin_receiver_present":false},"source":["code:.github/workflows/android-apk.yml","workflow:android-apk.yml"],"paths":["scripts/android/verify-apk.sh","scripts/android/build-apk.sh"],"test":"scripts/android/verify-apk.sh","via":["test"],"logs":[],"noLog":"The package verifier inspects manifest and binary members."} -->

#### Scenario: Build and verify the Controller separately

- **WHEN** the component release selects the Controller alone
- **THEN** the independent Controller build compiles its own JNI library and verifies that library for both supported ABIs, along with its provisioning manifest and signature permissions. The Worker native build and Worker APK build are skipped

[Source](../../../.github/workflows/android-apk.yml) · [TestReleaseSelectControllerIndependently](../../../scripts/releasecheck/plan_test.go)

<!-- transition {"id":"android-distribution.unsigned-controller-apk","from":"android-distribution.controller-build","to":"android-distribution.controller-unsigned-checked","actor":"runner","event":"verify-apk","outcome":"controller-checked","entry":true,"expect":{"worker_native_build_required":false,"worker_apk_built":false,"controller_abi_checks_required":true},"source":["code:.github/workflows/android-apk.yml"],"paths":["scripts/android/verify-apk.sh","scripts/android/build-controller-apk.sh","scripts/release/build-android-controller.sh","scripts/release/select.sh"],"test":"scripts/releasecheck/plan_test.go::TestReleaseSelectControllerIndependently","via":["test"],"logs":[],"noLog":"The component-selection fixture checks independence. The required package checks are anchored in the Android verifier."} -->

#### Scenario: Keep the Worker tag scoped and block signing until verification

- **WHEN** an Android Worker release tag selects the Worker component
- **THEN** the release workflow requires the exact evidence and tests plus the unsigned build before signing. The Controller is outside that tag’s scope

[Source](../../../.github/workflows/android-release.yml) · [TestAndroidReleaseWaitsForTheUnsignedBuildAndTestsBeforeSigning](../../../scripts/releasecheck/workflow_test.go)

<!-- transition {"id":"android-distribution.release-checks","from":"android-distribution.worker-unsigned-checked","to":"android-distribution.signing-admitted","actor":"runner","event":"gate-release","outcome":"approved","expect":{"worker_tag_builds_controller":false,"unsigned_verification_required":true,"tests_required_before_signing":true},"source":["code:.github/workflows/android-release.yml","workflow:android-release.yml"],"paths":[".github/workflows/android-apk.yml"],"test":"scripts/releasecheck/workflow_test.go::TestAndroidReleaseWaitsForTheUnsignedBuildAndTestsBeforeSigning","via":["test"],"logs":[],"noLog":"The source-level workflow test checks required jobs and conditions."} -->

#### Scenario: Pass only the selected Controller package to signing

- **WHEN** a tagged component release selects the Controller alone and its unsigned APK build succeeds
- **THEN** the reusable signing workflow receives the Controller selection and does not receive a Worker selection or require a newly built Worker APK

[Source](../../../.github/workflows/release.yml) · [TestAndroidReleaseWaitsForTheUnsignedBuildAndTestsBeforeSigning](../../../scripts/releasecheck/workflow_test.go)

<!-- transition {"id":"android-distribution.controller-release-checks","from":"android-distribution.controller-unsigned-checked","to":"android-distribution.signing-admitted","actor":"runner","event":"gate-controller-release","outcome":"approved","expect":{"signing_component":"controller","requires_selected_unsigned_build":true,"new_worker_apk_required":false},"source":["code:.github/workflows/release.yml"],"paths":[".github/workflows/android-apk.yml",".github/workflows/android-sign.yml"],"test":"scripts/releasecheck/workflow_test.go::TestAndroidReleaseWaitsForTheUnsignedBuildAndTestsBeforeSigning","via":["test"],"logs":[],"noLog":"The fixture checks the signing inputs and the build dependency in the workflow source."} -->

#### Scenario: Sign only the selected artifact and recheck its published signer

- **WHEN** the trusted signer receives the verified unsigned package for a selected Android component
- **THEN** it signs the selected package and verifies that the signer matches the published release certificate before the output is offered to the release job

[Source](../../../.github/workflows/android-sign.yml) · [TestAndroidReleaseWaitsForTheUnsignedBuildAndTestsBeforeSigning](../../../scripts/releasecheck/workflow_test.go)

<!-- transition {"id":"android-distribution.sign-component","from":"android-distribution.signing-admitted","to":"android-distribution.signed-verified","actor":"runner","event":"verify-signature","outcome":"accepted","end":true,"expect":{"selected_component_only":true,"matches_published_signer_required":true},"source":["code:.github/workflows/android-sign.yml","workflow:android-sign.yml"],"paths":["scripts/android/sign-apk.sh","scripts/android/verify-apk.sh"],"test":"scripts/releasecheck/workflow_test.go::TestAndroidReleaseWaitsForTheUnsignedBuildAndTestsBeforeSigning","via":["test"],"logs":[],"noLog":"Workflow conditions and signed-output verification are source-anchored. This scenario does not invoke release signing."} -->
