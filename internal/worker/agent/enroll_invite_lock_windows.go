//go:build windows

package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// lockConfig takes the config lock by creating path exclusively, like
// `minion worker config` does without advisory locks, and returns the function
// that removes it.
func lockConfig(path string) (func(), error) {
	deadline := time.Now().Add(15 * time.Second)
	for {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			_ = f.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("open the config lock %s: %w", path, err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("another config command holds %s; if none runs, remove that file", path)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// enrollLockStaleAfter is how long the lock file of a release before 0.36
// (which only creates the file and removes it when done) can be held: longer
// than an enrollment run with the default retries. Such a file that is older
// was left by a process that ended without removing it.
const enrollLockStaleAfter = 5 * time.Minute

// enrollLockMarker is the content of a lock file that this release created.
// Only the holder of the LockFileEx lock creates one, so one found by the
// next holder was left by a process that ended (A1-23).
var enrollLockMarker = []byte("minion enrollment lock\n")

// enrollLockHandle is the held Windows enrollment lock: the LockFileEx lock
// on enrollOSLockName, which Windows releases when the process ends, and the
// lock file enrollLockName that releases up to 0.35 wait for while it exists.
type enrollLockHandle struct {
	osRelease func()
	presence  string
}

// takeEnrollLock takes the enrollment lock of the state directory of path
// (A1-23). The LockFileEx lock of the never-removed file enrollOSLockName
// serializes this release's processes, and a killed process leaves nothing
// that blocks the next one. The holder also keeps the file path present,
// which is the whole lock of a release up to 0.35, so such a process waits
// while this one works. A file at path that this release created is stale
// once the LockFileEx lock is held; one of an earlier release is waited for
// until it is gone or older than enrollLockStaleAfter.
func takeEnrollLock(ctx context.Context, path string) (*enrollLockHandle, error) {
	osRelease, err := lockFile(ctx, filepath.Join(filepath.Dir(path), enrollOSLockName))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("lock %s: %w", filepath.Join(filepath.Dir(path), enrollOSLockName), err)
	}
	for {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			_, werr := f.Write(enrollLockMarker)
			cerr := f.Close()
			if err := errors.Join(werr, cerr); err != nil {
				_ = os.Remove(path)
				osRelease()
				return nil, fmt.Errorf("write the enrollment lock %s: %w", path, err)
			}
			return &enrollLockHandle{osRelease: osRelease, presence: path}, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			osRelease()
			return nil, fmt.Errorf("open the enrollment lock %s: %w", path, err)
		}
		if staleEnrollLock(path) {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				osRelease()
				return nil, fmt.Errorf("remove the enrollment lock %s that an ended process left: %w", path, err)
			}
			continue
		}
		select {
		case <-ctx.Done():
			osRelease()
			return nil, ctx.Err()
		case <-time.After(enrollLockPoll):
		}
	}
}

// staleEnrollLock reports whether the lock file at path was left by a process
// that ended. The caller holds the LockFileEx lock.
func staleEnrollLock(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false // gone meanwhile, or unreadable: try again
	}
	if bytes.Equal(raw, enrollLockMarker) {
		return true
	}
	info, err := os.Stat(path)
	return err == nil && time.Since(info.ModTime()) > enrollLockStaleAfter
}

func (h *enrollLockHandle) release() {
	if h.presence != "" {
		_ = os.Remove(h.presence)
		h.presence = ""
	}
	h.beforeDirRename()
}

// beforeDirRename lets the LockFileEx lock go (its open file would keep the
// directory from being renamed) and keeps the lock file, which moves with
// the directory.
func (h *enrollLockHandle) beforeDirRename() {
	if h.osRelease != nil {
		h.osRelease()
		h.osRelease = nil
	}
}

// relocate removes the lock file that moved with the state directory to
// movedDir and takes the lock of newDir.
func (h *enrollLockHandle) relocate(ctx context.Context, movedDir, newDir string) error {
	h.beforeDirRename()
	// The lock file moved with the directory; the path it had now names
	// newDir's, which is not this process's.
	h.presence = ""
	_ = os.Remove(filepath.Join(movedDir, enrollLockName))
	n, err := takeEnrollLock(ctx, filepath.Join(newDir, enrollLockName))
	if err != nil {
		return err
	}
	*h = *n
	return nil
}
