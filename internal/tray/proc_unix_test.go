//go:build unix

package tray

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

// A command of the tray runs in a session of its own, without the
// controlling terminal of a tray started from a terminal (follow-up C17):
// the shell it starts is its session's leader.
func TestRunnerDetachesFromTheTerminal(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	if _, err := exec.LookPath("ps"); err != nil {
		t.Skip("no ps")
	}
	out, err := ExecRunner{Path: sh}.Run(context.Background(), "", "-c", `echo "$$ $(ps -o sid= -p $$)"`)
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(out)
	if len(f) != 2 || f[0] != f[1] {
		t.Errorf("pid and session id %q: not a session of its own", out)
	}
}
