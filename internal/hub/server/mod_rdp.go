package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/desktop"
	"github.com/patrick-1984/ai-minion/internal/desktop/rdpclient"
	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func init() { RegisterModule("rdp", 61, initRDP) }

func initRDP(_ context.Context, env *Env) error {
	st, err := Require[*store.Store](env)
	if err != nil {
		return err
	}
	handlers, err := Require[*api.Registry](env)
	if err != nil {
		return err
	}
	calls, err := Require[*workers.CallServer](env)
	if err != nil {
		return err
	}
	az, err := Require[*authz.Authorizer](env)
	if err != nil {
		return err
	}
	log, err := Require[*audit.Log](env)
	if err != nil {
		return err
	}
	cfg, err := Require[*Config](env)
	if err != nil {
		return err
	}
	s := newRDPBroker(st, log, cfg.logger())
	if err := s.register(handlers, calls, az); err != nil {
		return err
	}
	// Saved desktops are desktop Workers: listed to their owner in
	// workers_list and refused by every generic Worker operation.
	handlers.SetDesktops(s, s.desktopWorkers)
	env.OnStart(func(context.Context) error { s.start(); return nil })
	env.OnStop(func(context.Context) error { s.stop(); return nil })
	return nil
}

func (s *rdpBroker) register(r *api.Registry, cs *workers.CallServer, az *authz.Authorizer) error {
	for _, op := range ops.All() {
		if op.Name != ops.OpRDPManage && !ops.RDPClientOp(op.Name) {
			continue
		}
		if err := r.Handle(op.Name, func(ctx context.Context, c *api.Call) (any, error) {
			p := c.Principal
			browser := c.Identity.Session
			if p.Kind != authz.KindBrowserSession || p.ActorID != "" || browser == nil || p.UserID == "" || p.UserID != browser.UserID || browser.ID == "" || browser.ActAs != nil {
				return nil, rdpDenied()
			}
			actor := rdpActor{owner: rdpOwner{p.UserID, browser.ID}}
			if !s.active(ctx, actor.owner) {
				return nil, rdpDenied()
			}
			return s.perform(ctx, actor, c.Op.Name, c.Args)
		}, api.WithResource(func(p authz.Principal, _ any) (authz.Resource, error) {
			if p.Kind != authz.KindBrowserSession || p.ActorID != "" || p.UserID == "" {
				return nil, rdpDenied()
			}
			return authz.UserResource{ID: p.UserID}, nil
		})); err != nil {
			return err
		}
		if !ops.RDPClientOp(op.Name) {
			continue
		}
		if err := cs.Handle(op.Name, func(ctx context.Context, c *workers.CallContext, _ func(any) error) (any, error) {
			p := c.Principal
			if p.Kind != authz.KindWorker || p.WorkerID == "" || p.WorkerID != c.WorkerID || p.Scope != nil || c.SourceSession != "" {
				return nil, rdpDenied()
			}
			// A terminal grant never confers desktop access. First prove the
			// enrolled caller, then check the desktop owner's live delegation.
			if ok, err := az.Valid(ctx, p); err != nil || !ok {
				return nil, rdpDenied()
			}
			w, err := s.db.RDPWorker(ctx, c.WorkerID)
			if err != nil {
				return nil, rdpDenied()
			}
			actor := rdpActor{worker: c.WorkerID, enrollment: w}
			return s.perform(ctx, actor, c.Op.Name, c.Args)
		}); err != nil {
			return err
		}
	}
	return nil
}

func rdpDenied() error {
	return proto.NewError(proto.CodeForbidden, "This desktop is not shared with this caller.")
}

func rdpError(reason string) error {
	code, msg := proto.CodeConflict, "The RDP operation could not be completed."
	switch reason {
	case "unavailable":
		code, msg = proto.CodeWorkerOffline, "The RDP server is unavailable. Check the address and port."
	case "protocol":
		msg = "The RDP server did not complete negotiation."
	case "disconnected":
		code, msg = proto.CodeConnectionLost, "The desktop connection ended."
	case "timeout":
		msg = "The RDP server did not answer in time."
	case "certificate_changed":
		msg = "The server certificate changed. Inspect it again before signing in."
	case "stale_layout":
		msg = "The desktop has changed size. Request a new observation."
	case "challenge_expired":
		msg = "The certificate review expired. Connect again."
	case "trust_required":
		msg = "Check and confirm the server fingerprint before signing in."
	case "authentication_failed":
		msg = "The RDP server rejected this sign-in. Check the username, domain and password."
	case "unsupported":
		code, msg = proto.CodeUnsupportedOp, "The server must support RDP over TLS or network-level authentication."
	case "clipboard_unavailable":
		msg = "The desktop has no available Unicode text clipboard."
	case "clipboard_too_large":
		code, msg = proto.CodeMessageTooLarge, "Clipboard text exceeds 128 KiB."
	case "busy":
		code, msg = proto.CodeBusy, "The desktop worker is busy."
	case "input_invalid":
		code, msg = proto.CodeInvalidArgument, "Check the remote desktop parameters."
	default:
		reason = "protocol"
	}
	e := proto.NewError(code, msg)
	e.Details, _ = json.Marshal(map[string]string{"reason": reason})
	return e
}

func rdpFailure(err error) error {
	var failure desktop.Failure
	switch {
	case errors.As(err, &failure):
		return rdpError(string(failure))
	case errors.Is(err, store.ErrRDPTrustChanged):
		return rdpError("certificate_changed")
	case errors.Is(err, store.ErrRDPAccess):
		return rdpDenied()
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return rdpError("timeout")
	default:
		return proto.NewError(proto.CodeInternal, "The Hub could not complete the desktop operation.")
	}
}

func (s *rdpBroker) perform(ctx context.Context, a rdpActor, name string, args any) (any, error) {
	if v, ok := args.(ops.Validator); ok {
		if err := v.Validate(); err != nil {
			return nil, rdpError("input_invalid")
		}
	}
	switch x := args.(type) {
	case *ops.RDPManageArgs:
		if name != ops.OpRDPManage || a.worker != "" || a.owner.user == "" {
			return nil, rdpDenied()
		}
		result, err := s.manage(ctx, a.owner, *x)
		x.Password = ""
		target := x.DesktopID
		if result.Desktop != nil {
			target = result.Desktop.DesktopID
		} else if x.DesktopWorkerID != "" {
			target = x.DesktopWorkerID
		}
		outcome := "success"
		if err != nil {
			outcome = "failed"
		}
		// A successful save, pause, delete or grant committed its audit
		// row with its change.
		if err != nil || !rdpAuditedInStore(x.Action) {
			s.record(ctx, a, "rdp."+x.Action, target, outcome)
		}
		return result, err
	case *ops.RDPListArgs:
		return s.list(ctx, a)
	case *ops.RDPObserveArgs:
		frame, d, g, err := s.observeLease(ctx, a, *x)
		if err != nil {
			return nil, err
		}
		return rdpHeld{value: frame, hold: s.holdReply(d, g)}, nil
	case *ops.RDPClipboardGetArgs:
		text, d, g, err := s.clipboardLease(ctx, a, x.DesktopID)
		if err != nil {
			return nil, err
		}
		return rdpHeld{value: ops.RDPClipboardResult{Text: text}, hold: s.holdReply(d, g)}, nil
	case *ops.RDPInputArgs:
		return s.write(ctx, a, name, x.DesktopID, x.RequestID, x)
	case *ops.RDPClipboardSetArgs:
		return s.write(ctx, a, name, x.DesktopID, x.RequestID, x)
	case *ops.RDPClipboardCopyArgs:
		return s.write(ctx, a, name, x.ToDesktopID, x.RequestID, x)
	}
	return nil, rdpDenied()
}

func rdpAuditedInStore(action string) bool {
	switch action {
	case "save", "pause", "delete", "grant":
		return true
	}
	return false
}

func (s *rdpBroker) record(ctx context.Context, a rdpActor, action, target, result string) {
	s.recordEvent(ctx, a, audit.Event{Action: action, Target: target, Outcome: result})
}

// recordGrant records an effect on a live desktop with the saved desktop
// Worker it belongs to and the exact grant that admitted it.
func (s *rdpBroker) recordGrant(ctx context.Context, a rdpActor, action string, d *rdpLease, g rdpGrant, result string) {
	s.recordEvent(ctx, a, audit.Event{Action: action, Target: d.id, Outcome: result, GrantID: g.id, Detail: strings.Join(rdpAuthDetail(a, d, g), " ")})
}

// rdpAuthDetail is the authorization an effect or read was admitted under:
// the grant revision, the source enrollment generation, the saved desktop and
// its owner authority (the lease is the audit target, the grant its ID).
func rdpAuthDetail(a rdpActor, d *rdpLease, g rdpGrant) []string {
	var parts []string
	if g.revision != "" {
		parts = append(parts, "grant_rev="+g.revision)
	}
	if a.worker != "" {
		parts = append(parts, fmt.Sprintf("epoch=%d", a.enrollment.Epoch))
	}
	if d.saved != nil {
		parts = append(parts, "desktop="+d.saved.id, fmt.Sprintf("authority=%d", d.saved.authority))
	}
	return parts
}

// rdpHeld is a desktop read whose content is released only at the reply
// boundary: the transport calls HoldReply right before it writes the reply
// and keeps the returned release until the write ended. HoldReply rechecks
// the exact admitted grant and lease under the desktop's revocation barrier,
// so a revocation either refuses the reply or completes after it was written.
type rdpHeld struct {
	value any
	hold  func() (func(), error)
}

func (h rdpHeld) MarshalJSON() ([]byte, error) { return json.Marshal(h.value) }
func (h rdpHeld) HoldReply() (func(), error)   { return h.hold() }

func (s *rdpBroker) holdReply(d *rdpLease, g rdpGrant) func() (func(), error) {
	return func() (func(), error) {
		d.offers.RLock()
		ctx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
		defer cancel()
		if !s.still(ctx, d, g) {
			d.offers.RUnlock()
			return nil, rdpDenied()
		}
		return d.offers.RUnlock, nil
	}
}

// recordWrite audits one desktop effect: the target is the live lease, the
// grant ID the admitted grant; the detail names its revision, the source
// enrollment generation, the saved desktop and its owner authority and, for a
// copy, the source grant and revision (which name the source desktop). It
// holds no content and stays within the audit field limit.
func (s *rdpBroker) recordWrite(ctx context.Context, a rdpActor, op string, d *rdpLease, g rdpGrant, source *rdpLease, sg rdpGrant, result ops.WriteResult) {
	parts := rdpAuthDetail(a, d, g)
	if source != nil {
		if sg.id != "" {
			parts = append(parts, "from_grant="+sg.id)
		}
		if sg.revision != "" {
			parts = append(parts, "from_rev="+sg.revision)
		}
	}
	outcome := string(result.Outcome)
	if outcome == "" {
		outcome = "failed"
	}
	s.recordEvent(ctx, a, audit.Event{Action: op, Target: d.id, Outcome: outcome, GrantID: g.id, Detail: strings.Join(parts, " ")})
	if source != nil {
		// The source end of a copy: its own lease, grant, generation and
		// owner authority, linked to the destination lease.
		from := append(rdpAuthDetail(a, source, sg), "end=source", "to_lease="+d.id)
		s.recordEvent(ctx, a, audit.Event{Action: op, Target: source.id, Outcome: outcome, GrantID: sg.id, Detail: strings.Join(from, " ")})
	}
}

func (s *rdpBroker) recordEvent(ctx context.Context, a rdpActor, ev audit.Event) {
	ev.Actor = a.owner.user
	if a.worker != "" {
		ev.Actor = "worker:" + a.worker
	}
	if err := s.audit.Record(context.WithoutCancel(ctx), ev); err != nil {
		s.log.Warn("Could not record desktop audit event", "action", ev.Action)
	}
}

func (s *rdpBroker) list(ctx context.Context, actor rdpActor) (ops.RDPListResult, error) {
	res := ops.RDPListResult{Desktops: []ops.RDPDesktop{}, CanConnect: actor.worker == ""}
	if res.CanConnect {
		pins, err := s.db.RDPPins(ctx, actor.owner.user)
		if err != nil {
			return res, rdpFailure(err)
		}
		for _, p := range pins {
			res.Trusted = append(res.Trusted, ops.RDPPeer{Address: p.Address, Fingerprint: p.Fingerprint, Security: p.Security, Pinned: true})
		}
		if res.Saved, err = s.savedList(ctx, actor.owner); err != nil {
			return res, rdpFailure(err)
		}
		sources, err := s.db.RDPDesktopSources(ctx)
		if err != nil {
			return res, rdpFailure(err)
		}
		for _, x := range sources {
			res.Sources = append(res.Sources, ops.RDPSourceWorker{WorkerID: x.WorkerID, Epoch: x.Epoch})
		}
	}
	for _, d := range s.entries() {
		grant, ok := s.allowed(ctx, d, actor)
		if !ok {
			continue
		}
		res.Desktops = append(res.Desktops, d.describe(grant))
	}
	slices.SortFunc(res.Desktops, func(a, b ops.RDPDesktop) int {
		if a.DesktopID < b.DesktopID {
			return -1
		}
		if a.DesktopID > b.DesktopID {
			return 1
		}
		return 0
	})
	return res, nil
}

func newRDPBroker(st *store.Store, a *audit.Log, log *slog.Logger) *rdpBroker {
	ctx, cancel := context.WithCancel(context.Background())
	return &rdpBroker{db: st, audit: a, log: log, ctx: ctx, cancel: cancel, done: make(chan struct{}),
		handshakes: make(map[string]rdpHandshake), desktops: make(map[string]*rdpLease), challenges: make(map[string]rdpChallenge), opening: make(map[rdpOwner]int),
		slots: make(map[string]*rdpSlot), status: make(map[string]string), promoteWait: 3 * time.Second, displaced: make(map[*rdpLease]bool),
		inspections: make(chan struct{}, 4), now: time.Now, inspect: desktop.Inspect,
		connect: func(ctx context.Context, id string, cfg rdpclient.Config) (rdpProcess, error) {
			return desktop.Connect(ctx, id, cfg)
		},
	}
}
