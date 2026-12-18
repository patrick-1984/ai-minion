package server

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// harnessUpdateSync is how often the Hub sends its per-Worker switch of the
// scheduled harness updates to each connected Worker and reads back the
// Worker's record. A change of the switch and a new connection are sent at
// once.
const harnessUpdateSync = 10 * time.Minute

// harnessUpdatesScheduler synchronizes the Hub's switch with the Workers.
// The Workers run the updates on their own schedule; the Hub sends no
// command and no version.
type harnessUpdatesScheduler struct {
	db   *store.Store
	list func() []workers.Online
	call func(context.Context, workers.Online, ops.HarnessUpdatesArgs) (ops.HarnessUpdatesResult, error)
	log  *slog.Logger

	mu      sync.Mutex
	pending map[string]bool
	wake    chan struct{}
}

func registerHarnessUpdates(env *Env, st *store.Store, r *api.Registry, svc *workers.Service, rt *workers.Router) (*harnessUpdatesScheduler, error) {
	cfg, err := Require[*Config](env)
	if err != nil {
		return nil, err
	}
	az, err := Require[*authz.Authorizer](env)
	if err != nil {
		return nil, err
	}
	s := &harnessUpdatesScheduler{db: st, list: svc.Registry().List, call: rt.CallHarnessUpdates,
		log: cfg.logger(), pending: map[string]bool{}, wake: make(chan struct{}, 1)}
	err = api.HandleTyped(r, ops.OpWorkerHarnessUpdatesSet, func(ctx context.Context, c *api.Call, a ops.WorkerHarnessUpdatesSetArgs) (ops.WriteResult, error) {
		p := c.Principal
		if err := allowHarnessUpdatesSet(ctx, az, p, c.Identity.Actor, a.WorkerID); err != nil {
			return ops.WriteResult{}, err
		}
		c.AuditDetail = "harness_updates=off"
		if a.Enabled {
			c.AuditDetail = "harness_updates=on"
		}
		if err := st.SetWorkerHarnessUpdates(ctx, a.WorkerID, a.Enabled, p.UserID); err != nil {
			if errors.Is(err, store.ErrWorkerNotFound) {
				return ops.WriteResult{}, api.NewError(proto.CodeNotFound, "the Worker does not exist")
			}
			return ops.WriteResult{}, err
		}
		s.soon(a.WorkerID)
		return ops.WriteResult{Outcome: ops.OutcomeDelivered, Warnings: []ops.Warning{}}, nil
	})
	if err != nil {
		return nil, err
	}
	svc.Registry().OnAdd(func(w workers.Online, _ workers.OpSession) {
		if !w.Pending && w.HasFeature(proto.FeatureHarnessUpdatesV1) {
			s.soon(w.WorkerID)
		}
	})
	return s, nil
}

// harnessUpdatesDecider is the part of the authorizer the switch needs.
type harnessUpdatesDecider interface {
	DecideOwner(context.Context, authz.Principal, ops.ActionSet, authz.Resource) (string, error)
	Decide(context.Context, authz.Principal, ops.ActionSet, authz.Resource) error
}

// allowHarnessUpdatesSet admits the Worker's owner and an administrator,
// acting as themselves; a person with only a grant on the Worker, a Worker
// identity and an act-as session are refused.
func allowHarnessUpdatesSet(ctx context.Context, az harnessUpdatesDecider, p authz.Principal, actor, workerID string) error {
	refused := api.NewError(proto.CodeForbidden, "only the Worker's owner or an administrator, acting as themselves, can change its harness updates")
	if actor == "" || p.UserID == "" || p.Kind == authz.KindWorker || p.ActorID != "" {
		return refused
	}
	owner, err := az.DecideOwner(ctx, p, ops.MustActionSet(ops.ActionOperate, ops.ActionManage), authz.WorkerResource{ID: workerID})
	if err != nil {
		return err
	}
	if owner != p.UserID && az.Decide(ctx, p, ops.MustActionSet(ops.ActionManage), authz.WorkerResource{ID: workerID}) != nil {
		return refused
	}
	return nil
}

// soon marks a Worker for the next pass and wakes the loop.
func (s *harnessUpdatesScheduler) soon(workerID string) {
	s.mu.Lock()
	s.pending[workerID] = true
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *harnessUpdatesScheduler) run(ctx context.Context) {
	tick := time.NewTicker(harnessUpdateSync)
	defer tick.Stop()
	for {
		all := false
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			all = true
		case <-s.wake:
		}
		s.mu.Lock()
		pending := s.pending
		s.pending = map[string]bool{}
		s.mu.Unlock()
		for _, w := range s.list() {
			if ctx.Err() != nil {
				return
			}
			if all || pending[w.WorkerID] {
				s.sync(ctx, w)
			}
		}
	}
}

// sync sends the switch to one connected Worker and records its answer.
func (s *harnessUpdatesScheduler) sync(parent context.Context, w workers.Online) {
	if w.Pending || !w.HasFeature(proto.FeatureHarnessUpdatesV1) || !w.Announces(ops.OpHarnessUpdates) {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	enabled, err := s.db.WorkerHarnessUpdatesEnabled(ctx, w.WorkerID)
	if err != nil {
		return
	}
	report, err := s.call(ctx, w, ops.HarnessUpdatesArgs{WorkerID: w.WorkerID, HubEnabled: enabled})
	if err != nil {
		s.log.Debug("harness updates: the Worker did not answer", "worker_id", w.WorkerID, "code", api.ErrorOf(err).Code)
		return
	}
	if err := s.db.RecordWorkerHarnessUpdates(ctx, w.WorkerID, report, time.Now()); err != nil {
		s.log.Warn("harness updates: could not record a Worker's report", "worker_id", w.WorkerID)
	}
}
