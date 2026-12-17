# Restore Claude Ultra quota monitoring

## Why

A current first-party Claude Code login can report the plan family as `max`, its tier as `max_20x`, its initialization title as `Claude Ultra` and its quota family as `max`. The Worker rejects that consistent profile before it asks for limits. A lost profile observation also produces a misleading claim of account replacement.

Reviewed base f7a3342f9e7b3e60317af1391808add8631d4f10.

## What Changes

- Recognize a verified Ultra subscription across the native interfaces and expose the supported tier through the existing plan field.
- Check current profile, tenant, login and plan independently. Distinguish missing evidence from positive replacement and preserve real weekly-only limits.
- Keep existing consent, profile isolation, private terminals and scheduled read boundaries. No new settings or credential access.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `worker-usage` — Handle the verified Max 20x and Ultra representations of an existing login and avoid claiming an account change when identity evidence is temporarily unavailable.

## Impact

Linux Worker inventory and detached quota checks, existing Hub subscription projections, and the optional status-line integration. The Worker release contains Linux archives and packages only. The existing Hub accepts the new observations without a wire change. Hub monitor continuity is delivered separately.
