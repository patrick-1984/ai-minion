package store

import (
	"errors"
	"testing"
)

// The apps_install flag (migrations 0044, 0045): saved at create on a
// Control grant (no bound source needed), refused below Control, cleared by
// the deprecated unbind; on an acceptance kept by a put without it, cleared by a revoke, and
// it alone makes the row a flag row of FileAcceptances.
func TestAppsInstallFlag(t *testing.T) {
	f := newGrantFixture(t)
	ctx := t.Context()
	named := f.ownerGrant("boss")
	named.TargetSession, named.Level, named.AppsInstall = "other", 3, true
	if g, err := f.s.PutSessionGrant(ctx, named, 0, GrantWrite{ActorID: "alice"}); err != nil || !g.AppsInstall {
		t.Fatalf("apps_install at create = %+v, %v", g, err)
	}
	view := f.ownerGrant("boss")
	view.TargetSession, view.Level, view.AppsInstall = "third", 1, true
	if _, err := f.s.PutSessionGrant(ctx, view, 0, GrantWrite{ActorID: "alice"}); !errors.Is(err, ErrGrantInvalid) {
		t.Fatalf("apps_install at View: %v", err)
	}
	row := f.ownerGrant("boss")
	row.Level = 3
	g := f.put(t, row)
	if g.AppsInstall {
		t.Fatalf("a new grant has apps_install: %+v", g)
	}
	g, err := f.s.BindSessionGrant(ctx, g.ID, "inc-1", g.Revision, GrantWrite{ActorID: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	if g.AppsInstall {
		t.Fatal("binding set apps_install")
	}
	g.AppsInstall, g.UpdatedAt = true, 0
	if g, err = f.s.PutSessionGrant(ctx, g, g.Revision, GrantWrite{ActorID: "alice"}); err != nil || !g.AppsInstall || g.FilesPush {
		t.Fatalf("apps_install on a verified Control grant = %+v, %v", g, err)
	}
	low := g
	low.Level, low.UpdatedAt = 2, 0
	if _, err := f.s.PutSessionGrant(ctx, low, g.Revision, GrantWrite{ActorID: "alice"}); !errors.Is(err, ErrGrantInvalid) {
		t.Fatalf("apps_install at level 2: %v", err)
	}
	if g, err = f.s.BindSessionGrant(ctx, g.ID, "", g.Revision, GrantWrite{ActorID: "alice"}); err != nil || g.AppsInstall {
		t.Fatalf("unbound = %+v, %v", g, err)
	}
}
