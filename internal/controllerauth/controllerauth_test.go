package controllerauth

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// fixed is a deterministic Hub: root and operational key from fixed seeds
// and a certificate valid from 2026 to the end of 2035 (the golden vectors of the
// controller's Kotlin tests come from it).
type fixed struct {
	rootPriv ed25519.PrivateKey
	op       *identity.Key
	cert     *identity.HubCert
}

const goldenNow = int64(1_797_000_000_000) // 2026-12-12

func newFixed(t *testing.T) fixed {
	t.Helper()
	rootSeed := make([]byte, 32)
	opSeed := make([]byte, 32)
	for i := range rootSeed {
		rootSeed[i] = byte(i + 1)
		opSeed[i] = byte(0x80 + i)
	}
	rootPriv := ed25519.NewKeyFromSeed(rootSeed)
	op, err := identity.KeyFromSeed(opSeed)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := identity.IssueHubCert(rootPriv, op.Public(), 7, 1_767_225_600_000, 2_080_080_000_000)
	if err != nil {
		t.Fatal(err)
	}
	return fixed{rootPriv: rootPriv, op: op, cert: cert}
}

func installPayload() proto.ControllerOpPayload {
	return proto.ControllerOpPayload{V: 1, Op: proto.ControllerOpInstall, WorkerID: "0190d2a6-7b1e-7c3d-9a00-000000000001",
		Binding: "b-1", KeyID: KeyID([]byte("controller key")), ID: "job-1", Generation: 1,
		Nonce: []byte("0123456789abcdef"), Package: "org.example.notepad", VersionCode: 2,
		Signers: []string{KeyID([]byte("signer"))}, SHA256: KeyID([]byte("apk")), Size: 1234, Intent: "install",
		IssuedAtMS: goldenNow, TTLMS: InstallTTL.Milliseconds(), Actor: "user:u1"}
}

func TestWorkerUpdateAuthorizationIsSeparateAndExpires(t *testing.T) {
	f := newFixed(t)
	p := installPayload()
	p.Package = proto.ControllerWorkerPackage
	if _, err := SignOp(f.op, f.cert, p); !errors.Is(err, ErrMalformed) {
		t.Fatalf("generic install of Minion: %v", err)
	}
	p.Op = proto.ControllerOpWorkerUpdate
	p.Intent = "update_only"
	if _, err := SignOp(f.op, f.cert, p); !errors.Is(err, ErrMalformed) {
		t.Fatalf("ordinary install TTL for Worker update: %v", err)
	}
	p.TTLMS = WorkerUpdateTTL.Milliseconds()
	for _, tc := range []struct{ intent, pkg string }{
		{"reinstall", proto.ControllerWorkerPackage},
		{"update_only", "org.example.notepad"},
	} {
		invalid := p
		invalid.Intent, invalid.Package = tc.intent, tc.pkg
		if _, err := SignOp(f.op, f.cert, invalid); !errors.Is(err, ErrMalformed) {
			t.Fatalf("invalid Worker update %s %s: %v", invalid.Intent, invalid.Package, err)
		}
	}
	a, err := SignOp(f.op, f.cert, p)
	if err != nil {
		t.Fatal(err)
	}
	root := f.rootPriv.Public().(ed25519.PublicKey)
	if _, err := VerifyOp(root, a, goldenNow+p.TTLMS); err != nil {
		t.Fatalf("Worker update at TTL: %v", err)
	}
	if _, err := VerifyOp(root, a, goldenNow+p.TTLMS+1); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired Worker update: %v", err)
	}
}

func TestSignAndVerifyOp(t *testing.T) {
	f := newFixed(t)
	a, err := SignOp(f.op, f.cert, installPayload())
	if err != nil {
		t.Fatal(err)
	}
	root := f.rootPriv.Public().(ed25519.PublicKey)
	p, err := VerifyOp(root, a, goldenNow+1000)
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "job-1" || p.Package != "org.example.notepad" {
		t.Fatalf("payload = %+v", p)
	}
	// Expired, not yet valid, another root, a changed payload, a signature
	// for another purpose: all refused.
	if _, err := VerifyOp(root, a, goldenNow+InstallTTL.Milliseconds()+ClockSkew.Milliseconds()+1); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: %v", err)
	}
	if _, err := VerifyOp(root, a, goldenNow-ClockSkew.Milliseconds()-1); !errors.Is(err, ErrExpired) {
		t.Fatalf("early: %v", err)
	}
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := VerifyOp(other, a, goldenNow); !errors.Is(err, ErrSignature) {
		t.Fatalf("other root: %v", err)
	}
	changed := *a
	changed.Payload = append([]byte(nil), a.Payload...)
	changed.Payload[len(changed.Payload)-3] ^= 1
	if _, err := VerifyOp(root, &changed, goldenNow); err == nil {
		t.Fatal("a changed payload verified")
	}
	wrong := *a
	wrong.Sig, _ = f.op.Sign(identity.PurposePolicyMap, a.Payload)
	if _, err := VerifyOp(root, &wrong, goldenNow); !errors.Is(err, ErrSignature) {
		t.Fatalf("other purpose: %v", err)
	}
	// A certificate of another operational key.
	k2, _ := identity.GenerateKey()
	if _, err := SignOp(k2, f.cert, installPayload()); err == nil {
		t.Fatal("signed with a key the certificate does not name")
	}
}

func TestCheckOpRefusesBadShapes(t *testing.T) {
	f := newFixed(t)
	for name, mut := range map[string]func(*proto.ControllerOpPayload){
		"no nonce":    func(p *proto.ControllerOpPayload) { p.Nonce = nil },
		"bad package": func(p *proto.ControllerOpPayload) { p.Package = "notepad" },
		"bad digest":  func(p *proto.ControllerOpPayload) { p.SHA256 = "ABC" },
		"no signers":  func(p *proto.ControllerOpPayload) { p.Signers = nil },
		"long ttl":    func(p *proto.ControllerOpPayload) { p.TTLMS = time.Hour.Milliseconds() },
		"unknown op":  func(p *proto.ControllerOpPayload) { p.Op = "shell" },
		"bad action":  func(p *proto.ControllerOpPayload) { p.Op, p.Action = proto.ControllerOpPackages, "uninstall" },
		"hide nothing": func(p *proto.ControllerOpPayload) {
			p.Op, p.Action, p.Package = proto.ControllerOpPackages, PackagesHide, ""
		},
	} {
		p := installPayload()
		mut(&p)
		if _, err := SignOp(f.op, f.cert, p); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func controllerKey(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return k, spki
}

func TestControllerStatements(t *testing.T) {
	k, spki := controllerKey(t)
	facts := proto.ControllerFactsPayload{V: 1, JobID: "job-1", Generation: 1, Nonce: []byte("0123456789abcdef"),
		Package: "org.example.notepad", VersionCode: 2, Signers: []string{KeyID([]byte("signer"))},
		SHA256: KeyID([]byte("apk")), Size: 1234, KeyID: KeyID(spki), DeviceOwner: true}
	raw, _ := json.Marshal(facts)
	s, err := SignController(k, proto.ControllerPurposeFacts, raw)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeFacts(spki, s)
	if err != nil || got.JobID != "job-1" {
		t.Fatalf("facts = %+v, %v", got, err)
	}
	// The same bytes signed as a result do not pass as facts.
	r, _ := SignController(k, proto.ControllerPurposeResult, raw)
	if _, err := DecodeFacts(spki, r); !errors.Is(err, ErrSignature) {
		t.Fatalf("result as facts: %v", err)
	}
	// Another key.
	_, spki2 := controllerKey(t)
	if _, err := DecodeFacts(spki2, s); !errors.Is(err, ErrSignature) {
		t.Fatalf("other key: %v", err)
	}
	// Facts that name another key id are malformed.
	facts.KeyID = KeyID([]byte("x"))
	raw, _ = json.Marshal(facts)
	s, _ = SignController(k, proto.ControllerPurposeFacts, raw)
	if _, err := DecodeFacts(spki, s); !errors.Is(err, ErrMalformed) {
		t.Fatalf("key id: %v", err)
	}
	// An unknown field is malformed (strict).
	s, _ = SignController(k, proto.ControllerPurposeFacts, []byte(`{"v":1,"extra":true}`))
	if _, err := DecodeFacts(spki, s); !errors.Is(err, ErrMalformed) {
		t.Fatalf("unknown field: %v", err)
	}
}

func TestEnrollProvesPossession(t *testing.T) {
	k, spki := controllerKey(t)
	p := proto.ControllerEnrollPayload{V: 1, Binding: "secret", Key: spki, HubRoot: make([]byte, 32),
		Package: "cc.nasz.minion.controller", VersionCode: 1, DeviceOwner: true}
	raw, _ := json.Marshal(p)
	s, _ := SignController(k, proto.ControllerPurposeEnroll, raw)
	if got, err := DecodeEnroll(s); err != nil || got.Binding != "secret" {
		t.Fatalf("enroll = %+v, %v", got, err)
	}
	// Signed by another key than the one it names.
	k2, _ := controllerKey(t)
	s2, _ := SignController(k2, proto.ControllerPurposeEnroll, raw)
	if _, err := DecodeEnroll(s2); !errors.Is(err, ErrSignature) {
		t.Fatalf("foreign key: %v", err)
	}
}

func TestMatchInstall(t *testing.T) {
	p := installPayload()
	f := proto.ControllerFactsPayload{V: 1, JobID: p.ID, Generation: p.Generation, Nonce: p.Nonce, Package: p.Package,
		VersionCode: p.VersionCode, Signers: p.Signers, SHA256: p.SHA256, Size: p.Size, KeyID: p.KeyID}
	if err := MatchInstall(p, f, p.WorkerID, p.Binding); err != nil {
		t.Fatal(err)
	}
	f2 := f
	f2.SHA256 = KeyID([]byte("other apk"))
	if err := MatchInstall(p, f2, p.WorkerID, p.Binding); !errors.Is(err, ErrBindingMatch) {
		t.Fatal("a different APK matched")
	}
	if err := MatchInstall(p, f, p.WorkerID, "b-2"); !errors.Is(err, ErrBindingMatch) {
		t.Fatal("another enrollment matched")
	}
}

// TestGoldenVectors pins the bytes the controller's Kotlin tests verify
// (android/controller/src/test/.../AuthorizationTest.kt). With
// CONTROLLERAUTH_GOLDEN=1 it prints them.
func TestGoldenVectors(t *testing.T) {
	f := newFixed(t)
	a, err := SignOp(f.op, f.cert, installPayload())
	if err != nil {
		t.Fatal(err)
	}
	root := f.rootPriv.Public().(ed25519.PublicKey)
	if os.Getenv("CONTROLLERAUTH_GOLDEN") == "1" {
		t.Logf("root=%s", hex.EncodeToString(root))
		t.Logf("cert=%s", hex.EncodeToString(a.HubCert))
		t.Logf("payload=%s", hex.EncodeToString(a.Payload))
		t.Logf("sig=%s", hex.EncodeToString(a.Sig))
	}
	// Ed25519 is deterministic: the signature is fixed, and the Kotlin test
	// holds the same bytes.
	const wantSig = "680854a7ca1028d7b42336775fad890d8b2fe4dd7cd2153dc69041e01779da45" +
		"e4f92cf1de2abb4327ce61f8363b8ec0d4214294e9bd03938558796601a07b0d"
	if got := hex.EncodeToString(a.Sig); got != wantSig {
		t.Fatalf("signature changed: %s", got)
	}
	if _, err := VerifyOp(root, a, goldenNow); err != nil {
		t.Fatal(err)
	}
}

// TestCanonicalResultGolden pins the canonical package result bytes and their
// digest that the controller's Kotlin test (GateBTest.canonicalResultGolden)
// produces, and that a controller result statement carrying result_sha256
// decodes strictly (Gate B #7).
func TestCanonicalResultGolden(t *testing.T) {
	const canonical = `{"op_id":"0190d2a6-7b1e-7c3d-9a00-000000000001","action":"hide","package":"org.example.notepad",` +
		`"backend":"device_owner","outcome":"ok","effective":{"package":"org.example.notepad","version_code":2,` +
		`"hidden":true,"state":"hidden","enabled":true}}`
	const want = "3a48e0c87ae0533a51b2ff748f6139dbe54bcad26aaea028203f1ce94a22a9d0"
	if got := CanonicalResultDigest([]byte(canonical)); got != want {
		t.Fatalf("digest = %s", got)
	}
	var res struct {
		OpID      string `json:"op_id"`
		Effective struct {
			State  string `json:"state"`
			Hidden bool   `json:"hidden"`
		} `json:"effective"`
	}
	if err := json.Unmarshal([]byte(canonical), &res); err != nil || res.Effective.State != "hidden" || !res.Effective.Hidden {
		t.Fatalf("canonical = %+v, %v", res, err)
	}
	k, spki := controllerKey(t)
	payload, _ := json.Marshal(proto.ControllerResultPayload{V: 1, Op: proto.ControllerOpPackages, ID: res.OpID,
		KeyID: KeyID(spki), Outcome: "ok", AtMS: 1, ResultSHA256: want})
	s, _ := SignController(k, proto.ControllerPurposeResult, payload)
	p, err := DecodeResult(spki, s)
	if err != nil || p.ResultSHA256 != want {
		t.Fatalf("result = %+v, %v", p, err)
	}
}
