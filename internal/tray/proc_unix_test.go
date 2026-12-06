//go:build unix

package tray

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The tray's worker up runs in a session of its own, without the controlling
// terminal of a tray started from a terminal (follow-up C17): the program it
// starts is the leader of its session. Its other commands are started as
// before.
func TestRunnerDetachesWorkerUpFromTheTerminal(t *testing.T) {
	if _, err := exec.LookPath("ps"); err != nil || runtime.GOOS != "linux" {
		t.Skip("needs the ps of Linux (the sid keyword)")
	}
	script := filepath.Join(t.TempDir(), "minion")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$$ $(ps -o sid= -p $$)\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args   []string
		leader bool
	}{
		{[]string{"worker", "up", "--register"}, true},
		{[]string{"worker", "status", "--json"}, false},
	} {
		out, err := ExecRunner{Path: script}.Run(context.Background(), "", tc.args...)
		if err != nil {
			t.Fatal(err)
		}
		f := strings.Fields(out)
		if len(f) != 2 || (f[0] == f[1]) != tc.leader {
			t.Errorf("%v: pid and session %q, want a session of its own: %v", tc.args, out, tc.leader)
		}
	}
}
