## ADDED Requirements

### Requirement: Admit Android app operations at their actual scope

The Hub SHALL allow new app-managed Android tmux sessions under the user-controlled default when the Worker has no explicit choice. The allowed and disabled Hub settings SHALL retain precedence. Verified Android app operations SHALL be able to use a current wildcard Control grant with the app-install flag independently of target terminal sharing.

#### Scenario: An owner creates the first Android terminal

- **WHEN** an authorized owner creates a terminal on the Minion Android app under the default policy
- **THEN** the Hub routes the creation to the app's private tmux and the Worker list offers the command.

<!-- transition {"id":"hub-access.android-default-create","from":"hub.online","to":"hub.online","actor":"owner","event":"create-android-session","outcome":"routed","stay":"The Worker continues to report its private session host.","expect":{"sessionCreateRouted":true,"sessionsHidden":true,"newSessionRefused":false},"source":["code:internal/hub/workers/hidden.go","op:session_create"],"paths":["internal/hub/workers/route.go"],"test":"internal/hub/workers/hidden_test.go::TestFreshOwnerCanCreateSessionOnManagedAndroid","via":["test"],"logs":[],"noLog":"The Router fixture observes the dispatch and Worker list."} -->

#### Scenario: A verified app grant reaches an Android Worker that has no shared terminal

- **WHEN** a verified caller requests app installation with a current wildcard Control grant with Install apps
- **THEN** the Android Worker can be discovered and the request is routed without a target session. Terminal reads continue to require a shared session.

<!-- transition {"id":"hub-access.android-app-grant","from":"hub.online","to":"hub.online","actor":"worker","event":"install-on-empty-android","outcome":"routed","stay":"Device admission leaves terminal sharing in force.","expect":{"appInstallRouted":true,"unsharedTerminalRead":false},"source":["code:internal/hub/workers/master_calls.go","op:app_install"],"paths":["internal/hub/store/session_grant_bound.go"],"test":"internal/hub/workers/master_app_install_test.go::TestVerifiedAppInstallOnEmptyAndroidWorker","via":["test"],"logs":[],"noLog":"The fixture observes routing and terminal refusal; it does not install an application."} -->
