package proto

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
)

// TestPolicyMapFrame: the policy.map frame carries the map and the signature
// as base64url without padding, its bounds hold, and a frame that breaks one
// is refused before anything of it is used.
func TestPolicyMapFrame(t *testing.T) {
	doc, sig := []byte(`{"serial":1}`), bytes.Repeat([]byte{7}, 64)
	f, err := NewPolicyMapFrame(doc, sig, 3)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"policy.map","map":"eyJzZXJpYWwiOjF9","sig":"` + strings.Repeat("BwcH", 21) + `Bw","cert_serial":3}`
	if string(body) != want {
		t.Fatalf("frame = %s", body)
	}
	var back PolicyMapFrame
	if err := DecodeFrame(body, &back); err != nil {
		t.Fatal(err)
	}
	gotDoc, gotSig, err := back.Decode()
	if err != nil || !bytes.Equal(gotDoc, doc) || !bytes.Equal(gotSig, sig) {
		t.Fatalf("Decode = %q, %x, %v", gotDoc, gotSig, err)
	}

	// The largest map fits into one stream frame, one byte more does not
	// pass the frame's own bound.
	big, err := NewPolicyMapFrame(bytes.Repeat([]byte{'a'}, MaxPolicyMapBytes), sig, MaxPolicyCertSerial)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EncodeFrame(StreamFrameLimit, big); err != nil {
		t.Fatalf("the largest map does not fit a stream frame: %v", err)
	}
	if _, err := NewPolicyMapFrame(bytes.Repeat([]byte{'a'}, MaxPolicyMapBytes+1), sig, 1); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("map over the bound: %v", err)
	}

	bad := map[string]PolicyMapFrame{
		"type":            {Type: TypePolicyAck, Map: f.Map, Sig: f.Sig, CertSerial: 1},
		"empty map":       {Type: TypePolicyMap, Map: "", Sig: f.Sig, CertSerial: 1},
		"padding":         {Type: TypePolicyMap, Map: f.Map + "=", Sig: f.Sig, CertSerial: 1},
		"std alphabet":    {Type: TypePolicyMap, Map: "a+/b", Sig: f.Sig, CertSerial: 1},
		"line break":      {Type: TypePolicyMap, Map: f.Map[:4] + "\n" + f.Map[4:], Sig: f.Sig, CertSerial: 1},
		"bad trail bits":  {Type: TypePolicyMap, Map: "eB", Sig: f.Sig, CertSerial: 1},
		"short signature": {Type: TypePolicyMap, Map: f.Map, Sig: f.Sig[:84], CertSerial: 1},
		"no signature":    {Type: TypePolicyMap, Map: f.Map, CertSerial: 1},
		"serial 0":        {Type: TypePolicyMap, Map: f.Map, Sig: f.Sig},
		"serial too big":  {Type: TypePolicyMap, Map: f.Map, Sig: f.Sig, CertSerial: math.MaxInt64 + 1},
	}
	for name, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := NewPolicyMapFrame(doc, sig[:63], 1); err == nil {
		t.Error("a 63-byte signature was accepted")
	}
}

// TestPolicyMapAck: the acknowledgement names the serial of the applied map.
func TestPolicyMapAck(t *testing.T) {
	body, _ := json.Marshal(PolicyAck{Type: TypePolicyAck, Serial: 9})
	if string(body) != `{"type":"policy.ack","serial":9}` {
		t.Fatalf("ack = %s", body)
	}
	if err := (PolicyAck{Type: TypePolicyAck, Serial: MaxPolicyMapSerial}).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, a := range []PolicyAck{{Type: TypePolicyAck}, {Type: TypePolicyMap, Serial: 1}, {Type: TypePolicyAck, Serial: MaxPolicyMapSerial + 1}} {
		if err := a.Validate(); err == nil {
			t.Errorf("%+v accepted", a)
		}
	}
}

// TestPolicyMapEnforcement: the welcome member enforcement is stated, never
// guessed: absent is legacy, "map" is map enforcement, and any other value
// (the empty string and null included) is an error that names it and is
// never read as legacy.
func TestPolicyMapEnforcement(t *testing.T) {
	member := func(v string) json.RawMessage { b, _ := json.Marshal(v); return b }
	if on, err := ParseEnforcement(nil); on || err != nil {
		t.Fatalf("absent = %v, %v", on, err)
	}
	if on, err := ParseEnforcement(member(EnforcementMap)); !on || err != nil || EnforcementMap != "map" {
		t.Fatalf("map = %v, %v", on, err)
	}
	values := []json.RawMessage{json.RawMessage("null"), json.RawMessage("1")}
	for _, v := range []string{"", "Map", "map2", " map", "none", "\x1b[31mred"} {
		values = append(values, member(v))
	}
	for _, v := range values {
		on, err := ParseEnforcement(v)
		if on || CodeOf(err) != CodeProtoIncompatible {
			t.Errorf("%s = %v, %v", v, on, err)
			continue
		}
		if strings.ContainsRune(err.Error(), '\x1b') {
			t.Errorf("%s: the message carries a control character", v)
		}
	}
	if _, err := ParseEnforcement(member("map2")); !strings.Contains(err.Error(), `"map2"`) {
		t.Errorf("the error does not name the value: %v", err)
	}
}

// TestPolicyMapNotReadyCode: the retryable refusal of a Worker that has no map
// yet is its own code, appended after every older code (the caller proof
// codes of epic E5 follow).
func TestPolicyMapNotReadyCode(t *testing.T) {
	if CodeNotReady != "not_ready" || !CodeNotReady.Known() || HTTPStatus(CodeNotReady) != 503 {
		t.Fatalf("not_ready = %q, known %v, status %d", CodeNotReady, CodeNotReady.Known(), HTTPStatus(CodeNotReady))
	}
	all := Codes()
	all = all[:len(all)-len(callProofCodes)]
	for _, c := range all[len(all)-len(accessMapCodes):] {
		if st, ok := accessMapCodes[c]; !ok || HTTPStatus(c) != st {
			t.Errorf("code %q among the last %d: access map code %t, status %d", c, len(accessMapCodes), ok, HTTPStatus(c))
		}
	}
}
