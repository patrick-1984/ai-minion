package web

// The Diagnostics panel of the Worker detail page (Android hands-off plan,
// AND-08, AND-10, AND-29, AND-32 and contract C2): what the Hub knows of the
// Worker's connection and device, live while it is connected and last known
// while it is offline (worker_diag_status), and one action that reads the
// Worker's diagnostics journal of the last hour (worker_logs, read-only,
// independent of remote debug). The owner of the Worker or an administrator;
// each journal read is a CSRF-checked POST and audited by the Hub.

import (
	"html/template"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

const pathDiagPattern = "/w/{worker}/diag"

// DiagPath is the Diagnostics panel of a Worker.
func DiagPath(worker string) string { return "/w/" + url.PathEscape(worker) + "/diag" }

// DiagView is what the "diag_panel" fragment sees.
type DiagView struct {
	WorkerID string
	Worker   string
	URL      string
	// Note says why the panel shows nothing.
	Note   string
	Status ops.WorkerDiagStatusResult
	// Reconnect is the person's text of Status.Reconnect.
	Reconnect string
	// Observed and Cause are the texts of the last disconnect.
	Observed string
	Cause    string
	// Records are the journal records read by the action; Read is set once
	// read. Partial and Truncated come from the read; Before reads older.
	Read      bool
	Records   []proto.DiagRecord
	Partial   bool
	Truncated bool
	Before    string
	Results   []ActionResult
}

var diagTemplates = sync.OnceValue(func() *template.Template {
	return template.Must(template.New("worker_diag.html").Funcs(template.FuncMap{
		"stamp": func(t *ops.Timestamp) string {
			if t == nil {
				return ""
			}
			return time.Time(*t).UTC().Format("2006-01-02 15:04:05 UTC")
		},
		"stampv": func(t ops.Timestamp) string { return time.Time(t).UTC().Format("2006-01-02 15:04:05 UTC") },
	}).ParseFS(templateFiles, "templates/worker_diag.html"))
})

// observedText is the person's text of an observed transport reason.
func observedText(code string) string {
	switch code {
	case ops.ObservedEOF:
		return "the connection ended (EOF)"
	case ops.ObservedKeepalive:
		return "no traffic from the Worker (keepalive timeout)"
	case ops.ObservedReset:
		return "the connection was reset"
	case ops.ObservedClosed:
		return "the connection was closed"
	case ops.ObservedHubStop:
		return "the Hub stopped"
	case "":
		return ""
	}
	return "connection error"
}

// causeText is the person's text of a confirmed cause.
func causeText(rec *ops.WorkerDisconnect) string {
	if rec == nil {
		return ""
	}
	what := map[string]string{
		proto.ClosingStop: "stopped on the device", proto.ClosingRestart: "restart", proto.ClosingPause: "paused on the device",
		proto.ClosingUpdate: "update", proto.ClosingEnrollmentChanged: "enrollment changed on the device",
	}[rec.Cause]
	if what == "" {
		return "unknown (nothing confirmed a cause)"
	}
	switch rec.CauseSource {
	case ops.CauseSourceNotice:
		return what + " (the Worker said so before it closed)"
	case ops.CauseSourceJournal:
		return what + " (from the Worker's journal after it reconnected)"
	}
	return what
}

func reconnectText(s ops.WorkerDiagStatusResult) string {
	switch s.Reconnect {
	case ops.ReconnectConnected:
		return "Connected"
	case ops.ReconnectLocalAction:
		return "Action on the device needed: " + s.ReconnectReason
	}
	if s.ReconnectReason != "" {
		return "Reconnects by itself: " + s.ReconnectReason
	}
	return "Reconnects by itself"
}

// diagView reads the status of the panel.
func diagView(r *http.Request, t target) DiagView {
	v := DiagView{WorkerID: t.worker.ID, Worker: t.worker.Name, URL: DiagPath(t.worker.ID)}
	if !t.operate {
		v.Note = "Only the owner of this worker, or an administrator, can see its diagnostics."
		return v
	}
	if err := t.c.CallOp(r, ops.OpWorkerDiagStatus, ops.WorkerDiagStatusArgs{WorkerID: t.worker.ID}, &v.Status); err != nil {
		v.Note = "The diagnostics could not be read: " + failureText(err)
		return v
	}
	v.Reconnect = reconnectText(v.Status)
	if d := v.Status.LastDisconnect; d != nil {
		v.Observed, v.Cause = observedText(d.Observed), causeText(d)
	}
	return v
}

func handleDiagGet(w http.ResponseWriter, r *http.Request, t target) {
	writeFragmentTemplate(w, diagTemplates(), "diag_panel", diagView(r, t))
}

// handleDiagRead reads the journal of the last hour (one page; before reads
// the older records).
func handleDiagRead(w http.ResponseWriter, r *http.Request, t target) {
	v := diagView(r, t)
	if v.Note != "" {
		writeFragmentTemplate(w, diagTemplates(), "diag_panel", v)
		return
	}
	var res ops.WorkerLogsResult
	args := ops.WorkerLogsArgs{WorkerID: t.worker.ID, Lines: 1, Records: ops.DefaultDiagRecords, Before: r.PostForm.Get("before")}
	if err := t.c.CallOp(r, ops.OpWorkerLogs, args, &res); err != nil {
		v.Results = []ActionResult{{Label: "Diagnostics", Kind: "danger", Summary: debugFailure(err)}}
	} else if res.Diag == nil {
		v.Results = []ActionResult{{Label: "Diagnostics", Kind: "info", Summary: "This worker keeps no diagnostics journal; update it to read its last hour remotely."}}
	} else {
		v.Read, v.Records, v.Partial, v.Truncated, v.Before = true, res.Diag.Records, res.Diag.Partial, res.Diag.Truncated, res.Diag.NextBefore
	}
	writeFragmentTemplate(w, diagTemplates(), "diag_panel", v)
}

func init() {
	RegisterRoute(Route{Pattern: "GET " + pathDiagPattern, Handler: sessionRoute(handleDiagGet)})
	RegisterRoute(Route{Pattern: "POST " + pathDiagPattern, Handler: sessionRoute(handleDiagRead)})
}
