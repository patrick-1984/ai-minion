# Hub Operation Dispatch Specification

## Purpose

The catalog defines typed Hub and Worker operations. The dispatcher authenticates and authorizes before invoking a handler, and applies the response, audit and retry contract at the HTTP boundary.

## Requirements

### Requirement: Authenticate and type-check before calling the operation

The Hub SHALL resolve the caller before revealing operation availability. It SHALL use public catalog methods and validated typed arguments, and retain the operation-specific distinction between strict and compatible decoding. Scheduler-only operations SHALL stay outside the public HTTP operation surface.

#### Scenario: Conceal operation existence until authentication

- **WHEN** an unauthenticated caller requests a real operation and a nonexistent operation
- **THEN** both return unauthenticated and neither invokes authorization or an operation handler

[Source](../../../internal/hub/api/dispatch.go) · [TestUnauthenticatedNeverReachesTheHandlerOrTheCatalogLookup](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.no-credential","from":"hub.ready","to":"hub-operation-dispatch.unauthenticated","actor":"client","event":"request","outcome":"unauthenticated","end":true,"expect":{"code":"unauthenticated","handlerCalls":0,"authorizationCalls":0},"source":["code:internal/hub/api/dispatch.go","http:/api/v1/"],"paths":["internal/hub/api/router.go"],"test":"internal/hub/api/dispatch_test.go::TestUnauthenticatedNeverReachesTheHandlerOrTheCatalogLookup","via":["test"],"logs":[],"noLog":"Both requests end before any operation or mutation audit is reached."} -->

#### Scenario: Dispatch a valid request under its authenticated identity

- **WHEN** an authenticated browser request provides valid arguments to a catalog operation
- **THEN** the selected handler receives its typed arguments, the caller identity and call context

[Source](../../../internal/hub/api/dispatch.go) · [TestCallCarriesTheIdentity](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.decode","from":"hub.signed-in","to":"hub-operation-dispatch.typed-request","actor":"client","event":"request","outcome":"decoded","requires":["decoded","method-refused","invalid","strict-refused","unsupported"],"expect":{"via":"session","typedArgs":true,"identityRetained":true},"source":["code:internal/hub/api/dispatch.go","http:/api/v1/ops/{name}","hub:api"],"paths":["internal/hub/api/router.go"],"test":"internal/hub/api/dispatch_test.go::TestCallCarriesTheIdentity","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Refuse a write requested with GET

- **WHEN** a client selects GET for a write-only operation
- **THEN** the Hub returns method_not_allowed before invoking its handler

[Source](../../../internal/hub/api/dispatch.go) · [TestGetOnAWriteOpIsRefused](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.method","from":"hub.signed-in","to":"hub-operation-dispatch.request-refused","actor":"client","event":"request","outcome":"method-refused","end":true,"expect":{"status":405,"code":"method_not_allowed"},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/api/router.go"],"test":"internal/hub/api/dispatch_test.go::TestGetOnAWriteOpIsRefused","via":["test"],"logs":[],"noLog":"No write handler runs for an unsupported HTTP method."} -->

#### Scenario: Return typed argument and size errors

- **WHEN** JSON is malformed, a value has the wrong type or the request body exceeds its maximum
- **THEN** the Hub reports invalid_argument for invalid arguments and message_too_large for an oversize body

[Source](../../../internal/hub/api/dispatch.go) · [TestArgumentValidation](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.invalid","from":"hub.signed-in","to":"hub-operation-dispatch.request-refused","actor":"client","event":"request","outcome":"invalid","end":true,"expect":{"invalidCode":"invalid_argument","oversizeCode":"message_too_large","handlerCalls":0},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/api/errors.go"],"test":"internal/hub/api/dispatch_test.go::TestArgumentValidation","via":["test"],"logs":[],"noLog":"Validation exits before invoking the operation."} -->

#### Scenario: Refuse an unknown member on a strict operation

- **WHEN** an authenticated caller supplies an unknown field to a strict operation
- **THEN** the Hub reports invalid_argument and identifies the field

[Source](../../../internal/hub/api/dispatch.go) · [TestStrictOperationRefusesAnUnknownMember](../../../internal/hub/api/strict_test.go)

<!-- transition {"id":"hub-operation-dispatch.strict","from":"hub.signed-in","to":"hub-operation-dispatch.request-refused","actor":"client","event":"request","outcome":"strict-refused","end":true,"expect":{"code":"invalid_argument","reportsField":true},"source":["code:internal/hub/api/dispatch.go"],"test":"internal/hub/api/strict_test.go::TestStrictOperationRefusesAnUnknownMember","via":["test"],"logs":[],"noLog":"Strict decoding exits before grant mutation or audit."} -->

#### Scenario: Refuse catalog operations without a registered handler

- **WHEN** a known catalog operation has no handler in the running Hub
- **THEN** the Hub reports unsupported_op before asking the authorization port

[Source](../../../internal/hub/api/dispatch.go) · [TestOpWithoutHandlerIsUnsupported](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.unsupported","from":"hub.signed-in","to":"hub-operation-dispatch.request-refused","actor":"client","event":"request","outcome":"unsupported","end":true,"expect":{"code":"unsupported_op","authorizationCalls":0},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/api/router.go"],"test":"internal/hub/api/dispatch_test.go::TestOpWithoutHandlerIsUnsupported","via":["test"],"logs":[],"noLog":"Handler lookup ends before action authorization and audit."} -->

#### Scenario: Keep compatible decoding on older operations

- **WHEN** a legacy operation receives an extra member while its known fields validate
- **THEN** the read handler still receives the recognized fields and responds successfully

[Source](../../../internal/hub/api/dispatch.go) · [TestOldOperationStillIgnoresAnUnknownMember](../../../internal/hub/api/strict_test.go)

<!-- transition {"id":"hub-operation-dispatch.compatible-extra","from":"hub-operation-dispatch.typed-request","to":"hub-operation-dispatch.request-answered","actor":"client","event":"legacy-decode","outcome":"answered","end":true,"expect":{"status":200},"source":["code:internal/hub/api/dispatch.go"],"test":"internal/hub/api/strict_test.go::TestOldOperationStillIgnoresAnUnknownMember","via":["test"],"logs":[],"noLog":"The compatibility assertion uses a read operation."} -->

#### Scenario: Keep the typed scheduler action outside public REST

- **WHEN** a Hub session, key or another external operation caller tries to dispatch the scheduler-only maintenance action
- **THEN** the public route cannot invoke it. An owner can change only the separate monitor preference to authorize a later guarded attempt

[Source](../../../internal/hub/api/dispatch.go) · [TestLinuxUsageMaintenanceSchedulerOwnsTheWorkerCall](../../../test/e2e/usage_maintenance_linux_test.go)

<!-- transition {"id":"hub-operation-dispatch.private-maintenance-http","from":"monitor.marked","to":"monitor.marked","actor":"caller","event":"call-private-maintenance","outcome":"not-public","expect":{"publicRestDispatched":false,"externalCallsScheduledNoAttempt":true},"source":["code:internal/hub/api/dispatch.go","scheduler:usage_maintenance","op:usage_monitor_set","http:/api/v1/ops/{name}"],"test":"test/e2e/usage_maintenance_linux_test.go::TestLinuxUsageMaintenanceSchedulerOwnsTheWorkerCall","via":["test","api"],"logs":[],"paths":["internal/hub/server/usage_maintenance.go","internal/ops/usage_maintenance.go","internal/ops/openapi.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

#### Scenario: Keep detached Claude quota selection outside public input

- **WHEN** a client reads the public Worker inventory operation schema
- **THEN** the schema omits the private account-lease and Claude-specific members. The HTTP dispatcher rejects those members if presented

[Source](../../../internal/ops/openapi.go) · [TestOpenAPIGolden](../../../internal/ops/openapi_test.go)

<!-- transition {"id":"hub-operation-dispatch.private-claude-selector","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible","actor":"caller","event":"discover-native-quota-selector","outcome":"private-member-hidden","expect":{"claudeQuotaMemberInPublicSchema":false,"accountLeaseMemberInPublicSchema":false},"source":["code:internal/ops/openapi.go","op:worker_usage","feature:usage.claude_quota.v1","http:/api/v1/ops/{name}"],"test":"internal/ops/openapi_test.go::TestOpenAPIGolden","via":["test","api"],"logs":[],"paths":["internal/ops/hub_usage.go","internal/ops/usage_monitor.go","internal/hub/server/usage_collection.go","internal/ops/strict.go","internal/hub/api/dispatch.go"],"noLog":"The named test observes the request, result or durable state independently.","stay":"The current authorized flow remains available for a later observation or explicit change."} -->

### Requirement: Authorize the concrete resource and apply the operation response contract

The dispatcher SHALL derive the authorization resource from the typed target or the handler resource rule and enforce current held actions. A refusal SHALL leave the operation unrun. Internal failure details SHALL stay out of public responses. A write audit SHALL represent the actual result where the operation owns no more specific audit.

#### Scenario: Use the specific Worker and session in authorization

- **WHEN** a session snapshot has a concrete Worker and session identifier
- **THEN** authorization receives the exact session resource and its read action from the catalog

[Source](../../../internal/hub/api/dispatch.go) · [TestResourceFromTheTargetDecidesTheCall](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.resource","from":"hub-operation-dispatch.typed-request","to":"hub-operation-dispatch.authorized","actor":"hub","event":"authorize","outcome":"allowed","requires":["allowed","forbidden","internal"],"expect":{"resourceType":"session","requiresRead":true},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/authz/decide.go"],"test":"internal/hub/api/dispatch_test.go::TestResourceFromTheTargetDecidesTheCall","via":["test"],"logs":[],"noLog":"The chosen probe passes a snapshot read through the authorization port."} -->

#### Scenario: Audit a write refused by resource authorization

- **WHEN** the caller lacks the required action or the resource is masked from the caller
- **THEN** the caller sees forbidden or not_found as decided, the handler stays uncalled and one denial row retains the actor

[Source](../../../internal/hub/api/dispatch.go) · [TestDecideDenialStopsTheHandler](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.denied","from":"hub-operation-dispatch.typed-request","to":"hub-operation-dispatch.request-refused","actor":"hub","event":"authorize","outcome":"forbidden","end":true,"expect":{"denialCodePreserved":true,"handlerCalls":0,"auditRows":1},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/authz/decide.go"],"test":"internal/hub/api/dispatch_test.go::TestDecideDenialStopsTheHandler","via":["test"],"logs":["ping_set@audit"]} -->

#### Scenario: Hide an authorization lookup failure

- **WHEN** the authorization implementation cannot resolve required state
- **THEN** the Hub returns internal and records the authorization failure in the server log

[Source](../../../internal/hub/api/dispatch.go) · [TestAuthzFailureOfALookupIsInternalAndLogged](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.authz-internal","from":"hub-operation-dispatch.typed-request","to":"hub-operation-dispatch.request-refused","actor":"hub","event":"authorize","outcome":"internal","end":true,"expect":{"code":"internal","serverDiagnostic":"authorisation failed"},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/authz/decide.go"],"test":"internal/hub/api/dispatch_test.go::TestAuthzFailureOfALookupIsInternalAndLogged","via":["test"],"logs":["authorisation-failed@hub-log"]} -->

#### Scenario: Return a successful read without a write audit

- **WHEN** the authorized read handler completes successfully
- **THEN** the caller receives the result and the audit contains no mutation for the read

[Source](../../../internal/hub/api/dispatch.go) · [TestReadOpsAreNotAudited](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.read","from":"hub-operation-dispatch.authorized","to":"hub-operation-dispatch.request-answered","actor":"hub","event":"complete","outcome":"read-answer","end":true,"expect":{"auditRows":0},"source":["code:internal/hub/api/dispatch.go"],"test":"internal/hub/api/dispatch_test.go::TestReadOpsAreNotAudited","via":["test"],"logs":[],"noLog":"Read dispatch skips the write audit path."} -->

#### Scenario: Keep a failed write from claiming success

- **WHEN** a write handler panics during dispatch
- **THEN** the dispatcher returns internal and records one unknown write outcome while keeping panic detail out of the public reply

[Source](../../../internal/hub/api/dispatch.go) · [TestWriteHandlerPanicIsAuditedOnce](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.write-panic","from":"hub-operation-dispatch.authorized","to":"hub-operation-dispatch.request-answered","actor":"hub","event":"complete","outcome":"write-unknown","end":true,"requires":["read-answer","write-unknown"],"expect":{"code":"internal","auditOutcome":"unknown","auditRows":1},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/api/errors.go"],"test":"internal/hub/api/dispatch_test.go::TestWriteHandlerPanicIsAuditedOnce","via":["test"],"logs":["ping_set@audit"]} -->

### Requirement: Bind strict mutation retries to the request identity

A strict mutation with request_id SHALL bind a response to its operation, authorized caller and typed arguments. Concurrency SHALL preserve a single mutation and its receipt. A data-bearing replay SHALL obey current authorization.

#### Scenario: Converge concurrent identical grant requests

- **WHEN** multiple authorized identical grant_set submissions arrive for the same request ID
- **THEN** the Hub commits one grant and one create audit and returns the same result to the repeats

[Source](../../../internal/hub/api/dispatch.go) · [TestConcurrentRepeatsOfOneRequestRunOnce](../../../internal/hub/api/strict_test.go)

<!-- transition {"id":"hub-operation-dispatch.commit-once","from":"hub-operation-dispatch.authorized","to":"hub-operation-dispatch.receipt-stored","actor":"client","event":"strict-write","outcome":"committed","expect":{"grantRows":1,"createAuditRows":1,"equalReplies":true},"source":["code:internal/hub/api/dispatch.go","op:grant_set","migration:hub/0035_op_requests"],"paths":["internal/hub/store/op_requests.go"],"test":"internal/hub/api/strict_test.go::TestConcurrentRepeatsOfOneRequestRunOnce","via":["test"],"logs":["grant.create@audit"]} -->

#### Scenario: Return the original result for the same request

- **WHEN** the still-authorized caller repeats the request ID, operation and grant arguments
- **THEN** the Hub returns the original reply and keeps the original single grant row

[Source](../../../internal/hub/api/dispatch.go) · [TestRepeatedGrantSetRunsOnceAndAnswersTheSameBody](../../../internal/hub/api/strict_test.go)

<!-- transition {"id":"hub-operation-dispatch.same-replay","from":"hub-operation-dispatch.receipt-stored","to":"hub-operation-dispatch.receipt-stored","actor":"client","event":"replay","outcome":"returned","stay":"A repeat reads the receipt and leaves it available for subsequent repeats.","requires":["returned","conflict","withheld"],"expect":{"status":200,"grantRows":1,"createAuditRows":1,"equalReplies":true},"source":["code:internal/hub/api/dispatch.go","op:grant_set"],"paths":["internal/hub/store/op_requests.go"],"test":"internal/hub/api/strict_test.go::TestRepeatedGrantSetRunsOnceAndAnswersTheSameBody","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Conflict on reuse with different caller, operation or arguments

- **WHEN** the caller reuses an existing request ID with changed arguments, operation or actor
- **THEN** the request_id field is reported as conflicting and the first grant revision and access level remain unchanged

[Source](../../../internal/hub/api/dispatch.go) · [TestRequestIDOfAnotherRequestConflicts](../../../internal/hub/api/strict_test.go)

<!-- transition {"id":"hub-operation-dispatch.mismatched-replay","from":"hub-operation-dispatch.receipt-stored","to":"hub-operation-dispatch.receipt-stored","actor":"client","event":"replay","outcome":"conflict","stay":"The original receipt stays bound to its successful request.","expect":{"status":409,"field":"request_id","changedGrant":false},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/store/op_requests.go"],"test":"internal/hub/api/strict_test.go::TestRequestIDOfAnotherRequestConflicts","via":["test"],"logs":[],"noLog":"The typed replay conflict is returned before any second grant mutation."} -->

#### Scenario: Withhold a stored grant result after demotion

- **WHEN** the administrator who created a cross-owner grant repeats that grant write after losing authority
- **THEN** the response withholds the prior grant details under current authorization

[Source](../../../internal/hub/api/dispatch.go) · [TestRepeatAfterDemotionDoesNotReturnGrantDetails](../../../internal/hub/api/strict_test.go)

<!-- transition {"id":"hub-operation-dispatch.replay-demoted","from":"hub-operation-dispatch.receipt-stored","to":"hub-operation-dispatch.request-refused","actor":"client","event":"replay","outcome":"withheld","end":true,"expect":{"grantDetailsReturned":false},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/store/op_requests.go"],"test":"internal/hub/api/strict_test.go::TestRepeatAfterDemotionDoesNotReturnGrantDetails","via":["test"],"logs":[],"noLog":"The receipt is withheld before any grant mutation."} -->

### Requirement: Stream operations with framed results and repeated authorization

An authorized streaming operation SHALL return NDJSON when it emits its first result. Early errors SHALL use the normal HTTP error response. A later error SHALL use the stream error frame. The Hub SHALL recheck authorization in the background and cancel the stream when it no longer holds.

#### Scenario: Deliver ordered NDJSON records

- **WHEN** an authorized streaming operation emits three results
- **THEN** HTTP 200 uses application/x-ndjson and each result occupies its own ordered record

[Source](../../../internal/hub/api/dispatch.go) · [TestStreamOpIsNDJSON](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.stream-open","from":"hub-operation-dispatch.authorized","to":"hub-operation-dispatch.stream-open","actor":"client","event":"stream","outcome":"opened","requires":["opened","early-refusal"],"expect":{"status":200,"mediaType":"application/x-ndjson","records":3},"source":["code:internal/hub/api/dispatch.go","frame:op.progress"],"test":"internal/hub/api/dispatch_test.go::TestStreamOpIsNDJSON","via":["test"],"logs":[],"noLog":"The stream fixture reads values without mutating resources."} -->

#### Scenario: Use the normal error envelope before output starts

- **WHEN** the streaming handler fails before producing a record
- **THEN** the normal HTTP error carries not_found

[Source](../../../internal/hub/api/dispatch.go) · [TestStreamErrorBeforeAndAfterTheFirstElement](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.stream-error-early","from":"hub-operation-dispatch.authorized","to":"hub-operation-dispatch.request-refused","actor":"client","event":"stream","outcome":"early-refusal","end":true,"expect":{"code":"not_found"},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/api/errors.go"],"test":"internal/hub/api/dispatch_test.go::TestStreamErrorBeforeAndAfterTheFirstElement","via":["test"],"logs":[],"noLog":"The read stream failed before emitting or committing an application mutation."} -->

#### Scenario: Emit a framed error once output has started

- **WHEN** an open stream emits one record and then fails
- **THEN** the client receives its first record plus a conflict error record on the established HTTP response

[Source](../../../internal/hub/api/dispatch.go) · [TestStreamErrorBeforeAndAfterTheFirstElement](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.stream-error-late","from":"hub-operation-dispatch.stream-open","to":"hub-operation-dispatch.stream-closed","actor":"hub","event":"stream-progress","outcome":"late-error","end":true,"requires":["late-error","forbidden","background"],"expect":{"status":200,"records":2,"lastCode":"conflict"},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/api/errors.go"],"test":"internal/hub/api/dispatch_test.go::TestStreamErrorBeforeAndAfterTheFirstElement","via":["test"],"logs":[],"noLog":"The tested stream changes no application state."} -->

#### Scenario: Cancel a stream when its read authority disappears

- **WHEN** the authorization result for an open stream changes to forbidden
- **THEN** the running handler is cancelled and the next stream record conveys forbidden

[Source](../../../internal/hub/api/dispatch.go) · [TestStreamReauthorisesAndStopsWhenPermissionIsGone](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.stream-authority-loss","from":"hub-operation-dispatch.stream-open","to":"hub-operation-dispatch.stream-closed","actor":"hub","event":"stream-progress","outcome":"forbidden","end":true,"expect":{"handlerCancelled":true,"lastCode":"forbidden"},"source":["code:internal/hub/api/dispatch.go"],"paths":["internal/hub/authz/decide.go"],"test":"internal/hub/api/dispatch_test.go::TestStreamReauthorisesAndStopsWhenPermissionIsGone","via":["test"],"logs":[],"noLog":"This probe covers a read stream authorization recheck."} -->

#### Scenario: Treat continuing stream checks as background activity

- **WHEN** the initial request has begun to stream and its periodic authentication check runs
- **THEN** the check is classified as background while the initial request kept its foreground classification

[Source](../../../internal/hub/api/dispatch.go) · [TestStreamRecheckIsABackgroundRequest](../../../internal/hub/api/dispatch_test.go)

<!-- transition {"id":"hub-operation-dispatch.stream-background","from":"hub-operation-dispatch.stream-open","to":"hub-operation-dispatch.stream-open","actor":"hub","event":"stream-progress","outcome":"background","stay":"Continue while the background check permits the stream.","expect":{"initialBackground":false,"rechecksBackground":true},"source":["code:internal/hub/api/dispatch.go"],"test":"internal/hub/api/dispatch_test.go::TestStreamRecheckIsABackgroundRequest","via":["test"],"logs":[],"noLog":"Periodic authentication does not run a mutating operation."} -->
