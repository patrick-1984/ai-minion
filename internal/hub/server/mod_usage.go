package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	otelsink "github.com/patrick-1984/ai-minion/internal/obs/otel"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func init() { RegisterModule("usage", 59, initUsage) }

// Private organizational data belongs to the person. Act-as, worker identity,
// and keys limited to a subset of resources cannot browse the person's private
// bucket definitions or use a bucket ID as a membership oracle.
func usageBucketOwner(p authz.Principal) string {
	switch p.Kind {
	case authz.KindBrowserSession:
		return p.UserID
	case authz.KindAPIKey:
		scope, ok := p.Scope.(interface{ AllResources() bool })
		if ok && scope.AllResources() && slices.Contains(p.Scope.Actions(authz.ResolvedResource{Kind: authz.ResourceUser, UserID: p.UserID, OwnerID: p.UserID}), ops.ActionRead) {
			return p.UserID
		}
	}
	return ""
}

func usageForbidden() error {
	return api.NewError(proto.CodeForbidden, "private usage buckets require the owner's own session or full-scope key")
}

// usageDomainAuthority is the authority to change what the whole Hub
// publishes: the principal's own session or full-scope key (never act-as, a
// Worker identity or a restricted key, which usageBucketOwner refuses) whose
// owner holds the manage permission right now. The store checks again inside
// its transaction that the actor is still an active administrator.
func usageDomainAuthority(ctx context.Context, az *authz.Authorizer, p authz.Principal) store.BucketAuthority {
	if usageBucketOwner(p) == "" {
		return store.BucketAuthority{}
	}
	err := az.Decide(ctx, p, ops.MustActionSet(ops.ActionManage), authz.UserResource{ID: p.UserID})
	return store.BucketAuthority{Actor: p.UserID, Domain: err == nil, Credential: p.KeyID}
}

func usageNominationError(err error) error {
	var refusal *store.NominationRefusal
	switch {
	case errors.As(err, &refusal):
		return api.NewError(proto.CodeConflict, fmt.Sprintf("this bucket cannot be published: %d of its members come from other users' sessions or accounts whose owners have not allowed republishing (they can allow it in their own usage settings). Remove those members or ask the owners.", refusal.Members))
	case errors.Is(err, store.ErrNominationForbidden):
		return api.NewError(proto.CodeForbidden, "publishing to or changing a bucket published to every Worker needs the manage permission of an active administrator, with your own session or a full-scope key")
	case errors.Is(err, store.ErrNominationMoved):
		return api.NewError(proto.CodeConflict, "another bucket holds this slot now; reload the page and try again")
	case errors.Is(err, store.ErrNotFound):
		return api.NewError(proto.CodeNotFound, "unknown usage bucket")
	}
	return err
}

func usageUserResource(p authz.Principal, _ any) (authz.Resource, error) {
	if p.UserID == "" {
		return nil, api.NewError(proto.CodeForbidden, "a signed-in usage account is required")
	}
	return authz.UserResource{ID: p.UserID}, nil
}

func usageListResource(p authz.Principal, args any) (authz.Resource, error) {
	if a, ok := args.(*ops.UsageListArgs); ok && a.WorkerID != "" && p.Kind == authz.KindAPIKey {
		return authz.WorkerResource{ID: a.WorkerID}, nil
	}
	return usageUserResource(p, args)
}

func initUsage(ctx context.Context, env *Env) error {
	st, err := Require[*store.Store](env)
	if err != nil {
		return err
	}
	r, err := Require[*api.Registry](env)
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
	telemetry, _ := Require[*ObsService](env)
	metricKey := st.Box().Derive(otelsink.UsageMetricsKeyPurpose)

	if err := registerUsageCollection(ctx, env, st, r, rt); err != nil {
		return err
	}
	if err = api.HandleTyped(r, ops.OpUsageList, func(ctx context.Context, c *api.Call, a ops.UsageListArgs) (ops.UsageListResult, error) {
		owner := usageBucketOwner(c.Principal)
		if a.BucketID != "" && owner == "" {
			return ops.UsageListResult{}, usageForbidden()
		}
		allowed, err := rt.ListWorkers(ctx, c.Principal, true)
		if err != nil {
			return ops.UsageListResult{}, err
		}
		privateBrowser := owner != "" && c.Principal.Kind == authz.KindBrowserSession && c.Principal.ActorID == ""
		metricKeys := a.Section == "accounts" && telemetry != nil && telemetry.Metrics.UsageEnabled() &&
			c.Principal.ActorID == "" && c.Principal.WorkerID == "" && usageDomainAuthority(ctx, az, c.Principal).Domain
		now := time.Now()
		var out ops.UsageListResult
		switch {
		case privateBrowser && a.Section == "workers":
			out, err = st.ReadUsageWorkerProfiles(ctx, allowed, owner, a, now)
		case metricKeys:
			out, err = st.ReadUsageWithMetricKeys(ctx, allowed, owner, a, now, func(row *ops.UsageAccountRow) {
				row.MetricAccount = otelsink.UsageMetricAccountKey(metricKey, row.ID)
				for i := range row.WindowInsights {
					row.WindowInsights[i].MetricWindow = otelsink.UsageMetricWindowKey(metricKey, row.ID, row.Windows[i])
				}
			})
		default:
			out, err = st.ReadUsage(ctx, allowed, owner, a, now)
		}
		if err != nil {
			return ops.UsageListResult{}, err
		}
		if metricKeys && !telemetry.Metrics.UsageEnabled() {
			for i := range out.Accounts {
				row := &out.Accounts[i]
				row.MetricAccount = ""
				for j := range row.WindowInsights {
					row.WindowInsights[j].MetricWindow = ""
				}
			}
		}
		own := make(map[string]bool)
		if privateBrowser {
			for _, w := range allowed {
				if w.OwnerID == owner && !w.Pending {
					own[w.ID] = true
				}
			}
			out.Monitors, err = st.UsageMonitors(ctx, owner, a.WorkerID, allowed...)
		}
		for i := range out.Sessions {
			if !own[out.Sessions[i].WorkerID] {
				out.Sessions[i].DropMonitor()
			}
		}
		return out, err
	}, api.WithResource(usageListResource)); err != nil {
		return err
	}

	if err = api.HandleTyped(r, ops.OpUsageBucketList, func(ctx context.Context, c *api.Call, _ ops.UsageBucketListArgs) (ops.UsageBucketListResult, error) {
		owner := usageBucketOwner(c.Principal)
		if owner == "" {
			return ops.UsageBucketListResult{}, usageForbidden()
		}
		buckets, err := st.UsageBuckets(ctx, owner)
		if err != nil {
			return ops.UsageBucketListResult{}, err
		}
		allow, err := st.UsageAllowRepublish(ctx, owner)
		return ops.UsageBucketListResult{Buckets: buckets, AllowRepublish: allow}, err
	}); err != nil {
		return err
	}

	readback := newUsageReadback(st)
	// What a publisher may include is bounded by what they may view now: the
	// same Worker visibility as the ordinary Usage views.
	readback.access = func(ctx context.Context, publisher string) ([]string, error) {
		ws, err := rt.ListWorkers(ctx, authz.NewSessionPrincipal(publisher), true)
		if err != nil {
			return nil, err
		}
		ids := make([]string, 0, len(ws))
		for _, w := range ws {
			if !w.Pending {
				ids = append(ids, w.ID)
			}
		}
		return ids, nil
	}
	// Whatever changes what a Worker publishes wakes the delivery: it is
	// coalesced there, and the periodic reconciliation covers every change that
	// does not pass through these operations.
	invalidate, err := registerReadbackDelivery(ctx, env, st, readback)
	if err != nil {
		return err
	}
	// The preview is derived from the authenticated caller alone, before any
	// cache lookup: the caller's own session or full-scope key, never act-as, a
	// Worker identity or a restricted key. It returns the Hub-wide pair and the
	// caller's own pair, nobody else's.
	if err = api.HandleTyped(r, ops.OpUsageReadback, func(ctx context.Context, c *api.Call, _ ops.UsageReadbackArgs) (ops.UsageMeters, error) {
		owner := usageBucketOwner(c.Principal)
		if owner == "" {
			return ops.UsageMeters{}, usageForbidden()
		}
		doc, _, err := readback.Document(ctx, owner)
		return doc, err
	}, api.WithResource(usageUserResource)); err != nil {
		return err
	}

	// Buckets shared with everyone on the Hub: any signed-in user with their
	// own session or full-scope key reads the aggregate slots; the store
	// returns nothing unless the viewer is an active account with a grant.
	if err = api.HandleTyped(r, ops.OpUsageSharedList, func(ctx context.Context, c *api.Call, _ ops.UsageSharedListArgs) (ops.UsageSharedListResult, error) {
		viewer := usageBucketOwner(c.Principal)
		if viewer == "" {
			return ops.UsageSharedListResult{}, usageForbidden()
		}
		return readback.sharedBuckets(ctx, viewer)
	}, api.WithResource(usageUserResource)); err != nil {
		return err
	}

	if err = api.HandleTyped(r, ops.OpUsageNominationSet, func(ctx context.Context, c *api.Call, a ops.UsageNominationSetArgs) (ops.UsageNominationSetResult, error) {
		owner := usageBucketOwner(c.Principal)
		if owner == "" {
			return ops.UsageNominationSetResult{}, usageForbidden()
		}
		auth := store.BucketAuthority{Credential: c.Principal.KeyID}
		if a.Scope == ops.UsageScopeDomain {
			auth = usageDomainAuthority(ctx, az, c.Principal)
		}
		// Whatever is published must be viewable by the publisher now.
		visible, err := readback.access(ctx, owner)
		if err != nil {
			return ops.UsageNominationSetResult{}, err
		}
		auth.Restrict, auth.Visible = true, visible
		readback.bump()
		res, err := st.SetUsageNomination(ctx, owner, auth, a)
		invalidate()
		return res, usageNominationError(err)
	}, api.WithResource(usageUserResource)); err != nil {
		return err
	}

	if err = api.HandleTyped(r, ops.OpUsageNominationList, func(ctx context.Context, c *api.Call, _ ops.UsageNominationListArgs) (ops.UsageNominationListResult, error) {
		if !usageDomainAuthority(ctx, az, c.Principal).Domain {
			return ops.UsageNominationListResult{}, usageNominationError(store.ErrNominationForbidden)
		}
		slots, err := st.UsageDomainSlots(ctx)
		return ops.UsageNominationListResult{Domain: slots}, err
	}, api.WithResource(usageUserResource)); err != nil {
		return err
	}

	if err = api.HandleTyped(r, ops.OpUsagePublicationSet, func(ctx context.Context, c *api.Call, a ops.UsagePublicationSetArgs) (ops.UsagePublicationSetArgs, error) {
		owner := usageBucketOwner(c.Principal)
		if owner == "" {
			return ops.UsagePublicationSetArgs{}, usageForbidden()
		}
		readback.bump()
		err := st.SetUsagePublicationAs(ctx, owner, c.Principal.KeyID, a.AllowRepublish)
		invalidate()
		return a, err
	}, api.WithResource(usageUserResource)); err != nil {
		return err
	}

	if err := api.HandleTyped(r, ops.OpUsageCollectorSet, func(ctx context.Context, c *api.Call, a ops.UsageCollectorSetArgs) (ops.UsageCollector, error) {
		if usageBucketOwner(c.Principal) == "" {
			return ops.UsageCollector{}, usageForbidden()
		}
		allowed, err := rt.ListWorkers(ctx, c.Principal, true)
		if err != nil {
			return ops.UsageCollector{}, err
		}
		res, err := st.SetUsageCollector(ctx, allowed, a)
		if errors.Is(err, store.ErrNotFound) {
			err = api.NewError(proto.CodeNotFound, "account or collector source is unavailable")
		} else if errors.Is(err, store.ErrUsageNoNativeReader) {
			err = api.NewError(proto.CodeConflict, err.Error())
		}
		return res, err
	}, api.WithResource(usageUserResource)); err != nil {
		return err
	}

	if err := api.HandleTyped(r, ops.OpUsageAccountSet, func(ctx context.Context, c *api.Call, a ops.UsageAccountSetArgs) (ops.UsageAccountSetArgs, error) {
		owner := usageBucketOwner(c.Principal)
		if owner == "" {
			return ops.UsageAccountSetArgs{}, usageForbidden()
		}
		allowed, err := rt.ListWorkers(ctx, c.Principal, true)
		if err != nil {
			return ops.UsageAccountSetArgs{}, err
		}
		readback.bump()
		err = st.SetUsageAccount(ctx, owner, allowed, a)
		invalidate()
		if errors.Is(err, store.ErrNotFound) {
			err = api.NewError(proto.CodeNotFound, "account not available")
		} else if errors.Is(err, store.ErrUsageAccountNotOwner) {
			err = api.NewError(proto.CodeForbidden, err.Error())
		}
		return a, err
	}, api.WithResource(usageUserResource)); err != nil {
		return err
	}

	return api.HandleTyped(r, ops.OpUsageBucketSet, func(ctx context.Context, c *api.Call, a ops.UsageBucketSetArgs) (ops.UsageBucketSetResult, error) {
		owner := usageBucketOwner(c.Principal)
		if owner == "" {
			return ops.UsageBucketSetResult{}, usageForbidden()
		}
		allowed, err := rt.ListWorkers(ctx, c.Principal, true)
		if err != nil {
			return ops.UsageBucketSetResult{}, err
		}
		auth := usageDomainAuthority(ctx, az, c.Principal)
		auth.Credential, auth.Restrict = c.Principal.KeyID, true
		for _, w := range allowed {
			if !w.Pending {
				auth.Visible = append(auth.Visible, w.ID)
			}
		}
		readback.bump()
		res, err := st.SetUsageBucketAs(ctx, owner, allowed, a, auth)
		invalidate()
		return res, usageNominationError(err)
	})
}
