package proto

import "encoding/json"

// App install jobs between an Android Worker and its Hub (AND-06; Codex
// verdict 2 on D3 and D4).
//
// OpAppJobV1 is the private call op with which a connected Worker
//   - asks the Hub, before it hands a job to the app or recreates a lost
//     Android session, whether the original authority of the job still
//     stands (kind authorize): the actor, its grant or key, the Worker's
//     enrollment, the job and its digest, as the Hub recorded them when it
//     routed the app_install;
//   - delivers the final outcome of a job (kind result), again after every
//     reconnect until the Hub acknowledges it. The Hub audits it once per
//     enrollment, job and outcome revision, attributed to the job's original
//     actor, and acknowledges only after the audit row is written; a later
//     revision (a late success) is a correction and is recorded too.
//
// The Worker sends it only to a Hub whose welcome sets app_job_v1, as its own
// identity (never with an API key).
const OpAppJobV1 = "app_job_v1"

// Kinds of an [AppJobArgs].
const (
	AppJobAuthorize = "authorize"
	AppJobResult    = "result"
)

// Purposes of an authorize request.
const (
	AppJobForDispatch = "dispatch"
	AppJobForRecreate = "recreate"
)

// AppJobArgs are the arguments of [OpAppJobV1]. JobID and SHA256 name the job;
// SubmissionID is the caller's submission identity the job was created with.
type AppJobArgs struct {
	Kind         string `json:"kind"`
	JobID        string `json:"job_id"`
	SHA256       string `json:"sha256,omitempty"`
	SubmissionID string `json:"submission_id,omitempty"`
	// Purpose is dispatch or recreate (kind authorize).
	Purpose string `json:"purpose,omitempty"`
	// Revision counts the final outcomes of the job (kind result, from 1);
	// Result is the job's result (ops.AppInstallResult as JSON).
	Revision int             `json:"revision,omitempty"`
	Result   json.RawMessage `json:"result,omitempty"`
	// Controller is the controller's signed statement: the enrollment
	// (kind controller_enroll), the facts of a managed install (kind
	// managed_authorize) or its result (kind result). See controller.go.
	Controller *ControllerSigned `json:"controller,omitempty"`
}

// AppJobAnswer is the result of [OpAppJobV1]. For authorize, Allowed says
// whether the job may go on and Code/Reason say why not (a snake_case code
// and a short text). For result, Acked is the highest outcome revision the
// Hub has recorded for the job.
type AppJobAnswer struct {
	Allowed bool   `json:"allowed,omitempty"`
	Code    string `json:"code,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Acked   int    `json:"acked,omitempty"`
	// Authorization is the Hub's signed authorization of a managed install
	// (kind managed_authorize, when Allowed).
	Authorization *ControllerAuthorization `json:"authorization,omitempty"`
	// Controller says how the Hub took a controller statement: verified or
	// unverified (kind result), enrolled (kind controller_enroll).
	Controller string `json:"controller,omitempty"`
	// Handsoff is the answer to controller_handsoff (when Allowed).
	Handsoff *ControllerHandsoff `json:"handsoff,omitempty"`
}

// Refusal codes of an authorize answer.
const (
	AppJobUnknown           = "authority_unknown_job"
	AppJobDigestMismatch    = "authority_digest_mismatch"
	AppJobEnrollmentChanged = "authority_enrollment_changed"
	AppJobRevoked           = "authority_revoked"
)
