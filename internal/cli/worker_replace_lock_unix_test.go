//go:build unix

package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/worker/agent"
)

// An enrollment that waits for the enrollment lock while a failed
// replacement rolls back commits only once the old profile is back, and in
// it: it never lands in the candidate directory that the rollback deletes.
func TestReplaceRollbackHoldsTheEnrollmentLockUntilTheCandidateIsGone(t *testing.T) {
	for _, name := range []string{"enrollment fails", "identity cannot be kept"} {
		t.Run(name, func(t *testing.T) {
			r := newReplaceRig(t)
			if name == "enrollment fails" {
				// The new Worker fails after the lock was handed to it.
				r.code.err = errors.New("the invitation was refused")
			} else {
				// The new profile cannot be prepared: the lock is still held.
				enrollAt(t, r.stateDir(), "")
			}
			stops := 0
			done := make(chan error, 1)
			stopOld := r.deps.replace.stopOld
			r.deps.replace.stopOld = func(ctx context.Context, out io.Writer) error {
				stops++
				if stops == 2 {
					// The rollback: an enrollment starts waiting now.
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
						defer cancel()
						l, err := agent.LockEnrollmentOf(ctx, r.stateDir())
						if err != nil {
							done <- err
							return
						}
						defer l.Release()
						done <- os.WriteFile(filepath.Join(r.stateDir(), "enrolled"), []byte("x"), 0o600)
					}()
					select {
					case err := <-done:
						done <- err
					case <-time.After(300 * time.Millisecond):
					}
				}
				return stopOld(ctx, out)
			}
			_, err := r.run(t, "--replace")
			if err == nil || !strings.Contains(err.Error(), "old Worker was kept") {
				t.Fatalf("err = %v", err)
			}
			if stops < 2 {
				t.Fatalf("the rollback did not stop the new Worker (stops = %d)", stops)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(r.stateDir() + replaceBackupSuffix); err == nil {
				t.Error("the backup copy was left behind")
			}
			if _, err := os.Stat(filepath.Join(r.stateDir(), "enrolled")); err != nil {
				t.Fatalf("the waiting enrollment was lost with the candidate: %v", err)
			}
		})
	}
}
