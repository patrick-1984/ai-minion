//go:build !windows && !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package cli

import "os"

// lockFileWait is a no-op on systems that Minion does not ship for.
func lockFileWait(*os.File) error { return nil }

func unlockLoginLock(*os.File) error { return nil }
