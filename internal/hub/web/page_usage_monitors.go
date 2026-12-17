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
	WorkerName string
	CanMark    bool
	Mode       string
}

type usageMonitors struct {
	sessions map[usageMonitorKey]usageMonitorView
	// Keep saved settings outside the current usage page removable.
	OtherMonitors  []usageMonitorView
	MonitorAlerts  []usageMonitorView
	CanMarkMonitor bool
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
	visible := make(map[usageMonitorKey]bool, len(rows.Sessions))
	for _, row := range rows.Sessions {
		key := usageMonitorKey{workerID: row.WorkerID, sessionID: row.ID}
		visible[key] = true
		worker, owned := ownWorkers[row.WorkerID]
		if !owned || row.StoppedAt != nil || row.ID == "" || (row.Harness != "claude" && row.Harness != "codex") {
			continue
		}
		monitors.sessions[key] = usageMonitorView{
			UsageMonitor: ops.UsageMonitor{
				WorkerID: row.WorkerID, SessionID: row.ID, Name: row.Name,
				AccountID: row.AccountID, Binding: row.MonitorBinding,
			},
			CanMark: true,
			Mode:    usageMonitorMode(row, worker),
		}
	}

	for _, monitor := range rows.Monitors {
		view := usageMonitorView{UsageMonitor: monitor, WorkerName: ownWorkers[monitor.WorkerID].Name}
		if view.Name == "" {
			view.Name = "Session unavailable"
		}
		if view.WorkerName == "" {
			view.WorkerName = "Worker unavailable"
		}
		key := usageMonitorKey{workerID: monitor.WorkerID, sessionID: monitor.SessionID}
		monitors.sessions[key] = view
		if !visible[key] {
			monitors.OtherMonitors = append(monitors.OtherMonitors, view)
		}
		if monitor.LoginRequired && !view.Retired() {
			monitors.MonitorAlerts = append(monitors.MonitorAlerts, view)
		}
	}
	for _, monitor := range monitors.sessions {
		if monitor.CanMark {
			monitors.CanMarkMonitor = true
			break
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
