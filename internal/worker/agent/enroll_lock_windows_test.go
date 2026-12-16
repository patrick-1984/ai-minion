//go:build windows

package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A1-23: a killed holder leaves the lock file of this release behind; the
// next holder takes over at once, because the LockFileEx lock that guarded it
// went with the process.
func TestEnrollmentLockTakesOverAKilledHoldersFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), enrollLockName)
	if err := os.WriteFile(path, enrollLockMarker, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	release, err := lockEnrollment(ctx, path)
	if err != nil {
		t.Fatalf("a left lock file blocked the lock: %v", err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != string(enrollLockMarker) {
		t.Fatalf("the holder keeps no lock file for older releases: %q %v", raw, err)
	}
	release()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the lock file stayed after the release: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), enrollOSLockName)); err != nil {
		t.Fatalf("the LockFileEx file is gone: %v", err)
	}
}

// The lock file of a release up to 0.35 (empty, removed by its holder) is
// waited for while it is fresh, and taken over once it is older than such a
// holder can be.
func TestEnrollmentLockWaitsForAnOlderReleasesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), enrollLockName)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	if _, err := lockEnrollment(ctx, path); err == nil {
		t.Fatal("took the lock while an older release held it")
	}
	cancel()
	old := time.Now().Add(-enrollLockStaleAfter - time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	release, err := lockEnrollment(context.Background(), path)
	if err != nil {
		t.Fatalf("an old file of an older release blocked the lock: %v", err)
	}
	release()
}

// Two holders of this release exclude each other through LockFileEx.
func TestEnrollmentLockExcludesAndReleases(t *testing.T) {
	path := filepath.Join(t.TempDir(), enrollLockName)
	release, err := lockEnrollment(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, err := lockEnrollment(ctx, path); err == nil {
		t.Fatal("the second lock succeeded while the first was held")
	}
	release()
	again, err := lockEnrollment(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	again()
}
