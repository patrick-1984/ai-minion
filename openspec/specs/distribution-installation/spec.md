# Distribution Installation Specification

## Purpose

Installers select platform-specific artifacts, validate their bytes under their chosen trust method and hand off to the requested Minion role. Native, container, mobile and limited-device installation paths have separate prerequisites.

## Requirements

### Requirement: Select exact archives and require trusted bytes before execution

Bootstrap SHALL resolve the chosen compatible platform and release channel. It SHALL verify the archive using release signature evidence or an explicit archive pin for an exact version. It SHALL require a protected cache, and cached launches SHALL reverify immutable staged bytes before execution.

#### Scenario: Run the selected verified archive through bootstrap

- **WHEN** the operator starts a supported Hub or Worker command via the bootstrap script
- **THEN** the launcher selects the platform archive, verifies its evidence and runs the binary with the original arguments

[Source](../../../deploy/bootstrap.sh) · [TestBootstrapSmoke](../../../test/smoke/binary_test.go)

<!-- transition {"id":"distribution-installation.bootstrap","from":"distribution-installation.install-request","to":"distribution-installation.binary-ready","actor":"operator","event":"bootstrap-install","outcome":"verified","entry":true,"requires":["verified","invalid","cached"],"expect":{"archiveVerified":true,"argumentsPreserved":true},"source":["code:deploy/bootstrap.sh"],"paths":["test/smoke/bootstrap.sh"],"test":"test/smoke/binary_test.go::TestBootstrapSmoke","via":["test"],"logs":[],"noLog":"The installer probe executes an isolated verified fixture without deploying a service."} -->

#### Scenario: Refuse bootstrap when a checksum or signature fails

- **WHEN** the staged archive or required signed metadata cannot be verified
- **THEN** bootstrap fails without executing that binary or falling back to cache after an integrity failure

[Source](../../../deploy/bootstrap.sh) · [TestBootstrapSmokeFailures](../../../test/smoke/binary_test.go)

<!-- transition {"id":"distribution-installation.bootstrap-invalid","from":"distribution-installation.install-request","to":"distribution-installation.install-refused","actor":"operator","event":"bootstrap-install","outcome":"invalid","end":true,"expect":{"unverifiedBinaryExecuted":false},"source":["code:deploy/bootstrap.sh"],"paths":["test/smoke/bootstrap.sh"],"test":"test/smoke/binary_test.go::TestBootstrapSmokeFailures","via":["test"],"logs":[],"noLog":"The verification gate ends bootstrap before execution."} -->

#### Scenario: Reverify a matching protected cached archive before an offline run

- **WHEN** an offline bootstrap can find a cached release compatible with the supplied tag or channel
- **THEN** it stages a copy, verifies the persisted proof or matching supplied pin and executes the verified bytes

[Source](../../../deploy/bootstrap.sh) · [TestBootstrapShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.bootstrap-cached","from":"distribution-installation.install-request","to":"distribution-installation.binary-ready","actor":"operator","event":"bootstrap-install","outcome":"cached","expect":{"cachedArtifactReverified":true},"source":["code:deploy/bootstrap.sh"],"paths":["deploy/bootstrap_test.sh"],"test":"deploy/bootstrap_shell_test.go::TestBootstrapShellHarness","via":["test"],"logs":[],"noLog":"The cache proof is checked before invoking the requested command."} -->

#### Scenario: Reject an unsafe or fabricated cache entry

- **WHEN** bootstrap finds unusable ownership, permissions, cache proof or conflicting cache content
- **THEN** the launch refuses the candidate without executing the cached binary

[Source](../../../deploy/bootstrap.sh) · [TestBootstrapShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.cache-refused","from":"distribution-installation.binary-ready","to":"distribution-installation.install-refused","actor":"operator","event":"check-bootstrap-cache","outcome":"refused","end":true,"expect":{"untrustedCachedBinaryExecuted":false},"source":["code:deploy/bootstrap.sh"],"paths":["deploy/bootstrap_test.sh"],"test":"deploy/bootstrap_shell_test.go::TestBootstrapShellHarness","via":["test"],"logs":[],"noLog":"The launch ends before executing the unverified content."} -->

### Requirement: Install native binaries within the documented platform scope

The one-line POSIX and PowerShell installers SHALL verify the archive against the checksums fetched for the chosen release over HTTPS. The POSIX installer SHALL also verify the checksums digest if supplied by a verified Hub-generated command. The manual signature and bootstrap methods provide independent release-signature verification.

#### Scenario: Install the matching Linux or macOS archive after checksum validation

- **WHEN** the POSIX installer runs on a supported platform for the selected release
- **THEN** it selects the appropriate archive and validates its checksum before placing the executable

[Source](../../../deploy/install.sh) · [TestInstallShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.posix","from":"distribution-installation.install-request","to":"distribution-installation.binary-ready","actor":"operator","event":"install-posix","outcome":"verified","expect":{"archiveChecksumVerified":true,"installedBinaryPresent":true},"source":["code:deploy/install.sh"],"paths":["deploy/install_test.sh"],"test":"deploy/bootstrap_shell_test.go::TestInstallShellHarness","via":["test"],"logs":[],"noLog":"The installation helper only runs the verified local binary it extracted."} -->

#### Scenario: Refuse mismatching checksums from a Hub-generated install command

- **WHEN** the POSIX installer is given the verified manifest’s checksum-list digest
- **THEN** the fetched checksum list must match that digest before binary installation

[Source](../../../deploy/install.sh) · [TestInstallShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.posix-pin","from":"distribution-installation.install-request","to":"distribution-installation.install-refused","actor":"operator","event":"install-posix","outcome":"checksum-refused","end":true,"requires":["verified","checksum-refused"],"expect":{"wrongChecksumsDigestAccepted":false},"source":["code:deploy/install.sh"],"paths":["deploy/install_test.sh"],"test":"deploy/bootstrap_shell_test.go::TestInstallShellHarness","via":["test"],"logs":[],"noLog":"The check exits before the package or Worker setup can run."} -->

#### Scenario: Install Windows preview as the current user

- **WHEN** the user runs the preview PowerShell installer on an eligible architecture
- **THEN** it validates the selected archive, places minion.exe in the chosen user directory and puts the install directory ahead of stale entries in PATH

[Source](../../../deploy/install.ps1) · [TestInstallPS1PutsTheInstallDirFirstOnPath](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.windows","from":"distribution-installation.install-request","to":"distribution-installation.binary-ready","actor":"operator","event":"install-windows","outcome":"user-installed","requires":["user-installed","retired-token"],"expect":{"installPathFirst":true},"source":["code:deploy/install.ps1"],"paths":["docs/install/worker-windows-preview.md"],"test":"deploy/bootstrap_shell_test.go::TestInstallPS1PutsTheInstallDirFirstOnPath","via":["test"],"logs":[],"noLog":"This user-context installer does not authorize or modify a remote Hub."} -->

#### Scenario: Reject a retired Windows join token parameter

- **WHEN** an installer invocation uses the retired Join parameter
- **THEN** the installer rejects it before trying to run a join

[Source](../../../deploy/install.ps1) · [TestInstallPS1RefusesTheRetiredJoinToken](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.windows-old-join","from":"distribution-installation.install-request","to":"distribution-installation.install-refused","actor":"operator","event":"install-windows","outcome":"retired-token","end":true,"expect":{"legacyJoinAccepted":false},"source":["code:deploy/install.ps1"],"test":"deploy/bootstrap_shell_test.go::TestInstallPS1RefusesTheRetiredJoinToken","via":["test"],"logs":[],"noLog":"The obsolete option returns before a Worker join can start."} -->

#### Scenario: Install package hooks and leave instance startup under user or administrator control

- **WHEN** a Linux package install places the Worker binary and its service template
- **THEN** the package postinstall refreshes service registration but keeps individual Worker instance enablement explicit

[Source](../../../deploy/nfpm/postinstall.sh) · [TestPostinstall](../../../scripts/releasecheck/nfpm_test.go)

<!-- transition {"id":"distribution-installation.package-hooks","from":"distribution-installation.install-request","to":"distribution-installation.binary-ready","actor":"operator","event":"install-package","outcome":"installed","expect":{"serviceTemplateAvailable":true,"enrollmentStartedAutomatically":false},"source":["code:deploy/nfpm/postinstall.sh"],"paths":["deploy/systemd/minion-worker@.service"],"test":"scripts/releasecheck/nfpm_test.go::TestPostinstall","via":["test"],"logs":[],"noLog":"The package manages files and service registration. Enrollment remains a separate action."} -->

#### Scenario: Check the native macOS Worker on a private tmux socket

- **WHEN** the macOS install smoke suite starts an isolated test Worker
- **THEN** the Worker can run with the selected binary and the probe uses its own tmux socket

[Source](../../../test/smoke/macos.sh) · [TestMacosSmokeRunsTheBinaryOnAPrivateTmuxSocket](../../../test/smoke/binary_test.go)

<!-- transition {"id":"distribution-installation.macos-smoke","from":"distribution-installation.binary-ready","to":"distribution-installation.native-verified","actor":"release-runner","event":"check-installed-worker","outcome":"macos","end":true,"expect":{"privateTmuxSocket":true,"binaryProbed":true},"source":["code:test/smoke/macos.sh"],"paths":["deploy/install.sh"],"test":"test/smoke/binary_test.go::TestMacosSmokeRunsTheBinaryOnAPrivateTmuxSocket","via":["test"],"logs":[],"noLog":"The smoke harness uses an isolated install and test terminal server."} -->

### Requirement: Hand setup only to the requested Worker mode

When enrollment setup is requested, the POSIX installer SHALL invoke the chosen binary with the named Hub and pass a supplied code through stdin. Keep and replace choices and platform prerequisites SHALL be handled before service activation. Linux system service setup requires systemd. The separate root mode can use its supported login fallback and has root scope.

#### Scenario: Pass an invitation code only through the child process’s stdin

- **WHEN** the operator uses the native installer for an explicit Hub and a supplied invitation code
- **THEN** the setup starts from the absolute installed binary path with the chosen Hub and code on stdin

[Source](../../../deploy/install.sh) · [TestInstallShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.join-handoff","from":"distribution-installation.binary-ready","to":"distribution-installation.setup-requested","actor":"operator","event":"configure-install","outcome":"enroll","requires":["enroll","keep","root-login"],"expect":{"codeOnStdin":true,"codeInWorkerArgv":false},"source":["code:deploy/install.sh"],"paths":["deploy/install_test.sh"],"test":"deploy/bootstrap_shell_test.go::TestInstallShellHarness","via":["test"],"logs":[],"noLog":"The installer hands off the code. Hub approval and enrollment audit occur separately."} -->

#### Scenario: Preserve an existing Worker when Keep is selected

- **WHEN** the setup invocation explicitly keeps its existing Worker
- **THEN** the installer passes the keep choice and avoids claiming that a new Worker was enrolled

[Source](../../../deploy/install.sh) · [TestInstallShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.existing-worker","from":"distribution-installation.binary-ready","to":"distribution-installation.worker-unchanged","actor":"operator","event":"configure-install","outcome":"keep","end":true,"expect":{"newSetupClaimed":false,"keepPassed":true},"source":["code:deploy/install.sh"],"test":"deploy/bootstrap_shell_test.go::TestInstallShellHarness","via":["test"],"logs":[],"noLog":"The selected setup preserves the existing enrollment."} -->

#### Scenario: Refuse system service setup before installation when systemd is absent

- **WHEN** the operator selects Linux system service mode on a host without systemd
- **THEN** the installer reports the prerequisite and performs no binary installation or service start

[Source](../../../deploy/install.sh) · [TestInstallShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.service-prerequisite","from":"distribution-installation.install-request","to":"distribution-installation.install-refused","actor":"operator","event":"select-system-service","outcome":"service-unavailable","end":true,"expect":{"systemServiceStarted":false,"binaryInstalled":false},"source":["code:deploy/install.sh"],"paths":["docs/install/worker-linux.md"],"test":"deploy/bootstrap_shell_test.go::TestInstallShellHarness","via":["test"],"logs":[],"noLog":"Missing service infrastructure is reported before making changes."} -->

#### Scenario: Pass eligible root mode to its login fallback when systemd is absent

- **WHEN** the operator explicitly requests the Linux root Worker mode on a host without systemd
- **THEN** the wrapper passes root mode to the Worker’s supported shell-login setup path

[Source](../../../deploy/install.sh) · [TestInstallShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.root-fallback","from":"distribution-installation.binary-ready","to":"distribution-installation.setup-requested","actor":"operator","event":"configure-install","outcome":"root-login","expect":{"rootModePassed":true},"source":["code:deploy/install.sh"],"paths":["docs/install/worker-linux.md"],"test":"deploy/bootstrap_shell_test.go::TestInstallShellHarness","via":["test"],"logs":[],"noLog":"Root mode is an explicit handoff to the Worker setup."} -->

#### Scenario: Retain the successful setup result

- **WHEN** the requested local setup successfully starts the Worker
- **THEN** the installer reports the child’s successful result and returns control

[Source](../../../deploy/install.sh) · [TestInstallShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.setup-plan","from":"distribution-installation.setup-requested","to":"worker.ready","actor":"operator","event":"complete-install-setup","outcome":"started","requires":["started","failed"],"expect":{"childExit":0},"source":["code:deploy/install.sh"],"paths":["deploy/install_test.sh"],"test":"deploy/bootstrap_shell_test.go::TestInstallShellHarness","via":["test"],"logs":[],"noLog":"The installer passes through Worker setup status."} -->

#### Scenario: Propagate failed setup without a success claim

- **WHEN** the child Worker setup rejects the request or fails
- **THEN** the installer returns the child’s nonzero exit status

[Source](../../../deploy/install.sh) · [TestInstallShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.setup-failed","from":"distribution-installation.setup-requested","to":"distribution-installation.install-refused","actor":"operator","event":"complete-install-setup","outcome":"failed","end":true,"expect":{"childExitPropagated":true},"source":["code:deploy/install.sh"],"paths":["deploy/install_test.sh"],"test":"deploy/bootstrap_shell_test.go::TestInstallShellHarness","via":["test"],"logs":[],"noLog":"The installer cannot confirm a successful setup after the child’s failure."} -->

### Requirement: Use the separate deployment prerequisites for containers and devices

The Hub Compose path SHALL prepare persistent writable data for the Hub process. The Worker container SHALL explicitly choose private or mounted host tmux scope. Android and thin device helpers SHALL validate selected artifacts and device compatibility before writing a device.

#### Scenario: Prepare the Hub data mount and reach the native Worker through the secured service

- **WHEN** the deployment uses the documented Hub container with a native Worker
- **THEN** the image runs with writable persistent data and the real Worker can authenticate on the supported direct and reverse-proxy routes

[Source](../../../deploy/compose/hub.yaml) · [TestHubImageAndNativeWorker](../../../test/e2e/docker/checks_test.go)

<!-- transition {"id":"distribution-installation.compose-prepare","from":"distribution-installation.install-request","to":"distribution-installation.container-verified","actor":"operator","event":"install-compose","outcome":"configured","end":true,"expect":{"directAndProxyWorkerConnect":true},"source":["code:deploy/compose/hub.yaml"],"paths":["deploy/compose/worker.yaml","test/e2e/docker/run.sh"],"test":"test/e2e/docker/checks_test.go::TestHubImageAndNativeWorker","via":["test"],"logs":[],"noLog":"The smoke run uses isolated deployment data and disposable container infrastructure."} -->

#### Scenario: Bind saved bootstrap cache and Hub data to the configured project

- **WHEN** an operator selects the no-registry Compose entry point
- **THEN** the Hub uses the verified selected release archive and the deployment keeps its writable data volume distinct from the artifact cache

[Source](../../../deploy/compose/hub-bootstrap.yaml) · [Run it](../../../docs/install/hub-binary.md)

<!-- transition {"id":"distribution-installation.bootstrap-compose","from":"distribution-installation.install-request","to":"distribution-installation.container-verified","actor":"operator","event":"install-compose-bootstrap","outcome":"configured","end":true,"expect":{"cacheAndDataSeparated":true},"source":["code:deploy/compose/hub-bootstrap.yaml"],"paths":["deploy/bootstrap.sh"],"test":"docs/install/hub-binary.md::Run it","via":["manual"],"logs":[],"noLog":"The example defines isolated volumes and prepares the Hub application start."} -->

#### Scenario: Install the verified supported APK on the selected authorized Android device

- **WHEN** an operator runs the Android installer with an authorized device and supported ABI
- **THEN** the helper checks the APK digest before submitting the package install and rejects incompatible or altered input

[Source](../../../deploy/android.sh) · [TestDeviceInstallShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.android-usb","from":"distribution-installation.install-request","to":"distribution-installation.device-installer-done","actor":"operator","event":"install-device","outcome":"android","end":true,"requires":["android","esp32"],"expect":{"matchingApkInstalled":true,"tamperedApkInstalled":false,"unsupportedAbiInstalled":false},"source":["code:deploy/android.sh"],"paths":["deploy/device_install_test.sh"],"test":"deploy/bootstrap_shell_test.go::TestDeviceInstallShellHarness","via":["test"],"logs":[],"noLog":"The test records calls to a simulated USB tool and uses no physical device."} -->

#### Scenario: Keep thin preview flash modes explicit and verified

- **WHEN** the operator uses the thin ESP32 preview installer on a compatible target
- **THEN** the helper verifies firmware and selects the requested factory or compatible application-update mode, with no writes for a rejected target

[Source](../../../deploy/esp32.sh) · [TestDeviceInstallShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.esp32-usb","from":"distribution-installation.install-request","to":"distribution-installation.device-installer-done","actor":"operator","event":"install-device","outcome":"esp32","end":true,"expect":{"firmwareVerifiedBeforeWrite":true,"unmatchedUpdateWritten":false},"source":["code:deploy/esp32.sh"],"paths":["deploy/device_install_test.sh"],"test":"deploy/bootstrap_shell_test.go::TestDeviceInstallShellHarness","via":["test"],"logs":[],"noLog":"The harness simulates flash tooling and checks command selection without writing to a board."} -->

#### Scenario: Disable retained Minion unit enablement on actual package removal

- **WHEN** a Linux package is removed from a system whose Minion units may be loaded or enabled
- **THEN** the pre-remove hook disables matching Worker instances even for an offline system without a daemon

[Source](../../../deploy/nfpm/preremove.sh) · [TestPreremoveWithoutSystemdDisablesEnabledInstances](../../../scripts/releasecheck/nfpm_test.go)

<!-- transition {"id":"distribution-installation.package-remove","from":"distribution-installation.binary-ready","to":"distribution-installation.package-disabled","actor":"operator","event":"remove-package","outcome":"disabled","end":true,"expect":{"staleEnabledInstancesPreserved":false},"source":["code:deploy/nfpm/preremove.sh"],"paths":["deploy/systemd/minion-worker@.service"],"test":"scripts/releasecheck/nfpm_test.go::TestPreremoveWithoutSystemdDisablesEnabledInstances","via":["test"],"logs":[],"noLog":"The hook updates only the scoped package service registrations."} -->

#### Scenario: Start the generated Compose Worker without storing the invitation secret in its service

- **WHEN** the install helper generates a new Compose project for code-based enrollment
- **THEN** setup hands the code to a disposable enrollment container and leaves the generated background service credential-free

[Source](../../../deploy/install.sh) · [TestInstallShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.compose-join","from":"distribution-installation.install-request","to":"distribution-installation.container-verified","actor":"operator","event":"install-worker-compose","outcome":"configured","end":true,"expect":{"codeInProject":false,"credentialFreeBackgroundService":true},"source":["code:deploy/install.sh"],"paths":["deploy/install_test.sh","deploy/compose/worker.yaml"],"test":"deploy/bootstrap_shell_test.go::TestInstallShellHarness","via":["test"],"logs":[],"noLog":"The fixture confirms the handoff using simulated Docker calls."} -->

#### Scenario: Resolve an eligible public stable release through its channel

- **WHEN** the operator starts bootstrap with a stable channel selector
- **THEN** the installer selects and verifies the matching public stable archive while excluding prerelease candidates

[Source](../../../deploy/bootstrap.sh) · [TestBootstrapShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.stable-install","from":"release.public-stable","to":"distribution-installation.binary-ready","actor":"operator","event":"resolve-install","outcome":"stable-channel","expect":{"eligibleStableArchiveSelected":true,"candidateSelectedFromChannel":false},"source":["code:deploy/bootstrap.sh"],"paths":["deploy/bootstrap_test.sh"],"test":"deploy/bootstrap_shell_test.go::TestBootstrapShellHarness","via":["test"],"logs":[],"noLog":"The bootstrap selector verifies an archive from an existing public release."} -->

#### Scenario: Require an exact candidate release selector

- **WHEN** the operator explicitly requests the published candidate tag
- **THEN** the bootstrap selects its compatible archive only for that exact candidate version

[Source](../../../deploy/bootstrap.sh) · [TestBootstrapShellHarness](../../../deploy/bootstrap_shell_test.go)

<!-- transition {"id":"distribution-installation.candidate-install","from":"release.public-candidate","to":"distribution-installation.binary-ready","actor":"operator","event":"resolve-install","outcome":"exact-candidate","expect":{"exactCandidateAllowed":true,"candidateSelectedFromChannel":false},"source":["code:deploy/bootstrap.sh"],"paths":["deploy/bootstrap_test.sh"],"test":"deploy/bootstrap_shell_test.go::TestBootstrapShellHarness","via":["test"],"logs":[],"noLog":"The candidate install uses its exact public release identity."} -->
