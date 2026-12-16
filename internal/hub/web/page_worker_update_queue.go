package web

// The queue of "Update all outdated" (AND-39): one click sends the update to
// every authorized outdated Worker, eight at a time. A slot is reserved
// atomically (Worker and capacity together) before anything is sent, and a
// running update keeps its slot until it is reconciled: the Worker runs the
// target build, reports that the update ended, or is gone. The Hub starts the
// next queued Worker each time a slot is free; at that moment it reads the
// Worker again, resolves its current target and sends with the rights of the
// administrator who clicked, which the Hub checks again. A queued Worker that
// is offline waits; every queued Worker keeps a visible outcome.

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// bulkConcurrency is how many Workers of Update all outdated update at once.
const bulkConcurrency = maxUpdatesPerClick

// bulkQueuedMax is how long a queued Worker waits (offline, or behind long
// Android updates) before it leaves the queue with that outcome, and
// bulkUnreachableMax how long a running update may stay unreachable (no
// status answer) before the queue stops following it and frees its slot.
// Atomic durations, so tests can shorten them.
var bulkQueuedMax, bulkUnreachableMax atomic.Int64

// bulkOutcomeTTL is how long the outcome of a queued Worker stays visible.
const bulkOutcomeTTL = 24 * time.Hour

// bulkPollEvery is how often the queue looks at its running updates (an
// atomic duration, so tests can shorten it).
var bulkPollEvery atomic.Int64

func init() {
	bulkPollEvery.Store(int64(15 * time.Second))
	bulkQueuedMax.Store(int64(24 * time.Hour))
	bulkUnreachableMax.Store(int64(2 * time.Hour))
}

// deliveryUnknown reports whether a send may have reached the Worker
// although its answer was lost (connection_lost): its reservation is kept
// until the Worker's status settles it.
func deliveryUnknown(err error) bool {
	var oe *OpError
	return errors.As(err, &oe) && oe.Code == string(proto.CodeConnectionLost)
}

func bulkNow() time.Time { return time.Now() }

type bulkJob struct {
	id, name string
	target   workerTarget
	r        *http.Request
	c        OpCaller
	// queued is when the Worker joined the queue, started when its update
	// was sent, unreachable since when its status has not answered.
	queued, started, unreachable time.Time
	// gen names this reservation; sending is true until its submission
	// completed: the loop never judges or releases a slot whose send is
	// still on its way, nor a newer reservation than the one it looked at.
	gen     uint64
	sending bool
}

type bulkOutcome struct {
	text string
	at   time.Time
}

type bulkQueue struct {
	mu       sync.Mutex
	waiting  []bulkJob
	running  map[string]bulkJob
	outcomes map[string]bulkOutcome
	draining bool
	gen      uint64
}

var updateQueue = &bulkQueue{running: map[string]bulkJob{}, outcomes: map[string]bulkOutcome{}}

// reservation is what [bulkQueue.reserve] did with a Worker.
type reservation int

const (
	reservedSlot    reservation = iota // a slot is held: send now
	reservedQueue                      // queued behind the running ones
	reservedAlready                    // already running or queued
)

// reserve takes a slot for the Worker, or queues it, atomically: the check
// of the Worker and of the capacity and the reservation are one step, so
// concurrent clicks never run more than bulkConcurrency.
// gen names the reservation (for [bulkQueue.sent] and
// [bulkQueue.releaseGen]).
func (q *bulkQueue) reserve(j bulkJob) (r reservation, gen uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, ok := q.running[j.id]; ok {
		return reservedAlready, 0
	}
	for _, w := range q.waiting {
		if w.id == j.id {
			return reservedAlready, 0
		}
	}
	delete(q.outcomes, j.id)
	j.queued = bulkNow()
	q.gen++
	j.gen = q.gen
	if len(q.running) < bulkConcurrency {
		j.started, j.sending = j.queued, true
		q.running[j.id] = j
		return reservedSlot, j.gen
	}
	q.waiting = append(q.waiting, j)
	return reservedQueue, j.gen
}

// sent marks reservation gen as submitted (accepted, or its answer lost):
// from now on the loop follows it.
func (q *bulkQueue) sent(id string, gen uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if j, ok := q.running[id]; ok && j.gen == gen {
		j.sending = false
		j.started = bulkNow()
		q.running[id] = j
	}
}

// releaseGen frees the slot of reservation gen only, never a newer one.
func (q *bulkQueue) releaseGen(id string, gen uint64, outcome string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if j, ok := q.running[id]; ok && j.gen == gen {
		delete(q.running, id)
	}
	if outcome != "" {
		q.outcomes[id] = bulkOutcome{text: outcome, at: bulkNow()}
	}
}

// view is the queue's text for a Worker's row: queued, or the outcome of a
// queued update that did not start or did not install.
func (q *bulkQueue) view(id string) (text string, queued bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, w := range q.waiting {
		if w.id == id {
			return "Queued by Update all outdated: it starts when one of the running updates finishes", true
		}
	}
	if o, ok := q.outcomes[id]; ok && bulkNow().Sub(o.at) < bulkOutcomeTTL {
		return o.text, false
	}
	return "", false
}

// drain starts the background loop unless it runs.
func (q *bulkQueue) drain() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.draining || (len(q.running) == 0 && len(q.waiting) == 0) {
		return
	}
	q.draining = true
	go q.loop()
}

func (q *bulkQueue) loop() {
	for {
		time.Sleep(time.Duration(bulkPollEvery.Load()))
		q.mu.Lock()
		running := make([]bulkJob, 0, len(q.running))
		for _, j := range q.running {
			if !j.sending {
				running = append(running, j)
			}
		}
		q.mu.Unlock()
		for _, j := range running {
			done, outcome, reachable := q.finished(j)
			switch {
			case done:
				q.releaseGen(j.id, j.gen, outcome)
			case reachable:
				q.touch(j.id, j.gen, time.Time{})
			case j.unreachable.IsZero():
				q.touch(j.id, j.gen, bulkNow())
			case bulkNow().Sub(j.unreachable) >= time.Duration(bulkUnreachableMax.Load()):
				q.releaseGen(j.id, j.gen, "Update all outdated stopped following this worker: it did not answer for "+
					time.Duration(bulkUnreachableMax.Load()).String()+"; check it and update it again")
			}
		}
		q.expireWaiting()
		q.startWaiting()
		q.mu.Lock()
		if len(q.running) == 0 && len(q.waiting) == 0 {
			q.draining = false
			q.mu.Unlock()
			return
		}
		q.mu.Unlock()
	}
}

// touch sets since when a running update has been unreachable (zero: it
// answered).
func (q *bulkQueue) touch(id string, gen uint64, since time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if j, ok := q.running[id]; ok && j.gen == gen {
		j.unreachable = since
		q.running[id] = j
	}
}

// expireWaiting ends the wait of queued Workers older than bulkQueuedMax,
// whether or not a slot is free.
func (q *bulkQueue) expireWaiting() {
	q.mu.Lock()
	defer q.mu.Unlock()
	keep := q.waiting[:0]
	for _, j := range q.waiting {
		if bulkNow().Sub(j.queued) >= time.Duration(bulkQueuedMax.Load()) {
			q.outcomes[j.id] = bulkOutcome{text: "Not updated by Update all outdated: it waited too long for a free slot or for the worker",
				at: bulkNow()}
			continue
		}
		keep = append(keep, j)
	}
	q.waiting = keep
}

// startWaiting moves queued Workers into free slots, each with a fresh look
// at the Worker and its current target.
func (q *bulkQueue) startWaiting() {
	var deferred []bulkJob
	defer func() {
		if len(deferred) > 0 {
			q.mu.Lock()
			q.waiting = append(q.waiting, deferred...)
			q.mu.Unlock()
		}
	}()
	for {
		q.mu.Lock()
		if len(q.waiting) == 0 || len(q.running) >= bulkConcurrency {
			q.mu.Unlock()
			return
		}
		j := q.waiting[0]
		q.waiting = q.waiting[1:]
		j.started, j.sending = bulkNow(), true
		q.running[j.id] = j // the slot is held while it is sent
		q.mu.Unlock()
		keep, outcome := q.send(&j)
		switch {
		case keep:
			q.mu.Lock()
			if cur, ok := q.running[j.id]; ok && cur.gen == j.gen {
				j.sending, j.started = false, bulkNow()
				q.running[j.id] = j
			}
			q.mu.Unlock()
		case outcome == "":
			// Offline: it waits, without holding a slot.
			if bulkNow().Sub(j.queued) >= time.Duration(bulkQueuedMax.Load()) {
				q.releaseGen(j.id, j.gen, "Not updated by Update all outdated: the worker stayed offline")
				continue
			}
			q.releaseGen(j.id, j.gen, "")
			deferred = append(deferred, j)
		default:
			q.releaseGen(j.id, j.gen, outcome)
		}
	}
}

// send reads a queued Worker again, resolves its current target and sends
// it. keep is true when the update started; otherwise outcome says why not,
// and an empty outcome means it waits (offline).
func (q *bulkQueue) send(j *bulkJob) (keep bool, outcome string) {
	var list ops.WorkersListResult
	if err := j.c.CallOp(j.r, ops.OpWorkersList, ops.WorkersListArgs{All: true}, &list); err != nil {
		return false, "Not updated by Update all outdated: " + failureText(err)
	}
	var wk *ops.WorkerInfo
	for i := range list.Workers {
		if list.Workers[i].ID == j.id {
			wk = &list.Workers[i]
		}
	}
	switch {
	case wk == nil:
		return false, "Not updated by Update all outdated: the worker is no longer listed for you"
	case !wk.Online || wk.Pending:
		return false, ""
	}
	t, ok := updatableTarget(*wk)
	if !ok {
		return false, updateNotNeeded(*wk)
	}
	if reason := notPublishedFresh(j.r.Context(), t.Tag); reason != "" {
		return false, "Not updated by Update all outdated: " + reason
	}
	j.target = t
	res, err := updateOneBuild(j.r, j.c, j.id, t, false, false)
	switch {
	case err != nil && deliveryUnknown(err):
		return true, "" // it may run: the slot is held until its status settles it
	case err != nil:
		var oe *OpError
		if errors.As(err, &oe) && oe.Code == string(proto.CodeWorkerOffline) {
			return false, ""
		}
		return false, "Not updated by Update all outdated: " + failureText(err)
	case res.UpToDate:
		// Nothing to install: done, shown as a success.
		if wk.OS == "android" {
			resetAndroidAttempt(j.r.Context(), j.id)
		}
		return false, upToDateText(res.Reason)
	case !res.Accepted:
		return false, "Not updated by Update all outdated: " + res.Reason
	}
	if wk.OS == "android" {
		resetAndroidAttempt(j.r.Context(), j.id)
	}
	return true, ""
}

// updateNotNeeded words why a queued Worker is no longer sent the update.
func updateNotNeeded(w ops.WorkerInfo) string {
	if w.AppUpdate == ops.WorkerAppUpdateOff {
		return "Not updated by Update all outdated: updates from the Hub are now off for this worker"
	}
	return "Not updated by Update all outdated: the worker no longer needs an update it can install from this Hub"
}

// finished reports whether a running update is reconciled: the Worker runs
// the target build (the component build of a carried APK), reports that the
// update of this target ended, reports no update at all, or is gone. An
// update still in progress (an Android app waiting hours for an idle
// device or a confirmation) keeps its slot.
// reachable is false when the Worker did not answer (offline while it
// restarts, or gone): the loop bounds that time.
func (q *bulkQueue) finished(j bulkJob) (done bool, outcome string, reachable bool) {
	var st ops.WorkerUpdateStatus
	if err := j.c.CallOp(j.r, ops.OpWorkerUpdateStatus, ops.WorkerUpdateStatusArgs{WorkerID: j.id}, &st); err != nil {
		var oe *OpError
		if errors.As(err, &oe) && (oe.Code == string(proto.CodeNotFound) || oe.Code == string(proto.CodeForbidden)) {
			return true, "Update all outdated stopped following this worker: " + failureText(err), false
		}
		return false, "", false // offline while it restarts: keep the slot, for a bounded time
	}
	done, outcome = q.settled(j, st)
	return done, outcome, true
}

// earlierResult reports whether a failed status belongs to an earlier
// update than this reservation's: another target, or a result older than
// its submission. It does not settle the reservation by itself.
func earlierResult(st ops.WorkerUpdateStatus, j bulkJob) bool {
	of := st.To
	if st.State == ops.UpdateStateRolledBack {
		of = st.From
	}
	return of != j.target.Tag || (st.At != nil && st.At.Time().Before(j.started))
}

// settled decides a running update from the Worker's status.
func (q *bulkQueue) settled(j bulkJob, st ops.WorkerUpdateStatus) (bool, string) {
	if st.Running != "" && !workerOutdated(st.Running, j.target.Build) {
		return true, ""
	}
	switch {
	case ops.UpdateInProgress(st.State):
		return false, ""
	case st.State == ops.UpdateStateUpToDate && !earlierResult(st, j):
		// The release carries the build the Worker runs: nothing to install.
		return true, upToDateText(st.Detail)
	case (st.State == ops.UpdateStateFailed || st.State == ops.UpdateStateRolledBack) && !earlierResult(st, j):
		if text := updateStatusText(st, j.target.Tag); text != "" {
			return true, text
		}
		return true, "Update to " + j.target.Tag + " did not install: " + st.Error
	case (st.State == ops.UpdateStateIdle || st.State == ops.UpdateStateFailed || st.State == ops.UpdateStateRolledBack ||
		st.State == ops.UpdateStateUpToDate) &&
		bulkNow().Sub(j.started) >= time.Duration(bulkPollEvery.Load()):
		return true, "Update to " + j.target.Tag + " is not in progress on the worker (it may have restarted); update it again"
	}
	return false, ""
}

// detached is r for a send after the response: its context outlives the
// request, the signed-in person stays the same.
func detached(r *http.Request) *http.Request {
	return r.WithContext(context.WithoutCancel(r.Context()))
}
