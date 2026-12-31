package store

import (
	"math"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/quota"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

func readRecent(t *testing.T, s *Store, workers []ops.WorkerInfo, now time.Time) *ops.UsageRecent {
	t.Helper()
	out, err := s.ReadUsage(t.Context(), workers, "alice", ops.UsageListArgs{Section: "accounts", SubscriptionOnly: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Accounts) != 1 || out.Accounts[0].Recent == nil {
		t.Fatalf("no recent hours: %+v", out.Accounts)
	}
	return out.Accounts[0].Recent
}

func TestUsageRecentHoursOfAnAccount(t *testing.T) {
	s := openTest(t)
	workers, _, end := usageFixture(t, s, 0)
	id := ops.UsageID("recent")
	reset := end.Add(50 * time.Hour)
	cost := 100.0
	started := end.Add(-24 * time.Hour).UnixMilli()
	report := func(w ops.WorkerInfo, ago time.Duration, used float64, usd ...float64) {
		var sessions []ops.UsageSession
		for i, v := range usd {
			sessions = append(sessions, ops.UsageSession{ID: ops.UsageID("session", string(rune('a'+i))), Name: "work", Source: "test", Harness: "claude", Provider: "Anthropic",
				AuthMode: "subscription", AccountID: id, StartedAt: &started, UsageCounters: ops.UsageCounters{EstimatedCostUSD: new(v)}})
		}
		saveInsightReport(t, s, w, end.Add(-ago), sessions, ops.UsageAccount{ID: id, Provider: "Anthropic", AuthMode: "subscription", Plan: "max", Source: "claude-usage",
			Windows: []ops.UsageWindow{insightReportWindow("general", 168*time.Hour, reset, used)}})
	}
	a, b := workers[0], workers[1]
	report(a, 61*time.Minute, 30, cost)
	report(a, 41*time.Minute, 30, cost+2)
	report(a, 21*time.Minute, 31, cost+2.5, 40) // a second session with a past
	report(a, 11*time.Minute, 31, 0.25, 41)     // the first one was cleared
	report(b, 6*time.Minute, 33, 7)
	report(b, time.Minute, 33, 9)

	both := readRecent(t, s, workers, end)
	slot := func(r *ops.UsageRecent, ago time.Duration) (ops.UsageRecentSlot, float64) {
		i := (end.Add(-ago).UnixMilli() - r.From) / r.SlotMS
		return r.Windows[0].Slots[i], r.WorkUSD[i]
	}
	for _, tc := range []struct {
		ago          time.Duration
		checked      bool
		gained, work float64
	}{
		{61 * time.Minute, true, 0, 0}, {41 * time.Minute, true, 0, 2}, {31 * time.Minute, false, 0, 0},
		{21 * time.Minute, true, 1, 0.5}, {11 * time.Minute, true, 0, 1.25}, {6 * time.Minute, true, 2, 0}, {time.Minute, true, 0, 2},
	} {
		got, work := slot(both, tc.ago)
		if got.Checked != tc.checked || got.Gained != tc.gained || math.Abs(work-tc.work) > 1e-9 {
			t.Errorf("%v ago: %+v with work %g, want %+v", tc.ago, got, work, tc)
		}
	}
	// A viewer of one Worker sees nothing the other one reported.
	own := readRecent(t, s, workers[:1], end)
	if got, work := slot(own, time.Minute); got.Checked || *got.Used != 31 || work != 0 {
		t.Fatalf("another person's Worker shows through: %+v, %g", got, work)
	}

	// The next hours forget the work, and a new owner of the Worker never sees it.
	count := func() (n int) {
		t.Helper()
		if err := s.db.QueryRow(`SELECT count(*) FROM usage_work WHERE worker_id=?`, a.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(); n != 3 {
		t.Fatalf("%d slots of work, want 3", n)
	}
	end = end.Add(4 * time.Hour)
	report(a, 0, 34, 1)
	end = end.Add(4 * time.Hour)
	report(a, 0, 34, 2)
	if n := count(); n != 2 {
		t.Fatalf("%d slots of work are kept, want the last two", n)
	}
	if _, err := s.db.Exec(`UPDATE workers SET owner_id='bob' WHERE id=?`, a.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 0 {
		t.Fatalf("a new owner still sees %d slots", n)
	}
}

// Other lists of accounts, and other access, carry no such history.
func TestUsageRecentOnlyWhereItIsShown(t *testing.T) {
	s := openTest(t)
	workers, r, now := usageFixture(t, s, 1)
	r.Accounts[0].AuthMode, r.Sessions[0].AuthMode = "api", "api"
	r.Sessions[0].EstimatedCostUSD = new(1.0)
	for i := range 2 {
		at := now.Add(time.Duration(i) * time.Minute)
		r.ObservedAt, r.Accounts[0].ObservedAt, r.Sessions[0].ObservedAt = at.UnixMilli(), at.UnixMilli(), at.UnixMilli()
		r.Sessions[0].EstimatedCostUSD = new(float64(i))
		if err := s.SaveUsage(t.Context(), workers[0].ID, workers[0].OwnerID, r, at); err != nil {
			t.Fatal(err)
		}
	}
	out, err := s.ReadUsage(t.Context(), workers, "alice", ops.UsageListArgs{Section: "accounts"}, now)
	if err != nil || len(out.Accounts) != 1 || out.Accounts[0].Recent != nil {
		t.Fatalf("accounts %+v, %v", out.Accounts, err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM usage_work`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("API work was kept: %d, %v", n, err)
	}
	if quota.RecordRecent(nil, r.Accounts[0], r.Accounts[0], now.UnixMilli()) != nil {
		t.Fatal("an API account has no allowance")
	}
}
