// Package agent is the Worker runtime: Hub connector, op server, call client and event stream (AD-3, AD-12).
//
// Story 2.6 adds the op executor, the one place where Worker ops run. The Hub
// op server, the local socket and the pipe all go through it, so that every
// rule of the action contract (AD-15) is enforced once, on the Worker, whatever
// the caller sends (AD-12).
//
//   - exec.go: [Executor], [Config], [Request] (op name, the caller's effective
//     actions and the JSON arguments), the dispatcher by op name ([Executor.Execute],
//     [Executor.Handle] for ops that later stories add), [APIError] and the
//     action checks. Permission, not-found, invalid-argument, conflict and
//     internal failures are API errors, never outcomes;
//   - exec_sessions.go: sessions_list, session_create, session_snapshot and
//     session_capture, the pane resolution and the classification step;
//   - exec_write.go: the frame of every write (policy, duplicate cache, result
//     cache, local audit), the pane writes send_text, send_keys and answer, and
//     set_task;
//   - locks.go: [Locks], the per-pane writer locks with a wait timeout, shared by
//     every entry point that writes to a pane;
//   - policy.go: [Policy], the local policy (preview-only and the share
//     selection).
//
// Guard classes (AD-15, R87): the target re-check, the writer lock, the dialog
// binding of an answer (the pane, process, session generation and dialog the
// caller reviewed, EPICS A-22) and real errors are KEEP and never
// overridable; an unknown pane state only adds a warning (WARN); a shell pane,
// an open dialog and a busy agent refuse with failed_not_sent and
// forceable=true unless the same call carries force=true (FORCE). Once any
// key or text went out the outcome is never failed_not_sent, which includes
// the Enter of send_text with submit.
//
// A write carries a request_id (UUIDv7). The result is cached in worker.db for
// ten minutes and a duplicate is answered from the cache without touching the
// pane, a refusal included: repeating a refused write with force=true is a new
// request with a new id. Reusing an id for a different request is a conflict.
// Every write handled after validation also writes a local audit row (op,
// target, outcome, reason, request id, time) that never holds content (AD-20).
//
// Story 2.7 adds the runtime that composes the Worker from modules:
//
//   - runtime.go: [Registry] with [RegisterModule] and [RegisterPreStart],
//     [Runtime] (start in order, stop in reverse within [DefaultStopTimeout],
//     SIGINT and SIGTERM), [Env] with [Provide] and [Require] for the
//     services that modules hand to later modules, and [Settings];
//   - mod_core.go: the core module (order [OrderCore]) that opens the state,
//     starts the terminal host on the socket that config resolved once,
//     applies share_existing and preview_only and provides *store.Store,
//     term.SessionHost, *Policy and *Executor;
//   - host_other.go and host_windows.go: the tmux host on Unix, the ConPTY host
//     on Windows.
//
// A new module is a file mod_<name>.go whose init function calls
// [RegisterModule]; runtime.go is not edited. Pre-start hooks run once, in
// registration order, before the first module starts; `minion worker up`
// runs them through [Registry.RunPreStart].
//
// Story 4.4 adds the Hub connector, the Worker side of AD-3 and AD-6:
//
//   - connector.go: [Connector], the state machine that keeps the Worker
//     connected to its Hub forever. It dials out in connect mode with the
//     stored pin, retries with the AD-3 backoff (capped at 60 s, no time
//     limit) after every failure, loss and restart, and treats welcome,
//     not_enrolled and revoke as the AD-9 rules say: a welcome stores worker
//     id, owner and Hub policy and applies the policy on top of the local one
//     (local restrictions win); not_enrolled keeps everything and retries;
//     only a revoke signed by the pinned Hub key over this connection's
//     transcript wipes the pin and the enrollment, and an unsigned or wrongly
//     signed one is ignored and logged. Nothing on the channel expires. The
//     ports are [Dialer], [PolicySink] and [Enrollments]; [Connector.OnLink]
//     hands every welcomed [Link] (yamux session, welcome) to the handlers of
//     later stories, whose in-flight ops end as outcome unknown when the link
//     context ends with [ErrLinkLost];
//   - connector_transport.go: [NewHubDialer], the production [Dialer]: WSS dial
//     that accepts any certificate (A-15), the handshake, the control frame
//     and the yamux session;
//   - enrollment.go: [Enrollments], the one API for the Worker key pair
//     (worker.key), the Hub pin and the enrollment state that enrollment,
//     reset and removal use;
//   - mod_connector.go: the connector module (order [OrderConnector]) that
//     provides *Enrollments and *Connector. Without the server setting it
//     stays idle and the Worker runs alone (Solo).
//
// Story 5.2 adds what the Worker does on a welcomed link, the Worker side of
// the op and ev streams of AD-3:
//
//   - opserver.go: [OpServer], which serves every op stream the Hub opens
//     through the same [Executor] as the local socket. Per stream: one
//     op.request in ([OpRequestFrame]; its actions are intersected with the
//     local policy by [IntersectActions], so a preview-only Worker takes no
//     operate or message whatever the Hub sends), then op.progress frames that
//     an op reports with [Progress], then exactly one op.result or one error
//     frame, then the stream closes. A write is never cut off, neither by a
//     lost link nor by a Hub that resets the stream (its result stays in the
//     result cache for the Hub's duplicate); a read ends with the link, with
//     [OpServer.Stop] and when the Hub abandons the stream (any read result on
//     the stream after the request, such as a reset), so an abandoned
//     pipe_wait frees its slot at once. The budget of [OpServerConfig.MaxOps]
//     slots belongs to the server and not to a link, refused streams are
//     bounded until they are gone ([OpServerConfig.MaxRefused]; the link is
//     closed when the Hub piles them up), and an unexpected error reaches the
//     Hub only as a generic internal error;
//   - events.go: [EventPublisher], which opens one ev stream per link and sends
//     events.snapshot ([SnapshotFrame], seq 0) first, then an event
//     ([EventFrame]) per change with seq rising by one. If the Hub ends the
//     stream on a live link, a new one starts with a fresh snapshot. A later
//     module receives the frames the Hub sends on the ev stream (the turn.ack
//     of Story 7.4) with [EventPublisher.OnFrame]: it takes the publisher with
//     Require[*EventPublisher](env) and registers a handler per frame type,
//     before or while the publisher serves;
//   - watch.go: [Observer] and its production form [HostObserver] (the shared
//     sessions with kind, state, task and a hash of the sanitised screen,
//     never content), [Diff], [ScreenHash] and the setting
//     session_poll_interval (flag --session-poll-interval, 100 ms to 1 m,
//     default 1 s);
//   - mod_opserver.go: the op server module (order [OrderOpServer]) that
//     registers both handlers with [Connector.OnLink] and stops the op server
//     (a write in flight finishes) before the connector, the store and the
//     host are stopped.
//
// Wire shapes and who owns them. The op stream shapes are wire-compatible with
// the Hub side that Story 5.1 defines in internal/hub/workers/route.go:
// OpRequest{type, op, request_id, args, actions, origin} where origin is the
// Hub-derived provenance (protocol 2.0, required for message-class ops) and request_id is always
// sent (a fresh UUIDv7 for a read, the arguments' request_id for a write) and
// actions is an ops.ActionSet, a JSON array; OpProgress{type, data} and
// OpResult{type, result}. [OpRequestFrame], [OpProgressFrame] and
// [OpResultFrame] decode and encode exactly these; the Worker adds only an
// optional message to op.progress, which the Hub ignores. For a streaming op
// (pipe_wait) the rule of Story 5.1 holds: each element is sent as the data of
// one op.progress frame, then one op.result without an element ends the op.
//
// The events.snapshot and event shapes ([SnapshotFrame], [EventFrame]) are the
// contract for Story 5.3 (internal/hub/workers/events.go), not for Story 5.1.
// Every session entry carries name, kind, state and task (always present, ""
// when the session has no task; a change of the task is a state_changed
// event) and a screen_hash that is a hash and never content. The Hub must not
// close its side of the ev stream unless it wants the Worker to open a new one
// after two seconds ([DefaultReopenDelay]) with a fresh snapshot and seq 0,
// which is also how a gap in seq is repaired.
//
// Only shared sessions are visible: the executor refuses reads of an unshared
// session, and the observer leaves it out, so it appears in no op result and no
// event. A session that becomes shared is announced as session_added and one
// that stops being shared as session_removed.
//
// The rule behind that, and not only its effect, is declared to the Hub: the
// events.snapshot carries the share rule (all, none, or the names selected) with
// the Worker's durable revision of it, and an event frame carries it when it
// changed (a share_changed event of its own when the look had no other event).
// The rule always precedes the events it makes visible on the same ordered
// stream. With it the Hub decides, for a session the Worker does not list
// (closed, offline, unshared), whether it may still show what it stored of it;
// without it it shows nothing of the stored history. share_get and share_set
// answer with the same revision when the Hub asks for it. Reads of private
// content (sessions_list, session_snapshot, session_capture) are delivered only
// if the rule did not change while they ran. share_get and share_set act only on
// the Worker that names itself in worker_id.
//
// # Invitation codes
//
// enroll_code.go enrolls the Worker with an invitation code that the Hub made,
// MN-XXXX-XXXX or, for several machines, MN-XXXX-XXXX-XXXX (epic E1,
// handshake mode enroll_code): [CodeEnroller] over the [CodeDialer] port,
// whose production form is [NewCodeDialer]. The code stays in process memory;
// before sig_worker the enrolment resume record (the Hub address, the root the
// code exchange authenticated and its certificate memory, the pairing id) is
// written, and a retry after a lost reply, also
// after a restart, accepts only that root. A welcome, pending or approved at
// once, is committed with hub_check code; the commit and a reset end the
// record. The Worker announces proto.FeatureEnrollCode in this hello and in the
// hello of enroll_invite, where the Hub then refuses it a one-time invitation
// key (those are for small devices that cannot use codes). The code comes from
// `minion worker up` (internal/cli), never from the daemon's settings.
// hubexpect.go understands the hub_check values code and tls (trusted TLS,
// epic E2) like fingerprint and invite: [HubCheckText] names them, their
// anchor counts for a fingerprint after a signed rotation, and [VerifyHub]
// reports the value it found ([VerifyHubResult].Checked).
//
// # Self-registration
//
// register.go registers a Worker that has no invitation (epic E2, handshake
// mode register): [Registerer]. At first contact it sends its hello only when
// the Hub's root can be authenticated by verified TLS straight to the
// configured host or by the fingerprint the person supplied; every
// register.pending is written to the resume record of the registration
// (worker store, register_resume: the Hub address, the root with its
// certificate memory, how the root was authenticated, the request id, nonce
// and state) and shown in the [RegistrationStatus]: the providers to choose
// from, the sign-in address, the sign-in code and the QR code of the address,
// then the account, the confirmation code and the approval address. A
// reconnect, also after a restart, accepts only the recorded root; the
// connector module continues a registration whose record exists, so the
// service keeps waiting. A welcome is committed with the hub_check of the
// record's basis (tls, fingerprint or code); the Hub's final answers end the
// record. The local status carries the view (LiveStatusReply.Registration)
// and [OpLocalRegisterChoose] answers the provider choice. After the code
// exchange of a pre-registration (flow 4.3) [CodeEnroller] turns its
// enrolment resume record into the registration record with the basis code.
// The Worker announces proto.FeatureRegister in both hellos.
//
// # Access map
//
// policymap.go is the Worker's side of the access map (epic E4, announced as
// proto.FeaturePolicyMap). The connector reads the enforcement model of the
// welcome before it applies the welcome: absent is the legacy model, map is
// map enforcement, and any other value ends the connection. A connection in
// map enforcement holds its map in memory only and starts without one; until
// the first map the op server refuses every request of the Hub with
// not_ready. [Connector.HandlePolicyMap] takes the signed policy.map frame
// that the op server hands it: the signature is verified with the operational
// key of this connection's certificate before anything of the map is read,
// the map must be for this Worker, an older serial is ignored, and the map
// replaces the one before in one step and is acknowledged with policy.ack. A
// map that does not verify or is not for this Worker is not applied, is
// logged as refused and ends the connection. Every applied map that differs
// from the last map this process logged leaves one row of the policy log
// ([MapLog], worker.db); such a map is acknowledged only after its row was
// written, else the connection drops it and ends. The op server decides every request of the Hub on a
// connection in map enforcement by the map first (policymap.Evaluate, by the
// caller class of the operation's row in the caller inventory): a request the
// map does not allow is refused with forbidden; otherwise the executor runs
// with what the map allows intersected with the request's actions, then the
// local policy as a separate step ([Request].Map). The map's rules take the
// place of origin.grant (pipe_accept_from) and origin.shell_ok. Every new map
// decides the running requests of the Hub again before it is acknowledged: a
// read or a stream the map no longer allows is cancelled and ends with
// forbidden, reason access_withdrawn; a write is decided again at its second
// policy check, before it reserves its request id, and finishes once past it.
// access_view.go serves [OpLocalAccess] on the local control socket: the
// enforcement model of the current connection, the map it holds in readable
// form and the newest rows of the policy log, for `minion worker status` and
// `minion worker access log` ("who can access this Worker").
//
// # Signed calls
//
// call.go signs the calls of the Worker (epic E5, announced as
// proto.FeatureCallSign) on a connection whose welcome states call_sign_v1:
// every call that can reach a Worker, on the call stream and on the master
// lane, carries the proof of the caller (proto.CallerProof) made with the
// identity key of the connection; a target given as text is resolved with
// target_resolve first; a call the Hub always answers itself carries none. The nonces of the open signed calls are kept
// on the [Link] with the target Worker each was signed for.
//
// call_verify.go verifies the callers of the Hub's requests (design 3.5)
// before the access map decides their authority: a signed request needs a
// calling Worker that is this Worker or a peer of its map; a proof is
// required from a peer whose map entry says signs_calls, and from this
// Worker's own calls when its welcome states call_sign_v1; the signature must
// verify with the peer's key from the map, or this Worker's own key, over this
// Worker as the target, the operation, the source Worker and session of the
// origin and the caller's argument bytes; a call with two ends that this
// Worker made to itself must be one of its open calls; and a nonce it
// accepted from the same caller within the replay window is refused. A signed
// request runs with the caller's arguments and the Hub's own members from
// hub_args, nothing else.
//
// Owner: Stories 2.6, 2.7, 4.4 and 5.2.
package agent
