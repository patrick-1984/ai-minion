package workers

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Signed Worker calls on the Hub (epic E5, change map items H20 and H31).
//
// The welcome states call_sign_v1 to a Worker that announced
// proto.FeatureCallSign; such a Worker signs every call that can reach a
// Worker (proto.CallerProof) and resolves a target given as text first, with
// target_resolve, which the call server answers itself (callserver.go). The
// Hub authenticates and decides a signed call as any other and does not check
// the proof. It relays the proof of the attempt it serves to a target whose
// connection announced the feature: the request carries the proof and the
// bytes of the caller's arguments unchanged (caller), the members of the
// arguments that are the Hub's own (ops.HubOwnedMembers) as the Hub set them
// (hub_args), and no args. A target that did not announce the feature, and a
// call without a proof, get the request as before. A call the Hub answers
// itself uses no proof.
//
// The access map of every Worker says of each peer whether it signs its calls
// (signs_calls), from the features of that peer's latest connection; a
// connection that changes it marks every Worker for a new map before the
// Worker is welcomed (policy_push.go).

// callerRelay is the proof of a signed call and the bytes of the caller's
// arguments it signs, as the call frame carried them, with the calling
// session the call frame named.
type callerRelay struct {
	proof   proto.CallerProof
	args    []byte
	session string
}

// newCallerRelay returns the relay of the proof p over the argument bytes
// args of a call from the calling session session, nil for a call without a
// proof.
func newCallerRelay(p *proto.CallerProof, args []byte, session string) *callerRelay {
	if p == nil {
		return nil
	}
	return &callerRelay{proof: *p, args: args, session: session}
}

// signed returns the request f as a target that verifies callers gets it: the
// caller's proof with the bytes of its arguments, the Hub-owned members of f's
// arguments in hub_args, and no args. The proof signs the calling session; an
// origin of an API key cannot name it, so the relayed proof does. A proof or
// arguments that cannot be relayed are refused (caller_proof_invalid,
// frame_too_large), and nothing is sent.
func (r *callerRelay) signed(f OpRequest) (OpRequest, error) {
	proof, err := r.proof.Relay(r.args)
	if err != nil {
		return OpRequest{}, err
	}
	if f.Origin.Kind == proto.OriginAPIKey {
		proof.SourceSession = r.session
	}
	hub, err := hubArgs(f.Op, f.Args)
	if err != nil {
		return OpRequest{}, err
	}
	f.Args, f.Caller, f.HubArgs = nil, &proof, hub
	return f, nil
}

// hubArgs returns the members of the arguments args of op that are the Hub's
// own (ops.HubOwnedMembers), with the values the Hub set, as one JSON object;
// a member the arguments leave out is left out, and the target takes its
// default.
func hubArgs(op string, args json.RawMessage) (json.RawMessage, error) {
	members := map[string]json.RawMessage{}
	if names := ops.HubOwnedMembers(op); len(names) > 0 {
		var all map[string]json.RawMessage
		if err := json.Unmarshal(args, &all); err != nil {
			return nil, proto.NewError(proto.CodeInternal, "the arguments of the request cannot be read")
		}
		for _, m := range names {
			if v, ok := all[m]; ok {
				members[m] = v
			}
		}
	}
	b, err := json.Marshal(members)
	if err != nil {
		return nil, proto.NewError(proto.CodeInternal, "the Hub members of the request cannot be encoded")
	}
	return b, nil
}

// callSigns reports whether the Hub relays signed calls of a connection
// whose hello announced features: it states call_sign_v1 in its welcome.
func callSigns(features []string) bool {
	return slices.Contains(features, proto.FeatureCallSign)
}

// callerSigns records whether the connection of the approved Worker workerID
// in its handshake signs its calls. When that changes the recorded value,
// every Worker is marked for a new access map, which lists the Worker with
// the new signs_calls; a mark that fails restores the record and is returned.
//
// The handshake settles the record with admit, as the registry admits the
// connection (in the order of the registry, under its lock; the mark admit
// returns, if any, is made after), or with undo, when it is not admitted: the connection before, if there is
// one, stays in place. Only the latest handshake of the Worker settles the
// value; it is then the value of the last admitted connection. A handshake
// that a later one replaced settles nothing, except that its admit publishes
// its value when no later handshake is still open. A mark that fails while
// settling is retried a few times and else made by the next handshake of any
// Worker, so that no map keeps a value that was taken back.
func (p *policyPush) callerSigns(ctx context.Context, workerID string, signs bool) (admit func() (mark func()), undo func(), err error) {
	p.mu.Lock()
	p.signsSeq++
	tok := p.signsSeq
	p.signsOwner[workerID] = tok
	was := p.signs[workerID]
	mark := was != signs || p.signsRemark
	p.setSigns(workerID, signs)
	p.mu.Unlock()
	if mark {
		if err := p.st.MarkPolicy(ctx, true); err != nil {
			p.mu.Lock()
			if p.signsOwner[workerID] == tok {
				delete(p.signsOwner, workerID)
				p.setSigns(workerID, p.signsAdmitted[workerID])
			}
			p.signsRemark = true
			p.mu.Unlock()
			return nil, nil, err
		}
		p.mu.Lock()
		p.signsRemark = false
		p.mu.Unlock()
	}
	// settle publishes value when this handshake, or none later that is still
	// open, owns the record; it returns the mark that the change needs, nil
	// for none.
	settle := func(admitted bool) func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if o, open := p.signsOwner[workerID]; open && o != tok {
			if admitted {
				p.signsAdmitted[workerID] = signs
			}
			return nil
		}
		delete(p.signsOwner, workerID)
		value := p.signsAdmitted[workerID]
		if admitted {
			value = signs
			p.signsAdmitted[workerID] = signs
		}
		if p.signs[workerID] == value {
			return nil
		}
		p.setSigns(workerID, value)
		return func() { p.markSettled(ctx, workerID) }
	}
	undo = func() {
		if mark := settle(false); mark != nil {
			mark()
		}
	}
	return func() func() { return settle(true) }, undo, nil
}

// markSettled marks every Worker for a new access map after the record of
// workerID was settled to another value. A mark that fails is retried a few
// times; if it still fails, the next handshake of any Worker marks.
func (p *policyPush) markSettled(ctx context.Context, workerID string) {
	ctx = context.WithoutCancel(ctx)
	var err error
	for i := range 3 {
		if i > 0 {
			time.Sleep(p.debounce)
		}
		if err = p.st.MarkPolicy(ctx, true); err == nil {
			return
		}
	}
	p.mu.Lock()
	p.signsRemark = true
	p.mu.Unlock()
	p.log.Warn("workers: cannot mark the access maps after a change of signs_calls; the next connection marks them", "worker_id", workerID, "error", err.Error())
}

// setSigns records signs for workerID; the caller holds p.mu.
func (p *policyPush) setSigns(workerID string, signs bool) {
	if signs {
		p.signs[workerID] = true
	} else {
		delete(p.signs, workerID)
	}
}

// signsCalls reports whether the latest connection of the Worker workerID
// signs its calls: signs_calls of its entry in the access maps.
func (p *policyPush) signsCalls(workerID string) bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.signs[workerID]
}
