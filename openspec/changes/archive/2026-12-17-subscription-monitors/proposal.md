## Why

An owner may leave an ordinary agent session signed in primarily to monitor subscription use. Passive Claude limits can age out when there is no real turn. Today a missing reading alone cannot tell the owner that this session actually needs sign-in. A session must remain available for normal work, and recent activity from another session on the same account should make a paid check unnecessary.

Base revision `8a8f60decaa0fe6a7116c6c27bed97c9d79546dc`. The owner requested designation, a sign-in alert, a roughly five-minute schedule and a minimal fallback prompt. The implementation team chooses the eligibility, timeout and recovery boundaries in the design.

## What Changes

- Let the Worker owner mark or unmark a live session on the Hub Usage page. Keep grants, sharing, preferred data sources and bucket membership independent.
- Show a private status for each marked session and a persistent error when that session has affirmative sign-out evidence. Keep unavailable data, account changes, quota exhaustion and expired access distinct.
- Check marked sessions on a five-minute schedule. Prefer the existing native Codex reader. Count genuine new account observations across sessions and suppress artificial work during recent use.
- For a stale, verified Claude subscription with an effective exporter, allow one short, guarded turn in an idle, shared, explicitly designated Linux tmux session. The fixed message asks for a text-only response. It contains no user input and leaves the harness permissions intact. An active check can consume tokens and produce a conversational turn.
- On missing capability, a changed identity, private or busy input, a stale draft, or uncertain delivery, retain the guard and report the limitation. No automatic authentication or collection of credentials.

## Capabilities

### New Capabilities

- `subscription-monitors` covers owner designation, periodic account-level evaluation, login evidence, safe refresh and readback.

### Modified Capabilities

- `worker-session-operations` gains a separate guarded path for a fixed quota prompt while retaining ordinary send semantics.

## Impact

A Hub migration, Usage UI and API, scheduler, protocol capability and Worker-side validation are required. The initial active adapter targets Linux tmux. Other Workers keep existing reporting and console behavior. A generic API-key label is insufficient evidence to authorize a paid turn or to claim subscription capacity. A stale title, a renamed or recreated session, a changed profile, a login prompt or a busy editor must never redirect a scheduled message to somebody else's work.
