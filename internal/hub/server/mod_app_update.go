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
// The Hub polls the Worker's job before it sends or retries: an active
// install, a prompt on the device, a refusal, a revoked grant, a bad
// signature, a policy block or a rollback never starts a duplicate. Only a
// verified transient failure (network, the Worker lost the request) is
// retried, by the Hub alone, after 1 h, 6 h and 24 h; then the attempt shows
// exhausted. Offline time defers a due retry. A new target or an explicit
// Update starts a new attempt. Success is recorded only when the Worker
// reconnects running the attempt's build.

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
	// appUpdateLost is how long a sent attempt may show no update in
	// progress on the Worker before it counts as lost (a transient failure:
	// the Worker restarted, or the request was lost).
	appUpdateLost = time.Hour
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
		policies: autoUpdatePolicies(st.ListWorkerAppUpdates),
		online:   svc.Registry().List,
		call:     rt.Call,
		resolve:  cat.Target,
		attempts: st.ListAndroidUpdateAttempts,
		put:      st.PutAndroidUpdateAttempt,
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

// autoUpdatePolicies reads the effective policy of every Worker. This is the
// one place the per-Worker policy is read; AND-37 (the Unattended preset and
// explicit Manual) replaces it with the effective precedence.
func autoUpdatePolicies(list func(ctx context.Context) (map[string]store.WorkerAppUpdate, error)) func(ctx context.Context) (map[string]autoPolicy, error) {
	return func(ctx context.Context) (map[string]autoPolicy, error) {
		all, err := list(ctx)
		if err != nil {
			return nil, err
		}
		out := map[string]autoPolicy{}
		for id, p := range all {
			if p.Policy == store.WorkerAppUpdateAuto {
				out[id] = autoPolicy{Actor: p.UpdatedBy}
			}
		}
		return out, nil
	}
}

type appAutoUpdater struct {
	// policies are the Workers the Hub updates by itself.
	policies func(ctx context.Context) (map[string]autoPolicy, error)
	online   func() []workers.Online
	call     func(ctx context.Context, req workers.CallRequest) (any, error)
	// resolve is the shared Android catalog (updates.AndroidCatalog.Target).
	resolve  func(installed string) updates.AndroidTarget
	attempts func(ctx context.Context) (map[string]store.AndroidUpdateAttempt, error)
	put      func(ctx context.Context, a store.AndroidUpdateAttempt) error
	audit    func(ctx context.Context, ev audit.Event)
	log      *slog.Logger
	now      func() time.Time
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

// tick handles every online Android Worker: it records success, follows a
// sent attempt, retries a due one and starts a new one.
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
		if has && (att.State == store.AndroidAttemptSent || att.State == store.AndroidAttemptRetry) &&
			sameBuild(on.Facts.Build, att.Build) && on.ConnectedAt.After(att.SentAt) {
			att.State, att.NextAt, att.Reason = store.AndroidAttemptSucceeded, time.Time{}, ""
			a.store(ctx, att)
			a.record(ctx, att.Actor, on.WorkerID, att.Tag, "success", "auto=true state=installed")
			continue
		}
		p, ok := pols[on.WorkerID]
		if !ok || !proto.HasFeature(on.Features, proto.FeatureSelfUpdate) {
			continue // not automatic, or the Worker says why on its page
		}
		target := a.resolve(on.Facts.Build)
		if !target.Verified || target.Tag == "" {
			continue // up to date, nothing verified, or the reason shows on the page
		}
		if has && att.Build == target.Build && att.SHA256 == target.Candidate.SHA256 {
			a.continueAttempt(ctx, p, on.WorkerID, att)
			continue
		}
		a.startAttempt(ctx, p, on.WorkerID, target)
	}
}

// activeStates are the states of an update the Worker is still working on
// (an OS prompt included): the Hub never sends another one meanwhile.
var activeStates = map[string]bool{
	ops.UpdateStateDownloading: true, ops.UpdateStateStaged: true, ops.UpdateStateWaitingIdle: true,
	ops.UpdateStateInstalling: true, ops.UpdateStateNeedsConfirmation: true, ops.UpdateStateRestarting: true,
}

// transientMarkers are the parts of a failure text that only a transient
// failure has (the download or the connection, not the release, the device
// or a person).
var transientMarkers = []string{"network", "connection", "timeout", "timed out", "temporar", "no route", "unreachable",
	"eof", "http 5", "not connected to a hub", "i/o"}

// transientFailure reports whether a failure is a verified transient one
// that the Hub may retry by itself.
func transientFailure(msg string) bool {
	m := strings.ToLower(msg)
	for _, k := range []string{"signature", "checksum", "verif", "declin", "cancel", "refus", "downgrade", "blocked", "denied", "forbidden"} {
		if strings.Contains(m, k) {
			return false
		}
	}
	for _, k := range transientMarkers {
		if strings.Contains(m, k) {
			return true
		}
	}
	return false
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
// Worker's own job: an active update is followed instead, and a failure of
// that target that the Worker already reports counts as the first try.
func (a *appAutoUpdater) startAttempt(ctx context.Context, p autoPolicy, workerID string, target updates.AndroidTarget) {
	st, ok := a.status(ctx, p.Actor, workerID)
	if !ok {
		return // the Worker does not answer: try at the next tick
	}
	now := a.now()
	att := store.AndroidUpdateAttempt{WorkerID: workerID, Build: target.Build, Tag: target.Tag, SHA256: target.Candidate.SHA256,
		StartedAt: now, SentAt: now, Actor: p.Actor}
	switch {
	case activeStates[st.State]:
		// An update (an explicit one, or of another build) is running: do
		// not start a duplicate; follow it from the next tick.
		if st.To != target.Tag {
			return
		}
		att.State, att.Tries = store.AndroidAttemptSent, 0
		a.store(ctx, att)
		return
	case (st.State == ops.UpdateStateFailed && st.To == target.Tag) || (st.State == ops.UpdateStateRolledBack && st.From == target.Tag):
		if st.At != nil {
			att.SentAt = st.At.Time()
		}
		att.Tries = 1
		a.failed(ctx, att, st.State, st.Error)
		return
	}
	a.send(ctx, att)
}

// continueAttempt follows a stored attempt of the current target.
func (a *appAutoUpdater) continueAttempt(ctx context.Context, p autoPolicy, workerID string, att store.AndroidUpdateAttempt) {
	att.Actor = p.Actor
	switch att.State {
	case store.AndroidAttemptSent:
		st, ok := a.status(ctx, p.Actor, workerID)
		if !ok {
			return
		}
		switch {
		case activeStates[st.State] && st.To == att.Tag:
			return // still working on it (or waiting for the device)
		case (st.State == ops.UpdateStateFailed && st.To == att.Tag) || (st.State == ops.UpdateStateRolledBack && st.From == att.Tag):
			a.failed(ctx, att, st.State, st.Error)
		case !activeStates[st.State] && a.now().Sub(att.SentAt) >= appUpdateLost:
			a.failed(ctx, att, "lost", "the Worker reports no update in progress (it restarted, or the request was lost before a connection timeout)")
		}
	case store.AndroidAttemptRetry:
		if a.now().Before(att.NextAt) {
			return
		}
		// Poll the job before the retry: an update that runs now (an
		// explicit one) is followed, not duplicated.
		st, ok := a.status(ctx, p.Actor, workerID)
		if !ok {
			return
		}
		if activeStates[st.State] {
			if st.To == att.Tag {
				att.State, att.NextAt = store.AndroidAttemptSent, time.Time{}
				a.store(ctx, att)
			}
			return
		}
		a.send(ctx, att)
	}
}

// failed records a failed try: a transient one is retried after the next
// wait (or exhausted), anything else blocks the attempt.
func (a *appAutoUpdater) failed(ctx context.Context, att store.AndroidUpdateAttempt, state, reason string) {
	if reason == "" {
		reason = "the update ended " + state
	}
	att.Reason = reason
	switch {
	case state == ops.UpdateStateRolledBack || (state != "lost" && !transientFailure(reason)):
		att.State, att.NextAt = store.AndroidAttemptBlocked, time.Time{}
	case att.Tries > len(appUpdateRetries):
		att.State, att.NextAt = store.AndroidAttemptExhausted, time.Time{}
	default:
		n := max(att.Tries, 1)
		att.State, att.NextAt = store.AndroidAttemptRetry, a.now().Add(appUpdateRetries[n-1])
	}
	a.log.Warn("app update: the automatic update failed", "worker_id", att.WorkerID, "to", att.Tag, "state", att.State, "error", reason)
	a.store(ctx, att)
	a.record(ctx, att.Actor, att.WorkerID, att.Tag, "failed", "auto=true state="+state+" attempt="+att.State)
}

func (a *appAutoUpdater) store(ctx context.Context, att store.AndroidUpdateAttempt) {
	if err := a.put(ctx, att); err != nil {
		a.log.Warn("app update: cannot store the update attempt", "worker_id", att.WorkerID, "error", err.Error())
	}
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

// send asks the Worker to install the attempt's release (one more try).
func (a *appAutoUpdater) send(ctx context.Context, att store.AndroidUpdateAttempt) {
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	att.Tries++
	att.SentAt = a.now()
	res, err := a.call(cctx, workers.CallRequest{Principal: principalOf(att.Actor), Op: ops.OpWorkerUpdate, WorkerID: att.WorkerID,
		Args: ops.WorkerUpdateArgs{WorkerID: att.WorkerID, Version: att.Tag}})
	if err != nil {
		var pe *proto.Error
		if errors.As(err, &pe) && (pe.Code == proto.CodeForbidden || pe.Code == proto.CodeNotFound) {
			// A revoked grant or a policy block: never repeated by itself.
			a.log.Warn("app update: the automatic update was refused", "worker_id", att.WorkerID, "to", att.Tag, "error", err.Error())
			att.State, att.NextAt, att.Reason = store.AndroidAttemptBlocked, time.Time{}, err.Error()
			a.store(ctx, att)
			a.record(ctx, att.Actor, att.WorkerID, att.Tag, "denied", "auto=true")
			return
		}
		a.failed(ctx, att, "lost", "not sent: "+err.Error()+" (connection)")
		return
	}
	r, _ := res.(ops.WorkerUpdateResult)
	if !r.Accepted {
		a.log.Info("app update: the Worker did not start the automatic update", "worker_id", att.WorkerID, "to", att.Tag, "reason", r.Reason)
		if strings.Contains(r.Reason, "already running") {
			att.State = store.AndroidAttemptSent // follow the running one
			a.store(ctx, att)
			return
		}
		a.failed(ctx, att, "refused", r.Reason)
		return
	}
	a.log.Info("app update: automatic update sent", "worker_id", att.WorkerID, "to", att.Tag)
	att.State, att.NextAt, att.Reason = store.AndroidAttemptSent, time.Time{}, ""
	a.store(ctx, att)
	a.record(ctx, att.Actor, att.WorkerID, att.Tag, "success", "auto=true state=started")
}
