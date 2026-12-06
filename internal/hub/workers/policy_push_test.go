package workers

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// newMapHub is a test Hub with the build switch of epic E4 on, a short
// debounce and, when ack is not zero, that acknowledgement timeout. The
// switch is restored after the Hub has stopped.
func newMapHub(t *testing.T, ack time.Duration) *testHub {
	t.Helper()
	was := policyMapOn
	policyMapOn = true
	t.Cleanup(func() { policyMapOn = was })
	h := newTestHub(t, nil)
	p := h.svc.handler.policy
	if p == nil {
		t.Fatal("the test Hub delivers no access maps")
	}
	p.debounce = 20 * time.Millisecond
	if ack > 0 {
		p.ackTimeout = ack
	}
	return h
}

// mapWorker is the Worker side of a connection that announced
// proto.FeaturePolicyMap.
type mapWorker struct {
	t       *testing.T
	h       *testHub
	welcome Welcome
	sess    *transport.Session
}

func (h *testHub) dialMapped(t *testing.T, key *identity.Key, features ...string) *mapWorker {
	t.Helper()
	cfg := h.workerConfig(key, ops.OpSessionsList)
	cfg.Features = features
	res, err := h.dial(cfg)
	if err != nil {
		t.Fatal(err)
	}
	w := &mapWorker{t: t, h: h, welcome: decodeWelcome(t, res)}
	if w.sess, err = transport.NewSession(res.Channel, transport.RoleWorker, transport.SessionOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.sess.Close() })
	return w
}

// nextMap accepts the next stream the Hub opens and reads the access map on
// it, verified with the operational key of the Hub and its certificate serial.
func (w *mapWorker) nextMap() (policymap.Map, *transport.Stream) {
	w.t.Helper()
	m, st, err := w.tryMap(5 * time.Second)
	if err != nil {
		w.t.Fatal(err)
	}
	return m, st
}

func (w *mapWorker) tryMap(wait time.Duration) (policymap.Map, *transport.Stream, error) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	st, err := w.sess.Accept(ctx)
	if err != nil {
		return policymap.Map{}, nil, fmt.Errorf("no map stream: %w", err)
	}
	_ = st.SetReadDeadline(time.Now().Add(wait))
	body, err := st.ReadFrame()
	if err != nil {
		return policymap.Map{}, nil, fmt.Errorf("read the map: %w", err)
	}
	var f proto.PolicyMapFrame
	if err := proto.DecodeFrame(body, &f); err != nil {
		return policymap.Map{}, nil, fmt.Errorf("not a policy.map frame: %s (%v)", body, err)
	}
	if f.CertSerial != w.h.hub.Cert.Serial {
		return policymap.Map{}, nil, fmt.Errorf("cert_serial = %d, want %d", f.CertSerial, w.h.hub.Cert.Serial)
	}
	m, err := policymap.Open(w.h.hub.Op.Public(), f)
	if err != nil {
		return policymap.Map{}, nil, fmt.Errorf("the map does not verify with the operational key: %w", err)
	}
	if m.WorkerID != w.welcome.WorkerID {
		return policymap.Map{}, nil, fmt.Errorf("map of %s on the connection of %s", m.WorkerID, w.welcome.WorkerID)
	}
	return m, st, nil
}

func (w *mapWorker) ack(st *transport.Stream, serial uint64) {
	w.t.Helper()
	if err := st.WriteFrame(proto.PolicyAck{Type: proto.TypePolicyAck, Serial: serial}); err != nil {
		w.t.Fatal(err)
	}
}

// closed reports whether the Hub ended the connection.
func (w *mapWorker) closed() bool {
	select {
	case <-w.sess.Done():
		return true
	default:
		return false
	}
}

// mapFixture is a Hub with an administrator, a user and two approved
// Workers of the user: a and b.
type mapFixture struct {
	h            *testHub
	admin, owner string
	a, b         store.WorkerRow
	aKey         *identity.Key
}

func newMapFixture(t *testing.T, ack time.Duration) *mapFixture {
	t.Helper()
	h := newMapHub(t, ack)
	f := &mapFixture{h: h, admin: seedUser(t, h.st, "root", true), owner: seedUser(t, h.st, "alice", false), aKey: newKey(t)}
	f.a = h.enrol(f.aKey, f.owner, "alice-a")
	f.b = h.enrol(newKey(t), f.owner, "alice-b")
	return f
}

func (f *mapFixture) grant(t *testing.T, g store.SessionGrantRow) store.SessionGrantRow {
	t.Helper()
	g.SourceWorkerID, g.TargetWorkerID, g.Authority = f.b.ID, f.a.ID, store.GrantAuthorityOwner
	g.SourceOwnerID, g.TargetOwnerID = f.owner, f.owner
	if g.Level == 0 {
		g.Level = 1
	}
	out, err := f.h.st.PutSessionGrant(t.Context(), g, 0, store.GrantWrite{ActorID: f.owner})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *mapFixture) key(t *testing.T, owner string, expires int64, scope ...store.APIKeyScopeRow) store.APIKeyRow {
	t.Helper()
	hash := make([]byte, 32)
	if _, err := rand.Read(hash); err != nil {
		t.Fatal(err)
	}
	k := store.APIKeyRow{ID: store.NewID(), OwnerID: owner, Name: "key", Hash: hash, Hint: "abcd1234", Actions: []string{"read"},
		CreatedAt: time.Now().UnixMilli(), ExpiresAt: expires, Scopes: scope}
	if err := f.h.st.CreateAPIKey(t.Context(), k, nil); err != nil {
		t.Fatal(err)
	}
	return k
}

func peerRules(m policymap.Map, workerID string) ([]policymap.Rule, bool) {
	for _, p := range m.Peers {
		if p.WorkerID == workerID {
			return p.Rules, true
		}
	}
	return nil, false
}

func userEntry(m policymap.Map, userID string) (policymap.User, bool) {
	for _, u := range m.Users {
		if u.UserID == userID {
			return u, true
		}
	}
	return policymap.User{}, false
}

func hasKey(m policymap.Map, keyID string) bool {
	for _, u := range m.Users {
		for _, k := range u.Keys {
			if k.KeyID == keyID {
				return true
			}
		}
	}
	return false
}

// TestMapPushReadiness: a Worker that announced policy.map is welcomed with
// enforcement map, gets its signed map as the first frame of a stream the Hub
// opens, and gets no op before it acknowledged it. A pending Worker is told
// the model and gets no map; a Worker that did not announce the feature, and
// every Worker while the build switch is off, stays in the legacy model.
func TestMapPushReadiness(t *testing.T) {
	f := newMapFixture(t, 0)
	h := f.h
	w := h.dialMapped(t, f.aKey, proto.FeaturePolicyMap)
	if w.welcome.Enforcement != proto.EnforcementMap {
		t.Fatalf("welcome enforcement = %q", w.welcome.Enforcement)
	}
	m, st := w.nextMap()
	rev, err := h.st.PolicyRevision(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if m.Serial != rev {
		t.Errorf("serial = %d, want the policy revision %d", m.Serial, rev)
	}
	if _, ok := userEntry(m, f.owner); !ok {
		t.Errorf("the owner is not in the map: %+v", m.Users)
	}
	if _, ok := userEntry(m, f.admin); !ok {
		t.Errorf("the administrator is not in the map: %+v", m.Users)
	}
	if !slices.Equal(m.Self.WorkerActions, []ops.Action{ops.ActionMessage, ops.ActionRead}) &&
		!slices.Equal(m.Self.WorkerActions, []ops.Action{ops.ActionRead, ops.ActionMessage}) {
		t.Errorf("self = %+v", m.Self)
	}
	eventually(t, "the Worker to be online", func() bool { return h.svc.Registry().IsOnline(f.a.ID) })

	// Not acknowledged: no op is opened; the caller waits and gets not_ready.
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	_, err = h.svc.Registry().OpenOp(ctx, f.a.ID, ops.OpSessionsList)
	cancel()
	if proto.CodeOf(err) != proto.CodeNotReady {
		t.Fatalf("an op before the acknowledgement: %v", err)
	}
	w.ack(st, m.Serial)
	op, err := h.svc.Registry().OpenOp(t.Context(), f.a.ID, ops.OpSessionsList)
	if err != nil {
		t.Fatalf("an op after the acknowledgement: %v", err)
	}
	op.Reset()

	// A pending Worker: told the model, no map, no op.
	pKey := newKey(t)
	if err := h.st.InsertWorker(t.Context(), nil, store.WorkerRow{ID: store.NewID(), Pub: pKey.Public(), Name: "alice-p", OwnerID: f.owner,
		Kind: store.WorkerKindPrivate, CreatedAt: time.Now().UnixMilli(), Pending: true}); err != nil {
		t.Fatal(err)
	}
	p := h.dialMapped(t, pKey, proto.FeaturePolicyMap)
	if !p.welcome.Pending || p.welcome.Enforcement != proto.EnforcementMap {
		t.Fatalf("pending welcome = %+v", p.welcome)
	}
	if m, _, err := p.tryMap(300 * time.Millisecond); err == nil {
		t.Fatalf("a pending Worker got a map: %+v", m)
	}

	// Without the feature: the legacy model, ops at once.
	cKey := newKey(t)
	c := h.enrol(cKey, f.owner, "alice-c")
	legacy := h.dialMapped(t, cKey)
	if legacy.welcome.Enforcement != "" {
		t.Fatalf("legacy welcome enforcement = %q", legacy.welcome.Enforcement)
	}
	eventually(t, "the legacy Worker to be online", func() bool { return h.svc.Registry().IsOnline(c.ID) })
	if op, err := h.svc.Registry().OpenOp(t.Context(), c.ID, ops.OpSessionsList); err != nil {
		t.Fatalf("an op to a legacy Worker: %v", err)
	} else {
		op.Reset()
	}
}

// TestMapPushSwitchOff: while the build switch is off the Hub states no
// enforcement and sends no map, also to a Worker that announces the feature.
func TestMapPushSwitchOff(t *testing.T) {
	if policyMapOn {
		t.Skip("the build switch of epic E4 is on")
	}
	h := newTestHub(t, nil)
	owner := seedUser(t, h.st, "alice", false)
	key := newKey(t)
	a := h.enrol(key, owner, "alice-a")
	w := h.dialMapped(t, key, proto.FeaturePolicyMap)
	if w.welcome.Enforcement != "" {
		t.Fatalf("welcome enforcement = %q", w.welcome.Enforcement)
	}
	eventually(t, "the Worker to be online", func() bool { return h.svc.Registry().IsOnline(a.ID) })
	op, err := h.svc.Registry().OpenOp(t.Context(), a.ID, ops.OpSessionsList)
	if err != nil {
		t.Fatal(err)
	}
	op.Reset()
}

// TestMapPushWithdrawnGrantNotInOpeningMap: a grant withdrawn while the first
// map is on its way is not in the map that opens routing: the Hub sends a
// newer map first, and the op waits for its acknowledgement.
func TestMapPushWithdrawnGrantNotInOpeningMap(t *testing.T) {
	f := newMapFixture(t, 0)
	h := f.h
	g := f.grant(t, store.SessionGrantRow{SourceSession: "main"})
	w := h.dialMapped(t, f.aKey, proto.FeaturePolicyMap)
	m1, st1 := w.nextMap()
	if rules, ok := peerRules(m1, f.b.ID); !ok || len(rules) != 1 || rules[0].Kind != policymap.KindDirect {
		t.Fatalf("the first map does not hold the grant: %+v", m1.Peers)
	}
	if _, err := h.st.RevokeSessionGrant(t.Context(), g.ID, g.Revision, store.GrantWrite{ActorID: f.owner}); err != nil {
		t.Fatal(err)
	}
	w.ack(st1, m1.Serial)
	eventually(t, "the Worker to be online", func() bool { return h.svc.Registry().IsOnline(f.a.ID) })

	type opened struct {
		st  *transport.Stream
		err error
	}
	got := make(chan opened, 1)
	go func() {
		st, err := h.svc.Registry().OpenOp(context.Background(), f.a.ID, ops.OpSessionsList)
		got <- opened{st, err}
	}()
	m2, st2 := w.nextMap()
	if m2.Serial <= m1.Serial {
		t.Fatalf("the second map has serial %d after %d", m2.Serial, m1.Serial)
	}
	if _, ok := peerRules(m2, f.b.ID); ok {
		t.Fatalf("the withdrawn grant is in the map that opens routing: %+v", m2.Peers)
	}
	select {
	case o := <-got:
		t.Fatalf("an op was opened before the current map was acknowledged: %v", o.err)
	default:
	}
	w.ack(st2, m2.Serial)
	o := <-got
	if o.err != nil {
		t.Fatalf("the op after the current map: %v", o.err)
	}
	o.st.Reset()
}

// TestMapPushFailedPushCloses: a map that is not acknowledged in time, is
// acknowledged with another serial or is refused ends the connection, the
// first map and a later one alike.
func TestMapPushFailedPushCloses(t *testing.T) {
	answers := map[string]func(w *mapWorker, st *transport.Stream, m policymap.Map){
		"no acknowledgement": func(*mapWorker, *transport.Stream, policymap.Map) {},
		"another serial":     func(w *mapWorker, st *transport.Stream, m policymap.Map) { w.ack(st, m.Serial+1) },
		"refused": func(w *mapWorker, st *transport.Stream, _ policymap.Map) {
			if err := st.WriteFrame(proto.NewError(proto.CodeForbidden, "the signature does not verify").Frame()); err != nil {
				w.t.Fatal(err)
			}
		},
	}
	for name, answer := range answers {
		for _, later := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/later=%v", name, later), func(t *testing.T) {
				f := newMapFixture(t, 300*time.Millisecond)
				w := f.h.dialMapped(t, f.aKey, proto.FeaturePolicyMap)
				m, st := w.nextMap()
				if later {
					w.ack(st, m.Serial)
					eventually(t, "the Worker to be online", func() bool { return f.h.svc.Registry().IsOnline(f.a.ID) })
					f.grant(t, store.SessionGrantRow{SourceSession: "main"})
					m, st = w.nextMap()
				}
				answer(w, st, m)
				eventually(t, "the Hub to end the connection", w.closed)
				eventually(t, "the Worker to go offline", func() bool { return !f.h.svc.Registry().IsOnline(f.a.ID) })
			})
		}
	}
}

// TestMapPushTriggers: every change of a fact of the map marks the Workers
// it affects, and the connected Worker gets a new map with a higher serial:
// grants (created, changed, bound, suspension lifted, revoked, ended with
// their session, expired), API keys (created, revoked, revoked with their
// owner, expired), nominations and acceptances, roles, users, Workers
// (enrolled, approved, removed, reassigned) and the preview-only policy.
func TestMapPushTriggers(t *testing.T) {
	f := newMapFixture(t, 0)
	h, ctx := f.h, t.Context()
	st := h.st
	w := h.dialMapped(t, f.aKey, proto.FeaturePolicyMap)
	m, s := w.nextMap()
	w.ack(s, m.Serial)
	serial := m.Serial
	soon := func() *int64 {
		at := time.Now().Add(1500 * time.Millisecond).UnixMilli()
		return &at
	}
	var (
		g    store.SessionGrantRow
		k    store.APIKeyRow
		c, i store.WorkerRow
		user string
	)
	fail := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	steps := []struct {
		name   string
		change func()
		check  func(policymap.Map) bool
	}{
		{"grant created", func() { g = f.grant(t, store.SessionGrantRow{SourceSession: "main"}) },
			func(m policymap.Map) bool {
				r, ok := peerRules(m, f.b.ID)
				return ok && r[0].Level == policymap.LevelView
			}},
		{"grant changed", func() {
			g.Level = 2
			var err error
			g, err = st.PutSessionGrant(ctx, g, g.Revision, store.GrantWrite{ActorID: f.owner})
			fail(err)
		}, func(m policymap.Map) bool {
			r, ok := peerRules(m, f.b.ID)
			return ok && r[0].Level == policymap.LevelMessage
		}},
		{"grant bound", func() {
			var err error
			g, err = st.BindSessionGrant(ctx, g.ID, "first", g.Revision, store.GrantWrite{ActorID: f.owner})
			fail(err)
		}, func(m policymap.Map) bool { r, ok := peerRules(m, f.b.ID); return ok && r[0].VerifiedSource }},
		{"grant suspension lifted", func() {
			_, err := st.DB().ExecContext(ctx, `UPDATE session_grant SET suspended_at = 1, suspend_cause = 'test' WHERE id = ?`, g.ID)
			fail(err)
			g, err = st.SessionGrant(ctx, g.ID)
			fail(err)
			g, err = st.ApproveSessionGrant(ctx, g.ID, g.Revision, store.GrantWrite{ActorID: f.admin})
			fail(err)
		}, func(m policymap.Map) bool { _, ok := peerRules(m, f.b.ID); return ok }},
		{"grant revoked", func() {
			_, err := st.RevokeSessionGrant(ctx, g.ID, g.Revision, store.GrantWrite{ActorID: f.owner})
			fail(err)
		}, func(m policymap.Map) bool { _, ok := peerRules(m, f.b.ID); return !ok }},
		{"grant created again", func() { g = f.grant(t, store.SessionGrantRow{SourceSession: "main"}) },
			func(m policymap.Map) bool { _, ok := peerRules(m, f.b.ID); return ok }},
		{"grant ended with its session", func() {
			_, err := st.EndGoneSessionGrants(ctx, f.b.ID, []string{"main"}, time.Now().Add(time.Second).UnixMilli())
			fail(err)
		}, func(m policymap.Map) bool { _, ok := peerRules(m, f.b.ID); return !ok }},
		{"grant with an expiry created", func() { g = f.grant(t, store.SessionGrantRow{SourceSession: "main", ExpiresAt: soon()}) },
			func(m policymap.Map) bool { _, ok := peerRules(m, f.b.ID); return ok }},
		{"grant expired", func() {}, func(m policymap.Map) bool { _, ok := peerRules(m, f.b.ID); return !ok }},
		{"API key created", func() { k = f.key(t, f.owner, 0, store.APIKeyScopeRow{Kind: "worker", WorkerID: f.a.ID}) },
			func(m policymap.Map) bool { return hasKey(m, k.ID) }},
		{"API key revoked", func() {
			_, err := st.RevokeAPIKey(ctx, k.ID, time.Now().UnixMilli(), nil)
			fail(err)
		}, func(m policymap.Map) bool { return !hasKey(m, k.ID) }},
		{"API key with an expiry created", func() { k = f.key(t, f.owner, *soon(), store.APIKeyScopeRow{Kind: "user", UserID: f.owner}) },
			func(m policymap.Map) bool { return hasKey(m, k.ID) }},
		{"API key expired", func() {}, func(m policymap.Map) bool { return !hasKey(m, k.ID) }},
		{"API key of everything created", func() { k = f.key(t, f.admin, 0, store.APIKeyScopeRow{Kind: "everything"}) },
			func(m policymap.Map) bool { return hasKey(m, k.ID) }},
		{"API keys of an owner revoked", func() {
			_, err := st.RevokeAPIKeysOfOwner(ctx, nil, f.admin, time.Now().UnixMilli())
			fail(err)
		}, func(m policymap.Map) bool { return !hasKey(m, k.ID) }},
		{"acceptance given", func() {
			fail(st.PutAcceptIfState(ctx, store.AcceptRow{TargetWorkerID: f.a.ID, SourceWorkerID: f.b.ID, CreatedBy: f.owner,
				CreatedAt: time.Now().UnixMilli()}, f.owner, f.owner, ""))
		}, nil},
		{"nomination made", func() {
			fail(st.PutMasterSessionIfSeen(ctx, store.MasterRow{WorkerID: f.b.ID, SessionName: "ctl", CreatedBy: f.owner,
				CreatedAt: time.Now().UnixMilli()}, f.owner, nil))
		}, func(m policymap.Map) bool {
			r, ok := peerRules(m, f.b.ID)
			return ok && slices.ContainsFunc(r, func(r policymap.Rule) bool { return r.Kind == policymap.KindControl && r.SourceSession == "ctl" })
		}},
		{"nomination ended", func() {
			_, err := st.DeleteMasterSessionIfSeen(ctx, f.b.ID, "ctl", f.owner, nil)
			fail(err)
		}, func(m policymap.Map) bool { _, ok := peerRules(m, f.b.ID); return !ok }},
		{"nomination made again", func() {
			fail(st.PutMasterSessionIfSeen(ctx, store.MasterRow{WorkerID: f.b.ID, SessionName: "ctl", CreatedBy: f.owner,
				CreatedAt: time.Now().UnixMilli()}, f.owner, nil))
		}, func(m policymap.Map) bool { _, ok := peerRules(m, f.b.ID); return ok }},
		{"nomination of a gone session purged", func() {
			_, err := st.PurgeGoneSessions(ctx, f.b.ID, []string{"ctl"}, time.Now().Add(time.Second).UnixMilli())
			fail(err)
		}, func(m policymap.Map) bool { _, ok := peerRules(m, f.b.ID); return !ok }},
		{"session control set", func() {
			fail(st.PutSessionControlIfOwner(ctx, store.SessionControlRow{WorkerID: f.b.ID, SessionName: "ctl2",
				TargetsJSON: `[{"kind":"worker","worker_id":"` + f.a.ID + `"}]`, CreatedBy: f.owner, CreatedAt: time.Now().UnixMilli()}, f.owner))
		}, func(m policymap.Map) bool { _, ok := peerRules(m, f.b.ID); return ok }},
		{"session control ended", func() {
			_, err := st.DeleteSessionControl(ctx, f.b.ID, "ctl2")
			fail(err)
		}, func(m policymap.Map) bool { _, ok := peerRules(m, f.b.ID); return !ok }},
		{"accept all switched", func() {
			on := true
			fail(st.SetWorkerControlIfSeen(ctx, f.a.ID, f.owner, nil, &on, nil, nil))
		}, nil},
		{"acceptance withdrawn", func() {
			_, err := st.RevokeAcceptIfState(ctx, store.AcceptRow{TargetWorkerID: f.a.ID, SourceWorkerID: f.b.ID, CreatedBy: f.owner,
				CreatedAt: time.Now().UnixMilli()}, f.owner, f.owner, "")
			fail(err)
		}, nil},
		{"role changed", func() {
			_, err := st.SetLocalRole(ctx, store.SetLocalRoleParams{UserID: f.owner, Role: "admin", NowMS: time.Now().UnixMilli()})
			fail(err)
		}, func(m policymap.Map) bool {
			u, ok := userEntry(m, f.owner)
			return ok && slices.Contains(u.Actions, ops.ActionManage)
		}},
		{"IdP roles changed", func() {
			_, _, err := st.ReplaceIDPRoles(ctx, f.owner, []string{"user"})
			fail(err)
		}, nil},
		{"user created", func() {
			user = store.NewID()
			fail(st.CreateUser(ctx, store.CreateUserParams{User: store.UserRow{ID: user, Username: "carol", CreatedAt: 1, UpdatedAt: 1}, Role: "admin"}))
		}, func(m policymap.Map) bool { _, ok := userEntry(m, user); return ok }},
		{"user deactivated", func() {
			_, err := st.DeactivateUser(ctx, store.DeactivateUserParams{UserID: user, NowMS: time.Now().UnixMilli()})
			fail(err)
		}, func(m policymap.Map) bool { _, ok := userEntry(m, user); return !ok }},
		{"Worker enrolled", func() { c = h.enrol(newKey(t), f.owner, "alice-c") }, nil},
		{"Worker approved", func() {
			p := store.WorkerRow{ID: store.NewID(), Pub: newKey(t).Public(), Name: "alice-p", OwnerID: f.owner,
				Kind: store.WorkerKindPrivate, CreatedAt: time.Now().UnixMilli(), Pending: true}
			fail(st.InsertWorker(ctx, nil, p))
			_, err := st.ApproveWorker(ctx, p.ID, f.admin, time.Now().UnixMilli(), nil)
			fail(err)
		}, nil},
		{"Worker removed", func() { fail(st.TombstoneWorker(ctx, c.ID, f.admin, time.Now().UnixMilli())) }, nil},
		{"infrastructure Worker enrolled", func() {
			i = store.WorkerRow{ID: store.NewID(), Pub: newKey(t).Public(), Name: "root-infra", OwnerID: f.admin,
				Kind: store.WorkerKindInfrastructure, CreatedAt: time.Now().UnixMilli()}
			fail(st.InsertWorker(ctx, nil, i))
		}, nil},
		{"owner changed", func() {
			_, err := st.ReassignWorker(ctx, store.ReassignParams{WorkerID: i.ID, NewOwnerID: f.owner, AtMS: time.Now().UnixMilli()})
			fail(err)
		}, nil},
		{"preview-only switched", func() {
			_, err := st.SetWorkerPreviewOnly(ctx, f.a.ID, true)
			fail(err)
		}, func(m policymap.Map) bool { return m.Self.PreviewOnly }},
	}
	for _, step := range steps {
		step.change()
		m, s := w.nextMap()
		if m.Serial <= serial {
			t.Fatalf("%s: the map has serial %d after %d", step.name, m.Serial, serial)
		}
		if step.check != nil && !step.check(m) {
			t.Fatalf("%s: the map does not show the change: %+v", step.name, m)
		}
		w.ack(s, m.Serial)
		serial = m.Serial
	}
	if w.closed() {
		t.Fatal("the connection ended")
	}
}
