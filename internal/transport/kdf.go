package transport

import (
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
)

// KeySize is the size of one directional channel key (ChaCha20-Poly1305).
const KeySize = 32

// HKDF info labels of the two directions: v1 for the classical key exchange,
// v2 for the hybrid one (X25519 + ML-KEM-1024), so that the two key schedules
// never give the same keys.
const (
	infoWorkerToHub   = "minion-hs-v1 key worker-to-hub"
	infoHubToWorker   = "minion-hs-v1 key hub-to-worker"
	infoWorkerToHubV2 = "minion-hs-v2 key worker-to-hub"
	infoHubToWorkerV2 = "minion-hs-v2 key hub-to-worker"
)

// channelKeys are the two directional keys of a channel.
type channelKeys struct {
	workerToHub [KeySize]byte
	hubToWorker [KeySize]byte
}

// deriveKeys derives the directional keys (AD-6 step 6): HKDF-SHA256 with
// input keying material X25519(eph_w, eph_h), then the ML-KEM-1024 shared
// secret (hybrid handshake only; nil otherwise), then the CPace ISK (pair_code
// and enroll_code mode only; nil otherwise), salt = transcript_hash and one
// info label per direction. The hybrid handshake uses the v2 labels.
func deriveKeys(dh, kemSS, isk, transcriptHash []byte) (channelKeys, error) {
	var k channelKeys
	if len(dh) == 0 || len(transcriptHash) == 0 {
		return k, errors.New("transport: empty key material")
	}
	w2h, h2w := infoWorkerToHub, infoHubToWorker
	if len(kemSS) > 0 {
		w2h, h2w = infoWorkerToHubV2, infoHubToWorkerV2
	}
	ikm := make([]byte, 0, len(dh)+len(kemSS)+len(isk))
	ikm = append(ikm, dh...)
	ikm = append(ikm, kemSS...)
	ikm = append(ikm, isk...)
	defer clear(ikm)
	prk, err := hkdf.Extract(sha256.New, ikm, transcriptHash)
	if err != nil {
		return k, err
	}
	for _, d := range []struct {
		info string
		out  *[KeySize]byte
	}{{w2h, &k.workerToHub}, {h2w, &k.hubToWorker}} {
		b, err := hkdf.Expand(sha256.New, prk, d.info, KeySize)
		if err != nil {
			return channelKeys{}, err
		}
		copy(d.out[:], b)
	}
	return k, nil
}

func (k *channelKeys) wipe() {
	clear(k.workerToHub[:])
	clear(k.hubToWorker[:])
}
