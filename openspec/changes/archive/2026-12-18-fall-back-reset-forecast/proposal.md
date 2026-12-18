## Why

An allowance can show +6h, +12h and +24h forecasts while At reset stays blank. This happens when no reading lies inside the last six hours: a new source, a pause in reporting, or a single native check. The fixed forecasts already fall back to the cycle average; the reset estimate did not.

## What Changes

- Keep six hours as the preferred basis. Without it, use the retained reading whose distance is closest to six hours, shorter or longer, within the 24 hours of kept history.
- Without any usable earlier reading, use the average since the allowance started, with the same minimum elapsed time as the pace comparison.
- Name the basis in the API (`basis`), in Details and in the guide. The existing marker for a basis other than six hours stays.

## Capabilities

### Modified Capabilities

- `hub-usage` extends the reset forecast with a named fallback order.

## Impact

Start from v0.35.28. Only the Hub image changes. One optional response field is added. Metric names and labels, authorization, the Worker protocol and stored history are unchanged. No new provider requests or migration.
