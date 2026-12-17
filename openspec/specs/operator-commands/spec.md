# Operator commands and supervised entry points Specification

## Purpose

The command tree includes public actions, administrative helpers and internal commands that a supervisor invokes on behalf of the local account. Their authority and required inputs differ.

## Requirements

### Requirement: Report the running program and select log detail

The version command SHALL identify the build without requiring enrollment. The verbose flag SHALL work on commands without taking precedence over an explicit log level.

#### Scenario: Inspect the installed binary

- **WHEN** an operator runs minion version
- **THEN** the command prints the version, commit, build time and Go version.

[Source](../../../internal/cli/version_cmd.go) · [TestVersionCommandPrintsBuildInfo](../../../internal/cli/version_cmd_test.go)

<!-- transition {"id":"operator-commands.version","from":"operator-commands.shell","to":"operator-commands.read","actor":"operator","event":"inspect","outcome":"version","entry":true,"end":true,"expect":{"buildInfo":true},"source":["code:internal/cli/version_cmd.go","cli:version"],"test":"internal/cli/version_cmd_test.go::TestVersionCommandPrintsBuildInfo","via":["test"],"logs":[],"noLog":"Build information is written to the command output before any service is opened.","requires":["version","fingerprint","status","history","error"]} -->

#### Scenario: Keep a chosen log level

- **WHEN** an operator sets both verbose and an explicit log level
- **THEN** the explicit setting controls the threshold. Verbose only supplies a debug default.

[Source](../../../internal/cli/verbose.go) · [TestVerboseFlagResolvesTheLogLevel](../../../internal/cli/verbose_test.go)

<!-- transition {"id":"operator-commands.verbosity","from":"operator-commands.shell","to":"operator-commands.configured","actor":"operator","event":"configure","outcome":"explicit","end":true,"expect":{"explicitLevelWins":true},"source":["code:internal/cli/verbose.go","setting:verbose","setting:log_format"],"paths":["internal/config/settings_core.go"],"test":"internal/cli/verbose_test.go::TestVerboseFlagResolvesTheLogLevel","via":["test"],"logs":[],"noLog":"The probe resolves the level before emitting a command log."} -->

### Requirement: Keep local identity administration separate from stored client keys

The Hub identity command SHALL distinguish reading public fingerprint evidence from requesting a mutation through the local administration socket. Secret prompts SHALL require a terminal. Master rotation SHALL additionally require the explicit confirmation word.

#### Scenario: Print the Hub fingerprint

- **WHEN** the operator inspects an established Hub identity in its own data directory
- **THEN** the command prints public identity evidence without exporting the signing key.

[Source](../../../internal/cli/hub_identity.go) · [TestHubIdentityPrintsTheFingerprintOfTheKeyInTheDataDir](../../../internal/cli/hub_identity_test.go)

<!-- transition {"id":"operator-commands.fingerprint","from":"operator-commands.shell","to":"operator-commands.read","actor":"operator","event":"inspect","outcome":"fingerprint","expect":{"privateKeyPrinted":false},"source":["code:internal/cli/hub_identity.go","cli:hub identity"],"test":"internal/cli/hub_identity_test.go::TestHubIdentityPrintsTheFingerprintOfTheKeyInTheDataDir","via":["test"],"logs":[],"noLog":"The public fingerprint is standard output, separate from a mutation audit."} -->

#### Scenario: Inspect lockout without prompting

- **WHEN** the operator requests local identity status without a terminal
- **THEN** the command can show status including lockout without accepting a passphrase.

[Source](../../../internal/cli/hub_identity_cmd.go) · [TestIdentityStatusNeedsNoTerminalAndShowsTheLockout](../../../internal/cli/hub_identity_cmd_test.go)

<!-- transition {"id":"operator-commands.status","from":"operator-commands.shell","to":"operator-commands.read","actor":"operator","event":"inspect","outcome":"status","expect":{"terminalRequired":false},"source":["code:internal/cli/hub_identity_cmd.go","cli:hub identity status"],"test":"internal/cli/hub_identity_cmd_test.go::TestIdentityStatusNeedsNoTerminalAndShowsTheLockout","via":["test"],"logs":[],"noLog":"Local read-only status does not perform an identity mutation."} -->

#### Scenario: Reject a redirected secret prompt

- **WHEN** a passphrase-taking identity command receives standard input from a non-terminal
- **THEN** the command refuses before asking the service to change identity.

[Source](../../../internal/cli/hub_identity_cmd.go) · [TestIdentityCommandsRefuseWhenStandardInputIsNotATerminal](../../../internal/cli/hub_identity_cmd_test.go)

<!-- transition {"id":"operator-commands.noninteractive","from":"operator-commands.shell","to":"operator-commands.refused","actor":"operator","event":"identity","outcome":"no-terminal","end":true,"requires":["no-terminal","confirmed","wrong-word"],"expect":{"mutationSent":false},"source":["code:internal/cli/hub_identity_cmd.go"],"test":"internal/cli/hub_identity_cmd_test.go::TestIdentityCommandsRefuseWhenStandardInputIsNotATerminal","via":["test"],"logs":[],"noLog":"The command refuses before contacting a mutation endpoint."} -->

#### Scenario: Use the local identity service

- **WHEN** a local operator completes the required protected prompts
- **THEN** the command submits the material to the running Hub and shows public values only. The Hub remains responsible for authorization and identity transitions.

[Source](../../../internal/cli/hub_identity_cmd.go) · [TestIdentityCommandsSendThePassphraseToTheHubAndShowOnlyPublicValues](../../../internal/cli/hub_identity_cmd_test.go)

<!-- transition {"id":"operator-commands.submit","from":"operator-commands.shell","to":"operator-commands.received","actor":"operator","event":"identity","outcome":"confirmed","end":true,"expect":{"secretPrinted":false},"source":["code:internal/cli/hub_identity_cmd.go","cli:hub identity set-passphrase","cli:hub identity change-passphrase","cli:hub identity reissue"],"paths":["internal/hub/adminsock/server.go"],"test":"internal/cli/hub_identity_cmd_test.go::TestIdentityCommandsSendThePassphraseToTheHubAndShowOnlyPublicValues","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Keep an accidental rotation local

- **WHEN** the operator does not supply the required rotation word
- **THEN** the command does not ask the Hub to rotate its master key.

[Source](../../../internal/cli/hub_identity_cmd.go) · [TestRotateMasterNeedsTheWordRotate](../../../internal/cli/hub_identity_cmd_test.go)

<!-- transition {"id":"operator-commands.rotate","from":"operator-commands.shell","to":"operator-commands.refused","actor":"operator","event":"identity","outcome":"wrong-word","expect":{"rotationRequested":false},"source":["code:internal/cli/hub_identity_cmd.go","cli:hub identity rotate-master"],"test":"internal/cli/hub_identity_cmd_test.go::TestRotateMasterNeedsTheWordRotate","via":["test"],"logs":[],"noLog":"No remote change is attempted."} -->

### Requirement: Tie approval and access history to the selected Worker

Approval SHALL identify a single target by the supported identifier, fingerprint or verification words. A request using an identifier SHALL be checked against the caller’s authority over that Worker. The local access log SHALL preserve the distinction between an applied access map and an unreadable history.

#### Scenario: Approve the intended pending Worker

- **WHEN** the operator supplies the matching fingerprint or Worker ID to the approval command
- **THEN** the CLI submits approval for the resolved Worker rather than approving the first pending record.

[Source](../../../internal/cli/hub_worker.go) · [TestHubWorkerApproveByFingerprintAndByID](../../../internal/cli/hub_worker_test.go)

<!-- transition {"id":"operator-commands.approve","from":"operator-commands.shell","to":"operator-commands.received","actor":"operator","event":"approve","outcome":"selected","expect":{"targetResolved":true},"source":["code:internal/cli/hub_worker.go","cli:hub worker","cli:hub worker approve"],"test":"internal/cli/hub_worker_test.go::TestHubWorkerApproveByFingerprintAndByID","via":["test"],"logs":[],"noLog":"The client passes the request to the Hub, which owns its audit.","requires":["selected","invalid"]} -->

#### Scenario: Stop on an invalid selection

- **WHEN** the operator cannot resolve the requested pending device unambiguously
- **THEN** the command reports a refusal without approving another device.

[Source](../../../internal/cli/hub_worker.go) · [TestHubWorkerApproveRefusals](../../../internal/cli/hub_worker_test.go)

<!-- transition {"id":"operator-commands.approval-refused","from":"operator-commands.shell","to":"operator-commands.refused","actor":"operator","event":"approve","outcome":"invalid","expect":{"wrongWorkerApproved":false},"source":["code:internal/cli/hub_worker.go"],"test":"internal/cli/hub_worker_test.go::TestHubWorkerApproveRefusals","via":["test"],"logs":[],"noLog":"Selection failure prevents the approval operation."} -->

#### Scenario: Read retained access maps

- **WHEN** the operator requests the access log for a selected Worker
- **THEN** the command displays retained access history scoped to that Worker.

[Source](../../../internal/cli/worker_access_log.go) · [TestAccessViewLogOfASelectedWorker](../../../internal/cli/worker_access_test.go)

<!-- transition {"id":"operator-commands.history","from":"operator-commands.shell","to":"operator-commands.read","actor":"operator","event":"inspect","outcome":"history","expect":{"selectedWorkerOnly":true},"source":["code:internal/cli/worker_access_log.go","cli:worker access","cli:worker access log"],"test":"internal/cli/worker_access_test.go::TestAccessViewLogOfASelectedWorker","via":["test"],"logs":[],"noLog":"Reading access history creates no new policy revision."} -->

#### Scenario: Handle an unreadable access history

- **WHEN** the stored map history cannot be read
- **THEN** the command exposes the error without presenting it as proof of unrestricted access.

[Source](../../../internal/cli/worker_access_log.go) · [TestAccessViewLogUnreadable](../../../internal/cli/worker_access_test.go)

<!-- transition {"id":"operator-commands.bad-history","from":"operator-commands.shell","to":"operator-commands.refused","actor":"operator","event":"inspect","outcome":"error","expect":{"error":true},"source":["code:internal/cli/worker_access_log.go"],"test":"internal/cli/worker_access_test.go::TestAccessViewLogUnreadable","via":["test"],"logs":[],"noLog":"A read failure cannot create a new policy revision."} -->

#### Scenario: Display the small-device enrollment handoff

- **WHEN** a signed-in operator requests a one-time device key
- **THEN** the response shows the key once with no-store caching, links to the ESP32 and ESPHome instructions and omits the ordinary Worker command.

[Source](../../../internal/hub/web/page_invitation_codes.go) · [TestWebInvitationCodeSmallDeviceKey](../../../internal/hub/web/page_invitation_codes_test.go)

<!-- transition {"id":"operator-commands.esp","from":"hub.signed-in","to":"operator-commands.issued","actor":"operator","event":"create-small-key","outcome":"one-time","end":true,"expect":{"cacheControl":"no-store","oneTime":true},"source":["code:internal/hub/web/page_invitation_codes.go","web:GET /workers/esphome"],"paths":["internal/hub/web/page_esphome.go"],"test":"internal/hub/web/page_invitation_codes_test.go::TestWebInvitationCodeSmallDeviceKey","via":["test"],"logs":[],"noLog":"The response must not log the new key. The creation action is audited separately."} -->

### Requirement: Keep internal helpers bound to a local lifecycle

The launch helper SHALL supervise the selected executable and clear inherited Minion variables from the child as specified by its launch environment. The obsolete Windows service entry SHALL exit cleanly rather than start another system Worker. The file capability probe SHALL run in a child so platform restrictions on a system call cannot terminate the Worker.

#### Scenario: Isolate a supervised launch

- **WHEN** the supervisor constructs a fresh Worker command environment
- **THEN** it strips inherited Minion variables from the child environment.

[Source](../../../internal/cli/worker_launch.go) · [TestLaunchEnvDropsEveryMinionVariable](../../../internal/cli/worker_launch_test.go)

<!-- transition {"id":"operator-commands.launch","from":"operator-commands.shell","to":"operator-commands.configured","actor":"operator","event":"launch","outcome":"isolated","expect":{"inheritedMinionVariables":false},"source":["code:internal/cli/worker_launch.go","cli:worker launch"],"test":"internal/cli/worker_launch_test.go::TestLaunchEnvDropsEveryMinionVariable","via":["test"],"logs":[],"noLog":"Environment preparation never records child credential values.","requires":["isolated","legacy","as-owner"]} -->

#### Scenario: Retire the old service entry point

- **WHEN** an old Windows service runs the legacy service command
- **THEN** the command explains migration and exits cleanly without creating a LocalSystem Worker.

[Source](../../../internal/cli/worker_up.go) · [TestWorkerServiceRunEndsAnOldServiceCleanly](../../../internal/cli/worker_up_winuser_test.go)

<!-- transition {"id":"operator-commands.legacy","from":"operator-commands.shell","to":"operator-commands.read","actor":"operator","event":"launch","outcome":"legacy","expect":{"exitCode":0,"started":false},"source":["code:internal/cli/worker_up.go","cli:worker service-run"],"test":"internal/cli/worker_up_winuser_test.go::TestWorkerServiceRunEndsAnOldServiceCleanly","via":["test"],"logs":["legacy-service-notice@stderr"]} -->

#### Scenario: Run enrollment for the selected Unix account

- **WHEN** the installer invokes the owner helper for interactive registration
- **THEN** the helper accepts the registration time bound while enrollment uses the selected account’s state.

[Source](../../../internal/cli/worker_up_hooks_unix.go) · [TestWorkerRegisterCLIHelperTakesTheSignInBound](../../../internal/cli/worker_up_hooks_unix_register_test.go)

<!-- transition {"id":"operator-commands.helper","from":"operator-commands.shell","to":"operator-commands.configured","actor":"operator","event":"launch","outcome":"as-owner","expect":{"ownerHelper":true},"source":["code:internal/cli/worker_up_hooks_unix.go","cli:worker pre-start-owner"],"paths":["internal/cli/worker_register.go"],"test":"internal/cli/worker_up_hooks_unix_register_test.go::TestWorkerRegisterCLIHelperTakesTheSignInBound","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Determine the available filesystem boundary

- **WHEN** the Worker inspects support for confined transfers at startup
- **THEN** the file probe runs in its scratch area. The parent interprets the returned capability or probe failure.

[Source](../../../internal/cli/worker_files_probe.go) · [TestInterpretProbe](../../../internal/filexfer/probe_test.go)

<!-- transition {"id":"operator-commands.probe","from":"worker.ready","to":"worker.ready","actor":"worker","event":"probe-files","outcome":"classified","stay":"Subsequent transfers use the detected platform support.","expect":{"childProbe":true},"source":["code:internal/cli/worker_files_probe.go","cli:worker files-probe"],"paths":["internal/filexfer/probe.go"],"test":"internal/filexfer/probe_test.go::TestInterpretProbe","via":["test"],"logs":[],"noLog":"Capability probing does not transfer a user file."} -->

#### Scenario: Consume only the intended enrollment permission

- **WHEN** an owner helper stages explicit usage intent for an enrollment and the matching verified welcome arrives
- **THEN** the pending intent is consumed once. An unrelated enrollment cannot reuse that intent.

[Source](../../../internal/cli/worker_up_usage.go) · [TestUsageIntentVerifiedWelcomeConsumesOnce](../../../internal/worker/store/usage_intent_test.go)

<!-- transition {"id":"operator-commands.intent","from":"operator-commands.shell","to":"operator-commands.received","actor":"operator","event":"authorize-enrollment","outcome":"consumed","expect":{"uses":1},"source":["code:internal/cli/worker_up_usage.go","cli:worker config usage prepare-enrollment"],"paths":["internal/worker/store/usage_intent.go"],"test":"internal/worker/store/usage_intent_test.go::TestUsageIntentVerifiedWelcomeConsumesOnce","via":["test"],"logs":[],"noLog":"The enrollment store records the permission without console content."} -->
