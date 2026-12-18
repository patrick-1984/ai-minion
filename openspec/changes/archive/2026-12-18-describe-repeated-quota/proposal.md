## Why

An idle subscription can keep returning an unchanged allowance. After fifteen minutes a reader sees an older measurement even if the native account check recently returned this exact value. Operators need to distinguish a recent response with an unchanged value from a missing response.

## What Changes

- Track the last successful native check separately for each returned allowance. Make it clear when a repeated value may be cached.
- Show a labelled conditional budget and forecast only when a recent verified check reported the same allowance and utilization in its current interval.
- Preserve the original measurement clock, aggregate coverage, measured history, eligibility and all provider schedules. Keep the web view and authorized Hub API consistent.

## Capabilities

### Modified Capabilities

- `hub-usage` distinguishes a measured change from a recent unchanged native check.

## Impact

Start from v0.35.22 at 81b75cb9053595f81b96ac7c795e6650d2e1b46b. Only the Hub image needs to change. Reuse the current account retention and authorized selection. No new polling, account requests or model turns.
