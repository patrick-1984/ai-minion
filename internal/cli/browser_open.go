package cli

// Opening a sign-in address in the default browser (epic E2, item C9).
//
// While a Worker registers, the command shows the address where the person
// signs in (the identity provider's device page or the Hub's registration
// page) with its QR code, and it prints them in every case. In a graphical
// session it also opens the address in the default browser. Whether this
// process runs in such a session is decided as in NetBird (util/common.go:
// HasGraphicalSession, OpenBrowser), except on Windows and macOS:
//
//   - Linux and the other Unix systems: NetBird's rule. One of DISPLAY,
//     WAYLAND_DISPLAY, BROWSER, DESKTOP_SESSION or XDG_CURRENT_DESKTOP is set,
//     or XDG_SESSION_TYPE is x11, wayland or mir. A service does not inherit
//     these variables, so it never opens a browser.
//   - Windows and macOS: NetBird answers yes for every process there, also in
//     a remote shell. Minion checks for an interactive desktop session of its
//     own: no SSH variable (SSH_CONNECTION, SSH_CLIENT, SSH_TTY), and on
//     Windows a session other than session 0, where the services run, with a
//     visible window station, which the shells of SSH and of PowerShell
//     remoting do not have; on macOS the launchd session Aqua (`launchctl
//     managername`; an SSH login is StandardIO, a daemon System).
//
// The program that opens the address is BROWSER when it is set (on Windows
// only the absolute path of an existing .exe file), as in NetBird, and otherwise xdg-open, open (macOS) or the URL
// handler of rundll32 (Windows). Only an absolute http or https address with a
// host name is opened, so nothing else reaches that program as an argument. The browser is started and not waited
// for; its output goes nowhere.

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"
)

// launchctlTimeout bounds the question to launchd on macOS.
const launchctlTimeout = 2 * time.Second

// browserOpener decides whether a browser can be opened and opens it. The
// platform and the probes are fields so that the tests run the rule of every
// platform.
type browserOpener struct {
	goos   string
	getenv func(string) string
	// desktop reports an interactive desktop session (Windows and macOS).
	desktop func() bool
	// start starts a program and does not wait for it.
	start func(name string, args ...string) error
	// isFile reports whether a path names an existing regular file.
	isFile func(string) bool
}

// newBrowserOpener returns the opener of this process.
func newBrowserOpener() browserOpener {
	return browserOpener{goos: runtime.GOOS, getenv: os.Getenv, desktop: interactiveDesktop, start: startBrowser, isFile: regularFile}
}

func regularFile(name string) bool {
	fi, err := os.Stat(name)
	return err == nil && fi.Mode().IsRegular()
}

// openBrowser opens address in the default browser when this process runs in
// a graphical session, and reports whether it started a browser. The caller
// prints the address in every case.
func openBrowser(address string) bool {
	return newBrowserOpener().open(address)
}

func (b browserOpener) open(address string) bool {
	if !webAddress(address) || !b.graphicalSession() {
		return false
	}
	name, args := b.command(address)
	return b.start(name, args...) == nil
}

// graphicalSession applies the rule of the platform (see the top of the file).
func (b browserOpener) graphicalSession() bool {
	switch b.goos {
	case "windows", "darwin":
		return !b.remoteShell() && b.desktop()
	}
	for _, env := range []string{"DISPLAY", "WAYLAND_DISPLAY", "BROWSER", "DESKTOP_SESSION", "XDG_CURRENT_DESKTOP"} {
		if b.getenv(env) != "" {
			return true
		}
	}
	return slices.Contains([]string{"x11", "wayland", "mir"}, b.getenv("XDG_SESSION_TYPE"))
}

// remoteShell reports an SSH login on Windows and macOS.
func (b browserOpener) remoteShell() bool {
	for _, env := range []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY"} {
		if b.getenv(env) != "" {
			return true
		}
	}
	return false
}

// command returns the program that opens address and its arguments. On
// Windows BROWSER is honoured only when it is the absolute path of an
// existing .exe file: a batch file, or a name that the program search could
// resolve to one (it tries "x.exe.bat" when "x.exe" is not there), would pass
// the address through the command interpreter, so the address goes to the
// URL handler of the system instead.
func (b browserOpener) command(address string) (string, []string) {
	if browser := b.getenv("BROWSER"); browser != "" && (b.goos != "windows" ||
		strings.EqualFold(windowsExt(browser), ".exe") && windowsAbs(browser) && b.isFile != nil && b.isFile(browser)) {
		return browser, []string{address}
	}
	switch b.goos {
	case "windows":
		rundll32 := "rundll32.exe"
		if root := b.getenv("SYSTEMROOT"); root != "" {
			rundll32 = root + `\System32\rundll32.exe`
		}
		return rundll32, []string{"url.dll,FileProtocolHandler", address}
	case "darwin":
		return "/usr/bin/open", []string{address}
	}
	return "xdg-open", []string{address}
}

// windowsAbs reports whether name is an absolute Windows path: a drive
// letter with a separator, or a UNC path.
func windowsAbs(name string) bool {
	sep := func(c byte) bool { return c == '\\' || c == '/' }
	if len(name) >= 3 && name[1] == ':' && sep(name[2]) &&
		(name[0] >= 'a' && name[0] <= 'z' || name[0] >= 'A' && name[0] <= 'Z') {
		return true
	}
	return len(name) >= 3 && sep(name[0]) && sep(name[1]) && !sep(name[2])
}

// windowsExt is the extension of a Windows path name, whatever the platform
// this runs on.
func windowsExt(name string) string {
	if i := strings.LastIndexAny(name, `.\/:`); i >= 0 && name[i] == '.' {
		return name[i:]
	}
	return ""
}

// webAddress reports whether address is an absolute http or https URL with a
// host name and without credentials.
func webAddress(address string) bool {
	u, err := url.Parse(address)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

// startBrowser starts the program with its standard streams on the null
// device and reaps it when it ends, without waiting for it.
func startBrowser(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// interactiveDesktop reports whether this process runs in an interactive
// desktop session of Windows or macOS. It is false on every other system.
func interactiveDesktop() bool {
	switch runtime.GOOS {
	case "windows":
		session, visible, err := windowsSession()
		return err == nil && windowsDesktop(session, visible)
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), launchctlTimeout)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/bin/launchctl", "managername").Output()
		return err == nil && aquaSession(string(out))
	}
	return false
}

// windowsDesktop is the Windows rule: session 0 holds the services and has no
// desktop, and a window station that is not visible has none either.
func windowsDesktop(session uint32, visibleStation bool) bool {
	return session != 0 && visibleStation
}

// aquaSession is the macOS rule: launchd names the session of a person logged
// in at the screen Aqua.
func aquaSession(managerName string) bool {
	return strings.TrimSpace(managerName) == "Aqua"
}
