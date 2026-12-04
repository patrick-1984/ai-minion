//go:build unix

package localapi

import (
	"net"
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
	var _ net.Listener = l
}
