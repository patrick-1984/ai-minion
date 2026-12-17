# API keys, the command line against a Hub, and MCP

Back to the [README](../../README.md).

Everything the web UI does is an **operation** of the Hub's REST API, and the `minion` command line and the MCP server call the same operations. A caller proves who it is with an **API key** that is limited to chosen users, Workers or sessions and to chosen actions. A person at the command line of their own computer can instead sign in with [`minion login`](#sign-in-the-command-line-minion-login).

[RDP desktops](rdp.md) use the signed-in administrator’s browser for connection management and explicit per-desktop grants for local Workers. A Hub API key cannot substitute for either.

## Create an API key

Keys are created **only in the web UI**, by a signed-in person: open **API keys**, give the key a name, choose what it may reach and do, and how long it is valid. A key can never create another key, so there is no command line way to create the first one or any other; the one exception is the login key that the Hub makes when a person signs a command line in with [`minion login`](#sign-in-the-command-line-minion-login). The key is shown once; copy it then.

Without a choice of lifetime the key lives 90 days.

- **Resources** are what the key may touch: `{"kind":"worker","worker_id":"..."}`, `{"kind":"session","worker_id":"...","session_name":"..."}`, `{"kind":"user","user_id":"..."}` or `{"kind":"everything"}` (not combined with others). A user can grant only resources they own; `everything` is for administrators.
- A session resource names a session **by name** on that Worker, not one particular run of it: a key for Worker `build` and session `minion-3` keeps its actions on any later session (or conversation) that uses the name `minion-3` there, also after the first one ended. To end that reach, revoke the key before the name is used again.
- **Actions**: `read` (lists, snapshots, captures, pipe turns), `operate` (type, keys, tasks, create sessions, and `share_set`, which changes what the Hub may see), `message` (send messages to agent sessions through the pipe, nothing else) and `manage` (administration; administrators only, and only on an `everything` resource: a key limited to chosen users, Workers or sessions cannot hold it. Keys stored before this rule that combine `manage` with a narrow scope are refused every account operation). A key holds the chosen actions on every listed resource.
- **`app_install`** (from v0.25.0) installs apps on an Android Worker from its Minion files folder (`app_install`, `app_install_status`, [Installing Android apps](android-apps.md)). A key holds it **only when its scope names it**: a key with `everything`, a wildcard or the file actions has none, and `operate` does not imply it. Give it to a key only when that program has to install software on the device. On an ordinary device Android may still ask a person to confirm an install (not an update of an app Minion installed); a dedicated device with the Minion controller never asks. The same action covers the package operations of a dedicated device (`device_packages`, [Dedicated Android devices](android-dedicated-devices.md#package-operations)). **Create an automation key for this Worker** on an Android Worker's page makes a key for that Worker only with view, file list and pull, file push and `app_install`.
- **Expiry**: a key with no lifetime chosen expires after **90 days**. A key that never expires ("Never" in the UI) can be created by an administrator only. A key is also **revoked when its owner's password is reset or changed** (the administrator can keep the keys of a reset with `--keep-api-keys`, or the checkbox in the UI; a change by the user always revokes them), and it stops working while its owner has no effective role (for example after the IdP removed every IdP role); it works again when a role returns. A key creation that was started before such a password change is refused: sign in again and repeat it. **Bound Worker**: the form's "Call key for a Worker" binds a key to one of your Workers; it is accepted only on that Worker's own call streams and refused on REST.
- The key (`mn_...`) is shown **once**. Only a hint (its first characters) is kept; the API keys page shows hints, scope and expiry, never the key. Revoke a key at once on the API keys page.

Give a program the least it needs: a monitoring script needs `read`; an agent that only has to talk to other agents needs `message`; typing into sessions or changing sharing needs `operate`.

### Keys, session grants and the control operations

A key's scope and a **session grant** are different things. A key says what its *holder* may do through the Hub API. A grant says that one *session* may reach a session on another Worker at a level (View, Message, Control), with no key at all ([AI agents](agents.md#grants-one-session-reaches-another)). The three levels are not key actions and cannot be put into a key.

| Operation | With an API key | Notes |
|---|---|---|
| `grant_set` (create a grant, or change its level, boxes, expiry or note) | never | Needs a person signed in at a browser. Every key, whatever its actions, is answered `forbidden` "this operation is available only to a signed-in browser session". A program that holds a key cannot enlarge the reach of any session. |
| `grant_bind` (tie a grant to the terminal running now, or untie it) | never | A person at a browser, for the same reason. |
| `grant_approve` (lift a suspension) | never | An administrator at a browser, for the same reason. |
| `grant_list` | yes, with `operate` | Decided on the key owner's user: an owner's key lists the grants that touch that owner's Workers, an administrator's key lists all. |
| `grant_revoke` | yes, with `operate` | Decided on the grant's source Worker, or on its target Worker when the key's owner owns only the target. Revoking only narrows access, so a key may do it; it takes effect at once. `if_revision` names the grant as you looked at it. |
| `access_matrix`, `access_explain` | yes, with `read` | Who reaches what, and why one pair is allowed or blocked. An administrator sees every Worker, others their own. |
| `control_list`, `control_set_worker` | only with `manage` | The switch "People and API keys" of a Worker (user-managed): an administrator's key on an `everything` resource. |
| `control_set_master`, `control_set_bound_master`, `control_set_accept`, `control_check` | refused | Since v0.34.0 master sessions are grants ([what became of them](minion-control.md)): on a converted Hub these answer `conflict` with a pointer to `grant_set` or `access_explain`, also for an administrator's key. A key can never create broad reach. |

None of these is forwarded by a Worker: a session, with or without a grant, cannot call them from its Worker. An agent in a session learns what it reaches from `workers_list` and `sessions_list`.

## Let a Worker call other Workers

A Worker, and the local `minion` commands and local MCP server on its host, reach their own Worker with no key. To pipe to a session on **another** Worker (`pipe_send`, `pipe_read`, `pipe_wait` with a target there), the sending Worker needs a **call key**: an ordinary API key that you create in the browser **bound to that Worker**, with a scope naming only the target Workers or sessions and the actions you accept (`message` to send, `read` to read replies). The key owner's own permissions still bound it.

1. In the web UI open **API keys**. Under "What the key may reach" tick the target Worker (the receiver) and, to narrow it to one session, type the session name under "Only one session". Under "What the key may do" tick `Message` (and `Read` to read replies).
2. Under **Call key for a Worker** choose the *sending* Worker. Create the key and copy it; it is shown once.
3. On the sending Worker's host save it as the only line of a file only that user can read, and point the setting at it:

```sh
printf '%s' 'mn_...' > ~/.config/minion-call-key && chmod 0600 ~/.config/minion-call-key
minion worker config set call_api_key_file ~/.config/minion-call-key   # then restart the Worker
```

- `call_api_key_file` (flag `--call-api-key-path`, environment `MINION_CALL_API_KEY_PATH`) is a path, not the key. The file must be a regular file owned by the Worker's user, closed to group and others, not a symbolic link, with the key as its only line. It is **read again on every call**: to rotate, write the new key into the file (and revoke the old one); no restart is needed. If the file cannot be used, the call fails with an error that names the path and never the key.
- The key works only on that Worker's own connection to the Hub (a bound key is refused on REST) and never reaches further than its scope.
- The receiving Worker must also accept the sender: its local setting `pipe_accept_from` is `none` by default ([the pipe](pipe.md#agent-to-agent-the-call-key-and-pipe_accept_from)). The Hub tells the receiver who sent the message: for a bound key, the bound Worker is the sender and its owner is the sender's owner, whoever owns the key.
- Anyone who can read the call key file can act as that Worker towards the targets in its scope. Keep it where only the Worker's user can read it, and give it the smallest scope.

## Sign in the command line: `minion login`

To use a Hub from the command line of your own computer, sign in instead of making a key by hand:

```sh
minion login --server https://hub.example.com
minion workers_list
```

- The command shows an address, a code and the QR code of the address, and waits; it says how long the code is valid (at most 15 minutes). When the Hub's identity provider allows the device sign-in for the Hub's application ([OIDC](oidc.md#workers-that-register-themselves) says how), the address is the provider's device page: open it on any device, enter the code and sign in there. Otherwise, and on a Hub with local accounts only, it is a Hub page, `/login/cli/<id>`: open it in a browser that is signed in to the Hub (or sign in there first), check the device name and address it shows, type the code and choose **Sign in this command line**; **Not mine** ends the sign-in. Beside the provider's device page the command also shows that Hub page and its code in one line, for a person with a local Hub account: whichever sign-in completes first signs the command line in, so nobody waits for the device sign-in to time out. When the device sign-in fails while the command waits, it changes to the Hub page by itself. The page keeps the same code then. A Hub with several identity providers asks first which one to use, or the Hub page (**Hub account**) for a local Hub account; without a terminal to ask on, the command uses the Hub page.
- The Hub decides as at its browser login: a person whom the browser login would refuse (no role that gives access, a deactivated account) gets no key. The settings of Worker registration play no part, so `minion login` works also where Workers may not register themselves.
- The Hub then gives this command line a **login key**: an API key of yours with your own rights, named after this computer (its host name), with no expiry. It is never shown: the command writes it with the Hub's address into a private file in your configuration directory (`minion/login.json`, on Linux `~/.config/minion/login.json`; mode 0600) and names the file. A login key is an API key: what no key may do (such as `grant_set`, above), it may not do either.
- Every command and `minion mcp` then use that Hub and key whenever no Hub address (`--hub-url`, `MINION_HUB_URL`, `hub_url`) and no `MINION_API_KEY_FILE` is set, also in a session on a Worker of this computer, where they would otherwise act on the local Worker. A Hub address or a key file that is set wins over the sign-in.
- The sign-in lasts until `minion logout`, which revokes the key at the Hub and deletes the file, or until the key is revoked on the **API keys** page, which lists it as a signed-in command line with its device. Apart from its lifetime, the rules of **Expiry** above hold for it as for every key. When the Hub no longer accepts the key (it was revoked, or your account has no access at the moment, in which case the key works again once access is back), `minion logout` says that the Hub did not confirm the revocation and keeps the file, so that you can run it again once your access is back, or delete the file if the key is listed as revoked. A sign-in on another computer never ends this one; `minion login` again on this computer signs out the key of its own file and keeps the new one.
- Verified TLS is required: an `https://` address and a certificate that the system trusts, a private CA (`--hub-ca-file`) or a TLS key pin (`--hub-tls-pin`, or one saved for that Hub, [below](#use-a-key)); `--hub-insecure` is refused. A Hub older than v0.29.0 does not offer the sign-in: the command says so, and a key file works as before.
- Whoever can read the file can act as you on that Hub. Run `minion logout` on a computer you stop using, or revoke its key on the API keys page.

## Use a key

Put the key in a file that holds nothing else, readable only by you:

```sh
printf '%s' 'mn_...' > ~/.config/minion-api-key
chmod 0600 ~/.config/minion-api-key
```

The key is read **only from that file**: there is no flag and no plain environment variable for it. The file must be a regular file owned by you that group and others cannot access, and not a symbolic link. Then:

```sh
export MINION_HUB_URL=https://hub.example.com
export MINION_API_KEY_FILE=$HOME/.config/minion-api-key

minion workers_list
minion sessions_list --hub-worker <worker-id>
minion session_snapshot --target <worker-id>:<session>
```

- With `MINION_HUB_URL` and `MINION_API_KEY_FILE` set (or `--hub-url`), every command goes to that Hub and **never to the local Worker**; a failure to reach the Hub is an error, never a silent fallback to the local Worker or another Hub. The client follows no redirect (the key goes to the configured address and nowhere else), retries nothing and never sends a write twice. The Hub's certificate is verified against the system roots unless you give a private CA.
- A Hub with a private CA: `--hub-ca-file` (or `MINION_HUB_CA`). `--hub-insecure` skips the certificate check for this client only and warns.
- When the certificate check fails, the error names the reason (unknown authority, expired, wrong host) and prints the **TLS key pin** of the certificate the client saw (`sha256//<base64>`). To trust exactly that key, compare it with the `TLS key pin:` line of `minion hub identity --words` on the Hub host and give it as `--hub-tls-pin` (`MINION_HUB_TLS_PIN`, `hub_tls_pin`; several pins separated by `;`). A pin replaces the certificate check; a different key is a hard error that shows both values. In a terminal the command may offer to trust the key: type the exact pin to save it to the client config for that Hub's origin (`hub_tls_pins`, one entry per `scheme://host:port`: a pin saved this way is used for every URL of that origin, never for another `--hub-url`, and trusting another Hub keeps it); anything else stops. With a pin or a CA file set, a plain `http://` Hub URL is refused, also on loopback: the API key is never sent without the check. Without a pin, an API key sent through a proxy that ends TLS is not protected from that proxy ([security](../security.md#what-is-protected-against-a-proxy-that-turns-malicious)).
- Operations whose arguments name no Worker (`sessions_list`, `session_create`) need `--hub-worker <id>` (or `MINION_HUB_WORKER`): the **id** (a UUIDv7, as `workers_list` prints it; a name is refused).
- A write (`send_text`, `send_keys`, `pipe_send`, ...) has a request id, by default a new one, and a repeat of the same id within 10 minutes is answered from the Worker's cache and never delivers twice. If the connection breaks after the request may have gone out the result is **unknown** (exit status 4): do not repeat it blindly; repeat it with the same `--request-id`, or look at the session first.
- Without a Hub (`MINION_HUB_URL` unset and no sign-in of `minion login`) the same commands act on the local Worker through its local control socket. The Hub-only operations, the invitation, key and user commands among them, need a Hub.

The same operations over plain HTTP. Do not put the key on the `curl` command line (`-H "Authorization: Bearer $(cat ...)"` expands it into the argument list, which every local user can read in the process list). Give `curl` the header on standard input instead, with `--header @-`; the key goes through a pipe and is never an argument of any process:

```sh
IFS= read -r api_key < "$MINION_API_KEY_FILE"
printf 'Authorization: Bearer %s\n' "$api_key" |
  curl -sS --header @- \
    https://hub.example.com/api/v1/ops/workers_list \
    -H 'Content-Type: application/json' -d '{}'
unset api_key
```

`read` and `printf` are shell built-ins, so no process gets the key as an argument (an exported variable would be visible in the environment of child processes, so `api_key` is not exported; `unset` it afterwards). Use the key file as it is; do not make a second copy of the key in a header file. If you prefer a header file for `curl`, create it with mode 0600 in a private directory (`umask 077`), pass it as `--header @<file>` and delete it afterwards. It is a credential as much as the key file is. Reading the key through `minion` itself, as above, needs none of this.

Operations that only read also answer `GET` with the arguments in the query string; operations that change state are `POST` only.

## MCP: Minion as tools for an agent

`minion mcp` serves the operations as MCP tools on standard input and output, for Claude Code, Codex and other harnesses. Register it as a stdio server whose command is `minion mcp`, for example:

```sh
claude mcp add minion -- minion mcp
claude mcp add minion-hub \
  --env MINION_HUB_URL=https://hub.example.com \
  --env MINION_API_KEY_FILE=$HOME/.config/minion-api-key \
  -- minion mcp
```

```toml
# Codex: ~/.codex/config.toml
[mcp_servers.minion]
command = "minion"
args = ["mcp"]
```

Without a Hub the tools run on the **local Worker** through its control socket, so a Worker must be running for this user (`minion worker run`); with `MINION_HUB_URL` and `MINION_API_KEY_FILE` set, or after [`minion login`](#sign-in-the-command-line-minion-login) when no Hub address (`--hub-url`, `MINION_HUB_URL`, `hub_url`) and no `MINION_API_KEY_FILE` is set, they call that Hub with that key instead, and the Hub decides which sessions the key may use.

The Minion app plugin of the [Claude desktop app](claude-desktop.md) runs `minion mcp` in its own mode (set by its launcher): it always acts as the Worker of that app installation, never with an API key (`MINION_HUB_URL` and `MINION_API_KEY_FILE` are not used there) and never on the socket of your normal Worker.

### The default is read-only

The MCP server exposes only tools that **do not change anything**: listing sessions, snapshots, captures, reading pipe turns and `share_get`. The tools that change state (`session_create`, `send_text`, `send_keys`, `set_task`, `answer`, `pipe_send` and `share_set`) are not offered, not even listed as read-only, and a call to one is refused, unless you start the server with `--allow-writes` (or `MINION_MCP_ALLOW_WRITES=true`):

```sh
claude mcp add minion-rw -- minion mcp --allow-writes
```

Think before you do. A tool that can type into a session can make that session's agent run commands, and a model that can type into sessions can be talked into doing it by anything it reads. Terminal screens are sanitised on the Worker before they reach the model, but their meaning is still the session's. Prefer a Hub key with only the actions and the Workers the model needs, over writes on a Worker that serves all your sessions. See [security](../security.md).

**App installs.** `app_install` and `app_install_cancel` are write tools (only with `--allow-writes`, and subject to the standing allow rules below) and `app_install_status` (one job by `id`, a folder by `dir`) a read tool. All take the Android Worker's id in `worker_id`. `worker_logs` and `worker_resume_work` are offered as write tools because the Hub audits them, `worker_pause_state` as a read tool; Hub operations such as `worker_diag_status`, `worker_rights_get`, `worker_unattended_set` and `worker_app_update_set` are not MCP tools, use the CLI against the Hub. Through a Hub the key needs the action `app_install`. Without a Hub, in a session of a Worker, the local Worker sends the call to its Hub: it is allowed for a session whose Control grant has the box `apps_install`; any other caller is refused with a message that says how to get one ([Who may install](android-apps.md#who-may-install)).

The narrower way for Claude Code is a standing allow rule (`minion claude allow`): the write tools then exist only for the Workers and sessions you name, Claude Code runs them without a prompt, and the Hub audit names the rule. See [Using Minion from Claude Code without per-command prompts](claude-code-standing-allow.md).

### Sharing through MCP

`share_get` and `share_set` name the Worker that runs them in `worker_id`, which is required. Through a Hub (the normal case) use the id that `workers_list` prints. Against a local Worker the id has to be that Worker's own id; **an id of another Worker is refused** and changes nothing, and nothing is ever redirected to the local Worker. A model with `--allow-writes` can change what the Hub may see of a Worker, including making all of its sessions visible, so grant `share_set` as carefully as typing. A Worker can forbid it for everyone: start it with `--share-lock` ([pairing and sharing](pairing.md#choosing-what-the-hub-sees)).

### Pipe replies and trust

`pipe_read` and `pipe_wait` do not give a model the replies of a source its user has not trusted; see [the pipe](pipe.md).
