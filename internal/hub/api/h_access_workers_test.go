package api

import (
	"slices"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// The Workers of the Access page: what each shares (0, or unknown while
// offline), the people switch and the grants that touch it, for the Workers
// the viewer may see; the state of the access model travels with them.
func TestAccessMatrixWorkers(t *testing.T) {
	f := ownersCase()
	f.Converted = true
	f.Workers = append(f.Workers, AccessWorker{ID: "other", Name: "other-pc", Owner: "erin", OwnerID: "u-erin", OwnerActive: true, Online: true,
		Sessions: []string{"x"}})
	f.Shares["other"] = ops.ShareDecl{Rule: ops.ShareRule{Mode: ops.ShareModeAll}}
	f.Control["linux"] = store.WorkerControlRow{WorkerID: "linux", UserManaged: false}
	f.Grants = []store.SessionGrantRow{{ID: "g1", SourceScope: store.GrantSourceSession, SourceWorkerID: "work", SourceSession: "wb-3",
		TargetWorkerID: "phone", Level: 1, Authority: store.GrantAuthorityOwner, SourceOwnerID: "u-dana", TargetOwnerID: "u-dana"}}
	res := AccessMatrix(f, "u-dana", false, "")
	if !res.Converted || res.OldRules != "" {
		t.Fatalf("state = %t %q", res.Converted, res.OldRules)
	}
	got := map[string]ops.AccessWorkerFacts{}
	for _, w := range res.Workers {
		got[w.WorkerID] = w
	}
	if _, seen := got["other"]; seen || len(got) != 3 {
		t.Fatalf("workers of dana = %+v", res.Workers)
	}
	if w := got["work"]; w.Shares != 2 || !w.SharesKnown || !w.PeopleAndKeys || w.GrantsOut != 1 || w.GrantsIn != 0 {
		t.Errorf("work = %+v", w)
	}
	if w := got["linux"]; w.Shares != 0 || !w.SharesKnown || w.PeopleAndKeys || w.GrantsIn != 0 {
		t.Errorf("linux = %+v", w)
	}
	if w := got["phone"]; w.SharesKnown || w.Online || w.GrantsIn != 1 {
		t.Errorf("phone = %+v", w)
	}
	if res.Workers[0].WorkerName != "linux-pc" || res.Workers[2].WorkerName != "work" {
		t.Errorf("order = %+v", res.Workers)
	}
	// The shared session names are the choices of the pickers of the page:
	// in natural order, none while a Worker shares nothing or is offline.
	if w := got["work"]; !slices.Equal(w.Sessions, []string{"boss", "wb-3"}) {
		t.Errorf("work shares %q", w.Sessions)
	}
	if got["linux"].Sessions != nil || got["phone"].Sessions != nil {
		t.Errorf("linux shares %q, phone %q", got["linux"].Sessions, got["phone"].Sessions)
	}
	// People and API keys off is about persons only: the Worker and what it
	// shares stay choices of the page, also for an administrator.
	f.Control["other"] = store.WorkerControlRow{WorkerID: "other", UserManaged: false}
	all := AccessMatrix(f, "u-root", true, "")
	if len(all.Workers) != 4 {
		t.Errorf("an administrator sees %d Workers", len(all.Workers))
	}
	for _, w := range all.Workers {
		if w.WorkerID == "other" && (w.PeopleAndKeys || !slices.Equal(w.Sessions, []string{"x"}) || w.Shares != 1) {
			t.Errorf("other = %+v", w)
		}
	}
	if only := AccessMatrix(f, "u-root", true, "linux"); len(only.Workers) != 1 {
		t.Errorf("the Worker filter keeps %d Workers", len(only.Workers))
	}
	f.Converted, f.OldRules = false, "deferred"
	if res := AccessMatrix(f, "u-dana", false, ""); res.Converted || res.OldRules != "deferred" {
		t.Errorf("old rules = %t %q", res.Converted, res.OldRules)
	}
}
