package proto

import (
	"regexp"
	"sort"
)

// Worker features (spine AM-13, EPICS A-26).
//
// A feature is a behaviour of a Worker that cannot be seen in the op names it
// announces: a Worker that predates a safeguard announces the same ops as one
// that has it, and it ignores every argument field it does not know (AD-4), so
// a request that relies on the new field is silently weakened by it. The Worker
// therefore lists the features it really implements in its hello, which is part
// of the handshake transcript that both peers sign (AD-6); the Hub keeps the
// list for the connection and routes a request that needs a feature only to a
// Worker that announced it. There is no version inference: development builds
// share one version string.
const (
	// FeatureAnswerReviewed: answer enforces the reviewed dialog (the argument
	// expect: pane id, pid, command, session generation and dialog digest) under
	// the pane lock and refuses with pane_changed or dialog_changed, never
	// forceable.
	FeatureAnswerReviewed = "answer.reviewed"
	// FeatureSendTextSubmit: send_text honours the argument submit, pasting and
	// pressing Enter in one request under one pane lock and one expected pane.
	FeatureSendTextSubmit = "send_text.submit"
	// FeatureTextVerbatim: send_text and pipe_send deliver text byte for byte
	// (LF stays LF, bracketed paste markers only when the program enabled them)
	// and refuse the control characters that a paste would turn into input.
	FeatureTextVerbatim = "text.verbatim"
	// FeaturePipeCausal: pipe_send honours the argument message_id and the
	// Worker names it on the turn that answers the delivery.
	FeaturePipeCausal = "pipe.causal"
	// FeatureSessionForward: the local Worker daemon forwards a session-control
	// request whose target names another Worker to its Hub (SC-5) instead of
	// running it on its own terminals. It is a property of the local control
	// socket only; the Worker does not announce it to the Hub.
	FeatureSessionForward = "session.forward"
	// FeatureRDPForward qualifies local desktop requests and tells the Hub
	// that this Worker can forward them under its enrolled identity.
	FeatureRDPForward = "rdp.forward.v1"
	// FeatureAppInstallForward: the local Worker daemon sends an app_install
	// or app_install_status whose worker_id names another Worker to its Hub
	// (on the master lane for a verified session, v0.25.0) instead of
	// running it itself. Like FeatureSessionForward it is a property of the
	// local control socket only and is not announced to the Hub.
	FeatureAppInstallForward = "app.install.forward"
	// FeatureAppInstallCancelForward: the local Worker daemon also sends an
	// app_install_cancel that names another Worker to its Hub (AND-19). A
	// property of the local control socket only.
	FeatureAppInstallCancelForward = "app.install.cancel.forward"
	// FeatureSelfUpdate: the Worker serves worker_update and can replace its
	// own binary with a signed release and restart (v0.9.0). It is announced
	// only when the install method allows it (not a package, not a container,
	// not disabled with remote_update=off).
	FeatureSelfUpdate = "self.update"
	// FeatureSelfUpdateComponent: the Android Worker's worker_update takes
	// an optional Build (AND-04): the component build of a carried APK,
	// which it checks against the signed components.android of the release
	// and uses for the version code and the installed comparison, while the
	// release tag names the asset and the signatures. The Hub sends a
	// carried-only APK only to a Worker that announces it.
	FeatureSelfUpdateComponent = "self.update.component.v1"
	// FeatureMasterSessionV1 offers the session-bound master control lane.
	FeatureMasterSessionV1 = "master.session.v1"
	// FeatureSendTextAgentOnly protects the resolved pane under the local lock.
	FeatureSendTextAgentOnly = "send_text.agent_only"
	// FeatureSendTextShell: send_text honours the argument shell (AND-26):
	// an intentional send to a shell pane lifts only the shell guard; an
	// open dialog, a busy agent and a pane that is no shell keep theirs.
	FeatureSendTextShell = "send_text.shell"
	// FeatureUsageReadbackV1: the Worker serves the Hub's private read-back
	// control frame (TypeReadbackApply, see ReadbackApply): it publishes the
	// verified nominated usage document in its local presence directory and
	// acknowledges the revision. It is a control frame, not an op: the Worker
	// announces no op for it and nothing but the Hub's own authenticated
	// connection can reach it. Announced only when the Worker can publish.
	FeatureUsageReadbackV1 = "usage_readback_v1"

	// FeatureUsageMonitorV1 binds scheduled usage checks and guarded
	// prompts to the selected Worker, session, profile and foreground agent.
	FeatureUsageMonitorV1 = "usage.monitor.v1"
	// FeatureUsagePrivateMonitorV1 supports a fixed owner-selected quota
	// refresh without granting terminal access on an unshared session.
	FeatureUsagePrivateMonitorV1 = "usage.monitor.private.v1"
	// FeatureUsageMonitorModelV1 confines an optional monitor turn to
	// an isolated low-cost harness. Older Workers may still report native data.
	FeatureUsageMonitorModelV1 = "usage.monitor.model.v1"
	// FeatureClaudeQuotaV1 qualifies the read-only Claude Code usage
	// request. Older Workers only understand a Codex account lease.
	FeatureClaudeQuotaV1 = "usage.claude_quota.v1"
	// FeatureUsageMaintenanceV1 adds a separate owner opt-in and guarded
	// release check, update and restart of an eligible monitored harness.
	FeatureUsageMaintenanceV1 = "usage.maintenance.v1"
	// FeatureUsageContextClearV1: a Linux Worker whose host supports guarded
	// monitor input serves usage_context_clear. It types only the harness's
	// fixed clear command into a verified idle, empty editor of a managed
	// monitor. The Hub schedules no clear for a Worker without it.
	FeatureUsageContextClearV1 = "usage.context_clear.v1"
	// FeatureHarnessUpdatesV1: a Linux Worker keeps the Claude Code and
	// Codex installations of its own user current with the vendors' own
	// updaters on a schedule, serves harness_updates (the Hub's per-Worker
	// switch and the Worker's record of its checks) and installs the update
	// of a managed monitor with the same updater, whatever the state of the
	// running sessions. The Hub shows "needs a newer Linux Worker" without it.
	FeatureHarnessUpdatesV1 = "harness.updates.v1"
	// FeatureSessionInstanceV1 is reserved for the whole instance contract:
	// instance ids in sessions_list, instance-aware session events, and the
	// refusal of a target that names another instance than the session behind
	// its name. The events and the refusal are not part of the Worker yet, so
	// no Worker announces it (a client relying on the refusal would otherwise
	// reach a replacement session under the same name) and no Hub code may
	// rely on it. The listing alone is [FeatureSessionInstanceIDListV1].
	FeatureSessionInstanceV1 = "session.instance.v1"
	// FeatureSessionInstanceIDListV1: the Worker's terminal host attests an
	// instance id for the sessions it reports, and sessions_list carries it as
	// instance_id on a session row: the identity of the terminal session behind
	// a name, which survives a rename and a Worker restart and is new when the
	// name is created again. With the feature announced, a row without
	// instance_id means "the host could not tell for this session" and must be
	// treated as unverifiable; without it, it means "this Worker predates
	// instance ids or its host computes none". It is metadata only: the Worker
	// still resolves a target by its name and refuses nothing for an instance.
	// Announced only for a host that computes the ids.
	FeatureSessionInstanceIDListV1 = "session.instance_id.list.v1"
	// FeatureSessionKeepV1: the Worker serves session_keep_set, reports keep
	// on the session rows of sessions_list (absent then means "not kept"),
	// saves the layout of each kept session and recreates a missing kept
	// session when it starts again. Announced only for a terminal host that
	// can save and rebuild a session layout (tmux, also the Android managed
	// tmux; not psmux or ConPTY on Windows).
	FeatureSessionKeepV1 = "session.keep.v1"

	// FeatureFilesV1: the Worker serves the file transfer ops (file_list,
	// file_pull, file_push) and the data legs of stream kind "fx" (HTTP/1.1
	// GET or PUT of FilesLegPath on one stream per leg, see files.go). The Hub
	// opens a data leg only to a Worker that announced it, and a client sends a
	// file op only to such a Worker (ops.RequiredFeatures). A Worker announces
	// it only when its host proved a root source, or with no transfer end at
	// all (Windows in v1 answers every file op with files_root_unknown).
	FeatureFilesV1 = "files.v1"

	// FeatureFilesWorkerScopeV1: the Android Worker serves file_list and
	// file_push with area minion_files (ops.FileAreaMinionFiles): the Minion
	// files folder, without a session (AND-17). Announced only by a Worker
	// with that folder (the Android app build) that announces FeatureFilesV1.
	FeatureFilesWorkerScopeV1 = "files.worker_scope.v1"

	// FeatureFilesWorkerGrantV1: the Android Worker also serves file_pull
	// with area minion_files, and enforces the file flags of direct grants
	// with an all-sessions target on its Minion files folder.
	FeatureFilesWorkerGrantV1 = "files.worker_grant.v1"

	// FeatureHubPolicyV1: the Worker accepts the Hub's private control frame
	// HubPolicyApply (TypeHubPolicyApply) on its authenticated link, persists
	// the device's Hub policy for its app and acknowledges it (D10). Announced
	// only by the Android app build, which keeps the policy for the app.
	FeatureHubPolicyV1 = "hub.policy.v1"

	// FeatureAppInstallV1: the Android Worker serves app_install and
	// app_install_status: it installs another app from an APK in its Minion
	// files folder through the app's PackageInstaller (v0.25.0). Announced
	// only by the Android app build, whose app supports it; the Hub routes the
	// ops only to a Worker that announced it (ops.RequiredFeatures).
	FeatureAppInstallV1 = "app.install.v1"

	// FeatureAppInstallJobsV1: the Android Worker keeps every app install as
	// a durable job with a stable id (AND-06): app_install answers with the
	// job's id and phase, app_install_status looks a job up by id and lists
	// the Minion files folder by folder and page, and app_install_cancel
	// cancels one job. Announced together with FeatureAppInstallV1 by a
	// Worker that has the job queue.
	FeatureAppInstallJobsV1 = "app.install.jobs.v1"

	// FeatureEnrollCode: the Worker enrols with an invitation code in the
	// handshake mode enroll_code (epic E1). It keeps the code in memory only,
	// holds the root that the code exchange authenticated in a resume record
	// until the welcome, and accepts no other root on a retry. The Worker
	// announces it in the hellos of enroll_code and enroll_invite, so that the
	// Hub refuses it a one-time invitation key, which is for small devices
	// that cannot use codes.
	FeatureEnrollCode = "enroll.code"

	// FeatureRegister: the Worker handles register.pending (epic E2): it
	// shows the sign-in and, once the request waits for approval, the account
	// and the confirmation code, and keeps waiting for the approval. It is
	// announced in the hello of the handshake mode register and in the hello
	// of a code exchange, so that the Hub claims a pre-registration code only
	// for a Worker that can wait for the approval.
	FeatureRegister = "register"
	// FeatureRegisterPageChoice: the Worker has no screen to choose an
	// identity provider (the Worker of a Claude app). When the Hub offers
	// several, it leaves the choice to the Hub's registration page: the Hub
	// sends the page sign-in, and the page lists the providers.
	FeatureRegisterPageChoice = "register.page_choice"
	// FeatureRegisterCheck: the hello is the check that `minion worker up
	// --new-key` runs before it retires the old key for a registration. It
	// never signs. A Hub that knows it refuses such a hello before the
	// handshake with registration_disabled when self-registration is off for
	// everyone, and announces that it does with the upgrade answer header
	// transport.HeaderRegisterCheck. An older Hub ignores it.
	FeatureRegisterCheck = "register.check"
	// FeaturePolicyMap: the Worker applies an access map (epic E4). It reads
	// the welcome member enforcement (absent: legacy; EnforcementMap: map
	// enforcement; any other value ends the connection), verifies and
	// applies the signed policy.map frames, answers policy.ack, and in map
	// enforcement decides every request of the Hub by its map. The Hub
	// states map enforcement only to a Worker that announced it.
	FeaturePolicyMap = "policy.map"

	// FeatureCallSign: the Worker signs its calls (epic E5). On a connection
	// whose welcome states call_sign_v1 it signs every call that can reach a
	// Worker, also a call to itself, with its identity key and the purpose
	// call-proof (caller.go), and it verifies the proof of a calling Worker
	// on the requests the Hub relays to it. The Hub states call_sign_v1 only
	// to a Worker that announced it, and relays a signed call with its proof
	// only to a target that announced it.
	FeatureCallSign = "call.sign"

	// FeatureWorkerRetireV1: the connection is the retirement of the key
	// that authenticated it (a pending revocation: key renewal, reset or
	// replacement). A Hub that does not know the key (a database restored
	// from a backup made before its enrollment) records the key as removed,
	// with a tombstone and a line of its withdrawal list, and answers with
	// its signed revoke instead of not_enrolled, so that a later restore that
	// holds the enrollment removes it again. Announced only in the hello of a
	// retirement connection; an older Hub ignores it and answers
	// not_enrolled as before.
	FeatureWorkerRetireV1 = "worker.retire.v1"
)

// Limits of an announced feature list. The hello is at most 64 KiB already;
// these keep the stored list small.
const (
	MaxFeatures   = 32
	MaxFeatureLen = 48
)

var featureName = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z0-9_]+)*$`)

// NormaliseFeatures returns the sorted, de-duplicated list of well-formed
// feature names, at most MaxFeatures. Anything else is dropped: a Worker cannot
// claim a feature by sending something odd. A nil or empty list stays nil.
func NormaliseFeatures(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range in {
		if len(f) == 0 || len(f) > MaxFeatureLen || !featureName.MatchString(f) || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	sort.Strings(out)
	if len(out) > MaxFeatures {
		out = out[:MaxFeatures]
	}
	return out
}

// HasFeature reports whether the sorted list of features names f.
func HasFeature(sorted []string, f string) bool {
	i := sort.SearchStrings(sorted, f)
	return i < len(sorted) && sorted[i] == f
}
