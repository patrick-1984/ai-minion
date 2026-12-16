package server

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
)

// workerDiagModuleOrder places the diagnostics after the routing module.
const workerDiagModuleOrder = routeModuleOrder + 2

func init() { registerWorkerDiagModule(DefaultRegistry) }

// registerWorkerDiagModule registers the diagnostics of the Workers'
// connections and devices (Android hands-off plan, AND-08, AND-29, AND-32,
// contract C2): the private call op diag_report_v1 of the Workers, the
// record of every connection's end, and worker_diag_status for the Worker
// page.
func registerWorkerDiagModule(r *Registry) {
	if err := r.Register("worker_diag", workerDiagModuleOrder, initWorkerDiag, DeclaresService[*workers.Diag]()); err != nil {
		panic(err)
	}
}

func initWorkerDiag(_ context.Context, env *Env) error {
	st, err := Require[*store.Store](env)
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
	var removalDays func() (int, error)
	if settings, err := Require[*SettingsService](env); err == nil {
		resolver := settings.Resolver()
		removalDays = func() (int, error) {
			v, err := resolver.Resolve(config.KeyWorkerAutoRemoveOfflineDays)
			if err != nil {
				return 0, err
			}
			return config.ParseWorkerAutoRemoveOfflineDays(v.Value)
		}
	}
	var log *slog.Logger
	if cfg, err := Require[*Config](env); err == nil {
		log = cfg.logger()
	}
	d := workers.NewDiag(st, svc.Registry(), log, removalDays)
	if err := d.Bind(svc); err != nil {
		return fmt.Errorf("bind the worker diagnostics: %w", err)
	}
	if err := api.RegisterWorkerDiag(handlers, d); err != nil {
		return err
	}
	// Gate finding 24: the Worker page shows the device's file switch live.
	if rt, err := Require[*workers.Router](env); err == nil {
		rt.SetLiveFileTransfer(d.LiveFileTransfer)
	}
	return Provide(env, d)
}
