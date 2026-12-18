package server

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Context clearing has its own loop and slots. It never occupies a quota
// check slot or a harness update slot, and the store admits at most one
// attempt per Worker.
func (s *usageMonitorScheduler) runContextClear(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.clearWake:
		}
		s.clearDue(ctx)
	}
}

func (s *usageMonitorScheduler) clearDue(ctx context.Context) {
	var group sync.WaitGroup
	defer group.Wait()
	slots := make(chan struct{}, 3)
	for range 12 {
		select {
		case <-ctx.Done():
			return
		case slots <- struct{}{}:
		}
		job, err := s.db.ClaimUsageContextClear(ctx, time.Now())
		if err != nil || job.SessionID == "" {
			if err != nil && ctx.Err() == nil {
				s.log.Warn("usage: could not read scheduled context clears")
			}
			return
		}
		if job.AttemptID == "" {
			<-slots
			continue
		}
		group.Go(func() {
			defer func() { <-slots }()
			s.clearContext(ctx, job)
		})
	}
}

func (s *usageMonitorScheduler) clearContext(ctx context.Context, j store.MonitorJob) {
	status := s.runContextClearAttempt(ctx, j)
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.db.FinishUsageContextClear(save, j, status, time.Now()); err != nil {
		s.log.Warn("usage: could not record a context clear result", "worker_id", j.WorkerID)
	}
}

// contextClearRefusedBeforeInput classifies an error frame of the Worker
// that proves the clear handler typed nothing: the Worker refused the
// request before running it (preview-only, unshared, origin or access
// refusal, no free operation slot, unknown operation or arguments), or the
// handler refused before
// any input. A withdrawal of access while the request ran, a lost stream
// or a timeout proves nothing and stays uncertain.
func contextClearRefusedBeforeInput(err error) (string, bool) {
	e := api.ErrorOf(err)
	if reason, _ := e.Details["reason"].(string); reason == proto.CodeAccessWithdrawn.String() {
		return "", false
	}
	switch e.Code {
	case proto.CodeForbidden, proto.CodeNotShared, proto.CodePreviewOnly, proto.CodePaused:
		return "not_shared", true
	case proto.CodeUnsupportedOp:
		return "worker_update", true
	case proto.CodeRateLimited:
		// All operation slots were busy: the handler never ran.
		return "busy", true
	case proto.CodeInvalidArgument:
		return "unavailable", true
	}
	return "", false
}

// runContextClearAttempt returns a closed status. Only a Worker that
// announces the capability receives the request, and only after the Hub has
// audited the reservation. Once the request may have been written, a lost
// or malformed reply is uncertain and the selection is held.
func (s *usageMonitorScheduler) runContextClearAttempt(parent context.Context, j store.MonitorJob) string {
	on, ok := s.online(j.WorkerID)
	switch {
	case !ok:
		return "offline"
	case on.Pending || on.WorkerID != j.WorkerID || on.OwnerID != j.OwnerID:
		return "changed"
	case !on.HasFeature(proto.FeatureUsageMonitorV1) || !on.HasFeature(proto.FeatureUsageContextClearV1) || !on.Announces(ops.OpUsageContextClear):
		return "worker_update"
	}
	until := time.Now().Add(55 * time.Second)
	ctx, cancel := context.WithDeadline(parent, until)
	defer cancel()
	args := ops.UsageContextClearArgs{
		Target:   ops.Target{WorkerID: j.WorkerID, SessionName: j.Name},
		Monitor:  ops.UsageMonitorTarget{SessionID: j.SessionID, Name: j.Name, AccountID: j.AccountID, Provider: j.Provider, Harness: j.Harness, AuthMode: j.AuthMode, Binding: j.Binding, ExpiresAt: until.UnixMilli()},
		Revision: j.Revision, AttemptID: j.AttemptID,
	}
	if args.Validate() != nil {
		return "changed"
	}
	event := audit.Event{Actor: j.OwnerID, Action: "usage_monitor.context_clear", Target: j.WorkerID, Outcome: "reserved"}
	if err := s.audit(ctx, event); err != nil {
		return "failed"
	}
	// Turning the preference off or stopping the monitor closes the call
	// before the Worker's next check.
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				current, err := s.db.ContextClearCurrent(ctx, j, time.Now())
				if err != nil || !current {
					cancel()
					return
				}
			}
		}
	}()
	var dispatched atomic.Bool
	reply, err := s.call(ctx, on, args, func(ctx context.Context) (bool, error) {
		ok, err := s.db.DispatchContextClear(ctx, j, time.Now())
		if ok && err == nil {
			dispatched.Store(true)
		}
		return ok, err
	})
	cancel()
	<-watched
	r, valid := reply.(ops.UsageContextClearResult)
	status := r.Status
	switch {
	case !dispatched.Load():
		status = "unavailable"
		if err != nil {
			switch code := usageMonitorRefusal(err); code {
			case "offline", "worker_update", "not_shared":
				status = code
			case "forbidden":
				status = "changed"
			}
		}
	case err != nil:
		status = "uncertain"
		if refused, ok := contextClearRefusedBeforeInput(err); ok {
			status = refused
		}
	case !valid || r.Validate() != nil:
		status = "uncertain"
	}
	event.Outcome = status
	logCtx, stop := context.WithTimeout(context.WithoutCancel(parent), 3*time.Second)
	defer stop()
	if err := s.audit(logCtx, event); err != nil {
		s.log.Warn("usage: could not record context clear audit", "worker_id", j.WorkerID)
	}
	return status
}
