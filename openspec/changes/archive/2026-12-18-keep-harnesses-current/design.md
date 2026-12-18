## Context

The per-monitor maintenance (subscription-monitors) verified, downloaded and staged the Codex package itself and exchanged it only under exclusivity guards. The vendors' updaters already install side by side: the standalone Codex layout keeps each release in its own directory and switches a `current` link; the native Claude layout keeps versions and switches the launcher link.

## Decisions

- **The Worker schedules, the Hub switches.** The schedule runs in a Worker module (`harness_updates`, after core and before the connector) and needs no Hub or monitor. The Hub's per-Worker switch reaches the Worker through the scheduler-only op `harness_updates`, sent at connect, after a change and every 10 minutes; the same call returns the Worker's record, which the Hub stores for its pages. The Worker keeps the last switch locally (reset when the enrollment changes), so it applies offline. The local setting is a veto.
- **Identification reuses the maintenance checks.** Codex: the standalone layout below the profile with the launcher in `~/.local/bin`, or an npm installation below `~/.local` or `~/.npm-global` with the npm configuration check. Claude: the native launcher linked into the versions directory with the policy reader of the maintenance. An installation with a managed background server, a network or update policy in the environment, or a non-standard launcher is skipped with a reason. The launcher is the absolute path the Worker resolved, never a session's argv.
- **Updater run.** `<launcher> update` with HOME, the profile variables of the installation, PATH with the launcher's directory and the system directories, TERM=dumb, input from /dev/null, its own process group, a 10-minute timeout. Only the exit status and the output length are kept and logged. The version after the run comes from `<launcher> --version`; an updated version must pass the layout's existing verification (standalone signature, Claude release checksum) to count as updated, otherwise it is reported unverified.
- **Schedule constants.** Interval 6 h, jitter ±30 min, first check at least 5 min after start, a switched-off Worker looks at its switches every minute, a monitor-requested run of one installation at most once per hour, the restart idle period 2 min.
- **Codex restart.** Only when the Codex process is the direct child of the pane's interactive system shell (no `-c`), the shell and Codex share the working directory, the session is detached, single-pane and allows ordinary input, the editor is empty (cursor right after the prompt, at most a dimmed placeholder), and the lifecycle evidence of the same process shows the same conversation with a finished turn. The conversation id comes from `resume <uuid>` in the verified arguments or from the one rollout file the process holds open, and must match the grant-scoped digest of the lifecycle evidence. Only accepted launch options whose values need no quoting are typed. The keys go through the tmux command queue that rechecks the pane, process, session name and editor; the store write lock is held across the last evidence read and each line. A receipt "restarting" is written before the keys; a later attempt that finds it reports uncertain.

## Alternatives

- Answer Codex's own update prompt at start: out of scope; the install already happened.
- Let the Hub drive the schedule: rejected, the owner wants it to work without a monitor and while the Hub is unreachable.
- Restart a Codex started by a script (`bash -c`) or as the pane's own process: rejected, no shell stays to start it again; the owner restarts it.

## Risks

- The Codex editor detection follows the current interactive layout; a changed layout refuses the restart (the update stays installed).
- An idle Codex without recent lifecycle evidence (older than an hour) is not restarted; it uses the new version at its next start.
