## Why

A managed subscription monitor is a long-lived Claude Code conversation. Its context grows with every turn, so each later turn costs more and reasons over stale history. The owner wants Minion to keep the context of managed sessions small by clearing it from time to time, without a new consent step and without ever typing into a session that is busy, has a draft or does not allow input.

## What Changes

- Add a per-selection preference **Keep context small**, on by default for every managed selection, including existing ones. One passive line in Details says what it does and that it can be switched off there.
- The Hub schedules at most one clear per selection every 12 hours on its own loop, separate from quota checks and harness updates, and only for a Worker that announces `usage.context_clear.v1`.
- A Linux Worker on tmux 3.1 or later serves the scheduler-only operation `usage_context_clear`. It types the fixed Claude Code `/clear` only after it has verified the nominated pane, the attested foreground process, ordinary input permission, current lifecycle evidence, 10 minutes without activity, no running or pending work, no attached client and an empty editor, and only in the same tmux command queue as the final editor check.
- The Worker confirms the reset from the lifecycle start of a new conversation in the same process. A missing confirmation is uncertain and held until the owner switches the preference off and on.
- Codex, Windows, Android and older Workers are reported as unable to clear automatically. Nothing is sent to them.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `subscription-monitors` covers the preference, its schedule, its outcomes and their presentation.
- `worker-session-operations` covers the guarded clear on the Worker.

## Impact

Base: `6aa3ad3e` on `main`. The Hub (`hub-image`) adds migration 0072, the scheduler loop, the operation routing and the Details controls. The Linux Worker (`worker-linux`, `worker-packages`) adds the operation, the feature and the tmux command. Workers that do not announce the feature keep working unchanged and receive no request. No new console, grant or private refresh permission is created.
