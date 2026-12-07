package store

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func registerResumeOf(n byte, basis, state string) RegisterResume {
	return RegisterResume{
		HubURL: "https://hub.example", RootPub: pubKey(n), Serial: uint64(n), CertSHA256: bytes.Repeat([]byte{n}, 32),
		Basis: basis, RequestID: "req-" + string('0'+rune(n)), Nonce: bytes.Repeat([]byte{n}, 32), State: state,
	}
}

func sameRecord(a, b RegisterResume) bool {
	return a.HubURL == b.HubURL && bytes.Equal(a.RootPub, b.RootPub) && a.Serial == b.Serial && bytes.Equal(a.CertSHA256, b.CertSHA256) &&
		a.Basis == b.Basis && a.RequestID == b.RequestID && bytes.Equal(a.Nonce, b.Nonce) && a.State == b.State
}

// The resume record of a registration: saved, replaced and read back after a
// restart; an incomplete one, an unknown basis or state is refused; the table
// holds no secret.
func TestWorkerRegisterResumeRecord(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := openStore(t, dir)
	if _, err := s.LoadRegisterResume(ctx); !errors.Is(err, ErrNoRegisterResume) {
		t.Fatalf("empty: %v", err)
	}
	if err := s.SaveRegisterResume(ctx, registerResumeOf(1, RegisterBasisTLS, RegisterAwaitingLogin)); err != nil {
		t.Fatal(err)
	}
	want := registerResumeOf(2, RegisterBasisFingerprint, RegisterAwaitingApproval)
	if err := s.SaveRegisterResume(ctx, want); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s = openStore(t, dir)
	if got, err := s.LoadRegisterResume(ctx); err != nil || !sameRecord(got, want) {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
	for name, mut := range map[string]func(*RegisterResume){
		"no Hub address":    func(r *RegisterResume) { r.HubURL = " " },
		"short root":        func(r *RegisterResume) { r.RootPub = r.RootPub[:31] },
		"no serial":         func(r *RegisterResume) { r.Serial = 0 },
		"short certificate": func(r *RegisterResume) { r.CertSHA256 = r.CertSHA256[:31] },
		"unknown basis":     func(r *RegisterResume) { r.Basis = HubCheckInvite },
		"no request id":     func(r *RegisterResume) { r.RequestID = "" },
		"short nonce":       func(r *RegisterResume) { r.Nonce = r.Nonce[:31] },
		"unknown state":     func(r *RegisterResume) { r.State = "approved" },
	} {
		r := registerResumeOf(3, RegisterBasisCode, RegisterAwaitingApproval)
		mut(&r)
		if err := s.SaveRegisterResume(ctx, r); !errors.Is(err, ErrInvalidEnrollment) {
			t.Errorf("%s: %v", name, err)
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM pragma_table_info('register_resume')`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		cols = append(cols, c)
	}
	if strings.Join(cols, ",") != "id,hub_url,root_pub,serial,cert_sha256,basis,request_id,nonce,state" {
		t.Fatalf("columns %v", cols)
	}
}

// The record ends with the transaction that commits an enrollment, with a
// reset (also the one of `worker up --replace`) and with its own delete, and
// with nothing else of the enrollment API.
func TestWorkerRegisterResumeEnds(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	has := func() bool {
		t.Helper()
		_, err := s.LoadRegisterResume(ctx)
		if err != nil && !errors.Is(err, ErrNoRegisterResume) {
			t.Fatal(err)
		}
		return err == nil
	}
	save := func() {
		t.Helper()
		if err := s.SaveRegisterResume(ctx, registerResumeOf(1, RegisterBasisTLS, RegisterAwaitingApproval)); err != nil {
			t.Fatal(err)
		}
	}
	save()
	if err := s.SaveEnrollResume(ctx, enrollResumeOf(1)); err != nil || !has() {
		t.Fatalf("an enrolment resume record took the record: %v", err)
	}
	if err := s.SaveEnrollment(ctx, Enrollment{HubPub: pubKey(1), HubCheck: HubCheckTLS}); err != nil {
		t.Fatal(err)
	}
	if has() {
		t.Fatal("the record outlived the enrollment commit")
	}
	save()
	if err := s.UpdateWelcome(ctx, WelcomeInfo{WorkerID: "w"}); err != nil || !has() {
		t.Fatalf("a welcome update took the record: %v", err)
	}
	if _, err := s.ResetPairing(ctx); err != nil {
		t.Fatal(err)
	}
	if has() {
		t.Fatal("the reset kept the record")
	}
	save()
	if ok, err := s.DeleteRegisterResume(ctx); err != nil || !ok || has() {
		t.Fatalf("delete: %v, %v", ok, err)
	}
	if ok, err := s.DeleteRegisterResume(ctx); err != nil || ok {
		t.Fatalf("second delete: %v, %v", ok, err)
	}
}

// The code of a pre-registration turns the enrolment resume record into the
// record of the registration in one transaction; without that record, or for
// another root, nothing changes.
func TestWorkerRegisterFromEnrollResume(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	rec := registerResumeOf(1, RegisterBasisCode, RegisterAwaitingApproval)
	if err := s.RegisterFromEnrollResume(ctx, enrollResumeOf(1), rec); !errors.Is(err, ErrNoEnrollResume) {
		t.Fatalf("without an enrolment record: %v", err)
	}
	if err := s.SaveEnrollResume(ctx, enrollResumeOf(2)); err != nil {
		t.Fatal(err)
	}
	if err := s.RegisterFromEnrollResume(ctx, enrollResumeOf(2), rec); !errors.Is(err, ErrNoEnrollResume) {
		t.Fatalf("another root: %v", err)
	}
	if _, err := s.LoadEnrollResume(ctx); err != nil {
		t.Fatalf("the enrolment record went: %v", err)
	}
	if _, err := s.LoadRegisterResume(ctx); !errors.Is(err, ErrNoRegisterResume) {
		t.Fatalf("a record was written: %v", err)
	}
	// The record keeps its first root (v0.27.2): the exchange with root 1
	// starts over without it.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM enroll_resume`); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveEnrollResume(ctx, enrollResumeOf(1)); err != nil {
		t.Fatal(err)
	}
	other := registerResumeOf(1, RegisterBasisTLS, RegisterAwaitingApproval)
	if err := s.RegisterFromEnrollResume(ctx, enrollResumeOf(1), other); !errors.Is(err, ErrInvalidEnrollment) {
		t.Fatalf("another basis: %v", err)
	}
	// A record that another exchange replaced (another pairing id) or moved
	// on (a later certificate) since the caller read it is not converted
	// (v0.33.1, e4 followups 12).
	stale := enrollResumeOf(1)
	stale.PairingID = "9XYZ"
	if err := s.RegisterFromEnrollResume(ctx, stale, rec); !errors.Is(err, ErrNoEnrollResume) {
		t.Fatalf("another pairing id: %v", err)
	}
	stale = enrollResumeOf(1)
	stale.Serial++
	if err := s.RegisterFromEnrollResume(ctx, stale, rec); !errors.Is(err, ErrNoEnrollResume) {
		t.Fatalf("another serial: %v", err)
	}
	if err := s.RegisterFromEnrollResume(ctx, enrollResumeOf(1), rec); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadEnrollResume(ctx); !errors.Is(err, ErrNoEnrollResume) {
		t.Fatalf("the enrolment record was kept: %v", err)
	}
	if got, err := s.LoadRegisterResume(ctx); err != nil || !sameRecord(got, rec) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// A registration that the Hub ended deletes the enrolment resume record only
// when it is still the one the registration read: one that another exchange
// replaced or moved on meanwhile is kept (v0.33.1, e4 followups 12).
func TestWorkerDeleteEnrollResumeIfSame(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	cur := enrollResumeOf(1)
	if err := s.SaveEnrollResume(ctx, cur); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*EnrollResume){
		"pairing id":  func(r *EnrollResume) { r.PairingID = "9XYZ" },
		"serial":      func(r *EnrollResume) { r.Serial++ },
		"certificate": func(r *EnrollResume) { r.CertSHA256 = bytes.Repeat([]byte{9}, 32) },
		"Hub address": func(r *EnrollResume) { r.HubURL = "https://other.example" },
	} {
		stale := cur
		change(&stale)
		if ok, err := s.DeleteEnrollResumeIfSame(ctx, stale); err != nil || ok {
			t.Fatalf("another %s: deleted %v, %v", name, ok, err)
		}
		if _, err := s.LoadEnrollResume(ctx); err != nil {
			t.Fatalf("another %s: the record went: %v", name, err)
		}
	}
	if ok, err := s.DeleteEnrollResumeIfSame(ctx, cur); err != nil || !ok {
		t.Fatalf("the same record: deleted %v, %v", ok, err)
	}
	if _, err := s.LoadEnrollResume(ctx); !errors.Is(err, ErrNoEnrollResume) {
		t.Fatalf("the record was kept: %v", err)
	}
}
