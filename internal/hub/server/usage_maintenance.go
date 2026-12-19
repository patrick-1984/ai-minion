package server

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Version checks have their own bounded slots. An installation does not
// occupy a quota-check slot or inherit the account's measurement cadence.
func (s *usageMonitorScheduler) runMaintenance(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.maintenanceWake:
		}
		s.maintainDue(ctx)
	}
}

func (s *usageMonitorScheduler) maintainDue(ctx context.Context) {
	var group sync.WaitGroup
	defer group.Wait()
	slots := make(chan struct{}, 3)
	for range 12 {
		select {
		case <-ctx.Done():
			return
		case slots <- struct{}{}:
		}
		job, err := s.db.ClaimUsageMaintenance(ctx, time.Now())
		if err != nil || job.SessionID == "" {
			if err != nil && ctx.Err() == nil {
				s.log.Warn("usage: could not read scheduled harness updates")
			}
			return
		}
		if job.AttemptID == "" {
			<-slots
			continue
		}
		group.Go(func() {
			defer func() { <-slots }()
			s.maintain(ctx, job)
		})
	}
}

func (s *usageMonitorScheduler) maintain(ctx context.Context, j store.MonitorJob) {
	result := s.runMaintenanceAttempt(ctx, j)
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.db.FinishUsageMaintenance(save, j, result, time.Now()); err != nil {
		s.log.Warn("usage: could not record a maintenance result", "worker_id", j.WorkerID)
	}
}

func (s *usageMonitorScheduler) runMaintenanceAttempt(parent context.Context, j store.MonitorJob) ops.UsageMaintenanceResult {
	result := func(status string) ops.UsageMaintenanceResult { return ops.UsageMaintenanceResult{Status: status} }
	on, ok := s.online(j.WorkerID)
	switch {
	case !ok:
		return result("offline")
	case on.Pending || on.WorkerID != j.WorkerID || on.OwnerID != j.OwnerID:
		return result("changed")
	case !on.HasFeature(proto.FeatureUsageMonitorV1) || !on.HasFeature(proto.FeatureUsageMaintenanceV1) || !on.Announces(ops.OpUsageMaintenance):
		return result("worker_update")
	}
	until := time.Now().Add(55 * time.Second)
	ctx, cancel := context.WithDeadline(parent, until)
	defer cancel()
	args := ops.UsageMaintenanceArgs{
		Target:   ops.Target{WorkerID: j.WorkerID, SessionName: j.Name},
		Monitor:  ops.UsageMonitorTarget{SessionID: j.SessionID, Name: j.Name, AccountID: j.AccountID, Provider: j.Provider, Harness: j.Harness, AuthMode: j.AuthMode, Binding: j.Binding, ExpiresAt: until.UnixMilli()},
		Revision: j.Revision, AttemptID: j.AttemptID, InstalledDetail: true,
	}
	if args.Validate() != nil {
		return result("changed")
	}
	event := audit.Event{Actor: j.OwnerID, Action: "usage_monitor.maintenance", Target: j.WorkerID, Outcome: "reserved"}
	if err := s.audit(ctx, event); err != nil {
		return result("failed")
	}

	// A browser may disable updates or remove the monitor during staging.
	// Closing the RPC signals the Worker to stop before its next effect.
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
				current, err := s.db.MaintenanceCurrent(ctx, j, time.Now())
				if err != nil || !current {
					cancel()
					return
				}
			}
		}
	}()
	var dispatched atomic.Bool
	reply, err := s.call(ctx, on, args, func(ctx context.Context) (bool, error) {
		ok, err := s.db.DispatchMaintenance(ctx, j, time.Now())
		if ok && err == nil {
			dispatched.Store(true)
		}
		return ok, err
	})
	cancel()
	<-watched
	r, valid := reply.(ops.UsageMaintenanceResult)
	r = r.WithKnownReason()
	switch {
	case !dispatched.Load():
		status := "unavailable"
		if err != nil {
			switch code := usageMonitorRefusal(err); code {
			case "offline", "worker_update", "not_shared":
				status = code
			case "forbidden":
				status = "changed"
			}
		}
		r = result(status)
	case err != nil || !valid || r.Validate() != nil:
		r = result("uncertain")
	}
	event.Outcome = r.Status
	logCtx, stop := context.WithTimeout(context.WithoutCancel(parent), 3*time.Second)
	defer stop()
	if err := s.audit(logCtx, event); err != nil {
		s.log.Warn("usage: could not record maintenance audit", "worker_id", j.WorkerID)
	}
	return r
}
