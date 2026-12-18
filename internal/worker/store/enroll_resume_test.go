package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func enrollResumeOf(n byte) EnrollResume {
	return EnrollResume{
		HubURL: "https://hub.example", PairingID: "7K3Q", RootPub: pubKey(n), Serial: uint64(n),
		CertSHA256: bytes.Repeat([]byte{n}, 32),
	}
}

// The enrolment resume record of an invitation code: saved, replaced and read
// back; an incomplete one is refused; the table has no column for the code.
func TestWorkerEnrollCodeResumeRecordHoldsNoCode(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := openStore(t, dir)
	if _, err := s.LoadEnrollResume(ctx); !errors.Is(err, ErrNoEnrollResume) {
		t.Fatalf("empty: %v", err)
	}
	if err := s.SaveEnrollResume(ctx, enrollResumeOf(1)); err != nil {
		t.Fatal(err)
	}
	// The same root moves its certificate memory on; another root is refused
	// and the first record stays.
	want := enrollResumeOf(2)
	want.RootPub = pubKey(1)
	if err := s.SaveEnrollResume(ctx, want); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveEnrollResume(ctx, enrollResumeOf(4)); !errors.Is(err, ErrEnrollResumeOtherRoot) {
		t.Fatalf("a record with another root: %v", err)
	}
	_ = s.Close()
	s = openStore(t, dir)
	got, err := s.LoadEnrollResume(ctx)
	if err != nil || got.HubURL != want.HubURL || got.PairingID != want.PairingID || !bytes.Equal(got.RootPub, want.RootPub) ||
		got.Serial != want.Serial || !bytes.Equal(got.CertSHA256, want.CertSHA256) {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
	for name, mut := range map[string]func(*EnrollResume){
		"no Hub address":    func(r *EnrollResume) { r.HubURL = " " },
		"no pairing id":     func(r *EnrollResume) { r.PairingID = "" },
		"a whole code":      func(r *EnrollResume) { r.PairingID = "7K3Q9FXT" },
		"short root":        func(r *EnrollResume) { r.RootPub = r.RootPub[:31] },
		"no serial":         func(r *EnrollResume) { r.Serial = 0 },
		"short certificate": func(r *EnrollResume) { r.CertSHA256 = r.CertSHA256[:31] },
	} {
		r := enrollResumeOf(3)
		mut(&r)
		if err := s.SaveEnrollResume(ctx, r); !errors.Is(err, ErrInvalidEnrollment) {
			t.Errorf("%s: %v", name, err)
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM pragma_table_info('enroll_resume')`)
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
	if strings.Join(cols, ",") != "id,hub_url,pairing_id,root_pub,serial,cert_sha256" {
		t.Fatalf("columns %v", cols)
	}
}

// The record ends with the transaction that commits an enrollment and with a
// reset (also the one of `worker up --replace`), and with nothing else of the
// enrollment API.
func TestWorkerEnrollCodeResumeEndsWithTheEnrollmentOrAReset(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	has := func() bool {
		t.Helper()
		_, err := s.LoadEnrollResume(ctx)
		if err != nil && !errors.Is(err, ErrNoEnrollResume) {
			t.Fatal(err)
		}
		return err == nil
	}
	if err := s.SaveEnrollResume(ctx, enrollResumeOf(1)); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveEnrollment(ctx, Enrollment{HubPub: pubKey(1), HubCheck: HubCheckCode}); err != nil {
		t.Fatal(err)
	}
	if has() {
		t.Fatal("the record outlived the enrollment commit")
	}
	if err := s.SaveEnrollResume(ctx, enrollResumeOf(1)); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateWelcome(ctx, WelcomeInfo{WorkerID: "w"}); err != nil || !has() {
		t.Fatalf("a welcome update took the record: %v", err)
	}
	if _, err := s.ResetPairing(ctx); err != nil {
		t.Fatal(err)
	}
	if has() {
		t.Fatal("the reset kept the record")
	}
}

// The hub_check values code and tls are stored, set and read like the others.
func TestWorkerEnrollCodeHubCheckValues(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	for _, check := range []string{HubCheckCode, HubCheckTLS} {
		if !ValidHubCheck(check) {
			t.Fatalf("%s is not valid", check)
		}
		if err := s.SaveEnrollment(ctx, Enrollment{HubPub: pubKey(1), HubCheck: check, HubCheckAnchor: "a"}); err != nil {
			t.Fatalf("%s: %v", check, err)
		}
		got, err := s.LoadEnrollment(ctx)
		if err != nil || got.HubCheck != check || got.HubCheckAt.IsZero() || got.HubCheckAnchor != "a" {
			t.Fatalf("%s: %+v, %v", check, got, err)
		}
		if q, err := s.HubQuarantined(ctx); err != nil || q {
			t.Fatalf("%s: quarantined %v, %v", check, q, err)
		}
	}
	if err := s.SetHubCheck(ctx, pubKey(1), HubCheckCode, "a"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.LoadEnrollment(ctx); got.HubCheck != HubCheckCode {
		t.Fatalf("after SetHubCheck: %+v", got)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE hub_enrollment SET hub_check = 'other'`); err == nil {
		t.Fatal("the table takes a hub_check value it does not know")
	}
}

// Migration 0015 rebuilds hub_enrollment with the wider hub_check: a v0.26.0
// database keeps its enrollment, every column of it, the rows that depend on
// it, and the triggers that clean them up.
func TestWorkerEnrollCodeMigrationKeepsTheEnrollment(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	old := openStore(t, dir, WithMigrations(v0210Migrations(t), migrationsDir))
	if _, err := old.db.ExecContext(ctx,
		`INSERT INTO hub_enrollment (id, hub_pub, pin_seq, worker_id, worker_name, owner, kind, preview_only, enrolled_at,
		   updated_at, max_serial, cert_sha256, hub_check, hub_check_at, hub_check_anchor, hub_check_lineage, usage_policy,
		   usage_hub_policy, usage_required, owner_id)
		 VALUES (1, ?, 3, 'w-1', 'box', 'alice', 'private', 1, 10, 20, 7, ?, 'fingerprint', 30, 'anchor', 'l1 l2', 1, 1, 0, 'u-1')`,
		[]byte(pubKey(1)), bytes.Repeat([]byte{9}, 32)); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO usage_native (session_name, native_id, observed_at, body) VALUES ('s', 'n', 1, '{}')`,
		`INSERT INTO usage_native_events (event_id, at, body) VALUES ('e', 1, '{}')`,
		`INSERT INTO usage_registration_intent (id, server, expected_pin, worker_id, owner, expires_at) VALUES (1, 'h', 'p', 'w-1', 'alice', 1)`,
		`INSERT INTO harness_events (session, pane, created, pid, birth, harness, native, kind, entity, registry, at)
		 VALUES ('s', '%1', 1, 1, 'b', 'claude', 'n', 'session_start', 'e', 'r', 1)`,
		`INSERT INTO harness_titles (session, pane, created, harness, native, title, at) VALUES ('s', '%1', 1, 'claude', 'n', 't', 1)`,
	} {
		if _, err := old.db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const row = `SELECT quote(hub_pub)||pin_seq||worker_id||worker_name||owner||kind||preview_only||enrolled_at||updated_at||
		max_serial||quote(cert_sha256)||hub_check||hub_check_at||hub_check_anchor||hub_check_lineage||usage_policy||
		usage_hub_policy||usage_required||owner_id FROM hub_enrollment`
	var before string
	if err := old.db.QueryRowContext(ctx, row).Scan(&before); err != nil {
		t.Fatal(err)
	}
	_ = old.Close()

	s := openStore(t, dir)
	var after string
	if err := s.db.QueryRowContext(ctx, row).Scan(&after); err != nil || after != before {
		t.Fatalf("enrollment after the migration:\n%s\nwant\n%s (%v)", after, before, err)
	}
	count := func(table string) int {
		t.Helper()
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	dependents := []string{"usage_native", "usage_native_events", "usage_registration_intent", "harness_events", "harness_titles"}
	for _, table := range dependents {
		if count(table) != 1 {
			t.Fatalf("the migration lost the row of %s", table)
		}
	}
	const expectedTriggers = "harness_reset,harness_titles_reset,harness_updates_hub_change,harness_updates_hub_reset,usage_baseline_revoked,usage_binding_changed,usage_intent_reset,usage_maintenance_reset,usage_maintenance_revoke,usage_native_reset"
	var triggers string
	if err := s.db.QueryRowContext(ctx, `SELECT group_concat(name, ',') FROM (
 SELECT name FROM sqlite_master WHERE type='trigger' AND tbl_name='hub_enrollment' ORDER BY name
)`).Scan(&triggers); err != nil || triggers != expectedTriggers {
		t.Fatalf("triggers on hub_enrollment = %q, %v; want %q", triggers, err, expectedTriggers)
	}
	// Verify the cleanup behavior: a removal empties every dependent table,
	// and a new owner withdraws the explicit usage choice.
	if _, err := s.WipeEnrollment(ctx); err != nil {
		t.Fatal(err)
	}
	for _, table := range dependents {
		if n := count(table); n != 0 {
			t.Fatalf("%s kept %d rows after the enrollment was removed", table, n)
		}
	}
	if err := s.SaveEnrollment(ctx, Enrollment{HubPub: pubKey(2), WorkerID: "w-2", Owner: "alice", HubCheck: HubCheckCode}); err != nil {
		t.Fatal(fmt.Errorf("hub_check code after the migration: %w", err))
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE hub_enrollment SET usage_policy = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE hub_enrollment SET owner = 'bob'`); err != nil {
		t.Fatal(err)
	}
	var policy int
	if err := s.db.QueryRowContext(ctx, `SELECT usage_policy FROM hub_enrollment`).Scan(&policy); err != nil || policy != 0 {
		t.Fatalf("usage_policy after a new owner: %d, %v", policy, err)
	}
}

// The certificate memory of the record never goes back under the same root:
// a delayed attempt with a lower serial, or another certificate at the same
// serial, keeps the stored record.
func TestWorkerEnrollCodeResumeSerialOnlyGoesUp(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	newer := enrollResumeOf(1)
	newer.Serial = 5
	if err := s.SaveEnrollResume(ctx, newer); err != nil {
		t.Fatal(err)
	}
	older := enrollResumeOf(1)
	older.Serial = 4
	older.CertSHA256 = bytes.Repeat([]byte{4}, 32)
	if err := s.SaveEnrollResume(ctx, older); !errors.Is(err, ErrEnrollResumeOlderCert) {
		t.Fatalf("lower serial: %v", err)
	}
	other := newer
	other.CertSHA256 = bytes.Repeat([]byte{9}, 32)
	if err := s.SaveEnrollResume(ctx, other); !errors.Is(err, ErrEnrollResumeOlderCert) {
		t.Fatalf("same serial, other certificate: %v", err)
	}
	if err := s.SaveEnrollResume(ctx, newer); err != nil {
		t.Fatalf("the same record again: %v", err)
	}
	got, err := s.LoadEnrollResume(ctx)
	if err != nil || got.Serial != 5 || !bytes.Equal(got.CertSHA256, newer.CertSHA256) {
		t.Fatalf("got %+v, %v; want serial 5", got, err)
	}
}
