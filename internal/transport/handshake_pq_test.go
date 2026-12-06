package transport

import (
	"bytes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/mlkem"
	"crypto/mlkem/mlkemtest"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/chacha20poly1305"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/pake"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// pqModes are the handshake modes, each with fresh configs.
func pqModes(t *testing.T) map[string]func() (WorkerConfig, HubConfig) {
	return map[string]func() (WorkerConfig, HubConfig){
		"connect":       func() (WorkerConfig, HubConfig) { wc, hc, _, _ := connectConfigs(t); return wc, hc },
		"enroll_invite": func() (WorkerConfig, HubConfig) { wc, hc, _ := enrollConfigs(t); return wc, hc },
		"pair_code":     func() (WorkerConfig, HubConfig) { wc, hc, _ := pairConfigs(t); return wc, hc },
		"pair_admit":    func() (WorkerConfig, HubConfig) { return admitConfigs(t) },
		"enroll_code":   func() (WorkerConfig, HubConfig) { wc, hc, _, _ := codeConfigs(t); return wc, hc },
		"register":      func() (WorkerConfig, HubConfig) { wc, hc, _ := registerConfigs(t); return wc, hc },
	}
}

// helloMember returns the decoded bytes of a base64url member of a hello body
// (nil when absent).
func helloMember(t *testing.T, body []byte, name string) []byte {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	raw, ok := m[name]
	if !ok {
		return nil
	}
	var b identity.B64
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

// TestHybridKeyExchangeInEveryMode: a current Worker and a current Hub agree
// on the hybrid key exchange (X25519 + ML-KEM-1024) in every mode.
func TestHybridKeyExchangeInEveryMode(t *testing.T) {
	for name, cfgs := range pqModes(t) {
		t.Run(name, func(t *testing.T) {
			wc, hc := cfgs()
			o := runPair(t, wc, hc, nil)
			o.mustSucceed(t)
			if !o.worker.hybrid || !o.hub.hybrid {
				t.Fatalf("hybrid: worker %v, hub %v", o.worker.hybrid, o.hub.hybrid)
			}
			wh := frameOfType(t, o.wWire, proto.TypeHello)
			hh := frameOfType(t, o.hWire, proto.TypeHello)
			if n := len(helloMember(t, wh, "kem_w")); n != mlkem.EncapsulationKeySize1024 {
				t.Errorf("kem_w is %d bytes", n)
			}
			if n := len(helloMember(t, hh, "kem_ct")); n != mlkem.CiphertextSize1024 {
				t.Errorf("kem_ct is %d bytes", n)
			}
			o.roundTrip(t)
		})
	}
}

// TestClassicalWithOlderPeers: a Worker without kem_w (older Worker or thin
// client) and a Hub that ignores kem_w (older Hub) both complete a classical
// handshake with a current peer, in every mode.
func TestClassicalWithOlderPeers(t *testing.T) {
	for name, cfgs := range pqModes(t) {
		t.Run(name+"/older worker", func(t *testing.T) {
			wc, hc := cfgs()
			wc.classical = true
			o := runPair(t, wc, hc, nil)
			o.mustSucceed(t)
			if o.worker.hybrid || o.hub.hybrid {
				t.Fatal("hybrid without kem_w")
			}
			if helloMember(t, frameOfType(t, o.wWire, proto.TypeHello), "kem_w") != nil ||
				helloMember(t, frameOfType(t, o.hWire, proto.TypeHello), "kem_ct") != nil {
				t.Error("kem member on the wire")
			}
			o.roundTrip(t)
		})
		t.Run(name+"/older hub", func(t *testing.T) {
			wc, hc := cfgs()
			hc.classical = true
			o := runPair(t, wc, hc, nil)
			o.mustSucceed(t)
			if o.worker.hybrid || o.hub.hybrid {
				t.Fatal("hybrid without kem_ct")
			}
			if helloMember(t, frameOfType(t, o.hWire, proto.TypeHello), "kem_ct") != nil {
				t.Error("kem_ct on the wire")
			}
			o.roundTrip(t)
		})
	}
}

// dropMember removes a string member (and the comma before it) from a JSON
// object body, keeping every other byte as it was.
func dropMember(t *testing.T, body []byte, name string) []byte {
	t.Helper()
	key := []byte(`,"` + name + `":"`)
	i := bytes.Index(body, key)
	if i < 0 {
		t.Fatalf("no %s in %s", name, body)
	}
	j := bytes.IndexByte(body[i+len(key):], '"')
	if j < 0 {
		t.Fatalf("unterminated %s", name)
	}
	out := append(bytes.Clone(body[:i]), body[i+len(key)+j+1:]...)
	if helloMember(t, out, name) != nil {
		t.Fatalf("%s still present", name)
	}
	return out
}

// TestRemovedKemMembersFailTheHandshake: kem_w or kem_ct removed or changed on
// the way never leads to a classical channel: the signed transcript differs,
// so the handshake fails in every mode.
func TestRemovedKemMembersFailTheHandshake(t *testing.T) {
	type change struct {
		fromWorker bool
		edit       func(t *testing.T, body []byte) []byte
	}
	// A removal leaves well-formed hellos: only the authentication of the
	// transcript (sig_hub, or the CPace confirmation in the code modes) can
	// catch it.
	changes := map[string][]change{
		"kem_w removed":  {{true, func(t *testing.T, b []byte) []byte { return dropMember(t, b, "kem_w") }}},
		"kem_ct removed": {{false, func(t *testing.T, b []byte) []byte { return dropMember(t, b, "kem_ct") }}},
		"both removed": {
			{true, func(t *testing.T, b []byte) []byte { return dropMember(t, b, "kem_w") }},
			{false, func(t *testing.T, b []byte) []byte {
				if helloMember(t, b, "kem_ct") == nil {
					return b
				}
				return dropMember(t, b, "kem_ct")
			}},
		},
		"kem_w changed":  {{true, func(t *testing.T, b []byte) []byte { return flipField(t, b, "kem_w") }}},
		"kem_ct changed": {{false, func(t *testing.T, b []byte) []byte { return flipField(t, b, "kem_ct") }}},
	}
	for mode, cfgs := range pqModes(t) {
		for cname, cs := range changes {
			t.Run(mode+"/"+cname, func(t *testing.T) {
				wc, hc := cfgs()
				o := runPair(t, wc, hc, func(fromWorker bool, idx int, body []byte) []byte {
					if idx != 0 {
						return body
					}
					for _, c := range cs {
						if c.fromWorker == fromWorker {
							body = c.edit(t, body)
						}
					}
					return body
				})
				if o.worker != nil || o.hub != nil {
					t.Fatal("a handshake with a changed kem member completed")
				}
				if o.workerErr == nil || o.hubErr == nil {
					t.Fatalf("worker %v, hub %v", o.workerErr, o.hubErr)
				}
				authFailed := errors.Is(o.workerErr, ErrBadSignature) || errors.Is(o.hubErr, ErrPairingConfirm)
				if strings.HasSuffix(cname, "removed") && !authFailed {
					t.Fatalf("not refused by the transcript authentication: worker %v, hub %v", o.workerErr, o.hubErr)
				}
			})
		}
	}
}

// TestMalformedKemMembersAreRefused: a kem_w of the wrong size or with an
// invalid encoding, and a kem_ct of the wrong size or without a kem_w, end the
// handshake.
func TestMalformedKemMembersAreRefused(t *testing.T) {
	setMember := func(t *testing.T, body []byte, name string, v []byte) []byte {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(body, &m); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(identity.B64(v))
		if err != nil {
			t.Fatal(err)
		}
		if v == nil {
			raw = json.RawMessage("null")
		}
		for k := range m {
			if strings.EqualFold(k, name) {
				delete(m, k)
			}
		}
		m[name] = raw
		out, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, tc := range []struct {
		name       string
		fromWorker bool
		classical  bool
		member     string
		value      []byte
		hubSide    bool
	}{
		{"short kem_w", true, false, "kem_w", make([]byte, mlkem.EncapsulationKeySize1024-1), true},
		{"ML-KEM-768 sized kem_w", true, false, "kem_w", make([]byte, mlkem.EncapsulationKeySize768), true},
		{"kem_w not reduced", true, false, "kem_w", bytes.Repeat([]byte{0xff}, mlkem.EncapsulationKeySize1024), true},
		{"short kem_ct", false, false, "kem_ct", make([]byte, mlkem.CiphertextSize1024-1), false},
		{"kem_ct without kem_w", false, true, "kem_ct", make([]byte, mlkem.CiphertextSize1024), false},
		{"empty kem_w", true, false, "kem_w", []byte{}, true},
		{"null kem_w", true, false, "kem_w", nil, true},
		{"empty kem_ct", false, false, "kem_ct", []byte{}, false},
		{"null kem_ct", false, false, "kem_ct", nil, false},
		{"empty KEM_W", true, false, "KEM_W", []byte{}, true},
		{"null Kem_Ct", false, false, "Kem_Ct", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wc, hc, _, _ := connectConfigs(t)
			wc.classical = tc.classical
			o := runPair(t, wc, hc, func(fromWorker bool, idx int, body []byte) []byte {
				if idx == 0 && fromWorker == tc.fromWorker {
					return setMember(t, body, tc.member, tc.value)
				}
				return body
			})
			if o.worker != nil || o.hub != nil {
				t.Fatal("handshake completed")
			}
			err := o.workerErr
			if tc.hubSide {
				err = o.hubErr
			}
			if !errors.Is(err, ErrProtocol) {
				t.Fatalf("got %v, want ErrProtocol", err)
			}
		})
	}
}

// TestHybridKeyDerivationVectors checks the hybrid key schedule and ML-KEM-1024
// against the golden vectors the thin Worker shares.
func TestHybridKeyDerivationVectors(t *testing.T) {
	var v vectorFile
	loadVectors(t, &v)
	if len(v.KDFHybrid) == 0 || len(v.MLKEM1024) == 0 {
		t.Fatal("no hybrid vectors")
	}
	dec := func(s string) []byte {
		b, err := hex.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, kv := range v.KDFHybrid {
		keys, err := deriveKeys(dec(kv.DH), dec(kv.KemSS), dec(kv.ISK), dec(kv.TranscriptHash))
		if err != nil {
			t.Fatal(err)
		}
		if hex.EncodeToString(keys.workerToHub[:]) != kv.WorkerToHub || hex.EncodeToString(keys.hubToWorker[:]) != kv.HubToWorker {
			t.Errorf("%s: keys %x / %x", kv.Name, keys.workerToHub, keys.hubToWorker)
		}
		classical, err := deriveKeys(dec(kv.DH), nil, dec(kv.ISK), dec(kv.TranscriptHash))
		if err != nil {
			t.Fatal(err)
		}
		if classical.workerToHub == keys.workerToHub || classical.hubToWorker == keys.hubToWorker {
			t.Errorf("%s: the ML-KEM secret leaves a key unchanged", kv.Name)
		}
	}
	for _, mv := range v.MLKEM1024 {
		dk, err := mlkem.NewDecapsulationKey1024(dec(mv.Seed))
		if err != nil {
			t.Fatal(err)
		}
		ek := dk.EncapsulationKey()
		if h := sha256.Sum256(ek.Bytes()); hex.EncodeToString(h[:]) != mv.EKSHA256 {
			t.Errorf("%s: encapsulation key hash %x", mv.Name, h)
		}
		ss, ct, err := mlkemtest.Encapsulate1024(ek, dec(mv.M))
		if err != nil {
			t.Fatal(err)
		}
		if h := sha256.Sum256(ct); hex.EncodeToString(h[:]) != mv.CTSHA256 || hex.EncodeToString(ss) != mv.SS {
			t.Errorf("%s: ciphertext hash %x, secret %x", mv.Name, h, ss)
		}
		if got, err := dk.Decapsulate(ct); err != nil || hex.EncodeToString(got) != mv.SS {
			t.Errorf("%s: decapsulated %x, %v", mv.Name, got, err)
		}
	}
}

// TestHybridPairCodeChannelKeys: a scripted Hub answers kem_w in pair_code
// mode; the Worker's channel keys are HKDF-SHA256 over X25519 secret ||
// ML-KEM-1024 secret || CPace ISK with the v2 labels, derived independently.
func TestHybridPairCodeChannelKeys(t *testing.T) {
	code := identity.NewPairingCode()
	hub := newHub(t)
	hubKey := hub.op
	wc := WorkerConfig{Key: mustKey(t), Name: "scripted", Mode: ModePairCode, PairingCode: code, Timeout: 5 * time.Second}

	wEnd, hEnd := net.Pipe()
	defer hEnd.Close()
	type res struct {
		r   *WorkerResult
		err error
	}
	done := make(chan res, 1)
	go func() { r, err := WorkerHandshake(wEnd, wc); done <- res{r, err} }()

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	workerBytes, err := expectFrame(hEnd, proto.TypeHello)
	must(err)
	var wh WorkerHello
	must(decode(workerBytes, &wh))
	ek, err := mlkem.NewEncapsulationKey1024(wh.KemW)
	must(err)
	ss, ct := ek.Encapsulate()
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	must(err)
	hh := HubHello{
		Type: proto.TypeHello, Version: proto.Current, HubPub: identity.B64(hub.cert.RootPub), HubCert: hub.cert.Bytes(),
		EphH: eph.PublicKey().Bytes(), KemCT: ct, Nonce: bytes.Repeat([]byte{7}, NonceSize),
	}
	hubBytes, err := sendFrame(hEnd, hh)
	must(err)
	hash := TranscriptHash(workerBytes, hubBytes)

	body, err := expectFrame(hEnd, proto.TypePakeMsg)
	must(err)
	var msgA pakeMsgFrame
	must(decode(body, &msgA))
	session, msgB, err := pake.Respond(pake.Params{Password: code.Password(), SessionID: hash[:]}, msgA.Msg)
	must(err)
	_, err = sendFrame(hEnd, pakeMsgFrame{Type: proto.TypePakeMsg, Msg: msgB})
	must(err)
	body, err = expectFrame(hEnd, proto.TypePakeConfirm)
	must(err)
	var wconf pakeConfirmFrame
	must(decode(body, &wconf))
	must(session.VerifyConfirmation(wconf.Tag))
	must(sendConfirm(hEnd, session, hubKey, hash[:]))
	sig, err := hubKey.Sign(identity.PurposeHandshakeHub, hash[:])
	must(err)
	_, err = sendFrame(hEnd, sigFrame{Type: proto.TypeSig, Sig: sig})
	must(err)
	_, err = expectFrame(hEnd, proto.TypeSig)
	must(err)

	r := <-done
	must(r.err)
	defer r.r.Channel.Close()
	if !r.r.hybrid {
		t.Fatal("worker did not use the hybrid key exchange")
	}

	wpub, err := ecdh.X25519().NewPublicKey(wh.EphW)
	must(err)
	dh, err := eph.ECDH(wpub)
	must(err)
	ikm := append(append(bytes.Clone(dh), ss...), session.Key()...)
	prk, err := hkdf.Extract(sha256.New, ikm, hash[:])
	must(err)
	aead := func(info string) cipher.AEAD {
		k, err := hkdf.Expand(sha256.New, prk, info, 32)
		must(err)
		a, err := chacha20poly1305.New(k)
		must(err)
		return a
	}
	w2h, h2w := aead("minion-hs-v2 key worker-to-hub"), aead("minion-hs-v2 key hub-to-worker")

	msg := []byte("from the scripted hub")
	hdr := []byte{0, 0, 0, byte(len(msg) + 16)}
	rec := h2w.Seal(hdr, make([]byte, 12), msg, hdr)
	go func() { _, _ = hEnd.Write(rec) }()
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(r.r.Channel, got); err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("channel did not accept a record sealed with the independently derived key: %q, %v", got, err)
	}
	out := []byte("from the worker")
	go func() { _, _ = r.r.Channel.Write(out) }()
	var h [4]byte
	_, err = io.ReadFull(hEnd, h[:])
	must(err)
	cto := make([]byte, binary.BigEndian.Uint32(h[:]))
	_, err = io.ReadFull(hEnd, cto)
	must(err)
	plain, err := w2h.Open(nil, make([]byte, 12), cto, h[:])
	if err != nil || !bytes.Equal(plain, out) {
		t.Fatalf("record emitted by the channel does not open under the independently derived key: %q, %v", plain, err)
	}
}
