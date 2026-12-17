# Working from the Minion contract

Use the [capability directory](../README.md#capability-directory) to locate a rule. Run commands from the repository root. Start small and keep raw evidence outside the checkout.

## 1. Establish the question

Record the current public base using `git rev-parse HEAD`. Before editing, capture the caller, intended result, affected clients, object identity, one unacceptable outcome and the proposed way to observe it. Keep this brief under the review owner’s control. Pass the same brief to implementers and reviewers. Preserve it when changing worktrees. If the base advances, compare the affected files and registration changes and update the brief deliberately.

For research, search the process index first. Ask what is allowed at entry, which object crosses the boundary, who can still refuse, what persists and what the next reader will observe. For example, investigate a missing quota with the following queries.

```sh
python3 -B scripts/specmap/check.py --find 'op:worker_usage'
python3 -B scripts/specmap/check.py --find worker-linux-profiles.multi-profile-report --json
python3 -B scripts/specmap/check.py --impact internal/worker/agent/usage.go
```

Look up the corresponding test and at least one consumer. Check the [history](history.md) when a guide, an old tag or a comment implies a different rule. For product and deployment questions use the exact installed component build. A release can carry unchanged components from older tags.

## 2. Choose the disposition

| Situation | Record | Verification |
| --- | --- | --- |
| Research | Question, current behavior, alternatives and unresolved assumptions. Keep unapproved ideas outside current specs. | Trace the source, registered entry points, clients and tests. |
| Restoration | Existing requirement and transition, failing variant and smallest repair. | Show the regression on the old behavior and success after repair. Preserve the rule. |
| Changed behavior | A native change with a proposal, affected capabilities, design, delta specs and tasks. | Demonstrate both the desired outcome and a discriminating failure before archiving. |
| No change to behavior | A reason, exact paths and evidence that downstream behavior is unchanged. | Review the diff, run relevant checks and avoid changing rules solely to satisfy a checklist. |
| Unresolved conflict | Observation, conflicting evidence, affected journey, impact, owner and a retest in the [gap register](gaps.md). | Preserve the supported rule until the conflict is resolved. |

Use the [architecture spine](../../docs/architecture/ARCHITECTURE-SPINE.md) for implementation choices and [contribution rules](../../CONTRIBUTING.md) for tests and release scope. A migration or client-specific exception deserves an explicit decision. Record the owner, alternatives, reason, consequences and any rule it replaces.

## 3. Propose a change before coding

Use the public OpenSpec CLI pinned by `scripts/specmap/check.py`. The project has one local planning home.

```sh
export OPENSPEC_TELEMETRY=0
minion_spec() {
  npx --yes --ignore-scripts --package=@fission-ai/openspec@2.4.1 -- openspec "$@"
}
change=describe-the-change
minion_spec new change "$change"
minion_spec status --change "$change" --json
minion_spec instructions proposal --change "$change"
```

Set `change` to a descriptive kebab-case name before running the commands. Use the same `instructions` command for design, specs and tasks as they become available. Identify the base revision, affected consumers and intended rollout in the proposal. Keep uncompleted work open in the native task list.

Place deltas below `openspec/changes/<change-id>/specs/<capability>/spec.md`. Use the native ADDED, MODIFIED, REMOVED and RENAMED requirement sections as applicable. A modified requirement replaces its whole prior block. Carry forward every retained scenario and transition ID. Explain a removal and its migration path. Reconcile conflicting changes to the same requirement against the actual base before merging. See the [writing guide at the adopted release](https://github.com/Fission-AI/OpenSpec/blob/v2.4.1/docs/writing-specs.md).

## 4. Describe observable outcomes

Each current capability occupies one directory in `openspec/specs`. Include a purpose, normative `### Requirement:` headings with SHALL or MUST, then `#### Scenario:` headings. Write separate `- **WHEN**` and `- **THEN**` lines. Name the outcome the actor can observe. Keep a test reference next to each case. Link a manual procedure where execution needs an appliance or device.

A one-line HTML comment inside the scenario indexes each transition. The prose defines the requirement. The annotations power the offline map and impact query. For a worked example, open the raw [interaction scenarios](../specs/interactions/spec.md) or inspect a compact record locally.

```sh
python3 -B scripts/specmap/check.py --find interactions.push-uncertain --json
```

| Fields | Interpretation |
| --- | --- |
| `id`, `from`, `to` | Stable, namespaced transition and state IDs. Share a state across capabilities only if the next legal actions really match. Use a distinct ID for an operation result and a later durable event. |
| `actor`, `event`, `outcome`, `guard` | Who acts, the trigger, the visible disposition and any qualifying condition. Branches with the same actor, state and event need distinguishable outcomes or guards. |
| `entry`, `end`, `stay` | An entry marks the source. An end marks the destination and permits no outgoing edge. A self-loop needs an explanation of what remains possible. Give waiting states a real completion, retry, timeout or operator action. |
| `requires` | Declare the required sibling outcomes on a fallible action. Keep the list explicit so deleting the negative branch fails validation. |
| `source`, `paths` | Use a primary `code:relative/path` and exact registration keys from [the inventory](registrations.tsv). Include additional implementation paths for a downstream reader, store or shared protocol. |
| `test`, `via` | A file and named test separated by `::`, a complete executable harness, or a guide for manual review. Modes identify the evidence to seek. Record execution separately. |
| `expect`, `absent`, `equal` | Compare independently observed fields with literal values, absent keys or pairs that should agree. Include a positive identifier or version anchor so two absent records cannot establish a match. |
| `sequence`, `handoff` | Name required contiguous preceding steps. A receiving edge can name the preceding transition and the sending and receiving environments. Carry an opaque correlation ID across processes. |
| `logs`, `noLog` | Expected event and sink pairs use `event@sink`. Message labels can use hyphens for spaces. An empty list needs the observation boundary or the reason no event is expected. An unmeasured sink provides no proof of silence. |

## 5. Reconcile the implementation

- Inspect registrations and sinks independently. The [file inventory](scope.tsv) gives one primary capability per product file. It includes test fixtures, vendor files, documentation, examples and delivery tooling. Add or remove rows when the corresponding files change. Preserve alphabetical path order and use a tab between path, role and capability.
- For a new operation, also check the catalog’s typed arguments, permissions, feature requirements, REST and OpenAPI forms, CLI, MCP filters, Worker negotiation and actual consumer. A name in one inventory cannot establish support on all platforms.
- Run `python3 -B scripts/specmap/check.py --live` on Linux. For intentional registration changes, run `python3 -B scripts/specmap/check.py --refresh`, inspect the inventory diff, then map new keys to the relevant cases. A refresh never writes requirements.
- For a normal review use `--impact path/to/file ...`. Inspect the primary owners, directly cited transitions and neighboring consumers. The JSON result conservatively includes connected transitions in both directions. A very large connected component needs a reasoned scope decision. Treat an unclassified or removed path separately and look up its previous consumers at the base.
- Regenerate a full report with `--live --strict --report /tmp/minion-contract.json` when changing authorization, instrumentation, schema, registration or routing. Compare it with the prior report using stable IDs. Review changed and retired branches, actor reachability, late events, loops, guard conditions and timing. Include the exact tested source and candidate tree in private evidence.

## 6. Challenge and deliver

Use an isolated fixture with a second identity or object. Record the initial state, the action, the durable effect and the downstream observation independently. Test one refusal and an interruption before and after commitment. Repeat or reorder delivery where appropriate. Check what happens after a role, grant, session instance, destination or enrollment changes. Inspect each intended log sink and verify redaction with synthetic values. Never put session contents, credentials, actual operator data or raw traces into Git.

Freeze the planned assertion set before a controlled challenge. In a disposable checkout, introduce one known wrong outcome. The same test must pass on the unmodified candidate and fail at the intended assertion for the changed outcome. A build failure, skip, timeout or unrelated failure is inconclusive. Keep environment, revision, fixture, execution identity, mode and step order explicit. Do not copy expected fields into observations. See the [verification record](verification.md).

Run the native checks and the relevant product tests. Rehearse `minion_spec archive "$change" --yes` in a disposable checkout containing the exact candidate. Check the entire before-and-after spec diff, including deletions, unrelated scenarios and completed tasks. Resolve stale or overlapping changes before archiving the reviewed result in the real checkout. Do not force the archive past a validation error. Run `make check-spec` again, followed by the required product gates.

An independent reviewer should compare the original question and forbidden outcome with the final tree, selected tests and linked consumers. Publish only the reviewed candidate after checks pass. Check that the actual merge tree matches the tested one. If it differs, rerun verification. For a product release, verify the release manifest, signatures, selected component builds and installable assets as described in the [release process](../../CONTRIBUTING.md#releases). Confirm a deployed version through fresh readback before reporting a rollout.
