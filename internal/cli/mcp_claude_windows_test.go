//go:build windows

package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
)

// The folder of the Worker program copies is private before a copy is
// staged or reused there, even when it was open to everyone, and the copy is
// private (gate v3 finding 9).
func TestClaudeWorkerProgramFolderIsPrivateBeforeTheCopy(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "minion.exe")
	if err := os.WriteFile(exe, []byte("build one"), 0o700); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "state")
	bin := filepath.Join(state, claudeBinDir)
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	makePermissive(t, bin)
	got, err := claudeWorkerExecutable("windows", state, exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.CheckPrivate(got); err != nil {
		t.Fatalf("the copy is not private: %v", err)
	}
	// What is created in the folder from now on inherits its private DACL.
	probe := filepath.Join(bin, "probe")
	if err := os.WriteFile(probe, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := identity.CheckPrivate(probe); err != nil {
		t.Fatalf("the folder is not private: %v", err)
	}
}
