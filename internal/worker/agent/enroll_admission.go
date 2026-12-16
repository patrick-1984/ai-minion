package agent

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// EnrollmentAdmissionFile is the file in the state directory that records the
// Hub of an invitation key enrollment while it is under way (A1-20): the Hub
// address and the root that the handshake authenticated, with its
// certificate memory. It is written before the secret leaves, so that a
// reset or replacement can tell that Hub to remove the key when the Hub
// admitted it and the welcome was lost. The commit of the enrollment removes
// it (the enrollment then holds the same facts), and so does a reset. It
// lives beside enrollment.hub and needs no schema change.
const EnrollmentAdmissionFile = "enrollment.admission"

type admissionRecord struct {
	HubURL     string       `json:"hub_url"`
	RootPub    identity.B64 `json:"root_pub"`
	Serial     uint64       `json:"serial"`
	CertSHA256 identity.B64 `json:"cert_sha256,omitempty"`
}

func admissionPath(stateDir string) string { return filepath.Join(stateDir, EnrollmentAdmissionFile) }

// saveAdmission records the Hub of the invitation key enrollment that is about
// to send its secret. The caller holds the enrollment lock.
func (e *Enrollments) saveAdmission(hubURL string, pin identity.Pin, rt transport.Ratchet) error {
	if e.stateDir == "" {
		return nil
	}
	raw, err := json.Marshal(admissionRecord{HubURL: hubURL, RootPub: identity.B64(pin.Pub), Serial: rt.MaxSerial,
		CertSHA256: identity.B64(rt.CertSHA256)})
	if err != nil {
		return err
	}
	if err := identity.WritePrivate(admissionPath(e.stateDir), raw); err != nil {
		return fmt.Errorf("agent: record the Hub of the enrollment: %w", err)
	}
	return nil
}

// clearAdmission removes the record. The caller holds the enrollment lock.
func clearAdmission(stateDir string) error {
	if stateDir == "" {
		return nil
	}
	if err := os.Remove(admissionPath(stateDir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("agent: remove the record of the Hub of the enrollment: %w", err)
	}
	return nil
}

// admissionInFiles returns the invitation key enrollment under way in
// stateDir as a revocation without a key, ok false when there is none.
func admissionInFiles(stateDir string) (rec RetiredIdentity, ok bool, err error) {
	if stateDir == "" {
		return RetiredIdentity{}, false, nil
	}
	raw, err := os.ReadFile(admissionPath(stateDir))
	if errors.Is(err, fs.ErrNotExist) {
		return RetiredIdentity{}, false, nil
	}
	if err != nil {
		return RetiredIdentity{}, false, fmt.Errorf("agent: read the record of the Hub of the enrollment: %w", err)
	}
	var r admissionRecord
	if err := json.Unmarshal(raw, &r); err != nil || r.HubURL == "" || len(r.RootPub) != ed25519.PublicKeySize {
		return RetiredIdentity{}, false, fmt.Errorf("agent: the record of the Hub of the enrollment %s is damaged", admissionPath(stateDir))
	}
	return RetiredIdentity{HubURL: r.HubURL, Pin: identity.Pin{Pub: ed25519.PublicKey(r.RootPub)}, MaxSerial: r.Serial,
		CertSHA256: []byte(r.CertSHA256), EnrollPending: true}, true, nil
}
