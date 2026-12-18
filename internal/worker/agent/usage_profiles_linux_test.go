//go:build linux && !android

package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

type profileHostFixture struct {
	term.SessionHost
	sessions []term.Session
}

func (h profileHostFixture) ListUsageSessions(context.Context) ([]term.Session, error) {
	return h.sessions, nil
}

func TestClaudeQuotaFeatureNeedsProfileHostAndUsage(t *testing.T) {
	e := newEnv(t)
	e.ex.registerUsage(e.st)
	if slices.Contains(e.ex.Features(), proto.FeatureClaudeQuotaV1) {
		t.Fatal("host without a profile listing advertised Claude quota support")
	}
	e.ex.host = profileHostFixture{SessionHost: e.host}
	e.ex.Restrict(ops.OpWorkerUsage)
	if !slices.Contains(e.ex.Features(), proto.FeatureClaudeQuotaV1) {
		t.Fatal("profile listing with usage alone must support read-only quota checks")
	}
	e.ex.Restrict(ops.OpSessionsList)
	if slices.Contains(e.ex.Features(), proto.FeatureClaudeQuotaV1) {
		t.Fatal("restricted executor without usage advertised Claude quota support")
	}
}

func TestActiveUsageProfilesFromWorkerPanes(t *testing.T) {
	oldRoot, oldUID, oldDetector := procRoot, workerUID, usageDetector
	t.Cleanup(func() { procRoot, workerUID, usageDetector = oldRoot, oldUID, oldDetector })
	procRoot = t.TempDir()
	root := t.TempDir()
	one, two := filepath.Join(root, "one"), filepath.Join(root, "two")
	claudeA, claudeB := filepath.Join(one, ".claude"), filepath.Join(two, "claude-override")
	codexA, codexB := filepath.Join(two, ".codex"), filepath.Join(one, "codex-override")
	outside := filepath.Join(root, "outside")
	replaced := filepath.Join(root, "replaced")
	foreign := filepath.Join(root, "foreign")
	for _, dir := range []string{claudeA, claudeB, codexA, codexB, outside, replaced, foreign} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	panes := []term.Pane{{Ref: term.PaneRef{Command: "bash", PID: 100}}}
	procs := usageProcs{{PID: 100, PGRP: 100, TPGID: 101, TTY: "pts/1", Args: []string{"bash"}}}
	add := func(pid int, seen, running []string, env ...string) {
		t.Helper()
		p := agentdetect.Proc{PID: pid, PGRP: pid, TPGID: pid, TTY: "pts/" + strconv.Itoa(pid), Args: seen}
		if pid == 101 {
			p.PPID, p.TTY = 100, "pts/1"
		} else if pid != 106 {
			panes = append(panes, term.Pane{Ref: term.PaneRef{Command: filepath.Base(seen[0]), PID: pid}})
		}
		procs = append(procs, p)
		dir := filepath.Join(procRoot, strconv.Itoa(pid))
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string][]string{"cmdline": running, "environ": env} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Join(data, "\x00")+"\x00"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		uid := os.Getuid()
		if pid == 109 {
			uid++
		}
		status := "Uid:" + strings.Repeat("\t"+strconv.Itoa(uid), 4) + "\n"
		if err := os.WriteFile(filepath.Join(dir, "status"), []byte(status), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	claude := []string{"claude"}
	codex := []string{"codex"}
	add(101, claude, claude, "HOME="+one)
	add(102, claude, claude, "HOME="+two, "CLAUDE_CONFIG_DIR="+claudeB)
	add(103, codex, codex, "HOME="+one, "CODEX_HOME="+codexB)
	add(104, codex, codex, "HOME="+two, "CODEX_HOME=")
	add(105, claude, claude, "CLAUDE_CONFIG_DIR="+claudeA+"/")
	add(106, claude, claude, "CLAUDE_CONFIG_DIR="+outside)
	add(107, claude, []string{"bash", "-c", "claude"}, "CLAUDE_CONFIG_DIR="+replaced)
	add(108, claude, claude, "HOME="+two, "CLAUDE_CONFIG_DIR=relative")
	add(109, claude, claude, "CLAUDE_CONFIG_DIR="+foreign)
	usageDetector = agentdetect.New(agentdetect.WithProcessSource(procs))
	e := &Executor{host: profileHostFixture{sessions: []term.Session{{Panes: panes}}}}
	gotClaude, gotCodex := e.ActiveUsageProfiles(context.Background())
	if !slices.Equal(gotClaude, []ClaudeUsageProfile{{Dir: claudeA, Ambiguous: true}, {Dir: claudeB, processHome: two}}) || !slices.Equal(gotCodex, []string{codexB, codexA}) {
		t.Fatalf("Claude %v, Codex %v", gotClaude, gotCodex)
	}
	workerUID = func() int { return os.Getuid() + 1 }
	if c, d := e.ActiveUsageProfiles(context.Background()); len(c)+len(d) != 0 {
		t.Fatalf("another UID's profiles were selected: Claude %v, Codex %v", c, d)
	}
}

func TestActiveClaudeAccountsRespectProfileSelection(t *testing.T) {
	bin, home, ambient := t.TempDir(), t.TempDir(), t.TempDir()
	dir := filepath.Join(home, ".claude")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path, contents string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(bin, "claude"), `#!/bin/sh
[ "$1/$2" = auth/status ] || exit 1
if [ -n "$CLAUDE_CONFIG_DIR" ]; then
  if [ -f "$CLAUDE_CONFIG_DIR/.claude.json" ]; then
    printf '{"authMethod":"claude.ai","accountId":"override"}\n'
    exit
  fi
elif [ -f "$HOME/.claude.json" ]; then
  printf '{"authMethod":"claude.ai","accountId":"home"}\n'
  exit
fi
printf '{"authMethod":"none"}\n'
`, 0o700)
	write(filepath.Join(home, ".claude.json"), "{}", 0o600)
	t.Setenv("PATH", bin)
	t.Setenv("HOME", ambient)
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	implicit := ClaudeUsageProfile{Dir: dir, Home: home}
	explicit := ClaudeUsageProfile{Dir: dir}
	implicitID := ops.UsageID("subscription", "Anthropic", "home", "")
	if a, ok := implicit.CurrentSubscription(t.Context()); !ok || a.ID != implicitID {
		t.Fatalf("implicit HOME login = %+v, %t", a, ok)
	}
	if a, _ := explicit.CurrentSubscription(t.Context()); a.ID != "" {
		t.Fatalf("explicit profile borrowed the neighboring HOME login: %+v", a)
	}
	write(filepath.Join(dir, ".claude.json"), "{}", 0o600)
	explicitID := ops.UsageID("subscription", "Anthropic", "override", "")
	if a, ok := explicit.CurrentSubscription(t.Context()); !ok || a.ID != explicitID {
		t.Fatalf("explicit profile login = %+v, %t", a, ok)
	}
	if a, ok := implicit.CurrentSubscription(t.Context()); !ok || a.ID != implicitID {
		t.Fatalf("implicit HOME default changed when nested metadata appeared: %+v, %t", a, ok)
	}
	active := func(context.Context) ([]ClaudeUsageProfile, []codexUsageProfile) {
		return []ClaudeUsageProfile{{Dir: dir, Ambiguous: true}}, nil
	}
	accounts, bindings := discoverUsageAccounts(t.Context(), []ops.UsageHarness{{Name: "claude", Status: "installed"}}, "", active)
	if len(accounts) != 1 || accounts[0].ID != explicitID || len(bindings) != 0 {
		t.Fatalf("ambiguous active modes inherited an ambient binding: %+v, %+v", accounts, bindings)
	}
}

func TestSafeUsageProfileRejectsUnsafeDirectoriesAndConfig(t *testing.T) {
	root := t.TempDir()
	makeDir := func(name string) string {
		t.Helper()
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	chmod := func(path string, mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	link := func(old, new string) {
		t.Helper()
		if err := os.Symlink(old, new); err != nil {
			t.Fatal(err)
		}
	}
	valid := makeDir("valid")
	write(filepath.Join(valid, "settings.json"))
	if got := safeUsageProfile(valid+"/./", "settings.json"); got != valid {
		t.Fatalf("valid profile was not canonicalized: %q", got)
	}
	link(valid, filepath.Join(root, "profile-link"))
	link(root, filepath.Join(root, "parent-link"))
	writable := makeDir("writable")
	chmod(writable, 0o770)
	writableParent := makeDir("writable-parent/child")
	chmod(filepath.Dir(writableParent), 0o777)
	linkedWorktree := makeDir("repo/linked/profile")
	write(filepath.Join(root, "repo", "linked", ".git"))
	checkout := makeDir("checkout/profile")
	makeDir("checkout/.git")
	linkedConfig := makeDir("linked-config")
	link(filepath.Join(valid, "settings.json"), filepath.Join(linkedConfig, "settings.json"))
	writableConfig := makeDir("writable-config")
	hooks := filepath.Join(writableConfig, "hooks.json")
	write(hooks)
	chmod(hooks, 0o662)
	for name, tc := range map[string]struct{ path, file string }{
		"relative":        {"valid", "settings.json"},
		"missing":         {filepath.Join(root, "missing"), "settings.json"},
		"control":         {makeDir("control\n"), "settings.json"},
		"traversal":       {valid + "/../valid", "settings.json"},
		"linked profile":  {filepath.Join(root, "profile-link"), "settings.json"},
		"linked parent":   {filepath.Join(root, "parent-link", "valid"), "settings.json"},
		"writable":        {writable, "settings.json"},
		"writable parent": {writableParent, "settings.json"},
		"worktree":        {linkedWorktree, "settings.json"},
		"checkout":        {checkout, "settings.json"},
		"linked config":   {linkedConfig, "settings.json"},
		"writable config": {writableConfig, "hooks.json"},
	} {
		if got := safeUsageProfile(tc.path, tc.file); got != "" {
			t.Errorf("%s: selected unsafe profile %q", name, got)
		}
	}
}

func TestActiveClaudeProbeUsesProcessHomeWithoutAmbientAuthentication(t *testing.T) {
	bin, home, ambient := t.TempDir(), t.TempDir(), t.TempDir()
	selected := filepath.Join(home, "selected")
	if err := os.Mkdir(selected, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "fixture-home"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
[ "$1/$2" = auth/status ] || exit 1
[ -f "$HOME/fixture-home" ] && [ -n "$CLAUDE_CONFIG_DIR" ] || exit 1
[ -z "$CLAUDE_CODE_OAUTH_TOKEN$CLAUDE_CODE_USE_BEDROCK$CLAUDE_CODE_USE_VERTEX$CLAUDE_CODE_USE_FOUNDRY" ] || exit 1
printf '{"loggedIn":true,"authMethod":"claude.ai","email":"Verified@Example.Invalid"}\n'
`
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", ambient)
	for _, name := range claudeProviderEnv {
		t.Setenv(name, "synthetic-ambient-selector")
	}
	account, ok := (ClaudeUsageProfile{Dir: selected, processHome: home}).CurrentSubscription(t.Context())
	if !ok || account.NativeLabel != "Verified@example.invalid" || account.ID == "" {
		t.Fatal("the isolated Claude probe did not verify its own login")
	}
}

func TestCodexInvocationOverrideCannotBorrowTheDefaultProfileAccount(t *testing.T) {
	home := t.TempDir()
	profile := filepath.Join(home, ".codex")
	if err := os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "auth.json"), []byte(`{"auth_mode":"chatgpt"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	oldRoot := procRoot
	t.Cleanup(func() { procRoot = oldRoot })
	procRoot = t.TempDir()
	process := filepath.Join(procRoot, "270")
	if err := os.Mkdir(process, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(process, "environ"), []byte("HOME="+home+"\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmdline := filepath.Join(process, "cmdline")
	setArgs := func(args ...string) {
		t.Helper()
		if err := os.WriteFile(cmdline, []byte(strings.Join(args, "\x00")+"\x00"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"--profile", "other"},
		{"--remote", "ws://localhost:9000"},
		{"--local-provider=ollama"},
		{"-c", `model_providers.custom.base_url="https://example.invalid"`},
		{"-c", `sandbox_mode="danger-full-access"`, "-c", `model_provider="custom"`},
		{"-c", `sandbox_mode.fake="danger-full-access"`},
		{"-c", `sandbox_mode="workspace-write"\nmodel_provider="custom"`},
		{"-c"},
	} {
		setArgs(append([]string{"codex"}, args...)...)
		if a, dir, _, _ := detectSessionAccessProfile("codex", 270); a.Mode != "unknown" || dir != "" {
			t.Fatalf("an explicit Codex route inherited the default subscription: %v", args)
		}
	}
	for _, args := range [][]string{
		{"--", "-prompt"},
		{"-c", `sandbox_mode="danger-full-access"`},
		{`--config=sandbox_mode="workspace-write"`},
		{`-c=sandbox_mode="read-only"`, "--", "-prompt"},
		{"-c", `model="gpt-6.2-sol"`, "-c", `model_reasoning_effort="high"`, "-c", `model_verbosity="low"`, "-c", `approval_policy="on-request"`},
	} {
		setArgs(append([]string{"codex"}, args...)...)
		if a, dir, selectedHome, _ := detectSessionAccessProfile("codex", 270); a.Mode != "subscription" ||
			dir != profile || selectedHome != home {
			t.Fatalf("an unrelated option changed the default subscription profile: %v", args)
		}
	}
}

func TestCodexMonitorAllowsSandboxAndMCPConfig(t *testing.T) {
	profile := t.TempDir()
	workspace := t.TempDir()
	procDir := t.TempDir()
	if err := os.Symlink(workspace, filepath.Join(procDir, "cwd")); err != nil {
		t.Fatal(err)
	}
	process, err := os.Open(procDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Close() })
	path := filepath.Join(profile, "config.toml")
	args := []string{"codex", "-c", `sandbox_mode="danger-full-access"`}
	const mcp = "[mcp_servers.example]\nurl = \"https://example.invalid/mcp\"\n"
	for _, tc := range []struct {
		config   string
		override bool
	}{
		{mcp, false},
		{"model_provider = \"openai\"\n" + mcp, false},
		{"model_provider = \"custom\"\n" + mcp, true},
		{"model_provider = \"openai\"\nmodel_providers.openai.base_url = \"https://example.invalid\"\n" + mcp, true},
		{"chatgpt_base_url = \"https://example.invalid\"\n" + mcp, true},
		{"openai_base_url = \"https://example.invalid\"\n" + mcp, true},
		{"forced_chatgpt_workspace_id = \"tenant\"\n" + mcp, true},
	} {
		if err := os.WriteFile(path, []byte(tc.config), 0600); err != nil {
			t.Fatal(err)
		}
		if got := codexMonitorOverride(profile, args, process); got != tc.override {
			t.Fatalf("config route classification %t, want %t", got, tc.override)
		}
	}
	if err := os.WriteFile(path, []byte("model_provider = \"openai\"\n"+mcp), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(workspace, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, ".codex", "config.toml"), []byte(`chatgpt_base_url = "https://example.invalid"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !codexMonitorOverride(profile, args, process) {
		t.Fatal("an explicit default provider overrode a project configuration boundary")
	}
}
