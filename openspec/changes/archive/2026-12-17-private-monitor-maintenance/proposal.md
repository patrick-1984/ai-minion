## Why

A Worker can recognize a subscription while losing its monitor after a normal launcher starts the harness, or take an entire polling cycle to recover a profile after a local login refresh. An owner who selects monitoring or maintenance for a private session needs the Worker to perform only those specific tasks without sharing the console.

## What Changes

- Recheck a changed Claude profile with fresh, stable identity evidence before requesting quota. Keep distinct accounts separate and discard any quota that straddles a credential change.
- Recognize a single foreground Codex runtime launched through its npm wrapper and accept supported sandbox choices that leave authentication unchanged. Keep conflicting processes and alternate routes ineligible.
- Support an authenticated owner selection on Linux tmux Workers for a fixed private Claude quota refresh. Keep automatic harness maintenance independently authorized and require a current access map for unshared maintenance.
- Verify the handoff of a supported native Claude foreground job beneath a waiting shell. Allow the selected job to adopt a verified release that is already installed while another job continues on its current release.
- Support an independently verified, vendor-signed Linux Codex standalone distribution in a recognized user-local layout. Allow only the Worker-owned reader to resume automatically.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `worker-usage` covers detached Claude quota recovery.
- `worker-linux-profiles` covers stable active profile evidence and Codex invocation eligibility.
- `worker-agent-detection` covers the native foreground process under the Codex npm launcher.
- `worker-session-operations` covers private prompt authority, scoped maintenance and verified native handoffs.

## Impact

Start from Minion v0.35.18 at `5f6fd0249994309fb80eaba8a36ea79b34263b8d`. Deliver the Linux Worker archives and packages separately from the Hub. The new private-prompt capability is negotiated. Existing sessions retain their ordinary sharing rules and earlier peers retain their supported paths.
