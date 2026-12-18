## Why

An administrator can open an RDP desktop on the Hub and share it with a Worker, but the desktop exists only while the creating browser session is signed in and only for one connection. Its grants vanish on every reconnect, so agents cannot rely on it. The owner asked to save a desktop as a registered Worker, also when it is unreachable or was never connected, and to let agents on different Workers use two such desktops in parallel.

## What Changes

- **Save as Worker.** The RDP Desktops page saves a desktop definition (address, port, user name, domain, size, name; never a password) as a Hub-hosted desktop Worker with a fixed owner, in one action from the New connection form or from a live desktop. Saving is idempotent under a client key and works when the desktop is unreachable. Names are generated, valid and unique for the owner, also for the same host twice and for IPv6.
- **Inventory without terminal authority.** The desktop Worker is listed on the Workers page and in `workers_list` with an additive `desktop` state (online, offline, sign_in_needed, review_certificate, unreachable). It is stored outside the enrolled Worker table, so handshake admission, enrollment, reassignment, policy and access maps, API-key bindings, session grants, usage, diagnostics, retention and updates never see it. A generic Worker operation that names it returns `unsupported_op` to its owner with a message that names `rdp_list`.
- **Lease owned by the saved desktop.** The owner signs in from the browser as today (password used once, existing certificate review). The live lease then belongs to the saved desktop: it stays up after the browser session ends while the owner is still a current administrator, and ends on Hub restart, pause, delete, trust change or loss of administrator authority. After a restart the desktop shows `sign_in_needed`; nothing reconnects by itself.
- **Durable desktop grants.** The owner's direct browser session grants one approved Worker View or Control, with clipboard read and clipboard write as separate choices that default off. No Everyone source, no session scope, no desktop as source. Grants survive reconnects. Admission binds to the exact grant ID and revision, the source enrollment generation, the owner authority and the live lease, and is rechecked at dispatch and content release; revocation drains pending effects and either end of a clipboard copy.
- **Parallel use.** Each saved desktop has its own lease. `rdp_list` adds `worker_id` and `worker_name` to each desktop.
- **Lifecycle.** Delete and pause go through the desktop lifecycle with a definition revision and one cancellable opening slot. Desktop deletions and grant revocations join the withdrawal list, so a restored backup does not revive them.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `rdp-desktops`: saved desktop Workers, their lease, durable grants, lifecycle and the management actions.
- `hub-worker-routing`: generic Worker operations that name a saved desktop are refused at the authorized routing boundary.

## Impact

Base: `main` at 6aa3ad3e. Hub only: store migration 0073 (additive, no password column), the RDP broker, the `rdp_manage`, `rdp_list` and `workers_list` results (additive fields), the dispatcher routing guard, the RDP Desktops and Workers pages and the RDP guide. The Worker protocol and Worker binaries are unchanged. Artifacts: `hub-image`; native Hubs receive it with `worker-linux` and `worker-packages` (the integrator selects the release). An additive migration means an older Hub binary refuses the upgraded database (`schema_too_new`): roll back the binary together with the pre-migration backup.
