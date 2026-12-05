package ops

import (
	"encoding/json"
	"reflect"
	"regexp"
	"unicode"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The registration request operations of epic E2 (C4): a Worker that
// registered itself after a sign-in waits as a registration request until a
// Hub admin, or the Hub user linked to the account that signed in, approves
// or rejects it (decision D4). An admin approves with a click; a Hub user who
// approves their own request types the confirmation code the Worker shows
// (decision D5). The owner of the new Worker is the Hub user linked to the
// account; without one an admin approves, and the owner is the admin or the
// user the admin chooses (decision D3). No operation creates a request.
const (
	OpRegistrationRequestList    = "registration_request_list"
	OpRegistrationRequestApprove = "registration_request_approve"
	OpRegistrationRequestReject  = "registration_request_reject"
)

// States of a registration request that registration_request_list reports.
const (
	RegistrationAwaitingApproval = "awaiting_approval"
	RegistrationApproved         = "approved"
	RegistrationRejected         = "rejected"
	RegistrationExpired          = "expired"
)

// MaxRegistrationRejectReason is the longest reason of a rejection, in bytes.
const MaxRegistrationRejectReason = 200

// RegistrationRequestListArgs are the arguments of registration_request_list.
type RegistrationRequestListArgs struct {
	// State lists the requests in that state; empty lists those that wait
	// for approval.
	State string `json:"state,omitempty"`
}

// Validate checks the state.
func (a RegistrationRequestListArgs) Validate() error {
	switch a.State {
	case "", RegistrationAwaitingApproval, RegistrationApproved, RegistrationRejected, RegistrationExpired:
		return nil
	}
	return invalid("state", "must be awaiting_approval, approved, rejected or expired")
}

// RegistrationIdentity is the account that signed in for a request: the
// OIDC provider and the verified e-mail address. Both are empty for a local
// Hub account, which is then the linked user.
type RegistrationIdentity struct {
	Provider string `json:"provider"`
	Email    string `json:"email"`
}

// RegistrationRequestInfo describes one registration request.
type RegistrationRequestInfo struct {
	ID string `json:"id"`
	// WorkerName is the name the Worker announced; Platform its operating
	// system and architecture ("linux/amd64"); SourceAddress the address it
	// connected from.
	WorkerName    string               `json:"worker_name"`
	Platform      string               `json:"platform"`
	SourceAddress string               `json:"source_address"`
	Identity      RegistrationIdentity `json:"identity"`
	// LinkedUserID is the Hub user linked to the account that signed in,
	// empty for none; that user owns the Worker.
	LinkedUserID string `json:"linked_user_id"`
	// Origin is client (the machine asked first); SignInMethod is device
	// (the provider's device sign-in) or page (the Hub page).
	Origin       string `json:"origin"`
	SignInMethod string `json:"signin_method"`
	// WorkerFingerprint is the 52-character fingerprint of the Worker key.
	WorkerFingerprint string    `json:"worker_fingerprint"`
	State             string    `json:"state"`
	CreatedAt         Timestamp `json:"created_at"`
	ExpiresAt         Timestamp `json:"expires_at"`
	// ConfirmationCode is the code the Worker shows ("NNN-NNN"), only for an
	// admin and only while the request waits for approval.
	ConfirmationCode string `json:"confirmation_code,omitempty"`
}

// RegistrationRequestListResult is the result of registration_request_list.
type RegistrationRequestListResult struct {
	Requests []RegistrationRequestInfo `json:"requests"`
}

// MarshalJSON writes no requests as an empty array instead of null.
func (r RegistrationRequestListResult) MarshalJSON() ([]byte, error) {
	type plain RegistrationRequestListResult
	if r.Requests == nil {
		r.Requests = []RegistrationRequestInfo{}
	}
	return json.Marshal(plain(r))
}

// RegistrationRequestApproveArgs are the arguments of
// registration_request_approve.
type RegistrationRequestApproveArgs struct {
	// ID names the request.
	ID string `json:"id"`
	// WorkerFingerprint is the fingerprint of the Worker key the approver
	// compared; a request with another key is not approved.
	WorkerFingerprint string `json:"worker_fingerprint"`
	// ConfirmationCode is the code the Worker shows ("NNN-NNN" or six
	// digits). A Hub user who is not an admin must type it; an admin
	// approves without it.
	ConfirmationCode string `json:"confirmation_code,omitempty"`
	// OwnerID chooses the owner of the Worker; only an admin, and only for a
	// request whose account is linked to no Hub user. The default is the
	// approving admin.
	OwnerID string `json:"owner_id,omitempty"`
}

// confirmationCodeForm is a typed confirmation code: six digits, with or
// without the dash after the third.
var confirmationCodeForm = regexp.MustCompile(`^[0-9]{3}-?[0-9]{3}$`)

// Validate checks the request id, the fingerprint, the form of the code and
// the owner id.
func (a RegistrationRequestApproveArgs) Validate() error {
	if !ValidUUIDv7(a.ID) {
		return invalid("id", "must be a UUIDv7")
	}
	if !validFingerprint(a.WorkerFingerprint) {
		return invalid("worker_fingerprint", "must be 52 lowercase base32 characters")
	}
	if a.ConfirmationCode != "" && !confirmationCodeForm.MatchString(a.ConfirmationCode) {
		return invalid("confirmation_code", "must be the six digits the Worker shows, for example 482-107")
	}
	if a.OwnerID != "" && !ValidUUIDv7(a.OwnerID) {
		return invalid("owner_id", "must be a UUIDv7")
	}
	return nil
}

// RegistrationRequestApproveResult is the result of
// registration_request_approve: the new Worker and its owner.
type RegistrationRequestApproveResult struct {
	WorkerID string `json:"worker_id"`
	OwnerID  string `json:"owner_id"`
}

// RegistrationRequestRejectArgs are the arguments of
// registration_request_reject.
type RegistrationRequestRejectArgs struct {
	WriteArgs
	// ID names the request.
	ID string `json:"id"`
	// Reason is kept in the audit row; optional.
	Reason string `json:"reason,omitempty"`
}

// Validate checks the request id, the id and the reason: one line of at most
// MaxRegistrationRejectReason bytes.
func (a RegistrationRequestRejectArgs) Validate() error {
	if err := a.WriteArgs.Validate(); err != nil {
		return err
	}
	if !ValidUUIDv7(a.ID) {
		return invalid("id", "must be a UUIDv7")
	}
	if len(a.Reason) > MaxRegistrationRejectReason || !utf8.ValidString(a.Reason) {
		return invalid("reason", "must be at most %d bytes of UTF-8 text", MaxRegistrationRejectReason)
	}
	for _, r := range a.Reason {
		if unicode.IsControl(r) {
			return invalid("reason", "must be one line without control characters")
		}
	}
	return nil
}

// guardRegistrationRequestOpen refuses a request that no longer waits for
// approval. It is KEEP: force never decides a closed request.
var guardRegistrationRequestOpen = Guard{Name: "registration_request_open", Class: GuardKeep, Reads: "registration.state"}

// registrationRequestMemberDocs describe the argument members of the
// registration request operations, for the CLI help and the MCP schema.
var registrationRequestMemberDocs = map[string]map[string]string{
	OpRegistrationRequestList: {
		"state": "Only the requests in this state: awaiting_approval (when omitted), approved, rejected or expired.",
	},
	OpRegistrationRequestApprove: {
		"id":                 "The id of the registration request.",
		"worker_fingerprint": "The fingerprint of the Worker key that the list shows; a request with another key is not approved.",
		"confirmation_code":  "The confirmation code the Worker shows, for example 482-107. Required unless you are an admin.",
		"owner_id":           "Only for an admin, and only when the account that signed in is linked to no Hub user: the user who owns the Worker. Default: you.",
	},
	OpRegistrationRequestReject: {
		"id":     "The id of the registration request.",
		"reason": "Why the request is rejected, kept in the audit log; optional.",
	},
}

// RegistrationRequestOps returns the declarations of
// registration_request_list, registration_request_approve and
// registration_request_reject.
func RegistrationRequestOps() []Op {
	// The accepted action is operate (read for the list) on the caller's own
	// user resource: every Hub user decides their own requests. Which
	// requests the caller may see and decide, and whether a code is needed,
	// the handler decides.
	operate := MustActionSet(ActionOperate)
	return []Op{
		{
			Name: OpRegistrationRequestList,
			Summary: "List the registration requests of Workers that registered themselves after a sign-in: all of them for " +
				"an admin, your own otherwise.",
			Scope: ScopeHub, Actions: MustActionSet(ActionRead),
			Args: reflect.TypeFor[RegistrationRequestListArgs](), Result: reflect.TypeFor[RegistrationRequestListResult](),
		},
		// registration_request_approve changes state but returns the new
		// Worker, which does not fit WriteResult; it is marked Mutates (POST
		// only) and the service audits it itself.
		{
			Name: OpRegistrationRequestApprove,
			Summary: "Approve a registration request: the Worker joins approved. An admin approves any request; you approve " +
				"your own by typing the confirmation code the Worker shows.",
			Scope: ScopeHub, Actions: operate, Mutates: true,
			Args: reflect.TypeFor[RegistrationRequestApproveArgs](), Result: reflect.TypeFor[RegistrationRequestApproveResult](),
		},
		{
			Name:    OpRegistrationRequestReject,
			Summary: "Reject a registration request; the Worker is told that it was rejected.",
			Scope:   ScopeHub, Actions: operate, Write: true,
			Guards: []Guard{guardRegistrationRequestOpen},
			Args:   reflect.TypeFor[RegistrationRequestRejectArgs](), Result: reflect.TypeFor[WriteResult](),
		},
	}
}

func init() {
	addMemberDocs(registrationRequestMemberDocs)
	if !proto.RegisterEnabled {
		return
	}
	for _, op := range RegistrationRequestOps() {
		Register(op)
	}
}
