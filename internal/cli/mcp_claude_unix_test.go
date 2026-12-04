//go:build unix

package cli

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/version"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/localapi"
	"github.com/patrick-1984/ai-minion/internal/worker/term/claude"
)

// A process of the extension finds no Worker, starts one (here in this
// process), attaches to it and reports its session; the session ends when
// the process ends.
func TestClaudeEndpointStartsAndAttachesToTheWorkerOfItsInstallation(t *testing.T) {
	rt, err := os.MkdirTemp("", "ce")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rt) })
	t.Setenv("XDG_RUNTIME_DIR", rt)
	t.Setenv("TMPDIR", rt)
	state := filepath.Join(rt, "state")
	sock, err := localapi.EndpointSocketPath(config.SystemPathEnv(), state)
	if err != nil {
		t.Fatal(err)
	}
	const hub = "https://127.0.0.1:9"

	var (
		mu      sync.Mutex
		worker  *agent.Runtime
		started int
	)
	start := func() error {
		mu.Lock()
		defer mu.Unlock()
		started++
		w := agent.NewRuntime(agent.NewClaudeRegistry(), agent.Options{})
		env := map[string]string{"MINION_SERVER": hub}
		err := w.Start(context.Background(), agent.Settings{
			WorkerCore: config.WorkerCore{StateDir: state, Name: "pc-claude", Managed: config.ManagedHost{Claude: true}},
			Resolver:   &config.Resolver{Role: config.ScopeWorker, LookupEnv: envFrom(env)},
			Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
		if err == nil {
			worker = w
		}
		return err
	}
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		if worker != nil {
			_ = worker.Stop(context.Background())
		}
	})
	token, err := newAttachToken()
	if err != nil {
		t.Fatal(err)
	}
	ep := &claudeEndpoint{stateDir: state, socket: sock, token: token, hub: hub, name: "pc-claude", ver: version.Version,
		local: client.Local(client.WithSocketPath(sock), client.WithSourcePane(token)), log: slog.New(slog.NewTextHandler(io.Discard, nil)), start: start}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); ep.run(ctx) }()

	deadline := time.Now().Add(10 * time.Second)
	for {
		if s, _ := ep.current(); s != "" {
			break
		}
		if time.Now().After(deadline) {
			_, last := ep.current()
			t.Fatalf("not attached: %s", last)
		}
		time.Sleep(20 * time.Millisecond)
	}
	session, _ := ep.current()
	if !strings.HasPrefix(session, claude.SessionPrefix) {
		t.Fatalf("session %q", session)
	}
	st := ep.status(ctx, "claude-ai 0.1.0")
	if st.Session != session || st.State == claudeStarting || st.State == claudeConnected || st.Worker != "pc-claude" {
		t.Fatalf("status %+v", st)
	}
	mu.Lock()
	n, w := started, worker
	mu.Unlock()
	if n != 1 || w == nil {
		t.Fatalf("started %d Workers", n)
	}
	app, _ := agent.Lookup[*claude.Host](w)
	if app.SessionOf(token) != session {
		t.Fatal("the Worker does not know the session of this process")
	}
	cancel()
	<-done
	deadline = time.Now().Add(5 * time.Second)
	for app.Attached() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the session outlived its process")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
