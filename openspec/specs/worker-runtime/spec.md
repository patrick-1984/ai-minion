# Go Worker Runtime and Persistent State Specification

## Purpose

The Go Worker owns a local state directory, composes its terminal and operation modules, and supervises their startup and shutdown. It keeps persistent state distinct from live status and background work.

## Requirements

### Requirement: Serialize boot and expose readiness after initialization

The Worker SHALL hold its state lifecycle lock before pre-start work and hold it while its modules run. Readiness SHALL reflect completion of every registered startup step.

#### Scenario: Acquire the lifecycle lock before pre-start work

- **WHEN** a new process starts with an available state directory
- **THEN** the Worker takes its lifecycle lock before invoking pre-start hooks and retains it through module initialization

[Source](../../../internal/worker/agent/runtime.go) · [TestRuntimeHoldsTheStateLockBeforeThePreStartHooks](../../../internal/worker/agent/selfupdate_test.go)

<!-- transition {"id":"worker-runtime.lock","from":"worker-runtime.boot","to":"worker-runtime.state-locked","actor":"worker","event":"boot","outcome":"locked","entry":true,"requires":["locked","already-running"],"expect":{"owns_state_lock_before_hooks":true},"source":["code:internal/worker/agent/runtime.go","cli:worker run","worker:lifecycle","cli:worker","desktop:lifecycle"],"paths":["internal/worker/agent/lifecycle.go","internal/cli/worker_run.go"],"test":"internal/worker/agent/selfupdate_test.go::TestRuntimeHoldsTheStateLockBeforeThePreStartHooks","via":["test"],"logs":[],"noLog":"The test probes lock ownership inside a startup hook."} -->

#### Scenario: Refuse concurrent ownership of the same Worker state

- **WHEN** another process attempts to lock the state while a Worker holds it
- **THEN** the attempt fails. After the owning Worker closes its lock a new process can take it

[Source](../../../internal/worker/agent/lifecycle.go) · [TestLockLifecycleIsExclusiveAndReleasedOnClose](../../../internal/worker/agent/lifecycle_test.go)

<!-- transition {"id":"worker-runtime.duplicate","from":"worker-runtime.boot","to":"worker-runtime.duplicate-refused","actor":"worker","event":"boot","outcome":"already-running","end":true,"expect":{"second_owner_allowed":false,"reacquire_after_close":true},"source":["code:internal/worker/agent/lifecycle.go"],"paths":["internal/worker/agent/lifecycle_flock.go","internal/worker/agent/lifecycle_windows.go"],"test":"internal/worker/agent/lifecycle_test.go::TestLockLifecycleIsExclusiveAndReleasedOnClose","via":["test"],"logs":[],"noLog":"The fixture attempts a second lock before and after releasing the first."} -->

#### Scenario: Run pre-start hooks before the module registry

- **WHEN** the Worker holds its lifecycle lock and each hook completes successfully
- **THEN** all registered pre-start hooks run once in order before the first module starts

[Source](../../../internal/worker/agent/runtime.go) · [TestPreStartHooksRunOnceInOrderBeforeModules](../../../internal/worker/agent/runtime_test.go)

<!-- transition {"id":"worker-runtime.hooks","from":"worker-runtime.state-locked","to":"worker-runtime.initializing","actor":"worker","event":"pre-start","outcome":"passed","requires":["passed","failed"],"expect":{"hooks_run_once":true,"pre_start_before_modules":true},"source":["code:internal/worker/agent/runtime.go"],"paths":["internal/worker/agent/mod_core.go"],"test":"internal/worker/agent/runtime_test.go::TestPreStartHooksRunOnceInOrderBeforeModules","via":["test"],"logs":[],"noLog":"The test compares the recorded start order."} -->

#### Scenario: Abort before starting modules if a hook fails

- **WHEN** a pre-start hook reports an error
- **THEN** the Worker reports the named failed step and does not start any modules

[Source](../../../internal/worker/agent/runtime.go) · [TestFailingPreStartHookAbortsBeforeAnyModule](../../../internal/worker/agent/runtime_test.go)

<!-- transition {"id":"worker-runtime.hook-failed","from":"worker-runtime.state-locked","to":"worker-runtime.boot-failed","actor":"worker","event":"pre-start","outcome":"failed","end":true,"expect":{"modules_started":0,"hook_error_returned":true},"source":["code:internal/worker/agent/runtime.go"],"test":"internal/worker/agent/runtime_test.go::TestFailingPreStartHookAbortsBeforeAnyModule","via":["test"],"logs":[],"noLog":"The test checks the startup error and startup callbacks."} -->

#### Scenario: Declare readiness only after the final startup step

- **WHEN** the registered modules finish initialization
- **THEN** readiness becomes true after the final module and clears when shutdown begins

[Source](../../../internal/worker/agent/runtime.go) · [TestEnvStartedOnlyAfterEveryModule](../../../internal/worker/agent/lifecycle_test.go)

<!-- transition {"id":"worker-runtime.ready","from":"worker-runtime.initializing","to":"worker.ready","actor":"worker","event":"initialize","outcome":"ready","requires":["ready","module-failed"],"expect":{"ready_before_final_module":false,"ready_after_start":true,"ready_after_stop":false},"source":["code:internal/worker/agent/runtime.go","worker:core"],"paths":["internal/worker/agent/mod_core.go"],"test":"internal/worker/agent/lifecycle_test.go::TestEnvStartedOnlyAfterEveryModule","via":["test"],"logs":[],"noLog":"The test reads the startup-ready flag at each stage."} -->

#### Scenario: Unwind modules after startup failure

- **WHEN** a module fails after preceding modules have started
- **THEN** the Worker names the failing module and stops the modules already started in reverse order

[Source](../../../internal/worker/agent/runtime.go) · [TestFailedStartStopsStartedModulesInReverse](../../../internal/worker/agent/runtime_test.go)

<!-- transition {"id":"worker-runtime.module-failed","from":"worker-runtime.initializing","to":"worker-runtime.boot-failed","actor":"worker","event":"initialize","outcome":"module-failed","expect":{"ready":false,"cleanup_order":"reverse"},"source":["code:internal/worker/agent/runtime.go"],"test":"internal/worker/agent/runtime_test.go::TestFailedStartStopsStartedModulesInReverse","via":["test"],"logs":[],"noLog":"The fixture records only those modules that started successfully."} -->

#### Scenario: Resolve one terminal host and shared core services

- **WHEN** the Worker core starts with a resolved terminal socket and local settings
- **THEN** store, terminal host, local policy and executor become available to later modules and the resolved socket is passed once

[Source](../../../internal/worker/agent/mod_core.go) · [TestCoreModuleProvidesServicesAndPassesTheSocketOnce](../../../internal/worker/agent/runtime_test.go)

<!-- transition {"id":"worker-runtime.local-core","from":"worker-runtime.initializing","to":"worker-runtime.initializing","actor":"worker","event":"compose-host","outcome":"provided","stay":"Remaining registered modules consume the published services.","requires":["provided","dependency-missing"],"expect":{"core_ports_provided":true,"socket_resolution_count":1},"source":["code:internal/worker/agent/mod_core.go","setting:tmux_socket","setting:session_host"],"paths":["internal/worker/agent/runtime.go"],"test":"internal/worker/agent/runtime_test.go::TestCoreModuleProvidesServicesAndPassesTheSocketOnce","via":["test"],"logs":[],"noLog":"The test checks the service registry and host setup arguments."} -->

#### Scenario: Report a missing tmux executable clearly

- **WHEN** an ordinary Unix Worker starts without its required terminal executable available
- **THEN** the Worker reports the missing tmux dependency and fails startup

[Source](../../../internal/cli/worker_run.go) · [TestWorkerRunWithoutTmuxFailsWithAClearMessage](../../../internal/cli/worker_run_unix_test.go)

<!-- transition {"id":"worker-runtime.terminal-host-failed","from":"worker-runtime.initializing","to":"worker-runtime.boot-failed","actor":"worker","event":"compose-host","outcome":"dependency-missing","expect":{"ready":false,"missing_dependency":"tmux"},"source":["code:internal/cli/worker_run.go"],"paths":["internal/worker/agent/mod_core.go"],"test":"internal/cli/worker_run_unix_test.go::TestWorkerRunWithoutTmuxFailsWithAClearMessage","via":["test"],"logs":[],"noLog":"The command test checks its exit and error message."} -->

#### Scenario: Release the runtime after reverse-order shutdown

- **WHEN** the running Worker receives a normal stop signal or request
- **THEN** the Worker stops prior modules in reverse order, clears readiness, and releases its state lifecycle lock

[Source](../../../internal/worker/agent/runtime.go) · [TestModulesStartInOrderAndStopInReverse](../../../internal/worker/agent/runtime_test.go)

<!-- transition {"id":"worker-runtime.clean-stop","from":"worker.ready","to":"worker-runtime.stopped","actor":"worker","event":"stop","outcome":"clean","end":true,"requires":["clean","bounded-failure"],"expect":{"started_order":"ascending","stop_order":"descending"},"source":["code:internal/worker/agent/runtime.go"],"paths":["internal/worker/agent/lifecycle.go","internal/worker/agent/mod_core.go"],"test":"internal/worker/agent/runtime_test.go::TestModulesStartInOrderAndStopInReverse","via":["test"],"logs":[],"noLog":"The test compares the exact start and stop order."} -->

#### Scenario: Bound shutdown even when a module fails

- **WHEN** one or more modules report errors or exceed the available stop context
- **THEN** the runtime continues cleanup and returns the failures within its shared shutdown budget

[Source](../../../internal/worker/agent/runtime.go) · [TestStopContinuesAfterFailureAndIsBounded](../../../internal/worker/agent/runtime_test.go)

<!-- transition {"id":"worker-runtime.failed-stop","from":"worker.ready","to":"worker-runtime.stop-reported","actor":"worker","event":"stop","outcome":"bounded-failure","end":true,"expect":{"remaining_cleanup_attempted":true,"elapsed_bounded":true},"source":["code:internal/worker/agent/runtime.go"],"test":"internal/worker/agent/runtime_test.go::TestStopContinuesAfterFailureAndIsBounded","via":["test"],"logs":[],"noLog":"The probe measures total stop time and reported failure."} -->

### Requirement: Open and migrate Worker state safely

The Worker SHALL use private state storage, keep a backup before applying pending migrations to an existing database, and refuse an incompatible newer schema. Read-only inspection SHALL leave absent state absent.

#### Scenario: Create private Worker database files

- **WHEN** the Worker opens its state for the first time on Unix
- **THEN** the database and created SQLite side files are private to the state owner and the embedded migrations initialize the schema

[Source](../../../internal/worker/store/db.go) · [TestOpenCreatesPrivateFiles](../../../internal/worker/store/db_test.go)

<!-- transition {"id":"worker-runtime.open-private","from":"worker-runtime.state-locked","to":"worker-runtime.state-open","actor":"worker","event":"open-db","outcome":"created","requires":["created","migrated","too-new","invalid-migration"],"expect":{"private_database":true,"private_side_files":true},"source":["code:internal/worker/store/db.go","setting:state_dir"],"paths":["internal/worker/store/migrate.go"],"test":"internal/worker/store/db_test.go::TestOpenCreatesPrivateFiles","via":["test"],"logs":[],"noLog":"The test inspects database file modes, not log output."} -->

#### Scenario: Back up existing state before upgrading schema

- **WHEN** an existing supported Worker database has a pending migration
- **THEN** the Worker first writes a private backup preserving the old database and then applies the pending migration

[Source](../../../internal/worker/store/migrate.go) · [TestPendingMigrationWritesBackupFirst](../../../internal/worker/store/db_test.go)

<!-- transition {"id":"worker-runtime.migration","from":"worker-runtime.state-locked","to":"worker-runtime.state-open","actor":"worker","event":"open-db","outcome":"migrated","expect":{"backup_created":true,"backup_schema_preserved":true,"new_schema_applied":true},"source":["code:internal/worker/store/migrate.go"],"paths":["internal/worker/store/db.go","internal/sqlmigrate/migrate.go"],"test":"internal/worker/store/db_test.go::TestPendingMigrationWritesBackupFirst","via":["test"],"logs":[],"noLog":"The test opens the backup and upgraded database to inspect the two schemas."} -->

#### Scenario: Refuse state from a newer schema

- **WHEN** an older Worker executable tries to open a state database whose recorded schema is newer than its embedded migrations
- **THEN** the open fails with a newer-schema error and does not alter that schema

[Source](../../../internal/worker/store/db.go) · [TestNewerSchemaIsRefusedWithEmbeddedMigrations](../../../internal/worker/store/db_test.go)

<!-- transition {"id":"worker-runtime.schema-newer","from":"worker-runtime.state-locked","to":"worker-runtime.state-incompatible","actor":"worker","event":"open-db","outcome":"too-new","end":true,"expect":{"database_opened":false,"schema_rewritten":false},"source":["code:internal/worker/store/db.go"],"paths":["internal/worker/store/migrate.go"],"test":"internal/worker/store/db_test.go::TestNewerSchemaIsRefusedWithEmbeddedMigrations","via":["test"],"logs":[],"noLog":"The fixture checks the typed open failure."} -->

#### Scenario: Keep the earlier schema when migration fails

- **WHEN** a pending migration fails partway through its SQL changes
- **THEN** the open reports the migration error and the prior schema and data remain intact

[Source](../../../internal/worker/store/migrate.go) · [TestBrokenMigrationLeavesSchemaUntouched](../../../internal/worker/store/db_test.go)

<!-- transition {"id":"worker-runtime.migration-invalid","from":"worker-runtime.state-locked","to":"worker-runtime.state-incompatible","actor":"worker","event":"open-db","outcome":"invalid-migration","expect":{"database_opened":false,"prior_schema_preserved":true},"source":["code:internal/worker/store/migrate.go"],"paths":["internal/worker/store/db.go"],"test":"internal/worker/store/db_test.go::TestBrokenMigrationLeavesSchemaUntouched","via":["test"],"logs":[],"noLog":"The probe inspects the earlier schema after the failed open."} -->

#### Scenario: Honor cancellation while the state database is busy

- **WHEN** another operation holds the SQLite lock and the opening context expires
- **THEN** the open attempt returns after cancellation and does not wait indefinitely

[Source](../../../internal/worker/store/db.go) · [TestOpenBusyRetryHonorsContext](../../../internal/worker/store/db_test.go)

<!-- transition {"id":"worker-runtime.db-busy","from":"worker-runtime.state-locked","to":"worker-runtime.open-cancelled","actor":"worker","event":"wait-db","outcome":"cancelled","end":true,"expect":{"cancelled":true,"wait_bounded":true},"source":["code:internal/worker/store/db.go"],"test":"internal/worker/store/db_test.go::TestOpenBusyRetryHonorsContext","via":["test"],"logs":[],"noLog":"The test holds a competing database lock and times the open."} -->

#### Scenario: Close the terminal host before releasing its store

- **WHEN** the core module has opened state and prepared a terminal host, then stops
- **THEN** the core closes the host and then releases the store used by earlier operations

[Source](../../../internal/worker/agent/mod_core.go) · [TestCoreModuleStopClosesTheTerminalHost](../../../internal/worker/agent/runtime_test.go)

<!-- transition {"id":"worker-runtime.state-continued","from":"worker-runtime.state-open","to":"worker-runtime.core-closed","actor":"worker","event":"close-core","outcome":"closed","end":true,"expect":{"terminal_host_closed":true},"source":["code:internal/worker/agent/mod_core.go"],"test":"internal/worker/agent/runtime_test.go::TestCoreModuleStopClosesTheTerminalHost","via":["test"],"logs":[],"noLog":"The fixture checks the core shutdown probes without a supervisor."} -->

#### Scenario: Inspect a never-started state without initializing it

- **WHEN** a local operator asks for status of a nonexistent Worker state directory
- **THEN** status reports that state as absent without creating either the directory or a database

[Source](../../../internal/cli/worker_status.go) · [TestWorkerStatusDoesNotInitializeDatabase](../../../internal/cli/worker_status_test.go)

<!-- transition {"id":"worker-runtime.inspect-missing","from":"worker-runtime.inspect","to":"worker-runtime.state-absent","actor":"operator","event":"read-state","outcome":"absent","entry":true,"end":true,"expect":{"database_created":false},"source":["code:internal/cli/worker_status.go","cli:worker status"],"paths":["internal/worker/store/read.go","internal/worker/agent/status.go"],"test":"internal/cli/worker_status_test.go::TestWorkerStatusDoesNotInitializeDatabase","via":["test"],"logs":[],"noLog":"The test checks the filesystem after status."} -->

#### Scenario: Upgrade and roll back a populated store of an earlier release

- **WHEN** the current Worker opens a populated store of v0.35.15 (enrollment, saved sharing, usage policy and an attributed native observation), and the v0.35.15 executable later opens it again
- **THEN** a private backup precedes migration 0021, the data and the stored attribution survive (a row without operator provenance is not attributed without process access until the next attributed observation), the old executable refuses the newer schema with schema_too_new, and the restored backup opens in the old executable with its data

[Source](../../../internal/worker/store/migrate.go) · [TestPopulatedV03515StoreUpgradesAndRollsBack](../../../internal/worker/store/upgrade_v03515_test.go)

<!-- transition {"id":"worker-runtime.migration-populated","from":"worker-runtime.state-locked","to":"worker-runtime.state-open","actor":"worker","event":"open-db","outcome":"migrated","guard":"populated store of an earlier release","expect":{"backup_private":true,"data_preserved":true,"stored_attribution_preserved":true,"old_executable_refused":true,"backup_restores":true},"source":["code:internal/worker/store/migrate.go","migration:worker/0021_usage_maintenance"],"paths":["internal/worker/store/db.go","internal/worker/agent/selfupdate.go"],"test":"internal/worker/store/upgrade_v03515_test.go::TestPopulatedV03515StoreUpgradesAndRollsBack","via":["test"],"logs":[],"noLog":"The test opens the upgraded, refused and restored stores directly."} -->
