package web

// Central Worker update (v0.9.0, A10): an administrator updates a Worker, or
// every outdated one, to the Hub's own release. The Hub sends worker_update
// with the exact version; the Worker answers at once and updates and restarts
// in the background, verifying the signed release itself. The new version
// shows in the Version column when it reconnects.

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/updates"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// WorkerUpdatePath updates one Worker (POST); WorkersUpdateAllPath every outdated one.
func WorkerUpdatePath(id string) string { return "/workers/" + url.PathEscape(id) + "/update" }

const WorkersUpdateAllPath = "/workers/update-all"

// maxUpdatesPerClick bounds the Workers one "Update all outdated" starts.
const maxUpdatesPerClick = 8

// updateTarget is the build of the Worker or Android app that the Hub offers.
func updateTarget(goos string) (string, bool) {
	if f := workerUpdateTarget.Load(); f != nil {
		return (*f)(goos)
	}
	return updates.BakedWorkerTarget(version.Version, goos)
}

type workerTargetFunc func(goos string) (tag string, ok bool)

var workerUpdateTarget atomic.Pointer[workerTargetFunc]

// SetWorkerUpdateTarget connects the Hub's cached component targets (nil removes it).
func SetWorkerUpdateTarget(f func(string) (string, bool)) {
	if f == nil {
		workerUpdateTarget.Store(nil)
		return
	}
	target := workerTargetFunc(f)
	workerUpdateTarget.Store(&target)
}

// workerOutdated reports whether a Worker that reported build b runs an older
// release than target.
func workerOutdated(b, target string) bool {
	bv, err1 := version.ParseVersion(b)
	tv, err2 := version.ParseVersion(target)
	return err1 == nil && err2 == nil && bv.Compare(tv) < 0
}

// updatable reports whether the Hub offers the Update button for w, and the
// release it updates w to. A Worker whose updates from the Hub are off is
// never updated.
func updatable(w ops.WorkerInfo) (string, bool) {
	target, ok := updateTarget(w.OS)
	return target, ok && w.Online && !w.Pending && w.AppUpdate != ops.WorkerAppUpdateOff &&
		proto.HasFeature(w.Features, proto.FeatureSelfUpdate) && workerOutdated(w.Build, target)
}

// updateProgressPrefix starts the status text of an update that is still
// running (an Android app update); see [isUpdateProgress].
const updateProgressPrefix = "Updating to "

// isUpdateProgress reports whether text from [updateStatusText] describes an
// update in progress rather than a failure.
func isUpdateProgress(text string) bool { return strings.HasPrefix(text, updateProgressPrefix) }

// PublishedSource says whether the release tag is published on GitHub as far
// as the Hub's release check knows: known is false when it has no recent list
// (the check is off or has not answered), and the Update button then stays on.
type PublishedSource func(tag string) (published, known bool)

var publishedSource atomic.Pointer[PublishedSource]

// PublishedRecheck is PublishedSource for an action about to refuse a release:
// it may list the releases again before it answers "not published".
type PublishedRecheck func(ctx context.Context, tag string) (published, known bool)

var publishedRecheck atomic.Pointer[PublishedRecheck]

// SetPublishedRecheck installs the on-demand check (nil removes it).
func SetPublishedRecheck(f PublishedRecheck) {
	if f == nil {
		publishedRecheck.Store(nil)
		return
	}
	publishedRecheck.Store(&f)
}

// notPublishedFresh is notPublishedText for the update POSTs: a release that
// was a draft at the last check is looked up again before it blocks an update.
func notPublishedFresh(ctx context.Context, target string) string {
	if p := publishedRecheck.Load(); p != nil {
		if published, known := (*p)(ctx, target); known && !published {
			return target + " is not published yet"
		}
		return ""
	}
	return notPublishedText(target)
}

// SetPublishedSource installs the release list of the Hub's update check (nil
// removes it).
func SetPublishedSource(f PublishedSource) {
	if f == nil {
		publishedSource.Store(nil)
		return
	}
	publishedSource.Store(&f)
}

// notPublishedText is the reason shown instead of an Update button for a
// release the Hub cannot see publicly; empty when it is published or unknown.
func notPublishedText(target string) string {
	if p := publishedSource.Load(); p != nil {
		if published, known := (*p)(target); known && !published {
			return target + " is not published yet"
		}
	}
	return ""
}

// updateStatusTTL is how long a Worker's update status is reused, so that a
// live page does not ask every outdated Worker on each refresh.
const updateStatusTTL = 10 * time.Second

// updateStatusTimeout bounds the one question to a Worker about its update.
const updateStatusTimeout = 3 * time.Second

type cachedUpdateFailure struct {
	at       time.Time
	text     string
	inflight bool
	// user is who asked: a status is shown only to the person whose own call
	// obtained it, so a role change cannot keep (or lend) access to it.
	user string
	// epoch counts invalidations; a status fetched before one is discarded.
	epoch int
}

var (
	updateFailMu    sync.Mutex
	updateFailCache = map[string]cachedUpdateFailure{}
)

// forgetUpdateFailure invalidates the cached status of a Worker (after an
// accepted update). A question already on its way keeps its reservation, so
// invalidating cannot start a duplicate, but its answer is discarded.
func forgetUpdateFailure(id string) {
	updateFailMu.Lock()
	defer updateFailMu.Unlock()
	e, ok := updateFailCache[id]
	if !ok {
		return
	}
	if !e.inflight {
		delete(updateFailCache, id)
		return
	}
	e.epoch++
	e.text, e.at = "", time.Time{}
	updateFailCache[id] = e
}

// updateFailureText is "Update to vX failed: <reason> (<time>)" (or "was
// rolled back") when the Worker's last update attempt to target did not
// succeed, else "". It never waits for a Worker: it answers from the cache and,
// when the entry is missing or older than updateStatusTTL, starts one bounded
// worker_update_status question per Worker in the background. A page that
// shows the status therefore sees it from its next refresh on, and a Worker
// that cannot answer shows nothing and delays no page.
func updateFailureText(r *http.Request, c OpCaller, id, target string) string {
	user, _, _ := requestUser(r)
	updateFailMu.Lock()
	e := updateFailCache[id]
	if e.user != user && !e.inflight {
		e = cachedUpdateFailure{epoch: e.epoch}
	}
	text := e.text
	if e.user != user {
		text = "" // another person's answer is not shown
	}
	ask := !e.inflight && time.Since(e.at) >= updateStatusTTL
	if ask {
		e.inflight, e.user, text = true, user, ""
		updateFailCache[id] = e
	}
	epoch := e.epoch
	updateFailMu.Unlock()
	if ask {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), updateStatusTimeout)
		rr := r.WithContext(ctx)
		go func() {
			defer cancel()
			got := ""
			var st ops.WorkerUpdateStatus
			if err := c.CallOp(rr, ops.OpWorkerUpdateStatus, ops.WorkerUpdateStatusArgs{WorkerID: id}, &st); err == nil {
				got = updateStatusText(st, target)
			}
			updateFailMu.Lock()
			cur := updateFailCache[id]
			if cur.epoch != epoch {
				// Invalidated meanwhile: the answer may predate the update.
				updateFailCache[id] = cachedUpdateFailure{user: user, epoch: cur.epoch}
			} else {
				updateFailCache[id] = cachedUpdateFailure{at: time.Now(), text: got, user: user, epoch: epoch}
			}
			updateFailMu.Unlock()
		}()
	}
	return text
}

// updateStatusText words a failed update to target, or one that the Worker
// rolled back after the new binary did not start (its From is then the target).
func updateStatusText(st ops.WorkerUpdateStatus, target string) string {
	var text string
	detail := ""
	if st.Detail != "" {
		detail = " (" + st.Detail + ")"
	}
	switch {
	case st.To == target && st.State == ops.UpdateStateDownloading:
		text = updateProgressPrefix + target + ": downloading and verifying the signed release"
	case st.To == target && st.State == ops.UpdateStateStaged:
		text = updateProgressPrefix + target + ": verified" + detail
	case st.To == target && st.State == ops.UpdateStateWaitingIdle:
		text = updateProgressPrefix + target + ": waiting until no client is attached and no agent is busy" + detail
	case st.To == target && st.State == ops.UpdateStateInstalling:
		text = updateProgressPrefix + target + ": installing on the device; the app restarts" + detail
	case st.To == target && st.State == ops.UpdateStateNeedsConfirmation:
		text = updateProgressPrefix + target + ": Android asks to confirm the update on the device (its confirmation opens on the Minion screen or from the Minion notification)"
	case st.To == target && st.State == ops.UpdateStateWaitingApproval:
		// AND-38: the device's legacy Ask, not an Android confirmation.
		text = updateProgressPrefix + target + ": waits for Install update in the Minion app (the device's legacy Ask setting); " +
			"setting Updates from the Hub on this page moves it to Hub Manual"
	case st.State == ops.UpdateStateFailed && st.To == target:
		text = "Update to " + target + " failed: " + friendlyUpdateError(st.Error, target)
	case st.State == ops.UpdateStateRolledBack && st.From == target:
		reason := st.Error
		if reason == "" {
			reason = target + " did not start on this Worker"
		}
		text = "Update to " + target + " was rolled back to the previous version: " + friendlyUpdateError(reason, target)
	default:
		return ""
	}
	if st.At != nil {
		text += " (" + time.Time(*st.At).UTC().Format("2006-01-02 15:04 UTC") + ")"
	}
	return text
}

// friendlyUpdateError words the error of a Worker that still says "no
// matching release" (before v0.20.1) as what it means.
func friendlyUpdateError(msg, target string) string {
	if strings.HasPrefix(msg, "no matching release") {
		return target + " is not published on GitHub yet (the release is still a draft or missing); try again after it is published"
	}
	return msg
}

func updateOne(r *http.Request, c OpCaller, id, target string, force, now bool) (ops.WorkerUpdateResult, error) {
	if reason := notPublishedFresh(r.Context(), target); reason != "" {
		// A release the Hub cannot see publicly cannot be downloaded: do not send it.
		return ops.WorkerUpdateResult{Reason: reason}, nil
	}
	var res ops.WorkerUpdateResult
	err := c.CallOp(r, ops.OpWorkerUpdate, ops.WorkerUpdateArgs{WorkerID: id, Version: target, Force: force, Now: now}, &res)
	if err == nil && res.Accepted {
		// Only an update the Hub accepted makes the old status obsolete.
		forgetUpdateFailure(id)
	}
	if !res.Accepted {
		res.Reason = friendlyUpdateError(res.Reason, target)
	}
	return res, err
}

func handleWorkerUpdate(w http.ResponseWriter, r *http.Request, c OpCaller, _ pageUser) {
	now := r.PostFormValue("now") == "1"
	id := r.PathValue("worker")
	// Older rows may only say that this is an Android app. Prefer the
	// platform reported by the Worker when the Hub knows it.
	goos := ""
	if r.PostFormValue("android") == "1" {
		goos = "android"
	}
	var list ops.WorkersListResult
	if err := c.CallOp(r, ops.OpWorkersList, ops.WorkersListArgs{All: true}, &list); err == nil {
		for _, worker := range list.Workers {
			if worker.ID == id && worker.OS != "" {
				goos = worker.OS
				break
			}
		}
	}
	target, ok := updateTarget(goos)
	if !ok {
		writeResultError(w, "This Hub is a development build: there is no release to update Workers to.")
		return
	}
	res, err := updateOne(r, c, id, target, r.PostFormValue("force") == "1", now)
	switch {
	case err != nil:
		writeResultError(w, failureText(err))
	case !res.Accepted:
		writeResultError(w, "The Worker did not start the update: "+res.Reason+".")
	case goos == "android" && now:
		done(w, r, fmt.Sprintf("Updating the Minion app from %s to %s now: it installs the new version and restarts; every session restarts, kept sessions come back. The Version column shows the new version when it reconnects.", res.From, res.To), ops.WriteResult{})
	case goos == "android":
		done(w, r, fmt.Sprintf("Updating the Minion app from %s to %s: it downloads and verifies the release now and installs it when no client is attached and no agent is busy. The Version column shows each step.", res.From, res.To), ops.WriteResult{})
	default:
		done(w, r, fmt.Sprintf("Updating the Worker from %s to %s. It restarts by itself and shows the new version when it reconnects.", res.From, res.To), ops.WriteResult{})
	}
}

// handleWorkersUpdateAll asks every online, outdated, self-updatable Worker
// the caller may see. Each call returns at once, so the loop is short.
func handleWorkersUpdateAll(w http.ResponseWriter, r *http.Request, c OpCaller, _ pageUser) {
	if _, ok := updateTarget(""); !ok {
		writeResultError(w, "This Hub is a development build: there is no release to update Workers to.")
		return
	}
	var list ops.WorkersListResult
	// The same scope as the page the button was on (Mine or All users).
	all := r.PostFormValue("scope") == scopeAll
	if err := c.CallOp(r, ops.OpWorkersList, ops.WorkersListArgs{All: all}, &list); err != nil {
		writeResultError(w, failureText(err))
		return
	}
	var started, skipped, targets []string
	// A Worker and an Android app can have different targets (component
	// releases); each target is checked for publication once.
	unpublished := map[string]string{}
	queued := 0
	for _, wk := range list.Workers {
		target, ok := updatable(wk)
		if !ok {
			continue
		}
		reason, checked := unpublished[target]
		if !checked {
			reason = notPublishedFresh(r.Context(), target)
			unpublished[target] = reason
			targets = append(targets, target)
		}
		if reason != "" {
			continue
		}
		// At most maxUpdatesPerClick Workers download and restart at once;
		// the next click updates the next ones.
		if len(started) >= maxUpdatesPerClick {
			queued++
			continue
		}
		res, err := updateOne(r, c, wk.ID, target, false, false)
		switch {
		case err != nil:
			skipped = append(skipped, wk.Name+" ("+failureText(err)+")")
		case !res.Accepted:
			skipped = append(skipped, wk.Name+" ("+res.Reason+")")
		default:
			started = append(started, wk.Name)
		}
	}
	if len(started) == 0 && len(skipped) == 0 {
		if len(targets) == 0 {
			writeResultError(w, "No Worker needs an update.")
			return
		}
		var reasons []string
		for _, t := range targets {
			if unpublished[t] != "" {
				reasons = append(reasons, unpublished[t])
			}
		}
		writeResultError(w, "No Worker was sent the update: "+strings.Join(reasons, "; ")+". Try again after it is published.")
		return
	}
	msg := fmt.Sprintf("Updating %d Workers to %s: %s.", len(started), strings.Join(targets, " / "), strings.Join(started, ", "))
	if len(started) == 0 {
		msg = "No Worker started the update."
	}
	if len(skipped) > 0 {
		msg += " Not updated: " + strings.Join(skipped, "; ") + "."
	}
	if queued > 0 {
		msg += fmt.Sprintf(" %d more wait: click Update all outdated again when these show the new version.", queued)
	}
	done(w, r, msg, ops.WriteResult{})
}

func init() {
	RegisterRoute(Route{Pattern: "POST /workers/{worker}/refresh", Handler: userRoute(handleWorkerRefresh)})
	RegisterRoute(Route{Pattern: "POST /workers/{worker}/update", Handler: userRoute(handleWorkerUpdate)})
	RegisterRoute(Route{Pattern: "POST " + WorkersUpdateAllPath, Handler: userRoute(handleWorkersUpdateAll)})
}

// isAdminRequest reports whether the request comes from an administrator
// acting as themselves.
func isAdminRequest(r *http.Request) bool {
	sess, ok := session.FromContext(r.Context())
	return ok && sess.Role == authz.RoleAdmin && sess.ActAs == nil
}
