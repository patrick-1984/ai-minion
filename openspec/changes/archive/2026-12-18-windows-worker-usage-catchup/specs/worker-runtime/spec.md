## MODIFIED Requirements

### Requirement: Open and migrate Worker state safely

The Worker SHALL use private state storage, keep a backup before applying pending migrations to an existing database, and refuse an incompatible newer schema. Read-only inspection SHALL leave absent state absent.

#### Scenario: Create private Worker database files

- **WHEN** the Worker opens its state for the first time on Unix
- **THEN** the database and created SQLite side files are private to the state owner and the embedded migrations initialize the schema

[Source](../../../../../../internal/worker/store/db.go) · [TestOpenCreatesPrivateFiles](../../../../../../internal/worker/store/db_test.go)

<!-- transition {"id":"worker-runtime.open-private","from":"worker-runtime.state-locked","to":"worker-runtime.state-open","actor":"worker","event":"open-db","outcome":"created","requires":["created","migrated","too-new","invalid-migration"],"expect":{"private_database":true,"private_side_files":true},"source":["code:internal/worker/store/db.go","setting:state_dir"],"paths":["internal/worker/store/migrate.go"],"test":"internal/worker/store/db_test.go::TestOpenCreatesPrivateFiles","via":["test"],"logs":[],"noLog":"The test inspects database file modes, not log output."} -->

#### Scenario: Back up existing state before upgrading schema

- **WHEN** an existing supported Worker database has a pending migration
- **THEN** the Worker first writes a private backup preserving the old database and then applies the pending migration

[Source](../../../../../../internal/worker/store/migrate.go) · [TestPendingMigrationWritesBackupFirst](../../../../../../internal/worker/store/db_test.go)

<!-- transition {"id":"worker-runtime.migration","from":"worker-runtime.state-locked","to":"worker-runtime.state-open","actor":"worker","event":"open-db","outcome":"migrated","expect":{"backup_created":true,"backup_schema_preserved":true,"new_schema_applied":true},"source":["code:internal/worker/store/migrate.go"],"paths":["internal/worker/store/db.go","internal/sqlmigrate/migrate.go"],"test":"internal/worker/store/db_test.go::TestPendingMigrationWritesBackupFirst","via":["test"],"logs":[],"noLog":"The test opens the backup and upgraded database to inspect the two schemas."} -->

#### Scenario: Refuse state from a newer schema

- **WHEN** an older Worker executable tries to open a state database whose recorded schema is newer than its embedded migrations
- **THEN** the open fails with a newer-schema error and does not alter that schema

[Source](../../../../../../internal/worker/store/db.go) · [TestNewerSchemaIsRefusedWithEmbeddedMigrations](../../../../../../internal/worker/store/db_test.go)

<!-- transition {"id":"worker-runtime.schema-newer","from":"worker-runtime.state-locked","to":"worker-runtime.state-incompatible","actor":"worker","event":"open-db","outcome":"too-new","end":true,"expect":{"database_opened":false,"schema_rewritten":false},"source":["code:internal/worker/store/db.go"],"paths":["internal/worker/store/migrate.go"],"test":"internal/worker/store/db_test.go::TestNewerSchemaIsRefusedWithEmbeddedMigrations","via":["test"],"logs":[],"noLog":"The fixture checks the typed open failure."} -->

#### Scenario: Keep the earlier schema when migration fails

- **WHEN** a pending migration fails partway through its SQL changes
- **THEN** the open reports the migration error and the prior schema and data remain intact

[Source](../../../../../../internal/worker/store/migrate.go) · [TestBrokenMigrationLeavesSchemaUntouched](../../../../../../internal/worker/store/db_test.go)

<!-- transition {"id":"worker-runtime.migration-invalid","from":"worker-runtime.state-locked","to":"worker-runtime.state-incompatible","actor":"worker","event":"open-db","outcome":"invalid-migration","expect":{"database_opened":false,"prior_schema_preserved":true},"source":["code:internal/worker/store/migrate.go"],"paths":["internal/worker/store/db.go"],"test":"internal/worker/store/db_test.go::TestBrokenMigrationLeavesSchemaUntouched","via":["test"],"logs":[],"noLog":"The probe inspects the earlier schema after the failed open."} -->

#### Scenario: Honor cancellation while the state database is busy

- **WHEN** another operation holds the SQLite lock and the opening context expires
- **THEN** the open attempt returns after cancellation and does not wait indefinitely

[Source](../../../../../../internal/worker/store/db.go) · [TestOpenBusyRetryHonorsContext](../../../../../../internal/worker/store/db_test.go)

<!-- transition {"id":"worker-runtime.db-busy","from":"worker-runtime.state-locked","to":"worker-runtime.open-cancelled","actor":"worker","event":"wait-db","outcome":"cancelled","end":true,"expect":{"cancelled":true,"wait_bounded":true},"source":["code:internal/worker/store/db.go"],"test":"internal/worker/store/db_test.go::TestOpenBusyRetryHonorsContext","via":["test"],"logs":[],"noLog":"The test holds a competing database lock and times the open."} -->

#### Scenario: Close the terminal host before releasing its store

- **WHEN** the core module has opened state and prepared a terminal host, then stops
- **THEN** the core closes the host and then releases the store used by earlier operations

[Source](../../../../../../internal/worker/agent/mod_core.go) · [TestCoreModuleStopClosesTheTerminalHost](../../../../../../internal/worker/agent/runtime_test.go)

<!-- transition {"id":"worker-runtime.state-continued","from":"worker-runtime.state-open","to":"worker-runtime.core-closed","actor":"worker","event":"close-core","outcome":"closed","end":true,"expect":{"terminal_host_closed":true},"source":["code:internal/worker/agent/mod_core.go"],"test":"internal/worker/agent/runtime_test.go::TestCoreModuleStopClosesTheTerminalHost","via":["test"],"logs":[],"noLog":"The fixture checks the core shutdown probes without a supervisor."} -->

#### Scenario: Inspect a never-started state without initializing it

- **WHEN** a local operator asks for status of a nonexistent Worker state directory
- **THEN** status reports that state as absent without creating either the directory or a database

[Source](../../../../../../internal/cli/worker_status.go) · [TestWorkerStatusDoesNotInitializeDatabase](../../../../../../internal/cli/worker_status_test.go)

<!-- transition {"id":"worker-runtime.inspect-missing","from":"worker-runtime.inspect","to":"worker-runtime.state-absent","actor":"operator","event":"read-state","outcome":"absent","entry":true,"end":true,"expect":{"database_created":false},"source":["code:internal/cli/worker_status.go","cli:worker status"],"paths":["internal/worker/store/read.go","internal/worker/agent/status.go"],"test":"internal/cli/worker_status_test.go::TestWorkerStatusDoesNotInitializeDatabase","via":["test"],"logs":[],"noLog":"The test checks the filesystem after status."} -->

#### Scenario: Upgrade and roll back a populated store of an earlier release

- **WHEN** the current Worker opens a populated store of v0.35.15 (enrollment, saved sharing, usage policy and an attributed native observation), and the v0.35.15 executable later opens it again
- **THEN** a private backup precedes migration 0021, the data and the stored attribution survive (a row without operator provenance is not attributed without process access until the next attributed observation), the old executable refuses the newer schema with schema_too_new, and the restored backup opens in the old executable with its data

[Source](../../../../../../internal/worker/store/migrate.go) · [TestPopulatedV03515StoreUpgradesAndRollsBack](../../../../../../internal/worker/store/upgrade_v03515_test.go)

<!-- transition {"id":"worker-runtime.migration-populated","from":"worker-runtime.state-locked","to":"worker-runtime.state-open","actor":"worker","event":"open-db","outcome":"migrated","guard":"populated store of an earlier release","expect":{"backup_private":true,"data_preserved":true,"stored_attribution_preserved":true,"old_executable_refused":true,"backup_restores":true},"source":["code:internal/worker/store/migrate.go","migration:worker/0021_usage_maintenance"],"paths":["internal/worker/store/db.go","internal/worker/agent/selfupdate.go"],"test":"internal/worker/store/upgrade_v03515_test.go::TestPopulatedV03515StoreUpgradesAndRollsBack","via":["test"],"logs":[],"noLog":"The test opens the upgraded, refused and restored stores directly."} -->
