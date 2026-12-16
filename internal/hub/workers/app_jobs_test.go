package workers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

type fakeAppJobStore struct {
	mu         sync.Mutex
	rows       map[string]store.AppInstallJobRow
	workers    map[string]store.WorkerRow
	failRecord bool
}

func (f *fakeAppJobStore) PutPendingAppInstallJob(_ context.Context, r store.AppInstallJobRow) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failRecord {
		return errors.New("disk full")
	}
	r.JobID = store.AppInstallPendingPrefix + r.SubmissionID
	f.rows[r.WorkerID+"/"+r.JobID] = r
	return nil
}

func (f *fakeAppJobStore) RetireAppInstallPending(_ context.Context, w, sub string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.rows, w+"/"+store.AppInstallPendingPrefix+sub)
	return nil
}

func (f *fakeAppJobStore) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.rows)
}

func (f *fakeAppJobStore) PutAppInstallJob(_ context.Context, r store.AppInstallJobRow) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.rows[r.WorkerID+"/"+r.JobID]; !ok {
		f.rows[r.WorkerID+"/"+r.JobID] = r
	}
	return nil
}

func (f *fakeAppJobStore) AppInstallJob(_ context.Context, w, j string) (store.AppInstallJobRow, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[w+"/"+j]
	return r, ok, nil
}

func (f *fakeAppJobStore) RecordAppInstallOutcome(_ context.Context, w, j string, rev int, outcome, phase string,
	record func(store.Execer) error) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.rows[w+"/"+j]
	if rev <= r.OutcomeRev {
		return r.OutcomeRev, nil
	}
	if err := record(nil); err != nil {
		return r.OutcomeRev, err
	}
	r.OutcomeRev, r.Outcome, r.Phase = rev, outcome, phase
	f.rows[w+"/"+j] = r
	return rev, nil
}

func (f *fakeAppJobStore) BindAppInstallJob(_ context.Context, w, sub, j, sha string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.rows[w+"/"+j]; ok {
		if r.SHA256 == "" && !store.AppInstallManaged(r.Controller) {
			r.SHA256 = strings.ToLower(sha)
			f.rows[w+"/"+j] = r
		}
		return true, nil
	}
	if r, ok := f.rows[w+"/"+store.AppInstallPendingPrefix+sub]; ok && sub != "" {
		delete(f.rows, w+"/"+store.AppInstallPendingPrefix+sub)
		r.JobID = j
		if r.SHA256 == "" && !store.AppInstallManaged(r.Controller) {
			r.SHA256 = strings.ToLower(sha)
		}
		f.rows[w+"/"+j] = r
		return true, nil
	}
	return false, nil
}

func (f *fakeAppJobStore) MarkAppInstallManaged(_ context.Context, w, j string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.rows[w+"/"+j]; ok && (r.Controller == "" || r.Controller == store.AppInstallControllerExpected ||
		r.Controller == store.AppInstallControllerRequired) {
		r.Controller = store.AppInstallControllerAuthorized
		f.rows[w+"/"+j] = r
	}
	return nil
}

func (f *fakeAppJobStore) MarkManagedWorkerUpdate(_ context.Context, w, j string, _ store.AndroidControllerRow, generation int, versionCode int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[w+"/"+j]
	if !ok || r.OutcomeRev != 0 || r.ControllerGeneration > generation ||
		(r.Controller != store.AppInstallControllerRequired && r.ControllerOp != proto.ControllerOpWorkerUpdate) {
		return false, nil
	}
	r.Controller, r.ControllerOp = store.AppInstallControllerAuthorized, proto.ControllerOpWorkerUpdate
	r.ControllerGeneration, r.ControllerVersionCode = generation, versionCode
	f.rows[w+"/"+j] = r
	return true, nil
}

func (f *fakeAppJobStore) SetAppInstallProof(_ context.Context, w, j, proof string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.rows[w+"/"+j]; ok && r.Controller != "" {
		r.Controller = proof
		f.rows[w+"/"+j] = r
	}
	return nil
}

func (f *fakeAppJobStore) WorkerByID(_ context.Context, id string) (store.WorkerRow, error) {
	return f.workers[id], nil
}

type fakeAppAudit struct {
	events []audit.Event
	fail   bool
}

func (a *fakeAppAudit) RecordTx(_ context.Context, _ store.Execer, ev audit.Event) error {
	if a.fail {
		return errors.New("disk full")
	}
	if err := ev.Validate(); err != nil {
		return err
	}
	a.events = append(a.events, ev)
	return nil
}

// D3 and D4 (Codex verdict 2), Hub side: the job and its authority are
// recorded at routing; authorize refuses an unknown job, another digest,
// another enrollment and a revoked authority; results are audited once per
// revision as the original actor, acknowledged only after the audit row was
// written, and a later revision (a correction) is recorded too.
func TestAppJobsAuthorizeAndResults(t *testing.T) {
	worker := ops.NewUUIDv7()
	st := &fakeAppJobStore{rows: map[string]store.AppInstallJobRow{},
		workers: map[string]store.WorkerRow{worker: {ID: worker, OwnerID: "u-alice"}}}
	au := &fakeAppAudit{}
	revoked := ""
	aj := NewAppJobs(st, au, func(context.Context, store.AppInstallJobRow) string { return revoked }, nil)
	digest := strings.Repeat("ab", 32)
	aj.Record(context.Background(), worker, authz.NewSessionPrincipal("u-alice"), "", authz.FileBasis{}, "sub-1",
		ops.AppInstallResult{JobID: "j1", SHA256: digest})
	w := store.WorkerRow{ID: worker, OwnerID: "u-alice"}
	ask := func(w store.WorkerRow, a proto.AppJobArgs) proto.AppJobAnswer {
		t.Helper()
		raw, _ := json.Marshal(a)
		ans, perr := aj.handle(context.Background(), w, raw)
		if perr != nil {
			t.Fatalf("%+v: %v", a, perr)
		}
		return ans
	}
	auth := proto.AppJobArgs{Kind: proto.AppJobAuthorize, JobID: "j1", SHA256: digest, SubmissionID: "sub-1", Purpose: proto.AppJobForDispatch}
	if ans := ask(w, auth); !ans.Allowed {
		t.Fatalf("authorize = %+v", ans)
	}
	for name, tc := range map[string]struct {
		w    store.WorkerRow
		a    proto.AppJobArgs
		code string
	}{
		"unknown job":  {w, proto.AppJobArgs{Kind: proto.AppJobAuthorize, JobID: "nope", SHA256: digest, SubmissionID: "sub-1"}, proto.AppJobUnknown},
		"other digest": {w, proto.AppJobArgs{Kind: proto.AppJobAuthorize, JobID: "j1", SHA256: strings.Repeat("cd", 32), SubmissionID: "sub-1"}, proto.AppJobDigestMismatch},
		"reassigned":   {store.WorkerRow{ID: worker, OwnerID: "u-bob"}, auth, proto.AppJobEnrollmentChanged},
		"submission":   {w, proto.AppJobArgs{Kind: proto.AppJobAuthorize, JobID: "j1", SHA256: digest, SubmissionID: "other"}, proto.AppJobUnknown},
	} {
		if ans := ask(tc.w, tc.a); ans.Allowed || ans.Code != tc.code {
			t.Errorf("%s: %+v, want %s", name, ans, tc.code)
		}
	}
	revoked = "the grant that allowed the install was revoked or changed"
	if ans := ask(w, auth); ans.Allowed || ans.Code != proto.AppJobRevoked || !strings.Contains(ans.Reason, "revoked") {
		t.Fatalf("revoked = %+v", ans)
	}

	result := func(rev int, phase, outcome string) proto.AppJobArgs {
		raw, _ := json.Marshal(ops.AppInstallResult{JobID: "j1", Phase: phase, Outcome: outcome, Package: "org.example.app"})
		return proto.AppJobArgs{Kind: proto.AppJobResult, JobID: "j1", SubmissionID: "sub-1", Revision: rev, Result: raw}
	}
	// A failed audit write is not acknowledged and not remembered.
	au.fail = true
	raw, _ := json.Marshal(result(1, ops.AppJobExpired, ops.AppInstallFailed))
	if _, perr := aj.handle(context.Background(), w, raw); perr == nil {
		t.Fatal("a result whose audit failed was acknowledged")
	}
	au.fail = false
	if ans := ask(w, result(1, ops.AppJobExpired, ops.AppInstallFailed)); ans.Acked != 1 {
		t.Fatalf("result 1 = %+v", ans)
	}
	if ans := ask(w, result(1, ops.AppJobExpired, ops.AppInstallFailed)); ans.Acked != 1 || len(au.events) != 1 {
		t.Fatalf("repeat of result 1 = %+v, events %d", ans, len(au.events))
	}
	// The late success is recorded as a correction.
	if ans := ask(w, result(2, ops.AppJobInstalled, ops.AppInstallInstalled)); ans.Acked != 2 || len(au.events) != 2 {
		t.Fatalf("result 2 = %+v, events %d", ans, len(au.events))
	}
	for i, want := range []string{"phase=expired", "phase=installed"} {
		ev := au.events[i]
		if ev.Actor != "user:u-alice" || ev.Action != AuditActionAppInstallResult || ev.Target != worker ||
			!strings.Contains(ev.Detail, want) || !strings.Contains(ev.Detail, "job=j1") {
			t.Errorf("event %d = %+v", i, ev)
		}
	}
	// A session caller's job is attributed to its Worker and session with
	// the grant that carried apps_install.
	aj.Record(context.Background(), worker, authz.NewWorkerPrincipal("src"), "src:boss", authz.FileBasis{GrantIDs: []string{"g1"}}, "",
		ops.AppInstallResult{JobID: "j2", SHA256: digest})
	raw, _ = json.Marshal(ops.AppInstallResult{JobID: "j2", Phase: ops.AppJobInstalled, Outcome: ops.AppInstallInstalled})
	ask(w, proto.AppJobArgs{Kind: proto.AppJobResult, JobID: "j2", Revision: 1, Result: raw})
	if ev := au.events[2]; ev.Actor != "worker:src" || ev.Source != "src:boss" || ev.GrantID != "g1" {
		t.Fatalf("session caller event = %+v", ev)
	}
	// Without an authority callback nothing is allowed.
	none := NewAppJobs(st, au, nil, nil)
	raw, _ = json.Marshal(auth)
	if ans, _ := none.handle(context.Background(), w, raw); ans.Allowed {
		t.Fatal("no authority callback allowed a job")
	}
}

// failAfterAudit writes the audit row in the transaction, then fails as a
// crash between the two writes would.
type failAfterAudit struct{ log *audit.Log }

func (f failAfterAudit) RecordTx(ctx context.Context, tx store.Execer, ev audit.Event) error {
	if err := f.log.RecordTx(ctx, tx, ev); err != nil {
		return err
	}
	return errors.New("crash after the audit row")
}

// Gate A finding 17: the audit row and the acknowledged revision commit
// together. A failure between the two writes leaves no row, the replay
// records exactly one, and a replay after the database was reopened adds
// none.
func TestAppJobsOutcomeAuditIsAtomic(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t, dir)
	owner := store.NewID()
	w := store.WorkerRow{ID: store.NewID(), Pub: newKey(t).Public(), Name: "phone", OwnerID: owner, Kind: store.WorkerKindPrivate,
		CreatedAt: time.Now().UnixMilli()}
	if err := st.InsertWorker(context.Background(), nil, w); err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("ab", 32)
	raw, _ := json.Marshal(ops.AppInstallResult{JobID: "j1", Phase: ops.AppJobInstalled, Outcome: ops.AppInstallInstalled})
	args, _ := json.Marshal(proto.AppJobArgs{Kind: proto.AppJobResult, JobID: "j1", Revision: 1, Result: raw})
	count := func(s *store.Store) int {
		t.Helper()
		page, err := audit.New(s).List(context.Background(), audit.Filter{Action: AuditActionAppInstallResult})
		if err != nil {
			t.Fatal(err)
		}
		return len(page.Events)
	}
	log := audit.New(st)
	crash := NewAppJobs(st, failAfterAudit{log}, nil, nil)
	crash.Record(context.Background(), w.ID, authz.NewSessionPrincipal(owner), "", authz.FileBasis{}, "", ops.AppInstallResult{JobID: "j1", SHA256: digest})
	if _, perr := crash.handle(context.Background(), w, args); perr == nil {
		t.Fatal("a crash between the writes was acknowledged")
	}
	if n := count(st); n != 0 {
		t.Fatalf("audit rows after the crash = %d, want 0", n)
	}
	ok := NewAppJobs(st, log, nil, nil)
	if ans, perr := ok.handle(context.Background(), w, args); perr != nil || ans.Acked != 1 {
		t.Fatalf("replay = %+v, %v", ans, perr)
	}
	_ = st.Close()
	st2 := openStore(t, dir)
	again := NewAppJobs(st2, audit.New(st2), nil, nil)
	if ans, perr := again.handle(context.Background(), w, args); perr != nil || ans.Acked != 1 {
		t.Fatalf("replay after reopening = %+v, %v", ans, perr)
	}
	if n := count(st2); n != 1 {
		t.Fatalf("audit rows = %d, want 1", n)
	}
}

// Gate A finding 4: the submission's authority is recorded before the
// forward. An outcome that arrives before the answer is attributed to the
// original actor, not the Worker; when the answer is lost, the Worker's first
// authorize binds the job to the recorded submission; the answer arriving
// later changes nothing; and the binding survives a restart of the Hub.
func TestAppJobsSubmissionRecordedBeforeTheForward(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t, dir)
	owner := store.NewID()
	w := store.WorkerRow{ID: store.NewID(), Pub: newKey(t).Public(), Name: "phone", OwnerID: owner, Kind: store.WorkerKindPrivate,
		CreatedAt: time.Now().UnixMilli()}
	if err := st.InsertWorker(context.Background(), nil, w); err != nil {
		t.Fatal(err)
	}
	log := audit.New(st)
	aj := NewAppJobs(st, log, func(context.Context, store.AppInstallJobRow) string { return "" }, nil)
	p := authz.NewSessionPrincipal(owner)
	digest := strings.Repeat("ab", 32)
	ctx := context.Background()

	// Outcome before the answer.
	if err := aj.RecordPending(ctx, w.ID, p, "", authz.FileBasis{}, "sub-fast", "", "", false); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(ops.AppInstallResult{JobID: "j-fast", Phase: ops.AppJobInstalled, Outcome: ops.AppInstallInstalled, SHA256: digest})
	args, _ := json.Marshal(proto.AppJobArgs{Kind: proto.AppJobResult, JobID: "j-fast", SubmissionID: "sub-fast", SHA256: digest, Revision: 1, Result: raw})
	if ans, perr := aj.handle(ctx, w, args); perr != nil || ans.Acked != 1 {
		t.Fatalf("early outcome = %+v, %v", ans, perr)
	}
	aj.BindJob(ctx, w.ID, "sub-fast", ops.AppInstallResult{JobID: "j-fast", SHA256: digest})
	page, err := log.List(ctx, audit.Filter{Action: AuditActionAppInstallResult})
	if err != nil || len(page.Events) != 1 || page.Events[0].Actor != "user:"+owner {
		t.Fatalf("early outcome events = %+v, %v", page.Events, err)
	}

	// Lost answer: the first authorize binds the job.
	if err := aj.RecordPending(ctx, w.ID, p, "", authz.FileBasis{}, "sub-lost", "", "", false); err != nil {
		t.Fatal(err)
	}
	auth, _ := json.Marshal(proto.AppJobArgs{Kind: proto.AppJobAuthorize, JobID: "j-lost", SubmissionID: "sub-lost", SHA256: digest})
	if ans, perr := aj.handle(ctx, w, auth); perr != nil || !ans.Allowed {
		t.Fatalf("authorize after a lost answer = %+v, %v", ans, perr)
	}
	// A job of an unknown submission stays unknown.
	other, _ := json.Marshal(proto.AppJobArgs{Kind: proto.AppJobAuthorize, JobID: "j-x", SubmissionID: "sub-never", SHA256: digest})
	if ans, _ := aj.handle(ctx, w, other); ans.Allowed || ans.Code != proto.AppJobUnknown {
		t.Fatalf("unknown submission = %+v", ans)
	}

	// After a Hub restart the bound rows are still there with their actor.
	_ = st.Close()
	st2 := openStore(t, dir)
	for _, id := range []string{"j-fast", "j-lost"} {
		row, ok, err := st2.AppInstallJob(ctx, w.ID, id)
		if err != nil || !ok || row.Actor != "user:"+owner || row.SubmissionID == "" || row.SHA256 != digest {
			t.Fatalf("%s after a restart = %+v, %v, %v", id, row, ok, err)
		}
	}
}

// Release A re-check, finding 2 and residual 04, through the Router: the
// authority is recorded (under the caller's submission id, or the request
// frame's id when it sent none) before the frame is written; a failure to
// record it sends nothing; a request never forwarded leaves no record; a
// retry records its own current basis.
func TestAppInstallAuthorityRecordedBeforeTheForward(t *testing.T) {
	r := newRig(t, nil)
	r.be.online[wAlicePi1.ID] = Online{WorkerID: wAlicePi1.ID, OwnerID: idAlice, Version: proto.Version{Major: 1, Minor: 0},
		Ops: []string{ops.OpAppInstall}, Features: []string{proto.FeatureAppInstallV1, proto.FeatureAppInstallJobsV1}}
	st := &fakeAppJobStore{rows: map[string]store.AppInstallJobRow{},
		workers: map[string]store.WorkerRow{wAlicePi1.ID: {ID: wAlicePi1.ID, OwnerID: idAlice}}}
	r.rt.SetAppJobs(NewAppJobs(st, &fakeAppAudit{}, nil, nil))
	ctx := context.Background()
	install := func(sub string) (any, error) {
		a := ops.AppInstallArgsFor(wAlicePi1.ID, "x.apk", ops.AppInstallIntentInstall)
		a.SubmissionID = sub
		return r.rt.Call(ctx, CallRequest{Principal: routeAlice(), Op: ops.OpAppInstall, WorkerID: wAlicePi1.ID, Args: a})
	}

	// The record fails: nothing is sent.
	st.failRecord = true
	s1 := newFakeStream(resultFrame(t, ops.AppInstallResult{JobID: "j1", Outcome: ops.AppInstallInstalling}))
	r.script(s1)
	if _, err := install("sub-1"); err == nil {
		t.Fatal("an install without a durable record was forwarded")
	}
	if len(s1.written) != 0 {
		t.Fatalf("%d frames written without a record", len(s1.written))
	}
	st.failRecord = false

	// Offline: not forwarded, no record left.
	r.be.openErr = proto.NewError(proto.CodeWorkerOffline, "offline")
	if _, err := install("sub-2"); err == nil {
		t.Fatal("an offline install succeeded")
	}
	if n := st.count(); n != 0 {
		t.Fatalf("records after a request never forwarded = %d", n)
	}
	r.be.openErr = nil

	// Forwarded: the record is bound to the job.
	r.script(newFakeStream(resultFrame(t, ops.AppInstallResult{JobID: "j2", SHA256: strings.Repeat("ab", 32), Outcome: ops.AppInstallInstalling})))
	if _, err := install("sub-2"); err != nil {
		t.Fatal(err)
	}
	if row, ok, _ := st.AppInstallJob(ctx, wAlicePi1.ID, "j2"); !ok || row.SubmissionID != "sub-2" || row.Actor != "user:"+idAlice ||
		row.PrincipalKind != string(authz.KindBrowserSession) || row.UserID != idAlice || row.Source != "" {
		t.Fatalf("bound row = %+v, %v", row, ok)
	}

	// No submission id: the frame's request id correlates.
	r.script(newFakeStream(resultFrame(t, ops.AppInstallResult{JobID: "j3", Outcome: ops.AppInstallInstalling})))
	if _, err := install(""); err != nil {
		t.Fatal(err)
	}
	if row, ok, _ := st.AppInstallJob(ctx, wAlicePi1.ID, "j3"); !ok || !strings.HasPrefix(row.SubmissionID, "frame-") {
		t.Fatalf("row without a submission id = %+v, %v", row, ok)
	}
}

// Recheck residuals 03 and 06 through the Router, on a Worker whose
// controller the Hub enrolled: an install without the chosen file's digest
// is refused before anything is sent; with it, the digest is bound at
// submission (never the Worker's first report), and an early
// already_installed is not passed on as installed, in the result, in Job
// (what --wait reads), Last or Jobs, until the delivered result says the
// ordinary installer ran it or the controller's proof verified.
func TestManagedSubmissionNeedsTheDigestAndProof(t *testing.T) {
	r := newRig(t, nil)
	r.be.online[wAlicePi1.ID] = Online{WorkerID: wAlicePi1.ID, OwnerID: idAlice, Version: proto.Version{Major: 1, Minor: 0},
		Ops: []string{ops.OpAppInstall, ops.OpAppInstallStatus}, Features: []string{proto.FeatureAppInstallV1, proto.FeatureAppInstallJobsV1}}
	st := &fakeAppJobStore{rows: map[string]store.AppInstallJobRow{},
		workers: map[string]store.WorkerRow{wAlicePi1.ID: {ID: wAlicePi1.ID, OwnerID: idAlice}}}
	aj := NewAppJobs(st, &fakeAppAudit{}, nil, nil)
	_, spki := newControllerKey(t)
	cs := &fakeControllerStore{bindings: map[string]store.ControllerBindingRow{},
		ctl: map[string]store.AndroidControllerRow{wAlicePi1.ID: {WorkerID: wAlicePi1.ID, BindingID: "b-1", KeySPKI: spki}}}
	aj.SetController(cs, newCtlHub(t).signer(), nil)
	r.rt.SetAppJobs(aj)
	ctx := context.Background()
	install := func(sub, digest string) (any, error) {
		a := ops.AppInstallArgsFor(wAlicePi1.ID, "x.apk", ops.AppInstallIntentInstall)
		a.SubmissionID, a.SHA256 = sub, digest
		return r.rt.Call(ctx, CallRequest{Principal: routeAlice(), Op: ops.OpAppInstall, WorkerID: wAlicePi1.ID, Args: a})
	}

	// No digest: refused, nothing written, nothing recorded.
	s0 := newFakeStream(resultFrame(t, ops.AppInstallResult{JobID: "j0", Outcome: ops.AppInstallInstalling}))
	r.script(s0)
	var pe *proto.Error
	if _, err := install("sub-0", ""); !errors.As(err, &pe) || pe.Code != proto.CodeInvalidArgument {
		t.Fatalf("managed install without a digest: %v", err)
	}
	if len(s0.written) != 0 || st.count() != 0 {
		t.Fatalf("sent %d frames, %d records", len(s0.written), st.count())
	}

	// With the digest; the Worker reports other bytes and an early
	// already_installed.
	chosen, other := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	early := ops.AppInstallResult{JobID: "j1", SHA256: other, Phase: ops.AppJobAlreadyInstalled, Outcome: ops.AppInstallAlreadyInstalled}
	r.script(newFakeStream(resultFrame(t, early)))
	res, err := install("sub-1", chosen)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := appInstallResultOf(res)
	if raw, ok := res.(json.RawMessage); ok {
		_ = json.Unmarshal(raw, &got)
	}
	if got.Phase != ops.AppJobInstalling || got.ReasonCode != AppReasonControllerPending {
		t.Fatalf("early already_installed passed on: %+v", got)
	}
	row, ok, _ := st.AppInstallJob(ctx, wAlicePi1.ID, "j1")
	if !ok || row.SHA256 != chosen || row.Controller != store.AppInstallControllerExpected {
		t.Fatalf("row = %+v (the first reported digest must not replace the chosen one)", row)
	}
	status := ops.AppInstallStatus{Job: &early, Last: &early, Jobs: []ops.AppInstallResult{early}}
	pst := aj.proveAppResult(ctx, ops.OpAppInstallStatus, wAlicePi1.ID, status).(ops.AppInstallStatus)
	if pst.Job.Phase != ops.AppJobInstalling || pst.Last.Phase != ops.AppJobInstalling || pst.Jobs[0].Phase != ops.AppJobInstalling {
		t.Fatalf("status = %+v", pst)
	}
	// The delivered result says no controller ran it: ordinary, passed on.
	raw, _ := json.Marshal(early)
	if ans, perr := aj.result(ctx, store.WorkerRow{ID: wAlicePi1.ID, OwnerID: idAlice},
		proto.AppJobArgs{Kind: proto.AppJobResult, JobID: "j1", SubmissionID: "sub-1", Revision: 1, Result: raw}); perr != nil || ans.Acked != 1 {
		t.Fatalf("result = %+v, %v", ans, perr)
	}
	pst = aj.proveAppResult(ctx, ops.OpAppInstallStatus, wAlicePi1.ID, status).(ops.AppInstallStatus)
	if pst.Job.Phase != ops.AppJobAlreadyInstalled {
		t.Fatalf("ordinary result = %+v", pst.Job)
	}

	// An explicitly unattended job needs the proof even without an
	// authorization: no statement means unverified.
	if err := aj.RecordPending(ctx, wAlicePi1.ID, routeAlice(), "", authz.FileBasis{}, "sub-u", ops.AppInstallIntentInstall, chosen, true); err != nil {
		t.Fatal(err)
	}
	aj.BindJob(ctx, wAlicePi1.ID, "sub-u", ops.AppInstallResult{JobID: "ju", SHA256: chosen})
	u := ops.AppInstallResult{JobID: "ju", SHA256: chosen, Phase: ops.AppJobAlreadyInstalled, Outcome: ops.AppInstallAlreadyInstalled}
	raw, _ = json.Marshal(u)
	if _, perr := aj.result(ctx, store.WorkerRow{ID: wAlicePi1.ID, OwnerID: idAlice},
		proto.AppJobArgs{Kind: proto.AppJobResult, JobID: "ju", SubmissionID: "sub-u", Revision: 1, Result: raw}); perr != nil {
		t.Fatal(perr)
	}
	if r := aj.proveAppResult(ctx, ops.OpAppInstall, wAlicePi1.ID, u).(ops.AppInstallResult); r.Phase != ops.AppJobFailed ||
		r.ReasonCode != AppReasonControllerUnverified {
		t.Fatalf("unattended without proof = %+v", r)
	}
}
