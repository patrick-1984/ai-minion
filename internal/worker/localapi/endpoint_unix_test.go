//go:build unix

package localapi

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The installation socket is served and checked like the per-user one: its
// directory is created private, and a second listener is refused.
func TestEndpointSocketListensWithTheSameChecks(t *testing.T) {
	skipOnWindows(t)
	rt, err := os.MkdirTemp("", "ep")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rt) })
	env := unixEnv(runtime.GOOS, rt)
	env.TempDir = func() string { return rt }
	path, err := EndpointSocketPath(env, filepath.Join(rt, "state"))
	if err != nil {
		t.Fatal(err)
	}
	l, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	if err := VerifySocket(path); err != nil {
		t.Fatalf("VerifySocket: %v", err)
	}
	fi, err := os.Stat(filepath.Dir(path))
	if err != nil || fi.Mode().Perm() != DirMode || !strings.HasPrefix(filepath.Base(filepath.Dir(path)), endpointPrefix) {
		t.Fatalf("socket directory %s: %v %v", filepath.Dir(path), fi, err)
	}
	if _, err := Listen(path); err == nil {
		t.Fatal("a second listener on the installation socket was accepted")
	}
}

// The runtime directory above the installation's ep-<tag> folder is checked
// like the folder of the per-user socket: a listener tightens its own one,
// and a client refuses a socket below one that other users can change (gate
// v3 finding 10).
func TestEndpointSocketChecksTheRuntimeDirectory(t *testing.T) {
	skipOnWindows(t)
	rt, err := os.MkdirTemp("", "er")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rt) })
	env := unixEnv(runtime.GOOS, rt)
	env.TempDir = func() string { return rt }
	path, err := EndpointSocketPath(env, filepath.Join(rt, "state"))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(filepath.Dir(path))
	if err := os.MkdirAll(root, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o777); err != nil {
		t.Fatal(err)
	}
	l, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if fi, err := os.Stat(root); err != nil || fi.Mode().Perm() != DirMode {
		t.Fatalf("runtime directory %s after Listen: %v %v", root, fi, err)
	}
	if err := VerifySocket(path); err != nil {
		t.Fatalf("VerifySocket: %v", err)
	}
	if err := os.Chmod(root, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := VerifySocket(path); !errors.Is(err, ErrUntrusted) || !strings.Contains(err.Error(), root) {
		t.Fatalf("VerifySocket below an open runtime directory: %v", err)
	}
}

// On macOS every process of an installation meets at the same socket whatever
// its TMPDIR (the Claude app may give a long one, a terminal a short one), and
// the path stays short enough for a unix socket.
func TestEndpointSocketPathOnMacOSIgnoresTMPDIR(t *testing.T) {
	const state = "/Users/u/.minion-claude-app"
	tag, _ := EndpointTag(state)
	want := state + "/" + tag + "/worker.sock"
	for _, tmp := range []string{"/tmp", "/var/folders/zz/zyxvpxvq6csfxvn_n0000000000000/T/" + strings.Repeat("x", 60)} {
		env := unixEnv("darwin", "")
		env.TempDir = func() string { return tmp }
		got, err := EndpointSocketPath(env, state+"/")
		if err != nil || got != want {
			t.Errorf("TMPDIR %s: EndpointSocketPath = %q, %v; want %q", tmp, got, err, want)
		}
		if len(got) > maxSocketPath {
			t.Errorf("the socket path %q is too long for a unix socket", got)
		}
	}
}

// The macOS socket of an installation listens inside its state folder, which
// gets the checks of a socket folder (private to its owner).
func TestEndpointSocketInTheStateFolderListens(t *testing.T) {
	state, err := os.MkdirTemp("", "st")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(state) })
	if err := os.Chmod(state, 0o755); err != nil {
		t.Fatal(err)
	}
	path, err := EndpointSocketPath(unixEnv("darwin", ""), state)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	for _, d := range []string{state, filepath.Dir(path)} {
		if fi, err := os.Stat(d); err != nil || fi.Mode().Perm() != DirMode {
			t.Errorf("%s: %v %v, want mode %v", d, fi.Mode(), err, DirMode)
		}
	}
}
