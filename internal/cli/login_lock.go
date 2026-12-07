package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// lockLoginFile takes the lock of the login file path, waiting while another
// minion login or logout holds it, and returns its release. Login and logout
// hold it from reading the file to writing or removing it, with the
// revocation at the Hub in between: two commands that overlap cannot both
// sign out the same earlier key and leave the key of one of them behind.
// The lock is a file next to the login file (path + ".lock"), locked with
// flock(2) or LockFileEx; the system drops it when the process ends. With
// create, the folder of the login file is made for this user alone when it
// does not exist (as WriteLogin makes it); without, a missing folder holds
// no sign-in, and there is nothing to lock.
func lockLoginFile(path string, create bool) (func(), error) {
	if create {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("lock the sign-in file %s: %w", path, err)
		}
	}
	f, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if !create && errors.Is(err, fs.ErrNotExist) {
		return func() {}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lock the sign-in file %s: %w", path, err)
	}
	if err := lockFileWait(f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock the sign-in file %s: %w", path, err)
	}
	return func() { _ = unlockLoginLock(f); _ = f.Close() }, nil
}
