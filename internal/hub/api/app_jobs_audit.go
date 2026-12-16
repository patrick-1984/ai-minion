package api

import (
	"context"
	"sync"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// AuditActionAppInstallResult is the audit action of the final outcome of an
// app install job that finished after app_install answered (AND-06): the Hub
// records it, with the job's id, when an app_install_status first shows the
// job finished.
const AuditActionAppInstallResult = "app_install_result"

// appJobsSeenMax bounds the finished jobs the Hub remembers as audited.
const appJobsSeenMax = 4096

// appJobsSeen is a bounded set of "<worker> <job>" keys whose final outcome
// was audited. After a Hub restart a finished job that is still listed is
// audited once more: a repeated row, never a lost one.
type appJobsSeen struct {
	mu    sync.Mutex
	set   map[string]struct{}
	order []string
}

// add reports whether key is new (and remembers it).
func (s *appJobsSeen) add(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.set == nil {
		s.set = map[string]struct{}{}
	}
	if _, ok := s.set[key]; ok {
		return false
	}
	s.set[key] = struct{}{}
	s.order = append(s.order, key)
	if len(s.order) > appJobsSeenMax {
		delete(s.set, s.order[0])
		s.order = s.order[1:]
	}
	return true
}

var appJobsAudited appJobsSeen

// auditAppResults records the final outcome of every finished install job of
// an app_install_status answer that the Hub has not audited yet, by its id,
// as the caller who looked.
func (d *Dispatcher) auditAppResults(ctx context.Context, c *Call, result any) {
	if d.Audit == nil || c.Op.Name != ops.OpAppInstallStatus {
		return
	}
	var st ops.AppInstallStatus
	switch v := result.(type) {
	case ops.AppInstallStatus:
		st = v
	case *ops.AppInstallStatus:
		if v == nil {
			return
		}
		st = *v
	default:
		return
	}
	jobs := st.Jobs
	if st.Job != nil {
		jobs = append(append([]ops.AppInstallResult(nil), jobs...), *st.Job)
	}
	target := ResourceLabel(c.Resource)
	for _, j := range jobs {
		if j.JobID == "" || !ops.AppJobFinal(j.Phase) || !appJobsAudited.add(target+" "+j.JobID) {
			continue
		}
		ev := audit.Event{
			Actor: c.Identity.Actor, ActingAs: c.Identity.ActingAs, Action: AuditActionAppInstallResult, Target: target,
			Outcome: appInstallOutcome(j), Source: c.AuditSource,
			Detail: proto.AppendDetail("phase="+j.Phase, ops.AppInstallAuditDetail(j)),
		}
		if err := d.Audit.Record(context.WithoutCancel(ctx), ev); err != nil {
			d.logger().Error("audit write failed", "action", AuditActionAppInstallResult, "error", err)
		}
	}
}
