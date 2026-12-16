package agent

// App install on the Android Worker (v0.25.0, docs/guides/android-apps.md),
// Worker side. The Worker never installs anything itself: it checks the APK
// that file transfer put into the Minion files folder (the confinement of
// internal/filexfer: a relative path, no symbolic link on the way, a regular
// file, at most ops.AppInstallMaxBytes), copies it while hashing it into an
// immutable staged copy of its own, and hands the job to the app
// (AppInstaller.kt), which checks the archive (package, version, signer, not
// Minion itself), streams it into a PackageInstaller session while hashing it
// against the digest of the job, and reports the outcome.
//
// Every install is a durable job (AND-06, contract C4): a row of the Worker
// store (store.AppJob) with a stable id, written together with the staged
// copy before app_install answers. One dispatcher (appInstaller.tick) hands
// the jobs to the app in submission order, one at a time; a job that waits
// for a confirmation on the device does not hold the queue, so a following
// job that Android installs silently still runs. The dispatcher enforces the
// hand-off deadline (the app must take a job) and the 30-minute confirmation
// deadline on every tick, also right after a restart, cancels only the job
// it names and deletes a staged copy only after the job's terminal result is
// stored. The admission lock is held only to check and write the store,
// never while a job waits.
//
// Handover (files in <state>/update, the app's private storage; every write is
// a write of a temporary file and a rename), next to the self-update files:
//
//	app-install-jobs.json      Worker -> app: the dispatched unfinished jobs
//	                           (schema 2, appJobsHandoff), with a cancel flag.
//	                           A job missing from it is withdrawn.
//	app-install-status.json    app -> Worker: readiness and the state of every
//	                           job it holds (schema 2, appInstallAppState).
//	app-jobs/<id>.apk          the staged copy of a job.
//
// The v1 handover (app-install-pending.json, one request; the app's
// app-install-history.jsonl) is imported once into the store
// (importLegacy).
//
// Every process of the app's user can rewrite those files: the app does not
// trust the job's facts about the archive, it reads them from the archive
// itself, requires the streamed bytes to have the job's digest, and the Hub
// decides who may ask at all.

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/filexfer"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// Names of the app install handover files in <state>/update.
const (
	appInstallJobsFile    = "app-install-jobs.json"
	appInstallAppFile     = "app-install-status.json"
	appInstallStageDir    = "app-jobs"
	appInstallImported    = ".app-install-imported"
	appInstallRequestFile = "app-install-pending.json"  // v1, imported once
	appInstallHistoryFile = "app-install-history.jsonl" // v1 app history, imported once
)

// Timings of the app install jobs.
const (
	// appInstallPoll is how often the dispatcher reads the app's answer.
	appInstallPoll = 500 * time.Millisecond
	// appInstallHandoff is how long the app may take to take a dispatched job
	// (it reads the jobs on the Worker service tick).
	appInstallHandoff = 2 * time.Minute
	// appInstallConfirm is how long a job may wait for a confirmation on the
	// device before it expires.
	appInstallConfirm = 30 * time.Minute
	// appInstallWait bounds how long app_install waits for an outcome before
	// it answers with the running job (the Hub waits two minutes).
	appInstallWait = 75 * time.Second
	// appInstallKeepFinished is how many finished jobs the store keeps.
	appInstallKeepFinished = 50
	// appInstallRetryAuth is how long the dispatcher waits before it asks
	// the Hub again after a re-decision could not be made (offline, error).
	appInstallRetryAuth = 10 * time.Second
	// appInstallReportTimeout bounds one app_job_v1 call.
	appInstallReportTimeout = 15 * time.Second
)

// AppJobStore is the Worker store as the install queue uses it;
// *store.Store implements it.
type AppJobStore interface {
	AddAppJob(ctx context.Context, j store.AppJob) (store.AppJob, error)
	SaveAppJob(ctx context.Context, j store.AppJob) error
	AppJob(ctx context.Context, id string) (store.AppJob, bool, error)
	AppJobBySubmission(ctx context.Context, submissionID, sha256 string) (store.AppJob, bool, error)
	ActiveAppJobs(ctx context.Context) ([]store.AppJob, error)
	RecentAppJobs(ctx context.Context, n int) ([]store.AppJob, error)
	StagedAppJobs(ctx context.Context) ([]store.AppJob, error)
	UnreportedAppJobs(ctx context.Context, n int) ([]store.AppJob, error)
	PruneAppJobs(ctx context.Context, keep int) (int64, error)
}

// AppHub is the Hub connection as the install queue uses it (*CallClient):
// the private call op app_job_v1 and the welcome that says whether the Hub
// takes it.
type AppHub interface {
	Do(ctx context.Context, op string, args, out any) error
	Welcome() (HubWelcome, bool)
}

var _ AppJobStore = (*store.Store)(nil)

// appJobsHandoff is app-install-jobs.json.
type appJobsHandoff struct {
	Schema    int       `json:"schema"`
	UpdatedAt time.Time `json:"updated_at"`
	// HubController says that the Hub authorizes managed installs (its
	// last welcome set controller_v1): the app uses an eligible controller
	// only then.
	HubController bool             `json:"hub_controller,omitempty"`
	Jobs          []appHandoffItem `json:"jobs"`
}

// appHandoffItem is one dispatched job of app-install-jobs.json.
type appHandoffItem struct {
	ID         string `json:"id"`
	Generation int    `json:"generation"`
	// Path is the absolute path of the job's staged copy, RelPath the file
	// in the Minion files folder it was copied from.
	Path     string `json:"path"`
	RelPath  string `json:"rel_path"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	Intent   string `json:"intent"`
	AllowNew bool   `json:"allow_new"`
	Source   string `json:"source"`
	// ConfirmDeadlineMS is how long a confirmation on the device may take
	// from when Android asks; Cancel withdraws the job.
	ConfirmDeadlineMS int64     `json:"confirm_deadline_ms"`
	Cancel            bool      `json:"cancel,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	// Unattended: only the controller may install the job; without an
	// eligible controller the app refuses it before Android shows anything.
	Unattended bool `json:"unattended,omitempty"`
	// ControllerAuthorization is the Hub's authorization of the facts the
	// controller signed for this generation (app_controller.go).
	ControllerAuthorization *proto.ControllerAuthorization `json:"controller_authorization,omitempty"`
}

// appInstallRequest is the v1 app-install-pending.json (imported once).
type appInstallRequest struct {
	Schema    int       `json:"schema"`
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	RelPath   string    `json:"rel_path"`
	SHA256    string    `json:"sha256"`
	Size      int64     `json:"size"`
	AllowNew  bool      `json:"allow_new"`
	Intent    string    `json:"intent"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// appInstallAppState is app-install-status.json, written by the app.
type appInstallAppState struct {
	Schema      int    `json:"schema"`
	Ready       bool   `json:"ready"`
	BlockReason string `json:"block_reason,omitempty"`
	// Jobs is every job the app holds (schema 2).
	Jobs []appInstallAppAttempt `json:"jobs,omitempty"`
	// Attempt is the v1 single attempt (an app of v0.35 and older).
	Attempt *appInstallAppAttempt `json:"attempt,omitempty"`
	// Error is a persistence or dispatch error of the app (AND-41).
	Error string `json:"error,omitempty"`
	// Package is the Minion app's installer of record (API 30+) and update
	// owner (API 34+), each absent when unknown (AND-03).
	Package *apkPackageFacts `json:"package,omitempty"`
}

// appInstallAppAttempt is one job (or the v1 attempt) of
// app-install-status.json.
type appInstallAppAttempt struct {
	ID                   string `json:"id"`
	Generation           int    `json:"generation,omitempty"`
	State                string `json:"state"`
	Reason               string `json:"reason,omitempty"`
	ReasonCode           string `json:"reason_code,omitempty"`
	Package              string `json:"package,omitempty"`
	VersionCode          int64  `json:"version_code,omitempty"`
	VersionName          string `json:"version_name,omitempty"`
	Label                string `json:"label,omitempty"`
	SignerSHA256         string `json:"signer_sha256,omitempty"`
	InstalledVersionCode int64  `json:"installed_version_code,omitempty"`
	NewInstall           bool   `json:"new_install,omitempty"`
	// ControllerFacts are the facts the controller signed for a managed
	// install of this generation; ControllerResult its signed result.
	ControllerFacts  *proto.ControllerSigned `json:"controller_facts,omitempty"`
	ControllerResult *proto.ControllerSigned `json:"controller_result,omitempty"`
}

// Job states the app reports (AppInstaller.kt).
const (
	appStateQueued           = "queued"
	appStateChecking         = "checking"
	appStateInstalling       = "installing"
	appStateConfirmation     = "needs_confirmation_on_device"
	appStateWaiting          = "waiting_for_android"
	appStateInstalled        = "installed"
	appStateRefused          = "refused"
	appStateFailed           = "failed"
	appStateDeclined         = "declined"
	appStateAlreadyInstalled = "already_installed"
	appStateCancelled        = "cancelled"
	appStateExpired          = "expired"
	appStateInterrupted      = "interrupted"
	// appStateRecreate: the app closed the job's lost Android session and
	// asks for one replacement generation.
	appStateRecreate = "recreate_requested"
)

// appInstaller is the Worker side of app_install, app_install_status and
// app_install_cancel.
type appInstaller struct {
	executor *Executor
	// dir is <state>/update, confine the Minion files folder.
	dir, confine string
	// unavailable is why file transfer (and so the folder) is unavailable;
	// "" when it is available.
	unavailable string
	// floor is the identity floor of the file transfer roots (nil: none, tests).
	floor func() *filexfer.Floor
	st    AppJobStore
	now   func() time.Time
	// free overrides the free space of the file systems (tests: one file
	// system for the folder and the staging).
	free func() (avail, total int64, ok bool)
	// staging is the size of the stagings in flight; spaceMu makes the free
	// space check and the reservation of a staging one step.
	staging atomic.Int64
	spaceMu sync.Mutex
	// poll, handoff, confirm and wait override the timings (tests).
	poll, handoff, confirm, wait time.Duration
	// mu serializes the dispatcher and the admission: it is held only to
	// read and write the store and the handover files, never while a job
	// waits for the app or the person.
	mu   sync.Mutex
	wake chan struct{}
	// imported says importLegacy ran (under mu).
	imported bool
	// hub is the Hub connection (nil: none, as with an older Hub).
	hub func() AppHub
	// inCall holds the jobs whose submitting app_install is still being
	// answered: the Hub decided their authority in that very call, so their
	// first hand-off needs no re-decision (under mu).
	inCall map[string]bool
	// alone holds the in-call jobs that were queued behind no other job
	// when they were admitted (under mu).
	alone map[string]bool
	// authorizing holds the jobs whose re-decision runs, authAfter when a
	// job may be asked about again (under mu).
	authorizing map[string]bool
	authAfter   map[string]time.Time
	// recreate holds the jobs whose Android session the app asks to
	// recreate (it reported recreate_requested; under mu).
	recreate map[string]bool
	// delivering says an outcome delivery runs.
	delivering atomic.Bool
	// The controller relay (app_controller.go): the Hub's authorizations of
	// managed installs by job, the jobs being asked about and when a job may
	// be asked about again (under mu); whether the Hub announced the
	// controller kinds at its last welcome; the enrollment in flight and
	// when it may be sent again (unix ms).
	ctlAuth map[string]ctlAuthEntry
	// ctlFacts is the digest of the facts the app last reported per job:
	// an authorization is handed over only for those facts (gate B
	// finding 11).
	ctlFacts       map[string]string
	ctlAsking      map[string]bool
	ctlAfter       map[string]time.Time
	ctlHub         atomic.Bool
	ctlEnrolling   atomic.Bool
	ctlEnrollAfter atomic.Int64
	// ctlUpdate holds session creation across a managed Worker update
	// (app_controller.go). Both fields are guarded by mu.
	ctlUpdate      managedUpdateHold
	ctlUpdateCheck time.Time
	// Make this device hands-off: one Hub request at a time, and the id of
	// the app's request being answered (app_handsoff.go).
	ctlHandsoffAsking atomic.Bool
	ctlHandsoffAfter  atomic.Int64
	// runCtx is the context of the dispatcher (background work ends with it).
	runCtx context.Context
	// listSums caches the digests of listed files (listDigest).
	listMu   sync.Mutex
	listSums map[string]listDigestEntry
}

// SetHub gives the queue its Hub connection, looked up on every use.
func (a *appInstaller) SetHub(hub func() AppHub) { a.hub = hub }

// hubSnapshot reads the Hub connection once: the client when it takes
// app_job_v1, and whether a connection is up at all. One reading decides
// both, so a compatible connection that comes up meanwhile is never taken
// for an older Hub (Release A re-check, residual 06).
func (a *appInstaller) hubSnapshot() (jobs AppHub, connected bool) {
	if a.hub == nil {
		return nil, false
	}
	h := a.hub()
	if h == nil {
		return nil, false
	}
	w, up := h.Welcome()
	if !up {
		return nil, false
	}
	if !w.AppJobV1 {
		return nil, true
	}
	return h, true
}

// hubForJobs returns the Hub connection when it takes app_job_v1.
func (a *appInstaller) hubForJobs() AppHub {
	h, _ := a.hubSnapshot()
	return h
}

func (a *appInstaller) maps() {
	if a.inCall == nil {
		a.inCall, a.authorizing, a.authAfter, a.recreate = map[string]bool{}, map[string]bool{}, map[string]time.Time{}, map[string]bool{}
		a.alone = map[string]bool{}
	}
	if a.ctlAuth == nil {
		a.ctlAuth, a.ctlAsking, a.ctlAfter = map[string]ctlAuthEntry{}, map[string]bool{}, map[string]time.Time{}
		a.ctlFacts = map[string]string{}
	}
}

// AttachAppInstall registers app_install, app_install_status and
// app_install_cancel with the executor and announces
// proto.FeatureAppInstallV1 and proto.FeatureAppInstallJobsV1. The Android
// app build calls it (its app reads the jobs); stateDir is the Worker's
// state folder, confine the Minion files folder and st the Worker store of
// the job queue. unavailable is why file transfer is unavailable ("" when it
// is). The caller runs the returned installer's Run until the Worker stops.
func (e *Executor) AttachAppInstall(stateDir, confine string, floor func() *filexfer.Floor, st AppJobStore, unavailable string) *appInstaller {
	a := &appInstaller{executor: e, dir: filepath.Join(stateDir, apkUpdateDir), confine: confine, floor: floor, st: st,
		unavailable: unavailable, wake: make(chan struct{}, 1)}
	a.restoreManagedUpdateHold()
	e.appInstall.Store(a)
	e.Handle(ops.OpAppInstall, a.handleInstall)
	e.Handle(ops.OpAppInstallStatus, a.handleStatus)
	e.Handle(ops.OpAppInstallCancel, a.handleCancel)
	e.Handle(ops.OpDevicePackages, a.handleDevicePackages)
	e.Handle(ops.OpDeviceHandsoff, a.handleDeviceHandsoff)
	return a
}

// Run is the dispatcher loop: a tick on every poll and on every kick, until
// ctx ends.
func (a *appInstaller) Run(ctx context.Context) {
	a.mu.Lock()
	a.runCtx = ctx
	a.mu.Unlock()
	t := time.NewTicker(a.timing(a.poll, appInstallPoll))
	defer t.Stop()
	for {
		a.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-a.wake:
		}
	}
}

// kick asks the dispatcher for a tick now.
func (a *appInstaller) kick() {
	if a.wake == nil {
		return
	}
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *appInstaller) timing(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

func (a *appInstaller) clock() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

func (a *appInstaller) openRoot() (*filexfer.Root, error) {
	var fl *filexfer.Floor
	if a.floor != nil {
		fl = a.floor()
	}
	// The same resolution as a file copy into the folder (the pane root
	// confined to it): the configured path is made canonical first, so a
	// symlink in its system part (/data/user/0 -> /data/data) is not refused.
	return filexfer.OpenConfineRoot(filexfer.RootOptions{Floor: fl, Confine: a.confine, ConfineLabel: ConfineLabelAndroid})
}

// appState reads app-install-status.json; ok is false when the app has not
// written it.
func (a *appInstaller) appState() (appInstallAppState, bool) {
	b, err := os.ReadFile(filepath.Join(a.dir, appInstallAppFile))
	if err != nil || len(b) > 1<<20 {
		return appInstallAppState{}, false
	}
	var st appInstallAppState
	if json.Unmarshal(b, &st) != nil || st.Schema < 1 {
		return appInstallAppState{}, false
	}
	return st, true
}

// readHandoff reads app-install-jobs.json.
func (a *appInstaller) readHandoff() (appJobsHandoff, bool) {
	b, err := os.ReadFile(filepath.Join(a.dir, appInstallJobsFile))
	if err != nil {
		return appJobsHandoff{}, false
	}
	var h appJobsHandoff
	return h, json.Unmarshal(b, &h) == nil
}

func (a *appInstaller) writeFile(name string, v any) error {
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(a.dir, "."+name+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(a.dir, name))
}

// stagePath is the staged copy of job id.
func (a *appInstaller) stagePath(id string) string {
	return filepath.Join(a.dir, appInstallStageDir, id+".apk")
}

// jobRefusal is a refusal at admission that still becomes a job (with its
// id), blocked with a reason code.
type jobRefusal struct{ code, reason, next string }

func (r *jobRefusal) Error() string { return r.reason }

// stage opens rel inside the Minion files folder (a regular file reached
// without a symbolic link, at most ops.AppInstallMaxBytes), checks the free
// space for the job's copies and copies it into the staged copy of job id
// while hashing it. It returns the size and SHA-256 of exactly the bytes it
// copied. Too little free space is a *jobRefusal.
func (a *appInstaller) stage(ctx context.Context, rel, id string) (size int64, digest string, err error) {
	root, err := a.openRoot()
	if err != nil {
		return 0, "", fileErr(err, "the Minion files folder cannot be opened")
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, "", apiErr(proto.CodeNotFound, "", "no such file in the Minion files folder: "+proto.SafeText(rel, 200))
		}
		return 0, "", fileErr(err, "the file cannot be opened")
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return 0, "", internalErr("stat", err)
	}
	if !fi.Mode().IsRegular() {
		return 0, "", apiErr(proto.CodeFileTypeRefused, "", "the path is not a regular file")
	}
	if fi.Size() <= 0 {
		return 0, "", apiErr(proto.CodeInvalidArgument, "path", "the file is empty")
	}
	if fi.Size() > ops.AppInstallMaxBytes {
		return 0, "", apiErr(proto.CodeTransferTooLarge, "", "the APK is larger than 512 MiB")
	}
	// The check and the reservation of this staging are one step, so two
	// installs at once cannot both count the same free space.
	a.spaceMu.Lock()
	if lim := a.limits(root); lim.FreeBytes > 0 && fi.Size() > lim.MaxInstallBytes {
		a.spaceMu.Unlock()
		return 0, "", &jobRefusal{code: ops.AppReasonDiskSpace,
			reason: fmt.Sprintf("not enough free space: the install needs three copies of the APK (about %d MiB) "+
				"besides the space other installs need and the reserve, and %d MiB are free",
				(3*fi.Size())>>20, lim.FreeBytes>>20),
			next: "free space on the device, then install again"}
	}
	a.staging.Add(fi.Size())
	a.spaceMu.Unlock()
	defer a.staging.Add(-fi.Size())
	dst := a.stagePath(id)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return 0, "", internalErr("staging folder", err)
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, "", internalErr("staged copy", err)
	}
	done := false
	defer func() {
		if !done {
			_ = out.Close()
			_ = os.Remove(dst)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(ctxReader{ctx, f}, ops.AppInstallMaxBytes+1))
	if err != nil {
		return 0, "", fileErr(err, "the file cannot be copied")
	}
	if n != fi.Size() {
		return 0, "", apiErr(proto.CodeConflict, "", "the file changed while it was read")
	}
	if err := out.Sync(); err != nil {
		return 0, "", internalErr("staged copy", err)
	}
	if err := out.Close(); err != nil {
		return 0, "", internalErr("staged copy", err)
	}
	done = true
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// fsInfo is the free space of one file system.
type fsInfo struct {
	avail, total int64
	dev          uint64
	ok           bool
}

// reserve is the space a transfer leaves free on the file system (the
// receiving reserve of files.v1: 1 GiB or 5 %, the larger).
func (f fsInfo) reserve() int64 {
	return max(proto.MinFreeBytes, f.total/1000*proto.MinFreePermille)
}

// space returns the file systems of the Minion files folder and of the
// staging folder (the job's staged copy, the app's copy and Android's
// installer session live there or on the same data partition).
func (a *appInstaller) space(root *filexfer.Root) (files, stage fsInfo) {
	if a.free != nil {
		avail, total, ok := a.free()
		f := fsInfo{avail: avail, total: total, ok: ok}
		return f, f
	}
	if root != nil {
		if v, t, err := freeSpace(root.Fd()); err == nil {
			files = fsInfo{avail: v, total: t, ok: true}
			if _, _, dev, err := fsSpace(a.confine); err == nil {
				files.dev = dev
			}
		}
	}
	if err := os.MkdirAll(a.dir, 0o700); err == nil {
		if v, t, dev, err := fsSpace(a.dir); err == nil {
			stage = fsInfo{avail: v, total: t, dev: dev, ok: true}
		}
	}
	if !stage.ok {
		stage = files
	}
	return files, stage
}

// pendingBytes is the space the unfinished jobs and the stagings in flight
// still need on the staging file system: for every job the app's copy and
// Android's installer session (one copy left while Android asks on the
// device), for a staging in flight its three copies.
func (a *appInstaller) pendingBytes() int64 {
	var n int64
	if a.st != nil {
		if active, err := a.st.ActiveAppJobs(context.Background()); err == nil {
			for _, j := range active {
				if j.Phase == ops.AppJobWaitingForAndroid {
					n += j.Size
				} else {
					n += 2 * j.Size
				}
			}
		}
	}
	return n + 3*a.staging.Load()
}

// limits are the effective limits of an install (D6): the peak of
// simultaneous copies per file system. An APK already in the folder needs
// three more copies (the job's staged copy, the app's copy, Android's
// installer session), an upload a fourth (the file itself); every file
// system keeps the files.v1 transfer reserve, and the copies the unfinished
// jobs and the stagings in flight still need are counted first.
func (a *appInstaller) limits(root *filexfer.Root) ops.AppInstallLimits {
	lim := ops.AppInstallLimits{MaxAPKBytes: ops.AppInstallMaxBytes, MaxPathBytes: ops.AppInstallMaxPath,
		MaxActiveJobs: ops.AppInstallMaxActiveJobs}
	files, stage := a.space(root)
	if !stage.ok {
		return lim
	}
	lim.FreeBytes = max(stage.avail, 1)
	room := max(stage.avail-stage.reserve()-a.pendingBytes(), 0)
	lim.MaxInstallBytes = min(room/3, ops.AppInstallMaxBytes)
	if files.ok && files.dev != 0 && files.dev != stage.dev {
		// The upload lands on another file system than the copies.
		lim.MaxUploadBytes = min(lim.MaxInstallBytes, max(files.avail-files.reserve(), 0))
	} else {
		lim.MaxUploadBytes = min(room/4, ops.AppInstallMaxBytes)
	}
	return lim
}

// fileErr maps a confinement refusal to its proto error, any other error to
// an internal one.
func fileErr(err error, what string) error {
	var r *filexfer.Refusal
	if errors.As(err, &r) {
		return apiErr(r.Code, "", r.Msg)
	}
	return internalErr(what, err)
}

// ctxReader stops a long read when the call ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// appFromHub requires a request through the Hub, which decides and audits
// every install (a local caller is refused), for this Worker.
func appFromHub(rq Request, workerID string) error {
	if rq.Origin == nil {
		return apiErr(proto.CodeForbidden, "", "app installs run through the Hub, which authorizes and audits them: use minion apps install with a Hub")
	}
	if rq.TargetWorkerID != "" && workerID != "" && workerID != rq.TargetWorkerID {
		return apiErr(proto.CodeForbidden, "", "worker_id names another Worker")
	}
	return nil
}

func noJobStore() error {
	return apiErr(proto.CodeInternal, "", "the install queue of this Worker is not available")
}

// handleInstall is app_install: it stages the APK, stores the job and
// answers once the job is durable, with its outcome when the app reports one
// within the wait.
func (a *appInstaller) handleInstall(ctx context.Context, rq Request) (any, error) {
	_, args, err := prepare[ops.AppInstallArgs](rq)
	if err != nil {
		return nil, err
	}
	if err := appFromHub(rq, args.WorkerID); err != nil {
		return nil, err
	}
	if args.SubmissionID == "" && rq.FrameRequestID != "" {
		// A caller without a submission id: the Hub recorded the request's
		// authority under the id of the request frame (Release A re-check
		// finding 1).
		args.SubmissionID = ops.AppInstallFrameCorrelation(rq.FrameRequestID)
	}
	return a.admit(ctx, args, ops.AppJobSourceHub, rq.Origin)
}

// LocalInstall is the install of a local gesture in the Minion app's files
// browser (AND-02): the same intake, queue, checks and job contract as a Hub
// request, recorded with the local source; never a forged Hub request.
func (a *appInstaller) LocalInstall(ctx context.Context, args ops.AppInstallArgs) (ops.AppInstallResult, error) {
	if err := args.Validate(); err != nil {
		return ops.AppInstallResult{}, apiErr(proto.CodeInvalidArgument, "", err.Error())
	}
	res, err := a.admit(ctx, args, ops.AppJobSourceLocal, nil)
	if err != nil {
		return ops.AppInstallResult{}, err
	}
	return res.(ops.AppInstallResult), nil
}

// admit stages the APK of args, stores its job with source and answers
// once the job is durable (with its outcome when the app reports one within
// the wait).
func (a *appInstaller) admit(ctx context.Context, args ops.AppInstallArgs, source string, origin *proto.Origin) (any, error) {
	if a.st == nil {
		return nil, noJobStore()
	}
	a.importOnce(ctx)
	res := ops.AppInstallResult{Path: args.APKPath()}
	active, err := a.st.ActiveAppJobs(ctx)
	if err != nil {
		return nil, internalErr("install queue", err)
	}
	if len(active) >= ops.AppInstallMaxActiveJobs {
		res.Outcome, res.ReasonCode = ops.AppInstallRefused, ops.AppReasonBusy
		res.Reason = fmt.Sprintf("this Worker has %d installs that are not finished, as many as it queues", len(active))
		res.NextAction = "wait for one of them to finish (minion apps status), or cancel one (minion apps cancel)"
		return res, nil
	}
	id, err := newAPKRequestID()
	if err != nil {
		return nil, internalErr("job id", err)
	}
	now := a.clock()
	job := store.AppJob{ID: id, SubmissionID: args.SubmissionID, RelPath: args.APKPath(), Intent: args.EffectiveIntent(),
		Source: source, Phase: ops.AppJobQueued, Created: now, Updated: now, Unattended: args.IsUnattended()}
	if origin != nil {
		if b, err := json.Marshal(origin); err == nil {
			job.Origin = string(b)
		}
	}
	size, digest, err := a.stage(ctx, args.APKPath(), id)
	var refusal *jobRefusal
	switch {
	case errors.As(err, &refusal):
		a.finish(&job, now, ops.AppJobBlocked, refusal.code, refusal.reason, refusal.next)
	case err != nil:
		return nil, err
	case args.SHA256 != "" && digest != args.SHA256:
		// Another file than the one the caller chose (gate B finding 3).
		a.removeStaged(a.stagePath(id))
		job.Size, job.SHA256 = size, digest
		a.finish(&job, now, ops.AppJobBlocked, ops.AppReasonFileChanged,
			"the file at this path changed after it was chosen (its SHA-256 is not the chosen file's)",
			"choose the file again, then install it")
		digest = ""
	default:
		job.Size, job.SHA256, job.Staged = size, digest, a.stagePath(id)
	}
	// The access map may have changed while the APK was copied (epic E4,
	// A18): an install it no longer allows is not queued.
	if err := decideWriteAgain(ctx); err != nil {
		a.removeStaged(job.Staged)
		return nil, err
	}
	a.mu.Lock()
	if args.SubmissionID != "" && digest != "" {
		// A transport retry of one submission (same submission id, same
		// bytes) answers with the job of the first.
		if prev, ok, err := a.st.AppJobBySubmission(ctx, args.SubmissionID, digest); err == nil && ok {
			a.mu.Unlock()
			a.removeStaged(job.Staged)
			return a.await(ctx, prev.ID, res), nil
		}
	}
	if job.Finished.IsZero() {
		if st, ok := a.appState(); !ok || !st.Ready {
			// AND-18: the app's readiness is no reason to refuse or to ask
			// someone to open the app; the job is queued with its bytes and
			// starts when the app (started with the Worker service) reports.
			job.ReasonCode = ops.AppReasonAppNotReady
			if !ok {
				job.Reason = "waits until the Minion app reports that it can install apps"
			} else {
				job.Reason = "waits: the Minion app cannot install apps now: " + proto.SafeText(orText(st.BlockReason, "not ready"), 200)
			}
		}
	}
	if !job.Finished.IsZero() {
		a.removeStaged(job.Staged)
		job.Staged = ""
	}
	ahead := false
	if job.Finished.IsZero() {
		if others, err := a.st.ActiveAppJobs(ctx); err != nil || len(others) > 0 {
			ahead = true
		}
	}
	stored, err := a.st.AddAppJob(ctx, job)
	if err == nil && stored.Finished.IsZero() {
		// The Hub decided this request just now: while it is answered, the
		// job's first hand-off stands on that decision, unless the job is
		// queued behind another one.
		a.maps()
		a.inCall[stored.ID] = true
		a.alone[stored.ID] = !ahead
	}
	a.mu.Unlock()
	if err != nil {
		a.removeStaged(job.Staged)
		return nil, internalErr("store the install job", err)
	}
	a.kick()
	if stored.Finished.IsZero() && stored.ReasonCode == ops.AppReasonAppNotReady {
		// The app cannot take a job now: nothing happens within this call,
		// so it answers at once with the queued job and its reason instead
		// of holding the caller (and its call stream) for the whole wait.
		a.mu.Lock()
		delete(a.inCall, stored.ID)
		delete(a.alone, stored.ID)
		a.mu.Unlock()
		return a.result(stored, a.position(ctx, stored), res), nil
	}
	if stored.Finished.IsZero() {
		defer func() {
			a.mu.Lock()
			delete(a.inCall, stored.ID)
			delete(a.alone, stored.ID)
			a.mu.Unlock()
		}()
		return a.await(ctx, stored.ID, res), nil
	}
	return a.result(stored, 0, res), nil
}

func (a *appInstaller) removeStaged(p string) {
	if p != "" {
		_ = os.Remove(p)
	}
}

// await waits for job id to finish or to wait for the device, at most the
// wait, and answers with its state then. It holds no lock while it waits.
func (a *appInstaller) await(ctx context.Context, id string, base ops.AppInstallResult) ops.AppInstallResult {
	until := a.clock().Add(a.timing(a.wait, appInstallWait))
	t := time.NewTicker(a.timing(a.poll, appInstallPoll))
	defer t.Stop()
	var last store.AppJob
	for {
		j, ok, err := a.st.AppJob(context.WithoutCancel(ctx), id)
		over := a.clock().After(until) || ctx.Err() != nil
		if err == nil && ok {
			last = j
			if !j.Finished.IsZero() || j.Phase == ops.AppJobWaitingForAndroid || over {
				return a.result(j, a.position(ctx, j), base)
			}
		} else if over {
			return a.result(last, 0, base)
		}
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
}

// position is the place of a queued job in the queue (1: next), 0 when it
// runs or finished.
func (a *appInstaller) position(ctx context.Context, j store.AppJob) int {
	if !j.Finished.IsZero() || !j.Dispatched.IsZero() {
		return 0
	}
	active, err := a.st.ActiveAppJobs(context.WithoutCancel(ctx))
	if err != nil {
		return 0
	}
	n := 0
	for _, o := range active {
		if o.Dispatched.IsZero() {
			n++
		}
		if o.ID == j.ID {
			return n
		}
	}
	return 0
}

func rfc3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}

// result maps a job onto the result (keeping base's path when the job has
// none).
func (a *appInstaller) result(j store.AppJob, pos int, base ops.AppInstallResult) ops.AppInstallResult {
	out := base
	if j.ID == "" {
		out.Outcome, out.Reason = ops.AppInstallFailed, "the install job cannot be read"
		return out
	}
	out.RequestID, out.JobID, out.Phase = j.ID, j.ID, j.Phase
	out.Outcome = jobOutcome(j)
	if j.RelPath != "" {
		out.Path = j.RelPath
	}
	out.SHA256, out.Size = j.SHA256, j.Size
	out.Package = proto.SafeText(j.Package, 255)
	out.VersionCode, out.InstalledVersionCode, out.NewInstall = j.VersionCode, j.InstalledCode, j.NewInstall
	out.VersionName = proto.SafeText(j.VersionName, 100)
	out.Label = proto.SafeText(j.Label, 100)
	out.SignerSHA256 = strings.ToLower(proto.SafeText(j.Signer, 300))
	out.Reason = proto.SafeText(j.Reason, 300)
	out.ReasonCode = proto.SafeText(j.ReasonCode, 64)
	out.NextAction = proto.SafeText(j.NextAction, 300)
	out.Source, out.Intent, out.Position = j.Source, j.Intent, pos
	out.CancelRequested = j.CancelRequested && j.Finished.IsZero()
	out.CreatedAt, out.UpdatedAt, out.FinishedAt = rfc3339(j.Created), rfc3339(j.Updated), rfc3339(j.Finished)
	if j.Phase == ops.AppJobWaitingForAndroid {
		out.Deadline = rfc3339(j.Deadline)
	}
	switch {
	case out.Reason == "" && j.Phase == ops.AppJobQueued && pos > 1:
		out.Reason = fmt.Sprintf("waits for %d earlier install(s) on this Worker", pos-1)
	case out.Reason == "" && j.Phase == ops.AppJobWaitingForAndroid:
		out.Reason = "Android asks for a confirmation on the device"
	}
	if out.NextAction == "" {
		out.NextAction = nextAction(j)
	}
	return out
}

// jobOutcome is the v1 outcome of a job: a declined confirmation stays
// refused, as v1 reported it.
func jobOutcome(j store.AppJob) string {
	if j.ReasonCode == ops.AppReasonDeclinedOnDevice {
		return ops.AppInstallRefused
	}
	return ops.AppJobOutcome(j.Phase)
}

// nextAction is the default next action of a phase.
func nextAction(j store.AppJob) string {
	if j.Phase == ops.AppJobBlocked && j.Intent == ops.AppInstallIntentUpdateOnly {
		switch j.ReasonCode {
		case "os_permission_denied":
			return "Android denied this silent upgrade. Check the install journal before trying again."
		case "silent_update_requires_confirmation":
			return "Android requires approval. No prompt was opened. Use a normal install if you want to confirm it."
		case "silent_update_ineligible":
			return "The installed app or its installer permissions changed. Check the device before trying again."
		}
	}
	switch j.Phase {
	case ops.AppJobQueued, ops.AppJobChecking, ops.AppJobInstalling, ops.AppJobRetryScheduled:
		return "nothing: the Worker reports the outcome by its id (minion apps status --id " + j.ID + ")"
	case ops.AppJobWaitingForAndroid:
		return "confirm the install on the device before it expires, or cancel it (minion apps cancel " + j.ID + ")"
	case ops.AppJobFailed, ops.AppJobExpired, ops.AppJobInterrupted:
		return "install it again"
	}
	return ""
}

// handleStatus is app_install_status.
func (a *appInstaller) handleStatus(ctx context.Context, rq Request) (any, error) {
	_, args, err := prepare[ops.AppInstallStatusArgs](rq)
	if err != nil {
		return nil, err
	}
	out := ops.AppInstallStatus{Files: []ops.AppInstallFile{}}
	st, ok := a.appState()
	switch {
	case !ok:
		out.BlockReason = "the Minion app has not reported that it can install apps yet; open the app once"
	case !st.Ready:
		out.BlockReason = proto.SafeText(orText(st.BlockReason, "the Minion app cannot install apps now"), 300)
	default:
		out.Ready = true
	}
	if ok {
		out.AppError = proto.SafeText(st.Error, 300)
		out.Installer, out.UpdateOwner = apkAppState{Package: st.Package}.packageFacts()
	}
	if a.st != nil {
		a.importOnce(ctx)
		if args.ID != "" {
			j, ok, err := a.st.AppJob(ctx, args.ID)
			if err != nil {
				return nil, internalErr("install queue", err)
			}
			if !ok {
				return nil, apiErr(proto.CodeNotFound, "", "no install job "+proto.SafeText(args.ID, 64)+" on this Worker")
			}
			r := a.result(j, a.position(ctx, j), ops.AppInstallResult{})
			out.Job = &r
		}
		jobs, newest, err := a.jobList(ctx)
		if err != nil {
			return nil, internalErr("install queue", err)
		}
		out.Jobs, out.Last = jobs, newest
	}
	a.listFiles(&out, args.Dir, args.Cursor)
	if args.Hash != "" {
		f, err := a.hashOne(args.Hash)
		if err != nil {
			return nil, err
		}
		out.Hashed = &f
	}
	return out, nil
}

// hashOne is the size and SHA-256 of the APK rel of the Minion files folder,
// hashed now (app_install_status hash; recheck residual 03).
func (a *appInstaller) hashOne(rel string) (ops.AppInstallFile, error) {
	root, err := a.openRoot()
	if err != nil {
		return ops.AppInstallFile{}, fileErr(err, "the Minion files folder cannot be opened")
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ops.AppInstallFile{}, apiErr(proto.CodeNotFound, "", "no such file in the Minion files folder: "+proto.SafeText(rel, 200))
		}
		return ops.AppInstallFile{}, fileErr(err, "the file cannot be opened")
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return ops.AppInstallFile{}, apiErr(proto.CodeFileTypeRefused, "", "the path is not a regular file")
	}
	budget := int64(ops.AppInstallMaxBytes)
	sum := a.listDigest(f, rel, fi, &budget)
	if sum == "" {
		return ops.AppInstallFile{}, apiErr(proto.CodeTransferTooLarge, "", "the APK cannot be hashed (larger than 512 MiB, or it changed while it was read)")
	}
	return ops.AppInstallFile{Path: rel, Size: fi.Size(), SHA256: sum}, nil
}

// jobList is every unfinished job in queue order, then the newest finished
// ones, at most ops.AppInstallMaxListedJobs, and the newest job of all (the
// v1 meaning of Last: the last attempt).
func (a *appInstaller) jobList(ctx context.Context) ([]ops.AppInstallResult, *ops.AppInstallResult, error) {
	active, err := a.st.ActiveAppJobs(ctx)
	if err != nil {
		return nil, nil, err
	}
	out := []ops.AppInstallResult{}
	var newest store.AppJob
	pos := 0
	for _, j := range active {
		p := 0
		if j.Dispatched.IsZero() {
			pos++
			p = pos
		}
		out = append(out, a.result(j, p, ops.AppInstallResult{}))
		if j.Seq > newest.Seq {
			newest = j
		}
	}
	done, err := a.st.RecentAppJobs(ctx, max(ops.AppInstallMaxListedJobs-len(out), 1))
	if err != nil {
		return nil, nil, err
	}
	for i, j := range done {
		if len(out) < ops.AppInstallMaxListedJobs || i == 0 && len(active) == 0 {
			out = append(out, a.result(j, 0, ops.AppInstallResult{}))
		}
		if j.Seq > newest.Seq {
			newest = j
		}
	}
	if len(out) > ops.AppInstallMaxListedJobs {
		out = out[:ops.AppInstallMaxListedJobs]
	}
	if newest.ID == "" {
		return out, nil, nil
	}
	r := a.result(newest, a.position(ctx, newest), ops.AppInstallResult{})
	return out, &r, nil
}

// handleCancel is app_install_cancel: a job that was not handed to the app
// ends at once; a handed one is withdrawn from the app, which abandons only
// that job's session and reports cancelled (or installed, when Android
// committed it first).
func (a *appInstaller) handleCancel(ctx context.Context, rq Request) (any, error) {
	_, args, err := prepare[ops.AppInstallCancelArgs](rq)
	if err != nil {
		return nil, err
	}
	if err := appFromHub(rq, args.WorkerID); err != nil {
		return nil, err
	}
	if a.st == nil {
		return nil, noJobStore()
	}
	a.mu.Lock()
	j, ok, err := a.st.AppJob(ctx, args.ID)
	if err != nil {
		a.mu.Unlock()
		return nil, internalErr("install queue", err)
	}
	if !ok {
		a.mu.Unlock()
		return nil, apiErr(proto.CodeNotFound, "", "no install job "+proto.SafeText(args.ID, 64)+" on this Worker")
	}
	now := a.clock()
	switch {
	case !j.Finished.IsZero():
		// Nothing to cancel: its outcome stands.
	case j.Dispatched.IsZero():
		a.finish(&j, now, ops.AppJobCancelled, ops.AppReasonCancelled, "cancelled before it started", "")
		err = a.st.SaveAppJob(ctx, j)
	default:
		j.CancelRequested, j.Updated = true, now
		err = a.st.SaveAppJob(ctx, j)
		if err == nil {
			err = a.writeHandoffLocked(ctx)
		}
	}
	a.mu.Unlock()
	if err != nil {
		return nil, internalErr("cancel the install job", err)
	}
	a.kick()
	if j.Finished.IsZero() {
		// Android answers the withdrawal within moments; a short wait gives
		// the caller the outcome in most cases.
		return a.awaitFinal(ctx, j.ID, min(a.timing(a.wait, appInstallWait), 10*time.Second)), nil
	}
	return a.result(j, 0, ops.AppInstallResult{}), nil
}

// awaitFinal waits (at most wait) for job id to finish.
func (a *appInstaller) awaitFinal(ctx context.Context, id string, wait time.Duration) ops.AppInstallResult {
	until := a.clock().Add(wait)
	t := time.NewTicker(a.timing(a.poll, appInstallPoll))
	defer t.Stop()
	for {
		j, ok, err := a.st.AppJob(context.WithoutCancel(ctx), id)
		if err != nil || !ok {
			return ops.AppInstallResult{JobID: id, RequestID: id, Outcome: ops.AppInstallFailed, Reason: "the install job cannot be read"}
		}
		if !j.Finished.IsZero() || a.clock().After(until) || ctx.Err() != nil {
			return a.result(j, 0, ops.AppInstallResult{})
		}
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
}

// finish sets the terminal phase of j (the caller saves it). The staged
// copy is removed by the next tick, after the result is stored.
func (a *appInstaller) finish(j *store.AppJob, now time.Time, phase, code, reason, next string) {
	j.Phase, j.ReasonCode, j.Reason, j.NextAction = phase, code, reason, next
	j.Updated, j.Finished, j.CancelRequested = now, now, false
	// Every final outcome is a new revision the Hub is told about (a late
	// success after an expiry is the second).
	j.ResultRev++
}

// tick is one round of the dispatcher: the app's reports, the deadlines,
// the dispatch of the next job, the hand-off file and the cleanup.
func (a *appInstaller) tick(ctx context.Context) {
	if a.st == nil {
		return
	}
	a.importOnce(ctx)
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.clock()
	app, appOK := a.appState()
	reports := map[string]appInstallAppAttempt{}
	if appOK {
		for _, r := range app.Jobs {
			if r.ID != "" {
				reports[r.ID] = r
			}
		}
		if app.Attempt != nil && app.Attempt.ID != "" {
			if _, ok := reports[app.Attempt.ID]; !ok {
				reports[app.Attempt.ID] = *app.Attempt
			}
		}
	}
	if h := a.ctlUpdate; h.ID != "" && !now.Before(h.Until) {
		a.releaseManagedUpdate()
	}
	// Late results of finished jobs: an install Android committed before
	// the cancellation or the expiry reached it is reported as installed.
	for id, r := range reports {
		if r.State != appStateInstalled {
			continue
		}
		if j, ok, err := a.st.AppJob(ctx, id); err == nil && ok && !j.Finished.IsZero() &&
			(j.Phase == ops.AppJobCancelled || j.Phase == ops.AppJobExpired || j.Phase == ops.AppJobInterrupted) {
			applyFacts(&j, r)
			if a.ctlUpdate.ID == id && r.Generation == j.Generation {
				applyControllerResult(&j, r)
			}
			a.finish(&j, now, ops.AppJobInstalled, ops.AppReasonLateSuccess,
				"Android installed it before the "+j.Phase+" job could be withdrawn", "")
			_ = a.st.SaveAppJob(ctx, j)
		}
	}
	active, err := a.st.ActiveAppJobs(ctx)
	if err != nil {
		return
	}
	handoff := a.timing(a.handoff, appInstallHandoff)
	confirm := a.timing(a.confirm, appInstallConfirm)
	for i := range active {
		j := &active[i]
		if j.Dispatched.IsZero() {
			continue
		}
		changed := false
		if r, ok := reports[j.ID]; ok && r.Generation >= j.Generation {
			changed = a.apply(j, r, now, confirm)
		}
		if j.Finished.IsZero() {
			changed = a.deadlines(j, now, handoff, appOK, reports) || changed
		}
		if changed {
			_ = a.st.SaveAppJob(ctx, *j)
		}
	}
	// Managed installs: the controller's facts go to the Hub, its
	// authorization comes back with the hand-off; the enrollment is sent.
	hadUpdateHold := a.ctlUpdate.ID != ""
	a.controllerTick(ctx, active, reports, now)
	// Dispatch: the next queued job when none is being handed over, checked
	// or installed. A job that waits for the device does not hold the queue,
	// nor does one the app holds back until another install of its package
	// ends (gate A finding 23): independent jobs go on meanwhile.
	busy := false
	for _, j := range active {
		if j.Finished.IsZero() && !j.Dispatched.IsZero() && j.Phase != ops.AppJobWaitingForAndroid &&
			!waitsForPackage(j) && !a.waitsForManagedUpdateIdle(j) {
			busy = true
		}
	}
	switch {
	case !busy && appOK && app.Ready:
		for i := range active {
			j := &active[i]
			if !j.Finished.IsZero() || !j.Dispatched.IsZero() {
				continue
			}
			if j.Staged == "" || !regularFile(j.Staged) {
				a.finish(j, now, ops.AppJobInterrupted, ops.AppReasonStagedMissing, "the staged copy of the APK is gone", "install it again")
				_ = a.st.SaveAppJob(ctx, *j)
				break
			}
			a.maps()
			// Only a job handed over right after its admission stands on the
			// decision of its own request; one that waited (behind another
			// job, for the app), even while its request is still answered,
			// is re-decided by the Hub first (D3, gate A finding 5).
			// A job stands on its own request only while that request is
			// answered and when it was queued behind no other job: any real
			// queue wait, however short, is re-decided (residual 05).
			immediate := a.inCall[j.ID] && a.alone[j.ID]
			if !immediate && j.AuthorizedGen <= j.Generation {
				if a.askAuthority(*j, proto.AppJobForDispatch, now) {
					_ = a.st.SaveAppJob(ctx, *j)
				}
				break
			}
			j.Dispatched, j.Updated, j.Generation = now, now, j.Generation+1
			j.ReasonCode, j.Reason, j.NextAction = "", "", ""
			_ = a.st.SaveAppJob(ctx, *j)
			break
		}
	case appOK && !app.Ready:
		for i := range active {
			j := &active[i]
			if j.Finished.IsZero() && j.Dispatched.IsZero() && j.ReasonCode != ops.AppReasonAppNotReady {
				j.ReasonCode, j.Updated = ops.AppReasonAppNotReady, now
				j.Reason = "waits: the Minion app cannot install apps now: " + proto.SafeText(orText(app.BlockReason, "not ready"), 200)
				j.NextAction = "fix what the reason names on the device; the job starts then"
				_ = a.st.SaveAppJob(ctx, *j)
			}
		}
	}
	// Recreations of lost Android sessions the app asked for.
	for i := range active {
		j := &active[i]
		if j.Finished.IsZero() && a.recreate[j.ID] && !a.authorizing[j.ID] {
			a.askAuthority(*j, proto.AppJobForRecreate, now)
		}
	}
	if err := a.writeHandoffLocked(ctx); err != nil && !hadUpdateHold && a.ctlUpdate.ID != "" {
		// The first authorization did not reach the hand-off. A failed
		// renewal keeps the old hold because the controller may be using it.
		a.releaseManagedUpdate()
	}
	a.cleanup(ctx)
	a.deliverAsync()
}

// waitsForPackage reports whether the app holds dispatched job j back until
// another install of its package ends.
func waitsForPackage(j store.AppJob) bool {
	return !j.Dispatched.IsZero() && j.Taken && j.Phase == ops.AppJobQueued && j.ReasonCode == ops.AppReasonWaitingForPackage
}

// apply takes the app's report r of j; it reports whether j changed.
func (a *appInstaller) apply(j *store.AppJob, r appInstallAppAttempt, now time.Time, confirm time.Duration) bool {
	before := *j
	j.Taken = true
	applyFacts(j, r)
	if j.Finished.IsZero() {
		applyControllerResult(j, r)
	}
	reason := proto.SafeText(r.Reason, 300)
	code := proto.SafeText(r.ReasonCode, 64)
	switch r.State {
	case appStateQueued:
		j.Phase, j.Reason, j.ReasonCode = ops.AppJobQueued, reason, orText(code, ops.AppReasonWaitingForPackage)
	case appStateChecking:
		j.Phase, j.Reason, j.ReasonCode = ops.AppJobChecking, reason, code
	case appStateInstalling:
		j.Phase, j.Reason, j.ReasonCode = ops.AppJobInstalling, reason, code
	case appStateConfirmation, appStateWaiting:
		// The confirmation deadline is set once: a recreated session keeps
		// the original expiry.
		if j.Waiting.IsZero() {
			j.Waiting, j.Deadline = now, now.Add(confirm)
		}
		j.Phase, j.Reason, j.ReasonCode = ops.AppJobWaitingForAndroid, reason, orText(code, ops.AppReasonConfirmOnDevice)
	case appStateInstalled:
		a.finish(j, now, ops.AppJobInstalled, code, "", "")
	case appStateAlreadyInstalled:
		a.finish(j, now, ops.AppJobAlreadyInstalled, ops.AppReasonAlreadyInstalled, orText(reason, "the same version is installed already"), "")
	case appStateRefused:
		a.finish(j, now, ops.AppJobBlocked, orText(code, ops.AppReasonRefusedByCheck), reason, "")
	case appStateDeclined:
		a.finish(j, now, ops.AppJobCancelled, ops.AppReasonDeclinedOnDevice, orText(reason, "the install was cancelled on the device"),
			"install it again to ask once more")
	case appStateCancelled:
		a.finish(j, now, ops.AppJobCancelled, orText(code, ops.AppReasonCancelled), orText(reason, "cancelled"), "")
	case appStateExpired:
		a.finish(j, now, ops.AppJobExpired, orText(code, ops.AppReasonConfirmExpired), reason, "install it again")
	case appStateInterrupted:
		a.finish(j, now, ops.AppJobInterrupted, orText(code, ops.AppReasonAppRestarted), reason, "install it again")
	case appStateFailed:
		a.finish(j, now, ops.AppJobFailed, orText(code, ops.AppReasonAndroidFailure), reason, "")
	case appStateRecreate:
		// The app confirmed that the job's old session is inactive and asks
		// for one replacement generation (D3).
		a.maps()
		switch {
		case j.Replaced:
			a.finish(j, now, ops.AppJobInterrupted, ops.AppReasonAppRestarted,
				"the install could not be recovered a second time after Minion restarted", "install it again")
		case !a.recreate[j.ID]:
			a.recreate[j.ID] = true
			j.ReasonCode, j.Reason = ops.AppReasonRecreating, "Minion restarted; the install is recreated once the Hub confirms its authority"
		}
	}
	if *j != before {
		j.Updated = now
		return true
	}
	return false
}

func applyControllerResult(j *store.AppJob, r appInstallAppAttempt) {
	if r.ControllerResult != nil {
		if b, err := json.Marshal(r.ControllerResult); err == nil {
			j.ControllerResult = string(b)
		}
	}
}

// applyFacts copies the archive facts of a report.
func applyFacts(j *store.AppJob, r appInstallAppAttempt) {
	if r.Package != "" {
		j.Package, j.VersionCode, j.VersionName, j.Label = r.Package, r.VersionCode, r.VersionName, r.Label
		j.Signer, j.InstalledCode, j.NewInstall = r.SignerSHA256, r.InstalledVersionCode, r.NewInstall
	}
}

// deadlines enforces the hand-off and confirmation deadlines of a
// dispatched, unfinished job; it reports whether j changed.
func (a *appInstaller) deadlines(j *store.AppJob, now time.Time, handoff time.Duration, appOK bool, reports map[string]appInstallAppAttempt) bool {
	_, reported := reports[j.ID]
	switch {
	case !j.Taken && now.Sub(j.Dispatched) > handoff:
		if j.CancelRequested {
			a.finish(j, now, ops.AppJobCancelled, ops.AppReasonCancelled, "cancelled before the app took it", "")
		} else {
			a.finish(j, now, ops.AppJobExpired, ops.AppReasonHandoffTimeout,
				"the Minion app did not take the job in time; is the app running?", "check that the Minion app runs, then install again")
		}
		return true
	case !j.Deadline.IsZero() && now.After(j.Deadline) && j.Phase != ops.AppJobInstalling:
		// Withdrawn from the hand-off: the app abandons that one session; an
		// install Android committed meanwhile comes back as a late success.
		a.finish(j, now, ops.AppJobExpired, ops.AppReasonConfirmExpired,
			"nobody confirmed the install on the device within 30 minutes", "install it again")
		return true
	case j.Taken && appOK && !reported && now.Sub(j.Updated) > handoff:
		a.finish(j, now, ops.AppJobInterrupted, ops.AppReasonAppRestarted,
			"the Minion app no longer reports this job", "install it again")
		return true
	}
	return false
}

// writeHandoffLocked writes app-install-jobs.json: every dispatched,
// unfinished job. The caller holds mu.
func (a *appInstaller) writeHandoffLocked(ctx context.Context) error {
	active, err := a.st.ActiveAppJobs(ctx)
	if err != nil {
		return err
	}
	a.maps()
	h := appJobsHandoff{Schema: 2, UpdatedAt: a.clock().UTC(), HubController: a.ctlHub.Load(), Jobs: []appHandoffItem{}}
	for _, j := range active {
		if j.Dispatched.IsZero() || !j.Finished.IsZero() {
			continue
		}
		h.Jobs = append(h.Jobs, appHandoffItem{ID: j.ID, Generation: j.Generation, Path: j.Staged, RelPath: j.RelPath,
			SHA256: j.SHA256, Size: j.Size, Intent: j.Intent, AllowNew: j.Intent != ops.AppInstallIntentUpdateOnly,
			Source: j.Source, ConfirmDeadlineMS: a.timing(a.confirm, appInstallConfirm).Milliseconds(),
			Cancel: j.CancelRequested, CreatedAt: j.Created.UTC(), Unattended: j.Unattended,
			ControllerAuthorization: a.controllerAuthorization(j)})
	}
	if old, ok := a.readHandoff(); ok && sameHandoff(old, h) {
		return nil
	}
	return a.writeFile(appInstallJobsFile, h)
}

func sameHandoff(a, b appJobsHandoff) bool {
	if a.Schema != b.Schema || a.HubController != b.HubController || len(a.Jobs) != len(b.Jobs) {
		return false
	}
	for i := range a.Jobs {
		x, y := a.Jobs[i], b.Jobs[i]
		if !x.CreatedAt.Equal(y.CreatedAt) {
			return false
		}
		x.CreatedAt, y.CreatedAt = time.Time{}, time.Time{}
		xa, _ := json.Marshal(x.ControllerAuthorization)
		ya, _ := json.Marshal(y.ControllerAuthorization)
		x.ControllerAuthorization, y.ControllerAuthorization = nil, nil
		if x != y || string(xa) != string(ya) {
			return false
		}
	}
	return true
}

// cleanup deletes the staged copies of finished jobs (their result is
// stored) and prunes old finished jobs.
func (a *appInstaller) cleanup(ctx context.Context) {
	done, err := a.st.StagedAppJobs(ctx)
	if err != nil {
		return
	}
	for _, j := range done {
		if err := os.Remove(j.Staged); err != nil && !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		j.Staged = ""
		_ = a.st.SaveAppJob(ctx, j)
	}
	_, _ = a.st.PruneAppJobs(ctx, appInstallKeepFinished)
}

func regularFile(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode().IsRegular()
}

// importOnce imports the v1 handover once.
func (a *appInstaller) importOnce(ctx context.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.imported {
		return
	}
	a.imported = true
	marker := filepath.Join(a.dir, appInstallImported)
	if _, err := os.Stat(marker); err == nil {
		return
	}
	// The migration completes only when every record is in the store; a
	// failure leaves the v1 files and no marker, so the next call resumes
	// it (every step is idempotent; gate A finding 15).
	if err := a.importLegacy(ctx); err != nil {
		a.imported = false
		return
	}
	if os.MkdirAll(a.dir, 0o700) == nil {
		_ = os.WriteFile(marker, []byte("1\n"), 0o600)
	}
}

// importLegacy moves the v1 handover into the store (AND-06): the app's
// history becomes finished jobs, the app's last attempt its job, and a v1
// request that never finished a queued job when the file still has its
// bytes (staged again from the Minion files folder), else an interrupted
// one. The v1 files are removed only after every imported job was read back
// from the store; any failure returns before that. The caller holds mu.
func (a *appInstaller) importLegacy(ctx context.Context) error {
	now := a.clock()
	var failed error
	var ids []string
	exists := func(id string) bool {
		_, ok, err := a.st.AppJob(ctx, id)
		if err != nil && failed == nil {
			failed = err
		}
		return ok
	}
	add := func(j store.AppJob) {
		if failed != nil {
			return
		}
		ids = append(ids, j.ID)
		if exists(j.ID) || failed != nil {
			return
		}
		if _, err := a.st.AddAppJob(ctx, j); err != nil && !errors.Is(err, store.ErrAppJobExists) {
			failed = err
		}
	}
	finished := func(r appInstallAppAttempt, at time.Time) store.AppJob {
		j := store.AppJob{ID: r.ID, Source: ops.AppJobSourceHub, Phase: ops.AppJobQueued, Created: at, Updated: at,
			Dispatched: at, Generation: 1, Taken: true}
		a.apply(&j, r, at, 0)
		if j.Finished.IsZero() {
			// A v1 attempt that still ran when the app was replaced.
			a.finish(&j, at, ops.AppJobInterrupted, ops.AppReasonAppRestarted,
				"Minion restarted while this install ran", "install it again")
		}
		j.Updated, j.Finished = at, at
		if j.ReasonCode == "" {
			j.ReasonCode = ops.AppReasonImported
		}
		return j
	}
	validID := func(id string) bool { return id != "" && len(id) <= ops.AppInstallMaxIDLen }
	f, err := os.Open(filepath.Join(a.dir, appInstallHistoryFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil {
		sc := bufio.NewScanner(io.LimitReader(f, 1<<20))
		for sc.Scan() {
			var h struct {
				At time.Time `json:"at"`
				appInstallAppAttempt
			}
			if json.Unmarshal(sc.Bytes(), &h) != nil || !validID(h.ID) {
				continue
			}
			at := h.At
			if at.IsZero() {
				at = now
			}
			add(finished(h.appInstallAppAttempt, at))
		}
		if err := sc.Err(); err != nil && failed == nil {
			failed = err
		}
		_ = f.Close()
	}
	app, appOK := a.appState()
	b, err := os.ReadFile(filepath.Join(a.dir, appInstallRequestFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var req appInstallRequest
	switch {
	case err == nil && len(b) <= 64<<10 && json.Unmarshal(b, &req) == nil && validID(req.ID):
		intent := ops.AppInstallArgs{AllowNew: req.AllowNew, Intent: req.Intent}.EffectiveIntent()
		at := req.CreatedAt
		if at.IsZero() {
			at = now
		}
		if appOK && app.Attempt != nil && app.Attempt.ID == req.ID && appFinal(app.Attempt.State) {
			j := finished(*app.Attempt, at)
			j.RelPath, j.SHA256, j.Size, j.Intent = req.RelPath, req.SHA256, req.Size, intent
			add(j)
			break
		}
		// Unfinished: queued again, once, when the file still has the bytes
		// the request was for. An earlier, interrupted run may have stored
		// it already: its staged copy is verified, and staged again when it
		// is missing or changed (Release A re-check finding 5).
		if exists(req.ID) {
			ids = append(ids, req.ID)
			cur, ok, err := a.st.AppJob(ctx, req.ID)
			if err != nil {
				return err
			}
			if ok && cur.Finished.IsZero() && !stagedMatches(cur) {
				staged, permanent, err := a.restageImport(ctx, req)
				switch {
				case err != nil && !permanent:
					return err // transient: the import resumes later
				case err != nil:
					a.finish(&cur, now, ops.AppJobInterrupted, ops.AppReasonStagedMissing,
						"Minion was updated while this install waited, and the APK is no longer the same file", "install it again")
					cur.Staged = ""
				default:
					cur.Staged = staged
				}
				if err := a.st.SaveAppJob(ctx, cur); err != nil {
					return err
				}
			}
			break
		}
		j := store.AppJob{ID: req.ID, RelPath: req.RelPath, Intent: intent, Source: ops.AppJobSourceHub,
			Phase: ops.AppJobQueued, Created: at, Updated: now, ReasonCode: ops.AppReasonImported,
			Reason: "carried over from the install that waited when Minion was updated",
			SHA256: strings.ToLower(req.SHA256), Size: req.Size}
		staged, permanent, serr := a.restageImport(ctx, req)
		switch {
		case serr != nil && !permanent:
			// A transient staging error (no space, I/O) is not a verdict
			// on the job: the import resumes later (residual 15).
			return serr
		case serr != nil:
			a.finish(&j, now, ops.AppJobInterrupted, ops.AppReasonStagedMissing,
				"Minion was updated while this install waited, and the APK is no longer the same file", "install it again")
		default:
			j.Staged = staged
		}
		add(j)
		if failed != nil && j.Staged != "" && !exists(req.ID) {
			// Only a copy no stored job refers to is removed.
			a.removeStaged(j.Staged)
		}
	case appOK && app.Attempt != nil && validID(app.Attempt.ID):
		add(finished(*app.Attempt, now))
	}
	if failed != nil {
		return failed
	}
	// Every imported job must be durable before its source goes.
	for _, id := range ids {
		if !exists(id) {
			if failed == nil {
				failed = fmt.Errorf("the imported install job %s is not in the store", id)
			}
			return failed
		}
	}
	if failed != nil {
		return failed
	}
	for _, n := range []string{appInstallRequestFile, appInstallHistoryFile} {
		if err := os.Remove(filepath.Join(a.dir, n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// stagedMatches reports whether job j's staged copy exists with its digest.
func stagedMatches(j store.AppJob) bool {
	if j.Staged == "" || j.SHA256 == "" {
		return false
	}
	f, err := os.Open(j.Staged)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return hex.EncodeToString(h.Sum(nil)) == strings.ToLower(j.SHA256)
}

// restageImport stages the APK of a v1 request again: the staged path, or
// whether a failure is permanent (the file is gone or no longer the bytes
// of the request) rather than transient (space, I/O), which the import
// retries later.
func (a *appInstaller) restageImport(ctx context.Context, req appInstallRequest) (string, bool, error) {
	if ops.ValidAppInstallPath(req.RelPath) != nil {
		return "", true, errors.New("the v1 request names no valid APK path")
	}
	a.removeStaged(a.stagePath(req.ID)) // a copy of an interrupted run
	size, digest, err := a.stage(ctx, req.RelPath, req.ID)
	if err != nil {
		var refusal *jobRefusal
		if errors.As(err, &refusal) {
			return "", false, err
		}
		if ae, ok := AsAPIError(err); ok {
			switch ae.Code {
			case proto.CodeNotFound, proto.CodeFileTypeRefused, proto.CodeInvalidArgument, proto.CodeTransferTooLarge, proto.CodeConflict:
				return "", true, err
			}
		}
		return "", false, err
	}
	if digest != strings.ToLower(req.SHA256) || size != req.Size {
		a.removeStaged(a.stagePath(req.ID))
		return "", true, errors.New("the APK is no longer the file of the v1 request")
	}
	return a.stagePath(req.ID), false, nil
}

// appFinal reports whether a v1 attempt state is final.
func appFinal(state string) bool {
	switch state {
	case appStateInstalled, appStateRefused, appStateFailed, appStateDeclined, appStateAlreadyInstalled:
		return true
	}
	return false
}

// listFiles fills the file part of the status: the .apk files and the
// folders of dir, one page from cursor (AND-36). A folder that cannot be
// read is unavailable with its reason, never an empty list.
func (a *appInstaller) listFiles(out *ops.AppInstallStatus, dir, cursor string) {
	out.Dir = dir
	if a.unavailable != "" {
		out.FilesState, out.FilesReason = ops.AppFilesUnavailable, proto.SafeText(a.unavailable, 300)
		lim := a.limits(nil)
		out.Limits = &lim
		return
	}
	root, err := a.openRoot()
	if err != nil {
		out.FilesState, out.FilesReason = ops.AppFilesUnavailable, "the Minion files folder cannot be opened: "+proto.SafeText(errText(err), 200)
		lim := a.limits(nil)
		out.Limits = &lim
		return
	}
	defer func() { _ = root.Close() }()
	lim := a.limits(root)
	out.Limits = &lim
	d, err := root.OpenDir(dir)
	if err != nil {
		out.FilesState = ops.AppFilesUnavailable
		if errors.Is(err, fs.ErrNotExist) {
			out.FilesReason = "no such folder in the Minion files folder: " + proto.SafeText(dir, 200)
		} else {
			out.FilesReason = "the folder cannot be opened: " + proto.SafeText(errText(err), 200)
		}
		return
	}
	defer func() { _ = d.Close() }()
	entries, err := d.ReadDir(-1)
	if err != nil {
		out.FilesState, out.FilesReason = ops.AppFilesUnavailable, "the folder cannot be read: "+proto.SafeText(errText(err), 200)
		return
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	rel := func(name string) string {
		if dir == "" {
			return name
		}
		return dir + "/" + name
	}
	seen := false
	lastName := ""
	budget := int64(appListHashBudget)
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".minion") {
			// Staged parts and manifests of file transfers.
			continue
		}
		switch {
		case e.IsDir():
			if ops.ValidAppInstallDir(rel(name)) != nil {
				continue
			}
		case e.Type().IsRegular():
			if !strings.EqualFold(path.Ext(name), ".apk") || ops.ValidAppInstallPath(rel(name)) != nil {
				continue
			}
		default:
			continue
		}
		seen = true
		if cursor != "" && name <= cursor {
			continue
		}
		if len(out.Files)+len(out.Dirs) >= ops.AppInstallMaxListed {
			out.NextCursor = lastName
			break
		}
		if e.IsDir() {
			out.Dirs = append(out.Dirs, rel(name))
			lastName = name
			continue
		}
		// The size from the entry opened inside the root (Info would stat
		// by a path).
		f, err := root.OpenFile(rel(name))
		if err != nil {
			continue
		}
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() {
			_ = f.Close()
			continue
		}
		sum := a.listDigest(f, rel(name), fi, &budget)
		_ = f.Close()
		out.Files = append(out.Files, ops.AppInstallFile{Path: rel(name), Size: fi.Size(), SHA256: sum})
		lastName = name
	}
	out.FilesState = ops.AppFilesOK
	if !seen {
		out.FilesState = ops.AppFilesEmpty
	}
}

// appListHashBudget bounds the bytes one file listing hashes that are not
// in the digest cache; a file beyond it is listed without its digest.
const appListHashBudget = 256 << 20

// listDigestEntry is a cached digest of a listed file.
type listDigestEntry struct {
	size int64
	mod  time.Time
	sum  string
}

// listDigest is the SHA-256 of the open file f (path rel, info fi) for the
// file list (gate B finding 3), from the cache while its size and time are
// unchanged; "" when hashing it would exceed *budget. A stale cache entry can
// only make the Worker refuse the install later (it compares the staged
// bytes with the digest the caller sends), never install other bytes.
func (a *appInstaller) listDigest(f io.Reader, rel string, fi fs.FileInfo, budget *int64) string {
	a.listMu.Lock()
	if e, ok := a.listSums[rel]; ok && e.size == fi.Size() && e.mod.Equal(fi.ModTime()) {
		a.listMu.Unlock()
		return e.sum
	}
	a.listMu.Unlock()
	if fi.Size() > *budget || fi.Size() > ops.AppInstallMaxBytes {
		return ""
	}
	*budget -= fi.Size()
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(f, fi.Size()+1)); err != nil || n != fi.Size() {
		return ""
	}
	sum := hex.EncodeToString(h.Sum(nil))
	a.listMu.Lock()
	if a.listSums == nil || len(a.listSums) >= 4*ops.AppInstallMaxListed {
		a.listSums = map[string]listDigestEntry{}
	}
	a.listSums[rel] = listDigestEntry{size: fi.Size(), mod: fi.ModTime(), sum: sum}
	a.listMu.Unlock()
	return sum
}

func errText(err error) string {
	var r *filexfer.Refusal
	if errors.As(err, &r) {
		return r.Msg
	}
	if ae, ok := AsAPIError(err); ok {
		return ae.Message
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return "error"
}

// askAuthority starts the Hub's re-decision of job j for purpose (a dispatch
// or a recreation), unless one runs or the last attempt was too recent; the
// caller holds mu. It reports whether j changed (a reason that it waits, or
// a refusal without a Hub that can decide).
func (a *appInstaller) askAuthority(j store.AppJob, purpose string, now time.Time) bool {
	a.maps()
	if a.authorizing[j.ID] || now.Before(a.authAfter[j.ID]) {
		return false
	}
	if j.Source == ops.AppJobSourceLocal {
		// A local gesture in the Minion app (AND-02) is its own authority:
		// no Hub decided it, so none re-decides it; the staged bytes are
		// still verified again.
		a.authorizing[j.ID] = true
		ctx := a.runCtx
		if ctx == nil {
			ctx = context.Background()
		}
		go a.authorize(ctx, nil, j, purpose)
		return false
	}
	hub, connected := a.hubSnapshot()
	if hub == nil {
		if purpose == proto.AppJobForRecreate && connected {
			// A connected Hub that cannot re-decide (an older Hub): a lost
			// session is not recreated. While no Hub is connected (startup,
			// an outage) the recreation stays pending until the original
			// deadline (gate A finding 6).
			delete(a.recreate, j.ID)
			a.finish(&j, now, ops.AppJobInterrupted, ops.AppReasonAuthorityUnconfirmed,
				"the Hub cannot confirm the install's authority, so the lost Android session is not recreated", "install it again")
			_ = a.st.SaveAppJob(context.Background(), j)
			return false
		}
		if purpose == proto.AppJobForRecreate || j.ReasonCode == ops.AppReasonAuthorityUnconfirmed {
			return false
		}
		j.ReasonCode, j.Updated = ops.AppReasonAuthorityUnconfirmed, now
		j.Reason = "waits for a Hub connection that confirms the install's authority"
		j.NextAction = "nothing: the job starts once the Worker is connected to its Hub"
		_ = a.st.SaveAppJob(context.Background(), j)
		return false
	}
	a.authorizing[j.ID] = true
	ctx := a.runCtx
	if ctx == nil {
		ctx = context.Background()
	}
	go a.authorize(ctx, hub, j, purpose)
	return false
}

// authorize verifies the staged bytes again, asks the Hub and applies the
// answer: an allowed dispatch may hand over the next generation; an allowed
// recreation gets exactly one replacement generation (keeping the original
// deadline); a refusal ends the job with the Hub's reason.
func (a *appInstaller) authorize(ctx context.Context, hub AppHub, j store.AppJob, purpose string) {
	digestOK := false
	if j.Staged != "" {
		if f, err := os.Open(j.Staged); err == nil {
			h := sha256.New()
			_, cerr := io.Copy(h, ctxReader{ctx, f})
			_ = f.Close()
			digestOK = cerr == nil && hex.EncodeToString(h.Sum(nil)) == j.SHA256
		}
	}
	var ans proto.AppJobAnswer
	var callErr error
	switch {
	case digestOK && hub == nil:
		ans.Allowed = true
	case digestOK:
		cctx, cancel := context.WithTimeout(withoutCallKey(ctx), appInstallReportTimeout)
		callErr = hub.Do(cctx, proto.OpAppJobV1, proto.AppJobArgs{Kind: proto.AppJobAuthorize, JobID: j.ID, SHA256: j.SHA256,
			SubmissionID: j.SubmissionID, Purpose: purpose}, &ans)
		cancel()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.authorizing, j.ID)
	cur, ok, err := a.st.AppJob(context.WithoutCancel(ctx), j.ID)
	if err != nil || !ok || !cur.Finished.IsZero() || cur.Generation != j.Generation {
		delete(a.recreate, j.ID)
		return
	}
	now := a.clock()
	switch {
	case !digestOK:
		delete(a.recreate, j.ID)
		a.finish(&cur, now, ops.AppJobInterrupted, ops.AppReasonStagedMissing,
			"the staged copy of the APK no longer has the digest the install was authorized for", "install it again")
	case callErr != nil:
		// Offline or a failed call: asked again later; nothing is
		// dispatched or recreated meanwhile.
		a.authAfter[j.ID] = now.Add(appInstallRetryAuth)
		return
	case !ans.Allowed:
		delete(a.recreate, j.ID)
		code := ans.Code
		if code == "" {
			code = proto.AppJobRevoked
		}
		a.finish(&cur, now, ops.AppJobBlocked, proto.SafeText(code, 64),
			"the Hub no longer allows this install: "+proto.SafeText(orText(ans.Reason, "its authority ended"), 240), "")
	case purpose == proto.AppJobForRecreate:
		delete(a.recreate, j.ID)
		// One replacement generation, persisted only now: the app takes it
		// as a new hand-off of the same job, with the original deadline.
		cur.Generation, cur.AuthorizedGen, cur.Replaced = cur.Generation+1, cur.Generation+1, true
		cur.Taken, cur.Dispatched, cur.Updated = false, now, now
		cur.ReasonCode, cur.Reason = ops.AppReasonRecreated, "recreated after Minion restarted"
	default:
		cur.AuthorizedGen, cur.Updated = cur.Generation+1, now
		cur.ReasonCode, cur.Reason, cur.NextAction = "", "", ""
	}
	_ = a.st.SaveAppJob(context.WithoutCancel(ctx), cur)
	a.kick()
}

// deliverAsync starts one delivery of the unacknowledged outcomes.
func (a *appInstaller) deliverAsync() {
	if a.hubForJobs() == nil || !a.delivering.CompareAndSwap(false, true) {
		return
	}
	ctx := a.runCtx
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		defer a.delivering.Store(false)
		a.deliver(ctx)
	}()
}

// deliver sends every finished job whose newest outcome the Hub has not
// acknowledged (D4): durable in the store, so a restart or a reconnect sends
// it again; the Hub acknowledges a revision only after it audited it.
func (a *appInstaller) deliver(ctx context.Context) {
	hub := a.hubForJobs()
	if hub == nil {
		return
	}
	jobs, err := a.st.UnreportedAppJobs(ctx, 20)
	if err != nil {
		return
	}
	for _, j := range jobs {
		if j.Source == ops.AppJobSourceLocal {
			// A local install (AND-02) was never a Hub request: the Hub has no
			// record to audit it against, and it must not hold up the others.
			a.mu.Lock()
			if cur, ok, err := a.st.AppJob(context.WithoutCancel(ctx), j.ID); err == nil && ok && cur.ReportedRev < cur.ResultRev {
				cur.ReportedRev = cur.ResultRev
				_ = a.st.SaveAppJob(context.WithoutCancel(ctx), cur)
			}
			a.mu.Unlock()
			continue
		}
		res := a.result(j, 0, ops.AppInstallResult{})
		raw, err := json.Marshal(res)
		if err != nil {
			continue
		}
		var ans proto.AppJobAnswer
		cctx, cancel := context.WithTimeout(withoutCallKey(ctx), appInstallReportTimeout)
		var ctl *proto.ControllerSigned
		if j.ControllerResult != "" {
			var c proto.ControllerSigned
			if json.Unmarshal([]byte(j.ControllerResult), &c) == nil {
				ctl = &c
			}
		}
		err = hub.Do(cctx, proto.OpAppJobV1, proto.AppJobArgs{Kind: proto.AppJobResult, JobID: j.ID, SHA256: j.SHA256,
			SubmissionID: j.SubmissionID, Revision: j.ResultRev, Result: raw, Controller: ctl}, &ans)
		cancel()
		if err != nil || ans.Acked < j.ResultRev {
			return
		}
		a.mu.Lock()
		if cur, ok, err := a.st.AppJob(context.WithoutCancel(ctx), j.ID); err == nil && ok && ans.Acked > cur.ReportedRev {
			cur.ReportedRev = min(ans.Acked, cur.ResultRev)
			_ = a.st.SaveAppJob(context.WithoutCancel(ctx), cur)
		}
		// Only the Hub has the enrolled controller key to authenticate the
		// terminal result. A local cancellation can race a controller commit.
		if h := a.ctlUpdate; ans.Controller == "verified" && h.ID == j.ID &&
			h.Generation == j.Generation && h.SHA256 == j.SHA256 {
			a.releaseManagedUpdate()
		}
		a.mu.Unlock()
	}
}
