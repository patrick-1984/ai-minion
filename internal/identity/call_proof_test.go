package identity

import (
	"bytes"
	"errors"
	"testing"
)

// The first vector of internal/proto/testdata/call_proof_vectors.json, made
// independently with Python: the signed data of a pipe_send call and its
// signature by the key of seed 0x00..0x1f with the purpose call-proof.
const (
	callProofVectorData = "IAhdddxUpysOfCMFhThBxFDlRoESqiQfr7uvQabFFAE"
	callProofVectorSig  = "4cnUhGONcjkpayAaV8426yT9KGyzot9JzLQqiT4Eqs7pNXAF-CIptUZY8fmcwBFK7YrBoYedzTDN5REIDniYAQ"
)

// TestCallProofVectorsPurpose: a Worker's identity key signs the data of a
// caller proof with the purpose call-proof as the vector says, and a
// signature for another purpose, the Worker's handshake purpose among them,
// never verifies as a caller proof, nor a caller proof as anything else.
func TestCallProofVectorsPurpose(t *testing.T) {
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = byte(i)
	}
	k, err := KeyFromSeed(seed)
	if err != nil {
		t.Fatal(err)
	}
	data, err := DecodeB64(callProofVectorData)
	if err != nil {
		t.Fatal(err)
	}
	want, err := DecodeB64(callProofVectorSig)
	if err != nil {
		t.Fatal(err)
	}
	if PurposeCallProof != "call-proof" || !PurposeCallProof.Valid() {
		t.Fatalf("purpose = %q", PurposeCallProof)
	}
	msg, _ := SignedMessage(PurposeCallProof, data)
	if !bytes.Equal(msg, append([]byte("minion/v1/call-proof\x00"), data...)) {
		t.Fatalf("signed message = %q", msg)
	}
	sig, err := k.Sign(PurposeCallProof, data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sig, want) {
		t.Fatalf("signature = %s", EncodeB64(sig))
	}
	if err := Verify(k.Public(), PurposeCallProof, data, sig); err != nil {
		t.Fatal(err)
	}
	for _, p := range allPurposes {
		if p == PurposeCallProof {
			continue
		}
		other, err := k.Sign(p, data)
		if err != nil {
			t.Fatal(err)
		}
		if err := Verify(k.Public(), PurposeCallProof, data, other); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("a signature for %s verified as a caller proof: %v", p, err)
		}
		if err := Verify(k.Public(), p, data, sig); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("a caller proof verified for %s: %v", p, err)
		}
	}
}
