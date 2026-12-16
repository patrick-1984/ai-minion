package server

import (
	"context"
	"fmt"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/obs/compliance"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// routeModuleOrder places the routing module after the workers module (30) and
// the api module (40), whose service and handler registry it needs.
const routeModuleOrder = 50

func init() {
	// Live: session_create resolves hidden_sessions on every call.
	DeclareLiveSetting(config.KeyHiddenSessions)
	registerRouteModule(DefaultRegistry)
}

// registerRouteModule registers the routing module in r (Story 5.1). It
// provides no service: it builds the [workers.Router] and registers the
// handlers of workers_list and of the core Worker ops on the api handler
// registry, so that a running Hub routes them to the connected Workers
// instead of answering unsupported_op. It also gives the dispatcher the router
// as target resolver, so that a request addresses a session as
// "worker-name:session-name" and is resolved for the authenticated caller.
//
// The three pipe ops are not plain-routed here: the Hub is the pipe broker
// (AD-23), and the pipe module (Story 7.4, mod_pipe.go) registers them with
// the broker, over the router this module provides. Without the pipe module a
// Hub answers them with unsupported_op; it never routes pipe_send past the
// broker, which would skip the limits, the budget and the history.
func registerRouteModule(r *Registry) {
	if err := r.Register("route", routeModuleOrder, initRoute, DeclaresService[*workers.Router](),
		DeclaresService[*workers.PresetDelivery]()); err != nil {
		panic(err)
	}
}

func initRoute(ctx context.Context, env *Env) error {
	cfg, err := Require[*Config](env)
	if err != nil {
		return err
	}
	svc, err := Require[*workers.Service](env)
	if err != nil {
		return err
	}
	az, err := Require[*authz.Authorizer](env)
	if err != nil {
		return err
	}
	handlers, err := Require[*api.Registry](env)
	if err != nil {
		return err
	}
	st, err := Require[*store.Store](env)
	if err != nil {
		return err
	}
	settings, err := Require[*SettingsService](env)
	if err != nil {
		return err
	}
	// hidden_sessions is resolved on every call (live); a value that does not
	// resolve counts as disabled (fail closed).
	resolver := settings.Resolver()
	hubPolicy := func() string {
		r, err := resolver.Resolve(config.KeyHiddenSessions)
		if err != nil || r.Value == "" {
			return config.HiddenSessionsDisabled
		}
		return r.Value
	}
	rt, err := workers.NewRouter(workers.RouterConfig{
		Telemetry: svc.Telemetry,
		Monitor:   complianceMonitor(env),
		Backend:   workers.RegistryBackend(svc.Registry()),
		Directory: workers.StoreDirectory{Store: st},
		Authz:     az,
		OwnerName: func(ctx context.Context, ownerID string) string {
			u, err := st.UserByID(ctx, ownerID)
			if err != nil {
				return ""
			}
			return u.Username
		},
		Logger:      cfg.logger(),
		UserManaged: userManaged(st),
		// v0.34.0: the refusal of a Worker that is not user-managed names
		// grants on a converted Hub.
		AccessConverted: st.AccessConverted,
		ContentManaged:  contentManaged(st),
		HiddenSessions:  hiddenSessionsPolicy(hubPolicy, st),
		// Each Worker's own choice (v0.23.0) wins over the caller's
		// account-wide preference.
		WorkerHiddenSessions: st,
		// How the Hub updates each Worker (v0.24.0): off refuses worker_update.
		WorkerAppUpdate: st,
		// The Unattended preset (contract C1), listed for the Worker page.
		WorkerUnattended: st,
		HubFiles:         hubFileRule(settings, st),
		Codes:            &workers.SessionCodes{Store: st, Log: cfg.logger()},
	})
	if err != nil {
		return fmt.Errorf("route: %w", err)
	}
	if err := api.RegisterWorkersList(handlers, rt); err != nil {
		return fmt.Errorf("route: %w", err)
	}
	for _, name := range ops.CoreWorkerOpNames {
		switch name {
		case ops.OpPipeSend, ops.OpPipeRead, ops.OpPipeWait:
			continue // served by the pipe module
		}
		if err := api.RegisterWorkerOp(handlers, name, rt); err != nil {
			return fmt.Errorf("route: %w", err)
		}
	}
	// Central Worker update (v0.9.0): admin-only ops routed like the others
	// (the dispatcher decides the action manage on the named Worker). Remote
	// debug (v0.10.0): the owner or an admin (operate or manage), audited; the
	// Worker itself refuses unless it allows it. Connected pause (AND-09): the
	// owner or an admin reads the work pause and resumes work.
	// Device control (on-device adb) of an Android Worker: the Hub reads the
	// status and can disable, never enable. The shell-power ops stay local to
	// the Worker, which refuses them from the Hub.
	for _, name := range ops.AdbHubOpNames {
		if err := api.RegisterWorkerOp(handlers, name, rt); err != nil {
			return fmt.Errorf("route: %w", err)
		}
	}
	for _, name := range []string{ops.OpWorkerUpdate, ops.OpWorkerUpdateStatus, ops.OpWorkerDebug, ops.OpWorkerLogs,
		ops.OpWorkerPauseState, ops.OpWorkerResumeWork} {
		if err := api.RegisterWorkerOp(handlers, name, rt); err != nil {
			return fmt.Errorf("route: %w", err)
		}
	}
	// App install on an Android Worker (v0.25.0): the dispatcher decides the
	// action app_install on the named Worker (owner, admin, an API key that
	// names it, or the apps_install flag of a verified grant or acceptance)
	// and audits every request with the outcome; the Worker answers only when
	// it announced app.install.v1.
	for _, name := range ops.AppInstallOpNames {
		if err := api.RegisterWorkerOp(handlers, name, rt); err != nil {
			return fmt.Errorf("route: %w", err)
		}
	}
	// Managed package operations through the Android controller (AND-12,
	// AND-14): the dispatcher decides app_install on the named Worker; the
	// Router refuses sessions and signs the operation for the enrolled
	// controller.
	if err := api.RegisterWorkerOp(handlers, ops.OpDevicePackages, rt); err != nil {
		return fmt.Errorf("route: %w", err)
	}
	// Make this device hands-off (DESIGN-15 item 1): the Hub routes the
	// request to show the screen on the device, decided like app_install.
	if err := api.RegisterWorkerOp(handlers, ops.OpDeviceHandsoff, rt); err != nil {
		return fmt.Errorf("route: %w", err)
	}
	// Kept sessions (v0.24.0): session_keep_set is a session write routed
	// like set_task (the dispatcher decides operate on the named session; a
	// Worker that does not serve it answers unsupported_op).
	for _, name := range ops.KeepWorkerOpNames {
		if err := api.RegisterWorkerOp(handlers, name, rt); err != nil {
			return fmt.Errorf("route: %w", err)
		}
	}
	// The caller's own preferences (account_prefs, account_prefs_set), next to
	// the hidden-sessions policy they feed.
	allows := func(hub string, user bool) bool {
		return workers.HiddenSessionsPolicy{Hub: hub, UserAllows: user}.Allows()
	}
	if err := api.RegisterAccountPrefs(handlers, st, az, hubPolicy, allows); err != nil {
		return fmt.Errorf("route: %w", err)
	}
	// The Worker's own hidden-sessions choice (v0.23.0): its owner or an
	// administrator.
	if err := api.RegisterWorkerHiddenSessions(handlers, st, az, hubPolicy); err != nil {
		return fmt.Errorf("route: %w", err)
	}
	// The Unattended preset of an Android Worker (contract C1, D10):
	// administrators only. A change is sent live on the Worker's
	// authenticated connection (hub.policy) and acknowledged after the
	// device stored it; the welcome carries it for the initial state.
	reg := svc.Registry()
	reg.OnAdd(func(info workers.Online, _ workers.OpSession) {
		// The platform of the signed hello, for the check of an offline Worker.
		if err := st.SetWorkerPlatform(context.Background(), info.WorkerID, info.Facts.OS); err != nil {
			cfg.logger().Warn("cannot record the Worker platform", "worker_id", info.WorkerID, "error", err.Error())
		}
	})
	deliveryCtx, stopDelivery := context.WithCancel(context.Background())
	env.OnStop(func(context.Context) error { stopDelivery(); return nil })
	delivery := workers.NewPolicyDelivery(deliveryCtx, st, reg, cfg.logger())
	// Gate finding 24: the Hub's side of file transfer reaches the app too,
	// and a change of the Hub-wide policy is offered to every Android Worker.
	delivery.UseFiles(hubFileRule(settings, st))
	settings.OnChange([]string{config.KeyFileTransferPolicy}, nil, func(ctx context.Context, _ *config.Resolver) error {
		if err := st.BumpAndroidPolicyRevisions(ctx); err != nil {
			return err
		}
		delivery.DeliverAll()
		return nil
	})
	// How the Hub updates a Worker (v0.24.0, AND-37/38): administrators only;
	// a legacy Ask migrated by the assignment is delivered live (hub.policy).
	if err := api.RegisterWorkerAppUpdate(handlers, st, delivery.Deliver); err != nil {
		return fmt.Errorf("route: %w", err)
	}
	// A controller enrollment assigns the Unattended preset and delivers it
	// the same way (gate B finding 2; the app jobs module takes it).
	if err := Provide(env, &workers.PresetDelivery{HubHidden: hubPolicy, Deliver: delivery.Deliver}); err != nil {
		return err
	}
	if err := api.RegisterWorkerUnattended(handlers, st, api.WorkerUnattendedDeps{
		HubHidden: hubPolicy,
		Platform: func(ctx context.Context, workerID string) (string, error) {
			if on, ok := reg.Get(workerID); ok && on.Facts.OS != "" {
				return on.Facts.OS, nil
			}
			return st.WorkerPlatform(ctx, workerID)
		},
		Deliver: delivery.Deliver,
		State: func(ctx context.Context, workerID string) string {
			del, ok, err := st.WorkerPolicyDelivery(ctx, workerID)
			if err != nil {
				return ""
			}
			on, online := reg.Get(workerID)
			return workers.PolicyState(del, ok, on, online)
		},
	}); err != nil {
		return fmt.Errorf("route: %w", err)
	}
	// The Unattended preset as the Worker page shows it (worker_unattended
	// and its alias worker_unattended_panel): the same live calculation as
	// workers_list (delivery record, connection, features, effective update
	// policy), for a caller who may read the Worker.
	if err := api.RegisterWorkerUnattendedRead(handlers, api.WorkerUnattendedReadDeps{
		Worker: func(ctx context.Context, p authz.Principal, workerID string) (ops.WorkerInfo, bool, error) {
			list, err := rt.ListWorkers(ctx, p, true)
			if err != nil {
				return ops.WorkerInfo{}, false, err
			}
			for _, w := range list {
				if w.ID == workerID {
					return w, true, nil
				}
			}
			return ops.WorkerInfo{}, false, nil
		},
		Preset: st.WorkerUnattendedOf,
	}); err != nil {
		return fmt.Errorf("route: %w", err)
	}
	// What the caller may do on a Worker now (AND-23, D9): the same
	// authorization and user-managed switch as the Router, per action.
	if err := api.RegisterWorkerRights(handlers, api.WorkerRightsDeps{
		Decider: az, UserManaged: userManaged(st), APIKey: st.APIKeyByID,
	}); err != nil {
		return fmt.Errorf("route: %w", err)
	}
	// The same router resolves the human form of a target (pi-1:minion-3)
	// for the authenticated caller, on every Worker op.
	if err := api.RegisterTargetResolution(handlers, rt); err != nil {
		return fmt.Errorf("route: %w", err)
	}
	return Provide(env, rt)
}

// userManaged reads the user-managed switch of a Worker (Minion control).
// contentManaged is userManaged for recording session content: a Worker the
// Hub no longer has (it is being removed) is not user-managed, whatever the
// default of a missing control row says.
func contentManaged(st *store.Store) func(ctx context.Context, workerID string) (bool, error) {
	return st.WorkerContentManaged
}

func userManaged(st *store.Store) func(ctx context.Context, workerID string) (bool, error) {
	return func(ctx context.Context, workerID string) (bool, error) {
		c, err := st.WorkerControl(ctx, workerID)
		return c.UserManaged, err
	}
}

// hiddenSessionsPolicy returns the hidden-sessions policy of a caller: the
// Hub setting hidden_sessions, resolved on every call (live), and the
// caller's own preference (an API key's owner; a Worker identity has no user,
// so its preference is off). A setting that does not resolve counts as
// disabled (fail closed).
func hiddenSessionsPolicy(hubPolicy func() string, st *store.Store) workers.HiddenSessionsPolicyFunc {
	return func(ctx context.Context, p authz.Principal) (workers.HiddenSessionsPolicy, error) {
		pol := workers.HiddenSessionsPolicy{Hub: hubPolicy()}
		if pol.Hub != config.HiddenSessionsUserControlled || p.UserID == "" || p.Kind == authz.KindWorker {
			return pol, nil
		}
		prefs, err := st.UserPrefs(ctx, p.UserID)
		if err != nil {
			return pol, fmt.Errorf("route: read the preferences of the caller: %w", err)
		}
		pol.UserAllows = prefs.AllowHiddenSessions
		return pol, nil
	}
}

// complianceMonitor is the Hub's compliance monitor; nil without the log
// export module (the Router then records nothing).
func complianceMonitor(env *Env) *compliance.Monitor {
	if o, err := Require[*ObsService](env); err == nil {
		return o.Compliance
	}
	return nil
}

// hubFileRule is the Hub's side of file transfer for one Worker (gate
// finding 24): the Hub-wide file_transfer_policy, read live (a value that
// does not resolve counts as off, as the transfer service reads it), with the
// Hub's per-Worker mode.
func hubFileRule(settings *SettingsService, st *store.Store) func(ctx context.Context, workerID string) (ops.HubFileRule, error) {
	resolver := settings.Resolver()
	return func(ctx context.Context, workerID string) (ops.HubFileRule, error) {
		policy := ops.FileModeOff
		if r, err := resolver.Resolve(config.KeyFileTransferPolicy); err == nil && r.Value != "" {
			policy = r.Value
		}
		mode, err := st.WorkerFileMode(ctx, workerID)
		if err != nil {
			return ops.HubFileRule{}, err
		}
		return ops.HubFileRuleOf(policy, mode), nil
	}
}
