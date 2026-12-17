# Hub Session Views and Compatibility Specification

## Purpose

The Hub exposes scoped listings, OpenAPI and read-only views of sharing, Worker state and effective access. Former access pages redirect to the current grant and Worker views.

## Requirements

### Requirement: Expose authenticated catalog and Worker views

The Hub SHALL serve the generated operation description to authenticated clients and apply the same dispatch checks on supported aliases. Browser views SHALL scope Worker details and associated sessions to the current principal.

#### Scenario: Serve the checked operation catalog

- **WHEN** an authenticated caller requests the operation catalog document
- **THEN** the Hub returns the generated OpenAPI document

[Source](../../../internal/hub/api/h_catalog.go) · [TestCatalogServesTheGeneratedDocument](../../../internal/hub/api/h_catalog_test.go)

<!-- transition {"id":"hub-session-views.catalog","from":"hub.signed-in","to":"hub-session-views.catalog-result","actor":"api-client","event":"read-catalog","outcome":"available","end":true,"requires":["available","wrong-method"],"expect":{"generatedDocumentReturned":true},"source":["code:internal/hub/api/h_catalog.go","http:/api/v1/ops","hub:catalog"],"paths":["internal/hub/api/router.go"],"test":"internal/hub/api/h_catalog_test.go::TestCatalogServesTheGeneratedDocument","via":["test"],"logs":[],"noLog":"Reading the generated catalog changes no operation state."} -->

#### Scenario: Require GET on the catalog document route

- **WHEN** the caller uses a method outside the catalog document route’s contract
- **THEN** the route refuses the method and specific other operation routes remain available

[Source](../../../internal/hub/api/h_catalog.go) · [TestCatalogIsGetOnlyAndKeepsTheOtherRoutes](../../../internal/hub/api/h_catalog_test.go)

<!-- transition {"id":"hub-session-views.catalog-method","from":"hub.signed-in","to":"hub-session-views.catalog-refused","actor":"api-client","event":"read-catalog","outcome":"wrong-method","end":true,"expect":{"catalogMethodRefused":true,"operationRoutePreserved":true},"source":["code:internal/hub/api/h_catalog.go"],"paths":["internal/hub/api/router.go"],"test":"internal/hub/api/h_catalog_test.go::TestCatalogIsGetOnlyAndKeepsTheOtherRoutes","via":["test"],"logs":[],"noLog":"The request is refused without invoking a mutation."} -->

#### Scenario: Apply current scope to the Worker directory

- **WHEN** a browser user or key lists Workers under the scope they requested
- **THEN** the result includes only visible Workers with current online state or an empty list

[Source](../../../internal/hub/workers/route.go) · [TestListWorkersFiltersByScopeAndGivesAnEmptyList](../../../internal/hub/workers/route_test.go)

<!-- transition {"id":"hub-session-views.worker-list","from":"hub.signed-in","to":"hub-session-views.worker-view","actor":"api-client","event":"list-worker-directory","outcome":"listed","expect":{"scopedList":true},"source":["code:internal/hub/workers/route.go","op:workers_list","cli:workers_list"],"paths":["internal/hub/server/mod_route.go"],"test":"internal/hub/workers/route_test.go::TestListWorkersFiltersByScopeAndGivesAnEmptyList","via":["test"],"logs":[],"noLog":"The authorized directory route is read-only."} -->

#### Scenario: Keep Worker details and sessions under the authorized snapshot

- **WHEN** the caller opens a Worker’s browser page
- **THEN** a visible Worker exposes its own matching sessions and an out-of-scope Worker gives no details

[Source](../../../internal/hub/web/page_worker.go) · [TestWorkerDetailShowsTheWorkerAndOnlyItsSessionsFromTheAuthorisedSnapshot](../../../internal/hub/web/page_worker_test.go)

<!-- transition {"id":"hub-session-views.worker-detail","from":"hub-session-views.worker-view","to":"hub-session-views.worker-view","actor":"browser-user","event":"read-worker-view","outcome":"authorized","stay":"Use current authorized facts for the selected Worker.","requires":["authorized","unreadable"],"expect":{"onlyAuthorizedSessions":true},"source":["code:internal/hub/web/page_worker.go","web:GET /workers/{worker}"],"test":"internal/hub/web/page_worker_test.go::TestWorkerDetailShowsTheWorkerAndOnlyItsSessionsFromTheAuthorisedSnapshot","via":["test"],"logs":[],"noLog":"Opening the Worker view reads only its permitted facts."} -->

#### Scenario: Mask a Worker that is outside the browser’s scope

- **WHEN** the browser asks directly for a Worker outside the current authorized directory
- **THEN** the Hub gives not found without showing information about that Worker

[Source](../../../internal/hub/web/page_worker.go) · [TestWorkerDetailIsNotFoundForAnythingOutsideTheScopeAndNeverLeaks](../../../internal/hub/web/page_worker_test.go)

<!-- transition {"id":"hub-session-views.worker-detail-refused","from":"hub-session-views.worker-view","to":"hub-session-views.worker-view","actor":"browser-user","event":"read-worker-view","outcome":"unreadable","stay":"Choose a Worker from the authorized list.","expect":{"status":404,"workerDetailsShown":false},"source":["code:internal/hub/web/page_worker.go"],"test":"internal/hub/web/page_worker_test.go::TestWorkerDetailIsNotFoundForAnythingOutsideTheScopeAndNeverLeaks","via":["test"],"logs":[],"noLog":"No Worker operation runs on a masked resource."} -->

#### Scenario: Render the scoped Worker fragment and its removal

- **WHEN** the browser subscribes for the selected Worker’s detail fragment
- **THEN** live updates are scoped to that Worker and the fragment signals when the Worker is gone

[Source](../../../internal/hub/web/page_worker.go) · [TestWorkerStreamSendsTheFragmentOfThisWorkerAndSaysWhenItIsGone](../../../internal/hub/web/page_worker_test.go)

<!-- transition {"id":"hub-session-views.worker-live","from":"hub-session-views.worker-view","to":"hub-session-views.worker-view","actor":"browser-user","event":"subscribe-worker-view","outcome":"fragment","stay":"Return to the Worker list if this resource has ended.","expect":{"oneWorkerScope":true,"goneStateVisible":true},"source":["code:internal/hub/web/page_worker.go","web:GET /live/workers/{worker}"],"paths":["internal/hub/web/sse.go"],"test":"internal/hub/web/page_worker_test.go::TestWorkerStreamSendsTheFragmentOfThisWorkerAndSaysWhenItIsGone","via":["test"],"logs":[],"noLog":"The feed is a scoped read of the Worker view."} -->

### Requirement: Show current sharing and live access without reintroducing former control rules

The Hub SHALL route share reads on the selected Worker and expose only allowed state and names. The current Access views SHALL report scoped grant reach and own revision-aware mutations. Old access page addresses SHALL resolve to the current grant or Worker section.

#### Scenario: Read the selected Worker’s sharing rule and names

- **WHEN** an authorized operator opens sharing for a selected Worker
- **THEN** the Hub uses that Worker’s share response and displays the names allowed for configuring the rule

[Source](../../../internal/hub/api/h_share.go) · [TestShareOpsAreDecidedOnTheWorkerRoutedAndFollowTheAnswer](../../../internal/hub/api/h_share_test.go)

<!-- transition {"id":"hub-session-views.share-read","from":"hub-session-views.worker-view","to":"hub-session-views.worker-view","actor":"browser-user","event":"inspect-sharing","outcome":"shown","stay":"Review the selected Worker’s sharing settings before applying any change.","expect":{"targetWorkerUsed":true,"workerReplyUsed":true},"source":["code:internal/hub/api/h_share.go","op:share_get","cli:share_get","hub:share","migration:hub/0017_worker_share","web:GET /w/{worker}/share"],"paths":["internal/hub/web/page_share.go"],"test":"internal/hub/api/h_share_test.go::TestShareOpsAreDecidedOnTheWorkerRoutedAndFollowTheAnswer","via":["test"],"logs":[],"noLog":"Reading the sharing configuration does not change it."} -->

#### Scenario: Resolve hidden-session choice within Hub policy

- **WHEN** an authorized owner or administrator sets the selected Worker’s hidden-session override
- **THEN** the Hub stores the selected Worker’s effective override using the current owner and applies it to new sessions where supported

[Source](../../../internal/hub/api/h_worker_hidden_sessions.go) · [TestWorkerHiddenSessionsOnTheRealHub](../../../internal/hub/server/mod_worker_hidden_sessions_test.go)

<!-- transition {"id":"hub-session-views.hidden-sessions","from":"hub-session-views.worker-view","to":"hub-session-views.worker-view","actor":"browser-user","event":"change-hidden-sessions","outcome":"applied","stay":"Later new-session calls apply current Hub and Worker policy.","expect":{"perWorkerPolicyApplied":true},"source":["code:internal/hub/api/h_worker_hidden_sessions.go","op:worker_hidden_sessions_set","cli:worker_hidden_sessions_set","setting:hidden_sessions","web:GET /w/{worker}/hidden-sessions","web:POST /w/{worker}/hidden-sessions"],"paths":["internal/hub/server/mod_route.go"],"test":"internal/hub/server/mod_worker_hidden_sessions_test.go::TestWorkerHiddenSessionsOnTheRealHub","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Report separate effective access for each grant

- **WHEN** an authorized viewer requests the access matrix
- **THEN** it reports each selected grant’s own effective reach and reason under current facts

[Source](../../../internal/hub/api/h_access.go) · [TestAccessMatrixGrantEffects](../../../internal/hub/api/h_access_unify_test.go)

<!-- transition {"id":"hub-session-views.access-matrix","from":"hub.signed-in","to":"hub-session-views.access-view","actor":"api-client","event":"access-matrix","outcome":"reported","expect":{"perGrantEffectsReported":true},"source":["code:internal/hub/api/h_access.go","op:access_matrix","cli:access_matrix"],"test":"internal/hub/api/h_access_unify_test.go::TestAccessMatrixGrantEffects","via":["test"],"logs":[],"noLog":"The matrix only reads effective access."} -->

#### Scenario: Mask grant history involving an unreadable endpoint

- **WHEN** a user asks for change history on a visible grant touching another user’s hidden session
- **THEN** the result retains authorized history and masks hidden session names

[Source](../../../internal/hub/api/h_grant_history.go) · [TestGrantHistoryMasksSessionsOutsideTheCallersVisibility](../../../internal/hub/api/h_grant_history_test.go)

<!-- transition {"id":"hub-session-views.grant-history","from":"hub-session-views.access-view","to":"hub-session-views.access-view","actor":"api-client","event":"grant-history","outcome":"masked","stay":"Use the permitted change information without learning hidden session names.","expect":{"hiddenEndpointMasked":true},"source":["code:internal/hub/api/h_grant_history.go","op:grant_history","cli:grant_history","hub:grant_history"],"test":"internal/hub/api/h_grant_history_test.go::TestGrantHistoryMasksSessionsOutsideTheCallersVisibility","via":["test"],"logs":[],"noLog":"History uses a read-only query on audit records."} -->

#### Scenario: Redirect the former access pages to current sections

- **WHEN** a signed-in browser opens the historical Minion control or administrator session control address
- **THEN** the Hub redirects to the current Workers or Grants section

[Source](../../../internal/hub/web/page_access_old.go) · [TestAccessPageOldAddressesRedirect](../../../internal/hub/web/page_access_one_test.go)

<!-- transition {"id":"hub-session-views.old-access","from":"hub.signed-in","to":"hub-session-views.access-view","actor":"browser-user","event":"open-old-access","outcome":"redirected","expect":{"redirectedToCurrentAccess":true},"source":["code:internal/hub/web/page_access_old.go","web:GET /access/control","web:GET /admin/session-control"],"paths":["internal/hub/web/page_access.go"],"test":"internal/hub/web/page_access_one_test.go::TestAccessPageOldAddressesRedirect","via":["test"],"logs":[],"noLog":"The compatibility redirect creates no grant."} -->

#### Scenario: Export the scoped access relations in CSV

- **WHEN** an authorized user requests CSV from the current Access view
- **THEN** the Hub returns a CSV attachment containing the view’s authorized relations

[Source](../../../internal/hub/web/page_access.go) · [TestAccessCSV](../../../internal/hub/web/page_access_test.go)

<!-- transition {"id":"hub-session-views.csv","from":"hub-session-views.access-view","to":"hub-session-views.access-view","actor":"browser-user","event":"download-access","outcome":"csv","stay":"The viewer can continue inspecting their authorized access.","expect":{"csvAttachment":true,"scopedRows":true},"source":["code:internal/hub/web/page_access.go","web:GET /access.csv"],"test":"internal/hub/web/page_access_test.go::TestAccessCSV","via":["test"],"logs":[],"noLog":"The export reads the access snapshot without changing it."} -->

#### Scenario: Keep the People and API keys switch distinct from session grants

- **WHEN** an administrator changes the People and API keys setting on a Worker
- **THEN** the form submits that Worker’s user-managed choice independently from the grant editor

[Source](../../../internal/hub/web/page_access.go) · [TestAccessPagePeopleSwitch](../../../internal/hub/web/page_access_one_test.go)

<!-- transition {"id":"hub-session-views.people-switch","from":"hub-session-views.access-view","to":"hub-session-views.access-view","actor":"browser-user","event":"toggle-people","outcome":"applied","stay":"Session grants continue under their own separate rules.","expect":{"workerSwitchSubmitted":true,"sessionGrantCreated":false},"source":["code:internal/hub/web/page_access.go","op:control_set_worker","cli:control_set_worker","hub:minion_control","web:POST /access/workers/people"],"paths":["internal/hub/api/h_minion_control.go"],"test":"internal/hub/web/page_access_one_test.go::TestAccessPagePeopleSwitch","via":["test"],"logs":[],"noLog":"The form fixture verifies the typed switch value. The underlying mutation owns the audit."} -->

#### Scenario: Bind inspector context to the effective signed-in request

- **WHEN** the browser requests its inspector principal context
- **THEN** the Hub returns only that request’s context, including its effective delegation binding where applicable

[Source](../../../internal/hub/web/page_inspector_context.go) · [TestInspectorPrincipalRouteAnswersTheContextOfTheRequestAndOnlyThat](../../../internal/hub/web/inspector_context_test.go)

<!-- transition {"id":"hub-session-views.inspector-principal","from":"hub.signed-in","to":"hub-session-views.access-view","actor":"browser-user","event":"inspect-principal","outcome":"scoped","expect":{"contextScopedToRequest":true},"source":["code:internal/hub/web/page_inspector_context.go","web:GET /inspector/principal"],"test":"internal/hub/web/inspector_context_test.go::TestInspectorPrincipalRouteAnswersTheContextOfTheRequestAndOnlyThat","via":["test"],"logs":[],"noLog":"Principal context lookup is read-only."} -->

#### Scenario: Report access to the chosen Worker under the current viewer scope

- **WHEN** an authorized viewer opens one Worker’s Access panel
- **THEN** the panel reports its People and API keys state and scoped grants, with additional administration actions available only to an administrator

[Source](../../../internal/hub/web/page_session_access.go) · [TestWorkerAccessPanelForItsOwnerAndForOthers](../../../internal/hub/web/page_session_access_test.go)

<!-- transition {"id":"hub-session-views.worker-access","from":"hub-session-views.worker-view","to":"hub-session-views.worker-view","actor":"browser-user","event":"read-worker-access","outcome":"reported","stay":"Use current grant explanations for that Worker.","expect":{"scopedPanel":true,"ownerEditAllowed":false},"source":["code:internal/hub/web/page_session_access.go","op:control_list","cli:control_list","web:GET /w/{worker}/access"],"paths":["internal/hub/api/h_minion_control.go"],"test":"internal/hub/web/page_session_access_test.go::TestWorkerAccessPanelForItsOwnerAndForOthers","via":["test"],"logs":[],"noLog":"Inspecting access does not change it."} -->
