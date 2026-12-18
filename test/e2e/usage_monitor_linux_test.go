//go:build e2e && linux

package e2e

import (
	"bufio"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	workerstore "github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term/tmux"
)

const monitorClaudeProbe = `#!/bin/sh
if [ "$1" = --version ]; then echo 'Claude Code 2.0.0'; exit; fi
[ "$#" = 2 ] && [ "$1" = auth ] && [ "$2" = status ] || exit 1
[ -n "$CLAUDE_CONFIG_DIR" ] || exit 1
cat "$CLAUDE_CONFIG_DIR/account"
`

// Only the symlinked test subprocess in a synthetic pane renders a console.
func TestLinuxUsageMonitorPaneFixture(t *testing.T) {
	out := os.Getenv("MINION_E2E_MONITOR_PANE_INPUT")
	harness := filepath.Base(os.Args[0])
	if out == "" || (harness != "claude" && harness != "codex") {
		t.Skip("only runs in the synthetic pane subprocess")
	}
	passive := os.Getenv("MINION_E2E_MONITOR_PANE_PASSIVE") == "1"
	raw := exec.Command("/usr/bin/stty", "raw", "-echo")
	raw.Stdin = os.Stdin
	if err := raw.Run(); err != nil {
		t.Fatal(err)
	}
	glyphs := strings.Repeat("─", 65)
	model := os.Getenv("MINION_E2E_MONITOR_PANE_MODEL")
	paint := func(input string) {
		fmt.Printf("\x1b[2J\x1b[H%s\r\n❯ %s\r\n%s\r\n  ? for shortcuts %s\x1b[10;1Hfixture-private-monitor-console\x1b[2;%dH", glyphs, input, glyphs, model, 3+len(input))
	}
	paint("")
	if ready := os.Getenv("MINION_E2E_MONITOR_PANE_READY"); ready != "" {
		if err := os.WriteFile(ready, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
			t.Fatal(err)
		}
	}
	input := ""
	r := bufio.NewReader(os.Stdin)
	for {
		ch, err := r.ReadByte()
		if err != nil {
			return
		}
		if passive {
			if err := os.WriteFile(out, []byte{ch}, 0600); err != nil {
				t.Fatal(err)
			}
			return
		}
		if ch == '\r' {
			f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			_, err = fmt.Fprintln(f, input)
			closeErr := f.Close()
			if err != nil || closeErr != nil {
				t.Fatalf("record pane input: %v, %v", err, closeErr)
			}
			input = ""
		} else if ch >= ' ' && ch <= '~' {
			input += string(ch)
		}
		paint(input)
	}
}

func TestLinuxUsageMonitorPrivateOwner(t *testing.T) {
	h := startShareHub(t)
	e := &shareE2E{t: t, ph: h}
	owner, headers := e.user("monitor-owner")
	_, other := e.user("monitor-other")
	bin, processes := t.TempDir(), t.TempDir()
	write := func(path, contents string, mode fs.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), mode); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(bin, "claude"), monitorClaudeProbe, 0700)
	write(filepath.Join(bin, "codex"), `#!/bin/sh
if [ "$1" = --version ]; then echo 'codex-cli 0.171.0'; exit; fi
[ "$1" = app-server ] && [ -n "$CODEX_HOME" ] && [ -f "$CODEX_HOME/auth.json" ] || exit 1
while IFS= read -r line; do
 case "$line" in
  *'"method":'*) printf '%s\n' "$line" >> "$CODEX_HOME/requests";;
 esac
 case "$line" in
  *'"method":"initialize"'*) echo '{"id":1,"result":{}}';;
  *'"method":"account/read"'*) echo '{"id":2,"result":{"requiresOpenaiAuth":true,"account":{"type":"chatgpt","accountId":"fixture-codex","planType":"pro"}}}';;
  *'"method":"account/rateLimits/read"'*) echo '{"id":3,"result":{"rateLimits":{"limitId":"codex","primary":{"usedPercent":37,"windowDurationMins":300}}}}';;
 esac
done
`, 0700)

	const console = "fixture-private-monitor-console"
	type monitorFixture struct {
		name, harness, provider, profileEnv, expected string
		profile, input                                string
	}
	fixtures := []monitorFixture{
		{name: "private-claude", harness: "claude", provider: "Anthropic", profileEnv: "CLAUDE_CONFIG_DIR", expected: "signed_out"},
		{name: "private-codex", harness: "codex", provider: "OpenAI", profileEnv: "CODEX_HOME", expected: "native"},
	}
	var panes []controllerPane
	for i := range fixtures {
		f := &fixtures[i]
		home := t.TempDir()
		f.profile = filepath.Join(home, "profile")
		f.input = filepath.Join(home, "submitted")
		if err := os.Mkdir(f.profile, 0700); err != nil {
			t.Fatal(err)
		}
		if f.harness == "claude" {
			write(filepath.Join(f.profile, ".credentials.json"), "{}", 0600)
			write(filepath.Join(f.profile, "account"), `{"loggedIn":true,"authMethod":"claude.ai","accountId":"fixture-claude","subscriptionType":"max"}`, 0600)
		} else {
			write(filepath.Join(f.profile, "auth.json"), `{"auth_mode":"chatgpt"}`, 0600)
		}
		// The named test subprocess supplies the pane process identity. Provider probes
		// reach only the separate fixture scripts on the Worker's test PATH.
		process := filepath.Join(processes, f.harness)
		if err := os.Symlink(exe, process); err != nil {
			t.Fatal(err)
		}
		panes = append(panes, controllerPane{f.name, []string{
			"env", "-i", "PATH=/usr/bin:/bin", "HOME=" + home, f.profileEnv + "=" + f.profile,
			"MINION_E2E_MONITOR_PANE_INPUT=" + f.input, "MINION_E2E_MONITOR_PANE_PASSIVE=1",
			"/bin/sh", "-c", `cd "$HOME" && exec "$@"`, "fixture", process, "-test.run=^TestLinuxUsageMonitorPaneFixture$",
		}})
	}

	c := startControllerPanes(t, h, owner, "monitor-fixtures", "none", bin, profileWorkerBinary(t), false, panes)
	e.wid = c.wid
	usage := func(headers map[string]string, section string, filterWorker bool) ops.UsageListResult {
		t.Helper()
		args := ops.UsageListArgs{Section: section}
		if filterWorker {
			args.WorkerID = c.wid
		}
		code, body := h.do("POST", "/api/v1/ops/"+ops.OpUsageList, args, headers)
		var out ops.UsageListResult
		if code != 200 || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatalf("usage %s: HTTP %d: %s", section, code, body)
		}
		if strings.Contains(body, console) {
			t.Fatal("usage readback exposed private console text")
		}
		for _, f := range fixtures {
			if strings.Contains(body, f.profile) {
				t.Fatal("usage readback exposed a local profile path")
			}
		}
		return out
	}
	set := func(args ops.UsageMonitorSetArgs, want bool) {
		t.Helper()
		code, body := h.do("POST", "/api/v1/ops/"+ops.OpUsageMonitorSet, args, headers)
		var result ops.UsageMonitorSetResult
		if code != 200 || json.Unmarshal([]byte(body), &result) != nil || result.Enabled != want {
			t.Fatalf("set monitor enabled=%v: HTTP %d: %s", want, code, body)
		}
	}
	deadline := time.Now().Add(40 * time.Second)
	var sessions ops.UsageListResult
	selected := make(map[string]ops.UsageSessionRow)
	for {
		sessions = usage(headers, "sessions", true)
		clear(selected)
		for _, f := range fixtures {
			id := ops.UsageID("subscription", f.provider, "fixture-"+f.harness, "")
			for _, row := range sessions.Sessions {
				if row.Name == f.name && row.Harness == f.harness && row.AccountID == id &&
					row.AuthMode == "subscription" && row.MonitorBinding != "" && row.StoppedAt == nil {
					selected[row.Name] = row
				}
			}
		}
		if len(selected) == len(fixtures) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("wanted bound live session selections, received %+v", sessions.Sessions)
		}
		time.Sleep(150 * time.Millisecond)
	}
	if len(sessions.Monitors) != 0 {
		t.Fatalf("existing usage registration designated monitors: %+v", sessions.Monitors)
	}
	for _, f := range fixtures {
		if code, body := e.read(headers, ops.OpSessionCapture, f.name); code != 403 || strings.Contains(body, console) {
			t.Fatalf("unshared capture HTTP %d: %s", code, body)
		}
	}

	// Flip authentication in the already-attested Claude profile before its
	// immediately due first check. The pane process and binding stay unchanged.
	claudeAuth := filepath.Join(fixtures[0].profile, "account")
	write(claudeAuth+".next", `{"loggedIn":false,"authMethod":"none"}`, 0600)
	if err := os.Rename(claudeAuth+".next", claudeAuth); err != nil {
		t.Fatal(err)
	}
	markedAt := time.Now().UnixMilli()
	for _, f := range fixtures {
		row := selected[f.name]
		set(ops.UsageMonitorSetArgs{WorkerID: c.wid, SessionID: row.ID, AccountID: row.AccountID, Binding: row.MonitorBinding, Enabled: true}, true)
	}

	deadline = time.Now().Add(35 * time.Second)
	observed := make(map[string]ops.UsageMonitor)
	for {
		sessions = usage(headers, "sessions", true)
		clear(observed)
		for _, m := range sessions.Monitors {
			observed[m.Name] = m
		}
		claude, codex := observed[fixtures[0].name], observed[fixtures[1].name]
		if claude.Status == "signed_out" && codex.Status == "native" && codex.LastEvidence > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("wanted typed sign-out and native quota evidence, received %+v", sessions.Monitors)
		}
		time.Sleep(150 * time.Millisecond)
	}
	if len(sessions.Monitors) != len(fixtures) {
		t.Fatalf("wanted one monitor per fixture, received %+v", sessions.Monitors)
	}
	native := observed[fixtures[1].name]
	foundWindow := false
	for _, a := range usage(headers, "accounts", true).Accounts {
		if a.ID != native.AccountID || a.WorkerID != c.wid || a.Source != "codex-app-server" || a.ObservedAt < native.LastEvidence {
			continue
		}
		for _, w := range a.Windows {
			if w.Scope == "codex.primary" && w.UsedPercent != nil && *w.UsedPercent == 37 {
				foundWindow = true
			}
		}
	}
	if !foundWindow {
		t.Fatalf("native evidence did not match the selected Worker's synthetic quota: %+v", native)
	}
	recorded, err := os.ReadFile(filepath.Join(fixtures[1].profile, "requests"))
	if err != nil {
		t.Fatalf("native Codex protocol was not recorded: %v", err)
	}
	sawLimits := false
	for line := range strings.SplitSeq(strings.TrimSpace(string(recorded)), "\n") {
		var request struct {
			Method string `json:"method"`
		}
		if err := json.Unmarshal([]byte(line), &request); err != nil {
			t.Fatal(err)
		}
		switch request.Method {
		case "account/rateLimits/read":
			sawLimits = true
		case "initialize", "initialized", "account/read":
		default:
			t.Fatalf("native Codex monitor sent %q", request.Method)
		}
	}
	if !sawLimits {
		t.Fatal("Codex monitor did not obtain a native quota")
	}
	if out := usage(other, "sessions", false); len(out.Monitors) != 0 {
		t.Fatalf("a nonowner saw monitor dispositions: %+v", out.Monitors)
	}
	for _, f := range fixtures {
		row, m := selected[f.name], observed[f.name]
		wantLogin := f.harness == "claude"
		if m.WorkerID != c.wid || m.SessionID != row.ID || m.AccountID != row.AccountID ||
			m.Binding != row.MonitorBinding || m.Status != f.expected || m.LoginRequired != wantLogin ||
			m.LastCheck < markedAt || m.NextCheck <= m.LastCheck || m.LastPrompt != 0 || !ops.ValidUUIDv7(m.Revision) {
			t.Fatalf("unexpected %s monitor disposition: %+v", f.harness, m)
		}
		if code, body := e.read(headers, ops.OpSessionCapture, f.name); code != 403 || strings.Contains(body, console) {
			t.Fatalf("monitoring changed console access, HTTP %d: %s", code, body)
		}
		if b, err := os.ReadFile(f.input); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s received console input %q (err %v)", f.harness, b, err)
		}
		set(ops.UsageMonitorSetArgs{WorkerID: c.wid, SessionID: m.SessionID, Revision: m.Revision}, false)
	}
	if out := usage(headers, "sessions", true); len(out.Monitors) != 0 {
		t.Fatalf("removed monitor still visible: %+v", out.Monitors)
	}
}

func TestLinuxUsageMonitorStaleClaude(t *testing.T) {
	t.Run("shared", func(t *testing.T) { checkStaleClaude(t, false, false) })
	t.Run("private", func(t *testing.T) { checkStaleClaude(t, true, true) })
}

func checkStaleClaude(t *testing.T, private, replaceLauncher bool) {
	h := startShareHub(t)
	e := &shareE2E{t: t, ph: h}
	owner, headers := e.user("stale-monitor-owner")
	const session = "stale-claude"
	home, profile, bin := t.TempDir(), t.TempDir(), t.TempDir()
	input, ready := filepath.Join(home, "submitted"), filepath.Join(home, "ready")
	settings := `{"model":"claude-opus-5-5","statusLine":{"command":"minion _claude-export"}}`
	for name, value := range map[string]string{
		".credentials.json": "{}",
		"settings.json":     settings,
		"account":           `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","accountId":"fixture-stale-claude","email":"monitor@example.invalid","subscriptionType":"max"}`,
	} {
		if err := os.WriteFile(filepath.Join(profile, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(monitorClaudeProbe), 0700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	version := "2.1.349"
	installMonitorClaudeFixture(t, exe, home, version)
	process := filepath.Join(t.TempDir(), "claude")
	if err := os.Symlink(exe, process); err != nil {
		t.Fatal(err)
	}
	pane := controllerPane{session, []string{
		"env", "-i", "PATH=/usr/bin:/bin", "HOME=" + home, "CLAUDE_CONFIG_DIR=" + profile,
		"MINION_E2E_MONITOR_PANE_READY=" + ready, "MINION_E2E_MONITOR_PANE_INPUT=" + input,
		"MINION_E2E_MONITOR_PANE_MODEL=claude-opus-5-5",
		"/bin/sh", "-c", `cd "$HOME" && exec "$@"`, "fixture", process, "-test.run=^TestLinuxUsageMonitorPaneFixture$",
	}}
	sharing := "all"
	if private {
		sharing = "none"
	}
	c := startControllerPanes(t, h, owner, "stale-monitor-live", sharing, bin, profileWorkerBinary(t), false, []controllerPane{pane})
	e.wid = c.wid
	socket, _, _ := strings.Cut(c.tmux[c.panes[session]], ",")
	host, err := tmux.New(socket)
	if err != nil {
		t.Fatal(err)
	}
	legacy := !host.Version().AtLeast(3, 1)
	if private && legacy {
		t.Skip("private monitor idle verification requires tmux 3.1 or later")
	}

	get := func() ops.UsageListResult {
		t.Helper()
		code, body := h.do("POST", "/api/v1/ops/"+ops.OpUsageList, ops.UsageListArgs{Section: "sessions", WorkerID: c.wid}, headers)
		var out ops.UsageListResult
		if code != 200 || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatalf("usage readback HTTP %d: %s", code, body)
		}
		return out
	}
	ctx := t.Context()
	account := ops.UsageID("subscription", "Anthropic", "fixture-stale-claude", "")
	waitSelection := func(oldBinding string) ops.UsageSessionRow {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			out := get()
			if len(out.Sessions) == 1 {
				row := out.Sessions[0]
				if row.Name == session && row.AccountID == account && row.MonitorBinding != "" &&
					row.MonitorBinding != oldBinding && row.StartedAt != nil && row.StoppedAt == nil {
					return row
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("missing current Claude selection: %+v", out.Sessions)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	row := waitSelection("")
	if replaceLauncher {
		// Replace the installed executable and restart only the synthetic
		// pane on the private test socket. A new monitor must rebind the
		// same profile and preflight the replacement binary.
		version = "2.1.351"
		installMonitorClaudeFixture(t, exe, home, version)
		if err := os.Remove(ready); err != nil {
			t.Fatal(err)
		}
		args := append([]string{"respawn-pane", "-k", "-t", c.panes[session]}, pane.argv...)
		if body, err := c.server.Tmux(args...); err != nil {
			t.Fatalf("synthetic Claude restart: %v: %s", err, body)
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("restart did not reach the synthetic editor")
			}
			time.Sleep(25 * time.Millisecond)
		}
		code, body := h.do("POST", "/api/v1/ops/"+ops.OpWorkerUsage, ops.WorkerUsageArgs{WorkerID: c.wid, Inventory: true, Fresh: true}, headers)
		if code != 200 {
			t.Fatalf("refresh binding after synthetic restart HTTP %d: %s", code, body)
		}
		row = waitSelection(row.MonitorBinding)
	}
	views, err := host.ListUsageSessions(ctx)
	if err != nil || len(views) != 1 {
		t.Fatalf("synthetic monitor pane inventory: %v", err)
	}
	active, ok := views[0].ActivePane()
	if !ok {
		t.Fatal("synthetic monitor has no active pane")
	}
	before, err := host.UsageMonitorSnapshot(ctx, active.Ref)
	if err != nil || !strings.Contains(strings.Join(before.Lines, "\n"), "claude-opus-5-5") {
		t.Fatalf("interactive model marker is missing: %v", err)
	}
	if private {
		if code, _ := e.read(headers, ops.OpSessionCapture, session); code != 403 {
			t.Fatalf("private fixture capture before monitoring: %d", code)
		}
	}

	// Seed history in disposable stores so the test observes one reconciliation
	// with an already-stale quota reading and a current local exporter heartbeat.
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	historyWorker := store.NewID()
	now := time.Now()
	stale := now.Add(-ops.UsageMeterMaxAge - time.Minute).UnixMilli()
	if err := h.st.InsertWorker(ctx, nil, store.WorkerRow{ID: historyWorker, Pub: pub, Name: "stale-monitor-history",
		OwnerID: owner, Kind: store.WorkerKindPrivate, CreatedAt: stale}); err != nil {
		t.Fatal(err)
	}
	used := 26.0
	source := ops.UsageSession{ID: ops.UsageID("earlier-session"), Name: "earlier", Harness: "claude", Provider: "Anthropic",
		AccountID: account, AuthMode: "subscription", ObservedAt: stale, Source: "session-host", MonitorBinding: ops.UsageID("earlier-binding")}
	if err := h.st.SaveUsage(ctx, historyWorker, owner, ops.UsageReport{
		Version: ops.UsageVersion, ObservedAt: stale, Sessions: []ops.UsageSession{source},
		Accounts: []ops.UsageAccount{{ID: account, SourceSessionID: source.ID, Provider: "Anthropic", AuthMode: "subscription", Source: "claude-statusline",
			ObservedAt: stale, Windows: []ops.UsageWindow{{Scope: "five_hour", Period: "rolling", UsedPercent: &used}}}},
	}, now); err != nil {
		t.Fatal(err)
	}

	pidBytes, err := os.ReadFile(ready)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(pidBytes))
	if err != nil {
		t.Fatal(err)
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
	event := workerstore.HarnessEvent{Harness: "claude", Session: session, Pane: c.panes[session], Created: *row.StartedAt / 1000,
		ProcessPID: pid, ProcessBirth: agentdetect.ProcessBirth(pid), NativeID: ops.UsageID("fixture-stale-claude-native"),
		Kind: "turn_succeeded", Registry: map[string]string{}, SchedulesKnown: true, At: time.Now().Add(-time.Millisecond)}
	if err := ws.RecordHarnessEvent(ctx, grant, event); err != nil {
		t.Fatal(err)
	}
	event.Kind, event.At, event.Registry, event.SchedulesKnown = "heartbeat", time.Now(), nil, false
	if err := ws.RecordHarnessEvent(ctx, grant, event); err != nil {
		t.Fatal(err)
	}

	markedAt := time.Now().UnixMilli()
	code, body := h.do("POST", "/api/v1/ops/"+ops.OpUsageMonitorSet, ops.UsageMonitorSetArgs{
		WorkerID: c.wid, SessionID: row.ID, AccountID: row.AccountID, Binding: row.MonitorBinding, Enabled: true, PrivatePrompt: private,
	}, headers)
	var enabled ops.UsageMonitorSetResult
	if code != 200 || json.Unmarshal([]byte(body), &enabled) != nil || !enabled.Enabled {
		t.Fatalf("mark stale Claude HTTP %d: %s", code, body)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		out := get()
		if len(out.Monitors) == 1 {
			m := out.Monitors[0]
			if m.Status != "pending" && m.Status != "checking" {
				if legacy {
					got, _ := os.ReadFile(filepath.Join(profile, "isolated-turns"))
					if m.Status != "terminal_upgrade" || m.LastPrompt != 0 || len(got) != 0 {
						t.Fatalf("older tmux did not stay passive: %+v", m)
					}
					return
				}
				if m.Status != "awaiting" || m.LastCheck < markedAt || m.LastPrompt < markedAt || m.LastEvidence != stale || m.LoginRequired {
					captureStatus, screen := e.read(headers, ops.OpSessionCapture, session)
					got, _ := os.ReadFile(filepath.Join(profile, "isolated-turns"))
					t.Fatalf("expected one isolated turn against the stale reading: %+v; submitted %q; capture HTTP %d: %s", m, got, captureStatus, screen)
				}
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("stale monitor did not reach a disposition: %+v", out.Monitors)
		}
		time.Sleep(100 * time.Millisecond)
	}
	// An awaiting result acknowledges the user frame. It cannot appear
	// until the fixture has recorded and confirmed exactly one isolated turn.
	raw, err := os.ReadFile(filepath.Join(profile, "isolated-turns"))
	var turn monitorClaudeFixtureTurn
	if err != nil || json.Unmarshal(raw, &turn) != nil || turn.Model != "claude-haiku-5-5" ||
		turn.Version != version || turn.Prompt != ops.UsageMonitorPrompt || turn.CWD == home ||
		!strings.HasPrefix(turn.CWD, "/tmp/minion-monitor-") {
		t.Fatalf("isolated Claude receipt: %+v, %v", turn, err)
	}
	if b, err := os.ReadFile(input); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("monitor wrote to the interactive pane: %q, %v", b, err)
	}
	after, err := host.UsageMonitorSnapshot(ctx, active.Ref)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("monitor changed the interactive model, screen or composer: %v", err)
	}
	chosen, err := os.ReadFile(filepath.Join(profile, "settings.json"))
	if err != nil || string(chosen) != settings {
		t.Fatalf("monitor changed the interactive settings: %q, %v", chosen, err)
	}
	if private {
		if code, _ := e.read(headers, ops.OpSessionCapture, session); code != 403 {
			t.Fatalf("private refresh changed console permission: %d", code)
		}
	}
}

func installMonitorClaudeFixture(t *testing.T, testBinary, home, version string) {
	t.Helper()
	versions := filepath.Join(home, ".local", "share", "claude", "versions")
	bin := filepath.Join(home, ".local", "bin", "claude")
	for _, dir := range []string{versions, filepath.Dir(bin)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// The installed harness runs the real Worker's fixed detached CLI
	// arguments through a synthetic protocol peer. The interactive test
	// process is independent and can only record bytes delivered to the pane.
	peer := filepath.Join(filepath.Dir(bin), "synthetic-monitor-peer")
	if err := os.Symlink(testBinary, peer); err != nil && !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	// Race-instrumented test subprocesses otherwise sleep for one second on
	// exit, which looks like a failed harness shutdown to the Worker.
	quotedPeer := "'" + strings.ReplaceAll(peer, "'", "'\"'\"'") + "'"
	script := `#!/bin/sh
case "$*" in
  *"auth status") cat "$CLAUDE_CONFIG_DIR/account"; exit ;;
esac
export GORACE=atexit_sleep_ms=0
exec ` + quotedPeer + ` -test.run=^TestLinuxUsageMonitorDetachedFixture$ -- "` + version + `" "$@"
`
	launcher := filepath.Join(versions, version)
	if err := os.WriteFile(launcher, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(launcher, bin+".next"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(bin+".next", bin); err != nil {
		t.Fatal(err)
	}
}

type monitorClaudeFixtureTurn struct {
	Version string
	Model   string
	Prompt  string
	CWD     string
}

// TestLinuxUsageMonitorDetachedFixture is launched only by the synthetic native
// installation. Its test harness captures the actual Worker CLI flags and pipe.
func TestLinuxUsageMonitorDetachedFixture(t *testing.T) {
	marker := slices.Index(os.Args, "--")
	if marker < 0 || filepath.Base(os.Args[0]) != "synthetic-monitor-peer" || len(os.Args) <= marker+2 {
		t.Skip("only runs as the synthetic isolated Claude subprocess")
	}
	version, args := os.Args[marker+1], os.Args[marker+2:]
	for _, flag := range []string{"-p", "--no-session-persistence", "--safe-mode", "--restricted", "--no-chrome", "--strict-mcp-config", "--disable-slash-commands"} {
		if !slices.Contains(args, flag) {
			t.Fatalf("missing isolated CLI flag %s", flag)
		}
	}
	value := func(flag string) string {
		t.Helper()
		n := slices.Index(args, flag)
		if n < 0 || n+1 >= len(args) {
			t.Fatalf("missing isolated CLI flag %s", flag)
		}
		return args[n+1]
	}
	model := "claude-haiku-5-5"
	for flag, expectation := range map[string]string{
		"--model": model, "--max-turns": "1", "--max-budget-usd": "0.005", "--effort": "low",
		"--tools": "", "--disallowed-tools": "*", "--mcp-config": `{"mcpServers":{}}`,
		"--setting-sources": "", "--system-prompt": "Reply OK.", "--system-prompt-snapshot": "off",
		"--permission-mode": "dontAsk", "--permission-prompts": "none",
		"--input-format": "stream-json", "--output-format": "stream-json",
	} {
		if got := value(flag); got != expectation {
			t.Fatalf("wrong isolated CLI flag %s: %q", flag, got)
		}
	}
	for name, expectation := range map[string]string{
		"CLAUDE_CODE_DISABLE_MODEL_ACCESS_FALLBACK": "1",
		"CLAUDE_CODE_SKIP_PROMPT_HISTORY":           "1",
		"CLAUDE_CODE_MAX_RETRIES":                   "0",
		"CLAUDE_CODE_MAX_OUTPUT_TOKENS":             "16",
		"ANTHROPIC_API_KEY":                         "",
		"ANTHROPIC_AUTH_TOKEN":                      "",
		"ANTHROPIC_BASE_URL":                        "",
		"CLAUDE_CODE_OAUTH_TOKEN":                   "",
	} {
		if os.Getenv(name) != expectation {
			t.Fatalf("unexpected isolated CLI environment %s", name)
		}
	}
	var settings map[string]any
	if err := json.Unmarshal([]byte(value("--settings")), &settings); err != nil {
		t.Fatal(err)
	}
	for key, expected := range map[string]bool{
		"disableAllHooks": true, "disableAllMonitors": true, "disableClaudeAiConnectors": true,
		"syncClaudeAiSkills": false, "syncClaudeAiPlugins": false, "includeGitInstructions": false,
	} {
		if actual, ok := settings[key].(bool); !ok || actual != expected {
			t.Fatalf("unexpected detached setting %s", key)
		}
	}
	if fallback, ok := settings["fallbackModel"].([]any); !ok || len(fallback) != 0 {
		t.Fatal("automatic Claude model fallback is enabled")
	}
	if plugins, ok := settings["enabledPlugins"].(map[string]any); !ok || len(plugins) == 0 {
		t.Fatal("vendor built-in plugins were not disabled")
	} else {
		for _, enabled := range plugins {
			if active, ok := enabled.(bool); !ok || active {
				t.Fatal("a plugin was enabled in the detached session")
			}
		}
	}

	profile := os.Getenv("CLAUDE_CONFIG_DIR")
	cwd, err := os.Getwd()
	if err != nil || !filepath.IsAbs(profile) || cwd == os.Getenv("HOME") {
		t.Fatalf("missing isolated working directory or selected profile: %v", err)
	}
	status := map[string]any{
		"effective": settings, "sources": []map[string]string{{"source": "flagSettings"}}, "served_settings_state": "ineligible",
		"applied": map[string]string{"model": model, "effort": "low", "apiProvider": "firstParty"},
	}
	empty := []string{}
	controls := map[string]any{
		"initialize": map[string]any{
			"capabilities": []string{"get_usage_detached_v1"}, "claude_code_version": version, "current_permission_mode": "dontAsk",
			"fast_mode_state": "off", "session_state": "idle", "work_in_flight": map[string]any{"busy": false, "background_tasks": 0, "session_crons": 0},
			"account": map[string]string{"email": "monitor@example.invalid", "apiProvider": "firstParty", "subscriptionType": "Claude Max"},
			"models":  []map[string]any{{"value": "haiku", "resolvedModel": model, "supportedEffortLevels": []string{"low"}}},
		},
		"get_settings": status,
		"mcp_status":   map[string]any{"mcpServers": empty},
		"get_usage":    map[string]any{"subscription_type": "max", "rate_limits_available": true, "rate_limits": nil},
		"reload_plugins": map[string]any{
			"commands": empty, "agents": empty, "plugins": empty, "mcpServers": empty, "error_count": 0, "held": false,
		},
	}
	order := []string{"initialize", "get_settings", "mcp_status", "get_usage", "reload_plugins", "get_settings"}
	nextControl, submitted := 0, false
	in := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	send := func(message map[string]any) {
		t.Helper()
		if err := out.Encode(message); err != nil {
			t.Fatal(err)
		}
	}
	for in.Scan() {
		var frame struct {
			Type    string `json:"type"`
			Request string `json:"request_id"`
			Control struct {
				Subtype     string `json:"subtype"`
				Skip        bool   `json:"skip_behaviors"`
				Hold        bool   `json:"hold_on_cache_impact"`
				PluginPaths []any  `json:"add_plugins"`
			} `json:"request"`
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal(in.Bytes(), &frame); err != nil {
			t.Fatal(err)
		}
		switch frame.Type {
		case "control_request":
			method := frame.Control.Subtype
			if nextControl >= len(order) || order[nextControl] != method || frame.Request == "" ||
				method == "get_usage" && !frame.Control.Skip ||
				method == "reload_plugins" && (!frame.Control.Hold || len(frame.Control.PluginPaths) != 0) {
				t.Fatalf("unexpected preflight control request %q at position %d", method, nextControl)
			}
			nextControl++
			send(map[string]any{"type": "control_response", "response": map[string]any{
				"request_id": frame.Request, "subtype": "success", "response": controls[method],
			}})
		case "user":
			if submitted || nextControl != len(order) || frame.Message.Role != "user" || frame.Message.Content != ops.UsageMonitorPrompt {
				t.Fatal("unexpected user frame in isolated quota check")
			}
			submitted = true
			log, err := os.OpenFile(filepath.Join(profile, "isolated-turns"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
			if err != nil {
				t.Fatal(err)
			}
			recordErr := json.NewEncoder(log).Encode(monitorClaudeFixtureTurn{version, model, frame.Message.Content, cwd})
			closeErr := log.Close()
			if recordErr != nil || closeErr != nil {
				t.Fatalf("record isolated turn: %v, %v", recordErr, closeErr)
			}
			const session = "00000000-0000-4000-8000-000000000003"
			send(map[string]any{
				"type": "system", "subtype": "init", "session_id": session, "cwd": cwd, "model": model,
				"claude_code_version": version, "permissionMode": "dontAsk", "apiKeySource": "none",
				"tools": empty, "mcp_servers": empty, "skills": empty, "plugins": empty,
			})
			send(map[string]any{
				"type": "assistant", "session_id": session, "parent_tool_use_id": nil,
				"message": map[string]any{"model": model, "content": []map[string]string{{"type": "text", "text": "OK"}}},
			})
			send(map[string]any{
				"type": "result", "subtype": "success", "session_id": session, "is_error": false, "num_turns": 1,
				"modelUsage": map[string]any{model: map[string]int{"inputTokens": 12, "outputTokens": 2}},
			})
		default:
			t.Fatalf("unexpected isolated CLI frame %q", frame.Type)
		}
	}
	if err := in.Err(); err != nil {
		t.Fatal(err)
	}
}
