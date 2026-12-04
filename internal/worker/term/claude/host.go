package claude

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// Kind is the pane kind of every session of the host: an agent, Claude.
const Kind = ops.PaneKindAgentPrefix + "claude"

// Command is the command of the one pane of a session.
const Command = "claude"

// SessionPrefix starts the name of every session of the host.
const SessionPrefix = "app-"

// InstancePrefix starts the instance id of a session (see
// ops.SessionInfo.InstanceID: every host has its own prefix).
const InstancePrefix = "app1-"

// TokenLength is the length of an attach token: 32 lower-case hex digits
// (128 random bits).
const TokenLength = 32

// ErrNoTerminal is the refusal of every write to a pane and of a new
// session: the host has no terminal.
var ErrNoTerminal = errors.New("claude: a Claude app connection has no terminal")

// ErrInvalidToken refuses an attach token that is not [TokenLength]
// lower-case hex digits.
var ErrInvalidToken = errors.New("claude: invalid attach token")

// conn is one attached connection of the app.
type conn struct {
	token    string
	name     string
	instance string
	created  time.Time
	// attached counts the attach streams that hold the token (normally one;
	// a re-attach may overlap the end of the old stream).
	attached int
	// busy counts the tool calls of the connection in flight.
	busy int
	// lastCall is when the last tool call of the connection began; zero
	// before the first.
	lastCall time.Time
}

// Host is the session host of a Claude app installation. It is safe for
// concurrent use. The zero value is not usable; use [New].
type Host struct {
	mu      sync.Mutex
	byToken map[string]*conn
	now     func() time.Time
	// onChange is told the number of attached connections after every
	// change (the idle stop of the Worker).
	onChange func(int)
}

var (
	_ term.SessionHost      = (*Host)(nil)
	_ term.StateReporter    = (*Host)(nil)
	_ term.InstanceReporter = (*Host)(nil)
)

// New returns a host without connections.
func New() *Host {
	return &Host{byToken: map[string]*conn{}, now: time.Now}
}

// SetOnChange sets the function that is told the number of attached
// connections after every attach and detach; nil removes it.
func (h *Host) SetOnChange(fn func(attached int)) {
	h.mu.Lock()
	h.onChange = fn
	h.mu.Unlock()
}

// ValidToken reports whether token is an attach token.
func ValidToken(token string) bool {
	if len(token) != TokenLength {
		return false
	}
	for _, c := range token {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Attach registers the connection of token and returns its session name and
// the function that ends this attachment (idempotent). A token that is
// attached already keeps its session (a re-attach of the same process).
func (h *Host) Attach(token string) (string, func(), error) {
	if !ValidToken(token) {
		return "", nil, ErrInvalidToken
	}
	h.mu.Lock()
	c := h.byToken[token]
	if c == nil {
		sum := sha256.Sum256([]byte(token))
		c = &conn{token: token, name: h.freeName(hex.EncodeToString(sum[:])), instance: InstancePrefix + hex.EncodeToString(sum[16:]), created: h.now()}
		h.byToken[token] = c
	}
	c.attached++
	name := c.name
	n, fn := h.attachedLocked(), h.onChange
	h.mu.Unlock()
	if fn != nil {
		fn(n)
	}
	var once sync.Once
	return name, func() { once.Do(func() { h.detach(token) }) }, nil
}

// freeName is the shortest name app-<hex prefix of sum> (4 digits first) that
// no attached connection has.
func (h *Host) freeName(sum string) string {
	for n := 4; n < len(sum); n += 2 {
		name := SessionPrefix + sum[:n]
		taken := false
		for _, c := range h.byToken {
			if c.name == name {
				taken = true
				break
			}
		}
		if !taken {
			return name
		}
	}
	return SessionPrefix + sum
}

func (h *Host) detach(token string) {
	h.mu.Lock()
	c := h.byToken[token]
	if c == nil {
		h.mu.Unlock()
		return
	}
	c.attached--
	if c.attached <= 0 {
		delete(h.byToken, token)
	}
	n, fn := h.attachedLocked(), h.onChange
	h.mu.Unlock()
	if fn != nil {
		fn(n)
	}
}

func (h *Host) attachedLocked() int { return len(h.byToken) }

// Attached returns the number of attached connections.
func (h *Host) Attached() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.attachedLocked()
}

// SessionOf returns the session name of the attached connection of token, or
// "" when token is not attached.
func (h *Host) SessionOf(token string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.byToken[token]; c != nil {
		return c.name
	}
	return ""
}

// Begin marks the connection of token busy until the returned function is
// called (once); it does nothing for a token that is not attached.
func (h *Host) Begin(token string) func() {
	h.mu.Lock()
	c := h.byToken[token]
	if c == nil {
		h.mu.Unlock()
		return func() {}
	}
	c.busy++
	c.lastCall = h.now()
	h.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			if c.busy > 0 {
				c.busy--
			}
			h.mu.Unlock()
		})
	}
}

// ListSessions implements term.SessionHost: one session per attached
// connection, ordered by name.
func (h *Host) ListSessions(context.Context) ([]term.Session, error) {
	h.mu.Lock()
	out := make([]term.Session, 0, len(h.byToken))
	for _, c := range h.byToken {
		out = append(out, h.sessionLocked(c))
	}
	h.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (h *Host) sessionLocked(c *conn) term.Session {
	return term.Session{
		HostID: c.name, Name: c.name, Created: c.created, Windows: 1, Attached: true, Instance: c.instance,
		Panes: []term.Pane{{Ref: paneRef(c), Active: true}},
	}
}

// paneRef is the one pane of a connection. Its id is the session name: the
// token is never shown.
func paneRef(c *conn) term.PaneRef { return term.PaneRef{ID: c.name, Command: Command} }

func (h *Host) byName(name string) *conn {
	for _, c := range h.byToken {
		if c.name == name {
			return c
		}
	}
	return nil
}

// ResolvePane implements term.SessionHost: the one pane (0.0) of the session.
func (h *Host) ResolvePane(_ context.Context, t ops.Target) (term.PaneRef, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.byName(t.SessionName)
	if c == nil || (t.Pane != "" && t.Pane != "0.0") {
		return term.PaneRef{}, fmt.Errorf("session %q: %w", t.SessionName, term.ErrNotFound)
	}
	return paneRef(c), nil
}

// PaneState implements term.StateReporter: kind agent:claude, busy during a
// tool call of the connection, stable otherwise.
func (h *Host) PaneState(pane term.PaneRef) (kind, state string, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.byName(pane.ID)
	if c == nil {
		return "", "", false
	}
	if c.busy > 0 {
		return Kind, ops.PaneStateBusy, true
	}
	return Kind, ops.PaneStateStable, true
}

// ReportsInstances implements term.InstanceReporter: every session has its
// instance id.
func (h *Host) ReportsInstances() bool { return true }

// Snapshot returns the status card of the connection ([Host.Card]): a
// connection has no screen.
func (h *Host) Snapshot(_ context.Context, pane term.PaneRef) (ops.Screen, error) {
	return h.Card(pane)
}

// Capture returns the status card of the connection, as [Host.Snapshot].
func (h *Host) Capture(_ context.Context, pane term.PaneRef, _ int) (ops.Screen, error) {
	return h.Card(pane)
}

// cardTime is the form of the times on the status card.
const cardTime = "2006-01-02 15:04:05 MST"

// Card is the status card of the connection of pane, written by the host:
// the session, its state, since when it is attached and when its last tool
// call began. It holds nothing of a conversation, which the Worker never
// sees. term.ErrNotFound for a pane the host does not know (any more).
func (h *Host) Card(pane term.PaneRef) (ops.Screen, error) {
	h.mu.Lock()
	c := h.byName(pane.ID)
	if c == nil {
		h.mu.Unlock()
		return ops.Screen{}, fmt.Errorf("session %q: %w", pane.ID, term.ErrNotFound)
	}
	state, last := "idle", "none yet"
	if c.busy > 0 {
		state = "busy (a tool call runs)"
	}
	if !c.lastCall.IsZero() {
		last = c.lastCall.UTC().Format(cardTime)
	}
	lines := []string{
		"Claude desktop app connection " + c.name,
		"State: " + state,
		"Attached since: " + c.created.UTC().Format(cardTime),
		"Last tool call: " + last,
		"No screen: the Worker never sees the text of a conversation.",
	}
	h.mu.Unlock()
	width := 0
	for _, l := range lines {
		width = max(width, utf8.RuneCountInString(l))
	}
	return ops.Screen{Width: width, Height: len(lines), Lines: lines, Spans: []ops.StyleSpan{}}, nil
}

// PasteText refuses: nothing is typed into a Claude app connection.
func (h *Host) PasteText(context.Context, term.PaneRef, string, term.PaneRef) error {
	return ErrNoTerminal
}

// SendKeys refuses: nothing is typed into a Claude app connection.
func (h *Host) SendKeys(context.Context, term.PaneRef, []string, term.PaneRef) (int, error) {
	return 0, ErrNoTerminal
}

// CreateSession refuses: the app's connections are its sessions.
func (h *Host) CreateSession(context.Context, string, string, []string) (term.Session, error) {
	return term.Session{}, ErrNoTerminal
}

// SetOption refuses: a connection has no options.
func (h *Host) SetOption(context.Context, string, string, string) error {
	return ErrNoTerminal
}
