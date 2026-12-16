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
// every start; an app that names no data folder of this plugin uses the
// launcher's folder, as before (Astra list item 4).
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

	for name, data := range map[string]string{"no data folder": "", "another plugin's": filepath.Join(home, "data", "codex-openai-codex"), "relative": "data/minion-app-x"} {
		if got, err := ClaudeInstallationStateDir(base, data); err != nil || got != base {
			t.Fatalf("%s: %q, %v", name, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(base, ClaudeInstallationFile)); !os.IsNotExist(err) {
		t.Fatalf("an unidentified start recorded an installation: %v", err)
	}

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
	if got, _ := ClaudeInstallationStateDir(base, ""); got != base {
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
