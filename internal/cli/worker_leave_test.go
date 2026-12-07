package cli

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// leaveHub is the old Hub as the retirement of `worker reset` and `worker up
// --replace` sees it (P6). reply is the Hub's control frame: welcome (the Hub
// answers worker_retire on a call stream), not_enrolled (it no longer knows the
// key), or "" for a Hub that cannot be reached.
type leaveHub struct {
	t       *testing.T
	reply   string
	mu      sync.Mutex
	keys    [][]byte
	urls    []string
	reasons []string
}

func (d *leaveHub) Connect(_ context.Context, p agent.ConnectParams) (*agent.Attempt, error) {
	d.mu.Lock()
	d.keys = append(d.keys, append([]byte(nil), p.Key.Public()...))
	d.urls = append(d.urls, p.HubURL)
	d.mu.Unlock()
	switch d.reply {
	case "":
		return nil, errors.New("dial the hub: connection refused")
	case proto.TypeWelcome:
		a, b := net.Pipe()
		hubSess, err := transport.NewSession(a, transport.RoleHub, transport.SessionOptions{})
		if err != nil {
			return nil, err
		}
		workerSess, err := transport.NewSession(b, transport.RoleWorker, transport.SessionOptions{})
		if err != nil {
			return nil, err
		}
		d.t.Cleanup(func() { _ = hubSess.Close(); _ = workerSess.Close() })
		go d.serveRetire(hubSess)
		return &agent.Attempt{Pin: p.Pin, Reply: agent.Reply{Type: proto.TypeWelcome, Welcome: agent.HubWelcome{WorkerID: "w-old"}},
			Session: workerSess}, nil
	}
	return &agent.Attempt{Pin: p.Pin, Reply: agent.Reply{Type: d.reply}}, nil
}

func (d *leaveHub) serveRetire(sess *transport.Session) {
	st, err := sess.Accept(context.Background())
	if err != nil {
		return
	}
	defer func() { _ = st.Close() }()
	body, err := st.ReadFrame()
	if err != nil {
		return
	}
	var rq struct {
		Op   string               `json:"op"`
		Args ops.WorkerRetireArgs `json:"args"`
	}
	if proto.DecodeFrame(body, &rq) != nil || rq.Op != ops.OpWorkerRetire {
		return
	}
	d.mu.Lock()
	d.reasons = append(d.reasons, rq.Args.Reason)
	d.mu.Unlock()
	_ = st.WriteFrame(map[string]any{"type": proto.TypeOpResult, "result": ops.WriteResult{Outcome: ops.OutcomeDelivered}})
}

func (d *leaveHub) seen() (keys [][]byte, urls, reasons []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.keys), slices.Clone(d.urls), slices.Clone(d.reasons)
}

// enrollAt makes the Worker in dir enrolled at hubURL, with the Hub address
// recorded with the enrollment, and returns its key.
func enrollAt(t *testing.T, dir, hubURL string) *identity.Key {
	t.Helper()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	enr := agent.NewEnrollments(st, dir)
	key, err := enr.LoadOrCreateKey()
	if err != nil {
		t.Fatal(err)
	}
	pin := identity.Pin{Pub: ed25519.PublicKey(bytes.Repeat([]byte{7}, 32))}
	if err := enr.Commit(context.Background(), agent.Enrollment{Pin: pin, WorkerID: "w-old", Name: "old-worker", HubURL: hubURL}); err != nil {
		t.Fatal(err)
	}
	return key
}

func runLeaveReset(t *testing.T, dir string, hub *leaveHub) string {
	t.Helper()
	deps := resetDepsWithoutSocket(nil)
	deps.hubDialer = hub
	out, err := runResetDeps(dir, deps, "--yes")
	if err != nil {
		t.Fatalf("reset: %v\n%s", err, out)
	}
	return out
}

func pendingIn(t *testing.T, dir string) []agent.RetiredIdentity {
	t.Helper()
	p, err := agent.NewRetiredStore(dir).List()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// `minion worker reset` with the old Hub reachable: the Hub is asked with the
// old key, at the Hub of the enrollment, with the reason reset, and removes the
// Worker.
func TestWorkerLeaveResetTellsTheReachableHub(t *testing.T) {
	dir := t.TempDir()
	key := enrollAt(t, dir, "https://old.example:8443")
	hub := &leaveHub{t: t, reply: proto.TypeWelcome}
	out := runLeaveReset(t, dir, hub)
	if !strings.Contains(out, "The old Hub removed this Worker.") || strings.Contains(out, "remove it there") {
		t.Fatalf("output:\n%s", out)
	}
	keys, urls, reasons := hub.seen()
	if len(keys) != 1 || !bytes.Equal(keys[0], key.Public()) || urls[0] != "https://old.example:8443" {
		t.Fatalf("connects: keys %x urls %q", keys, urls)
	}
	if !slices.Equal(reasons, []string{ops.RetireReasonReset}) {
		t.Fatalf("reasons = %q", reasons)
	}
	if p := pendingIn(t, dir); len(p) != 0 {
		t.Fatalf("the completed request stays pending: %+v", p)
	}
	if keyExists(dir) {
		t.Error("the key survived the reset")
	}
}

// With the old Hub unreachable the reset goes on, says so, and keeps the
// request for the Worker service.
func TestWorkerLeaveResetGoesOnWhenTheHubIsUnreachable(t *testing.T) {
	dir := t.TempDir()
	key := enrollAt(t, dir, "https://old.example:8443")
	out := runLeaveReset(t, dir, &leaveHub{t: t})
	if !strings.Contains(out, "Worker reset:") || !strings.Contains(out, "The old Hub was not reached") ||
		!strings.Contains(out, "the Worker service repeats it") {
		t.Fatalf("output:\n%s", out)
	}
	if keyExists(dir) {
		t.Error("the key survived the reset")
	}
	p := pendingIn(t, dir)
	if len(p) != 1 || !bytes.Equal(p[0].Key.Public(), key.Public()) || p[0].HubURL != "https://old.example:8443" || p[0].Reason != ops.RetireReasonReset {
		t.Fatalf("pending = %+v", p)
	}
}

// A Hub that no longer knows the key completes the request, and the reset
// says that nothing was removed there.
func TestWorkerLeaveResetHubThatNoLongerKnowsTheKey(t *testing.T) {
	dir := t.TempDir()
	enrollAt(t, dir, "https://old.example:8443")
	hub := &leaveHub{t: t, reply: proto.TypeNotEnrolled}
	out := runLeaveReset(t, dir, hub)
	if strings.Contains(out, "The old Hub removed this Worker.") || !strings.Contains(out, "The old Hub does not know this Worker") {
		t.Fatalf("output:\n%s", out)
	}
	if _, _, reasons := hub.seen(); len(reasons) != 0 {
		t.Fatalf("a retirement call to a Hub that does not know the key: %q", reasons)
	}
	if p := pendingIn(t, dir); len(p) != 0 {
		t.Fatalf("pending = %+v", p)
	}
}

// A reset run again after an earlier one kept the request but did not reach
// the Hub makes an immediate attempt for that request too.
func TestWorkerLeaveResetAgainTellsTheHubOfAnEarlierReset(t *testing.T) {
	dir := t.TempDir()
	key := enrollAt(t, dir, "https://old.example:8443")
	runLeaveReset(t, dir, &leaveHub{t: t})
	if p := pendingIn(t, dir); len(p) != 1 {
		t.Fatalf("pending = %+v", p)
	}
	hub := &leaveHub{t: t, reply: proto.TypeWelcome}
	out := runLeaveReset(t, dir, hub)
	if !strings.Contains(out, "The old Hub removed this Worker.") {
		t.Fatalf("output:\n%s", out)
	}
	if keys, _, reasons := hub.seen(); len(keys) != 1 || !bytes.Equal(keys[0], key.Public()) || !slices.Equal(reasons, []string{ops.RetireReasonReset}) {
		t.Fatalf("connects %x, reasons %q", keys, reasons)
	}
	if p := pendingIn(t, dir); len(p) != 0 {
		t.Fatalf("pending = %+v", p)
	}
}

// `worker up --replace`: once the new Worker is live, the old Hub is asked
// with the old key and the reason replace; unreachable, the request stays in
// the new profile for its Worker service.
func TestWorkerLeaveReplaceTellsTheOldHubAfterTheCommit(t *testing.T) {
	for _, reply := range []string{proto.TypeWelcome, ""} {
		r := newReplaceRig(t)
		oldKey := enrollAt(t, r.stateDir(), "https://old.example:8443")
		hub := &leaveHub{t: t, reply: reply}
		r.deps.replace.hubDialer = hub
		out, err := r.run(t, "--replace")
		if err != nil {
			t.Fatalf("reply %q: %v\n%s", reply, err, out)
		}
		keys, urls, reasons := hub.seen()
		if len(keys) != 1 || !bytes.Equal(keys[0], oldKey.Public()) || urls[0] != "https://old.example:8443" {
			t.Fatalf("reply %q: connects: keys %x urls %q", reply, keys, urls)
		}
		p := pendingIn(t, r.stateDir())
		if reply == proto.TypeWelcome {
			if !strings.Contains(out, "The old Hub removed this Worker.") || !slices.Equal(reasons, []string{ops.RetireReasonReplace}) || len(p) != 0 {
				t.Fatalf("reachable: reasons %q pending %+v output:\n%s", reasons, p, out)
			}
			continue
		}
		if !strings.Contains(out, "The old Hub was not reached") || len(p) != 1 ||
			!bytes.Equal(p[0].Key.Public(), oldKey.Public()) || p[0].Reason != ops.RetireReasonReplace {
			t.Fatalf("unreachable: pending %+v output:\n%s", p, out)
		}
	}
}

// A replacement that fails restores the old Worker, which stays enrolled at
// its Hub: nothing is retired and no request is kept.
func TestWorkerLeaveReplaceThatFailsTellsTheOldHubNothing(t *testing.T) {
	r := newReplaceRig(t)
	enrollAt(t, r.stateDir(), "https://old.example:8443")
	hub := &leaveHub{t: t, reply: proto.TypeWelcome}
	r.deps.replace.hubDialer = hub
	r.hook("enroll", func(agent.Settings) error { return errors.New("the invitation was refused") })
	if _, err := r.run(t, "--replace"); err == nil || !strings.Contains(err.Error(), "old Worker was kept") {
		t.Fatalf("err = %v", err)
	}
	if keys, _, _ := hub.seen(); len(keys) != 0 {
		t.Fatalf("the old Hub was asked to retire the restored Worker")
	}
	if p := pendingIn(t, r.stateDir()); len(p) != 0 {
		t.Fatalf("pending = %+v", p)
	}
	if _, err := os.Stat(filepath.Join(r.stateDir(), agent.WorkerKeyFile)); err != nil {
		t.Fatalf("the old key is gone: %v", err)
	}
}

// The enrollment is read from the stopped copy: an old Worker that paired
// after the detection (while the operator answered) is still told about.
func TestWorkerLeaveReplaceReadsTheEnrollmentFromTheStoppedCopy(t *testing.T) {
	r := newReplaceRig(t)
	hub := &leaveHub{t: t, reply: proto.TypeWelcome}
	r.deps.replace.hubDialer = hub
	var oldKey *identity.Key
	stop := r.deps.replace.stopOld
	r.deps.replace.stopOld = func(ctx context.Context, w io.Writer) error {
		oldKey = enrollAt(t, r.stateDir(), "https://old.example:8443")
		return stop(ctx, w)
	}
	out, err := r.run(t, "--replace")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if keys, _, reasons := hub.seen(); len(keys) != 1 || !bytes.Equal(keys[0], oldKey.Public()) || !slices.Equal(reasons, []string{ops.RetireReasonReplace}) {
		t.Fatalf("keys %x reasons %q output:\n%s", keys, reasons, out)
	}
}

// An enrolled copy whose identity cannot be kept (no Hub address recorded)
// stops the replacement before the new Worker starts: the old Worker is kept.
func TestWorkerLeaveReplaceRollsBackWhenTheIdentityCannotBeKept(t *testing.T) {
	r := newReplaceRig(t)
	enrollAt(t, r.stateDir(), "")
	hub := &leaveHub{t: t, reply: proto.TypeWelcome}
	r.deps.replace.hubDialer = hub
	started := false
	r.hook("enroll", func(agent.Settings) error { started = true; return nil })
	out, err := r.run(t, "--replace")
	if err == nil || !strings.Contains(err.Error(), "old Worker was kept") {
		t.Fatalf("err = %v\n%s", err, out)
	}
	if started {
		t.Fatal("the new Worker started")
	}
	if _, serr := os.Stat(filepath.Join(r.stateDir(), agent.WorkerKeyFile)); serr != nil {
		t.Fatalf("the old key is gone: %v", serr)
	}
	if keys, _, _ := hub.seen(); len(keys) != 0 {
		t.Fatal("the old Hub was contacted")
	}
}

// The old identity is a pending revocation of the new profile before the new
// Worker starts, so an exit after the commit leaves it with the profile that
// stays; the new Worker service holds it back while the replacement can still
// roll back.
func TestWorkerLeaveReplaceKeepsTheOldIdentityBeforeTheNewWorkerStarts(t *testing.T) {
	r := newReplaceRig(t)
	dir := r.stateDir()
	oldKey := enrollAt(t, dir, "https://old.example:8443")
	hub := &leaveHub{t: t, reply: proto.TypeWelcome}
	r.deps.replace.hubDialer = hub
	var checked error
	r.hook("enroll", func(s agent.Settings) error {
		p := pendingIn(t, dir)
		if len(p) != 1 || !bytes.Equal(p[0].Key.Public(), oldKey.Public()) || p[0].Reason != ops.RetireReasonReplace {
			checked = fmt.Errorf("pending in the new profile at its start = %+v", p)
			return checked
		}
		ret, err := agent.NewRetirer(agent.RetirerConfig{Store: agent.NewRetiredStore(dir), Dialer: hub})
		if err != nil {
			return err
		}
		if n, err := ret.RunOnce(context.Background()); n != 1 || err != nil {
			checked = fmt.Errorf("RunOnce during the replacement = %d, %v", n, err)
			return checked
		}
		if keys, _, _ := hub.seen(); len(keys) != 0 {
			checked = errors.New("the old Hub was contacted before the commit")
			return checked
		}
		return nil
	})
	out, err := r.run(t, "--replace")
	if err != nil || checked != nil {
		t.Fatalf("%v / %v\n%s", err, checked, out)
	}
	if keys, _, reasons := hub.seen(); len(keys) != 1 || !slices.Equal(reasons, []string{ops.RetireReasonReplace}) {
		t.Fatalf("after the commit: keys %x reasons %q", keys, reasons)
	}
	if _, err := os.Lstat(dir + replaceBackupSuffix); !os.IsNotExist(err) {
		t.Fatalf("the copy stays: %v", err)
	}
}

// A revocation that an interrupted reset staged beside the still valid
// enrollment is settled in the stopped profile before it is copied: the new
// Worker never carries it, and the old identity is retired only after the
// commit.
func TestWorkerLeaveReplaceSettlesAStagedRevocationBeforeTheCopy(t *testing.T) {
	r := newReplaceRig(t)
	dir := r.stateDir()
	enrollAt(t, dir, "https://old.example:8443")
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rec, ok, err := agent.LeavingIdentity(context.Background(), st, dir, ops.RetireReasonReset)
	_ = st.Close()
	if err != nil || !ok {
		t.Fatalf("LeavingIdentity = %v, %v", ok, err)
	}
	if err := agent.NewRetiredStore(dir).Stage(rec); err != nil {
		t.Fatal(err)
	}
	r.hook("enroll", func(agent.Settings) error {
		if m, _ := filepath.Glob(filepath.Join(dir, "retired", "*.staged")); len(m) != 0 {
			return errors.New("the new profile carries a staged revocation")
		}
		for _, p := range pendingIn(t, dir) {
			if p.Reason != ops.RetireReasonReplace {
				return errors.New("the new profile carries the revocation the interrupted reset staged")
			}
		}
		return errors.New("the invitation was refused")
	})
	if _, err := r.run(t, "--replace"); err == nil || !strings.Contains(err.Error(), "the invitation was refused") {
		t.Fatalf("err = %v", err)
	}
	if p := pendingIn(t, dir); len(p) != 0 {
		t.Fatalf("the restored profile has pending revocations: %+v", p)
	}
}
