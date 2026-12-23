# Hub File Transfers Specification

## Purpose

The Hub authorizes and relays file reads and writes between bound participants. It retains transfer metadata and audit records. File bytes move directly through the relay to the receiving leg.

## Requirements

### Requirement: Admit the resolved file operation

The Hub SHALL resolve the file area, Worker, session where applicable and current authority for both sides. A successful admission requires a durable transfer record before the target receives a request.

#### Scenario: Admit a file pull before routing it

- **WHEN** an authorized caller requests a file from a named session
- **THEN** the target receives a Hub-issued transfer identifier and target-leg token after the admission record exists. The caller receives a different token scoped to the same transfer

[Source](../../../internal/hub/files/admit.go) · [TestPullRelayAndReceipt](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.pull-admitted","from":"session.selected","to":"hub-file-transfer.admitted","actor":"member","event":"pull","outcome":"admitted","entry":true,"requires":["admitted","policy-denied","storage-failed"],"expect":{"record_state":"admitted","distinct_leg_tokens":true},"source":["code:internal/hub/files/admit.go","op:file_pull","hub:files","cli:file_pull"],"paths":["internal/hub/server/mod_files_calls.go"],"test":"internal/hub/files/files_test.go::TestPullRelayAndReceipt","via":["test"],"logs":[],"noLog":"The focused assertion reads the transfer record before the target call."} -->

#### Scenario: Refuse file access under the Hub policy

- **WHEN** the Hub disables file transfers and a caller asks for a pull
- **THEN** the caller receives a refusal and the target receives no transfer preparation

[Source](../../../internal/hub/files/admit.go) · [TestHubPolicyOff](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.pull-policy-denied","from":"session.selected","to":"hub-file-transfer.denied","actor":"member","event":"pull","outcome":"policy-denied","end":true,"expect":{"admitted":false,"target_prepared":false},"source":["code:internal/hub/files/admit.go","setting:file_transfer_policy"],"paths":["internal/hub/files/gate.go"],"test":"internal/hub/files/files_test.go::TestHubPolicyOff","via":["test"],"logs":[],"noLog":"The probe checks the admission refusal and skips the relay."} -->

#### Scenario: Refuse a pull when the record cannot be stored

- **WHEN** the admission write fails before the target has been called
- **THEN** the caller receives an internal error and there is no dispatch or open transfer

[Source](../../../internal/hub/files/admit.go) · [TestInsertFailureRefuses](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.pull-storage-failed","from":"session.selected","to":"hub-file-transfer.storage-failed","actor":"member","event":"pull","outcome":"storage-failed","end":true,"expect":{"error":"internal","dispatched":false},"source":["code:internal/hub/files/admit.go"],"paths":["internal/hub/store/file_transfers.go"],"test":"internal/hub/files/files_test.go::TestInsertFailureRefuses","via":["test"],"logs":[],"noLog":"The assertion measures refusal and lack of dispatch."} -->

#### Scenario: Admit a push to the chosen folder

- **WHEN** the browser submits one named file into a folder previously listed for this session
- **THEN** the Hub admits the push for that selected folder and returns an upload route for its transfer

[Source](../../../internal/hub/web/page_session_files.go) · [TestFilesPushAdmitsOneFileIntoTheListedFolder](../../../internal/hub/web/page_session_files_test.go)

<!-- transition {"id":"hub-file-transfer.push-admitted","from":"session.selected","to":"hub-file-transfer.admitted","actor":"member","event":"push","outcome":"admitted","expect":{"selected_folder_preserved":true,"upload_route":true},"source":["code:internal/hub/web/page_session_files.go","op:file_push","web:POST /s/{worker}/{session}/files/push","web:PUT /s/{worker}/{session}/files/upload/{transfer}","cli:file_push"],"paths":["internal/hub/files/admit.go"],"test":"internal/hub/web/page_session_files_test.go::TestFilesPushAdmitsOneFileIntoTheListedFolder","via":["test"],"logs":[],"noLog":"The web adapter test inspects the admission and upload route."} -->

#### Scenario: Authorize the Worker-owned area separately

- **WHEN** an authorized caller pushes into the Worker file area without a session and the Worker accepts the write
- **THEN** the target Worker decides that area and the accepted dispatch names the Worker file area without a session

[Source](../../../internal/hub/files/gate.go) · [TestPushIntoMinionFilesIsDecidedOnTheWorker](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.worker-owned-area","from":"hub.online","to":"hub-file-transfer.admitted","actor":"member","event":"push-worker-file","outcome":"admitted","entry":true,"expect":{"area":"minion_files","session":""},"source":["code:internal/hub/files/gate.go"],"paths":["internal/hub/files/admit.go"],"test":"internal/hub/files/files_test.go::TestPushIntoMinionFilesIsDecidedOnTheWorker","via":["test"],"logs":[],"noLog":"The test records the decision passed to the target."} -->

#### Scenario: List a page in the resolved session

- **WHEN** an authorized user opens the Files pane for a Worker that supports the feature and requests a directory page
- **THEN** the directory listing escapes names and carries the pagination cursor without targeting a different session

[Source](../../../internal/hub/web/page_session_files.go) · [TestFilesListEscapesNamesAndPaginates](../../../internal/hub/web/page_session_files_test.go)

<!-- transition {"id":"hub-file-transfer.list-files","from":"session.selected","to":"hub-file-transfer.listing","actor":"member","event":"list","outcome":"page","end":true,"expect":{"names_escaped":true,"cursor_present":true},"source":["code:internal/hub/web/page_session_files.go","op:file_list","web:POST /s/{worker}/{session}/files/list","cli:file_list"],"paths":["internal/hub/web/static/session-files.js","internal/hub/server/mod_files_calls.go"],"test":"internal/hub/web/page_session_files_test.go::TestFilesListEscapesNamesAndPaginates","via":["test"],"logs":[],"noLog":"This read renders a directory page and performs no transfer."} -->

### Requirement: Bind and reauthorize the byte stream

A transfer leg SHALL require the current identity and connection where applicable, the correct direction, and a live single-use token. The relay SHALL enforce the current authorization during the stream and before forwarding terminal verification evidence.

#### Scenario: Open the intended pull leg once

- **WHEN** the authenticated receiver opens the unexpired caller leg with its issued token
- **THEN** the relay returns the bytes and the digest trailer. A second opening of the same leg returns Gone

[Source](../../../internal/hub/files/http.go) · [TestPullRelayAndReceipt](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.open-leg","from":"hub-file-transfer.admitted","to":"hub-file-transfer.streaming","actor":"receiver","event":"open","outcome":"opened","requires":["opened","wrong-binding","expired"],"expect":{"status":200,"digest_trailer":true,"second_open_status":410},"source":["code:internal/hub/files/http.go","http:/files/v1/transfers/"],"paths":["internal/hub/files/relay.go"],"test":"internal/hub/files/files_test.go::TestPullRelayAndReceipt","via":["test"],"logs":[],"noLog":"The assertions inspect the HTTP body, trailer and repeat-open status."} -->

#### Scenario: Refuse a token used by another principal or leg

- **WHEN** an unrelated principal attempts the leg or the caller presents the target-side token
- **THEN** the attempt receives Forbidden. The issued caller token remains usable by its receiver

[Source](../../../internal/hub/files/relay.go) · [TestLegBinding](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.wrong-leg","from":"hub-file-transfer.admitted","to":"hub-file-transfer.admitted","actor":"receiver","event":"open","outcome":"wrong-binding","stay":"The rightful receiver can retry with the correct caller-side token.","expect":{"status":403,"leg_remains_openable":true},"source":["code:internal/hub/files/relay.go"],"paths":["internal/hub/files/http.go"],"test":"internal/hub/files/files_test.go::TestLegBinding","via":["test"],"logs":[],"noLog":"The test checks HTTP status and successful read by the proper receiver."} -->

#### Scenario: Expire an unopened leg

- **WHEN** the receiver first opens a leg after its window ends
- **THEN** the request returns Gone

[Source](../../../internal/hub/files/relay.go) · [TestExpiry](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.expired-leg","from":"hub-file-transfer.admitted","to":"hub-file-transfer.expired","actor":"receiver","event":"open","outcome":"expired","end":true,"expect":{"status":410},"source":["code:internal/hub/files/relay.go"],"paths":["internal/hub/files/admit.go"],"test":"internal/hub/files/files_test.go::TestExpiry","via":["test"],"logs":[],"noLog":"The controlled clock probe checks the expired-leg response."} -->

#### Scenario: Relay a matching single-file resume request

- **WHEN** the receiver resumes a single file with a valid Range and matching If-Range validator
- **THEN** the target supplies the requested byte range and the receiver combines it with existing bytes under the file validator

[Source](../../../internal/hub/files/relay.go) · [TestFilesResumeOfASingleFileWithRangeAndIfRange](../../../test/e2e/files_resume_revoke_unix_test.go)

<!-- transition {"id":"hub-file-transfer.range","from":"hub-file-transfer.streaming","to":"hub-file-transfer.streaming","actor":"receiver","event":"resume","outcome":"partial-content","stay":"The receiver resumes verification from the requested offset.","expect":{"status":206,"full_readback_matches":true},"source":["code:internal/hub/files/relay.go"],"test":"test/e2e/files_resume_revoke_unix_test.go::TestFilesResumeOfASingleFileWithRangeAndIfRange","via":["test"],"logs":[],"noLog":"The resume probe compares the resumed file and range response."} -->

#### Scenario: Reset both legs when access is lost midstream

- **WHEN** the periodic decision refuses the transfer after some bytes move
- **THEN** the caller does not receive a normal completion and the durable state becomes failed_not_sent

[Source](../../../internal/hub/files/relay.go) · [TestRedecideResetsLegs](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.body-reauthorize-denial","from":"hub-file-transfer.streaming","to":"hub-file-transfer.failed","actor":"hub","event":"recheck","outcome":"denied","end":true,"expect":{"state":"failed_not_sent","normal_completion":false},"source":["code:internal/hub/files/relay.go"],"paths":["internal/hub/files/gate.go"],"test":"internal/hub/files/files_test.go::TestRedecideResetsLegs","via":["test"],"logs":[],"noLog":"The test checks the interrupted caller body and transfer state."} -->

#### Scenario: Withhold terminal trailers after revocation

- **WHEN** authorization is withdrawn after the body ends and before relay of the digest trailer
- **THEN** the Hub withholds the digest trailer, and the final record is failed_not_sent with reason forbidden

[Source](../../../internal/hub/files/gate.go) · [TestCommitGateWithholdsTrailers](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.final-reauthorize-denial","from":"hub-file-transfer.streaming","to":"hub-file-transfer.failed","actor":"hub","event":"finish-body","outcome":"denied","requires":["denied","verified"],"expect":{"state":"failed_not_sent","reason":"forbidden","digest_trailer":false},"source":["code:internal/hub/files/gate.go"],"paths":["internal/hub/files/relay.go","internal/hub/files/keylive_test.go"],"test":"internal/hub/files/files_test.go::TestCommitGateWithholdsTrailers","via":["test"],"logs":[],"noLog":"The observed refusal is proven by trailer absence and the stored result."} -->

#### Scenario: Forward the verified transfer receipt data

- **WHEN** the body ends successfully and current authority still permits a pull
- **THEN** the receiver gets the digest trailer and the Hub holds the pull for its receiver receipt

[Source](../../../internal/hub/files/relay.go) · [TestPullRelayAndReceipt](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.final-reauthorize-allow","from":"hub-file-transfer.streaming","to":"hub-file-transfer.receipt-pending","actor":"hub","event":"finish-body","outcome":"verified","expect":{"digest_trailer":true,"awaits_receipt":true},"source":["code:internal/hub/files/relay.go"],"paths":["internal/hub/files/receipt.go"],"test":"internal/hub/files/files_test.go::TestPullRelayAndReceipt","via":["test"],"logs":[],"noLog":"The test reads the final trailer and subsequent pre-receipt state."} -->

### Requirement: Record transfer evidence and show scoped history

The Hub SHALL report the durable outcome associated with the transfer identifier. The receiving participant must authenticate its receipt. A restart may leave delivery unknown until eligible evidence resolves it.

#### Scenario: Settle the pull from the intended receiver

- **WHEN** the authenticated receiving principal with the original caller-leg token submits a delivered pull receipt
- **THEN** the same record becomes delivered and keeps the manifest digest and byte count. Returning the same terminal receipt leaves the result unchanged

[Source](../../../internal/hub/files/receipt.go) · [TestPullRelayAndReceipt](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.pull-receipt","from":"hub-file-transfer.receipt-pending","to":"hub-file-transfer.delivered","actor":"receiver","event":"receipt","outcome":"delivered","end":true,"requires":["delivered","wrong-token"],"expect":{"state":"delivered","repeat_state":"delivered","digest_recorded":true},"source":["code:internal/hub/files/receipt.go","op:file_receipt","cli:file_receipt"],"paths":["internal/hub/store/file_transfers.go","internal/hub/files/audit.go"],"test":"internal/hub/files/files_test.go::TestPullRelayAndReceipt","via":["test"],"logs":["file.pull@audit"]} -->

#### Scenario: Refuse a receipt for the wrong leg

- **WHEN** a purported pull receipt uses the sender token or a different principal
- **THEN** the receipt returns Forbidden and the intended receiver can still report delivery

[Source](../../../internal/hub/files/receipt.go) · [TestPullRelayAndReceipt](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.pull-wrong-receipt","from":"hub-file-transfer.receipt-pending","to":"hub-file-transfer.receipt-pending","actor":"receiver","event":"receipt","outcome":"wrong-token","stay":"The receiver may submit the matching caller-leg token.","expect":{"error":"forbidden","rightful_receipt_allowed":true},"source":["code:internal/hub/files/receipt.go"],"test":"internal/hub/files/files_test.go::TestPullRelayAndReceipt","via":["test"],"logs":[],"noLog":"The test checks authorization errors before recording the proper receipt."} -->

#### Scenario: Recover open transfer records as unknown

- **WHEN** the Hub starts with an open transfer from its previous process
- **THEN** the transfer is recovered as unknown and stays identifiable for a valid late receipt

[Source](../../../internal/hub/files/reconcile.go) · [TestRecoverAndLateReceipt](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.recover-open","from":"hub-file-transfer.receipt-pending","to":"hub-file-transfer.unknown","actor":"hub","event":"recover","outcome":"unknown","expect":{"recovered_id_preserved":true,"state":"unknown"},"source":["code:internal/hub/files/reconcile.go"],"paths":["internal/hub/files/receipt.go","internal/hub/store/file_transfers.go"],"test":"internal/hub/files/files_test.go::TestRecoverAndLateReceipt","via":["test"],"logs":[],"noLog":"The probe reads the recovered transfer identifier."} -->

#### Scenario: Resolve unknown delivery with an authenticated late receipt

- **WHEN** the intended receiver reports a delivered pull after the Hub recovered the transfer
- **THEN** the same recovered transfer becomes delivered using the persisted token binding

[Source](../../../internal/hub/files/receipt.go) · [TestRecoverAndLateReceipt](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.late-receipt","from":"hub-file-transfer.unknown","to":"hub-file-transfer.delivered","actor":"receiver","event":"receipt","outcome":"delivered","expect":{"state":"delivered","transfer_identity_preserved":true},"source":["code:internal/hub/files/receipt.go"],"paths":["internal/hub/store/file_transfers.go"],"test":"internal/hub/files/files_test.go::TestRecoverAndLateReceipt","via":["test"],"logs":[],"noLog":"The restart fixture reads the resolved receipt result."} -->

#### Scenario: Preserve a target push refusal

- **WHEN** the receiving Worker answers the upload with a valid refusal receipt
- **THEN** the transfer records the target reason and reports a failed delivery

[Source](../../../internal/hub/files/relay.go) · [TestPushRefusedReceiptKeepsItsReason](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.push-receipt-refused","from":"hub-file-transfer.streaming","to":"hub-file-transfer.failed","actor":"worker","event":"receipt","outcome":"refused","expect":{"state":"failed_not_sent","reason":"forbidden"},"source":["code:internal/hub/files/relay.go"],"paths":["internal/hub/files/audit.go"],"test":"internal/hub/files/files_test.go::TestPushRefusedReceiptKeepsItsReason","via":["test"],"logs":[],"noLog":"The assertion checks the durable reason from the receiving side."} -->

#### Scenario: Scope history to the authorized user

- **WHEN** the transfer owner, an unrelated user and a Worker each request transfer history
- **THEN** the owner sees the transfer, the unrelated user receives no matching record and the Worker receives Forbidden

[Source](../../../internal/hub/files/history.go) · [TestHistory](../../../internal/hub/files/files_test.go)

<!-- transition {"id":"hub-file-transfer.transfer-history","from":"hub.signed-in","to":"hub-file-transfer.history-read","actor":"member","event":"history","outcome":"scoped","entry":true,"end":true,"expect":{"owner_rows":1,"unrelated_rows":0,"worker_error":"forbidden"},"source":["code:internal/hub/files/history.go","op:file_transfers_list","web:GET /files/history","cli:file_transfers_list","migration:hub/0043_file_transfer","setting:file_transfer_retention_days"],"paths":["internal/hub/store/file_transfers.go","internal/hub/web/page_files_history.go"],"test":"internal/hub/files/files_test.go::TestHistory","via":["test"],"logs":[],"noLog":"History is a scoped read. The fixture checks rows and status."} -->

### Requirement: Authorize delegated access to the Minion files area

A Worker-scoped Minion files request SHALL require the target's advertised capability and the operation's current authority. A delegated operation SHALL require the matching file flag on a wildcard target grant (Control for push) and an approved Minion Android app as its target. Pulling from the Worker area and delegated file operations SHALL require files.worker_grant.v1. Earlier compatible Workers SHALL keep Worker-area list and push for owners, administrators and scoped unbound API keys.

#### Scenario: A caller pulls without a target terminal

- **WHEN** an authorized caller selects the Minion files area as the source of a pull
- **THEN** the Hub records the pull against the target Worker and retains the area and target leg in the dispatched arguments.

<!-- transition {"id":"hub-file-transfer.worker-pull","from":"hub.online","to":"hub-file-transfer.admitted","actor":"caller","event":"pull-worker-file","outcome":"admitted","expect":{"area":"minion_files","session":"","direction":"pull"},"source":["code:internal/hub/files/admit.go","feature:files.worker_grant.v1"],"paths":["internal/hub/authz/files.go"],"test":"internal/hub/files/files_test.go::TestPullFromMinionFilesIsDecidedOnTheWorker","via":["test"],"logs":[],"noLog":"The fixture inspects the transfer record and dispatch arguments."} -->

#### Scenario: An older Worker accepts the established list caller

- **WHEN** a Worker with the original Minion files capability receives a list request from its owner or a calling session with a grant
- **THEN** the Hub routes the owner's list and refuses the delegated list before opening a stream. The delegated list routes when the connected Worker advertises the new capability.

<!-- transition {"id":"hub-file-transfer.worker-files-compat","from":"hub.online","to":"hub.online","actor":"caller","event":"list-worker-files","outcome":"version-checked","stay":"The target connection's capability decides the availability of delegated access.","expect":{"ownerListOnOldWorker":true,"delegatedListOnOldWorker":false,"delegatedListOnNewWorker":true},"source":["code:internal/hub/workers/route.go","feature:files.worker_scope.v1","feature:files.worker_grant.v1"],"paths":["internal/ops/features.go"],"test":"internal/hub/workers/master_app_install_test.go::TestMinionFilesListChecksDelegationCapabilityOnTheCurrentWorker","via":["test"],"logs":[],"noLog":"The fixture checks the selected connection and counts dispatches."} -->

#### Scenario: A session grant reaches Minion files only on the Android app

- **WHEN** a calling session with a wildcard grant and the file flags lists the Minion files area of a Worker that announces the capabilities without being the Minion Android app, or of a pending Android Worker
- **THEN** the Hub refuses the request before opening a stream and names the cause, while the owner's list on that Worker still routes and the same grant routes on the approved Android app.

<!-- transition {"id":"hub-file-transfer.worker-files-android-only","from":"hub.online","to":"hub.online","actor":"caller","event":"list-worker-files","outcome":"refused","stay":"The target connection's facts and approval decide device access without a session.","expect":{"delegatedListOnAndroid":true,"delegatedListOnOtherWorker":false,"delegatedListOnPendingWorker":false,"ownerListOnOtherWorker":true},"source":["code:internal/hub/workers/route.go","feature:files.worker_grant.v1"],"paths":["internal/hub/workers/hidden.go"],"test":"internal/hub/workers/master_app_install_test.go::TestMinionFilesListChecksDelegationCapabilityOnTheCurrentWorker","via":["test"],"logs":[],"noLog":"The fixture checks the refusal code and counts dispatches."} -->
