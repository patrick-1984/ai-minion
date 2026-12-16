package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/pipe"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// Pinned targets of signed writes (finding D13b).
//
// A Worker that signs its calls resolves a target given as text with
// target_resolve before every attempt. A retry of a write (the same request
// id) after an unknown outcome must reach the destination of its first
// attempt: the target Worker answers a retry from its record of that request
// id, while a name that now resolves to another session or another Worker
// would run the write a second time there. The call client therefore keeps,
// per request id, the target the first attempt resolved to, and a retry with
// the same operation, calling session and arguments is sent to that target
// without resolving the text again. A request id used again for a different
// write is refused before anything is sent: the first destination cannot be
// identified for it.
//
// The first binding is atomic: while one attempt of a request id resolves its
// target, a concurrent attempt of the same write waits for that resolution and
// reuses it, so that two overlapping attempts cannot resolve the name to two
// destinations.
//
// The memory is per process and lasts as long as the destination answers a
// retry from its record: for pipe_send the Hub keeps the message and its
// answer for the pipe retention (7 days), for any other write the target keeps
// the result for store.ResultTTL; after that a retry is a new write at the
// target in any case. A restart of the calling Worker forgets the pins (no
// persistent storage): a retry after it resolves anew.

const (
	// writePinTTL is how long the target of a write other than pipe_send
	// stays pinned: as long as a target answers a retry from its record.
	writePinTTL = store.ResultTTL
	// pipeSendPinTTL is how long the target of a pipe_send stays pinned: as
	// long as the Hub answers a retry from the message it keeps.
	pipeSendPinTTL = pipe.Retention
	// maxWritePins bounds the pinned writes; when it is full, the oldest is
	// dropped.
	maxWritePins = 4096
)

// writePin is the first resolution of a write with a target given as text.
type writePin struct {
	op, session string
	digest      [sha256.Size]byte
	target      ops.Target
	at          time.Time
}

// pinTTL returns how long the target of a write of op stays pinned.
func pinTTL(op string) time.Duration {
	if op == ops.OpPipeSend {
		return pipeSendPinTTL
	}
	return writePinTTL
}

// fresh reports whether the pin still binds at now.
func (w writePin) fresh(now time.Time) bool { return now.Sub(w.at) < pinTTL(w.op) }

// pinFlight is the first resolution of a write that is still running.
type pinFlight struct {
	op, session string
	digest      [sha256.Size]byte
	done        chan struct{}
}

// writePins is the pin memory of a call client. The zero value is empty.
type writePins struct {
	mu    sync.Mutex
	m     map[string]writePin
	order []string
	// flights are the first resolutions that are running, by request id.
	flights map[string]*pinFlight
	now     func() time.Time
}

func (p *writePins) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// pinKey returns the request id of a write op with the arguments obj whose
// target is given as text, "" for any other call.
func pinKey(op string, obj map[string]json.RawMessage) string {
	if !isWriteOp(op) {
		return ""
	}
	var id string
	if json.Unmarshal(obj["request_id"], &id) != nil || !ops.ValidUUIDv7(id) {
		return ""
	}
	return id
}

var errPinConflict = proto.NewError(proto.CodeConflict,
	"this request_id was already used for a different request; its first target cannot be identified for it. Nothing was sent")

// acquire returns the pinned target of the write id with op, session and the
// argument digest d (ok), or makes the caller the one that resolves it: then
// bind is not nil and the caller must call it once with the resolved target,
// or with nil when the resolution failed. An attempt that finds the same
// write being resolved waits for that resolution and then looks again. A
// fresh pin or a running resolution of another write is a conflict.
func (p *writePins) acquire(ctx context.Context, id, op, session string, d [sha256.Size]byte) (t ops.Target, ok bool, bind func(*ops.Target), err error) {
	for {
		p.mu.Lock()
		if pin, found := p.m[id]; found && pin.fresh(p.clock()) {
			p.mu.Unlock()
			if pin.op != op || pin.session != session || pin.digest != d {
				return ops.Target{}, false, nil, errPinConflict
			}
			return pin.target, true, nil, nil
		}
		if f := p.flights[id]; f != nil {
			p.mu.Unlock()
			if f.op != op || f.session != session || f.digest != d {
				return ops.Target{}, false, nil, errPinConflict
			}
			select {
			case <-f.done:
				continue
			case <-ctx.Done():
				return ops.Target{}, false, nil, ctx.Err()
			}
		}
		if p.flights == nil {
			p.flights = map[string]*pinFlight{}
		}
		f := &pinFlight{op: op, session: session, digest: d, done: make(chan struct{})}
		p.flights[id] = f
		p.mu.Unlock()
		return ops.Target{}, false, func(t *ops.Target) {
			p.mu.Lock()
			defer p.mu.Unlock()
			if t != nil {
				p.putLocked(id, op, session, d, *t)
			}
			delete(p.flights, id)
			close(f.done)
		}, nil
	}
}

// putLocked pins the target t for the write id; p.mu is held.
func (p *writePins) putLocked(id, op, session string, d [sha256.Size]byte, t ops.Target) {
	now := p.clock()
	if p.m == nil {
		p.m = map[string]writePin{}
	}
	if _, found := p.m[id]; !found {
		// Drop what expired, then the oldest while full.
		for len(p.order) > 0 {
			old, ok := p.m[p.order[0]]
			if ok && old.fresh(now) && len(p.m) < maxWritePins {
				break
			}
			delete(p.m, p.order[0])
			p.order = p.order[1:]
		}
		p.order = append(p.order, id)
	}
	p.m[id] = writePin{op: op, session: session, digest: d, target: t, at: now}
}
