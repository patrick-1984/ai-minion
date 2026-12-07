package agent

import (
	"context"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// syncBuf is a goroutine-safe console.
type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// startUnenrolledRuntime starts the core and connector modules and returns the
// console, the log and the runtime; managed switches the managed Android mode
// (and the local control socket) on.
func startUnenrolledRuntime(t *testing.T, env map[string]string, prepare func(string, *store.Store), managed bool) (*syncBuf, *logBuf, *Runtime) {
	t.Helper()
	dir := t.TempDir()
	if prepare != nil {
		st, err := store.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		prepare(dir, st)
		_ = st.Close()
	}
	host := newFakeHost()
	core := coreDeps{
		openStore:   func(ctx context.Context, d string) (*store.Store, error) { return store.OpenContext(ctx, d) },
		newHost:     func(string) (term.SessionHost, error) { return host, nil },
		managedHost: func(string, config.ManagedHost) (term.SessionHost, error) { return host, nil },
		classifier:  newFakeClassifier(),
	}
	r := NewRegistry()
	if err := r.Register(ModuleCore, OrderCore, core.start); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(ModuleConnector, OrderConnector, connectorDeps{dialer: &scriptDialer{}}.start); err != nil {
		t.Fatal(err)
	}
	if managed {
		deps := defaultLocalAPIDeps()
		deps.socketPath = func() (string, error) { return filepath.Join(dir, "local.sock"), nil }
		if err := r.Register(ModuleLocalAPI, OrderLocalAPI, deps.start); err != nil {
			t.Fatal(err)
		}
	}
	out := &syncBuf{}
	logs := &logBuf{}
	res := &config.Resolver{Role: config.ScopeWorker, LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}
	rt := NewRuntime(r, Options{})
	wc := config.WorkerCore{StateDir: dir, TmuxSocket: filepath.Join(dir, "tmux.sock"), Name: "w"}
	if managed {
		wc.Managed = config.ManagedHost{Android: true, TmuxBinary: "/data/app/lib/libtmux.so"}
	}
	if err := rt.Start(context.Background(), Settings{
		WorkerCore: wc,
		Resolver:   res,
		Out:        out,
		Logger:     slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Stop(context.Background()) })
	return out, logs, rt
}

// TestRetirementUnenrolledWorkerShowsNoPairingCode (epic E6, item A21): a
// Worker with a Hub address and no enrollment, in the plain and in the managed
// Android mode, shows no pairing code on its console, in its log or in its
// local status; it waits until it is enrolled with an invitation code or a
// registration.
func TestRetirementUnenrolledWorkerShowsNoPairingCode(t *testing.T) {
	code := regexp.MustCompile(`MN-[0-9A-Z]{4}-[0-9A-Z]{4}`)
	for _, managed := range []bool{false, true} {
		out, logs, rt := startUnenrolledRuntime(t, map[string]string{"MINION_SERVER": "https://hub.example"}, nil, managed)
		time.Sleep(300 * time.Millisecond)
		if code.MatchString(out.String()) || code.MatchString(logs.String()) || strings.Contains(strings.ToLower(out.String()), "pairing code") {
			t.Fatalf("managed %v: a pairing code was shown: console %q", managed, out.String())
		}
		if _, ok := lookupService[*RegistrationStatus](rt); !ok {
			t.Fatalf("managed %v: the connector did not start", managed)
		}
	}
}
