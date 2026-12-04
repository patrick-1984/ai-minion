package ops

import (
	"encoding/json"
	"log/slog"
	"reflect"
	"strconv"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The invitation operations of epic E1 (invitation codes). An invitation is a
// code MN-XXXX-XXXX that enrolls one Worker, or MN-XXXX-XXXX-XXXX that enrolls
// up to its number of uses, private Workers or, made by an admin, shared
// infrastructure Workers; it replaces the invitation keys of
// hub_invitations.go under the same operation names (invitation_create,
// invitation_list, invitation_revoke), with new arguments and results and no
// key form. invitation_reveal shows an unused code again, and only as the
// answer to a credential check made for that one invitation. No operation
// makes an invitation key; the Hub page still makes a one-time key for a
// small device that cannot use codes (ESP32, OpenWrt).
//
// The Default catalog registers these declarations only while the build
// switch of epic E1 (proto.EnrollCodeEnabled) is on; until then it holds the
// key forms. [InvitationCodeOps] returns them for a catalog of its own.

// OpInvitationReveal is the name of the operation that shows the code of an
// unused invitation again.
const OpInvitationReveal = "invitation_reveal"

// Validity of an invitation code (decision D10): "<n>h", "<n>d" or "<n>w"
// (hours, days, weeks), or unlimited (no expiry). An empty validity is
// [InvitationValidityDefault]. A non-admin may choose at most one week, an
// admin any validity; the Hub decides that.
const (
	InvitationValidityDefault   = "1h"
	InvitationValidityUnlimited = "unlimited"
	// MaxInvitationValidity is the longest validity a code can be given as a
	// time; a longer one is unlimited.
	MaxInvitationValidity = 100 * 365 * 24 * time.Hour
)

// States of an invitation code reported by invitation_list, beside
// InvitationActive, InvitationExpired and InvitationRevoked. A revoked code
// is revoked whatever else happened to it; a used code stays used after it
// expired or was retired.
const (
	// InvitationUsed: a Worker enrolled with the code.
	InvitationUsed = "used"
	// InvitationRetired: the code ended by a wrong guess or by a rotation of
	// the Hub root.
	InvitationRetired = "retired"
)

// InvitationCodeStates lists the states of an invitation code.
func InvitationCodeStates() []string {
	return []string{InvitationActive, InvitationUsed, InvitationExpired, InvitationRevoked, InvitationRetired}
}

// ParseInvitationValidity reads a validity. An empty one returns 0 and false:
// the Hub then applies [InvitationValidityDefault]. unlimited returns 0 and
// true. Otherwise it returns the duration of "<n>h", "<n>d" or "<n>w" with n
// a decimal number from 1, without a leading zero, of at most
// [MaxInvitationValidity].
func ParseInvitationValidity(s string) (validity time.Duration, unlimited bool, err error) {
	switch s {
	case "":
		return 0, false, nil
	case InvitationValidityUnlimited:
		return 0, true, nil
	}
	bad := invalid("validity", "must be <n>h, <n>d or <n>w (for example 1h, 3d, 2w) or unlimited")
	if len(s) < 2 || len(s) > 10 || s[0] == '0' {
		return 0, false, bad
	}
	var unit time.Duration
	switch s[len(s)-1] {
	case 'h':
		unit = time.Hour
	case 'd':
		unit = 24 * time.Hour
	case 'w':
		unit = 7 * 24 * time.Hour
	default:
		return 0, false, bad
	}
	n, err := strconv.ParseUint(s[:len(s)-1], 10, 32)
	if err != nil || n == 0 {
		return 0, false, bad
	}
	if n > uint64(MaxInvitationValidity/unit) {
		return 0, false, invalid("validity", "must be at most %d days; use unlimited for a code without expiry", int(MaxInvitationValidity/(24*time.Hour)))
	}
	return time.Duration(n) * unit, false, nil
}

// InvitationCodeCreateArgs are the arguments of invitation_create.
type InvitationCodeCreateArgs struct {
	// Label names the invitation in the list; optional.
	Label string `json:"label,omitempty"`
	// WorkerName is the name the enrolled Worker gets, whatever name it
	// announces; optional. It follows the rules of a Worker name and gets the
	// owner prefix like every Worker name.
	WorkerName string `json:"worker_name,omitempty"`
	// Validity is how long the code can be used: "<n>h", "<n>d", "<n>w" or
	// unlimited; [InvitationValidityDefault] when empty. A validity above one
	// week and unlimited need an admin.
	Validity string `json:"validity,omitempty"`
	// ApproveAtOnce inserts the enrolled Worker approved instead of pending
	// (admins only). It takes effect only while the creator is an active
	// admin when the code is used.
	ApproveAtOnce bool `json:"approve_at_once,omitempty"`
	// Kind is the kind of the Workers the code enrolls: private (the default;
	// the Worker belongs to the creator) or infrastructure (a shared Worker;
	// admins only).
	Kind string `json:"kind,omitempty"`
	// MaxUses is the number of Workers the code enrolls; 1 when omitted. A
	// non-admin may choose at most [MaxReusableUsesNonAdmin], an admin at
	// most [MaxInvitationUses]. A code with more than one use has the long
	// form MN-XXXX-XXXX-XXXX.
	MaxUses int `json:"max_uses,omitempty"`
}

// Validate checks the label, the Worker name, the form of the validity, the
// kind and the bounds of max_uses. Which validity, kind and number of uses
// and whether "approve at once" the caller may choose is decided on the Hub.
func (a InvitationCodeCreateArgs) Validate() error {
	if !validInvitationName(a.Label) {
		return invalid("label", "must be valid UTF-8 of at most %d characters without control characters", MaxInvitationNameLen)
	}
	if a.WorkerName != "" && !validWorkerName(a.WorkerName) {
		return invalid("worker_name", "must be 1 to %d bytes without ':', whitespace or control characters", maxWorkerNameLen)
	}
	if a.Kind != "" && a.Kind != KindPrivate && a.Kind != KindInfrastructure {
		return invalid("kind", "must be %s or %s", KindPrivate, KindInfrastructure)
	}
	if a.MaxUses < 0 || a.MaxUses > MaxInvitationUses {
		return invalid("max_uses", "must be between 1 and %d", MaxInvitationUses)
	}
	_, _, err := ParseInvitationValidity(a.Validity)
	return err
}

// InvitationCodeCreateResult is the result of invitation_create and of
// worker_enrollment_reissue. Code is shown here and, only after a credential
// check made for this invitation, by invitation_reveal; the Hub keeps it
// sealed while it can be used. Command is the one line that starts the
// Worker with the code; it holds the code.
type InvitationCodeCreateResult struct {
	ID string `json:"id"`
	// PairingID is the public part of the code, its first four characters.
	PairingID string `json:"pairing_id"`
	// Code is the invitation code MN-XXXX-XXXX, or MN-XXXX-XXXX-XXXX for a
	// code with more than one use.
	Code string `json:"code"`
	// ExpiresAt is the end of the validity; null for an unlimited code.
	ExpiresAt     *Timestamp `json:"expires_at"`
	ApproveAtOnce bool       `json:"approve_at_once"`
	// Kind is private or infrastructure; MaxUses is the number of Workers
	// the code enrolls.
	Kind    string `json:"kind"`
	MaxUses int    `json:"max_uses"`
	// Command is `minion worker up --server <url> --code <code>`.
	Command string `json:"command"`
}

// LogValue keeps the code out of structured logs (AD-20).
func (r InvitationCodeCreateResult) LogValue() slog.Value {
	return slog.GroupValue(slog.String("id", r.ID), slog.String("pairing_id", r.PairingID), slog.String("code", "[redacted]"))
}

// InvitationCodeListArgs are the arguments of invitation_list.
type InvitationCodeListArgs struct {
	// State lists only the invitations in that state; empty lists them all.
	State string `json:"state,omitempty"`
}

// Validate checks the state.
func (a InvitationCodeListArgs) Validate() error {
	if a.State == "" {
		return nil
	}
	for _, s := range InvitationCodeStates() {
		if a.State == s {
			return nil
		}
	}
	return invalid("state", "must be active, used, expired, revoked or retired")
}

// InvitationCodeInfo describes one invitation code. It never carries the
// code.
type InvitationCodeInfo struct {
	ID        string `json:"id"`
	PairingID string `json:"pairing_id"`
	Label     string `json:"label"`
	// WorkerName is the name a Worker enrolled with the code gets; omitted
	// when the Worker keeps its own.
	WorkerName string `json:"worker_name,omitempty"`
	// Creator is the user id of the creator, the owner of the Worker the
	// code enrolls.
	Creator string `json:"creator"`
	// State is active, used (every use is taken), expired, revoked or
	// retired.
	State string `json:"state"`
	// Kind is private or infrastructure; MaxUses is the number of Workers
	// the code enrolls and Uses the number it enrolled.
	Kind      string    `json:"kind"`
	MaxUses   int       `json:"max_uses"`
	Uses      int       `json:"uses"`
	CreatedAt Timestamp `json:"created_at"`
	// ExpiresAt is the end of the validity; null for an unlimited code.
	ExpiresAt     *Timestamp `json:"expires_at"`
	ApproveAtOnce bool       `json:"approve_at_once"`
	// UsedByWorkerID is the Worker that used a code with one use; omitted
	// while unused and for a code with several uses.
	UsedByWorkerID string `json:"used_by_worker_id,omitempty"`
}

// InvitationCodeListResult is the result of invitation_list, newest first:
// the caller's own invitations, and every user's for an admin.
type InvitationCodeListResult struct {
	Invitations []InvitationCodeInfo `json:"invitations"`
}

// MarshalJSON writes invitations as an empty array instead of null.
func (r InvitationCodeListResult) MarshalJSON() ([]byte, error) {
	type plain InvitationCodeListResult
	if r.Invitations == nil {
		r.Invitations = []InvitationCodeInfo{}
	}
	return json.Marshal(plain(r))
}

// InvitationCodeRevokeArgs are the arguments of invitation_revoke.
type InvitationCodeRevokeArgs struct {
	WriteArgs
	// ID is the invitation id from invitation_create or invitation_list.
	ID string `json:"id"`
}

// Validate checks the request id and the invitation id.
func (a InvitationCodeRevokeArgs) Validate() error {
	if err := a.WriteArgs.Validate(); err != nil {
		return err
	}
	if !ValidUUIDv7(a.ID) {
		return invalid("id", "must be a UUIDv7")
	}
	return nil
}

// InvitationRevealArgs are the arguments of invitation_reveal.
type InvitationRevealArgs struct {
	// ID is the invitation id from invitation_create or invitation_list.
	ID string `json:"id"`
	// Password is the password of the session's own local account, checked
	// again for this one request. A session that signed in through an
	// identity provider sends none: it is answered reauth_required with the
	// address that starts the sign-in for this invitation.
	Password string `json:"password,omitempty"`
}

// Validate checks the invitation id and the length of the password.
func (a InvitationRevealArgs) Validate() error {
	if !ValidUUIDv7(a.ID) {
		return invalid("id", "must be a UUIDv7")
	}
	if len(a.Password) > MaxPasswordLen {
		return invalid("password", "must be at most %d bytes", MaxPasswordLen)
	}
	return nil
}

// LogValue keeps the password out of structured logs (AD-20).
func (a InvitationRevealArgs) LogValue() slog.Value {
	return slog.GroupValue(slog.String("id", a.ID), slog.String("password", "[redacted]"))
}

// String keeps the password out of formatted output.
func (a InvitationRevealArgs) String() string {
	return "InvitationRevealArgs{id: " + a.ID + ", password: [redacted]}"
}

// GoString keeps the password out of %#v output.
func (a InvitationRevealArgs) GoString() string { return a.String() }

// InvitationRevealResult is the result of invitation_reveal.
type InvitationRevealResult struct {
	// Code is the invitation code MN-XXXX-XXXX or MN-XXXX-XXXX-XXXX.
	Code string `json:"code"`
}

// LogValue keeps the code out of structured logs (AD-20).
func (r InvitationRevealResult) LogValue() slog.Value {
	return slog.GroupValue(slog.String("code", "[redacted]"))
}

// invitationCodeMemberDocs describe the argument members that only the code
// forms have, for the CLI help and the MCP schema. The members the key forms
// share (worker_name, id) keep their generic description.
var invitationCodeMemberDocs = map[string]map[string]string{
	OpInvitationCreate: {
		"label":           "A label for the invitation list; optional.",
		"validity":        "How long the code can be used: <n>h, <n>d or <n>w (for example 1h, 3d, 2w) or unlimited; 1h when omitted. More than 1 week and unlimited need an admin.",
		"approve_at_once": "Only for an admin: the Worker that uses the code is approved at once instead of waiting for approval. Default false.",
	},
	OpInvitationList: {
		"state": "Only the invitations in this state: active, used, expired, revoked or retired; empty lists every state.",
	},
}

// invitationCodeSharedMemberDocs describe kind and max_uses as the code forms
// mean them. The key forms have these members too and mean max_uses
// otherwise, so the descriptions apply only while the catalog holds the code
// forms.
var invitationCodeSharedMemberDocs = map[string]map[string]string{
	OpInvitationCreate: {
		"kind":     "The kind of the Workers the code enrolls: private (the default; they belong to you) or infrastructure (shared Workers; admins only).",
		"max_uses": "How many Workers can enroll with the code; 1 when omitted. At most 100, or 1000000 for an admin. A code for more than one Worker has the long form MN-XXXX-XXXX-XXXX.",
	},
}

// InvitationCodeOps returns the declarations of invitation_create,
// invitation_list, invitation_revoke and invitation_reveal for invitation
// codes.
//
// invitation_reveal is SessionOnly: only a browser session acting as itself
// may run it, so the generic command line, an act-as session and the MCP
// server have no form of it, and an API key is refused with forbidden.
func InvitationCodeOps() []Op {
	// The accepted action is operate on the caller's own user resource: the
	// owner and admins hold it, so every user manages their own invitations.
	// Who may choose a long validity or "approve at once", and whose
	// invitations an admin sees, the handler decides.
	operate := MustActionSet(ActionOperate)
	return []Op{
		// invitation_create changes state but returns the new code, which does
		// not fit WriteResult; it is marked Mutates (POST only) and the
		// service audits it itself.
		{
			Name: OpInvitationCreate, Summary: "Create an invitation code that enrolls one Worker, or as many as max_uses; the code is shown once.",
			Scope: ScopeHub, Actions: operate, Mutates: true,
			Args: reflect.TypeFor[InvitationCodeCreateArgs](), Result: reflect.TypeFor[InvitationCodeCreateResult](),
		},
		{
			Name: OpInvitationList, Summary: "List invitation codes with their state and validity; the code itself is never listed.",
			Scope: ScopeHub, Actions: MustActionSet(ActionRead),
			Args: reflect.TypeFor[InvitationCodeListArgs](), Result: reflect.TypeFor[InvitationCodeListResult](),
		},
		{
			Name: OpInvitationRevoke, Summary: "Revoke an invitation code so that no Worker can enroll with it.",
			Scope: ScopeHub, Actions: operate, Write: true,
			Guards: []Guard{guardInvitationOwned},
			Args:   reflect.TypeFor[InvitationCodeRevokeArgs](), Result: reflect.TypeFor[WriteResult](),
		},
		{
			Name: OpInvitationReveal,
			Summary: "Show the code of an unused invitation again, only after the sign-in was checked again for that invitation " +
				"(browser session only).",
			Scope: ScopeHub, Actions: operate, Mutates: true, SessionOnly: true,
			Args: reflect.TypeFor[InvitationRevealArgs](), Result: reflect.TypeFor[InvitationRevealResult](),
		},
	}
}

func init() {
	addMemberDocs(invitationCodeMemberDocs)
	if !proto.EnrollCodeEnabled {
		return
	}
	addMemberDocs(invitationCodeSharedMemberDocs)
	for _, op := range InvitationCodeOps() {
		Register(op)
	}
}

// addMemberDocs adds the member descriptions of docs to memberDocs.
func addMemberDocs(docs map[string]map[string]string) {
	for op, members := range docs {
		if memberDocs[op] == nil {
			memberDocs[op] = map[string]string{}
		}
		for member, doc := range members {
			memberDocs[op][member] = doc
		}
	}
}
