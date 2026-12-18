# Tasks

## 1. Hub preference and schedule

- [x] 1.1 Add migration 0072 with the default-on preference, the independent job fields and the retirement trigger. Verify defaults, owner choice, revision fence and audit with `TestUsageContextClearPreferenceDefaultAndOwnerChoice` and the upgrade with `TestUsageContextClearMigrationSchedulesExistingSelections`.
- [x] 1.2 Claim at most one due clear per Worker, excluding quota checks, harness updates and handoffs. Verify with `TestUsageContextClearExclusionAndRetirement`, `TestUsageContextClearHoldsAnUnansweredDispatch` and `TestUsageContextClearOnlyClaude`.
- [x] 1.3 Dispatch only to a capable Worker after an audited reservation and record each outcome. Verify with `TestUsageContextClearSchedulesAndRecordsOutcome` and `TestUsageContextClearOnlyScheduledOnOneCapableWorkerLink`.

## 2. Worker guarded clear

- [x] 2.1 Serve `usage_context_clear` only on the authenticated scheduler link and announce `usage.context_clear.v1` with guarded tmux input. Verify with `TestUsageContextClearWireRefusesIndirectCallers` and `TestUsageContextClearIsPrivateAndTyped`.
- [x] 2.2 Type `/clear` only into the verified idle, detached, shared session with an empty editor and confirm the new conversation. Verify draft, running turn, pending schedule, attached client, unshared, preview-only, other session, other binding, recent, fresh, unconfirmed and wrong process cases with `TestUsageContextClearClaudeTmux`.

## 3. Surfaces and verification

- [x] 3.1 Show the preference with one passive line, the outcome, the last clear and the next check in Details. Verify with `TestUsageMonitorKeepContextSmall` and `TestUsageMonitorContextExplainsWhyNot`.
- [x] 3.2 Run the Hub scheduler against a real Linux Worker with `TestLinuxUsageContextClearScheduler`.
- [x] 3.3 Fix the review findings: session name in the tmux command, one lifecycle snapshot revalidated after the receipt, exact-account proof, unresolved withdrawal, offline preference changes and checkbox restore, overdue upgrade, revision-independent attempt, typed pre-execution refusals, clear-specific confirmation and no due time for Codex.
- [x] 3.4 Document the behavior in the usage guide, refresh the registration inventory and regenerate the schemas.
