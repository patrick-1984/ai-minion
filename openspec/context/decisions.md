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
