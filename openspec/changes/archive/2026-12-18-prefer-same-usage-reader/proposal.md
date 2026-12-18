## Why

Several Workers can see one subscription. When a different Worker wins each scheduled check, the visible source often lacks a comparable reading from the previous hour. A Codex inventory can also interrupt an active Claude comparison on the same host.

## What Changes

- Give the successful automatic reader the first 15 seconds of the next due interval. Allow another eligible reader to take over after that.
- Keep claims exclusive. Preserve source choices, deadlines and provider cooldowns.
- Keep inventory invalidation specific to the affected provider.

## Capabilities

### Modified Capabilities

- `hub-usage` keeps a continuous source for comparable measurements whenever possible.

## Impact

Only the Hub changes. The existing Worker contract, number of requests, account scope and independent histories remain intact. No dormant period is filled with inferred measurements.
