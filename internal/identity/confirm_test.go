package identity

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"regexp"
	"testing"
)

// TestConfirmCodeVectors: the codes were computed independently with Python's
// hashlib (SHA-256 of the context string and the three inputs, the first eight
// bytes big-endian, modulo 1 000 000), for the public keys of
// testdata/vectors.json.
func TestConfirmCodeVectors(t *testing.T) {
	v := loadVectors(t)
	pub := map[string]ed25519.PublicKey{}
	for _, k := range v.Keys {
		pub[k.Name] = ed25519.PublicKey(k.Pub)
	}
	seqNonce := make([]byte, ConfirmNonceSize)
	for i := range seqNonce {
		seqNonce[i] = byte(i)
	}
	counterNonce, _ := hex.DecodeString("000000000000000000000000000000000000000000000000000000000000009c")
	for _, tc := range []struct {
		name            string
		hubRoot, worker string
		nonce           []byte
		want            string
	}{
		{"seq root, zero worker", "seq", "zero", seqNonce, "516-087"},
		{"roles swapped", "zero", "seq", seqNonce, "806-711"},
		{"ff worker, ff nonce", "seq", "ff", bytes.Repeat([]byte{0xff}, ConfirmNonceSize), "968-064"},
		{"leading zeros kept", "ff", "seq", counterNonce, "001-381"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ConfirmCode(pub[tc.hubRoot], pub[tc.worker], tc.nonce)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("ConfirmCode = %s, want %s", got, tc.want)
			}
		})
	}
}

// TestConfirmCodeShape: always six digits as NNN-NNN, the same for the same
// inputs on both sides, different when any input changes.
func TestConfirmCodeShape(t *testing.T) {
	form := regexp.MustCompile(`^[0-9]{3}-[0-9]{3}$`)
	root, worker := mustKey(t).Public(), mustKey(t).Public()
	nonce := bytes.Repeat([]byte{7}, ConfirmNonceSize)
	a, err := ConfirmCode(root, worker, nonce)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := ConfirmCode(bytes.Clone(root), bytes.Clone(worker), bytes.Clone(nonce))
	if !form.MatchString(a) || a != b {
		t.Fatalf("codes %q and %q", a, b)
	}
	other := bytes.Clone(nonce)
	other[0] ^= 1
	changed := 0
	for _, in := range [][3][]byte{{mustKey(t).Public(), worker, nonce}, {root, mustKey(t).Public(), nonce}, {root, worker, other}} {
		c, err := ConfirmCode(in[0], in[1], in[2])
		if err != nil || !form.MatchString(c) {
			t.Fatalf("code %q, %v", c, err)
		}
		if c != a {
			changed++
		}
	}
	// Each of the three can collide with a chance of one in a million.
	if changed < 2 {
		t.Errorf("the code did not follow its inputs (%d of 3 changed)", changed)
	}
}

// TestConfirmCodeRefusesBadInputs: keys of 32 bytes and a nonce of 32 bytes
// only.
func TestConfirmCodeRefusesBadInputs(t *testing.T) {
	key := mustKey(t).Public()
	nonce := make([]byte, ConfirmNonceSize)
	for name, in := range map[string][3][]byte{
		"short root":   {key[:31], key, nonce},
		"short worker": {key, nil, nonce},
		"short nonce":  {key, key, nonce[:16]},
		"long nonce":   {key, key, append(bytes.Clone(nonce), 0)},
	} {
		if _, err := ConfirmCode(in[0], in[1], in[2]); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%s: %v, want ErrInvalidArgument", name, err)
		}
	}
}
