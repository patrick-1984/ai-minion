package workers

import (
	"context"
	"errors"
	"net"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// fakeSession is an OpSession that records what the registry does to it.
type fakeSession struct {
	mu      sync.Mutex
	opens   int
	openErr error
	closed  bool
	done    chan struct{}
}

func newFakeSession() *fakeSession { return &fakeSession{done: make(chan struct{})} }

func (f *fakeSession) OpenOp(context.Context) (*transport.Stream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opens++
	return nil, f.openErr
}

func (f *fakeSession) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		close(f.done)
	}
	return nil
}

func (f *fakeSession) Done() <-chan struct{} { return f.done }

func (f *fakeSession) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

func (f *fakeSession) openCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opens
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func info(id string, ops ...string) Online {
	return Online{WorkerID: id, Name: id + "-name", OwnerID: "u1", Kind: "private", Version: proto.Version{Major: 1}, Ops: ops}
}

func TestRegistryOnlineAndOfflineTransitions(t *testing.T) {
	r := NewRegistry()
	if r.IsOnline("w1") || r.Len() != 0 {
		t.Fatal("a new registry has online Workers")
	}
	s := newFakeSession()
	r.Add(info("w1", "sessions_list", "send_text"), s)
	got, ok := r.Get("w1")
	if !ok || !r.IsOnline("w1") || r.Len() != 1 {
		t.Fatal("the Worker is not online after Add")
	}
	if got.Name != "w1-name" || got.OwnerID != "u1" || got.Kind != "private" || got.Version != (proto.Version{Major: 1}) || got.ConnectedAt.IsZero() {
		t.Errorf("online record = %+v", got)
	}
	if !reflect.DeepEqual(got.Ops, []string{"send_text", "sessions_list"}) {
		t.Errorf("ops = %v, want them sorted", got.Ops)
	}
	// The session ending takes the Worker offline by itself.
	_ = s.Close()
	eventually(t, "the Worker to go offline", func() bool { return !r.IsOnline("w1") })
	if r.Len() != 0 || len(r.List()) != 0 {
		t.Error("an ended session is still listed")
	}
}

func TestRegistryGetReturnsASnapshot(t *testing.T) {
	r := NewRegistry()
	r.Add(info("w1", "send_text"), newFakeSession())
	got, _ := r.Get("w1")
	got.Ops[0] = "tampered"
	again, _ := r.Get("w1")
	if again.Ops[0] != "send_text" {
		t.Error("a caller changed the registry through a snapshot")
	}
}

func TestRegistryListIsOrdered(t *testing.T) {
	r := NewRegistry()
	for _, id := range []string{"w3", "w1", "w2"} {
		r.Add(info(id), newFakeSession())
	}
	var ids []string
	for _, o := range r.List() {
		ids = append(ids, o.WorkerID)
	}
	if !reflect.DeepEqual(ids, []string{"w1", "w2", "w3"}) {
		t.Errorf("ids = %v", ids)
	}
}

func TestReconnectReplacesTheOldSession(t *testing.T) {
	r := NewRegistry()
	old, fresh := newFakeSession(), newFakeSession()
	r.Add(info("w1", "send_text"), old)
	r.Add(info("w1", "send_text", "answer"), fresh)
	if !old.isClosed() {
		t.Error("the replaced session was not closed")
	}
	if fresh.isClosed() {
		t.Error("the new session was closed")
	}
	// The old session ending must not take the new connection offline.
	time.Sleep(50 * time.Millisecond)
	got, ok := r.Get("w1")
	if !ok || !got.Announces("answer") || r.Len() != 1 {
		t.Fatalf("the new connection was lost: %+v ok=%v", got, ok)
	}
	_ = fresh.Close()
	eventually(t, "offline after the new session ends", func() bool { return !r.IsOnline("w1") })
}

func TestOpenOpRefusesWhatTheWorkerDidNotAnnounce(t *testing.T) {
	r := NewRegistry()
	s := newFakeSession()
	r.Add(info("w1", "sessions_list"), s)
	_, err := r.OpenOp(context.Background(), "w1", "send_text")
	if !errors.Is(err, proto.NewError(proto.CodeUnsupportedOp, "")) {
		t.Fatalf("err = %v, want unsupported_op", err)
	}
	if s.openCount() != 0 {
		t.Error("a stream was opened for an op the Worker did not announce")
	}
	if _, err := r.OpenOp(context.Background(), "w1", ""); proto.CodeOf(err) != proto.CodeUnsupportedOp {
		t.Errorf("empty op: %v", err)
	}
}

func TestOpenOpOfflineWorker(t *testing.T) {
	r := NewRegistry()
	_, err := r.OpenOp(context.Background(), "nobody", "send_text")
	if proto.CodeOf(err) != proto.CodeWorkerOffline {
		t.Fatalf("err = %v, want worker_offline", err)
	}
	// A Worker whose session just ended is offline, not an internal error.
	s := newFakeSession()
	s.openErr = errors.New("session closed")
	r.Add(info("w1", "send_text"), s)
	_ = s.Close()
	_, err = r.OpenOp(context.Background(), "w1", "send_text")
	if code := proto.CodeOf(err); code != proto.CodeWorkerOffline {
		t.Fatalf("err = %v (%s), want worker_offline", err, code)
	}
}

func TestOpenOpReportsOpenFailure(t *testing.T) {
	r := NewRegistry()
	s := newFakeSession()
	s.openErr = errors.New("too many streams")
	r.Add(info("w1", "send_text"), s)
	_, err := r.OpenOp(context.Background(), "w1", "send_text")
	if err == nil || proto.CodeOf(err) == proto.CodeWorkerOffline {
		t.Fatalf("err = %v", err)
	}
	if s.openCount() != 1 {
		t.Errorf("opens = %d", s.openCount())
	}
}

func TestAnnouncedOpsAreNormalised(t *testing.T) {
	long := make([]byte, maxOpNameLen+1)
	for i := range long {
		long[i] = 'a'
	}
	many := make([]string, 0, 400)
	for i := 0; i < 400; i++ {
		many = append(many, "op_"+string(rune('a'+i%26))+string(rune('a'+i/26%26))+string(rune('a'+i/676)))
	}
	cases := map[string]struct {
		in   []string
		want []string
	}{
		"duplicates":   {[]string{"b", "a", "b"}, []string{"a", "b"}},
		"malformed":    {[]string{"Send_Text", "send-text", "", "send text", "ok_1", "_x", "9a"}, []string{"ok_1"}},
		"too long":     {[]string{string(long), "short"}, []string{"short"}},
		"none":         {nil, []string{}},
		"unknown kept": {[]string{"future_op"}, []string{"future_op"}},
	}
	for name, c := range cases {
		if got := normaliseOps(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
	if got := normaliseOps(many); len(got) != maxAnnouncedOps {
		t.Errorf("announced ops are not capped: %d", len(got))
	}
}

func TestDisconnectAndCloseAll(t *testing.T) {
	r := NewRegistry()
	a, b := newFakeSession(), newFakeSession()
	r.Add(info("a"), a)
	r.Add(info("b"), b)
	if r.Disconnect("nobody") {
		t.Error("Disconnect of an offline Worker reported true")
	}
	if !r.Disconnect("a") || !a.isClosed() {
		t.Error("Disconnect did not close the session")
	}
	eventually(t, "a offline", func() bool { return !r.IsOnline("a") })
	r.CloseAll()
	if !b.isClosed() {
		t.Error("CloseAll left a session open")
	}
	eventually(t, "registry empty", func() bool { return r.Len() == 0 })
}

func TestRegistryIsRaceFree(t *testing.T) {
	r := NewRegistry()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				s := newFakeSession()
				r.Add(info("w", "send_text"), s)
				_, _ = r.Get("w")
				_ = r.List()
				_, _ = r.OpenOp(context.Background(), "w", "send_text")
				if j%3 == 0 {
					_ = s.Close()
				}
			}
		}()
	}
	wg.Wait()
	r.CloseAll()
	eventually(t, "registry empty", func() bool { return r.Len() == 0 })
}

// gatedSession is a real Hub session whose OpenOp waits for gate, so a test
// can land a change while opening blocks.
type gatedSession struct {
	*transport.Session
	entered chan struct{}
	gate    chan struct{}
	mu      sync.Mutex
	opens   int
}

func (g *gatedSession) OpenOp(ctx context.Context) (*transport.Stream, error) {
	g.mu.Lock()
	g.opens++
	first := g.opens == 1
	g.mu.Unlock()
	if first {
		close(g.entered)
		<-g.gate
	}
	return g.Session.OpenOp(ctx)
}

// TestOpenOpMarkWhileOpeningWaitsForNewMap: a change marked for the Worker
// while the op stream is being opened (a revoked key) resets that stream
// unused; the op is only opened again once the Worker acknowledged the map
// that carries the change (v031 gate #1).
func TestOpenOpMarkWhileOpeningWaitsForNewMap(t *testing.T) {
	a, b := net.Pipe()
	hub, err := transport.NewSession(a, transport.RoleHub, transport.SessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	peer, err := transport.NewSession(b, transport.RoleWorker, transport.SessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hub.Close(); _ = peer.Close() })
	g := &gatedSession{Session: hub, entered: make(chan struct{}), gate: make(chan struct{})}
	l := &policyLink{workerID: "w1", kick: make(chan struct{}, 1), ready: make(chan struct{})}
	l.mark(1)
	l.acknowledged(1)
	r := NewRegistry()
	if !r.addMapped(info("w1", "send_text"), g, nil, nil, l) {
		t.Fatal("not registered")
	}
	type res struct {
		st  *transport.Stream
		err error
	}
	out := make(chan res, 1)
	go func() {
		st, err := r.OpenOp(t.Context(), "w1", "send_text")
		out <- res{st, err}
	}()
	<-g.entered
	l.mark(2) // a key is revoked while the stream is opened
	close(g.gate)
	select {
	case got := <-out:
		t.Fatalf("an op stream was returned before the new map was acknowledged: %+v", got)
	case <-time.After(200 * time.Millisecond):
	}
	l.acknowledged(2)
	got := <-out
	if got.err != nil {
		t.Fatal(got.err)
	}
	got.st.Reset()
	g.mu.Lock()
	opens := g.opens
	g.mu.Unlock()
	if opens != 2 {
		t.Fatalf("opens = %d, want 2 (the first stream reset unused)", opens)
	}
}

// TestMapPastItsExpiryIsNotCurrent: a map one of whose grants or keys expired
// while its acknowledgement was on its way opens no op, even before the
// expiry mark is committed (v0.33.1 plan check C17).
func TestMapPastItsExpiryIsNotCurrent(t *testing.T) {
	l := &policyLink{workerID: "w1", kick: make(chan struct{}, 1), ready: make(chan struct{})}
	l.mark(1)
	l.acknowledgedUntil(1, time.Now().Add(-time.Millisecond))
	if l.isCurrent() || l.notReady() == nil {
		t.Fatal("a map past its expiry is current")
	}
	r := NewRegistry()
	s := newFakeSession()
	if !r.addMapped(info("w1", "send_text"), s, nil, nil, l) {
		t.Fatal("not registered")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := r.OpenOp(ctx, "w1", "send_text"); proto.CodeOf(err) != proto.CodeNotReady || s.openCount() != 0 {
		t.Fatalf("an op on an expired map: %v, %d opens", err, s.openCount())
	}
	// The next map (after the expiry mark) is current again.
	l.mark(2)
	l.acknowledgedUntil(2, time.Time{})
	if !l.isCurrent() {
		t.Fatal("the next map is not current")
	}
}

// endedSession is a session whose end the registry's removal has not seen
// yet: Done is closed only for the callers after end.
type endedSession struct {
	*fakeSession
	mu    sync.Mutex
	ended chan struct{}
}

func (s *endedSession) Done() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended != nil {
		return s.ended
	}
	return s.fakeSession.Done()
}

func (s *endedSession) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended = make(chan struct{})
	close(s.ended)
}

// TestAckedMapOfAClosedConnection: a connection that ended supplies no
// acknowledged map, even before the registry dropped it (e4 followups 13).
func TestAckedMapOfAClosedConnection(t *testing.T) {
	l := &policyLink{workerID: "w1", kick: make(chan struct{}, 1), ready: make(chan struct{})}
	l.mark(1)
	l.acknowledged(1)
	s := &endedSession{fakeSession: newFakeSession()}
	r := NewRegistry()
	r.addMapped(info("w1", "send_text"), s, nil, nil, l)
	if serial, ok := r.AckedMap("w1"); !ok || serial != 1 {
		t.Fatalf("live connection: %d %v", serial, ok)
	}
	s.end()
	if !r.IsOnline("w1") {
		t.Fatal("the registry dropped the connection")
	}
	if serial, ok := r.AckedMap("w1"); ok {
		t.Fatalf("a closed connection supplies the acknowledged map %d", serial)
	}
}

// Gate A #11: the app's Updates setting in a live device status changes the
// online record without a reconnect: Off blocks self-update, on lifts exactly
// that block; another block of the hello stays; another link changes nothing.
func TestRegistryAndroidUpdatesOffLive(t *testing.T) {
	r := NewRegistry()
	w := info("w1", "send_text")
	w.Facts.OS, w.Features, w.TranscriptHash = "android", []string{proto.FeatureSelfUpdate}, []byte{1}
	r.Add(w, newFakeSession())
	if !r.SetAndroidUpdatesOff("w1", []byte{1}, true) {
		t.Fatal("off not applied")
	}
	got, _ := r.Get("w1")
	if got.Facts.UpdateBlock != AndroidRemoteOffBlock || got.HasFeature(proto.FeatureSelfUpdate) {
		t.Fatalf("off = %+v", got)
	}
	if r.SetAndroidUpdatesOff("w1", []byte{2}, false) {
		t.Fatal("another link changed the record")
	}
	if !r.SetAndroidUpdatesOff("w1", []byte{1}, false) {
		t.Fatal("on not applied")
	}
	got, _ = r.Get("w1")
	if got.Facts.UpdateBlock != "" || !got.HasFeature(proto.FeatureSelfUpdate) {
		t.Fatalf("on = %+v", got)
	}
	// Recheck A 11: the app-reported Off of a hello is lifted too when the app switches to Automatic.
	app := info("w3", "send_text")
	app.Facts.OS, app.Facts.UpdateBlock, app.TranscriptHash = "android", AndroidAppOffBlock, []byte{4}
	r.Add(app, newFakeSession())
	if !r.SetAndroidUpdatesOff("w3", []byte{4}, false) {
		t.Fatal("the app-reported Off block stayed")
	}
	if got, _ := r.Get("w3"); got.Facts.UpdateBlock != "" || !got.HasFeature(proto.FeatureSelfUpdate) {
		t.Fatalf("app off lifted = %+v", got)
	}
	// A block of another cause (a development build) is not lifted.
	dev := info("w2", "send_text")
	dev.Facts.OS, dev.Facts.UpdateBlock, dev.TranscriptHash = "android", "a development build: install the APK by hand", []byte{3}
	r.Add(dev, newFakeSession())
	if r.SetAndroidUpdatesOff("w2", []byte{3}, false) || r.SetAndroidUpdatesOff("w2", []byte{3}, true) {
		t.Fatal("a development build's block was changed")
	}
}
