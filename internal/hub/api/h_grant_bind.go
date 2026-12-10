package api

// grant_bind (DESIGN section 6): a direct grant becomes Verified when it is
// bound to the kernel-proven terminal incarnation of its source session, and
// Claimed again when it is unbound.

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Audit actions of grant_bind: binding and unbinding.
const (
	AuditActionGrantBind   = "grant.bind"
	AuditActionGrantUnbind = "grant.unbind"
)

// GrantBindStore is what grant_bind needs; *store.Store implements it.
type GrantBindStore interface {
	SessionGrant(ctx context.Context, id string) (store.SessionGrantRow, error)
	BindSessionGrant(ctx context.Context, id, incarnation string, ifRevision uint64, w store.GrantWrite) (store.SessionGrantRow, error)
	BindSessionGrants(ctx context.Context, refs []store.GrantRef, incarnation string, w store.GrantWrite) ([]store.SessionGrantRow, error)
}

var _ GrantBindStore = (*store.Store)(nil)

// GrantBindLane is the live master lane as grant_bind uses it;
// *workers.MasterControl implements it.
type GrantBindLane interface {
	// PreparedIncarnation returns the incarnation id the Worker reports now
	// for the session, false when it is not a prepared terminal right now.
	PreparedIncarnation(ctx context.Context, workerID, session string) (string, bool)
	// RefreshLeases recomputes the leases of the Worker's lane.
	RefreshLeases(workerID string)
}

// RegisterGrantBind registers grant_bind. workers lists every Worker, dec
// answers whether the caller is an administrator, au receives the audit event
// of a refusal. The audit row of a bind or unbind that commits is written by
// the store in the transaction of the change.
func RegisterGrantBind(r *Registry, st GrantBindStore, lane GrantBindLane, workers func(context.Context) ([]GrantWorker, error), dec Decider, au Auditor) error {
	if st == nil || lane == nil || workers == nil || dec == nil {
		return errors.New("api: grant_bind needs a store, the master lane, the Workers and a decider")
	}
	h := grantBindHandler{grantHandlers: grantHandlers{workers: workers, dec: dec, au: au, now: time.Now}, st: st, lane: lane}
	return HandleTyped(r, ops.OpGrantBind, h.bind, WithResource(h.resource))
}

type grantBindHandler struct {
	grantHandlers
	st   GrantBindStore
	lane GrantBindLane
}

// resource decides grant_bind on the source Worker of the stored grant; a
// missing grant answers not_found.
func (h grantBindHandler) resource(_ authz.Principal, args any) (authz.Resource, error) {
	a, ok := args.(*ops.GrantBindArgs)
	if !ok || a == nil {
		return nil, NewError(proto.CodeInternal, "")
	}
	ctx, cancel := context.WithTimeout(context.Background(), trustCaptureTimeout)
	defer cancel()
	g, err := h.st.SessionGrant(ctx, a.Refs()[0].ID)
	if err != nil {
		return nil, grantStoreErr(err)
	}
	return authz.WorkerResource{ID: g.SourceWorkerID}, nil
}

func (h grantBindHandler) bind(ctx context.Context, c *Call, a ops.GrantBindArgs) (ops.GrantSetResult, error) {
	if a.Grants != nil {
		res, err := h.doBindMany(ctx, c, a)
		if err != nil {
			for _, r := range a.Grants {
				g, _ := h.st.SessionGrant(ctx, r.ID)
				h.record(ctx, c, grantBindEvent(r.ID, a.Binds(), g), err)
			}
		}
		return res, err
	}
	res, err := h.doBind(ctx, c, a)
	if err != nil {
		// The store wrote nothing: the refusal is audited by itself, with the
		// grant named when it exists.
		g, _ := h.st.SessionGrant(ctx, a.ID)
		h.record(ctx, c, grantBindEvent(a.ID, a.Binds(), g), err)
	}
	return res, err
}

// grantBindEvent is the audit event of a grant_bind on g (the zero row when
// the grant is not known): "grant.bind" or "grant.unbind", the grant id, its
// source and target, and a detail of flags, level and revision only.
func grantBindEvent(id string, bind bool, g store.SessionGrantRow) audit.Event {
	ev := audit.Event{Action: AuditActionGrantUnbind, GrantID: id,
		Source: grantAuditSource(g.SourceWorkerID, g.SourceSession), Target: grantAuditTarget(g.TargetWorkerID, g.TargetSession),
		Detail: "bind=" + strconv.FormatBool(bind)}
	if bind {
		ev.Action = AuditActionGrantBind
	}
	if g.ID != "" {
		ev.Detail += " level=" + grantAuditLevel(g.Level) + " rev=" + strconv.FormatUint(g.Revision, 10)
	}
	return ev
}

// doBindMany ties or unties several grants of one source session together
// (owner decision D4): every grant must be one the caller may decide, of the
// same source session, at the revision named; all change or none does.
func (h grantBindHandler) doBindMany(ctx context.Context, c *Call, a ops.GrantBindArgs) (ops.GrantSetResult, error) {
	var none ops.GrantSetResult
	p := c.Principal
	if p.UserID == "" {
		return none, NewError(proto.CodeForbidden, "not allowed")
	}
	ws, err := h.byID(ctx)
	if err != nil {
		return none, err
	}
	admin, err := h.isAdmin(ctx, p)
	if err != nil {
		return none, err
	}
	var first store.SessionGrantRow
	refs := make([]store.GrantRef, 0, len(a.Grants))
	for i, r := range a.Grants {
		cur, err := h.st.SessionGrant(ctx, r.ID)
		if err != nil {
			return none, grantStoreErr(err)
		}
		src, okS := ws[cur.SourceWorkerID]
		tgt, okT := ws[cur.TargetWorkerID]
		if !admin && (!okS || !okT || src.OwnerID != p.UserID || tgt.OwnerID != p.UserID) {
			return none, NewError(proto.CodeForbidden, "not allowed")
		}
		if i == 0 {
			first = cur
		} else if cur.SourceWorkerID != first.SourceWorkerID || cur.SourceSession != first.SourceSession {
			return none, NewError(proto.CodeInvalidArgument, "the grants are not of one source session")
		}
		if !cur.NamedSource() {
			return none, NewError(proto.CodeInvalidArgument, "only a grant for one named source session can be tied")
		}
		if cur.Revision != r.IfRevision {
			return none, grantStoreErr(store.ErrGrantRevision)
		}
		if a.Binds() && cur.SuspendedAt != nil {
			return none, NewError(proto.CodeConflict, "a grant is suspended; an administrator must approve it first")
		}
		refs = append(refs, store.GrantRef{ID: r.ID, IfRevision: r.IfRevision})
	}
	incarnation := ""
	if a.Binds() {
		var ok bool
		if incarnation, ok = h.lane.PreparedIncarnation(ctx, first.SourceWorkerID, first.SourceSession); !ok {
			return none, NewError(proto.CodeConflict, "this session is not a prepared terminal right now")
		}
	}
	many := func(gs []store.SessionGrantRow) ops.GrantSetResult {
		res := ops.GrantSetResult{Outcome: ops.OutcomeDelivered}
		for _, g := range gs {
			res.Grants = append(res.Grants, h.info(g, ws))
		}
		if len(res.Grants) > 0 {
			res.Grant = res.Grants[0]
		}
		if incarnation != "" {
			res.Note = ops.GrantBindNote
		}
		return res
	}
	var res ops.GrantSetResult
	write := store.GrantWrite{ActorID: p.UserID, Audit: func(_ *store.SessionGrantRow, now store.SessionGrantRow) (store.AuditRow, error) {
		return grantAuditRow(c, grantBindEvent(now.ID, a.Binds(), now))
	}, ReceiptMany: func(now []store.SessionGrantRow) (*store.OpRequestRow, error) {
		res = many(now)
		return requestReceipt(ctx, res)
	}}
	gs, err := h.st.BindSessionGrants(ctx, refs, incarnation, write)
	if err != nil {
		return none, grantStoreErr(err)
	}
	h.lane.RefreshLeases(first.SourceWorkerID)
	if res.Grant.ID == "" {
		res = many(gs)
	}
	return res, nil
}

func (h grantBindHandler) doBind(ctx context.Context, c *Call, a ops.GrantBindArgs) (ops.GrantSetResult, error) {
	p := c.Principal
	if p.UserID == "" {
		return ops.GrantSetResult{}, NewError(proto.CodeForbidden, "not allowed")
	}
	cur, err := h.st.SessionGrant(ctx, a.ID)
	if err != nil {
		return ops.GrantSetResult{}, grantStoreErr(err)
	}
	ws, err := h.byID(ctx)
	if err != nil {
		return ops.GrantSetResult{}, err
	}
	admin, err := h.isAdmin(ctx, p)
	if err != nil {
		return ops.GrantSetResult{}, err
	}
	// An administrator, or the owner of both Workers of the grant.
	src, okS := ws[cur.SourceWorkerID]
	tgt, okT := ws[cur.TargetWorkerID]
	if !admin && (!okS || !okT || src.OwnerID != p.UserID || tgt.OwnerID != p.UserID) {
		return ops.GrantSetResult{}, NewError(proto.CodeForbidden, "not allowed")
	}
	if cur.Revision != a.IfRevision {
		return ops.GrantSetResult{}, grantStoreErr(store.ErrGrantRevision)
	}
	incarnation := ""
	if a.Binds() {
		if cur.SuspendedAt != nil {
			return ops.GrantSetResult{}, NewError(proto.CodeConflict, "the grant is suspended; an administrator must approve it first")
		}
		var ok bool
		if incarnation, ok = h.lane.PreparedIncarnation(ctx, cur.SourceWorkerID, cur.SourceSession); !ok {
			return ops.GrantSetResult{}, NewError(proto.CodeConflict, "this session is not a prepared terminal right now")
		}
	}
	note := func(g store.SessionGrantRow) string {
		if g.SourceIncarnation != "" {
			return ops.GrantBindNote
		}
		return ""
	}
	if cur.SourceIncarnation == incarnation {
		// Nothing to change: the answer is the grant as it is.
		return h.grantResult(cur, ws, note), nil
	}
	// The store reads the caller's authority again in the transaction that
	// writes, and writes the audit row and the answer there.
	var out ops.GrantSetResult
	write := store.GrantWrite{ActorID: p.UserID, Audit: func(_ *store.SessionGrantRow, now store.SessionGrantRow) (store.AuditRow, error) {
		return grantAuditRow(c, grantBindEvent(now.ID, a.Binds(), now))
	}, Receipt: h.grantResultReceipt(ctx, ws, &out, note)}
	g, err := h.st.BindSessionGrant(ctx, a.ID, incarnation, a.IfRevision, write)
	if err != nil {
		return ops.GrantSetResult{}, grantStoreErr(err)
	}
	// The lease of the terminal starts or ends now.
	h.lane.RefreshLeases(g.SourceWorkerID)
	return h.keptResult(out, g, ws, note), nil
}
