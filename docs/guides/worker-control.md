# Control a Worker from the command line

Commands for the Worker of your own user. Each works on Linux, macOS and Windows and is what a tray menu runs; none needs administrator rights.

| Command | What it does |
| --- | --- |
| `minion worker start` | Starts the installed Worker through its manager: the logon supervisor on Windows, the systemd unit or shell login registration on Linux, the launchd agent on macOS. A Worker that runs is left alone. Nothing installed: it says so and points to `minion worker up`. Only a unit that `worker up` enabled counts; the packaged template alone is not a Worker. On Windows it refuses a process with administrator rights (an elevated prompt, or an administrator whose token is not filtered); run it from a normal prompt. A system-wide systemd unit needs `sudo systemctl start minion-worker@<user>`; the command prints it. |
| `minion worker down` | Stops it (existing command). Open terminals of ConPTY on Windows end with the Worker. |
| `minion worker pause` | Until `resume`: the Hub link is closed and the Worker makes no Hub request (no reconnect, no automatic pairing, no request that needs the Hub from `mn` or MCP). The command reports success only after that is true. Local control and the terminal sessions that are open keep working. The pause is saved, so a restart keeps it; a pause file that cannot be read keeps the Worker paused. Only a running, enrolled Worker pauses (it saves the choice in the profile it serves): with none running, or one not enrolled yet, the command fails and says what to do first. |
| `minion worker resume` | Connects again. A Worker older than this release cannot pause; update it and restart it. |
| `minion worker pause-work [--json]` | **Pause work**: the Worker stays connected to its Hub and keeps its heartbeats, refuses new work, and still answers status, diagnostics, cancellations and Resume work. The choice is saved across restarts. Repeating it changes nothing; `--json` prints the state in force and its revision. The Worker's owner or an administrator sees it on the Worker's page in the Hub and can press **Resume work** there (op `worker_resume_work`; `worker_pause_state` reads it). |
| `minion worker resume-work [--json]` | Takes new work from the Hub again. Repeating it changes nothing. Use `pause` and `resume` above only when the Hub link itself must close: a Worker paused that way cannot receive Resume from the Hub. |
| `minion worker config set allow_new_sessions off` (or `on`) | Blocks every new session made through Minion: the Hub, an API key, `mn`, MCP and local commands get `forbidden` / `new_sessions_blocked`. Existing sessions and other writes keep working. The Hub cannot lift it. `off` in the config file also holds against an `on` in the environment or a flag; a value that is not `on` or `off` blocks. A running Worker enforces the saved value at once. Limit: someone who may type in a writable shared terminal can still start programs there. |
| `minion worker status [--json]` | Shows `paused` and `new_sessions` (`on`, `off`, or `unknown` when a running Worker cannot confirm it, for example an older one). |

| `minion worker discover [--json] [--usage] [--state-dir DIR]` | Lists the Workers this account can see on the machine (its own and root's) with status `running`, `stale`, `stopped` or `unavailable`, the daemon version and the scope, after verifying every record. `--usage` adds the stored usage-meters document; the exit code is 0 when a Worker runs, 1 when none does and 2 when the search failed or a record could not be trusted. See [integrate with local programs](integrate-local.md). |

A Worker joins a Hub with `minion worker up` and an invitation code or a sign-in ([pairing](pairing.md)).

Back to the [README](../../README.md).
