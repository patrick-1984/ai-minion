# What became of master sessions (Minion control)

Back to the [README](../../README.md).

Since v0.34.0 there is one access model: **everything a session reaches on another Worker is a grant**. The page and the guide are [Access: who reaches what](access.md).

Before v0.34.0, an administrator nominated a **master session** on **Access > Minion control**, and target Workers **accepted control from** its Worker (or from All Workers). The Hub of v0.34.0 converted those settings into ordinary grants at its first start ([how](access.md#upgrading-to-v0340-master-sessions-become-grants)):

- a master session by name became one Control grant per Worker that accepted it, with the **Pipe** box;
- a session-bound (Verified) master became the same grants, tied to its prepared terminal;
- "All Workers" became one grant per master session that existed then; nothing is implied for later ones;
- the file and app boxes of an acceptance became the boxes of those grants;
- a master that gave nothing (its owner could not reach the target) became a suspended grant that an administrator approves or revokes.

"Master session" remains a name people use for a session with Control grants on whole Workers; no page and no operation uses it. The switch **User-managed** is now **People and API keys** on the Access page: it is about people and API keys and never about sessions.

The operations `control_set_master`, `control_set_accept`, `control_set_bound_master` and `control_check` were refused in v0.34.0 and are removed since v0.34.1 (the Hub answers `unsupported_op`); use `grant_set`, `grant_bind` or `access_explain` ([the operations](access.md#the-operations)). `control_set_worker` has only `user_managed` and refuses `accept_all`. v0.34.1 also drops the tables of Minion control ([how](access.md#upgrading-to-v0340-master-sessions-become-grants)). `/access/control` leads to the Workers section of **Access**.
