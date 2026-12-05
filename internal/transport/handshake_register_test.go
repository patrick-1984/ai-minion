package transport

import (
	"bytes"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// registerConfigs returns a Worker that registers over a dial that was
// verified TLS to the configured host, and the Hub it reaches.
func registerConfigs(t *testing.T) (WorkerConfig, HubConfig, *tHub) {
	t.Helper()
	hub := newHub(t)
	wc := WorkerConfig{Key: mustKey(t), Name: "build-box", Mode: ModeRegister, DirectVerified: true,
		Features: []string{proto.FeatureRegister}}
	return wc, hub.cfg(), hub
}

func TestRegisterHandshake(t *testing.T) {
	t.Run("first contact over verified TLS", func(t *testing.T) {
		wc, hc, hub := registerConfigs(t)
		var auth HubAuth
		wc.BeforeSigWorker = func(a HubAuth) error { auth = a; return nil }
		var admitted []WorkerHello
		hc.Admit = func(h WorkerHello) error { admitted = append(admitted, h); return nil }
		o := runPair(t, wc, hc, nil)
		o.mustSucceed(t)
		// No code and no CPace: the hellos and the two signatures.
		if got := strings.Join(frameTypes(t, o.wWire), ","); got != "hello,sig" {
			t.Errorf("worker frames %s", got)
		}
		if got := strings.Join(frameTypes(t, o.hWire), ","); got != "hello,sig" {
			t.Errorf("hub frames %s", got)
		}
		// The Hub saw the mode before it answered (its limits run there) and
		// knows the authenticated Worker key and the announced feature.
		if len(admitted) != 1 || admitted[0].Mode != ModeRegister || admitted[0].PairingID != "" {
			t.Errorf("admitted %+v", admitted)
		}
		if o.hub.Worker.Mode != ModeRegister || !bytes.Equal(o.hub.WorkerPub, wc.Key.Public()) || o.hub.Admitted ||
			!proto.HasFeature(o.hub.Worker.Features, proto.FeatureRegister) {
			t.Errorf("hub result %+v", o.hub)
		}
		// The root of the first contact is the candidate pin and is handed
		// to the caller before sig_worker, for the resume record.
		if !bytes.Equal(o.worker.Pin.Pub, hub.root.Public()) || o.worker.Pin.Seq != 0 || !o.worker.PinChanged || o.worker.Admitted {
			t.Errorf("pin %+v", o.worker.Pin)
		}
		if auth.Mode != ModeRegister || !bytes.Equal(auth.Root, hub.root.Public()) ||
			!bytes.Equal(auth.Ratchet.Root, hub.root.Public()) || auth.Ratchet.MaxSerial != hub.cert.Serial {
			t.Errorf("HubAuth before sig_worker %+v", auth)
		}
		o.roundTrip(t)
	})

	t.Run("first contact with the expected fingerprint", func(t *testing.T) {
		wc, hc, hub := registerConfigs(t)
		wc.DirectVerified = false
		wc.ExpectHub = identity.MatcherOf(hub.root.Fingerprint())
		o := runPair(t, wc, hc, nil)
		o.mustSucceed(t)
		if !bytes.Equal(o.worker.Pin.Pub, hub.root.Public()) {
			t.Errorf("pin %+v", o.worker.Pin)
		}
		o.roundTrip(t)

		// Another Hub answers: refused at its hello, no sig_worker, nothing
		// handed to the caller.
		wc, hc, _ = registerConfigs(t)
		wc.ExpectHub = identity.MatcherOf(mustKey(t).Fingerprint())
		called := false
		wc.BeforeSigWorker = func(HubAuth) error { called = true; return nil }
		o = runPair(t, wc, hc, nil)
		var hke *HubKeyError
		if !errors.Is(o.workerErr, ErrExpectedHubMismatch) || !errors.As(o.workerErr, &hke) ||
			!bytes.Equal(hke.Presented, hc.Cert.RootPub) {
			t.Fatalf("worker error %v, want ErrExpectedHubMismatch naming the root presented", o.workerErr)
		}
		if o.worker != nil || called {
			t.Error("a Hub with another fingerprint got a pin or a resume record")
		}
		onlyHello(t, o)
	})

	t.Run("neither verified TLS nor a fingerprint", func(t *testing.T) {
		// Nothing is sent: the Hub never sees a hello of this Worker.
		wc, _, _ := registerConfigs(t)
		wc.DirectVerified = false
		a, b := net.Pipe()
		got := make(chan []byte, 1)
		go func() { all, _ := io.ReadAll(b); got <- all }()
		if _, err := WorkerHandshake(a, wc); !errors.Is(err, ErrConfig) {
			t.Fatalf("register without a basis of trust: %v, want ErrConfig", err)
		}
		if sent := <-got; len(sent) != 0 {
			t.Errorf("the Worker sent %d bytes", len(sent))
		}
	})

	t.Run("reconnect with the resume root", func(t *testing.T) {
		// The Worker waits for approval and reconnects: the root of its
		// record is enough, with no verified TLS and no fingerprint.
		wc, hc, hub := registerConfigs(t)
		wc.DirectVerified = false
		h := certHash(hub.cert)
		wc.Ratchet = Ratchet{Root: hub.root.Public(), MaxSerial: hub.cert.Serial, CertSHA256: h[:]}
		o := runPair(t, wc, hc, nil)
		o.mustSucceed(t)
		if !bytes.Equal(o.worker.Pin.Pub, hub.root.Public()) || o.worker.Ratchet.MaxSerial != hub.cert.Serial {
			t.Errorf("resume pinned %+v with ratchet %+v", o.worker.Pin, o.worker.Ratchet)
		}
		o.roundTrip(t)
	})

	t.Run("reconnect to another root", func(t *testing.T) {
		// Also over verified TLS: a resume record admits its root only.
		wc, hc, _ := registerConfigs(t)
		other := newHub(t)
		h := certHash(other.cert)
		wc.Ratchet = Ratchet{Root: other.root.Public(), MaxSerial: other.cert.Serial, CertSHA256: h[:]}
		called := false
		wc.BeforeSigWorker = func(HubAuth) error { called = true; return nil }
		o := runPair(t, wc, hc, nil)
		if !errors.Is(o.workerErr, ErrResumeRootMismatch) {
			t.Fatalf("worker error %v, want ErrResumeRootMismatch", o.workerErr)
		}
		if o.worker != nil || o.hub != nil || called {
			t.Error("a substituted Hub got a channel, a pin or a resume record")
		}
		onlyHello(t, o)
	})

	t.Run("serial memory of the resume record", func(t *testing.T) {
		// The certificate memory of the record applies as in the code modes:
		// a lower serial is refused after sig_hub and before sig_worker.
		wc, hc, hub := registerConfigs(t)
		wc.Ratchet = Ratchet{Root: hub.root.Public(), MaxSerial: hub.cert.Serial + 1}
		o := runPair(t, wc, hc, nil)
		if !errors.Is(o.workerErr, ErrCertSerialTooLow) {
			t.Fatalf("worker error %v, want ErrCertSerialTooLow", o.workerErr)
		}
		onlyHello(t, o)
	})

	t.Run("admit refusal is the only frame", func(t *testing.T) {
		// The Hub's limits of the mode run after the hello and before any key
		// work: a refusal is the only frame the Worker gets.
		wc, hc, _ := registerConfigs(t)
		hc.Admit = func(WorkerHello) error {
			return proto.NewError(proto.CodeRateLimited, "too many registrations from this address")
		}
		o := runPair(t, wc, hc, nil)
		if proto.CodeOf(o.workerErr) != proto.CodeRateLimited || proto.CodeOf(o.hubErr) != proto.CodeRateLimited {
			t.Fatalf("worker %v hub %v", o.workerErr, o.hubErr)
		}
		if got := strings.Join(frameTypes(t, o.hWire), ","); got != "error" {
			t.Errorf("hub sent %s, want only the error frame", got)
		}
		onlyHello(t, o)
	})
}

// TestRegisterHandshakeHello: the mode is known to both sides and its hello
// carries no pairing id.
func TestRegisterHandshakeHello(t *testing.T) {
	if !ModeRegister.Valid() || ModeRegister != "register" || ModeRegister.usesCode() {
		t.Fatalf("mode %q", ModeRegister)
	}
	k := mustKey(t)
	a, b := net.Pipe()
	go func() {
		_ = proto.WriteFrame(b, proto.HandshakeFrameLimit, map[string]any{
			"type": "hello", "proto_min": proto.Current.String(), "proto_max": proto.Current.String(), "ops": []string{},
			"worker_pub": identity.B64(k.Public()), "eph_w": identity.B64(make([]byte, 32)),
			"nonce": identity.B64(make([]byte, 32)), "mode": string(ModeRegister), "name": "x", "pairing_id": "ABCD",
		})
		_, _ = io.Copy(io.Discard, b)
	}()
	hc := newHub(t).cfg()
	admitted := false
	hc.Admit = func(WorkerHello) error { admitted = true; return nil }
	hc.Timeout = 2 * time.Second
	if _, err := HubHandshake(a, hc); !errors.Is(err, ErrProtocol) {
		t.Errorf("hub accepted a register hello with a pairing id: %v", err)
	}
	if admitted {
		t.Error("a malformed hello reached the Hub's limits")
	}
	_ = b.Close()

	// The Worker's own hello in this mode has no pairing id, also when a
	// code is set in a field of another mode.
	wc, hc, _ := registerConfigs(t)
	wc.InvitationCode = identity.NewPairingCode()
	o := runPair(t, wc, hc, nil)
	o.mustSucceed(t)
	if o.hub.Worker.PairingID != "" {
		t.Errorf("pairing id %q in a register hello", o.hub.Worker.PairingID)
	}
	o.roundTrip(t)
}
