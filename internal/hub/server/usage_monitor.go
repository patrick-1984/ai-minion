package server

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The monitor scheduler shares neither the five-second sampling loop nor
// its slots. No database transaction spans a Worker request.
type usageMonitorScheduler struct {
	db              *store.Store
	online          func(string) (workers.Online, bool)
	call            func(context.Context, workers.Online, any, func(context.Context) (bool, error)) (any, error)
	audit           func(context.Context, audit.Event) error
	log             *slog.Logger
	wake            chan struct{}
	maintenanceWake chan struct{}
	clearWake       chan struct{}
}

func registerUsageMonitors(env *Env, st *store.Store, r *api.Registry, svc *workers.Service, rt *workers.Router) (*usageMonitorScheduler, error) {
	alog, err := Require[*audit.Log](env)
	if err != nil {
		return nil, err
	}
	cfg, err := Require[*Config](env)
	if err != nil {
		return nil, err
	}
	s := &usageMonitorScheduler{
		db: st, online: svc.Registry().Get, call: rt.CallUsageMonitor,
		audit: alog.Record, log: cfg.logger(), wake: make(chan struct{}, 1), maintenanceWake: make(chan struct{}, 1),
		clearWake: make(chan struct{}, 1),
	}
	err = api.HandleTyped(r, ops.OpUsageMonitorSet, func(ctx context.Context, c *api.Call, a ops.UsageMonitorSetArgs) (ops.UsageMonitorSetResult, error) {
		owner := c.Principal.UserID
		if owner == "" || c.Principal.Kind != authz.KindBrowserSession || c.Principal.ActorID != "" {
			return ops.UsageMonitorSetResult{}, api.NewError(proto.CodeForbidden, "use your own signed-in Hub session to manage monitors")
		}
		savedChoice := a.SavedAction != ""
		// A preference change needs no live Worker: switching clearing
		// off must work while the Worker is offline.
		legacyResume := a.Enabled && a.AutoUpdate == nil && a.KeepSmall == nil && a.Revision != "" && !savedChoice
		if a.PrivatePrompt || legacyResume || savedChoice {
			on, ok := s.online(a.WorkerID)
			monitorReady := ok && !on.Pending && on.OwnerID == owner && on.WorkerID == a.WorkerID &&
				on.HasFeature(proto.FeatureUsageMonitorV1) && on.Announces(ops.OpWorkerUsage)
			if a.PrivatePrompt && (!monitorReady || !on.HasFeature(proto.FeatureUsagePrivateMonitorV1) || !on.Announces(ops.OpSendText)) {
				return ops.UsageMonitorSetResult{}, api.NewError(proto.CodeConflict, "refresh the page to verify private monitoring on this Worker")
			}
			if !monitorReady {
				return ops.UsageMonitorSetResult{}, api.NewError(proto.CodeConflict, "the current session cannot be verified on this Worker")
			}
			if savedChoice && a.AutoUpdate != nil &&
				(!on.HasFeature(proto.FeatureUsageMaintenanceV1) || !on.Announces(ops.OpUsageMaintenance)) {
				return ops.UsageMonitorSetResult{}, api.NewError(proto.CodeConflict, "this Worker does not support automatic harness updates")
			}
		}
		action := "usage_monitor.disable"
		if a.Enabled {
			action = "usage_monitor.enable"
		}
		if legacyResume || a.SavedAction == "resume" {
			action = "usage_monitor.resume"
		}
		if a.AutoUpdate != nil {
			action = "usage_monitor.updates_off"
			if *a.AutoUpdate {
				action = "usage_monitor.updates_on"
			}
		}
		if a.SavedAction == "resume_and_update" {
			action = "usage_monitor.resume_and_update"
		}
		if a.KeepSmall != nil {
			action = "usage_monitor.context_off"
			if *a.KeepSmall {
				action = "usage_monitor.context_on"
			}
		}
		record := func(tx store.Execer) error {
			return alog.RecordTx(ctx, tx, audit.Event{Actor: owner, Action: action, Target: a.WorkerID, Outcome: "success"})
		}
		var err error
		var unresolved bool
		now := time.Now()
		if savedChoice {
			resume := a.SavedAction == "resume" || a.SavedAction == "resume_and_update"
			err = st.SetSavedUsageMonitor(ctx, owner, a, resume, now, record)
		} else {
			unresolved, err = st.SetUsageMonitorReport(ctx, owner, a, now, record)
		}
		switch {
		case errors.Is(err, store.ErrNotFound):
			err = api.NewError(proto.CodeNotFound, "this session is unavailable")
		case errors.Is(err, store.ErrMonitorConflict):
			err = api.NewError(proto.CodeConflict, "the session or its subscription changed. Refresh the page and select it again")
		case err == nil && a.Enabled:
			if a.AutoUpdate != nil {
				select {
				case s.maintenanceWake <- struct{}{}:
				default:
				}
			}
			select {
			case s.clearWake <- struct{}{}:
			default:
			}
			select {
			case s.wake <- struct{}{}:
			default:
			}
		}
		return ops.UsageMonitorSetResult{Enabled: a.Enabled && err == nil, ClearUnresolved: unresolved && err == nil}, err
	}, api.WithResource(usageUserResource))
	return s, err
}

func (s *usageMonitorScheduler) run(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-tick.C:
		}
		s.drain(ctx)
	}
}

// A bounded batch lets other collectors use the store even when many
// monitors become due at startup. The next check is persisted per session.
func (s *usageMonitorScheduler) drain(ctx context.Context) {
	var group sync.WaitGroup
	defer group.Wait()
	slots := make(chan struct{}, 4)
	for range 32 {
		select {
		case <-ctx.Done():
			return
		case slots <- struct{}{}:
		}
		job, err := s.db.ClaimUsageMonitor(ctx, time.Now())
		if err != nil || job.SessionID == "" {
			if err != nil && ctx.Err() == nil {
				s.log.Warn("usage: could not claim a scheduled monitor")
			}
			return
		}
		if job.AttemptID == "" {
			<-slots // the store already closed this due row
			continue
		}
		group.Go(func() {
			defer func() { <-slots }()
			if job.Followed {
				if err := s.audit(ctx, audit.Event{Actor: job.OwnerID, Action: "usage_monitor.follow", Target: job.WorkerID, Outcome: "success"}); err != nil {
					s.log.Warn("usage: could not record that a monitor follows its session", "worker_id", job.WorkerID)
				}
			}
			s.check(ctx, job)
		})
	}
}

func (s *usageMonitorScheduler) check(ctx context.Context, job store.MonitorJob) {
	step, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	status := s.evaluate(step, &job)
	// ReserveUsagePrompt can finish a job itself (fresh data, disabled,
	// cooldown). Never overwrite that decision with an earlier observation.
	if status == "" {
		return
	}
	save, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	if err := s.db.FinishUsageMonitor(save, job, status, time.Now()); err != nil && ctx.Err() == nil {
		s.log.Warn("usage: could not finish a scheduled monitor", "worker_id", job.WorkerID)
	}
}

func (s *usageMonitorScheduler) evaluate(ctx context.Context, job *store.MonitorJob) string {
	if job.AuthMode == "api" {
		return "unsupported"
	}
	on, ok := s.online(job.WorkerID)
	switch {
	case !ok:
		return "offline"
	case on.Pending || on.WorkerID != job.WorkerID || on.OwnerID != job.OwnerID:
		// The connection may be ahead of or behind the Hub's own records.
		// Those decide whether the owner's selection ended (the store ends
		// it as "forbidden"); here the check only did not happen.
		return "unavailable"
	case !on.HasFeature(proto.FeatureUsageMonitorV1) || !on.Announces(ops.OpWorkerUsage):
		return "worker_update"
	case job.PrivatePrompt && !on.HasFeature(proto.FeatureUsagePrivateMonitorV1):
		return "worker_update"
	case job.Binding == "" || job.AccountID == "" || job.AuthMode != "subscription":
		return "reselect"
	}
	target := &ops.UsageMonitorTarget{
		PrivatePrompt: job.PrivatePrompt,
		SessionID:     job.SessionID, Name: job.Name, Binding: job.Binding, AccountID: job.AccountID,
		Provider: job.Provider, Harness: job.Harness, AuthMode: job.AuthMode,
		ExpiresAt: time.Now().Add(30 * time.Second).UnixMilli(),
	}
	current := func(ctx context.Context) (bool, error) {
		return s.db.MonitorCurrent(ctx, *job, time.Now())
	}
	res, err := s.call(ctx, on, ops.WorkerUsageArgs{WorkerID: job.WorkerID, Monitor: target}, current)
	if err != nil {
		return monitorCheckRefusal(err)
	}
	report, ok := res.(ops.UsageReport)
	now := time.Now()
	if !ok || report.MonitorStatus == "" || report.Check(now) != nil || !target.Live(now) ||
		report.ObservedAt < now.Add(-time.Minute).UnixMilli() || report.ObservedAt > now.Add(time.Minute).UnixMilli() {
		return "unavailable"
	}
	if report.MonitorStatus == "ready" && (job.Harness != "claude" || job.Provider != "Anthropic") ||
		report.MonitorStatus == "native" && job.Harness != "codex" {
		return "unsupported"
	}
	job.AccountVerified = report.MonitorVerified
	if report.MonitorStatus != "ready" {
		return report.MonitorStatus
	}
	if !on.HasFeature(proto.FeatureUsageMonitorModelV1) || !on.Announces(ops.OpSendText) || !on.HasFeature(proto.FeatureSendTextAgentOnly) || !on.HasFeature(proto.FeatureSendTextSubmit) {
		return "worker_update"
	}
	ok, err = s.db.ReserveUsagePrompt(ctx, *job, now)
	if err != nil {
		return "failed"
	}
	if !ok {
		return ""
	}
	return s.prompt(ctx, on, *job, target, current)
}

func (s *usageMonitorScheduler) prompt(ctx context.Context, on workers.Online, job store.MonitorJob, target *ops.UsageMonitorTarget, current func(context.Context) (bool, error)) string {
	ev := audit.Event{Actor: job.OwnerID, Action: "usage_monitor.prompt", Target: job.WorkerID, Outcome: "reserved"}
	if err := s.audit(ctx, ev); err != nil {
		return "failed"
	}
	args := ops.SendTextArgs{
		WriteArgs: ops.WriteArgs{RequestID: job.AttemptID},
		Target:    ops.Target{WorkerID: job.WorkerID, SessionName: job.Name},
		Text:      ops.UsageMonitorPrompt, AgentOnly: true, Submit: true, Monitor: target,
	}
	// Once the last check succeeds the Worker may have received bytes. Only
	// an explicit failed_not_sent can release the hold after that point.
	passed := false
	// Withdrawal during the model and login checks must stop the
	// request on both shared and private consoles. An uncertain delivery
	// remains held even when the stream is cancelled.
	callCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-callCtx.Done():
				return
			case now := <-tick.C:
				ok, err := s.db.MonitorPromptCurrent(callCtx, job, now)
				if !ok || err != nil {
					stop()
					return
				}
			}
		}
	}()
	defer func() { stop(); <-done }()
	res, err := s.call(callCtx, on, args, func(ctx context.Context) (bool, error) {
		ok, err := current(ctx)
		passed = ok && err == nil
		return ok, err
	})
	status := usageMonitorDelivery(res, err, passed)
	ev.Outcome = status
	if err := s.audit(ctx, ev); err != nil {
		s.log.Warn("usage: could not record the monitor delivery outcome", "worker_id", job.WorkerID)
	}
	return status
}

// monitorCheckRefusal names why a check or a message did not happen. A
// refusal by the Worker never ends the selection: only the Hub's own records
// do ("forbidden", set by the store).
func monitorCheckRefusal(err error) string {
	if status := usageMonitorRefusal(err); status != "forbidden" {
		return status
	}
	return "unavailable"
}

func usageMonitorRefusal(err error) string {
	switch api.ErrorOf(err).Code {
	case proto.CodeForbidden, proto.CodeWorkerPending:
		return "forbidden"
	case proto.CodeNotShared:
		return "not_shared"
	case proto.CodeWorkerOffline:
		return "offline"
	case proto.CodePaused:
		return "paused"
	case proto.CodeUnsupportedOp:
		return "worker_update"
	default:
		return "unavailable"
	}
}

func usageMonitorDelivery(res any, err error, passed bool) string {
	if err != nil && !passed {
		return monitorCheckRefusal(err)
	}
	w, ok := res.(ops.WriteResult)
	if err != nil || !ok {
		return "uncertain"
	}
	switch w.Outcome {
	case ops.OutcomeDelivered:
		return "awaiting"
	case ops.OutcomeFailedNotSent:
		switch w.Reason {
		case "monitor_native", "monitor_model_unavailable", "monitor_organization_settings", "monitor_busy", "monitor_changed", "monitor_signed_out", "monitor_not_shared",
			"monitor_no_exporter", "monitor_needs_turn", "monitor_editor_unavailable", "monitor_terminal_upgrade", "monitor_unavailable", "monitor_unsupported":
			return w.Reason[len("monitor_"):]
		}
		return "failed"
	default:
		return "uncertain"
	}
}
