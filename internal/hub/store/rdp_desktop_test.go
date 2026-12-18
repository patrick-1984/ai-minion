package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

type desktopStoreFixture struct {
	t                *testing.T
	st               *Store
	dir              string
	owner, session   string
	other, otherSess string
	source, member   string
	noAudit          func(Execer, RDPDesktop) error
	noGrantAudit     func(Execer, RDPDesktopGrant) error
	sampleDefinition RDPDesktop
	ctx              context.Context
}

func newDesktopStoreFixture(t *testing.T) *desktopStoreFixture {
	t.Helper()
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f := &desktopStoreFixture{t: t, st: st, dir: dir, ctx: t.Context(), owner: NewID(), session: NewID(), other: NewID(), otherSess: NewID(), member: NewID(),
		noAudit: func(Execer, RDPDesktop) error { return nil }, noGrantAudit: func(Execer, RDPDesktopGrant) error { return nil },
		sampleDefinition: RDPDesktop{Address: "desktop.example:3389", Username: "fixture", Width: 1440, Height: 900}}
	for _, u := range []struct{ id, name, role, session string }{{f.owner, "operator", "admin", f.session}, {f.other, "second-admin", "admin", f.otherSess}, {f.member, "member", "user", ""}} {
		f.exec("INSERT INTO users (id,username,created_at,updated_at) VALUES (?,?,1,1)", u.id, u.name)
		f.exec("INSERT INTO user_roles(user_id,role,source) VALUES (?,?,'local')", u.id, u.role)
		if u.session != "" {
			f.exec("INSERT INTO sessions(id,token_hash,user_id,credential_version,created_at,expires_at) VALUES (?,?,?,1,?,?)", u.session, u.session, u.id, time.Now().UnixMilli(), time.Now().Add(time.Hour).UnixMilli())
		}
	}
	f.source = f.worker("source", f.member, "approved")
	return f
}

func (f *desktopStoreFixture) exec(stmt string, args ...any) {
	f.t.Helper()
	if _, err := f.st.db.ExecContext(f.ctx, stmt, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *desktopStoreFixture) worker(name, owner, approval string) string {
	f.t.Helper()
	key, err := identity.GenerateKey()
	if err != nil {
		f.t.Fatal(err)
	}
	id := NewID()
	if err := f.st.InsertWorker(f.ctx, nil, WorkerRow{ID: id, Pub: key.Public(), Name: name, OwnerID: owner, Kind: WorkerKindPrivate, CreatedAt: time.Now().UnixMilli()}); err != nil {
		f.t.Fatal(err)
	}
	f.exec("UPDATE workers SET approval=? WHERE id=?", approval, id)
	return id
}

// epoch is the current enrollment generation of a Worker, as the Access
// form shows it.
func (f *desktopStoreFixture) epoch(worker string) *int64 {
	var e int64
	_ = f.st.db.QueryRowContext(f.ctx, "SELECT rdp_epoch FROM workers WHERE id=?", worker).Scan(&e)
	return &e
}

func (f *desktopStoreFixture) save(address string) RDPDesktop {
	f.t.Helper()
	def := f.sampleDefinition
	def.Address = address
	d, created, err := f.st.SaveRDPDesktop(f.ctx, f.owner, f.session, NewID(), "", def, f.noAudit)
	if err != nil || !created {
		f.t.Fatalf("save %s: %v", address, err)
	}
	return d
}

func TestRDPDesktopSaveIsIdempotentAndNamed(t *testing.T) {
	f := newDesktopStoreFixture(t)
	key := NewID()
	audits := 0
	audit := func(Execer, RDPDesktop) error { audits++; return nil }
	first, created, err := f.st.SaveRDPDesktop(f.ctx, f.owner, f.session, key, "", f.sampleDefinition, audit)
	if err != nil || !created || audits != 1 {
		t.Fatalf("first save: %v", err)
	}
	again, created, err := f.st.SaveRDPDesktop(f.ctx, f.owner, f.session, key, "", f.sampleDefinition, audit)
	if err != nil || created || again.ID != first.ID || audits != 1 {
		t.Fatal("a retried save created a second registration")
	}
	changed := f.sampleDefinition
	changed.Username = "someone-else"
	if _, _, err := f.st.SaveRDPDesktop(f.ctx, f.owner, f.session, key, "", changed, audit); !errors.Is(err, ErrRDPDesktopSaveConflict) {
		t.Fatal("one save key named two definitions")
	}
	second := f.save("desktop.example:3389")
	six := f.save("[2001:db8::7]:3390")
	names := map[string]bool{}
	for _, d := range []RDPDesktop{first, second, six} {
		if !ops.ValidWorkerName(d.Name) || names[d.Name] {
			t.Fatalf("invalid or repeated generated name %q", d.Name)
		}
		names[d.Name] = true
	}
	if first.Name != "operator-rdp-desktop-example" || second.Name != "operator-rdp-desktop-example-2" || six.Name != "operator-rdp-2001-db8-7-3390" {
		t.Fatalf("unexpected names %q %q %q", first.Name, second.Name, six.Name)
	}
	// A name a real Worker already uses is skipped.
	f.worker("operator-rdp-desktop-example-3", f.owner, "approved")
	if third := f.save("desktop.example"); third.Name != "operator-rdp-desktop-example-4" {
		t.Fatalf("desktop took an enrolled Worker's name: %q", third.Name)
	}
	if list, err := f.st.RDPDesktops(f.ctx, f.owner); err != nil || len(list) != 4 {
		t.Fatalf("listed %d desktops: %v", len(list), err)
	}
	// The table has no place for a secret.
	rows, err := f.st.db.QueryContext(f.ctx, `SELECT name FROM pragma_table_info('rdp_desktops') UNION ALL SELECT name FROM pragma_table_info('rdp_desktop_grants')`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var column string
		if err := rows.Scan(&column); err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"pass", "secret", "sealed", "credential", "token", "hash"} {
			if strings.Contains(column, secret) {
				t.Fatalf("column %q could hold a credential", column)
			}
		}
	}
}

func TestRDPDesktopOwnerAuthorityIsFenced(t *testing.T) {
	f := newDesktopStoreFixture(t)
	d := f.save("desktop.example")
	current := func() bool {
		t.Helper()
		ok, err := f.st.RDPDesktopCurrent(f.ctx, d.ID, d.Revision, d.Authority)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !current() {
		t.Fatal("a fresh desktop is not current")
	}
	// The owner is fixed: no reassignment, at the database boundary.
	if _, err := f.st.db.ExecContext(f.ctx, "UPDATE rdp_desktops SET owner_id=? WHERE id=?", f.other, d.ID); err == nil || !strings.Contains(err.Error(), "rdp_desktop_owner_fixed") {
		t.Fatalf("reassignment was accepted: %v", err)
	}
	// A foreign administrator and an act-as browser cannot change it.
	if _, err := f.st.ChangeRDPDesktop(f.ctx, f.other, f.otherSess, d.ID, false, f.noAudit); !errors.Is(err, ErrRDPAccess) {
		t.Fatal("a foreign administrator paused the desktop")
	}
	f.exec("INSERT INTO act_as_sessions(session_id,actor_id,target_id,started_at,expires_at) VALUES (?,?,?,?,?)", f.session, f.owner, f.member, time.Now().UnixMilli(), time.Now().Add(time.Hour).UnixMilli())
	if _, _, err := f.st.SaveRDPDesktop(f.ctx, f.owner, f.session, NewID(), "", f.sampleDefinition, f.noAudit); !errors.Is(err, ErrRDPAccess) {
		t.Fatal("an act-as browser saved a desktop")
	}
	if _, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, d.ID, f.source, f.epoch(f.source), "view", false, false, f.noGrantAudit); !errors.Is(err, ErrRDPAccess) {
		t.Fatal("an act-as browser widened desktop access")
	}
	f.exec("DELETE FROM act_as_sessions WHERE session_id=?", f.session)
	// Demotion with a surviving user role fences the unattended authority,
	// and a re-promotion does not revive it.
	f.exec("INSERT INTO user_roles(user_id,role,source) VALUES (?,'user','local')", f.owner)
	f.exec("DELETE FROM user_roles WHERE user_id=? AND role='admin'", f.owner)
	if current() {
		t.Fatal("a demoted owner kept the desktop authority")
	}
	f.exec("INSERT INTO user_roles(user_id,role,source) VALUES (?,'admin','local')", f.owner)
	if current() {
		t.Fatal("re-promotion revived an old lease generation")
	}
	if fresh, err := f.st.RDPDesktopByID(f.ctx, d.ID); err != nil || fresh.Authority == d.Authority {
		t.Fatal("demotion did not advance the authority generation")
	} else {
		d = fresh
	}
	if !current() {
		t.Fatal("the new generation is not current")
	}
	// Deactivation and a password reset fence it too; a pause changes the revision.
	f.exec("UPDATE users SET credential_version=credential_version+1 WHERE id=?", f.owner)
	if current() {
		t.Fatal("a credential reset kept the desktop authority")
	}
	d, _ = f.st.RDPDesktopByID(f.ctx, d.ID)
	f.exec("UPDATE sessions SET credential_version=(SELECT credential_version FROM users WHERE id=?) WHERE id=?", f.owner, f.session)
	paused, err := f.st.ChangeRDPDesktop(f.ctx, f.owner, f.session, d.ID, false, f.noAudit)
	if err != nil || paused.Revision == d.Revision || current() {
		t.Fatalf("pause kept the old generation: %v", err)
	}
}

func TestRDPDesktopGrantRules(t *testing.T) {
	f := newDesktopStoreFixture(t)
	d := f.save("desktop.example")
	if _, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, d.ID, f.source, f.epoch(f.source), "view", false, true, f.noGrantAudit); err == nil {
		t.Fatal("clipboard write without control")
	}
	pending := f.worker("pending", f.member, "pending")
	for _, source := range []string{pending, d.ID, NewID()} {
		if _, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, d.ID, source, f.epoch(source), "view", false, false, f.noGrantAudit); !errors.Is(err, ErrRDPDesktopSource) {
			t.Fatalf("source %s was accepted: %v", source, err)
		}
	}
	if _, err := f.st.SetRDPDesktopGrant(f.ctx, f.other, f.otherSess, d.ID, f.source, f.epoch(f.source), "view", false, false, f.noGrantAudit); !errors.Is(err, ErrRDPAccess) {
		t.Fatal("a foreign administrator granted access")
	}
	g, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, d.ID, f.source, f.epoch(f.source), "control", false, false, f.noGrantAudit)
	if err != nil || g.ClipboardRead || g.ClipboardWrite {
		t.Fatalf("grant: %v", err)
	}
	if cur, err := f.st.CurrentRDPDesktopGrant(f.ctx, d.ID, f.source); err != nil || cur != g {
		t.Fatal("current grant differs")
	}
	upd, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, d.ID, f.source, f.epoch(f.source), "control", true, true, f.noGrantAudit)
	if err != nil || upd.ID == g.ID || upd.Revision == g.Revision {
		t.Fatal("a change kept the old grant identity")
	}
	// A reassignment of the source ends the grant.
	f.exec("UPDATE workers SET owner_id=? WHERE id=?", f.owner, f.source)
	if _, err := f.st.CurrentRDPDesktopGrant(f.ctx, d.ID, f.source); !errors.Is(err, ErrRDPAccess) {
		t.Fatal("grant survived a source reassignment")
	}
	f.exec("UPDATE workers SET owner_id=? WHERE id=?", f.member, f.source)
	if _, err := f.st.CurrentRDPDesktopGrant(f.ctx, d.ID, f.source); !errors.Is(err, ErrRDPAccess) {
		t.Fatal("grant revived after the reassignment was undone")
	}
	regrant, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, d.ID, f.source, f.epoch(f.source), "view", true, false, f.noGrantAudit)
	if err != nil {
		t.Fatal(err)
	}
	// A backup taken now still holds the grant and the desktop.
	backup := filepath.Join(t.TempDir(), "backup.db")
	f.exec("VACUUM INTO ?", backup)
	if _, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, d.ID, f.source, f.epoch(f.source), "remove", false, false, f.noGrantAudit); err != nil {
		t.Fatal(err)
	}
	other := f.save("other.example")
	og, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, other.ID, f.source, f.epoch(f.source), "view", false, false, f.noGrantAudit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.ChangeRDPDesktop(f.ctx, f.owner, f.session, other.ID, true, f.noAudit); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.CurrentRDPDesktopGrant(f.ctx, other.ID, f.source); !errors.Is(err, ErrRDPAccess) {
		t.Fatal("deleting a desktop left its grant")
	}
	list, err := ReadWithdrawals(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, w := range list {
		kinds[w.Kind+":"+w.ID] = true
	}
	if !kinds[WithdrawalRDPDesktopGrantRevoked+":"+regrant.ID] || !kinds[WithdrawalRDPDesktopRemoved+":"+other.ID] {
		t.Fatalf("the withdrawal list lacks desktop withdrawals: %v", kinds)
	}
	_ = og
	// A restored older database meets the withdrawal list: the revoked grant
	// stays revoked and nothing reopens.
	if err := f.st.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(filepath.Join(f.dir, DBFile+suffix))
	}
	if err := os.Rename(backup, filepath.Join(f.dir, DBFile)); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restored.Close() })
	if _, err := restored.CurrentRDPDesktopGrant(f.ctx, d.ID, f.source); err != nil {
		t.Fatal("the older copy does not hold the grant it was taken with")
	}
	if _, err := restored.ApplyWithdrawals(f.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.CurrentRDPDesktopGrant(f.ctx, d.ID, f.source); !errors.Is(err, ErrRDPAccess) {
		t.Fatal("a restore revived a revoked desktop grant")
	}
}

func TestRDPDesktopsStayOutOfWorkerBoundaries(t *testing.T) {
	f := newDesktopStoreFixture(t)
	d := f.save("desktop.example")
	if _, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, d.ID, f.source, f.epoch(f.source), "control", true, true, f.noGrantAudit); err != nil {
		t.Fatal(err)
	}
	workers, err := f.st.ListWorkers(f.ctx)
	if err != nil || len(workers) != 1 || workers[0].ID != f.source {
		t.Fatalf("the Worker inventory of routing lists %d rows: %v", len(workers), err)
	}
	facts, err := f.st.AccessMapFacts(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range facts.Workers {
		if w.ID == d.ID {
			t.Fatal("a desktop entered the access map")
		}
	}
	if len(facts.Workers) != 1 || facts.Workers[0].ID != f.source {
		t.Fatal("the real Worker left the access map")
	}
	old, err := f.st.WorkersSeenBefore(f.ctx, time.Now().Add(365*24*time.Hour).UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if len(old) != 1 || old[0] != f.source {
		t.Fatalf("retention candidates %v", old)
	}
	if _, err := f.st.WorkerLastSeen(f.ctx, d.ID); err == nil {
		t.Fatal("a desktop has a Worker last-seen time")
	}
}

// A desktop grant ended by the reassignment of its source Worker stays ended
// when an older copy of the database is restored (review finding 7), and the
// end of a grant by any other enrollment change reaches the withdrawal list
// at the next start.
func TestRDPDesktopGrantEndedBySourceReassignmentStaysEnded(t *testing.T) {
	f := newDesktopStoreFixture(t)
	d := f.save("desktop.example")
	infra := f.worker("infra-source", f.member, "approved")
	f.exec("UPDATE workers SET kind='infrastructure' WHERE id=?", infra)
	g, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, d.ID, infra, f.epoch(infra), "control", false, false, f.noGrantAudit)
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, d.ID, f.source, f.epoch(f.source), "view", false, false, f.noGrantAudit)
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup.db")
	f.exec("VACUUM INTO ?", backup)
	if _, err := f.st.ReassignWorker(f.ctx, ReassignParams{WorkerID: infra, NewOwnerID: f.other, AtMS: time.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.CurrentRDPDesktopGrant(f.ctx, d.ID, infra); !errors.Is(err, ErrRDPAccess) {
		t.Fatal("the reassigned source kept its grant")
	}
	// Another enrollment change (the source owner's password reset) ends
	// the other grant through the trigger; the next start records it.
	f.exec("UPDATE users SET credential_version=credential_version+1 WHERE id=?", f.member)
	if _, err := f.st.ApplyWithdrawals(f.ctx); err != nil {
		t.Fatal(err)
	}
	list, err := ReadWithdrawals(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, w := range list {
		if w.Kind == WithdrawalRDPDesktopGrantRevoked {
			seen[w.ID] = true
		}
	}
	if !seen[g.ID] || !seen[other.ID] {
		t.Fatalf("ended desktop grants are missing from the withdrawal list: %v", seen)
	}
	if err := f.st.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(filepath.Join(f.dir, DBFile+suffix))
	}
	if err := os.Rename(backup, filepath.Join(f.dir, DBFile)); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restored.Close() })
	if _, err := restored.ApplyWithdrawals(f.ctx); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{infra, f.source} {
		if _, err := restored.CurrentRDPDesktopGrant(f.ctx, d.ID, source); !errors.Is(err, ErrRDPAccess) {
			t.Fatalf("a restore revived the grant of %s ended by its enrollment change", source)
		}
	}
}

// Round 2, finding 6: a grant ended by its source owner's credential reset is
// on the withdrawal list as soon as the reset commits; a restore from a stale
// archive with the list as it is then keeps it ended (no start in between).
func TestRDPDesktopGrantEndIsJournaledBeforeTheResetCommits(t *testing.T) {
	f := newDesktopStoreFixture(t)
	d := f.save("desktop.example")
	g, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, d.ID, f.source, f.epoch(f.source), "control", false, false, f.noGrantAudit)
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup.db")
	f.exec("VACUUM INTO ?", backup)
	if err := f.st.Tx(f.ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(f.ctx, "UPDATE users SET credential_version=credential_version+1 WHERE id=?", f.member)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	list, err := ReadWithdrawals(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	journaled := false
	for _, w := range list {
		journaled = journaled || w.Kind == WithdrawalRDPDesktopGrantRevoked && w.ID == g.ID
	}
	if !journaled {
		t.Fatal("the grant end is not on the withdrawal list when the reset commits")
	}
	if err := f.st.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(filepath.Join(f.dir, DBFile+suffix))
	}
	if err := os.Rename(backup, filepath.Join(f.dir, DBFile)); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restored.Close() })
	if _, err := restored.ApplyWithdrawals(f.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.CurrentRDPDesktopGrant(f.ctx, d.ID, f.source); !errors.Is(err, ErrRDPAccess) {
		t.Fatal("a stale archive revived a grant ended by a credential reset")
	}
}

// Round 2, finding 2 and store point c: a save key's receipt names the live
// desktop it was taken from and outlives a deleted desktop.
func TestRDPDesktopSaveKeyReceiptIsBound(t *testing.T) {
	f := newDesktopStoreFixture(t)
	key, lease := NewID(), NewID()
	first, created, err := f.st.SaveRDPDesktop(f.ctx, f.owner, f.session, key, lease, f.sampleDefinition, f.noAudit)
	if err != nil || !created {
		t.Fatal(err)
	}
	if again, created, err := f.st.SaveRDPDesktop(f.ctx, f.owner, f.session, key, lease, f.sampleDefinition, f.noAudit); err != nil || created || again.ID != first.ID {
		t.Fatal("the same live save was not idempotent")
	}
	for _, other := range []string{NewID(), ""} {
		if _, _, err := f.st.SaveRDPDesktop(f.ctx, f.owner, f.session, key, other, f.sampleDefinition, f.noAudit); !errors.Is(err, ErrRDPDesktopSaveConflict) {
			t.Fatalf("the key acknowledged another desktop (lease %q): %v", other, err)
		}
	}
	if _, err := f.st.ChangeRDPDesktop(f.ctx, f.owner, f.session, first.ID, true, f.noAudit); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.st.SaveRDPDesktop(f.ctx, f.owner, f.session, key, lease, f.sampleDefinition, f.noAudit); !errors.Is(err, ErrRDPDesktopSaveConflict) {
		t.Fatalf("a key whose desktop was deleted saved again: %v", err)
	}
	if _, _, err := f.st.RDPDesktopBySaveKey(f.ctx, f.owner, key); !errors.Is(err, ErrRDPDesktopSaveConflict) {
		t.Fatal("the receipt of a deleted desktop's key is not a conflict")
	}
}

// Round 2, finding 4: a grant names the enrollment the owner chose; a source
// reassigned since is refused.
func TestRDPDesktopGrantRefusesAChangedEnrollment(t *testing.T) {
	f := newDesktopStoreFixture(t)
	d := f.save("desktop.example")
	chosen := f.epoch(f.source)
	f.exec("UPDATE workers SET owner_id=? WHERE id=?", f.other, f.source)
	if _, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, d.ID, f.source, chosen, "control", false, false, f.noGrantAudit); !errors.Is(err, ErrRDPDesktopSourceChanged) {
		t.Fatalf("a grant reached a reassigned enrollment: %v", err)
	}
	if _, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, d.ID, f.source, nil, "view", false, false, f.noGrantAudit); !errors.Is(err, ErrRDPDesktopSourceChanged) {
		t.Fatal("a grant without the chosen enrollment was accepted")
	}
	if _, err := f.st.SetRDPDesktopGrant(f.ctx, f.owner, f.session, d.ID, f.source, f.epoch(f.source), "view", false, false, f.noGrantAudit); err != nil {
		t.Fatal(err)
	}
}

// Round 2, finding 9: an enrolled Worker cannot take, be renamed to or be
// reassigned into a desktop Worker's name; enrollment takes the next name.
func TestRDPDesktopNameStaysReserved(t *testing.T) {
	f := newDesktopStoreFixture(t)
	d := f.save("desktop.example")
	key, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.InsertWorker(f.ctx, nil, WorkerRow{ID: NewID(), Pub: key.Public(), Name: d.Name, OwnerID: f.owner, Kind: WorkerKindPrivate, CreatedAt: 1}); !errors.Is(err, ErrWorkerNameTaken) {
		t.Fatalf("an enrolled Worker took a desktop's name: %v", err)
	}
	var named WorkerRow
	if err := f.st.Tx(f.ctx, func(tx *sql.Tx) error {
		var err error
		named, err = f.st.insertWorkerNamed(f.ctx, tx, WorkerRow{ID: NewID(), Pub: key.Public(), Name: d.Name, OwnerID: f.owner, Kind: WorkerKindInfrastructure, CreatedAt: 1})
		return err
	}); err != nil || named.Name == d.Name {
		t.Fatalf("enrollment did not skip the desktop's name: %q %v", named.Name, err)
	}
	if _, err := f.st.RenameWorker(f.ctx, named.ID, d.Name); !errors.Is(err, ErrWorkerNameTaken) {
		t.Fatalf("a rename took a desktop's name: %v", err)
	}
	f.exec("UPDATE workers SET name=? WHERE id=?", strings.Replace(d.Name, "operator-", "member-", 1), f.source)
	if _, err := f.st.ReassignWorker(f.ctx, ReassignParams{WorkerID: named.ID, NewOwnerID: f.member, AtMS: 1}); err != nil {
		t.Fatal(err)
	}
	f.exec("UPDATE workers SET kind='infrastructure' WHERE id=?", f.source)
	if _, err := f.st.ReassignWorker(f.ctx, ReassignParams{WorkerID: f.source, NewOwnerID: f.owner, AtMS: 1}); !errors.Is(err, ErrWorkerNameTaken) {
		t.Fatalf("a reassignment took a desktop's name: %v", err)
	}
}
