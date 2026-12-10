package accessconv

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/apikey"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// UnnamedSession is the session name the check adds to every Worker: a
// session that no stored row names, which a whole-Worker target reaches.
const UnnamedSession = "minion-conversion-check"

// Difference is one decision in which the converted grants differ from the
// old rules.
type Difference struct {
	// Source is "<worker>:<session>" (with "#<incarnation>" for a bound
	// nomination), Target "<worker>:<session>" ("<worker>" for the Worker).
	Source, Target string
	// Old and New are the actions held under the old rules and under the
	// converted grants; Reason names a difference of shape.
	Old, New []ops.Action
	Reason   string
}

func (d Difference) String() string {
	if d.Reason != "" {
		return fmt.Sprintf("%s -> %s: %s", d.Source, d.Target, d.Reason)
	}
	return fmt.Sprintf("%s -> %s: old %v, new %v", d.Source, d.Target, d.Old, d.New)
}

// CheckError is the refusal of a conversion: the differences outside the
// listed ones, and the Workers whose access map would not fit.
type CheckError struct {
	Differences []Difference
	Oversized   []string
}

func (e *CheckError) Error() string {
	var b strings.Builder
	b.WriteString("the conversion of the master sessions does not keep today's access")
	if n := len(e.Differences); n > 0 {
		fmt.Fprintf(&b, "; %d difference(s)", n)
		for i, d := range e.Differences {
			if i == 5 {
				b.WriteString(", ...")
				break
			}
			b.WriteString(", " + d.String())
		}
	}
	if len(e.Oversized) > 0 {
		fmt.Fprintf(&b, "; the access map of %d Worker(s) would be larger than its limit: %s", len(e.Oversized), strings.Join(e.Oversized, ", "))
	}
	return b.String()
}

// Check is the check of store.ConvertOptions: the equivalence of the old and
// the new decision ([Compare]) and the size of every access map
// ([CheckMaps]). It returns a *CheckError when the conversion must not
// commit.
func Check(c store.AccessConversion) error {
	diffs, err := Compare(c)
	if err != nil {
		return err
	}
	over, err := CheckMaps(c)
	if err != nil {
		return err
	}
	if len(diffs) > 0 || len(over) > 0 {
		return &CheckError{Differences: diffs, Oversized: over}
	}
	return nil
}

// lookups are the users and Workers of the conversion, as the authz ports.
type lookups struct {
	users   map[string]authz.UserState
	workers map[string]string
}

func (l lookups) User(_ context.Context, id string) (authz.UserState, error) {
	u, ok := l.users[id]
	if !ok {
		return authz.UserState{}, authz.ErrNotFound
	}
	return u, nil
}

func (l lookups) WorkerOwner(_ context.Context, id string) (string, error) {
	o, ok := l.workers[id]
	if !ok {
		return "", authz.ErrNotFound
	}
	return o, nil
}

// masterScope is the reach of a bound master lease (masterScope of
// internal/hub/workers): a Worker when one of its sessions is reached, a
// session when it is named.
type masterScope map[string]map[string]bool

func (s masterScope) Actions(r authz.ResolvedResource) []ops.Action {
	names := s[r.WorkerID]
	if len(names) != 0 && (r.Kind == authz.ResourceWorker || r.Kind == authz.ResourceSession && names[r.SessionName]) {
		return authz.GrantActions()
	}
	return nil
}

// Compare decides, for every nomination, every Worker and every session the
// stored rows name (and UnnamedSession), what the master holds under the old
// rules and what its converted grants hold, with the real authz evaluator,
// and returns the decisions that differ outside the listed differences:
//
//   - on a session: every action, the file actions included, must be equal
//     (the pipe follows the session actions for a master by name, whose
//     converted grants all carry the pipe box, and is absent for a bound
//     one, whose grants carry none);
//   - on a Worker: app_install must be equal, and read must be held by the
//     grants wherever the master held it; the grants may also list a Worker
//     whose sessions only they name (E4, discovery). Nothing a calling
//     session is served needs more than read on a Worker;
//   - the master's own Worker is left out (E6).
func Compare(c store.AccessConversion) ([]Difference, error) {
	ctx := context.Background()
	l := lookups{users: map[string]authz.UserState{}, workers: map[string]string{}}
	for id, u := range c.Users {
		st := authz.UserState{Active: u.Active}
		switch {
		case u.Admin:
			st.Role = authz.RoleAdmin
		case u.AnyRole:
			st.Role = authz.RoleUser
		}
		l.users[id] = st
	}
	ids := make([]string, 0, len(c.Workers))
	for id, w := range c.Workers {
		l.workers[id] = w.OwnerID
		ids = append(ids, id)
	}
	sort.Strings(ids)
	now := time.UnixMilli(c.Now)
	az := authz.New(l, l, authz.WithClock(func() time.Time { return now }))

	names := map[string][]string{}
	addName := func(worker, name string) {
		if name != "" && !slices.Contains(names[worker], name) {
			names[worker] = append(names[worker], name)
		}
	}
	for _, n := range c.Nominations {
		for _, t := range n.Targets {
			if t.Kind == ops.KeyResourceSession {
				addName(t.WorkerID, t.SessionName)
			}
		}
	}
	accepts := map[string][]authz.FileAcceptance{}
	for k, a := range c.Accepts {
		for _, s := range a.Sessions {
			addName(a.TargetWorkerID, s)
		}
		accepts[k[1]] = append(accepts[k[1]], authz.FileAcceptance{ID: store.AcceptanceID(a.TargetWorkerID, a.SourceWorkerID),
			TargetWorkerID: a.TargetWorkerID, Sessions: a.Sessions, FilesPull: a.FilesPull, FilesPush: a.FilesPush,
			AppsInstall: a.AppsInstall, FilesPullBound: a.FilesPullBound, FilesPushBound: a.FilesPushBound,
			AppsInstallBound: a.AppsInstallBound})
	}
	for _, id := range ids {
		addName(id, UnnamedSession)
	}

	// A pair whose converted grant was revoked before (on the withdrawal
	// list) is not carried over, as the old rules skip it too.
	withdrawn := map[string]bool{}
	for _, d := range c.Dropped {
		if d.Reason == store.ConvertDropWithdrawn {
			withdrawn[store.ConvertedGrantID(d.SourceWorkerID, d.SourceSession, d.SourceIncarnation, d.TargetWorkerID, d.TargetSession)] = true
		}
	}
	var diffs []Difference
	for _, n := range c.Nominations {
		src := n.WorkerID + ":" + n.Session
		if n.Bound {
			src += "#" + n.Incarnation
		}
		if len(withdrawn) > 0 {
			kept := make([]ops.KeyResource, 0, len(n.Targets))
			for _, t := range n.Targets {
				name := t.SessionName
				if t.Kind == ops.KeyResourceWorker {
					name = ""
				}
				if !withdrawn[store.ConvertedGrantID(n.WorkerID, n.Session, n.Incarnation, t.WorkerID, name)] {
					kept = append(kept, t)
				}
			}
			n.Targets = kept
		}
		grants := c.GrantsOf(n)
		for _, g := range grants {
			if g.Tied() != n.Bound || g.Pipe == n.Bound || g.Level != authz.LevelControl || g.ConvertedFrom != store.GrantConvertedFromMaster {
				diffs = append(diffs, Difference{Source: src, Target: g.TargetWorkerID + ":" + g.TargetSession,
					Reason: "the converted grant has the wrong shape (tie, pipe, level or origin)"})
			}
		}
		newP := authz.NewWorkerSessionPrincipal(n.WorkerID, n.Session, nil, workers.DirectGrantsOf(grants))
		var oldP authz.Principal
		if n.Bound {
			scope := masterScope{}
			for _, t := range n.Targets {
				if scope[t.WorkerID] == nil {
					scope[t.WorkerID] = map[string]bool{}
				}
				if t.Kind == ops.KeyResourceWorker {
					for _, name := range names[t.WorkerID] {
						scope[t.WorkerID][name] = true
					}
				} else if t.SessionName != "" {
					scope[t.WorkerID][t.SessionName] = true
				}
			}
			oldP = authz.NewBoundMasterPrincipal(n.WorkerID, scope).WithFileAcceptances(n.Session, true, accepts[n.WorkerID])
		} else {
			oldP = authz.NewWorkerGrantPrincipal(n.WorkerID, apikey.NewScope(n.Targets, authz.GrantActions())).
				WithFileAcceptances(n.Session, false, accepts[n.WorkerID])
		}
		sessionTargetOn := func(worker string) bool {
			return slices.ContainsFunc(n.Targets, func(t ops.KeyResource) bool {
				return t.WorkerID == worker && t.Kind == ops.KeyResourceSession
			})
		}
		for _, tw := range ids {
			if tw == n.WorkerID {
				continue // E6: the own Worker
			}
			for _, name := range names[tw] {
				res := authz.SessionResource{WorkerID: tw, Name: name}
				o, err := az.EffectiveActions(ctx, oldP, res)
				if err != nil {
					return nil, err
				}
				nw, err := az.EffectiveActions(ctx, newP, res)
				if err != nil {
					return nil, err
				}
				if !slices.Equal(o, nw) {
					diffs = append(diffs, Difference{Source: src, Target: tw + ":" + name, Old: o, New: nw})
				}
			}
			res := authz.WorkerResource{ID: tw}
			o, err := az.EffectiveActions(ctx, oldP, res)
			if err != nil {
				return nil, err
			}
			nw, err := az.EffectiveActions(ctx, newP, res)
			if err != nil {
				return nil, err
			}
			oldRead, newRead := slices.Contains(o, ops.ActionRead), slices.Contains(nw, ops.ActionRead)
			oldApps, newApps := slices.Contains(o, ops.ActionAppInstall), slices.Contains(nw, ops.ActionAppInstall)
			if oldApps != newApps || oldRead && !newRead || newRead && !oldRead && !sessionTargetOn(tw) {
				diffs = append(diffs, Difference{Source: src, Target: tw, Old: o, New: nw})
			}
		}
	}
	return diffs, nil
}

// CheckMaps builds and encodes the access map of every approved Worker from
// the facts of the conversion and returns the Workers whose map would be
// larger than its limit. Another error of a map is returned as is.
func CheckMaps(c store.AccessConversion) ([]string, error) {
	now := time.UnixMilli(c.Now)
	// The longest serial a map can carry: the serial grows with every change
	// after the conversion.
	facts := c.Facts
	facts.Revision = proto.MaxPolicyMapSerial
	var over []string
	for _, w := range facts.Workers {
		m, err := authz.BuildAccessMap(workers.AccessMapInputs(facts, w.ID, now))
		if err != nil {
			return nil, fmt.Errorf("accessconv: the access map of %s: %w", w.ID, err)
		}
		if _, err := policymap.Encode(m); err != nil {
			if isTooLarge(err) {
				over = append(over, w.ID)
				continue
			}
			return nil, fmt.Errorf("accessconv: the access map of %s: %w", w.ID, err)
		}
	}
	return over, nil
}

// isTooLarge reports whether err is the refusal of a map larger than its
// limit.
func isTooLarge(err error) bool { return proto.CodeOf(err) == proto.CodeFrameTooLarge }
