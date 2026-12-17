## MODIFIED Requirements

### Requirement: Authenticate and type-check before calling the operation

The Hub SHALL resolve the caller before revealing operation availability. It SHALL use public catalog methods and validated typed arguments, and retain the operation-specific distinction between strict and compatible decoding. Scheduler-only operations SHALL stay outside the public HTTP operation surface.

#### Scenario: Conceal operation existence until authentication

- **WHEN** an unauthenticated caller requests a real operation and a nonexistent operation
- **THEN** both return unauthenticated and neither invokes authorization or an operation handler

[Source](../../../../../../internal/hub/api/dispatch.go) · [TestUnauthenticatedNeverReachesTheHandlerOrTheCatalogLookup](../../../../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.no-credential","from":"hub.ready","to":"hub-operation-dispatch.unauthenticated","actor":"client","event":"request","outcome":"unauthenticated","end":true,"expect":{"code":"unauthenticated","handlerCalls":0,"authorizationCalls":0},"source":["code:internal/hub/api/dispatch.go","http:/api/v1/"],"paths":["internal/hub/api/router.go"],"test":"internal/hub/api/dispatch_test.go::TestUnauthenticatedNeverReachesTheHandlerOrTheCatalogLookup","via":["test"],"logs":[],"noLog":"Both requests end before any operation or mutation audit is reached."} -->

#### Scenario: Dispatch a valid request under its authenticated identity

- **WHEN** an authenticated browser request provides valid arguments to a catalog operation
- **THEN** the selected handler receives its typed arguments, the caller identity and call context

[Source](../../../../../../internal/hub/api/dispatch.go) · [TestCallCarriesTheIdentity](../../../../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.decode","from":"hub.signed-in","to":"hub-operation-dispatch.typed-request","actor":"client","event":"request","outcome":"decoded","requires":["decoded","method-refused","invalid","strict-refused","unsupported"],"expect":{"via":"session","typedArgs":true,"identityRetained":true},"source":["code:internal/hub/api/dispatch.go","http:/api/v1/ops/{name}","hub:api"],"paths":["internal/hub/api/router.go"],"test":"internal/hub/api/dispatch_test.go::TestCallCarriesTheIdentity","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Refuse a write requested with GET

- **WHEN** a client selects GET for a write-only operation
- **THEN** the Hub returns method_not_allowed before invoking its handler

[Source](../../../../../../internal/hub/api/dispatch.go) · [TestGetOnAWriteOpIsRefused](../../../../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.method","from":"hub.signed-in","to":"hub-operation-dispatch.request-refused","actor":"client","event":"request","outcome":"method-refused","end":true,"expect":{"status":405,"code":"method_not_allowed"},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/api/router.go"],"test":"internal/hub/api/dispatch_test.go::TestGetOnAWriteOpIsRefused","via":["test"],"logs":[],"noLog":"No write handler runs for an unsupported HTTP method."} -->

#### Scenario: Return typed argument and size errors

- **WHEN** JSON is malformed, a value has the wrong type or the request body exceeds its maximum
- **THEN** the Hub reports invalid_argument for invalid arguments and message_too_large for an oversize body

[Source](../../../../../../internal/hub/api/dispatch.go) · [TestArgumentValidation](../../../../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.invalid","from":"hub.signed-in","to":"hub-operation-dispatch.request-refused","actor":"client","event":"request","outcome":"invalid","end":true,"expect":{"invalidCode":"invalid_argument","oversizeCode":"message_too_large","handlerCalls":0},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/api/errors.go"],"test":"internal/hub/api/dispatch_test.go::TestArgumentValidation","via":["test"],"logs":[],"noLog":"Validation exits before invoking the operation."} -->

#### Scenario: Refuse an unknown member on a strict operation

- **WHEN** an authenticated caller supplies an unknown field to a strict operation
- **THEN** the Hub reports invalid_argument and identifies the field

[Source](../../../../../../internal/hub/api/dispatch.go) · [TestStrictOperationRefusesAnUnknownMember](../../../../../../internal/hub/api/strict_test.go)

<!-- transition {"id":"hub-operation-dispatch.strict","from":"hub.signed-in","to":"hub-operation-dispatch.request-refused","actor":"client","event":"request","outcome":"strict-refused","end":true,"expect":{"code":"invalid_argument","reportsField":true},"source":["code:internal/hub/api/dispatch.go"],"test":"internal/hub/api/strict_test.go::TestStrictOperationRefusesAnUnknownMember","via":["test"],"logs":[],"noLog":"Strict decoding exits before grant mutation or audit."} -->

#### Scenario: Refuse catalog operations without a registered handler

- **WHEN** a known catalog operation has no handler in the running Hub
- **THEN** the Hub reports unsupported_op before asking the authorization port

[Source](../../../../../../internal/hub/api/dispatch.go) · [TestOpWithoutHandlerIsUnsupported](../../../../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.unsupported","from":"hub.signed-in","to":"hub-operation-dispatch.request-refused","actor":"client","event":"request","outcome":"unsupported","end":true,"expect":{"code":"unsupported_op","authorizationCalls":0},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/api/router.go"],"test":"internal/hub/api/dispatch_test.go::TestOpWithoutHandlerIsUnsupported","via":["test"],"logs":[],"noLog":"Handler lookup ends before action authorization and audit."} -->

#### Scenario: Keep compatible decoding on older operations

- **WHEN** a legacy operation receives an extra member while its known fields validate
- **THEN** the read handler still receives the recognized fields and responds successfully

[Source](../../../../../../internal/hub/api/dispatch.go) · [TestOldOperationStillIgnoresAnUnknownMember](../../../../../../internal/hub/api/strict_test.go)

<!-- transition {"id":"hub-operation-dispatch.compatible-extra","from":"hub-operation-dispatch.typed-request","to":"hub-operation-dispatch.request-answered","actor":"client","event":"legacy-decode","outcome":"answered","end":true,"expect":{"status":200},"source":["code:internal/hub/api/dispatch.go"],"test":"internal/hub/api/strict_test.go::TestOldOperationStillIgnoresAnUnknownMember","via":["test"],"logs":[],"noLog":"The compatibility assertion uses a read operation."} -->

#### Scenario: Keep the typed scheduler action outside public REST

- **WHEN** a Hub session, key or another external operation caller tries to dispatch the scheduler-only maintenance action
- **THEN** the public route cannot invoke it. An owner can change only the separate monitor preference to authorize a later guarded attempt

[Source](../../../../../../internal/hub/api/dispatch.go) · [TestLinuxUsageMaintenanceSchedulerOwnsTheWorkerCall](../../../../../../test/e2e/usage_maintenance_linux_test.go)

<!-- transition {"id":"hub-operation-dispatch.private-maintenance-http","from":"monitor.marked","to":"monitor.marked","actor":"caller","event":"call-private-maintenance","outcome":"not-public","expect":{"publicRestDispatched":false,"externalCallsScheduledNoAttempt":true},"source":["code:internal/hub/api/dispatch.go","scheduler:usage_maintenance","op:usage_monitor_set","http:/api/v1/ops/{name}"],"test":"test/e2e/usage_maintenance_linux_test.go::TestLinuxUsageMaintenanceSchedulerOwnsTheWorkerCall","via":["test","api"],"logs":[],"paths":["internal/hub/server/usage_maintenance.go","internal/ops/usage_maintenance.go","internal/ops/openapi.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep detached Claude quota selection outside public input

- **WHEN** a client reads the public Worker inventory operation schema
- **THEN** the schema omits the private account-lease and Claude-specific members. The HTTP dispatcher rejects those members if presented

[Source](../../../../../../internal/ops/openapi.go) · [TestOpenAPIGolden](../../../../../../internal/ops/openapi_test.go)

<!-- transition {"id":"hub-operation-dispatch.private-claude-selector","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"caller","event":"discover-native-quota-selector","outcome":"private-member-hidden","expect":{"claudeQuotaMemberInPublicSchema":false,"accountLeaseMemberInPublicSchema":false},"source":["code:internal/ops/openapi.go","op:worker_usage","feature:usage.claude_quota.v1","http:/api/v1/ops/{name}"],"test":"internal/ops/openapi_test.go::TestOpenAPIGolden","via":["test","api"],"logs":[],"paths":["internal/ops/hub_usage.go","internal/ops/usage_monitor.go","internal/hub/server/usage_collection.go","internal/ops/strict.go","internal/hub/api/dispatch.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->
