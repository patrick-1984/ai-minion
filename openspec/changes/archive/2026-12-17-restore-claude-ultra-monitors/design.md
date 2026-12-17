## Context

The public release at f7a3342f9e7b3e60317af1391808add8631d4f10 compares a native family identifier with a display title. Claude Code 2.1.349 and 2.1.351 can return `max`, `Claude Ultra` and `max` for one verified Max 20x subscription. The [provider's plan description](https://support.claude.com/en/articles/17728952-what-is-the-ultra-plan) describes the rename and weekly quota. A weekly-only response is valid.

## Goals / Non-Goals

Preserve one account identity per verified login and tenant. Obtain genuine quota without console sharing, user input, profile edits or attaching a result to a different account. Preserve the existing status-line and private account boundaries. No new Hub requirement, credential parser, account switch, model request, installer or protocol field.

## Decisions

1. Recognize the native Max family with positive `max_20x` tier evidence as Ultra. Accept either its family or display name at initialization and quota readback. A generic Max account, including Max 5x, cannot borrow that exception. The display name never becomes an account ID. Both login checks must still match the selected subscription.
2. Keep the same active profile, provider, home mode, account ID, tenant evidence, login label, plan and file-generation checks. A bookkeeping-only rewrite can be verified by the bounded native login checks if a credential file is present and unchanged. Keep passive session attribution strict.
3. Return unavailable for absent or expired proof, a cancelled lookup or missing metadata, and keep account_changed for an observed contradiction. Never convert a missing reading into zero. Publish only supported windows with their existing ages and with no raw diagnostic text.

## Risks / Trade-offs

The vendor control exchange is experimental. Older versions can omit some fields. Unknown plan mismatches stay ineligible. A prior rejection can leave an older Hub waiting for its retry deadline. The Hub continuity change treats recovery separately.

## Migration Plan

Deploy Linux archives or distribution packages with the current Hub. Existing enrollment, keys and profile folders stay in place. On reconnect the Worker rediscovers the active subscriptions. Verify general weekly quota, separate accounts, refusal controls and no console activity. No data migration.
