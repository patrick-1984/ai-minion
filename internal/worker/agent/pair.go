package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// What the enrollments of an invitation code and of a registration share, and
// the key renewal of `minion worker up --new-key`. The pairing code (the
// Worker showed a code MN-XXXX-XXXX, a person typed it into the Hub, handshake
// mode pair_code) was retired in epic E6.

// commitLockWait bounds the wait for the enrollment lock before the commit of
// an enrollment the Hub already accepted.
const commitLockWait = 2 * time.Minute

// ErrHubFingerprintMismatch ends an enrollment or a registration whose Hub
// root is not the expected one. Nothing was stored.
var ErrHubFingerprintMismatch = errors.New("the Hub fingerprint does not match the expected one: not paired, nothing was stored")

// ErrUnknownEnrollmentHub is returned when the identity of an enrolled Worker
// is to be replaced but its enrollment recorded no Hub address (an enrollment
// stored by an older version). Revoking the old key at a guessed Hub could
// leave it valid at the real one.
var ErrUnknownEnrollmentHub = errors.New("agent: the enrollment did not record which Hub it belongs to, so its key cannot be revoked there; remove this Worker at its Hub and run `minion worker reset`")

// ErrNoHubURL is returned when an enrollment is started without a Hub URL.
var ErrNoHubURL = errors.New("agent: no Hub URL is configured; give one with --server")

// AlreadyPaired returns the already_paired error of an enrollment on a Worker
// that is enrolled already (AD-8).
func AlreadyPaired(enr Enrollment) *proto.Error {
	msg := "this Worker is already paired"
	if enr.Owner != "" {
		msg += " to " + enr.Owner
	}
	return proto.NewError(proto.CodeAlreadyPaired, msg+"; use `minion worker up --new-key` to enroll it again with a new identity")
}

// admitTrust is the rule of decision D9 for a Hub root that no code
// authenticates (the first contact of a registration): the Hub root is checked
// against an expected fingerprint before anything, or the WebSocket upgrade
// was answered on a TLS connection to the configured host itself whose
// certificate verified for that host against this computer's trust store,
// with no redirect and no proxy in the path
// (transport.DialFacts.DirectVerified). Without either, it would trust
// whatever answers at the address (TOFU with nobody looking).
func admitTrust(expect identity.FingerprintMatcher, df transport.DialFacts) bool {
	return !expect.IsZero() || df.DirectVerified
}

// notifyConn calls onFirstWrite after the first successful write and onConfirm
// before the handshake frame that carries the Worker's CPace confirmation is
// written (the transport writes every handshake frame in one Write: a uint32
// length and the JSON body).
type notifyConn struct {
	net.Conn
	once         sync.Once
	confirmOnce  sync.Once
	onFirstWrite func()
	onConfirm    func()
}

func (c *notifyConn) Write(b []byte) (int, error) {
	if c.onConfirm != nil && isConfirmFrame(b) {
		c.confirmOnce.Do(c.onConfirm)
	}
	n, err := c.Conn.Write(b)
	if err == nil && c.onFirstWrite != nil {
		c.once.Do(c.onFirstWrite)
	}
	return n, err
}

// isConfirmFrame reports whether b is a raw handshake frame of type
// pake.confirm.
func isConfirmFrame(b []byte) bool {
	if len(b) <= 4 {
		return false
	}
	var head struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(b[4:], &head) == nil && head.Type == proto.TypePakeConfirm
}

// renewAfterLoad is a test seam that runs right after the identity replacement
// read the enrollment; nil in production.
var renewAfterLoad func()

// RenewWorkerIdentity is the key renewal of `minion worker up --new-key` on a
// Worker (AD-8): it creates a new Worker key, wipes the pin and the
// enrollment, and keeps the old identity as a pending revocation, so that the
// Worker enrolls from scratch with a new identity (an invitation code or a
// registration) and the old enrollment is revoked at its Hub (see [Retirer]).
// The Hub to revoke at is the one recorded with the enrollment
// ([Enrollment.HubURL]); an enrollment that did not record it (stored by an
// older version) is refused with [ErrUnknownEnrollmentHub], because no other
// address is known to be the Hub that holds the old key. Without an
// enrollment, an admission of the old key that is under way (the resume
// record of an invitation code exchange or of a registration) is retired at
// the Hub of that record; the resume records end with the old key. The tmux
// sessions, the share selection and the session counter stay.
//
// The steps run in this order, each safe to repeat after a crash:
//
//  1. the old key, the old pin and the Hub URL are saved as a pending
//     revocation (nothing else has changed yet);
//  2. the enrollment is wiped, which advances the enrollment generation under
//     the cross-process lock: the running service (another process) drops its
//     connection to the old Hub within its epoch poll, and nothing it still
//     holds, such as an old connection's revoke, can touch the state after
//     this point;
//  3. the new key replaces the old one. The service is idle meanwhile (it has
//     no enrollment), so it never connects to the old Hub with the new key.
//
// A crash after step 2 leaves a Worker without an enrollment that still has the
// old key and the pending revocation; running the command again repairs it.
func RenewWorkerIdentity(ctx context.Context, e *Enrollments) (*identity.Key, error) {
	// The enrollment lock covers the whole replacement: no enrollment or
	// registration creates or replaces a key, or commits, meanwhile.
	release, err := e.lockEnrollSettled(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	k, err := identity.GenerateKey()
	if err != nil {
		return nil, fmt.Errorf("create the new Worker key: %w", err)
	}
	// The state lock (the one the connector's ratchet and welcome commits take)
	// is held from the read of the enrollment through the durable retired record
	// to the wipe: a ratchet the connector commits either lands before the read,
	// and is carried, or finds the generation moved and stores nothing.
	_, err = e.ReplaceIdentity(ctx, func(enr Enrollment, enrolled bool) error {
		if renewAfterLoad != nil {
			renewAfterLoad()
		}
		// An admission of the old key that is under way (an invitation code
		// whose welcome was lost, or a registration that waits) may have made
		// the old key known at its Hub: it is retired there like an
		// enrollment, and its resume record ends with the old key.
		var retired *RetiredIdentity
		if enrolled {
			// The Hub that authenticated this enrollment, never whatever the
			// configuration says by now.
			if enr.HubURL == "" {
				return ErrUnknownEnrollmentHub
			}
			retired = &RetiredIdentity{HubURL: enr.HubURL, Pin: enr.Pin, WorkerID: enr.WorkerID,
				MaxSerial: enr.Ratchet.MaxSerial, CertSHA256: enr.Ratchet.CertSHA256}
		} else if rec, err := e.repo.LoadEnrollResume(ctx); err == nil {
			retired = &RetiredIdentity{HubURL: rec.HubURL, Pin: identity.Pin{Pub: rec.RootPub}, MaxSerial: rec.Serial, CertSHA256: rec.CertSHA256}
		} else if !errors.Is(err, store.ErrNoEnrollResume) {
			return fmt.Errorf("read the enrollment resume record: %w", err)
		} else if rec, err := e.repo.LoadRegisterResume(ctx); err == nil {
			retired = &RetiredIdentity{HubURL: rec.HubURL, Pin: identity.Pin{Pub: rec.RootPub}, MaxSerial: rec.Serial, CertSHA256: rec.CertSHA256}
		} else if !errors.Is(err, store.ErrNoRegisterResume) {
			return fmt.Errorf("read the registration resume record: %w", err)
		}
		if retired != nil {
			switch lk, kerr := e.LoadKey(); {
			case kerr == nil:
				retired.Key, retired.RetiredAt, retired.RatchetSeeded = lk, time.Now(), true
				if err := e.RetiredStore().Add(*retired); err != nil {
					return fmt.Errorf("keep the old identity for its revocation: %w", err)
				}
			case errors.Is(kerr, ErrNoWorkerKey):
				// Nothing to authenticate a revocation with, and nobody can
				// use a key that does not exist: the identity is replaced
				// regardless.
			default:
				return fmt.Errorf("read the old Worker key: %w", kerr)
			}
		}
		// The resume records belong to the old key.
		if _, err := e.repo.DeleteEnrollResume(ctx); err != nil {
			return err
		}
		if _, err := e.repo.DeleteRegisterResume(ctx); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrUnknownEnrollmentHub) {
			return nil, ErrUnknownEnrollmentHub
		}
		return nil, err
	}
	keyInitMu.Lock()
	err = identity.SaveKey(e.KeyPath(), k)
	keyInitMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("save the new Worker key %s: %w", e.KeyPath(), err)
	}
	return k, nil
}
