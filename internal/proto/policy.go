package proto

// The access map of a Worker (epic E4): the frames that carry it, the member
// of the welcome that states the enforcement model, and the bounds of the map.
// The map document, its signature (purpose policy-map) and the decision a
// Worker makes by it are in internal/policymap.
//
// The Hub sends an approved Worker in map enforcement its map as the first
// frame of an op stream it opens (TypePolicyMap); the Worker answers with
// TypePolicyAck. A Worker that did not announce [FeaturePolicyMap] never gets
// either frame.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
)

const (
	// TypePolicyMap is the first frame of an op stream that the Hub opens to
	// hand an approved Worker in map enforcement its access map
	// ([PolicyMapFrame]). It is a frame of the pinned Hub connection, not an
	// op of the catalog.
	TypePolicyMap = "policy.map"
	// TypePolicyAck is the Worker's answer to a policy.map it applied
	// ([PolicyAck]).
	TypePolicyAck = "policy.ack"

	// EnforcementMap is the one value of the welcome member enforcement: the
	// Worker decides the Hub's requests by its access map. An absent member
	// means the legacy model; any other value ends the connection (see
	// [ParseEnforcement]).
	EnforcementMap = "map"
)

// Bounds of an access map.
const (
	// MaxPolicyMapBytes bounds the encoded map document. Its base64url form
	// with the rest of the policy.map frame stays below StreamFrameLimit.
	MaxPolicyMapBytes = 512 << 10
	// MaxPolicyMapSerial is the largest serial of a map and of its
	// acknowledgement: the Hub's policy revision is a SQLite integer.
	MaxPolicyMapSerial = uint64(math.MaxInt64)
	// MaxPolicyCertSerial is the largest serial of a Hub certificate (2^63-1,
	// identity.MaxHubCertSerial).
	MaxPolicyCertSerial = uint64(math.MaxInt64)
	// MaxPolicyLabelLen bounds, in bytes, a name in the map (of a peer, a
	// user or a key). Names are labels for the views; no decision reads them.
	MaxPolicyLabelLen = 255
	// policySigLen is the length of an Ed25519 signature.
	policySigLen = 64
)

// policyB64 is base64url without padding, strict, as every binary member of a
// frame (identity.EncodeB64, which this package cannot import).
var policyB64 = base64.RawURLEncoding.Strict()

// PolicyMapFrame is the policy.map frame. Map is the encoded map document
// and Sig the Ed25519 signature of the Hub's operational key over it (purpose
// policy-map, internal/policymap), both base64url without padding.
// CertSerial is the serial of the certificate of that operational key: the
// one the Worker verified in the handshake of this connection.
type PolicyMapFrame struct {
	Type       string `json:"type"`
	Map        string `json:"map"`
	Sig        string `json:"sig"`
	CertSerial uint64 `json:"cert_serial"`
}

// NewPolicyMapFrame returns the frame of an encoded map, its signature and
// the serial of the signing certificate. It refuses what Validate refuses.
func NewPolicyMapFrame(doc, sig []byte, certSerial uint64) (PolicyMapFrame, error) {
	f := PolicyMapFrame{Type: TypePolicyMap, Map: policyB64.EncodeToString(doc), Sig: policyB64.EncodeToString(sig), CertSerial: certSerial}
	if err := f.Validate(); err != nil {
		return PolicyMapFrame{}, err
	}
	return f, nil
}

// Validate checks the type, the bounds and the encodings of the frame. It
// says nothing about the signature or the document.
func (f PolicyMapFrame) Validate() error {
	_, _, err := f.Decode()
	return err
}

// Decode returns the bytes of the map document and of the signature. A frame
// of another type, a map that is empty or larger than MaxPolicyMapBytes, a
// signature that is not 64 bytes, a value that is not canonical base64url and
// a certificate serial outside 1..MaxPolicyCertSerial are refused.
func (f PolicyMapFrame) Decode() (doc, sig []byte, err error) {
	if f.Type != TypePolicyMap {
		return nil, nil, NewError(CodeInvalidArgument, "not a policy.map frame")
	}
	if f.CertSerial == 0 || f.CertSerial > MaxPolicyCertSerial {
		return nil, nil, NewError(CodeInvalidArgument, "policy.map: the certificate serial is out of range")
	}
	if len(f.Map) > policyB64.EncodedLen(MaxPolicyMapBytes) {
		return nil, nil, NewError(CodeFrameTooLarge, fmt.Sprintf("policy.map: the map is larger than %d bytes", MaxPolicyMapBytes))
	}
	if doc, err = decodePolicyB64(f.Map); err != nil || len(doc) == 0 {
		return nil, nil, NewError(CodeInvalidArgument, "policy.map: the map is not a base64url value")
	}
	if sig, err = decodePolicyB64(f.Sig); err != nil || len(sig) != policySigLen {
		return nil, nil, NewError(CodeInvalidArgument, "policy.map: the signature is not a base64url Ed25519 signature")
	}
	return doc, sig, nil
}

// decodePolicyB64 decodes canonical base64url without padding: the value must
// encode back to exactly s (no CR or LF, no padding, no other alphabet).
func decodePolicyB64(s string) ([]byte, error) {
	b, err := policyB64.DecodeString(s)
	if err != nil || policyB64.EncodeToString(b) != s {
		return nil, NewError(CodeInvalidArgument, "invalid base64url value")
	}
	return b, nil
}

// PolicyAck is the policy.ack frame: the serial of the map the Worker applied.
// The Hub routes work to a Worker in map enforcement only after it
// acknowledged a current map.
type PolicyAck struct {
	Type   string `json:"type"`
	Serial uint64 `json:"serial"`
}

// Validate checks the type and the serial (1..MaxPolicyMapSerial).
func (a PolicyAck) Validate() error {
	if a.Type != TypePolicyAck || a.Serial == 0 || a.Serial > MaxPolicyMapSerial {
		return NewError(CodeInvalidArgument, "invalid policy.ack")
	}
	return nil
}

// ParseEnforcement reads the member enforcement of a welcome as it arrived
// (raw: its JSON value, empty when the member is absent). An absent member (an
// older Hub) is the legacy model, the string EnforcementMap is map
// enforcement. Any other value, the empty string and null included, is
// proto_incompatible with a message that names it: the Worker then ends the
// connection and takes no work. It is never treated as legacy.
func ParseEnforcement(raw json.RawMessage) (mapEnforcement bool, err error) {
	if len(raw) == 0 {
		return false, nil
	}
	var v string
	if json.Unmarshal(raw, &v) != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		v = string(raw)
	} else if v == EnforcementMap {
		return true, nil
	}
	return false, NewError(CodeProtoIncompatible, fmt.Sprintf(
		"the Hub states the enforcement model %q, which this Worker cannot apply; update this Worker", SafeText(v, 64)))
}
