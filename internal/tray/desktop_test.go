package tray

import (
	"strings"
	"testing"
)

// A missing dialog program is said in the menu and on standard error, which
// need no dialog; the AppIndicator hint is for GNOME only.
func TestCheckDesktop(t *testing.T) {
	env := func(desktop string) func(string) string {
		return func(k string) string {
			if k == "XDG_CURRENT_DESKTOP" {
				return desktop
			}
			return ""
		}
	}
	for _, tc := range []struct {
		goos, desktop string
		dialogs       bool
		menu, gnome   bool
	}{
		{"linux", "ubuntu:GNOME", true, false, true},
		{"linux", "GNOME", false, true, true},
		{"linux", "KDE", true, false, false},
		{"linux", "XFCE", false, true, false},
		{"linux", "X-Cinnamon", true, false, false},
		{"linux", "", true, false, false},
		{"freebsd", "gnome", true, false, true},
		{"windows", "GNOME", false, false, false},
		{"darwin", "", false, false, false},
	} {
		c := CheckDesktop(tc.goos, env(tc.desktop), tc.dialogs)
		logs := strings.Join(c.Logs, "\n")
		if (c.MenuLine != "") != tc.menu {
			t.Errorf("%s %q dialogs=%v: menu line %q, want one: %v", tc.goos, tc.desktop, tc.dialogs, c.MenuLine, tc.menu)
		}
		if tc.menu && (!strings.Contains(c.MenuLine, "zenity") || !strings.Contains(logs, "install the zenity package")) {
			t.Errorf("%s %q: the missing program is not named: menu %q, logs %q", tc.goos, tc.desktop, c.MenuLine, logs)
		}
		if !tc.menu && strings.Contains(logs, "zenity") {
			t.Errorf("%s %q dialogs=%v: zenity named although nothing is missing: %q", tc.goos, tc.desktop, tc.dialogs, logs)
		}
		if strings.Contains(logs, "AppIndicator") != tc.gnome {
			t.Errorf("%s %q: AppIndicator hint %v, want %v: %q", tc.goos, tc.desktop, !tc.gnome, tc.gnome, logs)
		}
	}
}
