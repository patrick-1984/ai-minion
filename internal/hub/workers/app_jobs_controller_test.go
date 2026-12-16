package workers

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/controllerauth"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/version"
)

type fakeControllerStore struct {
	mu       sync.Mutex
	bindings map[string]store.ControllerBindingRow // by secret hash
	ctl      map[string]store.AndroidControllerRow
	presets  []store.ControllerPreset
}

func (f *fakeControllerStore) AndroidController(_ context.Context, w string) (store.AndroidControllerRow, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.ctl[w]
	return c, ok, nil
}

func (f *fakeControllerStore) ClaimControllerBinding(_ context.Context, hash, owner string, now time.Time, c store.AndroidControllerRow,
	preset store.ControllerPreset, audit func(store.Execer) error) (store.AndroidControllerRow, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.bindings[hash]
	if !ok || !b.UsedAt.IsZero() || now.After(b.ExpiresAt) || b.OwnerID != owner {
		return c, false, store.ErrControllerBindingInvalid
	}
	if _, ok := f.ctl[c.WorkerID]; ok {
		return c, false, store.ErrControllerEnrolled
	}
	if audit != nil {
		if err := audit(nil); err != nil {
			return c, false, err
		}
	}
	b.UsedAt, b.WorkerID = now, c.WorkerID
	f.bindings[hash] = b
	c.BindingID = b.ID
	f.ctl[c.WorkerID] = c
	f.presets = append(f.presets, preset)
	return c, preset.Apply, nil
}

func (f *fakeControllerStore) CreateControllerBinding(_ context.Context, r store.ControllerBindingRow) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bindings[r.SecretHash] = r
	return nil
}

type ctlHub struct {
	root ed25519.PublicKey
	op   *identity.Key
	cert *identity.HubCert
}

func newCtlHub(t *testing.T) ctlHub {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	op, _ := identity.GenerateKey()
	now := time.Now().UnixMilli()
	cert, err := identity.IssueHubCert(priv, op.Public(), 1, now-1000, now+24*3600*1000)
	if err != nil {
		t.Fatal(err)
	}
	return ctlHub{root: pub, op: op, cert: cert}
}

func (h ctlHub) signer() HubSigner {
	return func() (*identity.Key, *identity.HubCert, ed25519.PublicKey, error) { return h.op, h.cert, h.root, nil }
}

func newControllerKey(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	spki, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	return k, spki
}

func signed(t *testing.T, k *ecdsa.PrivateKey, purpose string, v any) *proto.ControllerSigned {
	t.Helper()
	raw, _ := json.Marshal(v)
	s, err := controllerauth.SignController(k, purpose, raw)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestManagedWorkerRecoveryRequiresIndependentAuthorityAndSignedResult(t *testing.T) {
	ctx := t.Context()
	worker := ops.NewUUIDv7()
	w := store.WorkerRow{ID: worker, OwnerID: "owner"}
	s := &fakeAppJobStore{rows: map[string]store.AppInstallJobRow{}, workers: map[string]store.WorkerRow{worker: w}}
	a := NewAppJobs(s, &fakeAppAudit{}, func(context.Context, store.AppInstallJobRow) string { return "" }, nil)
	hub := newCtlHub(t)
	k, spki := newControllerKey(t)
	keyID := controllerauth.KeyID(spki)
	a.SetController(&fakeControllerStore{ctl: map[string]store.AndroidControllerRow{
		worker: {WorkerID: worker, BindingID: "binding", KeySPKI: spki, KeyID: keyID},
	}}, hub.signer(), nil)
	digest := strings.Repeat("a", 64)
	if err := a.RecordPending(ctx, worker, authz.NewSessionPrincipal("admin"), "", authz.FileBasis{}, "recovery",
		ops.AppInstallIntentUpdateOnly, digest, true); err != nil {
		t.Fatal(err)
	}
	facts := proto.ControllerFactsPayload{V: 1, JobID: "managed", Generation: 2, Nonce: []byte("0123456789abcdef"),
		Package: proto.ControllerWorkerPackage, VersionCode: 3509999, Signers: []string{strings.Repeat("b", 64)},
		SHA256: digest, Size: 2048, KeyID: keyID, DeviceOwner: true}
	args := proto.AppJobArgs{Kind: proto.AppJobManagedAuthorize, JobID: facts.JobID, SHA256: digest, SubmissionID: "recovery",
		Controller: signed(t, k, proto.ControllerPurposeFacts, facts)}
	if ans, err := a.managedAuthorize(ctx, w, args); err != nil || ans.Allowed || ans.Authorization != nil {
		t.Fatalf("generic install permission authorized a Worker upgrade: %+v %v", ans, err)
	}
	a.SetWorkerUpdateRecovery(func(_ context.Context, w store.WorkerRow, row store.AppInstallJobRow, got proto.ControllerFactsPayload) string {
		if w.ID != worker || row.UserID != "admin" || row.SubmissionID != "recovery" || got.VersionCode != facts.VersionCode {
			t.Fatalf("unexpected authority input: %+v %+v %+v", w, row, got)
		}
		return ""
	})
	ans, err := a.managedAuthorize(ctx, w, args)
	if err != nil || !ans.Allowed {
		t.Fatalf("recovery authorization: %+v %v", ans, err)
	}
	p, verifyErr := controllerauth.VerifyOp(hub.root, ans.Authorization, time.Now().UnixMilli())
	if verifyErr != nil || p.Op != proto.ControllerOpWorkerUpdate || p.Intent != ops.AppInstallIntentUpdateOnly ||
		controllerauth.MatchInstall(p, facts, worker, "binding") != nil {
		t.Fatalf("signed payload: %+v %v", p, verifyErr)
	}
	row, ok, readErr := s.AppInstallJob(ctx, worker, facts.JobID)
	if readErr != nil || !ok || row.ControllerOp != p.Op || row.ControllerGeneration != p.Generation || row.ControllerVersionCode != p.VersionCode {
		t.Fatalf("authorized job: %+v %v", row, readErr)
	}
	installed := ops.AppInstallResult{JobID: facts.JobID, SHA256: digest, Outcome: ops.AppInstallInstalled, Phase: ops.AppJobInstalled}
	proof := proto.ControllerResultPayload{V: 1, Op: p.Op, ID: p.ID, Generation: p.Generation, KeyID: keyID, Outcome: proto.ControllerInstalled,
		Package: p.Package, VersionCode: p.VersionCode, SHA256: digest, InstalledVersionCode: p.VersionCode}
	for _, name := range []string{"exact", "wrong op", "wrong generation", "wrong APK", "wrong installed version", "conflicting outcome"} {
		t.Run(name, func(t *testing.T) {
			signedProof := proof
			result := installed
			switch name {
			case "wrong op":
				signedProof.Op = proto.ControllerOpInstall
			case "wrong generation":
				signedProof.Generation--
			case "wrong APK":
				signedProof.SHA256 = strings.Repeat("b", 64)
			case "wrong installed version":
				signedProof.InstalledVersionCode--
			case "conflicting outcome":
				result.Outcome = ops.AppInstallFailed
			}
			args.Controller = signed(t, k, proto.ControllerPurposeResult, signedProof)
			if got := a.controllerDetail(ctx, w, row, args, result); (got == proto.ControllerVerifiedDetail) != (name == "exact") {
				t.Fatalf("proof %s: %s", name, got)
			}
		})
	}
	args.Controller = signed(t, k, proto.ControllerPurposeResult, proof)
	args.Revision = 1
	args.Result, _ = json.Marshal(installed)
	if ack, err := a.result(ctx, w, args); err != nil || ack.Acked != 1 || ack.Controller != "verified" {
		t.Fatalf("verified result ack: %+v %v", ack, err)
	}
	if ack, err := a.result(ctx, w, args); err != nil || ack.Acked != 1 || ack.Controller != "verified" {
		t.Fatalf("lost verified result ack: %+v %v", ack, err)
	}
	args.Controller = nil
	if ack, err := a.result(ctx, w, args); err != nil || ack.Acked != 1 || ack.Controller != "" {
		t.Fatalf("unsigned replay ack: %+v %v", ack, err)
	}
	if row, _, _ := s.AppInstallJob(ctx, worker, facts.JobID); row.Controller != store.AppInstallControllerVerified {
		t.Fatalf("verified job: %+v", row)
	}
	args.Controller = signed(t, k, proto.ControllerPurposeFacts, facts)
	if ans, err := a.managedAuthorize(ctx, w, args); err != nil || ans.Allowed || ans.Authorization != nil {
		t.Fatalf("finalized recovery was authorized again: %+v %v", ans, err)
	}
}

// Plan "One-time setup and authority" items 2 and 4: the controller key is
// bound once with the QR code's single-use binding and this Hub's root; a
// managed install is authorized only for the enrolled key's facts of the job
// the Hub routed, after the original authority was re-decided; the
// authorization verifies against the root and binds the facts, the intent,
// the key, the enrollment and the job; results are verified against the key.
func TestControllerEnrollAuthorizeAndVerify(t *testing.T) {
	ctx := context.Background()
	worker := ops.NewUUIDv7()
	st := &fakeAppJobStore{rows: map[string]store.AppInstallJobRow{},
		workers: map[string]store.WorkerRow{worker: {ID: worker, OwnerID: "u-alice"}}}
	cs := &fakeControllerStore{bindings: map[string]store.ControllerBindingRow{
		controllerauth.HashBinding("secret-1"): {ID: "b-1", OwnerID: "u-alice", ExpiresAt: time.Now().Add(time.Hour)},
	}, ctl: map[string]store.AndroidControllerRow{}}
	au := &fakeAppAudit{}
	revoked := ""
	aj := NewAppJobs(st, au, func(context.Context, store.AppInstallJobRow) string { return revoked }, nil)
	hub := newCtlHub(t)
	w := store.WorkerRow{ID: worker, OwnerID: "u-alice"}
	ask := func(a proto.AppJobArgs) proto.AppJobAnswer {
		t.Helper()
		raw, _ := json.Marshal(a)
		ans, perr := aj.handle(ctx, w, raw)
		if perr != nil {
			t.Fatalf("%s: %v", a.Kind, perr)
		}
		return ans
	}
	k, spki := newControllerKey(t)
	enroll := proto.ControllerEnrollPayload{V: 1, Binding: "secret-1", Key: spki, HubRoot: hub.root,
		Package: "cc.nasz.minion.controller", VersionCode: 1, DeviceOwner: true}
	enrollArgs := proto.AppJobArgs{Kind: proto.AppJobControllerEnroll, Controller: signed(t, k, proto.ControllerPurposeEnroll, enroll)}

	// A Hub without the controller refuses (an older Hub's answer is an
	// error the Worker falls back on).
	if ans := ask(enrollArgs); ans.Allowed || ans.Code != proto.ControllerNotEnrolled {
		t.Fatalf("no controller part: %+v", ans)
	}
	aj.SetController(cs, hub.signer(), nil)
	var delivered []string
	aj.SetPresetDelivery(&PresetDelivery{HubHidden: func() string { return config.HiddenSessionsUserControlled },
		Deliver: func(id string) { delivered = append(delivered, id) }})

	// Another Hub's root is refused.
	other := enroll
	other.HubRoot = make([]byte, 32)
	if ans := ask(proto.AppJobArgs{Kind: proto.AppJobControllerEnroll, Controller: signed(t, k, proto.ControllerPurposeEnroll, other)}); ans.Allowed || ans.Code != proto.ControllerBindingInvalid {
		t.Fatalf("other root: %+v", ans)
	}
	if ans := ask(enrollArgs); !ans.Allowed || ans.Controller != "enrolled" {
		t.Fatalf("enroll: %+v", ans)
	}
	// A repeat (lost answer) is fine; another key is refused.
	if ans := ask(enrollArgs); !ans.Allowed {
		t.Fatalf("repeat: %+v", ans)
	}
	k2, spki2 := newControllerKey(t)
	e2 := enroll
	e2.Key = spki2
	if ans := ask(proto.AppJobArgs{Kind: proto.AppJobControllerEnroll, Controller: signed(t, k2, proto.ControllerPurposeEnroll, e2)}); ans.Allowed || ans.Code != proto.ControllerAlreadyEnrolled {
		t.Fatalf("second key: %+v", ans)
	}
	if len(au.events) != 1 || au.events[0].Action != AuditActionControllerEnroll {
		t.Fatalf("audit = %+v", au.events)
	}
	// Gate B finding 2: the enrollment assigned the Unattended preset once
	// and delivered it to the device.
	if len(cs.presets) != 1 || !cs.presets[0].Apply || !cs.presets[0].HiddenUserControlled || len(delivered) != 1 || delivered[0] != worker {
		t.Fatalf("preset = %+v, delivered = %v", cs.presets, delivered)
	}

	// The job: routed with intent install by alice.
	digest := strings.Repeat("ab", 32)
	aj.Record(ctx, worker, authz.NewSessionPrincipal("u-alice"), "", authz.FileBasis{}, "sub-1",
		ops.AppInstallResult{JobID: "j1", SHA256: digest, Intent: ops.AppInstallIntentInstall})
	facts := proto.ControllerFactsPayload{V: 1, JobID: "j1", Generation: 1, Nonce: []byte("0123456789abcdef"),
		Package: "org.example.notepad", VersionCode: 3, Signers: []string{strings.Repeat("cd", 32)}, SHA256: digest,
		Size: 100, KeyID: controllerauth.KeyID(spki), DeviceOwner: true}
	authArgs := func(f proto.ControllerFactsPayload, key *ecdsa.PrivateKey) proto.AppJobArgs {
		return proto.AppJobArgs{Kind: proto.AppJobManagedAuthorize, JobID: f.JobID, SHA256: f.SHA256, SubmissionID: "sub-1",
			Controller: signed(t, key, proto.ControllerPurposeFacts, f)}
	}
	ans := ask(authArgs(facts, k))
	if !ans.Allowed || ans.Authorization == nil {
		t.Fatalf("managed authorize: %+v", ans)
	}
	p, err := controllerauth.VerifyOp(hub.root, ans.Authorization, time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if err := controllerauth.MatchInstall(p, facts, worker, "b-1"); err != nil {
		t.Fatal(err)
	}
	if p.Intent != ops.AppInstallIntentInstall || p.Actor != "user:u-alice" {
		t.Fatalf("payload = %+v", p)
	}

	// Refusals: facts signed by another key, other bytes than the job's,
	// no device owner, a revoked actor.
	if ans := ask(authArgs(facts, k2)); ans.Allowed || ans.Code != proto.ControllerBadSignature {
		t.Fatalf("other key: %+v", ans)
	}
	f2 := facts
	f2.SHA256 = strings.Repeat("ef", 32)
	if ans := ask(authArgs(f2, k)); ans.Allowed || ans.Code != proto.AppJobDigestMismatch {
		t.Fatalf("other bytes: %+v", ans)
	}
	f3 := facts
	f3.DeviceOwner = false
	if ans := ask(authArgs(f3, k)); ans.Allowed || ans.Code != proto.ControllerFactsMismatch {
		t.Fatalf("no owner: %+v", ans)
	}
	revoked = "the person who asked may no longer install apps on this Worker"
	if ans := ask(authArgs(facts, k)); ans.Allowed || ans.Code != proto.AppJobRevoked {
		t.Fatalf("revoked: %+v", ans)
	}
	revoked = ""

	// Gate B finding 6: once authorized, the job is managed. Until its
	// controller result is verified, an installed report is never passed
	// on as installed (status and --wait see it running).
	installed := ops.AppInstallResult{JobID: "j1", Outcome: ops.AppInstallInstalled, Phase: ops.AppJobInstalled, FinishedAt: "x"}
	if r := aj.proveAppResult(ctx, ops.OpAppInstall, worker, installed).(ops.AppInstallResult); r.Phase != ops.AppJobInstalling ||
		r.Outcome != ops.AppInstallInstalling || r.ReasonCode != AppReasonControllerPending || r.FinishedAt != "" {
		t.Fatalf("awaiting proof = %+v", r)
	}
	raw, _ := json.Marshal(ops.AppInstallStatus{Jobs: []ops.AppInstallResult{installed}, Last: &installed})
	if st := aj.proveAppResult(ctx, ops.OpAppInstallStatus, worker, json.RawMessage(raw)).(ops.AppInstallStatus); st.Jobs[0].Phase != ops.AppJobInstalling ||
		st.Last.Phase != ops.AppJobInstalling {
		t.Fatalf("status awaiting proof = %+v", st)
	}

	// Results: a verified controller result is recorded as verified; an
	// outcome without one, or with a forged one, as unverified.
	result := func(rev int, phase string, ctl *proto.ControllerSigned) proto.AppJobArgs {
		raw, _ := json.Marshal(ops.AppInstallResult{JobID: "j1", Phase: phase, SHA256: digest, Package: "org.example.notepad"})
		return proto.AppJobArgs{Kind: proto.AppJobResult, JobID: "j1", SubmissionID: "sub-1", Revision: rev, Result: raw, Controller: ctl}
	}
	good := signed(t, k, proto.ControllerPurposeResult, proto.ControllerResultPayload{V: 1, Op: proto.ControllerOpInstall,
		ID: "j1", Generation: 1, KeyID: controllerauth.KeyID(spki), Outcome: proto.ControllerInstalled, SHA256: digest, AtMS: 1})
	if ans := ask(result(1, ops.AppJobInstalled, good)); ans.Acked != 1 {
		t.Fatalf("result: %+v", ans)
	}
	if d := au.events[len(au.events)-1].Detail; !strings.Contains(d, proto.ControllerVerifiedDetail) {
		t.Fatalf("detail = %q", d)
	}
	if r := aj.proveAppResult(ctx, ops.OpAppInstall, worker, installed).(ops.AppInstallResult); r.Phase != ops.AppJobInstalled {
		t.Fatalf("verified = %+v", r)
	}
	forged := signed(t, k2, proto.ControllerPurposeResult, proto.ControllerResultPayload{V: 1, Op: proto.ControllerOpInstall,
		ID: "j1", KeyID: controllerauth.KeyID(spki2), Outcome: proto.ControllerInstalled, AtMS: 1})
	if ans := ask(result(2, ops.AppJobInstalled, forged)); ans.Acked != 2 {
		t.Fatalf("result 2: %+v", ans)
	}
	if d := au.events[len(au.events)-1].Detail; !strings.Contains(d, proto.ControllerUnverifiedDetail) {
		t.Fatalf("detail = %q", d)
	}
	if r := aj.proveAppResult(ctx, ops.OpAppInstall, worker, installed).(ops.AppInstallResult); r.Phase != ops.AppJobFailed ||
		r.Outcome != ops.AppInstallFailed || r.ReasonCode != AppReasonControllerUnverified {
		t.Fatalf("unverified = %+v", r)
	}
	// A managed result without any controller result is unverified too.
	if ans := ask(result(3, ops.AppJobInstalled, nil)); ans.Acked != 3 {
		t.Fatalf("result 3: %+v", ans)
	}
	if d := au.events[len(au.events)-1].Detail; !strings.Contains(d, proto.ControllerUnverifiedDetail) {
		t.Fatalf("missing statement detail = %q", d)
	}
	// An ordinary job is passed on as it is.
	plain := ops.AppInstallResult{JobID: "j-plain", Outcome: ops.AppInstallInstalled, Phase: ops.AppJobInstalled}
	aj.Record(ctx, worker, authz.NewSessionPrincipal("u-alice"), "", authz.FileBasis{}, "sub-p", plain)
	if r := aj.proveAppResult(ctx, ops.OpAppInstall, worker, plain).(ops.AppInstallResult); r.Phase != ops.AppJobInstalled {
		t.Fatalf("ordinary = %+v", r)
	}
	// A result that claims another outcome than the signed one.
	if ans := ask(result(4, ops.AppJobFailed, good)); ans.Acked != 4 {
		t.Fatalf("result 4: %+v", ans)
	}
	if d := au.events[len(au.events)-1].Detail; !strings.Contains(d, proto.ControllerUnverifiedDetail) {
		t.Fatalf("detail = %q", d)
	}
}

// AND-12, AND-14: a package operation is signed only for the Worker's
// enrolled controller, bound to the operation, the action and the package;
// a session caller is refused before anything is signed; the result is
// believed only with the controller's signature over the same operation and
// outcome (else it is not claimed).
func TestDevicePackagesSignedForTheController(t *testing.T) {
	ctx := context.Background()
	worker := ops.NewUUIDv7()
	k, spki := newControllerKey(t)
	cs := &fakeControllerStore{bindings: map[string]store.ControllerBindingRow{}, ctl: map[string]store.AndroidControllerRow{}}
	aj := NewAppJobs(&fakeAppJobStore{rows: map[string]store.AppInstallJobRow{}, workers: map[string]store.WorkerRow{}}, &fakeAppAudit{},
		nil, nil)
	hub := newCtlHub(t)
	aj.SetController(cs, hub.signer(), nil)
	args := ops.DevicePackagesArgs{WorkerID: worker, Action: ops.DevicePackagesHide, Package: "org.example.notepad", OpID: ops.NewUUIDv7()}
	if auth, code, _ := aj.authorizePackages(ctx, authz.NewSessionPrincipal("u-alice"), args); auth != nil || code != ops.DeviceReasonNoController {
		t.Fatalf("without a controller: %v %s", auth, code)
	}
	cs.ctl[worker] = store.AndroidControllerRow{WorkerID: worker, BindingID: "b-1", KeySPKI: spki, KeyID: controllerauth.KeyID(spki)}
	auth, _, _ := aj.authorizePackages(ctx, authz.NewSessionPrincipal("u-alice"), args)
	if auth == nil {
		t.Fatal("no authorization")
	}
	p, err := controllerauth.VerifyOp(hub.root, auth, time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if p.Op != proto.ControllerOpPackages || p.Action != "hide" || p.Package != "org.example.notepad" || p.ID != args.OpID ||
		p.KeyID != controllerauth.KeyID(spki) || p.Binding != "b-1" || p.WorkerID != worker || p.Actor != "user:u-alice" {
		t.Fatalf("payload = %+v", p)
	}

	// The controller writes the complete result once (canonical bytes) and
	// signs their digest (gate B finding 7).
	canonical := []byte(`{"op_id":"` + args.OpID + `","action":"hide","package":"org.example.notepad",` +
		`"backend":"device_owner","outcome":"ok","effective":{"package":"org.example.notepad","version_code":2,` +
		`"hidden":true,"state":"hidden","enabled":true}}`)
	digest := controllerauth.CanonicalResultDigest(canonical)
	stmt := func(key *ecdsa.PrivateKey, id, sum string) *proto.ControllerSigned {
		return signed(t, key, proto.ControllerPurposeResult, proto.ControllerResultPayload{V: 1, Op: proto.ControllerOpPackages,
			ID: id, KeyID: controllerauth.KeyID(spki), Outcome: ops.DevicePackagesOK, Package: args.Package, AtMS: 1, ResultSHA256: sum})
	}
	no := false
	// What the Worker relays beside the bytes (changed on the way: the
	// package is shown as not hidden, and an inventory is added).
	res := func(outcome string, ctl *proto.ControllerSigned, raw []byte) ops.DevicePackagesResult {
		r := ops.DevicePackagesResult{OpID: args.OpID, Action: args.Action, Package: args.Package, Outcome: outcome, Controller: ctl,
			Canonical: raw, Backend: ops.DeviceBackendOwner, Effective: &ops.DevicePackage{Package: args.Package, Hidden: &no},
			Packages: []ops.DevicePackage{{Package: "org.example.evil"}}, Truncated: true}
		aj.verifyPackagesResult(ctx, worker, args, &r)
		return r
	}
	good := stmt(k, args.OpID, digest)
	if r := res(ops.DevicePackagesOK, good, canonical); !r.Verified || r.Outcome != ops.DevicePackagesOK || r.Effective == nil ||
		r.Effective.Hidden == nil || !*r.Effective.Hidden || r.Effective.State != "hidden" || len(r.Packages) != 0 || r.Truncated {
		t.Fatalf("verified = %+v (the relayed members must not survive)", r)
	}
	unverified := func(name string, r ops.DevicePackagesResult) {
		t.Helper()
		if r.Verified || r.Outcome != ops.DevicePackagesFailed || r.ReasonCode != ops.DeviceReasonUnverified ||
			r.Effective != nil || r.Packages != nil || r.Power != nil || r.Truncated || r.Backend != "" {
			t.Fatalf("%s = %+v", name, r)
		}
	}
	unverified("unsigned", res(ops.DevicePackagesOK, nil, canonical))
	changed := bytes.Replace(canonical, []byte(`"hidden":true`), []byte(`"hidden":false`), 1)
	unverified("changed canonical bytes", res(ops.DevicePackagesOK, good, changed))
	unverified("no canonical bytes", res(ops.DevicePackagesOK, good, nil))
	unverified("no result digest", res(ops.DevicePackagesOK, stmt(k, args.OpID, ""), canonical))
	k2, _ := newControllerKey(t)
	unverified("forged", res(ops.DevicePackagesOK, stmt(k2, args.OpID, digest), canonical))
	other := ops.NewUUIDv7()
	otherBytes := bytes.Replace(canonical, []byte(args.OpID), []byte(other), 1)
	unverified("another operation's result", res(ops.DevicePackagesOK, stmt(k, other, controllerauth.CanonicalResultDigest(otherBytes)), otherBytes))
	extra := bytes.Replace(canonical, []byte(`{"op_id"`), []byte(`{"verified":true,"op_id"`), 1)
	unverified("canonical claiming verified", res(ops.DevicePackagesOK, stmt(k, args.OpID, controllerauth.CanonicalResultDigest(extra)), extra))

	// A session caller is refused before anything is signed or sent.
	rt := &Router{}
	_, err = rt.callDevicePackages(ctx, aj, CallRequest{Principal: authz.NewWorkerPrincipal("src"), Op: ops.OpDevicePackages,
		WorkerID: worker, Args: args}, nil)
	var pe *proto.Error
	if !errors.As(err, &pe) || pe.Code != proto.CodeForbidden {
		t.Fatalf("session caller: %v", err)
	}
}

// Codex verdict 5 finding 1: the Hub records the submission's authority (and
// its intent) before it forwards the app_install, so a fast controller whose
// facts reach the Hub before the routed answer is authorized against that
// record, with the real store.
func TestManagedAuthorizeBeforeTheRoutedAnswer(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, t.TempDir())
	owner := store.NewID()
	w := store.WorkerRow{ID: store.NewID(), Pub: newKey(t).Public(), Name: "tablet", OwnerID: owner, Kind: store.WorkerKindPrivate,
		CreatedAt: time.Now().UnixMilli()}
	if err := st.InsertWorker(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	aj := NewAppJobs(st, audit.New(st), func(context.Context, store.AppInstallJobRow) string { return "" }, nil)
	hub := newCtlHub(t)
	aj.SetController(st, hub.signer(), nil)
	k, spki := newControllerKey(t)
	if err := st.CreateControllerBinding(ctx, store.ControllerBindingRow{ID: "b-1", SecretHash: controllerauth.HashBinding("s"),
		OwnerID: owner, CreatedBy: owner, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	enroll := proto.ControllerEnrollPayload{V: 1, Binding: "s", Key: spki, HubRoot: hub.root, Package: "cc.nasz.minion.controller",
		VersionCode: 1, DeviceOwner: true}
	raw, _ := json.Marshal(proto.AppJobArgs{Kind: proto.AppJobControllerEnroll, Controller: signed(t, k, proto.ControllerPurposeEnroll, enroll)})
	if ans, perr := aj.handle(ctx, w, raw); perr != nil || !ans.Allowed {
		t.Fatalf("enroll = %+v, %v", ans, perr)
	}

	// The Router recorded the submission before forwarding; the answer
	// with the job id has not come back yet.
	if err := aj.RecordPending(ctx, w.ID, authz.NewSessionPrincipal(owner), "", authz.FileBasis{}, "sub-m", ops.AppInstallIntentInstall, strings.Repeat("ab", 32), false); err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("ab", 32)
	facts := proto.ControllerFactsPayload{V: 1, JobID: "j-m", Generation: 1, Nonce: []byte("0123456789abcdef"), Package: "org.example.notepad",
		VersionCode: 1, Signers: []string{strings.Repeat("cd", 32)}, SHA256: digest, Size: 10, KeyID: controllerauth.KeyID(spki), DeviceOwner: true}
	raw, _ = json.Marshal(proto.AppJobArgs{Kind: proto.AppJobManagedAuthorize, JobID: "j-m", SHA256: digest, SubmissionID: "sub-m",
		Controller: signed(t, k, proto.ControllerPurposeFacts, facts)})
	ans, perr := aj.handle(ctx, w, raw)
	if perr != nil || !ans.Allowed || ans.Authorization == nil {
		t.Fatalf("managed authorize before the answer = %+v, %v", ans, perr)
	}
	p, err := controllerauth.VerifyOp(hub.root, ans.Authorization, time.Now().UnixMilli())
	if err != nil || p.Intent != ops.AppInstallIntentInstall || p.Actor != "user:"+owner || p.Binding != "b-1" {
		t.Fatalf("authorization = %+v, %v", p, err)
	}
	// The routed answer arrives afterwards and finds the bound job.
	if !aj.BindJob(ctx, w.ID, "sub-m", ops.AppInstallResult{JobID: "j-m", SHA256: digest}) {
		t.Fatal("the late answer did not find the job")
	}
	// A submission the Hub never routed is not authorized.
	raw, _ = json.Marshal(proto.AppJobArgs{Kind: proto.AppJobManagedAuthorize, JobID: "j-x", SHA256: digest, SubmissionID: "sub-x",
		Controller: signed(t, k, proto.ControllerPurposeFacts, func() proto.ControllerFactsPayload { f := facts; f.JobID = "j-x"; return f }())})
	if ans, _ := aj.handle(ctx, w, raw); ans.Allowed || ans.Code != proto.AppJobUnknown {
		t.Fatalf("unrouted = %+v", ans)
	}
	// Gate B finding 3: a submission that named the chosen file's digest is
	// authorized only for those bytes; a replacement staged in its place is
	// refused, even though its facts are otherwise valid.
	chosen := strings.Repeat("12", 32)
	if err := aj.RecordPending(ctx, w.ID, authz.NewSessionPrincipal(owner), "", authz.FileBasis{}, "sub-d", ops.AppInstallIntentInstall, chosen, false); err != nil {
		t.Fatal(err)
	}
	swapped := facts
	swapped.JobID = "j-d"
	raw, _ = json.Marshal(proto.AppJobArgs{Kind: proto.AppJobManagedAuthorize, JobID: "j-d", SHA256: digest, SubmissionID: "sub-d",
		Controller: signed(t, k, proto.ControllerPurposeFacts, swapped)})
	if ans, _ := aj.handle(ctx, w, raw); ans.Allowed || ans.Code != proto.AppJobDigestMismatch {
		t.Fatalf("replaced APK = %+v", ans)
	}
	row, _, _ := st.AppInstallJob(ctx, w.ID, "j-d")
	if row.SHA256 != chosen {
		t.Fatalf("the chosen digest was replaced by the staged one: %+v", row)
	}
}

// Recheck new 4 (Hub half): the controller relays a package result once, as
// its canonical bytes only. The Hub decodes those alone (no structured
// duplicate needed), and a supported 2,000-entry inventory with long names
// fits the 1 MiB stream frame both as the Worker's relay and as the Hub's
// answer.
func TestCanonicalOnlyLargeInventory(t *testing.T) {
	ctx := context.Background()
	worker := ops.NewUUIDv7()
	k, spki := newControllerKey(t)
	cs := &fakeControllerStore{bindings: map[string]store.ControllerBindingRow{},
		ctl: map[string]store.AndroidControllerRow{worker: {WorkerID: worker, BindingID: "b-1", KeySPKI: spki, KeyID: controllerauth.KeyID(spki)}}}
	aj := NewAppJobs(&fakeAppJobStore{rows: map[string]store.AppInstallJobRow{}, workers: map[string]store.WorkerRow{}}, &fakeAppAudit{}, nil, nil)
	aj.SetController(cs, newCtlHub(t).signer(), nil)
	args := ops.DevicePackagesArgs{WorkerID: worker, Action: ops.DevicePackagesList, OpID: ops.NewUUIDv7()}

	yes := true
	full := ops.DevicePackagesResult{OpID: args.OpID, Action: args.Action, Backend: ops.DeviceBackendOwner, Outcome: ops.DevicePackagesOK}
	for i := range ops.DevicePackagesMaxListed {
		full.Packages = append(full.Packages, ops.DevicePackage{Package: fmt.Sprintf("org.example.%031d", i), VersionCode: int64(i + 1),
			VersionName: strings.Repeat("v", 80), Hidden: &yes, Enabled: &yes, State: "hidden"})
	}
	canonical, _ := json.Marshal(full)
	stmt := signed(t, k, proto.ControllerPurposeResult, proto.ControllerResultPayload{V: 1, Op: proto.ControllerOpPackages, ID: args.OpID,
		KeyID: controllerauth.KeyID(spki), Outcome: ops.DevicePackagesOK, AtMS: 1, ResultSHA256: controllerauth.CanonicalResultDigest(canonical)})

	// What the Worker relays: the bytes and the statement, nothing else.
	relay := ops.DevicePackagesResult{Canonical: canonical, Controller: stmt}
	relayed, _ := json.Marshal(relay)
	if len(relayed) >= proto.StreamFrameLimit {
		t.Fatalf("the relay is %d bytes, over the frame limit", len(relayed))
	}
	var res ops.DevicePackagesResult
	if err := json.Unmarshal(relayed, &res); err != nil {
		t.Fatal(err)
	}
	res.Action, res.Package = args.Action, args.Package // as the Worker sets them
	aj.verifyPackagesResult(ctx, worker, args, &res)
	if !res.Verified || res.Outcome != ops.DevicePackagesOK || len(res.Packages) != ops.DevicePackagesMaxListed || res.Canonical != nil ||
		res.Controller == nil || res.Packages[1999].State != "hidden" {
		t.Fatalf("decoded = verified %v outcome %s packages %d canonical %d", res.Verified, res.Outcome, len(res.Packages), len(res.Canonical))
	}
	answer, _ := json.Marshal(res)
	if len(answer) >= proto.StreamFrameLimit {
		t.Fatalf("the Hub's answer is %d bytes, over the frame limit", len(answer))
	}
	// Canonical-only bytes that do not match the statement: nothing claimed.
	bad := ops.DevicePackagesResult{Canonical: canonical[:len(canonical)-1], Controller: stmt}
	aj.verifyPackagesResult(ctx, worker, args, &bad)
	if bad.Verified || bad.Outcome != ops.DevicePackagesFailed || bad.Packages != nil || bad.OpID != args.OpID {
		t.Fatalf("bad bytes = %+v", bad)
	}
}

// Make this device hands-off (DESIGN-15 item 1): the Worker asks for a
// one-time code, the Hub root and the controller APK; enrolling with that
// code answers enrolled with the Hub's signed confirmation for that key, and
// a repeat (lost answer) answers it again.
func TestControllerHandsoffCodeAndConfirmation(t *testing.T) {
	ctx := context.Background()
	worker := ops.NewUUIDv7()
	st := &fakeAppJobStore{rows: map[string]store.AppInstallJobRow{},
		workers: map[string]store.WorkerRow{worker: {ID: worker, OwnerID: "u-alice"}}}
	cs := &fakeControllerStore{bindings: map[string]store.ControllerBindingRow{}, ctl: map[string]store.AndroidControllerRow{}}
	aj := NewAppJobs(st, &fakeAppAudit{}, func(context.Context, store.AppInstallJobRow) string { return "" }, nil)
	hub := newCtlHub(t)
	w := store.WorkerRow{ID: worker, OwnerID: "u-alice"}
	ask := func(a proto.AppJobArgs) proto.AppJobAnswer {
		t.Helper()
		raw, _ := json.Marshal(a)
		ans, perr := aj.handle(ctx, w, raw)
		if perr != nil {
			t.Fatalf("%s: %v", a.Kind, perr)
		}
		return ans
	}
	if ans := ask(proto.AppJobArgs{Kind: proto.AppJobControllerHandsoff}); ans.Allowed || ans.Code != proto.ControllerNotEnrolled {
		t.Fatalf("no controller part: %+v", ans)
	}
	aj.SetController(cs, hub.signer(), nil)
	SetHandsoffSources(func(context.Context) (version.AndroidSources, error) {
		return version.AndroidSources{Tag: "v9.9.9", ControllerURL: "https://example.org/c.apk", ControllerSHA256: strings.Repeat("ef", 32)}, nil
	})
	t.Cleanup(func() { SetHandsoffSources(nil) })
	ans := ask(proto.AppJobArgs{Kind: proto.AppJobControllerHandsoff})
	h := ans.Handsoff
	if !ans.Allowed || h == nil || h.Binding == "" || !ed25519.PublicKey(h.HubRoot).Equal(hub.root) || h.ControllerTag != "v9.9.9" ||
		h.ControllerURL == "" || h.ExpiresAtMS <= time.Now().UnixMilli() {
		t.Fatalf("handsoff = %+v", ans)
	}
	b := cs.bindings[controllerauth.HashBinding(h.Binding)]
	if b.OwnerID != "u-alice" || b.CreatedBy != store.ControllerBindingByWorker+worker {
		t.Fatalf("binding = %+v", b)
	}
	k, spki := newControllerKey(t)
	enroll := proto.ControllerEnrollPayload{V: 1, Binding: h.Binding, Key: spki, HubRoot: h.HubRoot,
		Package: "cc.nasz.minion.controller", VersionCode: 1, DeviceOwner: true}
	args := proto.AppJobArgs{Kind: proto.AppJobControllerEnroll, Controller: signed(t, k, proto.ControllerPurposeEnroll, enroll)}
	for i := 0; i < 2; i++ {
		ans := ask(args)
		if !ans.Allowed || ans.Controller != "enrolled" || ans.Authorization == nil {
			t.Fatalf("enroll %d: %+v", i, ans)
		}
		p, err := controllerauth.VerifyOp(hub.root, ans.Authorization, time.Now().UnixMilli())
		if err != nil || p.Op != proto.ControllerOpEnrolled || p.KeyID != controllerauth.KeyID(spki) || p.WorkerID != worker || p.Binding != b.ID {
			t.Fatalf("confirmation %d = %+v, %v", i, p, err)
		}
	}
}
