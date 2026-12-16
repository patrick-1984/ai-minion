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
	mu      sync.Mutex
	rows    map[string]store.AppInstallJobRow
	workers map[string]store.WorkerRow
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
