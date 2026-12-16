package agent

// The Android app's self-update, Worker side (v0.24.0, design WP2). The binary
// inside the app is never replaced; instead the Worker downloads and verifies
// the signed APK of one exact release, stages it in the app's private storage
// and hands it to the app (the Kotlin updater), which installs it with
// PackageInstaller. Installing kills every process of the app, so the Worker
// hands over only when no agent is busy and no client is attached to a session
// (Minion's own session state; Android's InstallConstraints count the Worker's
// keepalives as interaction), unless the Hub asks for "now".
//
// Handover (files in <state>/update, the app's private storage; every write is
// a write of a temporary file and a rename):
//
//	apk/minion-android-X.Y.Z.apk     the staged APK (0400), with the signed
//	apk/checksums.txt(.sigstore.json) checksums.txt and its Sigstore bundle
//	apk-pending.json                 Worker -> app: "install this", see apkRequest.
//	                                 The Worker removes it to withdraw the request.
//	apk-status.json                  app -> Worker: readiness and the attempt of
//	                                 the request it took, see apkAppState (the
//	                                 app's ApkUpdater.kt writes it).
//
// The app must not trust the digest in apk-request.json alone (every terminal
// session runs as the app's user and could rewrite both files): it runs
// "libminion.so worker apk-verify --tag <tag> --json", which authenticates the
// staged checksums.txt with the Sigstore signature of the release workflow for
// that tag, and requires the bytes it streams into the install session to have
// that digest, the package cc.nasz.minion, version_code above the installed one
// and the pinned signing certificate. Right before commit it reads the request
// again: same id, not expired, else it abandons the session.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/version"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
)

// Names of the handover files in <state>/update.
const (
	apkUpdateDir   = "update"
	apkStageDir    = "apk"
	apkRequestFile = "apk-pending.json"
	apkAppFile     = "apk-status.json"
	// apkPackage is the Android package the APK must carry.
	apkPackage = "cc.nasz.minion"
)

// Timings of the APK handover.
const (
	// apkPoll is how often the Worker checks idleness and the app's answer
	// (the app reads the request on its one-second tick).
	apkPoll = 2 * time.Second
	// apkHandoverTTL is how long the app may take to start the install of a
	// request; the request carries it as expires_at.
	apkHandoverTTL = 2 * time.Minute
	// apkIdleWaitMax bounds the wait for an idle moment.
	apkIdleWaitMax = 24 * time.Hour
	// apkInstallMax bounds the wait for the outcome once the app took it
	// (a confirmation on the device included).
	apkInstallMax = 24 * time.Hour
)

// apkRequest is apk-request.json.
type apkRequest struct {
	Schema int `json:"schema"`
	// ID names this attempt; the app echoes it in apk-app.json.
	ID string `json:"id"`
	// Tag is the signed release. Version and VersionCode are those of the APK
	// build, which may have been carried forward.
	Tag         string `json:"tag"`
	Version     string `json:"version"`
	VersionCode int64  `json:"version_code"`
	// From is the running version and FromVersionCode its code.
	From            string `json:"from"`
	FromVersionCode int64  `json:"from_version_code"`
	Package         string `json:"package"`
	// APK is the staged file, SHA256 and Size what the signed checksums say.
	APK       string `json:"path"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	Checksums string `json:"checksums"`
	Bundle    string `json:"bundle"`
	// Now: the Hub asked to install at once, sessions or not. Approved is
	// always true: the Worker writes the request only once no agent is busy
	// and no client is attached, or when the Hub asked for now.
	Now       bool      `json:"now"`
	Approved  bool      `json:"approved"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	// CommitOK is the Worker's go-ahead for the commit (AND-38): set only
	// while the Worker holds new sessions, after it found the Worker idle
	// again (or for Update now) when the app reported ready_to_commit;
	// cleared when the app waits again. The app commits only with it.
	CommitOK bool       `json:"commit_ok,omitempty"`
	CommitAt *time.Time `json:"commit_at,omitempty"`
}

// apkAppState is apk-status.json, written by the app (the fields the Worker
// reads; the app writes more).
type apkAppState struct {
	Schema int `json:"schema"`
	// Ready says whether the app can install an update now; Reason
	// (block_reason) says why not, for example "Install unknown apps is not
	// allowed for Minion" or "updates are turned off on this device".
	Ready  bool   `json:"ready"`
	Reason string `json:"block_reason,omitempty"`
	// InstalledVersionCode is the versionCode of the installed app.
	InstalledVersionCode int64 `json:"app_version_code,omitempty"`
	// Package is the app's installer of record (API 30+) and update owner
	// (API 34+), each absent when unknown (AND-03).
	Package *apkPackageFacts `json:"package,omitempty"`
	// Attempt is the request the app took.
	Attempt *apkAppAttempt `json:"attempt,omitempty"`
}

// apkPackageFacts is the package object of apk-status.json.
type apkPackageFacts struct {
	Installer   *string `json:"installer,omitempty"`
	UpdateOwner *string `json:"update_owner,omitempty"`
}

// apkAppAttempt is the attempt object of apk-status.json.
type apkAppAttempt struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	// Final is set by the app once the attempt ended, after it reconciled
	// the session (AND-03); an app that does not send it is judged by
	// apkAppFinal.
	Final                *bool  `json:"final,omitempty"`
	ReasonCode           string `json:"reason_code,omitempty"`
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
	// ReadyAt is when the app reported its prepared attempt ready for the
	// go-ahead (Gate A #7); a go-ahead given before it is given again.
	ReadyAt *time.Time `json:"ready_at,omitempty"`
}

// final reports whether the attempt ended.
func (at apkAppAttempt) final() bool {
	if at.Final != nil {
		return *at.Final
	}
	return apkAppFinal[at.State]
}

// attempt returns the attempt the app reports for request id.
func (st apkAppState) attempt(id string) (apkAppAttempt, bool) {
	if st.Attempt == nil || st.Attempt.ID != id {
		return apkAppAttempt{}, false
	}
	return *st.Attempt, true
}

// ops returns the attempt as the status operations report it.
func (at apkAppAttempt) ops() *ops.AndroidUpdateAttempt {
	return &ops.AndroidUpdateAttempt{ID: proto.SafeText(at.ID, 64), State: proto.SafeText(at.State, 64), Final: at.final(),
		ReasonCode: proto.SafeText(at.ReasonCode, 64), Reason: proto.SafeText(at.Reason, 300), OSStatus: at.OSStatus,
		OSMessage: proto.SafeText(at.OSMessage, 200), BlockingPackage: proto.SafeText(at.BlockingPackage, 200),
		UIRequested: at.UIRequested, UIAppeared: at.UIAppeared, CancelRequested: at.CancelRequested,
		CreatedAt: proto.SafeText(at.CreatedAt, 40), CommittedAt: proto.SafeText(at.CommittedAt, 40),
		PromptedAt: proto.SafeText(at.PromptedAt, 40), FinishedAt: proto.SafeText(at.FinishedAt, 40),
		InstalledVersionCode: at.InstalledVersionCode}
}

// packageFacts returns the app's installer of record and update owner
// (nil when unknown), sanitized.
func (st apkAppState) packageFacts() (installer, owner *string) {
	if st.Package == nil {
		return nil, nil
	}
	clean := func(p *string) *string {
		if p == nil {
			return nil
		}
		v := proto.SafeText(*p, 255)
		return &v
	}
	return clean(st.Package.Installer), clean(st.Package.UpdateOwner)
}

// apkNextAction is what to do after an Android update ended without an
// install (AND-03): a remote Retry, never a repeated prompt on its own.
func apkNextAction(code string) string {
	switch code {
	case "silent_retry_requires_confirmation":
		return "Android requires confirmation. No prompt was opened for the silent retry."
	case "silent_retry_ineligible":
		return "check the install permissions and the APK target before requesting another update"
	case "silent_retry_interrupted":
		return "check the installed build before starting another update"
	case "updates_off", "off":
		return "turn Updates on in the Minion app, then update again"
	case "not_release_signed", "blocked":
		return "install the release-signed Minion APK once by hand"
	case "os_blocked":
		return "check what blocked it on the device (a verifier or a device policy), then retry the update"
	case "incompatible":
		return "this build cannot install on the device; choose another release"
	}
	return "retry the update from the Hub"
}

// Attempt states of apk-status.json (ApkUpdater.kt).
const (
	apkAppSilentUnlock      = "waiting_silent_unlock"
	apkAppInstalling        = "installing"
	apkAppNeedsConfirmation = "needs_confirmation_on_device"
	// apkAppReady: the app checked everything and asks the Worker for the
	// commit go-ahead (AND-38: idle again and new sessions held).
	apkAppReady = "ready_to_commit"
	// apkAppLocalApproval: an unmigrated legacy Ask waits for a person to
	// press Install update in the app; no Android prompt exists yet.
	apkAppLocalApproval = "waiting_local_approval"
	apkAppFailed        = "failed"
	apkAppInstalled     = "installed"
)

// apkAppFinal is every attempt state that ends an attempt without an install,
// for an app that does not report final itself. interrupted and unknown are
// not among them: such an app ran an interrupted attempt again by itself, and
// the Worker reconciles before it cleans up (AND-03).
var apkAppFinal = map[string]bool{apkAppFailed: true, "refused": true, "declined": true, "blocked": true, "off": true,
	"cancelled": true, "os_blocked": true, "aborted_unknown": true, "incompatible": true}

// apkUpdater is the Android part of selfUpdate.
type apkUpdater struct {
	// dir is <state>/update.
	dir string
	// stage downloads, verifies and stages the APK (*version.Updater.StageAPK).
	stage func(ctx context.Context, o version.APKOptions) (version.StagedAPK, error)
	// idle reports whether no agent is busy and no client is attached, or
	// why not.
	idle func(ctx context.Context) (bool, string)
	// poll, handoverTTL, idleMax and installMax override the timings (tests).
	poll, handoverTTL, idleMax, installMax time.Duration
}

func (a *apkUpdater) timing(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

func (a *apkUpdater) stageDir() string { return filepath.Join(a.dir, apkStageDir) }

// appState reads apk-app.json; ok is false when the app has not written it.
func (a *apkUpdater) appState() (apkAppState, bool) {
	b, err := os.ReadFile(filepath.Join(a.dir, apkAppFile))
	if err != nil || len(b) > 64<<10 {
		return apkAppState{}, false
	}
	var st apkAppState
	if json.Unmarshal(b, &st) != nil {
		return apkAppState{}, false
	}
	return st, true
}

// block says why the app cannot install an update now, "" when it can.
func (a *apkUpdater) block() string {
	st, ok := a.appState()
	switch {
	case !ok:
		return "the Minion app has not reported that it can install updates yet; open the app once"
	case !st.Ready && st.Reason != "":
		return "the Minion app cannot install updates: " + proto.SafeText(st.Reason, 300)
	case !st.Ready:
		return "the Minion app cannot install updates now"
	}
	return ""
}

func (a *apkUpdater) writeRequest(r apkRequest) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(a.dir, "."+apkRequestFile+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(a.dir, apkRequestFile))
}

func (a *apkUpdater) readRequest() (apkRequest, bool) {
	b, err := os.ReadFile(filepath.Join(a.dir, apkRequestFile))
	if err != nil {
		return apkRequest{}, false
	}
	var r apkRequest
	return r, json.Unmarshal(b, &r) == nil
}

// withdraw removes the request, so the app installs nothing more of it.
func (a *apkUpdater) withdraw() { _ = os.Remove(filepath.Join(a.dir, apkRequestFile)) }

// startUp runs once when the Worker starts. It reconciles before it cleans
// up (AND-03): a request the app still works on (installing, or waiting for
// Android's confirmation shown on the device) stays with its staged bytes and
// is followed again; a request the app ended is reported with its outcome; a
// request the app never took is withdrawn.
func (a *apkUpdater) startUp(u *selfUpdate) {
	req, ok := a.readRequest()
	if !ok {
		a.withdraw()
		return
	}
	installed := req.Version
	if installed == "" {
		installed = apkTagVersion(req.Tag)
	}
	if req.Tag != "" && installed == version.Version {
		u.log.Info("the Minion app was updated", "from", req.From, "to", version.Version)
		a.withdraw()
		version.RemoveStagedAPK(a.stageDir())
		return
	}
	st, _ := a.appState()
	at, taken := st.attempt(req.ID)
	if taken && at.State != "" && !at.final() && at.State != apkAppInstalled && u.busy.CompareAndSwap(false, true) {
		// Gate A #7: a go-ahead of the earlier run is taken back; the app
		// gets a new one only after a fresh idle check.
		if req.CommitOK {
			next := req
			next.CommitOK, next.CommitAt = false, nil
			if a.writeRequest(next) == nil {
				req = next
			}
		}
		u.setAPKRequest(req.ID)
		u.setState(ops.UpdateStateInstalling, req.From, req.Tag, "")
		u.setDetail(ops.UpdateStateInstalling, "followed again after the Worker restarted ("+at.State+")")
		u.log.Info("app update followed again after a restart", "to", req.Tag, "request", req.ID, "state", at.State)
		go u.awaitAPK(req, filepath.Base(req.APK), false, true)
		return
	}
	a.withdraw()
	if taken && at.final() {
		u.setAPKRequest(req.ID)
		u.setFailed(req.From, req.Tag, at)
	}
	version.RemoveStagedAPK(a.stageDir())
}

// setFailed records the app's outcome of an attempt that ended without an
// install: the state, the typed reason and the next action (AND-03).
func (u *selfUpdate) setFailed(from, tag string, at apkAppAttempt) {
	u.setState(ops.UpdateStateFailed, from, tag, "the app did not install the update ("+at.State+"): "+at.Reason)
	code := at.ReasonCode
	if code == "" {
		code = at.State
	}
	u.mu.Lock()
	u.st.ReasonCode = proto.SafeText(code, 64)
	u.st.NextAction = apkNextAction(code)
	u.mu.Unlock()
}

// setAPKRequest remembers the request whose attempt the status reports.
func (u *selfUpdate) setAPKRequest(id string) {
	u.mu.Lock()
	u.apkRequest = id
	u.mu.Unlock()
}

// apkTagVersion is the version a tag installs: "android-vX.Y.Z" installs
// vX.Y.Z.
func apkTagVersion(tag string) string {
	v, _, err := version.ParseReleaseTag(tag)
	if err != nil {
		return ""
	}
	return v.String()
}

// handleAPKUpdate is worker_update on the Android app.
func (u *selfUpdate) handleAPKUpdate(ctx context.Context, args ops.WorkerUpdateArgs) (any, error) {
	res := ops.WorkerUpdateResult{From: version.Version, To: args.Version}
	target, _, err := version.ParseReleaseTag(args.Version)
	if err != nil {
		return nil, apiErr(proto.CodeInvalidArgument, "version", "version must be one exact release such as v0.24.0 or android-v0.24.1 (no channel)")
	}
	if args.AttemptID != "" && !attemptIDRE.MatchString(args.AttemptID) {
		return nil, apiErr(proto.CodeInvalidArgument, "attempt_id", "attempt_id must be 8 to 64 letters, digits or dashes")
	}
	if b := u.blockReason(); b != "" {
		res.Reason = b
		return res, nil
	}
	cur, err := version.ParseVersion(version.Version)
	if err != nil {
		res.Reason = "this Worker is a development build; install the APK by hand"
		return res, nil
	}
	// A carried APK (self.update.component.v1, AND-04): Version names the
	// release that carries it, Build the component build it holds. The build
	// decides newer or not; staging checks it against the signed manifest.
	if args.Build != "" {
		b, err := version.ParseVersion(args.Build)
		if err != nil || b.String() != args.Build || b.Compare(target) > 0 {
			return nil, apiErr(proto.CodeInvalidArgument, "build", "build must be the component build vX.Y.Z of the release, not newer than it")
		}
		target = b
	}
	if c := target.Compare(cur); c <= 0 {
		if c == 0 {
			// Nothing to install: a no-op answer about this attempt. The
			// status is left alone, it may be about another active job.
			res.Reason, res.UpToDate = ops.UpToDateReason(version.Version, args.Version), true
			res.AttemptID = args.AttemptID
		} else {
			res.Reason = "refusing a downgrade from " + version.Version
		}
		return res, nil
	}
	var hub *version.ProtoRange
	if u.hubRange != nil {
		hub = u.hubRange()
	}
	if hub == nil {
		res.Reason = "not connected to a Hub"
		return res, nil
	}
	if !u.busy.CompareAndSwap(false, true) {
		// Update now advances the running job of the same release without
		// resubmitting its APK (AND-38/39 scheduling).
		if st := u.status(); args.Now && st.To == args.Version && ops.UpdateInProgress(st.State) {
			u.apkNow.Store(true)
			res.Accepted, res.AttemptID = true, st.AttemptID
			return res, nil
		}
		res.Reason = "an update is already running"
		return res, nil
	}
	// The job's id: the Hub's attempt id, or the Worker's own. It names the
	// request the app takes and every status of this job (AND-04).
	id := args.AttemptID
	if id == "" {
		if id, err = newAPKRequestID(); err != nil {
			u.busy.Store(false)
			res.Reason = err.Error()
			return res, nil
		}
	}
	res.AttemptID = id
	u.apkNow.Store(args.Now)
	u.setState(ops.UpdateStateDownloading, version.Version, args.Version, "")
	u.setAPKRequest(id)
	failed := make(chan updateEnd, 1)
	go u.runAPK(context.WithoutCancel(ctx), args.Version, args.Build, id, args.Now, hub, failed)
	wait := u.earlyWait
	if wait == 0 {
		wait = earlyFailWait
	}
	select {
	case end := <-failed:
		if end.answer(&res) {
			return res, nil
		}
	case <-time.After(wait):
	case <-ctx.Done():
	}
	res.Accepted = true
	return res, nil
}

// setDetail changes the state and its detail, keeping from and to.
func (u *selfUpdate) setDetail(state, detail string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	at := ops.Timestamp(u.now())
	u.st.State, u.st.Error, u.st.At = state, "", &at
	u.st.Detail = proto.SafeText(detail, 300)
}

// runAPK stages the APK, waits for an idle moment and hands it to the app.
// build is the component build the Hub named for a carried APK ("" when it
// named none); the signed manifest must agree.
// id is the job's id, which the app's request carries.
func (u *selfUpdate) runAPK(ctx context.Context, tag, build, id string, now bool, hub *version.ProtoRange, failed chan<- updateEnd) {
	a := u.apk
	held := false
	failCode := func(msg, code, next string) {
		a.withdraw()
		version.RemoveStagedAPK(a.stageDir())
		if held && u.holdSessions != nil {
			u.holdSessions("")
		}
		msg = proto.SafeText(msg, 500)
		u.log.Warn("app update failed", "to", tag, "error", msg)
		u.setState(ops.UpdateStateFailed, version.Version, tag, msg)
		if code != "" {
			u.mu.Lock()
			u.st.ReasonCode, u.st.NextAction = code, next
			u.mu.Unlock()
		}
		u.busy.Store(false)
		select {
		case failed <- updateEnd{reason: msg}:
		default:
		}
	}
	fail := func(msg string) { failCode(msg, "", "") }
	accepted := func() {
		select {
		case failed <- updateEnd{}:
		default:
		}
	}
	var curCode int64
	if st, ok := a.appState(); ok {
		curCode = st.InstalledVersionCode
	}
	sctx, cancel := context.WithTimeout(ctx, selfUpdateTimeout)
	staged, err := a.stage(sctx, version.APKOptions{Tag: tag, Current: version.Version, CurrentCode: curCode, HubRange: hub, Dir: a.stageDir()})
	cancel()
	if errors.Is(err, version.ErrUpToDate) {
		// The signed release holds the build the app already runs (a
		// release that carries it, or the same version code): nothing to
		// install. The job ends as up to date with its attempt id, also
		// when the handler has answered accepted already.
		a.withdraw()
		version.RemoveStagedAPK(a.stageDir())
		reason := ops.UpToDateReason(version.Version, tag)
		u.log.Info("app update: already up to date", "to", tag, "request", id)
		u.setUpToDate(version.Version, tag, reason)
		u.busy.Store(false)
		select {
		case failed <- updateEnd{reason: reason, upToDate: true}:
		default:
		}
		return
	}
	if err != nil {
		if version.Retryable(err) {
			// Typed for the Hub (AND-04): the release host could not be
			// reached or answered 5xx/429 before anything reached the app.
			failCode(errString(err), ops.UpdateReasonDownloadUnavailable, "the Hub retries by itself; or update again later")
			return
		}
		fail(errString(err))
		return
	}
	if build != "" && staged.Version.String() != build {
		fail("the signed release " + tag + " holds Android build " + staged.Version.String() + ", not " + build)
		return
	}
	u.log.Info("app update staged", "to", tag, "version_code", staged.VersionCode, "sha256", staged.SHA256, "base", staged.Base)
	u.setDetail(ops.UpdateStateStaged, "verified "+staged.Asset)
	accepted()

	// The real blocker is shown while it waits; new sessions are held only
	// around the commit itself (awaitAPK), never while anything waits.
	poll := a.timing(a.poll, apkPoll)
	idleUntil := u.now().Add(a.timing(a.idleMax, apkIdleWaitMax))
	for !now && !u.apkNow.Load() {
		idle, why := a.idle(ctx)
		if idle {
			break
		}
		if u.now().After(idleUntil) {
			fail("no idle moment for the update (" + why + "); use Update now")
			return
		}
		u.setDetail(ops.UpdateStateWaitingIdle, why)
		time.Sleep(poll)
	}
	// The app's readiness can have changed while the update waited.
	if b := a.block(); b != "" {
		fail(b)
		return
	}
	fromCode, _ := version.APKVersionCode(mustVersion(version.Version))
	if curCode > fromCode {
		fromCode = curCode
	}
	created := u.now()
	req := apkRequest{Schema: 1, ID: id, Tag: tag, Version: staged.Version.String(), VersionCode: staged.VersionCode,
		From: version.Version, FromVersionCode: fromCode, Package: apkPackage,
		APK: staged.Path, SHA256: staged.SHA256, Size: staged.Size, Checksums: staged.Checksums, Bundle: staged.Bundle,
		Now: now, Approved: true, CreatedAt: created, ExpiresAt: created.Add(a.timing(a.handoverTTL, apkHandoverTTL))}
	if err := a.writeRequest(req); err != nil {
		fail("cannot hand the APK to the app: " + err.Error())
		return
	}
	u.log.Info("app update handed to the app", "to", tag, "request", id, "now", now)
	u.setAPKRequest(id)
	u.setDetail(ops.UpdateStateInstalling, "handed to the app")
	u.awaitAPK(req, staged.Asset, held, false)
}

// grantCommit answers the app's ready_to_commit (AND-38): unless it is
// Update now, the Worker must be idle again; it then holds new sessions,
// looks once more and gives the go-ahead in the request. It reports whether
// new sessions are held and why it waits otherwise.
func (u *selfUpdate) grantCommit(req *apkRequest) (held bool, why string) {
	if held, why = holdAPKCommit(context.Background(), u.apk.idle, u.holdSessions, req.Now || u.apkNow.Load()); !held {
		return false, why
	}
	at := u.now()
	next := *req
	next.CommitOK, next.CommitAt = true, &at
	if err := u.apk.writeRequest(next); err != nil {
		if u.holdSessions != nil {
			u.holdSessions("")
		}
		return false, "cannot give the app the go-ahead: " + err.Error()
	}
	*req = next
	return true, ""
}

// holdAPKCommit checks idle again after closing session creation so that a
// session created during the first check is included in the decision.
func holdAPKCommit(ctx context.Context, idle func(context.Context) (bool, string), holdSessions func(string), force bool) (bool, string) {
	if !force {
		if ok, why := idle(ctx); !ok {
			return false, why
		}
	}
	if holdSessions != nil {
		holdSessions("the Minion app is updating")
	}
	if !force {
		if ok, why := idle(ctx); !ok {
			if holdSessions != nil {
				holdSessions("")
			}
			return false, why
		}
	}
	return true, ""
}

// revokeCommit takes the go-ahead back when the app waits again.
// It reports whether no go-ahead is on disk any more: a failed write keeps
// req as it is, so the next poll tries again (Recheck A 07).
func (u *selfUpdate) revokeCommit(req *apkRequest) bool {
	if !req.CommitOK {
		return true
	}
	next := *req
	next.CommitOK, next.CommitAt = false, nil
	if err := u.apk.writeRequest(next); err != nil {
		u.log.Warn("cannot take the app's commit go-ahead back; retrying", "error", err.Error())
		return false
	}
	*req = next
	return true
}

// apkCommitLease is how long a go-ahead stays valid for the app; the Worker
// renews it while it holds new sessions for the commit (Recheck A 07: an
// approval it could not take back expires).
const apkCommitLease = 30 * time.Second

// renewCommit renews the go-ahead's lease well before it ends.
func (u *selfUpdate) renewCommit(req *apkRequest) {
	if !req.CommitOK || req.CommitAt == nil || u.now().Sub(*req.CommitAt) < apkCommitLease/3 {
		return
	}
	next := *req
	at := u.now()
	next.CommitAt = &at
	if u.apk.writeRequest(next) == nil {
		*req = next
	}
}

// awaitAPK follows the app's attempt of req until it ends, the request is
// removed or the deadlines pass. held says new sessions are held; taken that
// the app took the request already (a request followed again after a Worker
// restart). The staged bytes are removed only once the app reported the end
// of the attempt, after its own reconciliation (AND-03).
func (u *selfUpdate) awaitAPK(req apkRequest, asset string, held, taken bool) {
	a := u.apk
	tag := req.Tag
	fail := func(msg string, at *apkAppAttempt) {
		a.withdraw()
		version.RemoveStagedAPK(a.stageDir())
		if held && u.holdSessions != nil {
			u.holdSessions("")
		}
		msg = proto.SafeText(msg, 500)
		u.log.Warn("app update failed", "to", tag, "error", msg)
		if at != nil {
			u.setFailed(version.Version, tag, *at)
		} else {
			u.setState(ops.UpdateStateFailed, version.Version, tag, msg)
		}
		u.busy.Store(false)
	}
	poll := a.timing(a.poll, apkPoll)
	installUntil := u.now().Add(a.timing(a.installMax, apkInstallMax))
	idleUntil := u.now().Add(a.timing(a.idleMax, apkIdleWaitMax))
	for {
		time.Sleep(poll)
		st, _ := a.appState()
		if at, ok := st.attempt(req.ID); ok {
			state, reason := at.State, at.Reason
			release := func() {
				if held && u.holdSessions != nil {
					u.holdSessions("")
				}
				held = false
			}
			switch {
			case at.final() && state != apkAppInstalled:
				fail("the app did not install the update ("+state+"): "+reason, &at)
				return
			case state == apkAppReady:
				taken = true
				why := ""
				// Gate A #7: the go-ahead answers this ready report: one given
				// before the app prepared (or before a restart) is given again
				// after a fresh idle check, or taken back.
				stale := req.CommitAt == nil || at.ReadyAt != nil && at.ReadyAt.After(*req.CommitAt)
				if !held || !req.CommitOK || stale {
					held, why = u.grantCommit(&req)
					if !held {
						u.revokeCommit(&req)
					}
				}
				switch {
				case held:
					u.renewCommit(&req)
					u.setDetail(ops.UpdateStateInstalling, "the app commits "+asset)
				case u.now().After(idleUntil):
					fail("no idle moment for the update ("+why+"); use Update now", nil)
					return
				default:
					u.setDetail(ops.UpdateStateWaitingIdle, why)
				}
			case state == apkAppSilentUnlock:
				// The device is waiting for a natural unlock, not an Android prompt.
				// A later ready state must acquire a new idle lease.
				taken = true
				release()
				u.revokeCommit(&req)
				u.setDetail(ops.UpdateStateInstalling, "waiting for device unlock before one silent retry")
			case state == apkAppNeedsConfirmation:
				taken = true
				// The install waits for a person on the device: sessions may
				// start again meanwhile.
				release()
				detail := "Android asks to confirm the update on the device"
				if reason != "" {
					detail = reason
				}
				u.setDetail(ops.UpdateStateNeedsConfirmation, detail)
			case state == apkAppLocalApproval:
				// An unmigrated legacy Ask (AND-38): a local approval in the
				// app, never an Android confirmation.
				taken = true
				release()
				u.revokeCommit(&req)
				u.setDetail(ops.UpdateStateWaitingApproval,
					"waits for Install update in the Minion app (the device's legacy Ask setting; assigning a Hub policy moves it to Hub Manual)")
			case state == apkAppInstalling || state == apkAppInstalled:
				if !taken && u.planned != nil {
					// The app replaces this process: a planned close (AND-08).
					u.planned(proto.ClosingUpdate, closingUpdateWithin)
				}
				taken = true
				u.setDetail(ops.UpdateStateInstalling, "the app is installing "+asset)
			case state != "":
				// waiting_idle, waiting_throttle, an attempt the app runs
				// again: no hold while it waits, the go-ahead is taken back.
				taken = true
				release()
				u.revokeCommit(&req)
				u.setDetail(ops.UpdateStateInstalling, "the app waits ("+state+") "+reason)
			}
		}
		switch {
		case !taken && u.now().After(req.ExpiresAt):
			fail(fmt.Sprintf("the app did not take the update within %s", a.timing(a.handoverTTL, apkHandoverTTL)), nil)
			return
		case u.now().After(installUntil):
			fail("the app did not finish the update", nil)
			return
		}
		if r, ok := a.readRequest(); !ok || r.ID != req.ID {
			fail("the update request was removed", nil)
			return
		}
	}
}

func mustVersion(s string) version.SemVer {
	v, _ := version.ParseVersion(s)
	return v
}

// attemptIDRE is the form of a Hub attempt id the Worker takes as its job id.
var attemptIDRE = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

func newAPKRequestID() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", errors.New("cannot create the update request id")
	}
	return hex.EncodeToString(b[:]), nil
}

// updateIdle reports whether an app update may kill every session now: no
// client is attached to a session and no agent is busy or waits for an answer
// in one. A session host that cannot list its sessions is not idle.
func (e *Executor) updateIdle(ctx context.Context) (bool, string) {
	if e.host == nil {
		return true, ""
	}
	list, err := e.host.ListSessions(ctx)
	if err != nil {
		return false, "cannot list the sessions: " + errString(err)
	}
	for _, s := range list {
		if s.Attached {
			return false, fmt.Sprintf("a client is attached to session %q", s.Name)
		}
	}
	if e.classify == nil {
		return true, ""
	}
	for _, s := range list {
		for _, p := range s.Panes {
			scr, err := e.host.Snapshot(ctx, p.Ref)
			if err != nil {
				continue
			}
			r := e.classify.Classify(ctx, agentdetect.Input{Command: p.Ref.Command, PID: p.Ref.PID, Screen: scr})
			switch r.State {
			case ops.PaneStateBusy:
				return false, fmt.Sprintf("an agent is working in session %q", s.Name)
			case ops.PaneStateDialog:
				return false, fmt.Sprintf("an agent waits for an answer in session %q", s.Name)
			}
		}
	}
	return true, ""
}
