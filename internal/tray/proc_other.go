//go:build !windows && !unix

package tray

import (
	"errors"
	"os/exec"
)

func hideWindow(*exec.Cmd) {}

func openAddress(string) error { return errors.ErrUnsupported }
