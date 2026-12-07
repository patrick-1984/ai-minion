//go:build !windows

package agent

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/worker/presence"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// The Hub address recovered for a join token container of an earlier release
// is the hub_origin of the written presence record (worker discover), with no
// server in the settings.
func TestPresenceRecordPublishesTheRecoveredHubAddress(t *testing.T) {
	injectPresence(t, false)
	hub, _ := identity.GenerateKey()
	url := "https://hub.example:8443"
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	joinCommittedState(t, hub, url)(dir, st)
	_ = st.Close()
	dialer := &scriptDialer{}
	dialer.script(func(ConnectParams) (*Attempt, error) { return nil, errors.New("scripted: unreachable") })
	host := newFakeHost()
	core := coreDeps{
		openStore:  func(ctx context.Context, d string) (*store.Store, error) { return store.OpenContext(ctx, d) },
		newHost:    func(string) (term.SessionHost, error) { return host, nil },
		classifier: newFakeClassifier(),
	}
	r := NewRegistry()
	for _, m := range []struct {
		name  string
		order int
		start StartFunc
	}{{ModuleCore, OrderCore, core.start}, {ModuleConnector, OrderConnector, connectorDeps{dialer: dialer}.start},
		{ModulePresence, OrderPresence, startPresence}} {
		if err := r.Register(m.name, m.order, m.start); err != nil {
			t.Fatal(err)
		}
	}
	file, err := config.LoadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"MINION_JOIN_FILE": "/run/secrets/minion_join"}
	res := &config.Resolver{Role: config.ScopeWorker, File: file, LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}
	rt := NewRuntime(r, Options{})
	if err := rt.Start(context.Background(), Settings{
		WorkerCore: config.WorkerCore{StateDir: dir, TmuxSocket: filepath.Join(dir, "tmux.sock"), Name: "w"},
		Resolver:   res, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Stop(context.Background()) })
	l, _ := presenceLayout(dir)
	got := scanOne(t, l)
	if got.Status != presence.StatusRunning || got.Record.HubOrigin != presence.SanitizeHubOrigin(url) || got.Record.HubOrigin == "" {
		t.Fatalf("presence record: %+v %v", got.Record, got.Err)
	}
}
