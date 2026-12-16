package ops

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// App install on the Android Worker (v0.25.0, docs/guides/android-apps.md):
// the Worker installs another app from an APK that was copied into the app's
// "Minion files" folder with file transfer (files.v1), without adb.
//
// app_install is a state change of the Worker (Mutates: its result is the
// outcome, not a WriteResult). It needs the action app_install, which nothing
// implies: an administrator and the owner of the Worker hold it, an API key
// only when its scope names it, and a session of another Worker only through
// the apps_install flag of a verified Control grant or master acceptance
// (default off; never implied by files_push). The Hub audits every request
// with the package, the version, the signer and the outcome.
const (
	// OpAppInstall installs an APK from the Minion files folder.
	OpAppInstall = "app_install"
	// OpAppInstallStatus reports whether the app can install apps, the last
	// install attempt and the APK files at the top of the Minion files folder.
	OpAppInstallStatus = "app_install_status"
	// OpAppInstallCancel cancels one install job by its id (AND-06/AND-19).
	OpAppInstallCancel = "app_install_cancel"
)

// AppInstallOpNames lists the app install ops, in catalog order.
var AppInstallOpNames = []string{OpAppInstall, OpAppInstallStatus, OpAppInstallCancel}

// IsAppInstallOp reports whether op is one of [AppInstallOpNames].
func IsAppInstallOp(op string) bool {
	return op == OpAppInstall || op == OpAppInstallStatus || op == OpAppInstallCancel
}

// Limits of app_install.
const (
	// AppInstallMaxBytes is the largest APK the Worker hands to the app.
	AppInstallMaxBytes = 512 << 20
	// AppInstallMaxPath bounds the path argument in bytes.
	AppInstallMaxPath = 4096
	// AppInstallMaxListed bounds the APK files (and folders) one page of
	// app_install_status lists.
	AppInstallMaxListed = 200
	// AppInstallMaxActiveJobs bounds the install jobs that are not finished
	// (queued or running): a further install is refused as busy.
	AppInstallMaxActiveJobs = 16
	// AppInstallMaxListedJobs bounds the jobs app_install_status lists (every
	// unfinished one, then the newest finished ones).
	AppInstallMaxListedJobs = 20
	// AppInstallMaxIDLen bounds a job id and a submission id.
	AppInstallMaxIDLen = 64
	// AppInstallMaxCursor bounds the cursor of a page of files.
	AppInstallMaxCursor = 4096
)

// Phases of an install job (contract C4). Finished phases are terminal; an
// installed result after cancelled or expired is a late success that won the
// commit race and is reported as installed.
const (
	AppJobQueued            = "queued"
	AppJobChecking          = "checking"
	AppJobInstalling        = "installing"
	AppJobWaitingForAndroid = "waiting_for_android"
	AppJobRetryScheduled    = "retry_scheduled"
	AppJobInstalled         = "installed"
	AppJobAlreadyInstalled  = "already_installed"
	AppJobFailed            = "failed"
	AppJobCancelled         = "cancelled"
	AppJobExpired           = "expired"
	AppJobInterrupted       = "interrupted"
	AppJobBlocked           = "blocked"
)

// AppJobFinal reports whether phase is terminal.
func AppJobFinal(phase string) bool {
	switch phase {
	case AppJobInstalled, AppJobAlreadyInstalled, AppJobFailed, AppJobCancelled, AppJobExpired, AppJobInterrupted, AppJobBlocked:
		return true
	}
	return false
}

// AppJobOutcome is the v1 outcome of a phase (the meaning a caller without
// the job contract reads): running phases are installing, a confirmation on
// the device is needs_confirmation_on_device, blocked is refused, and
// cancelled, expired and interrupted are failed.
func AppJobOutcome(phase string) string {
	switch phase {
	case AppJobInstalled:
		return AppInstallInstalled
	case AppJobAlreadyInstalled:
		return AppInstallAlreadyInstalled
	case AppJobWaitingForAndroid:
		return AppInstallNeedsConfirmation
	case AppJobBlocked:
		return AppInstallRefused
	case AppJobFailed, AppJobCancelled, AppJobExpired, AppJobInterrupted:
		return AppInstallFailed
	}
	return AppInstallInstalling
}

// Sources of an install job.
const (
	AppJobSourceHub   = "hub"
	AppJobSourceLocal = "local"
)

// Reason codes of an install job (snake_case, contract C4). The reason text
// says the same in words.
const (
	AppReasonBusy              = "busy"
	AppReasonDiskSpace         = "disk_space"
	AppReasonAppNotReady       = "app_not_ready"
	AppReasonRefusedByCheck    = "refused_by_check"
	AppReasonAlreadyInstalled  = "already_installed"
	AppReasonDeclinedOnDevice  = "declined_on_device"
	AppReasonAndroidFailure    = "android_failure"
	AppReasonHandoffTimeout    = "handoff_timeout"
	AppReasonConfirmExpired    = "confirmation_expired"
	AppReasonCancelled         = "cancelled_by_caller"
	AppReasonAppRestarted      = "app_restarted"
	AppReasonStagedMissing     = "staged_bytes_missing"
	AppReasonNoResult          = "no_android_result"
	AppReasonLateSuccess       = "installed_after_cancel"
	AppReasonImported          = "imported"
	AppReasonWaitingForPrompt  = "waiting_for_prompt"
	AppReasonConfirmOnDevice   = "confirm_on_device"
	AppReasonWaitingForPackage = "waiting_for_package"
	// AppReasonAuthorityUnconfirmed: no Hub connection re-decided the job's
	// authority (offline, or an older Hub); AppReasonRecreating and
	// AppReasonRecreated: a lost Android session is being recreated (D3).
	AppReasonAuthorityUnconfirmed = "authority_unconfirmed"
	AppReasonRecreating           = "recreate_requested"
	AppReasonRecreated            = "recreated"
	// AppReasonFileChanged: the file at the path is not the one the caller
	// chose (its digest differs from the request's sha256).
	AppReasonFileChanged = "file_changed"
)

// Outcomes of app_install.
const (
	// AppInstallInstalled: Android installed the app.
	AppInstallInstalled = "installed"
	// AppInstallNeedsConfirmation: Android asks on the device (a first
	// install, or an app Minion did not install): one press of Install
	// <app> on the Minion screen.
	AppInstallNeedsConfirmation = "needs_confirmation_on_device"
	// AppInstallInstalling: the app is still checking or installing when the
	// call returns; app_install_status reports the outcome.
	AppInstallInstalling = "installing"
	// AppInstallRefused: a check refused the APK (reason says which).
	AppInstallRefused = "refused"
	// AppInstallFailed: Android or the handover failed, or the job was
	// cancelled, expired or interrupted (reason and phase say which).
	AppInstallFailed = "failed"
	// AppInstallAlreadyInstalled: the explicit install intent found the same
	// version from the same signer installed already; nothing was installed
	// (AND-15). Only a caller that sends an intent gets it.
	AppInstallAlreadyInstalled = "already_installed"
)

// Install intents of app_install (AND-15). The intent says what the caller
// asked for; an absent intent keeps the legacy wire meaning of allow_new
// (false: update only; true: also a new app and a reinstall of the installed
// version).
const (
	// AppInstallIntentInstall is the explicit Install of the Hub and the CLI:
	// install a new app or update an installed one; the same version from the
	// same signer reports already_installed.
	AppInstallIntentInstall = "install"
	// AppInstallIntentUpdateOnly accepts only an update of an installed app
	// (same signer, higher version): for restricted callers.
	AppInstallIntentUpdateOnly = "update_only"
	// AppInstallIntentReinstall is a deliberate reinstall: as install, and the
	// installed version is installed again.
	AppInstallIntentReinstall = "reinstall"
)

// AppInstallArgs are the arguments of app_install.
type AppInstallArgs struct {
	// WorkerID names the Android Worker; required through the Hub.
	WorkerID string `json:"worker_id,omitempty"`
	// Path is the APK, relative to the Minion files folder; required except
	// in an unattended install (UnattendedPath).
	Path string `json:"path,omitempty"`
	// AllowNew is the legacy form of the intent: it allows an app that is not
	// installed yet (and the reinstall of the installed version). Without it,
	// and without Intent, only an update of an installed app with the same
	// signer and a higher version is installed (the v1 wire meaning). A caller
	// that sends Intent also sends AllowNew (true unless update_only), so an
	// older Worker that ignores Intent still does what was asked.
	AllowNew bool `json:"allow_new,omitempty"`
	// Intent is one of the AppInstallIntent* values; empty: legacy, see
	// AllowNew. With the prefix AppInstallUnattendedPrefix it asks for an
	// install nobody confirms on the device (see IsUnattended and Unattended).
	Intent string `json:"intent,omitempty"`
	// SubmissionID names this submission for the caller: a repeat with the
	// same submission id and the same file digest (a transport retry) answers
	// with the job of the first one instead of a second job.
	SubmissionID string `json:"submission_id,omitempty"`
	// UnattendedPath is the APK of an explicitly unattended install, which
	// leaves Path empty and AllowNew false (gate B finding 1): every
	// decoder of v0.35.2, which knows neither Intent nor this field, then
	// refuses the request as it has no path, and v0.35.3 refuses the
	// unattended intent; neither can forward it as an interactive install.
	// Use APKPath to read the APK of any request.
	UnattendedPath string `json:"unattended_path,omitempty"`
	// SHA256 is the digest (lower-case hex) of the APK the caller chose: the
	// sha256 of its entry in app_install_status's file list or of the
	// file_push receipt that put it there (gate B finding 3). The Worker
	// installs only those bytes (another file at the path is blocked with
	// file_changed) and the Hub authorizes the job only for that digest.
	SHA256 string `json:"sha256,omitempty"`
}

// APKPath is the APK of the request: UnattendedPath for an unattended
// install, Path otherwise.
func (a AppInstallArgs) APKPath() string {
	if a.IsUnattended() {
		return a.UnattendedPath
	}
	return a.Path
}

// Unattended returns a with the unattended intent in its wire form: the
// intent prefixed, the APK in UnattendedPath, no Path and no AllowNew.
func (a AppInstallArgs) Unattended() AppInstallArgs {
	if !a.IsUnattended() {
		a.Intent = AppInstallUnattendedPrefix + a.EffectiveIntent()
	}
	if a.UnattendedPath == "" {
		a.UnattendedPath = a.Path
	}
	a.Path, a.AllowNew = "", false
	return a
}

// EffectiveIntent is the intent the Worker applies: Intent, or for a legacy
// caller update_only without allow_new and reinstall with it (which also
// installs a new app, as allow_new did).
func (a AppInstallArgs) EffectiveIntent() string {
	switch {
	case a.Intent != "":
		return strings.TrimPrefix(a.Intent, AppInstallUnattendedPrefix)
	case a.AllowNew:
		return AppInstallIntentReinstall
	}
	return AppInstallIntentUpdateOnly
}

// AppInstallUnattendedPrefix marks an explicitly unattended install in the
// intent ("unattended_install", "unattended_update_only",
// "unattended_reinstall", D11, Codex verdict 5): the Worker's enrolled
// controller (device owner) installs it, and without an eligible controller
// the job is refused before Android shows anything. It travels in the intent,
// not in a field of its own, because an older Hub, forwarding daemon or
// Worker ignores an unknown field but refuses an unknown intent: such a
// request can never turn into a prompt on the device. A Worker needs
// proto.FeatureAndroidControllerV1 for it.
const AppInstallUnattendedPrefix = "unattended_"

// IsUnattended reports whether the caller asked for an unattended install.
func (a AppInstallArgs) IsUnattended() bool {
	return strings.HasPrefix(a.Intent, AppInstallUnattendedPrefix)
}

// AppInstallFrameCorrelation is the correlation id of an app_install whose
// caller sent no submission id: derived from the id of the Hub's request
// frame, which the Hub records the request's authority under and the Worker
// reports the job with.
func AppInstallFrameCorrelation(frameRequestID string) string {
	return "frame-" + frameRequestID
}

// AppInstallArgsFor returns the arguments of an explicit install with intent:
// AllowNew is set as an older Worker needs it.
func AppInstallArgsFor(workerID, path, intent string) AppInstallArgs {
	return AppInstallArgs{WorkerID: workerID, Path: path, Intent: intent, AllowNew: intent != AppInstallIntentUpdateOnly}
}

// Validate checks the Worker id, the intent and the shape of the path; the
// Worker applies the confinement of the Minion files folder.
func (a AppInstallArgs) Validate() error {
	if a.WorkerID != "" && !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	if err := validJobID("submission_id", a.SubmissionID); err != nil {
		return err
	}
	if a.IsUnattended() {
		// The wire form older intermediaries refuse (gate B finding 1).
		switch {
		case a.Path != "":
			return invalid("path", "is empty in an unattended install (its APK is in unattended_path)")
		case a.AllowNew:
			return invalid("allow_new", "is not sent with an unattended install")
		}
	} else if a.UnattendedPath != "" {
		return invalid("unattended_path", "is only taken by an unattended intent")
	}
	if a.SHA256 != "" && !validSHA256Hex(a.SHA256) {
		return invalid("sha256", "must be 64 lowercase hex digits")
	}
	switch strings.TrimPrefix(a.Intent, AppInstallUnattendedPrefix) {
	case "":
		if a.IsUnattended() {
			return invalid("intent", "must be install, update_only or reinstall")
		}
	case AppInstallIntentInstall, AppInstallIntentReinstall:
	case AppInstallIntentUpdateOnly:
		if a.AllowNew {
			return invalid("allow_new", "contradicts intent update_only")
		}
	default:
		return invalid("intent", "must be install, update_only or reinstall")
	}
	if a.IsUnattended() {
		if err := ValidAppInstallPath(a.UnattendedPath); err != nil {
			var ae *ArgumentError
			if errors.As(err, &ae) {
				return invalid("unattended_path", "%s", ae.Reason)
			}
			return err
		}
		return nil
	}
	return ValidAppInstallPath(a.Path)
}

// validJobID checks an optional job or submission id: at most
// AppInstallMaxIDLen bytes of letters, digits, "-" and "_".
func validJobID(field, id string) error {
	if len(id) > AppInstallMaxIDLen {
		return invalid(field, "is longer than %d bytes", AppInstallMaxIDLen)
	}
	for _, c := range id {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return invalid(field, "may hold only letters, digits, \"-\" and \"_\"")
		}
	}
	return nil
}

// ValidAppInstallDir checks a folder relative to the Minion files folder
// ("" is its top): the rules of ValidAppInstallPath without the .apk name.
func ValidAppInstallDir(p string) error {
	if p == "" {
		return nil
	}
	switch {
	case len(p) > AppInstallMaxPath:
		return invalid("dir", "is longer than %d bytes", AppInstallMaxPath)
	case strings.HasPrefix(p, "/"):
		return invalid("dir", "must be relative to the Minion files folder")
	case strings.ContainsAny(p, "\x00\\"):
		return invalid("dir", "must not contain NUL or a backslash")
	}
	for _, el := range strings.Split(p, "/") {
		if el == "" || el == "." || el == ".." {
			return invalid("dir", "must not contain empty, \".\" or \"..\" elements")
		}
	}
	return nil
}

// ValidAppInstallPath checks a path relative to the Minion files folder:
// not empty, relative, no "." or ".." elements, no empty element, an .apk
// file name, no NUL or backslash.
func ValidAppInstallPath(p string) error {
	switch {
	case p == "":
		return invalid("path", "is required (the APK, relative to the Minion files folder)")
	case len(p) > AppInstallMaxPath:
		return invalid("path", "is longer than %d bytes", AppInstallMaxPath)
	case strings.HasPrefix(p, "/"):
		return invalid("path", "must be relative to the Minion files folder")
	case strings.ContainsAny(p, "\x00\\"):
		return invalid("path", "must not contain NUL or a backslash")
	}
	for _, el := range strings.Split(p, "/") {
		if el == "" || el == "." || el == ".." {
			return invalid("path", "must not contain empty, \".\" or \"..\" elements")
		}
	}
	if !strings.HasSuffix(strings.ToLower(p), ".apk") {
		return invalid("path", "must name an .apk file")
	}
	return nil
}

// AppInstallResult is the result of app_install, and the last attempt of
// app_install_status. It never holds file contents. With the job contract
// (proto.FeatureAppInstallJobsV1) it is one job: JobID (equal to RequestID),
// Phase, ReasonCode, Source, NextAction and the times.
type AppInstallResult struct {
	// RequestID names the attempt (the job id with the job contract).
	RequestID string `json:"request_id,omitempty"`
	// JobID is the stable id of the install job.
	JobID string `json:"job_id,omitempty"`
	// Outcome is one of the AppInstall* outcomes (the v1 meaning of Phase).
	Outcome string `json:"outcome"`
	// Phase is one of the AppJob* phases.
	Phase string `json:"phase,omitempty"`
	// Reason explains a refusal, a failure or what to do on the device.
	Reason string `json:"reason,omitempty"`
	// ReasonCode is one of the AppReason* codes (or an Android status name).
	ReasonCode string `json:"reason_code,omitempty"`
	// NextAction says what to do next, in words; empty when nothing is to do.
	NextAction string `json:"next_action,omitempty"`
	// Source is hub or local.
	Source string `json:"source,omitempty"`
	// Intent is the effective install intent of the job.
	Intent string `json:"intent,omitempty"`
	// Position is the place of a queued job in the queue (1: next).
	Position int `json:"position,omitempty"`
	// CancelRequested says a cancellation was asked for and Android has not
	// answered it yet.
	CancelRequested bool `json:"cancel_requested,omitempty"`
	// CreatedAt, UpdatedAt and FinishedAt are RFC 3339 times with
	// milliseconds (FinishedAt empty while the job runs); Deadline is when a
	// waiting job expires.
	CreatedAt  string `json:"created_at,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
	Deadline   string `json:"deadline,omitempty"`
	// Path is the APK relative to the Minion files folder.
	Path string `json:"path,omitempty"`
	// SHA256 and Size are those of the APK the Worker handed over.
	SHA256 string `json:"sha256,omitempty"`
	Size   int64  `json:"size,omitempty"`
	// Package, VersionCode, VersionName and Label are what the APK says
	// (empty when the app did not read it).
	Package     string `json:"package,omitempty"`
	VersionCode int64  `json:"version_code,omitempty"`
	VersionName string `json:"version_name,omitempty"`
	Label       string `json:"label,omitempty"`
	// SignerSHA256 is the SHA-256 of the APK's signing certificate.
	SignerSHA256 string `json:"signer_sha256,omitempty"`
	// InstalledVersionCode is the version code installed before (0 none).
	InstalledVersionCode int64 `json:"installed_version_code,omitempty"`
	// NewInstall says the app was not installed before.
	NewInstall bool `json:"new_install,omitempty"`
}

// appInstallAuditBudget bounds the detail AppInstallAuditDetail returns, in
// runes: the audit row holds at most MaxAuditFieldLen, and the Hub adds its
// own pairs (proof, client rule) to it.
const appInstallAuditBudget = 176

// AppInstallAuditDetail is the detail of the Hub's audit row of an app
// install: the package, the version code, the signer (the SHA-256 of its
// certificate, key "signer": audit keys hold only a-z and "_"), whether it is a new
// install, and the reason of an outcome other than installed. It never holds a
// path or file contents. Every value is one word of the audit grammar (no
// space, "=" or quote: they become "_"), and the whole stays within the audit
// field limit (the reason is shortened first, then the package), so the row
// is never refused.
func AppInstallAuditDetail(r AppInstallResult) string {
	word := func(s string, n int) string {
		s = proto.SafeText(strings.Join(strings.Fields(s), "_"), n)
		s = strings.Map(func(c rune) rune {
			if c == '=' || c == '"' || c == '\'' || unicode.IsSpace(c) || !unicode.IsPrint(c) {
				return '_'
			}
			return c
		}, s)
		if s == "" {
			return "none"
		}
		return s
	}
	rest := " version_code=" + strconv.FormatInt(r.VersionCode, 10) + " signer=" + word(r.SignerSHA256, 64) +
		" new_install=" + strconv.FormatBool(r.NewInstall)
	if r.JobID != "" && len(r.JobID) <= AppInstallMaxIDLen {
		rest = " job=" + word(r.JobID, AppInstallMaxIDLen) + rest
	}
	room := appInstallAuditBudget - utf8.RuneCountInString(rest) - len("package=")
	d := "package=" + word(r.Package, max(8, min(room-1, 100))) + rest
	if r.Reason != "" && r.Outcome != AppInstallInstalled {
		if room := appInstallAuditBudget - utf8.RuneCountInString(d) - len(" reason="); room >= 8 {
			d += " reason=" + word(r.Reason, room-1)
		}
	}
	return d
}

// AppInstallStatusArgs are the arguments of app_install_status.
type AppInstallStatusArgs struct {
	WorkerID string `json:"worker_id,omitempty"`
	// ID looks one install job up (proto.FeatureAppInstallJobsV1); the result
	// then has Job.
	ID string `json:"id,omitempty"`
	// Dir is the folder of the Minion files folder to list ("" its top), and
	// Cursor the NextCursor of the page before (AND-36).
	Dir    string `json:"dir,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	// Hash names one APK (relative to the Minion files folder) the Worker
	// hashes now, whatever the listing's budget; the result then has Hashed
	// (recheck residual 03: an install always names the chosen file's
	// digest). Needs proto.FeatureAppInstallJobsV1.
	Hash string `json:"hash,omitempty"`
}

// Validate checks the Worker id, the job id, the folder and the cursor.
func (a AppInstallStatusArgs) Validate() error {
	if a.WorkerID != "" && !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	if err := validJobID("id", a.ID); err != nil {
		return err
	}
	if len(a.Cursor) > AppInstallMaxCursor {
		return invalid("cursor", "is longer than %d bytes", AppInstallMaxCursor)
	}
	if a.Hash != "" {
		if err := ValidAppInstallPath(a.Hash); err != nil {
			var ae *ArgumentError
			if errors.As(err, &ae) {
				return invalid("hash", "%s", ae.Reason)
			}
			return err
		}
	}
	return ValidAppInstallDir(a.Dir)
}

// AppInstallFile is one APK file of the listed folder of the Minion files
// folder; Path is relative to the Minion files folder.
type AppInstallFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	// SHA256 is the digest of the file's bytes when the Worker listed it
	// (omitted when it did not hash it within the listing's budget); an
	// install of this entry sends it, so the Worker installs only these
	// bytes (gate B finding 3).
	SHA256 string `json:"sha256,omitempty"`
}

// States of the file list of app_install_status (AND-36).
const (
	// AppFilesOK: the folder was read; Files and Dirs hold what it has.
	AppFilesOK = "ok"
	// AppFilesEmpty: the folder was read and holds no APK and no folder.
	AppFilesEmpty = "empty"
	// AppFilesUnavailable: the folder cannot be read (FilesReason says why);
	// an empty list then says nothing about the folder.
	AppFilesUnavailable = "unavailable"
)

// AppInstallLimits are the effective limits of an install, advertised before
// an upload (AND-36). MaxUploadBytes is the largest APK that can still be
// pushed and then installed with the free space now (the upload, the job's
// staged copy and the app's copy); MaxInstallBytes that of an APK already in
// the folder.
type AppInstallLimits struct {
	MaxAPKBytes     int64 `json:"max_apk_bytes"`
	MaxPathBytes    int   `json:"max_path_bytes"`
	FreeBytes       int64 `json:"free_bytes,omitempty"`
	MaxUploadBytes  int64 `json:"max_upload_bytes,omitempty"`
	MaxInstallBytes int64 `json:"max_install_bytes,omitempty"`
	MaxActiveJobs   int   `json:"max_active_jobs"`
}

// AppInstallStatus is the result of app_install_status.
type AppInstallStatus struct {
	// Ready says whether the app can install apps now; BlockReason why not.
	Ready       bool   `json:"ready"`
	BlockReason string `json:"block_reason,omitempty"`
	// Last is the last attempt the app reported, nil without one.
	Last *AppInstallResult `json:"last,omitempty"`
	// Files are the .apk files of the listed folder (at most
	// AppInstallMaxListed per page, by name).
	Files []AppInstallFile `json:"files"`
	// FilesState is one of the AppFiles* states and FilesReason the reason
	// of unavailable.
	FilesState  string `json:"files_state,omitempty"`
	FilesReason string `json:"files_reason,omitempty"`
	// Dir is the listed folder, Dirs its subfolders (relative to the Minion
	// files folder) and NextCursor the cursor of the next page, empty on the
	// last one.
	Dir        string   `json:"dir,omitempty"`
	Dirs       []string `json:"dirs,omitempty"`
	NextCursor string   `json:"next_cursor,omitempty"`
	// Limits are the effective limits of an install.
	Limits *AppInstallLimits `json:"limits,omitempty"`
	// Jobs are the unfinished install jobs in queue order, then the newest
	// finished ones (at most AppInstallMaxListedJobs).
	Jobs []AppInstallResult `json:"jobs,omitempty"`
	// Job is the job the arguments named by id.
	Job *AppInstallResult `json:"job,omitempty"`
	// Hashed is the file Hash named with its size and digest (nil without
	// Hash, or from a Worker that does not hash on demand).
	Hashed *AppInstallFile `json:"hashed,omitempty"`
	// AppError is a storage or dispatch error the app reported (AND-41).
	AppError string `json:"app_error,omitempty"`
	// Installer is the Android installer of record of the Minion app (API
	// 30+) and UpdateOwner its update owner (API 34+); absent when unknown.
	Installer   *string `json:"installer,omitempty"`
	UpdateOwner *string `json:"update_owner,omitempty"`
}

// AppInstallCancelArgs are the arguments of app_install_cancel.
type AppInstallCancelArgs struct {
	WorkerID string `json:"worker_id,omitempty"`
	// ID is the install job to cancel.
	ID string `json:"id"`
}

// Validate checks the Worker id and the job id.
func (a AppInstallCancelArgs) Validate() error {
	if a.WorkerID != "" && !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	if a.ID == "" {
		return invalid("id", "is required (the job id app_install answered)")
	}
	return validJobID("id", a.ID)
}

func init() {
	install := MustActionSet(ActionAppInstall)
	Register(Op{
		Name: OpAppInstall,
		Summary: "Install an app on an Android Worker from an APK in its Minion files folder (owner or admin, or a session with the apps_install flag); " +
			"intent install (new app or update), update_only or reinstall; without intent allow_new keeps its old meaning.",
		Scope: ScopeWorker, Actions: install, Mutates: true,
		Args: reflect.TypeFor[AppInstallArgs](), Result: reflect.TypeFor[AppInstallResult](),
	})
	Register(Op{
		Name:    OpAppInstallStatus,
		Summary: "Show whether an Android Worker can install apps, its install jobs (one by id), the effective limits and the APK files of a folder of its Minion files folder.",
		Scope:   ScopeWorker, Actions: install,
		Args: reflect.TypeFor[AppInstallStatusArgs](), Result: reflect.TypeFor[AppInstallStatus](),
	})
	Register(Op{
		Name:    OpAppInstallCancel,
		Summary: "Cancel one app install job of an Android Worker by its id; a job Android finished meanwhile reports its real outcome.",
		Scope:   ScopeWorker, Actions: install, Mutates: true,
		Args: reflect.TypeFor[AppInstallCancelArgs](), Result: reflect.TypeFor[AppInstallResult](),
	})
}
