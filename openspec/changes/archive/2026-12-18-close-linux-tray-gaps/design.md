# Design

## Context

The tray is a separate binary that runs `minion` commands and reads `minion worker status --json`. Its dialogs come from the zenity library: native dialogs on Windows and macOS, the `zenity` program (or `qarma`, `matedialog`) on Linux. The sign-in window is a pulsating progress window whose text follows the registration.

## Decisions

The Linux progress window of the zenity program can carry one extra button, and pressing it ends the program. `tray.ReopenWindow` therefore opens the window with "Open in browser" only while the text has an address line (`SignInAddress`), replaces it when the text gains or loses that line (the first window opens with the first text, so it has the button from the start when the address is already known), and on a press opens the address and shows a new window with the same text. Only Close ends the window as before. The address goes through `OpenAddress`, which refuses anything but an absolute http or https address with a host and without credentials before starting `xdg-open`, so the argument never starts with a dash.

The desktop check runs once at start (`tray.CheckDesktop`). A missing dialog program cannot be reported by a dialog, so it is a disabled menu item and a line on standard error. The GNOME hint is a line on standard error only, because on GNOME without the extension the icon and its menu are not visible.

The contract test is skipped unless `MINION_TRAY_CONTRACT_BIN` names a `minion` built from the same commit. The tray workflow builds one with `CGO_ENABLED=0` on ubuntu-latest and windows-latest and fails if the test skips, so the main race suite does not build a second binary. The test clears the `MINION_` settings, uses a private state directory, tmux socket and runtime directory, and checks every JSON field that `Status` decodes; a field added to `Status` without a contract entry fails the test.

## Boundaries

No change of the Worker, its status output, the CLI's own browser launch, the Windows message box or the macOS window. No new package dependency.
