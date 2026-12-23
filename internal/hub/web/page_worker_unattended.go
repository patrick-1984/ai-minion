package web

// The Unattended panel of the Worker detail page (remote management, contract
// C1): an administrator assigns the Unattended preset to an approved Android
// Worker, or removes it, with one action (worker_unattended_set). The Hub
// stores it with the administrator and the time and tells the Worker; the
// app reads it. Assigning it also allows hidden sessions on the Worker where
// it has no own choice and the Hub setting is user-controlled; a refusal that
// stays in force is shown in the result. The owner sees the state.

import (
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"sync"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

const pathWorkerUnattendedPattern = "/w/{worker}/unattended"

// WorkerUnattendedPath is the Unattended panel of a Worker: GET renders it,
// POST (CSRF-checked, unattended=true|false) changes it.
func WorkerUnattendedPath(worker string) string {
	return "/w/" + url.PathEscape(worker) + "/unattended"
}

// WorkerUnattendedView is what the "worker_unattended_panel" fragment sees.
type WorkerUnattendedView struct {
	WorkerID   string
	Worker     string
	URL        string
	Unattended bool
	// State is where the last change is on the device (D10); "" for none.
	State string
	// Admin is whether this person may change it.
	Admin bool
	// Refused is why a new session on this Worker is refused now for the
	// viewer, "" when it is not: the preset allows hidden sessions only
	// where the Hub setting and the Worker's own choice do.
	Refused string
	Results []ActionResult
}

var workerUnattendedTemplates = sync.OnceValue(func() *template.Template {
	return template.Must(template.ParseFS(templateFiles, "templates/worker_unattended.html"))
})

func workerUnattendedView(r *http.Request, t target) WorkerUnattendedView {
	v := WorkerUnattendedView{WorkerID: t.worker.ID, Worker: t.worker.Name, URL: WorkerUnattendedPath(t.worker.ID),
		Unattended: t.worker.Unattended, State: t.worker.UnattendedState, Admin: isAdminRequest(r)}
	if v.Unattended {
		v.Refused = t.worker.NewSessionRefused
	}
	if v.Worker == "" {
		v.Worker = t.worker.ID
	}
	return v
}

func handleWorkerUnattendedGet(w http.ResponseWriter, r *http.Request, t target) {
	writeFragmentTemplate(w, workerUnattendedTemplates(), "worker_unattended_panel", workerUnattendedView(r, t))
}

func handleWorkerUnattendedSet(w http.ResponseWriter, r *http.Request, t target) {
	if !isAdminRequest(r) {
		v := workerUnattendedView(r, t)
		v.Results = []ActionResult{{Label: "Unattended", Kind: "danger", Summary: "Only an administrator can change the Unattended preset of this worker."}}
		writeFragmentTemplate(w, workerUnattendedTemplates(), "worker_unattended_panel", v)
		return
	}
	on, _ := strconv.ParseBool(r.PostForm.Get("unattended"))
	args := ops.WorkerUnattendedSetArgs{WriteArgs: newWriteArgs(), WorkerID: t.worker.ID, Unattended: on}
	var res ops.WriteResult
	ar := ActionResult{Label: "Unattended", Kind: "info"}
	if err := t.c.CallOp(r, ops.OpWorkerUnattendedSet, args, &res); err != nil {
		ar.Kind, ar.Summary = "danger", failureText(err)
	} else {
		if on {
			ar.Summary = "Saved: this worker is unattended on the Hub."
		} else {
			ar.Summary = "Saved: this worker is no longer unattended on the Hub."
		}
		for _, wn := range res.Warnings {
			ar.Kind = "warning"
			ar.Warnings = append(ar.Warnings, wn.Message)
		}
		if fresh, _, operate, err := resolveWorker(r, t.c); err == nil {
			t.worker, t.operate = fresh, operate
		}
	}
	v := workerUnattendedView(r, t)
	v.Results = []ActionResult{ar}
	writeFragmentTemplate(w, workerUnattendedTemplates(), "worker_unattended_panel", v)
}

func init() {
	RegisterRoute(Route{Pattern: "GET " + pathWorkerUnattendedPattern, Handler: sessionRoute(handleWorkerUnattendedGet)})
	RegisterRoute(Route{Pattern: "POST " + pathWorkerUnattendedPattern, Handler: sessionRoute(handleWorkerUnattendedSet)})
}
