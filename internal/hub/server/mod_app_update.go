package server

// Automatic app updates (v0.24.0, design WP4; AND-04): for every Android
// Worker whose update policy on the Hub is auto (worker_app_update_set), the
// Hub sends worker_update by itself, once the Worker is online, announces
// self.update and runs an older Android build than the newest verified,
// compatible one in the shared Android catalog (updates.AndroidCatalog, the
// same resolver as the Update buttons and pages). The Worker downloads and
// verifies the APK and hands it to the app only when no client is attached
// and no agent is busy, so an automatic update does not interrupt work. The
// update is sent with the rights of the administrator who chose auto, as they
// are at that moment, and audited (actor that administrator, detail
// auto=true).
//
// Each attempt is stored per Worker and build/digest
// (android_update_attempt), so a Hub restart neither repeats nor forgets it.
// Every send is reserved in the store (tries counted, request ID) before the
// Hub calls the Worker. The Hub reconciles the Worker's job before it sends
// or retries: an active install, a prompt on the device, a refusal, a
// revoked grant, a bad signature, a policy block or a rollback never starts a
// duplicate. The Hub retries by itself only a typed, positively established
// passing failure before delivery (the Hub's own rate limit or a busy
// router), after 1 h, 6 h and 24 h; then the attempt shows exhausted. A
// Worker that is offline or pending defers the send without using a retry.
// A send whose delivery is unknown is reconciled with the Worker's job, never
// resent blindly. Every other outcome is shown and waits for an explicit
// Update. A new target or an explicit Update starts a new attempt. Success is
// recorded only when the Worker reconnects running the attempt's build.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/updates"
	"github.com/patrick-1984/ai-minion/internal/hub/web"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// appUpdateModuleOrder runs after the routing module, whose Router it uses.
const appUpdateModuleOrder = routeModuleOrder + 1

// Timings of the automatic updates.
const (
	appUpdateFirst = time.Minute
	appUpdateEvery = 5 * time.Minute
)

// appUpdateRetries are the waits before the first, second and third retry
// of a transient failure; after the third retry fails the attempt is
// exhausted.
var appUpdateRetries = []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour}

func init() {
	if err := DefaultRegistry.Register("app-update", appUpdateModuleOrder, initAppUpdate); err != nil {
		panic(err)
	}
}

func initAppUpdate(_ context.Context, env *Env) error {
	cfg, err := Require[*Config](env)
	if err != nil {
		return err
	}
	st, err := Require[*store.Store](env)
	if err != nil {
		return err
	}
	svc, err := Require[*workers.Service](env)
	if err != nil {
		return err
	}
	rt, err := Require[*workers.Router](env)
	if err != nil {
		return err
	}
	cat, err := Require[*updates.AndroidCatalog](env)
	if err != nil {
		return err
	}
	alog, err := Require[*audit.Log](env)
	if err != nil {
		return err
	}
	log := cfg.logger()
	a := &appAutoUpdater{
		// AND-37: the effective policy (an Unattended Android Worker is Automatic
		// unless Off, Manual or its legacy Ask applies).
		policies: autoUpdatePolicies(st.EffectiveWorkerAppUpdates),
		online:   svc.Registry().List,
		call:     rt.Call,
		resolve:  cat.TargetFor,
		attempts: st.ListAndroidUpdateAttempts,
		put:      st.PutAndroidUpdateAttempt,
		newID:    store.NewID,
		log:      log,
		now:      time.Now,
		audit: func(ctx context.Context, ev audit.Event) {
			if err := alog.Record(context.WithoutCancel(ctx), ev); err != nil {
				log.Error("audit write failed", "action", ev.Action, "error", err)
			}
		},
	}
	web.SetAndroidAttempts(func(ctx context.Context, id string) (web.AndroidAttemptInfo, bool) {
		all, err := st.ListAndroidUpdateAttempts(ctx)
		if err != nil {
			return web.AndroidAttemptInfo{}, false
		}
		at, ok := all[id]
		return web.AndroidAttemptInfo{Build: at.Build, Tag: at.Tag, State: at.State, Reason: at.Reason, Tries: at.Tries,
			NextAt: at.NextAt, SentAt: at.SentAt}, ok
	}, st.DeleteAndroidUpdateAttempt)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	started := false
	env.OnStart(func(context.Context) error {
		a.recovery = newManagedRecovery(env, st)
		started = true
		go func() { defer close(done); a.run(ctx) }()
		return nil
	})
	env.OnStop(func(stop context.Context) error {
		cancel()
		web.SetAndroidAttempts(nil, nil)
		if !started {
			return nil
		}
		select {
		case <-done:
		case <-stop.Done():
		}
		return nil
	})
	return nil
}

// autoPolicy is the effective automatic-update decision of one Worker: who
// authorizes the automatic update, or ok false when the Hub must not send
// one by itself.
type autoPolicy struct {
	// Actor is the administrator whose current rights the Hub uses.
	Actor string
}

// autoUpdatePolicies turns the effective policies (store.EffectiveAppUpdate:
// explicit Off, then explicit Manual or legacy Ask, then the Unattended
// preset, then Hub Automatic, else legacy Manual; AND-37) into the Workers
// the Hub updates by itself, with the administrator whose rights it uses.
// This is the one place the per-Worker policy is read.
func autoUpdatePolicies(list func(ctx context.Context) (map[string]store.WorkerAppUpdate, error)) func(ctx context.Context) (map[string]autoPolicy, error) {
	return func(ctx context.Context) (map[string]autoPolicy, error) {
		all, err := list(ctx)
		if err != nil {
			return nil, err
		}
		out := map[string]autoPolicy{}
		for id, p := range all {
			if p.Policy == store.WorkerAppUpdateAuto && p.UpdatedBy != "" {
				out[id] = autoPolicy{Actor: p.UpdatedBy}
			}
		}
		return out, nil
	}
}

type appAutoUpdater struct {
	recovery *managedRecovery
	// policies are the Workers the Hub updates by itself; read again right
	// before every send.
	policies func(ctx context.Context) (map[string]autoPolicy, error)
	online   func() []workers.Online
	call     func(ctx context.Context, req workers.CallRequest) (any, error)
	// resolve is the shared Android catalog (updates.AndroidCatalog.TargetFor).
	resolve  func(installed string, component bool) updates.AndroidTarget
	attempts func(ctx context.Context) (map[string]store.AndroidUpdateAttempt, error)
	// put writes an attempt if it is still at its generation.
	put   func(ctx context.Context, a store.AndroidUpdateAttempt) (store.AndroidUpdateAttempt, error)
	newID func() string
	audit func(ctx context.Context, ev audit.Event)
	log   *slog.Logger
	now   func() time.Time
}

func (a *appAutoUpdater) run(ctx context.Context) {
	t := time.NewTimer(appUpdateFirst)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		a.tick(ctx)
		t.Reset(appUpdateEvery)
	}
}

// sameBuild reports whether a reported build is the Android build b.
func sameBuild(build, b string) bool {
	x, err1 := version.ParseVersion(build)
	y, err2 := version.ParseVersion(b)
	return err1 == nil && err2 == nil && x.Compare(y) == 0
}

// inFlight are the attempt states whose send may have reached the Worker.
var inFlight = map[string]bool{
	store.AndroidAttemptReserved: true, store.AndroidAttemptSent: true, store.AndroidAttemptUnknown: true,
	store.AndroidAttemptRetry: true,
}

// tick handles every online Android Worker: it records success, reconciles
// and follows a sent attempt, retries a due one and starts a new one.
func (a *appAutoUpdater) tick(ctx context.Context) {
	pols, err := a.policies(ctx)
	if err != nil {
		a.log.Warn("app update: cannot read the update policies", "error", err.Error())
		return
	}
	atts, err := a.attempts(ctx)
	if err != nil {
		a.log.Warn("app update: cannot read the update attempts", "error", err.Error())
		return
	}
	for _, on := range a.online() {
		if on.Pending || on.Facts.OS != "android" {
			continue
		}
		att, has := atts[on.WorkerID]
		// Success needs the installed evidence: a reconnect after the send,
		// running the attempt's build.
		if has && sameBuild(on.Facts.Build, att.Build) && on.ConnectedAt.After(att.SentAt) &&
			(inFlight[att.State] || a.recovery.confirmed(ctx, att)) {
			att.State, att.NextAt, att.Reason = store.AndroidAttemptSucceeded, time.Time{}, ""
			if _, ok := a.store(ctx, att); ok {
				a.record(ctx, att.Actor, on.WorkerID, att.Tag, "success", "auto=true state=installed")
			}
			continue
		}
		p, ok := pols[on.WorkerID]
		if !ok || !proto.HasFeature(on.Features, proto.FeatureSelfUpdate) {
			continue // not automatic, or the Worker says why on its page
		}
		component := proto.HasFeature(on.Features, proto.FeatureSelfUpdateComponent)
		target := a.resolve(on.Facts.Build, component)
		if has && (!target.Verified || target.Tag == "" || (att.Build == target.Build && att.SHA256 == target.Candidate.SHA256)) {
			if inFlight[att.State] {
				a.continueAttempt(ctx, p, on, att)
			} else if a.recovery != nil && att.State == store.AndroidAttemptAttention && (att.RecoveryID == "" || !att.NextAt.IsZero() && !a.now().Before(att.NextAt)) &&
				target.Verified && target.Tag == att.Tag && att.Actor == p.Actor {
				a.tryManagedRecovery(ctx, on, att, target.Candidate)
			}
			continue
		}
		if !target.Verified || target.Tag == "" {
			continue // up to date, nothing verified, or the reason shows on the page
		}
		a.startAttempt(ctx, p, on, att, has, target)
	}
}

// outcome is how the Hub treats an ended update the Worker reports.
type outcome int

const (
	// outcomeAttention: shown; only an explicit Update tries again.
	outcomeAttention outcome = iota
	// outcomeBlocked: never repeated by itself (a rollback).
	outcomeBlocked
	// outcomeRetry: a typed, passing failure; retried after the next wait.
	outcomeRetry
)

// transientReasons are the typed reason codes (C4, ops.WorkerUpdateStatus
// ReasonCode) of a failure that is positively passing and happened before
// anything reached the app: only these are retried by the Hub itself.
var transientReasons = map[string]bool{ops.UpdateReasonDownloadUnavailable: true}

// blockingReasons are the typed reason codes that no retry can change.
var blockingReasons = map[string]bool{"incompatible": true, "not_release_signed": true, "updates_off": true, "off": true}

// classifyEnded classifies an update the Worker reports as ended for the
// attempt's target by its typed reason code: a passing code is retried, a
// code no retry changes and a rollback block the attempt, every other
// outcome (a decline, a cancellation, an unknown abort, no code at all) is
// shown and waits for an explicit Update. The text of an error is never
// evidence.
func classifyEnded(st ops.WorkerUpdateStatus, _ store.AndroidUpdateAttempt) outcome {
	switch {
	case st.State == ops.UpdateStateRolledBack || blockingReasons[st.ReasonCode]:
		return outcomeBlocked
	case st.State == ops.UpdateStateFailed && transientReasons[st.ReasonCode]:
		return outcomeRetry
	}
	return outcomeAttention
}

// jobID is the Worker's id of the job a status reports (the app's attempt
// id), "" before the app took one.
func jobID(st ops.WorkerUpdateStatus) string {
	if st.Attempt != nil {
		return st.Attempt.ID
	}
	return ""
}

// endedFor reports whether the Worker's status is an ended update of the
// attempt's tag and, when both are known, of the attempt's job.
func endedFor(st ops.WorkerUpdateStatus, att store.AndroidUpdateAttempt) bool {
	if otherJob(st, att) || consumed(st, att) {
		return false // another job's outcome, or one acted on already
	}
	return (st.State == ops.UpdateStateFailed && st.To == att.Tag) || (st.State == ops.UpdateStateRolledBack && st.From == att.Tag)
}

// upToDateFor reports whether the Worker's status says the attempt's job
// had nothing to install (the release carries the build it runs): a
// terminal no-op, done like an install, never attention.
func upToDateFor(st ops.WorkerUpdateStatus, att store.AndroidUpdateAttempt) bool {
	return st.State == ops.UpdateStateUpToDate && st.To == att.Tag && !otherJob(st, att) && !consumed(st, att)
}

// otherJob reports whether the status is about another job than the
// attempt's current send: a Worker that reports the attempt id names it
// exactly; else the app's attempt id is compared with the stored job id.
func otherJob(st ops.WorkerUpdateStatus, att store.AndroidUpdateAttempt) bool {
	if st.AttemptID != "" {
		return st.AttemptID != att.RequestID && st.AttemptID != att.JobID
	}
	return att.JobID != "" && jobID(st) != "" && jobID(st) != att.JobID
}

// consumed reports whether the status is a result the Hub acted on already
// (an older Worker reports no attempt id: its result's time decides).
func consumed(st ops.WorkerUpdateStatus, att store.AndroidUpdateAttempt) bool {
	if att.OutcomeAt.IsZero() {
		return false
	}
	return st.At == nil || !st.At.Time().After(att.OutcomeAt)
}

// status asks the Worker about its update job; ok false when it cannot
// answer.
func (a *appAutoUpdater) status(ctx context.Context, actor, workerID string) (ops.WorkerUpdateStatus, bool) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := a.call(cctx, workers.CallRequest{Principal: principalOf(actor), Op: ops.OpWorkerUpdateStatus, WorkerID: workerID,
		Args: ops.WorkerUpdateStatusArgs{WorkerID: workerID}})
	if err != nil {
		return ops.WorkerUpdateStatus{}, false
	}
	st, ok := res.(ops.WorkerUpdateStatus)
	return st, ok
}

// startAttempt starts the attempt for a new target, after looking at the
// Worker's own job: an active update is followed instead (or waited for),
// and an ended update of that target is shown, not repeated.
func (a *appAutoUpdater) startAttempt(ctx context.Context, p autoPolicy, on workers.Online, prev store.AndroidUpdateAttempt, has bool,
	target updates.AndroidTarget) {
	st, ok := a.status(ctx, p.Actor, on.WorkerID)
	if !ok {
		return // the Worker does not answer: try at the next tick
	}
	now := a.now()
	att := store.AndroidUpdateAttempt{WorkerID: on.WorkerID, Build: target.Build, Tag: target.Tag, SHA256: target.Candidate.SHA256,
		StartedAt: now, SentAt: now, Actor: p.Actor}
	if has {
		att.Generation = prev.Generation
	}
	// No identity of the Hub's own yet (a new target, or an explicit Update
	// cleared the row): a job the Worker reports for this target is adopted,
	// so its outcome (a decline) is this attempt's and is never re-sent.
	if st.To == target.Tag || (st.State == ops.UpdateStateRolledBack && st.From == target.Tag) {
		att.JobID = st.AttemptID
	}
	switch {
	case ops.UpdateInProgress(st.State):
		// An update (an explicit one, or of another build) is running: do
		// not start a duplicate; follow it if it is this one.
		if st.To != target.Tag {
			return
		}
		att.State = store.AndroidAttemptSent
		a.store(ctx, att)
		return
	case upToDateFor(st, att):
		a.upToDate(ctx, att, st.Detail, st.At)
		return
	case endedFor(st, att):
		a.ended(ctx, att, st)
		return
	}
	a.dispatch(ctx, on, att)
}

// continueAttempt reconciles and follows a stored in-flight attempt of the
// current target.
func (a *appAutoUpdater) continueAttempt(ctx context.Context, p autoPolicy, on workers.Online, att store.AndroidUpdateAttempt) {
	if att.State == store.AndroidAttemptRetry && a.now().Before(att.NextAt) {
		return
	}
	st, ok := a.status(ctx, p.Actor, on.WorkerID)
	if !ok {
		return
	}
	switch {
	case ops.UpdateInProgress(st.State) && st.To == att.Tag && !otherJob(st, att):
		if id := jobID(st); att.State != store.AndroidAttemptSent || (id != "" && att.JobID == "") {
			att.State, att.NextAt = store.AndroidAttemptSent, time.Time{}
			if att.JobID == "" {
				att.JobID = id // the Worker's job of this attempt
			}
			a.store(ctx, att)
		}
		return // still working on it (or waiting for the device)
	case ops.UpdateInProgress(st.State):
		return // another update runs: never a second one
	case upToDateFor(st, att):
		a.upToDate(ctx, att, st.Detail, st.At)
		return
	case endedFor(st, att):
		a.ended(ctx, att, st)
		return
	}
	switch att.State {
	case store.AndroidAttemptRetry:
		a.dispatch(ctx, on, att)
	case store.AndroidAttemptSent, store.AndroidAttemptReserved, store.AndroidAttemptUnknown:
		// The Worker reports no update of this target in progress and no
		// result: whether the request arrived, or a prompt is still open on
		// the device, is not known. Show it; never resend blindly.
		att.State, att.NextAt = store.AndroidAttemptAttention, time.Time{}
		att.Reason = "the Worker reports no update in progress and no result for " + att.Tag + " (it may have restarted); press Update to try again"
		if _, ok := a.store(ctx, att); ok {
			a.record(ctx, att.Actor, att.WorkerID, att.Tag, "failed", "auto=true state=unknown attempt=attention")
		}
	}
}

// ended records an update the Worker reports as ended for the target.
func (a *appAutoUpdater) ended(ctx context.Context, att store.AndroidUpdateAttempt, st ops.WorkerUpdateStatus) {
	// Acted on once: the same result never schedules a second retry.
	att.OutcomeAt = a.now()
	if st.At != nil {
		att.OutcomeAt = st.At.Time()
	}
	reason := st.Error
	if reason == "" {
		reason = "the update ended " + st.State
	}
	switch classifyEnded(st, att) {
	case outcomeBlocked:
		att.State = store.AndroidAttemptBlocked
	case outcomeRetry:
		a.retryLater(ctx, att, reason, "auto=true state="+st.State)
		return
	default:
		att.State = store.AndroidAttemptAttention
	}
	att.NextAt, att.Reason = time.Time{}, reason
	a.log.Warn("app update: the automatic update ended without installing", "worker_id", att.WorkerID, "to", att.Tag,
		"state", st.State, "attempt", att.State)
	if _, ok := a.store(ctx, att); ok {
		a.record(ctx, att.Actor, att.WorkerID, att.Tag, "failed", "auto=true state="+st.State+" attempt="+att.State)
	}
}

// upToDate records an attempt whose job had nothing to install: the Worker
// already runs the build the release carries. It is done (succeeded), with
// the Worker's words, and never sent again.
func (a *appAutoUpdater) upToDate(ctx context.Context, att store.AndroidUpdateAttempt, detail string, at *ops.Timestamp) {
	att.OutcomeAt = a.now()
	if at != nil {
		att.OutcomeAt = at.Time()
	}
	if detail == "" {
		detail = ops.UpToDateReason(att.Build, att.Tag)
	}
	att.State, att.NextAt, att.Reason = store.AndroidAttemptSucceeded, time.Time{}, detail
	a.log.Info("app update: already up to date", "worker_id", att.WorkerID, "to", att.Tag)
	if _, ok := a.store(ctx, att); ok {
		a.record(ctx, att.Actor, att.WorkerID, att.Tag, "success", "auto=true state=up_to_date")
	}
}

// retryLater schedules the next try of a passing failure, or exhausts the
// attempt after the third retry.
func (a *appAutoUpdater) retryLater(ctx context.Context, att store.AndroidUpdateAttempt, reason, detail string) {
	att.Reason = reason
	if att.Tries > len(appUpdateRetries) {
		att.State, att.NextAt = store.AndroidAttemptExhausted, time.Time{}
	} else {
		att.State, att.NextAt = store.AndroidAttemptRetry, a.now().Add(appUpdateRetries[max(att.Tries, 1)-1])
	}
	if _, ok := a.store(ctx, att); ok {
		a.record(ctx, att.Actor, att.WorkerID, att.Tag, "failed", detail+" attempt="+att.State)
	}
}

// store writes an attempt at the generation it was read; ok is false when it
// changed meanwhile (an explicit Update) or the write failed.
func (a *appAutoUpdater) store(ctx context.Context, att store.AndroidUpdateAttempt) (store.AndroidUpdateAttempt, bool) {
	got, err := a.put(ctx, att)
	if err != nil {
		if !errors.Is(err, store.ErrAttemptChanged) {
			a.log.Warn("app update: cannot store the update attempt", "worker_id", att.WorkerID, "error", err.Error())
		}
		return att, false
	}
	return got, true
}

func principalOf(actor string) authz.Principal {
	return authz.Principal{Kind: authz.KindBrowserSession, UserID: actor}
}

func (a *appAutoUpdater) record(ctx context.Context, actor, workerID, target, outcome, detail string) {
	if detail != "" {
		detail += " "
	}
	a.audit(ctx, audit.Event{Actor: actor, Action: ops.OpWorkerUpdate, Target: workerID, Outcome: outcome,
		Detail: detail + "to=" + target})
}

// beforeDelivery are the typed errors of a send that positively did not
// reach the Worker. Offline and pending defer the send without using a
// retry; the others are passing failures of the Hub's own path.
var (
	deferCodes    = map[proto.Code]bool{proto.CodeWorkerOffline: true, proto.CodeWorkerPending: true}
	transientSend = map[proto.Code]bool{proto.CodeRateLimited: true, proto.CodeBusy: true}
)

// dispatch sends the attempt's release (one more try): it checks the
// policy, the actor, the discovery setting and the target again, reserves
// the send in the store, and only then calls the Worker.
func (a *appAutoUpdater) dispatch(ctx context.Context, on workers.Online, att store.AndroidUpdateAttempt) {
	pols, err := a.policies(ctx)
	if err != nil {
		return
	}
	p, ok := pols[on.WorkerID]
	if !ok {
		return // no longer automatic
	}
	component := proto.HasFeature(on.Features, proto.FeatureSelfUpdateComponent)
	target := a.resolve(on.Facts.Build, component)
	if !target.Verified || target.Tag != att.Tag || target.Build != att.Build || target.Candidate.SHA256 != att.SHA256 {
		return // discovery off, or the target changed: the next tick decides
	}
	prev := att
	att.Actor = p.Actor
	att.Tries++
	att.SentAt = a.now()
	att.NextAt, att.Reason = time.Time{}, ""
	att.RequestID = a.newID()
	att.State = store.AndroidAttemptReserved
	att, ok = a.store(ctx, att)
	if !ok {
		return // not reserved: nothing is sent
	}
	// The attempt's id names this send on the Worker, in its answer, its
	// status and the app's request (AND-04).
	args := ops.WorkerUpdateArgs{WorkerID: att.WorkerID, Version: att.Tag, AttemptID: att.RequestID}
	if target.Carried && component {
		args.Build = att.Build
	}
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	res, err := a.call(cctx, workers.CallRequest{Principal: principalOf(att.Actor), Op: ops.OpWorkerUpdate, WorkerID: att.WorkerID, Args: args})
	if err != nil {
		var unknown *workers.OutcomeUnknownError
		var pe *proto.Error
		switch {
		case errors.As(err, &unknown):
			att.State, att.Reason = store.AndroidAttemptUnknown, err.Error()
			a.store(ctx, att) // reconciled with the Worker's job at the next tick
		case errors.As(err, &pe) && deferCodes[pe.Code]:
			// Not delivered: wait for the Worker, without using a retry.
			att.Tries = prev.Tries
			att.State, att.NextAt, att.Reason = store.AndroidAttemptRetry, prev.NextAt, err.Error()
			if att.NextAt.IsZero() {
				att.NextAt = att.SentAt
			}
			a.store(ctx, att)
		case errors.As(err, &pe) && transientSend[pe.Code]:
			a.retryLater(ctx, att, err.Error(), "auto=true state=not_sent")
		case errors.As(err, &pe) && (pe.Code == proto.CodeForbidden || pe.Code == proto.CodeNotFound):
			// A revoked grant or a policy block: never repeated by itself.
			a.log.Warn("app update: the automatic update was refused", "worker_id", att.WorkerID, "to", att.Tag, "error", err.Error())
			att.State, att.Reason = store.AndroidAttemptBlocked, err.Error()
			if _, ok := a.store(ctx, att); ok {
				a.record(ctx, att.Actor, att.WorkerID, att.Tag, "denied", "auto=true")
			}
		default:
			att.State, att.Reason = store.AndroidAttemptAttention, err.Error()
			if _, ok := a.store(ctx, att); ok {
				a.record(ctx, att.Actor, att.WorkerID, att.Tag, "failed", "auto=true state=not_sent attempt=attention")
			}
		}
		return
	}
	r, _ := res.(ops.WorkerUpdateResult)
	if r.AttemptID != "" {
		att.JobID = r.AttemptID
	}
	if !r.Accepted && r.UpToDate {
		// Nothing to install: the Worker runs the build already.
		a.upToDate(ctx, att, r.Reason, nil)
		return
	}
	if !r.Accepted {
		a.log.Info("app update: the Worker did not start the automatic update", "worker_id", att.WorkerID, "to", att.Tag, "reason", r.Reason)
		if strings.Contains(r.Reason, "already running") {
			att.State = store.AndroidAttemptUnknown // reconcile with the running job
			a.store(ctx, att)
			return
		}
		// The Worker answers an early failure with its text; its typed
		// reason is in its status.
		if st, ok := a.status(ctx, att.Actor, att.WorkerID); ok && endedFor(st, att) {
			a.ended(ctx, att, st)
			return
		}
		att.State, att.Reason = store.AndroidAttemptAttention, r.Reason
		if _, ok := a.store(ctx, att); ok {
			a.record(ctx, att.Actor, att.WorkerID, att.Tag, "failed", "auto=true state=refused attempt=attention")
		}
		return
	}
	a.log.Info("app update: automatic update sent", "worker_id", att.WorkerID, "to", att.Tag)
	att.State = store.AndroidAttemptSent
	a.store(ctx, att)
	a.record(ctx, att.Actor, att.WorkerID, att.Tag, "success", "auto=true state=started")
}
