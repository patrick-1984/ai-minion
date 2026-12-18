// Package tray is the logic of the desktop tray (cmd/minion-tray): what the
// menu shows and which `minion` command each menu item runs. It imports no GUI
// library; the menu and the dialogs are behind the Dialogs and View
// interfaces, so the handlers are tested with a fake `minion` child process.
//
// Every action is a `minion` command; the tray reads nothing but the output of
// `minion worker status --json`.
//
// "Connect to a Hub..." takes the Hub address and an invitation code. The
// button "Sign in" (or an empty code) signs in instead: the tray runs
// `minion worker up --server=<address> --register`, which hands the
// registration to the Worker it starts (and opens the sign-in address in the
// browser), and a window shows what the status says of the
// registration: the address and the sign-in code, then the account, the
// confirmation code and the state, until the Worker is registered and
// connected or the window is closed.
package tray

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// CommandTimeout bounds every `minion` child process.
const CommandTimeout = 30 * time.Second

// signInEvery is the pause between two looks at the status while the sign-in
// window is open.
const signInEvery = 2 * time.Second

// Runner runs one `minion` command: argv without the program, optional stdin.
type Runner interface {
	Run(ctx context.Context, stdin string, args ...string) (stdout string, err error)
}

// CmdError is a failed command; Message is its standard error (or output).
type CmdError struct {
	Args    []string
	Message string
	Err     error
}

func (e *CmdError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("minion %s: %v", strings.Join(e.Args, " "), e.Err)
}

func (e *CmdError) Unwrap() error { return e.Err }

// ExecRunner runs the installed minion binary with a timeout.
type ExecRunner struct {
	Path    string
	Timeout time.Duration
}

// Run implements Runner.
func (r ExecRunner) Run(ctx context.Context, stdin string, args ...string) (string, error) {
	t := r.Timeout
	if t <= 0 {
		t = CommandTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.Path, args...)
	cmd.WaitDelay = 2 * time.Second
	hideWindow(cmd, len(args) > 1 && args[0] == "worker" && args[1] == "up")
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			msg = fmt.Sprintf("minion %s did not finish in %s", strings.Join(args, " "), t)
		}
		return out.String(), &CmdError{Args: args, Message: msg, Err: err}
	}
	return out.String(), nil
}

// FindMinion returns the minion next to the tray binary, else the one on PATH.
func FindMinion() (string, error) {
	name := "minion"
	if runtime.GOOS == "windows" {
		name = "minion.exe"
	}
	if self, err := os.Executable(); err == nil {
		sib := filepath.Join(filepath.Dir(self), name)
		if st, err := os.Stat(sib); err == nil && !st.IsDir() {
			return sib, nil
		}
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("minion is not installed next to the tray or on PATH: install it first (see docs/guides/tray.md)")
	}
	return p, nil
}

// Status is the part of `minion worker status --json` the tray uses.
type Status struct {
	Name         string `json:"name"`
	Mode         string `json:"mode"`
	HubURL       string `json:"hub_url"`
	Paired       bool   `json:"paired"`
	Paused       bool   `json:"paused"`
	NewSessions  string `json:"new_sessions"`
	Sessions     *int   `json:"sessions"`
	SessionHost  string `json:"session_host"`
	HubWords     string `json:"hub_fingerprint_words"`
	HubCheck     string `json:"hub_check"`
	HubCheckText string `json:"hub_check_text"`
	Alarm        string `json:"alarm"`
	Approval     string `json:"approval"`
	// Registration is the registration the running Worker waits in (epic
	// E2); nil when there is none.
	Registration *Registration `json:"registration"`
	Share        struct {
		Mode     string   `json:"mode"`
		Sessions []string `json:"sessions"`
	} `json:"share"`
	Connection struct {
		State string `json:"state"`
		Live  bool   `json:"live"`
	} `json:"connection"`
}

// Registration is the part of the registration in `minion worker status
// --json` that the sign-in window shows.
type Registration struct {
	State     string `json:"state"`
	Providers []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"providers"`
	Method           string `json:"method"`
	Address          string `json:"address"`
	SignInCode       string `json:"signin_code"`
	Account          string `json:"account"`
	ConfirmationCode string `json:"confirmation_code"`
	ApproveURL       string `json:"approve_url"`
	Refused          string `json:"refused"`
	Error            string `json:"error"`
}

// SignInText is what the sign-in window shows for s; final is true when the
// registration is over (registered and connected, or ended). A code the
// person needs is on the first line, with the address to open, the reason
// of a refused sign-in and the account that signed in: the native progress
// windows of Windows, macOS and Linux show only that line (Windows also the
// whole text in a message box). The address also has a line of its own, the
// one [SignInAddress] finds.
func SignInText(s Status) (text string, final bool) {
	r := s.Registration
	name := s.Name
	if name == "" {
		name = "this Worker"
	}
	switch {
	case s.Paired && s.Connection.State == "connected":
		return "Registered as " + name + ". Connected.", true
	case s.Paired:
		return "Registered as " + name + ". Connecting to the Hub...", false
	case r == nil:
		return "Waiting for the Worker to show the sign-in...", false
	}
	refused, why := "", ""
	if r.Refused != "" {
		why = "the sign-in was refused (" + strings.ReplaceAll(r.Refused, "_", " ") + "); sign in again"
		refused = "The sign-in was refused (" + strings.ReplaceAll(r.Refused, "_", " ") + "). Sign in again.\n\n"
	}
	switch {
	case r.State == proto.RegisterAwaitingApproval:
		var b strings.Builder
		b.WriteString("Confirmation code: " + r.ConfirmationCode)
		if r.Account != "" {
			b.WriteString(", signed in as " + r.Account)
		}
		b.WriteString("\n")
		b.WriteString("\nWaiting for approval. A Hub admin approves it under \"Registration requests\".")
		if r.ApproveURL != "" {
			b.WriteString("\nWith a Hub account of your own you can approve it at " + r.ApproveURL +
				"\n(you will be asked for the confirmation code above).")
		}
		return b.String(), false
	case r.State != proto.RegisterAwaitingLogin:
		why := r.Error
		if why == "" {
			why = r.State
		}
		return "The registration ended: " + why, true
	case len(r.Providers) > 0:
		names := make([]string, 0, len(r.Providers))
		for _, p := range r.Providers {
			names = append(names, p.Name)
		}
		return refused + "This Hub offers several identity providers: " + strings.Join(names, ", ") +
			".\nChoose one in the window that opened, or in a terminal: minion worker up --server " + s.HubURL, false
	case r.Method == proto.SignInDevice:
		first := "Code: " + r.SignInCode
		if r.Address != "" {
			first += " at " + r.Address
		}
		if why != "" {
			first += " - " + why
		}
		return first + "\n" + refused + "Sign in to register this Worker.\nOpen this address in a browser on any device and " +
			"enter the code above:\n\n" + r.Address + "\n\nWaiting for sign-in...", false
	}
	first := "Sign in at " + r.Address
	if r.Refused != "" {
		first = "The sign-in was refused (" + strings.ReplaceAll(r.Refused, "_", " ") + "). Sign in again at " + r.Address
	}
	return first + "\n\nSign in to register this Worker.\nOpen this address in a browser on any device:\n\n" + r.Address +
		"\n\nWaiting for sign-in...", false
}

// SignInDetails reports whether a text of [SignInText] gets the Windows
// message box with the whole text: only a text of several lines does. A
// one-line text (registered, or the registration ended) still retires the
// box of the previous text, so that no old code or address stays open.
func SignInDetails(text string) bool {
	return strings.Contains(text, "\n")
}

// SignInAddress returns the address to open of a text of [SignInText]: the
// line that is an absolute http or https address with a host, or "".
func SignInAddress(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); webAddress(l) {
			return l
		}
	}
	return ""
}

// OpenAddress opens an absolute http or https address in the browser of the
// system (Windows: its URL handler; Linux: xdg-open; macOS: open). Anything
// else is refused before a program is started.
func OpenAddress(address string) error {
	if !webAddress(address) {
		return errors.New("not a web address")
	}
	return openAddress(address)
}

func webAddress(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil &&
		!strings.ContainsAny(s, " \t")
}

// Mismatch is true when the pinned Hub key was recorded as a mismatch or the
// running Worker refuses the key the Hub answers with.
func (s Status) Mismatch() bool {
	return s.HubCheck == "mismatch" || s.Alarm == "hub_identity_changed"
}

// Running is true when a running Worker answered.
func (s Status) Running() bool { return s.Connection.Live }

// SessionsCouldEnd is true when stopping or replacing the Worker may end open
// terminal sessions: a running Worker with a counted session, an unknown count
// or the ConPTY host (its sessions live inside the Worker); and, on Windows, a
// Worker that is set up but did not answer (a slow status pipe is not proof
// that nothing runs, and `worker down` signals the supervisor anyway). The
// status query can also miss a Worker of another profile or state directory,
// so on Windows an answer of "not running" never rules out a running Worker.
func (s Status) SessionsCouldEnd(goos string) bool {
	if !s.Running() {
		return goos == "windows"
	}
	return s.SessionHost == "conpty" || s.Sessions == nil || *s.Sessions > 0
}

// StatusLine is the first line of the menu.
func (s Status) StatusLine() string {
	switch {
	case !s.Running():
		if s.Paused {
			return "Worker stopped (paused)"
		}
		return "Worker stopped"
	case s.Paused:
		return "Worker running, paused"
	case s.Connection.State == "connected":
		return "Worker running, connected"
	default:
		return "Worker running, " + orDash(s.Connection.State)
	}
}

// HubLine is the Hub address line.
func (s Status) HubLine() string {
	if s.HubURL == "" || !s.Paired {
		return "Hub: not set up"
	}
	return "Hub: " + s.HubURL
}

// KeysLine is the six Hub key words, or a prominent MISMATCH.
func (s Status) KeysLine() string {
	if s.Mismatch() {
		if s.HubWords != "" {
			return "!! MISMATCH: the Hub key does not match the key this Worker pinned (pinned: " + s.HubWords + "). Do not trust this Hub !!"
		}
		return "!! MISMATCH: the Hub key changed. Do not trust this Hub !!"
	}
	if s.HubWords == "" {
		return "Hub key words: none"
	}
	return "Hub key: " + s.HubWords
}

func orDash(v string) string {
	if v == "" {
		return "-"
	}
	return v
}

// Dialogs are the native dialogs. A cancelled dialog returns ok false.
type Dialogs interface {
	// Connect asks for the Hub address and the invitation code (the code's
	// input hidden).
	Connect() (server, code string, ok bool)
	// HubKey asks for the Hub's key (its six words or 52 characters,
	// hub_fingerprint); empty when the person leaves it out.
	HubKey() (key string, ok bool)
	// Confirm asks a yes/no question.
	Confirm(text string) bool
	// Pick shows a checklist; checked names are preselected.
	Pick(text string, all, checked []string) (chosen []string, ok bool)
	// Mode asks which sharing rule to apply: "keep", "all", "none", or, when
	// canSelect, "select" (narrow the shared sessions).
	Mode(text, current string, canSelect bool) (mode string, ok bool)
	Info(text string)
	Error(text string)
	// SignIn opens the sign-in window; ok is false when it cannot be shown.
	SignIn() (w Window, ok bool)
	// ChooseProvider asks which identity provider to sign in with; index is
	// one of names, or -1 (with ok) when the person confirmed without
	// selecting one. ok is false when the person cancelled.
	ChooseProvider(names []string) (index int, ok bool)
}

// Window is a dialog whose text changes until the person closes it.
type Window interface {
	Text(text string)
	// Complete shows that the last text is final; the person closes the
	// window.
	Complete()
	// Done is closed when the person closed the window.
	Done() <-chan struct{}
}

// View receives what the menu should show.
type View interface {
	Show(s Status, err error)
}

// Controller maps menu items to minion commands.
type Controller struct {
	R Runner
	D Dialogs
	V View

	// GOOS is the host system; empty means runtime.GOOS.
	GOOS string
	// SignInEvery is the pause between two looks at the status while the
	// sign-in window is open; zero means 2 seconds.
	SignInEvery time.Duration
	// SendChoice gives the running Worker the identity provider the person
	// chose (the local operation worker_register_choose); nil asks nothing.
	SendChoice func(ctx context.Context, providerID string) error

	mu   sync.Mutex // one action at a time
	last Status
}

func (c *Controller) run(stdin string, args ...string) (string, error) {
	return c.R.Run(context.Background(), stdin, args...)
}

// Refresh runs `minion worker status --json` and updates the view.
func (c *Controller) Refresh() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refresh()
}

func (c *Controller) refresh() {
	out, err := c.run("", "worker", "status", "--json")
	var s Status
	if err == nil {
		if jerr := json.Unmarshal([]byte(out), &s); jerr != nil {
			err = fmt.Errorf("cannot read the status of minion: %w", jerr)
		}
	}
	if err == nil {
		c.last = s
	}
	c.V.Show(s, err)
}

// do runs one action, reports a failure in a dialog and refreshes.
func (c *Controller) do(stdin string, args ...string) bool {
	_, err := c.run(stdin, args...)
	if err != nil {
		c.D.Error(err.Error())
	}
	return err == nil
}

func (c *Controller) goos() string {
	if c.GOOS != "" {
		return c.GOOS
	}
	return runtime.GOOS
}

// confirmEnd asks before an action that can end open terminal sessions. It
// reads a fresh status first. False means: do not go on.
func (c *Controller) confirmEnd(what string) bool {
	c.refresh()
	if !c.last.SessionsCouldEnd(c.goos()) {
		return true
	}
	return c.D.Confirm(what + " can end the terminal sessions that are open. Go on?")
}

// Start is `minion worker start`.
func (c *Controller) Start() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.do("", "worker", "start")
	c.refresh()
}

// Stop is `minion worker down`, confirmed when sessions could end.
func (c *Controller) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.confirmEnd("Stopping the Worker") {
		return
	}
	c.do("", "worker", "down")
	c.refresh()
}

// SetPaused runs `minion worker pause` (true) or `resume` (false). The target
// is the action of the menu item the person clicked, never derived from a
// fresh status: a stale "Pause" label can never reconnect the Worker. When the
// status already is the target, nothing runs.
func (c *Controller) SetPaused(pause bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refresh()
	if c.last.Paused == pause {
		return
	}
	if pause {
		c.do("", "worker", "pause")
	} else {
		c.do("", "worker", "resume")
	}
	c.refresh()
}

// SetupItem is the title and the tooltip of the menu item that runs Setup.
func SetupItem() (title, tooltip string) {
	return "Connect to a Hub...", "minion worker up --server <address> --code -, or --register to sign in"
}

// SetupArgs are the arguments of the `minion worker up` that Setup runs for
// the Hub at server. The tray hands the code over on stdin and reads the
// output, so worker up runs without a terminal: on a Worker that was never set
// up it takes the sharing choice of an unattended first run,
// --non-interactive-share all (as the Android app passes it); a saved choice
// is kept. It records the usage consent for this enrollment with
// --accept-usage, as the Hub's install commands and the Android app do: a Hub
// that requires it keeps the Worker restricted (offline) without it, also
// after approval. [CodeEntryText] says both.
func SetupArgs(server string) []string {
	return signInArgs(server, "--code", "-")
}

// signInArgs are the arguments of the `worker up` of Setup for the Hub at
// server with mode (the code on stdin, or --register).
func signInArgs(server string, mode ...string) []string {
	args := append([]string{"worker", "up", "--server=" + server}, mode...)
	return append(args, "--non-interactive-share", "all", "--accept-usage")
}

// SetupNotice is the passive line of the Connect dialog that says what a
// Worker set up from the tray shares and reports.
const SetupNotice = "This device shares its sessions and reports usage statistics of all its sessions to your Hub; " +
	"change sharing under Shared sessions."

// CodeEntryText is the question of the Connect dialog for the code, and
// SignInLabel the label of its button that signs in instead. Connect answers
// "Sign in" with an empty code.
func CodeEntryText() string {
	return SetupNotice + "\nThe invitation code from the Hub's Add worker page (MN-XXXX-XXXX or MN-XXXX-XXXX-XXXX), or Sign in " +
		"to register this Worker with your account instead:"
}

// HubKeyEntryText is the text of the dialog that asks for the Hub key.
func HubKeyEntryText() string {
	return "The Hub key (optional): its six words or 52 characters, from minion hub identity --words on the Hub host or " +
		"from a Hub administrator. Needed to sign in when this computer cannot verify the Hub's certificate:"
}

// SignInLabel is the label of the button of the Connect dialog that signs in.
func SignInLabel() string {
	return "Sign in"
}

// Setup connects the Worker to a Hub: it asks for the Hub address and the
// invitation code and runs `minion worker up` with [SetupArgs], the code on
// stdin, never in the argument list. The address goes in one argument with
// the flag, so that no address is read as an option. An empty code signs in:
// it runs `minion worker up --server=<address> --register
// --non-interactive-share all --accept-usage` and opens the sign-in window.
func (c *Controller) Setup() {
	if c.setup() {
		c.followSignIn()
	}
}

// setup is the part of Setup that runs `worker up`; it reports whether a
// registration was started.
func (c *Controller) setup() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	server, code, ok := c.D.Connect()
	server, code = strings.TrimSpace(server), strings.TrimSpace(code)
	if !ok || server == "" {
		return false
	}
	// The Hub key is optional; a Hub whose certificate this computer cannot
	// verify needs it for a sign-in (--hub-fingerprint, in one argument with
	// the flag, so that it is never read as an option).
	key, ok := c.D.HubKey()
	if !ok {
		return false
	}
	var keyArg []string
	if key = strings.TrimSpace(key); key != "" {
		keyArg = []string{"--hub-fingerprint=" + key}
	}
	// `worker up` can replace a Worker that is running.
	if !c.confirmEnd("Connecting to a Hub (it may restart the Worker)") {
		return false
	}
	if code == "" {
		started := c.do("", append(signInArgs(server, "--register"), keyArg...)...)
		c.refresh()
		return started
	}
	if c.do(code+"\n", append(SetupArgs(server), keyArg...)...) {
		c.D.Info("The Worker is set up. A new Worker waits until its owner or an admin approves it on the Hub's Workers page, " +
			"unless its invitation approves it at once.")
	}
	c.refresh()
	return false
}

// followSignIn shows the registration of the Worker in the sign-in window
// until it is over or the person closes the window. The Worker keeps waiting
// when the window is closed.
func (c *Controller) followSignIn() {
	w, ok := c.D.SignIn()
	if !ok {
		return
	}
	every := c.SignInEvery
	if every <= 0 {
		every = signInEvery
	}
	last, asked := "", ""
	for {
		c.mu.Lock()
		c.refresh()
		s := c.last
		c.mu.Unlock()
		text, final := SignInText(s)
		if text != last {
			w.Text(text)
			last = text
		}
		if final {
			w.Complete()
			return
		}
		// Several identity providers: the person chooses one here, once for
		// each offer (a refused sign-in offers them again). A choice that was
		// not delivered (an empty selection, or a send that failed, as during
		// a reconnect) asks again for the same offer; only a cancelled picker
		// does not.
		if r := s.Registration; r != nil && r.State == proto.RegisterAwaitingLogin && len(r.Providers) > 0 && c.SendChoice != nil &&
			text != asked {
			asked = text
			names := make([]string, len(r.Providers))
			for i, p := range r.Providers {
				names[i] = p.Name
			}
			if i, ok := c.D.ChooseProvider(names); ok {
				if i < 0 || i >= len(r.Providers) {
					asked = ""
				} else if err := c.SendChoice(context.Background(), r.Providers[i].ID); err != nil {
					asked = ""
					c.D.Error("The choice of the identity provider was not taken: " + err.Error())
				}
			}
		}
		select {
		case <-w.Done():
			return
		case <-time.After(every):
		}
	}
}

// ShareSessions is the sharing dialog. The current rule and the names come
// from `worker status --json` (share section) and the change is written with
// `worker config share all|none` or `share select -- <names>`. The saved names
// of a rule that is not "select" are never offered (they are not shared), and
// the checklist only narrows the shared sessions: the tray never sends a name
// the status did not give it. Windows shows no checklist at all (its status
// has no session names), only keep / all / none.
func (c *Controller) ShareSessions() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refresh()
	cur, names := c.last.Share.Mode, c.last.Share.Sessions
	canSelect := cur == "select" && len(names) > 0 && c.goos() != "windows"
	mode, ok := c.D.Mode("Choose what the Hub may show.", cur, canSelect)
	if !ok {
		return
	}
	args := []string{"worker", "config", "share"}
	switch mode {
	case "all", "none":
		args = append(args, mode)
	case "select":
		if !canSelect {
			return
		}
		chosen, ok := c.D.Pick("Uncheck the sessions the Hub may no longer show.", names, names)
		if !ok {
			return
		}
		if len(chosen) == 0 {
			args = append(args, "none")
		} else {
			args = append(args, "select", "--")
			args = append(args, chosen...)
		}
	default:
		return
	}
	if c.do("", args...) {
		c.refresh()
	}
}

// PickLabels returns one label per name for a checklist dialog, and a lookup
// from a label back to the name. Labels never start with a dash, so no dialog
// program reads a session name as an option; names can hold any character.
func PickLabels(names []string) (labels []string, name func(label string) (string, bool)) {
	byLabel := make(map[string]string, len(names))
	for i, n := range names {
		l := fmt.Sprintf("%d. %s", i+1, n)
		labels = append(labels, l)
		byLabel[l] = n
	}
	return labels, func(l string) (string, bool) { n, ok := byLabel[l]; return n, ok }
}

// SetNewSessions sets `config set allow_new_sessions` to target ("on" or
// "off"). The target comes from the checkbox the person clicked, never from a
// guess about the current state: if the state already is the target nothing is
// written, and the person confirms the target state first.
func (c *Controller) SetNewSessions(target string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if target != "on" && target != "off" {
		return
	}
	c.refresh()
	if c.last.NewSessions == target {
		return
	}
	q := "Block every new session on this machine? The Hub cannot lift the block."
	if target == "on" {
		q = "Allow new sessions on this machine again?"
	}
	if !c.D.Confirm(q) {
		c.refresh()
		return
	}
	c.do("", "worker", "config", "set", "allow_new_sessions", target)
	c.refresh()
}

// Poll refreshes every interval until ctx ends.
func (c *Controller) Poll(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if c.mu.TryLock() {
				c.refresh()
				c.mu.Unlock()
			}
		}
	}
}
