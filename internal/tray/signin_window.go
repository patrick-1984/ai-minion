package tray

import (
	"sync"
)

// Progress is one native progress window (a zenity.ProgressDialog): Close
// ends it, or, after it ended, reports how (see [ReopenWindow]).
type Progress interface {
	Text(text string) error
	Complete() error
	Close() error
	Done() <-chan struct{}
}

// ReopenWindow is the sign-in window of the Linux desktops. The progress
// window of the zenity program has one button of its own besides Close:
// while the text has an address to open ([SignInAddress]) the window has
// "Open in browser", which opens the address again (the command already
// opened it once by itself) and shows the window again with the same text.
// When the text gains or loses its address, the window is replaced by one
// with or without that button. No other window is opened, so the sign-in
// asks nothing more than before. The first window opens with the first text,
// so that it has the button from the start when that text has the address.
// Done is closed when the person closed the window.
type ReopenWindow struct {
	// Open opens a progress window, with the button "Open in browser" when
	// button is true.
	Open func(button bool) (Progress, error)
	// Pressed reports whether the error of an ended window is the press of
	// that button (zenity.ErrExtraButton).
	Pressed func(err error) bool
	// OpenAddress opens an address in the browser ([OpenAddress]).
	OpenAddress func(address string) error
	// Failed shows a failure (an address that could not be opened, a window
	// that could not be shown again).
	Failed func(err error)

	mu       sync.Mutex
	cur      Progress
	gen      int // the window of cur; an ended window of an older one was replaced
	button   bool
	text     string
	complete bool
	ended    bool // closed by the person, or a window could not be opened
	done     chan struct{}
	initOnce sync.Once
	once     sync.Once
}

// init makes the channel of Done.
func (w *ReopenWindow) init() { w.initOnce.Do(func() { w.done = make(chan struct{}) }) }

// openLocked opens a window with or without the button and shows the current
// text in it.
func (w *ReopenWindow) openLocked(button bool) error {
	p, err := w.Open(button)
	if err != nil {
		return err
	}
	w.gen++
	w.cur, w.button = p, button
	if w.text != "" {
		_ = p.Text(w.text)
	}
	if w.complete {
		_ = p.Complete()
	}
	go w.watch(p, w.gen)
	return nil
}

// watch waits for the window of generation gen to end.
func (w *ReopenWindow) watch(p Progress, gen int) {
	<-p.Done()
	err := p.Close()
	w.mu.Lock()
	if gen != w.gen { // replaced by Text: not closed by the person
		w.mu.Unlock()
		return
	}
	if w.Pressed != nil && w.Pressed(err) && w.button {
		addr := SignInAddress(w.text)
		if oerr := w.openLocked(w.button); oerr != nil {
			w.cur, w.ended = nil, true
			w.mu.Unlock()
			w.fail(oerr)
			w.finish()
			return
		}
		w.mu.Unlock()
		if addr != "" {
			if err := w.OpenAddress(addr); err != nil {
				w.fail(err)
			}
		}
		return
	}
	w.ended = true
	w.mu.Unlock()
	w.finish()
}

func (w *ReopenWindow) fail(err error) {
	if w.Failed != nil {
		w.Failed(err)
	}
}

func (w *ReopenWindow) finish() {
	w.init()
	w.once.Do(func() { close(w.done) })
}

// Text implements [Window]. The first text opens the window; a text that
// gains or loses the address to open replaces it.
func (w *ReopenWindow) Text(text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ended {
		return
	}
	w.text = text
	button := SignInAddress(text) != ""
	if w.cur != nil && button == w.button {
		_ = w.cur.Text(text)
		return
	}
	if old := w.cur; old != nil {
		w.gen++ // the watcher of the old window sees that it was replaced
		_ = old.Close()
	}
	if err := w.openLocked(button); err != nil {
		w.cur, w.ended = nil, true
		go func() {
			w.fail(err)
			w.finish()
		}()
	}
}

// Complete implements [Window].
func (w *ReopenWindow) Complete() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.complete = true
	if w.cur != nil {
		_ = w.cur.Complete()
	}
}

// Done implements [Window].
func (w *ReopenWindow) Done() <-chan struct{} {
	w.init()
	return w.done
}
