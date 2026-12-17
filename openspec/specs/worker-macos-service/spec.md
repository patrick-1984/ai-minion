# macOS Worker Launch Agent Specification

## Purpose

The macOS Go Worker runs as the selected user’s launchd agent. Its setup pins the intended binary and profile and checks the agent has reached a sustained running state.

## Requirements

### Requirement: Install a user launch agent and verify startup

macOS setup SHALL create a user launch agent in the selected GUI login domain, run the bootstrapping steps and verify the agent’s running state before claiming it started.

#### Scenario: Load the launch agent for the selected GUI user

- **WHEN** the operator installs the Worker as a macOS user agent
- **THEN** setup writes the agent plist, bootstraps it into the target GUI domain, enables it, kickstarts it and verifies running state

[Source](../../../internal/worker/service/launchd.go) · [TestInstallLaunchdAgent](../../../internal/worker/service/launchd_test.go)

<!-- transition {"id":"worker-macos-service.agent-install","from":"worker-macos-service.install","to":"worker-macos-service.agent-running","actor":"operator","event":"install","outcome":"running","entry":true,"requires":["running","bootstrap-failed","never-running"],"expect":{"domain":"target-gui-user","readiness_verified":true},"source":["code:internal/worker/service/launchd.go"],"paths":["internal/cli/worker_up.go"],"test":"internal/worker/service/launchd_test.go::TestInstallLaunchdAgent","via":["test"],"logs":[],"noLog":"The launchctl fixture checks the exact target domain and state."} -->

#### Scenario: Stop installation after a failed launchd bootstrap

- **WHEN** launchctl reports that no old agent was loaded and then fails to bootstrap the new one
- **THEN** the old bootout error alone is tolerated, but the bootstrap failure stops the sequence

[Source](../../../internal/worker/service/launchd.go) · [TestInstallLaunchdBootoutFailureIsIgnoredButBootstrapFailureIsNot](../../../internal/worker/service/launchd_test.go)

<!-- transition {"id":"worker-macos-service.bootstrap-failure","from":"worker-macos-service.install","to":"worker-macos-service.agent-error","actor":"operator","event":"install","outcome":"bootstrap-failed","end":true,"expect":{"old_bootout_absence_tolerated":true,"bootstrap_failure_returned":true},"source":["code:internal/worker/service/launchd.go"],"test":"internal/worker/service/launchd_test.go::TestInstallLaunchdBootoutFailureIsIgnoredButBootstrapFailureIsNot","via":["test"],"logs":[],"noLog":"The fixture checks the exact manager error and command count."} -->

#### Scenario: Report a loaded agent that never becomes running

- **WHEN** launchd accepts setup commands but the agent never reaches sustained running state
- **THEN** setup reports that the agent is not running and points to its manager status or log

[Source](../../../internal/worker/service/launchd.go) · [TestInstallLaunchdNotRunning](../../../internal/worker/service/launchd_test.go)

<!-- transition {"id":"worker-macos-service.never-running","from":"worker-macos-service.install","to":"worker-macos-service.agent-error","actor":"operator","event":"install","outcome":"never-running","expect":{"success":false,"diagnostic_hint":true},"source":["code:internal/worker/service/launchd.go"],"test":"internal/worker/service/launchd_test.go::TestInstallLaunchdNotRunning","via":["test"],"logs":[],"noLog":"The test supplies loaded-but-stopped manager status."} -->

#### Scenario: Pin the nondefault state directory in the launch agent

- **WHEN** the launch agent is configured for a Worker profile outside its default directory
- **THEN** the plist preserves the selected state directory and uses the intended executable and user home

[Source](../../../internal/worker/service/launchd.go) · [TestPlistPinsTheStateDir](../../../internal/worker/service/launchd_test.go)

<!-- transition {"id":"worker-macos-service.pin-profile","from":"worker-macos-service.agent-running","to":"worker-macos-service.agent-running","actor":"operator","event":"pin-state","outcome":"pinned","stay":"The same agent can launch this profile at later logins.","expect":{"state_pinned":true},"source":["code:internal/worker/service/launchd.go"],"paths":["internal/cli/worker_up_state.go"],"test":"internal/worker/service/launchd_test.go::TestPlistPinsTheStateDir","via":["test"],"logs":[],"noLog":"The test reads the generated plist."} -->

#### Scenario: Start the previously installed agent

- **WHEN** a user starts an installed macOS Worker agent
- **THEN** the CLI makes the agent available to launchd and kickstarts it without issuing a forced restart of an already running process

[Source](../../../internal/cli/worker_start.go) · [TestStartMacLoadsAndKickstartsWithoutRestart](../../../internal/cli/worker_start_test.go)

<!-- transition {"id":"worker-macos-service.restart-installed","from":"worker-macos-service.agent-running","to":"worker-macos-service.agent-running","actor":"operator","event":"start-agent","outcome":"selected","stay":"The selected launch agent remains installed.","expect":{"forced_restart":false},"source":["code:internal/cli/worker_start.go"],"paths":["internal/worker/service/launchd.go"],"test":"internal/cli/worker_start_test.go::TestStartMacLoadsAndKickstartsWithoutRestart","via":["test"],"logs":[],"noLog":"The test inspects the launchctl calls."} -->
