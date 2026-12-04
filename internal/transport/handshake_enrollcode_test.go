package transport

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// codeHub serves one invitation code to the enroll_code mode and records the
// hellos it was asked to claim the code for.
type codeHub struct {
	mu       sync.Mutex
	password []byte
	claims   []WorkerHello
	refuse   error
}

func (c *codeHub) serve(h WorkerHello) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.claims = append(c.claims, h)
	if c.refuse != nil {
		return nil, c.refuse
	}
	return bytes.Clone(c.password), nil
}

func (c *codeHub) claimed() []WorkerHello {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]WorkerHello(nil), c.claims...)
}

// codeConfigs returns a Worker that typed an invitation code and a Hub whose
// code table holds that code.
func codeConfigs(t *testing.T) (WorkerConfig, HubConfig, identity.PairingCode, *codeHub) {
	t.Helper()
	code := identity.NewPairingCode()
	wc := WorkerConfig{Key: mustKey(t), Name: "build-box", Mode: ModeEnrollCode, InvitationCode: code}
	ch := &codeHub{password: code.Password()}
	hc := newHub(t).cfg()
	hc.EnrollCode = ch.serve
	return wc, hc, code, ch
}

// mistyped returns a code with the same public pairing id and another secret
// part: the person typed the code wrongly.
func mistyped(t *testing.T, code identity.PairingCode) identity.PairingCode {
	t.Helper()
	secret := "ZZZZ"
	if code.Canonical()[4:] == secret {
		secret = "YYYY"
	}
	wrong, err := identity.ParsePairingCode(code.PairingID() + secret)
	if err != nil {
		t.Fatal(err)
	}
	return wrong
}

// cutConn ends the Worker's side of the connection at its n-th write (one
// handshake frame per write): it closes the connection instead, or with stall
// it swallows the frame and the Worker waits for an answer that never comes.
type cutConn struct {
	net.Conn
	n      int
	stall  bool
	writes int
}

func (c *cutConn) Write(p []byte) (int, error) {
	c.writes++
	if c.writes == c.n {
		if c.stall {
			return len(p), nil
		}
		_ = c.Close()
		return 0, net.ErrClosed
	}
	return c.Conn.Write(p)
}

func TestEnrollCodeHandshake(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		wc, hc, code, ch := codeConfigs(t)
		var auth HubAuth
		wc.BeforeSigWorker = func(a HubAuth) error { auth = a; return nil }
		o := runPair(t, wc, hc, nil)
		o.mustSucceed(t)
		claims := ch.claimed()
		if len(claims) != 1 || claims[0].Mode != ModeEnrollCode || claims[0].PairingID != code.PairingID() ||
			!bytes.Equal(claims[0].WorkerPub, wc.Key.Public()) {
			t.Fatalf("the Hub claimed %+v, want one claim of pairing id %s for the Worker key", claims, code.PairingID())
		}
		if o.hub.Worker.Mode != ModeEnrollCode || o.hub.Worker.PairingID != code.PairingID() ||
			!bytes.Equal(o.hub.WorkerPub, wc.Key.Public()) || o.hub.Admitted || o.worker.Admitted {
			t.Errorf("hub result %+v", o.hub)
		}
		if !bytes.Equal(o.worker.Pin.Pub, hc.Cert.RootPub) || o.worker.Pin.Seq != 0 || !o.worker.PinChanged {
			t.Errorf("pin %+v not taken from the Hub root the code authenticated", o.worker.Pin)
		}
		// The resume record is written before sig_worker, with the root the
		// code exchange has just authenticated and its certificate memory.
		if auth.Mode != ModeEnrollCode || !bytes.Equal(auth.Root, hc.Cert.RootPub) ||
			auth.Ratchet.MaxSerial != hc.Cert.Serial || !bytes.Equal(auth.Ratchet.Root, hc.Cert.RootPub) {
			t.Errorf("HubAuth before sig_worker %+v", auth)
		}
		// The exchange of pair_code: hellos, pake.msg both ways, the Worker's
		// confirmation first, then the signatures.
		if got := strings.Join(frameTypes(t, o.wWire), ","); got != "hello,pake.msg,pake.confirm,sig" {
			t.Errorf("worker frames %s", got)
		}
		if got := strings.Join(frameTypes(t, o.hWire), ","); got != "hello,pake.msg,pake.confirm,sig" {
			t.Errorf("hub frames %s", got)
		}
		// Only the public pairing id travels; the code never does.
		for _, wire := range [][]byte{o.wWire, o.hWire} {
			if bytes.Contains(wire, code.Password()) || bytes.Contains(wire, []byte(code.String())) {
				t.Error("the invitation code is on the wire")
			}
		}
		o.roundTrip(t)
	})

	t.Run("wrong code", func(t *testing.T) {
		wc, hc, code, ch := codeConfigs(t)
		wc.InvitationCode = mistyped(t, code)
		o := runPair(t, wc, hc, nil)
		if o.worker != nil || o.hub != nil {
			t.Fatal("a channel was created with a wrong code")
		}
		// ErrPairingConfirm is the one checked guess: the caller retires the code.
		if !errors.Is(o.hubErr, ErrPairingConfirm) {
			t.Errorf("hub error %v, want ErrPairingConfirm", o.hubErr)
		}
		if proto.CodeOf(o.workerErr) != proto.CodePairingCodeInvalid {
			t.Errorf("worker error %v, want pairing_code_invalid", o.workerErr)
		}
		if got := strings.Join(frameTypes(t, o.wWire), ","); got != "hello,pake.msg,pake.confirm" {
			t.Errorf("worker frames %s", got)
		}
		// The Hub shows no confirmation and signs nothing after the failure.
		if got := strings.Join(frameTypes(t, o.hWire), ","); got != "hello,pake.msg,error" {
			t.Errorf("hub frames %s", got)
		}
		if len(ch.claimed()) != 1 {
			t.Errorf("claims %d", len(ch.claimed()))
		}
	})

	t.Run("drop before confirmation", func(t *testing.T) {
		for _, stall := range []bool{false, true} {
			name := "connection closed"
			if stall {
				name = "confirmation never sent (timeout)"
			}
			t.Run(name, func(t *testing.T) {
				wc, hc, _, ch := codeConfigs(t)
				wc.Timeout, hc.Timeout = 5*time.Second, 5*time.Second
				if stall {
					hc.Timeout = 300 * time.Millisecond
				}
				wEnd, hEnd := net.Pipe()
				hrec := &recConn{Conn: hEnd}
				var hubErr error
				done := make(chan struct{})
				go func() { defer close(done); _, hubErr = HubHandshake(hrec, hc) }()
				// The Worker's third frame is its pake.confirm.
				_, workerErr := WorkerHandshake(&cutConn{Conn: wEnd, n: 3, stall: stall}, wc)
				<-done
				if workerErr == nil || hubErr == nil {
					t.Fatalf("worker %v hub %v", workerErr, hubErr)
				}
				// Not a checked guess: the caller releases the claim.
				if errors.Is(hubErr, ErrPairingConfirm) {
					t.Errorf("hub error %v counts as a wrong code", hubErr)
				}
				if stall {
					var ne net.Error
					if !errors.As(hubErr, &ne) || !ne.Timeout() {
						t.Errorf("hub error %v, want the handshake timeout", hubErr)
					}
				}
				// The Hub showed nothing a guess can be checked against: no
				// confirmation, no signature.
				if got := strings.Join(frameTypes(t, hrec.written()), ","); got != "hello,pake.msg" {
					t.Errorf("hub frames %s", got)
				}
				if len(ch.claimed()) != 1 {
					t.Errorf("claims %d", len(ch.claimed()))
				}
			})
		}
	})

	t.Run("resume root mismatch", func(t *testing.T) {
		// A responder with another root that knows the code answers a retry:
		// refused at its hello, before any message that depends on the code.
		wc, hc, _, _ := codeConfigs(t)
		other := newHub(t)
		h := certHash(other.cert)
		wc.Ratchet = Ratchet{Root: other.root.Public(), MaxSerial: other.cert.Serial, CertSHA256: h[:]}
		called := false
		wc.BeforeSigWorker = func(HubAuth) error { called = true; return nil }
		o := runPair(t, wc, hc, nil)
		if !errors.Is(o.workerErr, ErrResumeRootMismatch) {
			t.Fatalf("worker error %v, want ErrResumeRootMismatch", o.workerErr)
		}
		if o.worker != nil || called {
			t.Error("a substituted Hub got a pin or a resume record")
		}
		onlyHello(t, o)
		if o.hubErr == nil || errors.Is(o.hubErr, ErrPairingConfirm) {
			t.Errorf("hub error %v: the claim must end and not count as a wrong code", o.hubErr)
		}

		// The recorded root itself resumes with the same code.
		code := identity.NewPairingCode()
		hub := newHub(t)
		h = certHash(hub.cert)
		wc = WorkerConfig{Key: mustKey(t), Name: "build-box", Mode: ModeEnrollCode, InvitationCode: code,
			Ratchet: Ratchet{Root: hub.root.Public(), MaxSerial: hub.cert.Serial, CertSHA256: h[:]}}
		hc = hub.cfg()
		hc.EnrollCode = (&codeHub{password: code.Password()}).serve
		o = runPair(t, wc, hc, nil)
		o.mustSucceed(t)
		if !bytes.Equal(o.worker.Pin.Pub, hub.root.Public()) || o.worker.Ratchet.MaxSerial != hub.cert.Serial {
			t.Errorf("resume pinned %+v with ratchet %+v", o.worker.Pin, o.worker.Ratchet)
		}
		o.roundTrip(t)
	})
}

// TestEnrollCodeHandshakeRefusalIsTheOnlyFrame: a code the Hub refuses, or one
// that another handshake holds (busy), gets an error frame and no handshake
// message; nothing the Worker sent depends on the code.
func TestEnrollCodeHandshakeRefusalIsTheOnlyFrame(t *testing.T) {
	for name, refusal := range map[string]*proto.Error{
		"busy":         proto.NewError(proto.CodeBusy, "another handshake holds this code"),
		"code invalid": proto.NewError(proto.CodePairingCodeInvalid, "unknown code"),
	} {
		t.Run(name, func(t *testing.T) {
			wc, hc, _, ch := codeConfigs(t)
			ch.refuse = refusal
			o := runPair(t, wc, hc, nil)
			if proto.CodeOf(o.workerErr) != refusal.Code || proto.CodeOf(o.hubErr) != refusal.Code {
				t.Fatalf("worker %v hub %v, want %s", o.workerErr, o.hubErr, refusal.Code)
			}
			if got := strings.Join(frameTypes(t, o.hWire), ","); got != "error" {
				t.Errorf("hub sent %s, want only the error frame", got)
			}
			onlyHello(t, o)
		})
	}
	// A Hub that does not serve the mode refuses it the same way.
	wc, hc, _, _ := codeConfigs(t)
	hc.EnrollCode = nil
	o := runPair(t, wc, hc, nil)
	if proto.CodeOf(o.workerErr) != proto.CodeInvalidArgument || o.hubErr == nil {
		t.Errorf("worker %v hub %v", o.workerErr, o.hubErr)
	}
	if got := strings.Join(frameTypes(t, o.hWire), ","); got != "error" {
		t.Errorf("hub sent %s", got)
	}
}

// TestEnrollCodeHandshakeNeverTakesPairAdmit: an admission cannot replace the
// invitation code, also for a Worker that would accept one in pair_code mode.
func TestEnrollCodeHandshakeNeverTakesPairAdmit(t *testing.T) {
	wc, hc, _, _ := codeConfigs(t)
	wc.AllowAdmit = true
	o := runPair(t, wc, hc, func(fromWorker bool, idx int, body []byte) []byte {
		if !fromWorker && idx == 1 { // the Hub's pake.msg
			out, _ := json.Marshal(pairAdmitFrame{Type: proto.TypePairAdmit})
			return out
		}
		return body
	})
	if !errors.Is(o.workerErr, ErrProtocol) {
		t.Fatalf("worker error %v, want the pair.admit refused", o.workerErr)
	}
	if got := strings.Join(frameTypes(t, o.wWire), ","); got != "hello,pake.msg" {
		t.Errorf("worker frames %s", got)
	}
}

// TestEnrollCodeHandshakeHelloAndConfig: the hello of enroll_code carries the
// pairing id and only that mode or pair_code may; a Worker needs a code.
func TestEnrollCodeHandshakeHelloAndConfig(t *testing.T) {
	if !ModeEnrollCode.Valid() || ModeEnrollCode != "enroll_code" {
		t.Fatalf("mode %q", ModeEnrollCode)
	}
	k := mustKey(t)
	a, b := net.Pipe()
	if _, err := WorkerHandshake(a, WorkerConfig{Key: k, Mode: ModeEnrollCode}); !errors.Is(err, ErrConfig) {
		t.Errorf("enroll_code without a code: %v", err)
	}
	_ = b.Close()
	// A pairing code given in the field of the other mode is not used.
	a, b = net.Pipe()
	if _, err := WorkerHandshake(a, WorkerConfig{Key: k, Mode: ModeEnrollCode, PairingCode: identity.NewPairingCode()}); !errors.Is(err, ErrConfig) {
		t.Errorf("enroll_code with only a pairing code: %v", err)
	}
	_ = b.Close()

	for name, pairingID := range map[string]string{"without pairing id": "", "overlong pairing id": strings.Repeat("A", maxPairingIDLen+1)} {
		t.Run(name, func(t *testing.T) {
			a, b := net.Pipe()
			hello := map[string]any{
				"type": "hello", "proto_min": proto.Current.String(), "proto_max": proto.Current.String(), "ops": []string{},
				"worker_pub": identity.B64(k.Public()), "eph_w": identity.B64(make([]byte, 32)),
				"nonce": identity.B64(make([]byte, 32)), "mode": string(ModeEnrollCode), "name": "x",
			}
			if pairingID != "" {
				hello["pairing_id"] = pairingID
			}
			go func() {
				_ = proto.WriteFrame(b, proto.HandshakeFrameLimit, hello)
				_, _ = io.Copy(io.Discard, b)
			}()
			hc := newHub(t).cfg()
			called := false
			hc.EnrollCode = func(WorkerHello) ([]byte, error) { called = true; return nil, nil }
			hc.Timeout = 2 * time.Second
			if _, err := HubHandshake(a, hc); !errors.Is(err, ErrProtocol) {
				t.Errorf("hub accepted the hello: %v", err)
			}
			if called {
				t.Error("a code was claimed for a malformed hello")
			}
			_ = b.Close()
		})
	}
}
