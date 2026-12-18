# Design

The rule lives in the store merge (`Store.NativeUsageWith`), which cannot import the agent package. The agent passes the capability in a `NativeUsageRead` value; its zero value is the rule of a platform with process access, so every existing caller and test keeps the Linux behaviour. `NativeUsage` and `NativeUsageWithClaudeScopes` delegate with that zero value.

The capability is `platformProcessAccess()` in `usage_access_unix.go` (true) and `usage_access_other.go` (false), read through the package variable `processAccessReadable` that tests replace, like `processAccess`. A failed read of one process on Linux is not the capability: it still drops an unverified attribution.

Only `AuthMode == "unknown"` is excused on a platform without process access. A session that reports subscription access without its verified account, API or custom-endpoint access, or a different verified account keeps today's outcome on every platform. macOS uses the unix adapter and keeps today's rule; it is outside this change.

The stored account carries a local `local_explicit` mark, set by `minion worker config usage record --account/--subscription-profile` and by an exporter bound to an account or profile, never for an auto-discovered login. Only marked rows use the exception. When the exception applies, other native runs of the same host session within its lifetime are checked: API access or another subscription there makes the session ambiguous. A queued event keeps its own account only when it equals the session's, otherwise it is cleared. Rows stored before the mark existed are not attributed without process access. The mark never reaches a report, so Linux output is unchanged.
