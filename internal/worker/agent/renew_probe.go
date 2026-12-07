package agent

import (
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

// ProbeAdmission checks, before a key renewal retires the old key, that the
// Hub at hubURL still has the root of the enrollment and accepts the
// admission that follows: an exchange of the invitation code code, or a
// registration when code is nil. It runs that handshake with a throwaway key,
// the Hub authenticated against root (and, for a code, the code proved), and
// ends it before the Worker signs, so the Hub stores nothing and the code is
// not used up.
func ProbeAdmission(ctx context.Context, hubURL string, root ed25519.PublicKey, code *identity.PairingCode) error {
	key, err := identity.GenerateKey()
	if err != nil {
		return err
	}
	expect, err := ParseHubExpectation(fingerprintOfPub(root).String())
	if err != nil {
		return err
	}
	cfg := transport.WorkerConfig{Key: key, Mode: transport.ModeRegister, Features: registerFeatures(false), ExpectHub: expect,
		Timeout: handshakeTimeout, BeforeSigWorker: func(transport.HubAuth) error { return errProbeDone }}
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
