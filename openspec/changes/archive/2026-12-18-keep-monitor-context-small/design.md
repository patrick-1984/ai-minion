# Design

## Preference and schedule

`usage_monitors` gains `keep_small` (default 1) and the fields of an independent job: status, last clear, last check, next clear, attempt, lease and a sent flag. A new or resumed Claude selection is first due 12 hours after it was made. Migration 0072 schedules each existing active Claude selection 12 hours after the later of the upgrade and its next quota check, so an overdue selection is never due at once. A Codex selection has no due time. A stopped, retired or restored selection has no clear scheduled and a late outcome cannot be recorded (trigger on `next_check=0`).

Changing the preference needs the displayed revision but keeps it, so a quota check, a harness update and a held prompt of the selection are not disturbed. It needs no live Worker. Turning it off ends an attempt that was not yet sent. A clear already sent cannot be recalled: switching off or stopping the monitor answers `clear_unresolved`, the attempt stays recorded and its outcome is saved when it arrives, with nothing further scheduled. A clear attempt is fenced by its own attempt id and the identity of the selection, not by the revision, so an edit of another preference does not drop its verified result. Resuming, retiring or restoring the selection ends the attempt. Turning it on starts a new 12 hour interval and is the owner's review of an earlier uncertain attempt. The choice is audited as `usage_monitor.context_on` or `usage_monitor.context_off`.

The claim admits a due Claude selection only while no quota attempt, harness update or restart handoff is open for the session, and no other clear or update is open on the same Worker. It reuses the maintenance identity check: current owner, approved Worker, live session row, same subscription and process binding. Outcomes set the next attempt: cleared 12 hours, fresh 1 hour, recent or busy 10 minutes, not shared, unsupported, signed out or an older Worker 1 hour, everything else 30 minutes. An uncertain outcome or an expired lease after dispatch holds the selection.

## Dispatch

The Hub audits the reservation (`usage_monitor.context_clear`, outcome `reserved`) before it can send. It sends only to a connected Worker of the same owner with `usage.monitor.v1`, `usage.context_clear.v1` and the announced operation, on the scheduler path the Worker router already uses for maintenance. A watcher cancels the call when the attempt stops being current. Once the request may have been written, an error or malformed reply is uncertain, except an error frame that proves the request was refused before the clear could run (forbidden or preview-only, not shared, paused, no free operation slot, unknown operation, invalid arguments). A withdrawal of access while the request ran stays uncertain. The final audit record carries only the closed outcome.

## Worker guards

The operation is accepted only with the authenticated scheduler link of the current enrollment and the owner's own origin. The Worker repeats the existing guards of the monitor and maintenance paths:

- `locateMonitorProcess`: the same Hub session id, active pane, foreground Claude process, user, profile and binding;
- input permission: not paused, not restricted, current owner, Worker and grant, the access map decision, and `checkPolicy` with the shared-session requirement. Unlike maintenance, a clear never relies on the access map to reach an unshared session. A private or preview-only session is never typed into;
- `nativeMonitorStatus`: the same exact-account proof as the guarded quota path, so a sign-out or another login refuses even when the process binding is unchanged;
- `monitorAuthReason`: no unresolved authentication failure;
- one `MonitorHarnessState` snapshot for identity, idle time and pending work, checked with the idle rules of `monitorIdle`: exporter installed, detached session, a stable state with known runtime and schedules, no dialog, task, subagent, background or scheduled work, and a status line heartbeat within the hour;
- at least `ops.UsageContextClearIdle` (10 minutes) since the last lifecycle event of the conversation;
- `monitorComposer` and `ConfirmUsageMonitorIdle`: the current Claude composer is empty and the tmux server confirms the exact editor row, caret, detached session and active pane.

Everything is checked under the Worker's maintenance lock and the pane lock, and again after the receipt is recorded, immediately before the keys: the lifecycle snapshot and the composer digest must not have changed. The new tmux method `ClearUsageMonitor` evaluates the editor predicate, the expected session name, a single pane and a single window in the same `if-shell` command queue as `send-keys -l /clear` and `Enter`, so a rename to an unshared name refuses.

From the last re-reads through the keys the Worker holds the pane lock and its store's write lock (an immediate transaction). Share changes from the Hub and from `minion worker config share`, and the lifecycle events of the Claude hooks, are committed through that store, so they land either before the re-reads and refuse the clear, or after the keys. The last re-reads run in this order: the credential generation of the account proof, one lifecycle snapshot, the share and access policy. A change that lands within the few milliseconds between the last check and the keys and is not serialized by the store, such as a credential file written by another process, is not caught; the command typed is only `/clear`.

Known limits: a clear cancelled by switching off after the keys were sent is recorded as uncertain on the Hub, while the Worker's local record keeps the confirmed outcome. A clear started by hand in the same process whose hook reports after the scheduled keys can confirm the scheduled attempt.

A conversation whose lifecycle shows a start and no turn is reported `fresh` and left alone. The Worker reads only the projected lifecycle flag `TurnSeen`. It adds no probe and does not read the conversation or its context size.

## Confirmation and record

After the command the Worker waits up to 10 seconds for the lifecycle start of a different conversation in the same process generation, after the keys were sent, that the harness reported as the result of its clear: the Claude `SessionStart` hook with source `clear` is now stored with a fixed marker. That proves `cleared`. A launch or resume start does not. Anything else is `uncertain` and is never retried automatically.

The Worker keeps a local record in its existing per-grant receipt table under a key derived from the session: revision, attempt, phase, pane digest, the grant-scoped digest of the cleared conversation and the start time. Enrollment changes delete it. A repeated attempt returns the recorded outcome without typing.

## Not covered

Codex has no clear command whose effect the Worker can verify from lifecycle evidence, and the monitor input guards parse only the Claude composer. Codex selections are never claimed and the Worker answers `unsupported`.
