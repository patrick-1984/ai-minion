## Context

See [usage reporting](../../../specs/worker-usage/spec.md), [profile selection](../../../specs/worker-linux-profiles/spec.md), [Hub usage](../../../specs/hub-usage/spec.md) and [input guards](../../../specs/worker-session-operations/spec.md). An approved connection permits baseline usage. It does not imply console access. A preferred source today is a passive choice and must never turn on paid work.

## Goals / Non-Goals

Owners choose an additional role for a session, see why it cannot refresh, and get current quota when the selected account and harness support a safe measurement. Keep active monitors off by default. Avoid new third-party services, automatic sign-in, provider secrets, remote console exposure, generic keepalives and terminal input on unsupported clients.

## Decisions

1. Bind an opt-in to a live, owner-scoped usage session and the expected account. A Linux Worker supplies an opaque binding for its current foreground pane and harness process. Check the owner, approval, session, process, harness and account again before input. A user switching accounts or replacing the process must reselect. An old Worker can remain visible without granting it a new input path.
2. Keep the existing five-second usage collection and native Codex limit poll. Evaluate monitors about every five minutes and use the existing fifteen-minute source-age policy for billing decisions. A heartbeat, repeated unchanged status, attempted send or acknowledgement cannot make account data fresh. Use persistent claims and a per-account cooldown across sessions and Workers. On a missing or uncertain result, do not repeat a potentially delivered prompt unless fresh evidence arrives or the owner deliberately re-arms the monitor.
3. The Hub owner acts in their own browser session. Re-evaluate the saved designation under current authority on each dispatch. No act-as, API key, Worker or other user's grant can create that opt-in. Positive, profile-specific sign-out evidence raises a persistent private error. A timeout does not imply logout.
4. An authenticated Worker metadata check returns only a typed disposition. An eligible input is an ordinary authorized session write with an extra negotiated, non-forceable guard. Reuse the Worker request lock, policy checks, receipt and audit path. Require a live unambiguous Claude input prompt, a working integration, verified login, no draft, no busy work and no visible dialog. Recheck before submission. Never fall back to a plain send. Native OpenAI checks do not need a prompt. Usage-only accounts remain visible with an honest explanation if no refresh can yield a quota.
5. The visible consent line discloses the fixed message, timing, possible token cost and how to stop. Console privacy, sharing and ownership remain authoritative. Do not retain terminal contents, auth output or local paths.

## Risks / Trade-offs

A short prompt can still use context tokens. Prefer a native reader and suppress paid calls on new observations or recent work. Application input and terminal state are asynchronous. Reject unsupported layouts, active clients and inconclusive state, and stop on partial or uncertain transmission. Protect restored installations against reactivating stale designations. Exercise the changes with synthetic providers and private terminal sockets. Keep the application release independent of the OpenSpec baseline.

## Migration Plan

Default existing Workers to no active monitors. Apply the forward Hub migration, deploy compatible components and enable new writes only where the Worker advertises support. A user can remove a designation to stop future checks. For rollback preserve the pre-migration backup and restore through the supported procedure.

## Interface and recovery details

- The browser submits the displayed Worker, session, account and process binding. Stopping requires the saved revision. A stale selection conflicts. The owner sees one mark action or one stop action with no extra checkbox.
- A due row receives one minute of exclusive ownership. A Worker target expires after 30 seconds. The Hub schedules the next ordinary eligibility check in five minutes. Each sweep has four concurrent slots and handles at most 32 due rows. Native Codex queries retain their existing account-wide leases and cooldowns.
- Only a usable provider measurement can release a possible delivery automatically. A completed turn defers paid work for 15 minutes. A measurement received from another approved Worker can suppress input independently of the selected display collector. The dashboard never copies another owner's reading time into a private monitor.
- A typed authentication rejection from the exact process is distinct from billing, timeout and quota failures. A later successful turn on the current generation together with the expected account can clear it. A native logout needs a verified sign-in. There is no password, key or authentication flow on the Hub.
- The Linux adapter compares the foreground process and birth, session instance, signed-in profile, live policy and editor. It requires a working exporter, an activity registry, no pending scheduled wakes and corroborating local state within one hour. Unknown status is a deferral. It checks the fixed staged text again before Enter. Only editor input that tmux can bind to the selected pane is eligible. On 3.0a the attachment count can omit a control client, so automatic input requires 3.1 or later.
- Delivery can still race application-internal events. A fixed request is a real turn, subject to the model's existing context and tool permissions. A potential delivery remains on hold through restart until a measured reading or deliberate owner re-selection. Re-selection preserves the account cooldown. Restored settings begin suspended.
- A source with no matching process binding can suppress unnecessary input. Only a new, usable account reading correlated to a bound live source can authorize a fallback or settle possible delivery. Temporary reconnects, cursor changes and deadline expiry defer one attempt. A positively changed identity requires re-selection.
