## Objective and scope

What should a caller observe, what must never happen and which files changed? Link the story, issue or research decision and the reviewed base commit.

## OpenSpec impact

- Name the affected capabilities, transition IDs and downstream readers. Give a reason if behavior is unchanged.
- For a restoration, cite the violated rule and the failing regression. For a change, link the proposal, decision, updated scenarios and reviewed archive.
- Include authorization, persistence, compatibility, retries, redaction and recovery where relevant. Identify any remaining unknowns.

## Verification and release

- Record the tests and independently observed effects, including a refusal or a controlled counterexample. Include the result of `make check-spec`.
- Identify the tested revision, intended components, exclusions and how to verify the result after publication.
