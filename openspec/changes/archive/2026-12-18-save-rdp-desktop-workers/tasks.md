# Tasks

- [x] 1.1 Add migration 0073 with saved desktops and desktop grants, the fixed-owner and authority triggers, and no password column.
- [x] 1.2 Store save (idempotent, generated names), pause, delete, grant and revoke with owner-session checks in the write transaction and withdrawal lines.
- [x] 1.3 Test idempotent save, names for the same host and IPv6, authority fencing on demotion, act-as and foreign administrators, grant rules and restore.
- [x] 2.1 Bind leases of saved desktops to the definition revision and owner authority; add the opening slot, sign-in, pause, delete and live Save promotion.
- [x] 2.2 Evaluate desktop grants per call with exact revision, source generation and lease; separate clipboard read and write; drain on revocation.
- [x] 2.3 Test unreachable save, live save, parallel use, revocation of long polls, queued writes and clipboard copies, reconnect, restart and delete during opening.
- [x] 3.1 Refuse generic Worker operations, session grants, API-key bindings and reassignment that name a desktop Worker at the routing boundary.
- [x] 3.2 Add the additive `workers_list` desktop state and `rdp_list` fields, regenerate OpenAPI and the registration inventory.
- [x] 3.3 Show desktop Workers on the Workers page and the RDP Desktops page with Save as Worker, Sign in, Disconnect, Delete and the desktop access form.
- [x] 3.4 Document Desktop Workers in the RDP guide and plugin docs; reconcile specs, map and scope.
