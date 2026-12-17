## Why

After a temporary loss of service a signed-in subscriber can see no limits for hours. Owners also need to tell which weekly allowance they are reading and which operations a selected session can perform while its console is private.

## What Changes

- Recover failed native account checks on a bounded schedule. Show when the Hub can try again without refreshing old observations or ignoring provider cooldowns.
- Give each reported quota its own clearly labelled row and align its percentage, remaining allowance, reset and pace. Preserve compact account actions and details.
- Show Warsaw civil time on Usage screens and keep the complete Hub fingerprint in the navigation line.
- Keep owner-selected subscription checks and separately authorized maintenance on a dedicated route. Expose recovery for a verified current selection and explain waiting or unsupported states.
- Preserve the normal console policy, owner identity, fresh connection, account and process verification. Keep inactivity checks and the separate update opt-in.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `hub-usage` covers native retries and the two account views.
- `subscription-monitors` covers eligibility, recovery and update controls.
- `hub-interface-shell` covers the fingerprint and its copy control.
- `hub-worker-routing` covers the restricted scheduling path to compatible Workers.

## Impact

Start from Minion v0.35.18 at 5f6fd0249994309fb80eaba8a36ea79b34263b8d. The Hub image contains the scheduling, owner-only browser and routing changes. Verify against existing and upgraded Linux Workers. Deliver Worker behavior separately. Ordinary interactive callers gain no new session access.
