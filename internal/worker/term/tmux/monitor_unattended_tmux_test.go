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

// A session with an attached client counts as unattended only after its
// clients sent no key input for the quiet period; a key press between the
// check and the send refuses the send in the same tmux command queue.
func TestUsageMonitorUnattendedFollowsClientInput(t *testing.T) {
	saved := monitorUnattendedAfter
	monitorUnattendedAfter = 2 * time.Second
	t.Cleanup(func() { monitorUnattendedAfter = saved })
	srv := tmuxtest.New(t)
	h, err := New(srv.Socket())
	if err != nil {
		t.Fatal(err)
	}
	if !h.UsageMonitorInputSupported() {
		t.Skip("guarded monitor input needs tmux 3.1 or later")
	}
	target := srv.NewSession("quiet", "cat")
	sessions, err := h.ListUsageSessions(t.Context())
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions: %v %v", sessions, err)
	}
	s := sessions[0]
	pane, _ := s.ActivePane()
	if !h.UsageMonitorUnattended(t.Context(), pane.Ref, s.HostID) {
		t.Fatal("a detached session is not unattended")
	}
	typeKeys := srv.AttachTerminalClient("quiet")
	deadline := time.Now().Add(5 * time.Second)
	for {
		out, _ := srv.Tmux("display-message", "-p", "-t", "=quiet:", "#{session_attached}")
		if strings.TrimSpace(out) == "1" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the terminal client did not attach")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if h.UsageMonitorUnattended(t.Context(), pane.Ref, s.HostID) {
		t.Fatal("a session with recent client activity counts as unattended")
	}
	if err := h.ResumeUsageMonitorShell(t.Context(), pane.Ref, s.HostID, s.Name, "early"); !errors.Is(err, term.ErrPaneChanged) {
		t.Fatalf("a send into an attended session = %v", err)
	}
	time.Sleep(3500 * time.Millisecond)
	if !h.UsageMonitorUnattended(t.Context(), pane.Ref, s.HostID) {
		t.Fatal("an attached session quiet for the period is not unattended")
	}
	if err := h.ResumeUsageMonitorShell(t.Context(), pane.Ref, s.HostID, s.Name, "quiet-line"); err != nil {
		t.Fatalf("a send into a quiet attached session = %v", err)
	}
	srv.WaitFor(target, "quiet-line", 5*time.Second)
	// Checked unattended, then a key arrives before the send.
	if !h.UsageMonitorUnattended(t.Context(), pane.Ref, s.HostID) {
		t.Fatal("the session became attended without input")
	}
	typeKeys("k")
	time.Sleep(300 * time.Millisecond)
	if err := h.ResumeUsageMonitorShell(t.Context(), pane.Ref, s.HostID, s.Name, "late-line"); !errors.Is(err, term.ErrPaneChanged) {
		t.Fatalf("a send after client input = %v", err)
	}
	if strings.Contains(srv.Capture(target), "late-line") || strings.Contains(srv.Capture(target), "early") {
		t.Fatal("a refused line reached the pane")
	}
}

// A control-mode client forwards keys without moving session_activity:
// while one is attached, only a detached session qualifies.
func TestUsageMonitorUnattendedRefusesControlClients(t *testing.T) {
	saved := monitorUnattendedAfter
	monitorUnattendedAfter = 2 * time.Second
	t.Cleanup(func() { monitorUnattendedAfter = saved })
	srv := tmuxtest.New(t)
	h, err := New(srv.Socket())
	if err != nil {
		t.Fatal(err)
	}
	if !h.UsageMonitorInputSupported() {
		t.Skip("guarded monitor input needs tmux 3.1 or later")
	}
	target := srv.NewSession("controlled", "cat")
	sessions, err := h.ListUsageSessions(t.Context())
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions: %v %v", sessions, err)
	}
	s := sessions[0]
	pane, _ := s.ActivePane()
	srv.AttachControlClient("controlled")
	time.Sleep(3500 * time.Millisecond)
	if h.UsageMonitorUnattended(t.Context(), pane.Ref, s.HostID) {
		t.Fatal("a session with a control client counts as unattended")
	}
	if err := h.ResumeUsageMonitorShell(t.Context(), pane.Ref, s.HostID, s.Name, "control-line"); !errors.Is(err, term.ErrPaneChanged) {
		t.Fatalf("a send with a control client attached = %v", err)
	}
	if strings.Contains(srv.Capture(target), "control-line") {
		t.Fatal("a refused line reached the pane")
	}
}
