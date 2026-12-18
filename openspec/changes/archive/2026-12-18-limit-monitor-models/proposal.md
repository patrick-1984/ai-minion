## Why

A nominated subscription monitor should spend as little as possible. A short automatic message into a live conversation can use an expensive model and a long conversation history. A harness upgrade can change the models available for a check.

## What Changes

- Prefer native account and quota queries with no model turn. Keep Codex on that path.
- Constrain a permitted Claude fallback to a fixed minimal Haiku turn on the verified subscription, isolated from the interactive conversation. Recheck support after updates and refuse an unverified model or source.
- Make the Hub enforce this policy for nominated monitors and explain blocked or unavailable checks.

- Let owners resume the reviewed saved rows with or without updates. Distinguish active settings, actual installation results and blocked actions.
- Preserve the exact verified process handoff while the Worker inventory catches up. Verify compatible user-local installation layouts and report specific reasons for other cases.

## Capabilities

### Modified Capabilities

- `subscription-monitors` defines inexpensive monitoring after selection and harness changes.
- `worker-session-operations` defines constraints on a monitor fallback.

- `worker-linux-profiles` and `worker-agent-detection` describe the supported installation roots and launch evidence.
- `hub-worker-routing` enforces isolated checks on the live Worker link.

## Impact

The baseline is v0.35.21 at aaad5b3c1f8a3b831b9743b64453417c94bf9b5d. Update the Hub image, Linux archives and packages. Maintain existing per-session permissions and require a compatible Worker before a possible isolated model turn. Keep existing timers, private console boundaries, authorization and operator control. No paid validation with real accounts.
