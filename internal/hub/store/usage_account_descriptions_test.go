package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// accountNames is a Hub with alice's Worker, registered first, and bob's. Both can report the same subscription account and the same
// aggregate row of API-key sessions.
type accountNames struct {
	s                    *Store
	workers              []ops.WorkerInfo
	now                  time.Time
	account, group, late string
	monitors             int // saved monitors of each person
}

func newAccountNames(t *testing.T, s *Store) *accountNames {
	t.Helper()
	f := &accountNames{s: s, now: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC),
		account: ops.UsageID("names", "subscription"), group: ops.UsageID("names", "api"), late: ops.UsageID("names", "without evidence")}
	for i, owner := range []string{"alice", "bob"} {
		w := worker(NewID(), byte(i+1), owner, owner+"-worker")
		w.CreatedAt = int64(1000 + i)
		if err := s.InsertWorker(t.Context(), nil, w); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO users(id,username,created_at,updated_at) VALUES(?1,?1,1,1)`, owner); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO user_roles(user_id,role,source) VALUES(?,'user','local')`, owner); err != nil {
			t.Fatal(err)
		}
		f.workers = append(f.workers, ops.WorkerInfo{ID: w.ID, OwnerID: owner, Online: true, Ops: []string{ops.OpWorkerUsage}})
	}
	return f
}

// report saves one report of Worker i with a session on the shared account.
func (f *accountNames) report(t *testing.T, i, minute int) {
	t.Helper()
	at := f.now.Add(time.Duration(minute) * time.Minute)
	ms := at.UnixMilli()
	tokens := int64(1)
	account := func(id, auth, source string) ops.UsageAccount {
		return ops.UsageAccount{ID: id, Provider: "Anthropic", Label: "worker label", NativeLabel: "login@example.test", AuthMode: auth, Source: source, ObservedAt: ms}
	}
	group := account(f.group, "api", "session-host")
	group.NativeLabel = ""
	r := ops.UsageReport{Version: ops.UsageVersion, Complete: true, ObservedAt: ms,
		Sessions: []ops.UsageSession{{ID: ops.UsageID("names", "session"), Name: "editor", Harness: "claude", Provider: "Anthropic", AuthMode: "subscription",
			AccountID: f.account, MonitorBinding: ops.UsageID("names", "binding"), Source: "session-host", ObservedAt: ms, UsageCounters: ops.UsageCounters{InputTokens: &tokens}}},
		Accounts: []ops.UsageAccount{account(f.account, "subscription", "native-account"), account(f.late, "subscription", "native-account"), group}}
	if err := f.s.SaveUsage(t.Context(), f.workers[i].ID, f.workers[i].OwnerID, r, at); err != nil {
		t.Fatal(err)
	}
}

func (f *accountNames) oldLabel(t *testing.T, owner, account, label string) {
	t.Helper()
	if _, err := f.s.db.Exec(`INSERT INTO usage_account_prefs(owner_id,account_id,label,position) VALUES(?,?,?,4)`, owner, account, label); err != nil {
		t.Fatal(err)
	}
}

func (f *accountNames) row(t *testing.T, viewer, account string) ops.UsageAccountRow {
	t.Helper()
	out, err := f.s.ReadUsage(t.Context(), f.workers, viewer, ops.UsageListArgs{Section: "accounts"}, f.now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range out.Accounts {
		if a.ID == account {
			return a
		}
	}
	t.Fatalf("%q does not see the account", viewer)
	return ops.UsageAccountRow{}
}

func (f *accountNames) set(viewer string, a ops.UsageAccountSetArgs) error {
	return f.s.SetUsageAccount(context.Background(), viewer, f.workers, a)
}

// sees checks the name of the shared account wherever viewer can read it.
func (f *accountNames) sees(t *testing.T, viewer, name string, editable, private bool) {
	t.Helper()
	a := f.row(t, viewer, f.account)
	if a.Alias != name || a.AliasEditable != editable || a.AliasPrivate != private {
		t.Fatalf("%q sees %q editable %v private %v, want %q %v %v", viewer, a.Alias, a.AliasEditable, a.AliasPrivate, name, editable, private)
	}
	if want := name; want != "" && a.Label != want || want == "" && a.Label != "worker label" {
		t.Fatalf("%q reads the label %q of an account named %q", viewer, a.Label, name)
	}
	at := f.now.Add(time.Hour)
	sessions, err := f.s.ReadUsage(t.Context(), f.workers, viewer, ops.UsageListArgs{Section: "sessions"}, at)
	if err != nil || len(sessions.Sessions) == 0 {
		t.Fatalf("sessions: %v", err)
	}
	for _, row := range sessions.Sessions {
		if row.AccountAlias != name || row.NativeLabel != "login@example.test" {
			t.Fatalf("%q sees a session of %q / %q, want %q", viewer, row.AccountAlias, row.NativeLabel, name)
		}
	}
	profiles, err := f.s.ReadUsageWorkerProfiles(t.Context(), f.workers, viewer, ops.UsageListArgs{Section: "workers"}, at)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, w := range profiles.Workers {
		for _, p := range w.Profiles {
			checked++
			if p.AccountAlias != name {
				t.Fatalf("%q sees the profile %+v, want the name %q", viewer, p, name)
			}
		}
	}
	monitors, err := f.s.UsageMonitors(t.Context(), viewer, "")
	if err != nil {
		t.Fatal(err)
	}
	if viewer != "" && (checked == 0 || len(monitors) != f.monitors) {
		t.Fatalf("%q sees %d profiles and %d monitors", viewer, checked, len(monitors))
	}
	for _, m := range monitors {
		if m.AccountAlias != name {
			t.Fatalf("%q sees a monitor of %q, want %q", viewer, m.AccountAlias, name)
		}
	}
}

func TestUsageAccountDescriptionIsSharedAndOwned(t *testing.T) {
	f := newAccountNames(t, openTest(t))
	// Bob's Worker registered later and reports first: bob set the account up.
	f.report(t, 1, 0)
	f.report(t, 0, 1)
	for i, w := range f.workers {
		args := ops.UsageMonitorSetArgs{WorkerID: w.ID, SessionID: ops.UsageID("hub-session", w.ID, ops.UsageID("names", "session")),
			AccountID: f.account, Binding: ops.UsageID("names", "binding"), Enabled: true}
		if err := f.s.SetUsageMonitor(t.Context(), w.OwnerID, args, f.now.Add(time.Duration(2+i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	f.monitors = 1
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	all := func(name string) {
		t.Helper()
		f.sees(t, "bob", name, true, false)
		f.sees(t, "alice", name, false, false)
		f.sees(t, "", name, false, false) // act-as and restricted keys
	}
	all("")
	must(f.set("bob", ops.UsageAccountSetArgs{AccountID: f.account, Description: new(" Team plan ")}))
	all("Team plan")
	if err := f.set("alice", ops.UsageAccountSetArgs{AccountID: f.account, Description: new("Mine"), Position: 9}); !errors.Is(err, ErrUsageAccountNotOwner) {
		t.Fatalf("a person who did not set up the account changed its name: %v", err)
	}
	if got := f.row(t, "alice", f.account); got.Position != 0 {
		t.Fatalf("a refused change saved the order %d", got.Position)
	}
	// An unchanged name comes with every save of older pages and is no change.
	must(f.set("alice", ops.UsageAccountSetArgs{AccountID: f.account, Description: new("Team plan"), Label: "Team plan", Position: 9}))
	if a, b := f.row(t, "alice", f.account), f.row(t, "bob", f.account); a.Position != 9 || b.Position != 0 {
		t.Fatalf("the order is not each viewer's own: %d / %d", a.Position, b.Position)
	}
	// A page that was opened before the last change saves only its order.
	// The command line sends the new name as label too, for an earlier Hub.
	must(f.set("bob", ops.UsageAccountSetArgs{AccountID: f.account, Description: new("Newer name"), Label: "Newer name"}))
	must(f.set("bob", ops.UsageAccountSetArgs{AccountID: f.account, Position: 2}))
	must(f.set("bob", ops.UsageAccountSetArgs{AccountID: f.account, Description: new("Team plan"), DescriptionIfUnset: true, Position: 2}))
	if err := f.set("bob", ops.UsageAccountSetArgs{AccountID: f.account, Label: "Team plan", Position: 2}); !errors.Is(err, ops.ErrInvalidArgument) {
		t.Fatalf("an older client renamed the account: %v", err)
	}
	all("Newer name")
	// Neither a bucket shared with the Hub nor the metrics carry the name.
	bucket, err := f.s.SetUsageBucket(t.Context(), "bob", f.workers, ops.UsageBucketSetArgs{Action: "save", Kind: "provider", Label: "Shared bucket"})
	must(err)
	_, err = f.s.SetUsageBucket(t.Context(), "bob", f.workers, ops.UsageBucketSetArgs{Action: "assign", Kind: "provider", BucketID: bucket.ID, Members: []string{f.account}})
	must(err)
	must(f.s.SetUsagePublicationAs(t.Context(), "alice", "", true))
	_, err = f.s.SetUsageBucket(t.Context(), "bob", f.workers, ops.UsageBucketSetArgs{Action: "save", Kind: "provider", BucketID: bucket.ID, Visibility: ops.UsageBucketHub})
	must(err)
	slots, _, err := f.s.UsageSharedSnapshot(t.Context(), "alice", map[string][]string{"bob": {f.workers[0].ID, f.workers[1].ID}}, true)
	must(err)
	_, err = f.s.db.Exec(`UPDATE usage_accounts SET body=json_set(body,'$.windows',json('[{"scope":"general","period":"rolling","used_percent":10}]')) WHERE account_id=?`, f.account)
	must(err)
	metrics, err := f.s.ReadUsageTelemetry(t.Context(), f.now.Add(time.Hour))
	must(err)
	published, err := json.Marshal([]any{slots, metrics})
	must(err)
	if len(slots) != 1 || len(slots[0].Data.Accounts) != 1 || len(metrics) == 0 || strings.Contains(string(published), "Newer name") {
		t.Fatalf("published usage: %s", published)
	}
	must(f.set("bob", ops.UsageAccountSetArgs{AccountID: f.account, Description: new("")}))
	all("")
	// Only a Worker the caller may see gives access to its accounts.
	if err := f.s.SetUsageAccount(t.Context(), "bob", nil, ops.UsageAccountSetArgs{AccountID: f.account, Description: new("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an invisible account was named: %v", err)
	}
}

func TestUsageAccountDescriptionPassesToTheNextOwner(t *testing.T) {
	for name, leave := range map[string]func(*accountNames) error{
		"Worker removed": func(f *accountNames) error {
			return f.s.TombstoneWorker(context.Background(), f.workers[1].ID, "bob", 5)
		},
		"Worker no longer approved": func(f *accountNames) error {
			_, err := f.s.db.Exec(`UPDATE workers SET approval='pending' WHERE id=?`, f.workers[1].ID)
			return err
		},
		"person deleted": func(f *accountNames) error {
			_, err := f.s.db.Exec(`DELETE FROM users WHERE id='bob'`)
			return err
		},
		"person deactivated": func(f *accountNames) error {
			_, err := f.s.DeactivateUser(context.Background(), DeactivateUserParams{UserID: "bob", NowMS: f.now.Add(2 * time.Minute).UnixMilli()})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAccountNames(t, openTest(t))
			f.report(t, 1, 0)
			f.report(t, 0, 1)
			if err := f.set("bob", ops.UsageAccountSetArgs{AccountID: f.account, Description: new("Team plan")}); err != nil {
				t.Fatal(err)
			}
			if err := leave(f); err != nil {
				t.Fatal(err)
			}
			f.sees(t, "alice", "Team plan", true, false)
			if err := f.set("alice", ops.UsageAccountSetArgs{AccountID: f.account, Description: new("Alice's plan")}); err != nil {
				t.Fatal(err)
			}
			f.sees(t, "alice", "Alice's plan", true, false)
			var owner string
			if err := f.s.db.QueryRow(`SELECT owner_id FROM usage_account_descriptions WHERE account_id=?`, f.account).Scan(&owner); err != nil || owner != "alice" {
				t.Fatalf("recorded owner %q, %v", owner, err)
			}
		})
	}
	// The name goes with the last observation of the account.
	f := newAccountNames(t, openTest(t))
	f.report(t, 0, 0)
	if err := f.s.TombstoneWorker(t.Context(), f.workers[0].ID, "alice", 5); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := f.s.db.QueryRow(`SELECT count(*) FROM usage_account_descriptions`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d names left without an account, %v", left, err)
	}
}

func TestUsageAggregateAccountLabelStaysPrivate(t *testing.T) {
	f := newAccountNames(t, openTest(t))
	f.report(t, 1, 0)
	f.report(t, 0, 1)
	for _, viewer := range []string{"alice", "bob"} {
		if err := f.set(viewer, ops.UsageAccountSetArgs{AccountID: f.group, Label: viewer + "'s keys", Position: 5}); err != nil {
			t.Fatal(err)
		}
		if err := f.set(viewer, ops.UsageAccountSetArgs{AccountID: f.group, Label: viewer + "'s keys", Description: new("Everyone's keys")}); !errors.Is(err, ops.ErrInvalidArgument) {
			t.Fatalf("a shared name for the sessions of several people: %v", err)
		}
	}
	for viewer, want := range map[string]string{"alice": "alice's keys", "bob": "bob's keys", "": ""} {
		if a := f.row(t, viewer, f.group); a.Alias != want || a.AliasEditable || a.AliasPrivate != (viewer != "") {
			t.Fatalf("%q sees %+v, want the private label %q", viewer, a, want)
		}
	}
}

// A database of the previous schema keeps every old label private: the
// migration records who set up the account and publishes nothing.
func TestUsageAccountDescriptionsMigrationKeepsLabelsPrivate(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, WithMigrations(subsetMigrations(t, "0078"), migrationsDir))
	if err != nil {
		t.Fatal(err)
	}
	f := newAccountNames(t, s)
	// Bob's earliest hour is before alice's, although alice registered first.
	f.report(t, 1, 0)
	f.report(t, 0, 90)
	for _, owner := range []string{"alice", "bob"} {
		for _, account := range []string{f.account, f.group, f.late} {
			f.oldLabel(t, owner, account, owner+"'s old label")
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if f.s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer f.s.Close()
	f.now = f.now.Add(2 * time.Hour)

	f.sees(t, "bob", "bob's old label", true, true)
	f.sees(t, "alice", "", false, false)
	f.sees(t, "", "", false, false)
	if a, b := f.row(t, "alice", f.late), f.row(t, "bob", f.late); a.Alias != "alice's old label" || !a.AliasEditable || b.Alias != "" || b.AliasEditable {
		t.Fatalf("without usage evidence the first registered Worker decides: %+v / %+v", a, b)
	}
	if a, b := f.row(t, "alice", f.group), f.row(t, "bob", f.group); a.Alias != "alice's old label" || b.Alias != "bob's old label" {
		t.Fatalf("aggregate labels after the upgrade: %q / %q", a.Alias, b.Alias)
	}
	// Older clients send the label they read together with the order.
	for _, owner := range []string{"alice", "bob"} {
		if err := f.set(owner, ops.UsageAccountSetArgs{AccountID: f.account, Label: owner + "'s old label", Position: 8}); err != nil {
			t.Fatal(err)
		}
	}
	f.sees(t, "bob", "bob's old label", true, true)
	f.sees(t, "alice", "", false, false)
	// The first save shows the name to everyone, a later one of a page opened
	// before it does not bring the old label back, and neither does clearing.
	first := ops.UsageAccountSetArgs{AccountID: f.account, Description: new("bob's old label"), DescriptionIfUnset: true}
	for _, args := range []ops.UsageAccountSetArgs{first, {AccountID: f.account, Description: new("Team plan")}, first} {
		if err := f.set("bob", args); err != nil {
			t.Fatal(err)
		}
	}
	f.sees(t, "alice", "Team plan", false, false)
	if err := f.set("bob", ops.UsageAccountSetArgs{AccountID: f.account, Description: new("")}); err != nil {
		t.Fatal(err)
	}
	f.sees(t, "bob", "", true, false)
	f.sees(t, "alice", "", false, false)
}

// Signing out ends the use of the account on that Worker, not who set it up.
func TestUsageAccountDescriptionStaysWithAPersonWhoSignedOut(t *testing.T) {
	f := newAccountNames(t, openTest(t))
	f.report(t, 1, 0)
	f.report(t, 0, 1)
	at := f.now.Add(2 * time.Minute)
	if err := f.s.SaveUsage(t.Context(), f.workers[1].ID, "bob", ops.UsageReport{Version: ops.UsageVersion, Complete: true, ObservedAt: at.UnixMilli(),
		Inventory: []ops.UsageHarness{{Name: "claude", Status: "installed", AccountStatus: "signed_out"}}}, at); err != nil {
		t.Fatal(err)
	}
	if err := f.set("alice", ops.UsageAccountSetArgs{AccountID: f.account, Description: new("Mine")}); !errors.Is(err, ErrUsageAccountNotOwner) {
		t.Fatalf("another person took over the name after a sign-out: %v", err)
	}
	if err := f.set("bob", ops.UsageAccountSetArgs{AccountID: f.account, Description: new("Team plan")}); err != nil {
		t.Fatal(err)
	}
}

// A Worker can name the account of a session without reporting the account
// itself. The session shows the name to everyone who sees that account on
// another Worker, also in a list of the one Worker, and to nobody else.
func TestUsageAccountNameOfASessionOnAnotherWorker(t *testing.T) {
	f := newAccountNames(t, openTest(t))
	f.report(t, 1, 0)
	if err := f.set("bob", ops.UsageAccountSetArgs{AccountID: f.account, Description: new("Team plan")}); err != nil {
		t.Fatal(err)
	}
	at := f.now.Add(time.Minute)
	alone := f.workers[0]
	if err := f.s.SaveUsage(t.Context(), alone.ID, alone.OwnerID, ops.UsageReport{Version: ops.UsageVersion, Complete: true, ObservedAt: at.UnixMilli(),
		Sessions: []ops.UsageSession{{ID: ops.UsageID("names", "session"), Name: "editor", Harness: "claude", Provider: "Anthropic", AuthMode: "subscription",
			AccountID: f.account, Source: "session-host", ObservedAt: at.UnixMilli()}}}, at); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		workers []ops.WorkerInfo
		want    string
	}{"both Workers": {f.workers, "Team plan"}, "only the session's Worker": {f.workers[:1], ""}} {
		for _, viewer := range []string{"alice", "bob"} {
			for _, filter := range []string{"", alone.ID} {
				list, err := f.s.ReadUsage(t.Context(), c.workers, viewer, ops.UsageListArgs{Section: "sessions", WorkerID: filter}, at)
				if err != nil {
					t.Fatal(err)
				}
				inventory, err := f.s.ReadUsageWorkerProfiles(t.Context(), c.workers, viewer, ops.UsageListArgs{Section: "workers", WorkerID: filter}, at)
				if err != nil {
					t.Fatal(err)
				}
				checked := 0
				for _, row := range list.Sessions {
					if row.WorkerID == alone.ID {
						checked++
						if row.AccountAlias != c.want || row.NativeLabel != "" {
							t.Errorf("%s, filter %q: %s reads a session of %q / %q, want %q", name, filter, viewer, row.AccountAlias, row.NativeLabel, c.want)
						}
					}
				}
				for _, w := range inventory.Workers {
					if w.ID == alone.ID && len(w.Profiles) == 1 {
						checked++
						if p := w.Profiles[0]; p.AccountAlias != c.want || p.NativeLabel != "" {
							t.Errorf("%s, filter %q: %s reads the profile %+v, want %q", name, filter, viewer, p, c.want)
						}
					}
				}
				if checked != 2 {
					t.Fatalf("%s, filter %q: %d rows of the Worker", name, filter, checked)
				}
			}
		}
	}

	// The same for a monitor on another Worker of the person.
	second := worker(NewID(), 3, "bob", "bob-second")
	if err := f.s.InsertWorker(t.Context(), nil, second); err != nil {
		t.Fatal(err)
	}
	session := ops.UsageSession{ID: ops.UsageID("names", "second"), Name: "editor", Harness: "claude", Provider: "Anthropic", AuthMode: "subscription",
		AccountID: f.account, MonitorBinding: ops.UsageID("names", "binding"), Source: "session-host", ObservedAt: at.UnixMilli()}
	if err := f.s.SaveUsage(t.Context(), second.ID, "bob", ops.UsageReport{Version: ops.UsageVersion, Complete: true, ObservedAt: at.UnixMilli(), Sessions: []ops.UsageSession{session}}, at); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SetUsageMonitor(t.Context(), "bob", ops.UsageMonitorSetArgs{WorkerID: second.ID, SessionID: ops.UsageID("hub-session", second.ID, session.ID),
		AccountID: f.account, Binding: session.MonitorBinding, Enabled: true}, at); err != nil {
		t.Fatal(err)
	}
	if got, err := f.s.UsageMonitors(t.Context(), "bob", second.ID); err != nil || len(got) != 1 || got[0].AccountAlias != "Team plan" {
		t.Fatalf("monitors %+v, %v", got, err)
	}

	// The person who does not report the account anywhere sees the name only
	// where they may see somebody else's Worker that does.
	for _, q := range []string{`INSERT INTO users(id,username,created_at,updated_at) VALUES('carol','carol',1,1)`, `INSERT INTO user_roles(user_id,role,source) VALUES('carol','user','local')`} {
		if _, err := f.s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	carol := worker(NewID(), 4, "carol", "carol-laptop")
	if err := f.s.InsertWorker(t.Context(), nil, carol); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SaveUsage(t.Context(), carol.ID, "carol", ops.UsageReport{Version: ops.UsageVersion, Complete: true, ObservedAt: at.UnixMilli(), Sessions: []ops.UsageSession{session}}, at); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SetUsageMonitor(t.Context(), "carol", ops.UsageMonitorSetArgs{WorkerID: carol.ID, SessionID: ops.UsageID("hub-session", carol.ID, session.ID),
		AccountID: f.account, Binding: session.MonitorBinding, Enabled: true}, at); err != nil {
		t.Fatal(err)
	}
	own := []ops.WorkerInfo{{ID: carol.ID, OwnerID: "carol"}}
	for want, visible := range map[string][]ops.WorkerInfo{"": own, "Team plan": append(own, f.workers...)} {
		if got, err := f.s.UsageMonitors(t.Context(), "carol", carol.ID, visible...); err != nil || len(got) != 1 || got[0].AccountAlias != want {
			t.Fatalf("want the name %q: monitors %+v, %v", want, got, err)
		}
	}
}

// Who reported an account first is read from what the previous version kept,
// to the millisecond: both people can have used it within the same hour, and
// a session without counters leaves an event but no hour.
func TestUsageAccountDescriptionsMigrationFindsTheFirstReporter(t *testing.T) {
	for name, forget := range map[string]string{"hours and events": "", "hours": "usage_events", "events": "usage_hours"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s, err := Open(dir, WithMigrations(subsetMigrations(t, "0078"), migrationsDir))
			if err != nil {
				t.Fatal(err)
			}
			f := newAccountNames(t, s)
			f.report(t, 1, 1)
			f.report(t, 0, 45)
			if forget != "" {
				if _, err := s.db.Exec(`DELETE FROM ` + forget); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if f.s, err = Open(dir); err != nil {
				t.Fatal(err)
			}
			defer f.s.Close()
			if a, b := f.row(t, "alice", f.account), f.row(t, "bob", f.account); a.AliasEditable || !b.AliasEditable {
				t.Fatalf("alice, who reported it 44 minutes later, may name it: %v, bob: %v", a.AliasEditable, b.AliasEditable)
			}
		})
	}
}
