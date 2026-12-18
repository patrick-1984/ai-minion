## ADDED Requirements

### Requirement: Refuse generic Worker operations on a desktop Worker

The Hub SHALL refuse, before authorization and dispatch, every non-desktop operation whose arguments or textual target name a saved desktop of the calling user's own browser session (a Worker operation, a session grant source or target, an API-key resource or binding, an update, a removal or a reassignment) with unsupported_op and a message that names rdp_list. For any other caller, an API key included, the desktop SHALL be indistinguishable from an unknown Worker.

#### Scenario: Answer unsupported_op for the owner's desktop Worker

- **WHEN** the owner sends sessions_list, send_text, file_list, worker_update, worker_reassign, worker_remove, grant_set or apikey_create naming the desktop Worker, and an API key, an act-as session or a demoted owner tries to manage it
- **THEN** every generic request is refused with unsupported_op naming rdp_list and changes nothing, management by the key, the act-as session and the demoted owner is forbidden, and workers_list shows the desktop with its state

[Source](../../../../../../internal/hub/api/desktop_guard.go) · [TestRDPDesktopWorkerRoutingRefusals](../../../../../../internal/hub/server/rdp_desktop_api_test.go)

<!-- transition {"id":"hub-worker-routing.desktop-worker-refused","from":"rdp.saved","to":"rdp.saved","actor":"caller","event":"route-worker-op","outcome":"unsupported","expect":{"error":"unsupported_op","mentionsRDPList":true,"dispatched":false},"source":["code:internal/hub/api/desktop_guard.go","http:/api/v1/ops/{name}","op:sessions_list","op:send_text","op:grant_set","op:worker_reassign","op:apikey_create","op:workers_list"],"test":"internal/hub/server/rdp_desktop_api_test.go::TestRDPDesktopWorkerRoutingRefusals","via":["test","api"],"logs":[],"paths":["internal/hub/api/dispatch.go","internal/hub/api/h_workers_list.go","internal/hub/server/rdp_saved.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->

#### Scenario: Mask another owner's desktop Worker

- **WHEN** another administrator lists Workers or routes an operation to the desktop Worker's ID
- **THEN** the desktop is not listed and the request meets the ordinary unknown-Worker refusal, not unsupported_op

[Source](../../../../../../internal/hub/api/desktop_guard.go) · [TestRDPDesktopWorkerRoutingRefusals](../../../../../../internal/hub/server/rdp_desktop_api_test.go)

<!-- transition {"id":"hub-worker-routing.desktop-worker-masked","from":"rdp.saved","to":"rdp.saved","actor":"caller","event":"route-worker-op","outcome":"masked","expect":{"listed":false,"unsupportedOp":false},"source":["code:internal/hub/api/desktop_guard.go","http:/api/v1/ops/{name}","op:sessions_list","op:workers_list"],"test":"internal/hub/server/rdp_desktop_api_test.go::TestRDPDesktopWorkerRoutingRefusals","via":["test","api"],"logs":[],"paths":["internal/hub/api/dispatch.go","internal/hub/authz/decide.go"],"noLog":"This verification observes the named response and effect boundary. It makes no claim about unrelated logs.","stay":"The caller retains the current state and may continue within its granted authority."} -->
