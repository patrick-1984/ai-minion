# Minion behavior and process map

Minion can run locally or connect multiple Workers to a Hub. Its [current specifications](specs/) describe the behavior visible to people, clients and other components. For implementation constraints use the [architecture spine](../docs/architecture/ARCHITECTURE-SPINE.md). For the HTTP schema use [OpenAPI](../docs/api/openapi.json).

**Start with a question.** A session can contribute subscription metadata while its console is private. A connected Worker can still be awaiting approval. An installer can accept a request without changing the running build. Each has a different decision point and a different way to verify the result.

| Question | Follow the decision |
| --- | --- |
| Why does a new Worker appear online but refuse operations? | [Enrollment](specs/hub-enrollment/spec.md) → [Connection](specs/hub-worker-connection/spec.md) → [Local enforcement](specs/worker-policy/spec.md) |
| Who can type into a session? | [Grants](specs/hub-session-access/spec.md) → [Routing](specs/hub-worker-routing/spec.md) → [Pane and write guards](specs/worker-session-operations/spec.md) |
| Can an interrupted write be retried? | [Receipt lifetime and uncertainty](specs/interactions/spec.md#requirement-bound-terminal-replay-by-receipt-lifetime) → [Transfer publication](specs/hub-file-transfer/spec.md) |
| Why is a quota missing? | [Worker reporting](specs/worker-usage/spec.md) → [Linux profile resolution](specs/worker-linux-profiles/spec.md) → [Hub account collection](specs/hub-usage/spec.md) → [Meter readback](specs/worker-usage-readback/spec.md) |
| Why can a signed-in Claude profile still have no quota? | [Profile evidence](specs/worker-linux-profiles/spec.md) → [Structured usage and status line](specs/worker-usage/spec.md) → [Measurement age and display](specs/hub-usage/spec.md) |
| What can a monitor update or restart? | [Selection and revision](specs/subscription-monitors/spec.md) → [Private routing](specs/hub-worker-routing/spec.md) → [Supported local handoff](specs/worker-session-operations/spec.md) |
| Why did a marked session request sign-in or skip a refresh? | [Owner selection and scheduling](specs/subscription-monitors/spec.md) → [Guarded input](specs/worker-session-operations/spec.md#requirement-restrict-automatic-quota-prompts-to-the-designated-idle-agent) |
| What did an Android update actually do? | [Hub attempt](specs/hub-android-updates/spec.md) → [Worker handoff](specs/worker-apk-update/spec.md) → [Android result](specs/android-worker-update/spec.md) |
| How do I trust, view and share an RDP desktop? | [Desktop connection, observation and input](specs/rdp-desktops/spec.md) → [Worker delegation](specs/hub-worker-routing/spec.md) → [MCP images](specs/mcp-tools/spec.md) |
| Why does a desktop tool appear but refuse a call? | [MCP](specs/mcp-tools/spec.md) → [Desktop integration](specs/claude-client-integration/spec.md) → [Grant and revocation](specs/interactions/spec.md#requirement-enforce-a-desktop-grant-at-the-destination) |
| What changes in a scoped release? | [Selection and signing](specs/release-pipeline/spec.md) → [Artifacts](specs/distribution-artifacts/spec.md) → [Installers](specs/distribution-installation/spec.md) |

## Find one path

Run from the repository root with Python 3.11 or later. These lookups and map generation work without a running Hub, a service credential or the native OpenSpec CLI.

```sh
python3 -B scripts/specmap/check.py --find 'op:worker_usage'
python3 -B scripts/specmap/check.py --find worker-linux-profiles.multi-profile-report --json
python3 -B scripts/specmap/check.py --find 'web:POST /s/{worker}/{session}/text'
python3 -B scripts/specmap/check.py --impact internal/worker/agent/usage.go
python3 -B scripts/specmap/check.py --map /tmp/minion-map.html
```

Open the generated HTML file locally. Choose a scenario and follow the arrows in either direction. Search the interfaces or files tab for a route, operation or implementation path. The graph comes from the annotations inside the scenarios. It describes possible transitions under their stated conditions. Traversing an arrow confers no permissions.

For a small context window, begin with `--find` and the default eight results. Then fetch a single transition ID with `--json`. It includes the source files, named test or manual reference, guards and observation fields. Read the surrounding requirement before changing it. The [file index](context/scope.tsv) gives one primary capability for each product file. The [registration inventory](context/registrations.tsv) records the source interfaces independently of their scenario links.

## Research and delivery

- [Workflow](context/workflow.md) covers research, proposals, incident restoration, evidence and publication.
- [History](context/history.md) explains changes in the public source and why some older instructions describe retired behavior.
- [Decisions](context/decisions.md) records the scope and interpretation of this adoption.
- [Verification](context/verification.md) separates source coverage, executed checks, independent observations and manual probes.
- [Gaps](context/gaps.md) lists conditions that remain outside the available proof.

The first baseline was reviewed against [v0.35.13](https://github.com/patrick-1984/ai-minion/tree/150614073d3c6a26fc45c583b30234b11c0f833a). Current rules live under `specs/`. A proposed change under `changes/` does not amend them until it has been verified and integrated.

## Capability directory

Choose the component that owns the decision. For example, an app-install request crosses Android coordination, package policy and result delivery. A user interface can expose a request without having authority to grant it.

### Across processes

- [RDP desktops](specs/rdp-desktops/spec.md) — Trace a pinned Hub connection through a focused browser view, temporary Worker access, clipboard transfer and withdrawal.
- [Cross-process handoffs](specs/interactions/spec.md) — These scenarios follow an object between processes.

### Hub lifecycle and administration

- [Hub runtime and network boundaries](specs/hub-runtime/spec.md) — A listening socket, a live process, a ready application and a verified read-only update trial have different meanings.
- [Hub storage, migration and restoration](specs/hub-storage/spec.md) — The database, encryption key, identity files and independently retained withdrawals form one recovery boundary.
- [Configuration and Hub settings](specs/hub-settings/spec.md) — Operators can tell which source owns a setting, update related fields together and distinguish saved configuration from the configuration currently in effect.
- [Hub identity](specs/hub-identity/spec.md) — The Hub manages a durable signing root and operational signing certificate for its public identity.
- [Hub Diagnostics and Observability](specs/hub-diagnostics/spec.md) — Hub administrators can inspect the effective serving identity, Worker counts, request classification and log-sink status.
- [Hub Audit Trail](specs/hub-audit/spec.md) — The Hub records structured audit facts for security-relevant operations.
- [Remote logging, traffic and compliance](specs/observability/spec.md) — Hub and Worker diagnostics need to remain usable when a remote collector is down.

### People, enrollment and access

- [Hub sign-in and sessions](specs/hub-login/spec.md) — The Hub authenticates local browser users and exposes a polled sign-in for command-line clients.
- [Hub identity-provider sign-in](specs/hub-federation/spec.md) — The Hub uses configured OpenID Connect providers for browser and device authentication, links verified identities under administrator policy, and reconciles provider-derived roles separately from local grants.
- [Hub accounts and credentials](specs/hub-accounts/spec.md) — The Hub manages human accounts, role grants, local credential lifecycle, scoped bearer keys and administrator act-as periods.
- [Hub Worker enrollment](specs/hub-enrollment/spec.md) — The Hub enrolls Worker identities through invitations or sign-in registration.
- [Hub Worker and session access](specs/hub-access/spec.md) — The Hub decides Worker and session access from current ownership, caller kind, sharing state and grants.
- [Hub Session Access](specs/hub-session-access/spec.md) — The Hub authorizes people, scoped API keys and Worker sessions over explicitly selected resources.

### Connections and routing

- [Hub Worker Connection](specs/hub-worker-connection/spec.md) — The Hub admits authenticated outbound Worker links, keeps the current connection for each approved enrollment, and routes only the features that the peer announced.
- [Hub and Worker wire protocol](specs/hub-worker-wire/spec.md) — The wire protocol authenticates Hub and Worker peers, negotiates compatible capabilities and protects channel records and multiplexed streams.
- [Hub Worker Routing](specs/hub-worker-routing/spec.md) — The Hub resolves authorized Worker and session targets, applies live authority and capability checks when opening a lane, and preserves the operation outcome across protocol and application boundaries.
- [Hub Operation Dispatch](specs/hub-operation-dispatch/spec.md) — The catalog defines typed Hub and Worker operations.
- [Worker status, diagnostics and bulk updates](specs/hub-worker-supervision/spec.md) — An operator needs to distinguish an offline Worker, a stale page, a delayed update and a verified result.

### Browser and session workflows

- [Hub Session Views and Compatibility](specs/hub-session-views/spec.md) — The Hub exposes scoped listings, OpenAPI and read-only views of sharing, Worker state and effective access.
- [Hub Session Lists and Events](specs/hub-session-events/spec.md) — The Hub maintains Worker-reported session facts, returns filtered session lists, and publishes readable live changes through API events and web fragments.
- [Hub Session Console](specs/hub-session-console/spec.md) — The browser console shows authorized Worker and session lists, opens a particular live terminal or inspector, and submits actions through the same operation catalog and resource checks as other clients.
- [Hub File Transfers](specs/hub-file-transfer/spec.md) — The Hub authorizes and relays file reads and writes between bound participants.
- [Hub Pipe Conversations](specs/hub-pipe/spec.md) — The Hub stores messages and Worker turns for an authorized, current session.

### Web controls

- [Hub Browser Access Views](specs/hub-interface-access/spec.md) — The Access browser page combines Worker settings, grant management, reachability and explanations under the current authority.
- [Hub Browser Status and Supplementary Views](specs/hub-interface-feedback/spec.md) — Auxiliary browser panels display information that is current for the chosen resource and keep row-level actions separate from their surrounding UI.
- [Hub Browser Forms and Feedback](specs/hub-interface-forms/spec.md) — The browser sends explicit same-origin forms for Hub operations.
- [Hub Browser Session Inspector](specs/hub-interface-inspector/spec.md) — The browser inspector opens a compact, same-origin session view beside an authorized list.
- [Hub Browser Live Lists and Session Controls](specs/hub-interface-live/spec.md) — Browser views consume live snapshots without moving the user’s selection, keyboard focus or unsaved input to another row.
- [Hub Browser Workspace Panels](specs/hub-interface-panels/spec.md) — Workspace panels render current selection, progress and scoped outcomes for conversation, file and sharing actions.
- [Hub Browser Shell and Navigation](specs/hub-interface-shell/spec.md) — The Hub renders a role-scoped browser shell with keyboard navigation, local presentation preferences and explicit fallbacks for its compact and anonymous pages.

### Usage and account readback

- [Hub Usage Monitoring](specs/hub-usage/spec.md) — The Hub collects authorized Worker metadata and presents session activity, account observations and quota windows.
- [Harness updates](specs/harness-updates/spec.md) — A Linux Worker keeps the Claude Code and Codex installations of its own user current with the vendors' updaters on a schedule; the owner switches it per Worker and sees each outcome.
- [Subscription monitors](specs/subscription-monitors/spec.md) — Owners can mark ordinary sessions, read private authentication warnings and request guarded refreshes when a supported subscription is stale.
- [Hub Usage Sharing and Readback](specs/hub-usage-readback/spec.md) — Owners select aggregate meters for their own Workers or, when authorized, for a Hub-wide audience.
- [Worker Usage Collection and Native Integration](specs/worker-usage/spec.md) — The Worker reports approved session and account metadata independently of console sharing.
- [Linux Isolated Harness Profiles](specs/worker-linux-profiles/spec.md) — A Linux Worker can associate a verified active Claude Code or Codex pane with its own configured profile, even when the Worker starts with a different default HOME.
- [Worker Usage Meter Readback](specs/worker-usage-readback/spec.md) — An eligible Worker accepts scoped meter documents over its current authenticated Hub link.

### Native Worker lifecycle

- [Go Worker Runtime and Persistent State](specs/worker-runtime/spec.md) — The Go Worker owns a local state directory, composes its terminal and operation modules, and supervises their startup and shutdown.
- [Worker Setup and Configuration](specs/worker-setup/spec.md) — The Worker CLI resolves a local profile, prepares enrollment and persistent settings, and hands startup to the chosen foreground, external supervisor or service path.
- [Worker configuration sources and credential intake](specs/worker-configuration-safety/spec.md) — Worker startup resolves configuration for a particular local profile.
- [Worker credential files and trusted installation paths](specs/worker-private-state/spec.md) — Private Worker state and user-targeted installations depend on the verified owner of credential files and filesystem paths.
- [Worker profile replacement and identity renewal](specs/worker-profile-replacement/spec.md) — An explicit replacement changes the Hub of a native Worker while preserving a recoverable incumbent profile.
- [Linux Worker Installation and Supervision](specs/worker-linux-service/spec.md) — Linux can launch the Go Worker from a systemd user unit, a system unit bound to a selected account, or a login-started process when systemd is absent.
- [macOS Worker Launch Agent](specs/worker-macos-service/spec.md) — The macOS Go Worker runs as the selected user’s launchd agent.
- [Windows Worker User Supervisor](specs/worker-windows-service/spec.md) — The Windows Go Worker normally runs in the interactive user’s logon context through a user supervisor and authenticated named pipe.

### Worker trust and access

- [Worker identity and Hub trust](specs/worker-identity/spec.md) — A native Worker keeps a private operating identity, a durable Hub pin and certificate memory, and a record of past identity retirement.
- [Worker identity input and display](specs/worker-identity-inputs/spec.md) — The shared identity library accepts supported human-readable public fingerprints and enrollment credential forms.
- [Native Worker enrollment and registration](specs/worker-enrollment/spec.md) — A native Worker joins using an invitation credential or an authorized registration flow.
- [Native Worker connection and recovery](specs/worker-connection/spec.md) — The native Worker maintains its outbound Hub connection, applies verified welcomes and handles loss, retirement and explicit local control.
- [Worker address recovery and transport boundaries](specs/worker-transport-resilience/spec.md) — The Worker transport can recover from a narrow network-path failure while keeping Hub identity checks intact.
- [Worker connection and share policy](specs/worker-policy/spec.md) — The native Worker independently enforces the negotiated policy model, current Hub and local restrictions, and origin and sharing rules at its own operation boundary.
- [Worker Local API and Status](specs/worker-local-api/spec.md) — The Worker offers same-user control and status without relying on a Hub link.
- [Worker Local Runtime Controls](specs/worker-local-controls/spec.md) — Local management operations address the verified Worker instance.
- [Connected and disconnected pause](specs/worker-pause/spec.md) — Disconnecting a Worker and suspending new work have different recovery paths.
- [Worker Diagnostics and Logs](specs/worker-diagnostics/spec.md) — The Worker exposes bounded diagnostic facts and optional operational log views.
- [Worker policy and caller boundaries](specs/worker-boundaries/spec.md) — The caller can choose a target Worker.

### Terminal and data operations

- [Worker Session Hosts](specs/worker-session-host/spec.md) — The Worker binds a session host and uses it to list, resolve and operate on terminal panes.
- [Worker Session Operations](specs/worker-session-operations/spec.md) — The Worker executes typed read and write operations for its local and Hub-routed entry points.
- [Worker Session Creation and Retention](specs/worker-session-retention/spec.md) — The Worker creates sessions without disturbing existing terminals, stores Keep choices where the host supports them, and recovers saved layouts subject to current local policy.
- [Worker Agent Detection](specs/worker-agent-detection/spec.md) — The Worker classifies a pane using foreground process evidence and a sanitized view of its visible terminal.
- [Worker Prepared Terminal](specs/worker-prepared-terminal/spec.md) — An eligible Linux tmux Worker offers a scoped local lane for one prepared Claude terminal.
- [Worker File Transfer](specs/worker-file-transfer/spec.md) — The Worker proves the local file root, enforces current file permissions, and serves the data leg of an admitted transfer.
- [Worker Pipe Delivery and Reply Tracking](specs/worker-pipe-delivery/spec.md) — The Worker routes pipe calls locally in Solo or through the authenticated Hub.

### Clients and integrations

- [Operator commands and supervised entry points](specs/operator-commands/spec.md) — The command tree includes public actions, administrative helpers and internal commands that a supervisor invokes on behalf of the local account.
- [CLI Operation Client](specs/cli-catalog-client/spec.md) — The minion and mn commands render the eligible typed operation catalog and route calls to the selected local Worker or Hub.
- [Client endpoint and operation boundaries](specs/client-endpoint-safety/spec.md) — The CLI and MCP clients use the selected Hub or trusted local Worker endpoint.
- [CLI Hub Sign-In](specs/cli-hub-login/spec.md) — The command line can retain a Hub-issued user credential from a browser-backed approval.
- [CLI Device and File Commands](specs/cli-device-and-files/spec.md) — The CLI supplies specialized commands for files, Android app jobs, managed package operations and local device control.
- [MCP Tools](specs/mcp-tools/spec.md) — Minion serves its eligible operation catalog to a model over stdio.
- [Claude Client Integrations](specs/claude-client-integration/spec.md) — Minion provides an ordinary Claude Code MCP integration, an explicitly prepared Linux terminal, and a distinct managed Claude desktop Worker.
- [Desktop Integration Worker Runtime](specs/worker-desktop-runtime/spec.md) — The desktop integration runs a limited Worker for one installation.
- [Worker Presence, Discovery and Tray](specs/worker-presence-tray/spec.md) — Local consumers can discover a Go Worker through validated per-instance records and the local endpoint.

### Android Worker and controller

- [Android Worker App Lifecycle](specs/android-worker-runtime/spec.md) — The Android app supervises its private native Worker and terminal server, exposes local status, and applies Android’s foreground, boot and power rules.
- [Android Worker Join and Local Actions](specs/android-worker-join/spec.md) — Android onboarding supports manual invitation codes, camera scanning, and Hub registration.
- [Android App Installation and Local Minion Files](specs/android-app-installation/spec.md) — The Worker app admits ordinary package installation from its confined files and app-job staging area.
- [Android Worker Signed Self-update](specs/android-worker-update/spec.md) — The Android app consumes a separately signed Worker APK request and uses Android’s package installer.
- [Android Controller Provisioning and Trust](specs/android-controller-setup/spec.md) — The optional Android Controller has its own app identity and device-owner state.
- [Android Controller Managed Packages](specs/android-controller-jobs/spec.md) — The enrolled Device Owner Controller stages ordinary APKs and authorized Worker updates in its private directory.
- [Android Controller Optional Device Control](specs/android-device-control/spec.md) — The optional Controller device-control feature maintains a locally authorized connection to Android debugging for an unshared Worker.

### Android coordination

- [Application jobs and controller authority](specs/hub-app-jobs/spec.md) — Keep the authority for one Android application job, the staged bytes and the verifiable result correlated across routing, reconnects and controller handoff.
- [Android release selection and recovery](specs/hub-android-updates/spec.md) — A package listed on a release, a verified Android build, a dispatched update and a Worker observed running that build are four distinct facts.
- [Android job intake, dispatch and receipts](specs/worker-app-install/spec.md) — The Worker receives a file reference and intent.
- [Android self-update handoff](specs/worker-apk-update/spec.md) — The native Worker stages a verified APK and negotiates a commit window with the Android application.
- [Worker relay to the Android controller](specs/worker-controller-relay/spec.md) — The Android app, its native Worker and the controller package run on different sides of a trust boundary.
- [Local Android device control](specs/worker-device-control/spec.md) — Device control is a separate, optional local capability.

### Thin Workers

- [Thin Worker protocol and operations](specs/thin-worker-core/spec.md) — The portable Thin Worker runs a bounded C implementation of the Worker protocol 3.0.
- [Linux Thin Worker adapter](specs/thin-worker-linux/spec.md) — The Linux adapter runs the portable Thin Worker as a native process with protected filesystem state, a socket transport and configured PTY-backed sessions.
- [OpenWrt Thin Worker service](specs/thin-worker-openwrt/spec.md) — The OpenWrt adapter runs the Linux Thin Worker through a router service.
- [ESP32 Thin Worker adapter](specs/thin-worker-esp32/spec.md) — The ESP32 adapter runs the Thin Worker with device-local configuration, network and persistent state.

### Distribution and updates

- [Release Build, Verification and Promotion](specs/release-pipeline/spec.md) — The release workflow plans exact-tag artifacts, builds or verifies each payload, and constructs a signed draft.
- [Native, Device and Client Distributions](specs/distribution-artifacts/spec.md) — Minion’s distribution forms have their own platform sets, selection rules and verification evidence.
- [Distribution Installation](specs/distribution-installation/spec.md) — Installers select platform-specific artifacts, validate their bytes under their chosen trust method and hand off to the requested Minion role.
- [Android Component Build and Verification](specs/android-distribution/spec.md) — Worker and Controller Android artifacts are built and verified as separate components.
- [Release discovery and Hub replacement](specs/hub-updates/spec.md) — Operators need to know which component actually changes, whether a request was queued or applied, and when reverting to a checkpoint would discard newly acknowledged writes.
- [Host-managed Hub update transaction](specs/host-update/spec.md) — On a TrueNAS host, the updater works outside the application.
- [Native Worker updates](specs/worker-update/spec.md) — Resolve an eligible component, verify exactly the bytes to install and distinguish a request accepted by a running Worker from a successful start of its replacement.
