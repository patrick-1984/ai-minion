package ops

import (
	"reflect"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// OpWorkerEnrollmentReissue is the name of the Hub operation that issues a new
// invitation code for a Worker that enrolled with a code and never connected:
// the Hub committed its enrollment, the Worker never received the answer. The
// code is bound to that Worker row and its public key; only that key can use
// it, and it gets its existing row back (epic E1, H5). Workers paired with a
// pairing code keep worker_pairing_reissue.
const OpWorkerEnrollmentReissue = "worker_enrollment_reissue"

// WorkerEnrollmentReissueArgs are the arguments of worker_enrollment_reissue.
type WorkerEnrollmentReissueArgs struct {
	// WorkerID is the Hub's id of the Worker (UUIDv7).
	WorkerID string `json:"worker_id"`
}

// Validate checks the Worker id.
func (a WorkerEnrollmentReissueArgs) Validate() error {
	if !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	return nil
}

// WorkerEnrollmentReissueOp returns the declaration of
// worker_enrollment_reissue. Its result is a new invitation as
// invitation_create returns it. The Default catalog registers it only while
// the build switch of epic E1 (proto.EnrollCodeEnabled) is on.
func WorkerEnrollmentReissueOp() Op {
	return Op{
		Name: OpWorkerEnrollmentReissue,
		Summary: "Issue a new invitation code for a Worker that enrolled with a code but never connected; " +
			"only that Worker's key can use it, and it gets its existing Worker back.",
		Scope: ScopeHub,
		// operate on that Worker: the owner and admins pass through resource
		// ownership (AD-17). It returns the new code once, so it is Mutates
		// (POST only), and the service audits it itself.
		Actions: MustActionSet(ActionOperate), Mutates: true,
		Args: reflect.TypeFor[WorkerEnrollmentReissueArgs](), Result: reflect.TypeFor[InvitationCodeCreateResult](),
	}
}

func init() {
	if proto.EnrollCodeEnabled {
		Register(WorkerEnrollmentReissueOp())
	}
}
