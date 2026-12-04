package identity

import (
	"crypto/rand"
	"fmt"
	"log/slog"
	"strings"
)

// crockford is the Crockford base32 alphabet (no I, L, O, U).
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

const (
	pairCodeChars     = 8
	longPairCodeChars = 12
	pairingIDChars    = 4
	pairCodePrefix    = "MN"
)

// PairingCode is a pairing code MN-XXXX-XXXX: 8 Crockford base32 characters
// (AD-8), or an invitation code for several machines in the long form
// MN-XXXX-XXXX-XXXX: 12 characters. The first 4 characters are the public
// pairing id. The canonical form is the 8 or 12 uppercase characters without
// hyphens; it is the CPace password.
type PairingCode struct {
	chars string // canonical: 8 or 12 uppercase Crockford characters
}

// NewPairingCode creates a random pairing code MN-XXXX-XXXX (40 bits).
func NewPairingCode() PairingCode { return newPairingCode(pairCodeChars) }

// NewLongPairingCode creates a random code in the long form
// MN-XXXX-XXXX-XXXX (60 bits), the form of an invitation code for several
// machines: the 8 characters after the public pairing id (40 secret bits)
// stay hard to guess while its wrong guesses are counted instead of ending it.
func NewLongPairingCode() PairingCode { return newPairingCode(longPairCodeChars) }

func newPairingCode(n int) PairingCode {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails since Go 1.24
	out := make([]byte, n)
	for i, v := range b {
		out[i] = crockford[v&31] // 256 is a multiple of 32: no modulo bias
	}
	return PairingCode{chars: string(out)}
}

// ParsePairingCode accepts a code of 8 or of 12 characters in any letter
// case, with optional hyphens and spaces, an optional MN prefix, and the
// Crockford aliases O to 0 and I, L to 1; the length tells the two forms
// apart. Any other character, including U, or another length fails with
// ErrPairingCodeInvalid. The error never echoes the input.
func ParsePairingCode(s string) (PairingCode, error) {
	var norm []byte
	for _, r := range strings.ToUpper(s) {
		switch r {
		case '-', ' ':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		if r > 127 {
			return PairingCode{}, newErr(kindPairingCodeInvalid, "malformed pairing code")
		}
		norm = append(norm, byte(r))
	}
	// The prefix "MN" survives normalisation unchanged. A code with 10 or 14
	// characters starting with MN carries the prefix.
	if (len(norm) == pairCodeChars+len(pairCodePrefix) || len(norm) == longPairCodeChars+len(pairCodePrefix)) &&
		string(norm[:2]) == pairCodePrefix {
		norm = norm[2:]
	}
	if len(norm) != pairCodeChars && len(norm) != longPairCodeChars {
		return PairingCode{}, newErr(kindPairingCodeInvalid, "malformed pairing code")
	}
	for _, c := range norm {
		if strings.IndexByte(crockford, c) < 0 {
			return PairingCode{}, newErr(kindPairingCodeInvalid, "malformed pairing code")
		}
	}
	return PairingCode{chars: string(norm)}, nil
}

// String returns the display form MN-XXXX-XXXX, or MN-XXXX-XXXX-XXXX for the
// long form. It is a secret until used: never log it.
func (c PairingCode) String() string {
	if c.chars == "" {
		return ""
	}
	if len(c.chars) == longPairCodeChars {
		return pairCodePrefix + "-" + c.chars[:4] + "-" + c.chars[4:8] + "-" + c.chars[8:]
	}
	return pairCodePrefix + "-" + c.chars[:4] + "-" + c.chars[4:]
}

// LogValue implements slog.LogValuer: the public pairing id is logged, the
// rest of the code is redacted ("MN-XXXX-[redacted]").
func (c PairingCode) LogValue() slog.Value {
	if c.chars == "" {
		return slog.StringValue("[redacted]")
	}
	return slog.StringValue(pairCodePrefix + "-" + c.PairingID() + "-[redacted]")
}

// GoString implements fmt.GoStringer: %#v prints the redacted form.
func (c PairingCode) GoString() string { return c.LogValue().String() }

// Format implements fmt.Formatter, see formatSecret.
func (c PairingCode) Format(f fmt.State, verb rune) {
	formatSecret(f, verb, c.String(), c.LogValue().String())
}

// Canonical returns the 8 or 12 uppercase characters without hyphens.
func (c PairingCode) Canonical() string { return c.chars }

// Password returns the CPace password bytes: the canonical form.
func (c PairingCode) Password() []byte { return []byte(c.chars) }

// PairingID returns the public pairing id: the first 4 canonical characters.
func (c PairingCode) PairingID() string {
	if len(c.chars) < pairingIDChars {
		return ""
	}
	return c.chars[:pairingIDChars]
}

// ValidPairingID reports whether s is a pairing id in its canonical form: four
// uppercase Crockford base32 characters, as [PairingCode.PairingID] returns.
func ValidPairingID(s string) bool {
	if len(s) != pairingIDChars {
		return false
	}
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(crockford, s[i]) < 0 {
			return false
		}
	}
	return true
}

// CanonicalPairingID turns a pairing id as typed (any letter case, the
// Crockford aliases O, I and L) into its canonical form; ok is false for
// anything else.
func CanonicalPairingID(s string) (id string, ok bool) {
	b := []byte(strings.ToUpper(strings.TrimSpace(s)))
	for i, c := range b {
		switch c {
		case 'O':
			b[i] = '0'
		case 'I', 'L':
			b[i] = '1'
		}
	}
	if !ValidPairingID(string(b)) {
		return "", false
	}
	return string(b), true
}
