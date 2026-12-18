package api

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// DesktopGuard knows the saved RDP desktops (Hub-hosted desktop Workers).
// A desktop Worker is listed beside the enrolled Workers but is not one: it
// has no link, no sessions and no Worker policy, so a generic Worker
// operation, a session grant, an API-key binding or a reassignment that names
// it is refused at the routing boundary.
type DesktopGuard interface {
	// DesktopOwner reports whether id names a saved desktop, and its owner.
	DesktopOwner(ctx context.Context, id string) (owner string, ok bool, err error)
	// DesktopNamed reports whether owner has a saved desktop called name.
	DesktopNamed(ctx context.Context, owner, name string) (bool, error)
}

// DesktopLister lists the desktop Workers the principal may see in
// workers_list (its owner's own).
type DesktopLister func(ctx context.Context, p authz.Principal) ([]ops.WorkerInfo, error)

// SetDesktops installs the desktop guard and the workers_list source.
func (r *Registry) SetDesktops(g DesktopGuard, list DesktopLister) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.desktopGuard, r.desktopList = g, list
}

func (r *Registry) desktops() (DesktopGuard, DesktopLister) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.desktopGuard, r.desktopList
}

// errDesktopWorker is the refusal of a generic Worker operation on a desktop
// Worker. It names the operations that serve the desktop.
func errDesktopWorker() *Error {
	return NewError(proto.CodeUnsupportedOp, "This Worker is a saved RDP desktop. It runs no sessions or Worker operations: use rdp_list and the rdp_* operations, and manage it and its access on RDP Desktops.")
}

// desktopRefusal answers an operation whose arguments name a saved desktop
// of the calling user's own browser session with unsupported_op. Any other
// caller, and a desktop of another user, is left
// to the ordinary lookup, which answers as for an unknown Worker, so the
// existence of someone else's desktop does not leak. The desktop operations
// themselves and workers_list are not affected.
func (r *Registry) desktopRefusal(ctx context.Context, op ops.Op, args any, requestWorker string, p authz.Principal) error {
	g, _ := r.desktops()
	// Only the principal that can discover the desktop (its owner's own
	// browser session, where workers_list shows it) learns that the ID names
	// one. An API key, whose resources may be narrower, an act-as session and
	// a Worker meet the same answer as for an unknown Worker.
	if g == nil || op.Name == ops.OpRDPManage || ops.RDPClientOp(op.Name) || op.Name == ops.OpWorkersList || p.UserID == "" ||
		p.Kind != authz.KindBrowserSession || p.ActorID != "" {
		return nil
	}
	ids := workerIDsOf(args)
	if requestWorker != "" {
		ids = append(ids, requestWorker)
	}
	for _, id := range ids {
		if !ops.ValidUUIDv7(id) {
			continue
		}
		owner, ok, err := g.DesktopOwner(ctx, id)
		if err != nil {
			return internalError()
		}
		if ok && owner == p.UserID {
			return errDesktopWorker()
		}
	}
	return nil
}

// desktopTargetRefusal answers a textual target ("worker-name:session") whose
// Worker name is one of the caller's own saved desktops with unsupported_op,
// before the name is resolved against the enrolled Workers. Same rule of
// discovery as desktopRefusal.
func (r *Registry) desktopTargetRefusal(ctx context.Context, op ops.Op, obj rawObject, p authz.Principal) error {
	g, _ := r.desktops()
	if g == nil || op.Scope != ops.ScopeWorker || p.UserID == "" || p.Kind != authz.KindBrowserSession || p.ActorID != "" {
		return nil
	}
	for _, name := range targetMembers(op.Args) {
		raw, ok := obj[name]
		if !ok {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) != nil {
			continue
		}
		h, err := ops.ParseHumanTarget(s)
		if err != nil {
			continue
		}
		named, err := g.DesktopNamed(ctx, p.UserID, h.WorkerName)
		if err != nil {
			return internalError()
		}
		if named {
			return errDesktopWorker()
		}
	}
	return nil
}

// workerIDsOf collects every string member whose JSON name ends in
// "worker_id" (worker_id, target_worker_id, source_worker_id,
// bound_worker_id, also inside a target, a slice or a nested struct).
func workerIDsOf(args any) []string {
	var out []string
	var walk func(v reflect.Value, depth int)
	walk = func(v reflect.Value, depth int) {
		if depth > 4 {
			return
		}
		for v.IsValid() && (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) {
			if v.IsNil() {
				return
			}
			v = v.Elem()
		}
		switch v.Kind() {
		case reflect.Struct:
			t := v.Type()
			for i := range t.NumField() {
				f := t.Field(i)
				if !f.IsExported() {
					continue
				}
				fv := v.Field(i)
				name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				if fv.Kind() == reflect.String && strings.HasSuffix(name, "worker_id") {
					if s := fv.String(); s != "" {
						out = append(out, s)
					}
					continue
				}
				walk(fv, depth+1)
			}
		case reflect.Slice, reflect.Array:
			for i := range min(v.Len(), 256) {
				walk(v.Index(i), depth+1)
			}
		}
	}
	walk(reflect.ValueOf(args), 0)
	return out
}
