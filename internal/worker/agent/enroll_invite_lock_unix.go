//go:build unix

package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// lockConfig takes the exclusive advisory lock on the config lock file at path,
// the same lock `minion worker config` takes (flock), and returns the function
// that releases it. The kernel drops it when the process dies.
func lockConfig(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the config lock %s: %w", path, err)
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return func() { _ = f.Close() }, nil
}

// enrollLockHandle is the held flock of the enrollment lock file.
type enrollLockHandle struct {
	f *os.File
}

// takeEnrollLock takes the exclusive advisory lock of the enrollment on the
// file at path. It waits until the lock is free or ctx ends, so that SIGINT or
// SIGTERM interrupts a start that waits for another process's enrollment. The
// kernel drops the lock when the process dies; the file is never removed.
//
// A lock counts only while its file is still the one at path: `worker up
// --replace` renames the state directory and moves the held lock file into
// the new one ([EnrollmentLock.Relocate]), so a lock taken on a file that was
// moved away or replaced meanwhile is let go and taken again (A1-19).
func takeEnrollLock(ctx context.Context, path string) (*enrollLockHandle, error) {
	for {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			return nil, fmt.Errorf("open the enrollment lock %s: %w", path, err)
		}
		if err := flockWait(ctx, f, path); err != nil {
			_ = f.Close()
			return nil, err
		}
		if sameLockFile(f, path) {
			return &enrollLockHandle{f: f}, nil
		}
		_ = f.Close()
	}
}

func flockWait(ctx context.Context, f *os.File, path string) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return fmt.Errorf("lock %s: %w", path, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(enrollLockPoll):
		}
	}
}

// sameLockFile reports whether the open file f is the file at path.
func sameLockFile(f *os.File, path string) bool {
	held, err := f.Stat()
	if err != nil {
		return false
	}
	now, err := os.Lstat(path)
	return err == nil && os.SameFile(held, now)
}

func (h *enrollLockHandle) release() { _ = h.f.Close() }

func (h *enrollLockHandle) beforeDirRename() {}

// relocate moves the held lock file from movedDir into newDir, which must not
// have one yet: it is linked there first, so that a lock file another
// process created in newDir meanwhile is never replaced.
func (h *enrollLockHandle) relocate(_ context.Context, movedDir, newDir string) error {
	from, to := filepath.Join(movedDir, enrollLockName), filepath.Join(newDir, enrollLockName)
	if !sameLockFile(h.f, from) {
		return fmt.Errorf("the enrollment lock is no longer at %s", from)
	}
	switch err := os.Link(from, to); {
	case err == nil:
		return os.Remove(from)
	case errors.Is(err, fs.ErrExist):
		return errLockElsewhere(newDir)
	}
	// A file system without hard links: newDir is new and private, so the
	// rename finds nothing to replace unless another process raced for it,
	// which its own check of the file then notices.
	if _, err := os.Lstat(to); err == nil {
		return errLockElsewhere(newDir)
	}
	return os.Rename(from, to)
}

// errLockElsewhere is returned by a relocation when newDir already has a
// lock file.
func errLockElsewhere(dir string) error {
	return fmt.Errorf("another process took the enrollment lock of %s meanwhile", dir)
}
