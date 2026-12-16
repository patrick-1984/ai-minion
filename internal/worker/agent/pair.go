package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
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

// ErrAdmissionKeyMissing refuses a key renewal while an admission of the
// Worker key is under way (its resume record exists) but the key file is
// missing: the Hub may already admit that key, so the record that names the
// Hub to revoke it at is kept.
var ErrAdmissionKeyMissing = errors.New("an enrollment or registration of this Worker is under way, but its key is missing on this " +
	"machine, so it cannot be revoked at that Hub; nothing was changed. Remove this Worker at that Hub if it is listed there, " +
	"then run minion worker reset")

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
// the Hub of that record ([ErrAdmissionsAtTwoHubs] when both records name
// different Hubs, [ErrAdmissionKeyMissing] when its key is missing); the
// resume records end with the old key. The tmux
// sessions, the share selection and the session counter stay.
//
// The steps run in this order, each safe to repeat after a crash:
//
//  1. the old key, the old pin and the Hub URL are staged as a revocation
//     that nothing acts on yet (nothing else has changed yet); a failure
//     before the wipe below unstages it;
//  2. the enrollment is wiped, which advances the enrollment generation under
//     the cross-process lock: the running service (another process) drops its
//     connection to the old Hub within its epoch poll, and nothing it still
//     holds, such as an old connection's revoke, can touch the state after
//     this point;
//  3. the staged revocation becomes pending ([settleStaged]: the old key
//     file goes first), and the new key replaces the old one. The service is idle meanwhile (it has
//     no enrollment), so it never connects to the old Hub with the new key.
//
// A crash after step 2 leaves a Worker without an enrollment that still has the
// old key and the pending revocation; running the command again repairs it.
func RenewWorkerIdentity(ctx context.Context, e *Enrollments) (*identity.Key, error) {
	return RenewConfirmedIdentity(ctx, e, nil)
}

// ConfirmedIdentity is the Worker identity a person agreed to replace at the
// question of `minion worker up --new-key`: whether the Worker was enrolled
// then and, if so, the Hub root it was enrolled with and the fingerprint of
// its key.
type ConfirmedIdentity struct {
	Enrolled       bool
	Root           ed25519.PublicKey
	KeyFingerprint string
}

// ErrIdentityChangedSinceConfirmed refuses a key renewal whose Worker identity
// is no longer the one the person confirmed.
var ErrIdentityChangedSinceConfirmed = errors.New("the enrollment of this Worker changed after the question of --new-key, so its " +
	"key was not replaced; nothing was changed. Run the command again to be asked")

// RenewConfirmedIdentity is [RenewWorkerIdentity] for the identity the person
// confirmed: under the enrollment lock, the enrollment and the key must still
// be that identity, or nothing is changed
// ([ErrIdentityChangedSinceConfirmed]). A nil confirmed checks nothing.
func RenewConfirmedIdentity(ctx context.Context, e *Enrollments, confirmed *ConfirmedIdentity) (*identity.Key, error) {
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
	staged := ""
	_, err = e.ReplaceIdentity(ctx, func(enr Enrollment, enrolled bool) error {
		if renewAfterLoad != nil {
			renewAfterLoad()
		}
		if confirmed != nil {
			if err := e.matchConfirmed(*confirmed, enr, enrolled); err != nil {
				return err
			}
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
		} else if rec, ok, err := admissionUnderWay(ctx, e.repo, e.stateDir); err != nil {
			return err
		} else if ok {
			retired = &rec
		}
		if retired != nil {
			switch lk, kerr := e.LoadKey(); {
			case kerr == nil:
				retired.Key, retired.RetiredAt, retired.RatchetSeeded = lk, time.Now(), true
				// Staged: nothing acts on it until the wipe below committed
				// and [settleStaged] activates it, so a renewal that fails
				// from here on never revokes the enrollment that stays.
				if err := e.RetiredStore().Stage(*retired); err != nil {
					return fmt.Errorf("keep the old identity for its revocation: %w", err)
				}
				staged = retired.Fingerprint()
			case errors.Is(kerr, ErrNoWorkerKey) && enrolled:
				// Nothing to authenticate a revocation with, and nobody can
				// use a key that does not exist: the identity is replaced
				// regardless.
			case errors.Is(kerr, ErrNoWorkerKey):
				// The Hub may admit the key of this admission, and a copy of
				// it may exist elsewhere: its record stays.
				return ErrAdmissionKeyMissing
			default:
				return fmt.Errorf("read the old Worker key: %w", kerr)
			}
		}
		// The resume records belong to the old key. The admission file goes
		// only once the wipe committed (below): until then it may be the only
		// record of the Hub that admitted the old key, and a renewal that
		// fails here unstages the retirement.
		if _, err := e.repo.DeleteEnrollResume(ctx); err != nil {
			return err
		}
		if _, err := e.repo.DeleteRegisterResume(ctx); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrIdentityChangedSinceConfirmed) {
			return nil, ErrIdentityChangedSinceConfirmed
		}
		if staged != "" {
			// The enrollment or the admission stays: so does its key.
			_ = e.RetiredStore().Unstage(staged)
		}
		if errors.Is(err, ErrUnknownEnrollmentHub) {
			return nil, ErrUnknownEnrollmentHub
		}
		return nil, err
	}
	// The identity is wiped and the retirement staged: the record of the old
	// key's admission is no longer needed. The wipe has committed, so a failed
	// removal must not stop the renewal halfway (no enrollment and no new
	// key). A record left behind is harmless: the next enrollment commit or
	// reset removes it, and at most it retires the new, unused key at that Hub.
	_ = clearAdmission(e.stateDir)
	if staged != "" {
		// The old identity is no longer in use: the old key file goes and the
		// revocation becomes pending.
		if _, err := settleStaged(ctx, e.repo, e.stateDir); err != nil {
			return nil, fmt.Errorf("keep the old identity for its revocation: %w", err)
		}
	}
	keyInitMu.Lock()
	err = identity.SaveKey(e.KeyPath(), k)
	keyInitMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("save the new Worker key %s: %w", e.KeyPath(), err)
	}
	return k, nil
}

// matchConfirmed reports [ErrIdentityChangedSinceConfirmed] when the
// enrollment enr (enrolled) and the Worker key are not the identity c.
func (e *Enrollments) matchConfirmed(c ConfirmedIdentity, enr Enrollment, enrolled bool) error {
	if enrolled != c.Enrolled {
		return ErrIdentityChangedSinceConfirmed
	}
	if !enrolled {
		return nil
	}
	k, err := e.LoadKey()
	if err != nil || !bytes.Equal(enr.Pin.Pub, c.Root) || string(k.Fingerprint()) != c.KeyFingerprint {
		return ErrIdentityChangedSinceConfirmed
	}
	return nil
}

// ConfirmIdentity returns the identity of the Worker in e as the person is
// asked about it ([ConfirmedIdentity]).
func ConfirmIdentity(ctx context.Context, e *Enrollments) (ConfirmedIdentity, error) {
	enr, enrolled, err := e.Load(ctx)
	if err != nil || !enrolled {
		return ConfirmedIdentity{}, err
	}
	c := ConfirmedIdentity{Enrolled: true, Root: enr.Pin.Pub}
	if k, err := e.LoadKey(); err == nil {
		c.KeyFingerprint = string(k.Fingerprint())
	} else if !errors.Is(err, ErrNoWorkerKey) {
		return ConfirmedIdentity{}, err
	}
	return c, nil
}
