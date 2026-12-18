# Design

The stored receipt is separate from the collector's current attempt. While waiting, match the last completed probe on the active source. While a successor lease is valid on that same source, verify both the new lease interval and the earlier probe. Evaluate both against the same snapshot time used for allowance freshness. The existing source and lease triggers invalidate a handoff, replacement or change in eligibility. Completed results replace the returned allowance set, including clearing a failed or omitted reading.

Preserve the visibility filter, the exact cycle and utilization match, and the original fifteen-minute expiry. No request or lease start can advance the date shown for the previous reply. Keep the latest attempt visible separately in the collector details.
