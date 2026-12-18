## Why

The desktop tray of Linux lags behind the Windows tray. Its sign-in window has no way to open the sign-in address again once the browser tab is lost, a missing `zenity` program leaves every dialog silent with no explanation, and the GNOME-only AppIndicator advice reads like a prerequisite of every Linux desktop. The tray's only input, `minion worker status --json`, is also tested against canned replies only, so a change of the producer can break the tray without a failing check.

## What Changes

- The Linux sign-in window gets "Open in browser" while it shows an address. It opens the address with `xdg-open` after checking that it is an http or https address, and shows the window again. The command still opens the browser once by itself; no other window, confirmation or tick is added, so the Connect and Sign in flow keeps the same number of interactions.
- At start on Linux the tray checks for a dialog program. Without one, a disabled menu item and a line on standard error name the `zenity` package; neither needs a dialog.
- The AppIndicator hint appears on standard error only when `XDG_CURRENT_DESKTOP` names GNOME. KDE, Xfce and Cinnamon get no such hint.
- A contract test runs the tray's status parser against the real output of `minion worker status --json` built from the same commit, for a Worker that was never set up, on Linux and Windows in the tray workflow. Changes of the status producer trigger that workflow.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `worker-presence-tray` adds a requirement for the Linux desktop support and the status contract of the tray.

## Impact

Base: `6aa3ad3e` on main. Code: `cmd/minion-tray/gui.go`, `internal/tray` (new `desktop.go`, `signin_window.go`; `proc_unix.go` opens addresses), tests in `internal/tray`, `.github/workflows/tray.yml`, `docs/guides/tray.md`. Only the `tray-linux` artifact changes behavior; `tray-windows` and `tray-macos` gain no visible change (macOS `openAddress` uses `open` but no window calls it). The Worker, its status output and the Hub are unchanged. Non-goals: no new automatic browser launch, no change to the Windows or macOS sign-in windows, no package dependency on `zenity` or `xdg-utils`.

Scope, defaults and disclosure stay with the owner's UX directive: no checkbox, confirmation or extra dialog in a basic flow.
