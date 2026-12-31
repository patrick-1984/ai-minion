package ops

import (
	"reflect"
	"time"
)

// An owner explicitly designates a session. A usage collector preference,
// native exporter permission or ordinary console grant never makes one.
const OpUsageMonitorSet = "usage_monitor_set"

// UsageMonitorPrompt is a single fixed turn. It has no substitutions, no
// slash command and no text supplied by a session, provider or form.
const UsageMonitorPrompt = "Reply OK only. No tools."

// UsageMonitorTarget binds one short-lived check to both the Hub's usage
// incarnation and a Worker-attested process. No profile path or key travels.
type UsageMonitorTarget struct {
	// PrivatePrompt covers only the fixed, guarded Claude refresh for
	// an explicitly selected subscription. It never grants console access.
	PrivatePrompt bool   `json:"private_prompt,omitempty"`
	SessionID     string `json:"session_id"`
	Name          string `json:"name"`
	AccountID     string `json:"account_id,omitempty"`
	Provider      string `json:"provider,omitempty"`
	Harness       string `json:"harness"`
	AuthMode      string `json:"auth_mode"`
	Binding       string `json:"binding"`
	ExpiresAt     int64  `json:"expires_at"`
}

func (t UsageMonitorTarget) Validate() error {
	if t.PrivatePrompt && (t.Harness != "claude" || t.Provider != "Anthropic" || t.AuthMode != "subscription" || t.AccountID == "") {
		return invalid("monitor", "a private refresh requires a verified Claude subscription")
	}
	if !usageIDValid(t.SessionID) || !usageIDValid(t.Binding) || !ValidSessionName(t.Name) ||
		(t.Harness != "claude" && t.Harness != "codex") || !usageMode(t.AuthMode) ||
		!usageText(t.Provider, 64) || (t.AccountID != "" && !usageIDValid(t.AccountID)) || t.ExpiresAt <= 0 {
		return invalid("monitor", "invalid session, profile or expiration")
	}
	return nil
}

// Live rechecks the short deadline at the point of use, not just at decode.
func (t UsageMonitorTarget) Live(now time.Time) bool {
	return t.ExpiresAt > now.UnixMilli() && t.ExpiresAt <= now.Add(time.Minute).UnixMilli()
}

// An inspection is a metadata-only private request. It cannot change a
// preferred collector, advance a cursor, refresh inventory or issue input.
func (a WorkerUsageArgs) Validate() error {
	if a.ClaudeQuota && (a.Monitor != nil || !ValidUUIDv7(a.WorkerID) || !usageIDValid(a.AccountID) || a.Inventory || a.Fresh || a.AfterEvent != 0) {
		return invalid("account_id", "a Claude Code usage check requires an isolated account lease")
	}
	if a.Monitor == nil {
		return nil
	}
	if !ValidUUIDv7(a.WorkerID) || a.AccountID != "" || a.AfterEvent != 0 || a.Inventory || a.Fresh {
		return invalid("monitor", "a monitor check cannot be combined with a usage sample")
	}
	return a.Monitor.Validate()
}

// UsageMonitorSetArgs uses the selection last displayed by the Hub. Removal
// requires the current revision, so a stale tab cannot remove a new choice.
type UsageMonitorSetArgs struct {
	// SavedAction applies an explicit choice to an existing verified row.
	SavedAction string `json:"saved_action,omitempty"`
	// PrivatePrompt covers only the fixed, guarded Claude refresh for
	// an explicitly selected subscription. It never grants console access.
	PrivatePrompt bool  `json:"private_prompt,omitempty"`
	AutoUpdate    *bool `json:"auto_update,omitempty"`
	// KeepSmall changes only the context clearing preference of an active
	// selection. It never grants console access or another permission.
	KeepSmall *bool  `json:"keep_small,omitempty"`
	WorkerID  string `json:"worker_id"`
	SessionID string `json:"session_id"`
	AccountID string `json:"account_id,omitempty"`
	Binding   string `json:"binding,omitempty"`
	Revision  string `json:"revision,omitempty"`
	Enabled   bool   `json:"enabled"`
}

func (a UsageMonitorSetArgs) Validate() error {
	if a.SavedAction != "" {
		if !a.Enabled || a.PrivatePrompt || a.AccountID == "" || a.Binding == "" || !ValidUUIDv7(a.Revision) {
			return invalid("saved_action", "select an existing verified subscription monitor")
		}
		switch a.SavedAction {
		case "resume":
			if a.AutoUpdate != nil {
				return invalid("saved_action", "choose whether to resume with updates")
			}
		case "updates_on", "resume_and_update":
			if a.AutoUpdate == nil || !*a.AutoUpdate {
				return invalid("saved_action", "this choice must explicitly enable updates")
			}
		default:
			return invalid("saved_action", "unknown saved monitor action")
		}
	}
	if a.PrivatePrompt && (!a.Enabled || a.AutoUpdate != nil || a.AccountID == "" || a.Binding == "") {
		return invalid("private_prompt", "private refresh applies only to a new verified selection")
	}
	if !ValidUUIDv7(a.WorkerID) || !usageIDValid(a.SessionID) || (a.AccountID != "" && !usageIDValid(a.AccountID)) ||
		(a.Binding != "" && !usageIDValid(a.Binding)) {
		return invalid("session_id", "select the Worker and current session")
	}
	if a.KeepSmall != nil {
		if a.SavedAction != "" || a.PrivatePrompt || a.AutoUpdate != nil || !a.Enabled || !ValidUUIDv7(a.Revision) {
			return invalid("keep_small", "change context clearing on a current, selected session")
		}
		return nil
	}
	if a.AutoUpdate != nil {
		if !a.Enabled || !ValidUUIDv7(a.Revision) || *a.AutoUpdate && (a.AccountID == "" || a.Binding == "") {
			return invalid("revision", "change maintenance on a current, selected session")
		}
		return nil
	}
	// Only the Hub's private selection operation accepts an explicit
	// resume. A missing revision is still an ordinary new designation.
	if a.Enabled && a.Revision != "" && (!ValidUUIDv7(a.Revision) || a.AccountID == "" || a.Binding == "") {
		return invalid("revision", "resuming requires a current monitor, subscription and session")
	}
	if !a.Enabled && !ValidUUIDv7(a.Revision) {
		return invalid("revision", "use the current monitor revision to stop monitoring")
	}
	return nil
}

type UsageMonitorSetResult struct {
	Enabled bool `json:"enabled"`
	// ClearUnresolved reports that switching context clearing off or
	// stopping the monitor could not recall a clear that was already sent
	// to the Worker. Its outcome is recorded when it is known.
	ClearUnresolved bool `json:"clear_unresolved,omitempty"`
}

// UsageMonitor is a private view of one saved designation. Times are Unix
// milliseconds. Zero means that there has been no such event.
type UsageMonitor struct {
	NextUpdate int64 `json:"next_update,omitempty"`
	// PrivatePrompt covers only the fixed, guarded Claude refresh for
	// an explicitly selected subscription. It never grants console access.
	PrivatePrompt bool   `json:"private_prompt,omitempty"`
	NativeLabel   string `json:"native_label,omitempty"`
	AccountAlias  string `json:"account_alias,omitempty"` // the name of the account, as in UsageAccountRow.Alias
	AutoUpdate    bool   `json:"auto_update,omitempty"`
	UpdateStatus  string `json:"update_status,omitempty"`
	// UpdateReason names, for UpdateStatus installed_manual, which check
	// refused the restart (a code of UsageMaintenanceRestartReasons).
	UpdateReason     string `json:"update_reason,omitempty"`
	RunningVersion   string `json:"running_version,omitempty"`
	AvailableVersion string `json:"available_version,omitempty"`
	LastUpdateCheck  int64  `json:"last_update_check,omitempty"`
	// KeepSmall is the saved context clearing preference, on by default for
	// a managed session. ClearStatus is the last outcome, LastClear the time
	// of the last verified clear and NextClear the next eligible attempt.
	KeepSmall      bool   `json:"keep_small,omitempty"`
	ClearStatus    string `json:"clear_status,omitempty"`
	LastClear      int64  `json:"last_clear,omitempty"`
	LastClearCheck int64  `json:"last_clear_check,omitempty"`
	NextClear      int64  `json:"next_clear,omitempty"`
	WorkerID       string `json:"worker_id"`
	SessionID      string `json:"session_id"`
	Name           string `json:"name"`
	AccountID      string `json:"account_id,omitempty"`
	Harness        string `json:"harness"`
	Provider       string `json:"provider,omitempty"`
	AuthMode       string `json:"auth_mode"`
	Binding        string `json:"binding,omitempty"`
	Revision       string `json:"revision"`
	Status         string `json:"status"`
	LoginRequired  bool   `json:"login_required"`
	LastCheck      int64  `json:"last_check,omitempty"`
	// LastEvidence is when the newest limits this Worker read were measured.
	// LimitsChecked is when any reader of your own last got an answer, and
	// LimitsMeasured when the limits in that answer were measured: an answer
	// that repeats them does not move it.
	LastEvidence   int64 `json:"last_evidence,omitempty"`
	LimitsChecked  int64 `json:"limits_checked,omitempty"`
	LimitsMeasured int64 `json:"limits_measured,omitempty"`
	LastPrompt     int64 `json:"last_prompt,omitempty"`
	NextCheck      int64 `json:"next_check,omitempty"`
}

// ValidUsageMonitorStatus accepts only display-independent codes. Never
// forward arbitrary Worker diagnostics or terminal text to the monitor UI.
func ValidUsageMonitorStatus(status string) bool {
	switch status {
	case "pending", "checking", "fresh", "recent", "cooldown", "awaiting", "uncertain", "exhausted",
		"ended", "offline", "paused", "forbidden", "reselect", "worker_update", "no_reading", "model_unavailable", "organization_settings", "failed":
		return true
	}
	return validMonitorObservation(status)
}

func validMonitorObservation(status string) bool {
	switch status {
	case "ready", "native", "signed_out", "changed", "busy", "not_shared", "no_exporter", "needs_turn", "editor_unavailable", "terminal_upgrade", "unsupported", "unavailable":
		return true
	}
	return false
}

func init() {
	Register(Op{Name: OpUsageMonitorSet, Summary: "Mark or stop monitoring one of your Worker sessions from your own signed-in Hub session.", Scope: ScopeHub, Actions: MustActionSet(ActionOperate), Mutates: true, SessionOnly: true, Args: reflect.TypeFor[UsageMonitorSetArgs](), Result: reflect.TypeFor[UsageMonitorSetResult]()})
}
