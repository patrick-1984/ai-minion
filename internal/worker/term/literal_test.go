//go:build linux || darwin

package term

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A word with "=", a leading "=" or double quotes is typed inside single
// quotes; anything a shell could expand or split is refused, and so is an
// empty or quote-only word. The line checker accepts exactly what the line
// builder produces.
func TestLiteralWordsAreTypedUnchanged(t *testing.T) {
	for word, want := range map[string]string{
		"/opt/example/bin/codex":            "/opt/example/bin/codex",
		"-c":                                "-c",
		"gpt-6.2-sol":                       "gpt-6.2-sol",
		"model=example":                     "'model=example'",
		"=sh":                               "'=sh'",
		`sandbox_mode="danger-full-access"`: `'sandbox_mode="danger-full-access"'`,
		`{"ultracode":true}`:                `'{"ultracode":true}'`,
	} {
		if got, ok := LiteralWord(word); !ok || got != want {
			t.Errorf("word %q typed %q (%v), want %q", word, got, ok, want)
		}
	}
	for _, word := range []string{"", `""`, `"`, "it's", `a\b`, "$HOME", "a`id`", "a!b", "a b", "a\nb", "a\tb", "~user", "a;b", "a*", "#x", "a\x01"} {
		if typed, ok := LiteralWord(word); ok {
			t.Errorf("word %q accepted as %q", word, typed)
		}
	}
	for _, line := range []string{"codex 'plain'", `codex "a"`, "codex model=x", "codex '=sh", "codex  -c", "", "codex ''", `codex '""'`} {
		if LiteralLineValid(line) {
			t.Errorf("line %q accepted", line)
		}
	}
	words := []string{"/opt/example/bin/codex", "resume", "f1643221-937d-4479-a6c5-ec9f3a5cc00b", "-c", `sandbox_mode="danger-full-access"`, "-c", "model=example", "=sh"}
	line, ok := LiteralLine(words)
	if !ok || !LiteralLineValid(line) {
		t.Fatalf("line %q (%v) not accepted by its checker", line, ok)
	}
}

// The exact argument vector reaches the program under sh, bash (also with
// "set -k", where a bare key=value would become an assignment) and zsh
// (where a bare "=word" would expand) when they are installed.
func TestLiteralLineReachesProgramIdentically(t *testing.T) {
	dir := t.TempDir()
	printer := filepath.Join(dir, "argv")
	if err := os.WriteFile(printer, []byte("#!/bin/sh\nfor a; do printf '%s\\n' \"$a\"; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	words := []string{"-c", `sandbox_mode="danger-full-access"`, "-c", "model=example", "=sh", "--settings", `{"ultracode":true}`, "{a,b}", "resume", "f1643221-937d-4479-a6c5-ec9f3a5cc00b", "-m", "gpt-6.2-sol"}
	line, ok := LiteralLine(append([]string{printer}, words...))
	if !ok {
		t.Fatal("line refused")
	}
	for _, shell := range []struct{ name, prefix string }{{"sh", ""}, {"bash", ""}, {"bash", "set -k; "}, {"zsh", ""}} {
		path, err := exec.LookPath(shell.name)
		if err != nil {
			t.Logf("%s is not installed; skipped", shell.name)
			continue
		}
		out, err := exec.Command(path, "-c", shell.prefix+line).Output()
		if err != nil {
			t.Fatalf("%s %q: %v", shell.name, shell.prefix, err)
		}
		if got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n"); !slices.Equal(got, words) {
			t.Errorf("%s %q received %q, want %q", shell.name, shell.prefix, got, words)
		}
	}
}
