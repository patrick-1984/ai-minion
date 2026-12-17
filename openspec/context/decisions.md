# Contract decisions

## D1 · Adopt the existing system directly

The first baseline describes the [public v0.35.13 source](https://github.com/patrick-1984/ai-minion/commit/150614073d3c6a26fc45c583b30234b11c0f833a). The adoption objective was to preserve current behavior across Hub, Workers and clients. The maintainer chose a native baseline instead of inventing a historical backlog of completed proposals. Historical evidence is retained in [the chronology](history.md). Future changes use native change directories.

## D2 · Keep architecture, behavior and execution evidence distinct

The architecture spine retains design constraints. OpenSpec owns observable rules and examples. The operation catalog owns types and published interface names. Test results are observations of a revision and environment. These obligations can conflict. Keep the discrepancy visible and resolve it against real behavior and the owner’s decision before promoting an alternative.

## D3 · Make the model portable

The index, graph annotations and checks are local to Minion. The public OpenSpec CLI validates the native format. Python reads the current scenarios, Go enumerates registrations, and an offline page presents the result. The public workflow uses no private plugin, centralized account, background updater, provider key or mandatory agent-specific hook. A runtime checker cannot authenticate the person who submitted an observation.

## D4 · Preserve separate authorization and recovery boundaries

The following distinctions are intentional and grounded in the implementation.

- An approved enrollment, a connected link, a policy acknowledgement and permission to operate on a particular session are separate states. A restricted connection can be available for diagnosis without admitting normal work.
- A CLI login key does not establish a browser session. A pending temporary-password change restricts the browser’s next actions. A session selection in the browser cannot establish a Worker-local pane identity.
- Usage reporting and console sharing have independent rules. Approval can enable metadata while native profile edits still require enrollment permission. In a compatible legacy welcome without a usage policy, the normal connection can remain usable with reporting off.
- A delivery acknowledgement does not settle a later operating-system installation. The Android app, optional controller and native Worker verify different evidence. Device-control availability is separate from device-owner management.
- A matching cached native write receipt protects against duplicate delivery for ten minutes. An expired ID can be used again. Missing evidence after possible delivery requires reconciliation before a retry.

See [cross-process contracts](../specs/interactions/spec.md) and [the verification boundaries](gaps.md) for tests and limits.

## D5 · Bound discovery and make drift visible

A file has one primary owner for lookup and can have many direct scenario references. The registration inventory captures both runtime and static declarations. Changes to implementation helpers need review even without a new registration. A selector’s presence demonstrates traceability only. The project keeps the checks in the normal lint path and publishes no raw observation data through those checks.

## D6 · Make subscription refresh a separate owner decision

The Hub and Linux Worker maintainers own [subscription monitoring](../specs/subscription-monitors/spec.md). Existing account discovery, sharing and preferred source selection retain their previous meaning. Activating a monitor is an additional browser-only choice. The selected session can still serve ordinary work. An old designation cannot follow a new session, login or owner. Migration 0066 starts with no selections and a restored backup pauses existing ones.

Use native Codex quota reads. An unqualified ping every five minutes could consume context, interrupt a real task or spend on the wrong account. Instead, the Hub periodically checks a bound profile and reserves at most one eligible attempt for a stale Anthropic subscription. A different session's observation can cancel the need to prompt even when the owner prefers another display source. Only an affirmative match and new usable measurements settle authentication and quota respectively. The sign-in signal never depends on terminal prose. Automatic messages have no user-supplied payload and retain all ordinary write guards.

The Worker must recognize the input editor, verify the live pane and account before submission and report uncertainty after possible input. The Hub holds a potentially delivered prompt across restart. The request to avoid tool use cannot change a harness's own permissions. Unknown destinations, incomplete status or unsupported platforms therefore defer instead of entering text. These rules narrow one opt-in path and replace no interactive write rule.

## D7 · Authenticate each RDP connection and delegate a live desktop

The Hub and native client maintainers own [RDP desktops](../specs/rdp-desktops/spec.md). An administrator chooses the endpoint and sees its certificate in their own Hub sign-in. Scope a saved fingerprint to their account and canonical endpoint. A self-signed or otherwise unverified leaf requires an explicit comparison. Only the exact remembered leaf can reconnect silently. Recheck trust after negotiating the actual transport, before relaying a password to the RDP child.

Keep each protocol connection in a separate headless child on the Hub host. An explicitly granted Worker can view, control or transfer clipboard text during that sign-in. Its grant is separate from terminal sharing and expires with the connection. Preserve the native pixel geometry and send only visible damage. A fixed region is useful for inspection but cannot isolate an application. Treat remote pixels and clipboard content as untrusted input.

## D8 · Keep profile identity, quota evidence and harness updates independent

A Worker can observe an active profile without sharing its console. The Hub and Linux Worker maintainers map [profile attribution](../specs/worker-linux-profiles/spec.md), [native measurement](../specs/worker-usage/spec.md) and [monitor maintenance](../specs/subscription-monitors/spec.md) separately. Enrollment ownership and private aliases never substitute for the harness account.

Use a native account lease for compatible Claude Code and Codex limits. An experimental Claude reader must advertise the supported control interface before a quota query. Preserve separate per-window measurement times when a reply omits older data. Never present a freshly discovered login as a measured limit or a known zero.

Maintenance is a separate, revocable choice on one saved monitor. It cannot change sharing. The Worker can update a verified user installation, resume a proven idle Claude session or replace an owned Codex account reader. These are separate outcomes. A package change never proves that an interactive Codex thread restarted. A late response cannot adopt a changed profile.
