# Access: who reaches what

Back to the [README](../../README.md).

This page explains who may use the sessions of a Worker: people and API keys, and sessions on **other** Workers. It describes the one rule type for sessions, the **grant**, who decides, the **Access** page and the operations behind it, and how to find out why a call is refused. Since v0.34.0 it is the only guide: master sessions and session control became grants (see [Upgrading to v0.34.0](#upgrading-to-v0340-master-sessions-become-grants)).

One default holds everywhere: **nothing crosses Workers until someone decides it.** A new Hub, a new Worker and a new session have no access to other Workers.

## The model in one page

```text
 PEOPLE         a person or an API key  -->  the sessions of a Worker they own (administrators: any)
                switch per Worker: "People and API keys may use this Worker's sessions"

 SESSIONS       a session  -->  a session on ANOTHER Worker:   only through a GRANT

 GRANT          From   one session | every shared session of a Worker | Everyone (administrators)
                       one session can be tied to one prepared terminal (Verified)
                To     one or several sessions | every shared session of one or several Workers
                Access View | Message | Control
                       boxes: receive files, send files, install apps
                       box:   pipe  (Control, one named source session, not tied; administrators)
                       mark:  command shell (Control, one session)
                Until  no end | a date
                Stands on   the owner of both Workers (authority owner) | an administrator (authority admin)

 THE CALL       1 Caller     Claimed session name, or Verified terminal
                2 Grant      a grant covers source -> target at the level the call needs
                3 Authority  the decision still stands
                4 Time       not expired, not suspended
                5 Sharing    the target Worker shares the session; preview-only refuses writes
                6 Workers    both approved and connected
```

**People and API keys** is a switch per Worker (on by default). It is about you: the browser, the command line or MCP with an API key. With it off, people and API keys may not read or type into that Worker's sessions; its owner and administrators still manage the Worker (sharing, updates, removal). **It never lets a session in, and turning it off never keeps a session out.** Sessions of other Workers reach a Worker only through grants.

A **grant** is one decision: *these sources may reach these targets on another Worker at a level, with these boxes, until a date, decided by a person.*

```text
 grant:  session wb-4 on dana-work  --may reach-->  session wb-3 on dana-f5   at level Message
         (from: one session, every shared        (to: one or several sessions, or every shared
          session on a Worker, or everyone)          session on one or several Workers)
```

- **From** is one session (optionally **tied** to the prepared terminal running now, see [Verified](#verified-a-grant-tied-to-one-terminal)), **every shared session on a Worker** (sessions it shares later included), or **Everyone**: every shared session on every eligible Worker (administrators only).
- **To** is one or several named sessions, or **every shared session** of one or several target Workers, future ones included. Choosing several targets saves one grant per target in one step, all or none. Each is a row of its own and can be changed or revoked on its own.
- Grants are many-to-many: one source can reach many targets, and many sources one target.
- Three boxes sit under the level, all off until you tick them: **Receive files from target** (list and copy files out, any level), **Send files to target** (copy files in, needs Control) and **Install apps** on the target's Android Worker (needs Control). Control ticks none of them. See [File transfer](file-transfer.md) and [Installing Android apps](android-apps.md).
- Source and target are on different Workers. A grant inside one Worker is refused: every session of a Worker can already reach the others on that host through the local socket.
- A grant only allows. There are no deny rows: to take access away, revoke the grant. When several grants cover one pair they add up; **Why?** lists every one of them.

### Levels

Each level includes the ones below it.

| Level | What the source session can do on the target |
| --- | --- |
| **View** | `workers_list` and `sessions_list` (only what it reaches), `session_snapshot`, `session_capture`: see the screen. |
| **Message** | View, and `send_text` as a **submitted prompt to an AI agent pane**. The Hub turns the call into an agent-only send, requires `submit` and refuses `force`. The agent decides what to do with the prompt. |
| **Control** | Message, and `send_text` into any pane, `send_keys`, `set_task`, `answer`. |

Never part of a grant: creating sessions on the target (`session_create`), changing its sharing (`share_set`), managing the Worker. `force` never overrides a missing permission.

Message needs a target Worker that announces the agent-only send; an older Worker answers `unsupported_op` and nothing is sent.

### The pipe box

[The pipe](pipe.md) (`pipe_send`, `pipe_read`, `pipe_wait`) is not part of a level. A grant reaches the pipe of its target only with the box **Pipe**, which is as narrow as a master session was:

- only on a **Control** grant **from one named session**, never Worker-wide or Everyone, and never on a grant tied to a terminal (tying clears it, lowering the level clears it);
- only an **administrator** ticks it, in a browser session;
- off for every grant made before v0.34.0, on for the grants converted from a master session by name.

The pipe box is decided **per call and per target**. When a grant of the calling session with the box covers the target of this call and stands now, the grant decides, and the target Worker's `pipe_accept_from` is not asked. Otherwise the call is decided exactly as if the session held no pipe grant: by its call key (and then the target's `pipe_accept_from` applies), or by the bare Worker identity. A pipe grant for Worker B never changes a call to Worker C, and an expired, suspended or revoked one changes nothing. `pipe_send` under a pipe grant names the grant in its audit row and counts as a use of it.

### Verified: a grant tied to one terminal

A grant from one session can be **tied** to one prepared terminal: a Claude Code terminal on Linux that the Worker pins by kernel proof ([prepare one terminal](agents.md#prepare-one-claude-code-terminal)). A tied grant is used only by that terminal, through the verified path (listing Workers and sessions, reading a snapshot, sending a prompt to an agent pane, and the file and app operations of its boxes; never the pipe). It is shown as **Verified**.

- On **Add access**, tick **only from the prepared terminal running now (Verified)**; the box is shown when that session is a prepared terminal now. The grant is saved already tied, so it is never Claimed for a moment.
- When the terminal ends (a restart, a new launch), the grant row says so and offers **Tie to the terminal running now**. **Tie all N grants of &lt;session&gt;** does it for every grant of the session in one step, all or none. A new terminal inherits nothing until a person who may decide the grant ties it again.
- A tied grant ends with its session name, like every grant of one session, and when the enrollment key of its Worker changes.
- Untying makes the grant Claimed again and clears its file and app boxes.

### The layers: all of them must allow a call

```text
 1 Caller      who is calling: a Verified terminal, or a session name Claimed by its Worker
 2 Grant       a grant covers source -> target at the level the call needs
 3 Authority   the decision still stands (see "Who may decide")
 4 Time        the grant is not expired and not suspended
 ------------  decided by the Hub on every call; running calls are checked again within 30 seconds
 5 Sharing     the target Worker shares the session; preview-only refuses writes   (the target Worker decides)
 6 Workers     both Workers are approved and connected, the target session exists
```

Layers 1 to 4 are the Hub's decision. Layer 5 belongs to the target Worker and its owner: the Hub cannot override a share rule or preview-only. Nothing is cached: a revoked, changed, expired or suspended grant stops working on the next call, and a call that is still running (a stream) is ended within 30 seconds.

## Who may decide

| Action | Owner of both Workers | Administrator | API key | A session or a Worker |
| --- | --- | --- | --- | --- |
| Create a grant, or change its level, boxes, expiry or note, between Workers of one owner | yes | yes | no | no |
| The same between Workers of different owners, and from Everyone | no | yes | no | no |
| Tick the **Pipe** box | no | yes | no | no |
| Tie a grant to the terminal running now, or untie it | yes | yes | no | no |
| Revoke | yes, for a grant that touches one of their Workers | yes | yes, with `operate` on one of the two Workers | no |
| Approve a suspended grant again | no | yes | no | no |
| The switch **People and API keys** of a Worker | no (shown read-only) | yes | administrator keys (`control_set_worker`) | no |

- **Creating, changing, tying and approving need a signed-in browser session.** An API key, a Worker and a session are refused with `forbidden` ("this operation is available only to a signed-in browser session"). The reason: a grant is durable reach for a program, and a program that holds an API key must not be able to enlarge its own reach. No sign-in age is checked: any signed-in browser session of the person may do it. An administrator who acts as another user may create owner grants for that user (between that user's own Workers), and nothing else.
- Each grant records its **authority**. `owner`: both Workers belonged to the same owner when it was decided, and it works only while they still do. `admin`: an administrator decided it (always the case between different owners), and it works only while that administrator is an active administrator.
- Both Workers must be approved. A thin Worker cannot be a source.
- The person who created a grant can revoke it while they own one of the Workers or are an administrator, and also after losing the administrator role.

## Identity, honestly

Every source session is shown with how the Hub knows it.

| Shown as | What it means |
| --- | --- |
| **Verified** | The grant is tied to one prepared terminal: the Worker proves the calling process by the kernel and the Hub issues a lease of 30 seconds for that one terminal ([Verified](#verified-a-grant-tied-to-one-terminal)). |
| **Claimed** | The session is a **name reported by its Worker**, taken from the pane of the calling process. Nothing verifies it further. |

Plan for what Claimed means:

- **Any program that runs as the Worker's OS user on that host can use a Claimed grant.** Treat a grant from a Claimed session as a grant to the whole account of the source Worker, and keep untrusted work on other Workers or accounts.
- A session name can come back as another terminal. The Hub deletes grants when it sees the session end, be renamed or stop being shared (see [What ends a grant](#what-ends-or-suspends-a-grant)).

## The Access page

**Access** (`/access`) is in the navigation of every signed-in user. An administrator sees everything. Other users see the Workers they own and the pairs that have one of their own Workers at either end; a session of another owner appears as "a session of <owner>", not by its name, and no link, count or preview is shown for an end you may not see. The addresses of earlier releases lead to their section: `/access/grants` to **Grants**, `/access/why` to **Why?**, `/access/control` to **Workers**.

```text
 Access                                                                              [ + Add access ]
 Who may use the sessions of which Worker. People and API keys: the switch of each Worker.
 A session reaches another Worker only through a grant. Nothing crosses Workers until someone decides it.

 Workers     Worker   Owner  Shares        People and API keys       Grants that reach it   Its grants
             work     dana   6 sessions    [x] may use its sessions  1                      3
             linux-pc dana   0 sessions !  [x] may use its sessions  none !                 none
 Grants      From | To | Access | State | Until, with Why?, Edit, Revoke (and Tie on a Verified row)
 Who reaches what   the matrix, read-only
 Why?               Source [ session ]   Target [ Worker or session ]   [ Check ]
```

| Section | What it answers |
| --- | --- |
| **Workers** | One row per Worker: its owner, how many sessions it shares now (or "unknown" while it is offline), the switch **People and API keys**, how many grants reach it and how many it holds. Warnings name what blocks: a Worker that shares no session ("no session of another Worker can read or type on it until it shares one", with a link to its sharing), a Worker no grant reaches (with **Add access**). Only an administrator can change the switch; everyone else sees it read-only. |
| **Grants** | Every grant you may see: **From** (with Claimed or Verified), **To**, **Access** (the level and the boxes that are on), **State** (active, expired, suspended, and what is in effect now, for example "reaches 0 sessions now") and **Until**. **Details** shows who it stands on, the note and (administrators) the history; a converted row says "imported from Minion control" and, between owners, "stands on <person>'s administrator role". A filter narrows the list by session, Worker or owner, and a tick shows suspended or expired grants. This is where grants are added, changed, tied, approved and revoked. |
| **Who reaches what** (the matrix) | Which session reaches which session on another Worker **right now**, and which layer blocks a pair: `V`, `M` or `C`, `⊘` with the layer, Claimed or Verified. Read-only. A cell you may see at both ends opens **Why?** for that pair. |
| **Why?** | One source session and a target that is a session **or a whole Worker**. It names **every** blocker, not only the first (for example both "no grant covers this Worker" and "the Worker shares no session"), every grant that covers the pair with what it gives by itself (so you see which grants keep access alive after one is revoked), and a note where a right needs no shared session (Install apps works on the Worker itself). "Shares no session" is said only when the Hub knows it; for an offline Worker it says "unknown". |

The matrix and **Why?** are a snapshot computed by the same code that decides; nothing decides from them. Preview-only is always "unknown" there, because the target Worker decides it.

## Step by step

### Let one session read another

1. Open **Access** and press **Add access**.
2. **From**: **One session** and pick it (sessions are grouped by Worker), or **Every shared session on a Worker** and pick the Worker. As an owner you choose among your own Workers; administrators also have **Everyone**.
3. **To**: **Choose sessions** and pick one or several (grouped by Worker), or **Every shared session on** and tick one or several Workers ("includes sessions they share later").
4. **Access**: **View**, **Message** or **Control**, and under it the boxes, all off. **Until**: no end, 7 days or 30 days. A note is optional.
5. The form says in one sentence what will be saved, for example "wb-3 on work can control every shared session of linux-pc", and warns before you save: "linux-pc shares no session now. The grant is saved and reaches nothing until linux-pc shares a session." Press **Add access** once. A choice the Hub refuses is named in the form, which keeps what you chose.

The target Worker must share the target session ([pairing and sharing](pairing.md)); a grant does not change sharing.

### Let session A control Worker B, or all my Workers

**Add access**; From: **One session**, A; To: **Every shared session on**, tick B; **Control**; **Add access**. One row.

For "A may control all my Workers", tick every Worker under **To**: one row per Worker, saved together or not at all. A Worker you add later needs one more grant. For "every session of my workspace may control B, also sessions started later", choose From **Every shared session on** your workspace Worker.

### Let one agent prompt another

The same, with level **Message**. The source session can then read the target and send it a prompt:

```sh
minion send_text --target <worker-id>:reviewer --text 'Please review the open branch.' --submit
```

`--submit` is required with a Message grant; without it the call is refused with `invalid_argument`. The text goes to an AI agent pane only. What the agent does with the prompt is the agent's decision: grant Message only to a session whose prompts the target may act on.

### Give Control between users (administrator)

1. Sign in as an administrator and press **Access > Add access**.
2. Choose the source session on one user's Worker and the target on the other user's Worker.
3. Choose **Control** and under **Until** prefer 7 days or 30 days over "no end": a Claimed source is in fact the whole account of the source Worker.
4. **Add access**.

### Let a coordinator use the pipe (administrator)

A session that sends to other agents over [the pipe](pipe.md) without a call key needs a Control grant from that one session with the box **Pipe**: **Add access**, From **One session**, To the target sessions or Workers, **Control**, tick **Pipe**, **Add access**. The box is not offered for Every shared session, Everyone or a Verified grant.

### Share one resource with everyone (administrator)

**From Everyone, To the shared session, Control, Add access.** Every shared session on every other eligible Worker can then control that session; with the boxes off, none of them gets file or install permission. A session that is not shared never matches Everyone, and a grant never reaches the caller's own Worker. The owner of either Worker sees the grant and can revoke it.

### Only from this terminal

Tick **only from the prepared terminal running now (Verified)** on **Add access**. When that terminal ends, the row says "This grant works only from one terminal, which is not running. Tie it to the terminal running now, or revoke it." Press **Tie to the terminal running now**, or **Tie all N grants of &lt;session&gt;**.

### Change or revoke

On **Grants**, each row has **Edit** (the level, the boxes, the expiry and the note, then **Save**) and **Revoke**. A change is made for the revision you looked at: if someone else changed the grant meanwhile, the page says so and shows the current state. A revoked grant is gone; to give the access back, add it again. **Why?** shows which other grants still cover the pair after a revoke.

### Mark a command shell

A Worker refuses typed input into a pane that runs a plain shell (`shell_pane`) unless the caller sets `force`: an agent should not type into a shell by accident. When a session really drives a shell on another Worker (a "command shell"), the owner can say so once instead of the caller forcing every call.

1. On **Grants**, the grant must be **Control** and name **one** target session (not every shared session of a Worker).
2. Press **Mark as command shell** on its row. The row then shows **Command shell**: typing there from the source session is allowed without force.

Who may mark or unmark: the same people who may change the level of the grant. `grant_set` takes `"command_shell": true` or `false`; without the member a change keeps the flag, and a level below Control clears it. What it changes, and nothing else:

- A `send_text` or `send_keys` from the source session into exactly that target session is a normal write: the Worker skips the `shell_pane` guard and the result is not marked `forced`. Every other guard stays.
- Any other caller, any other session, and every local caller on the target Worker still get `shell_pane` and still need `force`.
- The Hub decides it on every call from the grant as stored then. The audit event of such a write has the detail `command_shell=<grant id>`.
- The target Worker must know the flag; an older Worker ignores it and refuses with `shell_pane` as before.

Trade-off in plain words: a command shell lets the source session run any command in that shell without a second "are you sure". Mark only a shell you would let that session use anyway, and prefer an end date.

### Let the Claude desktop app reach sessions

The [Claude desktop app](claude-desktop.md) is a Worker of its own (`<computer>-claude`), and its sessions are the app's connections. Give it a grant like any Worker: **From** "Every shared session on a Worker" = the app's Worker, **To** the sessions it may use. Its sessions are Claimed, and what a tool reads goes to Anthropic with the conversation.

### Find out why a call is refused

1. On **Access > Why?**, pick the source session and the target (a session or a whole Worker), **Check**. Or open **Why?** from a grant row or a matrix cell.
2. Read every failing check:

| Check | Typical failure | What to do |
| --- | --- | --- |
| Grant | "no grant covers this Worker for wb-3 (wb-3 holds no grant at all)" | **Add access**, or check the session name: the target Worker may not list a session of that name now. |
| Sharing | "linux-pc shares no session: a grant would reach nothing" | Share the session on the target Worker. |
| Authority | "the administrator this grant stands on is no longer an active administrator", or a Worker changed owner | An administrator approves it again, or makes a new grant. |
| Time | suspended, or expired | Approve it (administrator), or add a new grant. |
| Workers | a Worker is offline or waits for approval | Start or approve the Worker. |

A line under the checks says when **People and API keys** is on for the target: that switch is about people and keys, not about the calling session.

What the calling session sees: a session that holds no grant for another Worker gets `forbidden` "this session holds no grant for another Worker; a person adds one in the Hub under Access"; a target it does not reach answers `not_found` (the Hub does not say whether it exists); a write beyond the level is refused with `forbidden`; heavy polling can be answered `rate_limited`. A person or an API key on a Worker whose **People and API keys** switch is off holds nothing on its sessions: a call on one of them answers `not_found`, as for a session that does not exist (the Hub does not say which); a refusal that reaches the Router for the Worker names the switch and says that only sessions with a grant reach it.

## What ends or suspends a grant

| Event | Effect |
| --- | --- |
| The source or target session ends, is renamed or stops being shared | Grants that name that session are deleted (a grant tied to a terminal too). A wildcard target ("every shared session") stays. A session that comes back under the same name starts without grants: the Hub tells a new terminal by when it first saw the name and, from Workers 0.23.0 on tmux hosts that report an instance id, by the session's instance. A Worker that reports no instance id (older Workers, macOS, psmux, ConPTY) is judged by the name: a session recreated under its name while the Worker was offline, or before the first snapshot after a Hub restart, keeps the grants of the old one. |
| A Worker is removed | Every grant that touches it is deleted. |
| A Worker changes owner | Every grant that touches it is deleted, in the same transaction. |
| The enrollment key of a Worker changes | Every grant tied to a terminal of that Worker is deleted. |
| The administrator an `admin` grant stands on loses the role or is deactivated | The grant is **suspended** at once. It stays suspended when the role comes back. |
| The expiry passes | The grant stops working at once and is shown as expired; the Hub deletes it 30 days later. |
| Revoke | The grant is deleted. A running call ends within 30 seconds; a write that was already admitted keeps its outcome. |

**Re-approval.** A suspended grant gives no access and cannot be changed. An administrator shows suspended grants on **Grants** and presses **Approve** on the row. That administrator becomes the person the grant stands on. A grant that should not come back is revoked instead.

Create, change, tie, approve and revoke are recorded in the audit log (`grant.create`, `grant.update`, `grant.bind`, `grant.unbind`, `grant.approve`, `grant_revoke`) with the grant id, the source session and the target, refusals included. A grant the system ends (a Worker changed owner or key, or was removed) is recorded as `grant.end` with its cause.

## Use a grant from the source session

Run the commands **inside the source session** on the source Worker, **without** `MINION_HUB_URL`. The local command line sends the session's `$TMUX_PANE` to the local Worker, which names the session to the Hub and forwards the request on its own connection. No API key is involved.

```sh
minion workers_list                                   # the Workers this session may reach, with their ids
minion sessions_list --hub-worker <worker-id>         # the sessions it reaches on one of them
minion session_snapshot --target <worker-id>:x        # read a screen (View)
minion send_text --target <worker-id>:build --text 'make test' --submit   # Message: an agent pane only; Control: any pane
minion pipe_send --target <worker-id>:build --text 'status?'              # only with the Pipe box
```

- Name other Workers by their **id** (a UUIDv7) in `--target` and `--hub-worker`; without a Hub URL a Worker name is refused. `workers_list` prints the ids.
- `sessions_list` shows only the sessions the calling session may read, not everything the target Worker shares.
- File and app operations (`minion files ls|pull|push`, `minion apps install|status`) are forwarded the same way when the grant has the box ([File transfer](file-transfer.md), [Installing Android apps](android-apps.md)).
- A write whose connection to the Hub ends before the answer is reported with the outcome `unknown` and the warning `hub_call_lost`: it may have been applied. Repeat it on purpose with the same `--request-id`.
- With `MINION_HUB_URL` set, the commands go to the Hub with your API key, and grants play no part.
- For an agent, register `minion mcp` in the source session: `claude mcp add minion-control -- minion mcp --allow-writes`. The writes are offered only with `--allow-writes`; the `workers_list` tool gives the agent the Worker ids.

## The operations

All of them are Hub operations: `POST https://<hub>/api/v1/ops/<name>` with JSON arguments; the ones that only read also answer `GET`. The examples use this helper, which keeps the API key out of every argument list ([API keys and MCP](api-keys-and-mcp.md#use-a-key)):

```sh
hubop() {   # hubop <operation> '<json arguments>'
  IFS= read -r api_key < "$MINION_API_KEY_FILE"
  printf 'Authorization: Bearer %s\n' "$api_key" |
    curl -sS --header @- "https://hub.example.com/api/v1/ops/$1" \
      -H 'Content-Type: application/json' -d "$2"
  unset api_key
}
```

| Operation | Who | Example |
| --- | --- | --- |
| `grant_list` | An owner: the grants that touch their Workers. An administrator: all. `worker_id` narrows the list. A grant reports `pipe` and `converted_from` (`master` for a converted grant). | `hubop grant_list '{}'` |
| `grant_set` | Browser session only. Creates grants in one step, or with `id` and `if_revision` changes level, boxes, expiry and note. `source_scope` is `session` (default), `worker` or `everyone`; `targets` lists several targets, one grant each, all or none (answer: `created_ids`). `pipe` (administrators; an absent member keeps the stored box) and, on a create, `verified` (tied to the prepared terminal its Worker reports now, or refused). | body: `{"request_id":"<new UUIDv7>","source_scope":"session","source_worker_id":"<id>","source_session":"wb-4","targets":[{"worker_id":"<id>"}],"level":"control","pipe":true}` |
| `grant_bind` | Browser session only, the owner of both Workers or an administrator. Ties a grant to the terminal running now (`"bind":true`) or unties it; `grants` (a list of `id` and `if_revision`) ties or unties several grants of one source session together. | body: `{"request_id":"<new UUIDv7>","grants":[{"id":"<grant-id>","if_revision":3}],"bind":true}` |
| `grant_revoke` | Owner of a Worker it touches, administrator, API key with `operate` on one of the Workers. | `hubop grant_revoke '{"request_id":"<new UUIDv7>","id":"<grant-id>","if_revision":4}'` |
| `grant_approve` | Administrator, browser session only. Lifts a suspension; the grant then stands on that administrator. | body: `{"request_id":"<new UUIDv7>","id":"<grant-id>","if_revision":4}` |
| `access_matrix` | Every signed-in user and Hub-wide keys: what they may see. `worker_id` keeps the pairs with that Worker at either end. | `hubop access_matrix '{}'` |
| `access_explain` | The same; the caller must see both ends (an administrator, or the owner of both Workers), otherwise `not_found`. Leave `target_session` out to ask about a whole Worker. | `hubop access_explain '{"source_worker_id":"<id>","source_session":"wb-4","target_worker_id":"<id>"}'` |

- `grant_set`, `grant_bind` and `grant_approve` answer an API key with `forbidden`: use the **Access** page, which sends exactly these bodies from your browser session. Leave `target_session` out for "every shared session"; leave `expires_at` out for no end. The source and the target of an existing grant cannot be changed: revoke it and add another.
- Levels are `view`, `message` and `control`. `expires_at` is UTC with milliseconds.
- A change with a stale `if_revision`, and a second grant for the same source and target, answer `conflict`.
- `access_matrix` returns `as_of`, `sources`, `targets`, `cells` and `grants`; a cell has `granted`, `in_effect`, `via` (the grant that wins the pair) and `blocked_by` (`suspended`, `expired`, `authority`, `worker_pending`, `not_shared`, `worker_offline`); `grants` (v0.34.1) is what each grant the caller may see gives by itself: `in_effect`, `covered` and `reached` target sessions, or `blocked_by`. `access_explain` returns `in_effect`, `via`, the `checks` (each with `id`, `state` `pass`, `fail`, `skip` or `unknown`, and `text`; every failing check is reported) and `grants`, every grant that covers the pair.
- `control_set_worker` with `user_managed` sets the switch **People and API keys** (administrators). `control_list` lists it.

**The operations of master sessions and session control** (`control_set_master`, `control_set_accept`, `control_set_bound_master`, `control_check`, `session_control_list`, `session_control_set`) are removed since v0.34.1: the Hub answers `unsupported_op`. Use `grant_set`, `grant_bind` and `access_explain`. `control_set_worker` refuses members it does not declare, so a client that still sends `accept_all` gets `invalid_argument`; `control_list` lists only the switch.

## Upgrading to v0.34.0: master sessions become grants

The Hub of v0.34.0 converts the stored settings of **Minion control** into grants at its first start, in one transaction, before it opens any endpoint. Only the Hub changes: Workers, the access map they receive and signed calls stay as they are, and older Workers keep working.

| Before | After |
| --- | --- |
| A master session by name on Worker A | One grant per Worker that accepted it: From that session, To every shared session of that Worker (or exactly the sessions an acceptance named), **Control**, the **Pipe** box on |
| A session-bound master (Verified) | The same grants, **tied** to the nominated terminal, without the Pipe box |
| "Accepts control from: All Workers" | One grant per master session that existed at the upgrade. Nothing is implied for master sessions or Workers that come later: a new reach is a new grant |
| An acceptance limited to some sessions, an acceptance that allows nothing | Grants to exactly those sessions; no grant |
| The file and app boxes of an acceptance | The boxes of the converted grants, exactly where they gave that master the action before |
| The "limited" master of a 0.8 grant | Grants to exactly the targets the limit left (a limit that named the master's own Worker is dropped: the local socket joins those sessions) |
| A master whose owner was neither an administrator nor the owner of the target (it gave nothing) | A **suspended** grant (`converted_owner_rule`): visible, it gives nothing until an administrator approves or revokes it |
| **People and API keys** (user-managed) | Unchanged, on the Access page |
| Session control (0.8) | Nothing of its own: it was already master sessions |

A converted grant has no end date. Between two Workers of one owner it has the authority `owner`; between owners `admin`, standing on **the owner of the calling Worker**, whose administrator role carried that reach before. Its id is computed from its pair, and the audit log has one `grant.create` row per converted grant (actor `system`, detail `converted_from=master` with who nominated and who accepted, and when), one `access.convert_drop` row per setting not carried over, and one `access.convert` summary.

**What owners and administrators check after upgrading:**

- **Access > Grants**: the rows "imported from Minion control". Revoke what is no longer wanted; set an end date where one fits. One revoke ends one pair (removing an acceptance used to end every master of a Worker in one step).
- **Suspended** rows with the cause `converted_owner_rule`: an administrator approves (the grant then stands on that administrator) or revokes them.
- Verified coordinators: after the next restart of their terminal, **Tie all N grants of &lt;session&gt;** once.
- The **Workers** section: a Worker that shares no session, and a Worker no grant reaches, are marked.
- Agents and scripts that called `control_set_master` or `control_set_accept` got `conflict` in v0.34.0 and get `unsupported_op` since v0.34.1: use `grant_set` in the browser.

**The check before the commit.** The conversion compares, for every former master, what it reached under the old rules with what its grants reach, and builds the access map of every Worker to prove that it fits. On any difference it commits nothing. In v0.34.0 the Hub then kept running on the old rules; `MINION_ACCESS_CONVERSION=defer` kept a database on them on purpose.

**v0.34.1 drops the tables of Minion control.** Its migration 0054 drops the master sessions, the acceptances, "accepts control from all Workers" and the session-bound nominations, and runs only on a database that carries the marker of the conversion. A database that skipped v0.34.0 (or whose conversion never committed) is converted first at the start of v0.34.1, with the same code and check. When the check fails, v0.34.1 commits nothing, keeps the old tables, logs the differences and **does not start**: v0.34.0 can still run that database on the old rules while the differences are fixed. `MINION_ACCESS_CONVERSION=defer` likewise stops v0.34.1 on a database that is not converted, and has no effect on one that is. A new database is marked converted when it opens.

**There is no way back.** A converted database never returns to the old rules: a revoke stays final, and mistakes are fixed forward by editing, suspending or revoking grants. A backup from before the conversion can be restored into v0.34.0 or later: it is converted again to the same grant ids at the next start, and the withdrawal list deletes again every converted grant that was revoked. Restoring such a backup into a release **older than v0.34.0** after a converted grant was revoked is not supported: the older release would serve the old master again ([backup and restore](backup-restore.md)).

**Differences from before, by design:** nothing is implied for the future (a master session nominated later, a session recreated under a master's name, a Worker enrolled later); an `admin` grant is suspended when the person it stands on stops being an administrator and does not come back by itself; broad reach can no longer be created with an administrator API key, only by a person in the browser; the owner of a Worker sees every grant that touches it and can revoke it; a former master limited to some sessions of a Worker now also lists that Worker; a converted grant to a named session counts only for terminals first seen before the earlier of the nomination and the acceptance; and a master that also has a call key is decided by the key for targets its pipe grants do not cover.

## Limits and what is not protected

- **A Claimed source is a name.** See [Identity, honestly](#identity-honestly): the unit of trust is the OS account of the source Worker.
- **Sessions on the same Worker are not separated.** No grant is needed and none can restrict them.
- **The Hub and its administrators are trusted.** A compromised Hub or administrator account can decide any access.
- **A prompt is not a command, and not harmless either.** With Message the receiving agent may act on a prompt with its own tools and permissions.
- **The matrix can be mixed for a moment.** It is read in several steps, not one transaction, and it does not know pending share changes or preview-only. A call is always decided fresh, whatever the matrix showed.
- **The target Worker does not learn which session called.** The Hub's audit names the calling session and the grant for writes.
- **Call limits.** Forwarded requests share the source Worker's call streams with the pipe (8 in flight, 16 open streams per Worker).

See also [security](../security.md#worker-isolation-one-compromised-worker-does-not-reach-the-others).
