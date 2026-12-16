package agent

import (
	"context"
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

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// fakeApp plays the Kotlin updater: it writes apk-app.json.
type fakeApp struct {
	t   *testing.T
	dir string
}

func (f fakeApp) write(st apkAppState) {
	f.t.Helper()
	st.Schema = 1
	b, _ := json.Marshal(st)
	if err := os.WriteFile(filepath.Join(f.dir, apkAppFile), b, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

type apkFixture struct {
	u        *selfUpdate
	app      fakeApp
	idle     atomic.Value // string: "" idle, else why not
	holds    []string
	mu       sync.Mutex
	staged   []version.APKOptions
	stageErr error
	// stageBuild is the signed component build the staged APK holds ("":
	// the tag's version).
	stageBuild string
	// stageGate, when set, holds staging until it is closed.
	stageGate chan struct{}
}

func newAPKFixture(t *testing.T) *apkFixture {
	t.Helper()
	withVersion(t, "v0.23.0")
	u, _ := newTestUpdate(t, &fakeInstaller{})
	f := &apkFixture{u: u}
	f.idle.Store("")
	dir := filepath.Join(u.stateDir, apkUpdateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f.app = fakeApp{t: t, dir: dir}
	u.holdSessions = func(r string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.holds = append(f.holds, r)
	}
	u.apk = &apkUpdater{
		dir: dir,
		stage: func(_ context.Context, o version.APKOptions) (version.StagedAPK, error) {
			f.mu.Lock()
			f.staged = append(f.staged, o)
			err, gate := f.stageErr, f.stageGate
			f.mu.Unlock()
			if gate != nil {
				<-gate
			}
			if err != nil {
				return version.StagedAPK{}, err
			}
			v, _, _ := version.ParseReleaseTag(o.Tag)
			p := filepath.Join(o.Dir, version.APKAssetName(v))
			f.mu.Lock()
			if f.stageBuild != "" {
				v, _ = version.ParseVersion(f.stageBuild)
			}
			f.mu.Unlock()
			code, _ := version.APKVersionCode(v)
			_ = os.MkdirAll(o.Dir, 0o700)
			_ = os.WriteFile(p, []byte("apk"), 0o400)
			return version.StagedAPK{Tag: o.Tag, Version: v, VersionCode: code, Asset: filepath.Base(p), SHA256: strings.Repeat("a", 64), Size: 3, Path: p}, nil
		},
		idle: func(context.Context) (bool, string) {
			why := f.idle.Load().(string)
			return why == "", why
		},
		poll: 5 * time.Millisecond, handoverTTL: 300 * time.Millisecond,
	}
	f.app.write(apkAppState{Ready: true, InstalledVersionCode: 2_300_999})
	// An update a test leaves running (for example one that waits for the
	// confirmation on the device) ends here, before withVersion restores
	// version.Version, which the update goroutine reads.
	t.Cleanup(func() {
		deadline := time.Now().Add(10 * time.Second)
		for u.busy.Load() && time.Now().Before(deadline) {
			u.apk.withdraw()
			time.Sleep(2 * time.Millisecond)
		}
		if u.busy.Load() {
			t.Error("the update goroutine did not end")
		}
	})
	return f
}

func (f *apkFixture) waitState(t *testing.T, state string) ops.WorkerUpdateStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st := f.u.status(); st.State == state {
			return st
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("state %q never reached; now %+v", state, f.u.status())
	return ops.WorkerUpdateStatus{}
}

func (f *apkFixture) waitCommitOK(t *testing.T, want bool) apkRequest {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r, ok := f.u.apk.readRequest(); ok && r.CommitOK == want {
			return r
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("commit_ok never %v", want)
	return apkRequest{}
}

func (f *apkFixture) request(t *testing.T) apkRequest {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r, ok := f.u.apk.readRequest(); ok {
			return r
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("no request")
	return apkRequest{}
}

func TestAPKUpdateWaitsForIdleAndHandsOver(t *testing.T) {
	f := newAPKFixture(t)
	f.idle.Store(`an agent is working in session "a"`)
	res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0"})
	if err != nil || !res.Accepted {
		t.Fatalf("res = %+v, %v", res, err)
	}
	st := f.waitState(t, ops.UpdateStateWaitingIdle)
	if !strings.Contains(st.Detail, "agent is working") || st.To != "v0.24.0" {
		t.Errorf("waiting = %+v", st)
	}
	if _, ok := f.u.apk.readRequest(); ok {
		t.Fatal("handed over while busy")
	}
	f.idle.Store("")
	req := f.request(t)
	if req.Tag != "v0.24.0" || req.VersionCode != 2_400_999 || req.FromVersionCode != 2_300_999 || req.Package != "cc.nasz.minion" ||
		req.SHA256 != strings.Repeat("a", 64) || req.Now || !req.Approved || req.ID == "" || !req.ExpiresAt.After(req.CreatedAt) {
		t.Errorf("request = %+v", req)
	}
	f.mu.Lock()
	if len(f.staged) != 1 || f.staged[0].CurrentCode != 2_300_999 || f.staged[0].HubRange == nil {
		t.Errorf("stage options = %+v", f.staged)
	}
	// AND-38: new sessions are held only around the commit, not while the app checks or waits.
	if len(f.holds) != 0 {
		t.Errorf("sessions held at the handover: %q", f.holds)
	}
	f.mu.Unlock()
	f.waitState(t, ops.UpdateStateInstalling)
	// The app asks for the go-ahead; the Worker is idle, holds sessions and grants it.
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: apkAppReady}})
	f.waitCommitOK(t, true)
	f.mu.Lock()
	if len(f.holds) == 0 || f.holds[len(f.holds)-1] == "" {
		t.Errorf("sessions not held for the commit: %q", f.holds)
	}
	f.mu.Unlock()
	// The app reports a failure: the Worker withdraws, cleans up and frees.
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: apkAppFailed, Reason: "INSTALL_FAILED_UPDATE_INCOMPATIBLE"}})
	st = f.waitState(t, ops.UpdateStateFailed)
	if !strings.Contains(st.Error, "INSTALL_FAILED_UPDATE_INCOMPATIBLE") {
		t.Errorf("failed = %+v", st)
	}
	if _, ok := f.u.apk.readRequest(); ok {
		t.Error("request kept after the failure")
	}
	if _, err := os.Stat(req.APK); !os.IsNotExist(err) {
		t.Errorf("staged APK kept: %v", err)
	}
	f.mu.Lock()
	if f.holds[len(f.holds)-1] != "" {
		t.Errorf("session hold not released: %q", f.holds)
	}
	f.mu.Unlock()
	if f.u.busy.Load() {
		t.Error("still busy")
	}
}

func TestAPKUpdateNowSkipsTheIdleWait(t *testing.T) {
	f := newAPKFixture(t)
	f.idle.Store(`a client is attached to session "a"`)
	if res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "android-v0.23.1", Now: true}); err != nil || !res.Accepted {
		t.Fatalf("res = %+v, %v", res, err)
	}
	req := f.request(t)
	if !req.Now || req.Tag != "android-v0.23.1" || req.Version != "v0.23.1" || req.VersionCode != 2_301_999 {
		t.Errorf("request = %+v", req)
	}
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: apkAppNeedsConfirmation}})
	st := f.waitState(t, ops.UpdateStateNeedsConfirmation)
	if !strings.Contains(st.Detail, "device") {
		t.Errorf("needs confirmation = %+v", st)
	}
	// Taken by the app: the handover deadline no longer applies.
	time.Sleep(400 * time.Millisecond)
	if st := f.u.status(); st.State != ops.UpdateStateNeedsConfirmation {
		t.Errorf("after the handover deadline: %+v", st)
	}
}

func TestAPKUpdateNotTakenByTheAppIsWithdrawn(t *testing.T) {
	f := newAPKFixture(t)
	if res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0"}); err != nil || !res.Accepted {
		t.Fatalf("res = %+v, %v", res, err)
	}
	f.request(t)
	st := f.waitState(t, ops.UpdateStateFailed)
	if !strings.Contains(st.Error, "did not take") {
		t.Errorf("failed = %+v", st)
	}
	if _, ok := f.u.apk.readRequest(); ok {
		t.Error("request not withdrawn")
	}
}

func TestAPKUpdateRefusals(t *testing.T) {
	f := newAPKFixture(t)
	for _, c := range []struct {
		version, want string
	}{
		{"v0.22.0", "downgrade"},
		{"android-v0.22.9", "downgrade"},
		{"v0.23.0", "up to date: v0.23.0"},
		{"android-v0.23.0", "up to date: v0.23.0"},
	} {
		res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: c.version})
		if err != nil || res.Accepted || !strings.Contains(res.Reason, c.want) {
			t.Errorf("%s: %+v, %v", c.version, res, err)
		}
	}
	for _, bad := range []string{"latest", "android-v0.24.0-rc.1", "0.24.0"} {
		if _, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: bad}); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	// The app says it cannot install: the reason reaches the Hub.
	f.app.write(apkAppState{Ready: false, Reason: "Install unknown apps is not allowed for Minion"})
	res, _ := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0"})
	if res.Accepted || !strings.Contains(res.Reason, "Install unknown apps") {
		t.Errorf("not ready: %+v", res)
	}
	if got := f.u.blockReason(); !strings.Contains(got, "Install unknown apps") {
		t.Errorf("block = %q", got)
	}
	_ = os.Remove(filepath.Join(f.u.apk.dir, apkAppFile))
	if got := f.u.blockReason(); !strings.Contains(got, "has not reported") {
		t.Errorf("no app state: %q", got)
	}
	// A verification failure is the answer.
	f.app.write(apkAppState{Ready: true})
	f.stageErr = version.ErrChecksum
	res, _ = callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0"})
	if res.Accepted || !strings.Contains(res.Reason, "checksum") {
		t.Errorf("stage failure: %+v", res)
	}
}

func TestAPKStartUpWithdrawsAnOldRequest(t *testing.T) {
	f := newAPKFixture(t)
	a := f.u.apk
	stage := a.stageDir()
	_ = os.MkdirAll(stage, 0o700)
	_ = os.WriteFile(filepath.Join(stage, "minion-android-0.24.0.apk"), []byte("x"), 0o400)
	if err := a.writeRequest(apkRequest{Schema: 1, ID: "r1", Tag: "v0.24.0", From: "v0.23.0"}); err != nil {
		t.Fatal(err)
	}
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: "r1", State: "refused", Reason: "INSTALL_FAILED_INSUFFICIENT_STORAGE"}})
	a.startUp(f.u)
	if _, ok := a.readRequest(); ok {
		t.Error("old request kept")
	}
	if st := f.u.status(); st.State != ops.UpdateStateFailed || !strings.Contains(st.Error, "INSUFFICIENT_STORAGE") {
		t.Errorf("status = %+v", st)
	}
	if ents, _ := os.ReadDir(stage); len(ents) != 0 {
		t.Errorf("staged files kept: %v", ents)
	}
}

func TestAndroidUpdateBlock(t *testing.T) {
	withVersion(t, "v0.24.0")
	if got := androidUpdateBlock("off", "/s"); !strings.Contains(got, "remote_update=off") {
		t.Errorf("off: %q", got)
	}
	if got := androidUpdateBlock("on", "/s"); got != "" {
		t.Errorf("on: %q", got)
	}
	withVersion(t, "dev")
	if got := androidUpdateBlock("on", "/s"); !strings.Contains(got, "development build") {
		t.Errorf("dev: %q", got)
	}
}

// The idle decision comes from Minion's own session state: an attached client
// or a busy or asking agent in any pane holds the update.
func TestUpdateIdleFromSessionState(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if idle, why := e.ex.updateIdle(ctx); !idle {
		t.Fatalf("no sessions: %s", why)
	}
	sh := e.host.addSession("shell", "bash")
	e.host.setScreen(sh, "$")
	if idle, why := e.ex.updateIdle(ctx); !idle {
		t.Fatalf("a quiet shell: %s", why)
	}
	ag := e.host.addSession("agent", "claude")
	e.host.setScreen(ag, "working")
	e.cls.set("claude", ops.PaneKindAgentPrefix+"claude", ops.PaneStateBusy)
	if idle, why := e.ex.updateIdle(ctx); idle || !strings.Contains(why, `working in session "agent"`) {
		t.Errorf("busy agent: %v %s", idle, why)
	}
	e.cls.set("claude", ops.PaneKindAgentPrefix+"claude", ops.PaneStateDialog)
	if idle, why := e.ex.updateIdle(ctx); idle || !strings.Contains(why, "waits for an answer") {
		t.Errorf("asking agent: %v %s", idle, why)
	}
	e.cls.set("claude", ops.PaneKindAgentPrefix+"claude", ops.PaneStateStable)
	if idle, why := e.ex.updateIdle(ctx); !idle {
		t.Errorf("stable agent: %s", why)
	}
	e.host.mu.Lock()
	e.host.sessions[0].Attached = true
	e.host.mu.Unlock()
	if idle, why := e.ex.updateIdle(ctx); idle || !strings.Contains(why, `attached to session "shell"`) {
		t.Errorf("attached: %v %s", idle, why)
	}
}

func boolPtr(b bool) *bool { return &b }

// AND-03: an interrupted attempt the app has not ended yet (it reconciles and
// may run it again) keeps the request and the staged bytes; only the app's
// final report ends the update, with its typed reason and a remote Retry.
func TestAPKUpdateReconcilesBeforeCleanup(t *testing.T) {
	f := newAPKFixture(t)
	if res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0", Now: true}); err != nil || !res.Accepted {
		t.Fatalf("res = %+v, %v", res, err)
	}
	req := f.request(t)
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: "interrupted", Final: boolPtr(false),
		Reason: "running again after Minion restarted"}})
	time.Sleep(100 * time.Millisecond)
	if st := f.u.status(); st.State == ops.UpdateStateFailed {
		t.Fatalf("an attempt the app has not ended failed the update: %+v", st)
	}
	if _, err := os.Stat(req.APK); err != nil {
		t.Fatalf("staged APK removed before the app reconciled: %v", err)
	}
	if _, ok := f.u.apk.readRequest(); !ok {
		t.Fatal("request withdrawn before the app reconciled")
	}
	// A legacy report without final: interrupted is no longer an end by itself.
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: "interrupted"}})
	time.Sleep(50 * time.Millisecond)
	if st := f.u.status(); st.State == ops.UpdateStateFailed {
		t.Fatalf("legacy interrupted failed the update: %+v", st)
	}
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: "aborted_unknown", Final: boolPtr(true),
		ReasonCode: "aborted_after_prompt", Reason: "the install ended after Android's confirmation was shown", UIRequested: true, UIAppeared: true}})
	st := f.waitState(t, ops.UpdateStateFailed)
	if st.ReasonCode != "aborted_after_prompt" || !strings.Contains(st.NextAction, "retry") {
		t.Errorf("failed = %+v", st)
	}
	if st.Attempt == nil || !st.Attempt.UIAppeared || !st.Attempt.Final || st.Attempt.ReasonCode != "aborted_after_prompt" {
		t.Errorf("attempt = %+v", st.Attempt)
	}
	if _, err := os.Stat(req.APK); !os.IsNotExist(err) {
		t.Errorf("staged APK kept after the end: %v", err)
	}
}

// AND-03: each distinct outcome keeps its own reason code and next action.
func TestAPKUpdateOutcomesStayApart(t *testing.T) {
	for _, c := range []struct{ state, code, next string }{
		{"cancelled", "withdrawn", "retry"},
		{"interrupted", "session_lost", "retry"},
		{"os_blocked", "os_blocked", "verifier"},
		{"aborted_unknown", "aborted_unknown", "retry"},
		{"incompatible", "incompatible", "another release"},
		{"declined", "declined_on_device", "retry"},
	} {
		t.Run(c.state, func(t *testing.T) {
			f := newAPKFixture(t)
			if res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0", Now: true}); err != nil || !res.Accepted {
				t.Fatalf("res = %+v, %v", res, err)
			}
			req := f.request(t)
			f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: c.state, Final: boolPtr(true), ReasonCode: c.code}})
			st := f.waitState(t, ops.UpdateStateFailed)
			if st.ReasonCode != c.code || !strings.Contains(st.NextAction, c.next) || !strings.Contains(st.Error, c.state) {
				t.Errorf("status = %+v", st)
			}
		})
	}
}

// AND-03: a Worker restart while the app waits for Android's confirmation
// keeps the request and the staged bytes and follows the attempt again; it
// never withdraws it (which would abandon the prompt and invite a duplicate).
func TestAPKStartUpFollowsATakenRequestAgain(t *testing.T) {
	f := newAPKFixture(t)
	a := f.u.apk
	stage := a.stageDir()
	_ = os.MkdirAll(stage, 0o700)
	apk := filepath.Join(stage, "minion-android-0.24.0.apk")
	_ = os.WriteFile(apk, []byte("x"), 0o400)
	if err := a.writeRequest(apkRequest{Schema: 1, ID: "r2", Tag: "v0.24.0", From: "v0.23.0", APK: apk,
		ExpiresAt: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: "r2", State: apkAppNeedsConfirmation, Final: boolPtr(false),
		UIRequested: true, UIAppeared: true}})
	a.startUp(f.u)
	if _, ok := a.readRequest(); !ok {
		t.Fatal("a request the app works on was withdrawn at start")
	}
	if _, err := os.Stat(apk); err != nil {
		t.Fatalf("staged APK removed at start: %v", err)
	}
	st := f.waitState(t, ops.UpdateStateNeedsConfirmation)
	if st.Attempt == nil || st.Attempt.ID != "r2" || !st.Attempt.UIAppeared {
		t.Errorf("status = %+v", st)
	}
	// The past hand-off deadline does not apply to a taken request.
	time.Sleep(50 * time.Millisecond)
	if st := f.u.status(); st.State != ops.UpdateStateNeedsConfirmation {
		t.Errorf("after the deadline: %+v", st)
	}
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: "r2", State: "declined", Final: boolPtr(true), ReasonCode: "declined_on_device"}})
	st = f.waitState(t, ops.UpdateStateFailed)
	if st.ReasonCode != "declined_on_device" {
		t.Errorf("declined = %+v", st)
	}
}

// AND-03: a request the app never took is still withdrawn at start.
func TestAPKStartUpWithdrawsAnUntakenRequest(t *testing.T) {
	f := newAPKFixture(t)
	a := f.u.apk
	if err := a.writeRequest(apkRequest{Schema: 1, ID: "r3", Tag: "v0.24.0", From: "v0.23.0"}); err != nil {
		t.Fatal(err)
	}
	a.startUp(f.u)
	if _, ok := a.readRequest(); ok {
		t.Error("untaken request kept")
	}
	if f.u.busy.Load() {
		t.Error("busy after withdrawing")
	}
}

// AND-03: the installer of record (API 30+) and the update owner (API 34+)
// in worker_update_status, absent (null) when the app does not know them.
func TestAPKStatusReportsInstallerAndOwner(t *testing.T) {
	f := newAPKFixture(t)
	if st := f.u.status(); st.Installer != nil || st.UpdateOwner != nil {
		t.Errorf("unknown facts reported: %+v", st)
	}
	installer := "com.android.packageinstaller"
	f.app.write(apkAppState{Ready: true, Package: &apkPackageFacts{Installer: &installer}})
	st := f.u.status()
	if st.Installer == nil || *st.Installer != installer || st.UpdateOwner != nil {
		t.Errorf("status = %+v", st)
	}
	b, _ := json.Marshal(st)
	if strings.Contains(string(b), "update_owner") || !strings.Contains(string(b), `"installer":"com.android.packageinstaller"`) {
		t.Errorf("wire = %s", b)
	}
}

// AND-38/39 scheduling: the commit go-ahead needs an idle Worker again (the
// real blocker is shown), the hold is taken only for it and released when
// the app waits again; Update now advances the waiting job without a new
// download and grants the go-ahead while busy.
func TestAPKCommitGoAheadAndUpdateNow(t *testing.T) {
	f := newAPKFixture(t)
	if res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0"}); err != nil || !res.Accepted {
		t.Fatalf("res = %+v, %v", res, err)
	}
	req := f.request(t)
	// Busy when the app is ready: no go-ahead, no hold, the blocker shown.
	f.idle.Store(`a client is attached to session "a"`)
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: apkAppReady}})
	st := f.waitState(t, ops.UpdateStateWaitingIdle)
	if !strings.Contains(st.Detail, "attached") {
		t.Errorf("blocker = %+v", st)
	}
	time.Sleep(30 * time.Millisecond)
	if r, _ := f.u.apk.readRequest(); r.CommitOK {
		t.Fatal("go-ahead while busy")
	}
	f.mu.Lock()
	for _, h := range f.holds {
		if h != "" {
			t.Errorf("held while busy: %q", f.holds)
		}
	}
	f.mu.Unlock()
	// Update now advances this job: no second download, the go-ahead while busy.
	res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0", Now: true})
	if err != nil || !res.Accepted {
		t.Fatalf("update now = %+v, %v", res, err)
	}
	f.waitCommitOK(t, true)
	f.mu.Lock()
	if len(f.staged) != 1 {
		t.Errorf("Update now downloaded again: %d", len(f.staged))
	}
	f.mu.Unlock()
	// The app waits again (the silent throttle): hold released, go-ahead taken back.
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: "waiting_throttle", Reason: "waiting 30 s before the next silent update"}})
	f.waitCommitOK(t, false)
	f.mu.Lock()
	if f.holds[len(f.holds)-1] != "" {
		t.Errorf("hold kept while the app waits: %q", f.holds)
	}
	f.mu.Unlock()
	// The status follows the app's report on the next poll.
	for deadline := time.Now().Add(5 * time.Second); ; {
		st := f.u.status()
		if strings.Contains(st.Detail, "waiting 30 s") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("throttle not visible: %+v", st)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// AND-38: an unmigrated legacy Ask is reported as a local approval in the
// app, never as an Android confirmation.
func TestAPKLegacyAskIsNotAnAndroidConfirmation(t *testing.T) {
	f := newAPKFixture(t)
	if res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0", Now: true}); err != nil || !res.Accepted {
		t.Fatalf("res = %+v, %v", res, err)
	}
	req := f.request(t)
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: apkAppLocalApproval}})
	st := f.waitState(t, ops.UpdateStateWaitingApproval)
	if strings.Contains(st.Detail, "Android") || !strings.Contains(st.Detail, "Ask") {
		t.Errorf("legacy Ask = %+v", st)
	}
}

// Gate A #11: the Worker reads remote_update from its config file again on
// every use: both transitions apply without a restart.
func TestFreshResolveReadsTheConfigFileAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cf, err := config.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cf.Set(config.KeyRemoteUpdate, "off")
	if err := cf.Save(); err != nil {
		t.Fatal(err)
	}
	loaded, _ := config.LoadFile(path)
	res := &config.Resolver{Role: config.ScopeWorker, File: loaded, LookupEnv: func(string) (string, bool) { return "", false }}
	if got := freshResolve(res, config.KeyRemoteUpdate, "on"); got != "off" {
		t.Fatalf("start = %q", got)
	}
	// Another process (the app) switches updates on, then off again.
	other, _ := config.LoadFile(path)
	other.Set(config.KeyRemoteUpdate, "on")
	_ = other.Save()
	if got := freshResolve(res, config.KeyRemoteUpdate, "on"); got != "on" {
		t.Fatalf("after on = %q", got)
	}
	other.Set(config.KeyRemoteUpdate, "off")
	_ = other.Save()
	if got := freshResolve(res, config.KeyRemoteUpdate, "on"); got != "off" {
		t.Fatalf("after off = %q", got)
	}
}

// Gate A #7: a go-ahead answers the app's ready report after its
// preparation. A session that became busy while the app verified and copied
// gets no go-ahead; a saved go-ahead of an earlier Worker run is taken back at
// start and given again only after a fresh idle check; one given before the
// app's latest ready report is checked again.
func TestAPKGoAheadOnlyAfterPreparation(t *testing.T) {
	f := newAPKFixture(t)
	if res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0"}); err != nil || !res.Accepted {
		t.Fatalf("res = %+v, %v", res, err)
	}
	req := f.request(t)
	// The app prepares (verification, copy): no go-ahead is asked for or given.
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: "preparing"}})
	time.Sleep(30 * time.Millisecond)
	if r, _ := f.u.apk.readRequest(); r.CommitOK {
		t.Fatal("go-ahead during the preparation")
	}
	// A client attached meanwhile: the ready report gets none.
	f.idle.Store(`a client is attached to session "a"`)
	ready := time.Now()
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: apkAppReady, ReadyAt: &ready}})
	f.waitState(t, ops.UpdateStateWaitingIdle)
	if r, _ := f.u.apk.readRequest(); r.CommitOK {
		t.Fatal("go-ahead while busy after the preparation")
	}
	f.idle.Store("")
	first := f.waitCommitOK(t, true)
	// The app restarted and reports ready again later: busy now, so the old go-ahead is taken back.
	f.idle.Store(`an agent is working in session "a"`)
	again := first.CommitAt.Add(time.Second)
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: apkAppReady, ReadyAt: &again}})
	f.waitCommitOK(t, false)
}

func TestAPKStartUpTakesASavedGoAheadBack(t *testing.T) {
	f := newAPKFixture(t)
	a := f.u.apk
	stage := a.stageDir()
	_ = os.MkdirAll(stage, 0o700)
	apk := filepath.Join(stage, "minion-android-0.24.0.apk")
	_ = os.WriteFile(apk, []byte("x"), 0o400)
	at := time.Now().Add(-time.Minute)
	if err := a.writeRequest(apkRequest{Schema: 1, ID: "r9", Tag: "v0.24.0", From: "v0.23.0", APK: apk, CommitOK: true, CommitAt: &at}); err != nil {
		t.Fatal(err)
	}
	f.idle.Store(`a client is attached to session "a"`)
	ready := time.Now()
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: "r9", State: apkAppReady, Final: boolPtr(false), ReadyAt: &ready}})
	a.startUp(f.u)
	if r, _ := a.readRequest(); r.CommitOK {
		t.Fatal("the saved go-ahead survived the restart")
	}
	f.waitState(t, ops.UpdateStateWaitingIdle)
	time.Sleep(30 * time.Millisecond)
	if r, _ := a.readRequest(); r.CommitOK {
		t.Fatal("go-ahead after a failed idle check")
	}
	f.idle.Store("")
	f.waitCommitOK(t, true)
}

// Recheck A 07: a go-ahead that cannot be taken back on disk is not dropped
// from memory: the Worker keeps trying until the disk says no go-ahead.
func TestAPKRevokeCommitRetriesAFailedWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	f := newAPKFixture(t)
	a := f.u.apk
	at := time.Now()
	req := apkRequest{Schema: 1, ID: "r7", Tag: "v0.24.0", CommitOK: true, CommitAt: &at}
	if err := a.writeRequest(req); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(a.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	ok := f.u.revokeCommit(&req)
	_ = os.Chmod(a.dir, 0o700)
	if ok || !req.CommitOK {
		t.Fatalf("a failed revocation forgot the go-ahead: ok=%v req=%+v", ok, req)
	}
	if r, _ := a.readRequest(); !r.CommitOK {
		t.Fatal("test setup: the write did not fail")
	}
	if !f.u.revokeCommit(&req) || req.CommitOK {
		t.Fatalf("retry = %+v", req)
	}
	if r, _ := a.readRequest(); r.CommitOK {
		t.Fatal("the go-ahead stayed on disk")
	}
}

// D1 (self.update.component.v1): a carried APK is sent with its component
// build. The build decides newer or not, a build newer than the release is
// refused, and staging refuses a release whose signed build differs.
func TestAPKUpdateCarriedBuild(t *testing.T) {
	f := newAPKFixture(t)
	if _, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.2", Build: "v0.24.3"}); err == nil {
		t.Fatal("a build newer than its release was accepted")
	}
	// Running v0.23.0: the release v0.23.2 carrying the v0.23.0 build is up to date.
	res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.23.2", Build: "v0.23.0", AttemptID: "attempt-early-1"})
	if err != nil || res.Accepted || !res.UpToDate || res.AttemptID != "attempt-early-1" ||
		res.Reason != "up to date: v0.23.0 (release v0.23.2 carries this build)" {
		t.Fatalf("carried current build: %+v, %v", res, err)
	}
	if st := f.u.status(); st.State != ops.UpdateStateIdle {
		t.Fatalf("the early check changed the status: %+v", st)
	}
	// The signed manifest names another build than the Hub: refused.
	f.mu.Lock()
	f.stageBuild = "v0.24.0"
	f.mu.Unlock()
	res, err = callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.2", Build: "v0.24.1"})
	if err != nil || res.Accepted || !strings.Contains(res.Reason, "holds Android build v0.24.0, not v0.24.1") {
		t.Fatalf("disagreeing build: %+v, %v", res, err)
	}
	// Agreeing: staged and handed over with the component build's code.
	f.mu.Lock()
	f.stageBuild = "v0.24.1"
	f.mu.Unlock()
	res, err = callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.2", Build: "v0.24.1", Now: true})
	if err != nil || !res.Accepted {
		t.Fatalf("carried: %+v, %v", res, err)
	}
	req := f.request(t)
	if req.Tag != "v0.24.2" || req.Version != "v0.24.1" || req.VersionCode != 2_401_999 {
		t.Fatalf("request = %+v", req)
	}
}

// Staging finds that the signed release holds the build the app runs (a
// carried APK the Hub did not name): the answer and the status say up to
// date with the attempt id, both when staging ends before the answer and
// after the handler answered accepted.
func TestAPKUpdateStagedUpToDate(t *testing.T) {
	f := newAPKFixture(t)
	f.mu.Lock()
	f.stageErr = fmt.Errorf("%w: v0.23.0", version.ErrUpToDate)
	f.mu.Unlock()
	const id = "attempt-staged-1"
	want := "up to date: v0.23.0 (release v0.23.1 carries this build)"
	res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.23.1", AttemptID: id})
	if err != nil || res.Accepted || !res.UpToDate || res.Reason != want || res.AttemptID != id {
		t.Fatalf("res = %+v, %v", res, err)
	}
	st := f.u.status()
	if st.State != ops.UpdateStateUpToDate || st.AttemptID != id || st.Detail != want || st.Error != "" {
		t.Fatalf("status = %+v", st)
	}
	if ops.UpdateInProgress(st.State) || f.u.busy.Load() {
		t.Fatal("up to date counts as running")
	}

	// Late: staging ends after the handler answered accepted.
	gate := make(chan struct{})
	f.mu.Lock()
	f.stageGate = gate
	f.mu.Unlock()
	f.u.earlyWait = time.Millisecond
	const late = "attempt-staged-2"
	res, err = callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.23.1", AttemptID: late})
	if err != nil || !res.Accepted || res.AttemptID != late {
		t.Fatalf("late res = %+v, %v", res, err)
	}
	close(gate)
	st = f.waitState(t, ops.UpdateStateUpToDate)
	if st.AttemptID != late || st.Detail != want {
		t.Fatalf("late status = %+v", st)
	}
	if _, ok := f.u.apk.readRequest(); ok {
		t.Error("a request was handed to the app")
	}
}

// A staging failure for a passing reason (network, HTTP 5xx/429) carries the
// typed reason code the Hub retries; another failure carries none.
func TestAPKUpdateDownloadUnavailableReason(t *testing.T) {
	f := newAPKFixture(t)
	f.mu.Lock()
	f.stageErr = &version.HTTPError{What: "downloading checksums.txt", Status: 503}
	f.mu.Unlock()
	res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0"})
	if err != nil || res.Accepted {
		t.Fatalf("res = %+v, %v", res, err)
	}
	if st := f.u.status(); st.State != ops.UpdateStateFailed || st.ReasonCode != ops.UpdateReasonDownloadUnavailable {
		t.Fatalf("status = %+v", st)
	}
	f.mu.Lock()
	f.stageErr = errors.New("checksums.txt: signature verification failed")
	f.mu.Unlock()
	if _, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0"}); err != nil {
		t.Fatal(err)
	}
	if st := f.u.status(); st.State != ops.UpdateStateFailed || st.ReasonCode != "" {
		t.Fatalf("status = %+v", st)
	}
}

// Gate B #9: the Hub's attempt id is the job's id in the answer, in every
// status and in the request the app takes; a malformed one is refused.
func TestAPKUpdateCarriesTheAttemptID(t *testing.T) {
	f := newAPKFixture(t)
	if _, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0", AttemptID: "bad id!"}); err == nil {
		t.Fatal("a malformed attempt id was accepted")
	}
	const id = "0193f1a2-7b3c-7d4e-8f50-123456789abc"
	res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0", AttemptID: id, Now: true})
	if err != nil || !res.Accepted || res.AttemptID != id {
		t.Fatalf("res = %+v, %v", res, err)
	}
	if st := f.u.status(); st.AttemptID != id {
		t.Fatalf("status = %+v", st)
	}
	if req := f.request(t); req.ID != id {
		t.Fatalf("request id = %q", req.ID)
	}
}

func TestAPKSilentUnlockNeedsFreshIdleLease(t *testing.T) {
	f := newAPKFixture(t)
	if res, err := callUpdate(t, f.u, ops.WorkerUpdateArgs{Version: "v0.24.0"}); err != nil || !res.Accepted {
		t.Fatalf("update request = %+v, %v", res, err)
	}
	req := f.request(t)
	report := func(state string) {
		f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: state}})
	}
	report(apkAppReady)
	f.waitCommitOK(t, true)
	report(apkAppSilentUnlock)
	f.waitCommitOK(t, false)
	eventually(t, func() bool {
		st := f.u.status()
		return st.State == ops.UpdateStateInstalling && strings.Contains(st.Detail, "waiting for device unlock")
	})
	f.mu.Lock()
	held := len(f.holds) == 0 || f.holds[len(f.holds)-1] != ""
	f.mu.Unlock()
	if held {
		t.Fatal("locked retry kept sessions on hold")
	}
	f.idle.Store("attached")
	report(apkAppReady)
	f.waitState(t, ops.UpdateStateWaitingIdle)
	f.waitCommitOK(t, false)
	f.idle.Store("")
	f.waitCommitOK(t, true)
	f.app.write(apkAppState{Ready: true, Attempt: &apkAppAttempt{ID: req.ID, State: "os_blocked", Final: boolPtr(true), ReasonCode: "silent_retry_requires_confirmation"}})
	st := f.waitState(t, ops.UpdateStateFailed)
	if !strings.Contains(st.NextAction, "No prompt") || st.ReasonCode != "silent_retry_requires_confirmation" {
		t.Fatalf("outcome = %+v", st)
	}
}
