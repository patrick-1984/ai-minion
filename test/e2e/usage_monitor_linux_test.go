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
	paint := func(input string) {
		fmt.Printf("\x1b[2J\x1b[H%s\r\n❯ %s\r\n%s\r\n  ? for shortcuts\x1b[10;1Hfixture-private-monitor-console\x1b[2;%dH", glyphs, input, glyphs, 3+len(input))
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
	t.Run("shared", func(t *testing.T) { checkStaleClaude(t, false) })
	t.Run("private", func(t *testing.T) { checkStaleClaude(t, true) })
}
func checkStaleClaude(t *testing.T, private bool) {
	h := startShareHub(t)
	e := &shareE2E{t: t, ph: h}
	owner, headers := e.user("stale-monitor-owner")
	const session = "stale-claude"
	home, profile, bin := t.TempDir(), t.TempDir(), t.TempDir()
	input, ready := filepath.Join(home, "submitted"), filepath.Join(home, "ready")
	for name, value := range map[string]string{
		".credentials.json": "{}",
		"settings.json":     `{"statusLine":{"command":"minion _claude-export"}}`,
		"account":           `{"loggedIn":true,"authMethod":"claude.ai","accountId":"fixture-stale-claude","email":"monitor@example.invalid","subscriptionType":"max"}`,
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
	process := filepath.Join(t.TempDir(), "claude")
	if err := os.Symlink(exe, process); err != nil {
		t.Fatal(err)
	}
	pane := controllerPane{session, []string{
		"env", "-i", "PATH=/usr/bin:/bin", "HOME=" + home, "CLAUDE_CONFIG_DIR=" + profile,
		"MINION_E2E_MONITOR_PANE_READY=" + ready, "MINION_E2E_MONITOR_PANE_INPUT=" + input,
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
		t.Skip("private monitor input requires tmux 3.1 or later")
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
	var row ops.UsageSessionRow
	account := ops.UsageID("subscription", "Anthropic", "fixture-stale-claude", "")
	deadline := time.Now().Add(20 * time.Second)
	for {
		out := get()
		if len(out.Sessions) == 1 && out.Sessions[0].Name == session && out.Sessions[0].AccountID == account &&
			out.Sessions[0].MonitorBinding != "" && out.Sessions[0].StartedAt != nil && out.Sessions[0].StoppedAt == nil {
			row = out.Sessions[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing live Claude selection: %+v", out.Sessions)
		}
		time.Sleep(100 * time.Millisecond)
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
	deadline = time.Now().Add(20 * time.Second)
	for {
		out := get()
		if len(out.Monitors) == 1 {
			m := out.Monitors[0]
			if m.Status != "pending" && m.Status != "checking" {
				if legacy {
					got, _ := os.ReadFile(input)
					if m.Status != "terminal_upgrade" || m.LastPrompt != 0 || len(got) != 0 {
						t.Fatalf("older tmux did not stay passive: %+v", m)
					}
					return
				}
				if m.Status != "awaiting" || m.LastCheck < markedAt || m.LastPrompt < markedAt || m.LastEvidence != stale || m.LoginRequired {
					captureStatus, screen := e.read(headers, ops.OpSessionCapture, session)
					got, _ := os.ReadFile(input)
					t.Fatalf("expected one delivered prompt against the stale reading: %+v; submitted %q; capture HTTP %d: %s", m, got, captureStatus, screen)
				}
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("stale monitor did not reach a disposition: %+v", out.Monitors)
		}
		time.Sleep(100 * time.Millisecond)
	}
	deadline = time.Now().Add(2 * time.Second)
	for {
		got, err := os.ReadFile(input)
		if string(got) == ops.UsageMonitorPrompt+"\n" && err == nil {
			if private {
				if code, _ := e.read(headers, ops.OpSessionCapture, session); code != 403 {
					t.Fatalf("private refresh changed console permission: %d", code)
				}
			}
			break
		}
		if (err != nil && !errors.Is(err, fs.ErrNotExist)) || len(got) != 0 || time.Now().After(deadline) {
			t.Fatalf("synthetic Claude received %q: %v", got, err)
		}
		time.Sleep(25 * time.Millisecond)
	}
}
