## Why

The published Windows Worker is v0.35.15 while Linux runs v0.35.26. A Windows rebuild at the current base must not regress Windows. Since v0.35.16 the native usage merge drops the subscription account of an exporter observation whenever the live Claude or Codex session has no independently verified account. A Windows Worker cannot read the access of any session's process, so no Windows session ever has that proof: an explicitly attributed observation (for example one recorded with `minion worker config usage record --account`) would lose its account and quota windows after the upgrade. The populated Worker store upgrade through migration 0021 and the usage features a Windows Worker announces were also untested on Windows.

## What Changes

- Make the platform's process-access capability explicit next to the process-access adapters: the unix adapter can read process access, the non-unix adapter never can.
- On a platform without process access, an operator-attributed subscription observation (marked when it is stored) keeps its account while the session's access is unknown, as in v0.35.15, unless another run of the same host session observed API access or another subscription; a queued event never moves to it. Observed API or custom-endpoint access and a different verified account still win; a subscription session without its verified account still drops the attribution. Linux behaviour is unchanged.
- Add a platform-neutral populated-upgrade test from the v0.35.15 schema (migrations 0001 to 0020) through migration 0021, including the private backup, the newer-schema refusal and the restore from the backup.
- Add Windows-tagged tests for the capability, the attribution through the real Windows adapters and the usage features a Windows Worker announces on the ConPTY and psmux session hosts, and select every new test in the Windows workflow.

## Capabilities

### Modified Capabilities

- `worker-usage` keeps an explicit attribution on a Worker without process access and states the usage features a Windows Worker announces.
- `worker-runtime` covers the upgrade and rollback of a populated store of an earlier release.

## Impact

Base revision 6aa3ad3e (v0.35.28+). Worker code that runs on every platform (`internal/worker/store/usage_native.go`, `internal/worker/agent/usage.go` and the process-access adapters); only the non-unix build changes behaviour. No protocol, schema, Hub, CLI or setting change. Rollout: the next Windows Worker rebuild (`worker-windows`); Linux, macOS and Android Workers report the same as before. Consumers: the Hub usage collector reads the same report fields.
