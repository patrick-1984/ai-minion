package ops

import (
	"reflect"
	"strconv"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// OpWorkerAccessGet is the name of the Hub operation that shows who can access
// one Worker (epic E4, change map item H30, proposal P9): the access map the
// Hub would send the Worker now, with the names of the Workers, people and API
// keys it lists, and the serial of the map the Worker acknowledged last. It is
// read only, for the owner of the Worker and administrators. The Default
// catalog registers it only while the build switch of epic E4
// (proto.PolicyMapEnabled) is on.
const OpWorkerAccessGet = "worker_access_get"

// WorkerAccessGetArgs are the arguments of worker_access_get.
type WorkerAccessGetArgs struct {
	// WorkerID is the Hub's id of the Worker (UUIDv7).
	WorkerID string `json:"worker_id"`
}

// Validate checks the Worker id.
func (a WorkerAccessGetArgs) Validate() error {
	if !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	return nil
}

// WorkerAccessGetResult is the result of worker_access_get.
type WorkerAccessGetResult struct {
	// Map is the access map the Hub would send the Worker now. It is absent
	// for a Worker that is not approved: such a Worker gets no map and is in
	// none.
	Map *WorkerAccessMap `json:"map,omitempty"`
	// AckedSerial is the serial of the access map the Worker acknowledged
	// last on its current connection; absent while it is not connected in
	// map enforcement or has acknowledged none yet.
	AckedSerial *uint64 `json:"acked_serial,omitempty"`
}

// WorkerAccessMap is the access map of one Worker in readable form (design
// 3.3 of the security architecture plan, without the keys of the Workers): who
// can access the Worker and what each may do. Both views of proposal P9 show
// it: `minion worker status` on the Worker, from the map it holds, and the
// Worker page of the Hub, from worker_access_get. The names are labels of the
// Hub; no decision reads them.
type WorkerAccessMap struct {
	// Serial is the Hub's policy revision the map was built from.
	Serial uint64 `json:"serial"`
	// WorkerID is the Worker the map is for.
	WorkerID string `json:"worker_id"`
	// IssuedAt is when the Hub built the map.
	IssuedAt Timestamp `json:"issued_at"`
	// Self is what the Worker's own identity may do on itself.
	Self WorkerAccessSelf `json:"self"`
	// Peers are the Workers whose calls may reach the Worker, with the rules
	// of their sessions.
	Peers []WorkerAccessPeer `json:"peers"`
	// Users are the people with a right on the Worker, with their live API
	// keys that have one.
	Users []WorkerAccessUser `json:"users"`
}

// WorkerAccessSelf is what a Worker's own identity may do on itself.
type WorkerAccessSelf struct {
	// PreviewOnly is the Hub's preview-only restriction of the Worker.
	PreviewOnly bool `json:"preview_only"`
	// WorkerActions are the actions of a call of the Worker on itself.
	WorkerActions []Action `json:"worker_actions"`
}

// WorkerAccessPeer is a Worker whose calls may reach the Worker of the map. A
// Worker that holds a bound API key of a listed person is listed without
// rules.
type WorkerAccessPeer struct {
	WorkerID string             `json:"worker_id"`
	Name     string             `json:"name"`
	OwnerID  string             `json:"owner_id"`
	Rules    []WorkerAccessRule `json:"rules"`
}

// Values of WorkerAccessRule.Kind.
const (
	// AccessRuleDirect is a direct session grant.
	AccessRuleDirect = "direct"
	// AccessRuleControl is a session-control nomination accepted by the
	// Worker.
	AccessRuleControl = "control"
)

// WorkerAccessRule says what a session of a peer may do on the Worker of the
// map. An empty SourceSession or TargetSession means every session.
type WorkerAccessRule struct {
	SourceSession string `json:"source_session,omitempty"`
	TargetSession string `json:"target_session,omitempty"`
	// Kind is AccessRuleDirect or AccessRuleControl.
	Kind string `json:"kind"`
	// VerifiedSource limits the rule to a calling session the Hub verified.
	VerifiedSource bool `json:"verified_source"`
	// Level is view, message or control.
	Level string     `json:"level"`
	Flags []RuleFlag `json:"flags"`
}

// Text describes the rule in one line, for the views: the calling session and
// the session it reaches, the level, the stored rule it comes from and its
// flags.
func (r WorkerAccessRule) Text() string {
	session := func(name string) string {
		if name == "" {
			return "every session"
		}
		return "session " + strconv.Quote(name)
	}
	kind := r.Kind
	switch r.Kind {
	case AccessRuleDirect:
		kind = "direct grant"
	case AccessRuleControl:
		kind = "session control"
	}
	out := session(r.SourceSession) + " -> " + session(r.TargetSession) + ": " + r.Level + " (" + kind
	if r.VerifiedSource {
		out += ", verified calling session only"
	}
	out += ")"
	if len(r.Flags) > 0 {
		flags := make([]string, len(r.Flags))
		for i, f := range r.Flags {
			flags[i] = string(f)
		}
		out += "; " + strings.Join(flags, ", ")
	}
	return out
}

// WorkerAccessUser is a person with a right on the Worker of the map: the
// most the person may do there, and the person's live API keys that have an
// action there.
type WorkerAccessUser struct {
	UserID  string            `json:"user_id"`
	Name    string            `json:"name"`
	Actions []Action          `json:"actions"`
	Keys    []WorkerAccessKey `json:"keys"`
}

// WorkerAccessKey is a live API key: the most it may do on the Worker of the
// map. WorkerID is the Worker that holds a bound key, empty for a key that is
// not bound.
type WorkerAccessKey struct {
	KeyID    string   `json:"key_id"`
	Name     string   `json:"name"`
	Actions  []Action `json:"actions"`
	WorkerID string   `json:"worker_id,omitempty"`
}

// ActionsText lists actions for the views: "read, message", or "none".
func ActionsText(as []Action) string {
	if len(as) == 0 {
		return "none"
	}
	s := make([]string, len(as))
	for i, a := range as {
		s[i] = string(a)
	}
	return strings.Join(s, ", ")
}

// WorkerAccessGetOp returns the declaration of worker_access_get.
func WorkerAccessGetOp() Op {
	return Op{
		Name: OpWorkerAccessGet,
		Summary: "Show who can access one Worker: the Workers, people and API keys of the access map the Hub would send it now " +
			"and what each may do, and the serial of the map the Worker acknowledged (the owner and administrators).",
		Scope: ScopeHub,
		// read on that Worker; the handler also refuses anyone who is
		// neither its owner nor an administrator.
		Actions: MustActionSet(ActionRead),
		Args:    reflect.TypeFor[WorkerAccessGetArgs](), Result: reflect.TypeFor[WorkerAccessGetResult](),
	}
}

func init() {
	if proto.PolicyMapEnabled {
		Register(WorkerAccessGetOp())
	}
}
