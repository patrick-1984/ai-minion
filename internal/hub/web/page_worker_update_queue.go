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
// Android updates) before it leaves the queue with that outcome.
const bulkQueuedMax = 24 * time.Hour

// bulkOutcomeTTL is how long the outcome of a queued Worker stays visible.
const bulkOutcomeTTL = 24 * time.Hour

// bulkPollEvery is how often the queue looks at its running updates (an
// atomic duration, so tests can shorten it).
var bulkPollEvery atomic.Int64

func init() { bulkPollEvery.Store(int64(15 * time.Second)) }

func bulkNow() time.Time { return time.Now() }

type bulkJob struct {
	id, name string
	target   workerTarget
	r        *http.Request
	c        OpCaller
	// queued is when the Worker joined the queue, started when its update
	// was sent.
	queued, started time.Time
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
func (q *bulkQueue) reserve(j bulkJob) reservation {
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, ok := q.running[j.id]; ok {
		return reservedAlready
	}
	for _, w := range q.waiting {
		if w.id == j.id {
			return reservedAlready
		}
	}
	delete(q.outcomes, j.id)
	j.queued = bulkNow()
	if len(q.running) < bulkConcurrency {
		j.started = j.queued
		q.running[j.id] = j
		return reservedSlot
	}
	q.waiting = append(q.waiting, j)
	return reservedQueue
}

// release frees a Worker's slot; a non-empty outcome stays visible.
func (q *bulkQueue) release(id, outcome string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.running, id)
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
			running = append(running, j)
		}
		q.mu.Unlock()
		for _, j := range running {
			if done, outcome := q.finished(j); done {
				q.release(j.id, outcome)
			}
		}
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
		j.started = bulkNow()
		q.running[j.id] = j // the slot is held while it is sent
		q.mu.Unlock()
		keep, outcome := q.send(&j)
		switch {
		case keep:
			q.mu.Lock()
			q.running[j.id] = j
			q.mu.Unlock()
		case outcome == "":
			// Offline: it waits, without holding a slot.
			if bulkNow().Sub(j.queued) >= bulkQueuedMax {
				q.release(j.id, "Not updated by Update all outdated: the worker stayed offline")
				continue
			}
			q.release(j.id, "")
			deferred = append(deferred, j)
		default:
			q.release(j.id, outcome)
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
	case err != nil:
		var oe *OpError
		if errors.As(err, &oe) && oe.Code == string(proto.CodeWorkerOffline) {
			return false, ""
		}
		return false, "Not updated by Update all outdated: " + failureText(err)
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
func (q *bulkQueue) finished(j bulkJob) (bool, string) {
	var st ops.WorkerUpdateStatus
	if err := j.c.CallOp(j.r, ops.OpWorkerUpdateStatus, ops.WorkerUpdateStatusArgs{WorkerID: j.id}, &st); err != nil {
		var oe *OpError
		if errors.As(err, &oe) && (oe.Code == string(proto.CodeNotFound) || oe.Code == string(proto.CodeForbidden)) {
			return true, "Update all outdated stopped following this worker: " + failureText(err)
		}
		return false, "" // offline while it restarts: keep the slot
	}
	if st.Running != "" && !workerOutdated(st.Running, j.target.Build) {
		return true, ""
	}
	switch {
	case activeUpdate[st.State]:
		return false, ""
	case st.State == ops.UpdateStateFailed || st.State == ops.UpdateStateRolledBack:
		if text := updateStatusText(st, j.target.Tag); text != "" {
			return true, text
		}
		return true, "Update to " + j.target.Tag + " did not install: " + st.Error
	case st.State == ops.UpdateStateIdle && bulkNow().Sub(j.started) >= time.Duration(bulkPollEvery.Load()):
		return true, "Update to " + j.target.Tag + " is not in progress on the worker (it may have restarted); update it again"
	}
	return false, ""
}

// activeUpdate are the Worker states of an update still in progress.
var activeUpdate = map[string]bool{
	ops.UpdateStateDownloading: true, ops.UpdateStateRestarting: true, ops.UpdateStateStaged: true,
	ops.UpdateStateWaitingIdle: true, ops.UpdateStateInstalling: true, ops.UpdateStateNeedsConfirmation: true,
}

// detached is r for a send after the response: its context outlives the
// request, the signed-in person stays the same.
func detached(r *http.Request) *http.Request {
	return r.WithContext(context.WithoutCancel(r.Context()))
}
