package server

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/desktop"
	"github.com/patrick-1984/ai-minion/internal/desktop/rdpclient"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

type rdpProcess interface {
	Info() desktop.Info
	Observe(context.Context, ops.RDPObserveArgs) (ops.RDPObserveResult, error)
	ReadClipboard(context.Context) (string, error)
	WriteClipboard(context.Context, ops.RDPClipboardSetArgs) ops.WriteResult
	Input(context.Context, ops.RDPInputArgs) ops.WriteResult
	Done() <-chan struct{}
	Close()
}

type rdpOwner struct{ user, session string }
type rdpActor struct {
	owner      rdpOwner
	worker     string
	enrollment store.RDPWorker
}

// rdpGrant is the authority one call was admitted under. Every field takes
// part in the exact comparison after a wait (still): a revoked and recreated
// grant, a changed source generation or a replaced lease never matches.
type rdpGrant struct {
	actor               rdpActor
	control             bool
	clipRead, clipWrite bool
	// id and revision name a durable desktop grant (saved desktops) or a
	// live share; lease is the live desktop the call was admitted on.
	id, revision, lease string
}

// rdpSaved binds a live lease to its saved desktop Worker: the definition
// revision and the owner authority generation it was opened under.
type rdpSaved struct {
	id, name, owner, revision string
	authority                 int64
}

// rdpLoginMeta is the non-secret login of a live desktop, kept so that a live
// desktop can be saved in one action. Never a password.
type rdpLoginMeta struct {
	username, domain string
	width, height    int
}

type rdpLease struct {
	id, address, pinRevision string
	// procID is the private ID of the desktop child. It differs from id
	// after a live desktop was saved (the lease got a fresh public ID).
	procID    string
	owner     rdpOwner
	saved     *rdpSaved
	login     rdpLoginMeta
	connected int64
	process   rdpProcess

	// mu protects the current desktop-specific grants. No storage or
	// network call runs with this mutex held.
	mu     sync.Mutex
	shares map[string]rdpGrant
	closed bool

	// A source revocation drains already admitted transfers before it
	// returns. Do not take a second effect lane for a clipboard copy.
	offers sync.RWMutex

	// A single lane for all effects, including clipboard offers.
	lane        chan struct{}
	receipts    map[string]rdpReceipt
	writer      rdpActor
	writerUntil time.Time
	pruneAt     time.Time
	drag        *rdpDrag
}

type rdpBroker struct {
	trust       sync.Mutex
	handshakes  map[string]rdpHandshake // protected by trust
	db          *store.Store
	audit       *audit.Log
	log         *slog.Logger
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	inspect     func(context.Context, string, string) (rdpclient.Peer, error)
	connect     func(context.Context, string, rdpclient.Config) (rdpProcess, error)
	now         func() time.Time
	mu          sync.Mutex
	desktops    map[string]*rdpLease
	challenges  map[string]rdpChallenge
	opening     map[rdpOwner]int
	inspections chan struct{}
	// slots holds the one cancellable opening attempt of each saved
	// desktop; status its last readiness in this Hub run (protected by mu).
	slots  map[string]*rdpSlot
	status map[string]string
	// life orders the final publication of a lease (sign-in, live save)
	// with every withdrawal (pause, delete, certificate change): whichever
	// commits first, the other observes it. Lock order: trust, then life,
	// then mu; never retire while holding life.
	life sync.Mutex
	// promoteWait bounds the wait for an admitted effect before a live
	// desktop is transferred to its saved desktop Worker.
	promoteWait time.Duration
	// displaced holds leases a sign-in replaced: closed (no call admits on
	// them) while their admitted work drains (protected by mu).
	displaced map[*rdpLease]bool
	// Test hooks at the publication, promotion and content-release points.
	hookPublish, hookPromote, hookRelease func()
}

// rdpSlot is the one opening attempt of a saved desktop.
type rdpSlot struct{ cancel context.CancelFunc }

// ownerUser is the administrator whose trust and authority the lease uses.
func (d *rdpLease) ownerUser() string {
	if d.saved != nil {
		return d.saved.owner
	}
	return d.owner.user
}

// current reports whether the lease itself may still run: a saved desktop
// while its definition and owner authority are unchanged, independent of any
// browser; an unsaved desktop while its creating browser session is current.
func (s *rdpBroker) current(ctx context.Context, d *rdpLease) bool {
	if d.saved == nil {
		return s.active(ctx, d.owner)
	}
	if ctx.Err() != nil || s.ctx.Err() != nil {
		return false
	}
	ok, err := s.db.RDPDesktopCurrent(ctx, d.saved.id, d.saved.revision, d.saved.authority)
	if err != nil || !ok {
		return false
	}
	// The certificate decision it was opened under is still the owner's.
	pin, err := s.db.RDPPin(ctx, d.saved.owner, d.address)
	return err == nil && pin.Revision == d.pinRevision
}

func (s *rdpBroker) active(ctx context.Context, o rdpOwner) bool {
	if ctx.Err() != nil || s.ctx.Err() != nil || o.user == "" || o.session == "" {
		return false
	}
	ok, err := s.db.RDPActive(ctx, o.user, o.session, s.now())
	return err == nil && ok
}

func (s *rdpBroker) entries() []*rdpLease {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]*rdpLease, 0, len(s.desktops))
	for _, d := range s.desktops {
		list = append(list, d)
	}
	return list
}
func (s *rdpBroker) lookup(id string) *rdpLease {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.desktops[id]
}

// allowed rechecks both ends of a live share. Authentication of the
// calling Worker alone is never permission to see an RDP screen.
func (s *rdpBroker) allowed(ctx context.Context, d *rdpLease, actor rdpActor) (rdpGrant, bool) {
	if d == nil || !s.current(ctx, d) {
		return rdpGrant{}, false
	}
	select {
	case <-d.process.Done():
		return rdpGrant{}, false
	default:
	}
	if actor.worker != "" {
		row, err := s.db.RDPWorker(ctx, actor.worker)
		if err != nil || row != actor.enrollment {
			return rdpGrant{}, false
		}
	}
	if d.saved != nil {
		return s.allowedSaved(ctx, d, actor)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return rdpGrant{}, false
	}
	if actor.worker == "" && actor.owner == d.owner {
		return rdpGrant{actor: actor, control: true, clipRead: true, clipWrite: true, lease: d.id}, true
	}
	g, ok := d.shares[actor.worker]
	return g, ok && g.actor == actor
}

// allowedSaved decides a call on a saved desktop's lease: its owner's
// current direct browser session, or the current durable grant of the
// calling Worker made under its present enrollment generation.
func (s *rdpBroker) allowedSaved(ctx context.Context, d *rdpLease, actor rdpActor) (rdpGrant, bool) {
	var g rdpGrant
	if actor.worker == "" {
		if actor.owner.user != d.saved.owner || !s.active(ctx, actor.owner) {
			return rdpGrant{}, false
		}
		g = rdpGrant{actor: actor, control: true, clipRead: true, clipWrite: true, lease: d.id}
	} else {
		row, err := s.db.CurrentRDPDesktopGrant(ctx, d.saved.id, actor.worker)
		if err != nil || row.SourceEpoch != actor.enrollment.Epoch {
			return rdpGrant{}, false
		}
		g = rdpGrant{actor: actor, control: row.Access == "control", clipRead: row.ClipboardRead, clipWrite: row.ClipboardWrite && row.Access == "control",
			id: row.ID, revision: row.Revision, lease: d.id}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return rdpGrant{}, false
	}
	return g, true
}

func (d *rdpLease) describe(g rdpGrant) ops.RDPDesktop {
	info := d.process.Info()
	v := ops.RDPDesktop{DesktopID: d.id, Address: d.address, Security: info.Security, Layout: info.Layout, Revision: info.Revision, Width: info.Width, Height: info.Height,
		ConnectedAt: d.connected, Authenticated: info.Authenticated, Clipboard: info.Clipboard, CanControl: g.control, CanClipboard: g.clipRead || g.clipWrite, Owner: g.actor.worker == ""}
	if d.saved != nil {
		v.WorkerID, v.WorkerName = d.saved.id, d.saved.name
		v.CanClipboardRead, v.CanClipboardWrite = g.clipRead, g.clipWrite
	}
	if v.Owner && d.saved == nil {
		d.mu.Lock()
		for _, grant := range d.shares {
			access := "view"
			if grant.control {
				access = "control"
			}
			v.Shares = append(v.Shares, ops.RDPShare{WorkerID: grant.actor.worker, Access: access, Clipboard: grant.clipRead})
		}
		d.mu.Unlock()
		slices.SortFunc(v.Shares, func(a, b ops.RDPShare) int { return strings.Compare(a.WorkerID, b.WorkerID) })
	}
	return v
}

func (s *rdpBroker) retire(d *rdpLease) {
	d.offers.Lock()
	defer d.offers.Unlock()
	s.mu.Lock()
	if s.desktops[d.id] != d {
		s.mu.Unlock()
		return
	}
	delete(s.desktops, d.id)
	d.mu.Lock()
	d.closed = true
	clear(d.shares)
	d.mu.Unlock()
	s.mu.Unlock()
	d.process.Close()
}

func (s *rdpBroker) start() {
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-ticker.C:
				for _, d := range s.entries() {
					if !s.current(s.ctx, d) {
						s.retire(d)
					}
				}
				s.mu.Lock()
				s.expireChallenges()
				s.mu.Unlock()
			}
		}
	}()
}
func (s *rdpBroker) stop() {
	s.cancel()
	<-s.done
	for _, d := range s.entries() {
		s.retire(d)
	}
}

// Resolve only a current, visible desktop. The same answer for a missing
// desktop and an unrelated one prevents discovery by guessed IDs.
func (s *rdpBroker) resolve(ctx context.Context, a rdpActor, id string) (*rdpLease, rdpGrant, error) {
	d := s.lookup(id)
	g, ok := s.allowed(ctx, d, a)
	if !ok {
		return nil, rdpGrant{}, proto.NewError(proto.CodeNotFound, "The desktop is no longer available.")
	}
	return d, g, nil
}
