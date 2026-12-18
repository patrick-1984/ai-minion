# Design

The rule lives in the store merge (`Store.NativeUsageWith`), which cannot import the agent package. The agent passes the capability in a `NativeUsageRead` value; its zero value is the rule of a platform with process access, so every existing caller and test keeps the Linux behaviour. `NativeUsage` and `NativeUsageWithClaudeScopes` delegate with that zero value.

The capability is `platformProcessAccess()` in `usage_access_unix.go` (true) and `usage_access_other.go` (false), read through the package variable `processAccessReadable` that tests replace, like `processAccess`. A failed read of one process on Linux is not the capability: it still drops an unverified attribution.

Only `AuthMode == "unknown"` is excused on a platform without process access. A session that reports subscription access without its verified account, API or custom-endpoint access, or a different verified account keeps today's outcome on every platform. macOS uses the unix adapter and keeps today's rule; it is outside this change.
