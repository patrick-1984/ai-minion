## ADDED Requirements

### Requirement: Support the Linux desktop in the tray

On Linux the tray SHALL offer an explicit action that opens the sign-in address again from the sign-in window. It SHALL add no automatic launch, dialog, confirmation or tick to the Connect and Sign in flow, and SHALL refuse every address that is not an absolute http or https address. A missing dialog program SHALL be reported without a dialog, and the AppIndicator hint SHALL appear only on GNOME.

#### Scenario: Open the sign-in address again from the Linux sign-in window

- **WHEN** the Linux sign-in window shows an address and the person presses "Open in browser"
- **THEN** the tray opens that address once with xdg-open and shows the window again with the same text. Without the press nothing is opened, and only Close ends the window

[Source](../../../../../../internal/tray/signin_window.go) · [TestLinuxSignInWindowReopensTheAddress](../../../../../../internal/tray/signin_window_test.go)

<!-- transition {"id":"worker-presence-tray.signin-reopen","from":"worker-presence-tray.tray-visible","to":"worker-presence-tray.tray-visible","actor":"operator","event":"open-signin-address","outcome":"reopened","stay":"The sign-in window keeps following the registration until it is closed or the registration is over.","requires":["reopened","refused"],"expect":{"addresses_opened":1,"window_shown_again":true,"automatic_opens_added":0,"dialogs_added":0},"source":["code:internal/tray/signin_window.go"],"paths":["cmd/minion-tray/gui.go","internal/tray/proc_unix.go","internal/tray/tray.go"],"test":"internal/tray/signin_window_test.go::TestLinuxSignInWindowReopensTheAddress","via":["test"],"logs":[],"noLog":"The fixture records the windows opened and the addresses handed to the opener."} -->

#### Scenario: Refuse an address that is not a web address

- **WHEN** the address to open is empty, starts with a dash, has another scheme, no host or credentials
- **THEN** no program is started and the tray reports the failure; a missing xdg-open names the xdg-utils package

[Source](../../../../../../internal/tray/proc_unix.go) · [TestOpenAddressUsesXdgOpen](../../../../../../internal/tray/proc_unix_test.go)

<!-- transition {"id":"worker-presence-tray.signin-reopen-refused","from":"worker-presence-tray.tray-visible","to":"worker-presence-tray.tray-visible","actor":"operator","event":"open-signin-address","outcome":"refused","stay":"The window stays open and shows the address to copy.","requires":["reopened","refused"],"expect":{"program_started":false,"only_argument_is_address":true},"source":["code:internal/tray/proc_unix.go"],"paths":["internal/tray/tray.go"],"test":"internal/tray/proc_unix_test.go::TestOpenAddressUsesXdgOpen","via":["test"],"logs":[],"noLog":"The test replaces xdg-open on PATH and reads the arguments it received."} -->

#### Scenario: Name a missing dialog program without a dialog

- **WHEN** the tray starts on a Linux desktop without zenity, qarma or matedialog
- **THEN** the menu shows a disabled line that names the zenity package and standard error says which windows cannot open and how to install it

[Source](../../../../../../internal/tray/desktop.go) · [TestCheckDesktop](../../../../../../internal/tray/desktop_test.go)

<!-- transition {"id":"worker-presence-tray.dialogs-missing","from":"worker-presence-tray.tray-visible","to":"worker-presence-tray.tray-visible","actor":"operator","event":"start-tray","outcome":"dialogs-missing","guard":"No dialog program is found on a desktop other than Windows or macOS.","stay":"The menu items that run commands without a dialog keep working.","expect":{"menu_line_names_package":true,"dialog_needed":false},"source":["code:internal/tray/desktop.go"],"paths":["cmd/minion-tray/gui.go"],"test":"internal/tray/desktop_test.go::TestCheckDesktop","via":["test"],"logs":["dialog-program-missing@stderr"]} -->

#### Scenario: Give the AppIndicator hint on GNOME only

- **WHEN** the tray starts on a desktop whose XDG_CURRENT_DESKTOP names GNOME, or on KDE, Xfce or Cinnamon
- **THEN** only the GNOME desktop gets the AppIndicator hint on standard error; the others get none

[Source](../../../../../../internal/tray/desktop.go) · [TestCheckDesktop](../../../../../../internal/tray/desktop_test.go)

<!-- transition {"id":"worker-presence-tray.gnome-hint","from":"worker-presence-tray.tray-visible","to":"worker-presence-tray.tray-visible","actor":"operator","event":"start-tray","outcome":"gnome-hint","guard":"XDG_CURRENT_DESKTOP names GNOME.","stay":"The hint is informational; the tray runs as on any desktop.","expect":{"hint_on_gnome":true,"hint_on_kde_xfce_cinnamon":false},"source":["code:internal/tray/desktop.go"],"paths":["cmd/minion-tray/gui.go"],"test":"internal/tray/desktop_test.go::TestCheckDesktop","via":["test"],"logs":["gnome-appindicator-hint@stderr"]} -->

### Requirement: Read the real status output in the tray

The tray's status parser MUST accept the real output of `minion worker status --json` built from the same commit, on Linux and on Windows.

#### Scenario: Read the real status output of the same commit

- **WHEN** the tray workflow runs the tray's status parser against `minion worker status --json` of a Worker that was never set up, on Linux and on Windows
- **THEN** every field the tray reads is present with the JSON type it expects and the menu shows the Worker stopped and not set up

[Source](../../../../../../internal/tray/tray.go) · [TestStatusContract](../../../../../../internal/tray/status_contract_test.go)

<!-- transition {"id":"worker-presence-tray.status-contract","from":"worker-presence-tray.tray-visible","to":"worker-presence-tray.tray-visible","actor":"operator","event":"read-real-status","outcome":"decoded","stay":"The tray keeps polling the status every five seconds.","expect":{"fields_checked":"all fields of Status","status_line":"Worker stopped","platforms":["linux","windows"]},"source":["code:internal/tray/tray.go","cli:worker status"],"paths":["internal/cli/worker_status.go","internal/worker/agent/status.go",".github/workflows/tray.yml"],"test":"internal/tray/status_contract_test.go::TestStatusContract","via":["test"],"logs":[],"noLog":"The test reads the command output and the tray view only."} -->
