## MODIFIED Requirements

### Requirement: Prove file capability and root before transfer

The Worker SHALL advertise files.v1 only when it can identify a supported and verifiable terminal file root or configured Minion files area. It SHALL apply local file direction policy, caller actions and current sharing where a terminal is used, and reject paths outside the proved root or protected by the sensitivity rules.

#### Scenario: Decline file operations when safe resolution is unavailable

- **WHEN** a client requests a transfer on a Worker that cannot verify terminal file roots
- **THEN** the Worker omits file capability and returns files_root_unknown when asked directly

[Source](../../../internal/worker/agent/exec_files.go) · [TestFilesUnavailableAnswersRootUnknown](../../../internal/worker/agent/exec_files_linux_test.go)

<!-- transition {"id":"worker-file-transfer.capability","from":"worker.connected","to":"worker.connected","actor":"client","event":"files-capability","outcome":"unavailable","stay":"Use a Worker and terminal host with supported file-root resolution.","expect":{"filesAnnounced":false,"code":"files_root_unknown"},"source":["code:internal/worker/agent/exec_files.go","feature:files.v1","worker:files"],"paths":["internal/worker/agent/files_module.go"],"test":"internal/worker/agent/exec_files_linux_test.go::TestFilesUnavailableAnswersRootUnknown","via":["test"],"logs":[],"noLog":"Capability refusal occurs before a data leg or file is created."} -->

#### Scenario: Accept a supported session root under the current identity floor

- **WHEN** the authorized operation targets a live shared session whose directory can be proved
- **THEN** the Worker opens that verified root and checks the permitted reply scope

[Source](../../../internal/worker/agent/exec_files.go) · [TestFilesRootFloor](../../../internal/worker/agent/exec_files_linux_test.go)

<!-- transition {"id":"worker-file-transfer.root","from":"worker.selected","to":"worker-file-transfer.file-root","actor":"client","event":"resolve-files","outcome":"session-root","requires":["session-root","refused"],"expect":{"provenRootAccepted":true,"floorEnforced":true},"source":["code:internal/worker/agent/exec_files.go"],"paths":["internal/filexfer/root_linux.go"],"test":"internal/worker/agent/exec_files_linux_test.go::TestFilesRootFloor","via":["test"],"logs":[],"noLog":"Root verification opens read handles and does not publish data."} -->

#### Scenario: Reject paths outside confinement or protected by file policy

- **WHEN** a caller targets a path outside the allowed root or a forbidden sensitive path
- **THEN** the target Worker refuses without beginning transfer or exposing bytes

[Source](../../../internal/worker/agent/exec_files.go) · [TestFilesConfinementRefusalsOfTheTargetWorker](../../../test/e2e/files_security_unix_test.go)

<!-- transition {"id":"worker-file-transfer.root-refusal","from":"worker.selected","to":"worker-file-transfer.file-refused","actor":"client","event":"resolve-files","outcome":"refused","end":true,"expect":{"outsideBytesReturned":false,"sensitiveBytesReturned":false},"source":["code:internal/worker/agent/exec_files.go","setting:file_transfer_allow_home"],"paths":["internal/filexfer/root_linux.go","internal/filexfer/path.go"],"test":"test/e2e/files_security_unix_test.go::TestFilesConfinementRefusalsOfTheTargetWorker","via":["test"],"logs":[],"noLog":"The target-side verification refuses before staging a data leg. Hub operation auditing is separate."} -->

#### Scenario: Allow the explicitly scoped Minion files area

- **WHEN** an authorized caller requests the configured Minion files area on the Worker
- **THEN** the Worker uses its confinement root without a terminal target. A direct grant for every target session needs the matching file flag to reach this area.

[Source](../../../internal/worker/agent/exec_files.go) · [TestFilesWorkerScopedMinionFiles](../../../internal/worker/agent/exec_files_linux_test.go)

<!-- transition {"id":"worker-file-transfer.worker-scope","from":"worker.connected","to":"worker-file-transfer.file-root","actor":"client","event":"resolve-worker-files","outcome":"worker-root","expect":{"sessionRequired":false,"confinedRoot":true},"source":["code:internal/worker/agent/exec_files.go","feature:files.worker_scope.v1"],"paths":["internal/worker/agent/opserver.go"],"test":"internal/worker/agent/exec_files_linux_test.go::TestFilesWorkerScopedMinionFiles","via":["test"],"logs":[],"noLog":"The executor test exercises the local transfer with a confined root."} -->

#### Scenario: Check the wildcard grant on the destination Worker

- **WHEN** a session-origin request specifies the Minion files area and the Worker evaluates its access map
- **THEN** a current wildcard target rule with the matching file flag authorizes only the file action. A named target and a missing flag are refused.

<!-- transition {"id":"worker-file-transfer.worker-file-grant","from":"worker.connected","to":"worker.connected","actor":"worker","event":"decide-worker-files-grant","outcome":"bounded","stay":"The decision grants only the current file action.","expect":{"wildcardFlagRequired":true,"namedTargetAllowed":false},"source":["code:internal/policymap/evaluate.go","feature:files.worker_grant.v1"],"paths":["internal/worker/agent/exec_files.go"],"test":"internal/policymap/policymap_test.go::TestPolicyMapEvaluateMinionFilesDirectGrant","via":["test"],"logs":[],"noLog":"The map fixture checks the admitted caller classes and file actions."} -->

#### Scenario: Page the verified directory from a bound cursor

- **WHEN** an authorized caller lists a verified directory with a small limit
- **THEN** the Worker returns that page and a cursor for a subsequent page, preserving listing scope and refusing invalid cursors

[Source](../../../internal/worker/agent/exec_files.go) · [TestFilesListPagination](../../../internal/worker/agent/exec_files_linux_test.go)

<!-- transition {"id":"worker-file-transfer.list-paged","from":"worker-file-transfer.file-root","to":"worker-file-transfer.file-root","actor":"client","event":"list-files","outcome":"paged","stay":"Continue listing with the valid cursor under the same authorization.","expect":{"paginationAvailable":true,"badCursorAccepted":false},"source":["code:internal/worker/agent/exec_files.go","op:file_list"],"test":"internal/worker/agent/exec_files_linux_test.go::TestFilesListPagination","via":["test"],"logs":[],"noLog":"Directory listing reads names without modifying files."} -->

#### Scenario: Refuse an ordinary caller transfer disabled by local policy

- **WHEN** an otherwise eligible local client requests a transfer when its local receive setting is off
- **THEN** the transfer is refused before local publication

[Source](../../../internal/worker/agent/caller_files_daemon.go) · [TestCallerPullDisabledLocally](../../../internal/worker/agent/caller_files_unix_test.go)

<!-- transition {"id":"worker-file-transfer.local-disabled","from":"worker-file-transfer.file-root","to":"worker-file-transfer.file-refused","actor":"client","event":"prepare-leg","outcome":"local-disabled","end":true,"requires":["local-disabled","prepared"],"expect":{"publicationOccurred":false},"source":["code:internal/worker/agent/caller_files_daemon.go","setting:file_transfer"],"paths":["internal/worker/agent/exec_files.go"],"test":"internal/worker/agent/caller_files_unix_test.go::TestCallerPullDisabledLocally","via":["test"],"logs":[],"noLog":"The local policy gate stops before a file leg is admitted."} -->
