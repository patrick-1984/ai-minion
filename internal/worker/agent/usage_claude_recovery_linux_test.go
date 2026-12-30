//go:build linux && !android

package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestClaudeQuotaRecoversVerifiedProfileAfterRotation(t *testing.T) {
	exerciseClaudeRecovery(t, "rotation")
}

func TestActiveClaudeDiscoveryRechecksBookkeeping(t *testing.T) {
	exerciseClaudeRecovery(t, "discovery")
}

// Two profiles of one account: the reader that hangs, in its login check or
// in the query, costs its share of one lease and no more.
func TestClaudeQuotaReadsPastASlowProfile(t *testing.T) {
	for _, slow := range []string{"slow-login", "slow-query"} {
		t.Run(slow, func(t *testing.T) {
			exerciseClaudeRecovery(t, slow)
		})
	}
}

func exerciseClaudeRecovery(t *testing.T, scenario string) {
	t.Helper()
	home := t.TempDir()
	bin := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	write := func(dir, file, value string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(value), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(bin, "claude", `#!/bin/sh
set -eu
profile=${CLAUDE_CONFIG_DIR:-"$HOME/.claude"}
if [ "$1" = --version ]; then echo "Claude Code 2.1.349"; exit; fi
if [ "$1" = auth ] && [ "$2" = status ]; then
  [ -f "$profile/account" ] || { echo '{"loggedIn":false,"authMethod":"none"}'; exit 1; }
  if [ -f "$profile/rewrite" ]; then
    echo '{"startup":true}' > "$profile/.claude.tmp"
    /bin/mv "$profile/.claude.tmp" "$profile/.claude.json"
    /bin/rm "$profile/rewrite"
  fi
  [ ! -f "$profile/slow-login" ] || exec /bin/sleep 20
  echo auth >> "$profile/calls"
  exec /bin/cat "$profile/account"
fi
[ "$1" = -p ] || exit 20
while IFS= read -r line;do
 id=$(printf '%s' "$line" | /bin/sed -n 's/.*"request_id":"\([a-z0-9-]*\)".*/\1/p')
 case "$line" in
  *'"subtype":"initialize"'*)
    echo init >> "$profile/calls"
    if [ -f "$profile/rotate-on-init" ]; then
      echo '{"fixture":3}' > "$profile/auth.tmp"
      /bin/mv "$profile/auth.tmp" "$profile/.credentials.json"
      /bin/rm "$profile/rotate-on-init"
    fi
    reply=$(/bin/cat "$profile/init")
    ;;
  *'"get_usage"'*'"skip_behaviors":true'*|*'"skip_behaviors":true'*'"get_usage"'*)
    [ ! -f "$profile/slow-query" ] || exec /bin/sleep 20
    echo quota >> "$profile/calls"
    if [ -f "$profile/rotate" ]; then
      echo '{"fixture":2}' > "$profile/auth.tmp"
      /bin/mv "$profile/auth.tmp" "$profile/.credentials.json"
      /bin/rm "$profile/rotate"
    fi
    reply=$(/bin/cat "$profile/limits")
    ;;
  *) echo unexpected >> "$profile/calls";exit 23;;
 esac
 printf '{"type":"control_response","response":{"request_id":"%s","subtype":"success","response":%s}}\n' "$id" "$reply"
done
`, 0700)
	var profiles []ClaudeUsageProfile
	var ids []string
	reset := time.Now().Add(4 * time.Hour).UTC().Format(time.RFC3339)
	limits := func(value int) string {
		return fmt.Sprintf(`{"rate_limits_available":true,"subscription_type":"max","rate_limits":{"seven_day":{"utilization":%d,"resets_at":%q}}}`, value, reset)
	}
	names := []string{"recovering", "unaffected"}
	if strings.HasPrefix(scenario, "slow-") {
		names[1] = names[0]
	}
	for i, name := range names {
		h := t.TempDir()
		dir := filepath.Join(h, ".claude")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		profile := ClaudeUsageProfile{Dir: dir, processHome: h}
		metadata := dir
		if i == 1 {
			profile.Home = h
			metadata = h
		}
		profiles = append(profiles, profile)
		ids = append(ids, ops.UsageID("subscription", "Anthropic", name, ""))
		write(dir, ".credentials.json", `{"fixture":1}`, 0600)
		write(metadata, ".claude.json", "{}", 0600)
		write(dir, "account", fmt.Sprintf(`{"authMethod":"claude.ai","loggedIn":true,"apiProvider":"firstParty","accountId":%q,"email":%q,"subscriptionType":"max","planTier":"max_20x"}`, name, name+"@example.invalid"), 0600)
		write(dir, "init", fmt.Sprintf(`{"capabilities":["get_usage_detached_v1"],"account":{"email":%q,"apiProvider":"firstParty","subscriptionType":"Claude Ultra"}}`, name+"@example.invalid"), 0600)
		write(dir, "limits", limits(12+i*25), 0600)
	}
	write(profiles[0].Dir, "limits", `{"rate_limits_available":true,"subscription_type":"max","rate_limits":null}`, 0600)
	cache := &usageInventoryCache{
		activeProfiles: func(context.Context) ([]ClaudeUsageProfile, []codexUsageProfile) { return profiles, nil },
	}
	const grant = "fixture"
	scan := func(fresh bool, expect int) {
		t.Helper()
		got, err := cache.get(t.Context(), grant, fresh)
		if err != nil || len(got.Accounts) != expect {
			t.Fatalf("inventory accounts=%d want=%d, error=%v", len(got.Accounts), expect, err)
		}
		for _, account := range got.Accounts {
			if account.Source != "claude-account" || account.Plan != "ultra" {
				t.Fatalf("wrong inventory %s %s", account.Source, account.Plan)
			}
		}
	}
	quota := func(which, expect int) {
		t.Helper()
		got, err := cache.claudeLimits(t.Context(), grant, ids[which])
		if expect < 0 {
			var failure nativeFailure
			if !errors.As(err, &failure) || failure.status != "unavailable" || got.ID != "" || len(got.Windows) != 0 {
				t.Fatalf("profile %d got measurement or wrong refusal: %v", which, err)
			}
			return
		}
		if err != nil || got.ID != ids[which] || len(got.Windows) != 1 || got.Windows[0].UsedPercent == nil || *got.Windows[0].UsedPercent != float64(expect) {
			t.Fatalf("profile %d lacks exact weekly quota %d: %v", which, expect, err)
		}
	}
	if names[0] == names[1] {
		scan(false, 1)
		write(profiles[0].Dir, scenario, "yes", 0600)
		lease := func() error {
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			got, err := cache.claudeLimits(ctx, grant, ids[0])
			if err == nil && (len(got.Windows) != 1 || *got.Windows[0].UsedPercent != 37) {
				t.Fatalf("quota of the wrong profile: %+v", got.Windows)
			}
			return err
		}
		if err := lease(); err != nil && scenario == "slow-login" {
			t.Fatalf("a hanging login check took the whole lease: %v", err)
		}
		// The next lease begins with the reader that is not known to hang.
		if cache.claudeReader[ids[0]] != profiles[1].Dir {
			t.Fatal("the next lease would begin with the hanging profile again")
		}
		if err := lease(); err != nil {
			t.Fatalf("second lease: %v", err)
		}
		return
	}
	if scenario == "discovery" {
		write(profiles[0].Dir, "rewrite", "yes", 0600)
		write(profiles[0].Dir, "limits", limits(12), 0600)
		scan(false, 2)
		quota(0, 12)
		quota(1, 37)
		return
	}
	scan(false, 2)
	quota(0, -1) // Login is confirmed while the provider returns no usable windows.
	quota(1, 37)
	write(profiles[0].Dir, "limits", limits(12), 0600)
	quota(0, 12) // A provider-only recovery has no Worker quota backoff.
	write(profiles[0].Dir, "rotate", "yes", 0600)
	quota(0, -1) // A measured answer cannot survive its credential generation.
	quota(0, 12) // The next lease can prove the stable, still-matching account.
	quota(1, 37)
	if !cache.identityChanged(grant) {
		t.Fatal("account-specific recovery skipped independent inventory re-attestation")
	}
	calls := func() string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(profiles[0].Dir, "calls"))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	beforeInit := calls()
	write(profiles[0].Dir, "rotate-on-init", "yes", 0600)
	quota(0, -1)
	if got := strings.TrimPrefix(calls(), beforeInit); got != "auth\ninit\n" {
		t.Fatalf("generation change during initialization reached quota: %q", got)
	}
	quota(0, 12)
	write(profiles[0].Dir, "account", `{"authMethod":"claude.ai","loggedIn":true,"apiProvider":"firstParty","accountId":"replacement","email":"replacement@example.invalid","subscriptionType":"max","planTier":"max_20x"}`, 0600)
	got, err := cache.claudeLimits(t.Context(), grant, ids[0])
	var failure nativeFailure
	if !errors.As(err, &failure) || failure.status != "account_changed" || got.ID != "" {
		t.Fatalf("replacement received quota or wrong refusal: %v", err)
	}
	quota(1, 37)
}
