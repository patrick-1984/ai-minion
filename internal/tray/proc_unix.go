//go:build unix

package tray

import (
	"fmt"
	"os/exec"
	"runtime"
	"syscall"
	"time"
)

// hideWindow starts `worker up` (detach) in a session of its own, without the
// controlling terminal of a tray that was started from a terminal: it then
// runs as for a tray started from the desktop (no prompt, no wait for a
// sign-in on a terminal nobody looks at).
func hideWindow(cmd *exec.Cmd, detach bool) {
	if detach {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	}
}

// openAddress hands the address to the browser opener of the desktop:
// xdg-open on Linux and the other Unix desktops, open on macOS. The caller
// ([OpenAddress]) has checked that it is an http or https address, so the
// argument never starts with a dash. A program that fails within
// [openerWait] is reported with the address to open by hand; one that still
// runs then (a browser started in its place) is not waited for.
func openAddress(address string) error {
	name, hint := "xdg-open", " (install the xdg-utils package)"
	if runtime.GOOS == "darwin" {
		name, hint = "/usr/bin/open", ""
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return fmt.Errorf("cannot open the browser: %s was not found%s; open %s yourself", name, hint, address)
	}
	cmd := exec.Command(path, address)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s did not start (%v); open %s yourself", name, err, address)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		if err != nil {
			return fmt.Errorf("%s failed (%v); open %s yourself", name, err, address)
		}
	case <-time.After(openerWait):
	}
	return nil
}

// openerWait is how long openAddress waits for the exit status of the opener.
const openerWait = 3 * time.Second
