//go:build unix

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/filexfer"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// appFixture is an installer over a temporary state folder (with a real
// Worker store) and Minion files folder, and a fake Hub that takes
// app_job_v1.
type appFixture struct {
	a            *appInstaller
	state, files string
	st           *store.Store
	hub          *fakeAppHub
}

// fakeAppHub is the Hub as the install queue sees it: authorize answers with
// decide (allowed when nil), results are acknowledged unless fail is set.
type fakeAppHub struct {
	mu    sync.Mutex
	up    bool
	older bool // a Hub without app_job_v1
	// welcomes, while not empty, answer Welcome in turn: true is a
	// compatible connection, false none.
	welcomes    []bool
	decide      func(proto.AppJobArgs) proto.AppJobAnswer
	fail        bool
	authorize   []proto.AppJobArgs
	results     []proto.AppJobArgs
	resultProof string
	// controller: the welcome's controller_v1; managed and enrolls record
	// those kinds, answered by decide (allowed with an authorization when
	// nil).
	controller bool
	managed    []proto.AppJobArgs
	enrolls    []proto.AppJobArgs
	handsoffs  int
}

func (h *fakeAppHub) Welcome() (HubWelcome, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.welcomes) > 0 {
		w := h.welcomes[0]
		h.welcomes = h.welcomes[1:]
		return HubWelcome{AppJobV1: w, ControllerV1: w && h.controller}, w
	}
	return HubWelcome{AppJobV1: !h.older, ControllerV1: h.controller && !h.older}, h.up
}

func (h *fakeAppHub) Do(_ context.Context, op string, args, out any) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	a := args.(proto.AppJobArgs)
	if op != proto.OpAppJobV1 || !h.up {
		return errors.New("offline")
	}
	ans := out.(*proto.AppJobAnswer)
	switch a.Kind {
	case proto.AppJobAuthorize:
		h.authorize = append(h.authorize, a)
		*ans = proto.AppJobAnswer{Allowed: true}
		if h.decide != nil {
			*ans = h.decide(a)
		}
	case proto.AppJobManagedAuthorize, proto.AppJobControllerEnroll:
		if a.Kind == proto.AppJobManagedAuthorize {
			h.managed = append(h.managed, a)
		} else {
			h.enrolls = append(h.enrolls, a)
		}
		*ans = proto.AppJobAnswer{Allowed: true, Authorization: &proto.ControllerAuthorization{Payload: []byte("auth-" + a.JobID)}}
		if h.decide != nil {
			*ans = h.decide(a)
		}
	case proto.AppJobControllerHandsoff:
		h.handsoffs++
		if h.decide != nil {
			*ans = h.decide(a)
		}
	case proto.AppJobResult:
		if h.fail {
			return errors.New("the audit write failed")
		}
		h.results = append(h.results, a)
		*ans = proto.AppJobAnswer{Acked: a.Revision, Controller: h.resultProof}
	}
	return nil
}

func (h *fakeAppHub) set(fn func(h *fakeAppHub)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	fn(h)
}

func (h *fakeAppHub) lastAuthorize() proto.AppJobArgs {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.authorize) == 0 {
		return proto.AppJobArgs{}
	}
	return h.authorize[len(h.authorize)-1]
}

func (h *fakeAppHub) counts() (authorize, results int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.authorize), len(h.results)
}

func newAppFixture(t *testing.T) *appFixture {
	t.Helper()
	filexfer.SetDefaultResolveMode(filexfer.ResolveWalk)
	base := t.TempDir()
	state, files := filepath.Join(base, "state"), filepath.Join(base, "home", ConfineLabelAndroid)
	for _, d := range []string{state, files} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.OpenContext(context.Background(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f := &appFixture{state: state, files: files, st: st, hub: &fakeAppHub{up: true}}
	f.a = f.installer()
	return f
}

// installer is a fresh installer over the fixture's folders and store (a
// Worker restart).
func (f *appFixture) installer() *appInstaller {
	a := &appInstaller{dir: filepath.Join(f.state, apkUpdateDir), confine: f.files, st: f.st, wake: make(chan struct{}, 1),
		poll: 5 * time.Millisecond, handoff: 2 * time.Second, confirm: 30 * time.Second, wait: 3 * time.Second,
		free: func() (int64, int64, bool) { return 64 << 30, 128 << 30, true }}
	a.SetHub(func() AppHub { return f.hub })
	return a
}

// run starts the dispatcher of the current installer until the test ends.
func (f *appFixture) run(t *testing.T) {
	t.Helper()
	a := f.a
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); a.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
}

func (f *appFixture) apk(t *testing.T, rel string, body []byte) {
	t.Helper()
	p := filepath.Join(f.files, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, body, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeAppStatus(t *testing.T, a *appInstaller, st appInstallAppState) {
	t.Helper()
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if st.Schema == 0 {
		st.Schema = 2
	}
	b, _ := json.Marshal(st)
	tmp := filepath.Join(a.dir, ".status.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(a.dir, appInstallAppFile)); err != nil {
		t.Fatal(err)
	}
}

func appRequest(op string, args any) Request {
	raw, _ := json.Marshal(args)
	return Request{Op: op, Args: raw, Actions: []ops.Action{ops.ActionAppInstall},
		Origin: &proto.Origin{Kind: proto.OriginUser, UserID: "owner"}}
}

func callAppInstall(t *testing.T, a *appInstaller, args ops.AppInstallArgs) (ops.AppInstallResult, error) {
	t.Helper()
	res, err := a.handleInstall(context.Background(), appRequest(ops.OpAppInstall, args))
	if err != nil {
		return ops.AppInstallResult{}, err
	}
	return res.(ops.AppInstallResult), nil
}

func appStatus(t *testing.T, a *appInstaller, args ops.AppInstallStatusArgs) ops.AppInstallStatus {
	t.Helper()
	res, err := a.handleStatus(context.Background(), appRequest(ops.OpAppInstallStatus, args))
	if err != nil {
		t.Fatal(err)
	}
	return res.(ops.AppInstallStatus)
}

func cancelApp(t *testing.T, a *appInstaller, id string) ops.AppInstallResult {
	t.Helper()
	res, err := a.handleCancel(context.Background(), appRequest(ops.OpAppInstallCancel, ops.AppInstallCancelArgs{ID: id}))
	if err != nil {
		t.Fatal(err)
	}
	return res.(ops.AppInstallResult)
}

// fakeInstallerApp plays the app: it reads the hand-off and reports for every job
// what decide answers (nil: no report yet), as AppInstaller.kt does. It
// keeps reporting a job while it is in the hand-off, and once more after.
type fakeInstallerApp struct {
	a      *appInstaller
	mu     sync.Mutex
	decide func(it appHandoffItem, prev *appInstallAppAttempt) *appInstallAppAttempt
	seen   map[string]appHandoffItem
	jobs   map[string]appInstallAppAttempt
}

func startFakeApp(t *testing.T, a *appInstaller, decide func(it appHandoffItem, prev *appInstallAppAttempt) *appInstallAppAttempt) *fakeInstallerApp {
	t.Helper()
	fa := &fakeInstallerApp{a: a, decide: decide, seen: map[string]appHandoffItem{}, jobs: map[string]appInstallAppAttempt{}}
	writeAppStatus(t, a, appInstallAppState{Ready: true})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			fa.step()
			time.Sleep(2 * time.Millisecond)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
	return fa
}

func (fa *fakeInstallerApp) step() {
	fa.mu.Lock()
	defer fa.mu.Unlock()
	h, _ := fa.a.readHandoff()
	in := map[string]bool{}
	for _, it := range h.Jobs {
		in[it.ID] = true
		fa.seen[it.ID] = it
		var prev *appInstallAppAttempt
		if p, ok := fa.jobs[it.ID]; ok {
			prev = &p
		}
		if r := fa.decide(it, prev); r != nil {
			r.ID, r.Generation = it.ID, it.Generation
			fa.jobs[it.ID] = *r
		}
	}
	st := appInstallAppState{Schema: 2, Ready: true}
	for id, r := range fa.jobs {
		st.Jobs = append(st.Jobs, r)
		if !in[id] {
			delete(fa.jobs, id)
		}
	}
	b, _ := json.Marshal(st)
	_ = os.MkdirAll(fa.a.dir, 0o700)
	tmp := filepath.Join(fa.a.dir, ".fake.tmp")
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, filepath.Join(fa.a.dir, appInstallAppFile))
	}
}

func (fa *fakeInstallerApp) item(id string) (appHandoffItem, bool) {
	fa.mu.Lock()
	defer fa.mu.Unlock()
	it, ok := fa.seen[id]
	return it, ok
}

func answer(state, reason string) func(appHandoffItem, *appInstallAppAttempt) *appInstallAppAttempt {
	return func(appHandoffItem, *appInstallAppAttempt) *appInstallAppAttempt {
		return &appInstallAppAttempt{State: state, Reason: reason, Package: "org.example.app", VersionCode: 7,
			VersionName: "1.7", Label: "Example", SignerSHA256: strings.Repeat("AB", 32), NewInstall: true}
	}
}

func waitJob(t *testing.T, f *appFixture, id string, ok func(store.AppJob) bool) store.AppJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		j, found, err := f.st.AppJob(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if found && ok(j) {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s = %+v (found %v)", id, j, found)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// dispatched ticks the dispatcher by hand until job id is handed to the app
// (after the Hub's re-decision, which runs in the background).
func dispatched(t *testing.T, f *appFixture, id string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.a.tick(context.Background())
		if j, ok, _ := f.st.AppJob(context.Background(), id); ok && !j.Dispatched.IsZero() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s was not dispatched", id)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func handoffEmpty(f *appFixture) func(store.AppJob) bool {
	return func(store.AppJob) bool { h, _ := f.a.readHandoff(); return len(h.Jobs) == 0 }
}

func TestAppInstallHandsTheAPKToTheApp(t *testing.T) {
	f := newAppFixture(t)
	f.run(t)
	body := []byte("PK\x03\x04 fake apk bytes")
	f.apk(t, "apps/example.apk", body)
	fa := startFakeApp(t, f.a, answer(appStateInstalled, ""))
	res, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "apps/example.apk", ops.AppInstallIntentInstall))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	want := hex.EncodeToString(sum[:])
	if res.Outcome != ops.AppInstallInstalled || res.Phase != ops.AppJobInstalled || res.SHA256 != want || res.Size != int64(len(body)) ||
		res.Package != "org.example.app" || res.VersionCode != 7 || res.SignerSHA256 != strings.Repeat("ab", 32) ||
		res.JobID == "" || res.RequestID != res.JobID || res.Source != ops.AppJobSourceHub || res.FinishedAt == "" {
		t.Fatalf("result = %+v", res)
	}
	it, ok := fa.item(res.JobID)
	if !ok || it.Path != f.a.stagePath(res.JobID) || it.RelPath != "apps/example.apk" || it.SHA256 != want ||
		it.Intent != ops.AppInstallIntentInstall || !it.AllowNew || it.Size != int64(len(body)) || it.Generation != 1 ||
		it.ConfirmDeadlineMS != (30*time.Second).Milliseconds() {
		t.Fatalf("hand-off = %+v", it)
	}
	// The staged copy is removed once the terminal result is stored.
	waitJob(t, f, res.JobID, func(j store.AppJob) bool { return j.Staged == "" })
	if _, err := os.Stat(f.a.stagePath(res.JobID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged copy after the result: %v", err)
	}
	// The result stays reportable by its id.
	st := appStatus(t, f.a, ops.AppInstallStatusArgs{ID: res.JobID})
	if st.Job == nil || st.Job.Phase != ops.AppJobInstalled || st.Last == nil || st.Last.JobID != res.JobID {
		t.Fatalf("status = %+v", st)
	}
}

// The staged copy holds the bytes the Worker hashed, stored before the
// answer: a file replaced in the Minion files folder afterwards does not
// change what is installed.
func TestAppInstallStagesImmutableBytesBeforeTheAnswer(t *testing.T) {
	f := newAppFixture(t)
	body := []byte("PK\x03\x04 original")
	f.apk(t, "x.apk", body)
	writeAppStatus(t, f.a, appInstallAppState{Ready: true})
	f.a.wait = 50 * time.Millisecond // no dispatcher: the answer is the queued job
	res, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "x.apk", ops.AppInstallIntentInstall))
	if err != nil {
		t.Fatal(err)
	}
	if res.Phase != ops.AppJobQueued || res.Outcome != ops.AppInstallInstalling || res.JobID == "" || res.Position != 1 || res.NextAction == "" {
		t.Fatalf("result = %+v", res)
	}
	f.apk(t, "x.apk", []byte("PK\x03\x04 replaced!"))
	got, err := os.ReadFile(f.a.stagePath(res.JobID))
	if err != nil || string(got) != string(body) {
		t.Fatalf("staged = %q, %v", got, err)
	}
	j, ok, _ := f.st.AppJob(context.Background(), res.JobID)
	if !ok || j.Phase != ops.AppJobQueued || j.Staged == "" {
		t.Fatalf("stored job = %+v", j)
	}
}

// TestAppInstallFindsTheFilesFolderThroughASymlink: on Android the
// configured Minion files folder lies below a symlink (/data/user/0 ->
// /data/data). A file copy resolves it once (the pane root confined to it);
// app_install and app_install_status must find the folder the same way.
func TestAppInstallFindsTheFilesFolderThroughASymlink(t *testing.T) {
	f := newAppFixture(t)
	f.run(t)
	alias := filepath.Join(filepath.Dir(filepath.Dir(f.files)), "user0")
	if err := os.Symlink(filepath.Dir(f.files), alias); err != nil {
		t.Fatal(err)
	}
	f.a.confine = filepath.Join(alias, filepath.Base(f.files))
	body := []byte("PK\x03\x04 fake apk bytes")
	f.apk(t, "notepad.apk", body)
	if st := appStatus(t, f.a, ops.AppInstallStatusArgs{}); len(st.Files) != 1 || st.Files[0].Path != "notepad.apk" || st.FilesState != ops.AppFilesOK {
		t.Fatalf("files = %+v", st)
	}
	startFakeApp(t, f.a, answer(appStateInstalled, ""))
	got, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "notepad.apk", ops.AppInstallIntentInstall))
	if err != nil {
		t.Fatal(err)
	}
	if got.Outcome != ops.AppInstallInstalled || got.Size != int64(len(body)) {
		t.Fatalf("result = %+v", got)
	}
	// The Minion files folder itself must be the directory: a symlink put in
	// its place (by a shell of the app user) is refused, not followed.
	leaf := filepath.Join(filepath.Dir(f.files), "leaf")
	if err := os.Symlink(f.files, leaf); err != nil {
		t.Fatal(err)
	}
	f.a.confine = filepath.Join(alias, "leaf")
	var refusal *APIError
	if _, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "notepad.apk", ops.AppInstallIntentInstall)); !errors.As(err, &refusal) || refusal.Code != proto.CodeFilesRootUnknown {
		t.Fatalf("install through a symlinked Minion files folder: %v", err)
	}
	if st := appStatus(t, f.a, ops.AppInstallStatusArgs{}); st.FilesState != ops.AppFilesUnavailable || st.FilesReason == "" {
		t.Fatalf("a root that cannot be opened listed as %q (%q)", st.FilesState, st.FilesReason)
	}
}

func TestAppInstallOutcomes(t *testing.T) {
	for _, tc := range []struct{ state, outcome, phase string }{
		{appStateConfirmation, ops.AppInstallNeedsConfirmation, ops.AppJobWaitingForAndroid},
		{appStateRefused, ops.AppInstallRefused, ops.AppJobBlocked},
		{appStateDeclined, ops.AppInstallRefused, ops.AppJobCancelled},
		{appStateFailed, ops.AppInstallFailed, ops.AppJobFailed},
		{appStateAlreadyInstalled, ops.AppInstallAlreadyInstalled, ops.AppJobAlreadyInstalled},
	} {
		t.Run(tc.state, func(t *testing.T) {
			f := newAppFixture(t)
			f.run(t)
			f.apk(t, "x.apk", []byte("apk"))
			startFakeApp(t, f.a, answer(tc.state, "why"))
			res, err := callAppInstall(t, f.a, ops.AppInstallArgs{Path: "x.apk"})
			if err != nil {
				t.Fatal(err)
			}
			if res.Outcome != tc.outcome || res.Phase != tc.phase || res.Reason == "" || res.JobID == "" {
				t.Fatalf("result = %+v", res)
			}
			if tc.phase != ops.AppJobWaitingForAndroid {
				// A finished job leaves the hand-off.
				waitJob(t, f, res.JobID, handoffEmpty(f))
			}
		})
	}
}

func TestAppInstallNotTakenInTime(t *testing.T) {
	f := newAppFixture(t)
	f.a.handoff = 100 * time.Millisecond
	f.run(t)
	f.apk(t, "x.apk", []byte("apk"))
	writeAppStatus(t, f.a, appInstallAppState{Ready: true})
	res, err := callAppInstall(t, f.a, ops.AppInstallArgs{Path: "x.apk"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != ops.AppInstallFailed || res.Phase != ops.AppJobExpired || res.ReasonCode != ops.AppReasonHandoffTimeout ||
		!strings.Contains(res.Reason, "did not take") {
		t.Fatalf("result = %+v", res)
	}
	waitJob(t, f, res.JobID, handoffEmpty(f))
}

func TestAppInstallConfinement(t *testing.T) {
	f := newAppFixture(t)
	writeAppStatus(t, f.a, appInstallAppState{Ready: true})
	outside := filepath.Join(f.state, "secret.apk")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.files, "link.apk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.state, filepath.Join(f.files, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(f.files, "folder.apk"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.apk(t, "empty.apk", nil)
	for _, tc := range []struct {
		path string
		code proto.Code
	}{
		{"../state/secret.apk", proto.CodeInvalidArgument},
		{"/etc/x.apk", proto.CodeInvalidArgument},
		{"notes.txt", proto.CodeInvalidArgument},
		{"link.apk", proto.CodeFileTypeRefused},
		{"dir/secret.apk", proto.CodeFileTypeRefused},
		{"folder.apk", proto.CodeFileTypeRefused},
		{"missing.apk", proto.CodeNotFound},
		{"empty.apk", proto.CodeInvalidArgument},
	} {
		_, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", tc.path, ops.AppInstallIntentInstall))
		ae, ok := AsAPIError(err)
		if !ok || ae.Code != tc.code {
			t.Fatalf("%s: error = %v, want %s", tc.path, err, tc.code)
		}
	}
	if jobs, _ := f.st.ActiveAppJobs(context.Background()); len(jobs) != 0 {
		t.Fatalf("a refused path became a job: %+v", jobs)
	}
	if entries, _ := os.ReadDir(filepath.Join(f.a.dir, appInstallStageDir)); len(entries) != 0 {
		t.Fatalf("a refused path left a staged copy: %v", entries)
	}
}

func TestAppInstallSizeLimit(t *testing.T) {
	f := newAppFixture(t)
	writeAppStatus(t, f.a, appInstallAppState{Ready: true})
	fh, err := os.Create(filepath.Join(f.files, "big.apk"))
	if err != nil {
		t.Fatal(err)
	}
	if err := fh.Truncate(ops.AppInstallMaxBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = fh.Close()
	_, err = callAppInstall(t, f.a, ops.AppInstallArgs{Path: "big.apk"})
	if ae, ok := AsAPIError(err); !ok || ae.Code != proto.CodeTransferTooLarge {
		t.Fatalf("error = %v, want transfer_too_large", err)
	}
}

// AND-36: too little free space for the job's copies is its own reason, on a
// job with an id; the limits say so before an upload.
func TestAppInstallDiskSpace(t *testing.T) {
	f := newAppFixture(t)
	writeAppStatus(t, f.a, appInstallAppState{Ready: true})
	f.apk(t, "x.apk", make([]byte, 4096))
	// A small file system: the reserve is the 1 GiB of files.v1, and 3
	// copies of 4096 bytes do not fit into what is left.
	f.a.free = func() (int64, int64, bool) { return proto.MinFreeBytes + 3*4096 - 1, 2 << 30, true }
	res, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "x.apk", ops.AppInstallIntentInstall))
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != ops.AppInstallRefused || res.Phase != ops.AppJobBlocked || res.ReasonCode != ops.AppReasonDiskSpace || res.JobID == "" {
		t.Fatalf("result = %+v", res)
	}
	f.a.free = func() (int64, int64, bool) { return proto.MinFreeBytes + 12000, 2 << 30, true }
	if lim := appStatus(t, f.a, ops.AppInstallStatusArgs{}).Limits; lim == nil || lim.MaxInstallBytes != 4000 || lim.MaxUploadBytes != 3000 ||
		lim.MaxAPKBytes != ops.AppInstallMaxBytes || lim.FreeBytes == 0 {
		t.Fatalf("limits = %+v", lim)
	}
}

// AND-18: an app that has not reported yet is no refusal and no "open the
// app" demand: the job waits with its bytes and runs once the app reports.
func TestAppInstallWaitsForTheApp(t *testing.T) {
	f := newAppFixture(t)
	f.apk(t, "x.apk", []byte("apk"))
	f.a.wait = 50 * time.Millisecond
	res, err := callAppInstall(t, f.a, ops.AppInstallArgs{Path: "x.apk", Intent: ops.AppInstallIntentInstall})
	if err != nil || res.Phase != ops.AppJobQueued || res.ReasonCode != ops.AppReasonAppNotReady || res.JobID == "" ||
		strings.Contains(res.Reason, "open the app") || !strings.Contains(res.Reason, "waits") {
		t.Fatalf("no app status: %+v, %v", res, err)
	}
	if entries, _ := os.ReadDir(filepath.Join(f.a.dir, appInstallStageDir)); len(entries) != 1 {
		t.Fatalf("the waiting job lost its staged copy: %v", entries)
	}
	f.run(t)
	startFakeApp(t, f.a, answer(appStateInstalled, ""))
	waitJob(t, f, res.JobID, func(j store.AppJob) bool { return j.Phase == ops.AppJobInstalled })
}

func TestAppInstallRefusesLocalCallersAndOtherWorkers(t *testing.T) {
	f := newAppFixture(t)
	raw, _ := json.Marshal(ops.AppInstallArgs{Path: "x.apk"})
	_, err := f.a.handleInstall(context.Background(), Request{Op: ops.OpAppInstall, Args: raw, Actions: []ops.Action{ops.ActionAppInstall}})
	if ae, ok := AsAPIError(err); !ok || ae.Code != proto.CodeForbidden {
		t.Fatalf("local caller: %v", err)
	}
	other := "01890000-0000-7000-8000-000000000001"
	rq := appRequest(ops.OpAppInstall, ops.AppInstallArgs{WorkerID: other, Path: "x.apk"})
	rq.TargetWorkerID = "01890000-0000-7000-8000-000000000002"
	if _, err := f.a.handleInstall(context.Background(), rq); err == nil {
		t.Fatal("another Worker's id was accepted")
	}
	// operate alone is not app_install.
	rq = appRequest(ops.OpAppInstall, ops.AppInstallArgs{Path: "x.apk"})
	rq.Actions = []ops.Action{ops.ActionRead, ops.ActionOperate, ops.ActionFileWrite}
	if _, err := f.a.handleInstall(context.Background(), rq); err == nil {
		t.Fatal("operate and file_write allowed app_install")
	}
	// Cancel is a Hub request too.
	raw, _ = json.Marshal(ops.AppInstallCancelArgs{ID: "abc"})
	_, err = f.a.handleCancel(context.Background(), Request{Op: ops.OpAppInstallCancel, Args: raw, Actions: []ops.Action{ops.ActionAppInstall}})
	if ae, ok := AsAPIError(err); !ok || ae.Code != proto.CodeForbidden {
		t.Fatalf("local cancel: %v", err)
	}
}

// AND-36: the listing names nested folders and relative APK paths, includes
// dot-named APKs (as install accepts them), pages at AppInstallMaxListed and
// tells empty from unavailable.
func TestAppInstallStatusListsAPKs(t *testing.T) {
	f := newAppFixture(t)
	if st := appStatus(t, f.a, ops.AppInstallStatusArgs{}); st.FilesState != ops.AppFilesEmpty || len(st.Files) != 0 {
		t.Fatalf("empty folder = %+v", st)
	}
	for _, n := range []string{"b.apk", "A.APK", ".hidden.apk", "notes.txt", proto.StagingPrefix + "t-1"} {
		f.apk(t, n, []byte("x"))
	}
	f.apk(t, "sub/inner.apk", []byte("xy"))
	if err := os.Mkdir(filepath.Join(f.files, "d.apk"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.files, "b.apk"), filepath.Join(f.files, "l.apk")); err != nil {
		t.Fatal(err)
	}
	writeAppStatus(t, f.a, appInstallAppState{Ready: true})
	st := appStatus(t, f.a, ops.AppInstallStatusArgs{})
	if !st.Ready || st.FilesState != ops.AppFilesOK || st.Limits == nil || st.Limits.MaxPathBytes != ops.AppInstallMaxPath {
		t.Fatalf("status = %+v", st)
	}
	var names []string
	for _, x := range st.Files {
		names = append(names, x.Path)
	}
	if strings.Join(names, ",") != ".hidden.apk,A.APK,b.apk" || strings.Join(st.Dirs, ",") != "d.apk,sub" || st.NextCursor != "" {
		t.Fatalf("files = %v, dirs = %v, next = %q", names, st.Dirs, st.NextCursor)
	}
	sub := appStatus(t, f.a, ops.AppInstallStatusArgs{Dir: "sub"})
	if len(sub.Files) != 1 || sub.Files[0].Path != "sub/inner.apk" || sub.Files[0].Size != 2 || sub.Dir != "sub" {
		t.Fatalf("sub = %+v", sub)
	}
	if missing := appStatus(t, f.a, ops.AppInstallStatusArgs{Dir: "nope"}); missing.FilesState != ops.AppFilesUnavailable || missing.FilesReason == "" {
		t.Fatalf("missing folder = %+v", missing)
	}
	// 201 files: two pages, nothing lost or repeated.
	many := newAppFixture(t)
	for i := range ops.AppInstallMaxListed + 1 {
		many.apk(t, fmt.Sprintf("app-%03d.apk", i), []byte("x"))
	}
	p1 := appStatus(t, many.a, ops.AppInstallStatusArgs{})
	p2 := appStatus(t, many.a, ops.AppInstallStatusArgs{Cursor: p1.NextCursor})
	if len(p1.Files) != ops.AppInstallMaxListed || p1.NextCursor != "app-199.apk" || len(p2.Files) != 1 ||
		p2.Files[0].Path != "app-200.apk" || p2.NextCursor != "" {
		t.Fatalf("pages: %d (next %q), %d %+v", len(p1.Files), p1.NextCursor, len(p2.Files), p2.Files)
	}
	// A failed files probe: unavailable with the probe's reason.
	f.a.unavailable = "this system offers no safe way to confine file transfers"
	if st := appStatus(t, f.a, ops.AppInstallStatusArgs{}); st.FilesState != ops.AppFilesUnavailable || !strings.Contains(st.FilesReason, "confine") {
		t.Fatalf("probe failed = %+v", st)
	}
}

// AND-06: A waits for a confirmation on the device; B, submitted at once,
// and C, submitted after the hand-off deadline (the old 60-second take
// timeout), are installed meanwhile; A keeps its id and state.
func TestAppInstallWaitingJobDoesNotHoldTheQueue(t *testing.T) {
	f := newAppFixture(t)
	f.a.handoff = 150 * time.Millisecond
	f.run(t)
	f.apk(t, "a.apk", []byte("apk A"))
	f.apk(t, "b.apk", []byte("apk B"))
	f.apk(t, "c.apk", []byte("apk C"))
	startFakeApp(t, f.a, func(it appHandoffItem, _ *appInstallAppAttempt) *appInstallAppAttempt {
		if it.RelPath == "a.apk" {
			return &appInstallAppAttempt{State: appStateConfirmation, Package: "org.example.a"}
		}
		return &appInstallAppAttempt{State: appStateInstalled, Package: "org.example." + strings.TrimSuffix(it.RelPath, ".apk")}
	})
	ra, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "a.apk", ops.AppInstallIntentInstall))
	if err != nil || ra.Phase != ops.AppJobWaitingForAndroid || ra.Deadline == "" {
		t.Fatalf("A = %+v, %v", ra, err)
	}
	rb, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "b.apk", ops.AppInstallIntentInstall))
	if err != nil || rb.Phase != ops.AppJobInstalled || rb.JobID == ra.JobID {
		t.Fatalf("B at once = %+v, %v", rb, err)
	}
	time.Sleep(3 * f.a.handoff)
	rc, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "c.apk", ops.AppInstallIntentInstall))
	if err != nil || rc.Phase != ops.AppJobInstalled {
		t.Fatalf("C later = %+v, %v", rc, err)
	}
	st := appStatus(t, f.a, ops.AppInstallStatusArgs{ID: ra.JobID})
	if st.Job == nil || st.Job.Phase != ops.AppJobWaitingForAndroid || st.Job.Package != "org.example.a" {
		t.Fatalf("A after B and C = %+v", st.Job)
	}
	h, _ := f.a.readHandoff()
	if len(h.Jobs) != 1 || h.Jobs[0].ID != ra.JobID {
		t.Fatalf("hand-off = %+v", h.Jobs)
	}
	if len(st.Jobs) != 3 || st.Jobs[0].JobID != ra.JobID {
		t.Fatalf("jobs = %+v", st.Jobs)
	}
}

// AND-06: a transport retry (same submission id, same bytes) answers with the
// first job; changed bytes under the same submission id are a new job.
func TestAppInstallDeduplicatesASubmission(t *testing.T) {
	f := newAppFixture(t)
	f.run(t)
	f.apk(t, "x.apk", []byte("apk one"))
	startFakeApp(t, f.a, answer(appStateInstalled, ""))
	args := ops.AppInstallArgsFor("", "x.apk", ops.AppInstallIntentInstall)
	args.SubmissionID = "sub-1"
	r1, err := callAppInstall(t, f.a, args)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := callAppInstall(t, f.a, args)
	if err != nil || r2.JobID != r1.JobID || r2.Phase != ops.AppJobInstalled {
		t.Fatalf("retry = %+v (first %s), %v", r2, r1.JobID, err)
	}
	f.apk(t, "x.apk", []byte("apk two"))
	r3, err := callAppInstall(t, f.a, args)
	if err != nil || r3.JobID == r1.JobID {
		t.Fatalf("changed bytes = %+v, %v", r3, err)
	}
	waitJob(t, f, r3.JobID, func(j store.AppJob) bool { return j.Staged == "" })
	if entries, _ := os.ReadDir(filepath.Join(f.a.dir, appInstallStageDir)); len(entries) != 0 {
		t.Fatalf("staged copies left: %v", entries)
	}
}

// AND-06/AND-19: cancel ends a queued job at once, withdraws a waiting one
// from the app (only that one), and reports a late success accurately.
func TestAppInstallCancel(t *testing.T) {
	f := newAppFixture(t)
	f.run(t)
	for _, n := range []string{"a.apk", "b.apk", "c.apk"} {
		f.apk(t, n, []byte(n))
	}
	startFakeApp(t, f.a, func(it appHandoffItem, _ *appInstallAppAttempt) *appInstallAppAttempt {
		switch {
		case it.Cancel && it.RelPath == "c.apk":
			// Android committed it before the withdrawal.
			return &appInstallAppAttempt{State: appStateInstalled, Package: "org.example.c"}
		case it.Cancel:
			return &appInstallAppAttempt{State: appStateCancelled, Reason: "the session was abandoned"}
		}
		return &appInstallAppAttempt{State: appStateConfirmation, Package: "org.example." + strings.TrimSuffix(it.RelPath, ".apk")}
	})
	ra, _ := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "a.apk", ops.AppInstallIntentInstall))
	rb, _ := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "b.apk", ops.AppInstallIntentInstall))
	if ra.Phase != ops.AppJobWaitingForAndroid || rb.Phase != ops.AppJobWaitingForAndroid {
		t.Fatalf("A = %+v, B = %+v", ra, rb)
	}
	if got := cancelApp(t, f.a, ra.JobID); got.Phase != ops.AppJobCancelled || got.JobID != ra.JobID {
		t.Fatalf("cancel A = %+v", got)
	}
	if st := appStatus(t, f.a, ops.AppInstallStatusArgs{ID: rb.JobID}); st.Job.Phase != ops.AppJobWaitingForAndroid {
		t.Fatalf("B after cancelling A = %+v", st.Job)
	}
	// A cancelled job does not come back to life; cancelling it again
	// changes nothing.
	if got := cancelApp(t, f.a, ra.JobID); got.Phase != ops.AppJobCancelled {
		t.Fatalf("cancel A again = %+v", got)
	}
	// Late success: the commit won the race.
	rc, _ := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "c.apk", ops.AppInstallIntentInstall))
	if got := cancelApp(t, f.a, rc.JobID); got.Phase != ops.AppJobInstalled {
		t.Fatalf("cancel C = %+v", got)
	}
	// A queued job that never reached the app ends at once.
	q := newAppFixture(t)
	q.apk(t, "q.apk", []byte("q"))
	writeAppStatus(t, q.a, appInstallAppState{Ready: true})
	q.a.wait = 10 * time.Millisecond
	rq, _ := callAppInstall(t, q.a, ops.AppInstallArgsFor("", "q.apk", ops.AppInstallIntentInstall))
	if got := cancelApp(t, q.a, rq.JobID); got.Phase != ops.AppJobCancelled || got.ReasonCode != ops.AppReasonCancelled {
		t.Fatalf("cancel queued = %+v", got)
	}
	if _, err := q.a.handleCancel(context.Background(), appRequest(ops.OpAppInstallCancel, ops.AppInstallCancelArgs{ID: "nope"})); err == nil {
		t.Fatal("an unknown job was cancelled")
	} else if ae, ok := AsAPIError(err); !ok || ae.Code != proto.CodeNotFound {
		t.Fatalf("unknown job: %v", err)
	}
}

// AND-06: an unanswered confirmation expires at its deadline; an install
// Android committed after the expiry is a late success.
func TestAppInstallConfirmationExpires(t *testing.T) {
	f := newAppFixture(t)
	f.a.confirm = 100 * time.Millisecond
	f.a.wait = 10 * time.Millisecond
	f.apk(t, "a.apk", []byte("a"))
	writeAppStatus(t, f.a, appInstallAppState{Ready: true})
	ra, _ := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "a.apk", ops.AppInstallIntentInstall))
	dispatched(t, f, ra.JobID)
	writeAppStatus(t, f.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: ra.JobID, Generation: 1, State: appStateConfirmation}}})
	f.a.tick(context.Background())
	if j, _, _ := f.st.AppJob(context.Background(), ra.JobID); j.Phase != ops.AppJobWaitingForAndroid || j.Deadline.IsZero() {
		t.Fatalf("waiting = %+v", j)
	}
	time.Sleep(150 * time.Millisecond)
	f.a.tick(context.Background())
	j, _, _ := f.st.AppJob(context.Background(), ra.JobID)
	if j.Phase != ops.AppJobExpired || j.ReasonCode != ops.AppReasonConfirmExpired {
		t.Fatalf("expired = %+v", j)
	}
	if h, _ := f.a.readHandoff(); len(h.Jobs) != 0 {
		t.Fatalf("an expired job stays in the hand-off: %+v", h.Jobs)
	}
	// The app reports the commit after the expiry.
	writeAppStatus(t, f.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: ra.JobID, Generation: 1, State: appStateInstalled, Package: "org.example.app"}}})
	f.a.tick(context.Background())
	if j, _, _ = f.st.AppJob(context.Background(), ra.JobID); j.Phase != ops.AppJobInstalled || j.ReasonCode != ops.AppReasonLateSuccess {
		t.Fatalf("late success = %+v", j)
	}
}

// AND-06: jobs survive a Worker restart (the store and the staged copies):
// a queued job is dispatched by the new process, a finished one is still
// reported by its id, and a stale report of an older generation is not
// applied to the new hand-off.
func TestAppInstallJobsSurviveARestart(t *testing.T) {
	f := newAppFixture(t)
	f.apk(t, "a.apk", []byte("a"))
	writeAppStatus(t, f.a, appInstallAppState{Ready: true})
	f.a.wait = 10 * time.Millisecond
	ra, _ := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "a.apk", ops.AppInstallIntentInstall))
	if ra.Phase != ops.AppJobQueued {
		t.Fatalf("A = %+v", ra)
	}
	writeAppStatus(t, f.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: ra.JobID, Generation: 0, State: appStateFailed}}})
	f.a = f.installer() // the restart
	dispatched(t, f, ra.JobID)
	f.a.tick(context.Background())
	if j, _, _ := f.st.AppJob(context.Background(), ra.JobID); j.Phase != ops.AppJobQueued || j.Generation != 1 {
		t.Fatalf("a stale report was applied: %+v", j)
	}
	f.run(t)
	startFakeApp(t, f.a, answer(appStateInstalled, ""))
	j := waitJob(t, f, ra.JobID, func(j store.AppJob) bool { return !j.Finished.IsZero() })
	if j.Phase != ops.AppJobInstalled || j.Generation != 1 {
		t.Fatalf("A after the restart = %+v", j)
	}
	g := f.installer()
	if st := appStatus(t, g, ops.AppInstallStatusArgs{ID: ra.JobID}); st.Job == nil || st.Job.Phase != ops.AppJobInstalled {
		t.Fatalf("status after a second restart = %+v", st.Job)
	}
	if _, err := g.handleStatus(context.Background(), appRequest(ops.OpAppInstallStatus, ops.AppInstallStatusArgs{ID: "missing"})); err == nil {
		t.Fatal("an unknown id was found")
	} else if ae, ok := AsAPIError(err); !ok || ae.Code != proto.CodeNotFound {
		t.Fatalf("unknown id: %v", err)
	}
}

// AND-06: a job whose staged copy is gone ends with that reason instead of
// reaching the app; a job the app stops reporting is interrupted.
func TestAppInstallMissingBytesAndLostJobs(t *testing.T) {
	f := newAppFixture(t)
	f.apk(t, "a.apk", []byte("a"))
	writeAppStatus(t, f.a, appInstallAppState{Ready: true})
	f.a.wait = 10 * time.Millisecond
	ra, _ := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "a.apk", ops.AppInstallIntentInstall))
	if err := os.Remove(f.a.stagePath(ra.JobID)); err != nil {
		t.Fatal(err)
	}
	f.a.tick(context.Background())
	if j, _, _ := f.st.AppJob(context.Background(), ra.JobID); j.Phase != ops.AppJobInterrupted || j.ReasonCode != ops.AppReasonStagedMissing {
		t.Fatalf("missing bytes = %+v", j)
	}
	// Taken, then no longer reported by the app.
	f.a.handoff = 50 * time.Millisecond
	f.apk(t, "b.apk", []byte("b"))
	rb, _ := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "b.apk", ops.AppInstallIntentInstall))
	writeAppStatus(t, f.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: rb.JobID, Generation: 1, State: appStateInstalling}}})
	dispatched(t, f, rb.JobID)
	f.a.tick(context.Background())
	writeAppStatus(t, f.a, appInstallAppState{Ready: true})
	time.Sleep(80 * time.Millisecond)
	f.a.tick(context.Background())
	if j, _, _ := f.st.AppJob(context.Background(), rb.JobID); j.Phase != ops.AppJobInterrupted {
		t.Fatalf("lost job = %+v", j)
	}
}

// AND-06: a full queue refuses as busy (bounded storage).
func TestAppInstallBusy(t *testing.T) {
	f := newAppFixture(t)
	f.apk(t, "x.apk", []byte("x"))
	writeAppStatus(t, f.a, appInstallAppState{Ready: true})
	f.a.wait = time.Millisecond
	for i := range ops.AppInstallMaxActiveJobs {
		if r, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "x.apk", ops.AppInstallIntentInstall)); err != nil || r.Phase != ops.AppJobQueued {
			t.Fatalf("job %d = %+v, %v", i, r, err)
		}
	}
	r, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "x.apk", ops.AppInstallIntentInstall))
	if err != nil || r.Outcome != ops.AppInstallRefused || r.ReasonCode != ops.AppReasonBusy || r.JobID != "" {
		t.Fatalf("busy = %+v, %v", r, err)
	}
}

// AND-06: the v1 handover is imported once: the app's history becomes
// finished jobs, a v1 request that still waited is queued again when its
// file has the same bytes, else interrupted; the v1 files go.
func TestAppInstallImportsTheV1HandoverOnce(t *testing.T) {
	f := newAppFixture(t)
	body := []byte("waiting apk")
	f.apk(t, "w.apk", body)
	sum := sha256.Sum256(body)
	if err := os.MkdirAll(f.a.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	req, _ := json.Marshal(appInstallRequest{Schema: 1, ID: "v1waiting", Path: filepath.Join(f.files, "w.apk"), RelPath: "w.apk",
		SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body)), AllowNew: true, CreatedAt: time.Now().Add(-time.Minute)})
	if err := os.WriteFile(filepath.Join(f.a.dir, appInstallRequestFile), req, 0o600); err != nil {
		t.Fatal(err)
	}
	hist := `{"at":"2026-01-02T03:04:05Z","id":"v1done","package":"org.example.old","version_code":3,"state":"installed","reason":""}` + "\n" +
		`{"at":"2026-01-02T03:05:05Z","id":"v1refused","package":"org.example.bad","state":"refused","reason":"signed with another key"}` + "\n"
	if err := os.WriteFile(filepath.Join(f.a.dir, appInstallHistoryFile), []byte(hist), 0o600); err != nil {
		t.Fatal(err)
	}
	writeAppStatus(t, f.a, appInstallAppState{Schema: 1, Ready: true, Attempt: &appInstallAppAttempt{ID: "v1waiting", State: appStateConfirmation}})
	st := appStatus(t, f.a, ops.AppInstallStatusArgs{ID: "v1waiting"})
	if st.Job == nil || st.Job.Phase != ops.AppJobQueued || st.Job.Intent != ops.AppInstallIntentReinstall || st.Job.ReasonCode != ops.AppReasonImported {
		t.Fatalf("v1 request = %+v", st.Job)
	}
	for id, phase := range map[string]string{"v1done": ops.AppJobInstalled, "v1refused": ops.AppJobBlocked} {
		j, ok, _ := f.st.AppJob(context.Background(), id)
		if !ok || j.Phase != phase || j.Finished.IsZero() {
			t.Fatalf("%s = %+v", id, j)
		}
	}
	for _, n := range []string{appInstallRequestFile, appInstallHistoryFile} {
		if _, err := os.Stat(filepath.Join(f.a.dir, n)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s is still there: %v", n, err)
		}
	}
	// Once: a v1 file written again later is not imported by a restart.
	if err := os.WriteFile(filepath.Join(f.a.dir, appInstallRequestFile), req, 0o600); err != nil {
		t.Fatal(err)
	}
	f.a = f.installer()
	f.a.tick(context.Background())
	if _, err := os.Stat(filepath.Join(f.a.dir, appInstallRequestFile)); err != nil {
		t.Fatal("the v1 file was imported a second time")
	}
	// A v1 request whose file changed is interrupted with its reason.
	g := newAppFixture(t)
	g.apk(t, "w.apk", []byte("other bytes"))
	_ = os.MkdirAll(g.a.dir, 0o700)
	_ = os.WriteFile(filepath.Join(g.a.dir, appInstallRequestFile), req, 0o600)
	if st := appStatus(t, g.a, ops.AppInstallStatusArgs{ID: "v1waiting"}); st.Job == nil || st.Job.Phase != ops.AppJobInterrupted ||
		st.Job.ReasonCode != ops.AppReasonStagedMissing {
		t.Fatalf("changed v1 file = %+v", st.Job)
	}
}

func TestAppInstallFeatureOnlyWhenAttached(t *testing.T) {
	e := &Executor{handlers: map[string]Handler{}}
	for _, f := range e.Features() {
		if f == proto.FeatureAppInstallV1 || f == proto.FeatureAppInstallJobsV1 || f == proto.FeatureManagedUpdateIdleV1 {
			t.Fatal("app install announced without the Android app")
		}
	}
	e.AttachAppInstall(t.TempDir(), t.TempDir(), nil, nil, "")
	var v1, jobs, ctl, idle bool
	for _, f := range e.Features() {
		v1, jobs = v1 || f == proto.FeatureAppInstallV1, jobs || f == proto.FeatureAppInstallJobsV1
		ctl = ctl || f == proto.FeatureAndroidControllerV1
		idle = idle || f == proto.FeatureManagedUpdateIdleV1
	}
	if !v1 || !jobs || !ctl || !idle {
		t.Fatal("app install or managed update features missing")
	}
}

// AND-15 legacy contract: a request without intent keeps the v1 meaning of
// allow_new (absent: update only), the explicit install intent reaches the
// app as install, and the app's already_installed is its own outcome.
func TestAppInstallIntentReachesTheApp(t *testing.T) {
	for _, tc := range []struct {
		args     ops.AppInstallArgs
		intent   string
		allowNew bool
	}{
		{ops.AppInstallArgs{Path: "x.apk"}, ops.AppInstallIntentUpdateOnly, false},
		{ops.AppInstallArgs{Path: "x.apk", AllowNew: true}, ops.AppInstallIntentReinstall, true},
		{ops.AppInstallArgsFor("", "x.apk", ops.AppInstallIntentInstall), ops.AppInstallIntentInstall, true},
		{ops.AppInstallArgsFor("", "x.apk", ops.AppInstallIntentUpdateOnly), ops.AppInstallIntentUpdateOnly, false},
	} {
		f := newAppFixture(t)
		f.run(t)
		f.apk(t, "x.apk", []byte("apk"))
		fa := startFakeApp(t, f.a, answer(appStateAlreadyInstalled, "same version"))
		res, err := callAppInstall(t, f.a, tc.args)
		if err != nil {
			t.Fatal(err)
		}
		if res.Outcome != ops.AppInstallAlreadyInstalled || res.Intent != tc.intent {
			t.Fatalf("%+v: result = %+v", tc.args, res)
		}
		if it, _ := fa.item(res.JobID); it.Intent != tc.intent || it.AllowNew != tc.allowNew {
			t.Fatalf("%+v: hand-off = %+v", tc.args, it)
		}
	}
}

// queuedJob submits an install whose call returns while the job still waits
// in the queue (no dispatcher runs during the call).
func queuedJob(t *testing.T, f *appFixture, name string) ops.AppInstallResult {
	t.Helper()
	f.apk(t, name, []byte("apk "+name))
	writeAppStatus(t, f.a, appInstallAppState{Ready: true})
	f.a.wait = 5 * time.Millisecond
	args := ops.AppInstallArgsFor("", name, ops.AppInstallIntentInstall)
	args.SubmissionID = "sub-" + strings.TrimSuffix(name, ".apk")
	r, err := callAppInstall(t, f.a, args)
	if err != nil || r.Phase != ops.AppJobQueued {
		t.Fatalf("queued job = %+v, %v", r, err)
	}
	return r
}

// D3 (Codex verdict 2): a job dispatched while its request is answered
// stands on that decision; one that waited past its answer is re-decided by
// the Hub (actor, grant, enrollment, job, digest) before the hand-off, and a
// refusal ends it with the Hub's specific reason, never reaching the app.
func TestAppInstallRecheckAuthorityBeforeDispatch(t *testing.T) {
	f := newAppFixture(t)
	f.run(t)
	f.apk(t, "now.apk", []byte("now"))
	startFakeApp(t, f.a, answer(appStateInstalled, ""))
	if r, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "now.apk", ops.AppInstallIntentInstall)); err != nil || r.Phase != ops.AppJobInstalled {
		t.Fatalf("in-call job = %+v, %v", r, err)
	}
	if n, _ := f.hub.counts(); n != 0 {
		t.Fatalf("a job dispatched within its request asked the Hub %d times", n)
	}

	g := newAppFixture(t)
	g.hub.set(func(h *fakeAppHub) {
		h.decide = func(proto.AppJobArgs) proto.AppJobAnswer {
			return proto.AppJobAnswer{Code: proto.AppJobRevoked, Reason: "the grant that allowed the install was revoked or changed"}
		}
	})
	r := queuedJob(t, g, "late.apk")
	j := waitTicks(t, g, r.JobID, func(j store.AppJob) bool { return !j.Finished.IsZero() })
	if j.Phase != ops.AppJobBlocked || j.ReasonCode != proto.AppJobRevoked || !strings.Contains(j.Reason, "revoked") || !j.Dispatched.IsZero() {
		t.Fatalf("refused job = %+v", j)
	}
	if h, _ := g.a.readHandoff(); len(h.Jobs) != 0 {
		t.Fatalf("a refused job reached the app: %+v", h.Jobs)
	}
	if n, _ := g.hub.counts(); n != 1 || g.hub.lastAuthorize().SHA256 != r.SHA256 || g.hub.lastAuthorize().SubmissionID != "sub-late" ||
		g.hub.lastAuthorize().Purpose != proto.AppJobForDispatch {
		t.Fatalf("authorize calls = %+v", g.hub.authorize)
	}
}

// D3: without a Hub that can decide (offline, older Hub) a waiting job is
// not dispatched; it starts once the Hub confirms. Bytes that no longer
// match the digest end the job before the Hub is asked.
func TestAppInstallWaitsForTheHubAndReverifiesBytes(t *testing.T) {
	f := newAppFixture(t)
	f.hub.set(func(h *fakeAppHub) { h.up = false })
	r := queuedJob(t, f, "a.apk")
	f.a.tick(context.Background())
	f.a.tick(context.Background())
	j, _, _ := f.st.AppJob(context.Background(), r.JobID)
	if !j.Dispatched.IsZero() || j.ReasonCode != ops.AppReasonAuthorityUnconfirmed {
		t.Fatalf("offline = %+v", j)
	}
	f.hub.set(func(h *fakeAppHub) { h.up = true })
	dispatched(t, f, r.JobID)

	g := newAppFixture(t)
	r = queuedJob(t, g, "b.apk")
	if err := os.WriteFile(g.a.stagePath(r.JobID), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	j = waitTicks(t, g, r.JobID, func(j store.AppJob) bool { return !j.Finished.IsZero() })
	if j.Phase != ops.AppJobInterrupted || j.ReasonCode != ops.AppReasonStagedMissing {
		t.Fatalf("tampered = %+v", j)
	}
	if n, _ := g.hub.counts(); n != 0 {
		t.Fatal("the Hub was asked about bytes that do not match")
	}
}

// D3: a recreation of a lost Android session waits for the app's confirmed
// inactivity (recreate_requested), the Hub's renewed authority and the
// digest; it gets exactly one replacement generation that keeps the
// original deadline; a second request ends the job, and a refusal blocks it.
func TestAppInstallRecreateNeedsAuthority(t *testing.T) {
	f := newAppFixture(t)
	f.a.confirm = time.Hour
	r := queuedJob(t, f, "a.apk")
	dispatched(t, f, r.JobID)
	writeAppStatus(t, f.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: r.JobID, Generation: 1, State: appStateConfirmation}}})
	f.a.tick(context.Background())
	before, _, _ := f.st.AppJob(context.Background(), r.JobID)
	if before.Deadline.IsZero() {
		t.Fatalf("waiting = %+v", before)
	}
	writeAppStatus(t, f.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: r.JobID, Generation: 1, State: appStateRecreate}}})
	j := waitTicks(t, f, r.JobID, func(j store.AppJob) bool { return j.Generation == 2 })
	if !j.Replaced || j.AuthorizedGen != 2 || j.Taken || !j.Deadline.Equal(before.Deadline) || j.ReasonCode != ops.AppReasonRecreated {
		t.Fatalf("recreated = %+v (deadline before %v)", j, before.Deadline)
	}
	// The replacement generation is stored by the background re-decision;
	// the hand-off file is written by the next tick.
	f.a.tick(context.Background())
	if h, _ := f.a.readHandoff(); len(h.Jobs) != 1 || h.Jobs[0].Generation != 2 {
		t.Fatalf("hand-off = %+v", h.Jobs)
	}
	if f.hub.lastAuthorize().Purpose != proto.AppJobForRecreate {
		t.Fatalf("authorize = %+v", f.hub.authorize)
	}
	// The new generation waits for the device again, with the old deadline.
	writeAppStatus(t, f.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: r.JobID, Generation: 2, State: appStateConfirmation}}})
	f.a.tick(context.Background())
	if j, _, _ = f.st.AppJob(context.Background(), r.JobID); !j.Deadline.Equal(before.Deadline) {
		t.Fatalf("the deadline moved: %v -> %v", before.Deadline, j.Deadline)
	}
	// A second recreation is not granted.
	writeAppStatus(t, f.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: r.JobID, Generation: 2, State: appStateRecreate}}})
	f.a.tick(context.Background())
	if j, _, _ = f.st.AppJob(context.Background(), r.JobID); j.Phase != ops.AppJobInterrupted || j.Generation != 2 {
		t.Fatalf("second recreation = %+v", j)
	}

	g := newAppFixture(t)
	r = queuedJob(t, g, "b.apk")
	dispatched(t, g, r.JobID)
	g.hub.set(func(h *fakeAppHub) {
		h.decide = func(proto.AppJobArgs) proto.AppJobAnswer {
			return proto.AppJobAnswer{Code: proto.AppJobEnrollmentChanged}
		}
	})
	writeAppStatus(t, g.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: r.JobID, Generation: 1, State: appStateRecreate}}})
	j = waitTicks(t, g, r.JobID, func(j store.AppJob) bool { return !j.Finished.IsZero() })
	if j.Phase != ops.AppJobBlocked || j.ReasonCode != proto.AppJobEnrollmentChanged || j.Generation != 1 {
		t.Fatalf("refused recreation = %+v", j)
	}
}

// D4: every final outcome is delivered to the Hub by its job and revision
// until acknowledged, again after a failed delivery and after a restart; a
// late success is a second revision.
func TestAppInstallDeliversOutcomesUntilAcknowledged(t *testing.T) {
	f := newAppFixture(t)
	f.hub.set(func(h *fakeAppHub) { h.fail = true })
	f.a.confirm = 50 * time.Millisecond
	r := queuedJob(t, f, "a.apk")
	dispatched(t, f, r.JobID)
	writeAppStatus(t, f.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: r.JobID, Generation: 1, State: appStateConfirmation}}})
	f.a.tick(context.Background())
	time.Sleep(80 * time.Millisecond)
	j := waitTicks(t, f, r.JobID, func(j store.AppJob) bool { return !j.Finished.IsZero() })
	if j.Phase != ops.AppJobExpired || j.ResultRev != 1 || j.ReportedRev != 0 {
		t.Fatalf("expired, not delivered = %+v", j)
	}
	// The Hub takes it again (a reconnect, a restart of the Worker). The old
	// installer's failed delivery ends first: one process runs one installer.
	for deadline := time.Now().Add(5 * time.Second); f.a.delivering.Load(); {
		if time.Now().After(deadline) {
			t.Fatal("the failed delivery did not end")
		}
		time.Sleep(time.Millisecond)
	}
	f.hub.set(func(h *fakeAppHub) { h.fail = false })
	f.a = f.installer()
	j = waitTicks(t, f, r.JobID, func(j store.AppJob) bool { return j.ReportedRev == 1 })
	// The late success is the second revision.
	writeAppStatus(t, f.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: r.JobID, Generation: 1, State: appStateInstalled}}})
	j = waitTicks(t, f, r.JobID, func(j store.AppJob) bool { return j.ReportedRev == 2 })
	if j.Phase != ops.AppJobInstalled || j.ResultRev != 2 {
		t.Fatalf("late success = %+v", j)
	}
	f.hub.mu.Lock()
	defer f.hub.mu.Unlock()
	if len(f.hub.results) != 2 || f.hub.results[0].Revision != 1 || f.hub.results[1].Revision != 2 ||
		f.hub.results[0].SubmissionID != "sub-a" || f.hub.results[1].JobID != r.JobID {
		t.Fatalf("results = %+v", f.hub.results)
	}
	var res ops.AppInstallResult
	if json.Unmarshal(f.hub.results[1].Result, &res) != nil || res.Phase != ops.AppJobInstalled || res.ReasonCode != ops.AppReasonLateSuccess {
		t.Fatalf("delivered result = %s", f.hub.results[1].Result)
	}
}

// D6: the limits count the peak copies on the file system (three for an APK
// in the folder, four with its upload), the transfer reserve and what the
// unfinished jobs still need. The verdict's example: a 128 MiB APK with 360
// MiB free does not fit.
func TestAppInstallSpaceAccounting(t *testing.T) {
	f := newAppFixture(t)
	writeAppStatus(t, f.a, appInstallAppState{Ready: true})
	const mib = 1 << 20
	// A file system so small that the reserve is its 1 GiB floor.
	f.a.free = func() (int64, int64, bool) { return proto.MinFreeBytes + 360*mib, 2 << 30, true }
	lim := f.a.limits(nil)
	if lim.MaxInstallBytes != 120*mib || lim.MaxUploadBytes != 90*mib {
		t.Fatalf("limits = %+v", lim)
	}
	fh, err := os.Create(filepath.Join(f.files, "big.apk"))
	if err != nil {
		t.Fatal(err)
	}
	_ = fh.Truncate(128 * mib)
	_ = fh.Close()
	res, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "big.apk", ops.AppInstallIntentInstall))
	if err != nil || res.ReasonCode != ops.AppReasonDiskSpace {
		t.Fatalf("128 MiB with 360 MiB free = %+v, %v", res, err)
	}
	// An unfinished job's remaining copies count before a new one.
	f.a.wait = time.Millisecond
	f.apk(t, "small.apk", make([]byte, 30*mib))
	if r, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "small.apk", ops.AppInstallIntentInstall)); err != nil || r.Phase != ops.AppJobQueued {
		t.Fatalf("small = %+v, %v", r, err)
	}
	if lim := f.a.limits(nil); lim.MaxInstallBytes != (360-60)*mib/3 {
		t.Fatalf("limits with a queued job = %+v", lim)
	}
}

// waitTicks ticks by hand until ok holds for job id.
func waitTicks(t *testing.T, f *appFixture, id string, ok func(store.AppJob) bool) store.AppJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.a.tick(context.Background())
		if j, found, _ := f.st.AppJob(context.Background(), id); found && ok(j) {
			return j
		}
		if time.Now().After(deadline) {
			j, _, _ := f.st.AppJob(context.Background(), id)
			t.Fatalf("job %s = %+v", id, j)
		}
		time.Sleep(3 * time.Millisecond)
	}
}

// Gate A finding 5: a job that waits behind another one while its own
// request is still answered is re-decided by the Hub before its hand-off;
// a job handed over right after its admission is not.
func TestAppInstallQueuedJobIsReDecidedDuringItsRequest(t *testing.T) {
	f := newAppFixture(t)
	f.run(t)
	f.hub.set(func(h *fakeAppHub) {
		h.decide = func(proto.AppJobArgs) proto.AppJobAnswer {
			return proto.AppJobAnswer{Code: proto.AppJobRevoked, Reason: "the grant was revoked"}
		}
	})
	var release atomic.Bool
	startFakeApp(t, f.a, func(it appHandoffItem, _ *appInstallAppAttempt) *appInstallAppAttempt {
		if it.RelPath == "a.apk" && !release.Load() {
			return &appInstallAppAttempt{State: appStateInstalling, Package: "org.example.a"}
		}
		return &appInstallAppAttempt{State: appStateInstalled, Package: "org.example." + strings.TrimSuffix(it.RelPath, ".apk")}
	})
	f.apk(t, "a.apk", []byte("a"))
	f.apk(t, "b.apk", []byte("b"))
	f.a.wait = 20 * time.Millisecond
	ra, _ := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "a.apk", ops.AppInstallIntentInstall))
	waitJob(t, f, ra.JobID, func(j store.AppJob) bool { return j.Phase == ops.AppJobInstalling })
	// B is queued behind A while its request stays open; A ends only once B
	// is queued, however fast or slow the machine is.
	f.a.wait = 30 * time.Second
	go func() {
		for {
			if jobs, _ := f.st.ActiveAppJobs(context.Background()); len(jobs) == 2 {
				release.Store(true)
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()
	rb, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "b.apk", ops.AppInstallIntentInstall))
	if err != nil || rb.Phase != ops.AppJobBlocked || rb.ReasonCode != proto.AppJobRevoked {
		t.Fatalf("B behind A = %+v, %v", rb, err)
	}
	if n, _ := f.hub.counts(); n != 1 {
		t.Fatalf("authorize calls = %d, want 1 (B only)", n)
	}
	if j := waitJob(t, f, ra.JobID, func(j store.AppJob) bool { return !j.Finished.IsZero() }); j.Phase != ops.AppJobInstalled {
		t.Fatalf("A = %+v", j)
	}
}

// Gate A finding 23: A waits for a confirmation, the app holds B (A's
// package) back; an independent C still reaches Android and installs.
func TestAppInstallPackageWaitDoesNotBlockOthers(t *testing.T) {
	f := newAppFixture(t)
	f.run(t)
	startFakeApp(t, f.a, func(it appHandoffItem, _ *appInstallAppAttempt) *appInstallAppAttempt {
		switch it.RelPath {
		case "a.apk":
			return &appInstallAppAttempt{State: appStateConfirmation, Package: "org.example.shared"}
		case "b.apk":
			return &appInstallAppAttempt{State: appStateQueued, ReasonCode: ops.AppReasonWaitingForPackage, Package: "org.example.shared"}
		}
		return &appInstallAppAttempt{State: appStateInstalled, Package: "org.example.c"}
	})
	for _, n := range []string{"a.apk", "b.apk", "c.apk"} {
		f.apk(t, n, []byte(n))
	}
	f.a.wait = 300 * time.Millisecond
	ra, _ := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "a.apk", ops.AppInstallIntentInstall))
	rb, _ := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "b.apk", ops.AppInstallIntentInstall))
	if ra.Phase != ops.AppJobWaitingForAndroid || rb.Phase != ops.AppJobQueued {
		t.Fatalf("A = %+v, B = %+v", ra, rb)
	}
	waitJob(t, f, rb.JobID, func(j store.AppJob) bool { return waitsForPackage(j) })
	f.a.wait = 3 * time.Second
	rc, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "c.apk", ops.AppInstallIntentInstall))
	if err != nil || rc.Phase != ops.AppJobInstalled {
		t.Fatalf("C = %+v, %v", rc, err)
	}
}

// Gate A finding 6: a recreation requested while no Hub is connected (the
// Worker starting after a package replacement, an outage) stays pending and
// goes on once the Hub confirms; a connected Hub that cannot re-decide ends
// it; the original deadline still ends a pending one.
func TestAppInstallRecreationWaitsForTheHub(t *testing.T) {
	setup := func(t *testing.T) (*appFixture, ops.AppInstallResult) {
		f := newAppFixture(t)
		f.a.confirm = time.Hour
		r := queuedJob(t, f, "a.apk")
		dispatched(t, f, r.JobID)
		writeAppStatus(t, f.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: r.JobID, Generation: 1, State: appStateConfirmation}}})
		f.a.tick(context.Background())
		return f, r
	}
	f, r := setup(t)
	f.hub.set(func(h *fakeAppHub) { h.up = false })
	f.a = f.installer() // the restart after the package replacement
	writeAppStatus(t, f.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: r.JobID, Generation: 1, State: appStateRecreate}}})
	for range 3 {
		f.a.tick(context.Background())
	}
	j, _, _ := f.st.AppJob(context.Background(), r.JobID)
	if !j.Finished.IsZero() || j.Generation != 1 || j.Staged == "" {
		t.Fatalf("pending recreation without a Hub = %+v", j)
	}
	f.hub.set(func(h *fakeAppHub) { h.up = true })
	if j = waitTicks(t, f, r.JobID, func(j store.AppJob) bool { return j.Generation == 2 }); !j.Replaced {
		t.Fatalf("recreated = %+v", j)
	}

	g, r := setup(t)
	g.hub.set(func(h *fakeAppHub) { h.older = true })
	writeAppStatus(t, g.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: r.JobID, Generation: 1, State: appStateRecreate}}})
	g.a.tick(context.Background())
	if j, _, _ := g.st.AppJob(context.Background(), r.JobID); j.Phase != ops.AppJobInterrupted || j.ReasonCode != ops.AppReasonAuthorityUnconfirmed {
		t.Fatalf("older Hub = %+v", j)
	}

	h, r := setup(t)
	h.hub.set(func(x *fakeAppHub) { x.up = false })
	h.a.confirm = 0
	cur, _, _ := h.st.AppJob(context.Background(), r.JobID)
	cur.Deadline = time.Now().Add(-time.Second)
	_ = h.st.SaveAppJob(context.Background(), cur)
	writeAppStatus(t, h.a, appInstallAppState{Ready: true, Jobs: []appInstallAppAttempt{{ID: r.JobID, Generation: 1, State: appStateRecreate}}})
	h.a.tick(context.Background())
	if j, _, _ := h.st.AppJob(context.Background(), r.JobID); j.Phase != ops.AppJobExpired {
		t.Fatalf("pending past the deadline = %+v", j)
	}
}

// failingJobStore fails AddAppJob from its n-th call on.
type failingJobStore struct {
	AppJobStore
	mu    sync.Mutex
	calls int
	n     int
}

func (f *failingJobStore) AddAppJob(ctx context.Context, j store.AppJob) (store.AppJob, error) {
	f.mu.Lock()
	f.calls++
	fail := f.calls >= f.n
	f.mu.Unlock()
	if fail {
		return store.AppJob{}, errors.New("disk I/O error")
	}
	return f.AppJobStore.AddAppJob(ctx, j)
}

// Gate A finding 15: a store failure in the middle of the v1 import keeps
// the v1 files and writes no completion marker; the next call resumes and
// completes it without duplicates, and only then removes the sources.
func TestAppInstallImportResumesAfterAFailure(t *testing.T) {
	f := newAppFixture(t)
	body := []byte("waiting apk")
	f.apk(t, "w.apk", body)
	sum := sha256.Sum256(body)
	if err := os.MkdirAll(f.a.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	req, _ := json.Marshal(appInstallRequest{Schema: 1, ID: "v1waiting", Path: filepath.Join(f.files, "w.apk"), RelPath: "w.apk",
		SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body)), AllowNew: true})
	hist := `{"at":"2026-01-02T03:04:05Z","id":"v1done","package":"org.example.old","state":"installed"}` + "\n" +
		`{"at":"2026-01-02T03:05:05Z","id":"v1refused","package":"org.example.bad","state":"refused","reason":"signer"}` + "\n"
	for n, b := range map[string][]byte{appInstallRequestFile: req, appInstallHistoryFile: []byte(hist)} {
		if err := os.WriteFile(filepath.Join(f.a.dir, n), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	broken := &failingJobStore{AppJobStore: f.st, n: 2}
	f.a.st = broken
	appStatus(t, f.a, ops.AppInstallStatusArgs{})
	for _, n := range []string{appInstallRequestFile, appInstallHistoryFile} {
		if _, err := os.Stat(filepath.Join(f.a.dir, n)); err != nil {
			t.Fatalf("%s was removed although the import failed: %v", n, err)
		}
	}
	if _, err := os.Stat(filepath.Join(f.a.dir, appInstallImported)); err == nil {
		t.Fatal("the import was marked complete although it failed")
	}
	if _, ok, _ := f.st.AppJob(context.Background(), "v1done"); !ok {
		t.Fatal("the first record before the failure is missing")
	}
	// The store works again: the next call resumes.
	f.a.st = f.st
	st := appStatus(t, f.a, ops.AppInstallStatusArgs{ID: "v1waiting"})
	if st.Job == nil || st.Job.Phase != ops.AppJobQueued {
		t.Fatalf("v1 request after the resume = %+v", st.Job)
	}
	for _, id := range []string{"v1done", "v1refused"} {
		if _, ok, _ := f.st.AppJob(context.Background(), id); !ok {
			t.Fatalf("%s missing after the resume", id)
		}
	}
	for _, n := range []string{appInstallRequestFile, appInstallHistoryFile} {
		if _, err := os.Stat(filepath.Join(f.a.dir, n)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s is still there after a complete import: %v", n, err)
		}
	}
	if _, err := os.Stat(filepath.Join(f.a.dir, appInstallImported)); err != nil {
		t.Fatal("the complete import has no marker")
	}
}

// Release A re-check finding 1 and residual 05: a job queued behind no
// other one stands on its own request however long its staging or its
// hand-off takes; a caller without a submission id is correlated by the
// request frame's id.
func TestAppInstallAloneJobNeedsNoRecheckWhateverTheTime(t *testing.T) {
	f := newAppFixture(t)
	f.apk(t, "a.apk", []byte("a"))
	startFakeApp(t, f.a, answer(appStateInstalled, ""))
	f.a.wait = 30 * time.Second
	frame := ops.NewUUIDv7()
	done := make(chan ops.AppInstallResult, 1)
	go func() {
		rq := appRequest(ops.OpAppInstall, ops.AppInstallArgsFor("", "a.apk", ops.AppInstallIntentInstall))
		rq.FrameRequestID = frame
		res, err := f.a.handleInstall(context.Background(), rq)
		if err != nil {
			t.Error(err)
		}
		r, _ := res.(ops.AppInstallResult)
		done <- r
	}()
	// The dispatcher starts late (a slow staging or a busy machine), past
	// the two seconds a time threshold allowed.
	for {
		if jobs, _ := f.st.ActiveAppJobs(context.Background()); len(jobs) == 1 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(2500 * time.Millisecond)
	f.run(t)
	r := <-done
	if r.Phase != ops.AppJobInstalled {
		t.Fatalf("alone job = %+v", r)
	}
	if n, _ := f.hub.counts(); n != 0 {
		t.Fatalf("an alone job asked the Hub %d times", n)
	}
	if j, _, _ := f.st.AppJob(context.Background(), r.JobID); j.SubmissionID != ops.AppInstallFrameCorrelation(frame) {
		t.Fatalf("submission = %q", j.SubmissionID)
	}
}

// Release A re-check residual 06: the Hub connection is read once per
// decision; a compatible connection that comes up between two readings is
// never taken for an older Hub, so the recreation goes on.
func TestAppInstallRecreationReadsTheHubOnce(t *testing.T) {
	f := newAppFixture(t)
	f.a.confirm = time.Hour
	r := queuedJob(t, f, "a.apk")
	dispatched(t, f, r.JobID)
	j, _, _ := f.st.AppJob(context.Background(), r.JobID)
	// No connection at the first reading, a compatible one right after.
	f.hub.set(func(h *fakeAppHub) { h.welcomes = []bool{false, true} })
	f.a.mu.Lock()
	f.a.askAuthority(j, proto.AppJobForRecreate, time.Now())
	f.a.mu.Unlock()
	if j, _, _ = f.st.AppJob(context.Background(), r.JobID); !j.Finished.IsZero() {
		t.Fatalf("a connection that came up between two readings ended the recreation: %+v", j)
	}
}

// Release A re-check finding 5 and residual 15: a transient staging error
// (no space) keeps the v1 request for a later import instead of ending it;
// a resumed import of a stored job whose staged copy is gone stages it
// again from the v1 source.
func TestAppInstallImportStagingErrors(t *testing.T) {
	f := newAppFixture(t)
	body := []byte("waiting apk")
	f.apk(t, "w.apk", body)
	sum := sha256.Sum256(body)
	if err := os.MkdirAll(f.a.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	req, _ := json.Marshal(appInstallRequest{Schema: 1, ID: "v1waiting", RelPath: "w.apk", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body))})
	reqFile := filepath.Join(f.a.dir, appInstallRequestFile)
	if err := os.WriteFile(reqFile, req, 0o600); err != nil {
		t.Fatal(err)
	}
	// No space: transient.
	f.a.free = func() (int64, int64, bool) { return 1, 2 << 30, true }
	appStatus(t, f.a, ops.AppInstallStatusArgs{})
	if _, ok, _ := f.st.AppJob(context.Background(), "v1waiting"); ok {
		t.Fatal("a transient staging error became a job")
	}
	if _, err := os.Stat(reqFile); err != nil {
		t.Fatal("the v1 request was removed after a transient error")
	}
	// Space again: the import completes with a staged job.
	f.a.free = func() (int64, int64, bool) { return 64 << 30, 128 << 30, true }
	st := appStatus(t, f.a, ops.AppInstallStatusArgs{ID: "v1waiting"})
	if st.Job == nil || st.Job.Phase != ops.AppJobQueued {
		t.Fatalf("after the retry = %+v", st.Job)
	}

	// A stored job of an interrupted import whose staged copy is gone.
	g := newAppFixture(t)
	g.apk(t, "w.apk", body)
	_ = os.MkdirAll(g.a.dir, 0o700)
	if _, err := g.st.AddAppJob(context.Background(), store.AppJob{ID: "v1waiting", RelPath: "w.apk", SHA256: hex.EncodeToString(sum[:]),
		Size: int64(len(body)), Phase: ops.AppJobQueued, Staged: g.a.stagePath("v1waiting"), Source: ops.AppJobSourceHub}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(g.a.dir, appInstallRequestFile), req, 0o600); err != nil {
		t.Fatal(err)
	}
	appStatus(t, g.a, ops.AppInstallStatusArgs{})
	j, _, _ := g.st.AppJob(context.Background(), "v1waiting")
	if j.Phase != ops.AppJobQueued || !stagedMatches(j) {
		t.Fatalf("resumed job = %+v (staged ok %v)", j, stagedMatches(j))
	}
	if _, err := os.Stat(filepath.Join(g.a.dir, appInstallRequestFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the v1 request is still there after the resumed import")
	}
}

// committedButFailingStore stores the job and still reports an error, as a
// failed read after a committed insert did.
type committedButFailingStore struct{ AppJobStore }

func (c committedButFailingStore) AddAppJob(ctx context.Context, j store.AppJob) (store.AppJob, error) {
	if _, err := c.AppJobStore.AddAppJob(ctx, j); err != nil {
		return store.AppJob{}, err
	}
	return store.AppJob{}, errors.New("read after insert failed")
}

// Release A re-check finding 5: an import whose insert committed but
// reported an error keeps the staged copy the stored job refers to; the
// resumed import verifies it and completes, and the job stays dispatchable.
func TestAppInstallImportKeepsTheStagedCopyOfAStoredJob(t *testing.T) {
	f := newAppFixture(t)
	body := []byte("waiting apk")
	f.apk(t, "w.apk", body)
	sum := sha256.Sum256(body)
	_ = os.MkdirAll(f.a.dir, 0o700)
	req, _ := json.Marshal(appInstallRequest{Schema: 1, ID: "v1waiting", RelPath: "w.apk", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body))})
	if err := os.WriteFile(filepath.Join(f.a.dir, appInstallRequestFile), req, 0o600); err != nil {
		t.Fatal(err)
	}
	f.a.st = committedButFailingStore{f.st}
	appStatus(t, f.a, ops.AppInstallStatusArgs{})
	j, ok, _ := f.st.AppJob(context.Background(), "v1waiting")
	if !ok || !stagedMatches(j) {
		t.Fatalf("the stored job lost its staged copy: %+v (found %v)", j, ok)
	}
	f.a.st = f.st
	appStatus(t, f.a, ops.AppInstallStatusArgs{})
	if _, err := os.Stat(filepath.Join(f.a.dir, appInstallRequestFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the resumed import did not complete")
	}
	if j, _, _ = f.st.AppJob(context.Background(), "v1waiting"); j.Phase != ops.AppJobQueued || !stagedMatches(j) {
		t.Fatalf("job after the resume = %+v", j)
	}
}

func TestAppInstallSilentUpdateOutcomes(t *testing.T) {
	for code, hint := range map[string]string{
		"os_permission_denied":                "denied",
		"silent_update_requires_confirmation": "No prompt",
		"silent_update_ineligible":            "changed",
	} {
		t.Run(code, func(t *testing.T) {
			f := newAppFixture(t)
			f.run(t)
			f.apk(t, "upgrade.apk", []byte("new version"))
			startFakeApp(t, f.a, func(it appHandoffItem, _ *appInstallAppAttempt) *appInstallAppAttempt {
				return &appInstallAppAttempt{State: appStateRefused, ReasonCode: code, Package: "org.example.app", VersionCode: 122, InstalledVersionCode: 121}
			})
			res, err := callAppInstall(t, f.a, ops.AppInstallArgsFor("", "upgrade.apk", ops.AppInstallIntentUpdateOnly))
			if err != nil || res.Phase != ops.AppJobBlocked || res.Outcome != ops.AppInstallRefused || res.ReasonCode != code || !strings.Contains(res.NextAction, hint) || res.InstalledVersionCode != 121 || res.VersionCode != 122 {
				t.Fatalf("reported %+v, %v", res, err)
			}
			if got := nextAction(store.AppJob{Phase: ops.AppJobBlocked, Intent: ops.AppInstallIntentInstall, ReasonCode: code}); got != "" {
				t.Fatalf("ordinary install given silent-only guidance: %q", got)
			}
		})
	}
}
