## Why

"Keep harness updated" of a monitor staged the Codex package itself and installed it only when no client was attached, no other process used the same installation and the session was idle. On Workers where several Codex sessions share one installation and are usually open, the status stayed "Waiting for a safe time to update and restart" and Codex stayed old; an ordinary interactive Codex was never restarted. The owner wants Claude Code and Codex kept current on a schedule without being tasked with it. Both vendors ship an updater (`claude update`, `codex update`) that installs beside running processes: a measured `codex update < /dev/null` installed a new release while three running sessions kept their old binary.

## What Changes

- A Linux Worker checks the Claude Code and Codex installations of its own user every 6 hours (with jitter) and runs the vendor's updater for each installation it identifies with the existing checks, with a minimal environment, closed input and a 10-minute timeout. Sessions never hold the install back. On by default; `minion worker config set harness_updates off` and a per-Worker switch on the Hub turn it off. New feature `harness.updates.v1`, Worker op `harness_updates` (Hub scheduler only), Hub op `worker_harness_updates_set`, Worker migration 0022, Hub migration 0074.
- The monitor maintenance of an ordinary Codex installs with the same updater. After an install a managed, provably idle Codex started from an interactive shell is restarted: `/quit`, then the same verified launcher with `resume <id>` of the same conversation, confirmed before the Hub is told. Without a known conversation nothing is typed.
- The Harnesses page shows per Worker and harness the last outcome, the next check and a one-click switch; older Workers show that they need a newer Linux Worker. Monitor details no longer say "Waiting for a safe time".
- Antigravity is not added: its documentation describes no non-interactive update command that is safe to run unattended. Adding a harness is one entry of the Worker's harness table.

## Capabilities

### New Capabilities

- `harness-updates`: scheduled vendor updates of the harness installations of a Linux Worker, their switches and their display.

### Modified Capabilities

- `subscription-monitors`: the Codex maintenance installs with the vendor updater and restarts an idle managed Codex.

## Impact

Base v0.35.29. Linux Worker (agent, store, tmux host), Hub (store, scheduler, router, Harnesses and Usage pages), shared ops and proto. Additive API fields; older Workers keep working and show "needs a newer Linux Worker". Windows, Android and macOS are unchanged.
