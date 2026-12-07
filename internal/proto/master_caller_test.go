package proto

import (
	"bytes"
	"strings"
	"testing"
)

// TestCallRelayMasterEnvelope: the strict envelope of the master lane takes
// the caller proof of a signed call (epic E5) beside its arguments, whose
// bytes it keeps as they came, and still refuses an unknown member, also
// inside the proof.
func TestCallRelayMasterEnvelope(t *testing.T) {
	sig := strings.Repeat("A", 86)
	arguments := `{"worker_id":"019aef33-01cf-7908-86fb-a82b2ebc6b92"}`
	call := `{"type":"op.request","op":"master_call_v1","request_id":"019aef33-01cf-7908-86fb-a82b2ebc6b91",` +
		`"args":{"incarnation_id":"local-8c2","generation":2,"lease_id":"lease-f17","operation":"sessions_list","arguments":` + arguments + `},` +
		`"caller":{"v":1,"nonce":"AAAAAAAAAAAAAAAAAAAAAA","sig":"` + sig + `"}}`
	var request MasterCallRequest
	if err := DecodeMasterJSON([]byte(call), &request); err != nil || request.Validate() != nil {
		t.Fatalf("a signed master call: %v", err)
	}
	if request.Caller == nil || request.Caller.V != CallProofV1 || request.Caller.Sig != sig {
		t.Fatalf("caller = %+v", request.Caller)
	}
	if _, _, err := request.Caller.Decode(); err != nil {
		t.Fatalf("the proof does not decode: %v", err)
	}
	if !bytes.Equal(request.Args.Arguments, []byte(arguments)) {
		t.Fatalf("arguments = %s, want the bytes of the envelope", request.Args.Arguments)
	}
	for _, invalid := range []string{
		strings.Replace(call, `"v":1,`, `"v":1,"args":"e30",`, 1),
		strings.Replace(call, `"caller":`, `"proof":`, 1),
	} {
		if err := DecodeMasterJSON([]byte(invalid), &MasterCallRequest{}); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
}
