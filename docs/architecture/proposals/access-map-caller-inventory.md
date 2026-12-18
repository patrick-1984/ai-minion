# Access map: caller inventory and acceptance matrix

Status: inventory of epic E4 (access map), change map item I1. It is written before the frame formats of E4 and
E5 are fixed and describes the code of v0.27.0. The facts are data in
[`internal/ops/caller_inventory.go`](../../../internal/ops/caller_inventory.go); a Worker in map enforcement
decides a request of the Hub by the row of its operation. `TestCallerInventory` (internal/ops) keeps the tables
of sections 2 and 3 equal to that data and the data equal to the catalog; `TestCallerInventoryCallOps`
(internal/hub/workers) keeps it equal to what the Hub serves on call streams. The tables are rendered in
`internal/ops/testdata/caller_inventory.golden`.

## 1. What it covers

- Every operation the Hub routes to a Worker as an `op.request` on an op stream.
- Every operation a Worker sends to the Hub on its call stream or its master lane, also those the Hub answers
  itself (they carry no proof in E5 and need to be known as such).
- Not covered: Hub operations that are served only over REST, MCP and the web pages; `adb_shell`,
  `adb_screencap` and `adb_input`, which only a local caller may run (the Hub routes `adb_status` and
  `adb_disable` only, `ops.AdbHubOpNames`); the frames of the Hub connection that are not operations
  (section 7).

The inventory is the acceptance matrix of E4 and E5: every operation in every class it lists.

## 2. Caller classes

The classes of design section 3.4. K8 (the two ends of a transfer) and K10 (calls the Hub answers itself) are
facts of an operation and columns of the table in section 3. "Origin" is the origin kind (`proto.Origin`) that
the target Worker receives, "Source Worker" the Worker the origin names as `source_worker_id`, "Source proof"
the `source_proof` when the request names its calling session.

| Class | Path | Device | Origin | Source Worker | Source proof | Rules |
|---|---|---|---|---|---|---|
| K1 | rest | none | user | none | - | user |
| K2 | rest | none | apikey | none | - | api_key |
| K3 | call_stream | calling_worker | worker | caller | claimed | own_worker |
| K4 | call_stream | calling_worker | worker | caller | claimed | nomination, acceptance_flags |
| K5 | call_stream | calling_worker | worker | caller | claimed | direct_grant |
| K6 | call_stream | calling_worker | apikey | caller | - | api_key |
| K7 | master_lane | calling_worker | worker | caller | verified | bound_nomination, acceptance_flags, direct_grant, pinned_grant |
| K9 | hub | hub | worker | receiver | - | hub |

- **K1, a person.** A browser session, REST or MCP with a session, or an administrator acting as a user (the
  origin then names the actor). Rule `user`: the owner of the Worker holds read, operate, message, file_read,
  file_write and app_install; an administrator holds every action, manage included. The user-managed switch of
  a Worker (Minion control) takes the session actions away from persons and API keys; it is part of `Decide`
  (`held`, internal/hub/authz/decide.go:113-130), so the map has to state it.
- **K2, an API key that is not bound to a Worker.** Rule `api_key`: the key's stored scope and actions
  intersected with its owner's standing. A scope that names single sessions narrows the per-request actions. A
  Worker-bound key is refused on REST (internal/hub/api/auth.go:288-290).
- **K3, a self call.** A call stream without `api_key` and without a grant of the calling session. Rule
  `own_worker`: read and message of the Worker identity on its own Worker and its sessions, no rule and no grant
  needed (decide.go:144-146, 367). The origin names the caller, which is the receiver. At a Worker it arrives
  only as `pipe_send`; every other operation served to it is answered by the Hub. For RDP, the Hub uses
  this identity to find the live desktop grant, which supplies the desktop authority.
- **K4, a session-control nomination.** The name-only nomination of the calling session (table
  `master_session`, into which migration 0025 moved the rows of `session_control`; `lookupGrant`,
  internal/hub/workers/callserver.go:757). A migrated row keeps its saved targets (`legacy_targets_json`), which
  narrow the targets its acceptances give it. It wins over an `api_key` of the same
  call. Rule `nomination`: read, operate and message, intersected with the owner's standing, on the targets that
  the acceptances of the target Workers give it (`accept_all` or a `control_accept` row, with its session
  limits). Rule `acceptance_flags`: the files_pull, files_push and apps_install flags of the target's acceptance
  row for the calling Worker, within the reach of the nomination (internal/hub/authz/files.go:147-163, 195-204);
  a flag stored before v0.26.0 counts only for a verified session (K7).

  **Since v0.34.0 (one access model)** a converted Hub reads no nomination and no acceptance: K4 keeps its row and
  its meaning at the Worker (a `control` rule of the access map without `verified_source`), and the rule behind
  it in the Hub is **a grant with the pipe box** (Control, one named source session, not tied to a terminal). The
  map gives such a grant its `direct` rule and a second `control` rule without flags, so that a Worker of v0.31 to
  v0.33 accepts `pipe_send` in K4 as before. On the call stream a pipe grant decides a pipe call per call and per
  target (internal/hub/workers/pipe_grant.go); a call it does not cover is K3 or K6 as if the session held none.
  The rule names `nomination` and `acceptance_flags` stay in the table: since v0.34.1 they name the converted grants
  that took their place (a Control grant by name with the Pipe box, and the boxes of the converted grants).
- **K5, a direct session grant.** The grants whose source covers the claimed calling session: by name, the whole
  Worker or everyone; the last two only while the calling session is shared (`lookupDirect`,
  callserver.go:787). They are read only for the operations of `directGrantOps` (callserver.go:677). Level view
  gives read, message gives read and message, control gives read, message and operate; on a Worker resource a
  grant gives read only. Flags: command_shell (control, one named target session), files_pull (any level, with
  read), files_push and apps_install (control). A direct grant never reaches the caller's own Worker
  (direct_grant.go:185).
- **K6, a Worker-bound API key** on the call stream of the Worker it is bound to. A grant of the calling session
  wins over the key. The origin is an apikey origin whose source Worker is the bound Worker. Only the pipe
  operations accept it; the grant-only operations refuse a key.
- **K7, a verified master session** (`master_call_v1`, section 6). The stored rules a master lease can stand on:
  1. `bound_nomination`: the bound master nomination of the verified incarnation (table `bound_master_session`,
     `BoundMasterTargets`, internal/hub/store/bound_master.go:179). It is its own stored row, keyed by session
     name, incarnation and generation, and counts only on the master lane; the name-only nomination of K4 counts
     only on a call stream. Its targets are computed from the same acceptances as those of K4. In the
     vocabulary of design 3.3 it is a `control` rule that needs a verified source.
  2. `acceptance_flags` within the reach of the bound nomination, including the flags stored before v0.26.0.
  3. `direct_grant`: the same direct grant rows as K5, matched against the verified session
     (`VerifiedSessionGrants`, internal/hub/store/session_grant_bound.go:124).
  4. `pinned_grant`: legacy direct grants pinned to this incarnation, which count only here.

  The master lane never serves the caller's own Worker (internal/hub/workers/master_calls.go:194, 327).

  **Since v0.34.0** a converted Hub reads no bound nomination: a lease stands on a grant tied to the reporting
  terminal (`pinned_grant`, which is now the Verified form of a grant and no longer legacy), and the reach of a
  lease is what `VerifiedSessionGrants` returns (rules 3 and 4). A converted bound master is such a tied grant.
  K7 is unchanged at the Worker.
- **K9, the Hub's own request.** `worker_usage` of the usage collection and of the account poll
  (internal/hub/server/usage_collection.go:95, 178), made under the receiving Worker's own identity: a worker
  origin that names the receiver (finding 1).

## 3. Operations

| Operation | Classes | Flag | Resource | Target Worker from | Hub members | Hub answers | Two ends | Several Workers | Max arguments | Enforcement |
|---|---|---|---|---|---|---|---|---|---|---|
| adb_disable | K1 K2 | - | worker | worker_id | - | no | no | no | 64 KiB | op_server |
| adb_status | K1 K2 | - | worker | worker_id | - | no | no | no | 64 KiB | op_server |
| answer | K1 K2 K4 K5 | - | session | target | - | no | no | no | 64 KiB | op_server |
| app_install | K1 K2 K4 K5 K7 | apps_install | worker | worker_id | - | no | no | no | 64 KiB | op_server |
| app_install_cancel | K1 K2 K4 K5 K7 | apps_install | worker | worker_id | - | no | no | no | 64 KiB | op_server |
| app_install_status | K1 K2 K4 K5 K7 | apps_install | worker | worker_id | - | no | no | no | 64 KiB | op_server |
| app_job_v1 | K3 | - | caller | caller | - | yes | no | no | 64 KiB | hub |
| device_handsoff | K1 K2 | apps_install | worker | worker_id | - | no | no | no | 64 KiB | op_server |
| device_packages | K1 K2 | apps_install | worker | worker_id | - | no | no | no | 64 KiB | op_server |
| diag_report_v1 | K3 | - | caller | caller | - | yes | no | no | 1024 KiB | hub |
| file_list | K1 K2 K4 K5 K7 | files_pull | session | target | - | no | no | no | 1024 KiB | file_end |
| file_pull | K1 K2 K4 K5 K7 | files_pull | session | target | leg_token, max_bytes, max_entries, transfer_id | no | yes | no | 1024 KiB | file_end |
| file_push | K1 K2 K4 K5 K7 | files_push | session | target | leg_token, max_bytes, max_entries, transfer_id | no | yes | no | 1024 KiB | file_end |
| file_receipt | K1 K2 K3 | - | session | transfer | - | yes | no | no | 1024 KiB | hub |
| harness_updates | K1 | - | worker | worker_id | - | no | no | no | 64 KiB | op_server |
| local_audit_v1 | K3 | - | caller | caller | - | yes | no | no | 64 KiB | hub |
| master_call_v1 | K7 | - | inner | inner | - | no | no | no | 128 KiB | inner |
| pipe_read | K1 K2 K3 K4 K6 | - | session | target | - | yes | no | no | 64 KiB | hub |
| pipe_send | K1 K2 K3 K4 K6 | - | session | target | message_id | no | no | no | 64 KiB | op_server |
| pipe_wait | K1 K2 K3 K4 K6 | - | session | target | - | yes | no | no | 64 KiB | hub |
| rdp_clipboard_copy | K1 K3 | - | desktop | none | - | yes | no | no | 64 KiB | hub |
| rdp_clipboard_get | K1 K3 | - | desktop | none | - | yes | no | no | 64 KiB | hub |
| rdp_clipboard_set | K1 K3 | - | desktop | none | - | yes | no | no | 1024 KiB | hub |
| rdp_input | K1 K3 | - | desktop | none | - | yes | no | no | 1024 KiB | hub |
| rdp_list | K1 K3 | - | desktop | none | - | yes | no | no | 64 KiB | hub |
| rdp_observe | K1 K3 | - | desktop | none | - | yes | no | no | 64 KiB | hub |
| send_keys | K1 K2 K4 K5 | command_shell | session | target | - | no | no | no | 64 KiB | op_server |
| send_text | K1 K2 K4 K5 K7 | command_shell | session | target | agent_only, submit | no | no | no | 1024 KiB | op_server |
| session_capture | K1 K2 K4 K5 | - | session | target | - | no | no | no | 64 KiB | op_server |
| session_create | K1 K2 | - | worker | request | - | no | no | no | 1024 KiB | op_server |
| session_keep_set | K1 K2 K4 K5 | - | session | target | - | no | no | no | 64 KiB | op_server |
| session_snapshot | K1 K2 K4 K5 K7 | - | session | target | - | no | no | no | 64 KiB | op_server |
| sessions_list | K1 K2 K4 K5 K7 | - | worker | request | - | no | no | no | 64 KiB | op_server |
| set_task | K1 K2 K4 K5 | - | session | target | - | no | no | no | 64 KiB | op_server |
| share_get | K1 K2 | - | worker | worker_id | with_revision | no | no | no | 64 KiB | op_server |
| share_set | K1 K2 | - | worker | worker_id | op_seq, with_revision | no | no | no | 1024 KiB | op_server |
| target_resolve | K3 K4 K5 K6 | - | workers | none | - | yes | no | no | 64 KiB | hub |
| usage_context_clear | K1 | - | session | target | - | no | no | no | 64 KiB | op_server |
| usage_maintenance | K1 | - | session | target | - | no | no | no | 64 KiB | op_server |
| worker_debug | K1 K2 | - | worker | worker_id | - | no | no | no | 64 KiB | op_server |
| worker_logs | K1 K2 | - | worker | worker_id | - | no | no | no | 64 KiB | op_server |
| worker_pause_state | K1 K2 | - | worker | worker_id | - | no | no | no | 64 KiB | op_server |
| worker_resume_work | K1 K2 | - | worker | worker_id | - | no | no | no | 64 KiB | op_server |
| worker_retire | K3 | - | caller | caller | - | yes | no | no | 64 KiB | hub |
| worker_update | K1 K2 | - | worker | worker_id | - | no | no | no | 1024 KiB | op_server |
| worker_update_status | K1 K2 | - | worker | worker_id | - | no | no | no | 64 KiB | op_server |
| worker_usage | K1 K2 K9 | - | worker | worker_id | account_id, after_event, claude_quota | no | no | no | 64 KiB | op_server |
| workers_list | K1 K2 K4 K5 K7 | - | workers | none | - | yes | no | no | 64 KiB | hub |

The columns:

- **Classes**: the classes in which the Hub accepts a request of the operation, on any path. The device and the
  authority of each class are in section 2.
- **Flag**: the flag of a direct grant or of an acceptance row that the operation reads from the rule of a
  calling Worker. files_pull, files_push and apps_install give the actions file_read, file_write and
  app_install. command_shell authorizes nothing: it lets typed input of a control grant skip the shell_pane guard
  of its one target session (`origin.shell_ok`).
- **Resource**: what the decision names. `caller` is the calling Worker's own enrollment, named by the
  connection, with no decision of authz; `workers` is a listing; `inner` is the master lane envelope, whose
  facts are those of its operation. `desktop` is an RDP desktop with a current Hub grant to the Worker identity.
- **Target Worker from**: `target` is `target.worker_id` of the arguments (a target given as text is resolved
  by the Hub first); `worker_id` is that member of the arguments; `request` is the `worker_id` of the request
  outside the typed arguments, which the routed request carries as `target_worker_id`; `caller` is the Worker
  whose connection carries the call; `transfer` is the stored transfer that `transfer_id` names.
- **Hub members**: the members the Hub sets or changes between the call and the request (section 4).
- **Hub answers** (K10): no Worker receives the operation, on any path.
- **Two ends** (K8): section 5.
- **Several Workers**: one call makes requests on more than one Worker. No operation does: `sessions_list` and
  `session_create` need a named Worker on every path (the router refuses an empty one, internal/hub/workers/
  route.go:1130; REST: internal/hub/api/h_worker_ops.go), so one call reaches one Worker.
- **Max arguments**: a bound of the encoded arguments that reach the target Worker (for an operation the Hub
  answers: the arguments it reads). 64 KiB when every member has a limit that the Hub checks before it routes;
  1024 KiB, the frame limit (`proto.StreamFrameLimit`), when a member is bounded by the frame only. The master
  lane carries at most 128 KiB (`proto.MasterFrameLimit`).
- **Enforcement**: where the target decides. `op_server`: the op server and the executor of the target Worker
  (the origin, the request actions intersected with the local policy, the action of the operation, its local
  checks; a write checks the policy again before it records its request id). `file_end`: the op server, then
  the file end of the target (its local file switch, preview-only for a receive, the data leg bound to the
  transfer id and the leg token; internal/worker/agent/exec_files.go:223). `hub`: no Worker takes part.

## 4. Members the Hub sets or changes

| Operation | Member | When the Hub sets it | Where |
|---|---|---|---|
| pipe_send | message_id | Always, the id of the message it stored | internal/hub/workers/pipe.go:451 |
| send_text | agent_only | Always on the master lane; on a call stream for a caller whose only right on the target is a Message grant | master_calls.go:538; session_control_calls.go:148-167 |
| send_text | submit | Set to true in the same Message grant case; the master lane refuses a prompt without it. On a signed call (E5) the exception to the Hub members: the target keeps the caller's signed `submit`; in map enforcement the Hub's `submit` applies only to a `send_text` the target's map allows as the prompt of a Message grant and not as signed, and in the legacy model (no map) the Hub's `submit` applies | same |
| share_get, share_set | with_revision | Always | internal/hub/api/h_share.go:77-81 |
| share_set | op_seq | Always, the Hub's own order of its changes | h_share.go:88 |
| worker_usage | after_event | Always, the Hub's cursor of the Worker | internal/hub/server/usage_collection.go:37 |
| worker_usage | claude_quota | Only an account lease on a compatible Linux Worker | usage_collection.go |
| worker_usage | account_id | Only in the Hub's own account poll; REST refuses it | usage_collection.go:126, 178 |
| file_pull, file_push | transfer_id, leg_token, max_bytes, max_entries | At the admission of the transfer; a caller that sets one is refused | internal/hub/files/admit.go:80-95 |

What the Hub changes on every operation:

- A target given as text (`worker:session`) is resolved into `{worker_id, session_name}`, on REST and on call
  streams (callserver.go:1027). The master lane takes the object form only.
- The arguments are decoded into the type of the operation and encoded again (route.go:1178): members the type
  does not have are dropped and the bytes change.
- A write keeps the `request_id` of its arguments; every other request gets a new request id from the Hub.
- The routed request carries `target_worker_id` unless the arguments already name that Worker (route.go:1248).
- The master lane builds the arguments again from what it decoded strictly (`masterRoute`, master_calls.go:508):
  `sessions_list` keeps no member (its `worker_id` routes), `send_text` keeps request_id, force, target, text and
  submit.

The table `hiddenMembers` (internal/ops/worker_ops.go:668-689) is not this list as it stands (finding 4).

## 5. Two ends

`file_pull` and `file_push` have two ends. The target Worker receives the `op.request` with the Hub's leg
members and serves its data leg. The other end is always the caller:

- a calling Worker (K4, K5, K7): its end is its own call and the data leg it opens on its own connection, bound to
  its single-use leg token (internal/hub/server/mod_files_calls.go);
- a person or a script (K1, K2): its end is the Hub's HTTP endpoint of the transfer (internal/hub/files/http.go)
  and its own disk.

No `op.request` reaches the caller's end. The receiving end of a pull reports its `file_receipt` to the Hub. A
transfer between two Workers that a person starts does not exist. The decision over both ends together (the Hub
policy, the per-Worker override and preview-only of each end; `authz.CheckFileEnds`, internal/hub/authz/
files.go:399) stays with the Hub; each Worker end applies its own local switch.

## 6. The master lane frame

```
{"type":"op.request","op":"master_call_v1","request_id":"<id>",
 "args":{"incarnation_id":"<id>","generation":<n>,"lease_id":"<id>",
         "operation":"<operation>","arguments":{...}}}
```

- Decoded strictly (`proto.DecodeMasterJSON`, internal/proto/master.go:196): no unknown and no repeated member,
  at most 128 KiB, the arguments a JSON object.
- `operation` is one of `proto.IsMasterOperation`: workers_list, sessions_list, session_snapshot, send_text,
  file_list, file_pull, file_push, app_install, app_install_status.
- Served only on a connection that negotiated the lane (internal/hub/workers/calls.go:145). The Hub checks the
  lease (incarnation, generation and lease id of the live link), reads its authority (K7), answers workers_list
  itself and routes every other operation with `source_proof: verified`. It re-checks a running read that
  verified grants authorize every 30 s.
- `send_text` is a prompt: submitted, not forced, with the request id of the envelope, `agent_only` set by the
  Hub.

## 7. Frames of the Hub connection that are not operations

On an op stream the Hub opens: the signed `revoke`, `share.probe` and `readback.apply`
(internal/worker/agent/opserver.go:363-378). On the master control lane: `master.state`. At connect: `welcome`.
They are frames of the pinned Hub connection (K9) and stay outside the map. The one request the Hub makes on its
own as an operation is `worker_usage` (section 2, K9).

## 8. Checks that stay with the Hub

The map decision can be wider than the Hub's decision at one moment, never narrower (design risk 8). Besides
`Decide`, the Hub checks on facts only it has:

- whether a session that a grant names is still the terminal the grant was made for (`sameSessions`,
  callserver.go:154), and whether the calling session is shared (Worker-wide and everyone sources);
- the master lease: the live link, the incarnation, the generation and the shared sessions;
- `worker_update` while the Worker's update policy on the Hub is off (internal/hub/workers/app_update.go:22).
  The Hub's own automatic app update (internal/hub/server/mod_app_update.go) sends `worker_update` and
  `worker_update_status` through the Router as K1, the person who switched it on, so the map decides them as
  that person's calls;
- `session_create` of a hidden session against the caller's hidden-sessions policy (hidden.go:178);
- `worker_debug` and `worker_logs` only to a connection whose welcome owner is the current owner
  (route.go:973);
- `send_text` of a Message grant as a prompt only (`HoldsMessageOnly`, route.go:1043);
- the file policies of both ends and the limits of the transfer service;
- the pipe broker (size, rate, budget) and the withholding of untrusted turns;
- the re-check of a running call every 30 s.

## 9. Findings for the later pull requests

1. The Hub's own `worker_usage` (K9) has an origin that cannot be told from a self call (K3): kind worker, the
   receiver as source, no session. In E4 it passes `self.worker_actions` (it needs read). In E5 a self call needs
   a proof once `welcome` states `call_sign_v1`, and this request has none: E5 (A8, H20) has to say how the target
   tells it apart.
2. A migrated v0.8 nomination can reach its own Worker with read, operate and message
   (internal/hub/store/minion_control.go:652-655). A request that names the receiver as the calling Worker and
   needs operate is allowed by the Hub and would be refused by a check against `self.worker_actions` alone. The
   map builder (H16) and the self check (A6) have to carry this rule.
3. `send_text`: the Hub sets `agent_only` and `submit` for a caller whose only right on the target is a Message
   grant, and the master lane sets `agent_only`. `submit` is otherwise the caller's member. With signed caller
   arguments (E5) the Hub cannot change it, so the prompt rule needs its place in PR4. On a call stream, unlike
   REST, the Hub does not drop an `agent_only` that the caller set (it can only narrow the caller's own request).
4. `share_set`'s `op_seq` is set by the Hub but is not in `hiddenMembers`, so MCP and the command line offer it
   as an argument and the Hub overwrites it. `file_push`'s hidden `kind`, `size` and `entries` are declared by
   the caller (`callerDeclared`, internal/hub/api/dispatch.go:713). The Hub-owned list that PR4 exports per
   operation is the column "Hub members", not `hiddenMembers`.
5. `send_text` is the only call operation that reaches a Worker with a member bounded by the frame only (`text`):
   up to 1024 KiB on a call stream, 128 KiB on the master lane. A limit of 512 KiB on signed call arguments
   (design 3.5) would refuse a `send_text` call that is accepted today; E5 therefore bounds signed arguments by
   the frame and relays them as raw JSON, so a signed call fits where it fits today, less the proof. The path members of the file operations
   are bounded by the frame at the Hub and by 4096 bytes (`proto.MaxPathBytes`) at each end. Every other call
   operation that reaches a Worker stays under 64 KiB.
6. No `op.request` reaches the caller's end of a transfer (section 5). Design 3.5 lets the caller's Worker check
   the proof "on the request for its end"; today that end has only its own call and its own data leg. PR4 has to
   name where the caller's end sees the proof.
7. `pipe_read` and `pipe_wait` are Worker operations of the catalog, but no Worker serves them from the Hub
   (internal/worker/agent/exec.go:194); the Hub answers them from its store on every path. With `workers_list`,
   `worker_retire`, `file_receipt` and `local_audit_v1` they are the calls the Hub answers itself (K10): no proof
   and no limit of their own in E5.
8. A self call without any grant (K3) reaches a Worker only as `pipe_send`. Direct grants are never read for the
   pipe operations, so K5 never carries them; a nomination (K4) and a bound key (K6) do.
9. The master lane envelope is decoded strictly: a Hub that does not know the `caller` member of E5 refuses a call
   that carries it, inside or outside `args`.
