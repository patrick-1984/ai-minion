## MODIFIED Requirements

### Requirement: Derive commands and input from the operation catalog

The CLI SHALL register the eligible catalog operations in minion and mn and derive typed flags with validation. It SHALL preserve a supplied request ID or assign the required ID and accept bounded standard input where supported. Secret inputs that require a file or stdin SHALL stay off argv. Scheduler-only operations SHALL stay out of public command registration.

#### Scenario: Expose the same eligible operation catalog to both entry points

- **WHEN** a user asks minion or mn for an operation from the catalog
- **THEN** the command registration contains its command and derives the same typed arguments

[Source](../../../../../../internal/cli/ops_cmds.go) · [TestEveryCatalogOpHasACommandInMinionAndMn](../../../../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.catalog","from":"worker.ready","to":"cli-catalog-client.cli-ready","actor":"operator","event":"open-cli","outcome":"catalog","expect":{"minionCatalogPresent":true,"mnCatalogPresent":true},"source":["code:internal/cli/ops_cmds.go"],"paths":["internal/cli/mn.go"],"test":"internal/cli/ops_cmds_test.go::TestEveryCatalogOpHasACommandInMinionAndMn","via":["test"],"logs":[],"noLog":"Command discovery reads metadata."} -->

#### Scenario: Keep flag parsing typed and validate before the backend

- **WHEN** a user enters a flag value incompatible with the argument schema
- **THEN** the CLI returns a usage error without a backend call

[Source](../../../../../../internal/cli/ops_cmds.go) · [TestBadFlagValuesAreUsageErrors](../../../../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.flags","from":"cli-catalog-client.cli-ready","to":"cli-catalog-client.cli-ready","actor":"operator","event":"build-cli-request","outcome":"invalid","stay":"Fix the invalid flag before retrying.","requires":["invalid","stdin","id-preserved","secret-refused"],"expect":{"usageError":true,"backendCalls":0},"source":["code:internal/cli/ops_cmds.go"],"paths":["internal/cli/ops_flags.go"],"test":"internal/cli/ops_cmds_test.go::TestBadFlagValuesAreUsageErrors","via":["test"],"logs":[],"noLog":"The bad flag is detected before any operation request can run."} -->

#### Scenario: Read an allowed field from bounded standard input

- **WHEN** a command uses the documented stdin flag form for a text field
- **THEN** the CLI reads its text once, subject to the input bound

[Source](../../../../../../internal/cli/ops_cmds.go) · [TestStdinCanBeUsedOnceAndHasALimit](../../../../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.stdin","from":"cli-catalog-client.cli-ready","to":"cli-catalog-client.cli-request","actor":"operator","event":"build-cli-request","outcome":"stdin","expect":{"oneStdinConsumer":true,"bounded":true},"source":["code:internal/cli/ops_cmds.go"],"paths":["internal/cli/ops_flags.go"],"test":"internal/cli/ops_cmds_test.go::TestStdinCanBeUsedOnceAndHasALimit","via":["test"],"logs":[],"noLog":"Reading command input builds a request without performing an operation."} -->

#### Scenario: Preserve an explicit request ID

- **WHEN** a user passes a valid request ID for a write
- **THEN** the operation receives the same ID

[Source](../../../../../../internal/cli/ops_cmds.go) · [TestRequestIDFlagIsUsed](../../../../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.explicit-id","from":"cli-catalog-client.cli-ready","to":"cli-catalog-client.cli-request","actor":"operator","event":"build-cli-request","outcome":"id-preserved","expect":{"requestIdPreserved":true},"source":["code:internal/cli/ops_cmds.go"],"paths":["internal/cli/ops_flags.go"],"test":"internal/cli/ops_cmds_test.go::TestRequestIDFlagIsUsed","via":["test"],"logs":[],"noLog":"The request builder keeps the operation identity."} -->

#### Scenario: Refuse literal arguments for protected secret flags

- **WHEN** a command uses a literal secret where its field requires a file or stdin
- **THEN** the command refuses without sending the value to the backend

[Source](../../../../../../internal/cli/ops_cmds.go) · [TestSecretFlagsRefuseALiteralValue](../../../../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.secret-literal","from":"cli-catalog-client.cli-ready","to":"cli-catalog-client.cli-ready","actor":"operator","event":"build-cli-request","outcome":"secret-refused","stay":"Provide secret material only through the supported input.","expect":{"literalAccepted":false},"source":["code:internal/cli/ops_cmds.go"],"paths":["internal/cli/ops_flags.go"],"test":"internal/cli/ops_cmds_test.go::TestSecretFlagsRefuseALiteralValue","via":["test"],"logs":[],"noLog":"Validation halts before the backend receives any value."} -->

#### Scenario: Omit the scheduler-only operation from the public command catalog

- **WHEN** an operator enumerates public minion and mn commands
- **THEN** the CLI leaves the private maintenance action out of the eligible command list

[Source](../../../../../../internal/cli/ops_cmds.go) · [TestEveryCatalogOpHasACommandInMinionAndMn](../../../../../../internal/cli/ops_cmds_test.go)

<!-- transition {"id":"cli-catalog-client.private-maintenance-cli","from":"cli-catalog-client.cli-ready","to":"cli-catalog-client.cli-ready","actor":"operator","event":"enumerate-scheduler-command","outcome":"absent","expect":{"publicMaintenanceCommand":false},"source":["code:internal/cli/ops_cmds.go","scheduler:usage_maintenance"],"test":"internal/cli/ops_cmds_test.go::TestEveryCatalogOpHasACommandInMinionAndMn","via":["test"],"logs":[],"paths":["internal/ops/usage_maintenance.go","internal/cli/worker_codex_monitor_linux.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->
