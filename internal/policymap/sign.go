package policymap

import (
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Sign signs an encoded map with the Hub's operational key: an Ed25519
// signature with the purpose policy-map over the SHA-256 digest of the bytes,
// that is over "minion/v1/policy-map" 0x00 SHA-256(doc).
func Sign(op *identity.Key, doc []byte) ([]byte, error) {
	if op == nil {
		return nil, errors.New("policymap: no operational key")
	}
	d := sha256.Sum256(doc)
	return op.Sign(identity.PurposePolicyMap, d[:])
}

// Verify checks the signature of an encoded map against the operational key
// opPub. A signature for another purpose, by another key or over other bytes
// does not verify (identity.ErrUnauthenticated).
func Verify(opPub ed25519.PublicKey, doc, sig []byte) error {
	d := sha256.Sum256(doc)
	if err := identity.Verify(opPub, identity.PurposePolicyMap, d[:], sig); err != nil {
		return fmt.Errorf("policymap: the map signature does not verify: %w", err)
	}
	return nil
}

// Seal encodes m once, signs those bytes with the operational key op and
// returns the policy.map frame with the serial of op's certificate.
func Seal(op *identity.Key, certSerial uint64, m Map) (proto.PolicyMapFrame, error) {
	doc, err := Encode(m)
	if err != nil {
		return proto.PolicyMapFrame{}, err
	}
	sig, err := Sign(op, doc)
	if err != nil {
		return proto.PolicyMapFrame{}, err
	}
	return proto.NewPolicyMapFrame(doc, sig, certSerial)
}

// Open checks a policy.map frame with the operational key of the
// connection's certificate and only then reads the map: nothing of the map is
// decoded before its signature verified. It checks neither the receiver's id
// nor the serial against a map held before; the Worker does.
func Open(opPub ed25519.PublicKey, f proto.PolicyMapFrame) (Map, error) {
	doc, sig, err := f.Decode()
	if err != nil {
		return Map{}, err
	}
	if err := Verify(opPub, doc, sig); err != nil {
		return Map{}, err
	}
	return Decode(doc)
}
