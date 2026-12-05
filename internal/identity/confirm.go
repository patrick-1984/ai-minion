package identity

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
)

// ConfirmNonceSize is the size in bytes of the public nonce of a registration
// request, the third input of [ConfirmCode].
const ConfirmNonceSize = 32

// confirmContext separates the confirmation code from every other SHA-256 in
// Minion. It is wire format: changing it changes every code.
const confirmContext = "ai-minion registration confirm v1"

// ConfirmCode returns the confirmation code of a registration request (epic
// E2, decision D5): six decimal digits in the form "NNN-NNN". The Hub and the
// Worker compute it from public values: the Hub root public key the Worker
// authenticated, the Worker's public key and the request's public nonce. The
// machine shows it, and a Hub user who approves their own request types it, so
// that the approval names the machine the person looks at. It is not a secret.
//
// The code is the first 64 bits of
// SHA-256("ai-minion registration confirm v1" || hub_root || worker_pub ||
// nonce), read big-endian, modulo 1 000 000, written with leading zeros. Every
// input has a fixed length, so the concatenation is unambiguous.
func ConfirmCode(hubRoot, workerPub ed25519.PublicKey, nonce []byte) (string, error) {
	if len(hubRoot) != ed25519.PublicKeySize || len(workerPub) != ed25519.PublicKeySize {
		return "", newErr(kindInvalidArgument, "public key must be 32 bytes")
	}
	if len(nonce) != ConfirmNonceSize {
		return "", newErr(kindInvalidArgument, "registration nonce must be 32 bytes")
	}
	h := sha256.New()
	h.Write([]byte(confirmContext))
	h.Write(hubRoot)
	h.Write(workerPub)
	h.Write(nonce)
	n := binary.BigEndian.Uint64(h.Sum(nil)[:8]) % 1_000_000
	return fmt.Sprintf("%03d-%03d", n/1000, n%1000), nil
}
