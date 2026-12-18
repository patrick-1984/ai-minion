package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/desktop"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Saved desktops: Hub-hosted desktop Workers. The definition (address, login
// name, domain, size) is stored; the password never is. A lease of a saved
// desktop belongs to the desktop, not to the browser that signed it in, and
// lives while the definition revision and the owner's authority generation
// are unchanged (rdpBroker.current). Grants are durable rows evaluated on
// every call (rdpBroker.allowedSaved).

func rdpSavedMissing() error {
	return proto.NewError(proto.CodeNotFound, "The saved desktop is not available.")
}

func rdpSavedFailure(err error) error {
	switch {
	case errors.Is(err, store.ErrRDPDesktopSaveConflict):
		return proto.NewError(proto.CodeConflict, "This save request already saved another desktop. Save again.")
	case errors.Is(err, store.ErrRDPDesktopSource):
		return proto.NewError(proto.CodeInvalidArgument, "Choose an approved Worker that is not a saved desktop.")
	case errors.Is(err, store.ErrRDPDesktopSourceChanged):
		e := proto.NewError(proto.CodeConflict, "This Worker changed since you chose it (reassigned, re-enrolled or disabled). Choose it again.")
		e.Details, _ = json.Marshal(map[string]string{"reason": "source_changed"})
		return e
	case errors.Is(err, store.ErrRDPAccess):
		return rdpDenied()
	}
	return rdpFailure(err)
}

// savedRow reads a saved desktop of the owner user; the same answer for a
// missing desktop and one of another owner.
func (s *rdpBroker) savedRow(ctx context.Context, o rdpOwner, id string) (store.RDPDesktop, error) {
	d, err := s.db.RDPDesktopByID(ctx, id)
	if err != nil || d.OwnerID != o.user {
		return store.RDPDesktop{}, rdpSavedMissing()
	}
	return d, nil
}

// leasesOf returns the current lease of the saved desktop id and the leases
// a sign-in displaced that are still draining.
func (s *rdpBroker) leasesOf(id string) []*rdpLease {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*rdpLease
	for _, d := range s.desktops {
		if d.saved != nil && d.saved.id == id {
			out = append(out, d)
		}
	}
	for d := range s.displaced {
		if d.saved != nil && d.saved.id == id {
			out = append(out, d)
		}
	}
	return out
}

// closeDisplaced ends a lease that a sign-in replaced. It was closed (no
// call admits on it) and left the desktop list in the same step as its
// successor was published; here its admitted transfers drain and its child
// ends.
func (s *rdpBroker) closeDisplaced(d *rdpLease) {
	d.offers.Lock()
	//nolint:staticcheck // An empty critical section drains admitted transfers.
	d.offers.Unlock()
	d.process.Close()
	s.mu.Lock()
	delete(s.displaced, d)
	s.mu.Unlock()
}

// savedLease returns the live lease of the saved desktop id, if any.
func (s *rdpBroker) savedLease(id string) *rdpLease {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.desktops {
		if d.saved != nil && d.saved.id == id {
			return d
		}
	}
	return nil
}

func (s *rdpBroker) setStatus(id, state string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state == "" {
		delete(s.status, id)
	} else {
		s.status[id] = state
	}
}

// state is the readiness of a saved desktop in this Hub run.
func (s *rdpBroker) state(id string) string {
	if d := s.savedLease(id); d != nil {
		select {
		case <-d.process.Done():
		default:
			return ops.RDPDesktopOnline
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.status[id]; v != "" {
		return v
	}
	return ops.RDPDesktopSignInNeeded
}

// noteAttempt records the readiness a failed or reviewed attempt implies.
func (s *rdpBroker) noteAttempt(id, state string, err error) {
	if id == "" {
		return
	}
	if err != nil {
		var failure desktop.Failure
		reason := ""
		if errors.As(err, &failure) {
			reason = string(failure)
		} else if e, ok := err.(*proto.Error); ok && len(e.Details) > 0 {
			reason = string(e.Details)
		}
		switch {
		case strings.Contains(reason, "unavailable"), strings.Contains(reason, "timeout"), errors.Is(err, context.DeadlineExceeded):
			s.setStatus(id, ops.RDPDesktopUnreachable)
		case strings.Contains(reason, "certificate_changed"), strings.Contains(reason, "trust_required"):
			s.setStatus(id, ops.RDPDesktopReviewCertificate)
		case strings.Contains(reason, "authentication_failed"):
			s.setStatus(id, ops.RDPDesktopSignInNeeded)
		}
		return
	}
	switch state {
	case "trust_required", "certificate_changed":
		s.setStatus(id, ops.RDPDesktopReviewCertificate)
	case "ready":
		s.setStatus(id, ops.RDPDesktopSignInNeeded)
	}
}

func (s *rdpBroker) savedView(ctx context.Context, d store.RDPDesktop) (ops.RDPSavedDesktop, error) {
	v := ops.RDPSavedDesktop{WorkerID: d.ID, WorkerName: d.Name, Address: d.Address, Username: d.Username, Domain: d.Domain,
		Width: d.Width, Height: d.Height, State: s.state(d.ID)}
	if lease := s.savedLease(d.ID); lease != nil && v.State == ops.RDPDesktopOnline {
		v.DesktopID = lease.id
	}
	grants, err := s.db.RDPDesktopGrants(ctx, d.ID)
	if err != nil {
		return v, err
	}
	for _, g := range grants {
		row := ops.RDPDesktopGrant{WorkerID: g.SourceWorkerID, Access: g.Access, ClipboardRead: g.ClipboardRead, ClipboardWrite: g.ClipboardWrite}
		if current, err := s.db.CurrentRDPDesktopGrant(ctx, d.ID, g.SourceWorkerID); err == nil && current.ID == g.ID {
			row.Current = true
		}
		v.Grants = append(v.Grants, row)
	}
	return v, nil
}

func (s *rdpBroker) savedList(ctx context.Context, o rdpOwner) ([]ops.RDPSavedDesktop, error) {
	rows, err := s.db.RDPDesktops(ctx, o.user)
	if err != nil {
		return nil, err
	}
	out := []ops.RDPSavedDesktop{}
	for _, d := range rows {
		v, err := s.savedView(ctx, d)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *rdpBroker) recordTx(ctx context.Context, o rdpOwner, action, target, grant, detail string) func(store.Execer) error {
	return func(tx store.Execer) error {
		return s.audit.RecordTx(ctx, tx, audit.Event{Actor: o.user, Action: action, Target: target, GrantID: grant, Detail: detail, Outcome: "success"})
	}
}

// save stores a desktop definition as a desktop Worker: from the New
// connection form (address and login) or from a live desktop of this
// browser (desktop_id), which then belongs to the saved desktop.
func (s *rdpBroker) save(ctx context.Context, o rdpOwner, x ops.RDPManageArgs) (ops.RDPManageResult, error) {
	var empty ops.RDPManageResult
	if x.DesktopID != "" {
		return s.saveLive(ctx, o, x)
	}
	addr, err := rdpEndpoint(x.Address)
	if err != nil {
		return empty, err
	}
	domain, user, err := rdpLogin(x)
	if err != nil {
		return empty, err
	}
	def := store.RDPDesktop{Address: addr, Username: user, Domain: domain, Width: x.Width, Height: x.Height}
	if def.Width == 0 {
		def.Width, def.Height = 1440, 900
	}
	row, _, err := s.db.SaveRDPDesktop(ctx, o.user, o.session, x.SaveKey, "", def, s.saveRecord(ctx, o))
	if err != nil {
		return empty, rdpSavedFailure(err)
	}
	v, err := s.savedView(ctx, row)
	if err != nil {
		return empty, rdpFailure(err)
	}
	return ops.RDPManageResult{State: "saved", Saved: &v}, nil
}

func (s *rdpBroker) saveRecord(ctx context.Context, o rdpOwner) func(store.Execer, store.RDPDesktop) error {
	return func(tx store.Execer, d store.RDPDesktop) error {
		return s.recordTx(ctx, o, "rdp.save", d.ID, "", "")(tx)
	}
}

// saveLive saves a live desktop of this browser. The definition commits only
// together with the transfer of the live lease (see transfer): a save that
// cannot take the desktop over commits nothing and can be retried with the
// same key. A retry after a lost answer finds the committed desktop Worker by
// its key and answers as the first request did.
func (s *rdpBroker) saveLive(ctx context.Context, o rdpOwner, x ops.RDPManageArgs) (ops.RDPManageResult, error) {
	var empty ops.RDPManageResult
	// A repeat is resolved under the promotion fence: the key's receipt
	// names the live desktop it was taken from, and only that one.
	s.life.Lock()
	prior, lease, err := s.db.RDPDesktopBySaveKey(ctx, o.user, x.SaveKey)
	var current *rdpLease
	if err == nil {
		current = s.savedLease(prior.ID)
	}
	s.life.Unlock()
	switch {
	case err == nil && lease != x.DesktopID:
		return empty, rdpSavedFailure(store.ErrRDPDesktopSaveConflict)
	case err == nil:
		v, err := s.savedView(ctx, prior)
		if err != nil {
			return empty, rdpFailure(err)
		}
		result := ops.RDPManageResult{State: "saved", Saved: &v}
		if current != nil {
			view := current.describe(rdpGrant{actor: rdpActor{owner: o}, control: true, clipRead: true, clipWrite: true, lease: current.id})
			result.Desktop = &view
		}
		return result, nil
	case !errors.Is(err, store.ErrRDPAccess):
		return empty, rdpSavedFailure(err)
	}
	d, _, err := s.resolve(ctx, rdpActor{owner: o}, x.DesktopID)
	if err != nil {
		return empty, err
	}
	if d.saved != nil {
		return empty, proto.NewError(proto.CodeConflict, "This desktop is already saved as a Worker.")
	}
	if d.login.username == "" {
		return empty, rdpSavedMissing()
	}
	def := store.RDPDesktop{Address: d.address, Username: d.login.username, Domain: d.login.domain, Width: d.login.width, Height: d.login.height}
	n, row, err := s.transfer(ctx, o, d, x.SaveKey, def)
	if err != nil {
		return empty, err
	}
	go func() {
		select {
		case <-n.process.Done():
			s.retire(n)
		case <-s.ctx.Done():
		}
	}()
	view := n.describe(rdpGrant{actor: rdpActor{owner: o}, control: true, clipRead: true, clipWrite: true, lease: n.id})
	v, err := s.savedView(ctx, row)
	if err != nil {
		return empty, rdpFailure(err)
	}
	return ops.RDPManageResult{State: "saved", Saved: &v, Desktop: &view}, nil
}

// transfer gives a live unsaved desktop to a new saved desktop Worker. It
// takes the old lease's clipboard barrier and effect lane first (an admitted
// effect finishes, later ones wait), releases a held drag, and then, under
// the lifecycle fence, checks the lease, its certificate pin and the owner's
// session, commits the definition and installs the new lease in one step.
// The old lease closes; its ad-hoc shares and receipts end with it. The new
// lease has a fresh public ID, a fresh lane and empty receipts on the same
// desktop child, which keeps its private ID. When any step fails nothing is
// committed and the old lease stays (or, after an uncertain drag release, is
// retired).
func (s *rdpBroker) transfer(ctx context.Context, o rdpOwner, d *rdpLease, key string, def store.RDPDesktop) (*rdpLease, store.RDPDesktop, error) {
	n, row, retire, err := s.swap(ctx, o, d, key, def)
	if retire {
		s.retire(d)
	}
	return n, row, err
}

func (s *rdpBroker) swap(ctx context.Context, o rdpOwner, d *rdpLease, key string, def store.RDPDesktop) (*rdpLease, store.RDPDesktop, bool, error) {
	var none store.RDPDesktop
	busy := rdpError("busy")
	d.offers.Lock()
	defer d.offers.Unlock()
	wait := time.NewTimer(s.promoteWait)
	defer wait.Stop()
	select {
	case d.lane <- struct{}{}:
	case <-wait.C:
		return nil, none, false, busy
	case <-d.process.Done():
		return nil, none, false, rdpError("disconnected")
	case <-ctx.Done():
		return nil, none, false, rdpError("timeout")
	}
	defer func() { <-d.lane }()
	if drag := d.drag; drag != nil {
		drag.timer.Stop()
		d.drag = nil
		dctx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
		delivered := d.process.Input(dctx, drag.release).Outcome == ops.OutcomeDelivered
		cancel()
		if !delivered {
			return nil, none, true, rdpError("disconnected")
		}
	}
	s.life.Lock()
	defer s.life.Unlock()
	pin, err := s.db.RDPPin(ctx, o.user, d.address)
	if err != nil || pin.Revision != d.pinRevision || !s.active(ctx, o) {
		return nil, none, false, rdpError("certificate_changed")
	}
	s.mu.Lock()
	live := s.desktops[d.id] == d && s.ctx.Err() == nil
	s.mu.Unlock()
	d.mu.Lock()
	live = live && !d.closed
	d.mu.Unlock()
	if !live {
		return nil, none, false, rdpError("disconnected")
	}
	row, created, err := s.db.SaveRDPDesktop(ctx, o.user, o.session, key, d.id, def, s.saveRecord(ctx, o))
	if err != nil {
		return nil, none, false, rdpSavedFailure(err)
	}
	if !created {
		// Another request with this key already transferred this lease.
		return nil, none, false, rdpSavedFailure(store.ErrRDPDesktopSaveConflict)
	}
	if s.hookPromote != nil {
		s.hookPromote()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d.mu.Lock()
	d.closed = true
	clear(d.shares)
	d.mu.Unlock()
	n := &rdpLease{id: ops.NewUUIDv7(), procID: d.procID, address: d.address, pinRevision: d.pinRevision, owner: d.owner, login: d.login,
		saved:     &rdpSaved{id: row.ID, name: row.Name, owner: row.OwnerID, revision: row.Revision, authority: row.Authority},
		connected: d.connected, process: d.process, shares: map[string]rdpGrant{}, lane: make(chan struct{}, 1), receipts: map[string]rdpReceipt{}}
	delete(s.desktops, d.id)
	s.desktops[n.id] = n
	delete(s.status, row.ID)
	return n, row, false, nil
}

// lifecycle pauses or deletes a saved desktop. Under the lifecycle fence the
// change commits (owner session, owner and revision checked in its
// transaction), the opening attempt is canceled and the live leases are
// collected; a publication or promotion either finished before (and is
// collected) or meets the committed change. The leases retire after the
// fence.
func (s *rdpBroker) lifecycle(ctx context.Context, o rdpOwner, x ops.RDPManageArgs) (ops.RDPManageResult, error) {
	return s.lifecycleOf(ctx, o, x, nil)
}

// lifecycleOf is lifecycle; with expect set (a disconnect of a live desktop)
// it changes the desktop only while expect is still its current lease, so a
// disconnect of a replaced lease cannot pause its successor.
func (s *rdpBroker) lifecycleOf(ctx context.Context, o rdpOwner, x ops.RDPManageArgs, expect *rdpLease) (ops.RDPManageResult, error) {
	remove := x.Action == "delete"
	s.life.Lock()
	if expect != nil && s.savedLease(x.DesktopWorkerID) != expect {
		s.life.Unlock()
		return ops.RDPManageResult{}, proto.NewError(proto.CodeNotFound, "The desktop is no longer available.")
	}
	row, err := s.db.ChangeRDPDesktop(ctx, o.user, o.session, x.DesktopWorkerID, remove, func(tx store.Execer, d store.RDPDesktop) error {
		return s.recordTx(ctx, o, "rdp."+x.Action, d.ID, "", "")(tx)
	})
	var leases []*rdpLease
	if err == nil {
		leases = s.withdraw(row.ID, remove)
	}
	s.life.Unlock()
	for _, d := range leases {
		s.retire(d)
	}
	if err != nil {
		if errors.Is(err, store.ErrRDPAccess) {
			if s.active(ctx, o) {
				return ops.RDPManageResult{}, rdpSavedMissing()
			}
		}
		return ops.RDPManageResult{}, rdpSavedFailure(err)
	}
	if remove {
		return ops.RDPManageResult{State: "deleted"}, nil
	}
	v, err := s.savedView(ctx, row)
	if err != nil {
		return ops.RDPManageResult{}, rdpFailure(err)
	}
	return ops.RDPManageResult{State: "paused", Saved: &v}, nil
}

// withdraw cancels the opening attempt of a saved desktop whose definition
// changed or was deleted and returns its leases to retire. The caller holds
// the lifecycle fence.
func (s *rdpBroker) withdraw(id string, removed bool) []*rdpLease {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slot := s.slots[id]; slot != nil {
		slot.cancel()
	}
	if removed {
		delete(s.status, id)
	} else {
		s.status[id] = ops.RDPDesktopOffline
	}
	var out []*rdpLease
	for _, d := range s.desktops {
		if d.saved != nil && d.saved.id == id {
			out = append(out, d)
		}
	}
	return out
}

// grant changes the durable access of one Worker to a saved desktop. After
// the change commits, an admitted clipboard transfer from this desktop and an
// admitted effect on it finish before grant returns; everything later is
// decided on the new grant.
func (s *rdpBroker) grant(ctx context.Context, o rdpOwner, x ops.RDPManageArgs) (ops.RDPManageResult, error) {
	action := "rdp.grant"
	if x.Access == "remove" {
		action = "rdp.revoke"
	}
	g, err := s.db.SetRDPDesktopGrant(ctx, o.user, o.session, x.DesktopWorkerID, x.WorkerID, x.WorkerEpoch, x.Access, x.ClipboardRead, x.ClipboardWrite,
		func(tx store.Execer, g store.RDPDesktopGrant) error {
			detail := fmt.Sprintf("source=%s access=%s clipboard_read=%t clipboard_write=%t", g.SourceWorkerID, x.Access, g.ClipboardRead, g.ClipboardWrite)
			return s.recordTx(ctx, o, action, g.DesktopID, g.ID, detail)(tx)
		})
	if err != nil {
		return ops.RDPManageResult{}, rdpSavedFailure(err)
	}
	// Drain every lease of the desktop, also one a sign-in just replaced.
	for _, d := range s.leasesOf(g.DesktopID) {
		d.offers.Lock()
		//nolint:staticcheck // An empty critical section drains admitted transfers.
		d.offers.Unlock()
		s.checkDrag(d)
	}
	row, err := s.db.RDPDesktopByID(ctx, g.DesktopID)
	if err != nil {
		return ops.RDPManageResult{}, rdpSavedMissing()
	}
	v, err := s.savedView(ctx, row)
	if err != nil {
		return ops.RDPManageResult{}, rdpFailure(err)
	}
	return ops.RDPManageResult{State: "granted", Saved: &v}, nil
}

// desktopWorkers lists the saved desktops of the calling user for
// workers_list: only to the owner's own browser session, never to an API key
// (whose resources may be narrower), a Worker or an act-as session. Online
// stays false: a desktop Worker never has a transport link; its readiness is
// Desktop.State.
func (s *rdpBroker) desktopWorkers(ctx context.Context, p authz.Principal) ([]ops.WorkerInfo, error) {
	if p.UserID == "" || p.ActorID != "" || p.Kind != authz.KindBrowserSession {
		return nil, nil
	}
	rows, err := s.db.RDPDesktops(ctx, p.UserID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	owner := p.UserID
	if u, err := s.db.UserByID(ctx, p.UserID); err == nil && u.Username != "" {
		owner = u.Username
	}
	out := make([]ops.WorkerInfo, 0, len(rows))
	for _, d := range rows {
		at := ops.Timestamp(store.FromUnixMS(d.CreatedAt))
		out = append(out, ops.WorkerInfo{ID: d.ID, Name: d.Name, OwnerID: d.OwnerID, Owner: owner, Kind: ops.WorkerKindDesktop,
			EnrolledAt: &at, Desktop: &ops.WorkerDesktop{State: s.state(d.ID), Address: d.Address}})
	}
	slices.SortFunc(out, func(a, b ops.WorkerInfo) int { return strings.Compare(a.Name+"\x00"+a.ID, b.Name+"\x00"+b.ID) })
	return out, nil
}

// DesktopNamed implements api.DesktopGuard: whether owner has a saved
// desktop called name.
func (s *rdpBroker) DesktopNamed(ctx context.Context, owner, name string) (bool, error) {
	return s.db.RDPDesktopNamed(ctx, owner, name)
}

// DesktopOwner implements api.DesktopGuard: whether id names a saved desktop
// and its owner.
func (s *rdpBroker) DesktopOwner(ctx context.Context, id string) (string, bool, error) {
	return s.db.RDPDesktopOwner(ctx, id)
}
