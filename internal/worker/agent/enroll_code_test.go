package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubcert"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// --- in-process Hub of the enroll_code mode --------------------------------

// stubCodeHub is an in-process Hub made of the shared transport package as the
// Hub's connect endpoint uses it for enroll_code: its code table holds one
// code (the CPace password it answers with at once), and it answers a Worker
// that proved the code with a welcome. Its TLS certificate is issued for
// another host name; the Worker side under test is the production code dialer.
type stubCodeHub struct {
	t    *testing.T
	cert tls.Certificate

	mu       sync.Mutex
	srv      *httptest.Server
	addr     string
	hub      *hubcert.Hub // replace it to answer with another root
	password []byte       // nil: the Hub does not serve enroll_code
	refuse   []error      // claim refusals for the next connections, in order
	hellos   []transport.WorkerHello
	frames   [][]string // per connection: the handshake frames the Worker sent
	pending  bool
	revoke   bool
	// revokeUnsigned sends that many revokes without a valid signature
	// before the welcome.
	revokeUnsigned int
	// dropBeforeWelcome closes that many authenticated connections without
	// an answer (a lost reply); afterAuth runs once the Hub has sig_worker.
	dropBeforeWelcome int
	afterAuth         func()

	connects atomic.Int32
	welcomed atomic.Int32
}

func newStubCodeHub(t *testing.T, code identity.PairingCode) *stubCodeHub {
	t.Helper()
	h := &stubCodeHub{t: t, cert: wrongNameCert(t), hub: hubcert.New(t), password: code.Password(), pending: true}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+transport.ConnectPath, h.serve)
	srv := httptest.NewUnstartedServer(mux)
	_ = srv.Listener.Close()
	srv.Listener = l
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{h.cert}, MinVersion: tls.VersionTLS13}
	srv.StartTLS()
	h.srv, h.addr = srv, l.Addr().String()
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	return h
}

func (h *stubCodeHub) url() string { return "https://" + h.addr }

func (h *stubCodeHub) set(f func(h *stubCodeHub)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f(h)
}

func (h *stubCodeHub) seenHellos() []transport.WorkerHello {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]transport.WorkerHello(nil), h.hellos...)
}

// workerFrames returns the types of the handshake frames the Worker sent on
// connection n (0-based).
func (h *stubCodeHub) workerFrames(n int) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if n >= len(h.frames) {
		return nil
	}
	return append([]string(nil), h.frames[n]...)
}

func (h *stubCodeHub) serve(w http.ResponseWriter, r *http.Request) {
	h.connects.Add(1)
	raw, err := transport.Accept(w, r)
	if err != nil {
		return
	}
	tap := &frameTap{Conn: raw}
	h.mu.Lock()
	idx := len(h.frames)
	h.frames = append(h.frames, nil)
	tap.record = func(typ string) {
		h.mu.Lock()
		h.frames[idx] = append(h.frames[idx], typ)
		h.mu.Unlock()
	}
	hc := h.hub.Config()
	hc.Timeout = 30 * time.Second
	if h.password != nil {
		hc.EnrollCode = func(wh transport.WorkerHello) ([]byte, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.hellos = append(h.hellos, wh)
			if len(h.refuse) > 0 {
				err := h.refuse[0]
				h.refuse = h.refuse[1:]
				return nil, err
			}
			return bytes.Clone(h.password), nil
		}
	}
	h.mu.Unlock()
	res, err := transport.HubHandshake(tap, hc)
	if err != nil {
		return
	}
	h.mu.Lock()
	after, pending, revoke := h.afterAuth, h.pending, h.revoke
	drop := h.dropBeforeWelcome > 0
	if drop {
		h.dropBeforeWelcome--
	}
	unsigned := h.revokeUnsigned > 0
	if unsigned {
		h.revokeUnsigned--
	}
	h.mu.Unlock()
	if after != nil {
		after()
	}
	if drop {
		_ = res.Channel.Close()
		return
	}
	if revoke || unsigned {
		sig := []byte("unsigned")
		if revoke {
			if sig, err = hc.Key.Sign(identity.PurposeRevoke, res.TranscriptHash[:]); err != nil {
				return
			}
		}
		_ = proto.WriteFrame(res.Channel, proto.StreamFrameLimit, map[string]any{"type": proto.TypeRevoke, "sig": identity.B64(sig)})
		_ = res.Channel.Close()
		return
	}
	if err := proto.WriteFrame(res.Channel, proto.StreamFrameLimit, map[string]any{
		"type": proto.TypeWelcome, "worker_id": "w-" + res.Worker.Name, "name": res.Worker.Name, "owner": "alice",
		"owner_id": "u-alice", "kind": "private", "pending": pending, "policy": map[string]bool{"preview_only": true},
		"proto_min": "1.0", "proto_max": "1.0",
	}); err != nil {
		return
	}
	h.welcomed.Add(1)
	sess, err := transport.NewSession(res.Channel, transport.RoleHub, transport.SessionOptions{})
	if err != nil {
		return
	}
	<-sess.Done()
}

// frameTap records the types of the handshake frames the Worker sends (each
// a uint32 length and a JSON body) until its sig frame; the channel follows.
type frameTap struct {
	net.Conn
	record func(typ string)
	buf    []byte
	done   bool
}

func (t *frameTap) Read(p []byte) (int, error) {
	n, err := t.Conn.Read(p)
	if n > 0 && !t.done {
		t.buf = append(t.buf, p[:n]...)
		for len(t.buf) >= 4 {
			size := int(binary.BigEndian.Uint32(t.buf))
			if len(t.buf) < 4+size {
				break
			}
			var head struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(t.buf[4:4+size], &head)
			t.record(head.Type)
			t.buf = t.buf[4+size:]
			if head.Type == proto.TypeSig {
				t.done, t.buf = true, nil
				break
			}
		}
	}
	return n, err
}

// --- the Worker under test --------------------------------------------------

type codeWorker struct {
	dir    string
	st     *store.Store
	enr    *Enrollments
	logs   *logBuf
	sleeps []time.Duration
}

// newCodeWorker opens the Worker state in dir ("" for a new one); opening it
// again on the same directory is a restart.
func newCodeWorker(t *testing.T, dir string) *codeWorker {
	t.Helper()
	if dir == "" {
		dir = t.TempDir()
	}
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &codeWorker{dir: dir, st: st, enr: NewEnrollments(st, dir), logs: &logBuf{}}
}

func (w *codeWorker) enroller(t *testing.T, hubURL string, opts ...func(*CodeEnrollerConfig)) *CodeEnroller {
	t.Helper()
	cfg := CodeEnrollerConfig{
		Enrollment: w.enr, HubURL: hubURL, Name: "build-box", Logger: slogTo(w.logs),
		Sleep: func(_ context.Context, d time.Duration) error { w.sleeps = append(w.sleeps, d); return nil },
	}
	for _, o := range opts {
		o(&cfg)
	}
	e, err := NewCodeEnroller(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (w *codeWorker) record(t *testing.T) (store.EnrollResume, bool) {
	t.Helper()
	r, ok, err := w.enr.LoadEnrollResume(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return r, ok
}

func (w *codeWorker) close(t *testing.T) {
	t.Helper()
	if err := w.st.Close(); err != nil {
		t.Fatal(err)
	}
}

func oneAttempt(c *CodeEnrollerConfig) { c.Attempts = 1 }

// codeOnDisk reports the files of the state directory that hold the code, in
// its display or its canonical form.
func codeOnDisk(t *testing.T, dir string, code identity.PairingCode) []string {
	t.Helper()
	hits, err := codeFiles(dir, code)
	if err != nil {
		t.Fatal(err)
	}
	return hits
}

func codeFiles(dir string, code identity.PairingCode) ([]string, error) {
	var hits []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil // a file that went away meanwhile
		}
		if bytes.Contains(b, []byte(code.String())) || bytes.Contains(b, []byte(code.Canonical())) {
			hits = append(hits, filepath.Base(path))
		}
		return nil
	})
	return hits, err
}

// --- TestWorkerEnrollCode ---------------------------------------------------

// The code lives in memory only: the Worker sends its public pairing id, the
// resume record holds no code, no file of the state directory holds it while
// the record exists or after the commit, and the log does not either. A
// reply lost after the Hub was authenticated is repaired in the same run with
// the same code, against the recorded root.
func TestWorkerEnrollCodeKeepsTheCodeInMemoryOnly(t *testing.T) {
	code := identity.NewPairingCode()
	h := newStubCodeHub(t, code)
	w := newCodeWorker(t, "")
	var (
		mu       sync.Mutex
		seen     bool
		atSig    []string
		recAtSig store.EnrollResume
		hadRec   bool
	)
	h.set(func(h *stubCodeHub) {
		h.dropBeforeWelcome = 1
		h.afterAuth = func() {
			mu.Lock()
			defer mu.Unlock()
			if !seen {
				// The Hub's goroutine: errors are reported, never fatal here.
				seen = true
				var err error
				if atSig, err = codeFiles(w.dir, code); err != nil {
					t.Error(err)
				}
				if recAtSig, hadRec, err = w.enr.LoadEnrollResume(context.Background()); err != nil {
					t.Error(err)
				}
			}
		}
	})
	res, err := w.enroller(t, h.url()).Enroll(context.Background(), code)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !hadRec || recAtSig.PairingID != code.PairingID() || !bytes.Equal(recAtSig.RootPub, h.hub.RootPub()) ||
		recAtSig.Serial != h.hub.Cert.Serial || recAtSig.HubURL != h.url() {
		t.Fatalf("record when the Hub had sig_worker: %v %+v", hadRec, recAtSig)
	}
	if len(atSig) != 0 {
		t.Fatalf("the code is on disk while the record exists: %v", atSig)
	}
	if hits := codeOnDisk(t, w.dir, code); len(hits) != 0 {
		t.Fatalf("the code is on disk after the enrollment: %v", hits)
	}
	if strings.Contains(w.logs.String(), code.Canonical()) || strings.Contains(w.logs.String(), code.String()) {
		t.Fatalf("the code reached the log:\n%s", w.logs.String())
	}
	rows, err := w.st.DB().Query(`SELECT name FROM pragma_table_info('enroll_resume')`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(col, "code") {
			t.Fatalf("the resume record has a column %q", col)
		}
	}
	// Two connections, one Worker key, one pairing id; the retry was bound to
	// the root the first one authenticated, and the commit ended the record.
	hellos := h.seenHellos()
	if len(hellos) != 2 || res.Resumed || res.AlreadyEnrolled || !res.Pending {
		t.Fatalf("hellos %d, result %+v", len(hellos), res)
	}
	for _, hl := range hellos {
		if hl.Mode != transport.ModeEnrollCode || hl.PairingID != code.PairingID() || hl.Name != "build-box" ||
			!bytes.Equal(hl.WorkerPub, hellos[0].WorkerPub) {
			t.Fatalf("hello %+v", hl)
		}
		if !slices.Contains(hl.Features, proto.FeatureEnrollCode) {
			t.Fatalf("features %v: enroll.code is not announced", hl.Features)
		}
	}
	if len(w.sleeps) != 1 {
		t.Fatalf("waits %v, want one before the retry", w.sleeps)
	}
	if _, ok := w.record(t); ok {
		t.Fatal("the resume record outlived the commit")
	}
}

// A code for several machines has 12 characters, and the whole code is the
// password of the exchange: the Worker enrolls with it and sends only its
// public pairing id, the code is neither on disk nor in the log, and a code
// that differs only in its last four characters is refused like any mistyped
// code.
func TestWorkerEnrollCodeWithALongCode(t *testing.T) {
	code := identity.NewLongPairingCode()
	if len(code.Canonical()) != 12 {
		t.Fatalf("long code %d characters", len(code.Canonical()))
	}
	h := newStubCodeHub(t, code)
	w := newCodeWorker(t, "")
	res, err := w.enroller(t, h.url()).Enroll(context.Background(), code)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Pending || res.Enrollment.Check() != store.HubCheckCode || !bytes.Equal(res.Enrollment.Pin.Pub, h.hub.RootPub()) {
		t.Fatalf("result %+v", res)
	}
	if hellos := h.seenHellos(); len(hellos) != 1 || hellos[0].PairingID != code.PairingID() {
		t.Fatalf("hellos %+v", hellos)
	}
	if hits := codeOnDisk(t, w.dir, code); len(hits) != 0 {
		t.Fatalf("the code is on disk after the enrollment: %v", hits)
	}
	if strings.Contains(w.logs.String(), code.Canonical()) || strings.Contains(w.logs.String(), code.String()) {
		t.Fatalf("the code reached the log:\n%s", w.logs.String())
	}

	tail := "ZZZZ"
	if code.Canonical()[8:] == tail {
		tail = "YYYY"
	}
	wrong, err := identity.ParsePairingCode(code.Canonical()[:8] + tail)
	if err != nil {
		t.Fatal(err)
	}
	h2 := newStubCodeHub(t, code)
	w2 := newCodeWorker(t, "")
	if _, err := w2.enroller(t, h2.url()).Enroll(context.Background(), wrong); !errors.Is(err, ErrInvitationCodeInvalid) {
		t.Fatalf("a wrong last part: %v", err)
	}
	if _, enrolled, _ := w2.enr.Load(context.Background()); enrolled || h2.welcomed.Load() != 0 {
		t.Fatal("enrolled with a wrong last part")
	}
}

// A Worker restarted after a lost reply asks for the code again, and the same
// code completes the enrollment against the recorded root; the enrollment is
// stored with hub_check code.
func TestWorkerEnrollCodeResumesAfterARestart(t *testing.T) {
	code := identity.NewPairingCode()
	h := newStubCodeHub(t, code)
	h.set(func(h *stubCodeHub) { h.dropBeforeWelcome = 1 })
	w := newCodeWorker(t, "")
	_, err := w.enroller(t, h.url(), oneAttempt).Enroll(context.Background(), code)
	if err == nil || !strings.Contains(err.Error(), "type the same code") {
		t.Fatalf("a lost reply: %v", err)
	}
	rec, ok := w.record(t)
	if !ok || !bytes.Equal(rec.RootPub, h.hub.RootPub()) {
		t.Fatalf("record after the lost reply: %v %+v", ok, rec)
	}
	if _, enrolled, _ := w.enr.Load(context.Background()); enrolled {
		t.Fatal("enrolled without a welcome")
	}

	// The restart: a new process on the same state directory.
	w.close(t)
	w2 := newCodeWorker(t, w.dir)
	res, err := w2.enroller(t, h.url()).Enroll(context.Background(), code)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Resumed || !res.Pending {
		t.Fatalf("result %+v", res)
	}
	hellos := h.seenHellos()
	if len(hellos) != 2 || !bytes.Equal(hellos[0].WorkerPub, hellos[1].WorkerPub) || hellos[1].PairingID != code.PairingID() {
		t.Fatalf("hellos %+v", hellos)
	}
	enr, enrolled, err := w2.enr.Load(context.Background())
	if err != nil || !enrolled {
		t.Fatalf("enrollment %v %v", enrolled, err)
	}
	if !bytes.Equal(enr.Pin.Pub, h.hub.RootPub()) || enr.Pin.Seq != 0 || enr.HubCheck != store.HubCheckCode ||
		enr.HubCheckAnchor != string(fingerprintOfPub(h.hub.RootPub())) || enr.HubURL != h.url() ||
		enr.Ratchet.MaxSerial != h.hub.Cert.Serial || !bytes.Equal(enr.Ratchet.CertSHA256, hashOf(h.hub.Cert)) {
		t.Fatalf("stored enrollment %+v", enr)
	}
	if _, ok := w2.record(t); ok {
		t.Fatal("the resume record outlived the commit")
	}
}

// After a lost reply the Worker accepts only the root the first exchange
// authenticated: a responder with another root that knows the code is
// refused at its hello, before any message that depends on the code; the
// record is kept and nothing is pinned. The record also survives an
// unauthenticated "expired" answer, and a run for another Hub address stops
// with a text that names --replace before it sends anything.
func TestWorkerEnrollCodeRefusesAnotherRootOnARetry(t *testing.T) {
	code := identity.NewPairingCode()
	h := newStubCodeHub(t, code)
	h.set(func(h *stubCodeHub) { h.dropBeforeWelcome = 1 })
	w := newCodeWorker(t, "")
	if _, err := w.enroller(t, h.url(), oneAttempt).Enroll(context.Background(), code); err == nil {
		t.Fatal("a lost reply must fail the run")
	}
	first, ok := w.record(t)
	if !ok {
		t.Fatal("no resume record after the Hub was authenticated")
	}
	genuine := h.hub
	w.close(t)

	// The responder with another root knows the code.
	h.set(func(h *stubCodeHub) { h.hub = hubcert.New(t) })
	w2 := newCodeWorker(t, w.dir)
	_, err := w2.enroller(t, h.url()).Enroll(context.Background(), code)
	if !errors.Is(err, transport.ErrResumeRootMismatch) {
		t.Fatalf("another root: %v", err)
	}
	if got := h.workerFrames(1); !slices.Equal(got, []string{proto.TypeHello}) {
		t.Fatalf("the Worker sent %v to the other root, want its hello only", got)
	}
	if h.welcomed.Load() != 0 || h.connects.Load() != 2 {
		t.Fatalf("welcomed %d, connects %d: another root is not tried again", h.welcomed.Load(), h.connects.Load())
	}
	if rec, ok := w2.record(t); !ok || !bytes.Equal(rec.RootPub, first.RootPub) || rec.PairingID != first.PairingID {
		t.Fatalf("the record changed: %v %+v", ok, rec)
	}
	if _, enrolled, _ := w2.enr.Load(context.Background()); enrolled {
		t.Fatal("something was pinned")
	}

	// An unauthenticated "expired" answer stops the run and removes nothing.
	expired := proto.NewError(proto.CodePairingCodeInvalid, "the invitation code has expired")
	expired.Details = json.RawMessage(`{"reason":"expired"}`)
	h.set(func(h *stubCodeHub) {
		h.hub = genuine
		h.refuse = []error{expired}
	})
	if _, err := w2.enroller(t, h.url()).Enroll(context.Background(), code); !errors.Is(err, ErrInvitationCodeExpired) {
		t.Fatalf("expired: %v", err)
	}
	if rec, ok := w2.record(t); !ok || !bytes.Equal(rec.RootPub, first.RootPub) {
		t.Fatalf("the record did not survive the expired answer: %v %+v", ok, rec)
	}

	// Another Hub address while the record exists: nothing is sent.
	before := h.connects.Load()
	_, err = w2.enroller(t, "https://other-hub.invalid").Enroll(context.Background(), code)
	if !errors.Is(err, ErrEnrollResumeOtherHub) || !strings.Contains(err.Error(), "--replace") {
		t.Fatalf("another Hub address: %v", err)
	}
	if h.connects.Load() != before {
		t.Fatal("a run for another Hub address connected")
	}

	// A reset ends the record: the Worker takes any root again.
	if _, err := w2.st.ResetPairing(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := w2.record(t); ok {
		t.Fatal("the reset kept the resume record")
	}
}

// A welcome that is not pending (the invitation approved the Worker at once)
// is committed like the welcome after an approval: the same enrollment as a
// pending one, with the welcome's data and hub_check code.
func TestWorkerEnrollCodeApprovedAtOnceWelcome(t *testing.T) {
	enroll := func(pending bool) (CodeResult, Enrollment) {
		t.Helper()
		code := identity.NewPairingCode()
		h := newStubCodeHub(t, code)
		h.set(func(h *stubCodeHub) { h.pending = pending })
		w := newCodeWorker(t, "")
		res, err := w.enroller(t, h.url()).Enroll(context.Background(), code)
		if err != nil {
			t.Fatal(err)
		}
		stored, ok, err := w.enr.Load(context.Background())
		if err != nil || !ok {
			t.Fatalf("stored %v %v", ok, err)
		}
		if !bytes.Equal(stored.Pin.Pub, h.hub.RootPub()) {
			t.Fatalf("pin %x", stored.Pin.Pub)
		}
		return res, stored
	}
	approved, a := enroll(false)
	pending, p := enroll(true)
	if approved.Pending || !pending.Pending {
		t.Fatalf("pending flags: approved %+v, pending %+v", approved, pending)
	}
	for _, e := range []Enrollment{a, p, approved.Enrollment} {
		if e.WorkerID != "w-build-box" || e.Name != "build-box" || e.Owner != "alice" || e.OwnerID != "u-alice" ||
			e.Kind != "private" || !e.Policy.PreviewOnly || e.Check() != store.HubCheckCode {
			t.Fatalf("enrollment %+v", e)
		}
	}
}

// busy is answered by a short pause and a retry with the same code; "code
// invalid", a mistyped code, a revoke and a Hub without the mode stop the
// run at once; an enrolled Worker sends nothing.
func TestWorkerEnrollCodeAnswersOfTheHub(t *testing.T) {
	t.Run("busy", func(t *testing.T) {
		code := identity.NewPairingCode()
		h := newStubCodeHub(t, code)
		busy := proto.NewError(proto.CodeBusy, "another enrollment with this code is in progress")
		h.set(func(h *stubCodeHub) { h.refuse = []error{busy, busy} })
		w := newCodeWorker(t, "")
		if _, err := w.enroller(t, h.url()).Enroll(context.Background(), code); err != nil {
			t.Fatal(err)
		}
		if h.connects.Load() != 3 || !slices.Equal(w.sleeps, []time.Duration{DefaultCodeBusyWait, DefaultCodeBusyWait}) {
			t.Fatalf("connects %d, waits %v", h.connects.Load(), w.sleeps)
		}
	})
	for _, tc := range []struct {
		name string
		set  func(h *stubCodeHub, code identity.PairingCode)
		// typed is the code the person types; nil types the Hub's code.
		typed func(code identity.PairingCode) identity.PairingCode
		want  error
	}{
		{name: "code invalid", set: func(h *stubCodeHub, _ identity.PairingCode) {
			h.refuse = []error{proto.NewError(proto.CodePairingCodeInvalid, "the invitation code is not valid")}
		}, want: ErrInvitationCodeInvalid},
		{name: "mistyped", typed: func(code identity.PairingCode) identity.PairingCode {
			secret := "ZZZZ"
			if code.Canonical()[4:] == secret {
				secret = "YYYY"
			}
			wrong, err := identity.ParsePairingCode(code.PairingID() + secret)
			if err != nil {
				t.Fatal(err)
			}
			return wrong
		}, want: ErrInvitationCodeInvalid},
		{name: "revoke", set: func(h *stubCodeHub, _ identity.PairingCode) { h.revoke = true }, want: errCodeKeyRevoked},
		{name: "Hub without the mode", set: func(h *stubCodeHub, _ identity.PairingCode) { h.password = nil }, want: ErrHubWithoutCodes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := identity.NewPairingCode()
			h := newStubCodeHub(t, code)
			if tc.set != nil {
				h.set(func(h *stubCodeHub) { tc.set(h, code) })
			}
			typed := code
			if tc.typed != nil {
				typed = tc.typed(code)
			}
			w := newCodeWorker(t, "")
			_, err := w.enroller(t, h.url()).Enroll(context.Background(), typed)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if h.connects.Load() != 1 || len(w.sleeps) != 0 {
				t.Fatalf("connects %d, waits %v: the run must stop at once", h.connects.Load(), w.sleeps)
			}
			if _, enrolled, _ := w.enr.Load(context.Background()); enrolled {
				t.Fatal("enrolled")
			}
		})
	}
	// A revoke that this connection's operational key did not sign stops
	// nothing: the run connects again and enrolls (follow-up A13).
	t.Run("unsigned revoke", func(t *testing.T) {
		code := identity.NewPairingCode()
		h := newStubCodeHub(t, code)
		h.set(func(h *stubCodeHub) { h.revokeUnsigned = 1 })
		w := newCodeWorker(t, "")
		if _, err := w.enroller(t, h.url()).Enroll(context.Background(), code); err != nil {
			t.Fatal(err)
		}
		if h.connects.Load() != 2 {
			t.Fatalf("connects %d", h.connects.Load())
		}
		if _, enrolled, _ := w.enr.Load(context.Background()); !enrolled {
			t.Fatal("not enrolled")
		}
	})
	t.Run("already enrolled", func(t *testing.T) {
		code := identity.NewPairingCode()
		h := newStubCodeHub(t, code)
		w := newCodeWorker(t, "")
		if err := w.enr.Commit(context.Background(), Enrollment{Pin: identity.Pin{Pub: h.hub.RootPub()}, WorkerID: "w-1", Owner: "alice"}); err != nil {
			t.Fatal(err)
		}
		res, err := w.enroller(t, h.url()).Enroll(context.Background(), code)
		if err != nil || !res.AlreadyEnrolled || res.Enrollment.WorkerID != "w-1" || h.connects.Load() != 0 {
			t.Fatalf("result %+v, %v, connects %d", res, err, h.connects.Load())
		}
	})
}

// scriptedCodeDialer runs one scripted step per attempt.
type scriptedCodeDialer struct {
	steps []func(p CodeParams) (*CodeOutcome, error)
	calls int
}

func (d *scriptedCodeDialer) Enroll(_ context.Context, p CodeParams) (*CodeOutcome, error) {
	step := d.steps[min(d.calls, len(d.steps)-1)]
	d.calls++
	return step(p)
}

// A connection that ends before the Worker's CPace confirmation is retried
// with the same code; one that ends after it and before the Hub proved that
// it knows the code is not: the peer may have tested a guess.
func TestWorkerEnrollCodeRetriesOnlyWhatExposedNothing(t *testing.T) {
	code := identity.NewPairingCode()
	t.Run("before the confirmation", func(t *testing.T) {
		w := newCodeWorker(t, "")
		d := &scriptedCodeDialer{steps: []func(CodeParams) (*CodeOutcome, error){
			func(CodeParams) (*CodeOutcome, error) { return nil, io.ErrUnexpectedEOF },
		}}
		_, err := w.enroller(t, "https://hub.invalid", func(c *CodeEnrollerConfig) { c.Dialer = d }).Enroll(context.Background(), code)
		if !errors.Is(err, io.ErrUnexpectedEOF) || d.calls != DefaultInviteAttempts {
			t.Fatalf("err %v after %d attempts", err, d.calls)
		}
	})
	t.Run("after the confirmation", func(t *testing.T) {
		w := newCodeWorker(t, "")
		d := &scriptedCodeDialer{steps: []func(CodeParams) (*CodeOutcome, error){
			func(p CodeParams) (*CodeOutcome, error) { p.OnExposed(); return nil, io.ErrUnexpectedEOF },
		}}
		_, err := w.enroller(t, "https://hub.invalid", func(c *CodeEnrollerConfig) { c.Dialer = d }).Enroll(context.Background(), code)
		if !errors.Is(err, ErrCodeHubUnproven) || d.calls != 1 {
			t.Fatalf("err %v after %d attempts", err, d.calls)
		}
	})
}

// Two runs of worker up on the same Worker that both started without a resume
// record: the first to authenticate a Hub writes its root; the other, which
// authenticated another root, stops before it sends anything, and the first
// root stays the only one the Worker accepts.
func TestWorkerEnrollCodeConcurrentRunsKeepTheFirstRoot(t *testing.T) {
	code := identity.NewPairingCode()
	dir := t.TempDir()
	first, second := newCodeWorker(t, dir), newCodeWorker(t, dir)
	auth := func(root ed25519.PublicKey) transport.HubAuth {
		return transport.HubAuth{Root: root, Ratchet: transport.Ratchet{Root: root, MaxSerial: 1, CertSHA256: bytes.Repeat([]byte{7}, 32)},
			Expiry: transport.Expiry{WallMs: math.MaxInt64 / 2, DeadlineMono: math.MaxInt64 / 2}}
	}
	rootA, rootB := hubcert.New(t).RootPub(), hubcert.New(t).RootPub()
	lost := errors.New("connection lost before the welcome")
	var secondErr error
	d := &scriptedCodeDialer{steps: []func(CodeParams) (*CodeOutcome, error){func(p CodeParams) (*CodeOutcome, error) {
		// The other run starts and authenticates Hub A while this one waits
		// for its Hub; its welcome is lost.
		other := &scriptedCodeDialer{steps: []func(CodeParams) (*CodeOutcome, error){func(q CodeParams) (*CodeOutcome, error) {
			if err := q.OnAuthenticated(auth(rootA)); err != nil {
				return nil, err
			}
			return nil, lost
		}}}
		_, secondErr = second.enroller(t, "https://hub.invalid", oneAttempt, func(c *CodeEnrollerConfig) { c.Dialer = other }).
			Enroll(context.Background(), code)
		// This run then authenticates Hub B.
		if err := p.OnAuthenticated(auth(rootB)); err != nil {
			return nil, err
		}
		t.Error("the run sent its signature after another root was stored")
		return nil, lost
	}}}
	_, err := first.enroller(t, "https://hub.invalid", oneAttempt, func(c *CodeEnrollerConfig) { c.Dialer = d }).
		Enroll(context.Background(), code)
	if !errors.Is(secondErr, lost) {
		t.Fatalf("the run that authenticated first: %v", secondErr)
	}
	if !errors.Is(err, store.ErrEnrollResumeOtherRoot) || !strings.Contains(err.Error(), "another identity") {
		t.Fatalf("the run that authenticated second: %v", err)
	}
	if rec, ok := first.record(t); !ok || !bytes.Equal(rec.RootPub, rootA) {
		t.Fatalf("record = %v %x, want the root of Hub A", ok, rec.RootPub)
	}
}

// A Hub that closes the connection before its hello (as a v0.26.0 Hub does
// with the enroll_code mode) is tried again like any network failure; once the
// attempts are used up, the error advises updating a Hub older than v0.27.0.
// Another network failure gets no such advice.
func TestWorkerEnrollCodeClosedBeforeTheHubHello(t *testing.T) {
	code := identity.NewPairingCode()
	run := func(fail error) (int, error) {
		w := newCodeWorker(t, "")
		d := &scriptedCodeDialer{steps: []func(CodeParams) (*CodeOutcome, error){
			func(CodeParams) (*CodeOutcome, error) { return nil, fail },
		}}
		_, err := w.enroller(t, "https://hub.invalid", func(c *CodeEnrollerConfig) { c.Dialer = d }).Enroll(context.Background(), code)
		return d.calls, err
	}
	calls, err := run(fmt.Errorf("%w: %w", transport.ErrClosedBeforeHello, io.EOF))
	if !errors.Is(err, transport.ErrClosedBeforeHello) || !strings.Contains(err.Error(), "must be updated for invitation codes") ||
		calls != DefaultInviteAttempts {
		t.Fatalf("closed before the hello: %v after %d attempts", err, calls)
	}
	if errors.Is(err, ErrHubWithoutCodes) {
		t.Error("a closed connection was taken for a Hub without codes")
	}
	if _, err := run(io.ErrUnexpectedEOF); strings.Contains(err.Error(), "must be updated") {
		t.Errorf("another network failure: %v", err)
	}
}
