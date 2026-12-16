package config

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestClaudeInstallationStateDir: the first installation keeps the folder
// the launcher names (an existing Worker there keeps its key), every other
// installation of the same user gets a folder of its own, the same one on
// every start (Astra list item 4).
func TestClaudeInstallationStateDir(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, ClaudeStateDirName)
	// The Worker of today's single installation.
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "worker.db"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dataA := filepath.Join(home, ".claude", "plugins", "data", "minion-app-patrick-1984")
	dataB := filepath.Join(home, "other-claude", "plugins", "data", "minion-app-patrick-1984")

	a, err := ClaudeInstallationStateDir(base, dataA)
	if err != nil || a != base {
		t.Fatalf("first installation: %q, %v", a, err)
	}
	b, err := ClaudeInstallationStateDir(base, dataB)
	if err != nil || b == base || !strings.HasPrefix(b, base+"-") || !IsClaudeStateDir(b) {
		t.Fatalf("second installation: %q, %v", b, err)
	}
	for range 2 {
		if got, _ := ClaudeInstallationStateDir(base, dataA); got != a {
			t.Fatalf("first installation again: %q", got)
		}
		if got, _ := ClaudeInstallationStateDir(base, dataB+string(filepath.Separator)); got != b {
			t.Fatalf("second installation again: %q", got)
		}
	}
	if got, _ := ClaudeInstallationStateDir(base, ""); got != base+"-unidentified" || !IsClaudeStateDir(got) {
		t.Fatalf("unidentified start: %q", got)
	}

	// The record in base deleted (the guide's "delete everything except
	// config.json"): an installation with a folder of its own keeps it.
	if err := os.MkdirAll(b, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(base, ClaudeInstallationFile)); err != nil {
		t.Fatal(err)
	}
	if got, _ := ClaudeInstallationStateDir(base, dataB); got != b {
		t.Fatalf("second installation after the record was deleted: %q", got)
	}
	if got, _ := ClaudeInstallationStateDir(base, dataA); got != base {
		t.Fatalf("first installation after the record was deleted: %q", got)
	}
}

// TestClaudeInstallationStateDirUnidentified: an app that names no data
// folder of this plugin (Claude Desktop) and Claude Code never share a
// folder, whichever starts first; the first keeps the launcher's folder.
// Every value that is not a data folder of this plugin is that one
// unidentified installation.
func TestClaudeInstallationStateDirUnidentified(t *testing.T) {
	unidentified := map[string]string{"no data folder": "", "another plugin's": "/d/data/codex-openai-codex", "relative": "data/minion-app-x"}
	for _, desktopFirst := range []bool{true, false} {
		home := t.TempDir()
		base := filepath.Join(home, ClaudeStateDirName)
		code := filepath.Join(home, ".claude", "plugins", "data", "minion-app-patrick-1984")
		var desk, cc string
		var err error
		if desktopFirst {
			if desk, err = ClaudeInstallationStateDir(base, ""); err == nil {
				cc, err = ClaudeInstallationStateDir(base, code)
			}
		} else {
			if cc, err = ClaudeInstallationStateDir(base, code); err == nil {
				desk, err = ClaudeInstallationStateDir(base, "")
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		if desk == cc {
			t.Fatalf("desktop first %v: both use %q", desktopFirst, desk)
		}
		if first := map[bool]string{true: desk, false: cc}[desktopFirst]; first != base {
			t.Fatalf("desktop first %v: the first start got %q, want %q", desktopFirst, first, base)
		}
		for range 2 {
			for name, data := range unidentified {
				if got, _ := ClaudeInstallationStateDir(base, data); got != desk {
					t.Fatalf("desktop first %v, %s: %q, want %q", desktopFirst, name, got, desk)
				}
			}
			if got, _ := ClaudeInstallationStateDir(base, code); got != cc {
				t.Fatalf("desktop first %v, Claude Code again: %q", desktopFirst, got)
			}
		}
	}
}

// TestClaudeInstallationStateDirRace: of installations that start at once,
// exactly one takes the launcher's folder, and the processes of one
// installation agree.
func TestClaudeInstallationStateDirRace(t *testing.T) {
	base := filepath.Join(t.TempDir(), ClaudeStateDirName)
	datas := []string{"/d/a/minion-app-m", "/d/b/minion-app-m", "/d/c/minion-app-m"}
	if filepath.Separator == '\\' {
		for i, d := range datas {
			datas[i] = `C:` + filepath.FromSlash(d)
		}
	}
	got := make([][]string, len(datas))
	var wg sync.WaitGroup
	for i, d := range datas {
		got[i] = make([]string, 4)
		for j := range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				dir, err := ClaudeInstallationStateDir(base, d)
				if err != nil {
					t.Error(err)
				}
				got[i][j] = dir
			}()
		}
	}
	wg.Wait()
	owners := 0
	for i := range datas {
		for j := 1; j < 4; j++ {
			if got[i][j] != got[i][0] {
				t.Fatalf("installation %d: %v", i, got[i])
			}
		}
		if got[i][0] == base {
			owners++
		}
	}
	if owners != 1 {
		t.Fatalf("%d installations took the launcher's folder: %v", owners, got)
	}
}

func TestIsClaudeStateDir(t *testing.T) {
	for dir, want := range map[string]bool{
		"/h/.minion-claude-app":              true,
		"/h/.minion-claude-app/":             true,
		"/h/.minion-claude-app-0123456789ab": true,
		"/h/.minion-claude-app-unidentified": true,
		"/h/.minion-claude-app-Unidentified": false,
		"/h/.minion-claude-app-0123456789AB": false,
		"/h/.minion-claude-app-0123456789a":  false,
		"/h/.minion-claude-app-x123456789ab": false,
		"/h/.minion":                         false,
	} {
		if got := IsClaudeStateDir(dir); got != want {
			t.Errorf("%s: %v", dir, got)
		}
	}
}
