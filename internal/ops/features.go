package ops

import (
	"encoding/json"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// RequiredFeatures lists the Worker features that a request of op with args
// relies on (spine AM-13). It is the one rule, used by the Hub when it routes a
// request to a Worker and by the local clients (CLI, MCP) when they send one to
// the local Worker daemon, so that the two cannot drift.
//
// A Worker ignores every argument field it does not know (AD-4), so an older
// Worker would take a reviewed answer for a plain one, an atomic submit for a
// paste without Enter and a multi-line text for several lines of typed input.
// The request must therefore be sent only to a Worker that announced what it
// needs:
//
//   - answer: always proto.FeatureAnswerReviewed. Its expect argument is
//     required, and a Worker without the binding would send the keys to whatever
//     dialog is open.
//   - send_text: proto.FeatureSendTextSubmit when submit is set, and
//     proto.FeatureTextVerbatim unless the text is plain (one line of printable
//     text, which every Worker delivers the same way). A default send_text of a
//     plain text still reaches an older Worker.
//   - pipe_send: proto.FeaturePipeCausal (the Hub names the delivery in
//     message_id, and a Worker that ignores it emits replies the Hub cannot
//     match), and proto.FeatureTextVerbatim for a text that is not plain.
//   - file_list, file_pull, file_push: proto.FeatureFilesV1. A Worker without
//     it does not announce the ops either; the check also refuses a newer CLI
//     against an older local daemon.
//   - app_install, app_install_status: proto.FeatureAppInstallV1 (Android);
//     an unattended app_install also proto.FeatureAndroidControllerV1 (an
//     older Worker would turn it into a prompt on the device);
//   - device_packages: proto.FeatureAndroidControllerV1;
//     app_install_status that names a job, a folder or a page, and
//     app_install_cancel, also proto.FeatureAppInstallJobsV1 (an older Worker
//     would ignore the id and answer with another job).
//
// Other ops, reads included, need nothing. An argument that cannot be read
// requires every feature of the op, so a malformed request never weakens a
// check.
func RequiredFeatures(op string, args json.RawMessage) []string {
	switch op {
	case OpAnswer:
		return []string{proto.FeatureAnswerReviewed}
	case OpFileList, OpFilePull, OpFilePush:
		if IsWorkerScopedFileOp(op, args) {
			if op == OpFilePull {
				return []string{proto.FeatureFilesV1, proto.FeatureFilesWorkerScopeV1, proto.FeatureFilesWorkerGrantV1}
			}
			return []string{proto.FeatureFilesV1, proto.FeatureFilesWorkerScopeV1}
		}
		return []string{proto.FeatureFilesV1}
	case OpAppInstall:
		var a AppInstallArgs
		if len(args) != 0 && json.Unmarshal(args, &a) != nil || a.IsUnattended() {
			return []string{proto.FeatureAppInstallV1, proto.FeatureAndroidControllerV1}
		}
		return []string{proto.FeatureAppInstallV1}
	case OpDevicePackages, OpDeviceHandsoff:
		return []string{proto.FeatureAndroidControllerV1}
	case OpAppInstallCancel:
		return []string{proto.FeatureAppInstallV1, proto.FeatureAppInstallJobsV1}
	case OpAppInstallStatus:
		var a struct {
			ID     string `json:"id"`
			Dir    string `json:"dir"`
			Cursor string `json:"cursor"`
			Hash   string `json:"hash"`
		}
		if len(args) != 0 && json.Unmarshal(args, &a) != nil || a.ID != "" || a.Dir != "" || a.Cursor != "" || a.Hash != "" {
			return []string{proto.FeatureAppInstallV1, proto.FeatureAppInstallJobsV1}
		}
		return []string{proto.FeatureAppInstallV1}
	case OpUsageMaintenance:
		return []string{proto.FeatureUsageMonitorV1, proto.FeatureUsageMaintenanceV1}
	case OpHarnessUpdates:
		return []string{proto.FeatureHarnessUpdatesV1}
	case OpUsageContextClear:
		return []string{proto.FeatureUsageMonitorV1, proto.FeatureUsageContextClearV1}
	case OpWorkerUsage:
		var a WorkerUsageArgs
		if len(args) != 0 && json.Unmarshal(args, &a) != nil {
			return []string{proto.FeatureUsageMonitorV1, proto.FeatureClaudeQuotaV1}
		}
		if a.ClaudeQuota {
			return []string{proto.FeatureClaudeQuotaV1}
		}
		if a.Monitor != nil {
			if a.Monitor.PrivatePrompt {
				return []string{proto.FeatureUsageMonitorV1, proto.FeatureUsagePrivateMonitorV1}
			}
			return []string{proto.FeatureUsageMonitorV1}
		}
	case OpSendText:
		var a struct {
			Monitor *UsageMonitorTarget `json:"monitor,omitempty"`
			Text    string              `json:"text"`
			Submit  bool                `json:"submit"`
			Shell   bool                `json:"shell"`
		}
		if json.Unmarshal(args, &a) != nil {
			return []string{proto.FeatureSendTextSubmit, proto.FeatureTextVerbatim, proto.FeatureSendTextShell, proto.FeatureUsageMonitorV1}
		}
		var need []string
		if a.Monitor != nil {
			need = append(need, proto.FeatureUsageMonitorV1, proto.FeatureSendTextAgentOnly)
			if a.Monitor.PrivatePrompt {
				need = append(need, proto.FeatureUsagePrivateMonitorV1)
			}
		}
		if a.Submit {
			need = append(need, proto.FeatureSendTextSubmit)
		}
		if a.Shell {
			need = append(need, proto.FeatureSendTextShell)
		}
		if !PlainText(a.Text) {
			need = append(need, proto.FeatureTextVerbatim)
		}
		return need
	case OpPipeSend:
		var a struct {
			Text string `json:"text"`
		}
		need := []string{proto.FeaturePipeCausal}
		if json.Unmarshal(args, &a) != nil || !PlainText(a.Text) {
			need = append(need, proto.FeatureTextVerbatim)
		}
		return need
	}
	return nil
}

// LocalRequiredFeatures is RequiredFeatures for a request that goes to the local
// Worker daemon over its control socket. The causal id of a pipe delivery is a
// property of the Hub-to-Worker request (the Hub sets message_id), not of the
// local entry, so pipe_send needs only the verbatim paste there. A
// session-control request that names a Worker (in its target, or in the
// worker_id of sessions_list) also needs proto.FeatureSessionForward: an older
// daemon ignores the Worker part and would act on a same-named local session,
// so it must refuse the request instead (SC-5). An app_install or
// app_install_status that names a Worker needs only
// proto.FeatureAppInstallForward: the local daemon sends it to the Hub.
// Desktop calls always require proto.FeatureRDPForward because the Hub serves
// them under the Worker identity of the connection.
func LocalRequiredFeatures(op string, args json.RawMessage) []string {
	if RDPClientOp(op) {
		return []string{proto.FeatureRDPForward}
	}
	if IsWorkerScopedFileOp(op, args) {
		// The daemon must handle the area and forward it intact. The Hub
		// checks the remote Worker's separate target capabilities.
		return []string{proto.FeatureFilesV1, proto.FeatureFilesWorkerGrantV1}
	}
	if IsAppInstallOp(op) {
		// An app op that names a Worker is sent on by the local daemon (the
		// Android Worker serves it only through the Hub): it needs the
		// forwarding daemon, not app.install.v1 of the local one.
		var a struct {
			WorkerID string `json:"worker_id"`
		}
		if json.Unmarshal(args, &a) == nil && a.WorkerID != "" {
			if op == OpAppInstallCancel {
				return []string{proto.FeatureAppInstallCancelForward}
			}
			return []string{proto.FeatureAppInstallForward}
		}
	}
	var out []string
	for _, f := range RequiredFeatures(op, args) {
		if f != proto.FeaturePipeCausal {
			out = append(out, f)
		}
	}
	if NamesWorker(op, args) {
		out = append(out, proto.FeatureSessionForward)
	}
	return out
}

// NamesWorker reports whether a request of one of the session-control ops
// (sessions_list, session_snapshot, session_capture, send_text, send_keys,
// set_task, answer) names a Worker: sessions_list in its worker_id, the others
// in the Worker part of their target.
func NamesWorker(op string, args json.RawMessage) bool {
	switch op {
	case OpSessionsList:
		var a struct {
			WorkerID string `json:"worker_id"`
		}
		return json.Unmarshal(args, &a) == nil && a.WorkerID != ""
	case OpSessionSnapshot, OpSessionCapture, OpSendText, OpSendKeys, OpSetTask, OpAnswer:
		var a struct {
			Target *Target `json:"target"`
		}
		return json.Unmarshal(args, &a) == nil && a.Target != nil && a.Target.WorkerID != ""
	}
	return false
}
