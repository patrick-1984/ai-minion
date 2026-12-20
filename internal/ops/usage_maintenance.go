package ops

import (
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// OpUsageMaintenance is sent only by the Hub's owner-authorized scheduler
// to the same authenticated Worker. Neither the destination nor the command
// can be supplied by another caller. The Worker resolves its own installer.
const OpUsageMaintenance = "usage_maintenance"

type UsageMaintenanceArgs struct {
	Target    Target             `json:"target"`
	Monitor   UsageMonitorTarget `json:"monitor"`
	Revision  string             `json:"revision"`
	AttemptID string             `json:"attempt_id"`
	// InstalledDetail: the Hub accepts Detail restart_manual on an
	// installed result (an older Hub would refuse it as malformed).
	InstalledDetail bool `json:"installed_detail,omitempty"`
}

// UsageMaintenanceRestartManual is the Detail of an installed result whose
// session was started by a command the Worker cannot repeat: it uses the
// new version at its next start.
const UsageMaintenanceRestartManual = "restart_manual"

func (a UsageMaintenanceArgs) Validate() error {
	t, m := a.Target, a.Monitor
	if t.Validate() != nil || t.WorkerID == "" || t.Pane != "" || t.SessionName != m.Name ||
		m.PrivatePrompt || m.Validate() != nil || m.AccountID == "" || m.AuthMode != "subscription" ||
		m.Harness == "claude" && m.Provider != "Anthropic" || m.Harness == "codex" && m.Provider != "OpenAI" ||
		!ValidUUIDv7(a.Revision) || !ValidUUIDv7(a.AttemptID) {
		return invalid("monitor", "a current, verified subscription monitor is required")
	}
	return nil
}

// The only possible identity handoff is an attested, completed resume.
// Never send diagnostics, executable paths, native thread IDs or arguments.
type UsageMaintenanceResult struct {
	// Detail explains an unsupported layout with a closed category.
	// Never return the launch arguments, host paths or command output.
	Detail           string `json:"detail,omitempty"`
	Status           string `json:"status"`
	RunningVersion   string `json:"running_version,omitempty"`
	AvailableVersion string `json:"available_version,omitempty"`
	Binding          string `json:"binding,omitempty"`
	// Reason names which check refused the restart of an installed result
	// with Detail restart_manual: a code of UsageMaintenanceRestartReasons,
	// for an option followed by ":" and the option's name (never a value,
	// path or id). An older Hub ignores it and shows the generic sentence.
	Reason string `json:"reason,omitempty"`
}

// UsageMaintenanceRestartReasons are the codes of Reason.
var UsageMaintenanceRestartReasons = []string{
	"lineage",           // another program runs between the terminal and the harness
	"no_shell",          // the harness is the terminal's own program
	"prompt",            // a prompt or positional argument would run again
	"option",            // an option Minion does not type again (":<name>")
	"value",             // an option value that cannot be typed (":<name>")
	"options_around",    // options both before and after resume
	"launcher",          // the launcher path cannot be typed
	"directory",         // the shell is in another directory
	"profile",           // another home or profile than the shell's
	"conversation",      // the conversation is not known exactly
	"start_unreadable",  // the terminal's start command cannot be read
	"start_mismatch",    // the start command does not match the pane process
	"start_invocations", // the start command runs the harness more than once
	"start_not_plain",   // the start command runs it in a way that cannot be repeated
	"start_no_shell",    // the start command does not end in a login shell
	"start_other",       // the start command resumes another conversation
	"terminal",          // the terminal host cannot restart it
}

// UsageMaintenanceWaitReasons are the codes of Reason on an installed
// result without a Detail: the restart is possible and waits for this.
var UsageMaintenanceWaitReasons = []string{
	"wait_typing",       // someone typed in the attached session a moment ago
	"wait_shared",       // the session does not allow ordinary input
	"wait_activity",     // the harness is working, asking, or was active a moment ago
	"wait_screen",       // the editor is not empty or the screen is not at rest
	"wait_conversation", // the conversation in the process is not the one that would resume
	"wait_offer",        // the harness has not offered its own restart yet
	// The harness shows no restart offer and its terminal's start command
	// could start it again, but not for this reason:
	"wait_terminal",      // the terminal host cannot make it leave and start it again
	"wait_start_mode",    // the start command would start it in another permission mode, or that mode is not known
	"wait_status_row",    // the model and effort in its status row cannot be read
	"wait_start_model",   // the start command names another model or effort
	"wait_start_command", // the start command cannot be extended safely
	"wait_start_shape",   // no restart offer, and the terminal's start is of no kind that can start it again
	"wait_unused",        // the conversation was never used: there is nothing to resume yet
}

// ValidWaitReason checks a waiting Reason value.
func ValidWaitReason(reason string) bool {
	return slices.Contains(UsageMaintenanceWaitReasons, reason)
}

// usageMaintenanceReasonOptions are the option names a reason may carry:
// known Codex options and the neutral "--option" for any other.
var usageMaintenanceReasonOptions = []string{"--option",
	"-c", "--config", "--enable", "--disable", "-i", "--image", "-m", "--model", "--oss", "--local-provider",
	"-p", "--profile", "-s", "--sandbox", "-a", "--ask-for-approval", "--full-auto",
	"--dangerously-bypass-approvals-and-sandbox", "-C", "--cd", "--search", "--add-dir", "--no-alt-screen",
	"--remote", "-h", "--help", "-V", "--version"}

// WithKnownReason drops a Reason this version does not know (a newer
// Worker) or one without an installed restart_manual result: the reason
// only explains, it never makes a result invalid on the Hub.
func (r UsageMaintenanceResult) WithKnownReason() UsageMaintenanceResult {
	if !r.reasonPlaced() {
		r.Reason = ""
	}
	return r
}

// reasonPlaced: a restart reason belongs to restart_manual, a waiting
// reason to an installed result without a Detail.
func (r UsageMaintenanceResult) reasonPlaced() bool {
	if r.Status != "installed" {
		return false
	}
	if r.Detail == UsageMaintenanceRestartManual {
		return ValidRestartReason(r.Reason)
	}
	return r.Detail == "" && ValidWaitReason(r.Reason)
}

// ValidRestartReason checks a Reason value.
func ValidRestartReason(reason string) bool {
	code, option, named := strings.Cut(reason, ":")
	if named != (code == "option" || code == "value") || named && !slices.Contains(usageMaintenanceReasonOptions, option) {
		return false
	}
	return slices.Contains(UsageMaintenanceRestartReasons, code)
}

var harnessVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})$`)

func (r UsageMaintenanceResult) Validate() error {
	if r.Detail != "" && (r.Status != "installed" || r.Detail != UsageMaintenanceRestartManual) &&
		(r.Status != "unsupported" || r.Detail != "managed" && r.Detail != "protected" && r.Detail != "launch_config" && r.Detail != "installer_layout") {
		return invalid("detail", "unknown or misplaced maintenance detail")
	}
	if r.Reason != "" && !r.reasonPlaced() {
		return invalid("reason", "unknown or misplaced restart reason")
	}
	if r.RunningVersion != "" && !harnessVersion.MatchString(r.RunningVersion) ||
		r.AvailableVersion != "" && !harnessVersion.MatchString(r.AvailableVersion) {
		return invalid("version", "invalid stable version")
	}
	if r.Status == "resumed" {
		if !usageIDValid(r.Binding) || r.RunningVersion == "" || r.RunningVersion != r.AvailableVersion {
			return invalid("binding", "a verified restart must name its running release and binding")
		}
		return nil
	}
	if r.Binding != "" {
		return invalid("binding", "only a verified restart can replace a binding")
	}
	switch r.Status {
	case "current", "busy", "unavailable", "installed", "uncertain", "changed", "signed_out", "not_shared", "unsupported", "failed":
		return nil
	}
	return invalid("status", "unknown maintenance outcome")
}

func init() {
	Register(Op{Name: OpUsageMaintenance, Summary: "Check an opted-in monitor for a supported harness update and safe restart.",
		Scope: ScopeWorker, Actions: MustActionSet(ActionOperate), Mutates: true, SchedulerOnly: true,
		Args: reflect.TypeFor[UsageMaintenanceArgs](), Result: reflect.TypeFor[UsageMaintenanceResult]()})
}
