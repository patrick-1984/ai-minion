package store

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"testing"
	"time"
)

// TestWorkerMapLogRows: a row of the policy log keeps what it was given and
// the time of the store clock; the list is newest first.
func TestWorkerMapLogRows(t *testing.T) {
	ctx := context.Background()
	clk := newFakeClock()
	s := openStore(t, t.TempDir(), WithClock(clk.Now))

	if rows, err := s.ListPolicyLog(ctx, 10); err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("empty list = %v, %v; want empty non-nil", rows, err)
	}
	applied := PolicyLogRow{Serial: math.MaxInt64, MapSHA256: bytes.Repeat([]byte{1}, 32), Sig: bytes.Repeat([]byte{2}, 64),
		CertSerial: 7, Verdict: PolicyApplied, Summary: "first map since the Worker started: 0 peers, 1 users, 0 API keys"}
	if err := s.AppendPolicyLog(ctx, applied); err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Second)
	// A refused map whose frame could not be read has no serial, hash or
	// signature.
	if err := s.AppendPolicyLog(ctx, PolicyLogRow{Verdict: PolicyRefused, Summary: "the policy.map frame cannot be read"}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListPolicyLog(ctx, 10)
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	if r := rows[0]; r.Verdict != PolicyRefused || r.Serial != 0 || r.MapSHA256 != nil || r.Sig != nil || r.CertSerial != 0 ||
		!r.ReceivedAt.Equal(clk.Now()) {
		t.Fatalf("newest row = %+v", r)
	}
	r := rows[1]
	if r.Verdict != PolicyApplied || r.Serial != applied.Serial || !bytes.Equal(r.MapSHA256, applied.MapSHA256) ||
		!bytes.Equal(r.Sig, applied.Sig) || r.CertSerial != 7 || r.Summary != applied.Summary ||
		!r.ReceivedAt.Equal(clk.Now().Add(-time.Second)) {
		t.Fatalf("oldest row = %+v", r)
	}
	if one, _ := s.ListPolicyLog(ctx, 1); len(one) != 1 || one[0].ID != rows[0].ID {
		t.Fatalf("limit 1 = %+v", one)
	}

	for name, bad := range map[string]PolicyLogRow{
		"no verdict":       {Summary: "x"},
		"unknown verdict":  {Verdict: "ignored"},
		"serial too large": {Verdict: PolicyApplied, Serial: math.MaxInt64 + 1},
		"cert too large":   {Verdict: PolicyApplied, CertSerial: math.MaxUint64},
		"short hash":       {Verdict: PolicyApplied, MapSHA256: []byte{1}},
		"short signature":  {Verdict: PolicyApplied, Sig: []byte{1}},
	} {
		if err := s.AppendPolicyLog(ctx, bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestWorkerMapLogKeepsTheNewest1000: the policy log keeps the newest
// PolicyLogCap rows.
func TestWorkerMapLogKeepsTheNewest1000(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	if PolicyLogCap != 1000 {
		t.Fatalf("PolicyLogCap = %d, want 1000", PolicyLogCap)
	}
	for i := 1; i <= PolicyLogCap+5; i++ {
		if err := s.AppendPolicyLog(ctx, PolicyLogRow{Serial: uint64(i), Verdict: PolicyApplied, Summary: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := s.DB().QueryRow(`SELECT count(*) FROM policy_log`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != PolicyLogCap {
		t.Fatalf("rows = %d, want %d", n, PolicyLogCap)
	}
	rows, err := s.ListPolicyLog(ctx, 0)
	if err != nil || len(rows) != PolicyLogCap {
		t.Fatalf("list = %d rows, %v", len(rows), err)
	}
	if rows[0].Serial != PolicyLogCap+5 || rows[len(rows)-1].Serial != 6 {
		t.Fatalf("kept serials %d .. %d, want %d .. 6", rows[len(rows)-1].Serial, rows[0].Serial, PolicyLogCap+5)
	}
}
