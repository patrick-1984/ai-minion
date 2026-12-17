## Context

An unrecognized harness can be a short-lived process scan gap. Native quota belongs to an account. Monitor permission belongs to a particular owner, Worker, session, running harness and profile. A saved selection can stop even while weekly quota is current.

## Goals / Non-Goals

Preserve safe monitoring on missing information. Refuse prompt or maintenance work when the identity is unverified. Keep real login, process, owner, session and restoration boundaries. No new authority from account labels or from merely refreshing a page.

## Decisions

1. Check positive contradictions before missing fields. A blank harness alone receives a retryable unavailable status. The next check still requires the correct binding and identity. Existing explicit sign-out checks for the same binding remain possible.
2. Use the existing owner-only Hub selection operation. An enable with an explicit old revision and current nonempty identity is a deliberate resume. In one transaction check the saved revision, current session, owner, provider, harness and matching account. Replace only the explicitly selected binding. Preserve pending prompt holds and cooldowns. Leave maintenance off and reject late acknowledgements. A different account requires a separate selection.
3. Display the difference between read-only quota collection and optional typed refresh. Give the owner a resume action only with matching evidence.
4. Only a verified Ultra account with a prior identity failure is eligible for a shortened retry. Honor the ordinary minimum interval, source preferences and provider rejection delays. Do not create credentials or readings.

## Risks / Trade-offs

A stopped selection might predate a restore, so the Hub cannot infer new permission. Missing or inconsistent evidence has to stay inactive until a supported check can establish identity. The durable approval is withdrawn if the owner loses access.

## Migration Plan

Deploy the Hub after the Linux reader or update the Worker from the new Hub. Existing active session selectors and update choices remain. Previously stopped selections require an owner action. Verify the stopped, unavailable, current and replacement cases on an isolated Hub.
