package ops

import (
	"reflect"
	"regexp"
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
}

var harnessVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})$`)

func (r UsageMaintenanceResult) Validate() error {
	if r.Detail != "" && !(r.Status == "installed" && r.Detail == UsageMaintenanceRestartManual) &&
		(r.Status != "unsupported" || r.Detail != "managed" && r.Detail != "protected" && r.Detail != "launch_config" && r.Detail != "installer_layout") {
		return invalid("detail", "unknown or misplaced maintenance detail")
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
