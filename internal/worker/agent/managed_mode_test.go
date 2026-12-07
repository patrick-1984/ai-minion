package agent

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// The Android managed mode keeps the tmux wire kind, reports the sessions as
// hidden with the fixed Android reason, and never leaks the socket path into
// the hello.
func TestManagedAndroidSessionHostIsHiddenTmux(t *testing.T) {
	skipWindows(t)
	s := Settings{WorkerCore: config.WorkerCore{TmuxSocket: "/data/user/0/app/no_backup/run/tmux.sock",
		Managed: config.ManagedHost{Android: true, TmuxBinary: "/data/app/lib/libtmux.so"}}}
	spec, info, err := sessionHostSpec(s)
	if err != nil {
		t.Fatal(err)
	}
	if spec != s.TmuxSocket || info.Kind != transport.SessionHostTmux || !info.Hidden || info.Code != transport.HostReasonAndroidManaged {
		t.Fatalf("spec %q info %+v", spec, info)
	}
	var f transport.WorkerFacts
	info.applyTo(&f)
	if !f.SessionsHidden || f.SessionHost != "tmux" || f.SessionHostReason == "" || strings.Contains(f.SessionHostReason, "/data") {
		t.Errorf("facts = %+v", f)
	}
	if !strings.Contains(info.localReason(), "/data/user/0") {
		t.Errorf("local reason %q lacks the socket", info.localReason())
	}
}

func TestManagedUpdateBlock(t *testing.T) {
	if got := ManagedUpdateBlock(config.ManagedHost{}); got != "" {
		t.Errorf("ordinary host blocked: %q", got)
	}
	if got := ManagedUpdateBlock(config.ManagedHost{TmuxBinary: "/x/tmux"}); got != "" {
		t.Errorf("a tmux binary alone blocked the update: %q", got)
	}
	if got := ManagedUpdateBlock(config.ManagedHost{Android: true}); !strings.Contains(got, "APK") {
		t.Errorf("android block = %q", got)
	}
}

// The core module builds the tmux host through the managed factory, with the
// spec, whenever a binary or the Android mode is set; the plain factory
// otherwise.
func TestCoreUsesTheManagedHostFactory(t *testing.T) {
	skipWindows(t)
	for name, tc := range map[string]struct {
		m       config.ManagedHost
		managed bool
	}{
		"ordinary":    {config.ManagedHost{}, false},
		"binary only": {config.ManagedHost{TmuxBinary: "/opt/tmux"}, true},
		"android":     {config.ManagedHost{Android: true, TmuxBinary: "/data/app/lib/libtmux.so"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			var plain, managed int
			var got config.ManagedHost
			host := newFakeHost()
			d := coreDeps{
				openStore:   func(ctx context.Context, dir string) (*store.Store, error) { return store.OpenContext(ctx, dir) },
				newHost:     func(string) (term.SessionHost, error) { plain++; return host, nil },
				managedHost: func(_ string, m config.ManagedHost) (term.SessionHost, error) { managed++; got = m; return host, nil },
				hostSpec:    sessionHostSpec,
				classifier:  newFakeClassifier(),
			}
			r := NewRegistry()
			if err := r.Register(ModuleCore, OrderCore, d.start); err != nil {
				t.Fatal(err)
			}
			rt := NewRuntime(r, Options{})
			dir := t.TempDir()
			if err := rt.Start(context.Background(), Settings{WorkerCore: config.WorkerCore{
				StateDir: dir, TmuxSocket: filepath.Join(dir, "tmux.sock"), Name: "w", Managed: tc.m}}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = rt.Stop(context.Background()) })
			if tc.managed && (managed != 1 || plain != 0 || got != tc.m) {
				t.Errorf("managed=%d plain=%d spec=%+v", managed, plain, got)
			}
			if !tc.managed && (managed != 0 || plain != 1) {
				t.Errorf("managed=%d plain=%d", managed, plain)
			}
			info, _ := lookupService[*SessionHostInfo](rt)
			if tc.m.Android && (info == nil || !info.Hidden || info.Code != transport.HostReasonAndroidManaged) {
				t.Errorf("info = %+v", info)
			}
		})
	}
}

// The managed Android host is for Unix systems; Windows hosts its sessions
// with psmux or ConPTY.
func skipWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the managed Android host is not available on Windows")
	}
}

// A create on a managed host that is down is a plain failure, not a cached
// unknown: the same request works after the supervisor restarted the server.
func TestSessionCreateOnADownManagedHostIsNotCachedUnknown(t *testing.T) {
	e := newEnv(t)
	e.host.createErr = fmt.Errorf("tmux: the managed server is not running: %w", term.ErrHostDown)
	args := ops.SessionCreateArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}}
	if _, err := e.ex.Execute(context.Background(), Request{Op: ops.OpSessionCreate, Args: mustJSON(t, args)}); err == nil {
		t.Fatal("a create on a down host succeeded")
	}
	e.host.createErr = nil
	res := e.mustWrite(ops.OpSessionCreate, args)
	if res.Outcome == ops.OutcomeUnknown {
		t.Fatalf("the failure was cached as unknown: %+v", res)
	}
}
