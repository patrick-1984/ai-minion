//go:build !(darwin && !cgo) && !(linux && arm)

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	"fyne.io/systray"
	"github.com/ncruces/zenity"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/tray"
)

const pollEvery = 5 * time.Second

// registerChooseOp is the local operation that answers the provider choice
// of a registration (agent.OpLocalRegisterChoose).
const registerChooseOp = "worker_register_choose"

// dialogs are the native dialogs of zenity (a Windows dialog, osascript on
// macOS, the zenity program on Linux).
type dialogs struct{}

// Connect asks for the Hub address, then for the invitation code (hidden);
// "Sign in" answers with no code.
func (dialogs) Connect() (string, string, bool) {
	server, err := zenity.Entry("The address of your Hub, such as https://hub.example:",
		zenity.Title("Minion: connect to a Hub"), zenity.OKLabel("Next"))
	if err != nil {
		return "", "", false
	}
	code, err := zenity.Entry(tray.CodeEntryText(), zenity.Title("Minion: connect to a Hub"), zenity.HideText(),
		zenity.OKLabel("Connect"), zenity.ExtraButton(tray.SignInLabel()))
	if errors.Is(err, zenity.ErrExtraButton) {
		return server, "", true
	}
	return server, code, err == nil
}

// HubKey asks for the Hub key; an empty answer leaves it out.
func (dialogs) HubKey() (string, bool) {
	key, err := zenity.Entry(tray.HubKeyEntryText(), zenity.Title("Minion: connect to a Hub"), zenity.OKLabel("Next"))
	return key, err == nil
}

// SignIn opens the sign-in window: a progress dialog whose text follows the
// registration. The progress window of Windows shows only the first line of
// the text: there a text with more lines (the address, the code, the reason of
// a refusal) is also shown whole in a message box with an action that opens
// the address; a newer text closes the box that is open and takes its place.
// On Linux and the other desktops of the zenity program the window itself has
// "Open in browser" while there is an address (tray.ReopenWindow).
func (dialogs) SignIn() (tray.Window, bool) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		w := &tray.ReopenWindow{
			Open: func(button bool) (tray.Progress, error) {
				opts := []zenity.Option{zenity.Title("Minion: sign in"), zenity.Pulsate(), zenity.CancelLabel("Close")}
				if button {
					opts = append(opts, zenity.ExtraButton("Open in browser"))
				}
				return zenity.Progress(opts...)
			},
			Pressed:     func(err error) bool { return errors.Is(err, zenity.ErrExtraButton) },
			Canceled:    func(err error) bool { return errors.Is(err, zenity.ErrCanceled) },
			OpenAddress: tray.OpenAddress,
			Failed:      zenityError,
		}
		// The window opens with the first text; Failed reports a window
		// that cannot be shown.
		return w, true
	}
	d, err := zenity.Progress(zenity.Title("Minion: sign in"), zenity.Pulsate(), zenity.CancelLabel("Close"))
	if err != nil {
		zenityError(err)
		return nil, false
	}
	w := progressWindow{d: d}
	if runtime.GOOS == "windows" {
		w.details = make(chan string, 1)
		go func() {
			var stop context.CancelFunc
			defer func() {
				if stop != nil {
					stop()
				}
			}()
			for {
				select {
				case <-d.Done():
					return
				case text := <-w.details:
					// Every new state retires the box of the previous one; a
					// one-line state (the registration is over) opens none.
					if stop != nil {
						stop()
						stop = nil
					}
					if !tray.SignInDetails(text) {
						continue
					}
					ctx, cancel := context.WithCancel(context.Background())
					stop = cancel
					go signInDetails(ctx, text)
				}
			}
		}()
	}
	return w, true
}

// signInDetails shows the whole text of the sign-in window until ctx ends or
// the person closes it; "Open in browser" opens its address.
func signInDetails(ctx context.Context, text string) {
	opts := []zenity.Option{zenity.Title("Minion: sign in"), zenity.Context(ctx)}
	addr := tray.SignInAddress(text)
	if addr != "" {
		opts = append(opts, zenity.OKLabel("Close"), zenity.ExtraButton("Open in browser"))
	}
	if err := zenity.Info(text, opts...); errors.Is(err, zenity.ErrExtraButton) {
		if err := tray.OpenAddress(addr); err != nil {
			zenityError(err)
		}
	}
}

// ChooseProvider asks which identity provider to sign in with.
func (dialogs) ChooseProvider(names []string) (int, bool) {
	labels, _ := tray.PickLabels(names)
	out, err := zenity.List("This Hub offers several identity providers. Sign in with:", labels,
		zenity.Title("Minion: sign in"), zenity.OKLabel("Sign in"))
	if err != nil {
		if !errors.Is(err, zenity.ErrCanceled) {
			zenityError(err)
		}
		return 0, false
	}
	for i, l := range labels {
		if l == out {
			return i, true
		}
	}
	// Sign in without a selection (the Windows list allows it): ask again.
	return -1, true
}

// progressWindow is the sign-in window; details, when not nil, takes the
// texts for the message box.
type progressWindow struct {
	d       zenity.ProgressDialog
	details chan string
}

func (w progressWindow) Text(text string) {
	_ = w.d.Text(text)
	if w.details == nil {
		return
	}
	select { // only the newest text waits
	case <-w.details:
	default:
	}
	select {
	case w.details <- text:
	default:
	}
}
func (w progressWindow) Complete()             { _ = w.d.Complete() }
func (w progressWindow) Done() <-chan struct{} { return w.d.Done() }

func (dialogs) Confirm(text string) bool {
	return zenity.Question(text, zenity.Title("Minion"), zenity.OKLabel("Yes"), zenity.CancelLabel("No")) == nil
}

func (dialogs) Pick(text string, all, checked []string) ([]string, bool) {
	// Labels never start with a dash: zenity would read such a name as an option.
	labels, name := tray.PickLabels(all)
	var pre []string
	for _, c := range checked {
		for i, n := range all {
			if n == c {
				pre = append(pre, labels[i])
			}
		}
	}
	out, err := zenity.ListMultiple(text, labels, zenity.Title("Minion: shared sessions"),
		zenity.DefaultItems(pre...), zenity.OKLabel("Save"))
	if err != nil {
		if !errors.Is(err, zenity.ErrCanceled) {
			zenityError(err)
		}
		return nil, false
	}
	var names []string
	for _, l := range out {
		if n, ok := name(l); ok {
			names = append(names, n)
		}
	}
	return names, true
}

func (dialogs) Mode(text, current string, canSelect bool) (string, bool) {
	const keep, all, none, sel = "Keep the current choice", "Share all sessions", "Share no session", "Stop sharing some of the shared sessions..."
	items := []string{keep, all, none}
	if canSelect {
		items = append(items, sel)
	}
	out, err := zenity.List(text+" Now: "+current+".", items,
		zenity.Title("Minion: shared sessions"), zenity.OKLabel("Save"))
	if err != nil {
		if !errors.Is(err, zenity.ErrCanceled) {
			zenityError(err)
		}
		return "", false
	}
	switch out {
	case all:
		return "all", true
	case none:
		return "none", true
	case sel:
		return "select", true
	}
	return "keep", true
}

func zenityError(err error) {
	_ = zenity.Error("The dialog failed: "+err.Error(), zenity.Title("Minion"))
}

func (dialogs) Info(text string)  { _ = zenity.Info(text, zenity.Title("Minion")) }
func (dialogs) Error(text string) { _ = zenity.Error(text, zenity.Title("Minion")) }

// menu is the tray menu; Show is called from any goroutine.
type menu struct {
	status, hub, keys         *systray.MenuItem
	start, stop, pause        *systray.MenuItem
	paused                    atomic.Bool // what the Pause item shows now
	setup, share, newSessions *systray.MenuItem
}

func (m *menu) Show(s tray.Status, err error) {
	if err != nil {
		systray.SetIcon(iconBytes(colorRed))
		systray.SetTooltip("Minion: " + err.Error())
		m.status.SetTitle("minion: " + err.Error())
		return
	}
	switch {
	case s.Mismatch():
		systray.SetIcon(iconBytes(colorRed))
	case s.Running() && !s.Paused:
		systray.SetIcon(iconBytes(colorGreen))
	default:
		systray.SetIcon(iconBytes(colorGray))
	}
	systray.SetTooltip("Minion: " + s.StatusLine())
	m.status.SetTitle(s.StatusLine())
	m.hub.SetTitle(s.HubLine())
	m.keys.SetTitle(s.KeysLine())
	if s.Running() {
		m.start.Disable()
		m.stop.Enable()
	} else {
		m.start.Enable()
		m.stop.Disable()
	}
	m.paused.Store(s.Paused)
	if s.Paused {
		m.pause.SetTitle("Resume")
	} else {
		m.pause.SetTitle("Pause")
	}
	if s.NewSessions == "off" {
		m.newSessions.Uncheck()
	} else {
		m.newSessions.Check()
	}
}

func runTray() error {
	path, err := tray.FindMinion()
	if err != nil {
		return err
	}
	desktop := tray.CheckDesktop(runtime.GOOS, os.Getenv, zenity.IsAvailable())
	for _, l := range desktop.Logs {
		fmt.Fprintln(os.Stderr, "minion-tray:", l)
	}
	m := &menu{}
	c := &tray.Controller{R: tray.ExecRunner{Path: path}, D: dialogs{}, V: m, SendChoice: func(ctx context.Context, id string) error {
		_, err := client.Local().Call(ctx, registerChooseOp, map[string]string{"provider_id": id})
		return err
	}}
	ctx, cancel := context.WithCancel(context.Background())
	systray.Run(func() {
		systray.SetIcon(iconBytes(colorGray))
		systray.SetTitle("Minion")
		m.status = systray.AddMenuItem("Minion", "")
		m.hub = systray.AddMenuItem("Hub: ?", "The Hub this Worker is paired with")
		m.keys = systray.AddMenuItem("Hub key: ?", "Compare these six words with the ones the Hub shows")
		m.status.Disable()
		m.hub.Disable()
		m.keys.Disable()
		if desktop.MenuLine != "" {
			// The dialogs cannot say that their program is missing.
			systray.AddMenuItem(desktop.MenuLine, "sudo apt install "+tray.DialogPackage+", or sudo dnf install "+
				tray.DialogPackage+"; then start the tray again").Disable()
		}
		systray.AddSeparator()
		m.start = systray.AddMenuItem("Start", "minion worker start")
		m.stop = systray.AddMenuItem("Stop", "minion worker down")
		m.pause = systray.AddMenuItem("Pause", "minion worker pause / resume")
		systray.AddSeparator()
		m.setup = systray.AddMenuItem(tray.SetupItem())
		m.share = systray.AddMenuItem("Shared sessions...", "minion worker config share")
		m.newSessions = systray.AddMenuItemCheckbox("Allow new sessions", "minion worker config set allow_new_sessions", true)
		systray.AddSeparator()
		refresh := systray.AddMenuItem("Refresh", "minion worker status --json")
		quit := systray.AddMenuItem("Quit tray", "Closes the tray only; the Worker keeps running")
		go c.Refresh()
		go c.Poll(ctx, pollEvery)
		go func() {
			for {
				select {
				case <-m.start.ClickedCh:
					go c.Start()
				case <-m.stop.ClickedCh:
					go c.Stop()
				case <-m.pause.ClickedCh:
					go c.SetPaused(!m.paused.Load())
				case <-m.setup.ClickedCh:
					go c.Setup()
				case <-m.share.ClickedCh:
					go c.ShareSessions()
				case <-m.newSessions.ClickedCh:
					// The target is the opposite of the box as shown.
					next := "off"
					if !m.newSessions.Checked() {
						next = "on"
					}
					go c.SetNewSessions(next)
				case <-refresh.ClickedCh:
					go c.Refresh()
				case <-quit.ClickedCh:
					systray.Quit()
					return
				}
			}
		}()
	}, cancel)
	return nil
}
