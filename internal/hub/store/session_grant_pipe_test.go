package store

import (
	"database/sql"
	"errors"
	"testing"
	"time"
)

// The pipe box (v0.34.0): Control, one named source session, not tied, set by
// an administrator; the table refuses every other shape.
func TestSessionGrantPipeRules(t *testing.T) {
	f := newGrantFixture(t)
	ctx := t.Context()
	pipe := f.adminGrant("boss")
	pipe.Pipe = true
	// An owner may not switch it on, even on a grant between their Workers.
	own := f.ownerGrant("boss")
	own.Level, own.Pipe = 3, true
	if _, err := f.s.PutSessionGrant(ctx, own, 0, GrantWrite{ActorID: "alice"}); !errors.Is(err, ErrGrantAuthority) {
		t.Fatalf("owner sets the pipe: %v", err)
	}
	if _, err := f.s.PutSessionGrant(ctx, own, 0, GrantWrite{ActorID: f.admin}); err != nil {
		t.Fatalf("administrator sets the pipe on an owner grant: %v", err)
	}
	g := f.put(t, pipe)
	if !g.Pipe || g.ConvertedFrom != "" {
		t.Fatalf("created = %+v", g)
	}
	for name, bad := range map[string]SessionGrantRow{
		"view": func() SessionGrantRow { r := f.adminGrant("v"); r.Level, r.Pipe = 1, true; return r }(),
		"worker": func() SessionGrantRow {
			r := f.adminGrant("")
			r.SourceScope, r.Pipe = GrantSourceWorker, true
			return r
		}(),
		"tied": func() SessionGrantRow {
			r := f.adminGrant("tied")
			r.SourceIncarnation, r.Pipe = "inc-1", true
			return r
		}(),
		"everyone": func() SessionGrantRow {
			r := f.adminGrant("")
			r.SourceScope, r.Pipe = GrantSourceEveryone, true
			return r
		}(),
	} {
		if _, err := f.s.PutSessionGrant(ctx, bad, 0, GrantWrite{ActorID: f.admin}); !errors.Is(err, ErrGrantInvalid) {
			t.Errorf("%s with the pipe: %v", name, err)
		}
	}
	// The table check holds for any writer.
	if _, err := f.s.DB().ExecContext(ctx, `UPDATE session_grant SET level = 2 WHERE id = ?`, g.ID); err == nil {
		t.Fatal("the table let a pipe grant drop below Control")
	}
	// A change that keeps the box (an older client sends no pipe member: the
	// handler keeps the stored value) needs no administrator role again, an
	// owner cannot switch it on, and a level below Control is refused while
	// the box stays on.
	ownerOff := f.put(t, func() SessionGrantRow { r := f.ownerGrant("o2"); r.Level = 3; return r }())
	on := ownerOff
	on.Pipe, on.UpdatedAt = true, 0
	if _, err := f.s.PutSessionGrant(ctx, on, ownerOff.Revision, GrantWrite{ActorID: "alice"}); !errors.Is(err, ErrGrantAuthority) {
		t.Fatalf("owner switches the pipe on: %v", err)
	}
	on2, err := f.s.PutSessionGrant(ctx, on, ownerOff.Revision, GrantWrite{ActorID: f.admin})
	if err != nil || !on2.Pipe {
		t.Fatalf("administrator switches the pipe on: %+v, %v", on2, err)
	}
	keep := on2
	keep.Note = "kept"
	kept, err := f.s.PutSessionGrant(ctx, keep, on2.Revision, GrantWrite{ActorID: "alice"})
	if err != nil || !kept.Pipe || kept.Note != "kept" {
		t.Fatalf("owner edits a pipe grant: %+v, %v", kept, err)
	}
	lower := kept
	lower.Level = 2
	if _, err := f.s.PutSessionGrant(ctx, lower, kept.Revision, GrantWrite{ActorID: "alice"}); !errors.Is(err, ErrGrantInvalid) {
		t.Fatalf("a lower level with the box on: %v", err)
	}
	lower.Pipe = false
	if got, err := f.s.PutSessionGrant(ctx, lower, kept.Revision, GrantWrite{ActorID: "alice"}); err != nil || got.Pipe || got.Level != 2 {
		t.Fatalf("a lower level without the box: %+v, %v", got, err)
	}
	// Tying a grant to a terminal clears the box.
	tied, err := f.s.BindSessionGrant(ctx, g.ID, "inc-9", g.Revision, GrantWrite{ActorID: f.admin})
	if err != nil || tied.Pipe || !tied.Tied() {
		t.Fatalf("tie clears the pipe: %+v, %v", tied, err)
	}
}

// A converted grant and an ordinary grant for one pair both exist; two
// ordinary grants for one pair do not.
func TestConvertedAndOrdinaryGrantForOnePair(t *testing.T) {
	f := newGrantFixture(t)
	ctx := t.Context()
	g := f.adminGrant("boss")
	conv := g
	conv.ID, conv.ConvertedFrom, conv.Pipe = ConvertedGrantID(g.SourceWorkerID, "boss", "", g.TargetWorkerID, g.TargetSession), GrantConvertedFromMaster, true
	conv.SourceScope = GrantSourceSession
	if err := f.s.Tx(ctx, func(tx *sql.Tx) error { return insertSessionGrant(ctx, tx, conv, 1, 1) }); err != nil {
		t.Fatal(err)
	}
	plain := f.put(t, g)
	if plain.ConvertedFrom != "" || plain.Pipe {
		t.Fatalf("ordinary grant = %+v", plain)
	}
	if _, err := f.s.PutSessionGrant(ctx, g, 0, GrantWrite{ActorID: f.admin}); !errors.Is(err, ErrGrantExists) {
		t.Fatalf("second ordinary grant: %v", err)
	}
	// A person cannot write a converted grant.
	forged := f.adminGrant("x")
	forged.ConvertedFrom = GrantConvertedFromMaster
	got := f.put(t, forged)
	if got.ConvertedFrom != "" {
		t.Fatalf("a person wrote a converted grant: %+v", got)
	}
	rows, err := f.s.SessionGrantsFor(ctx, g.SourceWorkerID, "boss")
	if err != nil || len(rows) != 2 {
		t.Fatalf("grants of the pair = %+v, %v", rows, err)
	}
}

// A grant tied to one terminal ends when the enrollment key of its source
// Worker changes; the other grants of the Worker stay.
func TestTiedGrantEndsWithTheEnrollmentKey(t *testing.T) {
	f := newGrantFixture(t)
	ctx := t.Context()
	plain := f.put(t, f.adminGrant("boss"))
	tiedRow := f.ownerGrant("boss")
	tiedRow.SourceIncarnation = "inc-1"
	tied := f.put(t, tiedRow)
	f.exec(t, `UPDATE workers SET worker_pub = ? WHERE id = ?`, []byte("another key of thirty-two bytes!"), f.a.ID)
	if _, err := f.s.SessionGrant(ctx, tied.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("tied grant after the key change: %v", err)
	}
	if _, err := f.s.SessionGrant(ctx, plain.ID); err != nil {
		t.Fatalf("plain grant after the key change: %v", err)
	}
	var n int
	if err := f.s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE action = 'grant.end' AND grant_id = ?
		AND detail = 'cause=enrollment_changed'`, tied.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit rows of the end = %d, %v", n, err)
	}
}

// Tying several grants of one session is all or nothing.
func TestBindSessionGrantsAllOrNothing(t *testing.T) {
	f := newGrantFixture(t)
	ctx := t.Context()
	a := f.put(t, f.ownerGrant("boss"))
	b := f.put(t, f.adminGrant("boss"))
	other := f.put(t, f.adminGrant("other"))
	if _, err := f.s.BindSessionGrants(ctx, []GrantRef{{a.ID, a.Revision}, {b.ID, b.Revision + 1}}, "inc-1", GrantWrite{ActorID: f.admin}); !errors.Is(err, ErrGrantRevision) {
		t.Fatalf("stale second revision: %v", err)
	}
	if got, _ := f.s.SessionGrant(ctx, a.ID); got.Tied() {
		t.Fatal("the first grant was tied although the second failed")
	}
	if _, err := f.s.BindSessionGrants(ctx, []GrantRef{{a.ID, a.Revision}, {other.ID, other.Revision}}, "inc-1", GrantWrite{ActorID: f.admin}); !errors.Is(err, ErrGrantInvalid) {
		t.Fatalf("grants of two sessions: %v", err)
	}
	rows, err := f.s.BindSessionGrants(ctx, []GrantRef{{a.ID, a.Revision}, {b.ID, b.Revision}}, "inc-1", GrantWrite{ActorID: f.admin})
	if err != nil || len(rows) != 2 || !rows[0].Tied() || !rows[1].Tied() {
		t.Fatalf("tie both = %+v, %v", rows, err)
	}
	// alice owns a's Workers but not b's target: she cannot tie b.
	if _, err := f.s.BindSessionGrants(ctx, []GrantRef{{a.ID, rows[0].Revision}, {b.ID, rows[1].Revision}}, "", GrantWrite{ActorID: "alice"}); !errors.Is(err, ErrGrantAuthority) {
		t.Fatalf("untie a grant of another owner: %v", err)
	}
}

// An approval of a converted grant that gave nothing before the conversion
// is a new decision of the approving administrator: the grant stands on that
// administrator from then on, also between two Workers of one owner, and a
// demotion of that administrator suspends it again.
func TestApproveConvertedOwnerRuleGrantStandsOnTheAdministrator(t *testing.T) {
	f := newGrantFixture(t)
	ctx := t.Context()
	at := int64(5)
	g := f.ownerGrant("boss")
	g.ID, g.SourceScope, g.Level, g.ConvertedFrom, g.SuspendedAt, g.SuspendCause = NewID(), GrantSourceSession, 3,
		GrantConvertedFromMaster, &at, SuspendCauseConvertedOwnerRule
	if err := f.s.Tx(ctx, func(tx *sql.Tx) error { return insertSessionGrant(ctx, tx, g, 1, 1) }); err != nil {
		t.Fatal(err)
	}
	got, err := f.s.ApproveSessionGrant(ctx, g.ID, 1, GrantWrite{ActorID: f.admin})
	if err != nil || got.Authority != GrantAuthorityAdmin || got.GrantedBy != f.admin || got.SuspendedAt != nil {
		t.Fatalf("approved = %+v, %v", got, err)
	}
	f.exec(t, `DELETE FROM user_roles WHERE user_id = ? AND role = 'admin'`, f.admin)
	if after, _ := f.s.SessionGrant(ctx, g.ID); after.SuspendedAt == nil {
		t.Fatalf("the approved grant outlived its administrator: %+v", after)
	}
}

// An owner may not keep an administrator's pipe box for longer than the
// administrator decided; a shorter end is fine.
func TestOwnerCannotExtendAPipeGrant(t *testing.T) {
	f := newGrantFixture(t)
	ctx := t.Context()
	exp := int64(time.Now().Add(time.Hour).UnixMilli())
	row := f.ownerGrant("boss")
	row.Level, row.Pipe, row.ExpiresAt = 3, true, &exp
	g, err := f.s.PutSessionGrant(ctx, row, 0, GrantWrite{ActorID: f.admin})
	if err != nil {
		t.Fatal(err)
	}
	later := exp + 3_600_000
	longer := g
	longer.ExpiresAt = &later
	if _, err := f.s.PutSessionGrant(ctx, longer, g.Revision, GrantWrite{ActorID: "alice"}); !errors.Is(err, ErrGrantAuthority) {
		t.Fatalf("owner extends the pipe: %v", err)
	}
	none := g
	none.ExpiresAt = nil
	if _, err := f.s.PutSessionGrant(ctx, none, g.Revision, GrantWrite{ActorID: "alice"}); !errors.Is(err, ErrGrantAuthority) {
		t.Fatalf("owner removes the end of the pipe: %v", err)
	}
	earlier := exp - 60_000
	shorter := g
	shorter.ExpiresAt = &earlier
	if got, err := f.s.PutSessionGrant(ctx, shorter, g.Revision, GrantWrite{ActorID: "alice"}); err != nil || !got.Pipe {
		t.Fatalf("owner shortens the pipe: %+v, %v", got, err)
	}
}
