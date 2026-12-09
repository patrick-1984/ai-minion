package store

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// sharedSetup is nomSetup plus carol, an ordinary user with a role, and dave,
// an active account without any role.
func sharedSetup(t *testing.T) nomFixture {
	t.Helper()
	f := nomSetup(t)
	for _, u := range []string{"carol", "dave"} {
		if _, err := f.s.db.Exec(`INSERT INTO users(id,username,created_at,updated_at) VALUES(?,?,1,1)`, u, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.s.db.Exec(`INSERT INTO user_roles(user_id,role,source) VALUES('carol','user','local')`); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f nomFixture) share(owner, kind, bucket, label, vis string, visible []string) error {
	_, err := f.s.SetUsageBucketAs(context.Background(), owner, f.workers, ops.UsageBucketSetArgs{Action: "save", Kind: kind, BucketID: bucket, Label: label, Visibility: vis},
		BucketAuthority{Actor: owner, Domain: true, Restrict: true, Visible: visible})
	return err
}

func (f nomFixture) shared(t *testing.T, viewer string, visible map[string][]string) []SharedSlot {
	t.Helper()
	slots, _, err := f.s.UsageSharedSnapshot(context.Background(), viewer, visible, true)
	if err != nil {
		t.Fatal(err)
	}
	return slots
}

func TestSharedBucketDefaultPrivateAndKeptOnSave(t *testing.T) {
	f := sharedSetup(t)
	ctx := context.Background()
	b := f.bucket(t, "alice", "session", "mine")
	list, err := f.s.UsageBuckets(ctx, "alice")
	if err != nil || len(list) != 1 || list[0].Visibility != ops.UsageBucketPrivate {
		t.Fatalf("default: %+v %v", list, err)
	}
	// A private bucket, an administrator's included, is invisible to every
	// other account: administrators get no new access.
	if got := f.shared(t, "bob", nil); len(got) != 0 {
		t.Fatalf("private bucket listed: %+v", got)
	}
	if err := f.share("alice", "session", b, "mine", ops.UsageBucketHub, []string{"w1"}); err != nil {
		t.Fatal(err)
	}
	// The switch alone (no label) keeps a newer name and order.
	if _, err := f.s.SetUsageBucket(ctx, "alice", f.workers, ops.UsageBucketSetArgs{Action: "save", Kind: "session", BucketID: b, Label: "newer", Position: 7}); err != nil {
		t.Fatal(err)
	}
	if err := f.share("alice", "session", b, "", ops.UsageBucketPrivate, nil); err != nil {
		t.Fatal(err)
	}
	if list, _ := f.s.UsageBuckets(ctx, "alice"); list[0].Label != "newer" || list[0].Position != 7 || list[0].Visibility != ops.UsageBucketPrivate {
		t.Fatalf("visibility-only save changed metadata: %+v", list)
	}
	if err := f.share("alice", "session", b, "", ops.UsageBucketHub, nil); err != nil {
		t.Fatal(err)
	}
	// A rename without visibility keeps it shared.
	if err := f.share("alice", "session", b, "renamed", "", nil); err != nil {
		t.Fatal(err)
	}
	for _, viewer := range []string{"alice", "bob", "carol"} {
		got := f.shared(t, viewer, nil)
		if len(got) != 1 || got[0].Label != "renamed" || got[0].Scope != ops.UsageBucketHub || got[0].Publisher != "alice" {
			t.Fatalf("%s: %+v", viewer, got)
		}
	}
	// An account without a role reads nothing.
	if got := f.shared(t, "dave", nil); len(got) != 0 {
		t.Fatalf("viewer without a grant: %+v", got)
	}
	var n int
	if err := f.s.db.QueryRow(`SELECT count(*) FROM audit_events WHERE action='usage.bucket.visibility'`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("audit rows %d %v", n, err)
	}
	if err := f.share("alice", "session", b, "renamed", ops.UsageBucketPrivate, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.shared(t, "carol", nil); len(got) != 0 {
		t.Fatalf("withdrawn bucket listed: %+v", got)
	}
	if err := f.share("alice", "session", b, "renamed", "everyone", nil); err == nil {
		t.Fatal("invalid visibility accepted")
	}
}

func TestSharedBucketFollowsConsentAndOwnerAccess(t *testing.T) {
	f := sharedSetup(t)
	ctx := context.Background()
	b := f.bucket(t, "alice", "session", "mixed")
	for _, m := range f.rows {
		if _, err := f.s.SetUsageBucket(ctx, "alice", f.workers, ops.UsageBucketSetArgs{Action: "assign", Kind: "session", BucketID: b, Members: []string{m}}); err != nil {
			t.Fatal(err)
		}
	}
	// bob has not allowed republishing: sharing is refused like a nomination.
	if err := f.share("alice", "session", b, "mixed", ops.UsageBucketHub, []string{"w1", "w2"}); !errors.Is(err, ErrNominationIneligible) {
		t.Fatalf("shared without consent: %v", err)
	}
	if err := f.s.SetUsagePublication(ctx, "bob", true); err != nil {
		t.Fatal(err)
	}
	// Consent given, but alice cannot view bob's Worker: still refused.
	if err := f.share("alice", "session", b, "mixed", ops.UsageBucketHub, []string{"w1"}); !errors.Is(err, ErrNominationIneligible) {
		t.Fatalf("shared a foreign source the owner cannot view: %v", err)
	}
	if err := f.share("alice", "session", b, "mixed", ops.UsageBucketHub, []string{"w1", "w2"}); err != nil {
		t.Fatal(err)
	}
	if got := f.shared(t, "carol", map[string][]string{"alice": {"w1", "w2"}}); len(got) != 1 || len(got[0].Sources) != 2 || len(got[0].Data.Sessions) != 2 {
		t.Fatalf("with consent: %+v", got)
	}
	// Lost access to bob's Worker: only alice's own source remains.
	if got := f.shared(t, "carol", map[string][]string{"alice": {"w1"}}); len(got[0].Sources) != 1 || got[0].Sources[0].WorkerID != "w1" || len(got[0].Data.Sessions) != 1 {
		t.Fatalf("lost access: %+v", got)
	}
	// Consent withdrawn: bob's observations drop out at the next read.
	if err := f.s.SetUsagePublication(ctx, "bob", false); err != nil {
		t.Fatal(err)
	}
	if got := f.shared(t, "carol", map[string][]string{"alice": {"w1", "w2"}}); len(got[0].Sources) != 1 || len(got[0].Data.Sessions) != 1 {
		t.Fatalf("withdrawn consent: %+v", got)
	}
	// Moving a refused member into a shared bucket is refused.
	c := f.bucket(t, "alice", "session", "own")
	if err := f.share("alice", "session", c, "own", ops.UsageBucketHub, []string{"w1", "w2"}); err != nil {
		t.Fatal(err)
	}
	_, err := f.s.SetUsageBucketAs(ctx, "alice", f.workers, ops.UsageBucketSetArgs{Action: "assign", Kind: "session", BucketID: c, Members: []string{f.rows[1]}}, BucketAuthority{Actor: "alice", Restrict: true, Visible: []string{"w1", "w2"}})
	if !errors.Is(err, ErrNominationIneligible) {
		t.Fatalf("smuggled foreign member into a shared bucket: %v", err)
	}
	// The owner losing the last role, or being deactivated, stops the share.
	if _, err := f.s.db.Exec(`DELETE FROM user_roles WHERE user_id='alice'`); err != nil {
		t.Fatal(err)
	}
	if got := f.shared(t, "carol", nil); len(got) != 0 {
		t.Fatalf("owner without a grant still shares: %+v", got)
	}
	if _, err := f.s.db.Exec(`INSERT INTO user_roles(user_id,role,source) VALUES('alice','admin','local')`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.db.Exec(`UPDATE users SET active=0 WHERE id='alice'`); err != nil {
		t.Fatal(err)
	}
	if got := f.shared(t, "carol", nil); len(got) != 0 {
		t.Fatalf("inactive owner still shares: %+v", got)
	}
}

func TestSharedBucketListIsCapped(t *testing.T) {
	f := sharedSetup(t)
	for i := range UsageSharedMax + 1 {
		if _, err := f.s.db.Exec(`INSERT INTO usage_buckets(id,owner_id,kind,label,position,visibility) VALUES(?,?,?,?,?,'hub')`, NewID(), "alice", "provider", fmt.Sprintf("b%04d", i), i); err != nil {
			t.Fatal(err)
		}
	}
	slots, truncated, err := f.s.UsageSharedSnapshot(context.Background(), "carol", nil, false)
	if err != nil || len(slots) != UsageSharedMax || !truncated {
		t.Fatalf("%d %v %v", len(slots), truncated, err)
	}
}

func TestBucketVisibilityMigrationKeepsBucketsPrivate(t *testing.T) {
	dir := t.TempDir()
	old, err := Open(dir, hubSchemaBefore(t, "0052"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.db.Exec(`INSERT INTO users(id,username,created_at,updated_at) VALUES('alice','alice',1,1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := old.db.Exec(`INSERT INTO usage_buckets(id,owner_id,kind,label,position) VALUES('b1','alice','session','keep',0)`); err != nil {
		t.Fatal(err)
	}
	_ = old.Close()
	cur, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cur.Close() }()
	list, err := cur.UsageBuckets(context.Background(), "alice")
	if err != nil || len(list) != 1 || list[0].Visibility != ops.UsageBucketPrivate {
		t.Fatalf("%+v %v", list, err)
	}
	if _, err := cur.db.Exec(`UPDATE usage_buckets SET visibility='all' WHERE id='b1'`); err == nil {
		t.Fatal("check constraint missing")
	}
}
