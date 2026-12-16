package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/apikey"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

type fakeAppDecider struct{ allow map[string]bool }

func (d fakeAppDecider) Decide(_ context.Context, p authz.Principal, _ ops.ActionSet, _ authz.Resource) error {
	if d.allow[string(p.Kind)+":"+p.UserID] {
		return nil
	}
	return errors.New("denied")
}

type fakeAppGrants map[string]store.SessionGrantRow

func (g fakeAppGrants) SessionGrant(_ context.Context, id string) (store.SessionGrantRow, error) {
	if r, ok := g[id]; ok {
		return r, nil
	}
	return store.SessionGrantRow{}, errors.New("not found")
}

type fakeAppKeys map[string]authz.Principal

func (k fakeAppKeys) KeyPrincipal(_ context.Context, id string) (authz.Principal, error) {
	if p, ok := k[id]; ok {
		return p, nil
	}
	return authz.Principal{}, apikey.ErrInvalidKey
}

// D3 (Codex verdict 2): the Hub re-decides the original actor of a job now:
// a user and an API key as a new request; a calling session only through a
// grant that still carries apps_install at Control for the Worker and is
// neither suspended nor expired.
func TestAppAuthorityRedecidesTheActor(t *testing.T) {
	now := time.Now()
	past := now.Add(-time.Minute).UnixMilli()
	susp := now.UnixMilli()
	w := "w1"
	grants := fakeAppGrants{
		"ok":        {ID: "ok", AppsInstall: true, Level: 3, TargetWorkerID: w},
		"noflag":    {ID: "noflag", Level: 3, TargetWorkerID: w},
		"view":      {ID: "view", AppsInstall: true, Level: 1, TargetWorkerID: w},
		"other":     {ID: "other", AppsInstall: true, Level: 3, TargetWorkerID: "w2"},
		"expired":   {ID: "expired", AppsInstall: true, Level: 3, TargetWorkerID: w, ExpiresAt: &past},
		"suspended": {ID: "suspended", AppsInstall: true, Level: 3, TargetWorkerID: w, SuspendedAt: &susp},
	}
	keys := fakeAppKeys{"k1": authz.NewAPIKeyPrincipal("u-key", nil, "")}
	dec := fakeAppDecider{allow: map[string]bool{"browser_session:u-alice": true, "api_key:u-key": true}}
	check := appAuthority(dec, grants, keys, func() time.Time { return now })
	ctx := context.Background()
	for name, tc := range map[string]struct {
		row   store.AppInstallJobRow
		allow bool
	}{
		"user allowed":    {store.AppInstallJobRow{WorkerID: w, PrincipalKind: string(authz.KindBrowserSession), UserID: "u-alice"}, true},
		"user demoted":    {store.AppInstallJobRow{WorkerID: w, PrincipalKind: string(authz.KindBrowserSession), UserID: "u-bob"}, false},
		"act-as":          {store.AppInstallJobRow{WorkerID: w, PrincipalKind: string(authz.KindActAs), UserID: "u-alice", ActorID: "admin"}, true},
		"key valid":       {store.AppInstallJobRow{WorkerID: w, PrincipalKind: string(authz.KindAPIKey), KeyID: "k1"}, true},
		"key revoked":     {store.AppInstallJobRow{WorkerID: w, PrincipalKind: string(authz.KindAPIKey), KeyID: "k2"}, false},
		"grant valid":     {store.AppInstallJobRow{WorkerID: w, PrincipalKind: string(authz.KindWorker), GrantIDs: []string{"gone", "ok"}}, true},
		"grant revoked":   {store.AppInstallJobRow{WorkerID: w, PrincipalKind: string(authz.KindWorker), GrantIDs: []string{"gone"}}, false},
		"flag removed":    {store.AppInstallJobRow{WorkerID: w, PrincipalKind: string(authz.KindWorker), GrantIDs: []string{"noflag", "view"}}, false},
		"other target":    {store.AppInstallJobRow{WorkerID: w, PrincipalKind: string(authz.KindWorker), GrantIDs: []string{"other"}}, false},
		"grant expired":   {store.AppInstallJobRow{WorkerID: w, PrincipalKind: string(authz.KindWorker), GrantIDs: []string{"expired"}}, false},
		"grant suspended": {store.AppInstallJobRow{WorkerID: w, PrincipalKind: string(authz.KindWorker), GrantIDs: []string{"suspended"}}, false},
		"no grant":        {store.AppInstallJobRow{WorkerID: w, PrincipalKind: string(authz.KindWorker)}, false},
		"unknown kind":    {store.AppInstallJobRow{WorkerID: w, PrincipalKind: "other"}, false},
	} {
		if got := check(ctx, tc.row) == ""; got != tc.allow {
			t.Errorf("%s: allowed %v, want %v (%q)", name, got, tc.allow, check(ctx, tc.row))
		}
	}
}
