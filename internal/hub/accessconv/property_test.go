package accessconv_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/accessconv"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/apikey"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// The property test of the conversion (DESIGN 3.2): on generated fleets the
// reach of every master under the old rules, read through the store's own
// readers (SessionControl and BoundMasterTargets, the file acceptances), is
// the reach of its converted grants, read back from the store, for every
// Worker and every session, on both lanes, decided by the real authz
// evaluator, with E4 (discovery of a Worker) and E6 (the own Worker) as the
// only differences. The check of the conversion must pass on every fleet,
// and the terminal fences of the converted grants are never wider than the
// old ones (E5 is the only narrowing).

var propSessions = []string{"s0", "s1", "s2"}

type propNom struct {
	worker, session, inc string
	bound                bool
	nominated            int64
}

func genFleet(t *testing.T, r *rand.Rand) (*fleet, []propNom, []string) {
	f := newFleet(t)
	users := []struct {
		id, role string
		active   bool
	}{{"root", "admin", true}, {"adm2", "admin", true}, {"u1", "user", true}, {"u2", "user", true}, {"u3", "", true}, {"u4", "user", false}}
	for _, u := range users {
		f.user(u.id, u.role, u.active)
	}
	owners := []string{"root", "adm2", "u1", "u1", "u2", "u3", "u4"}
	var ids []string
	for i := range 6 {
		id := fmt.Sprintf("w%d", i)
		f.worker(id, owners[r.IntN(len(owners))], r.IntN(100) < 85)
		ids = append(ids, id)
		// Every session is shared: the bound path's share fence holds.
		f.exec(`INSERT INTO worker_share(worker_id, mode, names, revision, updated_at) VALUES(?, 'all', '[]', 1, 1)`, id)
	}
	owner := func(id string) string {
		var o string
		if err := f.st.DB().QueryRow(`SELECT owner_id FROM workers WHERE id = ?`, id).Scan(&o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	limit := func() any {
		switch r.IntN(8) {
		case 0:
			return `[]`
		case 1:
			return `[{"kind":"everything"}]`
		case 2:
			return `{"not":"a list"`
		}
		var items []map[string]string
		for range 1 + r.IntN(3) {
			w := ids[r.IntN(len(ids))]
			if r.IntN(2) == 0 {
				items = append(items, map[string]string{"kind": "worker", "worker_id": w})
			} else {
				items = append(items, map[string]string{"kind": "session", "worker_id": w, "session_name": propSessions[r.IntN(3)]})
			}
		}
		b, _ := json.Marshal(items)
		return string(b)
	}
	var noms []propNom
	for _, w := range ids {
		for _, s := range propSessions {
			switch x := r.IntN(100); {
			case x < 30:
				var legacy any
				if r.IntN(100) < 25 {
					legacy = limit()
				}
				at := int64(1 + r.IntN(100))
				f.master(w, s, legacy, at)
				noms = append(noms, propNom{worker: w, session: s, nominated: at})
			case x < 45:
				o := owner(w)
				if r.IntN(100) < 10 {
					o = "u2" // made for another owner: stale
				}
				legacy := ""
				if r.IntN(100) < 15 {
					if l, ok := limit().(string); ok {
						legacy = l
					}
				}
				inc := f.bound(w, o, s, r.IntN(100) < 80, legacy)
				noms = append(noms, propNom{worker: w, session: s, inc: inc, bound: true})
			}
		}
	}
	for _, target := range ids {
		if r.IntN(100) < 20 {
			f.acceptAll(target)
		}
		for _, source := range ids {
			if source == target || r.IntN(100) >= 40 {
				continue
			}
			var sessions []string
			if r.IntN(2) == 0 {
				sessions = []string{}
				for _, s := range propSessions {
					if r.IntN(2) == 0 {
						sessions = append(sessions, s)
					}
				}
			}
			f.accept(target, source, sessions, int64(1+r.IntN(100)), r.IntN(2) == 0, r.IntN(2) == 0, r.IntN(2) == 0)
			f.exec(`UPDATE control_accept SET files_pull_bound = files_pull AND ?, files_push_bound = files_push AND ?,
				apps_install_bound = apps_install AND ? WHERE target_worker_id = ? AND source_worker_id = ?`,
				r.IntN(100) < 30, r.IntN(100) < 30, r.IntN(100) < 30, target, source)
		}
	}
	return f, noms, ids
}

// propAuthz is an authorizer over the users and Workers of the store.
func propAuthz(t *testing.T, st *store.Store) (*authz.Authorizer, map[string]bool) {
	users := map[string]authz.UserState{}
	rows, err := st.DB().Query(`SELECT u.id, u.active,
		EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = u.id AND r.role = 'admin'),
		EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = u.id) FROM users u`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		var active, admin, any bool
		if err := rows.Scan(&id, &active, &admin, &any); err != nil {
			t.Fatal(err)
		}
		s := authz.UserState{Active: active}
		if admin {
			s.Role = authz.RoleAdmin
		} else if any {
			s.Role = authz.RoleUser
		}
		users[id] = s
	}
	_ = rows.Close()
	ws := map[string]string{}
	approved := map[string]bool{}
	rows, err = st.DB().Query(`SELECT id, owner_id, approval = 'approved' FROM workers`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, o string
		var ok bool
		if err := rows.Scan(&id, &o, &ok); err != nil {
			t.Fatal(err)
		}
		ws[id], approved[id] = o, ok
	}
	_ = rows.Close()
	l := propLookups{users: users, workers: ws}
	now := time.UnixMilli(1000)
	return authz.New(l, l, authz.WithClock(func() time.Time { return now })), approved
}

type propLookups struct {
	users   map[string]authz.UserState
	workers map[string]string
}

func (l propLookups) User(_ context.Context, id string) (authz.UserState, error) {
	u, ok := l.users[id]
	if !ok {
		return authz.UserState{}, authz.ErrNotFound
	}
	return u, nil
}

func (l propLookups) WorkerOwner(_ context.Context, id string) (string, error) {
	o, ok := l.workers[id]
	if !ok {
		return "", authz.ErrNotFound
	}
	return o, nil
}

type propScope map[string]map[string]bool

func (s propScope) Actions(r authz.ResolvedResource) []ops.Action {
	names := s[r.WorkerID]
	if len(names) != 0 && (r.Kind == authz.ResourceWorker || r.Kind == authz.ResourceSession && names[r.SessionName]) {
		return authz.GrantActions()
	}
	return nil
}

// oldPrincipal is what the old readers give the nomination.
func oldPrincipal(t *testing.T, st *store.Store, n propNom) (authz.Principal, bool) {
	ctx := context.Background()
	accRows, err := st.FileAcceptances(ctx, n.worker)
	if err != nil {
		t.Fatal(err)
	}
	var accepts []authz.FileAcceptance
	for _, a := range accRows {
		accepts = append(accepts, authz.FileAcceptance{ID: store.AcceptanceID(a.TargetWorkerID, a.SourceWorkerID),
			TargetWorkerID: a.TargetWorkerID, Sessions: a.Sessions, FilesPull: *a.FilesPull, FilesPush: *a.FilesPush,
			AppsInstall: *a.AppsInstall, FilesPullBound: a.FilesPullBound, FilesPushBound: a.FilesPushBound, AppsInstallBound: a.AppsInstallBound})
	}
	if !n.bound {
		row, err := st.SessionControl(ctx, n.worker, n.session)
		if errors.Is(err, store.ErrNotFound) {
			return authz.Principal{}, false
		}
		if err != nil {
			t.Fatal(err)
		}
		var targets []ops.KeyResource
		if err := json.Unmarshal([]byte(row.TargetsJSON), &targets); err != nil {
			t.Fatal(err)
		}
		return authz.NewWorkerGrantPrincipal(n.worker, apikey.NewScope(targets, authz.GrantActions())).WithFileAcceptances(n.session, false, accepts), true
	}
	rows, err := st.ListBoundMasters(ctx, n.worker)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range rows {
		if b.SessionName != n.session {
			continue
		}
		targets, err := st.BoundMasterTargets(ctx, b, nil)
		if err != nil {
			return authz.Principal{}, false
		}
		scope := propScope{}
		for _, tg := range targets {
			if scope[tg.WorkerID] == nil {
				scope[tg.WorkerID] = map[string]bool{}
			}
			if tg.Kind == ops.KeyResourceWorker {
				for _, s := range append(slices.Clone(propSessions), accessconv.UnnamedSession) {
					scope[tg.WorkerID][s] = true
				}
			} else {
				scope[tg.WorkerID][tg.SessionName] = true
			}
		}
		return authz.NewBoundMasterPrincipal(n.worker, scope).WithFileAcceptances(n.session, true, accepts), true
	}
	return authz.Principal{}, false
}

// newPrincipal is what the converted grants of the nomination give.
func newPrincipal(t *testing.T, st *store.Store, n propNom) authz.Principal {
	rows, err := st.ListSessionGrants(context.Background(), store.SessionGrantFilter{WorkerID: n.worker})
	if err != nil {
		t.Fatal(err)
	}
	var mine []store.SessionGrantRow
	for _, g := range rows {
		if g.ConvertedFrom == store.GrantConvertedFromMaster && g.SourceWorkerID == n.worker && g.SourceSession == n.session &&
			g.SourceIncarnation == n.inc {
			mine = append(mine, g)
		}
	}
	return authz.NewWorkerSessionPrincipal(n.worker, n.session, nil, workers.DirectGrantsOf(mine))
}

func TestConversionPropertyBothLanes(t *testing.T) {
	ctx := context.Background()
	seen := map[string]int{}
	for seed := range 60 {
		r := rand.New(rand.NewPCG(uint64(seed), 34))
		f, noms, ids := genFleet(t, r)
		az, approved := propAuthz(t, f.st)
		type key struct {
			n   int
			res string
		}
		old := map[key][]ops.Action{}
		resources := func(tw string) []authz.Resource {
			out := []authz.Resource{authz.WorkerResource{ID: tw}}
			for _, s := range append(slices.Clone(propSessions), accessconv.UnnamedSession) {
				out = append(out, authz.SessionResource{WorkerID: tw, Name: s})
			}
			return out
		}
		resName := func(res authz.Resource) string {
			if s, ok := res.(authz.SessionResource); ok {
				return s.WorkerID + ":" + s.Name
			}
			return res.(authz.WorkerResource).ID
		}
		for i, n := range noms {
			p, ok := oldPrincipal(t, f.st, n)
			if !ok {
				continue
			}
			for _, tw := range ids {
				if tw == n.worker {
					continue
				}
				for _, res := range resources(tw) {
					acts, err := az.EffectiveActions(ctx, p, res)
					if err != nil {
						t.Fatal(err)
					}
					old[key{i, resName(res)}] = acts
				}
			}
		}
		if _, err := f.st.ConvertAccess(ctx, store.ConvertOptions{Now: 1000, Check: accessconv.Check}); err != nil {
			t.Fatalf("seed %d: the check refused a fleet: %v", seed, err)
		}
		for i, n := range noms {
			p := newPrincipal(t, f.st, n)
			for _, tw := range ids {
				if tw == n.worker {
					seen["own worker (E6)"]++
					continue
				}
				// Nothing is routed to or from a Worker that waits for
				// approval, on either side; the bound path also refuses it
				// in its own transaction.
				if !approved[tw] || !approved[n.worker] {
					continue
				}
				for _, res := range resources(tw) {
					nw, err := az.EffectiveActions(ctx, p, res)
					if err != nil {
						t.Fatal(err)
					}
					o := old[key{i, resName(res)}]
					where := fmt.Sprintf("seed %d, %s:%s[%s] -> %s", seed, n.worker, n.session, n.inc, resName(res))
					if _, isWorker := res.(authz.WorkerResource); isWorker {
						oldRead, newRead := slices.Contains(o, ops.ActionRead), slices.Contains(nw, ops.ActionRead)
						if slices.Contains(o, ops.ActionAppInstall) != slices.Contains(nw, ops.ActionAppInstall) || oldRead && !newRead {
							t.Errorf("%s: old %v, new %v", where, o, nw)
						}
						if newRead && !oldRead {
							seen["worker listed (E4)"]++
						}
						continue
					}
					if !slices.Equal(o, nw) {
						t.Errorf("%s: old %v, new %v", where, o, nw)
					}
					if len(nw) > 0 {
						seen["allowed"]++
					} else {
						seen["refused"]++
					}
					if slices.Contains(nw, ops.ActionFileWrite) || slices.Contains(nw, ops.ActionFileRead) {
						seen["file box"]++
					}
				}
			}
		}
		// The fences: a converted grant by name is never wider than the two
		// fences of its master (rule 8).
		rows, err := f.st.ListSessionGrants(ctx, store.SessionGrantFilter{})
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range rows {
			if g.Tied() {
				seen["tied"]++
				if g.CreatedAt != 1000 {
					t.Errorf("tied grant %s created at %d", g.ID, g.CreatedAt)
				}
				continue
			}
			for _, n := range noms {
				if n.bound || n.worker != g.SourceWorkerID || n.session != g.SourceSession {
					continue
				}
				if g.CreatedAt > n.nominated {
					t.Errorf("grant %s fences later (%d) than its nomination (%d)", g.ID, g.CreatedAt, n.nominated)
				}
				if g.TargetSession == "" && g.CreatedAt != n.nominated {
					t.Errorf("whole-Worker grant %s fences at %d, not at the nomination %d", g.ID, g.CreatedAt, n.nominated)
				}
				if g.CreatedAt < n.nominated {
					seen["earlier fence (E5)"]++
				}
			}
		}
	}
	for _, k := range []string{"allowed", "refused", "file box", "worker listed (E4)", "own worker (E6)", "tied", "earlier fence (E5)"} {
		if seen[k] == 0 {
			t.Errorf("the generated fleets never reach %q: %v", k, seen)
		}
	}
}
