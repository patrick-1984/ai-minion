//go:build linux && !android

package tmux

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// A suggestion is made from the conversation: nothing of it, and nothing that
// stands for it, may be on a command line, which every user of the machine can
// read. Behind it a command is typed first and submitted only when the editor
// shows exactly that command; otherwise the same number of characters is taken
// out again.
func TestMonitorCommandBehindASuggestion(t *testing.T) {
	pane, cursor := term.PaneRef{ID: "%2", PID: 15, Command: "claude"}, ops.Cursor{Col: 2, Row: 2}
	for _, tc := range []struct {
		name  string
		shown bool
		want  []string
	}{
		{"suggestion", true, []string{"send-keys -t '%2' -l /clear", "send-keys -t '%2' Enter"}},
		{"draft", false, []string{"send-keys -t '%2' -l /clear", "send-keys -t '%2' BSpace BSpace BSpace BSpace BSpace BSpace"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent []string
			h, err := New(fakeSocket, WithExec(func(_ context.Context, args []string, _ []byte) ([]byte, []byte, error) {
				for _, arg := range args {
					if strings.ContainsRune(arg, 0) {
						t.Errorf("command line %q", args)
					}
				}
				if args[len(args)-1] == "-V" {
					return []byte("tmux 3.6\n"), nil, nil
				}
				keys, token, guarded := strings.Cut(args[len(args)-2], " ; display-message -p ")
				if !guarded {
					return []byte("1\n"), nil, nil
				}
				if strings.HasSuffix(keys, " Enter") && !tc.shown {
					return []byte(strings.TrimPrefix(args[len(args)-1], "display-message -p ") + "\n"), nil, nil
				}
				sent = append(sent, strings.ReplaceAll(strings.ReplaceAll(keys, `"%2"`, "'%2'"), "-t %2 ", "-t '%2' "))
				return []byte(token + "\n"), nil, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			h.readBoot = func() string { return "3f2b8c1e-5d4a-4c7b-9e2f-0a1b2c3d4e5f" }
			err = h.ClearUsageMonitor(t.Context(), pane, "$1", "review", cursor, term.MonitorSuggestedRow)
			if tc.shown && err != nil || !tc.shown && !errors.Is(err, term.ErrPaneChanged) {
				t.Errorf("clear = %v", err)
			}
			if strings.Join(sent, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("sent %q, want %q", sent, tc.want)
			}
		})
	}
}
