package web

import (
	"net/http"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

type usageMonitorKey struct {
	workerID  string
	sessionID string
}

type usageMonitorView struct {
	ops.UsageMonitor
	WorkerName  string
	NativeLabel string
	Mode        string
	CanMark     bool
	CanMaintain bool
}

type usageMonitors struct {
	sessions          map[usageMonitorKey]usageMonitorView
	SavedMonitors     []usageMonitorView
	CandidateMonitors []usageMonitorView
	MonitorAlerts     []usageMonitorView
}

func newUsageMonitors(private bool, owner string, workers []ops.WorkerInfo, rows ops.UsageListResult) usageMonitors {
	if !private || owner == "" {
		return usageMonitors{}
	}
	ownWorkers := make(map[string]ops.WorkerInfo)
	for _, worker := range workers {
		if worker.OwnerID == owner {
			ownWorkers[worker.ID] = worker
		}
	}
	monitors := usageMonitors{sessions: make(map[usageMonitorKey]usageMonitorView)}
	for _, row := range rows.Sessions {
		key := usageMonitorKey{workerID: row.WorkerID, sessionID: row.ID}
		worker, owned := ownWorkers[row.WorkerID]
		if !owned || row.StoppedAt != nil || row.ID == "" || (row.Harness != "claude" && row.Harness != "codex") {
			continue
		}
		monitors.sessions[key] = usageMonitorView{
			UsageMonitor: ops.UsageMonitor{
				WorkerID: row.WorkerID, SessionID: row.ID, Name: row.Name,
				AccountID: row.AccountID, Binding: row.MonitorBinding, Harness: row.Harness,
				AuthMode: row.AuthMode, Provider: row.Provider,
			},
			WorkerName: worker.Name, NativeLabel: row.NativeLabel, CanMark: true,
			Mode: usageMonitorMode(row, worker),
		}
	}

	for _, monitor := range rows.Monitors {
		worker := ownWorkers[monitor.WorkerID]
		view := usageMonitorView{UsageMonitor: monitor, WorkerName: worker.Name, NativeLabel: monitor.NativeLabel}
		if view.Name == "" {
			view.Name = "Session unavailable"
		}
		if view.WorkerName == "" {
			view.WorkerName = "Worker unavailable"
		}
		key := usageMonitorKey{workerID: monitor.WorkerID, sessionID: monitor.SessionID}
		current := monitors.sessions[key]
		if current.NativeLabel != "" && current.AccountID == monitor.AccountID && current.Binding == monitor.Binding {
			view.NativeLabel = current.NativeLabel
		}
		view.CanMaintain = monitor.AuthMode == "subscription" && monitor.AccountID != "" && monitor.Binding != "" &&
			proto.HasFeature(worker.Features, proto.FeatureUsageMaintenanceV1) && !view.Retired() && !monitor.LoginRequired
		monitors.sessions[key] = view
		monitors.SavedMonitors = append(monitors.SavedMonitors, view)
		if monitor.LoginRequired && !view.Retired() {
			monitors.MonitorAlerts = append(monitors.MonitorAlerts, view)
		}
	}
	for _, row := range rows.Sessions {
		if monitor := monitors.MonitorFor(row); monitor.CanMark {
			monitors.CandidateMonitors = append(monitors.CandidateMonitors, monitor)
		}
	}
	return monitors
}

func usageMonitorMode(row ops.UsageSessionRow, worker ops.WorkerInfo) string {
	switch {
	case row.CustomEndpoint || row.Endpoint != "" || row.AuthMode == "api":
		return "Passive tracking for API keys and custom endpoints. Automatic quota checks, refresh prompts and sign-in alerts are unavailable."
	case row.AuthMode == "subscription" && row.Harness == "codex" && row.AccountID != "":
		return "Uses a native quota reading when available. Sign-in alerts require a verified account check."
	case row.AuthMode != "subscription" || row.Harness != "claude" || row.Provider != "Anthropic":
		return "Passive tracking for this access type. Automatic quota refresh and sign-in alerts are unavailable."
	case !worker.Online:
		return "The Worker is offline. Refresh and sign-in checks wait for it to reconnect."
	case !proto.HasFeature(worker.Features, proto.FeatureUsageMonitorV1):
		return "Passive tracking on this Worker version. Update the Worker and select the session again for guarded refresh and sign-in checks."
	case row.AccountID == "" || row.MonitorBinding == "":
		return "Passive tracking for this selection. Select it again after the session reports a verified subscription to enable refresh and sign-in checks."
	default:
		return "May send a short refresh prompt to this Claude Code session when it is eligible."
	}
}

func (m usageMonitors) MonitorFor(row ops.UsageSessionRow) usageMonitorView {
	return m.sessions[usageMonitorKey{workerID: row.WorkerID, sessionID: row.ID}]
}

func (p usagePage) MonitorPrompt() string { return ops.UsageMonitorPrompt }

// Retired monitors can be removed or selected again. Signing in to
// another process or account cannot reactivate the original selection.
func (m usageMonitorView) Retired() bool {
	switch m.Status {
	case "ended", "reselect", "changed", "forbidden":
		return true
	case "paused":
		return m.NextCheck == 0
	}
	return false
}

func (m usageMonitorView) StatusLabel() string {
	if m.LoginRequired && !m.Retired() {
		return "Sign in again"
	}
	switch m.Status {
	case "pending", "":
		return "Waiting for a check"
	case "checking":
		return "Checking eligibility"
	case "ready":
		return "Subscription is signed in"
	case "native":
		return "Native quota check available"
	case "fresh":
		return "Recent quota reading"
	case "recent":
		return "Recent session activity"
	case "cooldown":
		return "Waiting between refreshes"
	case "awaiting":
		return "Waiting for a new usage reading"
	case "uncertain":
		return "No new quota reading confirmed. Automatic prompts are on hold."
	case "exhausted":
		return "Reported quota is exhausted"
	case "ended":
		return "Session ended"
	case "offline":
		return "Worker is offline"
	case "paused":
		if m.Retired() {
			return "Paused after restore. Stop monitoring and select this session again to resume."
		}
		return "Usage collection is paused"
	case "forbidden":
		return "Session access is unavailable"
	case "changed", "reselect":
		return "Session or account changed. Stop monitoring and select the current session."
	case "worker_update":
		return "Passive tracking. Update the Worker and select the session again for guarded refresh and sign-in checks."
	case "no_reading":
		return "Waiting for a first quota reading. Complete one normal turn in this session."
	case "failed":
		return "Last check failed"
	case "signed_out":
		return "Subscription is signed out"
	case "busy":
		return "Session is busy"
	case "not_shared":
		return "Session does not allow refresh prompts"
	case "no_exporter":
		return "Claude Code usage exporter is unavailable"
	case "needs_turn":
		return "Waiting for a recent completed turn with a working status line and activity hooks."
	case "terminal_upgrade":
		return "Sign-in checks only. Automatic prompts require tmux 3.1 or later."
	case "editor_unavailable":
		return "The Worker cannot verify an empty Claude Code prompt. No input sent."
	case "unsupported":
		return "Passive tracking for this access type. Automatic quota refresh and sign-in alerts are unavailable."
	default:
		return "Refresh check unavailable"
	}
}

func (m usageMonitorView) MaintenanceLabel() string {
	if !m.AutoUpdate {
		return "Automatic update off"
	}
	switch m.UpdateStatus {
	case "", "off", "pending":
		return "Waiting for a maintenance check"
	case "checking":
		return "Checking for a newer version"
	case "current":
		return "Running the latest supported version"
	case "busy":
		return "Waiting for a safe time to update and restart"
	case "installed":
		return "Update installed. Waiting for a verified restart."
	case "resumed":
		if m.Harness == "codex" {
			return "Codex reader restart verified"
		}
		return "Update and restart verified"
	case "offline":
		return "Worker is offline"
	case "worker_update":
		return "Update the Worker to enable maintenance"
	case "unsupported":
		return "This installation cannot update automatically"
	case "not_shared":
		return "Waiting for the selected session to allow maintenance"
	case "signed_out":
		return "Sign in to this subscription to resume maintenance"
	case "changed":
		return "Maintenance paused after a session or account change"
	case "uncertain":
		return "Maintenance paused until the running session can be verified"
	case "failed":
		return "Last maintenance attempt failed"
	default:
		return "Maintenance check unavailable"
	}
}

type usageMonitorForm struct {
	Page    usagePage
	Monitor usageMonitorView
}

func (p usagePage) MonitorForm(monitor usageMonitorView) usageMonitorForm {
	return usageMonitorForm{Page: p, Monitor: monitor}
}

func setUsageMonitor(r *http.Request, c OpCaller) string {
	if !usagePrivate(r) {
		return "Session monitoring is available in your own signed-in account."
	}
	args := ops.UsageMonitorSetArgs{
		WorkerID:  r.PostForm.Get("monitor_worker"),
		SessionID: r.PostForm.Get("monitor_session"),
	}
	switch r.PostForm.Get("monitor_action") {
	case "enable":
		args.Enabled = true
		args.AccountID = r.PostForm.Get("monitor_account")
		args.Binding = r.PostForm.Get("monitor_binding")
	case "disable":
		args.Revision = r.PostForm.Get("monitor_revision")
	case "maintenance":
		choice := r.PostForm.Get("monitor_auto_update")
		if choice != "" && choice != "yes" {
			return "Choose whether to update and restart this harness automatically."
		}
		enabled := choice == "yes"
		args.Enabled = true
		args.AutoUpdate = &enabled
		args.Revision = r.PostForm.Get("monitor_revision")
		args.AccountID = r.PostForm.Get("monitor_account")
		args.Binding = r.PostForm.Get("monitor_binding")
	default:
		return "Choose whether to mark or stop monitoring the session."
	}
	var result ops.UsageMonitorSetResult
	if err := c.CallOp(r, ops.OpUsageMonitorSet, args, &result); err != nil {
		return failureText(err)
	}
	if result.Enabled != args.Enabled {
		return "The Hub could not confirm the requested monitoring change."
	}
	return ""
}

func (m usageMonitorView) ShortMode() string {
	switch {
	case m.AuthMode != "subscription" || m.AccountID == "":
		return "Passive tracking"
	case m.Harness == "codex":
		return "Native quota check"
	case m.Harness == "claude" && m.Provider == "Anthropic" && m.Binding != "":
		return "May send a short refresh prompt"
	default:
		return "Passive tracking"
	}
}
