//go:build unix

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

func usageInventoryFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	oldManaged := ClaudeManagedSettingsFile
	ClaudeManagedSettingsFile = filepath.Join(dir, "managed-settings.json")
	t.Cleanup(func() { ClaudeManagedSettingsFile = oldManaged })
	oldIssue := ClaudeExporterIssue()
	SetClaudeExporterIssue("")
	t.Cleanup(func() { SetClaudeExporterIssue(oldIssue) })
	return dir
}

func writeUsageClaudeVersion(t *testing.T, dir, version string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho "+version+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestUsageIsolatedAccountsAndTargetedLimits(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux process profile attribution")
	}
	bin := usageInventoryFixture(t)
	write := func(path, body string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(bin, "codex"), `#!/bin/sh
if [ "$1" = --version ]; then printf 'codex-cli 0.171.0\n'; exit; fi
[ "$1" = app-server ] || exit 1
if [ -n "$OPENAI_API_KEY$CODEX_API_KEY$OPENAI_BASE_URL" ]; then
    account='{"type":"apiKey"}'
else
    IFS= read -r email < "$CODEX_HOME/fixture-identity" || exit 1
    account=$(printf '{"type":"chatgpt","email":"%s","planType":"pro"}' "$email")
fi
while IFS= read -r line; do
    case "$line" in
        *'"method":"initialize"'*) printf '{"id":1,"result":{}}\n';;
        *'"method":"account/read"'*) printf '{"id":2,"result":{"account":%s}}\n' "$account";;
        *'"method":"account/rateLimits/read"'*)
            printf 'read\n' >> "$CODEX_HOME/fixture-quota"
            printf '{"id":3,"result":{"rateLimits":{"primary":{"usedPercent":23}}}}\n';;
        *'"method":"initialized"'*) ;;
        *) exit 1;;
    esac
done
`, 0o700)
	write(filepath.Join(bin, "claude"), `#!/bin/sh
if [ "$1" = --version ]; then printf '2.1.0\n'; exit; fi
[ "$1/$2" = auth/status ] || exit 1
[ -z "$ANTHROPIC_API_KEY" ] || exit 1
profile=${CLAUDE_CONFIG_DIR:-$HOME/.claude}
if IFS= read -r email < "$profile/fixture-identity"; then
    printf '{"authMethod":"claude.ai","email":"%s","subscriptionType":"max"}\n' "$email"
else
    printf '{"authMethod":"none"}\n'
fi
`, 0o700)
	makeProfile := func(dir, email string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(dir, "fixture-identity"), email+"\n", 0o600)
	}
	proHome, maxHome := t.TempDir(), t.TempDir()
	pro := filepath.Join(proHome, ".codex")
	max := filepath.Join(maxHome, ".codex")
	duplicate := filepath.Join(maxHome, "duplicate-codex")
	claude := filepath.Join(maxHome, ".claude")
	makeProfile(pro, "pro@example.invalid")
	makeProfile(max, "max@example.invalid")
	makeProfile(duplicate, "max@example.invalid")
	makeProfile(claude, "claude@example.invalid")
	for _, profile := range []string{pro, max, duplicate} {
		write(filepath.Join(profile, "auth.json"), `{"auth_mode":"chatgpt"}`, 0o600)
	}
	write(filepath.Join(claude, ".credentials.json"), `{}`, 0o600)
	write(filepath.Join(maxHome, ".claude.json"), `{}`, 0o600)
	t.Setenv("CODEX_HOME", bin)
	t.Setenv("OPENAI_API_KEY", "synthetic-worker-key")
	t.Setenv("CODEX_API_KEY", "synthetic-worker-key")
	t.Setenv("OPENAI_BASE_URL", "https://example.invalid")
	t.Setenv("ANTHROPIC_API_KEY", "synthetic-worker-key")
	cache := usageInventoryCache{activeProfiles: func(context.Context) ([]ClaudeUsageProfile, []codexUsageProfile) {
		return []ClaudeUsageProfile{{Dir: claude, Home: maxHome, processHome: maxHome}}, []codexUsageProfile{{dir: pro, home: proHome}, {dir: max, home: maxHome}, {dir: duplicate, home: maxHome}}
	}}
	const grant = "synthetic-grant"
	report, err := cache.get(t.Context(), grant, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Accounts) != 3 || report.Inventory[0].AuthMode != "subscription" || report.Inventory[1].AuthMode != "mixed" || report.Inventory[1].AccountStatus != "configured" {
		t.Fatalf("isolated inventory = %+v, %+v", report.Inventory, report.Accounts)
	}
	accountID := func(harness, dir string) string {
		t.Helper()
		return cache.profileAccounts(grant)[usageAccountProfile{harness, dir}].account.ID
	}
	proID, maxID, claudeID := accountID("codex", pro), accountID("codex", max), accountID("claude", claude)
	if proID == "" || maxID == "" || claudeID == "" || proID == maxID || accountID("codex", duplicate) != maxID || len(cache.profileAccounts("another-grant")) != 0 {
		t.Fatal("profile identity bindings did not preserve distinct logins, duplicates or enrollment scope")
	}
	for _, account := range report.Accounts {
		if len(account.Windows) != 0 {
			t.Fatal("inventory requested account limits")
		}
	}
	mapped := cache.profileAccounts(grant).codexProfile(proID)
	probe, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	limits, err := cache.codexLimits(probe, grant, proID)
	if err != nil || mapped != pro || limits.ID != proID || limits.Source != "codex-app-server" || len(limits.Windows) != 1 || limits.Windows[0].UsedPercent == nil || *limits.Windows[0].UsedPercent != 23 {
		t.Fatalf("targeted Codex limits = %+v, %v", limits, err)
	}
	write(filepath.Join(pro, "fixture-identity"), "changed@example.invalid\n", 0o600)
	beforeSwitch := cache.profileAccounts(grant)
	_, err = cache.codexLimits(probe, grant, proID)
	var failure nativeFailure
	if !errors.As(err, &failure) || failure.status != "account_changed" {
		t.Fatalf("replaced profile login = %v", err)
	}
	if accountID("codex", pro) != "" || accountID("codex", max) != maxID || beforeSwitch.codexProfile(proID) != pro || !cache.until.IsZero() {
		t.Fatal("login change did not invalidate just the stale attribution")
	}
	if raw, err := os.ReadFile(filepath.Join(pro, "fixture-quota")); err != nil || string(raw) != "read\n" {
		t.Fatalf("unexpected number of quota requests = %q, %v", raw, err)
	}
	for _, profile := range []string{max, duplicate, bin} {
		if _, err := os.Stat(filepath.Join(profile, "fixture-quota")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("quota reached a different profile")
		}
	}

	fakeEnv(t, bin, map[int][]string{
		101: {"CODEX_HOME=" + max, "HOME=" + maxHome},
		102: {"HOME=" + maxHome},
		103: {"CODEX_HOME=" + max, "HOME=" + maxHome, "OPENAI_API_KEY=synthetic-session-key"},
	})
	oldDetector := usageDetector
	t.Cleanup(func() { usageDetector = oldDetector })
	usageDetector = agentdetect.New(agentdetect.WithProcessSource(usageProcs{
		{PID: 101, PGRP: 101, TPGID: 101, TTY: "pts/1", Args: []string{"codex"}},
		{PID: 102, PGRP: 102, TPGID: 102, TTY: "pts/2", Args: []string{"claude"}},
		{PID: 103, PGRP: 103, TPGID: 103, TTY: "pts/3", Args: []string{"codex"}},
	}))
	session := func(name, harness string, pid int) term.Session {
		return term.Session{Name: name, Panes: []term.Pane{{Active: true, Ref: term.PaneRef{Command: harness, PID: pid}}}}
	}
	InvalidateUsageInventory()
	if cache.profileAccounts(grant+"-different") != nil {
		t.Fatal("profile routing crossed enrollments")
	}
	snapshot, err := usageSnapshotWithProfiles(t.Context(), usageHostFixture{[]term.Session{
		session("isolated-codex", "codex", 101), session("isolated-claude", "claude", 102), session("api-codex", "codex", 103),
	}}, cache.profileAccounts(grant))
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Sessions[0].AccountID != maxID || snapshot.Sessions[1].AccountID != claudeID || snapshot.Sessions[2].AuthMode != "api" || snapshot.Sessions[2].AccountID == maxID {
		t.Fatalf("session attribution = %+v", snapshot.Sessions)
	}
	if len(snapshot.Accounts) != 1 || snapshot.Accounts[0].ID != snapshot.Sessions[2].AccountID {
		t.Fatalf("session snapshot re-attested a cached subscription: %+v", snapshot.Accounts)
	}
	for _, report := range []ops.UsageReport{report, snapshot} {
		raw, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		for _, local := range []string{bin, pro, max, claude, duplicate, "synthetic-worker-key", "synthetic-session-key"} {
			if strings.Contains(string(raw), local) {
				t.Fatal("report contains a local path or credential")
			}
		}
	}

	// Replacing the Codex login file makes the previous binding ineligible
	// before the next native probe. Only the exact fresh identity returns.
	host := usageHostFixture{[]term.Session{session("isolated-codex", "codex", 101)}}
	write(filepath.Join(max, "fixture-identity"), "replacement@example.invalid\n", 0o600)
	write(filepath.Join(max, "auth.json"), `{"auth_mode":"chatgpt","revision":2}`, 0o600)
	if !cache.identityChanged(grant) {
		t.Fatal("credential replacement did not trigger a profile refresh")
	}
	cold, err := usageSnapshotWithProfiles(t.Context(), host, cache.profileAccounts(grant))
	if err != nil || len(cold.Sessions) != 1 || cold.Sessions[0].AccountID != "" {
		t.Fatal("old subscription stayed attached after credential replacement")
	}
	if _, err := cache.get(t.Context(), grant, true); err != nil {
		t.Fatal(err)
	}
	fresh, err := usageSnapshotWithProfiles(t.Context(), host, cache.profileAccounts(grant))
	newID := ops.UsageID("subscription", "OpenAI", "replacement@example.invalid", "")
	if err != nil || len(fresh.Sessions) != 1 || fresh.Sessions[0].AccountID != newID {
		t.Fatal("the refreshed subscription was not attached to its own profile")
	}

}

func TestUsageCachedInventoryRefreshesClaudeExporter(t *testing.T) {
	dir := usageInventoryFixture(t)
	writeUsageClaudeVersion(t, dir, "1.2.3")

	var cache usageInventoryCache
	before, err := cache.get(t.Context(), "grant", false)
	if err != nil {
		t.Fatal(err)
	}
	if h := before.Inventory[0]; h.Name != "claude" || h.Exporter != ops.UsageExporterAbsent {
		t.Fatalf("first Claude inventory = %+v", h)
	}
	settings := `{"statusLine":{"type":"command","command":"minion usage _claude-export"}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := claudeExporterState(); got != ops.UsageExporterInstalled {
		t.Fatalf("Claude exporter state = %q, want installed", got)
	}
	writeUsageClaudeVersion(t, dir, "1.2.4")
	after, err := cache.get(t.Context(), "grant", false)
	if err != nil {
		t.Fatal(err)
	}
	if h := after.Inventory[0]; h.Exporter != ops.UsageExporterInstalled {
		t.Fatalf("cached report exporter = %q, want installed", h.Exporter)
	}
	if after.Inventory[0].Version != "1.2.3" || *after.InventoryAt != *before.InventoryAt || before.Inventory[0].Exporter != ops.UsageExporterAbsent {
		t.Fatal("refresh rescanned the inventory or modified the first report")
	}
	if err := os.Remove(filepath.Join(dir, "settings.json")); err != nil {
		t.Fatal(err)
	}
	SetClaudeExporterIssue(ops.UsageExporterOff)
	removed, err := cache.get(t.Context(), "grant", false)
	if err != nil || removed.Inventory[0].Exporter != ops.UsageExporterOff {
		t.Fatalf("report after removing the exporter = %+v, %v", removed, err)
	}
}

func TestUsageForcedInventoryBypassesCacheWithinRateLimit(t *testing.T) {
	dir := usageInventoryFixture(t)
	var cache usageInventoryCache
	scan := func(fresh bool, wantVersion string) {
		t.Helper()
		report, err := cache.get(t.Context(), "grant", fresh)
		if err != nil {
			t.Fatal(err)
		}
		if got := report.Inventory[0].Version; got != wantVersion {
			t.Fatalf("fresh=%v: Claude version = %q, want %q", fresh, got, wantVersion)
		}
	}
	writeUsageClaudeVersion(t, dir, "1.2.3")
	scan(false, "1.2.3")
	writeUsageClaudeVersion(t, dir, "1.2.4")
	scan(false, "1.2.3")
	scan(true, "1.2.4")
	writeUsageClaudeVersion(t, dir, "1.2.5")
	scan(true, "1.2.4")
	scan(false, "1.2.4")

	// Advance the cooldown without expiring the five-minute cache.
	cache.nextForced = time.Now().Add(-time.Second)
	scan(true, "1.2.5")
}

// A harness whose version command leaves a background helper running must
// not leave that helper behind after the inventory scan.
func TestInventoryProbeLeavesNoBackgroundProcess(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "helper.pid")
	script := "#!/bin/sh\n(sleep 30) &\necho $! > " + pidFile + "\necho opencode 1.2.3\n"
	if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	var version string
	for _, h := range usageInventory(context.Background()) {
		if h.Name == "opencode" {
			version = h.Version
		}
	}
	if version != "1.2.3" {
		t.Fatalf("version %q", version)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the probe's background helper is still running after the scan")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A cancelled forced scan leaves neither a spent cooldown nor stale inventory
// returned as a fresh result: the retry scans again.
func TestUsageCancelledForcedScanDoesNotSpendTheCooldown(t *testing.T) {
	dir := usageInventoryFixture(t)
	var cache usageInventoryCache
	writeUsageClaudeVersion(t, dir, "1.2.3")
	if _, err := cache.get(t.Context(), "grant", false); err != nil {
		t.Fatal(err)
	}
	writeUsageClaudeVersion(t, dir, "1.2.4")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := cache.get(cancelled, "grant", true); err == nil {
		t.Fatal("a cancelled scan reported success")
	}
	report, err := cache.get(t.Context(), "grant", true)
	if err != nil || report.Inventory[0].Version != "1.2.4" {
		t.Fatalf("retry returned %+v, %v; want a new scan", report.Inventory, err)
	}
}
