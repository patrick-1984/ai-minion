# Design

## Context

Today a desktop is an in-memory lease owned by the creating administrator browser session. Its delegations are an in-memory map keyed by Worker, pinned to the Worker's enrollment generation (`workers.rdp_epoch`), and die with the lease. Worker calls arrive without a source session; terminal grants never apply. The independent design review (R1) required a desktop resource with its own grant decision, clipboard separate and off by default, a fixed owner, a direct administrator session without act-as, exact grant revision rechecks, a lifecycle revision with a cancellable opening slot, and exclusion at the authoritative boundaries.

## Decisions

### A separate table instead of a `workers` row

A saved desktop is a row of `rdp_desktops`, not of `workers`. Its UUIDv7 is the desktop Worker ID in every inventory. Because the row is not in `workers`, every existing reader of that table (handshake and enrollment, reassignment, policy and access maps, API-key bindings through `authz.WorkerResource`, session-grant endpoints through their foreign keys, usage, diagnostics, retention, update and invitation code) excludes it by construction, and the registry, signed hello facts and transport metrics stay genuine. A desktop consumes no Worker number. Alternatives: a `workers` row with a placeholder key and a discriminator would need a filter in about forty readers and a proof for each; rejected as the larger attack surface.

The inventory merges desktops only at the `workers_list` operation boundary, for the owner, with `online` false (transport) and an additive `desktop` object carrying readiness. Internal callers of `Router.ListWorkers` (usage, grants, master calls) never see them.

### Routing guard

The API dispatcher asks a registered desktop guard before deciding any non-desktop operation. If an argument member ending in `worker_id` (including an `ops.Target`) names a saved desktop of the calling user, the request is refused with `unsupported_op` and a message that names `rdp_list`. Any other caller meets the ordinary lookup, which answers `not_found` as for an unknown Worker, so existence does not leak.

### Owner and authority

The owner is fixed by a trigger (`rdp_desktop_owner_fixed`). Every management change (save, pause, delete, grant) re-checks in its write transaction that the session is a current direct administrator browser session of the owner without act-as (the existing `rdpAllowed` predicate). Unattended authority has its own generation, `rdp_desktops.authority`, advanced by triggers when the owner loses the last admin role row, is deactivated, must change the password or changes credentials. A lease captures the revision and the generation and is valid only while both are unchanged and the owner is still an active administrator; a re-promotion does not revive it.

### Lease and lifecycle

A lease of a saved desktop carries a binding `{desktop, revision, authority}` instead of a browser owner. The ten-second check, every content and effect boundary and the password release use `RDPDesktopCurrent`. Sign-in of a saved desktop uses the stored address, user name, domain and size, takes the single opening slot of that desktop (a second sign-in is `busy`) and rechecks the binding before releasing the password and before publishing. Pause and delete commit first, then cancel the opening slot and retire the lease. Trust changes keep the existing pin-revision fence. Hub restart retires every lease; the in-memory readiness is lost, so desktops show `sign_in_needed` and nothing reopens.

Live Save promotes the existing lease: under its effect lane and clipboard barrier the Hub releases a held drag, closes the old lease (its ad-hoc shares and receipts end with it) and installs a new lease with a fresh public ID on the same child, bound to the new desktop. The child keeps its private ID; observations are translated. The login metadata (user name, domain, size) is kept on the lease from the open request; the password is not.

### Grants

`rdp_desktop_grants` holds one grant per (desktop, source Worker): access view or control, clipboard read, clipboard write (write requires control), a revision and the source's `rdp_epoch`. Every change deletes the previous grant (its ID goes to the withdrawal list) and inserts a new one with a new ID and revision, so a restored older copy cannot revive a withdrawn or wider grant. The broker builds the grant on each call from the current row and compares it exactly after waiting (`still`). A revocation commits, then takes the desktop's clipboard barrier and effect lane, so an admitted copy or write finishes before the call returns and later ones are refused; held drags are released by the existing path.

Clipboard read is required for `rdp_clipboard_get` and for the source of `rdp_clipboard_copy`; Control plus clipboard write for `rdp_clipboard_set` and the destination of a copy.

### Restore

Desktop deletions and grant revocations are new withdrawal kinds (`rdp_desktop_removed`, `rdp_desktop_grant_revoked`) applied at Hub start and after `minion hub restore`. Nothing is ever reopened automatically; there is no stored password.

## Boundaries

No stored credential, no unattended reconnect, no session-scoped grant, no Everyone source. The Worker protocol and binaries are unchanged. Writer isolation is per source Worker: two programs on one source Worker driving the same desktop share one writer identity (documented).
