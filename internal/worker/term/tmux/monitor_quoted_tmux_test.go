//go:build linux && !android && tmux

package tmux

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/testutil/tmuxtest"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// A resume line may carry a word with double quotes inside single quotes
// (a shell function's -c key="value"); any other quoting, an expansion, an
// escape or a control character refuses and sends nothing.
func TestResumeUsageMonitorShellTypesSingleQuotedWord(t *testing.T) {
	refused := []string{
		`codex -c 'it's'`,    // a single quote inside
		`codex -c 'a"b\c'`,   // a backslash
		`codex -c 'a"$HOME'`, // an expansion
		"codex -c 'a\"`id`'", // a command substitution
		"codex -c 'a\"\nb'",  // a newline
		"codex -c 'a\"\tb'",  // a control character
		`codex -c 'plain'`,   // single quotes without a reason
		`codex -c "a"`,       // double quotes outside single quotes
		`codex -c 'a"b`,      // unbalanced
		`codex -c 'a" b'`,    // a space inside
		`codex  -c x`,        // an empty word
		`codex -c 'a"';id`,   // an operator after the word
		`codex -m '""'`,      // a quote-only value
		`codex -c model=x`,   // a bare assignment
		`codex =sh`,          // a bare "=word"
	}
	for _, line := range refused {
		if term.LiteralLineValid(line) {
			t.Errorf("line %q accepted", line)
		}
	}
	srv := tmuxtest.New(t)
	h, err := New(srv.Socket())
	if err != nil {
		t.Fatal(err)
	}
	if !h.UsageMonitorInputSupported() {
		t.Skip("guarded monitor input needs tmux 3.1 or later")
	}
	target := srv.NewSession("quoted", "cat")
	sessions, err := h.ListUsageSessions(t.Context())
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions: %v %v", sessions, err)
	}
	s := sessions[0]
	pane, _ := s.ActivePane()
	for _, line := range refused {
		if err := h.ResumeUsageMonitorShell(t.Context(), pane.Ref, s.HostID, s.Name, line); !errors.Is(err, term.ErrPaneChanged) {
			t.Fatalf("line %q = %v, want refused", line, err)
		}
	}
	const line = `codex resume f1643221-937d-4479-a6c5-ec9f3a5cc00b -c 'sandbox_mode="danger-full-access"' -c 'model=example'`
	if err := h.ResumeUsageMonitorShell(t.Context(), pane.Ref, s.HostID, s.Name, line); err != nil {
		t.Fatalf("quoted line = %v", err)
	}
	srv.WaitFor(target, line, 5*time.Second)
	time.Sleep(200 * time.Millisecond)
	screen := srv.Capture(target)
	if strings.Contains(screen, "it's") || strings.Contains(screen, "HOME") || strings.Contains(screen, "plain") {
		t.Fatalf("a refused line reached the pane:\n%s", screen)
	}
}
