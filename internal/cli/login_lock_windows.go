//go:build windows

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// lockFileWait takes an exclusive LockFileEx lock on the first byte of f,
// waiting for it. The lock belongs to the handle, so two opens conflict even
// inside one process.
func lockFileWait(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, new(windows.Overlapped))
}

func unlockLoginLock(f *os.File) error {
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, new(windows.Overlapped))
}
