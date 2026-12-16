package server

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/apikey"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/hubid"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/updates"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// appJobsModuleOrder places the app install jobs after the routing module.
const appJobsModuleOrder = routeModuleOrder + 3

func init() { registerAppJobsModule(DefaultRegistry) }

// registerAppJobsModule registers the app install jobs of the Android Workers
// (AND-06, Codex verdict 2 on D3 and D4): the Router records the authority of
// every job it routes, and the Workers' private call op app_job_v1 re-decides
// it before a dispatch or a recreation and delivers the final outcomes, which
// the Hub audits once per revision.
func registerAppJobsModule(r *Registry) {
	if err := r.Register("app_jobs", appJobsModuleOrder, initAppJobs, DeclaresService[*workers.AppJobs]()); err != nil {
		panic(err)
	}
}

func initAppJobs(_ context.Context, env *Env) error {
	st, err := Require[*store.Store](env)
	if err != nil {
		return err
	}
	svc, err := Require[*workers.Service](env)
	if err != nil {
		return err
	}
	rt, err := Require[*workers.Router](env)
	if err != nil {
		return err
	}
	az, err := Require[*authz.Authorizer](env)
	if err != nil {
		return err
	}
	alog, err := Require[*audit.Log](env)
	if err != nil {
		return err
	}
	var keys *apikey.Service
	if k, err := Require[*apikey.Service](env); err == nil {
		keys = k
	}
	var log *slog.Logger
	if cfg, err := Require[*Config](env); err == nil {
		log = cfg.logger()
	}
	aj := workers.NewAppJobs(st, alog, appAuthority(az, st, keys, time.Now), log)
	if cat, err := Require[*updates.AndroidCatalog](env); err == nil {
		aj.SetWorkerUpdateRecovery(androidRecoveryAuthority(st, az, rt.Call, svc.Registry().Get, cat.TargetFor))
	}
	// The Android controller (enrollment, managed installs): signed with the
	// Hub's operational key, verified against its root.
	if id, err := Require[*hubid.Service](env); err == nil {
		aj.SetController(st, hubSigner(id), time.Now)
		svc.SetControllerV1(true)
		if pd, err := Require[*workers.PresetDelivery](env); err == nil {
			aj.SetPresetDelivery(pd)
		}
		// The Worker page's install rows: effectively ready through an
		// enrolled controller (gate B finding 17).
		if diag, err := Require[*workers.Diag](env); err == nil {
			diag.SetControllerEnrolled(func(ctx context.Context, workerID string) bool {
				_, ok, err := st.AndroidController(ctx, workerID)
				return err == nil && ok
			})
		}
	}
	if err := aj.Bind(svc); err != nil {
		return fmt.Errorf("bind the app install jobs: %w", err)
	}
	rt.SetAppJobs(aj)
	return Provide(env, aj)
}

// hubSigner reads the Hub's current operational key, certificate and root.
func hubSigner(id *hubid.Service) workers.HubSigner {
	return func() (*identity.Key, *identity.HubCert, ed25519.PublicKey, error) {
		snap, err := id.Current()
		if err != nil {
			return nil, nil, nil, err
		}
		if snap.OpKey == nil || snap.Cert == nil {
			return nil, nil, nil, errors.New("the Hub has no operational key")
		}
		return snap.OpKey, snap.Cert, snap.RootPub, nil
	}
}

// appKeys is the part of the API key service the re-decision uses.
type appKeys interface {
	KeyPrincipal(ctx context.Context, id string) (authz.Principal, error)
}

// appGrants is the part of the store the re-decision uses.
type appGrants interface {
	SessionGrant(ctx context.Context, id string) (store.SessionGrantRow, error)
}

// appDecider decides an action on a resource.
type appDecider interface {
	Decide(ctx context.Context, p authz.Principal, accepted ops.ActionSet, res authz.Resource) error
}

// appAuthority re-decides the original actor of an app install job now:
// a user (or the user an administrator acted as) and an API key through the
// Authorizer, as a new request would be decided; a calling session through
// the session grants that carried apps_install, which must still exist,
// carry the flag at Control for this Worker and be neither suspended nor
// expired.
func appAuthority(az appDecider, grants appGrants, keys appKeys, now func() time.Time) workers.AppAuthority {
	install := ops.MustActionSet(ops.ActionAppInstall)
	return func(ctx context.Context, r store.AppInstallJobRow) string {
		res := authz.WorkerResource{ID: r.WorkerID}
		decide := func(p authz.Principal) string {
			if err := az.Decide(ctx, p, install, res); err != nil {
				return "the person who asked may no longer install apps on this Worker"
			}
			return ""
		}
		switch authz.Kind(r.PrincipalKind) {
		case authz.KindBrowserSession, authz.KindActAs:
			if r.UserID == "" {
				return "the install names no user"
			}
			return decide(authz.NewSessionPrincipal(r.UserID))
		case authz.KindAPIKey:
			if keys == nil || r.KeyID == "" {
				return "the API key of the install cannot be checked"
			}
			p, err := keys.KeyPrincipal(ctx, r.KeyID)
			if errors.Is(err, apikey.ErrInvalidKey) {
				return "the API key of the install was revoked or expired"
			}
			if err != nil {
				return "the API key of the install cannot be checked now"
			}
			return decide(p)
		case authz.KindWorker:
			for _, id := range r.GrantIDs {
				g, err := grants.SessionGrant(ctx, id)
				if err != nil || !g.AppsInstall || g.Level != 3 || g.TargetWorkerID != r.WorkerID || g.SuspendedAt != nil {
					continue
				}
				if g.ExpiresAt != nil && !now().Before(time.UnixMilli(*g.ExpiresAt)) {
					continue
				}
				return ""
			}
			return "the grant that allowed the install was revoked or changed"
		}
		return "the authority of the install cannot be re-decided"
	}
}
