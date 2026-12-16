//go:build unix

package agent

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// tryEnrollLock reports whether the enrollment lock of dir is free now.
func tryEnrollLock(t *testing.T, dir string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	release, err := lockEnrollment(ctx, filepath.Join(dir, enrollLockName))
	if err != nil {
		return false
	}
	release()
	return true
}

// A1-19: `worker up --replace` holds the enrollment lock across the rename of
// the state directory. A process that waited for the lock before the rename,
// of this release or of an earlier one (a plain flock on the file it opened),
// gets it only once the new profile is ready, and then holds the lock of the
// new directory, so that no other enrollment runs there meanwhile.
func TestEnrollmentLockSurvivesTheReplaceRename(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	state := filepath.Join(parent, "state")
	moved := filepath.Join(parent, "state.replace-backup")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := LockEnrollmentOf(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	// An older process: opened the lock file and waits for its flock.
	older, err := os.OpenFile(filepath.Join(state, enrollLockName), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = older.Close() }()
	olderGot := make(chan struct{})
	go func() {
		if syscall.Flock(int(older.Fd()), syscall.LOCK_EX) == nil {
			close(olderGot)
		}
	}()

	lock.BeforeDirRename()
	if err := os.Rename(state, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := lock.Relocate(ctx, moved, state); err != nil {
		t.Fatal(err)
	}
	if tryEnrollLock(t, state) {
		t.Fatal("the new profile's lock was free while the replacement prepared it")
	}
	select {
	case <-olderGot:
		t.Fatal("the older process got the lock while the replacement held it")
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := os.Lstat(filepath.Join(moved, enrollLockName)); !os.IsNotExist(err) {
		t.Fatalf("the lock file stayed in the moved directory: %v", err)
	}

	lock.Release()
	select {
	case <-olderGot:
	case <-time.After(5 * time.Second):
		t.Fatal("the older process never got the lock")
	}
	// What the older process holds is the lock of the new profile.
	if !sameLockFile(older, filepath.Join(state, enrollLockName)) || tryEnrollLock(t, state) {
		t.Fatal("the older process holds a lock that does not guard the new profile")
	}
	_ = older.Close()
	if !tryEnrollLock(t, state) {
		t.Fatal("the lock stayed held after its last holder")
	}
}

// A lock on a lock file that was replaced while the process waited guards
// nothing: the process takes the lock of the file at the path instead.
func TestEnrollmentLockRetakesAReplacedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, enrollLockName)
	holder, err := LockEnrollmentOf(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan *enrollLockHandle, 1)
	go func() {
		h, err := takeEnrollLock(context.Background(), path)
		if err != nil {
			t.Error(err)
		}
		got <- h
	}()
	time.Sleep(100 * time.Millisecond) // the waiter has opened the file
	if err := os.Rename(path, filepath.Join(dir, "moved")); err != nil {
		t.Fatal(err)
	}
	other, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(other.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	holder.Release()
	select {
	case <-got:
		t.Fatal("the waiter took the lock of a file that is no longer at its path")
	case <-time.After(200 * time.Millisecond):
	}
	_ = other.Close()
	select {
	case h := <-got:
		if h == nil || !sameLockFile(h.f, path) {
			t.Fatal("the waiter does not hold the file at the path")
		}
		h.release()
	case <-time.After(5 * time.Second):
		t.Fatal("the waiter never got the lock")
	}
}

// Relocate never replaces a lock file that another process created in the
// new directory meanwhile.
func TestEnrollmentLockRelocateKeepsAnotherLock(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	from, to := filepath.Join(parent, "a"), filepath.Join(parent, "b")
	for _, d := range []string{from, to} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	lock, err := LockEnrollmentOf(ctx, from)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	theirs, err := LockEnrollmentOf(ctx, to)
	if err != nil {
		t.Fatal(err)
	}
	defer theirs.Release()
	if err := lock.Relocate(ctx, from, to); err == nil {
		t.Fatal("relocated over a held lock")
	}
}
