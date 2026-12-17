# OpenWrt Thin Worker service Specification

## Purpose

The OpenWrt adapter runs the Linux Thin Worker through a router service. UCI selects whether it runs and how it receives configuration, while the default private state path is retained on sysupgrade.

## Requirements

### Requirement: Start only under enabled router configuration

The service SHALL check enabled and configured Hub before opening a supervised instance. It SHALL pass configured sessions as individual arguments and trigger reload on its configuration package.

#### Scenario: Router service is disabled by default

- **WHEN** the router service is invoked with enabled unset or false
- **THEN** startup returns without opening a supervised process.

[Source](../../../clients/openwrt/minion-thin/files/minion-thin.init) · [README.md](../../../clients/README.md)

<!-- transition {"id":"thin-worker-openwrt.disabled","from":"thin-worker-openwrt.router-configured","to":"thin-worker-openwrt.router-configured","actor":"router","event":"start-service","outcome":"disabled","entry":true,"stay":"The service can be enabled in the router configuration.","requires":["disabled","missing-hub","started"],"expect":{"processStarted":false},"source":["code:clients/openwrt/minion-thin/files/minion-thin.init"],"paths":["clients/openwrt/minion-thin/files/minion-thin.config"],"test":"clients/README.md","via":["manual"],"logs":[],"noLog":"No supervised instance is opened on the disabled path."} -->

#### Scenario: Enabled service without Hub refuses to start

- **WHEN** the service is enabled and its Hub address is empty
- **THEN** it returns a configuration error and starts no process.

[Source](../../../clients/openwrt/minion-thin/files/minion-thin.init) · [README.md](../../../clients/README.md)

<!-- transition {"id":"thin-worker-openwrt.missing-hub","from":"thin-worker-openwrt.router-configured","to":"thin-worker-openwrt.router-configured","actor":"router","event":"start-service","outcome":"missing-hub","stay":"Select a Hub address before invoking the service again.","expect":{"exitCode":1,"processStarted":false},"source":["code:clients/openwrt/minion-thin/files/minion-thin.init"],"test":"clients/README.md","via":["manual"],"logs":[],"noLog":"The validation exits before any enrollment or procd operation."} -->

#### Scenario: Router supervisor receives the configured instance arguments

- **WHEN** the enabled service has a current Hub address and configured session list
- **THEN** the adaptor opens an instance with the selected Hub, private state path, terminal dimensions and session arguments.

[Source](../../../clients/openwrt/minion-thin/files/minion-thin.init) · [README.md](../../../clients/README.md)

<!-- transition {"id":"thin-worker-openwrt.start","from":"thin-worker-openwrt.router-configured","to":"thin-worker-openwrt.router-running","actor":"router","event":"start-service","outcome":"started","expect":{"processConfigured":true,"sessionArgumentsSeparate":true},"source":["code:clients/openwrt/minion-thin/files/minion-thin.init"],"test":"clients/README.md","via":["manual"],"logs":[],"noLog":"This adapter check observes supervision parameters without authenticating to a Hub."} -->

#### Scenario: Router service subscribes to its UCI reload trigger

- **WHEN** the router registers service reload triggers
- **THEN** the service subscribes to changes for the Minion Thin Worker UCI package.

[Source](../../../clients/openwrt/minion-thin/files/minion-thin.init) · [README.md](../../../clients/README.md)

<!-- transition {"id":"thin-worker-openwrt.reload","from":"thin-worker-openwrt.router-running","to":"thin-worker-openwrt.router-running","actor":"router","event":"register-reload","outcome":"registered","stay":"Subsequent UCI changes trigger the router's reload path.","expect":{"reloadTriggerRegistered":true},"source":["code:clients/openwrt/minion-thin/files/minion-thin.init"],"test":"clients/README.md","via":["manual"],"logs":[],"noLog":"Reload registration changes no enrollment record."} -->

### Requirement: Stage the invitation privately and preserve configured default identity storage

The OpenWrt service SHALL stage an invitation in the private Worker state directory before removing it from UCI. Its default state directory SHALL be included in the platform's sysupgrade keep list.

#### Scenario: Successful private invitation staging removes the UCI copy

- **WHEN** a router invitation is configured and the private state path accepts the staged write
- **THEN** the service saves the credential with owner-only permissions, removes its UCI copy and passes no secret-bearing command argument.

[Source](../../../clients/openwrt/minion-thin/files/minion-thin.init) · [README.md](../../../clients/README.md)

<!-- transition {"id":"thin-worker-openwrt.stage","from":"thin-worker-openwrt.router-configured","to":"thin-worker-openwrt.invite-staged","actor":"router","event":"stage-invitation","outcome":"stored","expect":{"stateMode":"0700","inviteMode":"0600","uciInviteDeleted":true,"secretInCommand":false},"source":["code:clients/openwrt/minion-thin/files/minion-thin.init"],"test":"clients/README.md","via":["manual"],"logs":[],"noLog":"Passing the stored location does not expose the invitation via the process command."} -->

#### Scenario: Failed staging preserves the invitation in UCI

- **WHEN** the private state directory cannot accept the staged invitation write
- **THEN** the service leaves the UCI invitation present and reports the failure.

[Source](../../../clients/openwrt/minion-thin/files/minion-thin.init) · [README.md](../../../clients/README.md)

<!-- transition {"id":"thin-worker-openwrt.stage-failed","from":"thin-worker-openwrt.router-configured","to":"thin-worker-openwrt.router-configured","actor":"router","event":"stage-invitation","outcome":"failed","stay":"Fix the state path and retry the service startup.","requires":["stored","failed"],"expect":{"uciInviteDeleted":false},"source":["code:clients/openwrt/minion-thin/files/minion-thin.init"],"test":"clients/README.md","via":["manual"],"logs":[],"noLog":"The failed stage performs no UCI credential deletion."} -->

#### Scenario: Start the supervised Worker with the staged invitation in its state path

- **WHEN** the service finishes staging the invitation and opens the supervised Worker instance
- **THEN** it supplies the chosen private state path through startup arguments.

[Source](../../../clients/openwrt/minion-thin/files/minion-thin.init) · [README.md](../../../clients/README.md)

<!-- transition {"id":"thin-worker-openwrt.start-after-staging","from":"thin-worker-openwrt.invite-staged","to":"thin-worker-openwrt.router-running","actor":"router","event":"start-staged-worker","outcome":"started","expect":{"statePathSupplied":true,"secretInCommand":false},"source":["code:clients/openwrt/minion-thin/files/minion-thin.init"],"test":"clients/README.md","via":["manual"],"logs":[],"noLog":"Process launch passes the state path without returning the invitation."} -->

#### Scenario: Default private state directory is in the sysupgrade keep list

- **WHEN** the router package installs its default configuration and sysupgrade retention file
- **THEN** the default state path is selected for retention by the router tooling.

[Source](../../../clients/openwrt/minion-thin/files/minion-thin.keep) · [README.md](../../../clients/README.md)

<!-- transition {"id":"thin-worker-openwrt.sysupgrade","from":"thin-worker-openwrt.router-running","to":"thin-worker-openwrt.router-running","actor":"router","event":"inspect-upgrade-retention","outcome":"retained-path","stay":"A normal startup can continue to use identity stored at that default path.","expect":{"defaultPathKept":true},"source":["code:clients/openwrt/minion-thin/files/minion-thin.keep"],"paths":["clients/openwrt/minion-thin/files/minion-thin.config","clients/openwrt/minion-thin/Makefile"],"test":"clients/README.md","via":["manual"],"logs":[],"noLog":"Inspecting the keep list does not execute an upgrade."} -->
