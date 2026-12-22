## Decisions

The managed tmux reason identifies the Android default. Session sharing and terminal grants are checked as before. No policy row is seeded.

App and Minion files permission comes from the operation's own flag on a valid grant. A verified operation that targets the Worker can use a wildcard grant without materializing a target session. Final admission still checks the live enrollment and grant, and ongoing reads and transfer publication still recheck current authority.

Advertise a separate feature for the added Minion files operations. An older Worker keeps its existing map enforcement and rejects operations requiring the new capability. Preserve the authenticated source and operation throughout dispatch.
