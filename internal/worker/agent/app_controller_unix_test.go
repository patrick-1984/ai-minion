//go:build unix

package agent

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// Plan Operation flow item 4 and AND-05 managed path, Worker side: the
// facts the controller signed go to the Hub (managed_authorize) with the
// job's digest and submission; the Hub's authorization comes back in the
// hand-off for that generation; the controller's signed result is delivered
// with the outcome; an unattended job carries its flag to the app.
func TestManagedInstallRelaysFactsAuthorizationAndResult(t *testing.T) {
	f := newAppFixture(t)
	f.hub.set(func(h *fakeAppHub) { h.controller = true })
	f.run(t)
	f.apk(t, "n.apk", []byte("PK\x03\x04 notepad"))
	facts := &proto.ControllerSigned{Payload: []byte(`{"v":1,"job_id":"x"}`), Sig: []byte("sig")}
	result := &proto.ControllerSigned{Payload: []byte(`{"v":1,"op":"install"}`), Sig: []byte("rsig")}
	fa := startFakeApp(t, f.a, func(it appHandoffItem, prev *appInstallAppAttempt) *appInstallAppAttempt {
		if it.ControllerAuthorization == nil {
			return &appInstallAppAttempt{State: appStateChecking, ReasonCode: "awaiting_hub_authorization", ControllerFacts: facts}
		}
		return &appInstallAppAttempt{State: appStateInstalled, Package: "org.example.notepad", VersionCode: 1,
			SignerSHA256: "ab", ControllerResult: result}
	})
	args := ops.AppInstallArgsFor("", "n.apk", ops.AppInstallIntentInstall)
	args = args.Unattended()
	args.SubmissionID = "sub-n"
	res, err := callAppInstall(t, f.a, args)
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, f, res.JobID, func(j store.AppJob) bool { return j.ReportedRev == 1 })
	if j.Phase != ops.AppJobInstalled || !j.Unattended || j.ControllerResult == "" {
		t.Fatalf("job = %+v", j)
	}
	it, _ := fa.item(res.JobID)
	if !it.Unattended || it.ControllerAuthorization == nil || string(it.ControllerAuthorization.Payload) != "auth-"+res.JobID {
		t.Fatalf("hand-off = %+v", it)
	}
	h, _ := f.a.readHandoff()
	_ = h
	f.hub.mu.Lock()
	defer f.hub.mu.Unlock()
	if len(f.hub.managed) == 0 {
		t.Fatal("the facts did not reach the Hub")
	}
	m := f.hub.managed[0]
	if m.JobID != res.JobID || m.SHA256 != res.SHA256 || m.SubmissionID != "sub-n" || string(m.Controller.Payload) != string(facts.Payload) {
		t.Fatalf("managed_authorize = %+v", m)
	}
	if len(f.hub.results) != 1 || f.hub.results[0].Controller == nil || string(f.hub.results[0].Controller.Sig) != "rsig" {
		t.Fatalf("results = %+v", f.hub.results)
	}
}

// A refused authorization ends the job blocked with the Hub's code; a Hub
// without the controller kinds never gets the facts (the job waits, the app
// is told hub_controller false).
func TestManagedInstallRefusedOrUnsupported(t *testing.T) {
	f := newAppFixture(t)
	f.hub.set(func(h *fakeAppHub) {
		h.controller = true
		h.decide = func(a proto.AppJobArgs) proto.AppJobAnswer {
			if a.Kind == proto.AppJobManagedAuthorize {
				return proto.AppJobAnswer{Code: proto.ControllerBadSignature, Reason: "the controller's signature does not verify"}
			}
			return proto.AppJobAnswer{Allowed: true}
		}
	})
	f.run(t)
	f.apk(t, "n.apk", []byte("PK\x03\x04 notepad"))
	facts := &proto.ControllerSigned{Payload: []byte(`{}`), Sig: []byte("s")}
	startFakeApp(t, f.a, func(appHandoffItem, *appInstallAppAttempt) *appInstallAppAttempt {
		return &appInstallAppAttempt{State: appStateChecking, ControllerFacts: facts}
	})
	res, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "n.apk", ops.AppInstallIntentInstall))
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, f, res.JobID, func(j store.AppJob) bool { return !j.Finished.IsZero() })
	if j.Phase != ops.AppJobBlocked || j.ReasonCode != proto.ControllerBadSignature {
		t.Fatalf("refused = %+v", j)
	}

	g := newAppFixture(t)
	g.run(t)
	g.apk(t, "n.apk", []byte("PK\x03\x04 notepad"))
	startFakeApp(t, g.a, func(appHandoffItem, *appInstallAppAttempt) *appInstallAppAttempt {
		return &appInstallAppAttempt{State: appStateChecking, ControllerFacts: facts}
	})
	res, err = callAppInstall(t, g.a, ops.AppInstallArgsFor("", "n.apk", ops.AppInstallIntentInstall))
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, g, res.JobID, func(j store.AppJob) bool { return j.ReasonCode == ops.AppReasonAuthorityUnconfirmed })
	if h, _ := g.a.readHandoff(); h.HubController {
		t.Fatal("the hand-off claims a Hub that authorizes managed installs")
	}
	g.hub.mu.Lock()
	defer g.hub.mu.Unlock()
	if len(g.hub.managed) != 0 {
		t.Fatal("facts were sent to a Hub without the controller kinds")
	}
}

// The enrollment statement the app wrote is sent once; the Hub's answer is
// written for the app.
func TestControllerEnrollmentRelay(t *testing.T) {
	f := newAppFixture(t)
	f.hub.set(func(h *fakeAppHub) { h.controller = true })
	stmt := &proto.ControllerSigned{Payload: []byte(`{"v":1}`), Sig: []byte("s")}
	if err := writeJSONFile(f.a.ctlDir(), controllerEnrollFile, controllerEnroll{Schema: 1, Statement: stmt}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.a.tick(context.Background())
		if e, ok := f.a.readEnrolled(); ok {
			if e.Result != "enrolled" || e.Statement != payloadDigest(stmt.Payload) || e.Confirmation == nil {
				t.Fatalf("enrolled = %+v", e)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no enrollment answer")
		}
		time.Sleep(5 * time.Millisecond)
	}
	for range 5 {
		f.a.tick(context.Background())
	}
	f.hub.mu.Lock()
	defer f.hub.mu.Unlock()
	if len(f.hub.enrolls) != 1 || string(f.hub.enrolls[0].Controller.Payload) != `{"v":1}` {
		t.Fatalf("enrolls = %+v", f.hub.enrolls)
	}
}

// AND-12/AND-14, Worker side: device_packages needs the Hub (a local caller
// is refused) and its authorization; the operation goes to the app and the
// controller's answer comes back; no answer in time is a failure with its
// reason, never a claimed outcome. Sharing plays no part.
func TestDevicePackagesRelay(t *testing.T) {
	f := newAppFixture(t)
	a := f.a
	a.wait = 2 * time.Second
	op := ops.NewUUIDv7()
	args := ops.DevicePackagesArgs{Action: ops.DevicePackagesHide, Package: "org.example.notepad", OpID: op,
		Authorization: &proto.ControllerAuthorization{Payload: []byte("p"), Sig: []byte("s"), HubCert: []byte("c")}}
	local := appRequest(ops.OpDevicePackages, args)
	local.Origin = nil
	if _, err := a.handleDevicePackages(context.Background(), local); err == nil {
		t.Fatal("a local caller was served")
	}
	noAuth := args
	noAuth.Authorization = nil
	if _, err := a.handleDevicePackages(context.Background(), appRequest(ops.OpDevicePackages, noAuth)); err == nil {
		t.Fatal("an operation without the Hub's authorization was handed on")
	}
	// The app answers.
	dir := filepath.Join(a.ctlDir(), controllerOpsDir)
	go func() {
		for range 400 {
			b, err := os.ReadFile(filepath.Join(dir, op+".json"))
			if err == nil {
				var rq controllerOpRequest
				if json.Unmarshal(b, &rq) == nil && rq.Authorization != nil && rq.Action == "hide" {
					hidden := true
					_ = writeJSONFile(dir, op+".result.json", ops.DevicePackagesResult{OpID: op, Outcome: ops.DevicePackagesOK,
						Backend: ops.DeviceBackendOwner, Effective: &ops.DevicePackage{Package: rq.Package, Hidden: &hidden},
						Controller: &proto.ControllerSigned{Payload: []byte("r"), Sig: []byte("s")}, Verified: true})
					return
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	out, err := a.handleDevicePackages(context.Background(), appRequest(ops.OpDevicePackages, args))
	if err != nil {
		t.Fatal(err)
	}
	r := out.(ops.DevicePackagesResult)
	if r.Outcome != ops.DevicePackagesOK || r.Backend != ops.DeviceBackendOwner || r.Verified || r.Controller == nil ||
		r.Effective == nil || !*r.Effective.Hidden || r.Package != "org.example.notepad" {
		t.Fatalf("result = %+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, op+".json")); !os.IsNotExist(err) {
		t.Fatal("the request file stayed")
	}
	// Nobody answers.
	a.wait = 100 * time.Millisecond
	args.OpID = ops.NewUUIDv7()
	out, err = a.handleDevicePackages(context.Background(), appRequest(ops.OpDevicePackages, args))
	if err != nil {
		t.Fatal(err)
	}
	if r := out.(ops.DevicePackagesResult); r.Outcome != ops.DevicePackagesFailed || r.ReasonCode != ops.DeviceReasonUnreachable {
		t.Fatalf("unanswered = %+v", r)
	}
}

// Gate B finding 11: a restaged copy reports new facts (a fresh nonce) under
// the same generation. The authorization of the former facts is dropped at
// once and never handed over for the new facts, and a delayed answer for the
// former facts is not kept.
func TestRestagedFactsInvalidateTheAuthorization(t *testing.T) {
	f := newAppFixture(t)
	a := f.a
	ctx := context.Background()
	now := time.Now()
	j := store.AppJob{ID: "job-restage", SubmissionID: "sub-r", RelPath: "n.apk", Intent: ops.AppInstallIntentInstall,
		Source: ops.AppJobSourceHub, Phase: ops.AppJobChecking, Created: now, Updated: now, Dispatched: now, Generation: 1}
	j, err := f.st.AddAppJob(ctx, j)
	if err != nil {
		t.Fatal(err)
	}
	factsA := &proto.ControllerSigned{Payload: []byte(`{"nonce":"A"}`), Sig: []byte("s")}
	factsB := &proto.ControllerSigned{Payload: []byte(`{"nonce":"B"}`), Sig: []byte("s")}
	keyA := payloadDigest(factsA.Payload)
	authA := &proto.ControllerAuthorization{Payload: []byte("auth-A")}

	a.mu.Lock()
	a.maps()
	a.ctlFacts[j.ID] = keyA
	a.ctlAuth[j.ID] = ctlAuthEntry{facts: keyA, gen: 1, auth: authA}
	if got := a.controllerAuthorization(j); got != authA {
		a.mu.Unlock()
		t.Fatalf("authorization of the reported facts = %v", got)
	}
	// The Hub does not serve the controller kinds here: nothing is asked,
	// only the facts change.
	a.controllerTick(ctx, []store.AppJob{j}, map[string]appInstallAppAttempt{
		j.ID: {ID: j.ID, Generation: 1, State: appStateChecking, ControllerFacts: factsB}}, now)
	got := a.controllerAuthorization(j)
	_, kept := a.ctlAuth[j.ID]
	a.mu.Unlock()
	if got != nil || kept {
		t.Fatalf("the former facts' authorization survived new facts: %v kept=%v", got, kept)
	}

	// A delayed answer for the former facts arrives now.
	f.hub.set(func(h *fakeAppHub) { h.controller = true })
	a.managedAuthorize(ctx, f.hub, j, factsA, keyA)
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.ctlAuth[j.ID]; ok || a.controllerAuthorization(j) != nil {
		t.Fatal("a delayed authorization of the former facts was kept")
	}
}

// Gate B finding 3: the file list carries each APK's digest; an install that
// names it installs only those bytes. A file replaced between the choice
// and the staging is blocked (file_changed), never installed.
func TestInstallBindsTheChosenDigest(t *testing.T) {
	f := newAppFixture(t)
	f.run(t)
	f.apk(t, "n.apk", []byte("PK\x03\x04 chosen"))
	var st ops.AppInstallStatus
	f.a.listFiles(&st, "", "")
	if len(st.Files) != 1 || st.Files[0].SHA256 != payloadDigest([]byte("PK\x03\x04 chosen")) {
		t.Fatalf("files = %+v", st.Files)
	}
	chosen := st.Files[0].SHA256
	// Replaced before the install is staged.
	f.apk(t, "n.apk", []byte("PK\x03\x04 swapped in"))
	args := ops.AppInstallArgsFor("", "n.apk", ops.AppInstallIntentInstall)
	args.SHA256 = chosen
	res, err := callAppInstall(t, f.a, args)
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, f, res.JobID, func(j store.AppJob) bool { return !j.Finished.IsZero() })
	if j.Phase != ops.AppJobBlocked || j.ReasonCode != ops.AppReasonFileChanged || j.Staged != "" {
		t.Fatalf("replaced file = %+v", j)
	}
	// The listing hashes the new bytes (size changed), and the chosen bytes
	// are accepted.
	st = ops.AppInstallStatus{}
	f.a.listFiles(&st, "", "")
	if st.Files[0].SHA256 != payloadDigest([]byte("PK\x03\x04 swapped in")) {
		t.Fatalf("relisted = %+v", st.Files)
	}
	args.SHA256 = st.Files[0].SHA256
	if res, err = callAppInstall(t, f.a, args); err != nil {
		t.Fatal(err)
	}
	if j, _, _ := f.st.AppJob(context.Background(), res.JobID); j.ReasonCode == ops.AppReasonFileChanged || j.SHA256 != args.SHA256 {
		t.Fatalf("chosen file = %+v", j)
	}
}

// Recheck residual 03: a file the listing did not hash within its budget is
// hashed on demand (app_install_status hash) for the install.
func TestStatusHashesOneFileOnDemand(t *testing.T) {
	f := newAppFixture(t)
	f.apk(t, "big/n.apk", []byte("PK\x03\x04 on demand"))
	var st ops.AppInstallStatus
	budget := int64(0)
	if sum := f.a.listDigest(nil, "big/n.apk", fakeFileInfo{size: 20}, &budget); sum != "" {
		t.Fatalf("hashed beyond the budget: %s", sum)
	}
	res, err := f.a.handleStatus(context.Background(), appRequest(ops.OpAppInstallStatus, ops.AppInstallStatusArgs{Hash: "big/n.apk"}))
	if err != nil {
		t.Fatal(err)
	}
	st = res.(ops.AppInstallStatus)
	if st.Hashed == nil || st.Hashed.Path != "big/n.apk" || st.Hashed.SHA256 != payloadDigest([]byte("PK\x03\x04 on demand")) {
		t.Fatalf("hashed = %+v", st.Hashed)
	}
	if _, err := f.a.handleStatus(context.Background(), appRequest(ops.OpAppInstallStatus, ops.AppInstallStatusArgs{Hash: "none.apk"})); err == nil {
		t.Fatal("a missing file was hashed")
	}
}

type fakeFileInfo struct{ size int64 }

func (f fakeFileInfo) Name() string       { return "n.apk" }
func (f fakeFileInfo) Size() int64        { return f.size }
func (f fakeFileInfo) Mode() fs.FileMode  { return 0o600 }
func (f fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeFileInfo) IsDir() bool        { return false }
func (f fakeFileInfo) Sys() any           { return nil }

// Recheck new 4: a controller answer that carries only the canonical bytes
// and the statement (no op_id beside them) is relayed to the Hub as it is.
func TestDevicePackagesRelayCanonicalOnly(t *testing.T) {
	f := newAppFixture(t)
	a := f.a
	a.wait = 2 * time.Second
	op := ops.NewUUIDv7()
	args := ops.DevicePackagesArgs{Action: ops.DevicePackagesList, OpID: op,
		Authorization: &proto.ControllerAuthorization{Payload: []byte("p"), Sig: []byte("s"), HubCert: []byte("c")}}
	dir := filepath.Join(a.ctlDir(), controllerOpsDir)
	canonical := []byte(`{"op_id":"` + op + `","action":"list","outcome":"ok"}`)
	go func() {
		for range 400 {
			if _, err := os.Stat(filepath.Join(dir, op+".json")); err == nil {
				_ = writeJSONFile(dir, op+".result.json", ops.DevicePackagesResult{Canonical: canonical,
					Controller: &proto.ControllerSigned{Payload: []byte("r"), Sig: []byte("s")}})
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	out, err := a.handleDevicePackages(context.Background(), appRequest(ops.OpDevicePackages, args))
	if err != nil {
		t.Fatal(err)
	}
	r := out.(ops.DevicePackagesResult)
	if string(r.Canonical) != string(canonical) || r.Controller == nil || r.Action != "list" || r.Outcome == ops.DevicePackagesFailed {
		t.Fatalf("relayed = %+v", r)
	}
}
