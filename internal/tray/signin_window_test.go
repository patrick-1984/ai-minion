package tray

import (
	"errors"
	"sync"
	"testing"
	"time"
)

var errPressed = errors.New("extra button")

// fakeProgress is one progress window; end is the person ending it.
type fakeProgress struct {
	button bool

	mu        sync.Mutex
	texts     []string
	completed bool
	err       error
	once      sync.Once
	done      chan struct{}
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
}

func newWindowFixture(t *testing.T) *windowFixture {
	t.Helper()
	f := &windowFixture{}
	f.w = &ReopenWindow{
		Open: func(button bool) (Progress, error) {
			p := &fakeProgress{button: button, done: make(chan struct{})}
			f.mu.Lock()
			f.windows = append(f.windows, p)
			f.mu.Unlock()
			return p, nil
		},
		Pressed: func(err error) bool { return errors.Is(err, errPressed) },
		OpenAddress: func(a string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.opened = append(f.opened, a)
			return nil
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
	f.last().end(errors.New("canceled"))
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
