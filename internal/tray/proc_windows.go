//go:build windows

package tray

import (
	"os"
	"os/exec"
	"syscall"
)

// createNoWindow is CREATE_NO_WINDOW: the tray is a GUI program and minion.exe
// a console program, so without it every poll would flash a console window.
const createNoWindow = 0x08000000

func hideWindow(cmd *exec.Cmd, _ bool) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// openAddress hands the address to the URL handler of Windows.
func openAddress(address string) error {
	exe := "rundll32.exe"
	if root := os.Getenv("SYSTEMROOT"); root != "" {
		exe = root + `\System32\rundll32.exe`
	}
	cmd := exec.Command(exe, "url.dll,FileProtocolHandler", address)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
