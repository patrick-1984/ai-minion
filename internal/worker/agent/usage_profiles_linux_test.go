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
	if !slices.Equal(gotClaude, []ClaudeUsageProfile{{Dir: claudeA, Ambiguous: true}, {Dir: claudeB}}) || !slices.Equal(gotCodex, []string{codexB, codexA}) {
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
	active := func(context.Context) ([]ClaudeUsageProfile, []string) {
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
