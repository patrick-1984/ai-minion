package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRDPPinSurvivesRestartWithAuditAndOwnerFences(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	owner, session := NewID(), NewID()
	exec := func(stmt string, args ...any) {
		t.Helper()
		if _, err := st.db.ExecContext(ctx, stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO users (id,username,created_at,updated_at) VALUES (?,'operator',1,1)", owner)
	exec("INSERT INTO user_roles(user_id,role,source) VALUES (?,'admin','local')", owner)
	exec("INSERT INTO sessions(id,token_hash,user_id,credential_version,created_at,expires_at) VALUES (?,'fixture',?,1,?,?)", session, owner, time.Now().UnixMilli(), time.Now().Add(time.Hour).UnixMilli())
	blank := RDPPin{Address: "desktop.test:3389"}
	preferred := RDPPin{Address: blank.Address, Fingerprint: strings.Repeat("b", 64), Security: "nla"}
	stop := errors.New("audit unavailable")
	if _, err = st.ChangeRDPPin(ctx, owner, session, blank, preferred, func(Execer) error { return stop }); !errors.Is(err, stop) {
		t.Fatal("ignored failed audit")
	}
	if v, err := st.RDPPin(ctx, owner, blank.Address); err != nil || v != blank {
		t.Fatal("pin committed without audit")
	}
	calls := 0
	audit := func(ex Execer) error {
		calls++
		return st.InsertAudit(ctx, ex, AuditRow{ID: NewID(), Actor: owner, Action: "rdp.trust", Outcome: "success"})
	}
	pin, err := st.ChangeRDPPin(ctx, owner, session, blank, preferred, audit)
	if err != nil || pin.Revision == "" {
		t.Fatalf("save: %v", err)
	}
	if same, err := st.ChangeRDPPin(ctx, owner, session, pin, preferred, audit); err != nil || same != pin || calls != 1 {
		t.Fatal("unchanged trust wrote a new revision")
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if pins, err := st.RDPPins(ctx, owner); err != nil || len(pins) != 1 || pins[0] != pin {
		t.Fatal("restart lost trust")
	}
	if pins, err := st.RDPPins(ctx, NewID()); err != nil || len(pins) != 0 {
		t.Fatal("trust crossed owners")
	}
	if _, err := st.ChangeRDPPin(ctx, owner, session, blank, preferred, audit); !errors.Is(err, ErrRDPTrustChanged) {
		t.Fatal("stale comparison committed")
	}
	lower := preferred
	lower.Security = "tls"
	if _, err := st.ChangeRDPPin(ctx, owner, session, pin, lower, audit); !errors.Is(err, ErrRDPTrustChanged) {
		t.Fatal("same leaf lowered NLA requirement")
	}
	exec("UPDATE users SET credential_version=credential_version+1 WHERE id=?", owner)
	if _, err := st.ChangeRDPPin(ctx, owner, session, pin, blank, audit); !errors.Is(err, ErrRDPAccess) {
		t.Fatal("expired credentials changed trust")
	}
}

func TestRDPActiveChecksCurrentAdminSession(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	at := time.Now()
	u, id, target := NewID(), NewID(), NewID()
	run := func(stmt string, args ...any) {
		t.Helper()
		if _, err := st.db.ExecContext(ctx, stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	run("INSERT INTO users (id,username,created_at,updated_at) VALUES (?,'operator',1,1),(?,'target',1,1)", u, target)
	run("INSERT INTO sessions(id,token_hash,user_id,credential_version,created_at,expires_at) VALUES (?,'fixture',?,1,?,?)", id, u, at.UnixMilli(), at.Add(time.Hour).UnixMilli())
	check := func(want bool, now time.Time) {
		t.Helper()
		if active, err := st.RDPActive(ctx, u, id, now); err != nil || active != want {
			t.Fatalf("active=%v want=%v err=%v", active, want, err)
		}
	}
	check(false, at)
	run("INSERT INTO user_roles(user_id,role,source) VALUES (?,'admin','local')", u)
	check(true, at)
	check(false, at.Add(time.Hour))
	run("INSERT INTO act_as_sessions(session_id,actor_id,target_id,started_at,expires_at) VALUES (?,?,?,?,?)", id, u, target, at.UnixMilli(), at.Add(time.Minute).UnixMilli())
	check(false, at)
	check(true, at.Add(2*time.Minute))
	run("UPDATE users SET must_change_password=1 WHERE id=?", u)
	check(false, at.Add(2*time.Minute))
}
