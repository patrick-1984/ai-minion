//go:build !windows && !unix

package tray

import (
	"errors"
	"os/exec"
)

func hideWindow(*exec.Cmd, bool) {}

func openAddress(string) error { return errors.ErrUnsupported }
