package agent

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// EnrollmentLock is the held enrollment lock (lock 1 of the hierarchy in
// enrollment_epoch.go) of a state directory, for a caller in another package
// that must hold it across several steps, such as `worker up --replace`,
// which renames the state directory and prepares a new one in its place.
type EnrollmentLock struct {
	h *enrollLockHandle
}

// LockEnrollmentOf takes the enrollment lock of stateDir and waits until it is
// free or ctx ends.
func LockEnrollmentOf(ctx context.Context, stateDir string) (*EnrollmentLock, error) {
	h, err := takeEnrollLock(ctx, filepath.Join(stateDir, enrollLockName))
	if err != nil {
		return nil, err
	}
	return &EnrollmentLock{h: h}, nil
}

// Release releases the lock. It can be called more than once.
func (l *EnrollmentLock) Release() {
	if l != nil && l.h != nil {
		l.h.release()
		l.h = nil
	}
}

// BeforeDirRename prepares the lock for a rename of its state directory. On
// Windows an open file keeps its directory from being renamed, so the lock
// is let go there; a process that holds the lock or waits for it then keeps
// the rename from happening. Elsewhere the lock stays held through the
// rename.
func (l *EnrollmentLock) BeforeDirRename() {
	if l != nil && l.h != nil {
		l.h.beforeDirRename()
	}
}

// Relocate makes the lock the lock of the state directory newDir after its
// state directory was renamed to movedDir (A1-19): outside Windows the held
// lock file itself moves into newDir, so a process that waited for the old
// directory's lock waits for newDir's and finds the prepared directory once
// it gets it; on Windows the lock of newDir is taken. It fails when another
// process already holds a lock in newDir.
func (l *EnrollmentLock) Relocate(ctx context.Context, movedDir, newDir string) error {
	if l == nil || l.h == nil {
		return errors.New("agent: the enrollment lock is not held")
	}
	return l.h.relocate(ctx, movedDir, newDir)
}

// IsEnrollmentLockFile reports whether name (a file name in a state
// directory) belongs to the enrollment lock; a copy of a state directory
// leaves such files out.
func IsEnrollmentLockFile(name string) bool {
	return name == enrollLockName || name == enrollOSLockName
}

// ReconcileStagedRevocationsLocked is [ReconcileStagedRevocations] for a
// caller that holds the enrollment lock of the state directory stateDir.
func ReconcileStagedRevocationsLocked(ctx context.Context, repo interface {
	LoadEnrollment(ctx context.Context) (store.Enrollment, error)
}, stateDir string, _ *EnrollmentLock) error {
	_, err := settleStaged(ctx, repo, stateDir)
	return err
}

// enrollOSLockName is the file of the Windows enrollment lock: it is locked
// with LockFileEx, which Windows releases when the process ends, and never
// removed. Elsewhere the lock is the flock of enrollLockName itself.
const enrollOSLockName = ".enroll.flock"

// lockEnrollment takes the lock of the enrollment on the lock file at path and
// returns the function that releases it. It waits until the lock is free or
// ctx ends.
func lockEnrollment(ctx context.Context, path string) (func(), error) {
	h, err := takeEnrollLock(ctx, path)
	if err != nil {
		return nil, err
	}
	return h.release, nil
}
