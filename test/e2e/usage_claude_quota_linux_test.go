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

// Detached quota is available to current Max and Ultra profiles without
// granting console access, running a turn or installing a status line.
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
if [ "$1" = --version ]; then echo "Claude Code 2.1.349"; exit; fi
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

	now := time.Now().UTC().Truncate(time.Second)
	fiveHourReset := now.Add(4 * time.Hour)
	type profileCase struct {
		name, initPlan, tier, status string
		configDir                    string
		weeklyOnly                   bool
		fiveHourPercent, weekPercent int
		initEmail, quotaPlan, plan   string
	}
	cases := []profileCase{
		{name: "mail", configDir: "profile", initPlan: "Claude Max", tier: "max_5x", status: "ready", plan: "max", fiveHourPercent: 0, weekPercent: 34},
		{name: "lab", initPlan: "Claude Max", tier: "max_5x", status: "ready", plan: "max", fiveHourPercent: 100, weekPercent: 35},
		{name: "legacy", configDir: "profile", initPlan: "Claude Max", tier: "max_5x", status: "unsupported"},
		{name: "ultra-one", configDir: ".claude", initPlan: "Claude Ultra", tier: "max_20x", status: "ready", plan: "ultra", weeklyOnly: true, weekPercent: 47},
		{name: "ultra-two", configDir: ".claude", initPlan: "Claude Ultra", tier: "max_20x", status: "ready", plan: "ultra", weeklyOnly: true, weekPercent: 68},
		{name: "different-login", configDir: "profile", initPlan: "Claude Ultra", tier: "max_20x", status: "account_changed", initEmail: "ultra-two@example.invalid"},
		{name: "different-init-plan", configDir: "profile", initPlan: "Claude Pro", tier: "max_20x", status: "account_changed"},
		{name: "different-quota-plan", configDir: "profile", initPlan: "Claude Ultra", tier: "max_20x", status: "account_changed", quotaPlan: "pro"},
	}
	var panes []controllerPane
	var homes, dirs []string
	for i, tc := range cases {
		home := t.TempDir()
		dir := filepath.Join(home, ".claude")
		env := []string{"env", "-i", "PATH=/usr/bin:/bin", "HOME=" + home}
		if tc.configDir != "" {
			dir = filepath.Join(home, tc.configDir)
			env = append(env, "CLAUDE_CONFIG_DIR="+dir)
		}
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		address := tc.name + "@example.invalid"
		write(filepath.Join(dir, ".credentials.json"), "{}", 0600)
		write(filepath.Join(dir, "account"), fmt.Sprintf(`{"authMethod":"claude.ai","loggedIn":true,"apiProvider":"firstParty","accountId":%q,"email":%q,"subscriptionType":"max","planTier":%q}`, tc.name, address, tc.tier), 0600)
		capabilities := `["get_usage_detached_v1"]`
		if tc.status == "unsupported" {
			capabilities = "[]"
		}
		initEmail := tc.initEmail
		if initEmail == "" {
			initEmail = address
		}
		write(filepath.Join(dir, "init"), fmt.Sprintf(`{"capabilities":%s,"account":{"email":%q,"apiProvider":"firstParty","subscriptionType":%q},"claude_code_version":"2.1.349"}`, capabilities, initEmail, tc.initPlan), 0600)
		quotaPlan := tc.quotaPlan
		if quotaPlan == "" {
			quotaPlan = "max"
		}
		fiveHour := ""
		if !tc.weeklyOnly {
			fiveHour = fmt.Sprintf(`"five_hour":{"utilization":%d,"resets_at":%q},`, tc.fiveHourPercent, fiveHourReset.Format(time.RFC3339))
		}
		weekReset := now.Add(time.Duration(72+i) * time.Hour)
		write(filepath.Join(dir, "limits"), fmt.Sprintf(`{"rate_limits_available":true,"subscription_type":%q,"behaviors":null,"session":{"total_cost_usd":0},"rate_limits":{%s"seven_day":{"utilization":%d,"resets_at":%q},"extra_usage":{"currency":"private-marker"}}}`,
			quotaPlan, fiveHour, tc.weekPercent, weekReset.Format(time.RFC3339)), 0600)
		homes = append(homes, home)
		dirs = append(dirs, dir)
		panes = append(panes, controllerPane{tc.name, append(env, filepath.Join(programs, "claude"), filepath.Join(programs, "foreground"))})
	}
	c := startControllerPanes(t, h, owner, "claude-native", "none", bin, profileWorkerBinary(t), false, panes)
	e.wid = c.wid
	on, ok := h.wsv.Registry().Get(c.wid)
	if !ok || !on.HasFeature(proto.FeatureClaudeQuotaV1) {
		t.Fatal("missing account quota capability")
	}
	deadline := time.Now().Add(50 * time.Second)
	results := make(map[string]ops.UsageAccountRow)
	for {
		code, body := h.do(http.MethodPost, ops.RESTPrefix+ops.OpUsageList, ops.UsageListArgs{WorkerID: c.wid, Section: "accounts"}, headers)
		var data ops.UsageListResult
		if code != 200 || json.Unmarshal([]byte(body), &data) != nil || strings.Contains(body, "private-marker") {
			t.Fatalf("invalid or unredacted account list, status %d", code)
		}
		for _, a := range data.Accounts {
			if a.Collector != nil {
				switch a.Collector.Status {
				case "ready", "unsupported", "account_changed", "unavailable", "rate_limited":
					results[a.ID] = a
				}
			}
		}
		if len(results) >= len(cases) {
			break
		}
		if time.Now().After(deadline) {
			t.Errorf("got %d of %d completed account checks", len(results), len(cases))
			break
		}
		time.Sleep(120 * time.Millisecond)
	}
	for i, tc := range cases {
		a, ok := results[ops.UsageID("subscription", "Anthropic", tc.name, "")]
		if !ok || a.NativeLabel != tc.name+"@example.invalid" || a.Provider != "Anthropic" || a.AuthMode != "subscription" {
			t.Errorf("%s did not retain its verified first-party subscription", tc.name)
		} else if a.Collector.Status != tc.status {
			t.Errorf("%s collector status = %s, want %s", tc.name, a.Collector.Status, tc.status)
		} else if tc.status == "ready" {
			if a.Plan != tc.plan {
				t.Errorf("%s account did not retain plan %s", tc.name, tc.plan)
			}
			assertClaudeDetachedWindows(t, tc.name, a, tc.weeklyOnly, tc.fiveHourPercent, tc.weekPercent, fiveHourReset, now.Add(time.Duration(72+i)*time.Hour))
		} else if len(a.Windows) != 0 || a.Source != "native-account" {
			t.Errorf("%s published a quota despite a refused native check", tc.name)
		}
		dir := dirs[i]
		got, err := os.ReadFile(filepath.Join(dir, "calls"))
		want := "init\n"
		if tc.status == "ready" || tc.quotaPlan != "" {
			want += "quota\n"
		}
		if err != nil || string(got) != want {
			t.Errorf("%s unexpected query count or type", tc.name)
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

func assertClaudeDetachedWindows(t *testing.T, name string, a ops.UsageAccountRow, weeklyOnly bool, fiveHour, weekly int, fiveHourReset, weekReset time.Time) {
	t.Helper()
	count := 2
	if weeklyOnly {
		count = 1
	}
	if a.Source != "claude-usage" || len(a.Windows) != count {
		t.Errorf("%s expected %d measured windows, got %d from %s", name, count, len(a.Windows), a.Source)
		return
	}
	check := func(w ops.UsageWindow, hours time.Duration, percent int, reset time.Time) {
		if w.Scope != "general" || w.Period != "rolling" || w.DurationMS == nil || *w.DurationMS != hours.Milliseconds() ||
			w.UsedPercent == nil || *w.UsedPercent != float64(percent) || w.ResetsAt == nil || *w.ResetsAt != reset.UnixMilli() {
			t.Errorf("%s did not return its exact %s quota window", name, hours)
		}
	}
	if !weeklyOnly {
		check(a.Windows[0], 5*time.Hour, fiveHour, fiveHourReset)
	}
	check(a.Windows[count-1], 7*24*time.Hour, weekly, weekReset)
}
