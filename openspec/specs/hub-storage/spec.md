# Hub storage, migration and restoration Specification

## Purpose

The database, encryption key, identity files and independently retained withdrawals form one recovery boundary. Operators must be able to recover it without quietly undoing a later revocation.

## Requirements

### Requirement: Open a private store and advance its schema

The Hub SHALL keep the database and data key owner-only, tighten existing database side files, and refuse a missing key for an existing database. It SHALL open SQLite with WAL, immediate write transactions and a busy timeout. It SHALL protect an existing database before migration and reject a newer schema.

#### Scenario: Open a new store

- **WHEN** the data directory is empty
- **THEN** the Hub creates private database and key files. The connection uses WAL and a 5,000 ms busy timeout.

[Source](../../../internal/hub/store/db.go) · [TestOpenCreatesDatabaseWithConnectionSettings](../../../internal/hub/store/db_test.go)

<!-- transition {"id":"hub-storage.open","from":"hub-storage.directory","to":"hub-storage.schema","actor":"store","event":"open","outcome":"created","entry":true,"requires":["created","reopened","no-key"],"expect":{"journal":"wal","busyTimeoutMs":5000},"source":["code:internal/hub/store/db.go"],"test":"internal/hub/store/db_test.go::TestOpenCreatesDatabaseWithConnectionSettings","via":["test"],"logs":[],"noLog":"This connection probe inspects SQLite settings before audit setup."} -->

#### Scenario: Reopen a restored store

- **WHEN** the database and its WAL and shared-memory files are present with excessive permissions
- **THEN** opening tightens their permissions and reuses the data key.

[Source](../../../internal/hub/store/db.go) · [TestOpenTightensRestoredWALAndSHM](../../../internal/hub/store/db_test.go)

<!-- transition {"id":"hub-storage.reopen","from":"hub-storage.directory","to":"hub-storage.schema","actor":"store","event":"open","outcome":"reopened","expect":{"privateSideFiles":true},"source":["code:internal/hub/store/db.go"],"test":"internal/hub/store/db_test.go::TestOpenTightensRestoredWALAndSHM","via":["test"],"logs":[],"noLog":"Filesystem mode changes are checked directly before startup."} -->

#### Scenario: Avoid replacing a missing key

- **WHEN** a database exists without its data key
- **THEN** open fails without substituting a new key. The operator must recover compatible key material.

[Source](../../../internal/hub/store/db.go) · [TestOpenRefusesMissingKeyForExistingDatabase](../../../internal/hub/store/db_test.go)

<!-- transition {"id":"hub-storage.key","from":"hub-storage.directory","to":"hub-storage.refused","actor":"store","event":"open","outcome":"no-key","end":true,"expect":{"replacementKey":false},"source":["code:internal/hub/store/db.go"],"test":"internal/hub/store/db_test.go::TestOpenRefusesMissingKeyForExistingDatabase","via":["test"],"logs":[],"noLog":"The failure precedes a usable encrypted store."} -->

#### Scenario: Preserve the previous version before application

- **WHEN** an older database needs embedded migrations
- **THEN** the Hub takes a backup before applying pending scripts in order. A later open skips applied versions.

[Source](../../../internal/hub/store/db.go) · [TestOpenBacksUpBeforeMigrating](../../../internal/hub/store/db_test.go)

<!-- transition {"id":"hub-storage.migrate","from":"hub-storage.schema","to":"hub-storage.available","actor":"store","event":"migrate","outcome":"current","requires":["current","newer","failed"],"expect":{"backupBeforeUpgrade":true},"source":["code:internal/hub/store/db.go","migration:hub/0006_pairings","migration:hub/0023_pairing_resume","migration:hub/0049_retire_pairing"],"paths":["internal/hub/store/migrate.go"],"test":"internal/hub/store/db_test.go::TestOpenBacksUpBeforeMigrating","via":["test"],"logs":[],"noLog":"The proof checks schema and backup artifacts, outside user audit operations."} -->

#### Scenario: Refuse a database from a newer release

- **WHEN** the recorded schema version exceeds the embedded migration set
- **THEN** the Hub stops without downgrading the schema.

[Source](../../../internal/hub/store/db.go) · [TestOpenRefusesNewerSchema](../../../internal/hub/store/db_test.go)

<!-- transition {"id":"hub-storage.newer","from":"hub-storage.schema","to":"hub-storage.refused","actor":"store","event":"migrate","outcome":"newer","expect":{"downgraded":false},"source":["code:internal/hub/store/db.go"],"paths":["internal/hub/store/migrate.go"],"test":"internal/hub/store/db_test.go::TestOpenRefusesNewerSchema","via":["test"],"logs":[],"noLog":"Version refusal reaches the opening caller."} -->

#### Scenario: Roll back an invalid script

- **WHEN** an embedded migration fails after starting to modify the schema
- **THEN** uncommitted schema changes are rolled back and startup fails.

[Source](../../../internal/hub/store/db.go) · [TestOpenBadMigrationLeavesNoPartialSchema](../../../internal/hub/store/db_test.go)

<!-- transition {"id":"hub-storage.migration-error","from":"hub-storage.schema","to":"hub-storage.refused","actor":"store","event":"migrate","outcome":"failed","expect":{"partialSchema":false},"source":["code:internal/hub/store/db.go"],"paths":["internal/hub/store/migrate.go"],"test":"internal/hub/store/db_test.go::TestOpenBadMigrationLeavesNoPartialSchema","via":["test"],"logs":[],"noLog":"A migration failure is returned before the application starts."} -->

### Requirement: Isolate transaction effects

Database transactions SHALL release the write lock on success, error, panic and goroutine exit. Post-commit observers SHALL run only after successful commit. A panic SHALL propagate after rollback.

#### Scenario: Commit one unit

- **WHEN** a transaction callback succeeds and SQLite commits
- **THEN** another reader sees the committed state. Registered after-commit work may now run.

[Source](../../../internal/hub/store/tx.go) · [TestTxCommits](../../../internal/hub/store/tx_test.go)

<!-- transition {"id":"hub-storage.commit","from":"hub-storage.available","to":"hub-storage.available","actor":"store","event":"transact","outcome":"committed","stay":"A completed transaction leaves the store ready for a new one.","requires":["committed","error","panic","exit"],"expect":{"committed":true},"source":["code:internal/hub/store/tx.go"],"paths":["internal/hub/store/aftercommit.go"],"test":"internal/hub/store/tx_test.go::TestTxCommits","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Roll back a rejected write

- **WHEN** a constraint blocks a write after earlier changes in the transaction
- **THEN** none of the transaction changes become visible.

[Source](../../../internal/hub/store/tx.go) · [TestTxRollsBackOnConstraintError](../../../internal/hub/store/tx_test.go)

<!-- transition {"id":"hub-storage.constraint","from":"hub-storage.available","to":"hub-storage.available","actor":"store","event":"transact","outcome":"error","stay":"The caller can fix its input and start a fresh transaction.","expect":{"committed":false},"source":["code:internal/hub/store/tx.go"],"test":"internal/hub/store/tx_test.go::TestTxRollsBackOnConstraintError","via":["test"],"logs":[],"noLog":"No commit means there is no success notification."} -->

#### Scenario: Propagate a callback panic

- **WHEN** the transaction body panics
- **THEN** the store rolls back before the caller observes the panic.

[Source](../../../internal/hub/store/tx.go) · [TestTxRollsBackOnPanicAndRepanics](../../../internal/hub/store/tx_test.go)

<!-- transition {"id":"hub-storage.panic","from":"hub-storage.available","to":"hub-storage.available","actor":"store","event":"transact","outcome":"panic","stay":"The recovered caller can still obtain a write lock.","expect":{"panicPropagated":true,"committed":false},"source":["code:internal/hub/store/tx.go"],"test":"internal/hub/store/tx_test.go::TestTxRollsBackOnPanicAndRepanics","via":["test"],"logs":[],"noLog":"The caller is responsible for handling a propagated panic."} -->

#### Scenario: Release a lock on early goroutine exit

- **WHEN** the transaction goroutine exits without returning a result
- **THEN** the next writer can acquire the lock without inheriting uncommitted changes.

[Source](../../../internal/hub/store/tx.go) · [TestTxReleasesWriteLockOnGoexit](../../../internal/hub/store/tx_test.go)

<!-- transition {"id":"hub-storage.exit","from":"hub-storage.available","to":"hub-storage.available","actor":"store","event":"transact","outcome":"exit","stay":"A subsequent independent writer can proceed.","expect":{"writeLockReleased":true},"source":["code:internal/hub/store/tx.go"],"test":"internal/hub/store/tx_test.go::TestTxReleasesWriteLockOnGoexit","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Take a consistent and deliberate backup

The backup command SHALL require an explicit encryption choice. It SHALL bind files and digests to the database snapshot, including the recorded signing state and applicable TLS files. A concurrent identity transition SHALL trigger another selection attempt or fail the backup, never a successful mixed-generation archive.

#### Scenario: Require a protection choice

- **WHEN** the operator requests a backup without a passphrase choice or the explicit unencrypted option
- **THEN** the command refuses to create the archive.

[Source](../../../internal/cli/hub_backup.go) · [TestHubBackupWithoutAnEncryptionChoiceIsRefused](../../../internal/cli/hub_backup_encrypt_test.go)

<!-- transition {"id":"hub-storage.choice","from":"hub-storage.available","to":"hub-storage.available","actor":"operator","event":"backup","outcome":"unspecified","stay":"The operator can select encryption or deliberately request plaintext.","requires":["unspecified","encrypted","plain"],"expect":{"written":false},"source":["code:internal/cli/hub_backup.go","cli:hub backup"],"test":"internal/cli/hub_backup_encrypt_test.go::TestHubBackupWithoutAnEncryptionChoiceIsRefused","via":["test"],"logs":[],"noLog":"The CLI rejects the arguments before backup creation."} -->

#### Scenario: Encrypt a live backup

- **WHEN** the operator supplies a private nonempty passphrase file
- **THEN** the archive is encrypted and can be restored with the same passphrase, including encrypted OIDC settings.

[Source](../../../internal/hub/store/backup.go) · [TestEncryptedBackupRoundTripDecryptsTheOIDCSecret](../../../internal/hub/store/backup_encrypt_test.go)

<!-- transition {"id":"hub-storage.age","from":"hub-storage.available","to":"hub-storage.archive","actor":"operator","event":"backup","outcome":"encrypted","expect":{"encrypted":true,"secretRecovered":true},"source":["code:internal/hub/store/backup.go"],"paths":["internal/cli/hub_backup.go"],"test":"internal/hub/store/backup_encrypt_test.go::TestEncryptedBackupRoundTripDecryptsTheOIDCSecret","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Warn before handling a plaintext archive

- **WHEN** the operator explicitly requests an unencrypted backup
- **THEN** the command warns that the archive contains sensitive material and creates the backup.

[Source](../../../internal/cli/hub_backup.go) · [TestHubBackupUnencryptedWarns](../../../internal/cli/hub_backup_encrypt_test.go)

<!-- transition {"id":"hub-storage.plain","from":"hub-storage.available","to":"hub-storage.archive","actor":"operator","event":"backup","outcome":"plain","expect":{"encrypted":false,"warning":true},"source":["code:internal/cli/hub_backup.go"],"paths":["internal/hub/store/backup.go"],"test":"internal/cli/hub_backup_encrypt_test.go::TestHubBackupUnencryptedWarns","via":["test"],"logs":["unencrypted-warning@stdout"]} -->

#### Scenario: Reconcile a moving identity

- **WHEN** the signing state changes between the database copy and file selection
- **THEN** the snapshot procedure retries until its chosen files fit the copied state or it exhausts the allowed attempts.

[Source](../../../internal/hub/store/backup_identity.go) · [TestSnapshotRetriesWhenTheStateMovesOn](../../../internal/hub/store/backup_identity_test.go)

<!-- transition {"id":"hub-storage.race","from":"hub-storage.available","to":"hub-storage.available","actor":"store","event":"reconcile-snapshot","outcome":"retry","stay":"A new copy can provide a consistent snapshot during rotation.","expect":{"retry":true,"mixedGenerationAccepted":false},"source":["code:internal/hub/store/backup_identity.go"],"paths":["internal/hub/store/backup.go"],"test":"internal/hub/store/backup_identity_test.go::TestSnapshotRetriesWhenTheStateMovesOn","via":["test"],"logs":[],"noLog":"The retry is internal to archive assembly."} -->

### Requirement: Verify before replacing the destination

Restore SHALL validate the archive stream, entry names, declared sizes, digests, database integrity, schema and identity before installation. It SHALL enforce the configured byte limits, refuse a nonempty destination without force, and preserve the original installation or recoverable old files on a failed replacement.

#### Scenario: Verify a known archive

- **WHEN** the operator restores an intact compatible archive with the required passphrase
- **THEN** restore stages and validates the data before changing the destination. A legacy plain archive is also readable.

[Source](../../../internal/cli/hub_restore.go) · [TestRestoreRoundTrip](../../../internal/hub/store/backup_test.go)

<!-- transition {"id":"hub-storage.stage","from":"hub-storage.archive","to":"hub-storage.staged","actor":"operator","event":"verify","outcome":"valid","entry":true,"requires":["valid","wrong-passphrase","oversize","truncated","identity"],"expect":{"manifestVerified":true},"source":["code:internal/cli/hub_restore.go","cli:hub restore"],"paths":["internal/hub/store/backup.go"],"test":"internal/hub/store/backup_test.go::TestRestoreRoundTrip","via":["test"],"logs":[],"noLog":"Archive parsing happens offline before activating the restored Hub."} -->

#### Scenario: Use the wrong passphrase

- **WHEN** decryption fails with the supplied passphrase
- **THEN** the existing destination remains unchanged.

[Source](../../../internal/hub/store/backup.go) · [TestRestoreWithAWrongPassphraseTouchesNothing](../../../internal/hub/store/backup_encrypt_test.go)

<!-- transition {"id":"hub-storage.secret","from":"hub-storage.archive","to":"hub-storage.refused","actor":"operator","event":"verify","outcome":"wrong-passphrase","expect":{"changed":false},"source":["code:internal/hub/store/backup.go"],"test":"internal/hub/store/backup_encrypt_test.go::TestRestoreWithAWrongPassphraseTouchesNothing","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Reject excessive expansion

- **WHEN** the decrypted stream exceeds the restore budget despite small manifest totals
- **THEN** the reader stops and rejects the archive. The default restore limit is 64 GiB and can be reduced.

[Source](../../../internal/hub/store/backup.go) · [TestRestoreRefusesADecryptedStreamOverTheLimitWithSmallManifestTotals](../../../internal/hub/store/backup_restore_hardening_test.go)

<!-- transition {"id":"hub-storage.size","from":"hub-storage.archive","to":"hub-storage.refused","actor":"operator","event":"verify","outcome":"oversize","expect":{"accepted":false,"limitEnforced":true},"source":["code:internal/hub/store/backup.go"],"test":"internal/hub/store/backup_restore_hardening_test.go::TestRestoreRefusesADecryptedStreamOverTheLimitWithSmallManifestTotals","via":["test"],"logs":[],"noLog":"The bounded reader returns an offline validation error."} -->

#### Scenario: Check the compressed end marker

- **WHEN** the tar entries appear complete but gzip verification fails at the end of the stream
- **THEN** restore refuses installation and cleans staging.

[Source](../../../internal/hub/store/backup.go) · [TestRestoreRequiresAVerifiedGzipEnd](../../../internal/hub/store/backup_restore_hardening_test.go)

<!-- transition {"id":"hub-storage.end","from":"hub-storage.archive","to":"hub-storage.refused","actor":"operator","event":"verify","outcome":"truncated","expect":{"installed":false},"source":["code:internal/hub/store/backup.go"],"test":"internal/hub/store/backup_restore_hardening_test.go::TestRestoreRequiresAVerifiedGzipEnd","via":["test"],"logs":[],"noLog":"The offline format check makes no live mutation."} -->

#### Scenario: Reject a mismatched root

- **WHEN** the archive carries identity files that disagree with the recorded identity state
- **THEN** restore rejects the set rather than activating a different signing identity.

[Source](../../../internal/hub/store/backup_identity.go) · [TestRestoreRefusesIdentityFilesThatDoNotFitTheState](../../../internal/hub/store/backup_identity_test.go)

<!-- transition {"id":"hub-storage.identity","from":"hub-storage.archive","to":"hub-storage.refused","actor":"operator","event":"verify","outcome":"identity","expect":{"identityInstalled":false},"source":["code:internal/hub/store/backup_identity.go"],"test":"internal/hub/store/backup_identity_test.go::TestRestoreRefusesIdentityFilesThatDoNotFitTheState","via":["test"],"logs":[],"noLog":"The offline identity consistency check precedes installation."} -->

#### Scenario: Protect an existing Hub

- **WHEN** the destination is nonempty and force was omitted
- **THEN** restore refuses replacement. The operator can choose a fresh directory or explicitly replace the existing installation.

[Source](../../../internal/cli/hub_restore.go) · [TestRestoreRefusesNonEmptyDirWithoutForce](../../../internal/hub/store/backup_test.go)

<!-- transition {"id":"hub-storage.force","from":"hub-storage.staged","to":"hub-storage.refused","actor":"store","event":"install","outcome":"occupied","requires":["occupied","installed","failed","withdrawals-unavailable"],"expect":{"replaced":false},"source":["code:internal/cli/hub_restore.go"],"paths":["internal/hub/store/backup.go"],"test":"internal/hub/store/backup_test.go::TestRestoreRefusesNonEmptyDirWithoutForce","via":["test"],"logs":[],"noLog":"The destination guard returns an offline error."} -->

#### Scenario: Install the verified database

- **WHEN** the operator authorizes replacement and withdrawal records can be preserved
- **THEN** restore installs the verified data and removes stale WAL files so they cannot replay against the restored database.

[Source](../../../internal/cli/hub_restore.go) · [TestRestoreForceReplacesDatabaseAndStaleWAL](../../../internal/hub/store/backup_test.go)

<!-- transition {"id":"hub-storage.replace","from":"hub-storage.staged","to":"hub-storage.installed","actor":"store","event":"install","outcome":"installed","expect":{"staleWal":false},"source":["code:internal/cli/hub_restore.go"],"paths":["internal/hub/store/backup.go"],"test":"internal/hub/store/backup_test.go::TestRestoreForceReplacesDatabaseAndStaleWAL","via":["test"],"logs":[],"noLog":"File replacement is checked while the service is offline."} -->

#### Scenario: Recover the original files

- **WHEN** installation fails after replacement begins
- **THEN** restore returns the original installation when rollback succeeds. If rollback also fails it preserves the old files for manual recovery.

[Source](../../../internal/hub/store/backup.go) · [TestRestoreKeepsTheOldFilesWhenRollbackFails](../../../internal/hub/store/backup_test.go)

<!-- transition {"id":"hub-storage.rollback","from":"hub-storage.staged","to":"hub-storage.refused","actor":"store","event":"install","outcome":"failed","expect":{"oldFilesPreserved":true},"source":["code:internal/hub/store/backup.go"],"test":"internal/hub/store/backup_test.go::TestRestoreKeepsTheOldFilesWhenRollbackFails","via":["test"],"logs":[],"noLog":"The restore caller receives the recovery error while the service is offline."} -->

#### Scenario: Require a reliable withdrawal record

- **WHEN** neither the prior database nor the necessary withdrawal list is readable
- **THEN** replacement is refused before discarding the previous state.

[Source](../../../internal/hub/store/withdrawals.go) · [TestWithdrawalsRestoreRefusedOverAnUnreadableDatabaseAndList](../../../internal/cli/hub_restore_withdrawals_test.go)

<!-- transition {"id":"hub-storage.withdrawal-error","from":"hub-storage.staged","to":"hub-storage.refused","actor":"store","event":"install","outcome":"withdrawals-unavailable","expect":{"replaced":false},"source":["code:internal/hub/store/withdrawals.go"],"paths":["internal/cli/hub_restore.go","internal/hub/store/backup.go"],"test":"internal/cli/hub_restore_withdrawals_test.go::TestWithdrawalsRestoreRefusedOverAnUnreadableDatabaseAndList","via":["test"],"logs":[],"noLog":"No restored service is admitted on a withdrawal preservation failure."} -->

### Requirement: Preserve revocations and identity evidence across recovery

Restore SHALL retain independently recorded withdrawals and apply them to restored data before the next start. It SHALL reset the offline-age reference for restored Workers and report rollback evidence to the operator when a backup predates a known root transition.

#### Scenario: Recover a revoked relationship from an older backup

- **WHEN** a restored database predates a recorded withdrawal
- **THEN** the recovered Hub still enforces the withdrawal and does not restore withdrawn access.

[Source](../../../internal/hub/store/withdrawals.go) · [TestWithdrawalsApplyAtRestore](../../../internal/cli/hub_restore_withdrawals_test.go)

<!-- transition {"id":"hub-storage.replay","from":"hub-storage.installed","to":"hub-storage.sanitized","actor":"store","event":"reconcile","outcome":"withdrawn","expect":{"accessRestored":false},"source":["code:internal/hub/store/withdrawals.go"],"paths":["internal/cli/hub_restore.go","internal/hub/store/backup.go"],"test":"internal/cli/hub_restore_withdrawals_test.go::TestWithdrawalsApplyAtRestore","via":["test"],"logs":[],"noLog":"The probe checks effective access in the restored data."} -->

#### Scenario: Start a fresh offline interval

- **WHEN** Workers in the recovered database were already offline when the backup was taken
- **THEN** the restored data gives them a new offline interval before age-based cleanup can remove them.

[Source](../../../internal/cli/hub_restore.go) · [TestRestoreStartsAFreshOfflineInterval](../../../internal/cli/hub_restore_withdrawals_test.go)

<!-- transition {"id":"hub-storage.offline","from":"hub-storage.sanitized","to":"hub-storage.directory","actor":"store","event":"reopen","outcome":"fresh-interval","expect":{"ageReset":true},"source":["code:internal/cli/hub_restore.go"],"paths":["internal/hub/store/backup.go"],"test":"internal/cli/hub_restore_withdrawals_test.go::TestRestoreStartsAFreshOfflineInterval","via":["test"],"logs":[],"noLog":"No offline removal is requested during restore."} -->

#### Scenario: Surface a previous root

- **WHEN** retained chain evidence shows that the backup restores an older root
- **THEN** the restore command reports a rollback warning to the operator.

[Source](../../../internal/hub/store/backup_identity.go) · [TestRunHubRestorePrintsTheRollbackWarning](../../../internal/cli/hub_restore_identity_test.go)

<!-- transition {"id":"hub-storage.root-rollback","from":"hub-storage.installed","to":"hub-storage.installed","actor":"store","event":"compare-root","outcome":"warned","stay":"The operator can reconcile trust after reading the rollback evidence.","expect":{"warning":true},"source":["code:internal/hub/store/backup_identity.go"],"paths":["internal/cli/hub_restore.go"],"test":"internal/cli/hub_restore_identity_test.go::TestRunHubRestorePrintsTheRollbackWarning","via":["test"],"logs":["root-rollback@stdout"]} -->
