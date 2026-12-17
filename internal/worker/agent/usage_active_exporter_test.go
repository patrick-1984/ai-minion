package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestActiveClaudeExporterInventory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	old, issue := ClaudeManagedSettingsFile, ClaudeExporterIssue()
	t.Cleanup(func() { ClaudeManagedSettingsFile = old; SetClaudeExporterIssue(issue) })
	ClaudeManagedSettingsFile = filepath.Join(home, "managed.json")
	SetClaudeExporterIssue("")
	dirs := []string{t.TempDir(), t.TempDir()}
	for i, dir := range dirs {
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"statusLine":{"command":"_claude-export"}}`), 0600); err != nil {
			t.Fatal(err)
		}
		inventory := []ops.UsageHarness{{Name: "claude", Status: "installed"}}
		reportActiveClaudeExporter(inventory, dirs)
		refreshClaudeExporter(inventory)
		want := []string{ops.UsageExporterAbsent, ops.UsageExporterInstalled}[i]
		if inventory[0].Exporter != want {
			t.Fatalf("expected %s, got %s", want, inventory[0].Exporter)
		}
	}
}
