## Why

Since v0.35.28 a click on a Usage row opens its Details. Moving rows to a token bucket still sat behind a hidden Move to bucket mode, so owners could no longer find how to select sessions or accounts for a bucket. The UX directive asks for one-action flows without mode switches.

## What Changes

- Show a checkbox on every row of Accounts, Sessions and Subscriptions in the owner's own view. Subscriptions rows are provider accounts, so they use the same provider-bucket form; one checkbox per account, not per allowance line.
- Ticking a row shows the existing move bar (destination, count, Move, Cancel) at once; no ticks hide it. Cancel and Escape clear the ticks. The Move to bucket button is removed. Move in bulk stays in Accounts and Sessions.
- The whole checkbox cell toggles its row and never opens Details. A row click opens Details while rows are ticked and keeps the ticks.
- Automatic refresh waits while at least one row is ticked.
- Subscription monitors, Workers, Activity and Hourly snapshots get no checkbox: their rows are not sessions or accounts that the bucket form assigns.

## Capabilities

### Modified Capabilities

- `hub-usage` replaces the named bucket mode with always-visible row checkboxes and extends it to Subscriptions.

## Impact

Start from the v0.35.29 integration branch (3457aa3a). Only the Hub image changes: template, client script and style sheet of Usage. `POST /usage/bucket`, bucket kinds, permissions, the Worker protocol and stored data are unchanged.
