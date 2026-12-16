package proto

// The caller proof of a Worker call (epic E5).
//
// A Worker that signs its calls ([FeatureCallSign], on a connection whose
// welcome states call_sign_v1) signs every call that can reach a Worker, also
// a call to itself, with its identity key and the signature purpose
// call-proof (identity.PurposeCallProof). The proof binds the sender, the
// target, the operation, the calling session and the exact bytes of the
// arguments ([CallProofData]). A call the Hub always answers itself carries
// no proof.
//
// The call frame of the caller carries the member caller ([CallerProof]).
// The Hub relays a signed call to a target that announced [FeatureCallSign]
// with the member caller of the request ([RelayedCallerProof]): the proof and
// the bytes of the caller's arguments, both unchanged. The members of the
// arguments that are the Hub's own (ops.HubOwnedMembers) travel beside it in
// the member hub_args, and the request has no member args. The target takes
// every other member from the caller's bytes only, verifies the signature
// with the caller's key from its access map, and keeps the nonces it accepted
// in memory for [CallReplayWindow].
//
// A proof says: this call, with these arguments, for this target, was made by
// the holder of that Worker's key. It does not say that a call is delivered
// only once after the replay window or a restart of the target, and it says
// nothing about the members the Hub owns.

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"
)

const (
	// CallProofV1 is the one version of a caller proof (its member v).
	CallProofV1 = 1
	// CallProofNonceLen is the length of the nonce of a proof: random bytes,
	// new for every attempt, also for the retry of a write.
	CallProofNonceLen = 16
	// MaxCallArgsBytes bounds the arguments of a signed call: the frame
	// limit. The caller's frame and the request the Hub relays carry the
	// arguments as the same raw JSON, so a signed call fits where the
	// unsigned call fits, less the bytes of the proof; the frame codec
	// refuses a larger frame before anything is sent.
	MaxCallArgsBytes = StreamFrameLimit
	// CallReplayWindow is how long a target keeps the nonce of a proof it
	// accepted, measured by its own running time. The window lives in memory
	// only and is empty after a restart.
	CallReplayWindow = 10 * time.Minute
	// CallReplayEntries bounds the nonces a target keeps in its replay
	// window; when it is full, the oldest is dropped.
	CallReplayEntries = 100_000

	// callProofSigLen is the length of an Ed25519 signature.
	callProofSigLen = 64
	// maxCallProofField is the longest value a length prefix of the signed
	// data can carry.
	maxCallProofField = 1<<16 - 1
)

// CallProofData returns the data a caller proof signs, 32 bytes:
//
//	SHA-256( lp(caller_worker_id) lp(target_worker_id) lp(op) lp(source_session)
//	         SHA-256(args) nonce )
//
// where lp(x) is the length of x as 2 bytes big endian, then x.
// callerWorkerID is the Worker that makes the call; targetWorkerID the Worker
// the call addresses (target.worker_id or worker_id of the arguments, the
// caller's own id when the operation names no Worker); op the wire name of
// the operation; sourceSession the calling session as the caller names it,
// empty when it names none; args the exact bytes of the arguments in the call
// frame ([CallArgsBytes]); nonce the nonce of the attempt. The signature is
// Ed25519 over these bytes with the purpose call-proof.
//
// An empty caller, target or operation, a value longer than a length prefix
// can carry, empty arguments and a nonce of another length are
// invalid_argument; arguments above MaxCallArgsBytes are frame_too_large.
func CallProofData(callerWorkerID, targetWorkerID, op, sourceSession string, args, nonce []byte) ([]byte, error) {
	if callerWorkerID == "" || targetWorkerID == "" || op == "" {
		return nil, NewError(CodeInvalidArgument, "call proof: the caller, the target and the operation are required")
	}
	fields := []string{callerWorkerID, targetWorkerID, op, sourceSession}
	for _, v := range fields {
		if len(v) > maxCallProofField {
			return nil, NewError(CodeInvalidArgument, "call proof: a value is longer than its length prefix can carry")
		}
	}
	if len(args) == 0 {
		return nil, NewError(CodeInvalidArgument, "call proof: the arguments are empty")
	}
	if len(args) > MaxCallArgsBytes {
		return nil, NewError(CodeFrameTooLarge, fmt.Sprintf("call proof: the arguments are larger than %d bytes", MaxCallArgsBytes))
	}
	if len(nonce) != CallProofNonceLen {
		return nil, NewError(CodeInvalidArgument, fmt.Sprintf("call proof: the nonce is not %d bytes", CallProofNonceLen))
	}
	h := sha256.New()
	for _, v := range fields {
		var n [2]byte
		binary.BigEndian.PutUint16(n[:], uint16(len(v)))
		h.Write(n[:])
		h.Write([]byte(v))
	}
	sum := sha256.Sum256(args)
	h.Write(sum[:])
	h.Write(nonce)
	return h.Sum(nil), nil
}

// CallArgsBytes returns the arguments of a call in the form the frame codec
// writes them into the call frame (WriteFrame encodes a json.RawMessage
// compact, with <, >, &, U+2028 and U+2029 escaped). These are the bytes a
// caller signs: the Hub relays the bytes of the call frame unchanged, so the
// target digests exactly what was signed. The form does not change when it
// is encoded again. Anything other than one JSON object, and bytes that are
// not valid UTF-8 (the frame codec refuses them), is invalid_argument.
func CallArgsBytes(args json.RawMessage) ([]byte, error) {
	b, err := json.Marshal(args)
	if err != nil || len(b) == 0 || b[0] != '{' || !utf8.Valid(b) {
		return nil, NewError(CodeInvalidArgument, "call proof: the arguments are not a JSON object")
	}
	return b, nil
}

// CallerProof is the member caller of a Worker's call frame: the proof of
// this attempt. Nonce and Sig are base64url without padding.
type CallerProof struct {
	V     int    `json:"v"`
	Nonce string `json:"nonce"`
	Sig   string `json:"sig"`
}

// NewCallerProof returns the member of a nonce and a signature. It refuses
// what Decode refuses.
func NewCallerProof(nonce, sig []byte) (CallerProof, error) {
	p := CallerProof{V: CallProofV1, Nonce: policyB64.EncodeToString(nonce), Sig: policyB64.EncodeToString(sig)}
	if _, _, err := p.Decode(); err != nil {
		return CallerProof{}, err
	}
	return p, nil
}

// Decode returns the nonce and the signature. Another version, a nonce that
// is not CallProofNonceLen bytes, a signature that is not 64 bytes and a
// value that is not canonical base64url are caller_proof_invalid. It says
// nothing about the signature itself.
func (p CallerProof) Decode() (nonce, sig []byte, err error) {
	if p.V != CallProofV1 {
		return nil, nil, NewError(CodeCallerProofInvalid, "caller proof: unknown version")
	}
	if nonce, err = decodePolicyB64(p.Nonce); err != nil || len(nonce) != CallProofNonceLen {
		return nil, nil, NewError(CodeCallerProofInvalid, "caller proof: the nonce is not a base64url value of 16 bytes")
	}
	if sig, err = decodePolicyB64(p.Sig); err != nil || len(sig) != callProofSigLen {
		return nil, nil, NewError(CodeCallerProofInvalid, "caller proof: the signature is not a base64url Ed25519 signature")
	}
	return nonce, sig, nil
}

// Relay returns the member caller of the request the Hub relays to a target:
// this proof unchanged, with args, the bytes of the arguments of the call
// frame unchanged. It refuses what RelayedCallerProof.Decode refuses.
func (p CallerProof) Relay(args []byte) (RelayedCallerProof, error) {
	r := RelayedCallerProof{V: p.V, Nonce: p.Nonce, Sig: p.Sig, Args: json.RawMessage(bytes.Clone(args))}
	if _, _, _, err := r.Decode(); err != nil {
		return RelayedCallerProof{}, err
	}
	return r, nil
}

// RelayedCallerProof is the member caller of the request the Hub relays to a
// target that announced [FeatureCallSign]: the caller's proof, and in Args the
// bytes of the arguments of the caller's call frame, as the same raw JSON
// ([CallArgsBytes]: the frame codec writes them unchanged). The target decodes exactly these bytes into the argument type of
// the operation; the request carries the Hub's own members in hub_args and
// has no member args. SourceSession is the calling session of the call frame,
// which the proof signs, on a request whose origin cannot name it (an API key
// bound to the calling Worker; proto.Origin names a session only for a
// Worker origin); it attributes and authorizes nothing.
type RelayedCallerProof struct {
	V             int             `json:"v"`
	Nonce         string          `json:"nonce"`
	Sig           string          `json:"sig"`
	Args          json.RawMessage `json:"args"`
	SourceSession string          `json:"source_session,omitempty"`
}

// AppendJSON appends r as one JSON object to dst, with the bytes of Args
// exactly as they are: json.Marshal would compact them and escape <, > and &,
// so a caller that signed other valid JSON bytes than the Go encoder writes
// would not verify at the target. A frame that carries the result is written
// with [EncodedFrame]. It refuses what Decode refuses.
func (r RelayedCallerProof) AppendJSON(dst []byte) ([]byte, error) {
	if _, _, _, err := r.Decode(); err != nil {
		return nil, err
	}
	head, err := json.Marshal(struct {
		V     int    `json:"v"`
		Nonce string `json:"nonce"`
		Sig   string `json:"sig"`
	}{r.V, r.Nonce, r.Sig})
	if err != nil {
		return nil, NewError(CodeInternal, "caller proof: the proof cannot be encoded")
	}
	dst = append(dst, head[:len(head)-1]...)
	dst = append(dst, `,"args":`...)
	dst = append(dst, r.Args...)
	if r.SourceSession != "" {
		ss, err := json.Marshal(r.SourceSession)
		if err != nil {
			return nil, NewError(CodeInternal, "caller proof: the source session cannot be encoded")
		}
		dst = append(dst, `,"source_session":`...)
		dst = append(dst, ss...)
	}
	return append(dst, '}'), nil
}

// Decode returns the nonce, the signature and the bytes of the caller's
// arguments. It refuses what CallerProof.Decode refuses, and arguments that
// are not one JSON object of valid UTF-8 (caller_proof_invalid) or larger
// than MaxCallArgsBytes (frame_too_large).
func (r RelayedCallerProof) Decode() (nonce, sig, args []byte, err error) {
	if nonce, sig, err = (CallerProof{V: r.V, Nonce: r.Nonce, Sig: r.Sig}).Decode(); err != nil {
		return nil, nil, nil, err
	}
	if len(r.Args) > MaxCallArgsBytes {
		return nil, nil, nil, NewError(CodeFrameTooLarge, fmt.Sprintf("caller proof: the arguments are larger than %d bytes", MaxCallArgsBytes))
	}
	if len(r.Args) == 0 || r.Args[0] != '{' || !utf8.Valid(r.Args) || !json.Valid(r.Args) {
		return nil, nil, nil, NewError(CodeCallerProofInvalid, "caller proof: the arguments are not a JSON object")
	}
	return nonce, sig, bytes.Clone(r.Args), nil
}
