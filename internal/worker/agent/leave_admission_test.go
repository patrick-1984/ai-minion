package agent

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// lostWelcomeDialer authenticates the Hub, lets the enroller record it, and
// then loses the connection after the secret, as when the Hub stored the
// Worker and its welcome never arrived; with welcome set it answers it.
type lostWelcomeDialer struct {
	pin     identity.Pin
	rt      transport.Ratchet
	welcome bool
}

func (d *lostWelcomeDialer) Enroll(_ context.Context, p InviteParams) (*InviteOutcome, error) {
	if p.BeforeSecret == nil {
		return nil, errors.New("the enroller records no Hub before the secret")
	}
	if err := p.BeforeSecret(d.pin, d.rt); err != nil {
		return nil, err
	}
	if !d.welcome {
		return nil, proto.NewError(proto.CodeInternal, "connection lost after the secret")
	}
	return &InviteOutcome{Pin: d.pin, Ratchet: d.rt, Welcome: HubWelcome{
		Type: proto.TypeWelcome, WorkerID: "w-1", Name: "pi", Owner: "alice", Kind: "private",
	}}, nil
}

func inviteOnce(t *testing.T, r *resetRig, d InviteDialer) error {
	t.Helper()
	invite, _ := newInviteKey(t)
	e, err := NewInviteEnroller(InviteEnrollerConfig{State: r.enr, Dialer: d, HubURL: "https://hub.example:8443", Attempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.Enroll(context.Background(), invite)
	return err
}

// A1-20: an invitation key enrollment whose welcome was lost may have made
// the key a Worker at its Hub. The Hub was recorded before the secret left,
// so a reset tells that Hub, authenticated by the root of the handshake.
func TestWorkerLeaveResetCoversAnInvitationKeyEnrollmentWhoseWelcomeWasLost(t *testing.T) {
	r := newResetRig(t)
	hub, _ := identity.GenerateKey()
	d := &lostWelcomeDialer{pin: identity.Pin{Pub: hub.Public()}, rt: transport.Ratchet{Root: hub.Public(), MaxSerial: 4, CertSHA256: make([]byte, 32)}}
	if err := inviteOnce(t, r, d); err == nil {
		t.Fatal("the enrollment succeeded without a welcome")
	}
	key, err := r.enr.LoadKey()
	if err != nil {
		t.Fatal(err)
	}
	rep := r.resetLeaving()
	if !slices.Equal(rep.Leaving, []string{string(key.Fingerprint())}) {
		t.Fatalf("report = %+v", rep)
	}
	p, _ := NewRetiredStore(r.dir).List()
	if len(p) != 1 || p[0].HubURL != "https://hub.example:8443" || string(p[0].Pin.Pub) != string(hub.Public()) ||
		p[0].MaxSerial != 4 || !p[0].EnrollPending {
		t.Fatalf("pending = %+v", p)
	}
	if _, err := os.Stat(filepath.Join(r.dir, EnrollmentAdmissionFile)); !os.IsNotExist(err) {
		t.Fatalf("the record of the Hub stayed after the reset: %v", err)
	}
}

// The commit of the enrollment ends the record: the enrollment holds its Hub.
func TestInvitationKeyEnrollmentCommitEndsTheHubRecord(t *testing.T) {
	r := newResetRig(t)
	hub, _ := identity.GenerateKey()
	d := &lostWelcomeDialer{pin: identity.Pin{Pub: hub.Public()}, rt: transport.Ratchet{Root: hub.Public(), MaxSerial: 1, CertSHA256: make([]byte, 32)}, welcome: true}
	if err := inviteOnce(t, r, d); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.dir, EnrollmentAdmissionFile)); !os.IsNotExist(err) {
		t.Fatalf("the record of the Hub stayed after the commit: %v", err)
	}
}

// A1-20: a pairing of a release up to 0.29 whose welcome was lost keeps only
// its pair_resume record (the root, no address): a reset tells the Hub of the
// config file, which must prove that root.
func TestWorkerLeaveResetCoversALegacyPairingWhoseWelcomeWasLost(t *testing.T) {
	r := newResetRig(t)
	key, err := r.enr.LoadOrCreateKey()
	if err != nil {
		t.Fatal(err)
	}
	hub, _ := identity.GenerateKey()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(r.dir, store.DBFile)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO pair_resume (id, code, pairing_id, expires_at, root_pub, serial, cert_sha256) VALUES (1, 'x', 'p', 1, ?, 2, ?)`,
		[]byte(hub.Public()), make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	cfg, err := config.LoadFile(filepath.Join(r.dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Set(config.KeyServer, "https://legacy.example")
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	rep := r.resetLeaving()
	if !slices.Equal(rep.Leaving, []string{string(key.Fingerprint())}) {
		t.Fatalf("report = %+v", rep)
	}
	p, _ := NewRetiredStore(r.dir).List()
	if len(p) != 1 || p[0].HubURL != "https://legacy.example" || string(p[0].Pin.Pub) != string(hub.Public()) || p[0].MaxSerial != 2 || !p[0].EnrollPending {
		t.Fatalf("pending = %+v", p)
	}
}

// A key renewal that fails after the point where it used to remove the record
// of the Hub of a lost-welcome admission keeps that record: it unstages the
// retirement, so the record is the only one of the Hub that may know the key,
// and a later reset still tells that Hub.
func TestFailedRenewalKeepsTheRecordOfTheAdmittingHub(t *testing.T) {
	r := newResetRig(t)
	hub, _ := identity.GenerateKey()
	d := &lostWelcomeDialer{pin: identity.Pin{Pub: hub.Public()}, rt: transport.Ratchet{Root: hub.Public(), MaxSerial: 4, CertSHA256: make([]byte, 32)}}
	if err := inviteOnce(t, r, d); err == nil {
		t.Fatal("the enrollment succeeded without a welcome")
	}
	key, err := r.enr.LoadKey()
	if err != nil {
		t.Fatal(err)
	}
	// A damaged pending update record makes the wipe fail.
	pending := filepath.Join(r.dir, pendingFile)
	if err := os.WriteFile(pending, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RenewWorkerIdentity(context.Background(), r.enr); err == nil {
		t.Fatal("the renewal succeeded with a failing wipe")
	}
	if _, err := os.Stat(filepath.Join(r.dir, EnrollmentAdmissionFile)); err != nil {
		t.Fatalf("the record of the admitting Hub is gone after a failed renewal: %v", err)
	}
	if err := os.Remove(pending); err != nil {
		t.Fatal(err)
	}
	rep := r.resetLeaving()
	if !slices.Equal(rep.Leaving, []string{string(key.Fingerprint())}) {
		t.Fatalf("report = %+v", rep)
	}
	p, _ := NewRetiredStore(r.dir).List()
	if len(p) != 1 || p[0].HubURL != "https://hub.example:8443" || !p[0].EnrollPending {
		t.Fatalf("pending = %+v", p)
	}
}

// A renewal that commits ends the record with the old key.
func TestRenewalEndsTheRecordOfTheAdmittingHub(t *testing.T) {
	r := newResetRig(t)
	hub, _ := identity.GenerateKey()
	d := &lostWelcomeDialer{pin: identity.Pin{Pub: hub.Public()}, rt: transport.Ratchet{Root: hub.Public(), MaxSerial: 4, CertSHA256: make([]byte, 32)}}
	if err := inviteOnce(t, r, d); err == nil {
		t.Fatal("the enrollment succeeded without a welcome")
	}
	if _, err := RenewWorkerIdentity(context.Background(), r.enr); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.dir, EnrollmentAdmissionFile)); !os.IsNotExist(err) {
		t.Fatalf("the record of the Hub stayed after the renewal: %v", err)
	}
	if p, _ := NewRetiredStore(r.dir).List(); len(p) != 1 || p[0].HubURL != "https://hub.example:8443" {
		t.Fatalf("pending = %+v", p)
	}
}
