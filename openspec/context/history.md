# How Minion reached this baseline

This chapter follows the public source through the [v0.35.13 release][v03513] of 17 December 2026. Source and test links point to its [tagged commit][baseline]. The specifications describe the behavior at that revision. Earlier releases explain how those contracts arose and which older instructions still apply to upgrades.

## A common operation contract from the start

The first public snapshot in November 2026 already had Hub, Worker and Solo roles, scoped terminal operations and one typed catalog for the CLI and MCP. That common catalog remains the source of operation names, arguments and results. Each entry point still authenticates and authorizes its caller, and the same operation can be unavailable on a Worker that lacks the required capability. A command or tool appearing in a list establishes what the client can ask for. The execution path decides what the caller can do. [Initial source][root], [API dispatcher][dispatch], [catalog registration test][catalog-test], [operation dispatch specification](../specs/hub-operation-dispatch/spec.md).

## Approval and trust became separate decisions

v0.6.2 on 11 November added pending Worker approval, tightened resource authority and moved to wire protocol 2.0. v0.7.0 the next day introduced protocol 3.0 and split the Hub identity into a sealed root and a certified operational key. The root is the long-lived trust anchor. The operational certificate can be renewed without asking every Worker to enroll again. A verified connection can still be pending and ineligible for ordinary operations. A mismatched Hub identity leaves the Worker unable to connect under the retained enrollment. [v0.6.2 release][v062], [identity change][identity-pr], [certificate renewal][pr24], [current protocol][protocol], [identity lifecycle test][identity-e2e], [Hub identity specification](../specs/hub-identity/spec.md).

## Withdrawal survives restore and delayed reconnect

Early restore hardening made the Hub verify the backup and its identity before changing the destination. The v0.27 releases reinforced a separate withdrawal record so that restoring earlier data preserves later revocations. Worker removal can therefore be enforced when an offline Worker reconnects, and an unknown key can be handled without treating it as a proved removal. Later replacement work added checks before retiring a working key and retained the retirement request when the old Hub could not be reached. Restoring database state alone does not describe the resulting authority. [Restore follow-ups][pr140], [key retirement][pr144], [replacement checks][pr171], [withdrawal store][withdrawals], [restore and withdrawal tests][withdrawal-tests], [storage specification](../specs/hub-storage/spec.md).

## Invitation codes and registration replaced the original join flow

The v0.12.0 join token and Worker-displayed pairing code were useful at the time. Invitation codes in v0.27.0, Worker-initiated sign-in in v0.28.0 and browser-first registration in v0.29.0 established the current alternatives. v0.30.0 retired the earlier pairing commands, installer join tokens and human-created reusable invitation keys. Existing enrolled Workers retained their identities. One-use small-device keys and the infrastructure key file retained their own paths. An older installation command that still passes a join token can fail even when the Worker on disk is eligible to reconnect. [Join token introduction][pr61], [invitation codes][pr138], [Worker registration][pr141], [browser-first registration][pr143], [retirement][pr144], [current enrollment guide][pairing], [registration compatibility test][compat-e2], [enrollment specification](../specs/hub-enrollment/spec.md).

## Browser and CLI credentials diverged

v0.20.5 on 24 November replaced fixed browser session expiry with an idle lifetime and intent-sensitive renewal. v0.29.0 added a CLI sign-in that can use provider device sign-in or Hub browser approval, then saves a credential bound to the issuing Hub. This credential authorizes scoped API requests. Grant creation and other browser-session-only actions still require the appropriate browser session. A background stream authorization check also has a different effect from a person actively using their session. [Idle browser sessions][pr120], [CLI sign-in][pr143], [session-only gate][session-only], [CLI credential test][cli-login-test], [browser login specification](../specs/hub-login/spec.md), [CLI login specification](../specs/cli-hub-login/spec.md).

## Explicit grants absorbed the master-session model

The v0.8.0 session grants and v0.9.0 master nominations provided different ways to express cross-Worker access. Direct grants returned alongside nominations in v0.21.0 and grew to support wider source scopes and separately enabled file and app capabilities. v0.34.0 on 10 December converted existing master reach into grants and verified the result before serving. v0.34.1 then removed the previous live decision paths and their tables. The current model distinguishes additive session grants, Verified terminal ties and the separate People and API keys switch. A historical nomination, acceptance or page address is no longer an independent authorization input. [Computed nominations][pr39], [direct grants][pr125], [scope and capability expansion][pr136], [conversion][pr153], [removal][pr154], [conversion transaction][access-convert], [upgrade compatibility test][compat-e6], [session access specification](../specs/hub-session-access/spec.md).

## The Worker gained an independent access check

v0.31.0 added revisioned access maps. A capable Worker acknowledges the applicable map before the Hub routes ordinary operations through that connection. A later withdrawal cannot be cleared by acknowledging the older map. v0.32.0 added signed Worker-origin calls, and v0.33.0 made proof presence and form a relay requirement for calls that can reach a Worker. Receivers verify the origin and still apply local restrictions. Mixed-version capabilities therefore matter in both directions. An older caller can be refused even if the target would have accepted the same operation from a user. [Access maps][pr145], [call signatures][pr146], [relay requirement][pr147], [map acknowledgement test][map-test], [mixed-version proof test][compat-e5], [Worker routing specification](../specs/hub-worker-routing/spec.md), [Worker policy specification](../specs/worker-policy/spec.md).

## Unsharing became a durable visibility boundary

Sharing originally controlled which sessions the Worker presented. Subsequent hardening also withdrew queued live events and previously stored content when a session stopped being shared. A restrictive change is persisted before dispatch. If the answer is lost, the Hub keeps the narrower view across reconnect or restart until a current Worker proves what happened. An older response or a still-open browser feed need not reflect current authority. [Sharing controls][pr32], [withdrawal hardening][pr148], [current sharing gate][share-gate], [pending restriction test][share-test], [session events specification](../specs/hub-session-events/spec.md).

## Terminal hosts and names no longer imply the same thing

Windows added psmux and later moved normal startup into the user’s logon context. Where psmux is available, a Worker restart can leave its host sessions running. ConPTY sessions live inside the Worker process. Linux tmux gained a reported terminal instance identity, so reusing a display name can produce a different terminal whose predecessor’s grants stay withdrawn after Hub restart. Hosts without that evidence still need their documented narrower compatibility behavior. [psmux support][pr48], [Windows user-context startup][pr73], [terminal instance reporting][pr128], [instance persistence test][instance-test], [session host specification](../specs/worker-session-host/spec.md), [session retention specification](../specs/worker-session-retention/spec.md).

## Terminal writes preserve what is known

The terminal contract binds a guarded write to the pane that was inspected. An answer also binds the reviewed dialog identity. A write that may have reached the terminal keeps its unknown outcome if the reply is lost. For the supported duplicate-request window, a matching retry can recover a stored result without another write. The v0.20.6 busy-agent change added a case where text can reach the input line as a draft without automatic submission. A busy notice, partial submission and outright refusal therefore carry different meanings for both people and clients. [Busy-draft change][pr121], [current write path][worker-write], [cached result test][replay-test], [reviewed-dialog test][answer-test], [terminal operations specification](../specs/worker-session-operations/spec.md).

## A pipe reply requires evidence of the turn

Message delivery and captured reply have been separate since the original pipe implementation. The Worker needs a supported host, a delivery mark and usable terminal history before it can attribute a reply to the message. An older tmux can deliver the input without producing a turn. In the unified access model, a narrow Pipe grant and an independently scoped call key remain distinct admission paths. A read of an untrusted peer can also withhold content from MCP even when a turn exists. [Initial source][root], [Pipe grant conversion][pr153], [reply anchoring][turn-anchor], [older tmux behavior test][old-tmux-test], [Worker pipe specification](../specs/worker-pipe-delivery/spec.md), [MCP tools specification](../specs/mcp-tools/spec.md).

## Pause acquired a connected form

v0.15.0 on 20 November added the persistent hard pause, which closes the Hub link while existing local terminals remain. v0.35.3 added a connected work pause that retains status, diagnostics, cancellation and authorized resume. A pause indicator alone cannot tell an operator whether the Worker is still available for maintenance or which resume path can work. Local session creation and sharing checks remain relevant after resuming. [Hard pause introduction][pr78], [connected work pause][pr162], [current work pause][work-pause], [pause test][pause-tests], [Worker pause specification](../specs/worker-pause/spec.md).

## Observability and usage are separate disclosures

The v0.14 releases introduced independent syslog and OpenTelemetry sinks, masked log export and transport metadata. Compliance output arrived as a separate opt-in. The v0.18 usage work added native observations, account limits and private buckets. Later releases added published aggregate views and scoped Worker read-back. Bucket membership remains private by default, while publication of other users’ contributions depends on their consent. A usage report on a Worker does not imply terminal output permission or show an unknown quota as available capacity. [Log export][pr70], [traffic observations][pr72], [compliance output][pr77], [native usage][pr103], [shared aggregate buckets][pr152], [usage read-back withdrawal test][readback-e2e], [observability specification](../specs/observability/spec.md), [usage read-back specification](../specs/hub-usage-readback/spec.md).

## Usage defaults changed while profile edits kept their own permission

v0.35.12 on 16 December made approval sufficient for available baseline usage on a compatible link, including metadata about unshared sessions. Explicit native integration acceptance remains necessary for new profile edits. v0.35.13 then added Linux discovery of active same-user Claude Code and Codex profiles, using their process-specific configuration without exposing profile paths to the Hub. This replaced the practical assumption that every session uses the Worker’s default profile. An account’s reported limits can now belong to a different verified profile from another account on the same Worker. [Default reporting change][pr178], [Linux profile support][pr181], [profile selection source][usage-profile-linux], [first connection test][first-e2e], [isolated-profile test][usage-profile-e2e], [Worker usage specification](../specs/worker-usage/spec.md), [Linux profile specification](../specs/worker-linux-profiles/spec.md).

## File transfer became separately authorized

v0.24.0 on 27 November added file transfers with a verified terminal folder, scoped streaming legs and integrity checks. Later releases extended file access to ordinary session grants with the matching direction, then added a Worker-scoped Minion files area for eligible Android requests. This made a terminal name unnecessary for the latter path. Unfinished bytes are staged, and loss of authority or failed verification stops publication. A session read or Control grant alone does not establish a general file transfer permission. [File transfer introduction][pr131], [file grant changes][pr136], [Worker-scoped files][pr162], [Worker transfer implementation][worker-files], [revocation during transfer test][files-revoke-e2e], [Hub files specification](../specs/hub-file-transfer/spec.md), [Worker files specification](../specs/worker-file-transfer/spec.md).

## Client families kept their own capabilities

The thin C Workers released in preview in November and gained supported invitation-code compatibility later. They announce a restricted operation set. The managed Claude desktop integration represents its running tool server processes as synthetic sessions and has no terminal input surface of its own. Ordinary MCP is read-only by default and can use a separate local Worker or an explicitly configured Hub. Treating every client as a full native agent host would blur both the supported operations and the authority behind a call. [Thin Worker introduction][pr28], [thin invitation codes][pr139], [managed desktop integration][pr142], [thin interoperability fixture][thin-tests], [desktop tool test][desktop-tools-test], [thin Worker specification](../specs/thin-worker-core/spec.md), [Claude integration specification](../specs/claude-client-integration/spec.md).

## Android installation gained durable jobs and a separate controller

The first Worker APK moved Minion into an Android foreground service with supervised native executables. v0.35.3 added durable app jobs and a digest-bound handoff. v0.35.4 introduced the separate device-owner controller, whose own identity and authorization govern managed installs. Strict unattended jobs require an eligible controller and retain that intent across compatibility paths. Ordinary devices still depend on Android’s package and confirmation rules. A submitted job, a signed controller result and an authenticated Worker running a new build are distinct observations. [Worker APK introduction][pr96], [durable Android jobs][pr162], [controller and Android release resolver][pr164], [managed recovery][pr177], [Hub Android job store][job-store], [managed proof binding test][job-tests], [Android controller specification](../specs/android-controller-jobs/spec.md), [Hub app jobs specification](../specs/hub-app-jobs/spec.md).

## Android onboarding and silent install became narrower contracts

The first QR enrollment required a monitoring checkbox. v0.35.1 moved to scanning a valid code directly and left Hub approval and passive disclosure in place. The APK-only releases published on 16 December also narrowed how silent installs are handled. For Minion self-update, a qualifying permission refusal while locked can wait for one eligible unlock retry. For an eligible ordinary silent update-only app job, a request for Android confirmation ends that attempt and reports the reason. Package visibility or eligibility does not guarantee that Android will commit the install. These APK-only tags predate the full v0.35.13 release and have their own scope. [QR enrollment][pr155], [single-action scan][pr157], [unlock retry][pr179], [silent app outcome][pr180], [Android-only v0.35.14][android03514], [ordinary app rule tests][app-rule-tests], [Android update tests][update-tests], [Android enrollment specification](../specs/android-worker-join/spec.md), [Android app installation specification](../specs/android-app-installation/spec.md).

## Component builds displaced the assumption that one version describes everything

The 15–16 December releases introduced explicit component selection, verified carry-forward, and update checks against signed component builds. A newer release can carry the same binary or image unchanged. Reuse of prior CI depends on evidence for the exact source tree, and the publication gate confirms the selected artifacts before moving stable channels. APK-only and thin preview releases use distinct workflows and do not become the full release’s latest channel. The full v0.35.13 release rebuilt Linux Worker archives and packages. Its release number does not describe the build version of every bundled component. [Component release introduction][pr157], [artifact selection and smoke gates][pr159], [component-aware updates][pr160], [v0.35.13 release][v03513], [tagged artifact plan][artifact-plan], [CI evidence test][ci-tree-test], [publication rollback test][promotion-test], [release pipeline specification](../specs/release-pipeline/spec.md), [distribution specification](../specs/distribution-artifacts/spec.md).

[access-convert]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/hub/store/access_convert.go#L197
[android03514]: https://github.com/patrick-1984/ai-minion/releases/tag/android-v0.35.14
[answer-test]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/worker/agent/exec_tmux_unix_test.go#L155
[app-rule-tests]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/android/app/src/test/kotlin/cc/nasz/minion/AppJobRulesTest.kt#L90
[artifact-plan]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/release/ARTIFACTS#L4
[baseline]: https://github.com/patrick-1984/ai-minion/tree/150614073d3c6a26fc45c583b30234b11c0f833a
[catalog-test]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/hub/api/h_catalog_test.go#L25
[ci-tree-test]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/scripts/releasecheck/ci_evidence_test.go#L157
[cli-login-test]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/cli/login_test.go#L206
[compat-e2]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/test/e2e/compat_e2_test.go
[compat-e5]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/test/e2e/compat_e5_unix_test.go#L227
[compat-e6]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/test/e2e/compat_e6_test.go
[desktop-tools-test]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/mcp/claude_app_test.go#L16
[dispatch]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/hub/api/dispatch.go#L109
[files-revoke-e2e]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/test/e2e/files_resume_revoke_unix_test.go#L236
[first-e2e]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/test/e2e/first_connection_unix_test.go#L20
[identity-e2e]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/test/e2e/hub_identity_lifecycle_unix_test.go#L222
[identity-pr]: https://github.com/patrick-1984/ai-minion/pull/4
[instance-test]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/hub/workers/session_replace_restart_test.go#L21
[job-store]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/hub/store/app_install_jobs.go
[job-tests]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/hub/store/app_install_jobs_test.go#L120
[map-test]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/hub/workers/policy_push_test.go#L277
[old-tmux-test]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/worker/agent/exec_pipe_test.go#L577
[pairing]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/docs/guides/pairing.md
[pause-tests]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/worker/agent/pause_work_test.go
[pr103]: https://github.com/patrick-1984/ai-minion/pull/103
[pr120]: https://github.com/patrick-1984/ai-minion/pull/120
[pr121]: https://github.com/patrick-1984/ai-minion/pull/121
[pr125]: https://github.com/patrick-1984/ai-minion/pull/125
[pr128]: https://github.com/patrick-1984/ai-minion/pull/128
[pr131]: https://github.com/patrick-1984/ai-minion/pull/131
[pr136]: https://github.com/patrick-1984/ai-minion/pull/136
[pr138]: https://github.com/patrick-1984/ai-minion/pull/138
[pr139]: https://github.com/patrick-1984/ai-minion/pull/139
[pr140]: https://github.com/patrick-1984/ai-minion/pull/140
[pr141]: https://github.com/patrick-1984/ai-minion/pull/141
[pr142]: https://github.com/patrick-1984/ai-minion/pull/142
[pr143]: https://github.com/patrick-1984/ai-minion/pull/143
[pr144]: https://github.com/patrick-1984/ai-minion/pull/144
[pr145]: https://github.com/patrick-1984/ai-minion/pull/145
[pr146]: https://github.com/patrick-1984/ai-minion/pull/146
[pr147]: https://github.com/patrick-1984/ai-minion/pull/147
[pr148]: https://github.com/patrick-1984/ai-minion/pull/148
[pr152]: https://github.com/patrick-1984/ai-minion/pull/152
[pr153]: https://github.com/patrick-1984/ai-minion/pull/153
[pr154]: https://github.com/patrick-1984/ai-minion/pull/154
[pr155]: https://github.com/patrick-1984/ai-minion/pull/155
[pr157]: https://github.com/patrick-1984/ai-minion/pull/157
[pr159]: https://github.com/patrick-1984/ai-minion/pull/159
[pr160]: https://github.com/patrick-1984/ai-minion/pull/160
[pr162]: https://github.com/patrick-1984/ai-minion/pull/162
[pr164]: https://github.com/patrick-1984/ai-minion/pull/164
[pr171]: https://github.com/patrick-1984/ai-minion/pull/171
[pr177]: https://github.com/patrick-1984/ai-minion/pull/177
[pr178]: https://github.com/patrick-1984/ai-minion/pull/178
[pr179]: https://github.com/patrick-1984/ai-minion/pull/179
[pr180]: https://github.com/patrick-1984/ai-minion/pull/180
[pr181]: https://github.com/patrick-1984/ai-minion/pull/181
[pr24]: https://github.com/patrick-1984/ai-minion/pull/24
[pr28]: https://github.com/patrick-1984/ai-minion/pull/28
[pr32]: https://github.com/patrick-1984/ai-minion/pull/32
[pr39]: https://github.com/patrick-1984/ai-minion/pull/39
[pr48]: https://github.com/patrick-1984/ai-minion/pull/48
[pr61]: https://github.com/patrick-1984/ai-minion/pull/61
[pr70]: https://github.com/patrick-1984/ai-minion/pull/70
[pr72]: https://github.com/patrick-1984/ai-minion/pull/72
[pr73]: https://github.com/patrick-1984/ai-minion/pull/73
[pr77]: https://github.com/patrick-1984/ai-minion/pull/77
[pr78]: https://github.com/patrick-1984/ai-minion/pull/78
[pr96]: https://github.com/patrick-1984/ai-minion/pull/96
[promotion-test]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/test/smoke/promote_test.go#L276
[protocol]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/proto/version.go#L21
[readback-e2e]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/test/e2e/usage_readback_unix_test.go
[replay-test]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/worker/agent/exec_test.go#L296
[root]: https://github.com/patrick-1984/ai-minion/commit/c344e2dd967d6af6c6ec06306e53fa65d19f72c8
[session-only]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/hub/api/dispatch.go#L338
[share-gate]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/hub/workers/events_share.go#L429
[share-test]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/hub/workers/events_share_residual_test.go#L42
[thin-tests]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/clients/tests/e2e.py
[turn-anchor]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/worker/agentdetect/turnanchor.go
[update-tests]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/android/app/src/test/kotlin/cc/nasz/minion/UpdateChecksTest.kt#L455
[usage-profile-e2e]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/test/e2e/usage_profile_linux_test.go#L33
[usage-profile-linux]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/worker/agent/usage_profiles_linux.go
[v03513]: https://github.com/patrick-1984/ai-minion/releases/tag/v0.35.13
[v062]: https://github.com/patrick-1984/ai-minion/releases/tag/v0.6.2
[withdrawal-tests]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/hub/store/withdrawals_apply_test.go
[withdrawals]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/hub/store/withdrawals.go#L103
[work-pause]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/worker/agent/pause_work.go
[worker-files]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/worker/agent/exec_files.go
[worker-write]: https://github.com/patrick-1984/ai-minion/blob/150614073d3c6a26fc45c583b30234b11c0f833a/internal/worker/agent/exec_write.go#L55
