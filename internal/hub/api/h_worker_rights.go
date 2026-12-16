package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// WorkerRightsDeps are the ports of worker_rights_get (AND-23, D9).
type WorkerRightsDeps struct {
	// Decider is the Hub's authorization (*authz.Authorizer).
	Decider Decider
	// UserManaged reads the People and API keys switch of a Worker; nil
	// treats every Worker as user-managed.
	UserManaged func(ctx context.Context, workerID string) (bool, error)
	// APIKey reads a stored API key; nil reports no key facts.
	APIKey func(ctx context.Context, id string) (store.APIKeyRow, error)
}

// RegisterWorkerRights registers worker_rights_get in r. The dispatcher has
// decided one of the reported actions on the Worker; the handler decides each
// action again, separately, for this exact caller and destination, with the
// same authorization the Router uses, and adds the user-managed switch the
// Router applies to people and API keys on sessions.
func RegisterWorkerRights(r *Registry, deps WorkerRightsDeps) error {
	if deps.Decider == nil {
		return errors.New("api: worker_rights_get needs the authorization")
	}
	h := workerRightsHandlers{deps: deps}
	if err := HandleTyped(r, ops.OpWorkerRightsGet, h.get); err != nil {
		return fmt.Errorf("api: register worker rights: %w", err)
	}
	return nil
}

type workerRightsHandlers struct{ deps WorkerRightsDeps }

const reasonPeopleOff = "People and API keys is off for this Worker: people and API keys may not use its sessions (its owner or an administrator changes it on the Worker page)"

func (h workerRightsHandlers) get(ctx context.Context, c *Call, a ops.WorkerRightsGetArgs) (ops.WorkerRightsGetResult, error) {
	p := c.Principal
	var res authz.Resource = authz.WorkerResource{ID: a.WorkerID}
	if a.Session != "" {
		res = authz.SessionResource{WorkerID: a.WorkerID, Name: a.Session}
	}
	managed := true
	if h.deps.UserManaged != nil && p.Kind != authz.KindWorker {
		ok, err := h.deps.UserManaged(ctx, a.WorkerID)
		if err != nil {
			return ops.WorkerRightsGetResult{}, err
		}
		managed = ok
	}
	var key *store.APIKeyRow
	if p.Kind == authz.KindAPIKey && p.KeyID != "" && h.deps.APIKey != nil {
		if k, err := h.deps.APIKey(ctx, p.KeyID); err == nil {
			key = &k
		}
	}
	out := ops.WorkerRightsGetResult{Rights: make([]ops.WorkerRight, 0, len(ops.WorkerRightsActions))}
	for _, act := range ops.WorkerRightsActions {
		right := ops.WorkerRight{Action: act}
		err := h.deps.Decider.Decide(ctx, p, ops.MustActionSet(act), res)
		switch {
		case err == nil && !managed && (a.Session != "" || act == ops.ActionRead || act == ops.ActionOperate):
			// The Router refuses people and API keys on the sessions of a
			// Worker that is not user-managed (checkUserManaged).
			right.Reason = reasonPeopleOff
		case err == nil:
			right.Allowed = true
		default:
			if e := ErrorOf(err); e.Code != proto.CodeForbidden && e.Code != proto.CodeNotFound {
				return ops.WorkerRightsGetResult{}, err
			}
			right.Reason = refusalReason(p, key, act, a)
		}
		out.Rights = append(out.Rights, right)
	}
	if key != nil {
		if key.ExpiresAt > 0 {
			ts := ops.Timestamp(time.UnixMilli(key.ExpiresAt).UTC())
			out.KeyExpiresAt = &ts
		}
		for _, s := range key.Scopes {
			if s.WorkerID == a.WorkerID && s.SessionName != "" {
				out.KeySessions = append(out.KeySessions, s.SessionName)
			}
		}
	}
	for _, g := range p.DirectGrants() {
		if g.TargetWorkerID != a.WorkerID || a.Session != "" && g.TargetSession != "" && g.TargetSession != a.Session {
			continue
		}
		out.Grants = append(out.Grants, grantOf(g))
	}
	return out, nil
}

// refusalReason says, as precisely as the caller's own facts allow, why act
// is refused.
func refusalReason(p authz.Principal, key *store.APIKeyRow, act ops.Action, a ops.WorkerRightsGetArgs) string {
	switch {
	case key != nil && !slices.Contains(key.Actions, string(act)):
		return "your API key does not name " + string(act)
	case key != nil && a.Session == "" && keyLimitedToSessions(key, a.WorkerID):
		return "your API key is limited to sessions of this Worker; ask about one session"
	case p.Kind == authz.KindWorker:
		return "no grant of your calling session gives " + string(act) + " here"
	}
	return "not allowed for you here (not the owner or an administrator, and no grant gives it)"
}

func keyLimitedToSessions(key *store.APIKeyRow, workerID string) bool {
	for _, s := range key.Scopes {
		if s.WorkerID == workerID && s.SessionName != "" {
			return true
		}
	}
	return false
}

// grantOf is the snapshot of one direct grant for the answer.
func grantOf(g authz.DirectGrant) ops.WorkerRightsGrant {
	out := ops.WorkerRightsGrant{ID: g.ID, TargetSession: g.TargetSession, Suspended: g.Suspended}
	switch g.Level {
	case authz.LevelView:
		out.Level = ops.AccessLevelView
	case authz.LevelMessage:
		out.Level = ops.AccessLevelMessage
	case authz.LevelControl:
		out.Level = ops.AccessLevelControl
	}
	if g.ExpiresAt != nil {
		ts := ops.Timestamp(g.ExpiresAt.UTC())
		out.ExpiresAt = &ts
	}
	for _, f := range []struct {
		on   bool
		flag ops.RuleFlag
	}{{g.FilesPull, ops.FlagFilesPull}, {g.FilesPush, ops.FlagFilesPush}, {g.AppsInstall, ops.FlagAppsInstall}, {g.CommandShell, ops.FlagCommandShell}} {
		if f.on {
			out.Flags = append(out.Flags, f.flag)
		}
	}
	return out
}
