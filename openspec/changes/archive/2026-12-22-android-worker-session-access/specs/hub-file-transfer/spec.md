## ADDED Requirements

### Requirement: Authorize delegated access to the Minion files area

A Worker-scoped Minion files request SHALL require the target's advertised capability and the operation's current authority. A delegated operation SHALL require the matching file flag on a wildcard target grant, with Control required for push. Pulling from the Worker area and delegated file operations SHALL require files.worker_grant.v1. Earlier compatible Workers SHALL continue to offer Worker-area list and push to owners, administrators and appropriately scoped unbound API keys.

#### Scenario: A caller pulls without a target terminal

- **WHEN** an authorized caller selects the Minion files area as the source of a pull
- **THEN** the Hub records the pull against the target Worker and retains the area and target leg in the dispatched arguments.

<!-- transition {"id":"hub-file-transfer.worker-pull","from":"hub.online","to":"hub-file-transfer.admitted","actor":"caller","event":"pull-worker-file","outcome":"admitted","expect":{"area":"minion_files","session":"","direction":"pull"},"source":["code:internal/hub/files/admit.go","feature:files.worker_grant.v1"],"paths":["internal/hub/authz/files.go"],"test":"internal/hub/files/files_test.go::TestPullFromMinionFilesIsDecidedOnTheWorker","via":["test"],"logs":[],"noLog":"The fixture inspects the transfer record and dispatch arguments."} -->

#### Scenario: An older Worker accepts the established list caller

- **WHEN** a Worker with the original Minion files capability receives a list request from its owner or a calling session with a grant
- **THEN** the Hub routes the owner's list and refuses the delegated list before opening a stream. The delegated list routes when the connected Worker advertises the new capability.

<!-- transition {"id":"hub-file-transfer.worker-files-compat","from":"hub.online","to":"hub.online","actor":"caller","event":"list-worker-files","outcome":"version-checked","stay":"The target connection's capability decides the availability of delegated access.","expect":{"ownerListOnOldWorker":true,"delegatedListOnOldWorker":false,"delegatedListOnNewWorker":true},"source":["code:internal/hub/workers/route.go","feature:files.worker_scope.v1","feature:files.worker_grant.v1"],"paths":["internal/ops/features.go"],"test":"internal/hub/workers/master_app_install_test.go::TestMinionFilesListChecksDelegationCapabilityOnTheCurrentWorker","via":["test"],"logs":[],"noLog":"The fixture checks the selected connection and counts dispatches."} -->
