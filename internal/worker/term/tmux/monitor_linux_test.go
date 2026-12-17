//go:build linux && !android

package tmux

import (
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestMonitorCapturePreservesStyledCaretAndDraft(t *testing.T) {
	const prompt = "❯\u00a0"
	const oldCells = "                        "
	for _, tc := range []struct {
		name, line, want string
		position         int
		after            bool
	}{
		{"erased prior turn", prompt + " " + oldCells, prompt + " ", 2, false},
		{"staged turn", prompt + ops.UsageMonitorPrompt + "  ", prompt + ops.UsageMonitorPrompt + " ", 2 + len(ops.UsageMonitorPrompt), false},
		{"draft after caret", prompt + " draft  ", prompt + " draft  ", 2, false},
		{"leading draft spaces", prompt + "      ", prompt + "      ", 4, false},
		{"styled suffix", prompt + "   ", prompt + "   ", 2, true},
		{"other text", "old output  ", "old output  ", 10, false},
	} {
		s := ops.Screen{Lines: []string{tc.line}, Spans: []ops.StyleSpan{{Start: tc.position, End: tc.position + 1, Inverse: true}}}
		if tc.after {
			s.Spans = append(s.Spans, ops.StyleSpan{Start: tc.position + 1, End: tc.position + 2, Bold: true})
		}
		trimMonitorPadding(&s)
		if got := s.Lines[0]; got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
