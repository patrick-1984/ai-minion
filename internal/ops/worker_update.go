package ops

import "reflect"

// Names of the Worker update operations (v0.9.0, A10).
const (
	// OpWorkerUpdate asks a Worker to install one exact signed release and
	// restart. The Worker answers at once (accepted or why not) and updates in
	// the background.
	OpWorkerUpdate = "worker_update"
	// OpWorkerUpdateStatus reads the state of the Worker's last update.
	OpWorkerUpdateStatus = "worker_update_status"
)

// Worker update states.
const (
	UpdateStateIdle        = "idle"
	UpdateStateDownloading = "downloading"
	UpdateStateRestarting  = "restarting"
	UpdateStateFailed      = "failed"
	UpdateStateRolledBack  = "rolled_back"

	// States of the Android app's APK update (v0.24.0): the Worker downloads
	// and verifies the APK (downloading), stages it in the app's private
	// storage (staged), waits until no agent is busy and no client is attached
	// (waiting_idle, unless "now"), hands it to the app (installing), which
	// installs it with PackageInstaller. needs_confirmation: Android asks the
	// user on the device (install unknown apps not allowed, Android 10/11, the
	// silent-update throttle). The app restarts with the new version; a failed
	// install is failed with the app's reason.
	UpdateStateStaged            = "staged"
	UpdateStateWaitingIdle       = "waiting_idle"
	UpdateStateInstalling        = "installing"
	UpdateStateNeedsConfirmation = "needs_confirmation"
	// UpdateStateWaitingApproval: the device's legacy Ask setting waits for a
	// person to press Install update in the app (AND-38); no Android prompt
	// exists yet. Assigning a Hub policy migrates Ask to Hub Manual.
	UpdateStateWaitingApproval = "waiting_approval"
	// UpdateStateUpToDate: the asked release is (or carries) the build the
	// Worker already runs, so there was nothing to install. A terminal
	// success, not a failure; the status keeps the attempt id and says in
	// Detail which build it runs.
	UpdateStateUpToDate = "up_to_date"
)

// UpToDateReason is the words of an update that had nothing to install:
// running is the version the Worker runs, release the release it was asked
// for (a release that carries the running build names it).
func UpToDateReason(running, release string) string {
	if release == "" || release == running || release == "android-"+running {
		return "up to date: " + running
	}
	return "up to date: " + running + " (release " + release + " carries this build)"
}

// UpdateInProgress reports whether a Worker update in state is still being
// worked on (an Android prompt or a legacy Ask wait included): nobody sends
// another update meanwhile. The one definition for the Hub's automatic
// updates and Update all.
func UpdateInProgress(state string) bool {
	switch state {
	case UpdateStateDownloading, UpdateStateRestarting, UpdateStateStaged, UpdateStateWaitingIdle,
		UpdateStateInstalling, UpdateStateNeedsConfirmation, UpdateStateWaitingApproval:
		return true
	}
	return false
}

// UpdateReasonDownloadUnavailable is the ReasonCode of an Android update
// whose signed release could not be fetched for a passing reason (no network,
// the release host answered 5xx or 429) before anything reached the app: the
// one reason the Hub retries by itself (AND-04).
const UpdateReasonDownloadUnavailable = "download_unavailable"

// WorkerUpdateArgs are the arguments of worker_update.
type WorkerUpdateArgs struct {
	// WorkerID names the Worker; required through the Hub.
	WorkerID string `json:"worker_id"`
	// Version is the exact release to install, "vX.Y.Z" or "vX.Y.Z-rc.N"
	// (the Android app also takes an APK-only "android-vX.Y.Z"). A channel
	// ("latest", "0.9") is refused, and so is an older version.
	Version string `json:"version"`
	// Force updates a Worker whose sessions end on a restart (Windows ConPTY)
	// while it has sessions. It never allows a downgrade.
	Force bool `json:"force,omitempty"`
	// Now installs an Android app update at once instead of waiting until no
	// agent is busy and no client is attached ("Update now"): every session
	// ends, kept sessions come back after the restart. Version may then also
	// be an APK-only release "android-vX.Y.Z". Other Workers ignore it.
	Now bool `json:"now,omitempty"`
	// Build is the Android build of a carried APK (AND-04): Version is the
	// release that carries the APK (assets and signatures), Build the
	// component build it holds ("vX.Y.Z", older than Version), which the
	// Worker checks against the signed components.android and uses for the
	// version code and the installed comparison. Sent only to a Worker that
	// announces self.update.component.v1; empty otherwise.
	Build string `json:"build,omitempty"`
	// AttemptID names the Hub's attempt (AND-04): 8 to 64 letters, digits
	// and dashes. An Android Worker uses it as the id of its job, hands it to
	// the app and reports it in WorkerUpdateResult and WorkerUpdateStatus, so
	// an outcome is attributed to exactly this attempt. Empty: the Worker
	// makes its own id.
	AttemptID string `json:"attempt_id,omitempty"`
}

// WorkerUpdateResult says whether the Worker started the update.
type WorkerUpdateResult struct {
	Accepted bool   `json:"accepted"`
	From     string `json:"from"`
	To       string `json:"to"`
	// Reason says why not, when Accepted is false.
	Reason string `json:"reason,omitempty"`
	// UpToDate: the Worker already runs the asked build (or the build the
	// asked release carries), so nothing was installed. Accepted is false
	// and Reason says which build; it is a success, not a failure. Absent
	// from older Workers, which answer this with a Reason only.
	UpToDate bool `json:"up_to_date,omitempty"`
	// AttemptID is the id of the job this answer is about (an Android
	// Worker; absent from older Workers).
	AttemptID string `json:"attempt_id,omitempty"`
}

// WorkerUpdateStatusArgs are the arguments of worker_update_status.
type WorkerUpdateStatusArgs struct {
	WorkerID string `json:"worker_id"`
}

// WorkerUpdateStatus is the state of the Worker's last update attempt.
type WorkerUpdateStatus struct {
	State string `json:"state"`
	// Running is the version the Worker runs now.
	Running string     `json:"running"`
	From    string     `json:"from,omitempty"`
	To      string     `json:"to,omitempty"`
	Error   string     `json:"error,omitempty"`
	At      *Timestamp `json:"at,omitempty"`
	// Detail explains a state that is not an error, for example why an
	// Android update waits ("an agent is working in session x").
	Detail string `json:"detail,omitempty"`
	// ReasonCode is the stable cause of a failed Android update (AND-03:
	// cancelled, interrupted, os_blocked, aborted_unknown, incompatible,
	// declined_on_device, ...), and NextAction what to do next in words.
	ReasonCode string `json:"reason_code,omitempty"`
	NextAction string `json:"next_action,omitempty"`
	// Installer is the Android installer of record of the Minion app (API
	// 30+) and UpdateOwner its update owner (API 34+); absent when unknown
	// (an older Android, an app that does not report them, another OS).
	Installer   *string `json:"installer,omitempty"`
	UpdateOwner *string `json:"update_owner,omitempty"`
	// AttemptID is the id of the job the status is about: the Hub's
	// WorkerUpdateArgs.AttemptID, or the Worker's own (an Android Worker;
	// absent from older Workers).
	AttemptID string `json:"attempt_id,omitempty"`
	// Attempt is what the Android app recorded of the last update attempt.
	Attempt *AndroidUpdateAttempt `json:"attempt,omitempty"`
}

// AndroidUpdateAttempt is the Android app's record of one self-update
// attempt (AND-03): the OS status and its sanitized message, the blocking
// package Android named, whether Android's UI was requested and appeared, an
// explicit cancellation, the timestamps (RFC 3339) and the installed version
// code when it ended.
type AndroidUpdateAttempt struct {
	ID                   string `json:"id"`
	State                string `json:"state"`
	Final                bool   `json:"final,omitempty"`
	ReasonCode           string `json:"reason_code,omitempty"`
	Reason               string `json:"reason,omitempty"`
	OSStatus             *int   `json:"os_status,omitempty"`
	OSMessage            string `json:"os_message,omitempty"`
	BlockingPackage      string `json:"blocking_package,omitempty"`
	UIRequested          bool   `json:"ui_requested,omitempty"`
	UIAppeared           bool   `json:"ui_appeared,omitempty"`
	CancelRequested      bool   `json:"cancel_requested,omitempty"`
	CreatedAt            string `json:"created_at,omitempty"`
	CommittedAt          string `json:"committed_at,omitempty"`
	PromptedAt           string `json:"prompted_at,omitempty"`
	FinishedAt           string `json:"finished_at,omitempty"`
	InstalledVersionCode int64  `json:"installed_version_code,omitempty"`
}

func init() {
	manage := MustActionSet(ActionManage)
	// worker_update is admin only (manage). It is Mutates, not Write: the
	// result is the acceptance, and a repeat is harmless (a running update
	// refuses a second one).
	Register(Op{
		Name:    OpWorkerUpdate,
		Summary: "Ask a Worker to install an exact signed release and restart (admin only); it answers at once and updates in the background.",
		Scope:   ScopeWorker, Actions: manage, Mutates: true,
		Args: reflect.TypeFor[WorkerUpdateArgs](), Result: reflect.TypeFor[WorkerUpdateResult](),
	})
	Register(Op{
		Name:    OpWorkerUpdateStatus,
		Summary: "Show the state of a Worker's last update: downloading, restarting, failed or rolled back, with the error.",
		Scope:   ScopeWorker, Actions: manage,
		Args: reflect.TypeFor[WorkerUpdateStatusArgs](), Result: reflect.TypeFor[WorkerUpdateStatus](),
	})
}
