# Worker File Transfer Specification

## Purpose

The Worker proves the local file root, enforces current file permissions, and serves the data leg of an admitted transfer. An incoming transfer stays staged until its bytes and final authority are verified.

## Requirements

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

#### Scenario: Keep a running Minion files push on its own flag

- **WHEN** a Minion files push under a wildcard Control grant with both file flags reaches its second policy check after the owner changed the grant
- **THEN** the push goes on while Send files remains, also when Receive files was cleared, and is refused with access withdrawn once Send files is cleared.

[Source](../../../internal/policymap/evaluate.go) · [TestMinionFilesPushKeepsItsOwnFlag](../../../internal/worker/agent/access_withdrawn_test.go)

<!-- transition {"id":"worker-file-transfer.worker-push-own-flag","from":"worker.connected","to":"worker.connected","actor":"owner","event":"change-file-flags","outcome":"bounded","stay":"Only the push flag decides a running push.","expect":{"pushAfterReceiveCleared":true,"pushAfterSendCleared":false},"source":["code:internal/policymap/evaluate.go","feature:files.worker_grant.v1"],"paths":["internal/worker/agent/opserver.go"],"test":"internal/worker/agent/access_withdrawn_test.go::TestMinionFilesPushKeepsItsOwnFlag","via":["test"],"logs":[],"noLog":"The fixture decides the staged write again on changed access maps."} -->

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

### Requirement: Bind one data leg to the admitted connection and direction

An admitted Worker data leg SHALL bind the transfer ID, one-use token, direction, current connection and expiry. The Worker SHALL recheck current result authority when opening the leg and during transfer. Single-file ranges SHALL use the advertised representation identity and verified digest, and directory streams SHALL use checked manifests.

#### Scenario: Admit a once-only leg with the current connection identity

- **WHEN** an authorized caller presents the admitted token on the correct connection for the prepared transfer
- **THEN** the Worker accepts that leg and refuses a different connection, invalid token or repeated use

[Source](../../../internal/worker/agent/exec_files.go) · [TestFilesLegTokenBinding](../../../internal/worker/agent/exec_files_linux_test.go)

<!-- transition {"id":"worker-file-transfer.bind-leg","from":"worker-file-transfer.file-root","to":"worker-file-transfer.file-leg","actor":"client","event":"prepare-leg","outcome":"prepared","expect":{"rightConnectionAccepted":true,"wrongConnectionAccepted":false,"tokenReplayAccepted":false},"source":["code:internal/worker/agent/exec_files.go"],"paths":["internal/worker/agent/files_http.go"],"test":"internal/worker/agent/exec_files_linux_test.go::TestFilesLegTokenBinding","via":["test"],"logs":[],"noLog":"The target validates a data leg before transferring or publishing its bytes."} -->

#### Scenario: Serve an authorized range with distinct representation and body digests

- **WHEN** the admitted pull requests a range of a single file with a current ETag
- **THEN** the Worker returns partial content and supplies content and representation integrity evidence

[Source](../../../internal/worker/agent/files_http.go) · [TestFilesRangeAndDigests](../../../internal/worker/agent/exec_files_linux_test.go)

<!-- transition {"id":"worker-file-transfer.pull-range","from":"worker-file-transfer.file-leg","to":"worker-file-transfer.file-sent","actor":"client","event":"pull-leg","outcome":"range","end":true,"requires":["range","directory","withdrawn"],"expect":{"rangeStatus":206,"contentDigestPresent":true,"representationDigestPresent":true},"source":["code:internal/worker/agent/files_http.go","op:file_pull"],"paths":["internal/worker/agent/exec_files.go"],"test":"internal/worker/agent/exec_files_linux_test.go::TestFilesRangeAndDigests","via":["test"],"logs":[],"noLog":"The data leg reads a verified source and does not change it."} -->

#### Scenario: Stream a folder with a checked terminal manifest

- **WHEN** an authorized pull requests a verified directory
- **THEN** the leg returns tar, excludes protected entries and supplies manifest and content digests

[Source](../../../internal/worker/agent/files_http.go) · [TestFilesPullFolder](../../../internal/worker/agent/exec_files_linux_test.go)

<!-- transition {"id":"worker-file-transfer.pull-folder","from":"worker-file-transfer.file-leg","to":"worker-file-transfer.file-sent","actor":"client","event":"pull-leg","outcome":"directory","end":true,"expect":{"tar":true,"manifestDigestPresent":true,"protectedEntriesIncluded":false},"source":["code:internal/worker/agent/files_http.go","op:file_pull"],"paths":["internal/worker/agent/exec_files.go"],"test":"internal/worker/agent/exec_files_linux_test.go::TestFilesPullFolder","via":["test"],"logs":[],"noLog":"Packing the approved directory does not modify source files."} -->

#### Scenario: Cut a running pull leg on access withdrawal

- **WHEN** authorization is withdrawn while the Worker is sending a data leg
- **THEN** the Worker aborts the leg before it can complete

[Source](../../../internal/worker/agent/files_http.go) · [TestFilesPullLegCutOffOnWithdrawal](../../../internal/worker/agent/exec_files_linux_test.go)

<!-- transition {"id":"worker-file-transfer.pull-loss","from":"worker-file-transfer.file-leg","to":"worker-file-transfer.file-refused","actor":"client","event":"pull-leg","outcome":"withdrawn","end":true,"expect":{"completeTransferAfterWithdrawal":false},"source":["code:internal/worker/agent/files_http.go"],"paths":["internal/worker/agent/exec_files.go"],"test":"internal/worker/agent/exec_files_linux_test.go::TestFilesPullLegCutOffOnWithdrawal","via":["test"],"logs":[],"noLog":"The Worker aborts this leg while reading the source file."} -->

### Requirement: Stage, verify, reauthorize and publish any incoming transfer

The Worker SHALL stage received bytes under the destination root, verify content, representation and manifest integrity, and recheck current authority before atomic publication. It SHALL keep a previous destination safe on a conflict or interruption, avoid executable permissions, and return a receipt that describes the actual outcome.

#### Scenario: Publish only after receiving matching digests

- **WHEN** a complete authorized push arrives with matching digests and a free destination
- **THEN** the Worker publishes one non-executable file with the exact bytes and returns a delivered receipt

[Source](../../../internal/worker/agent/files_http.go) · [TestFilesPushFile](../../../internal/worker/agent/exec_files_linux_test.go)

<!-- transition {"id":"worker-file-transfer.publish","from":"worker-file-transfer.file-leg","to":"worker-file-transfer.file-published","actor":"client","event":"push-leg","outcome":"delivered","requires":["delivered","integrity-failed","withdrawn","link-ended","identical","unique-name"],"expect":{"status":201,"outcome":"delivered","files":1,"executable":false},"source":["code:internal/worker/agent/files_http.go","op:file_push"],"paths":["internal/worker/agent/exec_files.go"],"test":"internal/worker/agent/exec_files_linux_test.go::TestFilesPushFile","via":["test"],"logs":[],"noLog":"The data leg returns a receipt. The Hub combines it with the original operation audit."} -->

#### Scenario: Publish no final file when received digest verification fails

- **WHEN** the receiver reads the body but its content digest does not match the admission
- **THEN** the Worker returns integrity_failed and removes staged files without publishing the destination

[Source](../../../internal/worker/agent/files_http.go) · [TestFilesPushFile](../../../internal/worker/agent/exec_files_linux_test.go)

<!-- transition {"id":"worker-file-transfer.integrity","from":"worker-file-transfer.file-leg","to":"worker-file-transfer.file-refused","actor":"client","event":"push-leg","outcome":"integrity-failed","end":true,"expect":{"outcome":"failed_not_sent","reason":"integrity_failed","destinationPublished":false},"source":["code:internal/worker/agent/files_http.go","op:file_push"],"paths":["internal/filexfer/stage.go"],"test":"internal/worker/agent/exec_files_linux_test.go::TestFilesPushFile","via":["test"],"logs":[],"noLog":"The data leg cleans the staged bytes and returns the failure receipt."} -->

#### Scenario: Abort publication after authority is withdrawn

- **WHEN** a previously valid request loses its access basis while the receiver reads the body
- **THEN** the Worker’s final check prevents publishing the destination from the staged bytes

[Source](../../../internal/worker/agent/files_http.go) · [TestFilesPushWithdrawnBeforeThePublish](../../../internal/worker/agent/exec_files_linux_test.go)

<!-- transition {"id":"worker-file-transfer.push-withdrawn","from":"worker-file-transfer.file-leg","to":"worker-file-transfer.file-refused","actor":"client","event":"push-leg","outcome":"withdrawn","end":true,"expect":{"destinationPublished":false},"source":["code:internal/worker/agent/files_http.go"],"paths":["internal/worker/agent/exec_files.go"],"test":"internal/worker/agent/exec_files_linux_test.go::TestFilesPushWithdrawnBeforeThePublish","via":["test"],"logs":[],"noLog":"The final authorization guard aborts publication."} -->

#### Scenario: Abort publication when the admitting transport ends

- **WHEN** the authenticated connection that opened the transfer ends before publish
- **THEN** the final file is absent and the staging data is removed

[Source](../../../internal/worker/agent/files_http.go) · [TestFilesPushTransportEndedBeforeThePublish](../../../internal/worker/agent/exec_files_linux_test.go)

<!-- transition {"id":"worker-file-transfer.push-link-ended","from":"worker-file-transfer.file-leg","to":"worker-file-transfer.file-refused","actor":"client","event":"push-leg","outcome":"link-ended","end":true,"expect":{"destinationPublished":false,"stagingRetained":false},"source":["code:internal/worker/agent/files_http.go"],"paths":["internal/worker/agent/exec_files.go"],"test":"internal/worker/agent/exec_files_linux_test.go::TestFilesPushTransportEndedBeforeThePublish","via":["test"],"logs":[],"noLog":"The disconnection exits the staged data handler before its success receipt."} -->

#### Scenario: Reuse an identical destination with a declared verified digest

- **WHEN** a managed push provides a matching digest for bytes already present under the destination name
- **THEN** the Worker reports the existing object reused after verifying matching bytes

[Source](../../../internal/worker/agent/files_http.go) · [TestFilesPushDigestReuseAndUniqueNames](../../../internal/worker/agent/exec_files_linux_test.go)

<!-- transition {"id":"worker-file-transfer.same-digest","from":"worker-file-transfer.file-leg","to":"worker-file-transfer.file-published","actor":"client","event":"push-leg","outcome":"identical","expect":{"reused":true,"fileReplaced":false},"source":["code:internal/worker/agent/files_http.go"],"paths":["internal/worker/agent/exec_files.go"],"test":"internal/worker/agent/exec_files_linux_test.go::TestFilesPushDigestReuseAndUniqueNames","via":["test"],"logs":[],"noLog":"The receipt identifies verified reuse of the intact destination."} -->

#### Scenario: Choose a free name for different bytes when no overwrite was requested

- **WHEN** a digest-declared push encounters different bytes at the requested destination
- **THEN** it publishes under its selected available name and leaves the original destination intact

[Source](../../../internal/worker/agent/files_http.go) · [TestFilesPushDigestReuseAndUniqueNames](../../../internal/worker/agent/exec_files_linux_test.go)

<!-- transition {"id":"worker-file-transfer.unique-name","from":"worker-file-transfer.file-leg","to":"worker-file-transfer.file-published","actor":"client","event":"push-leg","outcome":"unique-name","expect":{"freeNameUsed":true,"originalPreserved":true},"source":["code:internal/worker/agent/files_http.go"],"paths":["internal/filexfer/stage.go"],"test":"internal/worker/agent/exec_files_linux_test.go::TestFilesPushDigestReuseAndUniqueNames","via":["test"],"logs":[],"noLog":"The data leg returns the actual published name in its receipt."} -->

#### Scenario: Retry reporting a completed transfer receipt after a restart

- **WHEN** the caller’s transfer receipt was persisted but could not be delivered before the Worker stopped
- **THEN** the new sender retries the same transfer receipt and removes the persisted item after a confirmed delivery

[Source](../../../internal/worker/agent/files_receipts.go) · [TestReceiptOutboxResendsAfterRestart](../../../internal/worker/agent/caller_files_unix_test.go)

<!-- transition {"id":"worker-file-transfer.durable-receipt","from":"worker-file-transfer.file-published","to":"worker-file-transfer.receipt-delivered","actor":"worker","event":"reconcile-receipt","outcome":"delivered","end":true,"expect":{"sameTransferId":true,"pendingAfterAck":0},"source":["code:internal/worker/agent/files_receipts.go"],"paths":["internal/worker/agent/caller_files_daemon.go"],"test":"internal/worker/agent/caller_files_unix_test.go::TestReceiptOutboxResendsAfterRestart","via":["test"],"logs":[],"noLog":"Reconciliation sends the existing receipt and does not repeat file publication."} -->
