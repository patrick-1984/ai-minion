package web

import (
	"net/url"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func workInfo() ops.WorkerInfo {
	w := wAliceInfo
	w.Ops = []string{ops.OpWorkerPauseState, ops.OpWorkerResumeWork}
	return w
}

// The Work panel (AND-09) shows nothing while work runs, and while work is
// paused on the device it says so and offers one Resume work action.
func TestWorkPanelOffersResumeWhileWorkIsPaused(t *testing.T) {
	ts := ops.Timestamp(time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC))
	s, f := debugServer(t, workInfo(), func(f *fakeOps) {
		f.reply(ops.OpWorkerPauseState, ops.WorkPauseState{Paused: true, Revision: 3, Source: "local", UpdatedAt: &ts})
		f.reply(ops.OpWorkerResumeWork, ops.WorkPauseState{Paused: false, Revision: 4, Source: "hub"})
	})
	rec := get(t, s, "/w/w1/work", "X-Test-Session", "alice:user")
	mustHave(t, rec.Body.String(), "Work is paused on this worker since 2026-12-01 10:30 UTC", "(on the device)",
		`data-control="work-resume"`, `hx-post="/w/w1/work"`)
	rec = post(t, s, "/w/w1/work", "alice:user", url.Values{})
	mustHave(t, rec.Body.String(), "Work is resumed")
	mustNotHave(t, rec.Body.String(), `data-control="work-resume"`)
	if len(f.called(ops.OpWorkerResumeWork)) != 1 {
		t.Fatal("Resume work did not call the Worker once")
	}
}

func TestWorkPanelIsEmptyWhileWorkRuns(t *testing.T) {
	s, _ := debugServer(t, workInfo(), func(f *fakeOps) {
		f.reply(ops.OpWorkerPauseState, ops.WorkPauseState{Paused: false, Revision: 2})
	})
	rec := get(t, s, "/w/w1/work", "X-Test-Session", "alice:user")
	mustHave(t, rec.Body.String(), `<div id="work-section" hidden></div>`)
	mustNotHave(t, rec.Body.String(), "work-resume")
	// A Worker that does not serve the connected pause is not asked.
	s2, f2 := debugServer(t, wAliceInfo, nil)
	rec = get(t, s2, "/w/w1/work", "X-Test-Session", "alice:user")
	mustNotHave(t, rec.Body.String(), "work-resume")
	if len(f2.called(ops.OpWorkerPauseState)) != 0 {
		t.Fatal("an older Worker was asked for its work pause")
	}
}

// The Worker page loads the Work panel for a person who may operate it.
func TestWorkerPageLoadsTheWorkPanel(t *testing.T) {
	s, _ := debugServer(t, workInfo(), nil)
	rec := get(t, s, "/workers/w1", "X-Test-Session", "alice:user")
	mustHave(t, rec.Body.String(), `hx-get="/w/w1/work"`)
}
