package workers

// Live delivery of a device's Hub policy (D10, contract C1). The welcome
// carries the Unattended preset for the initial state; a change is sent at once
// in the Hub's private hub.policy control frame on an op stream of the
// authenticated connection, without ending it, to a Worker that announced
// proto.FeatureHubPolicyV1. The Worker stores the value for its app and
// acknowledges the revision; the Hub then records it as applied. A failed
// delivery is retried with a growing delay while the same connection lasts,
// and every new connection is offered the current revision again, so a change
// made offline or lost in transit is reconciled. A Worker without the feature
// gets no frame: its state is "unsupported" (it ignores the welcome member).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// HubPolicyTimeout bounds one delivery: opening the stream, the frame and the
// acknowledgement.
const HubPolicyTimeout = 10 * time.Second

// States of a device's Hub policy delivery (ops.WorkerInfo.UnattendedState).
const (
	PolicyStateApplied     = "applied"
	PolicyStatePending     = "pending"
	PolicyStateSaved       = "saved"
	PolicyStateUnsupported = "unsupported"
)

// PolicyDeliveryStore is the store part of the delivery; *store.Store
// implements it.
type PolicyDeliveryStore interface {
	IsWorkerUnattended(ctx context.Context, workerID string) (bool, error)
	WorkerAskMigrated(ctx context.Context, workerID string) (bool, error)
	WorkerPolicyDelivery(ctx context.Context, workerID string) (store.PolicyDelivery, bool, error)
	MarkWorkerPolicyApplied(ctx context.Context, workerID string, revision uint64) error
}

var _ PolicyDeliveryStore = (*store.Store)(nil)

// PolicyDelivery sends the Hub policy of devices live.
type PolicyDelivery struct {
	st     PolicyDeliveryStore
	reg    *Registry
	log    *slog.Logger
	delays []time.Duration

	// files is the Hub's side of file transfer for a Worker (gate finding
	// 24); nil sends none.
	files func(ctx context.Context, workerID string) (ops.HubFileRule, error)

	mu sync.Mutex
	// running holds the Workers with a delivery loop; again marks one that
	// changed while its loop ran.
	running map[string]bool
	again   map[string]bool
	ctx     context.Context
}

// NewPolicyDelivery returns the delivery over st and the connections of reg.
// It registers itself for new connections. ctx ends every retry.
func NewPolicyDelivery(ctx context.Context, st PolicyDeliveryStore, reg *Registry, log *slog.Logger) *PolicyDelivery {
	if log == nil {
		log = slog.Default()
	}
	d := &PolicyDelivery{st: st, reg: reg, log: log, ctx: ctx, running: map[string]bool{}, again: map[string]bool{},
		delays: []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute}}
	reg.OnAdd(func(info Online, _ OpSession) {
		if info.HasFeature(proto.FeatureHubPolicyV1) {
			d.Deliver(info.WorkerID)
		}
	})
	return d
}

// UseFiles makes every delivery state the Hub's side of file transfer from
// f (gate finding 24). Call it while the Hub is composed.
func (d *PolicyDelivery) UseFiles(f func(ctx context.Context, workerID string) (ops.HubFileRule, error)) {
	d.files = f
}

// DeliverAll offers the current policy to every connected Worker that takes
// it live; each sends only when a revision waits.
func (d *PolicyDelivery) DeliverAll() {
	for _, on := range d.reg.List() {
		if !on.Pending && on.HasFeature(proto.FeatureHubPolicyV1) {
			d.Deliver(on.WorkerID)
		}
	}
}

// Deliver sends the current policy of the Worker when a revision waits for
// its acknowledgement; it returns at once.
func (d *PolicyDelivery) Deliver(workerID string) {
	d.mu.Lock()
	if d.running[workerID] {
		d.again[workerID] = true
		d.mu.Unlock()
		return
	}
	d.running[workerID] = true
	d.mu.Unlock()
	go d.loop(workerID)
}

func (d *PolicyDelivery) loop(workerID string) {
	attempt := 0
	for {
		done, err := d.once(d.ctx, workerID)
		d.mu.Lock()
		again := d.again[workerID]
		delete(d.again, workerID)
		if (done || d.ctx.Err() != nil) && !again {
			delete(d.running, workerID)
			d.mu.Unlock()
			return
		}
		d.mu.Unlock()
		if again {
			attempt = 0
			continue
		}
		d.log.Warn("hub policy delivery failed; retrying", "worker_id", workerID, "error", err)
		delay := d.delays[min(attempt, len(d.delays)-1)]
		attempt++
		select {
		case <-d.ctx.Done():
		case <-time.After(delay):
		}
	}
}

// once delivers the waiting revision to the current connection. done is true
// when nothing waits any more or nothing can be done now (offline, a Worker
// without the feature); a new connection starts a new delivery.
func (d *PolicyDelivery) once(ctx context.Context, workerID string) (done bool, err error) {
	del, ok, err := d.st.WorkerPolicyDelivery(ctx, workerID)
	if err != nil {
		return false, err
	}
	if !ok || !del.Pending() {
		return true, nil
	}
	on, online := d.reg.Get(workerID)
	if !online || on.Pending || !on.HasFeature(proto.FeatureHubPolicyV1) {
		return true, nil
	}
	unattended, err := d.st.IsWorkerUnattended(ctx, workerID)
	if err != nil {
		return false, err
	}
	migrate, err := d.st.WorkerAskMigrated(ctx, workerID)
	if err != nil {
		return false, err
	}
	f := proto.HubPolicyApply{Type: proto.TypeHubPolicyApply, WorkerID: workerID,
		Revision: del.Revision, Unattended: unattended, MigrateAsk: migrate}
	if d.files != nil {
		rule, err := d.files(ctx, workerID)
		if err != nil {
			return false, err
		}
		f.FilesSend, f.FilesReceive = rule.Send, rule.Receive
	}
	ack, err := d.reg.SendHubPolicy(ctx, on, f)
	if err != nil {
		return false, err
	}
	if ack.Revision != del.Revision {
		return false, fmt.Errorf("workers: the Worker acknowledged revision %d, not %d", ack.Revision, del.Revision)
	}
	if err := d.st.MarkWorkerPolicyApplied(ctx, workerID, del.Revision); err != nil {
		return false, err
	}
	// A change made while the frame was on its way has a newer revision.
	next, ok, err := d.st.WorkerPolicyDelivery(ctx, workerID)
	return err == nil && (!ok || !next.Pending()), err
}

// PolicyState is the delivery state shown for a Worker: applied, pending (the
// connected Worker has not acknowledged it yet), saved (offline: applied when
// it connects) or unsupported (the connected Worker does not take it live);
// "" when nothing was ever delivered.
func PolicyState(del store.PolicyDelivery, ok bool, on Online, online bool) string {
	switch {
	case !ok:
		return ""
	case !del.Pending():
		return PolicyStateApplied
	case !online:
		return PolicyStateSaved
	case !on.HasFeature(proto.FeatureHubPolicyV1):
		return PolicyStateUnsupported
	}
	return PolicyStatePending
}

// ErrPolicyFenced: the connection the frame was meant for is gone or changed.
var ErrPolicyFenced = errors.New("workers: the Worker's connection changed; the Hub policy is sent on the next one")

// SendHubPolicy sends f on an op stream of the connection w and returns the
// Worker's acknowledgement. The connection must still be the registered,
// approved one of w (same handshake) and announce the feature.
func (r *Registry) SendHubPolicy(ctx context.Context, w Online, f proto.HubPolicyApply) (proto.HubPolicyAck, error) {
	var zero proto.HubPolicyAck
	if perr := f.Check(); perr != nil {
		return zero, perr
	}
	r.mu.Lock()
	e := r.online[w.WorkerID]
	var sess OpSession
	ok := e != nil && !e.info.Pending && bytes.Equal(e.info.TranscriptHash, w.TranscriptHash) && e.info.HasFeature(proto.FeatureHubPolicyV1)
	if ok {
		sess = e.sess
	}
	r.mu.Unlock()
	if !ok {
		return zero, ErrPolicyFenced
	}
	ctx, cancel := context.WithTimeout(ctx, HubPolicyTimeout)
	defer cancel()
	st, err := sess.OpenOp(ctx)
	if err != nil {
		return zero, fmt.Errorf("workers: open the hub policy stream: %w", err)
	}
	stop := context.AfterFunc(ctx, st.Reset)
	defer stop()
	if err := st.WriteFrame(f); err != nil {
		st.Reset()
		return zero, fmt.Errorf("workers: send the hub policy: %w", err)
	}
	body, err := readFrame(ctx, st)
	if err != nil {
		st.Reset()
		return zero, fmt.Errorf("workers: read the hub policy answer: %w", err)
	}
	typ, _ := proto.FrameType(body)
	switch typ {
	case proto.TypeOpResult:
		var res OpResult
		if err := proto.DecodeFrame(body, &res); err != nil {
			st.Reset()
			return zero, err
		}
		_ = st.Close()
		var ack proto.HubPolicyAck
		if err := json.Unmarshal(res.Result, &ack); err != nil {
			return zero, fmt.Errorf("workers: the hub policy answer is unusable: %w", err)
		}
		return ack, nil
	case proto.TypeError:
		var ef proto.ErrorFrame
		if err := proto.DecodeFrame(body, &ef); err != nil {
			st.Reset()
			return zero, err
		}
		_ = st.Close()
		return zero, ef.Err()
	}
	st.Reset()
	return zero, errors.New("workers: the hub policy frame was answered with an unexpected frame")
}
