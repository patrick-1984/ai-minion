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
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/controllerauth"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// AuditActionControllerEnroll is the audit action of a controller
// enrollment.
const AuditActionControllerEnroll = "controller_enroll"

// ControllerStore is the persistence of the controller enrollment;
// *store.Store implements it.
type ControllerStore interface {
	AndroidController(ctx context.Context, workerID string) (store.AndroidControllerRow, bool, error)
	CreateControllerBinding(ctx context.Context, r store.ControllerBindingRow) error
	ClaimControllerBinding(ctx context.Context, secretHash, ownerID string, now time.Time, c store.AndroidControllerRow,
		preset store.ControllerPreset, audit func(store.Execer) error) (store.AndroidControllerRow, bool, error)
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

// PresetDelivery is how an enrollment assigns the Unattended preset (gate B
// finding 2): HubHidden is the Hub setting hidden_sessions as it applies now
// and Deliver sends a changed preset to the connected Worker (hub.policy,
// workers.PolicyDelivery). The route module provides it.
type PresetDelivery struct {
	HubHidden func() string
	Deliver   func(workerID string)
}

// SetPresetDelivery makes a controller enrollment assign and deliver the
// Unattended preset; without it the enrollment assigns it without the live
// delivery (the device applies it at its next connect) and with the Hub's
// hidden-session setting taken as not user_controlled.
func (a *AppJobs) SetPresetDelivery(p *PresetDelivery) { a.preset.Store(p) }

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

// WorkerUpdateRecovery rechecks the Hub's separate authority to update Minion
// to the release identified by the controller's signed APK facts.
type WorkerUpdateRecovery func(context.Context, store.WorkerRow, store.AppInstallJobRow, proto.ControllerFactsPayload) string

// SetWorkerUpdateRecovery supplies the policy before AppJobs starts serving.
func (a *AppJobs) SetWorkerUpdateRecovery(recovery WorkerUpdateRecovery) {
	a.recovery = recovery
}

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
			// A repeat after a lost answer: idempotent, with a fresh
			// confirmation (DESIGN-15 revision 7).
			return a.enrolledAnswer(c, w.ID, cur.BindingID, keyID), nil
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
	// The dedicated device gets the Unattended preset with the enrollment,
	// under the authority of the administrator who made the QR code
	// (gate B finding 2); explicit choices are kept.
	preset := store.ControllerPreset{Apply: true}
	pd := a.preset.Load()
	if pd != nil && pd.HubHidden != nil {
		preset.HiddenUserControlled = pd.HubHidden() == config.HiddenSessionsUserControlled
	}
	row, changed, err := c.st.ClaimControllerBinding(actx, controllerauth.HashBinding(p.Binding), w.OwnerID, c.now(),
		store.AndroidControllerRow{WorkerID: w.ID, KeySPKI: p.Key, KeyID: keyID, VersionCode: p.VersionCode, HubRoot: p.HubRoot},
		preset, recordAudit)
	switch {
	case errors.Is(err, store.ErrControllerBindingInvalid):
		return refuse(proto.ControllerBindingInvalid, "the provisioning code is unknown, used, expired or for another owner")
	case errors.Is(err, store.ErrControllerEnrolled):
		return refuse(proto.ControllerAlreadyEnrolled, "this Worker has another enrolled controller")
	case err != nil:
		a.log.Error("workers: controller enrollment failed", "error", err.Error())
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
	}
	if changed && pd != nil && pd.Deliver != nil {
		pd.Deliver(w.ID)
	}
	return a.enrolledAnswer(c, w.ID, row.BindingID, keyID), nil
}

// enrolledAnswer is the answer to an accepted enrollment: with the Hub's
// signed confirmation (op enrolled, naming the Worker, the enrollment and the
// controller key), which a controller adopted on an existing device needs
// before it commits the Hub root it was given. Without a signer the answer
// still says enrolled (a QR-enrolled controller pinned its root already).
func (a *AppJobs) enrolledAnswer(c *controllerPart, workerID, bindingID, keyID string) proto.AppJobAnswer {
	ans := proto.AppJobAnswer{Allowed: true, Controller: "enrolled"}
	op, cert, _, err := c.sign()
	if err != nil || bindingID == "" {
		return ans
	}
	auth, err := controllerauth.SignOp(op, cert, proto.ControllerOpPayload{V: 1, Op: proto.ControllerOpEnrolled,
		WorkerID: workerID, Binding: bindingID, KeyID: keyID, ID: bindingID, IssuedAtMS: c.now().UnixMilli(),
		TTLMS: controllerauth.InstallTTL.Milliseconds()})
	if err == nil {
		ans.Authorization = auth
	}
	return ans
}

// HandsoffValidity is how long the one-time code of Make this device
// hands-off works; the device asks for a new one when it expired.
const HandsoffValidity = 24 * time.Hour

// handsoffSources returns the verified controller APK of the Hub's release
// (set by the web module, which knows the release the Hub serves to
// Android); nil leaves it out of the answer.
var handsoffSources atomic.Pointer[func(ctx context.Context) (version.AndroidSources, error)]

// SetHandsoffSources sets how the Hub finds the signed controller APK it
// names in the answer to controller_handsoff.
func SetHandsoffSources(f func(ctx context.Context) (version.AndroidSources, error)) {
	if f == nil {
		handsoffSources.Store(nil)
		return
	}
	handsoffSources.Store(&f)
}

// handsoff answers controller_handsoff: what an existing Android device
// needs to become hands-off (DESIGN-15 item 1). The Worker asks over its
// authenticated connection; the Hub makes a single-use enrollment code bound
// to this Worker and its owner (no administrator step: the enrollment itself
// is verified as for the QR code) and names the signed controller APK.
func (a *AppJobs) handsoff(ctx context.Context, w store.WorkerRow) (proto.AppJobAnswer, *proto.Error) {
	c := a.ctl.Load()
	if c == nil {
		return refuse(proto.ControllerNotEnrolled, "this Hub does not enroll Android controllers")
	}
	if w.Pending {
		return refuse(proto.AppJobEnrollmentChanged, "the Worker is not approved yet")
	}
	_, _, root, err := c.sign()
	if err != nil {
		return refuse(proto.ControllerNoSigner, "the Hub cannot sign now")
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
	}
	binding := base64.RawURLEncoding.EncodeToString(secret)
	now := c.now()
	expires := now.Add(HandsoffValidity)
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appJobWriteTimeout)
	defer cancel()
	if err := c.st.CreateControllerBinding(actx, store.ControllerBindingRow{ID: ops.NewUUIDv7(), SecretHash: controllerauth.HashBinding(binding),
		OwnerID: w.OwnerID, CreatedBy: store.ControllerBindingByWorker + w.ID, CreatedAt: now, ExpiresAt: expires}); err != nil {
		a.log.Error("workers: cannot make a hands-off code", "worker_id", w.ID, "error", err.Error())
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
	}
	h := &proto.ControllerHandsoff{Binding: binding, HubRoot: append([]byte(nil), root...), ExpiresAtMS: expires.UnixMilli()}
	if f := handsoffSources.Load(); f != nil {
		sctx, scancel := context.WithTimeout(ctx, 30*time.Second)
		if src, err := (*f)(sctx); err == nil {
			h.ControllerURL, h.ControllerSHA256, h.ControllerTag = src.ControllerURL, src.ControllerSHA256, src.Tag
		} else {
			a.log.Info("workers: no verified controller APK for hands-off", "error", err.Error())
		}
		scancel()
	}
	return proto.AppJobAnswer{Allowed: true, Handsoff: h}, nil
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
	row, exists, err := a.st.AppInstallJob(ctx, w.ID, args.JobID)
	if err != nil {
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
	}
	if !exists {
		return refuse(proto.AppJobUnknown, "the Hub no longer has the install job")
	}
	operation := proto.ControllerOpInstall
	ttl := controllerauth.InstallTTL
	if facts.Package == proto.ControllerWorkerPackage {
		if a.recovery == nil || row.Intent != ops.AppInstallIntentUpdateOnly || facts.Generation < 1 ||
			(row.Controller != store.AppInstallControllerRequired && row.ControllerOp != proto.ControllerOpWorkerUpdate) {
			return refuse(proto.AppJobRevoked, "Minion recovery requires an unattended update of the approved Worker release")
		}
		if why := a.recovery(ctx, w, row, facts); why != "" {
			return refuse(proto.AppJobRevoked, why)
		}
		operation = proto.ControllerOpWorkerUpdate
		ttl = controllerauth.WorkerUpdateTTL
	}
	op, cert, _, err := c.sign()
	if err != nil {
		return refuse(proto.ControllerNoSigner, "the Hub cannot sign now")
	}
	intent := row.Intent
	if intent == "" {
		intent = ops.AppInstallIntentUpdateOnly
	}
	auth, err := controllerauth.SignOp(op, cert, proto.ControllerOpPayload{V: 1, Op: operation,
		WorkerID: w.ID, Binding: ctl.BindingID, KeyID: ctl.KeyID, ID: facts.JobID, Generation: facts.Generation,
		Nonce: facts.Nonce, Package: facts.Package, VersionCode: facts.VersionCode, Signers: facts.Signers,
		SHA256: facts.SHA256, Size: facts.Size, Intent: intent, IssuedAtMS: c.now().UnixMilli(),
		TTLMS: ttl.Milliseconds(), Actor: row.Actor})
	if err != nil {
		return refuse(proto.ControllerNoSigner, "the Hub cannot sign this authorization")
	}
	// From now on the job's completion needs the controller's signed result
	// (gate B finding 6); without the record nothing is authorized.
	if operation == proto.ControllerOpWorkerUpdate {
		ok, err := a.st.MarkManagedWorkerUpdate(ctx, w.ID, args.JobID, ctl, facts.Generation, facts.VersionCode)
		if err != nil {
			return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
		}
		if !ok {
			return refuse(proto.AppJobRevoked, "the Worker recovery job or enrollment changed")
		}
	} else if err := a.st.MarkAppInstallManaged(ctx, w.ID, args.JobID); err != nil {
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
	}
	return proto.AppJobAnswer{Allowed: true, Authorization: auth}, nil
}

// controllerDetail verifies the controller result of a delivered outcome:
// "" for an ordinary job without a controller result, controller=verified
// when the enrolled key signed a matching result, controller=unverified
// otherwise; a managed job (row.Controller set) without a result is
// unverified (gate B finding 6).
func (a *AppJobs) controllerDetail(ctx context.Context, w store.WorkerRow, row store.AppInstallJobRow, args proto.AppJobArgs, res ops.AppInstallResult) string {
	c := a.ctl.Load()
	if c == nil {
		return ""
	}
	if args.Controller == nil {
		// Authorized or explicitly unattended: the controller's result is
		// required. Expected only: the ordinary installer ran it.
		if row.Controller != "" && row.Controller != store.AppInstallControllerExpected && row.Controller != store.AppInstallControllerOrdinary {
			return proto.ControllerUnverifiedDetail
		}
		return ""
	}
	ctl, ok, err := c.st.AndroidController(ctx, w.ID)
	if err != nil || !ok {
		return proto.ControllerUnverifiedDetail
	}
	p, err := controllerauth.DecodeResult(ctl.KeySPKI, args.Controller)
	op := row.ControllerOp
	if op == "" {
		op = proto.ControllerOpInstall
	}
	if err != nil || p.Op != op || p.ID != args.JobID ||
		(p.SHA256 != "" && !strings.EqualFold(p.SHA256, res.SHA256)) || controllerOutcomePhase(p.Outcome) != res.Phase {
		return proto.ControllerUnverifiedDetail
	}
	if op == proto.ControllerOpWorkerUpdate && (w.OwnerID != row.OwnerID || args.SubmissionID != row.SubmissionID || p.Generation != row.ControllerGeneration ||
		p.VersionCode != row.ControllerVersionCode || !strings.EqualFold(p.SHA256, row.SHA256) ||
		(res.Outcome != "" && res.Outcome != ops.AppJobOutcome(res.Phase)) ||
		(res.Package != "" && res.Package != p.Package) || (res.VersionCode != 0 && res.VersionCode != p.VersionCode) ||
		((p.Outcome == proto.ControllerInstalled || p.Outcome == proto.ControllerAlreadyInstalled) && p.InstalledVersionCode != p.VersionCode)) {
		return proto.ControllerUnverifiedDetail
	}
	return proto.ControllerVerifiedDetail
}

// expectedProof is the controller state a submission starts with: required
// for an explicitly unattended install, expected when the Hub enrolled the
// Worker's controller, else "" (recheck residuals 03 and 06).
func (a *AppJobs) expectedProof(ctx context.Context, workerID string, unattended bool) string {
	if unattended {
		return store.AppInstallControllerRequired
	}
	c := a.ctl.Load()
	if c == nil {
		return ""
	}
	if _, ok, err := c.st.AndroidController(ctx, workerID); err != nil || ok {
		// An unreadable enrollment counts as enrolled: never weaker.
		return store.AppInstallControllerExpected
	}
	return ""
}

// Reason codes of a managed job whose completion is not proven (gate B
// finding 6).
const (
	// AppReasonControllerPending: Android reported the install, the Hub
	// has not received the controller's signed result yet.
	AppReasonControllerPending = "controller_result_pending"
	// AppReasonControllerUnverified: the result came without a matching
	// signed controller result.
	AppReasonControllerUnverified = "controller_result_unverified"
)

// proveInstallResult rewrites a result that reports a managed job installed
// without the controller's verified proof: running while the proof is
// awaited, failed when it did not verify. It reports whether r changed.
func (a *AppJobs) proveInstallResult(ctx context.Context, workerID string, r *ops.AppInstallResult) bool {
	if a == nil || a.st == nil || r == nil || r.JobID == "" ||
		(r.Phase != ops.AppJobInstalled && r.Phase != ops.AppJobAlreadyInstalled &&
			r.Outcome != ops.AppInstallInstalled && r.Outcome != ops.AppInstallAlreadyInstalled) {
		return false
	}
	row, ok, err := a.st.AppInstallJob(ctx, workerID, r.JobID)
	if err != nil {
		// Unknown proof state: never claimed as installed.
		row, ok = store.AppInstallJobRow{Controller: store.AppInstallControllerAuthorized}, true
	}
	if !ok {
		return false
	}
	switch row.Controller {
	case store.AppInstallControllerAuthorized, store.AppInstallControllerExpected, store.AppInstallControllerRequired:
		// Also before any authorization: an early already_installed of the
		// controller, or a job routed to an enrolled controller whose
		// result has not reached the Hub (recheck residual 06).
		r.Phase, r.Outcome, r.ReasonCode = ops.AppJobInstalling, ops.AppInstallInstalling, AppReasonControllerPending
		r.Reason = "Android reported the install; the Hub waits for the controller's signed result before it reports it installed"
		r.NextAction = "nothing: the status reports the outcome once the controller's result is verified"
		r.FinishedAt = ""
	case store.AppInstallControllerUnverified:
		r.Phase, r.Outcome, r.ReasonCode = ops.AppJobFailed, ops.AppInstallFailed, AppReasonControllerUnverified
		r.Reason = "the managed install's result came without the enrolled controller's matching signed result; the install is not confirmed"
		r.NextAction = "check the device (minion device packages list) and install it again"
	default:
		return false
	}
	return true
}

// proveAppResult applies proveInstallResult to the result of an
// app_install or app_install_status routed to workerID.
func (a *AppJobs) proveAppResult(ctx context.Context, op, workerID string, result any) any {
	switch op {
	case ops.OpAppInstall:
		switch v := result.(type) {
		case ops.AppInstallResult:
			a.proveInstallResult(ctx, workerID, &v)
			return v
		case *ops.AppInstallResult:
			if v != nil {
				c := *v
				a.proveInstallResult(ctx, workerID, &c)
				return &c
			}
		case json.RawMessage:
			var r ops.AppInstallResult
			if json.Unmarshal(v, &r) == nil && a.proveInstallResult(ctx, workerID, &r) {
				return r
			}
		}
	case ops.OpAppInstallStatus:
		prove := func(st *ops.AppInstallStatus) bool {
			changed := false
			// Job is what --wait reads (recheck residual 06).
			if st.Job != nil {
				j := *st.Job
				if a.proveInstallResult(ctx, workerID, &j) {
					st.Job, changed = &j, true
				}
			}
			if st.Last != nil {
				l := *st.Last
				if a.proveInstallResult(ctx, workerID, &l) {
					st.Last, changed = &l, true
				}
			}
			if len(st.Jobs) > 0 {
				jobs := slices.Clone(st.Jobs)
				for i := range jobs {
					if a.proveInstallResult(ctx, workerID, &jobs[i]) {
						changed = true
					}
				}
				st.Jobs = jobs
			}
			return changed
		}
		switch v := result.(type) {
		case ops.AppInstallStatus:
			prove(&v)
			return v
		case *ops.AppInstallStatus:
			if v != nil {
				c := *v
				prove(&c)
				return &c
			}
		case json.RawMessage:
			var st ops.AppInstallStatus
			if json.Unmarshal(v, &st) == nil && prove(&st) {
				return st
			}
		}
	}
	return result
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
