//go:build !windows

package cli

import "errors"

// windowsSession has no meaning outside Windows (browser_open.go).
func windowsSession() (uint32, bool, error) {
	return 0, false, errors.ErrUnsupported
}
