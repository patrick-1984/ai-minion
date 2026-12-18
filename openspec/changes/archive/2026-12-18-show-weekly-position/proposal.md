## Why

A weekly allowance can start on any day. Readers comparing accounts need to see how far each subscription has progressed through its own week beside the amount used.

## What Changes

- Place a thin red line at the current time on each known weekly bar in Subscriptions and Accounts.
- Keep measured usage, pace, scope and reset text intact. Skip the line when the current window cannot be determined.

- Show remaining time, quantitative pace and 6, 12 and 24 hour consumption forecasts for each current allowance. Expose the same calculations on the authorized Hub usage API.
- Keep a fresh mean separate from a clearly labelled last-known average when every usable reading for that limit is stale.
- Shorten the source Worker column, expose the full name on demand, and make display names and numeric ordering easy to edit in either account list.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `hub-usage` specifies per-allowance timing, pace and forecasts, last-known averages and private account preferences.

## Impact

Start from v0.35.20 at 93e172a0deb33363aa7a71b9957c27ed9672467c. Only the Hub image is required. Extend the Hub read result with optional metadata, use the existing private preference operation and keep the Worker protocol, clients, and collection schedule unchanged.

Refresh must update the visible list and expanded read-only averages without a manual page reload. Preserve drafts and the existing collection limits.

Show subscription health at a glance and include available reported token counts. Keep at-a-glance numbers consistent with the authorized API across pages, accounts and Worker filters. For each allowance, separate time ahead or behind budget, recent measured activity and future projections. Explain old observations and resets in plain language.
