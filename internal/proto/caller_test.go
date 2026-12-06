package proto

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

type callProofVector struct {
	Name           string `json:"name"`
	CallerWorkerID string `json:"caller_worker_id"`
	TargetWorkerID string `json:"target_worker_id"`
	Op             string `json:"op"`
	SourceSession  string `json:"source_session"`
	Args           string `json:"args"`
	Nonce          string `json:"nonce_b64"`
	SignedData     string `json:"signed_data_b64"`
	Sig            string `json:"sig_b64"`
}

type callProofVectorFile struct {
	Seed    string            `json:"seed_b64"`
	Pub     string            `json:"pub_b64"`
	Vectors []callProofVector `json:"vectors"`
}

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return b
}

// TestCallProofVectors: the signed data of a caller proof and its signature
// with the purpose call-proof match vectors made independently with Python
// (testdata/call_proof_vectors.json), and every signed value changes the
// signed data.
func TestCallProofVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/call_proof_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var file callProofVectorFile
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Vectors) == 0 {
		t.Fatal("no vectors")
	}
	priv := ed25519.NewKeyFromSeed(mustB64(t, file.Seed))
	if !bytes.Equal(priv.Public().(ed25519.PublicKey), mustB64(t, file.Pub)) {
		t.Fatal("public key mismatch")
	}
	for _, v := range file.Vectors {
		t.Run(v.Name, func(t *testing.T) {
			args, nonce := []byte(v.Args), mustB64(t, v.Nonce)
			data, err := CallProofData(v.CallerWorkerID, v.TargetWorkerID, v.Op, v.SourceSession, args, nonce)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(data, mustB64(t, v.SignedData)) {
				t.Fatalf("signed data = %s", base64.RawURLEncoding.EncodeToString(data))
			}
			// The signed message is "minion/v1/call-proof" 0x00 and the data.
			msg := append([]byte("minion/v1/call-proof\x00"), data...)
			if sig := ed25519.Sign(priv, msg); !bytes.Equal(sig, mustB64(t, v.Sig)) {
				t.Fatalf("signature = %s", base64.RawURLEncoding.EncodeToString(sig))
			}
			// The arguments of a vector are in the form of the call frame.
			if got, err := CallArgsBytes(json.RawMessage(args)); err != nil || !bytes.Equal(got, args) {
				t.Fatalf("CallArgsBytes = %s, %v", got, err)
			}

			changed := map[string][]any{
				"caller":  {v.CallerWorkerID + "x", v.TargetWorkerID, v.Op, v.SourceSession, args, nonce},
				"target":  {v.CallerWorkerID, v.TargetWorkerID + "x", v.Op, v.SourceSession, args, nonce},
				"op":      {v.CallerWorkerID, v.TargetWorkerID, "send_keys", v.SourceSession, args, nonce},
				"session": {v.CallerWorkerID, v.TargetWorkerID, v.Op, v.SourceSession + "x", args, nonce},
				"args":    {v.CallerWorkerID, v.TargetWorkerID, v.Op, v.SourceSession, flipByte(args, len(args)/2), nonce},
				"nonce":   {v.CallerWorkerID, v.TargetWorkerID, v.Op, v.SourceSession, args, flipByte(nonce, 0)},
			}
			for name, in := range changed {
				other, err := CallProofData(in[0].(string), in[1].(string), in[2].(string), in[3].(string), in[4].([]byte), in[5].([]byte))
				if err != nil || bytes.Equal(other, data) {
					t.Errorf("a changed %s gives the same signed data (%v)", name, err)
				}
			}
		})
	}

	// The length prefixes keep the values apart: moving a byte from one
	// value to the next changes the signed data.
	nonce := make([]byte, CallProofNonceLen)
	a, _ := CallProofData("w-ab", "w-c", "pipe_send", "", []byte("{}"), nonce)
	b, _ := CallProofData("w-a", "bw-c", "pipe_send", "", []byte("{}"), nonce)
	if a == nil || bytes.Equal(a, b) {
		t.Error("the values of the signed data are not separated")
	}

	// The arguments a caller signs are the bytes its call frame carries: the
	// frame codec writes them unchanged, whatever form the caller had.
	loose := json.RawMessage("{ \"target\" : {\"worker_id\":\"w-b\", \"session_name\":\"s\"},\n \"text\": \"x < y && z\" }")
	args, err := CallArgsBytes(loose)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"target":{"worker_id":"w-b","session_name":"s"},"text":"x \u003c y \u0026\u0026 z"}`; string(args) != want {
		t.Fatalf("CallArgsBytes = %s", args)
	}
	frame, err := EncodeFrame(StreamFrameLimit, struct {
		Type string          `json:"type"`
		Args json.RawMessage `json:"args"`
	}{TypeOpRequest, loose})
	if err != nil || !bytes.Contains(frame, []byte(`"args":`+string(args)+`}`)) {
		t.Fatalf("the call frame does not carry the signed bytes: %s, %v", frame, err)
	}
	if again, err := CallArgsBytes(args); err != nil || !bytes.Equal(again, args) {
		t.Fatalf("the form changes when it is encoded again: %s, %v", again, err)
	}
}

func flipByte(b []byte, i int) []byte {
	out := slices.Clone(b)
	out[i] ^= 1
	return out
}

// TestCallProofVectorsBounds: the signed data is made only of a caller, a
// target, an operation, arguments within MaxCallArgsBytes and a nonce of 16
// bytes; the calling session may be empty.
func TestCallProofVectorsBounds(t *testing.T) {
	nonce := make([]byte, CallProofNonceLen)
	if _, err := CallProofData("w-a", "w-b", "pipe_send", "", bytes.Repeat([]byte{'a'}, MaxCallArgsBytes), nonce); err != nil {
		t.Fatalf("arguments at the bound: %v", err)
	}
	long := strings.Repeat("s", maxCallProofField)
	if _, err := CallProofData("w-a", "w-b", "pipe_send", long, []byte("{}"), nonce); err != nil {
		t.Fatalf("a value as long as a length prefix carries: %v", err)
	}
	if _, err := CallProofData("w-a", "w-b", "pipe_send", "", bytes.Repeat([]byte{'a'}, MaxCallArgsBytes+1), nonce); !errors.Is(err, ErrFrameTooLarge) {
		t.Errorf("arguments over the bound: %v", err)
	}
	nonce17 := append(slices.Clone(nonce), 0)
	bad := map[string]func() ([]byte, error){
		"no caller":      func() ([]byte, error) { return CallProofData("", "w-b", "pipe_send", "", []byte("{}"), nonce) },
		"no target":      func() ([]byte, error) { return CallProofData("w-a", "", "pipe_send", "", []byte("{}"), nonce) },
		"no operation":   func() ([]byte, error) { return CallProofData("w-a", "w-b", "", "", []byte("{}"), nonce) },
		"value too long": func() ([]byte, error) { return CallProofData("w-a", "w-b", "pipe_send", long+"s", []byte("{}"), nonce) },
		"no arguments":   func() ([]byte, error) { return CallProofData("w-a", "w-b", "pipe_send", "", nil, nonce) },
		"short nonce":    func() ([]byte, error) { return CallProofData("w-a", "w-b", "pipe_send", "", []byte("{}"), nonce[:15]) },
		"long nonce":     func() ([]byte, error) { return CallProofData("w-a", "w-b", "pipe_send", "", []byte("{}"), nonce17) },
	}
	for name, f := range bad {
		if data, err := f(); data != nil || !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%s: %x, %v", name, data, err)
		}
	}
	for _, in := range []string{"", "null", "[]", `"x"`, "1", "{", `{"a":1}{}`} {
		if got, err := CallArgsBytes(json.RawMessage(in)); got != nil || !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("CallArgsBytes(%q) = %s, %v", in, got, err)
		}
	}
}

// TestCallProofVectorsMembers: the member caller of the call frame holds the
// version, the nonce and the signature; the member caller of the relayed
// request holds them unchanged with the caller's argument bytes as raw JSON.
// The nonce and the signature are base64url without padding, and a malformed
// member is caller_proof_invalid.
func TestCallProofVectorsMembers(t *testing.T) {
	nonce, sig := bytes.Repeat([]byte{1}, CallProofNonceLen), bytes.Repeat([]byte{7}, 64)
	p, err := NewCallerProof(nonce, sig)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(p)
	want := `{"v":1,"nonce":"AQEBAQEBAQEBAQEBAQEBAQ","sig":"` + strings.Repeat("BwcH", 21) + `Bw"}`
	if string(body) != want {
		t.Fatalf("caller = %s", body)
	}
	if n, s, err := p.Decode(); err != nil || !bytes.Equal(n, nonce) || !bytes.Equal(s, sig) {
		t.Fatalf("Decode = %x, %x, %v", n, s, err)
	}

	args := []byte(`{"target":{"worker_id":"w-b","session_name":"s"},"text":"hi"}`)
	r, err := p.Relay(args)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = json.Marshal(r)
	want = `{"v":1,"nonce":"` + p.Nonce + `","sig":"` + p.Sig + `","args":` + string(args) + `}`
	if string(body) != want {
		t.Fatalf("relayed caller = %s", body)
	}
	if n, s, a, err := r.Decode(); err != nil || !bytes.Equal(n, nonce) || !bytes.Equal(s, sig) || !bytes.Equal(a, args) {
		t.Fatalf("Decode = %x, %x, %s, %v", n, s, a, err)
	}

	if _, err := p.Relay(bytes.Repeat([]byte{'a'}, MaxCallArgsBytes+1)); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("arguments over the bound: %v", err)
	}

	badProofs := map[string]CallerProof{
		"version 0":      {Nonce: p.Nonce, Sig: p.Sig},
		"version 2":      {V: 2, Nonce: p.Nonce, Sig: p.Sig},
		"no nonce":       {V: 1, Sig: p.Sig},
		"short nonce":    {V: 1, Nonce: p.Nonce[:20], Sig: p.Sig},
		"padding":        {V: 1, Nonce: p.Nonce + "==", Sig: p.Sig},
		"std alphabet":   {V: 1, Nonce: "AQEBAQEBAQEBAQEBAQEB+/", Sig: p.Sig},
		"bad trail bits": {V: 1, Nonce: p.Nonce[:21] + "R", Sig: p.Sig},
		"no signature":   {V: 1, Nonce: p.Nonce},
		"short sig":      {V: 1, Nonce: p.Nonce, Sig: p.Sig[:84]},
	}
	for name, b := range badProofs {
		if _, _, err := b.Decode(); CodeOf(err) != CodeCallerProofInvalid {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := b.Relay(args); CodeOf(err) != CodeCallerProofInvalid {
			t.Errorf("%s relayed: %v", name, err)
		}
	}
	for name, a := range map[string]string{"no arguments": "", "not an object": `[1]`, "cut": `{"text":`, "a string": `"e30"`} {
		bad := RelayedCallerProof{V: 1, Nonce: p.Nonce, Sig: p.Sig, Args: json.RawMessage(a)}
		if _, _, _, err := bad.Decode(); CodeOf(err) != CodeCallerProofInvalid {
			t.Errorf("relayed arguments %s: %v", name, err)
		}
	}
	if _, err := NewCallerProof(nonce[:15], sig); CodeOf(err) != CodeCallerProofInvalid {
		t.Errorf("a 15-byte nonce: %v", err)
	}
	if _, err := NewCallerProof(nonce, sig[:63]); CodeOf(err) != CodeCallerProofInvalid {
		t.Errorf("a 63-byte signature: %v", err)
	}
}

// TestCallProofVectorsConstants: the bounds of design 3.5 (the signed
// arguments bounded by the frame, owner decision: no send_text regression) and the wire name
// of the feature, which passes the filter of the signed hello.
func TestCallProofVectorsConstants(t *testing.T) {
	if CallProofV1 != 1 || CallProofNonceLen != 16 || MaxCallArgsBytes != StreamFrameLimit ||
		CallReplayWindow != 10*time.Minute || CallReplayEntries != 100000 {
		t.Fatal("a bound of the caller proof changed")
	}
	if FeatureCallSign != "call.sign" {
		t.Fatalf("FeatureCallSign = %q: the name is wire format", FeatureCallSign)
	}
	got := NormaliseFeatures([]string{FeaturePolicyMap, FeatureCallSign})
	if !slices.Equal(got, []string{FeatureCallSign, FeaturePolicyMap}) || !HasFeature(got, FeatureCallSign) {
		t.Fatalf("NormaliseFeatures = %v", got)
	}
}

// TestCallProofVectorsCodes: the three refusals of a target that verifies
// callers are their own codes, appended after every older code.
func TestCallProofVectorsCodes(t *testing.T) {
	names := map[Code]string{
		CodeCallerProofRequired: "caller_proof_required",
		CodeCallerProofInvalid:  "caller_proof_invalid",
		CodeCallerProofReplayed: "caller_proof_replayed",
	}
	all := Codes()
	for _, c := range all[len(all)-len(callProofCodes):] {
		st, ok := callProofCodes[c]
		if !ok || !c.Known() || HTTPStatus(c) != st || c.Description() == "" {
			t.Errorf("code %q among the last %d: caller proof code %t, status %d", c, len(callProofCodes), ok, HTTPStatus(c))
		}
		if names[c] != string(c) {
			t.Errorf("code %q: the wire name is %q", c, names[c])
		}
	}
}

// TestCallProofSendTextBoundary: a signed send_text fits where the unsigned
// one fits today, less the bytes of the proof. The caller's frame and the
// request the Hub relays carry the arguments as the same raw JSON; each frame
// grows only by the proof (and the Hub's own members beside it), at most
// callProofFrameCost bytes, at the largest text the frame takes today.
func TestCallProofSendTextBoundary(t *testing.T) {
	const callProofFrameCost = 512
	p, err := NewCallerProof(bytes.Repeat([]byte{1}, CallProofNonceLen), bytes.Repeat([]byte{7}, 64))
	if err != nil {
		t.Fatal(err)
	}
	id, worker := "0190a8a4-0000-7000-8000-000000000001", "0190a8a4-0000-7000-8000-000000000002"
	argsOf := func(n int) []byte {
		b, err := json.Marshal(map[string]any{"request_id": id, "target": map[string]any{"worker_id": worker, "session_name": "main"},
			"text": strings.Repeat("a", n), "submit": true})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	origin := map[string]any{"kind": OriginWorker, "source_worker_id": worker, "source_worker_fp": strings.Repeat("f", 52),
		"source_worker_owner_id": id, "source_session": "main", "source_proof": OriginProofClaimed}
	callFrame := func(args []byte, proof any) map[string]any {
		f := map[string]any{"type": TypeOpRequest, "op": "send_text", "request_id": id, "args": json.RawMessage(args), "source_session": "main"}
		if proof != nil {
			f["caller"] = proof
		}
		return f
	}
	hubFrame := func(args []byte) map[string]any {
		return map[string]any{"type": TypeOpRequest, "op": "send_text", "request_id": id, "args": json.RawMessage(args),
			"actions": []string{"operate"}, "origin": origin}
	}
	relayed := func(args []byte) map[string]any {
		r, err := p.Relay(args)
		if err != nil {
			t.Fatal(err)
		}
		return map[string]any{"type": TypeOpRequest, "op": "send_text", "request_id": id, "actions": []string{"operate"},
			"origin": origin, "caller": r, "hub_args": map[string]any{"agent_only": true, "submit": true}}
	}
	fits := func(f map[string]any) bool { _, err := EncodeFrame(StreamFrameLimit, f); return err == nil }
	// The largest text an unsigned call carries today: both of its frames fit.
	lo, hi := 0, StreamFrameLimit
	for lo < hi {
		n := (lo + hi + 1) / 2
		if a := argsOf(n); fits(callFrame(a, nil)) && fits(hubFrame(a)) {
			lo = n
		} else {
			hi = n - 1
		}
	}
	today := lo
	a := argsOf(today - callProofFrameCost)
	if !fits(callFrame(a, p)) || !fits(relayed(a)) {
		t.Fatalf("a signed send_text of %d bytes (today's largest %d less %d) does not fit", today-callProofFrameCost, today, callProofFrameCost)
	}
	if today < 1000<<10 {
		t.Fatalf("today's largest send_text is %d bytes", today)
	}
	// Larger than the frame: refused by the frame codec, before anything is
	// sent.
	if fits(relayed(argsOf(today + 1))) {
		t.Fatal("a relayed request larger than the frame was accepted")
	}
}
