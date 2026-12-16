package server

import (
	"context"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/updates"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

type androidRecoveryStore interface {
	ListAndroidUpdateAttempts(context.Context) (map[string]store.AndroidUpdateAttempt, error)
	EffectiveWorkerAppUpdate(context.Context, string) (store.WorkerAppUpdate, error)
}

// managedAndroidFailure is a terminal OS permission refusal. An interactive
// confirmation, rollback, bad signature or cancelled update cannot use this
// path. The earlier updater reported the same refusal as aborted_unknown.
func managedAndroidFailure(st ops.WorkerUpdateStatus) bool {
	a := st.Attempt
	if st.State != ops.UpdateStateFailed || a == nil || !a.Final || a.CancelRequested || a.UIRequested || a.UIAppeared ||
		a.OSStatus == nil || *a.OSStatus != 3 {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(a.OSMessage)) {
	case "install_failed_aborted: permission denied", "permission denied":
		return st.ReasonCode == "os_permission_denied" || st.ReasonCode == "aborted_unknown"
	}
	return false
}

func androidRecoveryAuthority(st androidRecoveryStore, az appDecider,
	call func(context.Context, workers.CallRequest) (any, error), online func(string) (workers.Online, bool),
	resolve func(string, bool) updates.AndroidTarget,
) workers.WorkerUpdateRecovery {
	return func(ctx context.Context, w store.WorkerRow, row store.AppInstallJobRow, facts proto.ControllerFactsPayload) string {
		if row.PrincipalKind != string(authz.KindBrowserSession) || row.UserID == "" || row.Source != "" {
			return "Minion recovery requires the administrator who authorized its update"
		}
		att, why := androidRecoveryIntent(ctx, st, w.ID, row, facts)
		if why != "" {
			return why
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		p := principalOf(row.UserID)
		res, err := call(cctx, workers.CallRequest{Principal: p, Op: ops.OpWorkerUpdateStatus, WorkerID: w.ID,
			Args: ops.WorkerUpdateStatusArgs{WorkerID: w.ID}})
		status, ok := res.(ops.WorkerUpdateStatus)
		if err != nil || !ok {
			return "the Worker did not report a matching update refused by Android"
		}
		on, ok := online(w.ID)
		if !ok || on.Pending || on.OwnerID != w.OwnerID || on.Facts.OS != "android" || on.Facts.UpdateBlock != "" ||
			!sameBuild(on.Facts.Build, status.Running) {
			return "the Android Worker is no longer eligible for updates"
		}
		if !androidRecoveryStatusMatches(status, att, row, on) {
			return "the Worker did not report a matching update refused by Android"
		}
		target := resolve(status.Running, on.HasFeature(proto.FeatureSelfUpdateComponent))
		if !target.Verified || target.Tag != att.Tag || target.Build != att.Build ||
			!strings.EqualFold(target.Candidate.SHA256, facts.SHA256) ||
			target.Candidate.VersionCode != facts.VersionCode || target.Candidate.Size != facts.Size {
			return "the staged APK does not match the current signed Android update"
		}
		current, why := androidRecoveryIntent(ctx, st, w.ID, row, facts)
		if why != "" || current.Generation != att.Generation ||
			az.Decide(ctx, p, ops.MustActionSet(ops.ActionManage), authz.WorkerResource{ID: w.ID}) != nil {
			return "the authorized Android update changed before recovery"
		}
		return ""
	}
}

func androidRecoveryStatusMatches(status ops.WorkerUpdateStatus, att store.AndroidUpdateAttempt, row store.AppInstallJobRow, on workers.Online) bool {
	if managedAndroidFailure(status) && status.To == att.Tag && androidRecoveryJobMatches(status, att) {
		return true
	}
	// An interrupted Worker process may forget its last ordinary update
	// result. It can only renew a recovery that already passed that check.
	return row.ControllerOp == proto.ControllerOpWorkerUpdate && on.ConnectedAt.UnixMilli() > row.CreatedAt.UnixMilli() &&
		row.Controller == store.AppInstallControllerAuthorized && row.OutcomeRev == 0 &&
		status.State == ops.UpdateStateIdle && status.Attempt == nil && status.AttemptID == "" && status.To == "" &&
		status.ReasonCode == "" && status.Error == ""
}

func androidRecoveryIntent(ctx context.Context, st androidRecoveryStore, workerID string, row store.AppInstallJobRow, facts proto.ControllerFactsPayload) (store.AndroidUpdateAttempt, string) {
	all, err := st.ListAndroidUpdateAttempts(ctx)
	a, ok := all[workerID]
	if err != nil || !ok || a.State != store.AndroidAttemptAttention || a.Actor != row.UserID ||
		a.RecoveryID == "" || a.RecoveryID != row.SubmissionID ||
		(a.JobID == "" && a.RequestID == "") || !strings.EqualFold(a.SHA256, facts.SHA256) {
		return a, "the Hub has no matching Android update awaiting recovery"
	}
	policy, err := st.EffectiveWorkerAppUpdate(ctx, workerID)
	if err != nil || policy.Policy != store.WorkerAppUpdateAuto || policy.UpdatedBy != row.UserID {
		return a, "the administrator's automatic update policy is no longer active"
	}
	return a, ""
}

func androidRecoveryJobMatches(status ops.WorkerUpdateStatus, att store.AndroidUpdateAttempt) bool {
	id := status.AttemptID
	if id == "" {
		id = status.Attempt.ID
	}
	return id != "" && (id == att.JobID || id == att.RequestID) &&
		(status.Attempt.ID == "" || status.Attempt.ID == att.JobID || status.Attempt.ID == att.RequestID)
}
