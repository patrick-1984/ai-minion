# Instructions for coding agents

These rules apply to every agent (Claude Code, Codex and others) that changes this repository. Read [CONTRIBUTING.md](CONTRIBUTING.md) for the build, test and documentation rules; this file adds what agents must not skip.

## Start research and changes with OpenSpec

Read the [behavior index](openspec/README.md) and [workflow](openspec/context/workflow.md). Query the affected operation, state or file with `python3 -B scripts/specmap/check.py --find QUERY`. Read the owning requirements and follow the actual effect through related clients, persistence, refusal and recovery. Confirm behavior against source and tests. Preserve the architecture spine and the delivery rules below. Bring contradictions to the gap register.

For a new rule, start a native change in `openspec/changes/` before implementation. For a restoration, cite the violated scenario and add a failing regression. Reconcile the exact candidate with its base, current specs, file index and registration snapshot. Run `make check-spec` and the relevant product tests. Never infer runtime coverage from the map alone.

## UX directive (owner, binding)

Minion is streamlined the way NetBird is. Every design, plan, review and change of a screen, dialog, page or command follows these rules; they win over any other design note in this repository or in research documents:

- The basic flows (join, scan a QR code, sign in, connect, open a session) work with one action. Scan QR code opens the camera and the first valid code joins; nothing else is asked.
- No checkbox, consent tick or extra confirmation gates a primary action. A required tick before a button is a defect, not a safeguard.
- Use sensible defaults and one passive line that says what the default does and where to change it later (for example "This device reports usage and shares its sessions with your Hub; change it later in Settings"). Settings change behavior after the fact; they never block the first run.
- Security comes from the Hub side: the approval of a new device with its fingerprint words or confirmation code, the invitation code, the administrator's policy. It never comes from friction on the device. Friction makes people click blindly, so it makes the product less secure, not more.
- Every design or UI review counts the taps and ticks of each basic flow and reports them. A tap, tick or dialog that is not essential to the flow is a defect and is removed before the change ships. "It makes it more secure" or "it makes consent explicit" is not a reason to keep one.

## Review the visuals of every UI change

Any change that affects what a person sees (templates, CSS, client scripts, the tray, text printed to a terminal) is reviewed visually before it is reported as done:

- Run the changed build and open the changed pages or screens in a real browser (or desktop, for the tray). Sign in the way the environment allows.
- Take screenshots and look at them: at a wide desktop width, a laptop width (about 1024 px), a tablet width (about 768 px) and a phone width (about 390 px), in light and dark mode, with realistic data (long names, long values, empty and offline states).
- Check that nothing a person needs is cut, hidden, overlapped or misaligned, and that the page does not scroll sideways. Values that people compare by eye (fingerprints, key words, codes) must always be shown in full.
- Measurements in tests are not a substitute for looking at the result. Report what you looked at, at which sizes.

## Ship Hub-only fixes on the fast path

When a change touches only the Hub (web UI templates, CSS, client scripts, Hub-only page handlers, and their docs), deliver it quickly:

- Do not rebuild or update the Workers. Workers on the previous release keep working with the new Hub; update only the Hub.
- Skip the heavy gate run (race tests with tmux and end-to-end tags, cross builds, the install test, lint-negative, vulnerability scan). Run the tests of the changed Hub packages (for example `go test ./internal/hub/web/...`) and `make lint`, plus the visual review above.
- A change counts as Hub-only only if it touches nothing under `internal/worker/`, the Worker protocol, exporters, the CLI or installers. Split a mixed change: ship the Hub-only part on this fast path and the Worker part as its own release with the full gates.
- CI on the pull request still runs in full; the fast path saves the local gate run and the Worker rollout, not the review.

## Software feedback loop

At the start of a repository task, read any saved software lessons for this project. Use the private local
`ai-minion/software-lessons.md` file under `XDG_STATE_HOME` or `~/.local/state` on Unix. On Windows use
the same relative path under `LOCALAPPDATA`. A missing file means there are no saved lessons yet.

Record improvements to the Minion Hub, workers, installers, or operator workflow. Keep conversation transcripts, terminal output, worker identities, private logs, and credentials out of software lessons.

After a major change and at close-out, save generalized lessons that will help on a future task. Record
the verified symptom or gap, the useful change, and how it was checked. Deduplicate existing lessons.
Keep the file local and outside the repository. Share any relevant core-project fix or feature suggestion
with the user, including its expected benefit. A suggestion stays a proposal until the user asks to implement it.

## Component releases

Every `vX.Y.Z` release names the artifacts it builds in `release/ARTIFACTS`
(`version=vX.Y.Z`, `artifacts=<comma-separated list>`; see
[Releases](CONTRIBUTING.md#releases) for the artifact names and which changes
need which artifact). Build only the artifacts the change reaches; every other
payload is carried byte for byte from the previous published release after its
signed checksums verify. Use `artifacts=all` only when the change really
reaches every artifact. The new release metadata, installer scripts and image
tag are signed for the new tag, and the draft stays gated on the install smoke
tests of the rebuilt artifacts.

## Suggestion: faster agent reviews before a release (proposal, not in force)

The independent release-speed review (2026-12) found that sequential agent
review rounds take more time before the release pull request than CI takes
after it. Proposed rule, for the owner to adopt or reject:

- Classify a change once. For a known, low-risk fix, skip the separate design
  review and run one short independent review in parallel with local
  validation and unsigned candidate builds.
- Run research verification in parallel with independent preparation.
- A second review round only for verified blocking fixes.
- Give the release one deadline and start independent work before waiting on
  a review. A review that times out or is incomplete sends the change down the
  slower path; it never passes by default.
