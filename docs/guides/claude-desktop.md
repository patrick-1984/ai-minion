# Claude desktop app (Cowork and Duet)

The Minion app plugin (`minion-app`) lets the Claude desktop app on Windows and macOS work with your Minion sessions: list the sessions of your Workers, read a session, and type into one (prompt an agent, answer a dialog, set a task). The app is a Minion Worker of its own, admitted, granted and removed like every other Worker.

```
Anthropic's cloud (Cowork, Duet)
        |  tool call
        v
Claude desktop app on your PC  --stdio-->  the plugin's launcher --> minion mcp
                                                 |  local socket of this app
                                                 v
                                           the app's Worker  --outbound WSS-->  your Minion Hub  -->  other Workers
```

- The desktop app starts the plugin's local server on your PC and passes the model's tool calls to it. Nothing on your PC or your network listens for the internet, and the Hub stays internal: the only connection is the Worker's own outbound connection to your Hub, as for every Worker.
- **Where it works.** A plugin's local server loads in Cowork (and the new Claude experience that merges chat and Cowork) when the session runs on your computer, through the desktop app while it is open, and in Claude Code. The classic chat ignores a plugin's local server. **Duet**: Anthropic documents that Duet uses your account's connectors and plugins on its own cloud computer; whether it calls a plugin's local server on your PC is not documented and is checked on your PC (see [Check it with Duet](#check-it-with-duet)).
- Claude Code (the app's Code tab, the terminal) keeps using the [minion-control plugin](agents.md); nothing changes there.

## Install

The plugin is `minion-app` in the marketplace `patrick-1984/marketplace`. It holds no program: at its first start on a PC it downloads the `minion` release archive of the Minion version it is pinned to from the GitHub release page and checks it against that release's `checksums.txt` (copied into the plugin after its cosign signature was verified). A download that does not match is refused and nothing runs. The program is kept in the state folder, so later starts need no network.

| # | Where | Step |
| --- | --- | --- |
| 1 | Claude app | **Customize > Plugins > Add > Add marketplace**: `patrick-1984/marketplace` (skip if it is there), then install **minion-app**. |
| 2 | Claude app | In Cowork on this computer: "Connect Minion to my Hub https://hub.example.com". Claude calls `minion_connect` once; allow the tool. The first start downloads the program (a few seconds). The answer shows a sign-in address and a code. |
| 3 | Any browser | Open the address (on any device), check that it shows the same code, and sign in with your account. The Hub runs this sign-in; the app never sees your password or a token. Without device sign-in at your identity provider, the address is a Hub page and there is no code. |
| 4 | Claude app | "Show the Minion status": signed in as your account, the Worker's name (`<computer>-claude`), a confirmation code, "waiting for approval". |
| 5 | Hub | **Registration requests**: an administrator approves the request (the row shows the same confirmation code). With a Hub account of your own you may approve your own request on the registration page that the status names, by typing the confirmation code. |
| 6 | Hub | **Access > Grants > Add grant**: **From** "Every shared session on a Worker" = the new Worker; **To** the sessions or Workers it may use; level View, Message or Control. |
| 7 | Claude app | "List my Minion sessions", "What is session build doing?", "Ask the agent in build to run the tests". |

Nothing else is installed: no terminal, no `PATH`, no second program, no file to edit. The Hub address is kept as `server` in the Worker's config file `~/.minion-claude-app/config.json` (`%USERPROFILE%\.minion-claude-app\config.json` on Windows); later starts need nothing: the Worker comes online when the app starts and goes offline about a minute after the app is closed. Where the app offers **Configure** for the plugin (Claude Code: `/plugin`, or `claude plugin install minion-app@patrick-1984 --config minion.hub_url=https://hub.example.com`), its option `hub_url` sets the address instead and wins over `minion_connect`.

- **Self-registration must be on at the Hub**, as for every Worker that joins without an invitation code ([adding a Worker](pairing.md)): a sign-in provider with a registration domain for your account, or local accounts for registration.
- **An internal Hub whose certificate this PC does not trust**: the status says `hub_not_verified`. An administrator reads the Hub's fingerprint (52 characters or six words) under **Administration > Hub identity**, or with `minion hub identity --words` on the Hub host ([Hub identity](hub-identity.md)); then "Connect Minion to https://hub.example.com with the fingerprint <...>": `minion_connect` keeps it as `hub_fingerprint` and only that Hub is accepted.
- **Several PCs or OS users** are several Workers: the Hub names them `<computer>-claude`, `<computer>-claude-2` and so on. Rename them in the Hub like any Worker.
- **Fallback install**: if the marketplace route refuses the plugin, **Customize > Plugins > Add > Upload plugin** with a zip of the plugin's folder (`app/` of patrick-1984/ai-minion-plugin at the release tag). An uploaded plugin does not update by itself: upload the zip of the next release.

## What the app can do

The plugin's server has ten tools:

| Tool | What it does |
| --- | --- |
| `minion_status` | Which Worker the tools act as, its Hub (shown without credentials), its state (no Hub address, starting, Hub not reachable, Hub not verified, sign in, waiting for approval, registration stopped, connected, Worker removed, settings changed), the sign-in address and code, the account and the confirmation code, the next step, the calling client and the session of this connection. Never a key, a token or a pairing code. |
| `minion_connect` | Once: keeps the Hub address (and, when the Hub's certificate cannot be verified, its fingerprint) and starts the app's Worker, which registers at that Hub; answers like `minion_status` |
| `workers_list` | The Workers this app's Worker reaches through its grants |
| `sessions_list` | The sessions of one of them (with its `worker_id`, required). The app's own connections are not listed here: `minion_status` names the calling one |
| `session_snapshot`, `session_capture` | Read a session's screen (cleaned by the target Worker, as always) |
| `send_text`, `send_keys`, `answer`, `set_task` | Prompt an agent, type, answer a dialog, set the task line |

- **The Hub decides every call** by the grants of the app's Worker: without a grant nothing is reachable; View reads, Message prompts agent sessions, Control allows the rest. The desktop app also asks you before a tool runs.
- **Typing is on.** Unlike the minion-control plugin of Claude Code, whose tools are read-only unless you approved standing rules, this plugin has its write tools from the start; your grants are the limit. Standing rules of `minion claude allow` on the same PC narrow its writes too (see [Claude Code without per-command prompts](claude-code-standing-allow.md)); in a packaged Windows app the user configuration folder may be redirected, so the plugin may not see rules a terminal wrote.
- **No new sessions.** The app works with existing sessions; `session_create` is not one of its tools.
- Until the Worker is connected and approved, and this conversation's connection is attached to it, every tool other than `minion_status` answers with the next step and sends nothing.

## Sessions of the app

The app's Worker lists one session per running server process of the plugin (one per app surface that uses it), named `app-` and 12 hex digits (for example `app-1a2b3c4d5e6f`), busy while a tool call runs and stable otherwise. A new process never gets the name of an earlier one. The desktop app does not tell a local server which conversation is calling, so the sessions are per process, not per conversation: if the app serves several chats (or Duet, Cowork tasks) from one process, they share one session and a grant from that session covers all of them. How the app maps chats and Duet to processes is recorded in the check below. They are shared, so they can be the source of a grant: a grant from **Every shared session on a Worker** = the app's Worker covers all of them, later ones included; a grant from one `app-...` session ends when the app restarts the plugin's server.

The plugin never sees the text of a conversation. A read of one of these sessions with a grant (the Hub's session page, `session_snapshot`, `session_capture` from another Worker) shows a short status card that the Worker writes: the session name and whether it is busy or idle. Nothing can be typed into them. The app's own tools do not list or read its sessions; that goes through the Hub and its grants like every other read.

## Differences from a normal Worker

## Differences from a normal Worker

- No update from the Hub: the plugin's update brings the newer Minion (the next start downloads and checks it). The Worker keeps its key and name.
- Online only while the Claude app is open.
- No usage figures, no pipe (inbox and reply), no file transfer, no app install, no new sessions.
- It runs no terminal: its sessions are the app's connections.

## Claude Code in the same app

A plugin of your account also reaches Claude Code (the Code tab) as a synced plugin. On a PC with the minion-control plugin, a Code-tab conversation then has two sets of Minion tools under two identities: minion-control's (your normal Worker) and this plugin's (the app's Worker). Each server process there is also listed as an `app-...` session. `minion_status` always says which identity its tools use.

## What leaves your network

Whatever a tool returns, such as the screen of a session you granted, goes to Anthropic's cloud and stays in the stored conversation. Text on a screen can try to steer the model (prompt injection). Keep the app's grants at View or Message where you can, and grant only the sessions it needs.

Any program of your OS user can use the app's Worker through its local socket, as for every session that is not verified (Claimed, see [Access](access.md)).


## Change, update, remove

- **Hub address**: `minion_connect` sets it while the Worker is not connected yet. A Worker that joined a Hub stays with it: remove it there first, quit the app and delete its state folder, then connect again.
- **Update**: the plugin updates with the marketplace; each plugin version is pinned to one Minion version, which the next start downloads. Older program folders in the state folder are removed.
- **Remove**: uninstall the plugin; then remove the Worker in the Hub. The state folder `~/.minion-claude-app` (`%USERPROFILE%\.minion-claude-app` on Windows) holds the Worker's key and the downloaded program; delete it to drop the key. Reinstalling without deleting it continues as the same Worker.
- **Remove in the Hub**: the Worker stops; the Hub never takes its removed key again, so `minion_status` then says `worker_removed`; see Troubleshooting.

## Troubleshooting

| `minion_status` says | Do this |
| --- | --- |
| `no_hub_address` | Tell Claude your Hub's address: it calls `minion_connect` (Install, step 2) |
| `starting` | Ask again after a few seconds. The Worker's log is `worker-launch.log` in the state folder. Tool answers show local paths as `~/...`; the full paths are only in the local logs |
| `hub_not_reachable` | Check the address and that the PC reaches the Hub. On macOS allow Claude in **System Settings > Privacy & Security > Local Network**: a "no" there looks like an unreachable Hub |
| `hub_not_verified` | The PC does not trust the Hub's certificate: connect again with the Hub's fingerprint (see [Install](#install)) |
| `sign_in` | Open the sign-in address and sign in (Install, step 3). A refused sign-in (an account of a domain that may not register, an e-mail that is not verified) is named in `detail`; the next start shows a new sign-in. If the Hub offers several sign-in providers, the address is the Hub's registration page, where you choose the provider of your account |
| `waiting_for_approval` | An approver approves the request under **Registration requests** (Install, step 5) |
| `registration_stopped` | The request was rejected or expired, or the Hub does not offer self-registration (`detail` says which): call `minion_connect` again to start a new one |
| `worker_removed` | The Worker was removed in the Hub, which never takes its key again. Quit the Claude app, wait two minutes (its Worker stops about a minute later), delete everything in the state folder (`~/.minion-claude-app`, `%USERPROFILE%\.minion-claude-app` on Windows) except `config.json`, which keeps the Hub address, and open the app again: the Worker registers with a new key and shows a new sign-in |
| `settings_changed` | The app started the plugin's server again with another Hub address or a newer version, and this conversation still has the old one: start a new conversation, or quit and reopen the app |

- **No Minion tools at all**: the server did not start. The app's log of the plugin's server names the cause: no network at the first start (the program is downloaded once), a download that did not match the pinned checksum (refused on purpose; try again later, report it if it stays so), or a PC that is neither Windows nor macOS.
- **Windows**: the Worker runs from a copy of the program in `%USERPROFILE%\.minion-claude-app\bin`, so an update is not blocked while the Worker still runs. The launcher uses the Windows PowerShell that comes with Windows for the download.

## Check it with Duet

On the owner's PC, with the plugin version of the release candidate. Note every result; the check is passed only when Duet does steps 4 to 7.

1. Install and connect the plugin (steps 1 to 5 above, no grant yet) and check it in Cowork: "Show the Minion status" says `connected` and names this connection's session.
2. Open Duet and ask: "Which Minion tools do you have? Call minion_status." A status answer means Duet uses the plugin's local server; "no such tool" means it does not (then stop and report).
3. Record how conversations and Duet map to sessions: call `minion_status` in two Cowork conversations and in Duet. Note the `session` each shows, and the `app-...` sessions on the Hub's Workers page. The same session in two places means the app serves them from one process: a grant from that session covers both.
4. **Refusal before a grant.** In Duet: "List the Workers you reach, then the sessions of the Worker <name>, then read session <s>". Expected: no Worker other than the ones a grant covers, and the read is refused.
5. **List and read after View.** In the Hub: **Access > Grants > Add grant**, From "Every shared session on a Worker" = the app's Worker, To the session `<s>` of another Worker, level View. In Duet the same request lists `<s>` and shows its screen.
6. **A write after the right grant.** Use an agent session `<s>` you can disturb. Still at View, "Send the prompt `say hello` to <s>" is refused. Raise the grant to Message: the prompt arrives and is submitted. Still at Message, "Press Escape in <s>" (`send_keys`, a Control-only action) is refused. Raise the grant to Control: it works.
7. Remove the grant: the next read from Duet is refused.

Back to the [README](../../README.md).
