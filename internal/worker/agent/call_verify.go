package agent

// Verifying the callers of the Hub's requests (epic E5, change map item A8;
// design 3.5).
//
// A request that the Hub relays from a calling Worker that signs its calls
// carries the member caller (proto.RelayedCallerProof): the caller's proof and
// the bytes of the caller's arguments, unchanged, with the members of the
// arguments that are the Hub's own in hub_args. The op server checks it in
// the order of design 3.5, after the frame and the origin and before the
// authority of the access map; the first check that fails ends the request
// and nothing runs:
//
//  1. Device: a request with a proof names a calling Worker that is this
//     Worker itself or a peer of its access map, else forbidden.
//  2. Is a proof required? From a peer whose map entry says signs_calls; for
//     a call of this Worker to itself, when the welcome of its connection
//     states call_sign_v1. A request the Hub makes on its own (caller class
//     K9: this Worker as the source, no calling session, an operation the
//     inventory accepts from the Hub and not as a call of the Worker itself)
//     is not a call of this Worker and needs none. A required proof that is
//     missing is caller_proof_required; a request without a proof that needs
//     none runs with its args as before. A proof that is there is always
//     verified.
//  3. Signature: the signed data from this Worker's own view (itself as the
//     target, the operation of the request, the source Worker and the source
//     session of the origin, the digest of the caller's bytes, the nonce)
//     verifies with the peer's key from the map, or with this Worker's own key
//     for a call to itself, else caller_proof_invalid. On a call with two ends
//     (a file transfer) that this Worker made to itself, it is also the
//     caller's end: the nonce must be the nonce of a call it has open on this
//     connection, signed for itself. No op.request reaches the caller's end
//     of a transfer to another Worker; its end is its own call.
//  4. Replay window: a nonce this Worker accepted from the same calling Worker
//     within the last [proto.CallReplayWindow] of its running time is
//     caller_proof_replayed; otherwise it is kept, in memory only, at most
//     [proto.CallReplayEntries] of them, the oldest dropped first.
//
// The request then runs with the caller's arguments and, for each member the
// operation declares as the Hub's own (ops.HubOwnedMembers), the value of
// hub_args or the member's default: never a value of the caller's bytes for
// those, and nothing else. A retry of a write has a new nonce and is answered
// from the record of its request id, as before.

import (
	"crypto/ed25519"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// signedRequest is the caller proof of a request, decoded.
type signedRequest struct {
	nonce, sig []byte
	// callerArgs are the bytes of the caller's arguments that the proof signs.
	callerArgs []byte
}

// readSigned decodes the caller proof of the request f and returns it with
// the arguments the request runs with: the caller's arguments with the
// Hub-owned members of f's operation taken from hub_args. A proof that cannot
// be read is caller_proof_invalid (frame_too_large for arguments above
// proto.MaxCallArgsBytes); hub_args that is not a JSON object is
// invalid_argument.
func readSigned(f OpRequestFrame) (*signedRequest, json.RawMessage, *proto.Error) {
	nonce, sig, callerArgs, err := f.Caller.Decode()
	if err != nil {
		return nil, nil, errorAsProto(err)
	}
	args, perr := signedArgs(f.Op, callerArgs, f.HubArgs)
	if perr != nil {
		return nil, nil, perr
	}
	return &signedRequest{nonce: nonce, sig: sig, callerArgs: callerArgs}, args, nil
}

// signedArgs returns the arguments of a signed request of op: the members of
// the caller's bytes callerArgs, except those that are the Hub's own
// (ops.HubOwnedMembers), and each Hub-owned member that hubArgs carries. A
// member of the caller's bytes whose name decoding would match a Hub-owned
// member (JSON names match without regard to case) is dropped, so that the
// executor never reads one. The members are decoded and encoded again as the
// Hub decodes a call's arguments (callserver.go), so that both read the same
// values.
func signedArgs(op string, callerArgs []byte, hubArgs json.RawMessage) (json.RawMessage, *proto.Error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(callerArgs, &obj); err != nil || obj == nil {
		return nil, proto.NewError(proto.CodeCallerProofInvalid, "caller proof: the arguments are not a JSON object")
	}
	hub := map[string]json.RawMessage{}
	if t := strings.TrimSpace(string(hubArgs)); t != "" && t != "null" {
		if err := json.Unmarshal(hubArgs, &hub); err != nil || hub == nil {
			return nil, proto.NewError(proto.CodeInvalidArgument, "hub_args is not a JSON object")
		}
	}
	owned := ops.HubOwnedMembers(op)
	for name := range obj {
		if slices.ContainsFunc(owned, func(m string) bool { return strings.EqualFold(name, m) }) {
			delete(obj, name)
		}
	}
	for _, m := range owned {
		if v, ok := hub[m]; ok {
			obj[m] = v
		}
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, proto.NewError(proto.CodeInvalidArgument, "the arguments cannot be encoded")
	}
	return b, nil
}

// checkCaller runs the steps of design 3.5 that concern the calling Worker of
// a request on the connection l (nil for none) that holds the access map m
// (nil in the legacy model): the device of a signed request, whether a proof
// is required, its signature, the caller's end of a call with two ends and
// the replay window. sc is the request's proof, nil for none. A request
// without a proof that needs none passes; the map decides its device and its
// authority afterwards.
func (s *OpServer) checkCaller(l *Link, m *policymap.Map, op string, o *proto.Origin, sc *signedRequest) *proto.Error {
	src := o.SourceWorkerID
	if src == "" {
		// A person or an API key that is not bound (K1, K2): no device key
		// exists, so no proof can be checked.
		if sc != nil {
			return proto.NewError(proto.CodeCallerProofInvalid, "a request that names no calling Worker carries no proof")
		}
		return nil
	}
	own := ""
	if l != nil {
		own = l.Welcome.WorkerID
	}
	if m != nil {
		own = m.WorkerID
	}
	self := own != "" && src == own
	var peer *policymap.Peer
	if m != nil && !self {
		if peer = mapPeer(m, src); peer == nil && sc != nil {
			return proto.NewError(proto.CodeForbidden, "this Worker's access list does not allow it")
		}
	}
	if sc == nil {
		switch {
		case self && l != nil && l.Welcome.CallSignV1 && !hubsOwnRequest(op, *o),
			peer != nil && peer.SignsCalls:
			return proto.NewError(proto.CodeCallerProofRequired, "the calling Worker signs its calls, and this request carries no proof of it")
		}
		return nil
	}
	var pub ed25519.PublicKey
	switch {
	case self && l != nil && l.key != nil:
		pub = l.key.Public()
	case peer != nil:
		pub = ed25519.PublicKey(peer.WorkerPub)
	}
	if pub == nil {
		return proto.NewError(proto.CodeCallerProofInvalid, "the key of the calling Worker is not known")
	}
	data, err := proto.CallProofData(src, own, op, o.SourceSession, sc.callerArgs, sc.nonce)
	if err != nil || identity.Verify(pub, identity.PurposeCallProof, data, sc.sig) != nil {
		return proto.NewError(proto.CodeCallerProofInvalid, "the proof of the calling Worker does not verify")
	}
	if row, _ := ops.LookupCallers(op); self && row.TwoEnds {
		// This Worker is the caller's end as well: the proof must be of a
		// call it made itself, still open, for itself.
		if target, open := l.open.target(sc.nonce); !open || target != own {
			return proto.NewError(proto.CodeCallerProofInvalid, "the proof is not the proof of a call this Worker has open")
		}
	}
	if !s.replay.admit(src, sc.nonce) {
		return proto.NewError(proto.CodeCallerProofReplayed, "this proof of the calling Worker was accepted before")
	}
	return nil
}

// hubsOwnRequest reports whether a request of op with the origin o, which
// names the receiving Worker as its source, is a request the Hub makes on its
// own (caller class K9; finding 1 of the caller inventory): no calling
// session, and an operation the inventory accepts from the Hub and not as a
// call of the Worker itself. It is not a call of this Worker and carries no
// proof.
func hubsOwnRequest(op string, o proto.Origin) bool {
	row, ok := ops.LookupCallers(op)
	return ok && o.Kind == proto.OriginWorker && o.SourceSession == "" &&
		slices.Contains(row.Classes, ops.CallerHub) && !slices.Contains(row.Classes, ops.CallerWorkerSelf)
}

// mapPeer returns the entry of the Worker workerID in the peers of m, or nil.
func mapPeer(m *policymap.Map, workerID string) *policymap.Peer {
	for i := range m.Peers {
		if m.Peers[i].WorkerID == workerID {
			return &m.Peers[i]
		}
	}
	return nil
}

// replayWindow holds the nonces of the caller proofs this Worker accepted
// (design 3.5, step 5), per calling Worker, for [proto.CallReplayWindow] of
// its own running time (the monotonic clock). It is in memory only and empty
// after a restart, and holds at most [proto.CallReplayEntries] nonces: when it
// is full the oldest is dropped. The zero value is not usable; see
// [newReplayWindow].
type replayWindow struct {
	mu     sync.Mutex
	now    func() time.Time
	window time.Duration
	max    int
	seen   map[replayKey]struct{}
	// order holds the nonces in the order they were accepted, from head on.
	order []replayEntry
	head  int
}

type replayKey struct {
	caller string
	nonce  [proto.CallProofNonceLen]byte
}

type replayEntry struct {
	key replayKey
	at  time.Time
}

func newReplayWindow() *replayWindow {
	return &replayWindow{now: time.Now, window: proto.CallReplayWindow, max: proto.CallReplayEntries,
		seen: map[replayKey]struct{}{}}
}

// admit reports whether the nonce of a proof of the calling Worker caller is
// not in the window, and adds it when it is not.
func (w *replayWindow) admit(caller string, nonce []byte) bool {
	k := replayKey{caller: caller}
	copy(k.nonce[:], nonce)
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.now()
	for w.head < len(w.order) && now.Sub(w.order[w.head].at) >= w.window {
		w.dropOldest()
	}
	if _, ok := w.seen[k]; ok {
		return false
	}
	if len(w.seen) >= w.max {
		w.dropOldest()
	}
	w.seen[k] = struct{}{}
	w.order = append(w.order, replayEntry{key: k, at: now})
	if w.head > len(w.order)/2 {
		n := copy(w.order, w.order[w.head:])
		clear(w.order[n:])
		w.order, w.head = w.order[:n], 0
	}
	return true
}

// dropOldest removes the oldest nonce; the caller holds w.mu.
func (w *replayWindow) dropOldest() {
	delete(w.seen, w.order[w.head].key)
	w.order[w.head] = replayEntry{}
	w.head++
}
