## ADDED Requirements

### Requirement: Preserve a valid conditional balance while refreshing

A refresh request MUST NOT invalidate an otherwise eligible recent return from the same authorized native reader during its wait or an unexpired successor query. It SHALL NOT extend the fifteen-minute age limit, promote a cached value to a measurement or present a new query start as a completed check. A source change, failed query, expired or superseded lease or omitted allowance MUST NOT carry that reply forward.

#### Scenario: Retain the same reader through a pending check

- **WHEN** the owner refreshes a repeated allowance before its deadline and the same Worker subsequently starts its query
- **THEN** both reads can show the last still-valid reply at its original time. The pending request changes neither the measured reading nor the successful check

[Source](../../../../../../internal/hub/store/usage_native_checks.go) · [TestUsageQueuedCheckPreservesRecentEvidence](../../../../../../internal/hub/store/usage_native_checks_test.go)

<!-- transition {"id":"hub-usage.queued-retain","actor":"hub","event":"retain-queued-check","outcome":"pending","requires":["pending","invalid","visible","labelled"],"stay":"Keep original consumption evidence, owner scope and collector deadlines.","expect":{"newMeasurement":false,"checkTimeChanged":false},"source":["code:internal/hub/store/usage_native_checks.go","op:usage_list","op:usage_collector_set","web:GET /usage","web:POST /usage/{action}"],"paths":["internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go","internal/hub/web/page_usage.go"],"test":"internal/hub/store/usage_native_checks_test.go::TestUsageQueuedCheckPreservesRecentEvidence","via":["test"],"logs":[],"noLog":"The existing scoped usage read exposes the current state. No additional event or log is necessary.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Withhold an unconfirmed or ineligible reply

- **WHEN** the query fails, expires, is superseded or changes its authorized source, or the evidence ages out
- **THEN** the old check can no longer qualify that allowance. The ordinary measurement retains its own original date

[Source](../../../../../../internal/hub/store/usage_native_checks.go) · [TestUsageQueuedCheckInvalidation](../../../../../../internal/hub/store/usage_native_checks_test.go)

<!-- transition {"id":"hub-usage.queued-invalidate","actor":"hub","event":"retain-queued-check","outcome":"invalid","requires":["pending","invalid","visible","labelled"],"stay":"Keep original consumption evidence, owner scope and collector deadlines.","expect":{"renewReceipt":false},"source":["code:internal/hub/store/usage_native_checks.go","op:usage_list","op:usage_collector_set","web:GET /usage","web:POST /usage/{action}"],"paths":["internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go","internal/hub/web/page_usage.go"],"test":"internal/hub/store/usage_native_checks_test.go::TestUsageQueuedCheckInvalidation","via":["test"],"logs":[],"noLog":"The existing scoped usage read exposes the current state. No additional event or log is necessary.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Preserve the owner’s comparison on Refresh

- **WHEN** an owner requests a native check while a recent reply is still valid for an older measurement
- **THEN** the authorized overview and account rows retain their conditional estimates. An allowance omitted from the original response stays unconfirmed. Refresh cannot bypass the next eligible time

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageHTTPRefreshRetainsPreviousCheck](../../../../../../internal/hub/server/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.queued-http","actor":"hub","event":"retain-queued-check","outcome":"visible","requires":["pending","invalid","visible","labelled"],"stay":"Keep original consumption evidence, owner scope and collector deadlines.","expect":{"earlierPoll":false,"confirmsOmission":false},"source":["code:internal/hub/web/page_usage.go","op:usage_list","op:usage_collector_set","web:GET /usage","web:POST /usage/{action}"],"paths":["internal/hub/store/usage_native_checks.go","internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/server/usage_native_check_test.go::TestUsageHTTPRefreshRetainsPreviousCheck","via":["test"],"logs":[],"noLog":"The existing scoped usage read exposes the current state. No additional event or log is necessary.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->

#### Scenario: Keep the completed check clock separate

- **WHEN** a successor attempt is underway and an earlier valid native reply is being displayed
- **THEN** the comparison still uses the completed check time. Starting a request cannot make an older balance appear newly confirmed

[Source](../../../../../../internal/hub/web/page_usage.go) · [TestUsageQueryStartDoesNotRedateCheck](../../../../../../internal/hub/web/usage_native_check_test.go)

<!-- transition {"id":"hub-usage.queued-clock","actor":"hub","event":"retain-queued-check","outcome":"labelled","requires":["pending","invalid","visible","labelled"],"stay":"Keep original consumption evidence, owner scope and collector deadlines.","expect":{"datesDistinct":true},"source":["code:internal/hub/web/page_usage.go","op:usage_list","op:usage_collector_set","web:GET /usage","web:POST /usage/{action}"],"paths":["internal/hub/store/usage_native_checks.go","internal/hub/store/usage_read.go","internal/hub/store/usage_collector.go"],"test":"internal/hub/web/usage_native_check_test.go::TestUsageQueryStartDoesNotRedateCheck","via":["test"],"logs":[],"noLog":"The existing scoped usage read exposes the current state. No additional event or log is necessary.","from":"hub-usage.usage-visible","to":"hub-usage.usage-visible"} -->
