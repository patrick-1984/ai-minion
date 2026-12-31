package web

import (
	"slices"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Controls reflect saved intent. A pending probe, a missing scan or a
// blocked update is an outcome of the job, not a change of that intent.
func (m usageMonitorView) Selected() bool { return m.NextCheck > 0 && !m.Retired() }

func (m usageMonitorView) Method() string {
	if m.ProcessHint == "Worker offline" {
		return "Checks resume on reconnect"
	}
	if m.AuthMode != "subscription" || m.customEndpoint {
		return "Passive reporting"
	}
	if m.Harness == "codex" {
		return "Native · no model call"
	}
	if m.Harness != "claude" || m.Provider != "Anthropic" {
		return "Passive reporting"
	}
	if !m.Selected() {
		return "Native checks on resume"
	}
	if !m.LowCost {
		return "Native only · update Worker for Haiku"
	}
	switch {
	case m.Status == "model_unavailable":
		return "Native only · Haiku unverified"
	case m.Status == "organization_settings":
		return "Native only · settings managed by the organization"
	case m.PrivatePrompt:
		return "Native first · Haiku fallback allowed"
	case m.Status == "not_shared":
		return "Native only · Haiku off"
	default:
		return "Native first · private fallback off"
	}
}

func (m usageMonitorView) UpdateBlocked() bool {
	if !m.AutoUpdate {
		return false
	}
	switch m.UpdateStatus {
	case "unsupported", "installer_layout", "managed", "protected", "launch_config", "worker_update", "not_shared", "signed_out", "changed", "failed":
		// An unconfirmed restart ("uncertain") is checked again by itself.
		return true
	}
	return false
}

func (m usageMonitorView) MaintenanceHelp() string {
	switch m.UpdateStatus {
	case "protected":
		return "The host manages this process. Use its normal update and restart controls. Minion leaves it running."
	case "managed":
		return "Check the installation’s update policy or version pin with its administrator. Minion respects those settings."
	case "launch_config":
		return "The running command or profile cannot be reproduced safely. Use a standard user installation in its own supported tmux pane."
	case "installer_layout":
		if m.Harness == "claude" {
			return "The Worker cannot verify the native Claude launcher and installed version. A custom launcher stays under its installer’s control. Update it with that installer."
		}
		return "The Worker cannot verify the installed Codex package or launcher. Update it with its original installer."
	case "unsupported":
		return "This Worker did not report a specific reason. Update the Linux Worker for installation and launch diagnostics."
	case "not_shared":
		return "Check the Worker connection, pause and preview-only settings. Console sharing can stay off."
	}
	return ""
}

func (m *usageMonitors) noteSelection(v *usageMonitorView, current usageMonitorView, worker ops.WorkerInfo) {
	v.customEndpoint = current.customEndpoint
	v.LowCost = proto.HasFeature(worker.Features, proto.FeatureUsageMonitorModelV1)
	if v.Selected() {
		m.ActiveCount++
	} else {
		m.PausedCount++
	}
	if v.UpdateBlocked() {
		m.BlockedCount++
	}
	if v.ReviewURL != "" || v.FirstAccount || v.LoginRequired || !current.recent || current.NativeLabel == "" ||
		current.AuthMode != "subscription" || current.customEndpoint || v.AccountID != current.AccountID ||
		!worker.Online || worker.Pending || !proto.HasFeature(worker.Features, proto.FeatureUsageMonitorV1) ||
		!slices.Contains(worker.Ops, ops.OpWorkerUsage) {
		return
	}
	updates := proto.HasFeature(worker.Features, proto.FeatureUsageMaintenanceV1) && slices.Contains(worker.Ops, ops.OpUsageMaintenance)
	if v.Retired() && v.ResumeBinding != "" {
		if selection := v.SavedTarget("resume"); selection != "" {
			m.ResumeTargets = append(m.ResumeTargets, selection)
		}
		if updates {
			v.ResumeUpdateTarget = v.SavedTarget("resume_and_update")
			if v.ResumeUpdateTarget != "" {
				m.UpdateTargets = append(m.UpdateTargets, v.ResumeUpdateTarget)
				m.ResumedByUpdate++
			}
		}
	} else if v.Selected() && updates && v.CanMaintain && !v.AutoUpdate {
		if selection := v.SavedTarget("updates_on"); selection != "" {
			m.UpdateTargets = append(m.UpdateTargets, selection)
		}
	}
}

func (m usageMonitors) ShowResumeGroup() bool {
	return len(m.ResumeTargets) > 1 && len(m.ResumeTargets) <= maxSavedMonitorTargets
}
func (m usageMonitors) ShowUpdateGroup() bool {
	return len(m.UpdateTargets) > 1 && len(m.UpdateTargets) <= maxSavedMonitorTargets
}
