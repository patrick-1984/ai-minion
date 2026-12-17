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
}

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
	Status           string `json:"status"`
	RunningVersion   string `json:"running_version,omitempty"`
	AvailableVersion string `json:"available_version,omitempty"`
	Binding          string `json:"binding,omitempty"`
}

var harnessVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})$`)

func (r UsageMaintenanceResult) Validate() error {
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
