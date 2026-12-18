# Design

Use the last ready collector and its existing due time. For a normal automatic query, only that Worker may claim during the first 15 seconds after the existing deadline. This covers several five-second collection loops and bounds the extra wait if the previous source is offline. The condition participates in account selection so another due account remains eligible. A refresh or a new selection enters the existing waiting state, with normal cooldowns and permissions. An explicit source remains binding.

Keep each Worker's history local to that source. An automatic handoff grants no access to the prior reader's records. A check that omits an allowance still cannot confirm it. Rediscovering Codex profiles must not revoke a separate verified Claude account purely because it shares a Worker.
