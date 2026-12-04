# Claude desktop app (chat and Duet)

The Minion extension lets the Claude desktop app on Windows and macOS work with your Minion sessions: list the sessions of your Workers, read a session, and type into one (prompt an agent, answer a dialog, set a task). The app is a Minion Worker of its own, admitted, granted and removed like every other Worker.

```
Anthropic's cloud (chat, Duet)
        |  tool call
        v
Claude desktop app on your PC  --stdio-->  minion mcp (the extension)
                                                 |  local socket of this app
                                                 v
                                           the app's Worker  --outbound WSS-->  your Minion Hub  -->  other Workers
```

- The desktop app starts the extension's program on your PC and passes the model's tool calls to it. Nothing on your PC or your network listens for the internet, and the Hub stays internal: the only connection is the Worker's own outbound connection to your Hub, as for every Worker.
- **Duet.** Duet runs in the desktop app's sidebar. Whether Duet uses the tools of the desktop app's extensions is not documented by Anthropic; the first build is checked with Duet on your PC (see [Check it with Duet](#check-it-with-duet)). The normal chat of the desktop app uses the extension in any case.
- Claude Code (the app's Code tab, the terminal) keeps using the [Minion plugin](agents.md); nothing changes there.

## Install

The extension is one file for both systems, `minion-claude-desktop-<version>.mcpb`, on the release page. It is listed in the signed `checksums.txt` of the release, so the verification of the install guides covers it.

| # | Where | Step |
| --- | --- | --- |
| 1 | Browser | Download `minion-claude-desktop-<version>.mcpb` from the release page. |
| 2 | Claude app | **Settings > Extensions**: drag the file onto the page (or **Advanced settings > Install Extension...**, or double-click the file). The dialog asks for the **Hub address**, for example `https://hub.example.com`; type it and click **Install**. The app may say that the extension is unsigned. |
| 3 | Claude app | In a chat: "Show the Minion status". Allow the tool. The answer names the Worker (`<computer>-claude`), its six words and "waiting to be admitted". |
| 4 | Hub | **Workers > Pairing requests**: the row with the same six words, **Admit**. The Worker is enrolled and approved in one step. |
| 5 | Hub | **Access > Grants > Add grant**: **From** "Every shared session on a Worker" = the new Worker; **To** the sessions or Workers it may use; level View, Message or Control. |
| 6 | Claude app | "List my Minion sessions", "What is session build doing?", "Ask the agent in build to run the tests". |

Nothing else is installed: no terminal, no `PATH`, no script, no second program. The extension contains the normal `minion` program and starts the app's Worker from it. Later starts need nothing: the Worker comes online when the app starts and goes offline about a minute after the app is closed.

- **Admit needs an administrator, and the Worker must be able to check the Hub**: either this PC trusts the Hub's certificate (a certificate from a public authority, or one your PC's trust store accepts), or the Worker has the Hub's fingerprint (below). Otherwise the Hub shows no pairing request for the app.
- **An internal Hub whose certificate this PC does not trust**: give the app's Worker the Hub's fingerprint with the setting `hub_fingerprint` that every Worker has ([pairing](pairing.md)), in the config file of its state folder. Best before step 2; otherwise quit the Claude app and wait two minutes (the app's Worker stops about a minute after the app closes and reads the setting only when it starts). Create `~/.minion-claude-app/config.json` (`%USERPROFILE%\.minion-claude-app\config.json` on Windows) with `{"hub_fingerprint": "<the 52 characters>"}`. An administrator reads the 52 characters under **Administration > Hub identity**, on **Add worker**, or with `minion hub identity --words` on the Hub host ([Hub identity](hub-identity.md)). Then open the app: `minion_status` says that only the Hub with these words is accepted, and the request appears under **Workers > Pairing requests**. The pairing code is never shown in a conversation.
- **Not an administrator?** Ask an administrator to admit the Worker and then reassign it to you (administrators can reassign Workers, see [pairing](pairing.md)).
- **Several PCs or OS users** are several Workers: the Hub names them `<computer>-claude`, `<computer>-claude-2` and so on. Rename them in the Hub like any Worker.

## What the app can do

The extension has nine tools:

| Tool | What it does |
| --- | --- |
| `minion_status` | Which Worker the tools act as, its Hub (shown without credentials), its state (no Hub address, starting, Hub not reachable, waiting to be admitted, waiting for approval, connected, pairing interrupted, settings changed), the words to compare, the next step, the calling client and the session of this connection. Never a key and never a pairing code. |
| `workers_list` | The Workers this app's Worker reaches through its grants |
| `sessions_list` | The sessions of one of them (with its `worker_id`, required). The app's own connections are not listed here: `minion_status` names the calling one |
| `session_snapshot`, `session_capture` | Read a session's screen (cleaned by the target Worker, as always) |
| `send_text`, `send_keys`, `answer`, `set_task` | Prompt an agent, type, answer a dialog, set the task line |

- **The Hub decides every call** by the grants of the app's Worker: without a grant nothing is reachable; View reads, Message prompts agent sessions, Control allows the rest. The desktop app also asks you before a tool runs.
- **Typing is on.** Unlike the Minion plugin of Claude Code, whose tools are read-only unless you approved standing rules, the extension has its write tools from the start; your grants are the limit. Standing rules of `minion claude allow` on the same PC narrow its writes too (see [Claude Code without per-command prompts](claude-code-standing-allow.md)); in a packaged Windows app the user configuration folder may be redirected, so the extension may not see rules a terminal wrote.
- **No new sessions.** The app works with existing sessions; `session_create` is not one of its tools.
- Until the Worker is connected and approved, and this conversation's connection is attached to it, every tool other than `minion_status` answers with the next step and sends nothing.

## Sessions of the app

The app's Worker lists one session per running extension process (one per app surface that uses it), named `app-` and 12 hex digits (for example `app-1a2b3c4d5e6f`), busy while a tool call runs and stable otherwise. A new process never gets the name of an earlier one. The desktop app does not tell an extension which conversation is calling, so the sessions are per process, not per conversation: if the app serves several chats (or Duet) from one process, they share one session and a grant from that session covers all of them. How the app maps chats and Duet to processes is recorded in the check below. They are shared, so they can be the source of a grant: a grant from **Every shared session on a Worker** = the app's Worker covers all of them, later ones included; a grant from one `app-...` session ends when the app restarts its extension.

The extension never sees the text of a conversation. A read of one of these sessions with a grant (the Hub's session page, `session_snapshot`, `session_capture` from another Worker) shows a short status card that the Worker writes: the session name and whether it is busy or idle. Nothing can be typed into them. The app's own tools do not list or read its sessions; that goes through the Hub and its grants like every other read.

## Differences from a normal Worker

- No update from the Hub: install the newer `.mcpb` file (steps 1 and 2). The Worker keeps its key and name.
- Online only while the Claude app is open.
- No usage figures, no pipe (inbox and reply), no file transfer, no app install, no new sessions.
- It runs no terminal: its sessions are the app's connections.

## Claude Code and Cowork in the same app

The desktop app also loads its extensions in the Code tab and in Cowork. On a PC with the Minion plugin, a Code-tab conversation then has two sets of Minion tools under two identities: the plugin's (your normal Worker) and the extension's (the app's Worker). Each extension process there is also listed as an `app-...` session. `minion_status` always says which identity its tools use.

## What leaves your network

Whatever a tool returns, such as the screen of a session you granted, goes to Anthropic's cloud and stays in the stored conversation. Text on a screen can try to steer the model (prompt injection). Keep the app's grants at View or Message where you can, and grant only the sessions it needs.

Any program of your OS user can use the app's Worker through its local socket, as for every session that is not verified (Claimed, see [Access](access.md)).

## Change, update, remove

- **Hub address**: **Settings > Extensions > Minion > Configure**. A Worker that is already paired with another Hub must be removed there first (or its state folder deleted).
- **Update**: install the newer file over the old one.
- **Remove**: remove the extension in the app; then remove the Worker in the Hub. The state folder `~/.minion-claude-app` (`%USERPROFILE%\.minion-claude-app` on Windows) holds the Worker's key; delete it to drop the key. Reinstalling without deleting it continues as the same Worker.
- **Remove in the Hub**: the Worker drops its pairing and asks to be admitted again, but the Hub does not admit its removed key a second time: `minion_status` then says `pairing_interrupted`; see Troubleshooting.
- Team and Enterprise accounts with an extension allowlist need the organization owner to upload the file.

## Troubleshooting

| `minion_status` says | Do this |
| --- | --- |
| `no_hub_address` | Set the Hub address (Configure), then start a new conversation |
| `starting` | Ask again after a few seconds. The Worker's log is `worker-launch.log` in the state folder. Tool answers show local paths as `~/...`; the full paths are only in the local logs |
| `hub_not_reachable` | Check the address and that the PC reaches the Hub. On macOS allow Claude in **System Settings > Privacy & Security > Local Network**: a "no" there looks like an unreachable Hub |
| `waiting_to_be_admitted` without words, for a long time | The Hub does not answer: as above |
| `waiting_to_be_admitted` with words, but no pairing request in the Hub | The PC does not trust the Hub's certificate: set `hub_fingerprint` (see [Install](#install)) |
| `waiting_for_approval` | An administrator approves the Worker (Workers) |
| `pairing_interrupted` | The Hub already knows the Worker's key: an admission was cut off before the app received it, or the Worker was removed in the Hub. Remove the Worker in the Hub (Workers) if it is listed, quit the Claude app, delete the state folder (`~/.minion-claude-app`, `%USERPROFILE%\.minion-claude-app` on Windows) and open the app again: the Worker asks to be admitted with a new key (step 4). The pairing code is never shown in a conversation |
| `settings_changed` | The app started the extension again with another Hub address or a newer version, and this conversation still has the old one: start a new conversation, or quit and reopen the app |

- **macOS refuses to run the program** (the extension is not signed by an Apple Developer ID): not known yet; report it.
- **Windows**: the Worker runs from a copy of the program in `%USERPROFILE%\.minion-claude-app\bin`, so installing a newer extension is not blocked while the Worker still runs.
- **The extension does not start, and the app's log says it was started without the extension's settings**: the app did not pass the settings of the extension's manifest. The program then serves nothing rather than act as your normal Worker. Reinstall the extension; if it stays so, report it with the Claude app's version.

## Check it with Duet

On the owner's PC, with the exact `.mcpb` of the release candidate. Note every result; the check is passed only when Duet does steps 4 to 7.

1. Install the extension (steps 1 to 4 above, no grant yet) and check it in a normal chat: "Show the Minion status" says `connected` and names this connection's session.
2. Open Duet in the desktop app's sidebar and ask: "Which Minion tools do you have? Call minion_status." A status answer means Duet uses the app's extension; "no such tool" means it does not (then stop and report).
3. Record how chats and Duet map to sessions: open a second chat and call `minion_status` in each chat and in Duet. Note the `session` each shows, and the `app-...` sessions on the Hub's Workers page. The same session in two places means the app serves them from one process: a grant from that session covers both.
4. **Refusal before a grant.** In Duet: "List the Workers you reach, then the sessions of the Worker <name>, then read session <s>". Expected: no Worker other than the ones a grant covers, and the read is refused.
5. **List and read after View.** In the Hub: **Access > Grants > Add grant**, From "Every shared session on a Worker" = the app's Worker, To the session `<s>` of another Worker, level View. In Duet the same request lists `<s>` and shows its screen.
6. **A write after the right grant.** Use an agent session `<s>` you can disturb. Still at View, "Send the prompt `say hello` to <s>" is refused. Raise the grant to Message: the prompt arrives and is submitted. Still at Message, "Press Escape in <s>" (`send_keys`, a Control-only action) is refused. Raise the grant to Control: it works.
7. Remove the grant: the next read from Duet is refused.

## Build it yourself## Build it yourself

`make mcpb VERSION=vX.Y.Z` writes `dist/mcpb/minion-claude-desktop-X.Y.Z.mcpb` on any host (pure Go: the macOS binaries are joined into one universal program). The manifest is `deploy/mcpb/manifest.json`; releases build and check the bundle in the `mcpb` workflow.

Back to the [README](../../README.md).
