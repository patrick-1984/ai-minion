package workers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/logx"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The access map on the Hub (epic E4, change map items H17 and H29). A Worker
// that announced proto.FeaturePolicyMap is welcomed with the enforcement
// model map, pending or approved. For an approved Worker the connection is
// registered for change marks before anything is read; then the Hub reads the
// facts of the map and the policy revision in one read transaction
// (store.AccessMapFacts), builds the map (authz.BuildAccessMap), encodes it
// once and signs those bytes with the operational key of the connection's
// certificate (policymap.Seal, purpose policy-map), and sends the policy.map
// frame as the first frame of an op stream it opens. The Worker answers
// policy.ack with the serial it applied.
//
// The store marks the Workers whose map a committed change affects with the
// next policy revision (store.PolicyMark, the triggers of H18). A marked
// connection gets a new map about one second later, so that a burst of
// changes makes one map. A grant or an API key that expires is marked at its
// expiry. The Hub opens no op stream towards the Worker while the serial it
// acknowledged is older than the newest change marked for it
// (Registry.OpenOpChecked): a change committed while a map is on its way is
// sent in a newer map first. A map that cannot be built, sent or is not
// acknowledged in time ends the connection; the Worker reconnects without a
// map and gets a new one.

const (
	// policyDebounce is how long the Hub waits after a change mark for
	// further changes before it sends the marked Worker its new map.
	policyDebounce = time.Second
	// policyAckTimeout bounds one delivery of a map: opening the stream, the
	// frame and the acknowledgement. A map that is not acknowledged in it ends
	// the connection.
	policyAckTimeout = 10 * time.Second
)

// AccessMapStore is the part of the store the access maps need;
// *store.Store implements it.
type AccessMapStore interface {
	// AccessMapFacts reads the facts of the maps and the policy revision in
	// one read transaction.
	AccessMapFacts(ctx context.Context) (store.AccessMapFacts, error)
	// MarkPolicy marks Workers with the next policy revision for a change
	// that is no database change (an expiry).
	MarkPolicy(ctx context.Context, all bool, workers ...string) error
	// SetPolicyObserver makes obs see every committed change mark.
	SetPolicyObserver(obs store.PolicyObserver)
}

var _ AccessMapStore = (*store.Store)(nil)

// policyPush delivers the access maps of the connections in map enforcement.
type policyPush struct {
	st         AccessMapStore
	log        *slog.Logger
	debounce   time.Duration
	ackTimeout time.Duration

	mu    sync.Mutex
	links map[*policyLink]struct{}
	// signs are the Workers whose latest connection signs its calls (epic
	// E5, call_sign.go).
	signs map[string]bool
	// signsRemark is set while a change of signs could not be marked;
	// signsRemarkGen counts the marks that failed (call_sign.go).
	signsRemark    bool
	signsRemarkGen uint64
}

// newPolicyPush returns the delivery of the access maps and makes it the
// policy observer of st.
func newPolicyPush(st AccessMapStore, log *slog.Logger) *policyPush {
	p := &policyPush{st: st, log: log, debounce: policyDebounce, ackTimeout: policyAckTimeout, links: map[*policyLink]struct{}{},
		signs: map[string]bool{}}
	st.SetPolicyObserver(p.observe)
	return p
}

// observe is the policy observer of the store: every registered connection of
// a marked Worker takes the mark.
func (p *policyPush) observe(m store.PolicyMark) {
	p.mu.Lock()
	var hit []*policyLink
	for l := range p.links {
		if m.Marks(l.workerID) {
			hit = append(hit, l)
		}
	}
	p.mu.Unlock()
	for _, l := range hit {
		l.mark(m.Revision)
	}
}

// register registers the connection of an approved Worker in map enforcement
// for change marks. It is called before the facts of its first map are read;
// [policyLink.run] sends the maps.
func (p *policyPush) register(workerID string, sess OpSession, signer *identity.Key, certSerial uint64) *policyLink {
	l := &policyLink{p: p, workerID: workerID, sess: sess, signer: signer, certSerial: certSerial,
		kick: make(chan struct{}, 1), ready: make(chan struct{})}
	p.mu.Lock()
	p.links[l] = struct{}{}
	p.mu.Unlock()
	return l
}

func (p *policyPush) unregister(l *policyLink) {
	p.mu.Lock()
	delete(p.links, l)
	p.mu.Unlock()
	l.mu.Lock()
	if l.expiry != nil {
		l.expiry.Stop()
	}
	l.mu.Unlock()
}

// policyLink is the access map state of one connection.
type policyLink struct {
	p          *policyPush
	workerID   string
	sess       OpSession
	signer     *identity.Key
	certSerial uint64
	// kick wakes run after a mark.
	kick chan struct{}

	mu sync.Mutex
	// marked is the newest revision marked for the Worker, acked the serial
	// of the map it acknowledged last.
	marked, acked uint64
	// ready is closed while the Worker holds a current map (current).
	ready   chan struct{}
	current bool
	// until is when the first grant or key of the acknowledged map expires
	// (zero: none). From then on the map is no longer current, even before
	// the expiry mark is committed.
	until time.Time
	// expiry marks the Worker when the next grant or key of its map expires.
	expiry *time.Timer
}

// mark takes a change mark of revision rev.
func (l *policyLink) mark(rev uint64) {
	l.mu.Lock()
	if rev > l.marked {
		l.marked = rev
		if l.current && l.acked < rev {
			l.ready, l.current = make(chan struct{}), false
		}
	}
	l.mu.Unlock()
	select {
	case l.kick <- struct{}{}:
	default:
	}
}

// acknowledged records the serial of a map the Worker acknowledged.
func (l *policyLink) acknowledged(serial uint64) {
	l.acknowledgedUntil(serial, time.Time{})
}

// acknowledgedUntil records the serial of a map the Worker acknowledged
// whose first grant or key expires at until (zero: none).
func (l *policyLink) acknowledgedUntil(serial uint64, until time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if serial >= l.acked {
		l.until = until
	}
	l.acked = max(l.acked, serial)
	if !l.current && l.acked >= l.marked {
		close(l.ready)
		l.current = true
	}
}

// notReady returns nil while the Worker holds a current map, otherwise a
// channel that is closed once it does.
func (l *policyLink) notReady() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.expireLocked()
	if l.current {
		return nil
	}
	return l.ready
}

func (l *policyLink) isCurrent() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.expireLocked()
	return l.current
}

// expireLocked ends the readiness of a map one of whose grants or keys has
// expired: no op is opened on it while the expiry mark and the next map are
// on their way. l.mu is held.
func (l *policyLink) expireLocked() {
	if l.current && !l.until.IsZero() && !time.Now().Before(l.until) {
		l.ready, l.current = make(chan struct{}), false
	}
}

// ackedSerial returns the serial of the map the Worker acknowledged last on
// this connection; false before the first.
func (l *policyLink) ackedSerial() (uint64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.acked, l.acked != 0
}

// AckedMap returns the serial of the access map that the current connection
// of the Worker acknowledged last; false while the Worker is not connected in
// map enforcement or has acknowledged no map on that connection.
func (r *Registry) AckedMap(workerID string) (uint64, bool) {
	r.mu.Lock()
	e := r.online[workerID]
	r.mu.Unlock()
	if e == nil || e.policy == nil {
		return 0, false
	}
	select {
	case <-e.sess.Done():
		// A closed connection holds no map, even before the registry drops it.
		return 0, false
	default:
	}
	return e.policy.ackedSerial()
}

// WorkerAccess returns who can access the Worker workerID, for the views of
// "who can access this Worker" (change map item H30): the access map the Hub
// would send it now, built as a push builds it from the facts and the policy
// revision read in one read transaction, and the serial of the map its
// current connection acknowledged last. A Worker that is not approved gets no
// map, so the result holds none. Nothing is sent or changed.
func (s *Service) WorkerAccess(ctx context.Context, workerID string) (ops.WorkerAccessGetResult, error) {
	out, _, err := s.WorkerAccessOwned(ctx, workerID)
	return out, err
}

// WorkerAccessOwned is [Service.WorkerAccess] that also returns the owner of
// the Worker in the same read the map was built from ("" when the result
// holds no map), so that the view is authorized against the owner whose
// roster it shows.
func (s *Service) WorkerAccessOwned(ctx context.Context, workerID string) (out ops.WorkerAccessGetResult, ownerID string, _ error) {
	st, ok := s.store.(AccessMapStore)
	if !ok {
		return out, "", errors.New("workers: the store does not read the facts of the access maps")
	}
	facts, err := st.AccessMapFacts(ctx)
	if err != nil {
		return out, "", err
	}
	i := slices.IndexFunc(facts.Workers, func(w store.WorkerRow) bool { return w.ID == workerID })
	if i < 0 {
		return out, "", nil
	}
	m, err := authz.BuildAccessMap(accessInputs(facts, workerID, time.Now(), s.handler.policy.signsCalls))
	if err != nil {
		return out, "", err
	}
	// A map that a push could not send (its bounds, its size) is not shown
	// as the map of the Worker.
	if _, err := policymap.Encode(m); err != nil {
		return out, "", err
	}
	v := m.View()
	out.Map = &v
	if serial, ok := s.registry.AckedMap(workerID); ok {
		out.AckedSerial = &serial
	}
	return out, facts.Workers[i].OwnerID, nil
}

// run sends the first map at once and a new one after every change mark the
// acknowledged map does not hold, until the connection ends. A map that is
// not delivered closes the connection.
func (l *policyLink) run(ctx context.Context) {
	defer l.p.unregister(l)
	done := l.sess.Done()
	for {
		if err := l.push(ctx); err != nil {
			select {
			case <-done: // the connection ended first
			default:
				logx.BestEffortUntil(ctx, l.p.log, slog.LevelWarn, "worker connect: the access map was not delivered; the connection is ended",
					"worker_id", l.workerID, "error", err.Error())
			}
			_ = l.sess.Close()
			return
		}
		for l.isCurrent() {
			select {
			case <-l.kick:
			case <-ctx.Done():
				return
			case <-done:
				return
			}
		}
		t := time.NewTimer(l.p.debounce)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return
		case <-done:
			t.Stop()
			return
		}
	}
}

// push builds, signs and delivers the current map of the Worker.
func (l *policyLink) push(ctx context.Context) error {
	facts, err := l.p.st.AccessMapFacts(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	m, err := authz.BuildAccessMap(accessInputs(facts, l.workerID, now, l.p.signsCalls))
	if err != nil {
		return err
	}
	f, err := policymap.Seal(l.signer, l.certSerial, m)
	if err != nil {
		return err
	}
	if err := l.deliver(ctx, f, m.Serial); err != nil {
		return err
	}
	at, expires := nextExpiry(facts, m, now)
	until := time.Time{}
	if expires {
		until = at
	}
	l.acknowledgedUntil(m.Serial, until)
	l.expireAt(ctx, at, expires)
	return nil
}

// deliver sends the policy.map frame on a new op stream and reads the
// acknowledgement of exactly serial.
func (l *policyLink) deliver(ctx context.Context, f proto.PolicyMapFrame, serial uint64) error {
	ctx, cancel := context.WithTimeout(ctx, l.p.ackTimeout)
	defer cancel()
	st, err := l.sess.OpenOp(ctx)
	if err != nil {
		return fmt.Errorf("open the stream of the map: %w", err)
	}
	stop := context.AfterFunc(ctx, st.Reset)
	defer stop()
	if err := st.WriteFrame(f); err != nil {
		st.Reset()
		return fmt.Errorf("send the map: %w", err)
	}
	body, err := readFrame(ctx, st)
	if err != nil {
		st.Reset()
		return fmt.Errorf("read the acknowledgement of the map: %w", err)
	}
	typ, _ := proto.FrameType(body)
	switch typ {
	case proto.TypePolicyAck:
		var a proto.PolicyAck
		if err := proto.DecodeFrame(body, &a); err != nil {
			st.Reset()
			return err
		}
		_ = st.Close()
		if err := a.Validate(); err != nil {
			return err
		}
		if a.Serial != serial {
			return fmt.Errorf("the Worker acknowledged the map %d, not %d", a.Serial, serial)
		}
		return nil
	case proto.TypeError:
		var ef proto.ErrorFrame
		if err := proto.DecodeFrame(body, &ef); err != nil {
			st.Reset()
			return err
		}
		_ = st.Close()
		return ef.Err()
	}
	st.Reset()
	return errors.New("the map was answered with an unexpected frame")
}

// expireAt marks the Worker at the time at (when set), the next expiry of a
// grant or a key in its map, and drops an earlier timer. A mark that fails
// ends the connection.
func (l *policyLink) expireAt(ctx context.Context, at time.Time, set bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.expiry != nil {
		l.expiry.Stop()
		l.expiry = nil
	}
	if !set {
		return
	}
	l.expiry = time.AfterFunc(time.Until(at), func() {
		if err := l.p.st.MarkPolicy(ctx, false, l.workerID); err != nil && ctx.Err() == nil {
			logx.BestEffortUntil(ctx, l.p.log, slog.LevelWarn, "worker connect: an expiry of the access map was not marked; the connection is ended",
				"worker_id", l.workerID, "error", err.Error())
			_ = l.sess.Close()
		}
	})
}

// nextExpiry returns the first expiry after now of a grant on the Worker of m
// or of an API key that has an entry in m.
func nextExpiry(f store.AccessMapFacts, m policymap.Map, now time.Time) (time.Time, bool) {
	nowMS := now.UnixMilli()
	var next int64
	consider := func(at int64) {
		if at > nowMS && (next == 0 || at < next) {
			next = at
		}
	}
	for _, g := range f.Grants {
		if g.TargetWorkerID == m.WorkerID && g.ExpiresAt != nil {
			consider(*g.ExpiresAt)
		}
	}
	listed := map[string]bool{}
	for _, u := range m.Users {
		for _, k := range u.Keys {
			listed[k.KeyID] = true
		}
	}
	for _, k := range f.Keys {
		if listed[k.ID] && k.ExpiresAt != 0 {
			consider(k.ExpiresAt)
		}
	}
	return time.UnixMilli(next), next != 0
}

// accessInputs are the inputs of the map of workerID from the stored facts,
// judged at now; signs tells whether a Worker signs its calls.
func accessInputs(f store.AccessMapFacts, workerID string, now time.Time, signs func(workerID string) bool) authz.AccessInputs {
	in := authz.AccessInputs{Revision: f.Revision, WorkerID: workerID, PreviewOnly: f.PreviewOnly[workerID], Now: now}
	for _, w := range f.Workers {
		in.Workers = append(in.Workers, authz.AccessWorker{ID: w.ID, Pub: w.Pub, Name: policyLabel(w.Name), OwnerID: w.OwnerID,
			SignsCalls: signs(w.ID)})
	}
	for _, u := range f.Users {
		in.Users = append(in.Users, authz.AccessUser{ID: u.ID, Name: policyLabel(u.Username),
			State: authz.UserState{Role: authz.Role(u.Role), Active: u.Active}})
	}
	for _, k := range f.Keys {
		ak := authz.AccessKey{ID: k.ID, Name: policyLabel(k.Name), OwnerID: k.OwnerID, BoundWorkerID: k.BoundWorkerID}
		for _, sc := range k.Scopes {
			ak.Scope = append(ak.Scope, ops.KeyResource{Kind: sc.Kind, UserID: sc.UserID, WorkerID: sc.WorkerID, SessionName: sc.SessionName})
		}
		for _, a := range k.Actions {
			ak.Actions = append(ak.Actions, ops.Action(a))
		}
		if k.ExpiresAt != 0 {
			at := store.FromUnixMS(k.ExpiresAt)
			ak.ExpiresAt = &at
		}
		in.Keys = append(in.Keys, ak)
	}
	for i, d := range directGrantsOf(f.Grants) {
		g := f.Grants[i]
		in.Grants = append(in.Grants, authz.AccessGrant{DirectGrant: d, SourceWorkerID: g.SourceWorkerID,
			SourceSession: g.SourceSession, Pinned: g.SourceIncarnation != ""})
	}
	for _, n := range f.Nominations {
		in.Nominations = append(in.Nominations, authz.AccessNomination{WorkerID: n.WorkerID, Session: n.SessionName,
			Bound: n.Bound, Targets: n.Targets})
	}
	for _, a := range f.Accepts {
		in.Acceptances = append(in.Acceptances, authz.AccessAcceptance{SourceWorkerID: a.SourceWorkerID, FileAcceptance: authz.FileAcceptance{
			ID: store.AcceptanceID(a.TargetWorkerID, a.SourceWorkerID), TargetWorkerID: a.TargetWorkerID, Sessions: a.Sessions,
			FilesPull: a.FilesPull != nil && *a.FilesPull, FilesPush: a.FilesPush != nil && *a.FilesPush,
			AppsInstall:    a.AppsInstall != nil && *a.AppsInstall,
			FilesPullBound: a.FilesPullBound, FilesPushBound: a.FilesPushBound, AppsInstallBound: a.AppsInstallBound,
		}})
	}
	return in
}

// policyLabel is a name as the map carries it: valid UTF-8 of at most
// proto.MaxPolicyLabelLen bytes. Names are labels for the views; no decision
// reads them, so a longer one is cut rather than refused.
func policyLabel(s string) string {
	s = strings.ToValidUTF8(s, "�")
	for len(s) > proto.MaxPolicyLabelLen {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}

// AccessMapInputs are the inputs of the access map of workerID from the
// stored facts, judged at now, as the policy push builds them, with every
// Worker counted as one that does not sign its calls (the longer encoding).
// The conversion of v0.34.0 builds the map of every Worker with them before
// it commits, to prove that it fits.
func AccessMapInputs(f store.AccessMapFacts, workerID string, now time.Time) authz.AccessInputs {
	return accessInputs(f, workerID, now, func(string) bool { return false })
}
