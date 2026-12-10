# What became of session control

Back to the [README](../../README.md).

Session control (0.8) let one controller session drive sessions on other Workers. From 0.9.0 the Hub computed that reach from master sessions, and since v0.34.0 there is one access model: **everything a session reaches on another Worker is a grant**. The page and the guide are [Access: who reaches what](access.md).

- A session that holds a grant lists, reads and types with the local `minion` command line and `minion mcp`, without an API key ([use a grant from the source session](access.md#use-a-grant-from-the-source-session)).
- The stored 0.8 grants were already master sessions; the Hub of v0.34.0 converted them into grants with the rest ([how](access.md#upgrading-to-v0340-master-sessions-become-grants)).
- `session_control_list` and `session_control_set` are refused on a converted Hub with `conflict` and a pointer to `grant_list` and `grant_set`; they are removed in the next release. The old page `/admin/session-control` has no navigation entry.
- Why a call is refused: **Access > Why?** ([find out why](access.md#find-out-why-a-call-is-refused)).

The limits of a session name taken on trust, and of sessions on one Worker, are in [Limits](access.md#limits-and-what-is-not-protected) and [security](../security.md#worker-isolation-one-compromised-worker-does-not-reach-the-others).
