package policymap

import (
	"bytes"
	"cmp"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Map is the access map of one Worker for one connection (design 3.3). It
// replaces the map before it as a whole. Names are labels for the views; no
// decision reads them.
type Map struct {
	// Serial is the Hub's policy revision the map was built from; a Worker
	// ignores a map older than the one it holds.
	Serial uint64 `json:"serial"`
	// WorkerID is the Worker the map is for; it must be the receiver.
	WorkerID string `json:"worker_id"`
	// IssuedAt is the Hub's time of signing, in unix milliseconds. It is for
	// the log; no decision reads it.
	IssuedAt int64 `json:"issued_at"`
	// Self is what the Worker's own identity may do on itself.
	Self Self `json:"self"`
	// Peers are the approved Workers whose calls may reach this Worker.
	Peers []Peer `json:"peers"`
	// Users are the people with a right on this Worker, with their live API
	// keys that have one.
	Users []User `json:"users"`
}

// Self is what the Worker's own identity may do on itself (caller class K3).
type Self struct {
	// PreviewOnly is the Hub's preview-only restriction of the Worker, as the
	// welcome states it. The Worker applies it as a local restriction, as
	// today; the decision of the map does not read it.
	PreviewOnly bool `json:"preview_only"`
	// WorkerActions are the actions of a call that names this Worker as its
	// calling Worker, without any rule or grant.
	WorkerActions []ops.Action `json:"worker_actions"`
}

// Peer is an approved Worker whose calls may be relayed to this Worker: its
// key, and the rules of its sessions. A Worker that holds a bound API key of a
// listed user is a peer with no rules. The receiver may list itself, for a
// rule of one of its own sessions on itself.
type Peer struct {
	WorkerID  string       `json:"worker_id"`
	WorkerPub identity.B64 `json:"worker_pub"`
	Name      string       `json:"name"`
	OwnerID   string       `json:"owner_id"`
	// SignsCalls is true when that Worker signs its calls on its current
	// connection (epic E5).
	SignsCalls bool   `json:"signs_calls"`
	Rules      []Rule `json:"rules"`
}

// RuleKind is the stored rule a [Rule] comes from.
type RuleKind string

const (
	// KindDirect is a direct session grant (caller class K5, and K7 on the
	// master lane).
	KindDirect RuleKind = "direct"
	// KindControl is a session-control nomination with the acceptance of this
	// Worker (caller class K4; with VerifiedSource the bound master
	// nomination of K7).
	KindControl RuleKind = "control"
)

// Level is the level of a rule.
type Level string

const (
	// LevelView reads.
	LevelView Level = "view"
	// LevelMessage reads and messages.
	LevelMessage Level = "message"
	// LevelControl reads, messages and operates.
	LevelControl Level = "control"
)

// Rule says what a session of a peer may do on this Worker. An empty
// SourceSession or TargetSession means every session ("*" of the design: a
// session may be named "*", so the wildcard is the absent member).
type Rule struct {
	// SourceSession is the calling session the rule is for.
	SourceSession string `json:"source_session,omitempty"`
	// TargetSession is the session of this Worker the rule reaches; empty
	// reaches the Worker and every session.
	TargetSession string   `json:"target_session,omitempty"`
	Kind          RuleKind `json:"kind"`
	// VerifiedSource limits the rule to a calling session the Hub verified
	// (the master lane, origin source_proof verified). A rule without it
	// counts on a call stream; a direct one also on the master lane.
	VerifiedSource bool           `json:"verified_source"`
	Level          Level          `json:"level"`
	Flags          []ops.RuleFlag `json:"flags"`
}

// User is a person with a right on this Worker: the most the person may do
// here, and every live API key of the person that has an action here.
type User struct {
	UserID  string       `json:"user_id"`
	Name    string       `json:"name"`
	Actions []ops.Action `json:"actions"`
	Keys    []Key        `json:"keys"`
}

// Key is a live API key (not revoked, not expired): the most it may do here
// (its owner's rights intersected with its scope). WorkerID is the Worker
// that holds a bound key, empty for a key that is not bound.
type Key struct {
	KeyID    string       `json:"key_id"`
	Name     string       `json:"name"`
	Actions  []ops.Action `json:"actions"`
	WorkerID string       `json:"worker_id,omitempty"`
}

// Encode returns the one encoding of m: its sets and lists sorted, actions and
// flags without repeats, empty lists as []. It refuses a map that Validate
// refuses and one whose encoding is larger than proto.MaxPolicyMapBytes. The
// Hub signs exactly these bytes.
func Encode(m Map) ([]byte, error) {
	c := m.canonical()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return nil, proto.NewError(proto.CodeInvalidArgument, "the access map cannot be encoded")
	}
	if len(b) > proto.MaxPolicyMapBytes {
		return nil, tooLarge()
	}
	return b, nil
}

// Decode reads an encoded map. It accepts only the encoding Encode makes of
// the map it reads (no unknown, repeated or differently written member, no
// other order, no whitespace) and a map that Validate accepts.
func Decode(doc []byte) (Map, error) {
	if len(doc) > proto.MaxPolicyMapBytes {
		return Map{}, tooLarge()
	}
	var m Map
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return Map{}, proto.NewError(proto.CodeInvalidArgument, "the access map is not a map document")
	}
	if err := m.Validate(); err != nil {
		return Map{}, err
	}
	if b, err := Encode(m); err != nil || !bytes.Equal(b, doc) {
		return Map{}, proto.NewError(proto.CodeInvalidArgument, "the access map is not in its one encoding")
	}
	return m, nil
}

func tooLarge() error {
	return proto.NewError(proto.CodeFrameTooLarge, fmt.Sprintf("the access map is larger than %d bytes", proto.MaxPolicyMapBytes))
}

// Validate checks the members of m and their bounds: a serial in
// 1..proto.MaxPolicyMapSerial, ids as an origin carries them, labels of at
// most proto.MaxPolicyLabelLen bytes, known actions, kinds, levels and flags,
// session names, 32-byte peer keys, and no peer, user or key twice. The error
// never echoes a value.
func (m Map) Validate() error {
	bad := func(msg string) error { return proto.NewError(proto.CodeInvalidArgument, "invalid access map: "+msg) }
	if m.Serial == 0 || m.Serial > proto.MaxPolicyMapSerial {
		return bad("the serial is out of range")
	}
	if !validID(m.WorkerID) {
		return bad("the worker id is not an id")
	}
	if m.IssuedAt < 0 {
		return bad("the time of issue is negative")
	}
	if !validActions(m.Self.WorkerActions) {
		return bad("an action of self is unknown")
	}
	peers := make(map[string]bool, len(m.Peers))
	for _, p := range m.Peers {
		if !validID(p.WorkerID) || !validID(p.OwnerID) || peers[p.WorkerID] {
			return bad("a peer has no valid worker or owner id, or is listed twice")
		}
		peers[p.WorkerID] = true
		if len(p.WorkerPub) != ed25519.PublicKeySize {
			return bad("a peer key is not an Ed25519 public key")
		}
		if !validLabel(p.Name) {
			return bad("a peer name is too long or not UTF-8")
		}
		for _, r := range p.Rules {
			if err := r.validate(); err != nil {
				return bad(err.Error())
			}
		}
	}
	users := make(map[string]bool, len(m.Users))
	keys := map[string]bool{}
	for _, u := range m.Users {
		if !validID(u.UserID) || users[u.UserID] {
			return bad("a user has no valid id, or is listed twice")
		}
		users[u.UserID] = true
		if !validLabel(u.Name) || !validActions(u.Actions) {
			return bad("a user name is too long, or an action of a user is unknown")
		}
		for _, k := range u.Keys {
			if !validID(k.KeyID) || keys[k.KeyID] {
				return bad("a key has no valid id, or is listed twice")
			}
			keys[k.KeyID] = true
			if !validLabel(k.Name) || !validActions(k.Actions) || k.WorkerID != "" && !validID(k.WorkerID) {
				return bad("a key name is too long, an action of a key is unknown, or its worker id is not an id")
			}
		}
	}
	return nil
}

func (r Rule) validate() error {
	if r.Kind != KindDirect && r.Kind != KindControl {
		return errors.New("a rule has an unknown kind")
	}
	if levelActions(r.Level) == nil {
		return errors.New("a rule has an unknown level")
	}
	for _, s := range []string{r.SourceSession, r.TargetSession} {
		if s != "" && !ops.ValidSessionName(s) {
			return errors.New("a rule names an invalid session")
		}
	}
	for _, f := range r.Flags {
		switch f {
		case ops.FlagCommandShell, ops.FlagFilesPull, ops.FlagFilesPush, ops.FlagAppsInstall:
		default:
			return errors.New("a rule has an unknown flag")
		}
	}
	return nil
}

// validID is the rule of an origin member (proto.Origin.Validate), which the
// ids of the map are compared with: not empty, at most
// proto.MaxOriginFieldLen bytes, UTF-8, no space or control character of the
// origin rule.
func validID(s string) bool {
	return s != "" && len(s) <= proto.MaxOriginFieldLen && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n\t ")
}

func validLabel(s string) bool { return len(s) <= proto.MaxPolicyLabelLen && utf8.ValidString(s) }

func validActions(as []ops.Action) bool {
	for _, a := range as {
		if !a.Valid() {
			return false
		}
	}
	return true
}

// levelActions returns the actions of a level: view read; message read and
// message; control read, message and operate. Any other level has none.
func levelActions(l Level) []ops.Action {
	switch l {
	case LevelView:
		return []ops.Action{ops.ActionRead}
	case LevelMessage:
		return []ops.Action{ops.ActionMessage, ops.ActionRead}
	case LevelControl:
		return []ops.Action{ops.ActionMessage, ops.ActionOperate, ops.ActionRead}
	}
	return nil
}

// canonical returns a copy of m in the order of its one encoding. It shares
// no memory with m.
func (m Map) canonical() Map {
	c := m
	c.Self.WorkerActions = set(m.Self.WorkerActions)
	c.Peers = make([]Peer, len(m.Peers))
	for i, p := range m.Peers {
		p.WorkerPub = slices.Clone(p.WorkerPub)
		rules := make([]Rule, len(p.Rules))
		for j, r := range p.Rules {
			r.Flags = set(r.Flags)
			rules[j] = r
		}
		slices.SortFunc(rules, compareRules)
		p.Rules = rules
		c.Peers[i] = p
	}
	slices.SortFunc(c.Peers, func(a, b Peer) int { return strings.Compare(a.WorkerID, b.WorkerID) })
	c.Users = make([]User, len(m.Users))
	for i, u := range m.Users {
		u.Actions = set(u.Actions)
		keys := make([]Key, len(u.Keys))
		for j, k := range u.Keys {
			k.Actions = set(k.Actions)
			keys[j] = k
		}
		slices.SortFunc(keys, func(a, b Key) int { return strings.Compare(a.KeyID, b.KeyID) })
		u.Keys = keys
		c.Users[i] = u
	}
	slices.SortFunc(c.Users, func(a, b User) int { return strings.Compare(a.UserID, b.UserID) })
	return c
}

func compareRules(a, b Rule) int {
	return cmp.Or(
		strings.Compare(a.SourceSession, b.SourceSession),
		strings.Compare(a.TargetSession, b.TargetSession),
		strings.Compare(string(a.Kind), string(b.Kind)),
		compareBool(a.VerifiedSource, b.VerifiedSource),
		strings.Compare(string(a.Level), string(b.Level)),
		slices.Compare(a.Flags, b.Flags),
	)
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// set returns a sorted copy of in without repeats; never nil.
func set[T cmp.Ordered](in []T) []T {
	out := slices.Clone(in)
	slices.Sort(out)
	out = slices.Compact(out)
	if out == nil {
		out = []T{}
	}
	return out
}
