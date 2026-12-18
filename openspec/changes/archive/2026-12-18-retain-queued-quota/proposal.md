## Why

Refresh queues a native check until the next eligible time. A delayed request can hide a conditional forecast even while the last successful reply is still recent. An in-progress check also has a start time that must remain distinct from the last successful reading.

## What Changes

- Retain the previous matching response during a same-source wait or a valid successor query.
- Keep the original reading date, check date and expiry. Refuse mismatches and invalid or superseded checks.
- Align the account list and the signed-in API during refresh.

## Capabilities

### Modified Capabilities

- `hub-usage` preserves a confirmed allowance during Refresh.

## Impact

A Hub-only correction to v0.35.23. The request contract, Worker, scheduler, model selection, call budget and storage schema stay unchanged.
