package cli

import (
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const browserTestAddress = "https://idp.example/device?user_code=WDJB-MJHT"

// fakeBrowserOpener is an opener of the platform goos with the given
// environment and desktop probe; it records the command it would start.
func fakeBrowserOpener(goos string, env map[string]string, desktop bool, started *[]string) browserOpener {
	return browserOpener{
		goos:    goos,
		getenv:  func(k string) string { return env[k] },
		desktop: func() bool { return desktop },
		start: func(name string, args ...string) error {
			*started = append([]string{name}, args...)
			return nil
		},
		// The search of a test: a name with "missing" has only a batch
		// file beside it, a bare name is found in C:\Apps.
		lookPath: func(name string) (string, error) {
			switch {
			case strings.Contains(name, "missing"):
				return name + ".bat", nil
			case !strings.ContainsAny(name, `\/`):
				return `C:\Apps\` + name, nil
			}
			return name, nil
		},
	}
}

// TestBrowserOpen runs the rule of every platform: when a browser is opened
// and with which command. No case starts a program.
func TestBrowserOpen(t *testing.T) {
	const a = browserTestAddress
	ssh := "192.0.2.10 50000 192.0.2.20 22"
	for _, tc := range []struct {
		name    string
		goos    string
		env     map[string]string
		desktop bool
		want    []string // the command, nil for no browser
	}{
		// Linux and the other Unix systems: NetBird's rule.
		{"linux without a display", "linux", nil, false, nil},
		{"linux service, the desktop probe is not asked", "linux", nil, true, nil},
		{"linux DISPLAY", "linux", map[string]string{"DISPLAY": ":0"}, false, []string{"xdg-open", a}},
		{"linux WAYLAND_DISPLAY", "linux", map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, false, []string{"xdg-open", a}},
		{"linux DESKTOP_SESSION", "linux", map[string]string{"DESKTOP_SESSION": "gnome"}, false, []string{"xdg-open", a}},
		{"linux XDG_CURRENT_DESKTOP", "linux", map[string]string{"XDG_CURRENT_DESKTOP": "KDE"}, false, []string{"xdg-open", a}},
		{"linux session x11", "linux", map[string]string{"XDG_SESSION_TYPE": "x11"}, false, []string{"xdg-open", a}},
		{"linux session wayland", "linux", map[string]string{"XDG_SESSION_TYPE": "wayland"}, false, []string{"xdg-open", a}},
		{"linux session mir", "linux", map[string]string{"XDG_SESSION_TYPE": "mir"}, false, []string{"xdg-open", a}},
		{"linux session tty", "linux", map[string]string{"XDG_SESSION_TYPE": "tty"}, false, nil},
		{"linux session unspecified", "linux", map[string]string{"XDG_SESSION_TYPE": "unspecified"}, false, nil},
		{"linux BROWSER", "linux", map[string]string{"BROWSER": "w3m"}, false, []string{"w3m", a}},
		{"linux SSH without a display", "linux", map[string]string{"SSH_CONNECTION": ssh}, false, nil},
		{"linux SSH with X forwarding", "linux", map[string]string{"SSH_CONNECTION": ssh, "DISPLAY": "localhost:10.0"}, false, []string{"xdg-open", a}},
		{"freebsd DISPLAY", "freebsd", map[string]string{"DISPLAY": ":0"}, false, []string{"xdg-open", a}},
		{"freebsd without a display", "freebsd", nil, false, nil},

		// Windows: an interactive desktop session of its own check.
		{"windows desktop", "windows", map[string]string{"SYSTEMROOT": `C:\Windows`}, true,
			[]string{`C:\Windows\System32\rundll32.exe`, "url.dll,FileProtocolHandler", a}},
		{"windows desktop without SYSTEMROOT", "windows", nil, true, []string{"rundll32.exe", "url.dll,FileProtocolHandler", a}},
		{"windows service or remote shell", "windows", map[string]string{"SYSTEMROOT": `C:\Windows`}, false, nil},
		{"windows SSH_CONNECTION", "windows", map[string]string{"SSH_CONNECTION": ssh}, true, nil},
		{"windows SSH_CLIENT", "windows", map[string]string{"SSH_CLIENT": "192.0.2.10 50000 22"}, true, nil},
		{"windows BROWSER program", "windows", map[string]string{"BROWSER": `C:\Apps\Firefox.EXE`}, true, []string{`C:\Apps\Firefox.EXE`, a}},
		{"windows BROWSER batch file", "windows", map[string]string{"BROWSER": "open.bat"}, true, []string{"rundll32.exe", "url.dll,FileProtocolHandler", a}},
		{"windows BROWSER bare name", "windows", map[string]string{"BROWSER": "firefox"}, true, []string{"rundll32.exe", "url.dll,FileProtocolHandler", a}},
		{"windows BROWSER bare .exe", "windows", map[string]string{"BROWSER": "firefox.exe"}, true, []string{`C:\Apps\firefox.exe`, a}},
		{"windows BROWSER relative .exe", "windows", map[string]string{"BROWSER": `apps\firefox.exe`}, true, []string{`apps\firefox.exe`, a}},
		{"windows BROWSER .exe found as a batch file", "windows", map[string]string{"BROWSER": `C:\missing\firefox.exe`}, true, []string{"rundll32.exe", "url.dll,FileProtocolHandler", a}},
		{"windows BROWSER bare .exe found as a batch file", "windows", map[string]string{"BROWSER": "missing.exe"}, true, []string{"rundll32.exe", "url.dll,FileProtocolHandler", a}},
		{"windows BROWSER .exe folder", "windows", map[string]string{"BROWSER": `C:\x.exe\open.cmd`}, true, []string{"rundll32.exe", "url.dll,FileProtocolHandler", a}},
		{"windows BROWSER in a remote shell", "windows", map[string]string{"BROWSER": "firefox"}, false, nil},
		{"windows display variables do not count", "windows", map[string]string{"DISPLAY": ":0", "XDG_SESSION_TYPE": "x11"}, false, nil},

		// macOS: the launchd session Aqua.
		{"darwin Aqua", "darwin", nil, true, []string{"/usr/bin/open", a}},
		{"darwin headless", "darwin", nil, false, nil},
		{"darwin SSH_TTY", "darwin", map[string]string{"SSH_TTY": "/dev/ttys001"}, true, nil},
		{"darwin SSH with an X display", "darwin", map[string]string{"SSH_CONNECTION": ssh, "DISPLAY": "localhost:10.0"}, false, nil},
		{"darwin BROWSER on the desktop", "darwin", map[string]string{"BROWSER": "firefox"}, true, []string{"firefox", a}},
		{"darwin BROWSER headless", "darwin", map[string]string{"BROWSER": "firefox"}, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var started []string
			got := fakeBrowserOpener(tc.goos, tc.env, tc.desktop, &started).open(a)
			if got != (tc.want != nil) || !slices.Equal(started, tc.want) {
				t.Errorf("opened %v with %q, want %q", got, started, tc.want)
			}
		})
	}
}

// TestBrowserOpenAddress: only an absolute http or https address reaches the
// program, on every platform and in a graphical session.
func TestBrowserOpenAddress(t *testing.T) {
	env := map[string]string{"DISPLAY": ":0"}
	for _, goos := range []string{"linux", "windows", "darwin"} {
		for _, address := range []string{
			"", "/tmp/page.html", "file:///etc/passwd", `C:\Windows\System32\calc.exe`, "-help",
			"javascript:alert(1)", "mailto:alice@example.com", "https://", "https:///device", "idp.example/device",
			"https://:8443/device", "https://user:pass@idp.example/device",
		} {
			var started []string
			if fakeBrowserOpener(goos, env, true, &started).open(address) || started != nil {
				t.Errorf("%s: %q started %q", goos, address, started)
			}
		}
		var started []string
		if !fakeBrowserOpener(goos, env, true, &started).open("http://hub.example:8080/register/8f3k2m") {
			t.Errorf("%s: an http address was not opened", goos)
		}
	}
}

// TestBrowserOpenStartFails: a program that cannot be started is no browser.
func TestBrowserOpenStartFails(t *testing.T) {
	b := fakeBrowserOpener("linux", map[string]string{"DISPLAY": ":0"}, false, new([]string))
	b.start = func(string, ...string) error { return errors.New("xdg-open: not found") }
	if b.open(browserTestAddress) {
		t.Error("a failed start reported a browser")
	}
}

// TestBrowserOpenProbes: the readings of the Windows and macOS probes.
func TestBrowserOpenProbes(t *testing.T) {
	for _, tc := range []struct {
		session uint32
		visible bool
		want    bool
	}{
		{0, true, false},  // services, SSH, PowerShell remoting
		{0, false, false}, // the same
		{1, false, false}, // a window station that is not visible
		{1, true, true},   // the console or a Remote Desktop session
		{3, true, true},
	} {
		if got := windowsDesktop(tc.session, tc.visible); got != tc.want {
			t.Errorf("windowsDesktop(%d, %v) = %v, want %v", tc.session, tc.visible, got, tc.want)
		}
	}
	for name, want := range map[string]bool{
		"Aqua\n": true, "Aqua": true, "StandardIO\n": false, "Background\n": false,
		"System\n": false, "LoginWindow\n": false, "": false, "aqua\n": false,
	} {
		if got := aquaSession(name); got != want {
			t.Errorf("aquaSession(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestBrowserOpenThisProcess: the opener of this process is the real one, and
// it starts nothing for an address that is not a web address. The desktop
// probe answers without an error on this system.
func TestBrowserOpenThisProcess(t *testing.T) {
	b := newBrowserOpener()
	if b.goos != runtime.GOOS || b.getenv == nil || b.desktop == nil || b.start == nil {
		t.Fatalf("the opener of this process is incomplete: %+v", b)
	}
	if openBrowser("file:///etc/passwd") {
		t.Error("a file address was opened")
	}
	switch runtime.GOOS {
	case "windows":
		if _, _, err := windowsSession(); err != nil {
			t.Errorf("windowsSession: %v", err)
		}
	case "darwin":
		_ = interactiveDesktop()
	default:
		if interactiveDesktop() {
			t.Error("an interactive desktop outside Windows and macOS")
		}
	}
}
