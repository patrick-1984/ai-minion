package claude

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

func token(c byte) string { return strings.Repeat(string(c), TokenLength) }

func TestAttachListsOneSessionPerConnection(t *testing.T) {
	h := New()
	at := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return at }
	var counts []int
	h.SetOnChange(func(n int) { counts = append(counts, n) })

	a, endA, err := h.Attach(token('a'))
	if err != nil {
		t.Fatal(err)
	}
	b, endB, err := h.Attach(token('b'))
	if err != nil {
		t.Fatal(err)
	}
	if a == b || !strings.HasPrefix(a, SessionPrefix) || len(a) != len(SessionPrefix)+NameDigits {
		t.Fatalf("names %q and %q", a, b)
	}
	if err := (ops.Target{SessionName: a}).Validate(); err != nil {
		t.Fatalf("%q is not a valid session name: %v", a, err)
	}
	list, err := h.ListSessions(context.Background())
	if err != nil || len(list) != 2 {
		t.Fatalf("ListSessions = %+v, %v", list, err)
	}
	for _, s := range list {
		p, ok := s.ActivePane()
		if !ok || p.Ref.ID != s.Name || p.Ref.Command != Command || !s.Created.Equal(at) || s.Windows != 1 {
			t.Errorf("session %+v", s)
		}
		if !strings.HasPrefix(s.Instance, InstancePrefix) || len(s.Instance) != len(InstancePrefix)+32 {
			t.Errorf("instance %q", s.Instance)
		}
		for _, tok := range []string{token('a'), token('b')} {
			if strings.Contains(s.Name+s.Instance+s.HostID+p.Ref.ID, tok) {
				t.Errorf("session %s shows the attach token", s.Name)
			}
		}
	}
	if h.SessionOf(token('a')) != a || h.SessionOf(token('c')) != "" {
		t.Errorf("SessionOf: %q, %q", h.SessionOf(token('a')), h.SessionOf(token('c')))
	}

	endA()
	endA() // idempotent
	if h.Attached() != 1 || h.SessionOf(token('a')) != "" {
		t.Fatalf("after the detach: %d attached", h.Attached())
	}
	endB()
	if got := []int{1, 2, 1, 0}; len(counts) != len(got) || counts[0] != 1 || counts[1] != 2 || counts[2] != 1 || counts[3] != 0 {
		t.Errorf("change counts %v, want %v", counts, got)
	}
}

// A process that attaches again (its stream broke) keeps its session; the
// session ends with the last stream.
func TestReattachKeepsTheSession(t *testing.T) {
	h := New()
	first, endFirst, _ := h.Attach(token('a'))
	again, endAgain, _ := h.Attach(token('a'))
	if first != again || h.Attached() != 1 {
		t.Fatalf("re-attach: %q, %q, %d attached", first, again, h.Attached())
	}
	endFirst()
	if h.SessionOf(token('a')) != first {
		t.Fatal("the session ended while a stream still holds it")
	}
	endAgain()
	if h.Attached() != 0 {
		t.Fatal("the session outlived its last stream")
	}
}

func TestInvalidTokensAreRefused(t *testing.T) {
	h := New()
	for _, bad := range []string{"", "abc", strings.Repeat("A", TokenLength), strings.Repeat("g", TokenLength), token('a') + "0"} {
		if _, _, err := h.Attach(bad); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("Attach(%q) = %v", bad, err)
		}
	}
}

// Two tokens whose hashes share the first NameDigits digits still get two
// names.
func TestNamesStayUnique(t *testing.T) {
	h := New()
	zero := strings.Repeat("0", NameDigits)
	h.byToken[token('x')] = &conn{token: token('x'), name: SessionPrefix + zero}
	if got := h.freeName(zero + strings.Repeat("1", 64-NameDigits)); got != SessionPrefix+zero+"11" {
		t.Fatalf("freeName = %q", got)
	}
}

// A connection that attaches after another one ended does not get its name
// when the hashes of the two tokens share the first four digits (the names
// of an earlier build): a grant from the earlier session cannot reach the
// new connection while the Hub still lists the earlier one (drift v3 item 2).
func TestANewConnectionDoesNotTakeTheNameOfAnEndedOne(t *testing.T) {
	h := New()
	first, end, err := h.Attach(token('a'))
	if err != nil {
		t.Fatal(err)
	}
	end()
	want := strings.TrimPrefix(first, SessionPrefix)[:4]
	var next string
	for i := 0; i < 1<<22 && next == ""; i++ {
		tok := fmt.Sprintf("%032x", i)
		sum := sha256.Sum256([]byte(tok))
		if hex.EncodeToString(sum[:])[:4] != want || tok == token('a') {
			continue
		}
		name, endNext, err := h.Attach(tok)
		if err != nil {
			t.Fatal(err)
		}
		next = name
		endNext()
	}
	if next == "" {
		t.Skip("no token with the same first four digits found")
	}
	if next == first {
		t.Fatalf("the new connection took the name %s of the ended one", first)
	}
}

func TestStateIsBusyDuringACall(t *testing.T) {
	h := New()
	name, end, _ := h.Attach(token('a'))
	ref, err := h.ResolvePane(context.Background(), ops.Target{SessionName: name})
	if err != nil {
		t.Fatal(err)
	}
	if k, s, ok := h.PaneState(ref); !ok || k != Kind || s != ops.PaneStateStable {
		t.Fatalf("idle state %q %q %v", k, s, ok)
	}
	done := h.Begin(token('a'))
	other := h.Begin(token('a'))
	if _, s, _ := h.PaneState(ref); s != ops.PaneStateBusy {
		t.Fatalf("state during a call %q", s)
	}
	done()
	done()
	if _, s, _ := h.PaneState(ref); s != ops.PaneStateBusy {
		t.Fatal("one of two calls ended and the connection is idle")
	}
	other()
	if _, s, _ := h.PaneState(ref); s != ops.PaneStateStable {
		t.Fatalf("state after the calls %q", s)
	}
	h.Begin(token('b'))() // not attached: nothing happens
	end()
	if _, _, ok := h.PaneState(ref); ok {
		t.Fatal("a detached connection still has a state")
	}
	if _, err := h.ResolvePane(context.Background(), ops.Target{SessionName: name}); !errors.Is(err, term.ErrNotFound) {
		t.Fatalf("ResolvePane of a gone session = %v", err)
	}
}

func TestResolvePaneOnlyTheOnePane(t *testing.T) {
	h := New()
	name, _, _ := h.Attach(token('a'))
	ctx := context.Background()
	if _, err := h.ResolvePane(ctx, ops.Target{SessionName: name, Pane: "0.0"}); err != nil {
		t.Errorf("0.0: %v", err)
	}
	if _, err := h.ResolvePane(ctx, ops.Target{SessionName: name, Pane: "0.1"}); !errors.Is(err, term.ErrNotFound) {
		t.Errorf("0.1: %v", err)
	}
}

// Nothing is written to a connection; a read returns the status card.
func TestNoTerminalOperations(t *testing.T) {
	h := New()
	name, _, _ := h.Attach(token('a'))
	ctx := context.Background()
	ref, _ := h.ResolvePane(ctx, ops.Target{SessionName: name})
	if scr, err := h.Snapshot(ctx, ref); err != nil || len(scr.Lines) == 0 || !strings.Contains(scr.Lines[0], name) {
		t.Errorf("Snapshot: %+v %v", scr, err)
	}
	if scr, err := h.Capture(ctx, ref, 10); err != nil || len(scr.Lines) == 0 {
		t.Errorf("Capture: %+v %v", scr, err)
	}
	if err := h.PasteText(ctx, ref, "x", ref); !errors.Is(err, ErrNoTerminal) {
		t.Error("PasteText")
	}
	if n, err := h.SendKeys(ctx, ref, []string{"Enter"}, ref); n != 0 || !errors.Is(err, ErrNoTerminal) {
		t.Error("SendKeys")
	}
	if _, err := h.CreateSession(ctx, "x", "", nil); !errors.Is(err, ErrNoTerminal) {
		t.Error("CreateSession")
	}
	if err := h.SetOption(ctx, name, "@minion_task", "x"); !errors.Is(err, ErrNoTerminal) {
		t.Error("SetOption")
	}
	if !term.ReportsInstances(h) || term.IsVerbatim(h) {
		t.Error("ports")
	}
	if _, ok := term.PaneDirOf(h); ok {
		t.Error("a connection reports a folder")
	}
}

// The status card of a connection names its session, its state, since when
// it is attached and its last tool call, in plain lines; a gone connection
// has none (gate v3 finding 7).
func TestStatusCard(t *testing.T) {
	h := New()
	at := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return at }
	name, end, _ := h.Attach(token('a'))
	ref, _ := h.ResolvePane(context.Background(), ops.Target{SessionName: name})
	card := func() string {
		t.Helper()
		scr, err := h.Card(ref)
		if err != nil {
			t.Fatal(err)
		}
		if scr.Height != len(scr.Lines) || scr.Width == 0 || scr.Cursor != nil {
			t.Fatalf("card %+v", scr)
		}
		for _, l := range scr.Lines {
			for _, r := range l {
				if r < 0x20 || r == 0x7f {
					t.Fatalf("control character in %q", l)
				}
			}
		}
		return strings.Join(scr.Lines, "\n")
	}
	// Name and state only: no times, no activity (drift v3 item 7).
	if c := card(); !strings.Contains(c, name) || !strings.Contains(c, "State: idle") || strings.Contains(c, "2026") {
		t.Fatalf("idle card:\n%s", c)
	}
	at = at.Add(time.Minute)
	done := h.Begin(token('a'))
	if c := card(); !strings.Contains(c, "State: busy") || strings.Contains(c, "2026") {
		t.Fatalf("busy card:\n%s", c)
	}
	done()
	end()
	if _, err := h.Card(ref); !errors.Is(err, term.ErrNotFound) {
		t.Fatalf("card of a gone connection: %v", err)
	}
}
