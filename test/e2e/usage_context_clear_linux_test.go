//go:build e2e && linux

package e2e

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	workerstore "github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term/tmux"
)

// TestLinuxUsageContextClearScheduler runs the Hub scheduler against a real
// Linux Worker binary, a private tmux server and two synthetic Claude panes.
// The test stands in for the Claude hooks by writing lifecycle events into
// the Worker store, and for elapsed time by moving the Hub's due time and
// aging those events. It proves that only the managed, idle, empty, shared
// session receives the fixed /clear and that every outcome is recorded.
func TestLinuxUsageContextClearScheduler(t *testing.T) {
	h := startShareHub(t)
	e := &shareE2E{t: t, ph: h}
	owner, headers := e.user("context-clear-owner")
	bin := t.TempDir()
	const (
		managed = "context-managed"
		other   = "context-other"
		account = "fixture-context-account"

		first     = "f1643221-937d-4479-a6c5-ec9f3a5cc00b"
		second    = "0b0f2f7e-5a53-4f0e-9a53-6a1c0c1d2e3f"
		unrelated = "ebcf1a65-b9f8-4656-8ca0-646e581ff55b"
	)
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(monitorClaudeProbe), 0o700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	process := filepath.Join(t.TempDir(), "claude")
	if err := os.Symlink(exe, process); err != nil {
		t.Fatal(err)
	}
	type fixturePane struct{ profile, input, ready string }
	fixtures := map[string]fixturePane{}
	var panes []controllerPane
	for _, name := range []string{managed, other} {
		home, profile := t.TempDir(), t.TempDir()
		for file, value := range map[string]string{
			".credentials.json": "{}",
			"settings.json":     `{"statusLine":{"command":"minion _claude-export"}}`,
			"account":           `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","accountId":"` + account + `","email":"context@example.invalid","subscriptionType":"max"}`,
		} {
			if err := os.WriteFile(filepath.Join(profile, file), []byte(value), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		f := fixturePane{profile, filepath.Join(home, "submitted"), filepath.Join(home, "ready")}
		fixtures[name] = f
		panes = append(panes, controllerPane{name, []string{
			"env", "-i", "PATH=/usr/bin:/bin", "HOME=" + home, "CLAUDE_CONFIG_DIR=" + profile,
			"MINION_E2E_MONITOR_PANE_READY=" + f.ready, "MINION_E2E_MONITOR_PANE_INPUT=" + f.input,
			"/bin/sh", "-c", `cd "$HOME" && exec "$@"`, "fixture", process, "-test.run=^TestLinuxUsageMonitorPaneFixture$",
		}})
	}
	c := startControllerPanes(t, h, owner, "context-clear-worker", "all", bin, profileWorkerBinary(t), false, panes)
	e.wid = c.wid
	socket, _, _ := strings.Cut(c.tmux[c.panes[managed]], ",")
	host, err := tmux.New(socket)
	if err != nil {
		t.Fatal(err)
	}
	if !host.Version().AtLeast(3, 1) {
		t.Skip("guarded monitor input requires private tmux 3.1 or later")
	}
	on, ok := h.wsv.Registry().Get(c.wid)
	if !ok || !on.HasFeature(proto.FeatureUsageMonitorV1) || !on.HasFeature(proto.FeatureUsageContextClearV1) ||
		!on.Announces(ops.OpUsageContextClear) {
		t.Fatal("the Linux Worker did not announce guarded context clearing")
	}
	ctx := t.Context()
	get := func() ops.UsageListResult {
		t.Helper()
		code, body := h.do(http.MethodPost, "/api/v1/ops/"+ops.OpUsageList, ops.UsageListArgs{Section: "sessions", WorkerID: c.wid}, headers)
		var out ops.UsageListResult
		if code != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatalf("usage readback HTTP %d", code)
		}
		return out
	}
	rows := map[string]ops.UsageSessionRow{}
	for deadline := time.Now().Add(30 * time.Second); rows[managed].ID == "" || rows[other].ID == ""; time.Sleep(100 * time.Millisecond) {
		sessions := get().Sessions
		for _, r := range sessions {
			if r.AccountID == ops.UsageID("subscription", "Anthropic", account, "") && r.MonitorBinding != "" && r.StartedAt != nil && r.StoppedAt == nil {
				rows[r.Name] = r
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("both synthetic Claude sessions with a verified account and binding: %+v", sessions)
		}
	}
	for _, f := range fixtures {
		waitFor(t, "synthetic pane", func() bool {
			_, err := os.Stat(f.ready)
			return err == nil
		})
	}

	ws, err := workerstore.Open(c.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Close() }()
	grant, err := ws.UsageMonitorGrantID(ctx, c.wid, owner)
	if err != nil || grant == "" {
		t.Fatalf("missing effective Worker usage grant: %v", err)
	}
	// report writes what the Claude hooks of a pane would report, after Claude
	// Code's own record of its process and the transcript of the conversation.
	report := func(name, conversation string, kinds ...string) error {
		raw, err := os.ReadFile(fixtures[name].ready)
		if err != nil {
			return err
		}
		pid, err := strconv.Atoi(string(raw))
		if err != nil {
			return err
		}
		birth := agentdetect.ProcessBirth(pid)
		for file, value := range map[string]string{
			filepath.Join("projects", "-fixture", conversation+".jsonl"): "{}\n",
			filepath.Join("sessions", strconv.Itoa(pid)+".json"): fmt.Sprintf(`{"pid":%d,"sessionId":%q,"procStart":%q,"status":"idle","startedAt":1000000,"statusUpdatedAt":9000000}`,
				pid, conversation, birth[strings.LastIndex(birth, ":")+1:]),
		} {
			path := filepath.Join(fixtures[name].profile, file)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
				return err
			}
		}
		for _, kind := range kinds {
			event := workerstore.HarnessEvent{Harness: "claude", Session: name, Pane: c.panes[name], Created: *rows[name].StartedAt / 1000,
				ProcessPID: pid, ProcessBirth: birth, NativeID: ops.UsageID("claude-state-session", grant, conversation),
				Kind: kind, At: time.Now()}
			switch kind {
			case "turn_succeeded":
				event.Registry, event.SchedulesKnown = map[string]string{}, true
			case "turn_start":
				event.Entity = ops.UsageID("fixture-running-turn")
			case "session_clear":
				// What the SessionStart hook reports with source "clear".
				event.Kind, event.Entity = "session_start", workerstore.HarnessClearStart
			}
			if err := ws.RecordHarnessEvent(ctx, grant, event); err != nil {
				return err
			}
		}
		return nil
	}
	record := func(name, conversation string, kinds ...string) {
		t.Helper()
		if err := report(name, conversation, kinds...); err != nil {
			t.Fatal(err)
		}
	}
	// age stands for a conversation that has been idle since its events.
	age := func() {
		t.Helper()
		if _, err := ws.DB().ExecContext(ctx, `UPDATE harness_events SET at=at-?`, (ops.UsageContextClearIdle + time.Minute).Nanoseconds()); err != nil {
			t.Fatal(err)
		}
	}
	submitted := func(name string) string {
		raw, err := os.ReadFile(fixtures[name].input)
		if errors.Is(err, fs.ErrNotExist) {
			return ""
		}
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	record(managed, first, "turn_succeeded", "heartbeat")
	record(other, unrelated, "turn_succeeded", "heartbeat")
	age()

	set := func(args ops.UsageMonitorSetArgs) {
		t.Helper()
		code, body := h.do(http.MethodPost, "/api/v1/ops/"+ops.OpUsageMonitorSet, args, headers)
		if code != http.StatusOK {
			t.Fatalf("monitor request HTTP %d: %s", code, body)
		}
	}
	monitor := func() ops.UsageMonitor {
		t.Helper()
		out := get()
		if len(out.Monitors) != 1 {
			t.Fatalf("expected one monitor, got %d", len(out.Monitors))
		}
		return out.Monitors[0]
	}
	selectedAt := time.Now()
	set(ops.UsageMonitorSetArgs{WorkerID: c.wid, SessionID: rows[managed].ID, AccountID: rows[managed].AccountID, Binding: rows[managed].MonitorBinding, Enabled: true})
	m := monitor()
	if !m.KeepSmall || m.NextClear < selectedAt.Add(ops.UsageContextClearInterval).UnixMilli() || m.ClearStatus != "" {
		t.Fatalf("a managed session did not default to keeping its context small: %+v", m)
	}
	// Let the first quota check finish so it does not hold the pane.
	waitFor(t, "first monitor check", func() bool {
		s := monitor().Status
		return s != "pending" && s != "checking"
	})
	keep := true
	wake := func() {
		set(ops.UsageMonitorSetArgs{WorkerID: c.wid, SessionID: m.SessionID, Revision: m.Revision, Enabled: true, KeepSmall: &keep})
	}
	// Before the interval nothing is attempted, even after a wake.
	wake()
	time.Sleep(2 * time.Second)
	if m := monitor(); m.LastClearCheck != 0 || m.ClearStatus != "" || submitted(managed) != "" {
		t.Fatalf("a clear ran before the interval: %+v", m)
	}
	attempt := func(want string) ops.UsageMonitor {
		t.Helper()
		started := time.Now().UnixMilli()
		if _, err := h.st.DB().ExecContext(ctx, `UPDATE usage_monitors SET next_clear=? WHERE session_id=?`, started, m.SessionID); err != nil {
			t.Fatal(err)
		}
		wake()
		var got ops.UsageMonitor
		deadline := time.Now().Add(75 * time.Second)
		for {
			got = monitor()
			if got.LastClearCheck >= started && got.ClearStatus != "checking" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("no recorded outcome, want %s: %+v", want, got)
			}
			time.Sleep(100 * time.Millisecond)
		}
		if got.ClearStatus != want {
			t.Fatalf("clear outcome %q, want %q", got.ClearStatus, want)
		}
		if submitted(other) != "" {
			t.Fatal("a session that is not the managed monitor received input")
		}
		return got
	}

	// Due and idle for the production minimum: the Worker types /clear once,
	// and the start of the new conversation in the same process confirms it.
	confirmed := make(chan error, 1)
	go func() {
		deadline := time.Now().Add(75 * time.Second)
		for time.Now().Before(deadline) {
			raw, err := os.ReadFile(fixtures[managed].input)
			if err == nil && string(raw) == "/clear\n" {
				confirmed <- report(managed, second, "session_clear", "heartbeat")
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		confirmed <- errors.New("the managed pane never received the clear command")
	}()
	cleared := attempt("cleared")
	if err := <-confirmed; err != nil {
		t.Fatal(err)
	}
	if submitted(managed) != "/clear\n" || cleared.LastClear < cleared.LastClearCheck-int64(time.Minute/time.Millisecond) ||
		cleared.NextClear < time.Now().Add(ops.UsageContextClearInterval-time.Minute).UnixMilli() ||
		cleared.Revision != m.Revision || cleared.Binding != m.Binding || cleared.AutoUpdate || cleared.PrivatePrompt {
		t.Fatalf("cleared outcome: %+v, input %q", cleared, submitted(managed))
	}

	// A new conversation without a turn is left alone.
	attempt("fresh")
	// Recent activity waits for the idle minimum.
	record(managed, second, "turn_succeeded", "heartbeat")
	attempt("recent")
	// A running turn blocks input.
	record(managed, second, "turn_start", "heartbeat")
	age()
	attempt("busy")
	// A draft in the editor blocks input.
	record(managed, second, "turn_succeeded", "heartbeat")
	age()
	if _, err := c.server.Tmux("send-keys", "-t", c.panes[managed], "-l", "unsent draft"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "draft on screen", func() bool {
		out, err := c.server.Tmux("capture-pane", "-p", "-t", c.panes[managed])
		return err == nil && strings.Contains(out, "unsent draft")
	})
	attempt("busy")
	// A watched session that does not allow input is never typed into.
	code, body := h.do(http.MethodPost, "/api/v1/ops/"+ops.OpShareSet, ops.ShareSetArgs{WorkerID: c.wid, Mode: "none"}, headers)
	if code != http.StatusOK {
		t.Fatalf("share none HTTP %d: %s", code, body)
	}
	attempt("not_shared")
	if submitted(managed) != "/clear\n" {
		t.Fatalf("a refused attempt typed into the managed session: %q", submitted(managed))
	}

	audits, err := h.st.ListAudit(ctx, store.AuditQuery{Actor: owner, Action: "usage_monitor.context_clear", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var outcomes []string
	for _, a := range audits {
		if a.Target != c.wid {
			t.Fatal("audit names another Worker")
		}
		outcomes = append(outcomes, a.Outcome)
	}
	slices.Reverse(outcomes)
	want := []string{"reserved", "cleared", "reserved", "fresh", "reserved", "recent", "reserved", "busy", "reserved", "busy", "reserved", "not_shared"}
	if !slices.Equal(outcomes, want) {
		t.Fatalf("audit outcomes %v, want %v", outcomes, want)
	}
	for _, a := range audits {
		if strings.Contains(a.Detail, "unsent draft") || strings.Contains(a.Detail, "/clear") {
			t.Fatal("audit carried session content")
		}
	}
	receipt, err := ws.UsageMaintenanceReceipt(ctx, grant, ops.UsageID("usage-context-clear", m.SessionID))
	if err != nil || receipt.Phase != "cleared" || receipt.Revision != m.Revision {
		t.Fatalf("local Worker record: %+v, %v", receipt, err)
	}
}
