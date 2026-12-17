//go:build e2e && linux

package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The Worker can see two signed-in Claude profiles without a console grant,
// an installed status line, a previous turn or an accepted profile edit.
// A third, older CLI can still expose a login but must never receive work.
func TestLinuxClaudeDetachedQuotaWithoutConsoleOrTurn(t *testing.T) {
	h := startShareHub(t)
	e := &shareE2E{t: t, ph: h}
	owner, headers := e.user("native-quota")
	bin, programs := t.TempDir(), t.TempDir()
	write := func(path, text string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/bin/sh", filepath.Join(programs, "claude")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(programs, "foreground"), "while read -r line; do echo unexpected > \"$HOME/unexpected\"; done\n", 0600)
	write(filepath.Join(bin, "claude"), `#!/bin/sh
set -eu
profile=${CLAUDE_CONFIG_DIR:-"$HOME/.claude"}
if [ "$1" = --version ]; then echo "Claude Code 2.1.351"; exit; fi
if [ "$1" = auth ] && [ "$2" = status ]; then
 if [ -f "$profile/account" ]; then cat "$profile/account"; else echo '{"authMethod":"none","loggedIn":false}'; fi
 exit
fi
[ "$1" = -p ] || exit 20
[ -f "$profile/account" ] || exit 21
[ -z "${ANTHROPIC_API_KEY:-}${ANTHROPIC_AUTH_TOKEN:-}${CLAUDE_CODE_OAUTH_TOKEN:-}" ] || exit 22
while IFS= read -r line;do
 id=$(printf '%s' "$line" | sed -n 's/.*"request_id":"\([a-z0-9-]*\)".*/\1/p')
 case "$line" in
  *'"subtype":"initialize"'*) echo init >> "$profile/calls"; reply=$(cat "$profile/init");;
  *'"skip_behaviors":true'*'"subtype":"get_usage"'*|*'"subtype":"get_usage"'*'"skip_behaviors":true'*) echo quota >> "$profile/calls"; reply=$(cat "$profile/limits");;
  *) echo unexpected >> "$profile/calls";exit 23;;
 esac
 printf '{"type":"control_response","response":{"request_id":"%s","subtype":"success","response":%s}}\n' "$id" "$reply"
done
`, 0700)

	var panes []controllerPane
	var homes, dirs []string
	for i, name := range []string{"mail", "lab", "legacy"} {
		home := t.TempDir()
		dir := filepath.Join(home, ".claude")
		env := []string{"env", "-i", "PATH=/usr/bin:/bin", "HOME=" + home}
		if i != 1 {
			dir = filepath.Join(home, "profile")
			env = append(env, "CLAUDE_CONFIG_DIR="+dir)
		}
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		address := name + "@example.invalid"
		write(filepath.Join(dir, ".credentials.json"), "{}", 0600)
		write(filepath.Join(dir, "account"), fmt.Sprintf(`{"authMethod":"claude.ai","loggedIn":true,"apiProvider":"firstParty","accountId":%q,"email":%q,"subscriptionType":"max"}`, name, address), 0600)
		capabilities := `["get_usage_detached_v1"]`
		if name == "legacy" {
			capabilities = "[]"
		}
		write(filepath.Join(dir, "init"), fmt.Sprintf(`{"capabilities":%s,"account":{"email":%q,"apiProvider":"firstParty","subscriptionType":"Claude Max"},"claude_code_version":"2.1.351"}`, capabilities, address), 0600)
		write(filepath.Join(dir, "limits"), fmt.Sprintf(`{"rate_limits_available":true,"subscription_type":"max","behaviors":null,"session":{"total_cost_usd":0},"rate_limits":{"five_hour":{"utilization":%d,"resets_at":%q},"seven_day":{"utilization":%d,"resets_at":%q},"extra_usage":{"currency":"private-marker"}}}`,
			100*i, time.Now().Add(4*time.Hour).UTC().Format(time.RFC3339), 34+i, time.Now().Add(72*time.Hour).UTC().Format(time.RFC3339)), 0600)
		homes = append(homes, home)
		dirs = append(dirs, dir)
		panes = append(panes, controllerPane{name, append(env, filepath.Join(programs, "claude"), filepath.Join(programs, "foreground"))})
	}
	c := startControllerPanes(t, h, owner, "claude-native", "none", bin, profileWorkerBinary(t), false, panes)
	e.wid = c.wid
	on, ok := h.wsv.Registry().Get(c.wid)
	if !ok || !on.HasFeature(proto.FeatureClaudeQuotaV1) {
		t.Fatal("missing account quota capability")
	}
	deadline := time.Now().Add(39 * time.Second)
	for {
		code, body := h.do(http.MethodPost, ops.RESTPrefix+ops.OpUsageList, ops.UsageListArgs{WorkerID: c.wid, Section: "accounts"}, headers)
		var data ops.UsageListResult
		if code != 200 || json.Unmarshal([]byte(body), &data) != nil || strings.Contains(body, "private-marker") {
			t.Fatalf("invalid or unredacted account list, status %d", code)
		}
		count := 0
		for i, name := range []string{"mail", "lab", "legacy"} {
			for _, a := range data.Accounts {
				if a.ID != ops.UsageID("subscription", "Anthropic", name, "") || a.NativeLabel != name+"@example.invalid" || a.Collector == nil {
					continue
				}
				if name == "legacy" {
					if len(a.Windows) != 0 || a.Source != "native-account" {
						t.Fatal("old client fabricated limits")
					}
					if a.Collector.Status == "unsupported" {
						count++
					}
				} else if a.Source == "claude-usage" && len(a.Windows) == 2 && a.Windows[0].UsedPercent != nil && *a.Windows[0].UsedPercent == float64(100*i) &&
					a.Windows[1].UsedPercent != nil && *a.Windows[1].UsedPercent == float64(34+i) && a.Collector.Status == "ready" {
					count++
				}
			}
		}
		if count == 3 {
			break
		}
		if time.Now().After(deadline) {
			for _, a := range data.Accounts {
				status := "none"
				if a.Collector != nil {
					status = a.Collector.Status
				}
				t.Logf("source=%s, count=%d, status=%s", a.Source, len(a.Windows), status)
			}
			t.Fatalf("got %d of 3 independently checked accounts", count)
		}
		time.Sleep(120 * time.Millisecond)
	}
	for i, dir := range dirs {
		got, err := os.ReadFile(filepath.Join(dir, "calls"))
		want := "init\nquota\n"
		if i == 2 {
			want = "init\n"
		}
		if err != nil || string(got) != want {
			t.Errorf("profile %d unexpected query count or type", i)
		}
		for _, file := range []string{filepath.Join(dir, "settings.json"), filepath.Join(homes[i], "unexpected")} {
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Error("account read edited a profile or sent terminal input")
			}
		}
		if code, _ := e.read(headers, ops.OpSessionCapture, panes[i].name); code != 403 {
			t.Fatalf("unshared console disclosure HTTP %d", code)
		}
	}
}
