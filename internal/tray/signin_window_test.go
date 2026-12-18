package tray

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	errPressed  = errors.New("extra button")
	errCanceled = errors.New("dialog canceled")
	errUsage    = errors.New("exit status 255: unknown option --extra-button")
)

// fakeProgress is one progress window; end is the person ending it.
type fakeProgress struct {
	button bool

	mu        sync.Mutex
	texts     []string
	completed bool
	err       error
	once      sync.Once
	done      chan struct{}

	// gate, when set, holds the first Close (the watcher's) until it is
	// closed; inClose is closed when that Close is waiting.
	gate, inClose chan struct{}
	closes        int
}

func (p *fakeProgress) Text(s string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.texts = append(p.texts, s)
	return nil
}

func (p *fakeProgress) Complete() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.completed = true
	return nil
}

func (p *fakeProgress) Close() error {
	p.once.Do(func() { close(p.done) })
	p.mu.Lock()
	p.closes++
	first, gate := p.closes == 1, p.gate
	p.mu.Unlock()
	if first && gate != nil {
		close(p.inClose)
		<-gate
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

func (p *fakeProgress) Done() <-chan struct{} { return p.done }

func (p *fakeProgress) end(err error) {
	p.mu.Lock()
	p.err = err
	p.mu.Unlock()
	p.once.Do(func() { close(p.done) })
}

func (p *fakeProgress) lastText() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.texts) == 0 {
		return ""
	}
	return p.texts[len(p.texts)-1]
}

type windowFixture struct {
	mu      sync.Mutex
	windows []*fakeProgress
	opened  []string
	failed  []error
	w       *ReopenWindow

	clock   time.Time
	step    time.Duration // the clock advances by step on every look
	reject  error         // a dialog program that refuses the button ends such a window at once with it
	openErr error         // what the opener answers
}

func newWindowFixture(t *testing.T) *windowFixture {
	t.Helper()
	f := &windowFixture{clock: time.Unix(1_800_000_000, 0), step: 10 * time.Second}
	f.w = &ReopenWindow{
		Open: func(button bool) (Progress, error) {
			p := &fakeProgress{button: button, done: make(chan struct{})}
			f.mu.Lock()
			f.windows = append(f.windows, p)
			reject := f.reject
			f.mu.Unlock()
			if button && reject != nil {
				p.end(reject)
			}
			return p, nil
		},
		Pressed:  func(err error) bool { return errors.Is(err, errPressed) },
		Canceled: func(err error) bool { return errors.Is(err, errCanceled) },
		Now: func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.clock = f.clock.Add(f.step)
			return f.clock
		},
		OpenAddress: func(a string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.opened = append(f.opened, a)
			return f.openErr
		},
		Failed: func(err error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.failed = append(f.failed, err)
		},
	}
	return f
}

func (f *windowFixture) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.windows)
}

func (f *windowFixture) last() *fakeProgress {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.windows[len(f.windows)-1]
}

func (f *windowFixture) openedAddresses() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.opened...)
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The Linux sign-in window has "Open in browser" exactly while its text has
// an address; the button opens that address again and shows the window again
// with the same text. Nothing is opened without the press (the command opened
// the address once by itself), and only closing the window ends it.
func TestLinuxSignInWindowReopensTheAddress(t *testing.T) {
	f := newWindowFixture(t)
	if f.count() != 0 {
		t.Fatalf("%d windows before the first text", f.count())
	}
	f.w.Text("Waiting for the Worker to show the sign-in...")
	if f.count() != 1 || f.last().button {
		t.Fatalf("first text without an address: %d windows, button %v; want one without the button", f.count(), f.last().button)
	}
	f.w.Text("Waiting for the Worker to show the sign-in... ")
	if f.count() != 1 {
		t.Fatalf("a text without an address replaced the window")
	}
	text, _ := SignInText(Status{HubURL: "https://minion.example", Registration: &Registration{
		State: "awaiting_login", Method: "device", Address: "https://minion.example/device", SignInCode: "ABCD-EFGH",
	}})
	f.w.Text(text)
	if f.count() != 2 || !f.last().button || f.last().lastText() != text {
		t.Fatalf("text with an address: %d windows, button %v, text %q", f.count(), f.last().button, f.last().lastText())
	}
	if got := f.openedAddresses(); len(got) != 0 {
		t.Fatalf("addresses opened without a press: %v", got)
	}
	select {
	case <-f.w.Done():
		t.Fatal("replacing the window ended the sign-in window")
	default:
	}

	pressed := f.last()
	pressed.end(errPressed)
	waitFor(t, "the reopened window", func() bool { return f.count() == 3 })
	waitFor(t, "the opened address", func() bool { return len(f.openedAddresses()) == 1 })
	if got := f.openedAddresses()[0]; got != "https://minion.example/device" {
		t.Errorf("opened %q", got)
	}
	if again := f.last(); !again.button || again.lastText() != text {
		t.Errorf("reopened window: button %v, text %q; want the button and the same text", again.button, again.lastText())
	}

	final, _ := SignInText(Status{Name: "desk", Paired: true, Connection: struct {
		State string `json:"state"`
		Live  bool   `json:"live"`
	}{State: "connected", Live: true}})
	f.w.Text(final)
	f.w.Complete()
	if f.count() != 4 || f.last().button || !f.last().completed || f.last().lastText() != final {
		t.Fatalf("final text: %d windows, button %v, completed %v", f.count(), f.last().button, f.last().completed)
	}
	f.last().end(nil)
	waitFor(t, "the end of the window", func() bool {
		select {
		case <-f.w.Done():
			return true
		default:
			return false
		}
	})
	if got := f.openedAddresses(); len(got) != 1 {
		t.Errorf("addresses opened: %v; want only the one of the press", got)
	}
}

// Close (the person) ends the window while it has the button too.
func TestLinuxSignInWindowCloseEnds(t *testing.T) {
	f := newWindowFixture(t)
	f.w.Text("Sign in at https://minion.example/r\n\nOpen this address:\n\nhttps://minion.example/r\n")
	f.last().end(errCanceled)
	waitFor(t, "the end of the window", func() bool {
		select {
		case <-f.w.Done():
			return true
		default:
			return false
		}
	})
	if f.count() != 1 || len(f.openedAddresses()) != 0 {
		t.Errorf("%d windows, opened %v; want no new window and nothing opened", f.count(), f.openedAddresses())
	}
}

// A first text that already has the address opens one window with the
// button (no window is replaced), and after the person closed the window a
// later text opens none.
func TestLinuxSignInWindowFirstTextAndAfterClose(t *testing.T) {
	f := newWindowFixture(t)
	f.w.Text("Sign in at https://minion.example/r\n\nOpen this address:\n\nhttps://minion.example/r\n")
	if f.count() != 1 || !f.last().button {
		t.Fatalf("%d windows, button %v; want one window with the button", f.count(), f.last().button)
	}
	f.last().end(nil)
	waitFor(t, "the end of the window", func() bool {
		select {
		case <-f.w.Done():
			return true
		default:
			return false
		}
	})
	f.w.Text("Confirmation code: 123456\n\nWaiting for approval.")
	if f.count() != 1 {
		t.Errorf("%d windows after the person closed the window; want no new one", f.count())
	}
}

func signInWaiting() string {
	return "Sign in at https://minion.example/r\n\nOpen this address:\n\nhttps://minion.example/r\n"
}

func isDone(w *ReopenWindow) bool {
	select {
	case <-w.Done():
		return true
	default:
		return false
	}
}

// A dialog program that refuses --extra-button ends that window at once: the
// sign-in window goes on without the button (its first line has the
// address) and is not taken for closed, also when the program reports the
// refusal as a cancel.
func TestLinuxSignInWindowFallsBackWithoutTheButton(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		step time.Duration
	}{
		{"usage error", errUsage, 10 * time.Second},
		{"immediate cancel", errCanceled, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWindowFixture(t)
			f.reject, f.step = tc.err, tc.step
			text := signInWaiting()
			f.w.Text(text)
			waitFor(t, "the window without the button", func() bool { return f.count() == 2 })
			if f.windows[0].button != true || f.last().button || f.last().lastText() != text {
				t.Fatalf("windows: first button %v, second button %v text %q", f.windows[0].button, f.last().button, f.last().lastText())
			}
			if SignInAddress(f.last().lastText()) == "" || isDone(f.w) {
				t.Fatalf("address shown: %q, ended: %v; want the address and a window that goes on", f.last().lastText(), isDone(f.w))
			}
			f.w.Text("Code: ABCD at https://minion.example/d\n\nhttps://minion.example/d\n")
			if f.count() != 2 || f.last().button {
				t.Errorf("a later address asked for the button again: %d windows", f.count())
			}
			if len(f.openedAddresses()) != 0 {
				t.Errorf("opened %v without a press", f.openedAddresses())
			}
		})
	}
}

// The person's Close and "Open in browser" on a window that a status refresh
// replaces at the same moment are handled before the window is replaced:
// Close still ends the sign-in window, the press still opens the address.
// The watcher of the window is held inside Close, so Text runs first.
func TestLinuxSignInWindowRefreshNeverUndoesTheAction(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		windows int
		ended   bool
		opened  int
	}{
		{"close", errCanceled, 1, true, 0},
		{"open in browser", errPressed, 2, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWindowFixture(t)
			f.w.Text(signInWaiting())
			first := f.last()
			first.mu.Lock()
			first.gate, first.inClose = make(chan struct{}), make(chan struct{})
			first.mu.Unlock()
			first.end(tc.err)
			<-first.inClose // the watcher waits inside Close
			f.w.Text("Confirmation code: 123456\n\nWaiting for approval.")
			if f.count() != tc.windows || isDone(f.w) != tc.ended || len(f.openedAddresses()) != tc.opened {
				t.Fatalf("after the refresh: %d windows, ended %v, opened %v", f.count(), isDone(f.w), f.openedAddresses())
			}
			close(first.gate)
			time.Sleep(50 * time.Millisecond) // the watcher finds the action handled
			if f.count() != tc.windows || isDone(f.w) != tc.ended || len(f.openedAddresses()) != tc.opened {
				t.Fatalf("after the watcher: %d windows, ended %v, opened %v", f.count(), isDone(f.w), f.openedAddresses())
			}
			if tc.opened == 1 && f.openedAddresses()[0] != "https://minion.example/r" {
				t.Errorf("opened %v, want the address the person saw", f.openedAddresses())
			}
		})
	}
}

// An opener that fails puts the address to open by hand on the first line of
// the same window; no other window opens.
func TestLinuxSignInWindowShowsOpenerFailure(t *testing.T) {
	f := newWindowFixture(t)
	f.openErr = errors.New("xdg-open failed (exit status 3); open https://minion.example/r yourself")
	f.w.Text(signInWaiting())
	f.last().end(errPressed)
	waitFor(t, "the hint", func() bool {
		return f.count() == 2 && strings.HasPrefix(f.last().lastText(), "The browser did not open: xdg-open failed")
	})
	if first := strings.SplitN(f.last().lastText(), "\n", 2)[0]; !strings.Contains(first, "https://minion.example/r") {
		t.Errorf("first line %q has no address", first)
	}
	if len(f.failed) != 0 || isDone(f.w) {
		t.Errorf("failure dialogs %v, ended %v", f.failed, isDone(f.w))
	}
}
