## Why

On v0.35.38 (d5d8998e), the Hub treats the Android app's only session host as an opt-in hidden desktop host. A fresh owner cannot start a terminal. The verified call path also requires a target terminal for app installation. The Android v0.35.12 Worker supports app installation, but its access map refuses delegated Minion files and it cannot pull from that area without a terminal.

## What Changes

- Allow managed Android session creation by default under the user-controlled Hub policy. Keep explicit Worker choices and both Hub overrides.
- Authorize verified Android app operations against a wildcard Control grant with the app-install flag when the device has no shared session.
- Negotiate session-less Minion files pull and delegated Minion files access. Keep the existing owner and key operations on older Android Workers.
- Describe terminal availability separately from device authority.

## Capabilities

### Modified Capabilities

- `hub-access`
- `hub-file-transfer`
- `worker-file-transfer`
- `cli-device-and-files`

## Impact

Hub routing and grant rechecks, the Worker access map and file root, the calling CLI, and Access status.
