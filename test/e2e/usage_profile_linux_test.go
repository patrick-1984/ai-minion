//go:build e2e && linux

package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// MINION_E2E_WORKER_BINARY lets the release gate run this case against the
// executable extracted from the candidate archive.
func profileWorkerBinary(t *testing.T) string {
	t.Helper()
	p := os.Getenv("MINION_E2E_WORKER_BINARY")
	if p == "" {
		return minionBinary(t)
	}
	info, err := os.Stat(p)
	if !filepath.IsAbs(p) || err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		t.Fatal("MINION_E2E_WORKER_BINARY must be an absolute path to an executable file")
	}
	return p
}

func TestLinuxIsolatedProfileUsage(t *testing.T) {
	h := startShareHub(t)
	e := &shareE2E{t: t, ph: h}
	owner, headers := e.user("profile-owner")
	bin, processes := t.TempDir(), t.TempDir()
	write := func(path, contents string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), mode); err != nil {
			t.Fatal(err)
		}
	}
	// The interactive panes and the version/account commands that the Worker
	// can launch are separate fixtures. No provider client is on its PATH.
	for _, name := range []string{"claude", "codex"} {
		if err := os.Symlink("/bin/sh", filepath.Join(processes, name)); err != nil {
			t.Fatal(err)
		}
	}
	holdPane := filepath.Join(processes, "hold-pane")
	write(holdPane, `echo "$1"; while read -r line; do :; done`+"\n", 0600)
	claudePane := filepath.Join(processes, "claude-pane")
	write(claudePane, `echo "$1"
while [ ! -f "$2" ]; do sleep 0.05; done
/bin/sh "$2"
while read -r line; do :; done
`, 0600)
	write(filepath.Join(bin, "codex"), `#!/bin/sh
if [ "$1" = --version ]; then echo 'codex-cli 0.171.0'; exit; fi
[ "$1" = app-server ] || exit 1
profile=${CODEX_HOME:-$HOME/.codex}
while IFS= read -r line; do
 case "$line" in
  *'"method":"initialize"'*) echo '{"id":1,"result":{}}';;
  *'"method":"account/read"'*) if [ -f "$profile/account" ]; then cat "$profile/account"; else echo '{"id":2,"result":{"account":null}}'; fi;;
  *'"method":"account/rateLimits/read"'*) cat "$profile/limits";;
 esac
done
`, 0700)
	write(filepath.Join(bin, "claude"), `#!/bin/sh
if [ "$1" = --version ]; then echo 'Claude Code 2.0.0'; exit; fi
[ "$1" = auth ] && [ "$2" = status ] || exit 1
profile=${CLAUDE_CONFIG_DIR:-$HOME/.claude}
if [ -f "$profile/account" ]; then cat "$profile/account"; else echo '{"authMethod":"none"}'; fi
`, 0700)

	profiles := []struct {
		session, harness, provider, override string
		percent                              int
	}{
		{"dev-red", "codex", "OpenAI", "CODEX_HOME", 17},
		{"dev-blue", "codex", "OpenAI", "", 63}, // use the pane's HOME
		{"dev-green", "claude", "Anthropic", "CLAUDE_CONFIG_DIR", 37},
		{"dev-amber", "claude", "Anthropic", "", 53},
	}
	const private = "private-fixture-canary"
	var panes []controllerPane
	var dirs []string
	unchanged := map[string]string{}
	for _, p := range profiles {
		home := t.TempDir()
		dir := filepath.Join(home, "."+p.harness)
		env := []string{"env", "-i", "PATH=/usr/bin:/bin", "HOME=" + home}
		if p.override != "" {
			dir = filepath.Join(home, "custom")
			env = append(env, p.override+"="+dir)
		}
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, dir)
		for name, content := range map[string]string{"hooks.json": `{"hooks":{}}`, "settings.json": `{"env":{"TEST":"preserve"}}`} {
			path := filepath.Join(dir, name)
			write(path, content, 0600)
			unchanged[path] = content
		}
		providerEmail := p.session + "@provider.example.invalid"
		if p.harness == "codex" {
			write(filepath.Join(dir, "auth.json"), `{"auth_mode":"chatgpt"}`, 0600)
			write(filepath.Join(dir, "account"), fmt.Sprintf(`{"id":2,"result":{"account":{"type":"chatgpt","accountId":%q,"email":%q,"planType":"pro"}}}`+"\n", p.session, providerEmail), 0600)
			write(filepath.Join(dir, "limits"), fmt.Sprintf(`{"id":3,"result":{"rateLimits":{"limitId":"codex","primary":{"usedPercent":%d,"windowDurationMins":300}}}}`+"\n", p.percent), 0600)
		} else {
			write(filepath.Join(dir, ".credentials.json"), "{}", 0600)
			write(filepath.Join(dir, "account"), fmt.Sprintf(`{"authMethod":"claude.ai","accountId":%q,"email":%q,"subscriptionType":"max"}`, p.session, providerEmail), 0600)
		}
		argv := append(env, filepath.Join(processes, p.harness))
		if p.harness == "claude" {
			argv = append(argv, claudePane, private, filepath.Join(dir, "fixture-callback"))
		} else {
			argv = append(argv, holdPane, private)
		}
		panes = append(panes, controllerPane{p.session, argv})
	}
	binary := profileWorkerBinary(t)
	c := startControllerPanes(t, h, owner, "isolated-usage", "none", bin, binary, false, panes)
	e.wid = c.wid
	get := func(section string) ops.UsageListResult {
		t.Helper()
		code, body := h.do("POST", "/api/v1/ops/"+ops.OpUsageList, map[string]any{"section": section, "worker_id": c.wid}, headers)
		var r ops.UsageListResult
		if code != 200 || json.Unmarshal([]byte(body), &r) != nil {
			t.Fatalf("usage %s: HTTP %d: %s", section, code, body)
		}
		if strings.Contains(body, private) {
			t.Fatalf("console content in usage %s", section)
		}
		for _, d := range dirs {
			if strings.Contains(body, d) {
				t.Fatalf("profile path in usage %s", section)
			}
		}
		return r
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		sessions, accounts := get("sessions"), get("accounts")
		sessionsByName := map[string]ops.UsageSessionRow{}
		for _, s := range sessions.Sessions {
			sessionsByName[s.Name] = s
		}
		accountsByID := map[string]ops.UsageAccountRow{}
		for _, a := range accounts.Accounts {
			accountsByID[a.ID] = a
		}
		matches := 0
		for _, p := range profiles {
			id := ops.UsageID("subscription", p.provider, p.session, "")
			s, a := sessionsByName[p.session], accountsByID[id]
			providerEmail := p.session + "@provider.example.invalid"
			if s.AccountID != id || s.Harness != p.harness || s.AuthMode != "subscription" || a.ID != id ||
				s.NativeLabel != providerEmail || a.NativeLabel != providerEmail {
				continue
			}
			if p.harness == "claude" && a.Plan == "max" && len(a.Windows) == 0 {
				matches++
			}
			if p.harness == "codex" && a.Plan == "pro" && len(a.Windows) == 1 {
				if used := a.Windows[0].UsedPercent; used != nil && *used == float64(p.percent) {
					matches++
				}
			}
		}
		if matches == len(profiles) && len(sessions.Sessions) == matches && len(accounts.Accounts) == matches {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("wanted each fixture profile with native discovery and its available quota, got sessions=%+v accounts=%+v", sessions.Sessions, accounts.Accounts)
		}
		time.Sleep(150 * time.Millisecond)
	}
	aliasAccount := ops.UsageID("subscription", "OpenAI", "dev-red", "")
	alias := "My local account alias"
	// The label of an older client was private: it never becomes the name
	// that everyone sees.
	// After the name is set, a label that repeats it is accepted and changes nothing.
	for _, step := range []struct {
		field string
		want  int
	}{{"label", 400}, {"description", 200}, {"label", 200}} {
		if status, _ := h.do("POST", "/api/v1/ops/"+ops.OpUsageAccountSet,
			map[string]any{"account_id": aliasAccount, step.field: alias}, headers); status != step.want {
			t.Fatalf("account name sent as %s returned %d, want %d", step.field, status, step.want)
		}
	}
	var aliasVerified, sessionVerified bool
	for _, a := range get("accounts").Accounts {
		if a.ID == aliasAccount {
			aliasVerified = a.Alias == alias && a.NativeLabel == "dev-red@provider.example.invalid"
		}
	}
	for _, row := range get("sessions").Sessions {
		if row.Name == "dev-red" {
			sessionVerified = row.NativeLabel == "dev-red@provider.example.invalid"
		}
	}
	if !aliasVerified || !sessionVerified {
		t.Fatal("account preferences replaced a native provider label")
	}

	cmd := exec.Command(binary, "worker", "config", "usage", "--json", "--state-dir", c.stateDir)
	cmd.Env = c.env("")
	out, err := cmd.Output()
	var enrollment struct {
		Accepted, Enabled bool
		Source            string
	}
	if err != nil || json.Unmarshal(out, &enrollment) != nil || enrollment.Accepted || !enrollment.Enabled || enrollment.Source != "default_on" {
		t.Fatalf("expected default_on enrollment: %s, %v", out, err)
	}
	code, body := h.do("POST", "/api/v1/ops/"+ops.OpSessionsList, map[string]any{"worker_id": c.wid}, headers)
	if code != 200 {
		t.Fatalf("sessions_list: %d %s", code, body)
	}
	for _, p := range profiles {
		if strings.Contains(body, p.session) {
			t.Fatalf("ordinary listing exposed %s", p.session)
		}
		if code, b := e.read(headers, ops.OpSessionCapture, p.session); code != 403 || strings.Contains(b, private) {
			t.Fatalf("unshared capture: %d %s", code, b)
		}
	}
	for path, want := range unchanged {
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Fatalf("default monitoring edited %s", path)
		}
	}

	// Authorize integrations once while the Worker is running. It should
	// find the same profiles on its next pass without a Worker restart.
	cmd = exec.Command(binary, "worker", "config", "usage", "--accept", "--state-dir", c.stateDir)
	cmd.Env = c.env("")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("accept: %v %s", err, out)
	}
	deadline = time.Now().Add(45 * time.Second)
	for i, p := range profiles {
		file, marker, keep := "hooks.json", "_codex-export", "hooks"
		if p.harness == "claude" {
			file, marker, keep = "settings.json", "_claude-export", "preserve"
		}
		for {
			raw, err := os.ReadFile(filepath.Join(dirs[i], file))
			if err == nil && json.Valid(raw) && strings.Contains(string(raw), marker) && strings.Contains(string(raw), keep) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("missing automatic integration in %s", p.session)
			}
			time.Sleep(250 * time.Millisecond)
		}
		if code, _ := e.read(headers, ops.OpSessionCapture, p.session); code != 403 {
			t.Fatalf("capture after acceptance: %d", code)
		}
	}

	// Publish both status-line samples from children of the actual private
	// Claude pane. The exporter can then attest its parent and retain the
	// measured windows through the empty redraw.
	shellWord := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'" }
	wantQuota := map[string]float64{}
	redraws := 0
	for i, p := range profiles {
		if p.harness != "claude" {
			continue
		}
		dir := dirs[i]
		bound := false
		for _, session := range get("sessions").Sessions {
			if session.Name == p.session {
				bound = session.MonitorBinding != ""
			}
		}
		first, redraw, done := filepath.Join(dir, "first.json"), filepath.Join(dir, "redraw.json"), filepath.Join(dir, "fixture-done")
		write(first, fmt.Sprintf(`{"session_id":%q,"model":{"id":"fixture"},"cost":{"total_api_duration_ms":50},"rate_limits":{"five_hour":{"used_percentage":%d,"resets_at":%d}}}`,
			"fixture-"+p.session, p.percent, time.Now().Add(time.Hour).Unix()), 0600)
		write(redraw, fmt.Sprintf(`{"session_id":%q,"model":{"id":"fixture"},"cost":{"total_api_duration_ms":50}}`, "fixture-"+p.session), 0600)
		args := []string{"env", "XDG_RUNTIME_DIR=" + c.rt, "TMUX_PANE=" + c.panes[p.session], "TMUX=" + c.tmux[c.panes[p.session]],
			binary, "worker", "config", "usage", "integrate", "_claude-export", "status-line", filepath.Join(dir, "minion-usage.json")}
		for i, arg := range args {
			args[i] = shellWord(arg)
		}
		callback := strings.Join(args, " ")
		script := "set -eu\n" + callback + " < " + shellWord(first) + "\n"
		if bound {
			script += callback + " < " + shellWord(redraw) + "\n"
			redraws++
		}
		script += "touch " + shellWord(done) + "\n"
		queue := filepath.Join(dir, "fixture-callback")
		write(queue+".tmp", script, 0600)
		if err := os.Rename(queue+".tmp", queue); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "private Claude status line callbacks", func() bool {
			_, err := os.Stat(done)
			return err == nil
		})
		wantQuota[ops.UsageID("subscription", p.provider, p.session, "")] = float64(p.percent)
	}

	if online, ok := h.wsv.Registry().Get(c.wid); ok && online.HasFeature(proto.FeatureUsageMonitorV1) && redraws != len(wantQuota) {
		t.Fatal("the capable Worker did not attest every fixture Claude pane for the redraw")
	}

	// Ask the connected Worker directly after those redraws. A Hub history
	// row must not hide a missing fresh Worker report.
	code, body = h.do("POST", "/api/v1/ops/"+ops.OpWorkerUsage, ops.WorkerUsageArgs{WorkerID: c.wid}, headers)
	var latest ops.UsageReport
	if code != 200 || json.Unmarshal([]byte(body), &latest) != nil {
		t.Fatalf("read direct Worker observation HTTP %d", code)
	}
	for account, percent := range wantQuota {
		found := false
		for _, acct := range latest.Accounts {
			if acct.ID == account && len(acct.Windows) == 1 && acct.Windows[0].UsedPercent != nil &&
				*acct.Windows[0].UsedPercent == percent {
				found = true
			}
		}
		if !found {
			t.Fatal("the isolated Claude profile lost its first measured quota after the redraw")
		}
	}
	t.Logf("%d Claude profiles reported their quota after %d scoped redraws", len(wantQuota), redraws)
}
