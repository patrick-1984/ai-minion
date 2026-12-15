package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Pause work and Resume work are separate idempotent commands: the same
// request twice changes the revision once, and the saved state survives a
// restart (AND-09).
func TestWorkPauseIsIdempotentWithARevision(t *testing.T) {
	dir := t.TempDir()
	ps := NewPauseService(dir, nil)
	if st := ps.Work().State(); st.Paused || st.Revision != 0 {
		t.Fatalf("fresh state %+v", st)
	}
	a, err := ps.SetWork(true, WorkPauseSourceLocal)
	if err != nil || !a.Paused || a.Revision != 1 || a.Source != WorkPauseSourceLocal || a.UpdatedAt == nil {
		t.Fatalf("pause: %+v %v", a, err)
	}
	b, err := ps.SetWork(true, WorkPauseSourceLocal)
	if err != nil || b.Revision != 1 {
		t.Fatalf("a repeated pause changed the revision: %+v %v", b, err)
	}
	// The hard pause is untouched: work pause keeps the link.
	if ps.Paused() {
		t.Fatal("pause work set the hard pause")
	}
	restarted := NewPauseService(dir, nil)
	if st := restarted.Work().State(); !st.Paused || st.Revision != 1 {
		t.Fatalf("after a restart %+v", st)
	}
	c, err := restarted.SetWork(false, WorkPauseSourceHub)
	if err != nil || c.Paused || c.Revision != 2 || c.Source != WorkPauseSourceHub {
		t.Fatalf("resume: %+v %v", c, err)
	}
	d, _ := restarted.SetWork(false, WorkPauseSourceHub)
	if d.Revision != 2 {
		t.Fatalf("a repeated resume changed the revision: %+v", d)
	}
}

// A corrupt marker keeps work paused, is surfaced as an error, and Resume
// work repairs it.
func TestCorruptWorkPauseMarkerIsSurfacedAndRepaired(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, WorkPauseFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	ps := NewPauseService(dir, nil)
	st := ps.Work().State()
	if !st.Paused || st.Error != "corrupt" {
		t.Fatalf("corrupt marker: %+v", st)
	}
	r, err := ps.SetWork(false, WorkPauseSourceLocal)
	if err != nil || r.Paused || r.Error != "" {
		t.Fatalf("resume did not repair: %+v %v", r, err)
	}
	if again, err := ReadWorkPause(dir); err != nil || again.Paused {
		t.Fatalf("after repair %+v %v", again, err)
	}
	// A corrupt hard pause marker is surfaced in the status as well.
	if err := os.WriteFile(filepath.Join(dir, PauseFile), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = ReadPause(dir)
	if pauseMarkerError(err) != "corrupt" {
		t.Fatalf("hard pause marker error = %q", pauseMarkerError(err))
	}
}

func TestPauseModeOfTheStatus(t *testing.T) {
	work := &ops.WorkPauseState{Paused: true}
	for _, c := range []struct {
		hard bool
		work *ops.WorkPauseState
		want string
	}{{false, nil, "none"}, {false, &ops.WorkPauseState{}, "none"}, {false, work, "work"}, {true, work, "hard"}} {
		if got := pauseMode(c.hard, c.work); got != c.want {
			t.Errorf("pauseMode(%v, %+v) = %q, want %q", c.hard, c.work, got, c.want)
		}
	}
}

// While work is paused the op server refuses new work before the executor
// sees it and admits status reads, diagnostics, cancellations and Resume work.
func TestWorkPauseBlocksNewWorkAndAdmitsResume(t *testing.T) {
	paused := true
	ex := &fakeExec{}
	srv := newOpServer(t, ex, func(c *OpServerConfig) { c.WorkPaused = func() bool { return paused } })
	refused := []struct {
		op      string
		actions []ops.Action
	}{
		{ops.OpSendText, []ops.Action{ops.ActionOperate}},
		{ops.OpSessionCreate, []ops.Action{ops.ActionOperate}},
		{ops.OpAppInstall, []ops.Action{ops.ActionOperate}},
		{ops.OpWorkerUpdate, []ops.Action{ops.ActionManage}},
	}
	for _, c := range refused {
		st := newFakeOpStream(t, opRequest(c.op, c.actions, map[string]any{}))
		srv.ServeStream(context.Background(), st)
		if ef := st.errorFrame(t); ef.Code != proto.CodePaused {
			t.Errorf("%s while work is paused: %+v, want paused", c.op, ef)
		}
	}
	if n := len(ex.requests()); n != 0 {
		t.Fatalf("%d refused requests reached the executor", n)
	}
	for _, op := range []string{ops.OpSessionsList, ops.OpWorkerLogs, ops.OpWorkerPauseState, ops.OpWorkerResumeWork,
		ops.OpAppInstallStatus, ops.OpWorkerUpdateStatus, "app_install_cancel"} {
		st := newFakeOpStream(t, opRequest(op, []ops.Action{ops.ActionOperate}, map[string]any{}))
		srv.ServeStream(context.Background(), st)
		if got := st.types(t); len(got) != 1 || got[0] != proto.TypeOpResult {
			t.Errorf("%s while work is paused: frames %v, want a result", op, got)
		}
	}
	paused = false
	st := newFakeOpStream(t, opRequest(ops.OpSendText, []ops.Action{ops.ActionOperate}, map[string]any{}))
	srv.ServeStream(context.Background(), st)
	if got := st.types(t); len(got) != 1 || got[0] != proto.TypeOpResult {
		t.Fatalf("send_text after resume: frames %v", got)
	}
}

// Pause work keeps the Hub link and its heartbeats: the connector stays
// connected and does not dial again (unlike the hard pause).
func TestWorkPauseKeepsTheLink(t *testing.T) {
	f, ps := pauseFixture(t, false)
	f.dial.script(f.welcomeStep(newFakeSession(), okWelcome()), f.welcomeStep(newFakeSession(), okWelcome()))
	f.run()
	f.waitState(ConnConnected)
	if _, err := ps.SetWork(true, WorkPauseSourceLocal); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if st := f.conn.Status(); st.State != ConnConnected {
		t.Fatalf("work pause changed the link: %+v", st)
	}
	if n := f.dial.count(); n != 1 {
		t.Fatalf("%d dials; work pause must keep the link", n)
	}
}

// The Hub's Resume work: only a request routed by the Hub for this Worker,
// idempotent, answering the authoritative state.
func TestHubResumeWork(t *testing.T) {
	ps := NewPauseService(t.TempDir(), nil)
	if _, err := ps.SetWork(true, WorkPauseSourceLocal); err != nil {
		t.Fatal(err)
	}
	changes := 0
	r := &workPauseRemote{wp: ps.Work(), workerID: func() string { return "w-1" }, onChange: func(ops.WorkPauseState) { changes++ }}
	origin := &proto.Origin{Kind: proto.OriginUser, UserID: "owner"}
	rq := func(op, worker string, o *proto.Origin) Request {
		return Request{Op: op, Actions: []ops.Action{ops.ActionOperate}, Origin: o, Args: mustJSON(t, map[string]string{"worker_id": worker})}
	}
	if _, err := r.handleResume(context.Background(), rq(ops.OpWorkerResumeWork, "w-1", nil)); err == nil {
		t.Fatal("a local request resumed work through the Hub op")
	}
	if _, err := r.handleResume(context.Background(), rq(ops.OpWorkerResumeWork, "w-2", origin)); err == nil {
		t.Fatal("a request for another Worker resumed work")
	}
	res, err := r.handleResume(context.Background(), rq(ops.OpWorkerResumeWork, "w-1", origin))
	if err != nil {
		t.Fatal(err)
	}
	st := res.(ops.WorkPauseState)
	if st.Paused || st.Revision != 2 || st.Source != WorkPauseSourceHub || changes != 1 {
		t.Fatalf("resume: %+v changes=%d", st, changes)
	}
	res, err = r.handleResume(context.Background(), rq(ops.OpWorkerResumeWork, "w-1", origin))
	if err != nil || res.(ops.WorkPauseState).Revision != 2 || changes != 1 {
		t.Fatalf("a repeated resume: %+v %v changes=%d", res, err, changes)
	}
	got, err := r.handleState(context.Background(), rq(ops.OpWorkerPauseState, "w-1", origin))
	if err != nil || got.(ops.WorkPauseState).Paused {
		t.Fatalf("state: %+v %v", got, err)
	}
}

// The local op of the app and the CLI answers the authoritative state.
func TestLocalPauseWorkOp(t *testing.T) {
	ps := NewPauseService(t.TempDir(), nil)
	l := localExecutor{pause: ps}
	raw, err := l.setPauseWork(json.RawMessage(`{"paused":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var st ops.WorkPauseState
	if err := json.Unmarshal(raw, &st); err != nil || !st.Paused || st.Revision != 1 {
		t.Fatalf("%s %v", raw, err)
	}
	if _, err := l.setPauseWork(json.RawMessage(`{}`)); err == nil {
		t.Fatal("a request without paused was accepted")
	}
}
