package server

import (
	"context"
	"fmt"

	"github.com/patrick-1984/ai-minion/internal/hub/accessconv"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
)

// OrderStore is the init order of the store module. It comes right after the
// core module so that every later module can [Require] the database.
const OrderStore = 10

// storeModuleName is the name of the module that opens the Hub database.
const storeModuleName = "store"

func init() {
	if err := registerStore(DefaultRegistry); err != nil {
		panic(err)
	}
}

// registerStore adds the store module to r.
func registerStore(r *Registry) error {
	return r.Register(storeModuleName, OrderStore, initStore, DeclaresService[*store.Store]())
}

// initStore opens the Hub database in the data dir (applying the pending
// migrations), applies the withdrawal list to it (epic E7), provides it as
// *store.Store, closes it at stop and adds the readiness check "database".
// The list is applied before any module can open an endpoint, and a list that
// cannot be applied stops the start: there is no way to skip it.
func initStore(ctx context.Context, env *Env) error {
	cfg, err := Require[*Config](env)
	if err != nil {
		return err
	}
	health, err := Require[*Health](env)
	if err != nil {
		return err
	}
	st, err := store.OpenContext(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	// The one access model (v0.34.0): the master sessions become grants,
	// before the withdrawal list deletes again a converted grant that was
	// revoked before (a restored backup converts to the same ids).
	if err := convertAccess(ctx, st, cfg); err != nil {
		_ = st.Close()
		return err
	}
	applied, err := st.ApplyWithdrawals(ctx)
	if err != nil {
		_ = st.Close()
		return err
	}
	if applied.Total() > 0 || applied.Added > 0 {
		cfg.logger().Info("withdrawal list applied", "applied", applied.Total(), "added", applied.Added)
	}
	if err := Provide(env, st); err != nil {
		_ = st.Close()
		return err
	}
	env.OnStop(func(context.Context) error { return st.Close() })
	health.AddReadyCheck("database", func(ctx context.Context) error { return checkStore(ctx, st) })
	return nil
}

// checkStore is the readiness check "database": the database answers.
//
// It does not query the schema. SQL lives only in the store packages (AD-16),
// and "migrations applied" holds by construction: [store.OpenContext] applies
// the pending migrations synchronously and fails otherwise, so initStore never
// gets a *store.Store with unapplied migrations, and [Health.MarkStarted] runs
// only after [Kernel.Start] returned, that is after every init function.
func checkStore(ctx context.Context, st *store.Store) error {
	if err := st.DB().PingContext(ctx); err != nil {
		return fmt.Errorf("database does not answer: %w", err)
	}
	return nil
}

// convertAccess converts a database that is not converted to the one access
// model (accessconv.Start), unless the operator deferred it, and logs the
// outcome. A conversion that fails its check leaves the database on the old
// rules (the reason is kept for the Access page). Only a failure to read the
// withdrawal list stops the start.
func convertAccess(ctx context.Context, st *store.Store, cfg *Config) error {
	res, err := accessconv.Start(ctx, st, cfg.DeferAccessConversion)
	if err != nil {
		return err
	}
	log := cfg.logger()
	switch {
	case res.Converted:
		log.Info("master sessions converted into grants", "grants", res.Summary.Grants, "suspended", res.Summary.Suspended,
			"tied", res.Summary.Tied, "pipe", res.Summary.Pipe, "nominations", res.Summary.Nominations,
			"dropped", accessconv.DroppedTotal(res.Summary))
	case res.Err != nil:
		log.Error("the master sessions were not converted into grants; the Hub runs on the old rules of Minion control", "error", res.Err.Error())
	case res.OldRules != "":
		log.Warn("the conversion of the master sessions into grants is deferred: the Hub runs on the old rules of Minion control")
	}
	return nil
}

// Why a database runs on the old rules (store.AccessOldRulesReason).
const (
	AccessReasonDeferred    = accessconv.ReasonDeferred
	AccessReasonCheckFailed = accessconv.ReasonCheckFailed
)
