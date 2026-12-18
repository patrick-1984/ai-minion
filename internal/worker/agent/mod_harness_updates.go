package agent

import (
	"context"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// Module name and start order of the scheduled harness updates. It starts
// after the core module, whose store and executor it needs, and before the
// connector, so that its op and feature are in the first hello.
const (
	// ModuleHarnessUpdates keeps the harness installations current.
	ModuleHarnessUpdates = "harness_updates"
	// OrderHarnessUpdates is its start order.
	OrderHarnessUpdates = 170
)

func init() { RegisterModule(ModuleHarnessUpdates, OrderHarnessUpdates, startHarnessUpdates) }

// startHarnessUpdates runs the scheduled vendor updates on a Linux Worker of
// an ordinary user. It needs no Hub and no monitored session: it is on by
// default, worker config harness_updates=off turns it off locally and the
// Hub's per-Worker switch turns it off from the Hub.
func startHarnessUpdates(ctx context.Context, env *Env) (StopFunc, error) {
	if !harnessUpdatesSupported() {
		return nil, nil
	}
	st, err := Require[*store.Store](env)
	if err != nil {
		return nil, err
	}
	ex, err := Require[*Executor](env)
	if err != nil {
		return nil, err
	}
	s := env.Settings()
	log := s.logger()
	local := func() bool { return freshResolve(s.Resolver, config.KeyHarnessUpdates, "on") != "off" }
	u := newHarnessUpdater(st, log, local)
	ex.Handle(ops.OpHarnessUpdates, func(ctx context.Context, rq Request) (any, error) {
		return ex.harnessUpdatesOp(ctx, rq, u)
	})
	if !ex.handles(ops.OpHarnessUpdates) {
		// A restricted executor (the Worker of a Claude app) runs no updater.
		return nil, nil
	}
	ex.harnessUpdates.Store(u)
	log.Info("harness updates: Claude Code and Codex are kept current with their own updaters",
		"interval", harnessUpdateInterval, "enabled", local(), "change", "minion worker config set "+config.KeyHarnessUpdates+" off")
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		u.Run(runCtx)
	}()
	return func(stop context.Context) error {
		cancel()
		select {
		case <-done:
		case <-stop.Done():
		case <-time.After(harnessUpdateTimeout):
		}
		return nil
	}, nil
}

// harnessUpdatesOp serves harness_updates: only the current owner's Hub
// scheduler on the authenticated link may set the Hub's switch.
func (e *Executor) harnessUpdatesOp(ctx context.Context, rq Request, u *harnessUpdater) (ops.HarnessUpdatesResult, error) {
	denied := apiErr(proto.CodeForbidden, "", "only the current Worker owner's Hub scheduler can set harness updates")
	link, linked := ctx.Value(usageMaintenanceLinkKey{}).(usageMaintenanceLink)
	owner := e.policy.OwnerID()
	origin := rq.Origin
	if !linked || link.ctx == nil || link.ctx.Err() != nil || owner == "" || origin == nil || origin.Kind != proto.OriginUser ||
		origin.UserID != owner || origin.ActorID != "" || origin.Validate() != nil {
		return ops.HarnessUpdatesResult{}, denied
	}
	_, a, err := prepare[ops.HarnessUpdatesArgs](rq)
	if err != nil {
		return ops.HarnessUpdatesResult{}, err
	}
	if a.WorkerID != e.policy.WorkerID() || rq.TargetWorkerID != "" && rq.TargetWorkerID != a.WorkerID {
		return ops.HarnessUpdatesResult{}, denied
	}
	if err := u.SetHub(ctx, a.HubEnabled); err != nil {
		return ops.HarnessUpdatesResult{}, apiErr(proto.CodeInternal, "", "could not record the Hub switch")
	}
	return u.Status(ctx), nil
}
