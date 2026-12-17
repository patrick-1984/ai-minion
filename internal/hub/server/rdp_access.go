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

type rdpGrant struct {
	actor              rdpActor
	control, clipboard bool
	revision           string
}

type rdpLease struct {
	id, address, pinRevision string
	owner                    rdpOwner
	connected                int64
	process                  rdpProcess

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
	if d == nil || !s.active(ctx, d.owner) {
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
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return rdpGrant{}, false
	}
	if actor.worker == "" && actor.owner == d.owner {
		return rdpGrant{actor: actor, control: true, clipboard: true}, true
	}
	g, ok := d.shares[actor.worker]
	return g, ok && g.actor == actor
}

func (d *rdpLease) describe(g rdpGrant) ops.RDPDesktop {
	info := d.process.Info()
	v := ops.RDPDesktop{DesktopID: d.id, Address: d.address, Security: info.Security, Layout: info.Layout, Revision: info.Revision, Width: info.Width, Height: info.Height,
		ConnectedAt: d.connected, Authenticated: info.Authenticated, Clipboard: info.Clipboard, CanControl: g.control, CanClipboard: g.clipboard, Owner: g.actor.worker == ""}
	if v.Owner {
		d.mu.Lock()
		for _, grant := range d.shares {
			access := "view"
			if grant.control {
				access = "control"
			}
			v.Shares = append(v.Shares, ops.RDPShare{WorkerID: grant.actor.worker, Access: access, Clipboard: grant.clipboard})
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
					if !s.active(s.ctx, d.owner) {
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
