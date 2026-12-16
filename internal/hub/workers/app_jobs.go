package workers

// App install jobs between an Android Worker and the Hub (AND-06, Codex
// verdict 2 on D3 and D4), proto.OpAppJobV1.
//
// When the Router routes an app_install that the Worker accepted as a job,
// AppJobs records the job's original authority: the Worker's owner at that
// moment, the actor as the audit trail names it and as the authority is
// re-decided (the user, the API key, or the session grants that carried
// apps_install), the digest of the staged APK and the caller's submission id.
//
// The Worker asks (kind authorize) before it hands a queued job to the app or
// recreates a lost Android session; AppJobs answers from what it reads now:
// the job must be one this Hub routed, with the same digest, for the same
// enrollment (owner), and the authority callback (the server module's
// re-decision of the actor) must still allow app_install on the Worker.
//
// The Worker delivers every final outcome (kind result) until the Hub
// acknowledges it, again after each reconnect. AppJobs audits it once per
// enrollment, job and outcome revision, attributed to the job's original
// actor, records the revision only after the audit row was written, and
// acknowledges only then; a higher revision (a late success after an expiry
// or a cancellation) is recorded as a correction.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// AuditActionAppInstallResult is the audit action of the final outcome of an
// app install job that the Worker delivered.
const AuditActionAppInstallResult = "app_install_result"

const (
	appJobMaxBytes     = 32 << 10
	appJobWriteTimeout = 5 * time.Second
)

// AppJobStore is the persistence port of [AppJobs]; *store.Store implements
// it.
type AppJobStore interface {
	PutAppInstallJob(ctx context.Context, r store.AppInstallJobRow) error
	AppInstallJob(ctx context.Context, workerID, jobID string) (store.AppInstallJobRow, bool, error)
	SetAppInstallJobOutcome(ctx context.Context, workerID, jobID string, rev int, outcome, phase string) error
	WorkerByID(ctx context.Context, id string) (store.WorkerRow, error)
}

var _ AppJobStore = (*store.Store)(nil)

// AppAuthority re-decides the original actor of a job now: "" when it still
// may install apps on the Worker, else a short reason.
type AppAuthority func(ctx context.Context, r store.AppInstallJobRow) string

// AppJobs is the app install job service.
type AppJobs struct {
	st        AppJobStore
	auditor   localAuditRecorder
	authority AppAuthority
	log       *slog.Logger
	// mu serializes the result deliveries: one audit row per revision.
	mu sync.Mutex
	// ctl serves the controller kinds (SetController); nil refuses them.
	ctl atomic.Pointer[controllerPart]
}

// NewAppJobs returns the service. authority nil refuses every authorize
// (fail closed).
func NewAppJobs(st AppJobStore, auditor localAuditRecorder, authority AppAuthority, log *slog.Logger) *AppJobs {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &AppJobs{st: st, auditor: auditor, authority: authority, log: log}
}

// Bind registers proto.OpAppJobV1 on service.
func (a *AppJobs) Bind(service *Service) error {
	if !service.HandleCallOp(proto.OpAppJobV1, a.serve) {
		return errors.New("workers: the app job op is already registered")
	}
	return nil
}

// principalActor is the audit actor of a principal (as the files service
// names it), acting is the act-as target.
func principalActor(p authz.Principal) (actor, acting string) {
	switch p.Kind {
	case authz.KindWorker:
		return "worker:" + p.WorkerID, ""
	case authz.KindAPIKey:
		if p.KeyID != "" {
			return "key:" + p.KeyID, ""
		}
	case authz.KindActAs:
		return "user:" + p.ActorID, "user:" + p.UserID
	}
	return "user:" + p.UserID, ""
}

// Record keeps the original authority of a job the Worker accepted: the
// Worker's owner now, source the calling session ("<worker>:<session>", ""
// none) and basis what authorized a session caller.
func (a *AppJobs) Record(ctx context.Context, workerID string, p authz.Principal, source string, basis authz.FileBasis, submission string, res ops.AppInstallResult) {
	if a == nil || res.JobID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appJobWriteTimeout)
	defer cancel()
	w, err := a.st.WorkerByID(ctx, workerID)
	if err != nil {
		a.log.Error("workers: cannot record an app install job", "worker_id", workerID, "error", err.Error())
		return
	}
	ownerID := w.OwnerID
	actor, acting := principalActor(p)
	row := store.AppInstallJobRow{WorkerID: workerID, JobID: res.JobID, OwnerID: ownerID, Actor: actor, ActingAs: acting,
		Source: source, PrincipalKind: string(p.Kind), UserID: p.UserID, ActorID: p.ActorID, KeyID: p.KeyID,
		GrantIDs: basis.GrantIDs, SHA256: res.SHA256, SubmissionID: submission, Intent: res.Intent}
	if p.Kind == authz.KindWorker {
		row.UserID = ""
	}
	if err := a.st.PutAppInstallJob(ctx, row); err != nil {
		a.log.Error("workers: cannot record an app install job", "worker_id", workerID, "error", err.Error())
	}
}

func (a *AppJobs) serve(ctx context.Context, c Call) {
	ans, perr := a.handle(ctx, c.Worker, c.Args)
	_ = c.Stream.SetWriteDeadline(time.Now().Add(controlTimeout))
	if perr != nil {
		_ = c.Stream.WriteFrame(perr.Frame())
		return
	}
	b, _ := json.Marshal(ans)
	_ = c.Stream.WriteFrame(OpResult{Type: proto.TypeOpResult, Result: b})
}

// handle answers one report of Worker w.
func (a *AppJobs) handle(ctx context.Context, w store.WorkerRow, raw json.RawMessage) (proto.AppJobAnswer, *proto.Error) {
	if len(raw) > appJobMaxBytes {
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInvalidArgument, "the app job report is too large")
	}
	var args proto.AppJobArgs
	if err := json.Unmarshal(raw, &args); err != nil || len(args.JobID) > ops.AppInstallMaxIDLen {
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInvalidArgument, "invalid app job report")
	}
	if args.Kind == proto.AppJobControllerEnroll {
		return a.enroll(ctx, w, args)
	}
	if args.JobID == "" {
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInvalidArgument, "invalid app job report")
	}
	switch args.Kind {
	case proto.AppJobManagedAuthorize:
		return a.managedAuthorize(ctx, w, args)
	case proto.AppJobAuthorize:
		return a.authorize(ctx, w, args)
	case proto.AppJobResult:
		return a.result(ctx, w, args)
	}
	return proto.AppJobAnswer{}, proto.NewError(proto.CodeInvalidArgument, "unknown app job report kind")
}

func refuse(code, reason string) (proto.AppJobAnswer, *proto.Error) {
	return proto.AppJobAnswer{Code: code, Reason: reason}, nil
}

// authorize re-decides the original authority of the job.
func (a *AppJobs) authorize(ctx context.Context, w store.WorkerRow, args proto.AppJobArgs) (proto.AppJobAnswer, *proto.Error) {
	row, ok, err := a.st.AppInstallJob(ctx, w.ID, args.JobID)
	switch {
	case err != nil:
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
	case !ok:
		return refuse(proto.AppJobUnknown, "this Hub did not route this install, so it cannot confirm its authority")
	case row.SHA256 == "" || !strings.EqualFold(row.SHA256, args.SHA256):
		return refuse(proto.AppJobDigestMismatch, "the staged APK is not the one the install was authorized for")
	case w.Pending || w.OwnerID != row.OwnerID:
		return refuse(proto.AppJobEnrollmentChanged, "the Worker's enrollment changed since the install was requested")
	case args.SubmissionID != row.SubmissionID:
		return refuse(proto.AppJobUnknown, "the submission of the job does not match the one this Hub routed")
	}
	if a.authority == nil {
		return refuse(proto.AppJobRevoked, "the Hub cannot re-decide the authority of the install")
	}
	if why := a.authority(ctx, row); why != "" {
		return refuse(proto.AppJobRevoked, proto.SafeText(why, 200))
	}
	return proto.AppJobAnswer{Allowed: true}, nil
}

// result audits one delivered outcome revision once and acknowledges it.
func (a *AppJobs) result(ctx context.Context, w store.WorkerRow, args proto.AppJobArgs) (proto.AppJobAnswer, *proto.Error) {
	var res ops.AppInstallResult
	if args.Revision < 1 || json.Unmarshal(args.Result, &res) != nil || res.JobID != args.JobID || !ops.AppJobFinal(res.Phase) {
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInvalidArgument, "invalid app job result")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	row, ok, err := a.st.AppInstallJob(ctx, w.ID, args.JobID)
	if err != nil {
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
	}
	if !ok {
		// A job this Hub did not route (a v1 import, a job of a former Hub):
		// recorded under the Worker so that its revisions dedupe too.
		row = store.AppInstallJobRow{WorkerID: w.ID, JobID: args.JobID, OwnerID: w.OwnerID, Actor: "worker:" + w.ID,
			PrincipalKind: string(authz.KindWorker), SHA256: res.SHA256, SubmissionID: args.SubmissionID}
		if err := a.st.PutAppInstallJob(ctx, row); err != nil {
			return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
		}
	}
	if args.Revision <= row.OutcomeRev {
		return proto.AppJobAnswer{Acked: row.OutcomeRev}, nil
	}
	if a.auditor == nil {
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
	}
	outcome := res.Outcome
	if outcome == "" {
		outcome = ops.AppJobOutcome(res.Phase)
	}
	detail := proto.AppendDetail("phase="+res.Phase, ops.AppInstallAuditDetail(res))
	if cd := a.controllerDetail(ctx, w, args, res); cd != "" {
		detail = proto.AppendDetail(detail, cd)
	}
	if row.OwnerID != w.OwnerID {
		detail = proto.AppendDetail(detail, "enrollment=former")
	}
	ev := audit.Event{Actor: row.Actor, ActingAs: row.ActingAs, Action: AuditActionAppInstallResult, Target: w.ID,
		Outcome: outcome, Source: row.Source, Detail: detail, GrantID: strings.Join(row.GrantIDs, ",")}
	actx, cancel := context.WithTimeout(audit.WithRequestID(context.WithoutCancel(ctx), args.JobID), appJobWriteTimeout)
	defer cancel()
	if err := a.auditor.Record(actx, ev); err != nil {
		a.log.Error("workers: audit write failed", "action", AuditActionAppInstallResult, "error", err.Error())
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "the outcome could not be audited; send it again")
	}
	if err := a.st.SetAppInstallJobOutcome(actx, w.ID, args.JobID, args.Revision, outcome, res.Phase); err != nil {
		// The row is written: a repeat would add a second row, which is
		// better than none; the Worker is told to send it again.
		return proto.AppJobAnswer{}, proto.NewError(proto.CodeInternal, "")
	}
	return proto.AppJobAnswer{Acked: args.Revision}, nil
}
