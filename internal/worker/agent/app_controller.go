package agent

// The Worker's relay to the Android controller (proto/controller.go; plan
// "One-time setup and authority" items 2-5, AND-05 managed path, AND-12).
// The controller is a separate Android package with its own UID; the Minion
// app talks to it over Binder and to the Worker through files in the app's
// private storage, as for the install jobs. The Worker never decides
// anything for the controller: it carries the controller's signed statements
// to the Hub and the Hub's signed authorizations back.
//
//   - Managed install: the app reports a job's facts as the controller signed
//     them (controller_facts in app-install-status.json); the Worker asks the
//     Hub (app_job_v1 managed_authorize) and hands the Hub's authorization to
//     the app (controller_authorization in app-install-jobs.json). The
//     controller's signed result (controller_result) is stored with the job
//     and delivered with its outcome.
//   - Enrollment: the app writes the controller's enrollment statement to
//     <state>/controller/enroll.json during setup; the Worker sends it once
//     (app_job_v1 controller_enroll) and writes the Hub's answer to
//     enrolled.json.
//   - device_packages: the Hub routes it with its signed authorization; the
//     Worker writes <state>/controller/ops/<op id>.json, the app hands it to
//     the controller and writes <op id>.result.json.
//
// Every process of the app's user can write these files; the controller
// verifies the Hub's signature and the Hub verifies the controller's, so a
// changed file can only make an operation fail.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/patrick-1984/ai-minion/internal/controllerauth"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// Files of the controller relay in <state>/controller.
const (
	controllerDir        = "controller"
	controllerEnrollFile = "enroll.json"
	controllerEnrolled   = "enrolled.json"
	controllerOpsDir     = "ops"
	controllerUpdateHold = "worker-update-hold.json"
)

// Timings of the relay.
const (
	// devicePackagesWait bounds how long device_packages waits for the app
	// and the controller (the Hub waits two minutes).
	devicePackagesWait = 45 * time.Second
	devicePackagesPoll = 250 * time.Millisecond
	// controllerRetry is how long the relay waits before it asks the Hub
	// again after a failed call.
	controllerRetry = 10 * time.Second
	// A controller can report a result for 15 minutes after commit
	// (controller JobStore.kt). Keep the hold if the app stops answering
	// while an authorization may have been used.
	controllerUpdateResultWait = 15 * time.Minute
)

// ctlAuthEntry is the Hub's authorization of one job's facts.
type ctlAuthEntry struct {
	facts string // SHA-256 of the facts payload it answers
	gen   int
	auth  *proto.ControllerAuthorization
	// updateExpires is set only for a Worker update authorization.
	updateExpires time.Time
}

// managedUpdateHold survives a Worker restart during the controller's commit.
// The signed authorization in the hand-off can already be in use when the
// Worker starts again. Reacquire the hold before the connector starts.
type managedUpdateHold struct {
	ID         string    `json:"id"`
	Generation int       `json:"generation"`
	SHA256     string    `json:"sha256"`
	Until      time.Time `json:"until"`
	auth       *proto.ControllerAuthorization
}

// controllerEnroll is <state>/controller/enroll.json, written by the app.
type controllerEnroll struct {
	Schema    int                     `json:"schema"`
	Statement *proto.ControllerSigned `json:"statement"`
}

// controllerEnrolledFile is <state>/controller/enrolled.json, written by the
// Worker: the Hub's answer to one statement.
type controllerEnrolledFile struct {
	Schema    int       `json:"schema"`
	Statement string    `json:"statement_sha256"`
	Result    string    `json:"result"`
	Code      string    `json:"code,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	At        time.Time `json:"at"`
	// Confirmation is the Hub's signed confirmation of the enrollment (op
	// enrolled): a controller adopted on an existing device commits the Hub
	// root it was given only with it.
	Confirmation *proto.ControllerAuthorization `json:"confirmation,omitempty"`
}

// controllerOpRequest is <state>/controller/ops/<op id>.json.
type controllerOpRequest struct {
	Schema        int                            `json:"schema"`
	OpID          string                         `json:"op_id"`
	Action        string                         `json:"action"`
	Package       string                         `json:"package,omitempty"`
	Authorization *proto.ControllerAuthorization `json:"authorization"`
	CreatedAt     time.Time                      `json:"created_at"`
}

// ctlDir is <state>/controller.
func (a *appInstaller) ctlDir() string { return filepath.Join(filepath.Dir(a.dir), controllerDir) }

// hubForController returns the Hub connection when it serves the controller
// kinds; it remembers the last connected answer for the hand-off.
func (a *appInstaller) hubForController() AppHub {
	h := a.hubForJobs()
	if h == nil {
		return nil
	}
	if w, up := h.Welcome(); up {
		a.ctlHub.Store(w.ControllerV1)
		if w.ControllerV1 {
			return h
		}
	}
	return nil
}

func payloadDigest(b []byte) string {
	d := sha256.Sum256(b)
	return hex.EncodeToString(d[:])
}

// controllerTick relays the facts of managed installs and the enrollment;
// the caller holds mu.
func (a *appInstaller) controllerTick(ctx context.Context, active []store.AppJob, reports map[string]appInstallAppAttempt, now time.Time) {
	a.maps()
	hub := a.hubForController()
	for i := range active {
		j := &active[i]
		if !j.Finished.IsZero() || j.Dispatched.IsZero() {
			delete(a.ctlAuth, j.ID)
			delete(a.ctlFacts, j.ID)
			delete(a.ctlAfter, j.ID)
			continue
		}
		r, ok := reports[j.ID]
		// A local gesture (AND-02) has no Hub admission: never sent for a
		// managed authorization (the app keeps it on the ordinary path).
		if !ok || r.ControllerFacts == nil || r.Generation != j.Generation || j.Source == ops.AppJobSourceLocal {
			if e := a.ctlAuth[j.ID]; !e.updateExpires.IsZero() || a.ctlUpdate.ID == j.ID {
				delete(a.ctlAuth, j.ID)
				delete(a.ctlFacts, j.ID)
			}
			continue
		}
		key := payloadDigest(r.ControllerFacts.Payload)
		a.ctlFacts[j.ID] = key
		if e, ok := a.ctlAuth[j.ID]; ok {
			if e.facts == key && e.gen == j.Generation && (e.updateExpires.IsZero() || now.Before(e.updateExpires)) {
				if !e.updateExpires.IsZero() && !j.CancelRequested && r.State == appStateChecking {
					a.grantManagedUpdate(ctx, *j, e, now)
				}
				continue
			}
			// The facts changed (a restaged copy has a fresh nonce under the
			// same generation): the authorization of the former facts is
			// never handed over again (gate B finding 11).
			delete(a.ctlAuth, j.ID)
		}
		if a.ctlAsking[j.ID] || now.Before(a.ctlAfter[j.ID]) {
			continue
		}
		if hub == nil {
			if j.ReasonCode != ops.AppReasonAuthorityUnconfirmed {
				j.ReasonCode, j.Updated = ops.AppReasonAuthorityUnconfirmed, now
				j.Reason = "waits for a Hub connection that authorizes the managed install"
				j.NextAction = "nothing: the controller installs it once the Worker is connected to its Hub"
				_ = a.st.SaveAppJob(context.WithoutCancel(ctx), *j)
			}
			continue
		}
		a.ctlAsking[j.ID] = true
		facts := r.ControllerFacts
		go a.managedAuthorize(a.backgroundCtx(), hub, *j, facts, key)
	}
	a.enrollAsync(hub)
	a.handsoffAsync(hub)
}

func (a *appInstaller) backgroundCtx() context.Context {
	if a.runCtx != nil {
		return a.runCtx
	}
	return context.Background()
}

// managedAuthorize asks the Hub to authorize the facts of job j.
func (a *appInstaller) managedAuthorize(ctx context.Context, hub AppHub, j store.AppJob, facts *proto.ControllerSigned, key string) {
	var ans proto.AppJobAnswer
	cctx, cancel := context.WithTimeout(withoutCallKey(ctx), appInstallReportTimeout)
	err := hub.Do(cctx, proto.OpAppJobV1, proto.AppJobArgs{Kind: proto.AppJobManagedAuthorize, JobID: j.ID, SHA256: j.SHA256,
		SubmissionID: j.SubmissionID, Controller: facts}, &ans)
	cancel()
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.ctlAsking, j.ID)
	now := a.clock()
	if err != nil {
		a.ctlAfter[j.ID] = now.Add(controllerRetry)
		return
	}
	cur, ok, serr := a.st.AppJob(context.WithoutCancel(ctx), j.ID)
	if serr != nil || !ok || !cur.Finished.IsZero() || cur.Generation != j.Generation || cur.CancelRequested ||
		a.ctlFacts[j.ID] != key {
		return
	}
	if !ans.Allowed || ans.Authorization == nil {
		code := orText(ans.Code, proto.AppJobRevoked)
		a.finish(&cur, now, ops.AppJobBlocked, proto.SafeText(code, 64),
			"the Hub did not authorize the managed install: "+proto.SafeText(orText(ans.Reason, "refused"), 240), "")
		_ = a.st.SaveAppJob(context.WithoutCancel(ctx), cur)
		a.kick()
		return
	}
	entry := ctlAuthEntry{facts: key, gen: j.Generation, auth: ans.Authorization}
	var op proto.ControllerOpPayload
	if json.Unmarshal(ans.Authorization.Payload, &op) == nil && op.Op == proto.ControllerOpWorkerUpdate {
		// The Hub's response is authenticated by the connection, and the
		// controller verifies the signature and the facts before it commits.
		if op.ID != j.ID || op.Generation != j.Generation || op.SHA256 != j.SHA256 ||
			op.Package != proto.ControllerWorkerPackage || op.Intent != ops.AppInstallIntentUpdateOnly ||
			op.TTLMS <= 0 || op.TTLMS > controllerauth.WorkerUpdateTTL.Milliseconds() {
			a.finish(&cur, now, ops.AppJobBlocked, proto.ControllerFactsMismatch,
				"the Hub authorized another Worker update job or other bytes", "")
			_ = a.st.SaveAppJob(context.WithoutCancel(ctx), cur)
			a.kick()
			return
		}
		entry.updateExpires = time.UnixMilli(op.IssuedAtMS).Add(time.Duration(op.TTLMS) * time.Millisecond)
		if !now.Before(entry.updateExpires) || entry.updateExpires.After(now.Add(controllerauth.WorkerUpdateTTL+controllerauth.ClockSkew)) {
			a.ctlAfter[j.ID] = now.Add(controllerRetry)
			return
		}
	}
	a.ctlAuth[j.ID] = entry
	a.kick()
}

// controllerAuthorization is the authorization the hand-off carries for j:
// only one for j's generation and for the facts the app reports now.
func (a *appInstaller) controllerAuthorization(j store.AppJob) *proto.ControllerAuthorization {
	if e, ok := a.ctlAuth[j.ID]; ok && e.gen == j.Generation && e.facts != "" && e.facts == a.ctlFacts[j.ID] {
		if !e.updateExpires.IsZero() && (j.CancelRequested || a.ctlUpdate.auth != e.auth || !a.clock().Before(e.updateExpires)) {
			return nil
		}
		return e.auth
	}
	return nil
}

func (a *appInstaller) waitsForManagedUpdateIdle(j store.AppJob) bool {
	return j.Phase == ops.AppJobChecking && j.Unattended && j.Intent == ops.AppInstallIntentUpdateOnly &&
		j.Package == proto.ControllerWorkerPackage && a.ctlUpdate.ID != j.ID
}

func (a *appInstaller) grantManagedUpdate(ctx context.Context, job store.AppJob, entry ctlAuthEntry, now time.Time) {
	h := a.ctlUpdate
	if a.executor == nil || h.auth == entry.auth || now.Before(a.ctlUpdateCheck) ||
		(h.ID != "" && (h.ID != job.ID || h.Generation != job.Generation)) {
		return
	}
	a.ctlUpdateCheck = now.Add(apkPoll)
	ctx, cancel := context.WithTimeout(ctx, appInstallReportTimeout)
	defer cancel()
	ex := a.executor
	newHold := h.ID == ""
	if newHold {
		if !ex.apkUpdateBusy.CompareAndSwap(false, true) {
			return
		}
		if held, _ := holdAPKCommit(ctx, ex.updateIdle, ex.SetSessionCreateHold, false); !held {
			ex.apkUpdateBusy.Store(false)
			return
		}
		defer func() {
			if a.ctlUpdate.ID == "" {
				ex.SetSessionCreateHold("")
				ex.apkUpdateBusy.Store(false)
			}
		}()
	} else if idle, _ := ex.updateIdle(ctx); !idle {
		return
	}
	if ctx.Err() != nil || !a.clock().Before(entry.updateExpires) {
		return
	}
	h.ID, h.Generation, h.SHA256, h.auth = job.ID, job.Generation, job.SHA256, entry.auth
	until := entry.updateExpires.Add(controllerUpdateResultWait)
	if h.Until.Before(until) {
		h.Until = until
	}
	if err := writeJSONFile(a.ctlDir(), controllerUpdateHold, h); err != nil {
		return
	}
	a.ctlUpdate = h
}

func (a *appInstaller) restoreManagedUpdateHold() {
	b, err := os.ReadFile(filepath.Join(a.ctlDir(), controllerUpdateHold))
	if err != nil || len(b) > 4<<10 {
		return
	}
	var h managedUpdateHold
	now := a.clock()
	maxWait := controllerauth.WorkerUpdateTTL + controllerauth.ClockSkew + controllerUpdateResultWait
	if json.Unmarshal(b, &h) == nil && ops.ValidUUIDv7(h.ID) && h.Generation > 0 && controllerauth.ValidDigest(h.SHA256) &&
		now.Before(h.Until) && !h.Until.After(now.Add(maxWait)) && a.executor.apkUpdateBusy.CompareAndSwap(false, true) {
		a.ctlUpdate = h
		a.executor.SetSessionCreateHold("the Minion app is updating")
	}
}

func (a *appInstaller) releaseManagedUpdate() {
	delete(a.ctlAuth, a.ctlUpdate.ID)
	a.ctlUpdate = managedUpdateHold{}
	a.ctlUpdateCheck = time.Time{}
	_ = os.Remove(filepath.Join(a.ctlDir(), controllerUpdateHold))
	a.executor.SetSessionCreateHold("")
	a.executor.apkUpdateBusy.Store(false)
}

// enrollAsync sends the controller's enrollment statement once per
// statement.
func (a *appInstaller) enrollAsync(hub AppHub) {
	if hub == nil || a.ctlEnrolling.Load() {
		return
	}
	b, err := os.ReadFile(filepath.Join(a.ctlDir(), controllerEnrollFile))
	if err != nil || len(b) > 64<<10 {
		return
	}
	var e controllerEnroll
	if json.Unmarshal(b, &e) != nil || e.Schema != 1 || e.Statement == nil {
		return
	}
	key := payloadDigest(e.Statement.Payload)
	if prev, ok := a.readEnrolled(); ok && prev.Statement == key && (prev.Result == "enrolled" || prev.Result == "refused") {
		return
	}
	if time.Now().UnixMilli() < a.ctlEnrollAfter.Load() {
		return
	}
	a.ctlEnrolling.Store(true)
	go func() {
		defer a.ctlEnrolling.Store(false)
		var ans proto.AppJobAnswer
		ctx, cancel := context.WithTimeout(withoutCallKey(a.backgroundCtx()), appInstallReportTimeout)
		err := hub.Do(ctx, proto.OpAppJobV1, proto.AppJobArgs{Kind: proto.AppJobControllerEnroll, Controller: e.Statement}, &ans)
		cancel()
		if err != nil {
			a.ctlEnrollAfter.Store(time.Now().Add(controllerRetry).UnixMilli())
			return
		}
		out := controllerEnrolledFile{Schema: 1, Statement: key, Result: "enrolled", At: time.Now().UTC(), Confirmation: ans.Authorization}
		if !ans.Allowed {
			out.Result, out.Code, out.Reason = "refused", proto.SafeText(ans.Code, 64), proto.SafeText(ans.Reason, 240)
		}
		_ = writeJSONFile(a.ctlDir(), controllerEnrolled, out)
	}()
}

func (a *appInstaller) readEnrolled() (controllerEnrolledFile, bool) {
	b, err := os.ReadFile(filepath.Join(a.ctlDir(), controllerEnrolled))
	if err != nil || len(b) > 64<<10 {
		return controllerEnrolledFile{}, false
	}
	var f controllerEnrolledFile
	return f, json.Unmarshal(b, &f) == nil && f.Schema == 1
}

// writeJSONFile writes v to dir/name through a temporary file and a rename
// (mode 0600, dir 0700).
func writeJSONFile(dir, name string, v any) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+name+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}

// handleDevicePackages is device_packages: the Hub's signed operation is
// handed to the app, which hands it to the controller; the answer is the
// controller's result (verified by the Hub).
func (a *appInstaller) handleDevicePackages(ctx context.Context, rq Request) (any, error) {
	_, args, err := prepare[ops.DevicePackagesArgs](rq)
	if err != nil {
		return nil, err
	}
	if rq.Origin == nil {
		return nil, apiErr(proto.CodeForbidden, "", "package operations run through the Hub, which authorizes them: use minion device packages with a Hub")
	}
	if rq.TargetWorkerID != "" && args.WorkerID != "" && args.WorkerID != rq.TargetWorkerID {
		return nil, apiErr(proto.CodeForbidden, "", "worker_id names another Worker")
	}
	if args.Authorization == nil || args.OpID == "" || !ops.ValidUUIDv7(args.OpID) {
		return nil, apiErr(proto.CodeInvalidArgument, "", "a package operation needs the Hub's signed authorization")
	}
	res := ops.DevicePackagesResult{OpID: args.OpID, Action: args.Action, Package: args.Package}
	dir := filepath.Join(a.ctlDir(), controllerOpsDir)
	reqName, resName := args.OpID+".json", args.OpID+".result.json"
	if err := writeJSONFile(dir, reqName, controllerOpRequest{Schema: 1, OpID: args.OpID, Action: args.Action,
		Package: args.Package, Authorization: args.Authorization, CreatedAt: a.clock().UTC()}); err != nil {
		return nil, internalErr("hand the operation to the app", err)
	}
	defer func() {
		_ = os.Remove(filepath.Join(dir, reqName))
		_ = os.Remove(filepath.Join(dir, resName))
	}()
	deadline := time.NewTimer(a.timing(a.wait, devicePackagesWait))
	defer deadline.Stop()
	tick := time.NewTicker(devicePackagesPoll)
	defer tick.Stop()
	for {
		if b, err := os.ReadFile(filepath.Join(dir, resName)); err == nil && len(b) <= 4<<20 {
			var got ops.DevicePackagesResult
			// The controller may relay only its canonical bytes (no op_id
			// beside them): the Hub decodes and checks those (recheck new 4).
			if json.Unmarshal(b, &got) == nil && (got.OpID == args.OpID || got.OpID == "" && len(got.Canonical) > 0) {
				got.Action, got.Package, got.Verified = args.Action, args.Package, false
				return got, nil
			}
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, internalErr("read the controller's answer", err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			res.Outcome, res.ReasonCode = ops.DevicePackagesFailed, ops.DeviceReasonUnreachable
			res.Reason = "the Minion app did not hand the operation to the controller in time; is the controller installed and the app running?"
			return res, nil
		case <-tick.C:
		}
	}
}
