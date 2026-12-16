package workers

// The Android controller's side of app_job_v1 (proto/controller.go; plan
// "One-time setup and authority" items 2-4, AND-05 managed path):
//
//   - controller_enroll binds the controller key of an enrollment statement
//     to the Worker that relays it, once, with the single-use binding secret
//     of an administrator's provisioning QR code, and only when the
//     controller pinned this Hub's root key;
//   - managed_authorize verifies the facts the enrolled controller read from
//     the bytes it copied, re-decides the job's original authority exactly
//     as authorize does (actor, grant or key, enrollment, digest, submission)
//     and answers with a short-lived authorization signed by the operational
//     key (purpose controller-op) that binds those facts, the job's intent,
//     the controller key, the enrollment and the job;
//   - a result that carries the controller's signed result is verified
//     against the enrolled key; the audit row says whether it was verified,
//     so an outcome is never claimed as the controller's without its proof.

import (
	"context"
	"crypto/ed25519"
	"errors"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/controllerauth"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// AuditActionControllerEnroll is the audit action of a controller
// enrollment.
const AuditActionControllerEnroll = "controller_enroll"

// ControllerStore is the persistence of the controller enrollment;
// *store.Store implements it.
type ControllerStore interface {
	AndroidController(ctx context.Context, workerID string) (store.AndroidControllerRow, bool, error)
	ClaimControllerBinding(ctx context.Context, secretHash, ownerID string, now time.Time, c store.AndroidControllerRow,
		audit func(store.Execer) error) (store.AndroidControllerRow, error)
}

var _ ControllerStore = (*store.Store)(nil)

// HubSigner returns the Hub's current operational key, its certificate and
// the root key (hubid.Service.Snapshot).
type HubSigner func() (op *identity.Key, cert *identity.HubCert, root ed25519.PublicKey, err error)

// controllerPart is the controller side of AppJobs.
type controllerPart struct {
	st   ControllerStore
	sign HubSigner
	now  func() time.Time
}

// SetController enables the controller kinds of app_job_v1; without it they
// are refused (an older Hub's behaviour: the Worker falls back as the
// negotiated feature says).
func (a *AppJobs) SetController(st ControllerStore, sign HubSigner, now func() time.Time) {
	if now == nil {
		now = time.Now
	}
	a.ctl.Store(&controllerPart{st: st, sign: sign, now: now})
}

// ControllerEnabled reports whether the controller kinds are served.
func (a *AppJobs) ControllerEnabled() bool { return a != nil && a.ctl.Load() != nil }

// enroll binds a controller key to Worker w.
func (a *AppJobs) enroll(ctx context.Context, w store.WorkerRow, args proto.AppJobArgs) (proto.AppJobAnswer, *proto.Error) {
	c := a.ctl.Load()
	if c == nil {
		return refuse(proto.ControllerNotEnrolled, "this Hub does not enroll Android controllers")
	}
	if w.Pending {
		return refuse(proto.AppJobEnrollmentChanged, "the Worker is not approved yet")
	}
	p, err := controllerauth.DecodeEnroll(args.Controller)
	if err != nil {
		return refuse(proto.ControllerBadSignature, controllerauth.Describe(err))
	}
	_, _, root, err := c.sign()
	if err != nil {
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
	}
	if !ed25519.PublicKey(p.HubRoot).Equal(root) {
		return refuse(proto.ControllerBindingInvalid, "the controller trusts another Hub")
	}
	keyID := controllerauth.KeyID(p.Key)
	if cur, ok, err := c.st.AndroidController(ctx, w.ID); err != nil {
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
	} else if ok {
		if cur.KeyID == keyID {
			// A repeat after a lost answer.
			return proto.AppJobAnswer{Allowed: true, Controller: "enrolled"}, nil
		}
		return refuse(proto.ControllerAlreadyEnrolled, "this Worker has another enrolled controller")
	}
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appJobWriteTimeout)
	defer cancel()
	var recordAudit func(store.Execer) error
	if a.auditor != nil {
		recordAudit = func(tx store.Execer) error {
			return a.auditor.RecordTx(actx, tx, audit.Event{Actor: "worker:" + w.ID, Action: AuditActionControllerEnroll, Target: w.ID,
				Outcome: "ok", Detail: "key=" + keyID[:16]})
		}
	}
	_, err = c.st.ClaimControllerBinding(actx, controllerauth.HashBinding(p.Binding), w.OwnerID, c.now(),
		store.AndroidControllerRow{WorkerID: w.ID, KeySPKI: p.Key, KeyID: keyID, VersionCode: p.VersionCode, HubRoot: p.HubRoot}, recordAudit)
	switch {
	case errors.Is(err, store.ErrControllerBindingInvalid):
		return refuse(proto.ControllerBindingInvalid, "the provisioning code is unknown, used, expired or for another owner")
	case errors.Is(err, store.ErrControllerEnrolled):
		return refuse(proto.ControllerAlreadyEnrolled, "this Worker has another enrolled controller")
	case err != nil:
		a.log.Error("workers: controller enrollment failed", "error", err.Error())
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
	}
	return proto.AppJobAnswer{Allowed: true, Controller: "enrolled"}, nil
}

// managedAuthorize answers the facts of a managed install with an
// authorization, or a refusal.
func (a *AppJobs) managedAuthorize(ctx context.Context, w store.WorkerRow, args proto.AppJobArgs) (proto.AppJobAnswer, *proto.Error) {
	c := a.ctl.Load()
	if c == nil {
		return refuse(proto.ControllerNotEnrolled, "this Hub does not authorize managed installs")
	}
	ctl, ok, err := c.st.AndroidController(ctx, w.ID)
	if err != nil {
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
	}
	if !ok {
		return refuse(proto.ControllerNotEnrolled, "this Worker has no enrolled controller")
	}
	facts, err := controllerauth.DecodeFacts(ctl.KeySPKI, args.Controller)
	if err != nil {
		return refuse(proto.ControllerBadSignature, controllerauth.Describe(err))
	}
	if facts.JobID != args.JobID || !strings.EqualFold(facts.SHA256, args.SHA256) || !facts.DeviceOwner {
		return refuse(proto.ControllerFactsMismatch, "the controller's facts are for another job, other bytes or no device owner")
	}
	// The original authority, now: the same decision as before a dispatch.
	ans, perr := a.authorize(ctx, w, proto.AppJobArgs{Kind: proto.AppJobAuthorize, JobID: args.JobID, SHA256: facts.SHA256,
		SubmissionID: args.SubmissionID, Purpose: proto.AppJobForDispatch})
	if perr != nil || !ans.Allowed {
		return ans, perr
	}
	row, _, err := a.st.AppInstallJob(ctx, w.ID, args.JobID)
	if err != nil {
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
	}
	op, cert, _, err := c.sign()
	if err != nil {
		return refuse(proto.ControllerNoSigner, "the Hub cannot sign now")
	}
	intent := row.Intent
	if intent == "" {
		intent = ops.AppInstallIntentUpdateOnly
	}
	auth, err := controllerauth.SignOp(op, cert, proto.ControllerOpPayload{V: 1, Op: proto.ControllerOpInstall,
		WorkerID: w.ID, Binding: ctl.BindingID, KeyID: ctl.KeyID, ID: facts.JobID, Generation: facts.Generation,
		Nonce: facts.Nonce, Package: facts.Package, VersionCode: facts.VersionCode, Signers: facts.Signers,
		SHA256: facts.SHA256, Size: facts.Size, Intent: intent, IssuedAtMS: c.now().UnixMilli(),
		TTLMS: controllerauth.InstallTTL.Milliseconds(), Actor: row.Actor})
	if err != nil {
		return refuse(proto.ControllerNoSigner, "the Hub cannot sign this authorization")
	}
	return proto.AppJobAnswer{Allowed: true, Authorization: auth}, nil
}

// controllerDetail verifies the controller result of a delivered outcome:
// "" for a Worker without an enrolled controller and a result without one,
// controller=verified when the enrolled key signed a matching result,
// controller=unverified otherwise.
func (a *AppJobs) controllerDetail(ctx context.Context, w store.WorkerRow, args proto.AppJobArgs, res ops.AppInstallResult) string {
	c := a.ctl.Load()
	if c == nil {
		return ""
	}
	ctl, ok, err := c.st.AndroidController(ctx, w.ID)
	if err != nil || !ok {
		if args.Controller != nil {
			return proto.ControllerUnverifiedDetail
		}
		return ""
	}
	if args.Controller == nil {
		return ""
	}
	p, err := controllerauth.DecodeResult(ctl.KeySPKI, args.Controller)
	if err != nil || p.Op != proto.ControllerOpInstall || p.ID != args.JobID ||
		(p.SHA256 != "" && !strings.EqualFold(p.SHA256, res.SHA256)) || controllerOutcomePhase(p.Outcome) != res.Phase {
		return proto.ControllerUnverifiedDetail
	}
	return proto.ControllerVerifiedDetail
}

// controllerOutcomePhase maps a controller install outcome to the job phase
// the Worker reports for it.
func controllerOutcomePhase(outcome string) string {
	switch outcome {
	case proto.ControllerInstalled:
		return ops.AppJobInstalled
	case proto.ControllerAlreadyInstalled:
		return ops.AppJobAlreadyInstalled
	case proto.ControllerRefused:
		return ops.AppJobBlocked
	case proto.ControllerCancelled:
		return ops.AppJobCancelled
	case proto.ControllerInterrupted:
		return ops.AppJobInterrupted
	}
	return ops.AppJobFailed
}
