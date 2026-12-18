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
	"time"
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

// "Open in browser" of the Linux sign-in window hands the address to xdg-open
// as its only argument; anything but an http or https address with a host
// starts no program, and a missing xdg-open names its package.
func TestOpenAddressUsesXdgOpen(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("xdg-open is the opener of Linux")
	}
	dir := t.TempDir()
	rec := filepath.Join(dir, "args")
	mv, err := exec.LookPath("mv")
	if err != nil {
		t.Skip("needs mv")
	}
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done > " + rec + ".tmp && " + mv + " " + rec + ".tmp " + rec + "\n"
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for _, bad := range []string{"", "-x", "--help", "file:///etc/passwd", "javascript:alert(1)", "https://", "https://u:p@minion.example/",
		"https://minion.example/a b"} {
		if err := OpenAddress(bad); err == nil {
			t.Errorf("OpenAddress(%q) was accepted", bad)
		}
	}
	addr := "https://minion.example/register?code=ABCD-EFGH"
	if err := OpenAddress(addr); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var got []byte
	for {
		var err error
		if got, err = os.ReadFile(rec); err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if string(got) != addr+"\n" {
		t.Fatalf("xdg-open got %q, want only the address", got)
	}

	t.Setenv("PATH", t.TempDir())
	if err := OpenAddress(addr); err == nil || !strings.Contains(err.Error(), "xdg-utils") {
		t.Errorf("without xdg-open: %v, want the package named", err)
	}
}

// An xdg-open that exits with an error is reported with the address to open
// by hand (the sign-in window shows it on its first line).
func TestOpenAddressReportsOpenerFailure(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("xdg-open is the opener of Linux")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte("#!/bin/sh\nexit 3\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	addr := "https://minion.example/register"
	err := OpenAddress(addr)
	if err == nil || !strings.Contains(err.Error(), "exit status 3") || !strings.Contains(err.Error(), "open "+addr+" yourself") {
		t.Fatalf("OpenAddress with a failing xdg-open: %v", err)
	}
}
