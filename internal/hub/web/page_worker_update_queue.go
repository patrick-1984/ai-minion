package web

// The queue of "Update all outdated" (AND-39): one click sends the update to
// every authorized outdated Worker, eight at a time. The first eight start at
// once; the Hub starts the next one each time a running update ends (the
// Worker runs the target, reports a failure, or its slot times out), with the
// rights of the administrator who clicked, checked again at every send.

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// bulkConcurrency is how many Workers of Update all outdated update at once.
const bulkConcurrency = maxUpdatesPerClick

// bulkSlot is the longest a running update holds its slot (an Android update
// can wait hours for an idle device; it keeps running on the Worker).
const bulkSlot = 30 * time.Minute

// bulkPollEvery is how often the queue looks at its running updates (an
// atomic duration, so tests can shorten it).
var bulkPollEvery atomic.Int64

func init() { bulkPollEvery.Store(int64(15 * time.Second)) }

func bulkNow() time.Time { return time.Now() }

type bulkJob struct {
	id, name, target string
	android          bool
	r                *http.Request
	c                OpCaller
	started          time.Time
}

type bulkQueue struct {
	mu       sync.Mutex
	waiting  []bulkJob
	running  map[string]bulkJob
	draining bool
}

var updateQueue = &bulkQueue{running: map[string]bulkJob{}}

// has reports whether the Worker is queued or running.
func (q *bulkQueue) has(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, ok := q.running[id]; ok {
		return true
	}
	for _, j := range q.waiting {
		if j.id == id {
			return true
		}
	}
	return false
}

// free is the number of slots free now.
func (q *bulkQueue) free() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return bulkConcurrency - len(q.running)
}

func (q *bulkQueue) started(j bulkJob) {
	q.mu.Lock()
	j.started = bulkNow()
	q.running[j.id] = j
	q.mu.Unlock()
	q.drain()
}

func (q *bulkQueue) enqueue(j bulkJob) {
	q.mu.Lock()
	q.waiting = append(q.waiting, j)
	q.mu.Unlock()
	q.drain()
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
			if q.finished(j) {
				q.mu.Lock()
				delete(q.running, j.id)
				q.mu.Unlock()
			}
		}
		for {
			q.mu.Lock()
			if len(q.waiting) == 0 || len(q.running) >= bulkConcurrency {
				q.mu.Unlock()
				break
			}
			j := q.waiting[0]
			q.waiting = q.waiting[1:]
			q.mu.Unlock()
			if res, err := updateOne(j.r, j.c, j.id, j.target, false, false); err == nil && res.Accepted {
				if j.android {
					resetAndroidAttempt(j.r.Context(), j.id)
				}
				q.mu.Lock()
				j.started = bulkNow()
				q.running[j.id] = j
				q.mu.Unlock()
			}
		}
		q.mu.Lock()
		if len(q.running) == 0 && len(q.waiting) == 0 {
			q.draining = false
			q.mu.Unlock()
			return
		}
		q.mu.Unlock()
	}
}

// finished reports whether a running update ended: the Worker runs the
// target (or newer), reports a failure or no update, or the slot timed out.
func (q *bulkQueue) finished(j bulkJob) bool {
	if bulkNow().Sub(j.started) >= bulkSlot {
		return true
	}
	var st ops.WorkerUpdateStatus
	if err := j.c.CallOp(j.r, ops.OpWorkerUpdateStatus, ops.WorkerUpdateStatusArgs{WorkerID: j.id}, &st); err != nil {
		return false // offline while it restarts: keep the slot
	}
	if st.Running != "" && !workerOutdated(st.Running, j.target) {
		return true
	}
	switch st.State {
	case ops.UpdateStateFailed, ops.UpdateStateRolledBack, ops.UpdateStateIdle:
		return bulkNow().Sub(j.started) >= time.Duration(bulkPollEvery.Load())
	}
	return false
}

// detached is r for a send after the response: its context outlives the
// request, the signed-in person stays the same.
func detached(r *http.Request) *http.Request {
	return r.WithContext(context.WithoutCancel(r.Context()))
}
