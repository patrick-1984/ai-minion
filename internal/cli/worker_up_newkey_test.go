package cli

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// retireDialer is the Hub of the old key: it records the key, the Hub address
// and the pin of every connect, and answers with reply, or fails with err when
// reply is nil (a Hub that cannot be reached).
type retireDialer struct {
	mu    sync.Mutex
	keys  [][]byte
	urls  []string
	pins  []identity.Pin
	reply *agent.Reply
	err   error
	// revoke answers with a revoke the Hub signed (the key is tombstoned).
	revoke bool
	// failFirst fails that many connects first (an unreachable Hub).
	failFirst int
}

func (d *retireDialer) Connect(_ context.Context, p agent.ConnectParams) (*agent.Attempt, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.keys = append(d.keys, append([]byte(nil), p.Key.Public()...))
	d.urls = append(d.urls, p.HubURL)
	d.pins = append(d.pins, p.Pin)
	if d.failFirst > 0 {
		d.failFirst--
		return nil, errors.New("dial the hub: connection refused")
	}
	if d.revoke {
		pub, priv, _ := ed25519.GenerateKey(nil)
		hash := bytes.Repeat([]byte{4}, 32)
		sig, err := identity.Sign(priv, identity.PurposeRevoke, hash)
		if err != nil {
			return nil, err
		}
		return &agent.Attempt{Pin: p.Pin, OpPub: pub, TranscriptHash: hash, Reply: agent.Reply{Type: proto.TypeRevoke, RevokeSig: sig}}, nil
	}
	if d.reply == nil {
		return nil, d.err
	}
	return &agent.Attempt{Pin: p.Pin, Reply: *d.reply}, nil
}

func (d *retireDialer) calls() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.keys)
}

// keyCodeDialer is a fakeCodeDialer that records the Worker key of every
// enrollment.
type keyCodeDialer struct {
	*fakeCodeDialer
	mu      sync.Mutex
	keys    [][]byte
	expects []identity.FingerprintMatcher
}

func (d *keyCodeDialer) Enroll(ctx context.Context, p agent.CodeParams) (*agent.CodeOutcome, error) {
	d.mu.Lock()
	d.keys = append(d.keys, append([]byte(nil), p.Key.Public()...))
	d.expects = append(d.expects, p.ExpectHub)
	d.mu.Unlock()
	return d.fakeCodeDialer.Enroll(ctx, p)
}

// workerKeyIn returns the public Worker key of the state in dir.
func workerKeyIn(t *testing.T, dir string) []byte {
	t.Helper()
	k, err := identity.LoadKey(filepath.Join(dir, agent.WorkerKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	return k.Public()
}

// newKeyFixture is a "worker up" for ann whose Worker is enrolled with the
// Hub of the tests, a terminal on which the person types typed (none when
// typed is empty), the Hub of the code and the Hub of the old key, which knows
// the old key no more (the old key needs no retirement there).
func newKeyFixture(t *testing.T, typed string) (*upFixture, *keyCodeDialer, *codeTTY, *retireDialer, []byte) {
	t.Helper()
	f, d, tty := codeFixture(t)
	tty.typed, tty.noTTY = typed, typed == ""
	kd := &keyCodeDialer{fakeCodeDialer: d}
	hub := &retireDialer{reply: &agent.Reply{Type: proto.TypeNotEnrolled}}
	f.deps.codes.dialer, f.deps.codes.hubDialer, f.deps.codes.retireWait, f.deps.codes.probe = kd, hub, time.Second, probeOK
	enrollForTest(t, f.stateDir())
	return f, kd, tty, hub, workerKeyIn(t, f.stateDir())
}

// probeOK is a Hub check before the renewal that passes.
func probeOK(context.Context, string, ed25519.PublicKey, transport.Ratchet, *identity.PairingCode) error {
	return nil
}

// unchanged fails the test when the Worker in f was touched: its key, its
// enrollment, the Hubs or the service.
func unchanged(t *testing.T, f *upFixture, kd *keyCodeDialer, hub *retireDialer, oldKey []byte) {
	t.Helper()
	if !bytes.Equal(workerKeyIn(t, f.stateDir()), oldKey) {
		t.Error("the Worker key was replaced")
	}
	if _, ok := codeEnrollment(t, f.stateDir()); !ok {
		t.Error("the enrollment was removed")
	}
	if codes, _ := kd.seen(); len(codes) != 0 || hub.calls() != 0 {
		t.Errorf("the Hub was asked: codes %v, retirements %d", codes, hub.calls())
	}
	if len(f.runCalls()) != 0 {
		t.Errorf("the service was changed: %v", f.runCalls())
	}
}

// --new-key with an invitation code: the command asks first, gives the Worker
// a new key, retires the old key at the Hub of the enrollment (connecting with
// the old key and the old pin), and enrolls the new key with the code before
// the service is installed.
func TestWorkerNewKeyRenewsRetiresAndEnrollsWithACode(t *testing.T) {
	f, kd, tty, hub, oldKey := newKeyFixture(t, "y\n")
	hub.revoke = true
	oldEnr, _ := codeEnrollment(t, f.stateDir())
	out, err := f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--share-existing", "later", "--code", testInvitationCode)
	if err != nil {
		t.Fatalf("worker up --new-key: %v\nstderr: %s\n%s", err, f.stderr, out)
	}
	if q := tty.out.String(); !strings.Contains(q, "This Worker is enrolled with the Hub at "+testCodeHub) || !strings.Contains(q, "Continue? [y/N]") {
		t.Errorf("the terminal showed %q", q)
	}
	newKey := workerKeyIn(t, f.stateDir())
	if bytes.Equal(newKey, oldKey) {
		t.Fatal("the Worker key was not replaced")
	}
	if hub.calls() != 1 || !bytes.Equal(hub.keys[0], oldKey) || hub.urls[0] != testCodeHub || !bytes.Equal(hub.pins[0].Pub, oldEnr.Pin.Pub) {
		t.Fatalf("the old key must be retired once at its Hub with its pin: keys %x urls %v", hub.keys, hub.urls)
	}
	if pending, err := agent.NewRetiredStore(f.stateDir()).List(); err != nil || len(pending) != 0 {
		t.Errorf("pending revocations %v, %v", pending, err)
	}
	if codes, _ := kd.seen(); len(codes) != 1 || codes[0] != testCodeCanonical || len(kd.keys) != 1 || !bytes.Equal(kd.keys[0], newKey) {
		t.Fatalf("the code must enroll the new key: codes %v", codes)
	}
	if len(kd.expects) != 1 || !kd.expects[0].Full() || !kd.expects[0].Matches(oldEnr.Pin.Pub) {
		t.Fatalf("the new key must enroll only with the Hub key of the old enrollment: %v", kd.expects)
	}
	if enr, ok := codeEnrollment(t, f.stateDir()); !ok || enr.Check() != store.HubCheckCode {
		t.Errorf("enrollment %+v (%v)", enr, ok)
	}
	inOrder(t, out, "Created a new Worker key and ended the old enrollment.", "The old key was revoked at the Hub.",
		"Hub checked by invitation code.", "Settings saved to")
	if len(f.runCalls()) == 0 {
		t.Error("no service was installed after the enrollment")
	}
	texts := stateTexts(f.stateDir())
	texts["stdout"], texts["stderr"], texts["tty"] = out, f.stderr.String(), tty.out.String()
	noCodeIn(t, texts)
}

// --new-key with a registration: the old key is retired, and the registration
// runs with the new key.
func TestWorkerNewKeyRenewsRetiresAndRegisters(t *testing.T) {
	tty := &codeTTY{typed: "y\n"}
	reg := approvedRegistration(t)
	reg.result = &agent.RegisterResult{Enrollment: agent.Enrollment{Name: "build-box"}}
	f, _ := regFixture(t, tty, reg, nil)
	hub := &retireDialer{reply: &agent.Reply{Type: proto.TypeNotEnrolled}}
	f.deps.codes.hubDialer, f.deps.codes.retireWait, f.deps.codes.probe = hub, time.Second, probeOK
	var regKey []byte
	f.deps.codes.registration = func(cfg agent.RegisterConfig) (func(context.Context) (agent.RegisterResult, error), registrationViews, error) {
		if k, err := cfg.Enrollment.LoadKey(); err == nil {
			regKey = k.Public()
		}
		return reg.make(cfg)
	}
	enrollForTest(t, f.stateDir())
	oldKey := workerKeyIn(t, f.stateDir())
	out, err := f.runIn(readFailer{t}, "--new-key", "--register", "--server", regHub, "--share-existing", "later", "--name", "build-box")
	if err != nil {
		t.Fatalf("worker up --new-key --register: %v\nstderr: %s\n%s", err, f.stderr, out)
	}
	if !strings.Contains(tty.out.String(), "Continue? [y/N]") {
		t.Errorf("the terminal showed %q", tty.out.String())
	}
	newKey := workerKeyIn(t, f.stateDir())
	if bytes.Equal(newKey, oldKey) || !bytes.Equal(regKey, newKey) {
		t.Fatal("the registration must run with a new Worker key")
	}
	if hub.calls() != 1 || !bytes.Equal(hub.keys[0], oldKey) || hub.urls[0] != regHub {
		t.Fatalf("the old key must be retired once at its Hub: keys %x urls %v", hub.keys, hub.urls)
	}
	if _, started, _, _ := reg.seen(); started != 1 {
		t.Errorf("registrations started: %d", started)
	}
	// not_enrolled: the Hub does not know the key, which is not a revocation.
	inOrder(t, out, "Created a new Worker key and ended the old enrollment.", "The Hub does not know the old key",
		"Registered as build-box.", "Settings saved to")
	if strings.Contains(out, "revoked at the Hub") {
		t.Errorf("a not_enrolled answer was reported as a revocation:\n%s", out)
	}
	if len(f.runCalls()) == 0 {
		t.Error("no service was installed after the registration")
	}
}

// The question comes first: No, the end of the input, or no terminal at all
// change nothing, read no code and ask no Hub.
func TestWorkerNewKeyAsksFirst(t *testing.T) {
	for _, typed := range []string{"n\n", "\n", "nope"} {
		f, kd, _, hub, oldKey := newKeyFixture(t, typed)
		_, err := f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--share-existing", "later", "--code", testInvitationCode)
		if !errors.Is(err, errNewKeyDeclined) {
			t.Fatalf("%q: err = %v", typed, err)
		}
		unchanged(t, f, kd, hub, oldKey)
	}

	f, kd, _, hub, oldKey := newKeyFixture(t, "")
	_, err := f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--share-existing", "later", "--code", testInvitationCode)
	if err == nil || !strings.Contains(err.Error(), "no terminal") || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("without a terminal: err = %v", err)
	}
	unchanged(t, f, kd, hub, oldKey)
}

// A Hub that cannot be reached keeps the old key as a pending revocation for
// the Worker service; the new key is enrolled all the same.
func TestWorkerNewKeyKeepsTheRevocationPendingWhileTheHubIsUnreachable(t *testing.T) {
	f, kd, _, hub, oldKey := newKeyFixture(t, "y\n")
	hub.reply, hub.err = nil, errors.New("dial the hub: connection refused")
	out, err := f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--share-existing", "later", "--code", testInvitationCode)
	if err != nil {
		t.Fatalf("worker up --new-key: %v\n%s", err, out)
	}
	if !strings.Contains(out, "could not revoke the old key yet") || !strings.Contains(out, "whenever it runs (`minion worker run`).") {
		t.Errorf("output:\n%s", out)
	}
	pending, err := agent.NewRetiredStore(f.stateDir()).List()
	if err != nil || len(pending) != 1 || !bytes.Equal(pending[0].Key.Public(), oldKey) || pending[0].HubURL != testCodeHub {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	if codes, _ := kd.seen(); len(codes) != 1 || bytes.Equal(kd.keys[0], oldKey) {
		t.Fatalf("the new key must be enrolled: codes %v", codes)
	}
}

// A Worker that is not enrolled is not asked: it gets a new key, and no Hub
// is asked to retire anything.
func TestWorkerNewKeyOnAWorkerThatIsNotEnrolled(t *testing.T) {
	f, kd, tty, hub, oldKey := newKeyFixture(t, "")
	st, err := store.OpenContext(context.Background(), f.stateDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agent.NewEnrollments(st, f.stateDir()).Wipe(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	out, err := f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--share-existing", "later", "--code", testInvitationCode)
	if err != nil {
		t.Fatalf("worker up --new-key: %v\n%s", err, out)
	}
	if tty.opened != 0 || hub.calls() != 0 {
		t.Errorf("asked %d times, retirements %d", tty.opened, hub.calls())
	}
	if newKey := workerKeyIn(t, f.stateDir()); bytes.Equal(newKey, oldKey) || len(kd.keys) != 1 || !bytes.Equal(kd.keys[0], newKey) {
		t.Fatal("the code must enroll a new key")
	}
	inOrder(t, out, "Created a new Worker key.", "Hub checked by invitation code.")
}

// --new-key renews the key at the Hub the Worker is enrolled with, and only
// with a code or a registration: everything else is refused before anything
// is asked, read or changed.
func TestWorkerNewKeyRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		env  map[string]string
		want string
	}{
		"with --replace":        {args: []string{"--server", testCodeHub, "--replace"}, want: "--replace"},
		"with an invite key":    {env: map[string]string{"MINION_INVITE_KEY_FILE": "/run/secrets/invite"}, args: []string{"--server", testCodeHub}, want: "invitation key"},
		"another Hub":           {args: []string{"--server", "https://other.example:9443"}, want: "already enrolled with the Hub at " + testCodeHub},
		"without a Hub address": {want: "no Hub address"},
	} {
		t.Run(name, func(t *testing.T) {
			f, kd, tty, hub, oldKey := newKeyFixture(t, "y\n")
			for k, v := range tc.env {
				f.env[k] = v
			}
			args := append([]string{"--new-key", "--share-existing", "later", "--code", testInvitationCode}, tc.args...)
			if _, err := f.runIn(readFailer{t}, args...); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if tty.opened != 0 {
				t.Error("the terminal was asked")
			}
			unchanged(t, f, kd, hub, oldKey)
		})
	}

	// An enrollment that recorded no Hub (an older release) cannot retire its
	// key there: refused before the question.
	f, kd, tty, hub, oldKey := newKeyFixture(t, "y\n")
	if err := os.Remove(filepath.Join(f.stateDir(), agent.EnrollmentHubFile)); err != nil {
		t.Fatal(err)
	}
	_, err := f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--share-existing", "later", "--code", testInvitationCode)
	if !errors.Is(err, agent.ErrUnknownEnrollmentHub) || tty.opened != 0 {
		t.Fatalf("err = %v, asked %d times", err, tty.opened)
	}
	unchanged(t, f, kd, hub, oldKey)
}

// The foreground Worker gets its new key and is enrolled with the code before
// it starts.
func TestWorkerNewKeyForeground(t *testing.T) {
	env := map[string]string{}
	deps, p, _ := foregroundFixture(t, env)
	dir := env["MINION_STATE_DIR"]
	enrollForTest(t, dir)
	oldKey := workerKeyIn(t, dir)
	kd := &keyCodeDialer{fakeCodeDialer: &fakeCodeDialer{}}
	hub := &retireDialer{reply: &agent.Reply{Type: proto.TypeNotEnrolled}}
	deps.codes = workerCodeDeps{tty: (&codeTTY{typed: "y\n"}).open, dialer: kd, hubDialer: hub, retireWait: time.Second, probe: probeOK}
	cancel, wait, out := startUp(t, deps, p, "--foreground", "--new-key", "--server", testCodeHub, "--share-existing", "later",
		"--code", testInvitationCode)
	cancel()
	if err := wait(); err != nil {
		t.Fatal(err)
	}
	newKey := workerKeyIn(t, dir)
	if bytes.Equal(newKey, oldKey) || len(kd.keys) != 1 || !bytes.Equal(kd.keys[0], newKey) {
		t.Fatal("the code must enroll a new key")
	}
	if hub.calls() != 1 || !bytes.Equal(hub.keys[0], oldKey) {
		t.Fatalf("the old key must be retired once: %x", hub.keys)
	}
	inOrder(t, out.String(), "Created a new Worker key and ended the old enrollment.", "Hub checked by invitation code")
}

// The helper that enrolls another user's Worker as that user is told to
// renew the key first, only together with a code or a registration.
func TestWorkerNewKeyHelperArgs(t *testing.T) {
	code := mustCode(t)
	front := &regFront{until: untilAwaitingApproval, browser: openBrowser}
	for _, tc := range []struct {
		in   ownerHookInput
		want []string
	}{
		{ownerHookInput{newKey: true}, nil},
		{ownerHookInput{code: &code, newKey: true, front: front}, []string{"--new-key", "--register-until", "approval"}},
		{ownerHookInput{register: true, newKey: true, front: front}, []string{"--register", "--new-key", "--register-until", "approval"}},
	} {
		if got := tc.in.helperArgs(); !slices.Equal(got, tc.want) {
			t.Errorf("%+v: %v, want %v", tc.in, got, tc.want)
		}
	}
}

// Gate fixes of E6: what --new-key checks before it changes the Worker.
func TestWorkerNewKeyChecksBeforeTheRenewal(t *testing.T) {
	// A malformed Hub fingerprint stops before the old key is retired.
	f, kd, _, hub, oldKey := newKeyFixture(t, "y\n")
	if _, err := f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--hub-fingerprint", "not-a-fingerprint",
		"--share-existing", "later", "--code", testInvitationCode); err == nil {
		t.Fatal("a malformed Hub fingerprint was accepted")
	}
	unchanged(t, f, kd, hub, oldKey)

	// Settings that name another Hub than the enrollment recorded: the old key
	// would be retired at one Hub and the new one enrolled at another.
	f, kd, tty, hub, oldKey := newKeyFixture(t, "y\n")
	file, err := config.LoadFile(filepath.Join(f.stateDir(), workerConfigName))
	if err != nil {
		t.Fatal(err)
	}
	file.Set(config.KeyServer, "https://other.example:9443")
	if err := file.Save(); err != nil {
		t.Fatal(err)
	}
	_, err = f.runIn(readFailer{t}, "--new-key", "--share-existing", "later", "--code", testInvitationCode)
	if err == nil || !strings.Contains(err.Error(), "enrolled with the Hub at "+testCodeHub) || tty.opened != 0 {
		t.Fatalf("err = %v, asked %d times", err, tty.opened)
	}
	unchanged(t, f, kd, hub, oldKey)

	// Enrolled after the check found it not enrolled (and so did not ask).
	dir := t.TempDir()
	c := &upCode{newKey: true, renewDir: dir}
	if err := c.newKeyBound(context.Background(), &upState{dir: dir}); err != nil {
		t.Fatal(err)
	}
	enrollForTest(t, dir)
	if err := c.newKeyBound(context.Background(), &upState{dir: dir}); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("err = %v", err)
	}
	if err := c.newKeyBound(context.Background(), &upState{dir: t.TempDir()}); err == nil {
		t.Fatal("another state directory passed")
	}
}

// A retry of an enrollment whose reply was lost keeps the key the Hub
// admitted: the code belongs to it.
func TestWorkerNewKeyKeepsTheKeyOfAnEnrollmentUnderWay(t *testing.T) {
	f, kd, _, hub, oldKey := newKeyFixture(t, "")
	st, err := store.OpenContext(context.Background(), f.stateDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agent.NewEnrollments(st, f.stateDir()).Wipe(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveEnrollResume(context.Background(), store.EnrollResume{HubURL: testCodeHub, PairingID: mustCode(t).PairingID(),
		RootPub: bytes.Repeat([]byte{9}, 32), Serial: 1, CertSHA256: bytes.Repeat([]byte{1}, 32)}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	out, err := f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--share-existing", "later", "--code", testInvitationCode)
	if err != nil {
		t.Fatalf("worker up --new-key: %v\n%s", err, out)
	}
	if !bytes.Equal(workerKeyIn(t, f.stateDir()), oldKey) || len(kd.keys) != 1 || !bytes.Equal(kd.keys[0], oldKey) || hub.calls() != 0 {
		t.Fatal("the key of the enrollment under way must be kept and enrolled")
	}
	inOrder(t, out, "Kept the Worker key", "Hub checked by invitation code.")
}

// An enrolled Worker whose key file is missing has no old key to retire at
// the Hub: --new-key stops and changes nothing.
func TestWorkerNewKeyWithoutTheOldKeyFile(t *testing.T) {
	f, kd, _, hub, _ := newKeyFixture(t, "y\n")
	if err := os.Remove(filepath.Join(f.stateDir(), agent.WorkerKeyFile)); err != nil {
		t.Fatal(err)
	}
	out, err := f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--share-existing", "later", "--code", testInvitationCode)
	if err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("err = %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(f.stateDir(), agent.WorkerKeyFile)); !os.IsNotExist(err) || len(kd.keys) != 0 || hub.calls() != 0 {
		t.Errorf("a new key was created or enrolled: %v\n%s", err, out)
	}
	if _, ok := codeEnrollment(t, f.stateDir()); !ok {
		t.Error("the enrollment was ended")
	}
}

// A registration that waits may still be approved at its Hub, which would
// then admit the key: --new-key does not replace that key while it runs, and
// its message holds in every state of the request (no advice to reset, no
// rerun that would send the key with the code).
func TestWorkerNewKeyWithACodeNextToAWaitingRegistration(t *testing.T) {
	for _, hubURL := range []string{testCodeHub, "https://hub-b.example:8443"} {
		f, kd, _, hub, oldKey := newKeyFixture(t, "")
		st, err := store.OpenContext(context.Background(), f.stateDir())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := agent.NewEnrollments(st, f.stateDir()).Wipe(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveRegisterResume(context.Background(), store.RegisterResume{HubURL: hubURL, RootPub: bytes.Repeat([]byte{9}, 32),
			Serial: 1, CertSHA256: bytes.Repeat([]byte{1}, 32), Basis: store.RegisterBasisTLS, RequestID: "req-1",
			Nonce: bytes.Repeat([]byte{2}, 32), State: store.RegisterAwaitingApproval}); err != nil {
			t.Fatal(err)
		}
		_ = st.Close()
		out, err := f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--share-existing", "later", "--code", testInvitationCode)
		if err == nil || !strings.Contains(err.Error(), "Finish the registration or let it end, then run the command again. Nothing was changed") ||
			strings.Contains(err.Error(), "reset") || strings.Contains(err.Error(), "without --new-key") {
			t.Fatalf("err = %v\n%s", err, out)
		}
		if !bytes.Equal(workerKeyIn(t, f.stateDir()), oldKey) || len(kd.keys) != 0 || hub.calls() != 0 {
			t.Fatal("the key was replaced, enrolled or retired")
		}
	}
}

// The foreground --new-key stops before the renewal while a Worker runs on
// the same state.
func TestWorkerNewKeyForegroundNextToARunningWorker(t *testing.T) {
	env := map[string]string{}
	deps, _, _ := foregroundFixture(t, env)
	dir := env["MINION_STATE_DIR"]
	enrollForTest(t, dir)
	oldKey := workerKeyIn(t, dir)
	lock, err := agent.LockLifecycle(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	hub := &retireDialer{reply: &agent.Reply{Type: proto.TypeNotEnrolled}}
	deps.codes = workerCodeDeps{tty: (&codeTTY{typed: "y\n"}).open, dialer: &fakeCodeDialer{}, hubDialer: hub, retireWait: time.Second}
	root := &cobra.Command{Use: "minion", SilenceUsage: true, SilenceErrors: true}
	workerCommand(root).AddCommand(newWorkerUpCmd(deps))
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"worker", "up", "--foreground", "--new-key", "--accept-usage", "--server", testCodeHub, "--share-existing",
		"later", "--code", testInvitationCode})
	if err := root.ExecuteContext(context.Background()); !errors.Is(err, agent.ErrStateInUse) {
		t.Fatalf("err = %v", err)
	}
	if !bytes.Equal(workerKeyIn(t, dir), oldKey) || hub.calls() != 0 {
		t.Error("the Worker key was replaced next to a running Worker")
	}
	// The usage acceptance was not staged for the running (old) enrollment.
	if n := usageIntents(t, dir); n != 0 {
		t.Errorf("usage intents staged: %d", n)
	}
}

// Settings that name another Hub by the time of the renewal (changed while
// the question was open) stop it before the old key is retired.
func TestWorkerNewKeyRechecksTheHubAtTheRenewal(t *testing.T) {
	dir := t.TempDir()
	enrollForTest(t, dir)
	oldKey := workerKeyIn(t, dir)
	hub := &retireDialer{reply: &agent.Reply{Type: proto.TypeNotEnrolled}}
	s := agent.Settings{WorkerCore: config.WorkerCore{StateDir: dir, Name: "build-box"},
		Resolver: &config.Resolver{Role: config.ScopeWorker, Flags: config.MapSource{config.KeyServer: "https://other.example:9443"}}}
	var out bytes.Buffer
	_, _, _, err := renewWorkerKey(context.Background(), s, workerCodeDeps{hubDialer: hub, retireWait: time.Second, probe: probeOK}, nil, &out)
	if err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("err = %v\n%s", err, &out)
	}
	if !bytes.Equal(workerKeyIn(t, dir), oldKey) || hub.calls() != 0 {
		t.Error("the Worker key was replaced")
	}
	if _, ok := codeEnrollment(t, dir); !ok {
		t.Error("the enrollment was ended")
	}
}

// The key of an enrollment under way is kept only for the same invitation
// code at the same Hub endpoint (https and wss name one endpoint); another
// code gets the new key.
func TestWorkerNewKeyMatchesTheEnrollmentUnderWay(t *testing.T) {
	for _, tc := range []struct {
		name, hub, pairingID string
		keep                 bool
	}{
		{"the same code at the wss address", "wss://hub.example:8443", mustCode(t).PairingID(), true},
		{"another code at the same Hub", testCodeHub, identity.NewPairingCode().PairingID(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, kd, _, _, oldKey := newKeyFixture(t, "")
			st, err := store.OpenContext(context.Background(), f.stateDir())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := agent.NewEnrollments(st, f.stateDir()).Wipe(context.Background()); err != nil {
				t.Fatal(err)
			}
			if err := st.SaveEnrollResume(context.Background(), store.EnrollResume{HubURL: tc.hub, PairingID: tc.pairingID,
				RootPub: bytes.Repeat([]byte{9}, 32), Serial: 1, CertSHA256: bytes.Repeat([]byte{1}, 32)}); err != nil {
				t.Fatal(err)
			}
			_ = st.Close()
			out, err := f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--share-existing", "later", "--code", testInvitationCode)
			if err != nil {
				t.Fatalf("worker up --new-key: %v\n%s", err, out)
			}
			if kept := bytes.Equal(workerKeyIn(t, f.stateDir()), oldKey); kept != tc.keep || len(kd.keys) != 1 ||
				bytes.Equal(kd.keys[0], oldKey) != tc.keep {
				t.Fatalf("old key kept = %v, want %v\n%s", kept, tc.keep, out)
			}
		})
	}
}

// Before the old key is retired, the Hub is checked: a Hub that cannot take
// the code or the registration (an older release), another Hub key at the
// address, or a hub_fingerprint that is not the enrolled Hub key stop the
// renewal with nothing changed.
func TestWorkerNewKeyChecksTheHubBeforeRetiring(t *testing.T) {
	f, kd, _, hub, oldKey := newKeyFixture(t, "y\n")
	var probed []string
	f.deps.codes.probe = func(_ context.Context, hubURL string, root ed25519.PublicKey, _ transport.Ratchet, code *identity.PairingCode) error {
		probed = append(probed, hubURL)
		if code == nil || code.Canonical() != testCodeCanonical {
			t.Errorf("probed with code %v", code)
		}
		return agent.ErrHubWithoutCodes
	}
	_, err := f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--share-existing", "later", "--code", testInvitationCode)
	if !errors.Is(err, agent.ErrHubWithoutCodes) || !strings.Contains(err.Error(), "nothing was changed") || len(probed) != 1 {
		t.Fatalf("err = %v, probed %v", err, probed)
	}
	unchanged(t, f, kd, hub, oldKey)

	f, kd, _, hub, oldKey = newKeyFixture(t, "y\n")
	other, _ := identity.GenerateKey()
	_, err = f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--hub-fingerprint", string(other.Fingerprint()),
		"--share-existing", "later", "--code", testInvitationCode)
	if err == nil || !strings.Contains(err.Error(), "hub_fingerprint") || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("another hub_fingerprint: err = %v", err)
	}
	unchanged(t, f, kd, hub, oldKey)
}

// A1-1: --new-key --register keeps the working key when the Hub refuses the
// check because self-registration is off, or cannot make the check (an older
// Hub): no new key, no retirement, no registration, the enrollment stays.
func TestWorkerNewKeyRegisterKeepsTheKeyWhenRegistrationIsOff(t *testing.T) {
	for _, refusal := range []error{agent.ErrProbeRegistrationDisabled, agent.ErrProbeRegisterUnchecked} {
		reg := approvedRegistration(t)
		f, _ := regFixture(t, &codeTTY{typed: "y\n"}, reg, nil)
		hub := &retireDialer{reply: &agent.Reply{Type: proto.TypeNotEnrolled}}
		probed := 0
		f.deps.codes.hubDialer, f.deps.codes.retireWait = hub, time.Second
		f.deps.codes.probe = func(_ context.Context, _ string, _ ed25519.PublicKey, _ transport.Ratchet, code *identity.PairingCode) error {
			probed++
			if code != nil {
				t.Errorf("probed with a code")
			}
			return refusal
		}
		registered := false
		f.deps.codes.registration = func(cfg agent.RegisterConfig) (func(context.Context) (agent.RegisterResult, error), registrationViews, error) {
			registered = true
			return reg.make(cfg)
		}
		enrollForTest(t, f.stateDir())
		oldKey := workerKeyIn(t, f.stateDir())
		_, err := f.runIn(readFailer{t}, "--new-key", "--register", "--server", regHub, "--share-existing", "later", "--name", "build-box")
		if !errors.Is(err, refusal) || !strings.Contains(err.Error(), "nothing was changed") || probed != 1 {
			t.Fatalf("err = %v, probed %d", err, probed)
		}
		if !bytes.Equal(workerKeyIn(t, f.stateDir()), oldKey) || registered || hub.calls() != 0 || len(f.runCalls()) != 0 {
			t.Fatalf("changed: key kept %v, registered %v, retirements %d, service %v",
				bytes.Equal(workerKeyIn(t, f.stateDir()), oldKey), registered, hub.calls(), f.runCalls())
		}
		if pending, err := agent.NewRetiredStore(f.stateDir()).List(); err != nil || len(pending) != 0 {
			t.Fatalf("pending revocations %v, %v", pending, err)
		}
	}
}

// An enrollment that fails after the renewal says that the key was replaced.
func TestWorkerNewKeyErrorAfterTheRenewalSaysSo(t *testing.T) {
	f, kd, _, _, _ := newKeyFixture(t, "y\n")
	kd.err = errors.New("the Hub refused the code")
	_, err := f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--share-existing", "later", "--code", testInvitationCode)
	if err == nil || !strings.Contains(err.Error(), "already has its new key") {
		t.Fatalf("err = %v", err)
	}
}

// usageIntents counts the staged usage acceptances in the state of dir.
func usageIntents(t *testing.T, dir string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, store.DBFile)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM usage_registration_intent").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The foreground --new-key --accept-usage stages the acceptance after the
// renewal, for the new enrollment: it is still there when the code enrolls.
func TestWorkerNewKeyForegroundStagesUsageForTheNewEnrollment(t *testing.T) {
	env := map[string]string{}
	deps, _, _ := foregroundFixture(t, env)
	dir := env["MINION_STATE_DIR"]
	enrollForTest(t, dir)
	var seen atomic.Int64
	seen.Store(-1)
	kd := &keyCodeDialer{fakeCodeDialer: &fakeCodeDialer{}}
	deps.codes = workerCodeDeps{tty: (&codeTTY{typed: "y\n"}).open, dialer: enrollHook{kd, func() { seen.Store(int64(usageIntents(t, dir))) }},
		hubDialer: &retireDialer{reply: &agent.Reply{Type: proto.TypeNotEnrolled}}, retireWait: time.Second, probe: probeOK}
	root := &cobra.Command{Use: "minion", SilenceUsage: true, SilenceErrors: true}
	workerCommand(root).AddCommand(newWorkerUpCmd(deps))
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root.SetArgs([]string{"worker", "up", "--foreground", "--new-key", "--accept-usage", "--server", regHub, "--share-existing",
		"later", "--code", testInvitationCode})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = root.ExecuteContext(ctx)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for seen.Load() < 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	if n := seen.Load(); n != 1 {
		t.Fatalf("usage intents when the new key enrolled: %d", n)
	}
}

// enrollHook runs before each enrollment of its dialer.
type enrollHook struct {
	agent.CodeDialer
	before func()
}

func (h enrollHook) Enroll(ctx context.Context, p agent.CodeParams) (*agent.CodeOutcome, error) {
	h.before()
	return h.CodeDialer.Enroll(ctx, p)
}

// A registration that an invitation code started does not record the code:
// --new-key with a code stops instead of guessing whether it is the same one.
func TestWorkerNewKeyWithACodeNextToARegistrationFromACode(t *testing.T) {
	f, kd, _, _, oldKey := newKeyFixture(t, "")
	st, err := store.OpenContext(context.Background(), f.stateDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agent.NewEnrollments(st, f.stateDir()).Wipe(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRegisterResume(context.Background(), store.RegisterResume{HubURL: testCodeHub, RootPub: bytes.Repeat([]byte{9}, 32),
		Serial: 1, CertSHA256: bytes.Repeat([]byte{1}, 32), Basis: store.RegisterBasisCode, RequestID: "req-1",
		Nonce: bytes.Repeat([]byte{2}, 32), State: store.RegisterAwaitingApproval}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	_, err = f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--share-existing", "later", "--code", testInvitationCode)
	if err == nil || !strings.Contains(err.Error(), "Nothing was changed") {
		t.Fatalf("err = %v", err)
	}
	if !bytes.Equal(workerKeyIn(t, f.stateDir()), oldKey) || len(kd.keys) != 0 {
		t.Fatal("the key was replaced or enrolled")
	}
}

// An unfinished code exchange of the old key at another Hub: --new-key
// retires the old key there (the Hub may know it) and drops the record, so
// that the code enrolls the new key at the Hub of the command.
func TestWorkerNewKeyAfterAnUnfinishedExchangeAtAnotherHub(t *testing.T) {
	f, kd, _, hub, oldKey := newKeyFixture(t, "")
	st, err := store.OpenContext(context.Background(), f.stateDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agent.NewEnrollments(st, f.stateDir()).Wipe(context.Background()); err != nil {
		t.Fatal(err)
	}
	other := "https://hub-a.example:8443"
	if err := st.SaveEnrollResume(context.Background(), store.EnrollResume{HubURL: other, PairingID: mustCode(t).PairingID(),
		RootPub: bytes.Repeat([]byte{9}, 32), Serial: 1, CertSHA256: bytes.Repeat([]byte{1}, 32)}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	out, err := f.runIn(readFailer{t}, "--new-key", "--server", testCodeHub, "--share-existing", "later", "--code", testInvitationCode)
	if err != nil {
		t.Fatalf("worker up --new-key: %v\n%s", err, out)
	}
	if bytes.Equal(workerKeyIn(t, f.stateDir()), oldKey) || len(kd.keys) != 1 || bytes.Equal(kd.keys[0], oldKey) {
		t.Fatal("the code must enroll a new key")
	}
	if _, hubs := kd.seen(); len(hubs) != 1 || hubs[0] != testCodeHub {
		t.Fatalf("enrolled at %v", hubs)
	}
	// The admission under way may still be admitted at that Hub for a while,
	// so a not_enrolled answer is asked again (EnrollPending): every attempt
	// goes to that Hub with the old key.
	if hub.calls() < 1 {
		t.Fatalf("the old key must be retired at %s: %v", other, hub.urls)
	}
	for i, u := range hub.urls {
		if u != other || !bytes.Equal(hub.keys[i], oldKey) {
			t.Fatalf("the old key must be retired at %s: %v", other, hub.urls)
		}
	}
}

// A retirement whose first attempt failed is retried while the command runs
// (a registration can wait for its approval), until stop.
func TestWorkerNewKeyRetriesTheRetirementWhileTheCommandRuns(t *testing.T) {
	dir := t.TempDir()
	enrollForTest(t, dir)
	hub := &retireDialer{revoke: true, failFirst: 1}
	s := agent.Settings{WorkerCore: config.WorkerCore{StateDir: dir, Name: "build-box"},
		Resolver: &config.Resolver{Role: config.ScopeWorker, Flags: config.MapSource{config.KeyServer: regHub}}}
	var out bytes.Buffer
	_, stop, _, err := renewWorkerKey(context.Background(), s, workerCodeDeps{hubDialer: hub, retireWait: time.Second, probe: probeOK}, nil, &out)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if pending, err := agent.NewRetiredStore(dir).List(); err == nil && len(pending) == 0 {
			if hub.calls() < 2 {
				t.Fatalf("retired after %d attempts", hub.calls())
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the retirement was not retried: %d attempts\n%s", hub.calls(), &out)
}

// The key renewal hands the certificate memory of the ended enrollment to the
// Hub check and to the enrollment of the new key, so that neither accepts a
// Hub certificate that the retirement of the old key would refuse.
func TestWorkerNewKeyCarriesTheIncumbentCertificateMemory(t *testing.T) {
	dir := t.TempDir()
	enrollForTest(t, dir)
	enr := codeEnrollmentRatchet(t, dir)
	var probed transport.Ratchet
	probe := func(_ context.Context, _ string, _ ed25519.PublicKey, inc transport.Ratchet, _ *identity.PairingCode) error {
		probed = inc
		return nil
	}
	s := agent.Settings{WorkerCore: config.WorkerCore{StateDir: dir, Name: "build-box"},
		Resolver: &config.Resolver{Role: config.ScopeWorker, Flags: config.MapSource{config.KeyServer: regHub}}}
	hub := &retireDialer{reply: &agent.Reply{Type: proto.TypeNotEnrolled}}
	var out bytes.Buffer
	got, stop, after, err := renewWorkerKey(context.Background(), s, workerCodeDeps{hubDialer: hub, retireWait: time.Second, probe: probe}, nil, &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, &out)
	}
	stop()
	want := transport.Ratchet{Root: enr.Pin.Pub, MaxSerial: enr.Ratchet.MaxSerial, CertSHA256: enr.Ratchet.CertSHA256}
	if !probed.Equal(want) || !got.RenewedRatchet.Equal(want) || len(want.Root) == 0 {
		t.Fatalf("probe %+v, settings %+v, want %+v", probed, got.RenewedRatchet, want)
	}
	// A failed enrollment of the new key tells to retry with the Hub key of
	// the ended enrollment, so that the retry cannot enroll with another Hub.
	fp, _ := identity.FingerprintOf(enr.Pin.Pub)
	if msg := after(errors.New("boom")).Error(); !strings.Contains(msg, "--hub-fingerprint "+string(fp)) {
		t.Fatalf("retry text: %s", msg)
	}
}

func codeEnrollmentRatchet(t *testing.T, dir string) agent.Enrollment {
	t.Helper()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	enr, ok, err := agent.NewEnrollments(st, dir).Load(context.Background())
	if err != nil || !ok {
		t.Fatalf("enrollment %v %v", ok, err)
	}
	return enr
}

// A rerun that continues a saved registration still retries the retirement of
// an old key that an earlier run could not reach, and an error of that
// registration does not claim that this run replaced the key.
func TestWorkerNewKeyResumedRegistrationRetriesAPendingRetirement(t *testing.T) {
	dir := t.TempDir()
	enrollForTest(t, dir)
	enr := codeEnrollmentRatchet(t, dir)
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	e := agent.NewEnrollments(st, dir)
	old, _ := identity.GenerateKey()
	if err := e.RetiredStore().Add(agent.RetiredIdentity{Key: old, HubURL: regHub, Pin: enr.Pin, RatchetSeeded: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Wipe(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRegisterResume(context.Background(), store.RegisterResume{HubURL: regHub, RootPub: enr.Pin.Pub,
		Serial: 1, CertSHA256: bytes.Repeat([]byte{1}, 32), Basis: store.RegisterBasisTLS, RequestID: "req-1",
		Nonce: bytes.Repeat([]byte{2}, 32), State: store.RegisterAwaitingApproval}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	hub := &retireDialer{revoke: true}
	s := agent.Settings{WorkerCore: config.WorkerCore{StateDir: dir, Name: "build-box"},
		Resolver: &config.Resolver{Role: config.ScopeWorker, Flags: config.MapSource{config.KeyServer: regHub}}}
	var out bytes.Buffer
	_, stop, after, err := renewWorkerKey(context.Background(), s, workerCodeDeps{hubDialer: hub, retireWait: time.Second, probe: probeOK}, nil, &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, &out)
	}
	stop()
	if hub.calls() == 0 {
		t.Fatalf("the pending retirement was not retried\n%s", &out)
	}
	if msg := after(errors.New("boom")).Error(); msg != "boom" {
		t.Fatalf("the error claims a new key: %s", msg)
	}
}

// The foreground --new-key --accept-usage with the six words of the Hub key
// stages the acceptance with the full Hub key the renewal verified.
func TestWorkerNewKeyForegroundStagesUsageWithSixWords(t *testing.T) {
	env := map[string]string{}
	deps, _, _ := foregroundFixture(t, env)
	dir := env["MINION_STATE_DIR"]
	enrollForTest(t, dir)
	root := codeEnrollmentRatchet(t, dir).Pin.Pub
	var seen atomic.Int64
	seen.Store(-1)
	kd := &keyCodeDialer{fakeCodeDialer: &fakeCodeDialer{}}
	deps.codes = workerCodeDeps{tty: (&codeTTY{typed: "y\n"}).open, dialer: enrollHook{kd, func() { seen.Store(int64(usageIntents(t, dir))) }},
		hubDialer: &retireDialer{reply: &agent.Reply{Type: proto.TypeNotEnrolled}}, retireWait: time.Second, probe: probeOK}
	cmd := &cobra.Command{Use: "minion", SilenceUsage: true, SilenceErrors: true}
	workerCommand(cmd).AddCommand(newWorkerUpCmd(deps))
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd.SetArgs([]string{"worker", "up", "--foreground", "--new-key", "--accept-usage", "--server", regHub, "--hub-fingerprint",
		identity.WordsOfKey(root), "--share-existing", "later", "--code", testInvitationCode})
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	deadline := time.Now().Add(10 * time.Second)
	for seen.Load() < 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	err := <-done
	if n := seen.Load(); n != 1 {
		t.Fatalf("usage intents when the new key enrolled: %d (%v)", n, err)
	}
	db, derr := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, store.DBFile)))
	if derr != nil {
		t.Fatal(derr)
	}
	defer func() { _ = db.Close() }()
	var pin string
	if err := db.QueryRow("SELECT expected_pin FROM usage_registration_intent").Scan(&pin); err != nil {
		t.Fatal(err)
	}
	if fp, _ := identity.FingerprintOf(root); pin != string(fp) {
		t.Fatalf("expected_pin = %q, want %q", pin, fp)
	}
}

// When root sets up the Worker of another user, the question of --new-key
// does not read that user's database or key as root (the key is private to
// its owner; here it cannot pass the private-file check): it asks and records
// nothing to compare, and the renewal runs as that user.
func TestWorkerNewKeyQuestionForAnotherUserReadsNoTargetState(t *testing.T) {
	dir := t.TempDir()
	enrollForTest(t, dir)
	if err := os.Chmod(filepath.Join(dir, agent.WorkerKeyFile), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	c := &upCode{newKey: true, deps: workerCodeDeps{tty: (&codeTTY{typed: "y\n"}).open}}
	confirmed, err := c.confirmNewKey(context.Background(), &upState{dir: dir, root: root}, regHub)
	if err != nil || confirmed != nil {
		t.Fatalf("confirmNewKey = %+v, %v", confirmed, err)
	}
	// For the caller's own Worker the identity is still recorded.
	if err := os.Chmod(filepath.Join(dir, agent.WorkerKeyFile), 0o600); err != nil {
		t.Fatal(err)
	}
	confirmed, err = c.confirmNewKey(context.Background(), &upState{dir: dir}, regHub)
	if err != nil || confirmed == nil || !confirmed.Enrolled || confirmed.KeyFingerprint == "" {
		t.Fatalf("own Worker: confirmNewKey = %+v, %v", confirmed, err)
	}
}
