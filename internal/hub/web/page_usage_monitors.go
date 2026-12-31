package web

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

type usageMonitorKey struct {
	workerID  string
	sessionID string
}

type usageMonitorView struct {
	LowCost            bool
	ResumeUpdateTarget string
	ops.UsageMonitor
	WorkerName       string
	NativeLabel      string
	Mode             string
	CanMark          bool
	CanMaintain      bool
	ReviewURL        string
	ResumeBinding    string
	OfferPrivate     bool
	FirstAccount     bool
	UpdateHint       string
	ClearHint        string
	ProcessHint      string
	hasStart, recent bool
	customEndpoint   bool
}

type usageMonitors struct {
	ActiveCount, PausedCount, BlockedCount int
	ResumeTargets, UpdateTargets           []string
	ResumedByUpdate                        int
	sessions                               map[usageMonitorKey]usageMonitorView
	SavedMonitors                          []usageMonitorView
	CandidateMonitors                      []usageMonitorView
	MonitorAlerts                          []usageMonitorView
}

// The owner sees all saved monitors alongside one page of potential sessions.
// Read a bounded number of missing live rows from Hub storage. A session name
// narrows the lookup, but only the original session ID may supply evidence.
func (p *usagePage) readOffPageMonitorSessions(r *http.Request, c OpCaller, owner, focus string) map[usageMonitorKey]bool {
	const maxLookups = 4
	eligibleWorker := make(map[string]bool)
	for _, w := range p.Workers {
		eligibleWorker[w.ID] = w.OwnerID == owner && w.Online && !w.Pending &&
			proto.HasFeature(w.Features, proto.FeatureUsageMonitorV1) && slices.Contains(w.Ops, ops.OpWorkerUsage)
	}
	present := make(map[usageMonitorKey]bool)
	for _, row := range p.Rows.Sessions {
		present[usageMonitorKey{row.WorkerID, row.ID}] = true
	}
	var missing []ops.UsageMonitor
	for _, m := range p.Rows.Monitors {
		if !eligibleWorker[m.WorkerID] || m.LoginRequired || m.Status == "forbidden" || m.Status == "paused" && m.NextCheck == 0 ||
			present[usageMonitorKey{m.WorkerID, m.SessionID}] || !ops.ValidSessionName(m.Name) {
			continue
		}
		missing = append(missing, m)
		if m.SessionID == focus {
			last := len(missing) - 1
			missing[0], missing[last] = missing[last], missing[0]
		}
	}
	review := make(map[usageMonitorKey]bool)
	for i, m := range missing {
		key := usageMonitorKey{m.WorkerID, m.SessionID}
		if i >= maxLookups {
			review[key] = true
			continue
		}
		var live ops.UsageListResult
		args := ops.UsageListArgs{Section: "sessions", WorkerID: m.WorkerID, LiveSession: m.Name, Limit: 2}
		if err := c.CallOp(r, ops.OpUsageList, args, &live); err != nil {
			review[key] = true
			continue
		}
		for _, row := range live.Sessions {
			if row.WorkerID == m.WorkerID && row.ID == m.SessionID && row.Name == m.Name && row.StoppedAt == nil {
				p.Rows.Sessions = append(p.Rows.Sessions, row)
				break
			}
		}
	}
	return review
}

func newUsageMonitors(private bool, owner string, workers []ops.WorkerInfo, rows ops.UsageListResult, review map[usageMonitorKey]bool) usageMonitors {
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
				AuthMode: row.AuthMode, Provider: row.Provider, AccountAlias: row.AccountAlias,
			},
			WorkerName: worker.Name, NativeLabel: row.NativeLabel, CanMark: true,
			hasStart: row.StartedAt != nil, recent: freshMonitorRow(row, rows.AsOf),
			OfferPrivate: canOfferPrivatePrompt(row, worker, rows.AsOf),
			Mode:         usageMonitorMode(row, worker), customEndpoint: row.CustomEndpoint || row.Endpoint != "",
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
		if view.AccountAlias == "" && current.AccountID == monitor.AccountID {
			// The session can know the name from a Worker of somebody else.
			view.AccountAlias = current.AccountAlias
		}
		if canResumeUsageMonitor(monitor, current, worker) {
			view.ResumeBinding = current.Binding
			view.FirstAccount = monitor.AccountID == ""
			view.AccountID = current.AccountID
			view.NativeLabel, view.AccountAlias = current.NativeLabel, current.AccountAlias
			view.OfferPrivate = current.OfferPrivate
		}
		view.ProcessHint = monitorProcessHint(view, current, worker)
		if review[key] {
			view.ProcessHint = "Review current session"
			view.ReviewURL = usageURL("monitors", monitor.WorkerID, "", "") + "&review=" + url.QueryEscape(monitor.SessionID) + "#usage-monitor-" + url.PathEscape(monitor.SessionID)
		}
		if view.Status == "not_shared" && view.NextCheck > 0 && !view.PrivatePrompt && !view.LoginRequired &&
			view.ProcessHint == "" && current.OfferPrivate && ops.ValidUUIDv7(view.Revision) {
			view.OfferPrivate = true
			view.ResumeBinding = current.Binding
		}
		view.UpdateHint = monitorUpdateHint(view, current, worker)
		view.CanMaintain = view.UpdateHint == ""
		view.ClearHint = contextClearHint(view, worker)
		monitors.noteSelection(&view, current, worker)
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

func freshMonitorRow(row ops.UsageSessionRow, asOf int64) bool {
	return asOf > 0 && row.LastSeen > 0 && row.LastSeen >= asOf-(10*time.Minute).Milliseconds()
}

func canOfferPrivatePrompt(row ops.UsageSessionRow, worker ops.WorkerInfo, asOf int64) bool {
	return worker.Online && !worker.Pending && proto.HasFeature(worker.Features, proto.FeatureUsagePrivateMonitorV1) &&
		proto.HasFeature(worker.Features, proto.FeatureUsageMonitorModelV1) &&
		proto.HasFeature(worker.Features, proto.FeatureUsageMonitorV1) && slices.Contains(worker.Ops, ops.OpWorkerUsage) && slices.Contains(worker.Ops, ops.OpSendText) &&
		row.Harness == "claude" && row.Provider == "Anthropic" && row.AuthMode == "subscription" && row.NativeLabel != "" &&
		row.MonitorBinding != "" && row.AccountID != "" && !row.CustomEndpoint && row.Endpoint == "" && freshMonitorRow(row, asOf)
}

func canResumeUsageMonitor(saved ops.UsageMonitor, current usageMonitorView, worker ops.WorkerInfo) bool {
	survived := saved.Status == "ended" && current.hasStart && saved.AccountID != "" && saved.Binding != "" && saved.Binding == current.Binding
	if saved.Status != "changed" && saved.Status != "reselect" && !survived || saved.NextCheck != 0 ||
		saved.LoginRequired || saved.AutoUpdate || !ops.ValidUUIDv7(saved.Revision) ||
		!current.CanMark || current.customEndpoint || !worker.Online || worker.Pending ||
		!proto.HasFeature(worker.Features, proto.FeatureUsageMonitorV1) || !slices.Contains(worker.Ops, ops.OpWorkerUsage) {
		return false
	}
	supported := current.Harness == "claude" && current.Provider == "Anthropic" ||
		current.Harness == "codex" && current.Provider == "OpenAI"
	if !supported || saved.WorkerID != current.WorkerID || saved.SessionID != current.SessionID ||
		saved.Name == "" || current.Name != saved.Name || current.Harness != saved.Harness ||
		current.AuthMode != "subscription" || current.AccountID == "" || current.NativeLabel == "" || current.Binding == "" {
		return false
	}
	if saved.AccountID == "" {
		return current.recent && (saved.Provider == "" || saved.Provider == current.Provider) &&
			(saved.Binding == "" || saved.Binding == current.Binding) &&
			(saved.AuthMode == "" || saved.AuthMode == "unknown" || saved.AuthMode == "subscription")
	}
	return saved.NativeLabel != "" && saved.AuthMode == current.AuthMode &&
		saved.Provider == current.Provider && current.AccountID == saved.AccountID
}

// Explain the missing evidence separately from any measurements received
// through the account collector. A fresh quota is not a process identity.
func monitorProcessHint(saved, current usageMonitorView, worker ops.WorkerInfo) string {
	switch {
	case !worker.Online:
		return "Worker offline"
	case worker.Pending:
		return "Worker approval pending"
	case !proto.HasFeature(worker.Features, proto.FeatureUsageMonitorV1) || !slices.Contains(worker.Ops, ops.OpWorkerUsage):
		return "Update the Worker"
	case !current.CanMark:
		return "Session not detected"
	case current.customEndpoint || current.AuthMode == "api":
		return "Passive tracking only"
	case saved.AccountID != "" && current.AccountID != "" && current.AccountID != saved.AccountID:
		return "Account differs"
	case current.AccountID == "" || current.NativeLabel == "" || current.AuthMode != "subscription":
		return "Waiting for account verification"
	case current.Binding == "":
		return "Waiting for process verification"
	case current.Name != saved.Name || current.Harness != saved.Harness || current.Provider != saved.Provider || current.Binding != saved.Binding:
		return "Session changed"
	case !current.recent:
		return "Waiting for a fresh scan"
	}
	return ""
}

func monitorUpdateHint(saved, current usageMonitorView, worker ops.WorkerInfo) string {
	supported := saved.Harness == "claude" && saved.Provider == "Anthropic" || saved.Harness == "codex" && saved.Provider == "OpenAI"
	switch {
	case saved.ReviewURL != "":
		return "Off until reviewed"
	case saved.FirstAccount:
		return "Select an account first"
	case saved.ResumeBinding != "" && saved.Retired():
		return "Resume to enable updates"
	case saved.LoginRequired:
		return "Sign in to enable updates"
	case saved.ProcessHint == "Account differs":
		return "Review the new login"
	case saved.ProcessHint == "Waiting for process verification":
		return "Check the Worker version"
	case saved.ProcessHint != "":
		return saved.ProcessHint
	case saved.Retired() || saved.NextCheck == 0:
		return "Choose the current session"
	case !proto.HasFeature(worker.Features, proto.FeatureUsageMaintenanceV1):
		return "Update the Linux Worker"
	case saved.AccountID == "" || current.AccountID != saved.AccountID || saved.AuthMode != "subscription" || saved.Binding == "" ||
		!supported:
		return "Verified subscription required"
	}
	return ""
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
		if !proto.HasFeature(worker.Features, proto.FeatureUsageMonitorModelV1) {
			return "Native checks only. Update the Linux Worker for isolated Haiku checks."
		}
		return "Native quota checks first. A permitted fallback uses a separate Haiku turn and leaves this conversation unchanged."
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
	case "reselect", "changed", "forbidden":
		return true
	case "ended", "paused":
		return m.NextCheck == 0
	}
	return false
}

// Waiting: the selection is kept, and its session is gone or was started
// again. The Hub follows it by itself (store.followMonitor).
func (m usageMonitorView) Waiting() bool {
	return m.Selected() && m.Status == "unavailable" && (m.ProcessHint == "Session not detected" || m.ProcessHint == "Session changed")
}

// ReadAt is when its limits were last read, whether or not they had changed.
func (m usageMonitorView) ReadAt() int64 { return max(m.LimitsChecked, m.LastEvidence) }

// Unchanged is since when every answer repeated the same limits. Another Worker
// than the one of the session can have read them.
func (m usageMonitorView) Unchanged() int64 {
	if m.LimitsMeasured > 0 && m.LimitsChecked-m.LimitsMeasured > (15*time.Minute).Milliseconds() {
		return m.LimitsMeasured
	}
	return 0
}

// Reading says when the subscription behind a managed session was last
// read, so a monitor that achieves nothing shows it in its row.
func (m usageMonitorView) Reading() bool {
	return m.Selected() && m.AuthMode == "subscription" && !m.customEndpoint
}

func (m usageMonitorView) Issue() string {
	if m.LoginRequired && !m.Retired() {
		return "Sign in again"
	}
	if m.Waiting() {
		return m.StatusLabel()
	}
	if m.UpdateBlocked() {
		return m.MaintenanceLabel()
	}
	if m.ProcessHint == "Worker offline" {
		return "Worker offline"
	}
	if m.Retired() && m.ResumeBinding == "" {
		switch m.ProcessHint {
		case "Account differs", "Session changed", "Update the Worker", "Session not detected":
			return m.ProcessHint
		}
		return m.StatusLabel()
	}
	switch m.Status {
	case "failed", "forbidden", "no_exporter", "signed_out", "terminal_upgrade", "worker_update":
		return m.StatusLabel()
	case "uncertain":
		return "Refresh message not confirmed"
	case "unsupported":
		return "Automatic checks unavailable"
	case "not_shared":
		if m.PrivatePrompt {
			return "Blocked by Worker policy"
		}
	}
	return ""
}

func (m usageMonitorView) StatusLabel() string {
	if m.LoginRequired && !m.Retired() {
		return "Sign in again"
	}
	if m.Selected() && m.ProcessHint == "Worker offline" {
		return "Worker is offline"
	}
	switch m.Status {
	case "pending", "":
		return "Waiting for a check"
	case "checking":
		return "Checking this account"
	case "handoff_pending":
		return "Waiting for the restarted session"
	case "model_unavailable":
		return "Haiku check skipped"
	case "organization_settings":
		return "No message sent: the organization manages Claude Code settings"
	case "ready":
		return "Subscription is signed in"
	case "native":
		if m.Harness == "claude" {
			return "Quota found without a prompt"
		}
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
		if m.ResumeBinding != "" {
			return "Monitoring stopped"
		}
		if m.NextCheck > 0 {
			return "Waiting for session"
		}
		return "Session ended"
	case "offline":
		return "Worker is offline"
	case "paused":
		if m.Retired() {
			return "Paused after restore"
		}
		return "Usage collection is paused"
	case "forbidden":
		return "Session access is unavailable"
	case "changed", "reselect":
		return "Monitoring stopped"
	case "worker_update":
		return "Update the Linux Worker for automatic checks"
	case "no_reading":
		return "Waiting for the first quota reading"
	case "failed":
		return "Last check failed"
	case "signed_out":
		return "Subscription is signed out"
	case "busy":
		return "Session is busy"
	case "not_shared":
		if m.PrivatePrompt {
			return "Refresh paused by Worker policy"
		}
		return "Reading provider limits"
	case "unavailable":
		if m.Waiting() && m.ProcessHint == "Session not detected" {
			return "Session closed; waiting for it"
		}
		if m.Waiting() {
			return "Session restarted; checking it"
		}
		return "Refresh check unavailable"
	case "no_exporter":
		return "Claude Code usage exporter is unavailable"
	case "needs_turn":
		return "Waiting for recent activity evidence"
	case "terminal_upgrade":
		return "Update tmux for automatic checks"
	case "editor_unavailable":
		return "Waiting for an empty prompt"
	case "unsupported":
		return "Passive tracking for this access type. Automatic quota refresh and sign-in alerts are unavailable."
	default:
		return "Refresh check unavailable"
	}
}

// Keep comparison rows short. Details explain the exact check and
// distinguish account-level collection from optional prompt access.
func (m usageMonitorView) StatusHint() string {
	if m.LoginRequired && !m.Retired() {
		return ""
	}
	switch m.Status {
	case "paused":
		if m.Retired() {
			return "Select again"
		}
	case "changed", "reselect", "ended":
		if m.FirstAccount {
			return "Confirm current account"
		}
		if m.ResumeBinding != "" {
			return "Account verified"
		}
		return m.ProcessHint
	case "not_shared":
		if m.PrivatePrompt {
			return "Check local policy"
		}
		return "No prompt needed for native reads"
	case "unavailable":
		return "Will retry"
	}
	return ""
}

func (m usageMonitorView) StatusHelp() string {
	if m.ReviewURL != "" {
		return "Review this saved session to check its current process and account."
	}
	if m.LoginRequired && !m.Retired() {
		return ""
	}
	switch m.Status {
	case "handoff_pending":
		return "The Worker verified a restart. Checks wait for its next inventory to confirm the same account and process. No new prompt or update can run while waiting."
	case "model_unavailable":
		return "No model turn was sent. The Worker needs a supported native Claude Code installation and proof of the current account, Haiku model and settings. Managed accounts can still use native quota checks."
	case "organization_settings":
		return "This host or the account's organization sets Claude Code settings that would also apply to the message, so none was sent. Limits are still read without a message."
	case "native":
		if m.Harness == "claude" {
			return "The native reader found a current allowance. The ordinary account collector records the measurement on its schedule."
		}
		return "Codex reads account limits without sending a prompt. Your interactive model does not change."
	case "paused":
		if m.Retired() {
			return "Remove this saved monitor and choose the intended session again. A restored backup cannot authorize automatic updates."
		}
	case "changed", "reselect", "ended":
		if m.FirstAccount {
			return "The original selection had no verified login. Select the account shown here to begin monitoring this session. Automatic updates stay off."
		}
		if m.ResumeBinding != "" {
			return "The session and verified account match. Resume managing to use the current process. Automatic updates stay off."
		}
		switch m.ProcessHint {
		case "Waiting for process verification", "Waiting for account verification", "Waiting for a fresh scan":
			return "Keep the signed-in session open on the updated Linux Worker. Refresh to check for a verified process. You can resume here when it matches."
		case "Worker offline":
			return "Reconnect the Worker. This selection stays saved."
		}
		return "Check the live session and account in Usage → Sessions. To monitor a different session or subscription, remove this monitor and choose the intended session."
	case "not_shared":
		if m.PrivatePrompt {
			return "Private refresh is enabled. Check the Worker connection, pause and preview-only settings. Console sharing can stay off."
		}
		return "Native quota checks run separately when available. This monitor has no permission to use a private Haiku turn. Updates are independent."
	case "unavailable":
		if m.Waiting() {
			return "When the session runs again in the same terminal with the same account, its checks and updates continue by themselves. Without it, this selection stops after a day."
		}
		return "The Hub will retry when it can verify the current session."
	case "uncertain":
		return "Quota checks continue. No second message is sent until a new reading arrives."
	}
	return ""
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
		return "Updating, or waiting until the session is idle to restart"
	case "installed":
		if why := waitReasonText(m.UpdateReason, usagePage{}.Harness(m.Harness)); why != "" {
			return "Update installed; restarts by itself. Waiting: " + why + "."
		}
		if m.Harness == "codex" {
			return "Update installed; restarts when the session is idle. Until then Codex keeps its current version until you restart it."
		}
		return "Update installed; restarts when the session is idle."
	case "installed_manual":
		if why := restartReasonText(m.UpdateReason, usagePage{}.Harness(m.Harness)); why != "" {
			return "Update installed. Not restarted: " + why + ". It updates at its next start."
		}
		return "Update installed. Started by a command Minion cannot repeat; it updates at its next start."
	case "resumed":
		if m.Harness == "codex" {
			return "Codex reader restart verified"
		}
		return "Update and restart verified"
	case "offline":
		return "Worker is offline"
	case "worker_update":
		return "Update the Worker to enable maintenance"
	case "protected":
		return "The host manages harness updates"
	case "managed":
		return "Updates controlled by policy"
	case "launch_config":
		return "Custom launch settings"
	case "installer_layout":
		return "Installation not verified"
	case "unsupported":
		return "The Worker could not update this harness"
	case "not_shared":
		return "Maintenance blocked by Worker policy"
	case "signed_out":
		return "Sign in to this subscription to resume maintenance"
	case "changed":
		if m.Selected() {
			return "The session changed during the update; checking again"
		}
		return "Maintenance stopped after a session or account change"
	case "uncertain":
		return "Restart not confirmed yet; checking again"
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

// setUsageMonitor returns a refusal message, or "" and whether a clear that
// was already sent could not be recalled by this change.
func setUsageMonitor(r *http.Request, c OpCaller) (string, bool) {
	if !usagePrivate(r) {
		return "Session monitoring is available in your own signed-in account.", false
	}
	args := ops.UsageMonitorSetArgs{
		WorkerID:  r.PostForm.Get("monitor_worker"),
		SessionID: r.PostForm.Get("monitor_session"),
	}
	switch choice := r.PostForm.Get("monitor_private_prompt"); choice {
	case "yes":
		if action := r.PostForm.Get("monitor_action"); action != "enable" && action != "resume" {
			return "Select a current Claude Code subscription to allow private refresh.", false
		}
		args.PrivatePrompt = true
	case "":
	default:
		return "Reload the monitor to review the selected refresh permission.", false
	}
	switch r.PostForm.Get("monitor_action") {
	case "enable":
		args.Enabled = true
		args.AccountID = r.PostForm.Get("monitor_account")
		args.Binding = r.PostForm.Get("monitor_binding")
	case "resume":
		args.Enabled = true
		args.Revision = r.PostForm.Get("monitor_revision")
		args.AccountID = r.PostForm.Get("monitor_account")
		args.Binding = r.PostForm.Get("monitor_binding")
		if !ops.ValidUUIDv7(args.Revision) || args.AccountID == "" || args.Binding == "" {
			return "Reload Subscription monitors to review the current session and account before resuming.", false
		}
	case "disable":
		args.Revision = r.PostForm.Get("monitor_revision")
	case "context":
		choice := r.PostForm.Get("monitor_keep_small")
		if choice != "" && choice != "yes" {
			return "Choose whether to keep the conversation context small.", false
		}
		enabled := choice == "yes"
		args.Enabled = true
		args.KeepSmall = &enabled
		args.Revision = r.PostForm.Get("monitor_revision")
	case "maintenance":
		choice := r.PostForm.Get("monitor_auto_update")
		if choice != "" && choice != "yes" {
			return "Choose whether to update and restart this harness automatically.", false
		}
		enabled := choice == "yes"
		args.Enabled = true
		args.AutoUpdate = &enabled
		args.Revision = r.PostForm.Get("monitor_revision")
		args.AccountID = r.PostForm.Get("monitor_account")
		args.Binding = r.PostForm.Get("monitor_binding")
	default:
		return "Choose whether to mark or stop monitoring the session.", false
	}
	var result ops.UsageMonitorSetResult
	if err := c.CallOp(r, ops.OpUsageMonitorSet, args, &result); err != nil {
		return failureText(err), false
	}
	if result.Enabled != args.Enabled {
		return "The Hub could not confirm the requested monitoring change.", false
	}
	return "", result.ClearUnresolved
}

// waitReasonText is what an installed update's restart waits for; an
// unknown code or none gives "".
func waitReasonText(reason, harness string) string {
	switch reason {
	case "wait_typing":
		return "someone typed in the session in the last 10 minutes, or an attached client's input cannot be observed"
	case "wait_shared":
		return "the session's console is not shared, so Minion may not type in it"
	case "wait_activity":
		return harness + " is working, asking something, has scheduled work, or was active in the last hour"
	case "wait_screen":
		return "the editor holds text or the screen is not at rest"
	case "wait_conversation":
		return "the conversation that " + harness + " holds could not be established"
	case "wait_offer":
		return harness + " has not offered its own restart yet"
	case "wait_terminal":
		return harness + " has not offered its own restart, and this terminal host cannot make it leave and start it again"
	case "wait_start_mode":
		return "its start command would start " + harness + " in another permission mode than the one shown, or the Worker cannot tell that mode from the command and the settings. It restarts once both are known to be the same"
	case "wait_status_row":
		return "the model and effort in its status row cannot be read, so a new start could not keep them"
	case "wait_start_model":
		return "its start command names another model or effort than the session uses now. It restarts once the session uses the ones of its start command"
	case "wait_start_shape":
		if harness == "Codex" {
			return "its terminal's shell is neither bash nor zsh, so Minion cannot see when it is ready for the command that starts Codex again"
		}
		return harness + " has not offered its own restart, and its terminal was not started by a command that runs it once and then leaves a login shell, so Minion cannot start it again there. It restarts once " + harness + " offers its restart"
	case "wait_unused":
		return "the session has no conversation to resume yet; it updates once it has been used"
	case "wait_start_command":
		return "its start command cannot be extended safely to keep the conversation, model and effort"
	}
	return ""
}

// restartReasonText is the plain sentence of a restart reason code from
// the Worker; an unknown code (a newer Worker) or none gives "". It
// names at most an option, never a value, path or id.
func restartReasonText(reason, harness string) string {
	if !ops.ValidRestartReason(reason) {
		return ""
	}
	code, option, _ := strings.Cut(reason, ":")
	switch code {
	case "lineage":
		return "another program runs between the terminal and " + harness
	case "no_shell":
		return harness + " is the terminal's own program; there is no shell to start it again"
	case "prompt":
		return harness + " was started with a prompt or argument that would run again"
	case "option":
		return harness + " was started with an option Minion does not type again (" + option + ")"
	case "value":
		return harness + " was started with an option Minion cannot type again (" + option + ")"
	case "options_around":
		return harness + " was started with options both before and after resume"
	case "launcher":
		return "the path of the " + harness + " launcher cannot be typed"
	case "directory":
		return "the shell is in another directory than " + harness
	case "profile":
		return "the shell would start " + harness + " with another home or profile"
	case "conversation":
		return "the exact conversation is not known"
	case "start_unreadable":
		return "the terminal's start command cannot be read"
	case "start_mismatch":
		return "the terminal's start command does not match the running process"
	case "start_invocations":
		return "the terminal's start command runs " + harness + " more than once"
	case "start_not_plain":
		return "the terminal's start command runs " + harness + " in a way Minion cannot repeat"
	case "start_no_shell":
		return "the terminal's start command does not end in a login shell"
	case "start_other":
		return "the terminal's start command resumes another conversation"
	case "terminal":
		return "this terminal host cannot type into the session"
	}
	return ""
}
