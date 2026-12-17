# Verification record

## First baseline

The product reference is [v0.35.13](https://github.com/patrick-1984/ai-minion/releases/tag/v0.35.13), commit `150614073d3c6a26fc45c583b30234b11c0f833a`, tree `67978e23a3ec534f4ca89a72c177605383250c80`. This record describes the adoption review. Later changes should record their revision and evidence in the corresponding proposal and review.

| Boundary | Method | Interpretation |
| --- | --- | --- |
| Product tree | Indexed all 3,189 tracked paths, including test data, hidden metadata, guides, build inputs, platform-specific code and dependencies. Parsed Go files across build tags and reconciled modules, registrations, fixtures and migration families. | [Primary scope](scope.tsv) gives one navigation owner per file. A file assignment does not imply execution or independent review of every line. |
| Public history | Compared 1,630 reachable commits with 157 pull requests, 140 merged, through [the Linux profile change](https://github.com/patrick-1984/ai-minion/pull/181). Checked actual integration ancestry and superseding changes. | [History](history.md) explains selected decisions. A proposal or an unmerged PR alone cannot establish shipped behavior. |
| Interface census | Compared 118 catalog operations and OpenAPI methods, 193 CLI nodes, 122 registered web patterns and 28 direct HTTP mounts or aliases. Other keys cover modules, settings, features, frames, internal and local operations, Android components, thin operations, migrations and workflows. | The 825 [inventory keys](registrations.tsv) include conditional, private and shared paths. An HTTP mount can belong to a local socket. CLI entries include groups and hidden helpers. |
| Process model | Checked native OpenSpec, unique IDs, required branches, entry reachability, exits, self-loops, ordering, handoffs, source references and test selectors. | 95 capabilities, 276 requirements and 1,605 scenarios in the adoption snapshot. Run the checker for current counts. The model describes possible behavior under guards. It is not a replay of every schedule. |

## How to reproduce structural checks

```sh
make check-spec
python3 -B scripts/specmap/check.py --json
python3 -B scripts/specmap/check.py --report /tmp/minion-contract.json
python3 -B scripts/specmap/check.py --map /tmp/minion-map.html
```

The first command runs the isolated checker tests, parses the map script, validates current items and archived tasks separately with OpenSpec 2.4.1 and, on Linux, compares actual registrations. The CLI lookup and offline map can use the stored registrations on other platforms. The generated JSON contains the full model. Keep generated reports outside the checkout.

The Go probe constructs the command tree, catalog and module lists and reads declared settings without starting a service. A temporary Go test overlay reads the populated web registry so loops and composed paths are visible. Static passes record direct mux patterns, protocol declarations, Android components by source set, the thin operation table and migration and workflow filenames. Existing API golden checks complement the path and method comparison. The detectors intentionally describe specific registration conventions. A new pattern, alternate runtime or newly generated language needs an independent inventory review.

## Executed evidence

The initial Linux race run used the tmux build tag and private test sockets. Across 84 packages it recorded 10,684 passing test and subtest results and 15 skipped results, including environment-specific fixtures. Package checks were run in groups. Additional checks included a selected 18-test race run of in-process integration cases, 184 Android Worker and 76 Controller JVM cases, a universal unsigned APK with native ELF checks, and thin Worker protocol, key, terminal and loopback tests including TLS, fragmented transport and a 4 KiB outgoing-frame case.

The first selector reconciliation counted 1,548 test-mode transitions and 57 manual transitions. It found passing named selectors or executable harnesses for 1,546 test-mode transitions using local evidence and equivalent-tree hosted checks. The two remaining cases at intake were the Windows private presence record and a Keycloak identity-provider integration. Windows compile evidence and a prior Keycloak pass were recorded separately. The Windows job now names that presence test, and the federation specification triggers the existing Keycloak workflow. The first adoption review then recorded named passes for [Windows presence](https://github.com/patrick-1984/ai-minion/actions/runs/50046799626/job/154282803231) and [Keycloak](https://github.com/patrick-1984/ai-minion/actions/runs/50046799454/job/154282802901). This brought the recorded count to 1,548 test-mode transitions across 1,371 distinct executable references. A single named test can support several scenarios. Matching a passing selector is weaker evidence than checking every observable field and every sink.

The published Linux packages and archives were compared against the signed checksums and manifest, with the signing workflow and issuer verified. The downloaded amd64 binary reported the tagged build and passed the isolated-profile integration case. The [release build](https://github.com/patrick-1984/ai-minion/actions/runs/50036792309) and [installation and promotion run](https://github.com/patrick-1984/ai-minion/actions/runs/50037777146) identify the actual release evidence.

## Independent observations

Four isolated fixtures were instrumented with test-only overlays against the product tree. The observation checks compared 41 independently measured fields across six records. A mismatched count, an altered execution identifier and a missing readback step were each rejected. This evidence is limited to the following journeys.

| Journey | Readback |
| --- | --- |
| [Linux profile collection](../../test/e2e/usage_profile_linux_test.go) | Three unshared synthetic sessions matched three accounts. The two Codex windows were 17% and 63%. Ordinary capture returned 403 for all three and the regular listing exposed none. Six settings files stayed unchanged before acceptance. Three integrations appeared after acceptance and one Claude callback supplied 37%. |
| [Repeated terminal input](../../internal/worker/agent/exec_test.go) | Matching replies, one terminal write, one matching audit record and no second pane read inside the receipt lifetime. |
| [Pending approval](../../internal/hub/workers/pending_test.go) | A wrong fingerprint conflicted. Approval closed the pending link, a later welcome retained Worker identity and admitted ordinary communication, and a repeat did not produce another approval audit. |
| [Live stream revocation](../../internal/hub/api/events_test.go) | The initial snapshot was followed by access loss and stream closure after withdrawing the synthetic credential. |

For a negative control the reviewers fixed two expected failures in advance. Ignoring the explicit Codex override reduced the discovered Codex profiles from two to one without changing the Claude control. Substituting a different cached reply failed the reply-equality assertion while the underlying write and audit counts stayed at one. Both clean controls passed and both altered fixtures failed at their intended assertions. No modified executable was published.

The adoption adds [an unreadable push-receipt regression](../../internal/hub/files/files_test.go). It observes the verified request body and digest trailer at the target, then supplies a truncated, invalid or oversized receipt. The Hub must persist an unknown outcome. The positive and refusal controls run alongside it.

The Controller stream test also exposed an ordering race in its simulated service. The fixture could send a complete reply and close before it observed the client's input-close frame. An isolated run reproduced 49 assertion failures in 300 attempts. The input-close case now holds the simulated service open for that signal with a bounded wait. The output, exit-code and close assertions remain. All 76 Controller cases and 1,500 repetitions passed. Suppressing observation of the close in a disposable copy failed the intended assertion. The change is confined to the test fixture.

## Evidence still needed

Manual device and browser checks, external service dependencies and platform constraints remain explicit in the [gap register](gaps.md). The model does not assert universal runtime coverage, production availability or permission to operate on an existing user session.
