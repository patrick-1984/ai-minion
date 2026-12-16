package agent

import (
	"crypto/sha256"
	"encoding/json"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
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
// The memory is per process and lasts as long as a target keeps the result of
// a write (store.ResultTTL); after that a retry is a new write at the target
// in any case.

const (
	// writePinTTL is how long the target of a write stays pinned: as long as
	// a target answers a retry from its record.
	writePinTTL = store.ResultTTL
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

// writePins is the pin memory of a call client. The zero value is empty.
type writePins struct {
	mu    sync.Mutex
	m     map[string]writePin
	order []string
	now   func() time.Time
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

// lookup returns the pinned target of the write id with op, session and the
// argument digest d: ok when a fresh pin exists and matches; a conflict error
// when a fresh pin exists for another write; neither when none exists.
func (p *writePins) lookup(id, op, session string, d [sha256.Size]byte) (t ops.Target, ok bool, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pin, found := p.m[id]
	if !found || p.clock().Sub(pin.at) >= writePinTTL {
		return ops.Target{}, false, nil
	}
	if pin.op != op || pin.session != session || pin.digest != d {
		return ops.Target{}, false, proto.NewError(proto.CodeConflict,
			"this request_id was already used for a different request; its first target cannot be identified for it. Nothing was sent")
	}
	return pin.target, true, nil
}

// put pins the target t for the write id.
func (p *writePins) put(id, op, session string, d [sha256.Size]byte, t ops.Target) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.clock()
	if p.m == nil {
		p.m = map[string]writePin{}
	}
	if _, found := p.m[id]; !found {
		// Drop what expired, then the oldest while full.
		for len(p.order) > 0 {
			old, ok := p.m[p.order[0]]
			if ok && now.Sub(old.at) < writePinTTL && len(p.m) < maxWritePins {
				break
			}
			delete(p.m, p.order[0])
			p.order = p.order[1:]
		}
		p.order = append(p.order, id)
	}
	p.m[id] = writePin{op: op, session: session, digest: d, target: t, at: now}
}
