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
		{"dev-green", "claude", "Anthropic", "CLAUDE_CONFIG_DIR", 0},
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
		if p.harness == "codex" {
			write(filepath.Join(dir, "auth.json"), `{"auth_mode":"chatgpt"}`, 0600)
			write(filepath.Join(dir, "account"), fmt.Sprintf(`{"id":2,"result":{"account":{"type":"chatgpt","accountId":"%s","planType":"pro"}}}`+"\n", p.session), 0600)
			write(filepath.Join(dir, "limits"), fmt.Sprintf(`{"id":3,"result":{"rateLimits":{"limitId":"codex","primary":{"usedPercent":%d,"windowDurationMins":300}}}}`+"\n", p.percent), 0600)
		} else {
			write(filepath.Join(dir, ".credentials.json"), "{}", 0600)
			write(filepath.Join(dir, "account"), fmt.Sprintf(`{"authMethod":"claude.ai","accountId":"%s","subscriptionType":"max"}`, p.session), 0600)
		}
		panes = append(panes, controllerPane{p.session, append(env, filepath.Join(processes, p.harness), "-c", `echo "$1"; while read -r line; do :; done`, "fixture", private)})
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
			if s.AccountID != id || s.Harness != p.harness || s.AuthMode != "subscription" || a.ID != id {
				continue
			}
			if p.harness == "claude" && a.Plan == "max" {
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
			t.Fatalf("wanted three profile-bound sessions and native accounts, got sessions=%+v accounts=%+v", sessions.Sessions, accounts.Accounts)
		}
		time.Sleep(150 * time.Millisecond)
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

	for i, p := range profiles {
		if p.harness != "claude" {
			continue
		}
		callback := exec.Command(binary, "worker", "config", "usage", "integrate", "_claude-export", "status-line", filepath.Join(dirs[i], "minion-usage.json"))
		callback.Env = append(c.env(c.panes[p.session]), "CLAUDE_CONFIG_DIR="+dirs[i])
		callback.Stdin = strings.NewReader(fmt.Sprintf(`{"session_id":"fixture-claude","model":{"id":"fixture"},"context_window":{"total_input_tokens":31,"total_output_tokens":12},"rate_limits":{"five_hour":{"used_percentage":37,"resets_at":%d}}}`, time.Now().Add(time.Hour).Unix()))
		if out, err := callback.CombinedOutput(); err != nil {
			t.Fatalf("status line: %v %s", err, out)
		}
		id := ops.UsageID("subscription", p.provider, p.session, "")
		eventually(t, "Claude quota attributed to isolated session", func() bool {
			for _, acct := range get("accounts").Accounts {
				if acct.ID == id && len(acct.Windows) == 1 && acct.Windows[0].UsedPercent != nil && *acct.Windows[0].UsedPercent == 37 {
					return true
				}
			}
			return false
		})
	}
}
