package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/updates"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

type androidRecoveryFixture struct {
	att    store.AndroidUpdateAttempt
	policy store.WorkerAppUpdate
}

func (s *androidRecoveryFixture) ListAndroidUpdateAttempts(context.Context) (map[string]store.AndroidUpdateAttempt, error) {
	return map[string]store.AndroidUpdateAttempt{s.att.WorkerID: s.att}, nil
}

func (s *androidRecoveryFixture) EffectiveWorkerAppUpdate(context.Context, string) (store.WorkerAppUpdate, error) {
	return s.policy, nil
}

func TestAndroidRecoveryAuthorization(t *testing.T) {
	const worker, owner, admin = "worker", "owner", "admin"
	digest := strings.Repeat("a", 64)
	for _, name := range []string{"exact", "legacy permission refusal", "other Android abort", "wrong job", "no reserver", "wrong actor", "other worker", "disabled",
		"revoked", "different SHA", "different size", "different version", "superseded release", "pending confirmation", "showed confirmation", "cancelled", "replaced",
		"worker session origin", "API principal", "renew after reconnect", "idle without prior proof", "idle without reconnect", "idle with claimed result"} {
		t.Run(name, func(t *testing.T) {
			s := &androidRecoveryFixture{
				att: store.AndroidUpdateAttempt{WorkerID: worker, Build: "v0.35.9", Tag: "android-v0.35.9", SHA256: digest,
					State: store.AndroidAttemptAttention, Generation: 1, Actor: admin, RequestID: "job-1", RecoveryID: "recovery"},
				policy: store.WorkerAppUpdate{Policy: store.WorkerAppUpdateAuto, UpdatedBy: admin},
			}
			on := workers.Online{WorkerID: worker, OwnerID: owner, Facts: transport.WorkerFacts{OS: "android", Build: "v0.35.8"}}
			row := store.AppInstallJobRow{PrincipalKind: string(authz.KindBrowserSession), UserID: admin, SubmissionID: "recovery"}
			facts := proto.ControllerFactsPayload{Package: proto.ControllerWorkerPackage, SHA256: digest, VersionCode: 3509999, Size: 2048}
			target := updates.AndroidTarget{Tag: s.att.Tag, Build: s.att.Build, Verified: true,
				Candidate: updates.AndroidCandidate{SHA256: digest, VersionCode: facts.VersionCode, Size: facts.Size}}
			osStatus := 3
			status := ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, Running: on.Facts.Build, To: s.att.Tag,
				ReasonCode: "os_permission_denied", AttemptID: s.att.RequestID, Attempt: &ops.AndroidUpdateAttempt{
					ID: s.att.RequestID, Final: true, OSStatus: &osStatus, OSMessage: "INSTALL_FAILED_ABORTED: Permission denied"}}
			decide := fakeAppDecider{allow: map[string]bool{"browser_session:" + admin: true}}
			switch name {
			case "legacy permission refusal":
				status.ReasonCode = "aborted_unknown"
			case "other Android abort":
				status.ReasonCode = "aborted_unknown"
				status.Attempt.OSMessage = "INSTALL_FAILED_ABORTED: user declined"
			case "wrong job":
				status.AttemptID = "other"
			case "no reserver":
				row.SubmissionID = "other"
			case "wrong actor":
				row.UserID = "other"
			case "other worker":
				s.att.WorkerID = "other"
			case "disabled":
				s.policy.Policy = store.WorkerAppUpdateOff
			case "revoked":
				clear(decide.allow)
			case "different SHA":
				facts.SHA256 = strings.Repeat("b", 64)
			case "different size":
				facts.Size++
			case "different version":
				facts.VersionCode++
			case "superseded release":
				target.Tag = "android-v0.35.10"
			case "pending confirmation":
				status.State = ops.UpdateStateNeedsConfirmation
			case "showed confirmation":
				status.Attempt.UIAppeared = true
			case "cancelled":
				status.Attempt.CancelRequested = true
			case "worker session origin":
				row.Source = "origin:session"
			case "API principal":
				row.PrincipalKind = string(authz.KindAPIKey)
			case "renew after reconnect", "idle without prior proof", "idle without reconnect", "idle with claimed result":
				row.CreatedAt = time.Now()
				on.ConnectedAt = row.CreatedAt.Add(time.Second)
				row.ControllerOp = proto.ControllerOpWorkerUpdate
				row.Controller = store.AppInstallControllerAuthorized
				status = ops.WorkerUpdateStatus{State: ops.UpdateStateIdle, Running: on.Facts.Build}
				if name == "idle without prior proof" {
					row.ControllerOp = ""
				}
				if name == "idle without reconnect" {
					on.ConnectedAt = row.CreatedAt.Add(-time.Second)
				}
				if name == "idle with claimed result" {
					status.To = "android-v0.35.10"
				}
			}
			call := func(_ context.Context, req workers.CallRequest) (any, error) {
				if req.Op != ops.OpWorkerUpdateStatus || req.WorkerID != worker || req.Principal.UserID != admin {
					t.Fatalf("unexpected authority check: %+v", req)
				}
				if name == "replaced" {
					s.att.Generation++
				}
				return status, nil
			}
			online := func(string) (workers.Online, bool) { return on, true }
			recover := androidRecoveryAuthority(s, decide, call, online, func(string, bool) updates.AndroidTarget { return target })
			why := recover(t.Context(), store.WorkerRow{ID: worker, OwnerID: owner}, row, facts)
			if (why == "") != (name == "exact" || name == "legacy permission refusal" || name == "renew after reconnect") {
				t.Fatalf("authorization: %q", why)
			}
		})
	}
}
