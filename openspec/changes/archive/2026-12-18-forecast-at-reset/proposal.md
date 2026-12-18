## Why

Fixed forecasts can all stop at the next reset, and a weekly account may have several days left. Readers need to know where their current allowance would finish if its last six hours continued.

## What Changes

- Estimate usage immediately before each provider reset from the most recent comparable six-hour interval. Show the actual interval when only a shorter history is available.
- Show a separate At reset forecast in Subscriptions, Accounts and Details, including projected demand above the cap and the basis for conditional estimates.
- Return the same result from the authorized account read and send the calculated figures through the existing configured metrics reader.
- Let members open the existing Details panel from the row without interfering with controls or the original button.

## Capabilities

### Modified Capabilities

- `hub-usage` adds a per-allowance reset forecast and a row shortcut for Details.
- `observability` exports the same authorized calculation with bounded labels.

## Impact

Start from v0.35.27. Only the Hub image changes. Keep the three fixed horizons, current authorization rules, private settings and Worker protocol. No new provider requests, database migration or metrics destination.
