package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

var (
	// ErrProbeOtherRoot: the Hub at the enrolled address has another root
	// than the one the enrollment holds.
	ErrProbeOtherRoot = errors.New("the Hub at this address has another identity than the one this Worker is enrolled with")
	// errProbeDone ends the probe handshake before the Worker signs.
	errProbeDone = errors.New("agent: admission probe done")
)

// incumbentRefusal applies the certificate memory of the enrollment that a key
// renewal ended (incumbent) to the Hub certificate of an admission of the new
// key: under the same root, a serial below its highest one, or another
// certificate at that serial, is refused before the Worker signs, as the
// retirement of the old key would refuse it. A zero incumbent refuses
// nothing.
func incumbentRefusal(incumbent transport.Ratchet, a transport.HubAuth) error {
	if len(incumbent.Root) == 0 || !bytes.Equal(incumbent.Root, a.Root) || a.Cert == nil {
		return nil
	}
	switch serial := a.Cert.Serial; {
	case serial < incumbent.MaxSerial:
		return &transport.RefusalError{Reason: transport.ReasonCertSerialTooLow, Serial: serial, MaxSerial: incumbent.MaxSerial}
	case serial == incumbent.MaxSerial && len(incumbent.CertSHA256) > 0 && !bytes.Equal(incumbent.CertSHA256, a.CertSHA256[:]):
		return &transport.RefusalError{Reason: transport.ReasonCertSerialConflict, Serial: serial, MaxSerial: incumbent.MaxSerial}
	}
	return nil
}

// ProbeAdmission checks, before a key renewal retires the old key, that the
// Hub at hubURL still has the root of the enrollment and accepts the
// admission that follows: an exchange of the invitation code code, or a
// registration when code is nil. It runs that handshake with a throwaway key,
// the Hub authenticated against root (and, for a code, the code proved), and
// ends it before the Worker signs, so the Hub stores nothing and the code is
// not used up. incumbent is the certificate memory of the enrollment
// (scoped to root): a Hub certificate it would refuse fails the check.
func ProbeAdmission(ctx context.Context, hubURL string, root ed25519.PublicKey, incumbent transport.Ratchet, code *identity.PairingCode) error {
	key, err := identity.GenerateKey()
	if err != nil {
		return err
	}
	expect, err := ParseHubExpectation(fingerprintOfPub(root).String())
	if err != nil {
		return err
	}
	cfg := transport.WorkerConfig{Key: key, Mode: transport.ModeRegister, Features: registerFeatures(false), ExpectHub: expect,
		Timeout: handshakeTimeout, BeforeSigWorker: func(a transport.HubAuth) error {
			if err := incumbentRefusal(incumbent, a); err != nil {
				return err
			}
			return errProbeDone
		}}
	if code != nil {
		cfg.Mode, cfg.Features, cfg.InvitationCode = transport.ModeEnrollCode, codeFeatures(), *code
	}
	dialCtx, cancel := context.WithTimeout(ctx, DefaultDialTimeout)
	raw, _, err := transport.DialInfo(dialCtx, hubURL)
	cancel()
	if err != nil {
		return fmt.Errorf("dial the hub: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	res, err := transport.WorkerHandshake(raw, cfg)
	if res != nil && res.Channel != nil {
		_ = res.Channel.Close()
	}
	var pe *proto.Error
	switch {
	case errors.Is(err, errProbeDone):
		return nil
	case err == nil:
		return errors.New("the Hub check ended unexpectedly")
	case errors.Is(err, transport.ErrExpectedHubMismatch):
		return ErrProbeOtherRoot
	case errors.As(err, &pe) && pe.Code == proto.CodePairingCodeInvalid && transport.PeerReason(err) == "expired":
		return ErrInvitationCodeExpired
	case errors.As(err, &pe) && pe.Code == proto.CodePairingCodeInvalid:
		return ErrInvitationCodeInvalid
	case errors.As(err, &pe) && pe.Code == proto.CodeInvalidArgument:
		if code != nil {
			return fmt.Errorf("%w (%s refused the enroll_code mode)", ErrHubWithoutCodes, hubLabel(hubURL))
		}
		return fmt.Errorf("%w (%s refused the register mode)", ErrHubWithoutRegistration, hubLabel(hubURL))
	}
	return err
}
