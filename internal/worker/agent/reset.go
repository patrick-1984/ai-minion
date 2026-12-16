package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/presence"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// This file is Story 4.10 on the Worker: the two ways a pairing ends (AD-9,
// R94, R81). A signed live revoke from the Hub ([Connector.HandleRevoke]) and
// the operator's `minion worker reset` ([ResetWorker]).

// ---- live revoke ------------------------------------------------------------

// revokeOpName names the answer of a live revoke in its op.result frame.
const revokeOpName = "revoke"

// revokeTimeout bounds each read of a control stream and the wipe it causes.
const revokeTimeout = 10 * time.Second

// ErrRevokeRejected is returned by [Connector.HandleRevoke] for a revoke that
// the pinned Hub key did not sign for this connection, a malformed one, and a
// revoke whose wipe did not happen. Nothing was deleted then.
var ErrRevokeRejected = errors.New("agent: the revoke was not accepted; nothing was deleted")

type revokeFrame struct {
	Type string       `json:"type"`
	Sig  identity.B64 `json:"sig"`
}

// IsRevokeFrame reports whether the first frame of an op stream is a revoke
// (as opposed to an op.request). The op server of Story 5.2 uses it to hand
// such a stream to [Connector.HandleRevoke] instead of the executor.
func IsRevokeFrame(raw json.RawMessage) bool {
	var f struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(raw, &f) == nil && f.Type == proto.TypeRevoke
}

// HandleRevoke handles a revoke frame that the Hub sent over the live
// connection l, as the first frame of an op stream (AD-9). Only a signature by
// the operational key of this connection's certificate with purpose "revoke" over the transcript hash of this
// very connection wipes the pairing; anything else is ignored and logged and
// the Worker keeps its state. The wipe is the one of the revoke that answers a
// connect: pin and enrollment go, the key pair, the share selection, the
// session counter and the tmux sessions stay. The connector then ends the
// connection by itself, because the enrollment changed, and idles until it is
// enrolled again.
//
// confirm, when not nil, is called once the signature is valid and before the
// pairing is deleted, because deleting ends the connection: the op server
// answers the Hub with [RevokeAck] there. Should the wipe then fail, the Hub
// has still removed the Worker, so the next connect is answered with the
// revoke again.
func (c *Connector) HandleRevoke(l *Link, raw json.RawMessage, confirm func()) error {
	var f revokeFrame
	if err := json.Unmarshal(raw, &f); err != nil || f.Type != proto.TypeRevoke || len(f.Sig) == 0 {
		c.log.Warn("ignored a malformed revoke frame; nothing was deleted")
		return ErrRevokeRejected
	}
	// A revoke at or after the certificate's not_after is not applied: the
	// session closes and the pairing stays (section 11.3).
	if l.Expired() {
		c.log.Warn("ignored a revoke that arrived at or after the Hub certificate's not_after; nothing was deleted")
		return ErrRevokeRejected
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(l.ctx), revokeTimeout)
	defer cancel()
	// The deadline is read again inside the enrollment guard, right before the
	// wipe: the signature check, the acknowledgement and the wait for the lock
	// all happen after the check above.
	live := func() bool { return !guardFrom(l.ctx).check() }
	if err := identity.Verify(l.opPub, identity.PurposeRevoke, l.transcript, f.Sig); err != nil {
		// Let applyRevoke log and record the refusal.
		c.applyRevoke(ctx, l.gen, l.opPub, l.transcript, f.Sig, live)
		return ErrRevokeRejected
	}
	if confirm != nil {
		confirm()
	}
	if wiped, _ := c.applyRevoke(ctx, l.gen, l.opPub, l.transcript, f.Sig, live); !wiped {
		return ErrRevokeRejected
	}
	return nil
}

// RevokeAck is the frame a Worker answers a valid live revoke with. The Hub
// counts only this frame as the Worker's confirmation.
func RevokeAck() map[string]string {
	return map[string]string{"type": proto.TypeOpResult, "op": revokeOpName}
}

// ServeRevokes is a [LinkHandler] that serves live revokes on its own: it
// accepts the op streams of the link, reads the first frame of each and
// handles a revoke; every other stream is refused with unsupported_op. Use it
// through [Connector.OnLink] only on a Worker that has no op server, because
// both would accept the same streams. The op server (Story 5.2) calls
// [IsRevokeFrame] and [Connector.HandleRevoke] itself.
//
// A Worker that has no handler for the live revoke is still revoked: the Hub
// ends the connection of a removed Worker, and the answer to the reconnect is
// the signed revoke of the tombstone (AD-9).
func (c *Connector) ServeRevokes(l *Link) {
	for {
		st, err := l.Session.Accept(l.Context())
		if err != nil {
			return
		}
		go c.serveControlStream(l, st)
	}
}

func (c *Connector) serveControlStream(l *Link, st *transport.Stream) {
	defer func() { _ = st.Close() }()
	_ = st.SetReadDeadline(time.Now().Add(revokeTimeout))
	raw, err := st.ReadFrame()
	if err != nil {
		return
	}
	_ = st.SetDeadline(time.Now().Add(revokeTimeout))
	if !IsRevokeFrame(raw) {
		_ = st.WriteFrame(proto.NewError(proto.CodeUnsupportedOp, "this Worker serves no op streams yet").Frame())
		return
	}
	answered := false
	err = c.HandleRevoke(l, raw, func() {
		answered = st.WriteFrame(RevokeAck()) == nil
	})
	if err != nil && !answered {
		_ = st.WriteFrame(proto.NewError(proto.CodeForbidden, "the revoke is not valid for this connection").Frame())
	}
}

// ---- reset ------------------------------------------------------------------

// ResetConfigKeys are the keys that `minion worker reset` removes from the
// config file: the local policy (preview_only, share_existing) and the Hub
// settings (server, hub_ca_file, hub_insecure) that the first-run wizard asks
// for again. Machine settings (state directory, tmux socket, name, logging)
// stay. Values given by flag or environment are not in the file and cannot be
// reset from here.
var ResetConfigKeys = []string{
	config.KeyPreviewOnly, config.KeyShareExisting,
	config.KeyServer, config.KeyHubCAFile, config.KeyHubInsecure,
}

// ResetStore is the persistence port of [ResetWorker]; *store.Store
// implements it.
type ResetStore interface {
	// ResetPairing deletes the pin, the enrollment and the share selection
	// in one transaction and keeps everything else.
	ResetPairing(ctx context.Context) (store.PairingReset, error)
	// LoadEnrollment reads the enrollment ([LeavingIdentity]); it returns
	// store.ErrNotEnrolled when there is none.
	LoadEnrollment(ctx context.Context) (store.Enrollment, error)
}

var _ ResetStore = (*store.Store)(nil)

// ResetOptions configure [ResetWorker].
type ResetOptions struct {
	// StateDir holds worker.key and the config file. Required.
	StateDir string
	// ConfigPath is the config file; empty means <StateDir>/config.json.
	ConfigPath string
	// Store is the Worker state. Required.
	Store ResetStore
	// Enrollments, when set, is told about the wipe, so that a connector in
	// the same process drops its connection and idles at once. `minion worker
	// reset` runs in another process and leaves it nil: it refuses while a
	// Worker answers on its local control socket, so no connection is alive.
	Enrollments *Enrollments
	// RetireReason, when set, makes the reset tell the old Hub (P6): before
	// anything is deleted, the enrolled identity is kept as a pending
	// revocation with this reason ([LeavingIdentity]), which the caller and the
	// Worker service's [Retirer] carry out. `minion worker reset` sets
	// ops.RetireReasonReset. `worker up --replace` leaves it empty: it keeps
	// the old identity itself, held back while the replacement can still roll
	// back and bring the old Worker back ([ReplaceBackupSuffix]).
	RetireReason string
	// EnrollmentLock, when set, is the enrollment lock of StateDir that the
	// caller holds (`worker up --replace` holds it across the preparation of
	// the new profile); the reset then does not take it again.
	EnrollmentLock *EnrollmentLock
}

// ResetReport says what [ResetWorker] removed.
type ResetReport struct {
	// WasEnrolled is true when a Hub pin and enrollment existed.
	WasEnrolled bool
	// ShareCleared is true when a share selection existed.
	ShareCleared bool
	// KeyDeleted is true when a key pair existed.
	KeyDeleted bool
	// ConfigKeys are the keys removed from the config file, sorted.
	ConfigKeys []string
	// Leaving are the fingerprints of the identities that became pending
	// revocations ([ResetOptions.RetireReason]): the one this reset kept, and
	// any that an earlier, interrupted reset left staged. Empty when none.
	Leaving []string
}

// Nothing reports whether the Worker was already in the unconfigured state.
func (r ResetReport) Nothing() bool {
	return !r.WasEnrolled && !r.ShareCleared && !r.KeyDeleted && len(r.ConfigKeys) == 0
}

// ResetWorker returns the Worker to the unconfigured state (R81, AD-9): it
// deletes the key pair, the pin and the enrollment, the share selection and
// the local policy, so that the next `minion worker up` runs the wizard. It
// keeps the tmux sessions (it never talks to tmux), the session counter, the
// result cache and the local audit.
//
// The steps are ordered so that a failure half way is safe and a second run
// finishes the job: the database first (without an enrollment the connector
// does not dial), then the config file, the key last. Every step is
// idempotent. With [ResetOptions.RetireReason] the identity is first kept as a
// staged revocation, and [settleStaged] makes it pending once the pairing
// deletion committed and the key is gone, so that the old Hub removes the
// Worker; a re-enrollment creates a new Worker with a new key.
//
// The whole reset holds the enrollment lock (lock 1 of the hierarchy in
// enrollment_epoch.go) from the capture of the identity through the deletion
// of the key and the settlement: no enrollment can load the old key, or
// create a new one, in between.
func ResetWorker(ctx context.Context, o ResetOptions) (rep ResetReport, err error) {
	if o.StateDir == "" || o.Store == nil {
		return rep, errors.New("agent: reset needs the state directory and the Worker state")
	}
	path := o.ConfigPath
	if path == "" {
		path = filepath.Join(o.StateDir, "config.json")
	}
	// An unreadable config file stops the reset before anything is deleted.
	cfg, err := config.LoadFile(path)
	if err != nil {
		return rep, fmt.Errorf("read the config file: %w", err)
	}
	if o.EnrollmentLock == nil {
		release, err := lockEnrollment(ctx, filepath.Join(o.StateDir, enrollLockName))
		if err != nil {
			return rep, err
		}
		defer release()
	}
	if o.RetireReason != "" {
		// Whatever happens below, what is staged is settled against the
		// state the reset leaves: an identity still enrolled is unstaged, any
		// other becomes pending once its key is gone. This includes what an
		// earlier, interrupted reset staged.
		defer func() {
			act, serr := settleStaged(ctx, o.Store, o.StateDir)
			rep.Leaving = append(rep.Leaving, act...)
			if serr != nil {
				err = errors.Join(err, fmt.Errorf("keep the old identity for its revocation at the Hub: %w", serr))
			}
		}()
	}
	// The capture of the identity and the deletion of the pairing run under
	// the enrollment state lock and advance the generation first: a pairing
	// that committed before is captured, one that started before cannot commit
	// afterwards (CommitIf).
	guard := o.Enrollments
	if repo, ok := o.Store.(EnrollmentRepo); ok && guard == nil {
		guard = NewEnrollments(repo, o.StateDir)
	}
	locked := func(fn func() error) error { return fn() }
	if guard != nil {
		locked = func(fn func() error) error {
			return guard.locked(ctx, func() error {
				if err := guard.bumpLocked(); err != nil {
					return err
				}
				return fn()
			})
		}
	}
	if err := locked(func() error { return resetPairing(ctx, o, &rep) }); err != nil {
		return rep, err
	}
	if o.Enrollments != nil {
		if _, err := o.Enrollments.Wipe(ctx); err != nil { // already gone; this advances the generation
			return rep, fmt.Errorf("reset the enrollment state: %w", err)
		}
	}
	if rep.ConfigKeys, err = clearConfigKeys(cfg, ResetConfigKeys); err != nil {
		return rep, err
	}

	keyPath := filepath.Join(o.StateDir, WorkerKeyFile)
	switch err := removeDurably(keyPath); {
	case err == nil:
		rep.KeyDeleted = true
	case errors.Is(err, fs.ErrNotExist):
	default:
		return rep, fmt.Errorf("delete the Worker key %s: %w", keyPath, err)
	}
	// The record of a removed pairing goes last: while the old Worker key
	// exists, an invitation of the removed Hub could restore its Worker row.
	if err := ClearForgottenHubs(o.StateDir); err != nil {
		return rep, err
	}
	return rep, nil
}

// resetPairing is the part of [ResetWorker] that stages the identity (P6) and
// deletes the pairing; it fills rep. The caller holds the enrollment locks.
func resetPairing(ctx context.Context, o ResetOptions, rep *ResetReport) error {
	// The old Hub is told (P6): the identity is kept durably before anything
	// is deleted, and a failure to keep it stops the reset here. It is staged:
	// nothing acts on it until [settleStaged] finds the pairing deleted and
	// the key gone, so an interrupted reset never revokes an enrollment that
	// stays.
	if o.RetireReason != "" {
		rec, ok, err := LeavingIdentity(ctx, o.Store, o.StateDir, o.RetireReason)
		if err != nil {
			return err
		}
		if ok {
			if err := NewRetiredStore(o.StateDir).Stage(rec); err != nil {
				return fmt.Errorf("keep the old identity for its revocation at the Hub: %w", err)
			}
		}
	}
	// The record of an invitation key enrollment under way belongs to the
	// old key: it was kept above when the reset tells the old Hub.
	if err := clearAdmission(o.StateDir); err != nil {
		return err
	}
	// The published presence record and usage document of this profile go
	// first: the owner data they carry must not outlive the pairing, whatever
	// fails later, and a second run finishes the job.
	if l, err := presenceLayout(o.StateDir); err == nil {
		if err := presence.ClearProfile(l); err != nil {
			return fmt.Errorf("remove the published presence files: %w", err)
		}
	}
	// A reset during an update trial: a rollback must not restore the
	// deleted pairing from the pre-migration database (rollbackTrustHold).
	if err := protectEnrollmentFromRollback(o.StateDir); err != nil {
		return err
	}
	pr, err := o.Store.ResetPairing(ctx)
	if err != nil {
		return fmt.Errorf("reset the Worker state: %w", err)
	}
	rep.WasEnrolled, rep.ShareCleared = pr.Enrollment, pr.Share
	// The Hub policy of the device belonged to that pairing (D10).
	ForgetHubPolicy(o.StateDir)
	return nil
}

// removeDurably deletes the file at path and syncs its directory (best
// effort), so that the deletion survives a crash before anything that relies
// on it is written.
func removeDurably(path string) error {
	if err := os.Remove(path); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// LeavingIdentity returns the identity enrolled in the state directory
// stateDir, whose enrollment repo reads, as a pending revocation with reason
// (P6): the key, the pin, the Hub address the enrollment recorded and the
// certificate ratchet. Without an enrollment, the resume record of an
// enrollment in progress (its welcome may have been lost after the Hub stored
// the Worker) gives the address, the Hub root and the ratchet. ok is false when
// there is nothing to revoke: neither of them, no key, or an enrollment that
// recorded no Hub address (no other
// address is known to be the Hub that holds the key, see
// [RenewWorkerIdentity]).
func LeavingIdentity(ctx context.Context, repo interface {
	LoadEnrollment(ctx context.Context) (store.Enrollment, error)
}, stateDir, reason string) (rec RetiredIdentity, ok bool, err error) {
	files := &Enrollments{stateDir: stateDir} // only its files are read
	row, err := repo.LoadEnrollment(ctx)
	hubURL, pending := "", false
	switch {
	case errors.Is(err, store.ErrNotEnrolled):
		// An enrollment with an invitation code whose welcome was lost, or a
		// registration that waits or whose welcome was lost: the Hub may
		// hold the Worker already, and the resume record has its address and
		// the Hub root that admission accepted.
		res, ok, err := admissionUnderWay(ctx, repo, stateDir)
		if err == nil && !ok {
			res, ok, err = legacyPairingUnderWay(ctx, repo, stateDir)
		}
		if err != nil || !ok {
			return RetiredIdentity{}, false, err
		}
		row = store.Enrollment{HubPub: res.Pin.Pub, MaxSerial: res.MaxSerial, CertSHA256: res.CertSHA256}
		hubURL, pending = res.HubURL, true
	case err != nil:
		return RetiredIdentity{}, false, fmt.Errorf("read the enrollment: %w", err)
	default:
		// A missing address is an enrollment that recorded none; a failed
		// read stops the caller before anything is deleted.
		if hubURL, err = files.readHubURL(); err != nil {
			return RetiredIdentity{}, false, err
		}
	}
	if hubURL == "" {
		return RetiredIdentity{}, false, nil
	}
	k, err := files.LoadKey()
	if errors.Is(err, ErrNoWorkerKey) {
		return RetiredIdentity{}, false, nil
	}
	if err != nil {
		return RetiredIdentity{}, false, err
	}
	return RetiredIdentity{
		Key: k, HubURL: hubURL, Pin: identity.Pin{Pub: row.HubPub, Seq: row.PinSeq}, WorkerID: row.WorkerID,
		MaxSerial: row.MaxSerial, CertSHA256: row.CertSHA256, RatchetSeeded: true,
		RetiredAt: time.Now(), Reason: reason, EnrollPending: pending,
	}, true, nil
}

// legacyPairingUnderWay returns the pairing of a release up to 0.29 whose
// welcome may have been lost (its pair_resume record, A1-20) as a revocation
// without a key. That record holds the root the pairing authenticated but no
// address: the Hub address of the config file of stateDir is used, and the
// retirement reaches the Hub only when it proves that root there.
func legacyPairingUnderWay(ctx context.Context, repo any, stateDir string) (rec RetiredIdentity, ok bool, err error) {
	rr, has := repo.(interface {
		LoadPairResume(ctx context.Context) (store.PairResume, error)
	})
	if !has {
		return RetiredIdentity{}, false, nil
	}
	r, err := rr.LoadPairResume(ctx)
	if errors.Is(err, store.ErrNoPairResume) {
		return RetiredIdentity{}, false, nil
	}
	if err != nil {
		return RetiredIdentity{}, false, fmt.Errorf("read the pairing resume record: %w", err)
	}
	cfg, err := config.LoadFile(filepath.Join(stateDir, "config.json"))
	if err != nil {
		return RetiredIdentity{}, false, fmt.Errorf("read the config file: %w", err)
	}
	hubURL, _, _ := cfg.Lookup(config.KeyServer)
	if hubURL == "" {
		return RetiredIdentity{}, false, nil
	}
	return RetiredIdentity{HubURL: hubURL, Pin: identity.Pin{Pub: r.RootPub}, MaxSerial: r.Serial, CertSHA256: r.CertSHA256,
		EnrollPending: true}, true, nil
}

// ReconcileStagedRevocations settles the staged revocations that an
// interrupted `minion worker reset` left in stateDir ([RetiredStore.Stage]),
// against the enrollment that repo reads ([settleStaged]). It takes the
// enrollment lock of stateDir for that; a caller that holds it calls
// settleStaged.
func ReconcileStagedRevocations(ctx context.Context, repo interface {
	LoadEnrollment(ctx context.Context) (store.Enrollment, error)
}, stateDir string) error {
	release, err := lockEnrollment(ctx, filepath.Join(stateDir, enrollLockName))
	if err != nil {
		return err
	}
	defer release()
	_, err = settleStaged(ctx, repo, stateDir)
	return err
}

// settleStaged is the one place where a staged revocation is settled, and
// the only one that makes a staged revocation pending. The caller holds the
// enrollment lock (lock 1 in enrollment_epoch.go), so no enrollment loads or
// creates a key meanwhile; every path that does settles first
// ([Enrollments.lockEnrollSettled], the invitation-key hook, the connector
// start). It can run any number of times:
//
//   - an identity that is still enrolled (or still enrolling) with the
//     present Worker key is unstaged: its reset never committed;
//   - the present Worker key of an identity that is no longer in use is
//     deleted first (its reset committed but stopped before), and only then
//     is the record made pending, so that a crash in between leaves the
//     staged record for the next run;
//   - any other staged identity becomes pending.
//
// While an enrollment exists but its key cannot be read, nothing is changed.
// It returns the fingerprints that became pending.
func settleStaged(ctx context.Context, repo interface {
	LoadEnrollment(ctx context.Context) (store.Enrollment, error)
}, stateDir string) (activated []string, err error) {
	rs := NewRetiredStore(stateDir)
	fps, err := rs.staged()
	if err != nil || len(fps) == 0 {
		return nil, err
	}
	inUse, err := identityInUse(ctx, repo)
	if err != nil {
		return nil, err
	}
	files := &Enrollments{stateDir: stateDir}
	current := ""
	switch k, err := files.LoadKey(); {
	case errors.Is(err, ErrNoWorkerKey):
		if inUse {
			return nil, nil
		}
	case err != nil:
		return nil, err
	default:
		current = string(k.Fingerprint())
	}
	var errs []error
	for _, fp := range fps {
		switch {
		case inUse && fp == current:
			errs = append(errs, rs.Unstage(fp))
			continue
		case fp == current:
			if err := removeDurably(files.KeyPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, fmt.Errorf("delete the Worker key of a completed reset: %w", err))
				continue
			}
		}
		if err := rs.Activate(fp); err != nil {
			errs = append(errs, err)
			continue
		}
		activated = append(activated, fp)
	}
	return activated, errors.Join(errs...)
}

// identityInUse reports whether the Worker key is in use by an enrollment or
// by an admission in progress (the resume record of an invitation code
// exchange or of a registration); [store.Store.ResetPairing] deletes them all
// in one transaction.
func identityInUse(ctx context.Context, repo interface {
	LoadEnrollment(ctx context.Context) (store.Enrollment, error)
}) (bool, error) {
	switch _, err := repo.LoadEnrollment(ctx); {
	case err == nil:
		return true, nil
	case !errors.Is(err, store.ErrNotEnrolled):
		return false, fmt.Errorf("read the enrollment: %w", err)
	}
	if rr, ok := repo.(interface {
		LoadEnrollResume(ctx context.Context) (store.EnrollResume, error)
	}); ok {
		switch _, err := rr.LoadEnrollResume(ctx); {
		case err == nil:
			return true, nil
		case !errors.Is(err, store.ErrNoEnrollResume):
			return false, fmt.Errorf("read the enrollment resume record: %w", err)
		}
	}
	if rr, ok := repo.(interface {
		LoadRegisterResume(ctx context.Context) (store.RegisterResume, error)
	}); ok {
		switch _, err := rr.LoadRegisterResume(ctx); {
		case err == nil:
			return true, nil
		case !errors.Is(err, store.ErrNoRegisterResume):
			return false, fmt.Errorf("read the registration resume record: %w", err)
		}
	}
	return false, nil
}

// ErrAdmissionsAtTwoHubs refuses to replace or delete the Worker key while
// both an invitation code exchange and a registration of that key are under
// way with different Hubs: a pending revocation names one Hub, so the key
// could stay valid at the other.
var ErrAdmissionsAtTwoHubs = errors.New("an enrollment with an invitation code and a registration of the current Worker key are both " +
	"under way, with different Hubs, so the old key could not be revoked at both; nothing was changed. Let one of them finish " +
	"or end, then run the command again")

// admissionUnderWay returns the Hub of an admission of the current Worker key
// that is under way, read from its resume record (an invitation code exchange,
// enroll_resume, or a registration, register_resume), as a revocation without
// a key: the Hub address, the root it accepted and its certificate memory,
// marked EnrollPending. ok is false when there is none. Both records naming
// different Hubs (address or root) is [ErrAdmissionsAtTwoHubs].
func admissionUnderWay(ctx context.Context, repo any, stateDir string) (rec RetiredIdentity, ok bool, err error) {
	var found []RetiredIdentity
	if rr, has := repo.(interface {
		LoadEnrollResume(ctx context.Context) (store.EnrollResume, error)
	}); has {
		switch r, err := rr.LoadEnrollResume(ctx); {
		case err == nil:
			found = append(found, RetiredIdentity{HubURL: r.HubURL, Pin: identity.Pin{Pub: r.RootPub}, MaxSerial: r.Serial,
				CertSHA256: r.CertSHA256, EnrollPending: true})
		case !errors.Is(err, store.ErrNoEnrollResume):
			return RetiredIdentity{}, false, fmt.Errorf("read the enrollment resume record: %w", err)
		}
	}
	if rr, has := repo.(interface {
		LoadRegisterResume(ctx context.Context) (store.RegisterResume, error)
	}); has {
		switch r, err := rr.LoadRegisterResume(ctx); {
		case err == nil:
			found = append(found, RetiredIdentity{HubURL: r.HubURL, Pin: identity.Pin{Pub: r.RootPub}, MaxSerial: r.Serial,
				CertSHA256: r.CertSHA256, EnrollPending: true})
		case !errors.Is(err, store.ErrNoRegisterResume):
			return RetiredIdentity{}, false, fmt.Errorf("read the registration resume record: %w", err)
		}
	}
	if len(found) == 0 {
		// An invitation key enrollment whose welcome was lost (A1-20). Its
		// record may also stay from an attempt that the Hub refused, so it
		// counts only when no other admission is under way.
		return admissionInFiles(stateDir)
	}
	for _, f := range found[1:] {
		if !sameHubAddress(found[0].HubURL, f.HubURL) || !bytes.Equal(found[0].Pin.Pub, f.Pin.Pub) {
			return RetiredIdentity{}, false, ErrAdmissionsAtTwoHubs
		}
	}
	return found[0], true, nil
}

// clearConfigKeys removes keys from the loaded config file and reports the
// ones that were present. A missing file, or one without these keys, is left
// alone: reset never creates a config file.
func clearConfigKeys(f *config.ConfigFile, keys []string) ([]string, error) {
	var removed []string
	for _, k := range keys {
		if _, ok, _ := f.Lookup(k); ok {
			f.Delete(k)
			removed = append(removed, k)
		}
	}
	if hadPendingJoin := f.ClearPendingJoin(); len(removed) == 0 && !hadPendingJoin {
		return nil, nil
	}
	sort.Strings(removed)
	if err := f.Save(); err != nil {
		return nil, fmt.Errorf("write the config file: %w", err)
	}
	return removed, nil
}
