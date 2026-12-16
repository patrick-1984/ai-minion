package workers

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode"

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
// (signs_calls), from the features of that peer's connection the registry
// admitted last; a connection that changes it marks every Worker for a new
// map when the registry admits it (policy_push.go).

// Unsigned Worker calls are refused (epic E5/2, change map item H32): a
// Worker's call of an operation that can reach a Worker is served only when
// it carries the caller's proof; otherwise the Hub relays nothing and answers
// caller_proof_required, so that the calling Worker is updated. Calls the Hub
// answers itself are not affected.

// proofRequired reports whether a Worker's call of op must carry the caller's
// proof: the operation can reach a Worker (the caller inventory does not say
// that the Hub always answers it, and it is not an envelope whose inner
// operation decides).
func proofRequired(op string) bool {
	r, ok := ops.LookupCallers(op)
	return ok && !r.HubAnswers && r.Target != ops.TargetFromInner
}

// errCallerProofRequired is the answer to an unsigned Worker call that
// [proofRequired] names.
func errCallerProofRequired() error {
	return proto.NewError(proto.CodeCallerProofRequired, "this call carries no signature of the calling Worker; update the calling Worker")
}

// proofGate returns the refusal of a Worker's call of op whose proof p is
// missing (caller_proof_required) or cannot be read (caller_proof_invalid:
// another version, a nonce or signature of the wrong form), nil when op needs
// no proof or p is well formed. The Hub checks the form only, on every lane
// and before any target, so that an older or thin target, which gets no
// proof, never gets a call whose proof is not one; the signature is the
// target's check.
func proofGate(op string, p *proto.CallerProof) error {
	if !proofRequired(op) {
		return nil
	}
	if p == nil {
		return errCallerProofRequired()
	}
	if _, _, err := p.Decode(); err != nil {
		return err
	}
	return nil
}

// proofRefusalDetail is the audit detail of a write the Hub refused at
// [proofGate].
func proofRefusalDetail(err error) string {
	return "reason=" + string(proto.CodeOf(err))
}

// rawTarget returns the target of the raw arguments of a call for an audit
// row: worker_id:session_name of a target object, the text of a target given
// as text, "" for none. It resolves nothing.
func rawTarget(raw json.RawMessage) string {
	var a struct {
		Target json.RawMessage `json:"target"`
	}
	if json.Unmarshal(raw, &a) != nil || len(a.Target) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(a.Target, &text) == nil {
		if len(text) > 256 || strings.ContainsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }) {
			return ""
		}
		return text
	}
	var t ops.Target
	if json.Unmarshal(a.Target, &t) == nil && t.WorkerID != "" {
		return t.WorkerID + ":" + t.SessionName
	}
	return ""
}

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
// origin of an API key cannot name it, so the relayed proof does. The request
// is encoded here, with the caller's argument bytes exactly as the call frame
// carried them (proto.RelayedCallerProof.AppendJSON): the frame codec would
// re-encode them, and a caller that signed bytes the Go encoder writes
// differently (space, member escapes) would not verify. A proof or arguments
// that cannot be relayed are refused (caller_proof_invalid, frame_too_large),
// and nothing is sent.
func (r *callerRelay) signed(f OpRequest) (proto.EncodedFrame, error) {
	proof, err := r.proof.Relay(r.args)
	if err != nil {
		return nil, err
	}
	if f.Origin.Kind == proto.OriginAPIKey {
		proof.SourceSession = r.session
	}
	hub, err := hubArgs(f.Op, f.Args)
	if err != nil {
		return nil, err
	}
	f.Args, f.Caller, f.HubArgs = nil, nil, hub
	body, err := json.Marshal(f)
	if err != nil || len(body) < 2 || body[len(body)-1] != '}' {
		return nil, proto.NewError(proto.CodeInternal, "the request cannot be encoded")
	}
	out := append(body[:len(body)-1:len(body)-1], `,"caller":`...)
	if out, err = proof.AppendJSON(out); err != nil {
		return nil, err
	}
	out = append(out, '}')
	if len(out) > proto.StreamFrameLimit {
		return nil, proto.NewError(proto.CodeFrameTooLarge, "the request with the caller's arguments is larger than a frame")
	}
	return proto.EncodedFrame(out), nil
}

// ownEnd returns the admission res of a file transfer with the proof of the
// call r and the bytes of its arguments (caller), for the caller's end of the
// transfer, which checks it as its own call (design 3.5, two ends). Any
// other result, and a call without a proof (r nil), is returned as it is.
func (r *callerRelay) ownEnd(res any) (any, error) {
	adm, ok := res.(ops.FileTransferResult)
	if !ok || r == nil {
		return res, nil
	}
	p, err := r.proof.Relay(r.args)
	if err != nil {
		return nil, err
	}
	adm.Caller = &p
	return adm, nil
}

// resultJSON returns the JSON of the result res of a call. A file-transfer
// admission that carries a caller proof (ownEnd) is encoded with the bytes of
// the caller's arguments exactly as they are (proto.RelayedCallerProof.
// AppendJSON): json.Marshal would compact them and escape <, > and &, and the
// caller's end would not verify bytes other than the ones it signed. Any other
// result is json.Marshal's.
func resultJSON(res any) ([]byte, error) {
	adm, ok := res.(ops.FileTransferResult)
	if !ok || adm.Caller == nil {
		return json.Marshal(res)
	}
	proof := *adm.Caller
	adm.Caller = nil
	body, err := json.Marshal(adm)
	if err != nil || len(body) < 2 || body[len(body)-1] != '}' {
		return nil, proto.NewError(proto.CodeInternal, "the result cannot be encoded")
	}
	out := body[: len(body)-1 : len(body)-1]
	if len(body) > 2 {
		out = append(out, ',')
	}
	out = append(out, `"caller":`...)
	if out, err = proof.AppendJSON(out); err != nil {
		return nil, err
	}
	return append(out, '}'), nil
}

// opResultFrame returns the op.result frame with the result JSON b (from
// resultJSON), so that the frame codec writes b byte for byte.
func opResultFrame(b []byte) proto.EncodedFrame {
	head, _ := json.Marshal(proto.TypeOpResult)
	out := make([]byte, 0, len(b)+len(head)+20)
	out = append(out, `{"type":`...)
	out = append(out, head...)
	out = append(out, `,"result":`...)
	out = append(out, b...)
	return proto.EncodedFrame(append(out, '}'))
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

// admitSigns records whether the connection of the approved Worker workerID
// that the registry admits now signs its calls. It runs under the registry's
// lock, so the record follows the order in which the registry admits the
// connections of a Worker: it is the value of the connection the registry
// holds, never of a handshake that was not admitted. It returns the mark of
// every Worker for a new access map, which lists the Worker with the new
// signs_calls, when the value changed or an earlier mark failed; nil
// otherwise. The mark is made outside the registry's lock. A mark that fails
// is made by the next admitted connection of any Worker.
func (p *policyPush) admitSigns(workerID string, signs bool) (mark func(context.Context) error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.signs[workerID] == signs && !p.signsRemark {
		return nil
	}
	p.setSigns(workerID, signs)
	return func(ctx context.Context) error {
		p.mu.Lock()
		gen := p.signsRemarkGen
		p.mu.Unlock()
		if err := p.st.MarkPolicy(ctx, true); err != nil {
			p.mu.Lock()
			p.signsRemark = true
			p.signsRemarkGen++
			p.mu.Unlock()
			return err
		}
		p.mu.Lock()
		if p.signsRemarkGen == gen {
			// No mark failed since this one began: it covers every value
			// recorded before.
			p.signsRemark = false
		}
		p.mu.Unlock()
		return nil
	}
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
