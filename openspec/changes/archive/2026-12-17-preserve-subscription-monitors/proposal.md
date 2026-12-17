# Keep subscription monitors useful through incomplete reports

## Why

One report without a recognized harness can permanently retire a live monitor and remove its independent update preference. A reader also needs to tell the difference between unavailable prompt input and a native quota check. An older Worker can leave a newly recognized Ultra account waiting on an identity rejection for hours.

Investigation base f7a3342f9e7b3e60317af1391808add8631d4f10. Delivery base da400442eb087f4d422978cdad294f7ef7dbdf5c includes the verified Linux Ultra reader.

## What Changes

- Pause effects and retry when one observation is incomplete. A confirmed conflict must still retire the prior selection.
- Let the owner resume a stopped selection for the same verified account and live session with a single revision-checked action. No background adoption of changed processes. Preserve uncertainty holds and keep automatic updates off.
- Explain read-only monitoring, stopped selections and incomplete evidence in the Hub.
- Recheck a newly recognized Ultra account on the ordinary native interval after an old identity rejection. Respect provider cooldowns and source preferences.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `subscription-monitors` — Handle incomplete and restored evidence and let an owner explicitly select the current matching process.
- `hub-usage` — Keep an earlier plan spelling conflict from delaying an eligible verified Ultra reading.

## Impact

Hub store, browser presentation and browser-only monitor selection validation. The Hub uses existing fields, Worker features and private grants. No new public endpoint, credential access, console permission, automatic prompts or automatic restart. Release as a separate Hub image with the tested Linux reader carried.
