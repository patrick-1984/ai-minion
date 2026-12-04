//go:build !windows

package cli

import (
	"os/exec"
	"syscall"
)

// startDetached starts the command of newCmd in a session of its own, so that
// the app ending the process group of its server does not end the Worker.
func startDetached(newCmd func() *exec.Cmd) (*exec.Cmd, error) {
	cmd := newCmd()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}
