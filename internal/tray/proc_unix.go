//go:build unix

package tray

import (
	"errors"
	"os/exec"
	"syscall"
)

// hideWindow starts the command in a session of its own, without the
// controlling terminal of a tray that was started from a terminal: minion
// then runs as for a tray started from the desktop (no prompt, no wait for a
// sign-in on a terminal nobody looks at).
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// openAddress is used by the sign-in message box of Windows only.
func openAddress(string) error { return errors.ErrUnsupported }
