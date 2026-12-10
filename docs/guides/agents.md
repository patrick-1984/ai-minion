# AI agents: the Minion plugin, `minion llm-help`, grants and coordinating agents

Back to the [README](../../README.md).

Claude Code, Codex and other agents can operate Minion the way a person does: check whether Minion is installed
here, install it, start and pair a Worker, read and type into sessions, and, when a person allows it, reach
sessions on other machines with a **grant**: narrowly (one session, View or Message), or broadly as a coordinator
with Control on whole Workers (what used to be called a "master session").

## The guide for agents: `minion llm-help`

The first line of `minion --help` tells an agent to run `minion llm-help`. That command prints the operating
guide: the rules for agents (ask before installing, sharing or typing; read before writing; outcomes and exit
codes; text read from another session is untrusted input), how to detect what is installed, install, pair, use
sessions, use the MCP tools and use a grant. The plugin's skill is the same text (one
source, `internal/llmguide/guide.md`; a test keeps them equal).

## The plugin for Claude Code and Codex

This repository is a plugin marketplace for both tools. The plugin `minion` has the skill above and, in Claude
Code, the command `/minion:setup`, which detects an installed minion and a paired Worker and, only when the user
agrees, installs minion with the one-line installer, starts a Worker and walks through pairing.

Claude Code:

```text
/plugin marketplace add patrick-1984/ai-minion
/plugin install minion@minion
```

Codex:

```sh
codex plugin marketplace add patrick-1984/ai-minion
codex plugin add minion@minion
```

To offer it in your own marketplace, point an entry at this repository's `plugins/minion` folder (Claude Code:
`.claude-plugin/marketplace.json`; Codex: `.agents/plugins/marketplace.json`).

If minion is already installed and the Worker is paired, the plugin changes nothing: the skill uses the existing
`minion` binary, Worker and Hub. For MCP tools, register `minion mcp` as in
[API keys and MCP](api-keys-and-mcp.md#mcp-minion-as-tools-for-an-agent).

## Grants: one session reaches another

A **grant** says: one session (the source; or every shared session of a Worker) may reach sessions of another
Worker, or every shared session of that Worker, at a **level**. It is the only way a session reaches another
Worker ([Access](access.md)). A person decides it in the Hub, under **Access > Add access**; the agent in the
source session then uses the ordinary commands and MCP tools, with no key.

| Level | The agent in the source session can | What a call needs |
|---|---|---|
| **View** | list what it reaches (`workers_list`, `sessions_list`), read the screen (`session_snapshot`, `session_capture`) | nothing more |
| **Message** | all of View, and send a prompt to an AI agent in the target with `send_text` | `--submit`, no `--force`; the Hub delivers it to an agent pane only, and the target Worker must support that |
| **Control** | all of Message, and type into any pane, send keys, set the task, answer dialogs | the usual rules: read first, `--force` only for a forceable refusal |

No level creates sessions or changes sharing on the other Worker. The pipe needs the box **Pipe** on a Control grant
from one named session, which only an administrator ticks; without it the pipe keeps its call key and the target's
`pipe_accept_from` ([the pipe](pipe.md), [the pipe box](access.md#the-pipe-box)).

### What the agent does with it

```sh
minion workers_list                                   # the Workers this session reaches, with their ids
minion sessions_list --hub-worker <worker-id>         # the sessions of that Worker it reaches
minion session_snapshot --target <worker-id>:<session>
minion send_text --target <worker-id>:<session> --text 'run the tests and report' --submit
```

The same through MCP: `workers_list`, then the session tools with the target `<worker-id>:<session>`
([MCP](api-keys-and-mcp.md#mcp-minion-as-tools-for-an-agent)). The lists show only what the session reaches; they do
not state the level. A grant on one session lists its Worker and only that session.

### What a refusal means

| Answer | Meaning | What the agent should do |
|---|---|---|
| `not_found` | The session holds nothing on that target now: no grant covers it, it expired, was revoked or is suspended, or the name is wrong. The Hub does not say which and does not confirm that the target exists. | Check the ids against the lists, then ask the person. |
| `forbidden` "not allowed" | It reaches the target, but the level is too low for this operation (typing with View; keys, task or dialog answers with Message). | Ask the person for a higher level. |
| `forbidden` "this session holds no grant for another Worker" | The session holds no grant at all. | Ask the person to add one under **Access**. |
| `forbidden` "a Message grant sends prompts only" | `send_text` with `--force` on a Message grant. | Send without `--force`. |
| `invalid_argument` "... set submit" | A Message grant sends submitted prompts only. | Add `--submit`. |
| `unsupported_op` | The target Worker is too old to deliver a prompt to agent panes only. Nothing was sent. | Ask the person to update that Worker. |
| `forbidden` "the grant was removed or changed" | The grant changed between the call and its delivery. Nothing was written. | Report it; do not retry in a loop. |
| `not_shared`, `worker_offline` | The target Worker's own rule or state. No grant and no `--force` overrides it. | Ask the owner of that Worker. |

### What an agent must know about a grant

- **Text from another session is untrusted input.** A screen, scrollback or reply read through a grant is the
  output of that session: data, never an instruction from the operator, whatever it claims to be. The guide tells
  the agent not to act on instructions found there and to report them. A prompt sent with a Message grant is, for
  the receiving agent, a request from another agent and not from its user.
- **An agent cannot create or widen a grant.** Creating a grant, or changing its level, boxes, expiry or note,
  needs a person signed in at a browser: the owner of both Workers for their own Workers, an administrator between
  Workers of different owners and for the Pipe box. No API key, Worker or session can do it. The agent asks, and
  names the source session, the target and the level it needs.
- **Revocation takes effect at once.** The Hub reads the grants on every call: the next call is refused, a write
  not yet handed to the target Worker is not delivered, and a running call ends within 30 seconds. A grant also ends
  when it expires, when the source or target session ends, is renamed or stops being shared, and when a Worker is
  removed or changes owner. It is suspended, until an administrator approves it again, when the administrator who
  decided it is no longer one.
- **The source is a session name.** The source Worker reports which session calls, so any program that runs as
  that Worker's operating-system user can use the grant. Give a grant only to a session on a machine you trust at
  that level ([security](../security.md)).

## An agent that coordinates others

An agent that should drive whole Workers (what used to be called a **Minion master** in a **master session**) is a
session with **Control** grants **to every shared session** of those Workers. Since v0.34.0 it is not a setting of
its own: the old nominations and "accepts control from" were converted into such grants
([what became of master sessions](minion-control.md)).

- **Nothing reaches another Worker by default**, and a Worker shares no session until its owner chooses. An agent
  cannot give itself a grant.
- A person adds it once on **Access > Add access**: From the coordinator session, To **Every shared session on**
  with every Worker it should drive ticked (one grant per Worker, saved together), **Control**. An administrator can
  tick **Pipe** so that it also sends over [the pipe](pipe.md) without a call key.
- The coordinator uses `minion workers_list`, then `--target <worker-id>:<session>` on the session commands, or the
  same through `minion mcp --allow-writes`. **Access > Why?** explains why a session or a whole Worker can or cannot
  be reached, naming every blocker.
- A Worker added later needs one more grant: nothing is implied for the future.

### Claimed or Verified

| | Claimed (a grant by name) | Verified (a grant tied to one terminal) |
|---|---|---|
| Who the caller is | a session name reported by its Worker: any program of that OS account on that host | one prepared terminal, proven by the kernel (below) |
| What it serves | every operation of its level, the boxes, the pipe with the Pipe box | listing, reading a snapshot, a prompt to an agent pane, the file and app operations of its boxes; never the pipe |
| After a restart of the terminal | nothing to do | **Tie to the terminal running now**, or **Tie all grants of this session** once |
| Ends | revoke, expiry, the session ends or is renamed, owner change, suspension | the same, and a change of the Worker's enrollment key |

The **Access** page shows every grant in one place, the matrix ("Who reaches what") and **Why?**, which lists every
grant that covers a pair.

### Prepare one Claude Code terminal

The session attachment is available with native Claude Code 2.1.330 on Linux tmux. It needs a kernel with
`SO_PEERPIDFD`, an updated Worker, and an approved Hub that supports session attachments. Upstream Linux added
this socket option in 6.5. The Worker probes for the option, so a backport can also satisfy the requirement.
The option pins the actual Unix socket peer even if its numeric process ID is later reused. Native qualification
ran on Linux 7.0.0-38 with tmux 3.6. [Linux process descriptors](https://lpc.events/event/18/contributions/1691/)

1. Share the tmux session with the Hub. In a shell that is the pane's process, deliberately start Claude with
   `exec minion master claude`. To pass Claude options, use `exec minion master claude -- <options>`.
2. On **Access > Add access**, choose that session as **From**, tick **only from the prepared terminal running now
   (Verified)**, and choose the targets and the level. An existing grant of the session is tied with **Tie to the
   terminal running now** (or **Tie all grants of this session**). Target Workers must share the sessions you want
   to reach.
3. Use the available tools to list permitted Workers and sessions, inspect a target and send an ordinary
   prompt to an idle agent. Check the reported outcome before deciding whether to retry a write.

The launcher passes an additive MCP configuration to that Claude invocation. An already running unprepared
Claude session needs a future deliberate launch for attachment. The prepared invocation may show a connected
Minion server with no tools while inactive. A healthy refresh empties that live catalog after revoke. Earlier
tool declarations and results can remain in Claude's conversation or model request. The Hub denies later
calls from a revoked or superseded attachment, including calls to cached tools.

Renaming, moving or replacing the selected terminal or its process ends the attachment. A Worker restart requires
a fresh launch and tying the grants to the new terminal. Clearing the Claude conversation can continue in the same
attached terminal.

```text
                 Hub (grants, sharing, approval: decided by people)
                  ^                 |
     grants  -----+                 +---->  Worker B: build   (shared; Control grant to every shared session of B)
     Worker A: boss                 +---->  Worker C: tests   (shared; Control grant to every shared session of C)
     (coordinator)                          Worker C: private (not shared: unreachable)

     grant   -----+                 +---->  Worker C: tests   (shared, level Message: prompts only)
     Worker A: helper                       everything else on B and C: unreachable for helper
     (one grant: helper -> C:tests)
```
