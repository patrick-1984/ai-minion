package tray

import (
	"sync"
	"sync/atomic"
	"time"
)

// Progress is one native progress window (a zenity.ProgressDialog): Close
// ends it, or, after it ended, reports how (see [ReopenWindow]).
type Progress interface {
	Text(text string) error
	Complete() error
	Close() error
	Done() <-chan struct{}
}

// quickEnd is how soon after it opened a window with the button that ends is
// taken for a dialog program that refused the button: nobody closes a window
// that fast.
const quickEnd = time.Second

// ReopenWindow is the sign-in window of the Linux desktops. The progress
// window of the zenity program has one button of its own besides Close:
// while the text has an address to open ([SignInAddress]) the window has
// "Open in browser", which opens the address again (the command already
// opened it once by itself) and shows the window again with the same text.
// When the text gains or loses its address, the window is replaced by one
// with or without that button. No other window is opened, so the sign-in
// asks nothing more than before. The first window opens with the first text,
// so that it has the button from the start when that text has the address.
//
// A dialog program that does not know the button ends the window at once
// with an error (or a cancel within [quickEnd]): from then on the window has
// no button, and its first line still shows the address. That is never taken
// for the person closing it. Done is closed when the person closed the window.
type ReopenWindow struct {
	// Open opens a progress window, with the button "Open in browser" when
	// button is true.
	Open func(button bool) (Progress, error)
	// Pressed reports whether the error of an ended window is the press of
	// that button (zenity.ErrExtraButton).
	Pressed func(err error) bool
	// Canceled reports whether the error of an ended window is its Close
	// button (zenity.ErrCanceled).
	Canceled func(err error) bool
	// OpenAddress opens an address in the browser ([OpenAddress]). A failure
	// is shown in the window itself, on its first line.
	OpenAddress func(address string) error
	// Failed shows a window that could not be opened.
	Failed func(err error)
	// Now is the clock; nil means time.Now.
	Now func() time.Time

	mu       sync.Mutex
	cur      *window
	gen      int  // the generation of cur; an ended window of an older one was handled
	noButton bool // the dialog program refused the button
	text     string
	complete bool
	ended    bool // closed by the person, or a window could not be opened
	done     chan struct{}
	initOnce sync.Once
	once     sync.Once
}

// window is one native window and when it opened and ended.
type window struct {
	p      Progress
	button bool
	opened time.Time
	endAt  atomic.Int64 // UnixNano when its Done was seen; 0 before
}

// end is how a window ended.
type end int

const (
	endClosed      end = iota // the person closed it
	endPressed                // the person pressed "Open in browser"
	endUnsupported            // the dialog program refused the button
)

func (w *ReopenWindow) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

// init makes the channel of Done.
func (w *ReopenWindow) init() { w.initOnce.Do(func() { w.done = make(chan struct{}) }) }

// endOf tells how win ended with err.
func (w *ReopenWindow) endOf(win *window, err error) end {
	if !win.button {
		return endClosed
	}
	if w.Pressed != nil && w.Pressed(err) {
		return endPressed
	}
	at := w.now()
	if n := win.endAt.Load(); n != 0 {
		at = time.Unix(0, n)
	}
	canceled := err == nil || (w.Canceled != nil && w.Canceled(err))
	if !canceled || at.Sub(win.opened) < quickEnd {
		return endUnsupported
	}
	return endClosed
}

// openLocked opens a window with the button (unless the program refused it)
// or without, and shows the current text in it.
func (w *ReopenWindow) openLocked(button bool) error {
	button = button && !w.noButton
	p, err := w.Open(button)
	if err != nil {
		return err
	}
	w.gen++
	win := &window{p: p, button: button, opened: w.now()}
	w.cur = win
	if w.text != "" {
		_ = p.Text(w.text)
	}
	if w.complete {
		_ = p.Complete()
	}
	go w.watch(win, w.gen)
	return nil
}

// endLocked ends the sign-in window: the person closed it, or no window can
// be shown.
func (w *ReopenWindow) endLocked(err error) {
	w.cur, w.ended = nil, true
	if err == nil {
		w.finish()
		return
	}
	go func() { // the failure is a dialog: not under the lock
		if w.Failed != nil {
			w.Failed(err)
		}
		w.finish()
	}()
}

// watch waits for the window of generation gen to end.
func (w *ReopenWindow) watch(win *window, gen int) {
	<-win.p.Done()
	win.endAt.Store(w.now().UnixNano())
	err := win.p.Close()
	w.mu.Lock()
	if gen != w.gen || w.ended { // already handled by Text
		w.mu.Unlock()
		return
	}
	w.gen++
	var addr string
	switch w.endOf(win, err) {
	case endClosed:
		w.endLocked(nil)
		w.mu.Unlock()
		return
	case endUnsupported:
		w.noButton = true
	case endPressed:
		addr = SignInAddress(w.text)
	}
	text := w.text
	if oerr := w.openLocked(win.button); oerr != nil {
		w.endLocked(oerr)
	}
	w.mu.Unlock()
	w.openAddress(addr, text)
}

// openAddress opens addr (when not empty), the address of text; a failure
// goes on the first line of the window while it still shows text.
func (w *ReopenWindow) openAddress(addr, text string) {
	if addr == "" {
		return
	}
	err := w.OpenAddress(addr)
	if err == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.ended && w.cur != nil && w.text == text {
		_ = w.cur.p.Text("The browser did not open: " + err.Error() + "\n\n" + text)
	}
}

func (w *ReopenWindow) finish() {
	w.init()
	w.once.Do(func() { close(w.done) })
}

// Text implements [Window]. The first text opens the window; a text that
// gains or loses the address to open replaces it. What the person did in the
// window being replaced (Close, "Open in browser") is handled first, so a
// refresh never undoes it.
func (w *ReopenWindow) Text(text string) {
	w.mu.Lock()
	if w.ended {
		w.mu.Unlock()
		return
	}
	prev := w.text
	w.text = text
	button := SignInAddress(text) != "" && !w.noButton
	if w.cur != nil && button == w.cur.button {
		_ = w.cur.p.Text(text)
		w.mu.Unlock()
		return
	}
	var addr string
	if old := w.cur; old != nil {
		w.gen++ // its watcher sees that it was handled here
		// Close ends a window that still runs (no error); a window the
		// person ended already reports how.
		if err := old.p.Close(); err != nil {
			switch w.endOf(old, err) {
			case endClosed:
				w.endLocked(nil)
				w.mu.Unlock()
				return
			case endUnsupported:
				w.noButton = true
			case endPressed:
				addr = SignInAddress(prev)
			}
		}
	}
	if err := w.openLocked(button); err != nil {
		w.endLocked(err)
	}
	w.mu.Unlock()
	w.openAddress(addr, text)
}

// Complete implements [Window].
func (w *ReopenWindow) Complete() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.complete = true
	if w.cur != nil {
		_ = w.cur.p.Complete()
	}
}

// Done implements [Window].
func (w *ReopenWindow) Done() <-chan struct{} {
	w.init()
	return w.done
}
