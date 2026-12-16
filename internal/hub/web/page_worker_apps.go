package web

// The "Install an app from Minion files" panel of the Worker detail page
// (app_install, v0.25.0): for the owner of an Android Worker and
// administrators. It lists the .apk files and folders of the Worker's Minion
// files folder (app_install_status), with an Install button each, and the
// install jobs with their id, phase, cause and next action (AND-19). While a
// job runs, the panel polls the Worker by that job's id (static
// apps-poll.js; 204 when nothing changed). The panel renders nothing for a
// Worker that does not announce app.install.v1. The Hub's authorization of
// app_install decides again on every call.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

const pathWorkerAppsPattern = "/w/{worker}/apps"

// WorkerAppsPath is the app install panel of a Worker: GET renders it, POST
// (CSRF-checked) installs one APK.
func WorkerAppsPath(worker string) string {
	return "/w/" + url.PathEscape(worker) + "/apps"
}

// WorkerAppsView is what the "worker_apps_panel" fragment sees.
type WorkerAppsView struct {
	// Show is false when the Worker cannot install apps or the person may
	// not: the panel is left out.
	Show     bool
	WorkerID string
	Worker   string
	URL      string
	Status   ops.AppInstallStatus
	// Last is the outcome of the last attempt, in words; empty without one.
	Last *AppOutcomeView
	// Job is the job the panel follows (the one just submitted or asked
	// for by id), Jobs every listed job, in words.
	Job  *AppOutcomeView
	Jobs []AppOutcomeView
	// PollURL is set while a job runs: the panel asks again by that id.
	PollURL string
	// UpURL, DirURLs and MoreURL navigate the folders (AND-36).
	UpURL   string
	DirURLs []AppDirLink
	MoreURL string
	// LimitText says the largest APK that can be pushed and installed now.
	LimitText string
	// Submission is the submission id of the rendered form.
	Submission string
	Error      string
	Results    []ActionResult
}

// AppDirLink is one subfolder of the listed folder.
type AppDirLink struct {
	Path string
	URL  string
}

// AppOutcomeView is one install outcome as the panel shows it.
type AppOutcomeView struct {
	ops.AppInstallResult
	// Text is the outcome in words.
	Text string
	// Kind is the flash colour: info, warning or danger.
	Kind string
	// Running says the job has not finished.
	Running bool
}

var workerAppsTemplates = sync.OnceValue(func() *template.Template {
	return template.Must(template.ParseFS(templateFiles, "templates/worker_apps.html"))
})

// workerInstallsApps reports whether w can install apps through the Hub: it
// announced app.install.v1 and serves app_install.
func workerInstallsApps(w ops.WorkerInfo) bool {
	return proto.HasFeature(w.Features, proto.FeatureAppInstallV1) && slices.Contains(w.Ops, ops.OpAppInstall)
}

// appName is the name of the app of an outcome: its label, its package, or
// the file.
func appName(r ops.AppInstallResult) string {
	switch {
	case r.Label != "":
		return r.Label
	case r.Package != "":
		return r.Package
	case r.Path != "":
		return r.Path
	}
	return "the app"
}

// appOutcome puts an install outcome into words.
func appOutcome(r ops.AppInstallResult) AppOutcomeView {
	v := AppOutcomeView{AppInstallResult: r, Kind: "info", Running: !appJobDone(r)}
	name := appName(r)
	withReason := func(s string) string {
		if r.Reason != "" {
			return s + ": " + r.Reason
		}
		return s
	}
	switch r.Outcome {
	case ops.AppInstallInstalled:
		v.Text = name + " is installed."
	case ops.AppInstallAlreadyInstalled:
		v.Text = name + " is already installed at this version."
	case ops.AppInstallNeedsConfirmation:
		v.Kind = "warning"
		v.Text = "Android asks to confirm the install of " + name + " on the device: its own confirmation opens when the Minion screen is open, or from the Minion notification."
	case ops.AppInstallInstalling:
		v.Text = name + " is being installed. This panel shows the outcome when the Worker reports it."
		if r.Phase == ops.AppJobQueued {
			v.Text = name + " is queued on the Worker."
		}
	case ops.AppInstallRefused:
		v.Kind = "danger"
		v.Text = withReason("Refused")
	case ops.AppInstallFailed:
		v.Kind = "danger"
		v.Text = withReason("Failed")
	default:
		v.Kind = "warning"
		v.Text = withReason("Unknown outcome " + r.Outcome)
	}
	return v
}

// appJobDone reports whether an outcome is final (a result without a phase,
// from a Worker without jobs, is final unless it is installing or waits for
// the device).
func appJobDone(r ops.AppInstallResult) bool {
	if r.Phase != "" {
		return ops.AppJobFinal(r.Phase)
	}
	return r.Outcome != ops.AppInstallInstalling && r.Outcome != ops.AppInstallNeedsConfirmation
}

// workerJobs reports whether w has the install jobs (lookup by id, folders).
func workerJobs(w ops.WorkerInfo) bool {
	return proto.HasFeature(w.Features, proto.FeatureAppInstallJobsV1)
}

func workerAppsView(r *http.Request, t target) WorkerAppsView {
	return workerAppsViewFor(r, t, r.URL.Query().Get("job"), r.URL.Query().Get("dir"), r.URL.Query().Get("cursor"))
}

// workerAppsViewFor builds the panel following job (by id, "" none) and
// listing dir from cursor.
func workerAppsViewFor(r *http.Request, t target, job, dir, cursor string) WorkerAppsView {
	v := WorkerAppsView{Show: t.operate && workerInstallsApps(t.worker), WorkerID: t.worker.ID, Worker: t.worker.Name,
		URL: WorkerAppsPath(t.worker.ID), Submission: newSubmission()}
	if v.Worker == "" {
		v.Worker = t.worker.ID
	}
	if !v.Show {
		return v
	}
	if !t.worker.Online {
		v.Error = "The worker is offline, so its Minion files folder cannot be read."
		return v
	}
	args := ops.AppInstallStatusArgs{WorkerID: t.worker.ID}
	if workerJobs(t.worker) {
		args.ID, args.Dir, args.Cursor = job, dir, cursor
		if (ops.AppInstallStatusArgs{ID: job, Dir: dir, Cursor: cursor}).Validate() != nil {
			args.ID, args.Dir, args.Cursor = "", "", ""
		}
	}
	var st ops.AppInstallStatus
	if err := t.c.CallOp(r, ops.OpAppInstallStatus, args, &st); err != nil {
		var pe *proto.Error
		if errors.As(err, &pe) && pe.Code == proto.CodeUnsupportedOp {
			v.Error = "This worker does not offer app installs (its version is older, or it is not the Android app)."
		} else {
			v.Error = failureText(err)
		}
		return v
	}
	v.Status = st
	if st.Last != nil {
		o := appOutcome(*st.Last)
		v.Last = &o
	}
	running := ""
	for _, j := range st.Jobs {
		o := appOutcome(j)
		v.Jobs = append(v.Jobs, o)
		if o.Running && running == "" {
			running = j.JobID
		}
	}
	if st.Job != nil {
		o := appOutcome(*st.Job)
		v.Job = &o
		if o.Running {
			running = st.Job.JobID
		}
	}
	if running != "" {
		q := url.Values{"job": {running}}
		if args.Dir != "" {
			q.Set("dir", args.Dir)
		}
		v.PollURL = v.URL + "?" + q.Encode()
	}
	if args.Dir != "" {
		up := ""
		if i := strings.LastIndex(args.Dir, "/"); i > 0 {
			up = args.Dir[:i]
		}
		v.UpURL = v.URL + "?" + url.Values{"dir": {up}}.Encode()
	}
	for _, d := range st.Dirs {
		v.DirURLs = append(v.DirURLs, AppDirLink{Path: d, URL: v.URL + "?" + url.Values{"dir": {d}}.Encode()})
	}
	if st.NextCursor != "" {
		v.MoreURL = v.URL + "?" + url.Values{"dir": {args.Dir}, "cursor": {st.NextCursor}}.Encode()
	}
	if l := st.Limits; l != nil && l.FreeBytes > 0 {
		v.LimitText = "An APK of up to " + formatBytes(l.MaxUploadBytes) + " can be copied here and installed now (" +
			formatBytes(l.FreeBytes) + " free on the device)."
	}
	return v
}

// writeAppsPanel writes the panel; a poll (v set) whose answer did not change
// is 204 No Content, which htmx keeps as it is.
func writeAppsPanel(w http.ResponseWriter, r *http.Request, v WorkerAppsView) {
	t := workerAppsTemplates()
	poll, sub := v.PollURL, v.Submission
	// The version leaves out what changes on every render.
	v.PollURL, v.Submission = "", ""
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "worker_apps_panel", v); err != nil {
		http.Error(w, "the answer could not be rendered", http.StatusInternalServerError)
		return
	}
	sum := sha256.Sum256(buf.Bytes())
	version := hex.EncodeToString(sum[:8])
	if r.Method == http.MethodGet && r.URL.Query().Get("v") == version && len(v.Results) == 0 {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	v.Submission = sub
	if poll != "" {
		v.PollURL = poll + "&v=" + version
	}
	writeFragmentTemplate(w, t, "worker_apps_panel", v)
}

func handleWorkerAppsGet(w http.ResponseWriter, r *http.Request, t target) {
	writeAppsPanel(w, r, workerAppsView(r, t))
}

func handleWorkerAppsInstall(w http.ResponseWriter, r *http.Request, t target) {
	ar := ActionResult{Label: "Install", Kind: "info"}
	followJob := ""
	path := strings.TrimSpace(r.PostFormValue("path"))
	// A listed file with its digest: the install binds those bytes (gate B
	// finding 3).
	digest := ""
	if pick := r.PostFormValue("pick"); pick != "" {
		if sum, p, ok := strings.Cut(pick, ":"); ok {
			digest, path = sum, strings.TrimSpace(p)
		}
	}
	switch {
	case !t.operate:
		ar.Kind, ar.Summary = "danger", "Only the owner of this worker, or an administrator, can install apps on it."
	case !workerInstallsApps(t.worker):
		ar.Kind, ar.Summary = "danger", "This worker does not offer app installs."
	case ops.ValidAppInstallPath(path) != nil || (ops.AppInstallArgs{Path: path, SHA256: digest}).Validate() != nil:
		ar.Kind, ar.Summary = "danger", "Choose an .apk file of the Minion files folder."
	default:
		// One explicit Install means install (AND-15): a new app or an update,
		// no tick and no second question.
		args := ops.AppInstallArgsFor(t.worker.ID, path, ops.AppInstallIntentInstall)
		if digest == "" {
			// A file the listing did not hash within its budget: the
			// Worker hashes it now, so the install is still bound to the
			// chosen bytes (recheck residual 03).
			var st ops.AppInstallStatus
			if err := t.c.CallOp(r, ops.OpAppInstallStatus, ops.AppInstallStatusArgs{WorkerID: t.worker.ID, Hash: path}, &st); err == nil &&
				st.Hashed != nil && st.Hashed.Path == path {
				digest = st.Hashed.SHA256
			}
		}
		args.SHA256 = digest
		// The form's submission id: a repeated POST of the same form (a
		// double click, a retry) answers with the same job (AND-06).
		if sub := r.PostFormValue("submission"); validSubmission(sub) {
			args.SubmissionID = sub
		}
		var res ops.AppInstallResult
		if err := t.c.CallOp(r, ops.OpAppInstall, args, &res); err != nil {
			ar.Kind, ar.Summary = "danger", failureText(err)
		} else {
			if res.Path == "" {
				res.Path = path
			}
			o := appOutcome(res)
			ar.Kind, ar.Summary = o.Kind, o.Text
			if res.JobID != "" {
				ar.Summary += " Job " + res.JobID + "."
				followJob = res.JobID
			}
		}
	}
	v := workerAppsViewFor(r, t, followJob, strings.TrimSpace(r.PostFormValue("dir")), "")
	v.Results = []ActionResult{ar}
	writeAppsPanel(w, r, v)
}

// validSubmission accepts a form's submission id (letters, digits, "-").
func validSubmission(s string) bool {
	return s != "" && ops.AppInstallArgs{Path: "x.apk", SubmissionID: s}.Validate() == nil
}

// newSubmission is a fresh submission id for a rendered form.
func newSubmission() string { return strings.ReplaceAll(ops.NewUUIDv7(), "-", "") }

func init() {
	RegisterRoute(Route{Pattern: "GET " + pathWorkerAppsPattern, Handler: sessionRoute(handleWorkerAppsGet)})
	RegisterRoute(Route{Pattern: "POST " + pathWorkerAppsPattern, Handler: sessionRoute(handleWorkerAppsInstall)})
}
