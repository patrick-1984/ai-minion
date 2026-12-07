package server

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/logx"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// workersRemoveModuleOrder places the removal module after the workers (30),
// REST (40) and API-key (45) modules whose services and registry it uses.
const workersRemoveModuleOrder = 50

func init() {
	DeclareLiveSetting(config.KeyWorkerAutoRemoveOfflineDays)
	registerWorkersRemoveModule(DefaultRegistry)
}

// registerWorkersRemoveModule registers the module of Story 4.10 in r. It
// requires the store, the audit log, the workers service, the REST handler
// registry and the settings service, builds the one [*workers.Remover] of the
// Hub and binds the operation worker_remove to it.
//
// The removal transaction runs these steps with the tombstone:
//
//   - the API keys bound to the Worker are revoked (store.RevokeAPIKeysBoundToWorker);
//   - every trust row of the Worker and its sessions is deleted, for every
//     receiver (store.DeleteTrustOfWorker, Story 6.6), and every
//     session-control grant of its sessions (store.DeleteSessionControlOfWorker);
//   - the ok audit record is written.
//
// The signed revoke goes to an online Worker through the registry of the
// workers service.
//
// The module also installs the removal behind the worker_retire call of a
// Worker (Story 4.7, amendment A-16) with [workers.Service.SetRemoveWorker]: the
// same transaction steps, the ok audit record inside the transaction, and no
// live revoke, because the call ends the connection itself. A Worker that is
// already removed is the idempotent success of that call.
//
// The same removal serves the automatic removal of Workers that stay offline
// (epic E9, setting worker_auto_remove_offline_days; see startAutoRemove).
func registerWorkersRemoveModule(r *Registry) {
	if err := r.Register("workers_remove", workersRemoveModuleOrder, initWorkersRemove); err != nil {
		panic(err)
	}
}

func initWorkersRemove(ctx context.Context, env *Env) error {
	cfg, err := Require[*Config](env)
	if err != nil {
		return err
	}
	st, err := Require[*store.Store](env)
	if err != nil {
		return err
	}
	auditLog, err := Require[*audit.Log](env)
	if err != nil {
		return err
	}
	svc, err := Require[*workers.Service](env)
	if err != nil {
		return err
	}
	handlers, err := Require[*api.Registry](env)
	if err != nil {
		return err
	}
	settings, err := Require[*SettingsService](env)
	if err != nil {
		return err
	}
	cleanup := func(live workers.LiveRevoker) workers.RemoveConfig {
		return workers.RemoveConfig{
			Store:   st,
			Auditor: auditLog,
			Live:    live,
			Keys: workers.CleanupFunc(func(ctx context.Context, tx *sql.Tx, workerID string) error {
				_, err := st.RevokeAPIKeysBoundToWorker(ctx, tx, workerID, store.UnixMS(time.Now()))
				return err
			}),
			Trust: workers.CleanupFunc(func(ctx context.Context, tx *sql.Tx, workerID string) error {
				if _, err := st.DeleteTrustOfWorker(ctx, tx, workerID); err != nil {
					return err
				}
				_, err := st.DeleteSessionControlOfWorker(ctx, tx, workerID)
				return err
			}),
			Logger: cfg.logger(),
		}
	}
	rm, err := workers.NewRemover(cleanup(&workers.RegistryRevoker{Registry: svc.Registry()}))
	if err != nil {
		return fmt.Errorf("build the Worker remover: %w", err)
	}
	retire, err := workers.NewRemover(cleanup(nil))
	if err != nil {
		return fmt.Errorf("build the Worker retirement: %w", err)
	}
	svc.SetRemoveWorker(retireRemoval(retire), true)
	if err := api.RegisterWorkerRemove(handlers, &api.WorkerRemoveHandler{Remover: rm}); err != nil {
		return fmt.Errorf("register worker_remove: %w", err)
	}
	return startAutoRemove(ctx, env, cfg, st, svc, retire, settings)
}

// startAutoRemove sets up the automatic removal of Workers that stay offline
// (epic E9). At the Hub start, before any Worker can connect (the Hub answers
// no request until every module has started), it moves last_seen_at of every
// Worker over the time during which the Hub did not run. The setting is live
// and must be a whole number of days from 0. The job runs from the start of
// the Hub to its stop, also while the setting is off; it removes through rm,
// the removal without a live revoke, because it removes only a Worker that is
// not connected.
func startAutoRemove(ctx context.Context, env *Env, cfg *Config, st *store.Store, svc *workers.Service, rm *workers.Remover, settings *SettingsService) error {
	if err := st.ShiftLastSeen(ctx, store.NowMS()); err != nil {
		return fmt.Errorf("move the Workers' last-seen times over the time the Hub did not run: %w", err)
	}
	days := func(r *config.Resolver) (int, error) {
		v, err := r.Resolve(config.KeyWorkerAutoRemoveOfflineDays)
		if err != nil {
			return 0, err
		}
		return config.ParseWorkerAutoRemoveOfflineDays(v.Value)
	}
	settings.OnChange([]string{config.KeyWorkerAutoRemoveOfflineDays}, func(proposed *config.Resolver) error {
		_, err := days(proposed)
		return err
	}, nil)
	resolver := settings.Resolver()
	ar, err := workers.NewAutoRemover(workers.AutoRemoveConfig{
		Store: st, Registry: svc.Registry(), Remover: rm, Logger: cfg.logger(),
		Days: func() (int, error) { return days(resolver) },
	})
	if err != nil {
		return fmt.Errorf("build the automatic removal: %w", err)
	}
	jobCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	started := false
	env.OnStart(func(context.Context) error {
		started = true
		go func() { defer close(done); ar.Run(jobCtx) }()
		return nil
	})
	env.OnStop(func(stop context.Context) error {
		cancel()
		if !started {
			return nil
		}
		select {
		case <-done:
		case <-stop.Done():
			return nil
		}
		finalStamp(stop, ar.Stamp, cfg.logger())
		return nil
	})
	return nil
}

// finalStamp records at a clean stop that the Hub ran until now: the next
// start moves last_seen_at only over the time the Hub did not run. A failure
// is logged best effort, so that a stalled log sink cannot hold up the stop.
func finalStamp(stop context.Context, stamp func(context.Context) error, log *slog.Logger) {
	if err := stamp(stop); err != nil {
		logx.BestEffortUntil(stop, log, slog.LevelWarn, "automatic removal of offline Workers: the final stamp failed", "error", err.Error())
	}
}

// retireRemoval adapts the remover to the removal function of the worker_retire
// call. The actor is the retiring Worker ("worker:<id>"), with its reason for
// leaving (reset or replace) when it gave one. The Remover writes the ok audit
// record in its transaction; not_found (removed meanwhile, or by a duplicate
// call) is the success of an idempotent retirement.
func retireRemoval(rm *workers.Remover) workers.RemoveWorkerFunc {
	return func(ctx context.Context, workerID, removedBy, reason string, _ int64) error {
		_, err := rm.Remove(ctx, workers.RemoveActor{ID: removedBy, Reason: reason}, workerID)
		if proto.CodeOf(err) == proto.CodeNotFound {
			return nil
		}
		return err
	}
}
