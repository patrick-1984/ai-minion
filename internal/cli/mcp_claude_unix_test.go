//go:build unix

package cli

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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
		if s, _, _ := ep.current(); s != "" {
			break
		}
		if time.Now().After(deadline) {
			_, last, _ := ep.current()
			t.Fatalf("not attached: %s", last)
		}
		time.Sleep(20 * time.Millisecond)
	}
	session, _, _ := ep.current()
	if !strings.HasPrefix(session, claude.SessionPrefix) {
		t.Fatalf("session %q", session)
	}
	st := ep.status(ctx, "claude-ai 0.1.0")
	if st.Session != session || st.State == claudeConnected || st.Worker != "pc-claude" {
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

// Two processes of the extension that start at once give one Worker: the
// second start finds the state in use, and both attach to the one Worker,
// each with its own session.
func TestTwoClaudeEndpointsStartingAtOnceShareOneWorker(t *testing.T) {
	rt, err := os.MkdirTemp("", "c2")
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
		workers []*agent.Runtime
		tries   int
	)
	start := func() error {
		mu.Lock()
		defer mu.Unlock()
		tries++
		w := agent.NewRuntime(agent.NewClaudeRegistry(), agent.Options{})
		err := w.Start(context.Background(), agent.Settings{
			WorkerCore: config.WorkerCore{StateDir: state, Name: "pc-claude", Managed: config.ManagedHost{Claude: true}},
			Resolver:   &config.Resolver{Role: config.ScopeWorker, LookupEnv: envFrom(map[string]string{"MINION_SERVER": hub})},
			Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
		if err == nil {
			workers = append(workers, w)
		}
		return err
	}
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, w := range workers {
			_ = w.Stop(context.Background())
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	eps := make([]*claudeEndpoint, 2)
	for i := range eps {
		token, err := newAttachToken()
		if err != nil {
			t.Fatal(err)
		}
		eps[i] = &claudeEndpoint{stateDir: state, socket: sock, token: token, hub: hub, name: "pc-claude", ver: version.Version,
			local: client.Local(client.WithSocketPath(sock), client.WithSourcePane(token)), log: slog.New(slog.NewTextHandler(io.Discard, nil)), start: start}
		wg.Add(1)
		go func(ep *claudeEndpoint) { defer wg.Done(); ep.run(ctx) }(eps[i])
	}
	defer func() { cancel(); wg.Wait() }()
	deadline := time.Now().Add(15 * time.Second)
	for {
		a, _, _ := eps[0].current()
		b, _, _ := eps[1].current()
		if a != "" && b != "" {
			if a == b {
				t.Fatalf("two processes share the session %s", a)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not both attached: %q %q", a, b)
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(workers) != 1 {
		t.Fatalf("%d Workers run (%d starts)", len(workers), tries)
	}
}

// After the Hub address changed, a surface that still runs with the old
// address and one the app started with the new address do not restart the
// Worker for each other in turn: the later one keeps the Worker with its
// address, and the older one gives way (gate v3 finding 3).
func TestTwoSurfacesWithDifferentHubAddressesSettleOnTheNewer(t *testing.T) {
	rt, err := os.MkdirTemp("", "ch")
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
	ctx, cancel := context.WithCancel(context.Background())
	var (
		runs    sync.WaitGroup
		mu      sync.Mutex
		stopped int
	)
	t.Cleanup(func() { cancel(); runs.Wait() })
	// startWith starts a Worker of the installation with hub, as the
	// detached "minion worker run" of a process with that address would.
	startWith := func(hub string) func() error {
		return func() error {
			w := agent.NewRuntime(agent.NewClaudeRegistry(), agent.Options{})
			runs.Add(1)
			go func() {
				defer runs.Done()
				err := w.Run(ctx, agent.Settings{
					WorkerCore: config.WorkerCore{StateDir: state, Name: "pc-claude", Managed: config.ManagedHost{Claude: true}},
					Resolver:   &config.Resolver{Role: config.ScopeWorker, LookupEnv: envFrom(map[string]string{"MINION_SERVER": hub})},
					Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
				})
				if err == nil && ctx.Err() == nil {
					mu.Lock()
					stopped++
					mu.Unlock()
				}
			}()
			return nil
		}
	}
	endpoint := func(hub string, started int64) *claudeEndpoint {
		token, err := newAttachToken()
		if err != nil {
			t.Fatal(err)
		}
		return &claudeEndpoint{stateDir: state, socket: sock, token: token, hub: hub, name: "pc-claude", ver: version.Version, started: started,
			local: client.Local(client.WithSocketPath(sock), client.WithSourcePane(token)), log: slog.New(slog.NewTextHandler(io.Discard, nil)),
			start: startWith(hub)}
	}
	old := endpoint("https://127.0.0.1:9", 1)
	newer := endpoint("https://127.0.0.2:9", 2)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	run := func(ep *claudeEndpoint) {
		wg.Add(1)
		go func() { defer wg.Done(); ep.run(ctx) }()
	}
	waitUntil := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("%s did not happen", what)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	run(old)
	waitUntil("the old surface attached", func() bool { s, _, _ := old.current(); return s != "" })
	run(newer)
	waitUntil("the newer surface attached and the old one gave way", func() bool {
		s, _, _ := newer.current()
		return s != "" && old.isSuperseded()
	})
	// It stays so: no further restart.
	time.Sleep(2 * time.Second)
	if s, _, _ := newer.current(); s == "" {
		t.Fatal("the newer surface lost its Worker")
	}
	if s, _, _ := old.current(); s != "" {
		t.Fatalf("the old surface attached again with its old address: %s", s)
	}
	mu.Lock()
	defer mu.Unlock()
	if stopped != 1 {
		t.Fatalf("the Worker stopped %d times, want once (for the newer address)", stopped)
	}
}

// A process that newer settings superseded, but that the Worker took again
// with its settings (the same Hub address), starts the Worker again when it
// ends: for instance after the newer process closed (follow-up of gate v3
// finding 3).
func TestASupersededProcessThatAttachedRestartsTheWorker(t *testing.T) {
	rt, err := os.MkdirTemp("", "cs")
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
		err := w.Start(context.Background(), agent.Settings{
			WorkerCore: config.WorkerCore{StateDir: state, Name: "pc-claude", Managed: config.ManagedHost{Claude: true}},
			Resolver:   &config.Resolver{Role: config.ScopeWorker, LookupEnv: envFrom(map[string]string{"MINION_SERVER": hub})},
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
	if err := start(); err != nil {
		t.Fatal(err)
	}
	token, err := newAttachToken()
	if err != nil {
		t.Fatal(err)
	}
	ep := &claudeEndpoint{stateDir: state, socket: sock, token: token, hub: hub, name: "pc-claude", ver: version.Version, started: 1,
		local: client.Local(client.WithSocketPath(sock), client.WithSourcePane(token)), log: slog.New(slog.NewTextHandler(io.Discard, nil)), start: start}
	ep.setSuperseded()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); ep.run(ctx) }()
	defer func() { cancel(); <-done }()
	waitUntil := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("%s: not reached", what)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitUntil("attached", func() bool { s, _, sup := ep.current(); return s != "" && !sup })
	mu.Lock()
	w := worker
	mu.Unlock()
	if err := w.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitUntil("started again", func() bool { mu.Lock(); defer mu.Unlock(); return started == 2 })
	waitUntil("attached again", func() bool { s, _, _ := ep.current(); return s != "" })
}

// A superseded process whose newer process closed before it attached again
// starts the Worker itself after a while.
func TestASupersededProcessStartsTheWorkerWhenNobodyElseDoes(t *testing.T) {
	old := claudeSupersededWait
	claudeSupersededWait = 300 * time.Millisecond
	t.Cleanup(func() { claudeSupersededWait = old })
	rt, err := os.MkdirTemp("", "cn")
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
	var starts atomic.Int32
	token, err := newAttachToken()
	if err != nil {
		t.Fatal(err)
	}
	ep := &claudeEndpoint{stateDir: state, socket: sock, token: token, hub: "https://127.0.0.1:9", name: "pc-claude", ver: version.Version,
		local: client.Local(client.WithSocketPath(sock), client.WithSourcePane(token)), log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		start: func() error { starts.Add(1); return errors.New("not in this test") }}
	ep.setSuperseded()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); ep.run(ctx) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(10 * time.Second)
	for starts.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the superseded process never started the Worker")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ep.isSuperseded() {
		t.Error("still superseded")
	}
}

// minion worker status asks the Worker of a Claude app installation on the
// socket of its state folder, so its status and its access map are shown
// for --state-dir <the installation's folder> (v031 gate integration
// finding 5).
func TestWorkerStatusAsksTheWorkerOfAClaudeAppInstallation(t *testing.T) {
	rt, err := os.MkdirTemp("", "ws")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rt) })
	t.Setenv("XDG_RUNTIME_DIR", rt)
	t.Setenv("TMPDIR", rt)
	state := filepath.Join(rt, config.ClaudeStateDirName)
	w := agent.NewRuntime(agent.NewClaudeRegistry(), agent.Options{})
	if err := w.Start(context.Background(), agent.Settings{
		WorkerCore: config.WorkerCore{StateDir: state, Name: "pc-claude", Managed: config.ManagedHost{Claude: true}},
		Resolver:   &config.Resolver{Role: config.ScopeWorker, LookupEnv: envFrom(map[string]string{"MINION_SERVER": "https://127.0.0.1:9"})},
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Stop(context.Background()) })
	deps := defaultWorkerStatusDeps()
	if _, err := deps.live(state).LiveStatus(context.Background()); err != nil {
		t.Fatalf("live status of the installation's Worker: %v", err)
	}
	reply, err := deps.access(context.Background(), state)
	if err != nil || !sameDir(reply.StateDir, state) {
		t.Fatalf("access map of the installation's Worker: %+v %v", reply, err)
	}
}
