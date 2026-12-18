package server

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/desktop/rdpclient"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

const (
	rdpMaxSessions = 8
	rdpReviewTime  = 5 * time.Minute
)

type rdpHandshake struct {
	owner  rdpOwner
	pin    store.RDPPin
	cancel context.CancelFunc
}

type rdpChallenge struct {
	// savedID and savedRevision bind a review of a saved desktop to its
	// definition generation; empty for an unsaved desktop.
	savedID, savedRevision string
	owner                  rdpOwner
	before                 store.RDPPin
	peer                   ops.RDPPeer
	route                  string
	expires                time.Time
}

// A destination is a host and TCP port, never a URL, a proxy or command.
// Normalize before indexing trust. Resolve just once per inspection. Both
// the TLS preview and the authenticated connection dial that numeric route.
func rdpEndpoint(raw string) (string, error) {
	bad := proto.NewError(proto.CodeInvalidArgument, "Enter a hostname or IP address and an optional port, for example desktop.example.org:3389.")
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 262 || strings.ContainsAny(s, "/@\\?#%\r\n\t ") {
		return "", bad
	}
	host, port := s, "3389"
	if ip, err := netip.ParseAddr(s); err == nil {
		host = ip.Unmap().String()
	} else if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		ip, err := netip.ParseAddr(s[1 : len(s)-1])
		if err != nil || !ip.Is6() {
			return "", bad
		}
		host = ip.String()
	} else if strings.Contains(s, ":") {
		var err error
		host, port, err = net.SplitHostPort(s)
		if err != nil || host == "" {
			return "", bad
		}
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return "", bad
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !rdpUsableAddress(ip) {
			return "", bad
		}
		host = ip.Unmap().String()
	} else {
		host = strings.TrimSuffix(strings.ToLower(host), ".")
		if host == "" || len(host) > 253 || strings.HasPrefix(s, "[") {
			return "", bad
		}
		for _, label := range strings.Split(host, ".") {
			if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return "", bad
			}
			for _, r := range label {
				if r != '-' && (r < '0' || r > '9') && (r < 'a' || r > 'z') {
					return "", bad
				}
			}
		}
	}
	return net.JoinHostPort(host, strconv.Itoa(int(n))), nil
}

func rdpUsableAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.Zone() == "" && (ip.IsGlobalUnicast() || ip.IsLoopback())
}

func rdpRoute(ctx context.Context, address string) (string, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", rdpError("input_invalid")
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return "", rdpError("unavailable")
	}
	for _, ip := range ips {
		if rdpUsableAddress(ip) {
			return net.JoinHostPort(ip.Unmap().String(), port), nil
		}
	}
	return "", rdpError("unavailable")
}

func (s *rdpBroker) manage(ctx context.Context, o rdpOwner, x ops.RDPManageArgs) (ops.RDPManageResult, error) {
	var empty ops.RDPManageResult
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	defer func() { stop(); cancel() }()
	if !s.active(ctx, o) {
		return empty, rdpDenied()
	}
	switch x.Action {
	case "inspect", "connect", "forget":
		if x.DesktopWorkerID != "" {
			row, err := s.savedRow(ctx, o, x.DesktopWorkerID)
			if err != nil {
				return empty, err
			}
			if x.Action == "inspect" {
				x.Address = row.Address
			}
		}
		addr, err := rdpEndpoint(x.Address)
		if err != nil {
			return empty, err
		}
		x.Address = addr
		switch x.Action {
		case "inspect":
			res, err := s.preview(ctx, o, addr)
			s.noteAttempt(x.DesktopWorkerID, res.State, err)
			if err == nil && x.DesktopWorkerID != "" {
				if err := s.bindReview(ctx, o, x.DesktopWorkerID, res.Peer.Challenge); err != nil {
					return ops.RDPManageResult{}, err
				}
			}
			return res, err
		case "connect":
			res, err := s.open(ctx, o, x)
			s.noteAttempt(x.DesktopWorkerID, "", err)
			return res, err
		default:
			return s.forget(ctx, o, x)
		}
	case "save":
		return s.save(ctx, o, x)
	case "pause", "delete":
		return s.lifecycle(ctx, o, x)
	case "grant":
		return s.grant(ctx, o, x)
	case "disconnect", "share":
		actor := rdpActor{owner: o}
		d, g, err := s.resolve(ctx, actor, x.DesktopID)
		if err != nil {
			return empty, err
		}
		if x.Action == "disconnect" {
			if d.saved != nil {
				// A saved desktop's lease belongs to its definition:
				// disconnecting it pauses the desktop Worker.
				if _, err := s.lifecycleOf(ctx, o, ops.RDPManageArgs{Action: "pause", DesktopWorkerID: d.saved.id}, d); err != nil {
					return empty, err
				}
				return ops.RDPManageResult{State: "disconnected"}, nil
			}
			s.retire(d)
			return ops.RDPManageResult{State: "disconnected"}, nil
		}
		if d.saved != nil {
			// Durable desktop access replaces live shares on a saved desktop.
			return empty, proto.NewError(proto.CodeConflict, "Change access to a saved desktop with its Worker access form.")
		}
		if err := s.share(ctx, d, x); err != nil {
			return empty, err
		}
		view := d.describe(g)
		return ops.RDPManageResult{State: "shared", Desktop: &view}, nil
	}
	return empty, rdpError("input_invalid")
}

func (s *rdpBroker) expireChallenges() {
	now := s.now()
	for id, c := range s.challenges {
		if !c.expires.After(now) {
			delete(s.challenges, id)
		}
	}
}

func (s *rdpBroker) preview(ctx context.Context, o rdpOwner, addr string) (ops.RDPManageResult, error) {
	var empty ops.RDPManageResult
	select {
	case s.inspections <- struct{}{}:
		defer func() { <-s.inspections }()
	default:
		return empty, rdpError("busy")
	}
	ctx, cancel := context.WithTimeout(ctx, 13*time.Second)
	defer cancel()
	route, err := rdpRoute(ctx, addr)
	if err != nil {
		return empty, err
	}
	peer, err := s.inspect(ctx, addr, route)
	if err != nil {
		return empty, rdpFailure(err)
	}
	if !s.active(ctx, o) {
		return empty, rdpDenied()
	}
	prior, err := s.db.RDPPin(ctx, o.user, addr)
	if err != nil {
		return empty, rdpFailure(err)
	}
	if prior.Security == "nla" && peer.Security != "nla" {
		return empty, proto.NewError(proto.CodeConflict, "The saved desktop required network-level authentication. Check the server's security settings.")
	}
	p := ops.RDPPeer{NameMismatch: peer.NameMismatch, SelfSigned: peer.SelfSigned, Address: addr, Subject: peer.Subject, Issuer: peer.Issuer, Fingerprint: peer.Fingerprint, Previous: prior.Fingerprint,
		Security: peer.Security, NotBefore: peer.NotBefore, NotAfter: peer.NotAfter, Verified: peer.Verified, Problem: peer.Problem,
		Challenge: ops.NewUUIDv7(), Pinned: prior.Fingerprint != "" && prior.Fingerprint == peer.Fingerprint}
	state := "ready"
	if !p.Pinned {
		switch {
		case prior.Fingerprint != "":
			state = "certificate_changed"
		case !peer.Verified:
			state = "trust_required"
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireChallenges()
	if len(s.challenges) >= 128 {
		return empty, rdpError("busy")
	}
	s.challenges[p.Challenge] = rdpChallenge{owner: o, before: prior, peer: p, route: route, expires: s.now().Add(rdpReviewTime)}
	return ops.RDPManageResult{State: state, Peer: &p}, nil
}

// bindReview ties a review to the saved desktop's current definition
// generation: a pause, delete or edit after it makes the review stale.
func (s *rdpBroker) bindReview(ctx context.Context, o rdpOwner, id, challenge string) error {
	row, err := s.savedRow(ctx, o, id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.challenges[challenge]
	if !ok {
		return rdpError("challenge_expired")
	}
	c.savedID, c.savedRevision = row.ID, row.Revision
	s.challenges[challenge] = c
	return nil
}

func (s *rdpBroker) take(o rdpOwner, a ops.RDPManageArgs) (rdpChallenge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireChallenges()
	c, ok := s.challenges[a.Challenge]
	if !ok || c.owner != o || c.peer.Address != a.Address || c.peer.Fingerprint != a.Fingerprint || c.savedID != a.DesktopWorkerID {
		return rdpChallenge{}, rdpError("challenge_expired")
	}
	if !c.peer.Pinned && (c.before.Fingerprint != "" || !c.peer.Verified) && !a.Confirm {
		return rdpChallenge{}, rdpError("trust_required")
	}
	total := len(s.desktops)
	for _, n := range s.opening {
		total += n
	}
	if total >= rdpMaxSessions {
		return rdpChallenge{}, rdpError("busy")
	}
	delete(s.challenges, a.Challenge)
	s.opening[o]++
	return c, nil
}

func (s *rdpBroker) pin(ctx context.Context, o rdpOwner, before, after store.RDPPin) (store.RDPPin, error) {
	return s.pinIf(ctx, o, before, after, nil)
}

// pinIf is pin; guard, when set, is checked under the lifecycle fence right
// before the trust change (an opening that a pause or delete withdrew changes
// no trust).
func (s *rdpBroker) pinIf(ctx context.Context, o rdpOwner, before, after store.RDPPin, guard func() bool) (store.RDPPin, error) {
	action := "rdp.trust"
	if after.Fingerprint == "" {
		action = "rdp.untrust"
	}
	// The trust change and the collection of the leases it ends are one
	// step of the lifecycle fence: a live save or a sign-in that publishes
	// after it sees the new pin, one before it is collected here.
	s.life.Lock()
	if guard != nil && !guard() {
		s.life.Unlock()
		return store.RDPPin{}, rdpDenied()
	}
	pin, err := s.db.ChangeRDPPin(ctx, o.user, o.session, before, after, func(tx store.Execer) error {
		return s.audit.RecordTx(ctx, tx, audit.Event{Actor: o.user, Action: action, Target: ops.UsageID("rdp-server", o.user, before.Address), Outcome: "success"})
	})
	if err != nil {
		s.life.Unlock()
		return store.RDPPin{}, rdpFailure(err)
	}
	var ended []*rdpLease
	if before.Revision != pin.Revision {
		for _, d := range s.entries() {
			if d.ownerUser() == o.user && d.address == before.Address && d.pinRevision != pin.Revision {
				ended = append(ended, d)
			}
		}
	}
	s.life.Unlock()
	if before.Revision != pin.Revision {
		for _, h := range s.handshakes {
			if h.owner.user == o.user && h.pin.Address == before.Address && h.pin.Revision != pin.Revision {
				h.cancel()
			}
		}
		// Invalidate older challenges and live sessions independently of
		// which browser of this owner made the new trust decision.
		s.mu.Lock()
		for id, c := range s.challenges {
			if c.owner.user == o.user && c.peer.Address == before.Address && c.before.Revision != pin.Revision {
				delete(s.challenges, id)
			}
		}
		s.mu.Unlock()
		for _, d := range ended {
			s.retire(d)
		}
	}
	return pin, nil
}

func (s *rdpBroker) forget(ctx context.Context, o rdpOwner, a ops.RDPManageArgs) (ops.RDPManageResult, error) {
	s.trust.Lock()
	defer s.trust.Unlock()
	prior, err := s.db.RDPPin(ctx, o.user, a.Address)
	if err != nil {
		return ops.RDPManageResult{}, rdpFailure(err)
	}
	if prior.Fingerprint != a.Fingerprint {
		return ops.RDPManageResult{}, rdpError("certificate_changed")
	}
	if _, err := s.pin(ctx, o, prior, store.RDPPin{Address: a.Address}); err != nil {
		return ops.RDPManageResult{}, err
	}
	return ops.RDPManageResult{State: "forgotten"}, nil
}

func rdpLogin(a ops.RDPManageArgs) (domain, user string, err error) {
	domain, user = strings.TrimSpace(a.Domain), strings.TrimSpace(a.Username)
	if name, account, ok := strings.Cut(user, "\\"); ok {
		if domain != "" || name == "" || account == "" || strings.Contains(account, "\\") {
			return "", "", rdpError("input_invalid")
		}
		domain, user = name, account
	}
	if strings.Contains(domain, "\\") {
		return "", "", rdpError("input_invalid")
	}
	return domain, user, nil
}

func (s *rdpBroker) open(ctx context.Context, o rdpOwner, a ops.RDPManageArgs) (ops.RDPManageResult, error) {
	var empty ops.RDPManageResult
	var saved *rdpSaved
	if a.DesktopWorkerID != "" {
		// A saved desktop signs in with its saved login, at its saved
		// address, under the definition revision and owner authority read
		// now. Both are rechecked before the password is released and
		// before the lease is published.
		row, err := s.savedRow(ctx, o, a.DesktopWorkerID)
		if err != nil {
			return empty, err
		}
		if row.Address != a.Address {
			return empty, rdpError("challenge_expired")
		}
		a.Username, a.Domain, a.Width, a.Height = row.Username, row.Domain, row.Width, row.Height
		saved = &rdpSaved{id: row.ID, name: row.Name, owner: row.OwnerID, revision: row.Revision, authority: row.Authority}
	}
	domain, user, err := rdpLogin(a)
	if err != nil {
		return empty, err
	}
	c, err := s.take(o, a)
	if err != nil {
		return empty, err
	}
	if saved != nil && c.savedRevision != saved.revision {
		s.mu.Lock()
		s.opening[o]--
		if s.opening[o] == 0 {
			delete(s.opening, o)
		}
		s.mu.Unlock()
		return empty, rdpError("challenge_expired")
	}
	defer func() {
		s.mu.Lock()
		s.opening[o]--
		if s.opening[o] == 0 {
			delete(s.opening, o)
		}
		s.mu.Unlock()
	}()
	id := ops.NewUUIDv7()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var slot *rdpSlot
	savedCurrent := func() bool {
		if saved == nil {
			return true
		}
		ok, err := s.db.RDPDesktopCurrent(ctx, saved.id, saved.revision, saved.authority)
		return err == nil && ok
	}
	ownSlot := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return saved == nil || s.slots[saved.id] == slot
	}
	if saved != nil {
		// One cancellable opening attempt per saved desktop, installed
		// under the lifecycle fence while the definition is current: a
		// pause or delete either sees and cancels it or came first and
		// refuses it here.
		s.life.Lock()
		current := savedCurrent()
		s.mu.Lock()
		_, busy := s.slots[saved.id]
		if current && !busy {
			slot = &rdpSlot{cancel: cancel}
			s.slots[saved.id] = slot
		}
		s.mu.Unlock()
		s.life.Unlock()
		if busy {
			return empty, rdpError("busy")
		}
		if !current {
			return empty, rdpDenied()
		}
		defer func() {
			s.mu.Lock()
			if s.slots[saved.id] == slot {
				delete(s.slots, saved.id)
			}
			s.mu.Unlock()
		}()
	}
	s.trust.Lock()
	// The trust change happens only while this opening is still the
	// desktop's current one (checked under the fence).
	pin, err := s.pinIf(ctx, o, c.before, store.RDPPin{Address: a.Address, Fingerprint: c.peer.Fingerprint, Security: c.peer.Security},
		func() bool { return ctx.Err() == nil && ownSlot() && savedCurrent() })
	if err == nil {
		s.handshakes[id] = rdpHandshake{owner: o, pin: pin, cancel: cancel}
	}
	s.trust.Unlock()
	if err != nil {
		return empty, err
	}
	defer func() {
		s.trust.Lock()
		delete(s.handshakes, id)
		s.trust.Unlock()
	}()
	if a.Width == 0 {
		a.Width, a.Height = 1440, 900
	}
	if !s.active(ctx, o) {
		return empty, rdpDenied()
	}
	// This is the authorization point for using the password. The child
	// requests it only after checking the actual authenticated socket. A
	// committed withdrawal cancels any earlier, uncommitted handshake.
	password := a.Password
	a.Password = ""
	release := func() (string, error) {
		s.trust.Lock()
		defer s.trust.Unlock()
		current, err := s.db.RDPPin(ctx, o.user, pin.Address)
		if err != nil || pin != current || !s.active(ctx, o) || password == "" || !savedCurrent() {
			return "", store.ErrRDPAccess
		}
		value := password
		password = ""
		return value, nil
	}
	proc, err := s.connect(ctx, id, rdpclient.Config{Address: a.Address, DialAddress: c.route, Username: user, Domain: domain, PasswordPrompt: release, Fingerprint: pin.Fingerprint,
		Width: a.Width, Height: a.Height, RequireNLA: pin.Security == "nla"})
	if err != nil {
		return empty, rdpFailure(err)
	}
	s.trust.Lock()
	defer s.trust.Unlock()
	current, err := s.db.RDPPin(ctx, o.user, a.Address)
	if err != nil || pin != current || !s.active(ctx, o) {
		proc.Close()
		return empty, rdpError("certificate_changed")
	}
	// The final publication is ordered with every withdrawal: under the
	// lifecycle fence the exact opening slot, the definition revision and
	// owner authority, the certificate pin and the owner session must all
	// still be the ones this opening started with.
	s.life.Lock()
	if !ownSlot() || !savedCurrent() || ctx.Err() != nil {
		// Paused, deleted or its owner's authority ended while opening.
		s.life.Unlock()
		proc.Close()
		return empty, rdpDenied()
	}
	if s.hookPublish != nil {
		s.hookPublish()
	}
	d := &rdpLease{id: id, procID: id, owner: o, saved: saved, address: a.Address, pinRevision: pin.Revision, connected: s.now().UnixMilli(), process: proc,
		login:  rdpLoginMeta{username: user, domain: domain, width: a.Width, height: a.Height},
		shares: map[string]rdpGrant{}, lane: make(chan struct{}, 1), receipts: map[string]rdpReceipt{}}
	var replaced []*rdpLease
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		s.life.Unlock()
		proc.Close()
		return empty, rdpError("disconnected")
	}
	if saved != nil {
		// A new sign-in replaces the saved desktop's previous lease in one
		// step: the old lease closes and leaves the list as the new one is
		// published, so no call can be admitted on both. Its grants are
		// durable and apply to the new lease at once.
		for _, old := range s.desktops {
			if old.saved != nil && old.saved.id == saved.id {
				replaced = append(replaced, old)
			}
		}
		for _, old := range replaced {
			old.mu.Lock()
			old.closed = true
			clear(old.shares)
			old.mu.Unlock()
			delete(s.desktops, old.id)
			s.displaced[old] = true
		}
		delete(s.status, saved.id)
	}
	s.desktops[id] = d
	s.mu.Unlock()
	s.life.Unlock()
	for _, old := range replaced {
		s.closeDisplaced(old)
	}
	go func() {
		select {
		case <-proc.Done():
			s.retire(d)
		case <-s.ctx.Done():
		}
	}()
	view := d.describe(rdpGrant{actor: rdpActor{owner: o}, control: true, clipRead: true, clipWrite: true, lease: d.id})
	return ops.RDPManageResult{State: "connected", Desktop: &view}, nil
}

func (s *rdpBroker) share(ctx context.Context, d *rdpLease, a ops.RDPManageArgs) error {
	var g rdpGrant
	if a.Access != "remove" {
		w, err := s.db.RDPWorker(ctx, a.WorkerID)
		if errors.Is(err, store.ErrRDPAccess) {
			return rdpDenied()
		}
		if err != nil {
			return rdpFailure(err)
		}
		// A live share keeps its single clipboard choice: read, and write
		// together with control.
		g = rdpGrant{actor: rdpActor{worker: a.WorkerID, enrollment: w}, control: a.Access == "control", clipRead: a.Clipboard,
			clipWrite: a.Clipboard && a.Access == "control", revision: ops.NewUUIDv7(), lease: d.id}
	}
	defer s.checkDrag(d)
	// Release the source barrier before awaiting an in-flight local drag.
	d.offers.Lock()
	defer d.offers.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return rdpError("disconnected")
	}
	if a.Access == "remove" {
		delete(d.shares, a.WorkerID)
	} else {
		if _, exists := d.shares[a.WorkerID]; !exists && len(d.shares) >= 64 {
			return rdpError("busy")
		}
		d.shares[a.WorkerID] = g
	}
	return nil
}
