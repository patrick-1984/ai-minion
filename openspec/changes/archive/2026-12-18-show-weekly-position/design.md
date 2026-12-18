# Design

## Context

Subscriptions and Accounts share a preview for individual allowances. The Hub already knows the response time, the reported duration and the reset instant. The percentage consumed may have been measured earlier.

## Decisions

Use the same window validation and elapsed fraction as the pace calculation. Compute time from the Hub's observation time for the page and the window boundaries. Keep the line on a known current week even at zero or full consumption or when the measurement is stale. Keep stale and exhausted status labels intact.

Overlay a small vertical red stroke on the existing meter. The position is a percentage of the rendered track, so the two stay aligned across screen sizes. A text equivalent identifies elapsed time. The existing minute refresh advances the position. No additional polling or browser clock is needed.

## Boundaries

Keep the existing compact layout when bars are hidden. Do not extrapolate a new week from an expired reset or infer a duration from an account label. Retain compatibility with existing Worker reports and older readers. Keep optional calculated fields on the Hub response only. No new provider request, prompt, or Worker build is needed.

## Supporting decisions

A viewer needs one comparable timeline for each allowance. Use the Hub response clock for elapsed time and time to reset. Anchor projections to measurements within that same cycle. Show the rate relative to a uniform budget, expected quota used and a risk category at 6, 12 and 24 hours. Distinguish stale, unavailable, early and crossing-reset cases. Do not mix account, plan, source or allowance histories.

Keep the fresh-only mean unchanged. If no fresh reading exists, return a separate last-known mean and age range from usable observations in still-open windows. Preserve all coverage counts, grouping and access checks. Expired and inferred values cannot stand in for observations.

Use the existing per-viewer account operation for a private display name and numeric order. Keep the native identity clear. The compact Worker identifier resolves to the authorized full name on focus or hover. Preserve the active filters when saving and apply numeric order before pagination.

## Previous hours and current position

Report the signed difference between the consumed share and elapsed share in percentage points, plus a relative rate difference in percent. Positive values indicate faster spending. Distinguish the position now from the rate through the latest measured instant. Report the latest comparison as historical when the observation is old. Historical comparisons end at the measurement and use only genuine earlier readings for the same cycle near the requested lookback. Never backfill from a future projection, another source, a reset or token totals. The Hub keeps bounded checkpoints and one exponentially smoothed recent rate per allowance in the private account record. Give each recent rate less weight as the forecast horizon increases. Absolute dates shown to people use Warsaw time.

Group the principal counters in a compact line above the tables. Show a subscription once according to its most constrained current allowance, distinguish missing data and show token counts only with a known scope. Never add together model and general allowance percentages or turn an absent reading into a zero.
