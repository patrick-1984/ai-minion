package web

// The Work panel of the Worker detail page (AND-09): a Worker whose work is
// paused on the device stays connected and takes no new work. The owner or an
// administrator sees that here and resumes work with one action
// (worker_resume_work). Pausing work stays a choice on the device. The panel
// shows nothing while work runs normally.

import (
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

const pathWorkPattern = "/w/{worker}/work"

// WorkPath is the Work panel of a Worker. GET reads the work pause
// (worker_pause_state, a read); POST resumes work.
func WorkPath(worker string) string { return "/w/" + url.PathEscape(worker) + "/work" }

// WorkView is what the "work_panel" fragment sees.
type WorkView struct {
	WorkerID string
	Worker   string
	URL      string
	// Show is false when the panel renders nothing (work runs, the Worker is
	// offline or does not serve the connected pause).
	Show    bool
	State   ops.WorkPauseState
	Since   string
	Results []ActionResult
}

var workTemplates = sync.OnceValue(func() *template.Template {
	return template.Must(template.ParseFS(templateFiles, "templates/work.html"))
})

// workServed reports whether this Worker serves the connected pause to this person.
func workServed(t target) bool {
	return t.operate && t.worker.Online &&
		slices.Contains(t.worker.Ops, ops.OpWorkerPauseState) && slices.Contains(t.worker.Ops, ops.OpWorkerResumeWork)
}

func workViewOf(t target, st ops.WorkPauseState) WorkView {
	v := WorkView{WorkerID: t.worker.ID, Worker: t.worker.Name, URL: WorkPath(t.worker.ID), State: st, Show: st.Paused}
	if st.UpdatedAt != nil {
		v.Since = time.Time(*st.UpdatedAt).UTC().Format("2006-01-02 15:04 UTC")
	}
	return v
}

func handleWorkGet(w http.ResponseWriter, r *http.Request, t target) {
	if !workServed(t) {
		writeFragmentTemplate(w, workTemplates(), "work_panel", WorkView{})
		return
	}
	var st ops.WorkPauseState
	if err := t.c.CallOp(r, ops.OpWorkerPauseState, ops.WorkerPauseStateArgs{WorkerID: t.worker.ID}, &st); err != nil {
		writeFragmentTemplate(w, workTemplates(), "work_panel", WorkView{})
		return
	}
	writeFragmentTemplate(w, workTemplates(), "work_panel", workViewOf(t, st))
}

func handleWorkResume(w http.ResponseWriter, r *http.Request, t target) {
	if !workServed(t) {
		v := WorkView{WorkerID: t.worker.ID, Worker: t.worker.Name, URL: WorkPath(t.worker.ID), Show: true}
		v.Results = []ActionResult{{Label: "Resume work", Kind: "danger", Summary: "This worker is offline or cannot resume work from the Hub; resume it on the device."}}
		writeFragmentTemplate(w, workTemplates(), "work_panel", v)
		return
	}
	var st ops.WorkPauseState
	if err := t.c.CallOp(r, ops.OpWorkerResumeWork, ops.WorkerResumeWorkArgs{WorkerID: t.worker.ID}, &st); err != nil {
		v := workViewOf(t, ops.WorkPauseState{Paused: true})
		v.Results = []ActionResult{{Label: "Resume work", Kind: "danger", Summary: failureText(err)}}
		writeFragmentTemplate(w, workTemplates(), "work_panel", v)
		return
	}
	v := workViewOf(t, st)
	v.Show = true
	if st.Paused {
		v.Results = []ActionResult{{Label: "Resume work", Kind: "danger", Summary: "The worker still reports work paused."}}
	} else {
		v.Results = []ActionResult{{Label: "Resume work", Kind: "info", Summary: "Work is resumed: the worker takes new work again."}}
	}
	writeFragmentTemplate(w, workTemplates(), "work_panel", v)
}

func init() {
	RegisterRoute(Route{Pattern: "GET " + pathWorkPattern, Handler: sessionRoute(handleWorkGet)})
	RegisterRoute(Route{Pattern: "POST " + pathWorkPattern, Handler: sessionRoute(handleWorkResume)})
}
