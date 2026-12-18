package web

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

const maxSavedMonitorTargets = 50

func (m usageMonitorView) SavedTarget(action string) string {
	if m.FirstAccount {
		return ""
	}
	binding := m.Binding
	if action == "resume" || action == "resume_and_update" {
		binding = m.ResumeBinding
	}
	target := strings.Join([]string{action, m.WorkerID, m.SessionID, m.Revision, m.AccountID, binding}, "|")
	if _, err := decodeSavedMonitorTarget(target); err != nil {
		return ""
	}
	return target
}

func decodeSavedMonitorTarget(target string) (ops.UsageMonitorSetArgs, error) {
	fields := strings.SplitN(target, "|", 7)
	if len(fields) != 6 || fields[0] == "" {
		return ops.UsageMonitorSetArgs{}, errors.New("invalid saved monitor target")
	}
	a := ops.UsageMonitorSetArgs{SavedAction: fields[0], WorkerID: fields[1], SessionID: fields[2],
		Revision: fields[3], AccountID: fields[4], Binding: fields[5], Enabled: true}
	if a.SavedAction == "updates_on" || a.SavedAction == "resume_and_update" {
		a.AutoUpdate = new(true)
	}
	return a, a.Validate()
}

func savedMonitorSelections(targets []string, worker string) ([]ops.UsageMonitorSetArgs, error) {
	if len(targets) == 0 || len(targets) > maxSavedMonitorTargets {
		return nil, fmt.Errorf("select between 1 and %d saved monitors", maxSavedMonitorTargets)
	}
	seen := make(map[usageMonitorKey]bool, len(targets))
	selections := make([]ops.UsageMonitorSetArgs, 0, len(targets))
	for i, target := range targets {
		a, err := decodeSavedMonitorTarget(target)
		if err != nil {
			return nil, errors.New("reload Subscription monitors to select current saved sessions")
		}
		if worker != "" && a.WorkerID != worker {
			return nil, errors.New("choose only monitors on the filtered Worker")
		}
		key := usageMonitorKey{workerID: a.WorkerID, sessionID: a.SessionID}
		if seen[key] {
			return nil, errors.New("select each saved monitor once")
		}
		if i > 0 && (a.AutoUpdate == nil) != (selections[0].AutoUpdate == nil) {
			return nil, errors.New("submit resuming without updates separately from enabling updates")
		}
		seen[key] = true
		selections = append(selections, a)
	}
	return selections, nil
}

type savedMonitorFailure struct {
	Selection int
	Reason    string
}

type savedMonitorReceipt struct {
	Success  string
	Failure  string
	Rejected []savedMonitorFailure
}

var savedMonitorReceiptTemplate = template.Must(template.New("saved-monitor-receipt").Parse(`
{{with .Success}}<p class="notice notice-positive" role="status">{{.}}</p>{{end}}
{{with .Failure}}<div class="form-error" role="alert"><p>{{.}}</p>
{{if $.Rejected}}<ul>{{range $.Rejected}}<li>Selection {{.Selection}}. {{.Reason}}</li>{{end}}</ul>{{end}}
</div>{{end}}`))

func applySavedMonitors(w http.ResponseWriter, r *http.Request, c OpCaller) {
	form := r.PostForm
	if !usagePrivate(r) || r.Method != http.MethodPost || r.URL.Path != usagePath+"/monitor" ||
		form.Get("view") != "monitors" || form.Get("monitor_action") != "saved" {
		writeResultError(w, "Manage saved monitors from Subscription monitors in your own signed-in account.")
		return
	}
	worker := form.Get("filter_worker")
	if form.Get("filter_bucket") != "" || worker != "" && !ops.ValidUUIDv7(worker) {
		writeSavedMonitorReceipt(w, r, "", savedMonitorReceipt{Failure: "Reload Subscription monitors to review the current filter."})
		return
	}
	selections, err := savedMonitorSelections(form["monitor_target"], worker)
	if err != nil {
		writeSavedMonitorReceipt(w, r, worker, savedMonitorReceipt{Failure: "Could not apply the selection. Please " + err.Error() + "."})
		return
	}
	var receipt savedMonitorReceipt
	resumed, updates := 0, 0
	for i, selection := range selections {
		if r.Context().Err() != nil {
			receipt.Rejected = append(receipt.Rejected, savedMonitorFailure{i + 1, "The request ended before this change could be sent."})
			continue
		}
		var result ops.UsageMonitorSetResult
		err := c.CallOp(r, ops.OpUsageMonitorSet, selection, &result)
		if err == nil && result.Enabled {
			if selection.SavedAction != "updates_on" {
				resumed++
			}
			if selection.AutoUpdate != nil {
				updates++
			}
			continue
		}
		receipt.Rejected = append(receipt.Rejected, savedMonitorFailure{i + 1, savedMonitorFailureReason(err)})
	}
	count := func(n int) string {
		if n == 1 {
			return "1 monitor"
		}
		return fmt.Sprintf("%d monitors", n)
	}
	if resumed > 0 {
		receipt.Success = "Resumed " + count(resumed) + ". "
	}
	if updates > 0 {
		receipt.Success += "Enabled auto-updates for " + count(updates) + ". "
	}
	if receipt.Success != "" {
		receipt.Success += "No new private Haiku permission was granted."
	}
	if len(receipt.Rejected) > 0 {
		receipt.Failure = fmt.Sprintf("Could not confirm %d of %d selected monitor requests. Review the current selections before trying again.", len(receipt.Rejected), len(selections))
	}
	writeSavedMonitorReceipt(w, r, worker, receipt)
}

func savedMonitorFailureReason(err error) string {
	var op *OpError
	if errors.As(err, &op) {
		switch op.Status {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
			return "The saved selection is unavailable."
		case http.StatusBadRequest, http.StatusConflict, http.StatusUnprocessableEntity:
			if op.Message != "" {
				return failureText(op)
			}
		}
	}
	return "The Hub did not confirm the change."
}

func writeSavedMonitorReceipt(w http.ResponseWriter, r *http.Request, worker string, receipt savedMonitorReceipt) {
	if r.Header.Get("HX-Request") == "true" {
		if receipt.Success != "" {
			w.Header().Set("HX-Trigger", "usage-monitor-changed")
		}
		writeFragmentTemplate(w, savedMonitorReceiptTemplate, "saved-monitor-receipt", receipt)
		return
	}
	if receipt.Success != "" {
		AddFlash(w, r, FlashInfo, receipt.Success)
	}
	if receipt.Failure != "" {
		AddFlash(w, r, FlashWarning, receipt.Failure)
	}
	usageReload(w, r, usageURL("monitors", worker, "", ""))
}
