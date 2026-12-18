package tray

import "strings"

// DesktopCheck is what the tray finds about the desktop it runs on at start.
type DesktopCheck struct {
	// MenuLine is the text of a disabled menu item that says what is missing;
	// empty when nothing is.
	MenuLine string
	// Logs are lines for standard error.
	Logs []string
}

// DialogPackage is the package that brings the dialog program of the Linux
// tray.
const DialogPackage = "zenity"

// CheckDesktop looks at the desktop of goos. dialogs reports whether a dialog
// program was found (zenity.IsAvailable: zenity, qarma or matedialog); the
// dialogs cannot say themselves that it is missing, so the menu and standard
// error say it. getenv reads XDG_CURRENT_DESKTOP: only GNOME needs the
// AppIndicator extension to show the icon (KDE, Xfce and Cinnamon show it
// without), so only GNOME gets that hint, on standard error, where it can be
// read when the icon cannot be seen. Windows and macOS have their dialogs and
// their icon area built in.
func CheckDesktop(goos string, getenv func(string) string, dialogs bool) DesktopCheck {
	var c DesktopCheck
	if goos == "windows" || goos == "darwin" {
		return c
	}
	if !dialogs {
		c.MenuLine = "Dialogs unavailable: install the " + DialogPackage + " package"
		c.Logs = append(c.Logs, "the "+DialogPackage+" program is missing, so Connect to a Hub, Sign in, Shared sessions "+
			"and the confirmations cannot open their windows: install the "+DialogPackage+" package (sudo apt install "+
			DialogPackage+", sudo dnf install "+DialogPackage+") and start the tray again")
	}
	if gnome(getenv("XDG_CURRENT_DESKTOP")) {
		c.Logs = append(c.Logs, "GNOME shows tray icons only with the AppIndicator extension: if the Minion icon is "+
			"missing, install gnome-shell-extension-appindicator, log out and in, and enable it in the Extensions app")
	}
	return c
}

// gnome reports whether XDG_CURRENT_DESKTOP (a colon-separated list, such as
// "ubuntu:GNOME") names GNOME.
func gnome(desktops string) bool {
	for _, d := range strings.Split(desktops, ":") {
		if strings.EqualFold(strings.TrimSpace(d), "GNOME") {
			return true
		}
	}
	return false
}
