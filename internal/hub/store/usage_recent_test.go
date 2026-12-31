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
	out, err := s.ReadUsage(t.Context(), workers, "alice", ops.UsageListArgs{Section: "accounts", SubscriptionOnly: true, Recent: true}, now)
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
	report(a, 11*time.Minute, 31, 0.25, 41)     // the first one starts again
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
		{21 * time.Minute, true, 1, 0.5}, {11 * time.Minute, true, 0, 1}, {6 * time.Minute, true, 2, 0}, {time.Minute, true, 0, 2},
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

	// Maintenance forgets the work, also of a Worker that reports nothing any
	// more, and a new owner of the Worker never sees it.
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
	if err := s.TrimUsage(t.Context(), end.Add(5*time.Hour+30*time.Minute)); err != nil {
		t.Fatal(err)
	}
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
	out, err := s.ReadUsage(t.Context(), workers, "alice", ops.UsageListArgs{Section: "accounts", Recent: true}, now)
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

// A Codex account is read by one Worker at a time, and which one can change.
func TestUsageRecentGoesOnWhenAnotherWorkerReads(t *testing.T) {
	s := openTest(t)
	workers, _, end := usageFixture(t, s, 0)
	account := func(used float64) ops.UsageAccount {
		return ops.UsageAccount{ID: ops.UsageID("codex"), Provider: "OpenAI", AuthMode: "subscription", Plan: "pro", Source: "codex-app-server",
			Windows: []ops.UsageWindow{insightReportWindow("codex", 168*time.Hour, end.Add(90*time.Hour), used)}}
	}
	saveInsightReport(t, s, workers[0], end.Add(-50*time.Minute), nil, account(10))
	saveInsightReport(t, s, workers[0], end.Add(-40*time.Minute), nil, account(12))
	saveInsightReport(t, s, workers[1], end.Add(-10*time.Minute), nil, account(15))
	r := readRecent(t, s, workers, end)
	var moved []float64
	for _, slot := range r.Windows[0].Slots {
		if slot.Gained > 0 {
			moved = append(moved, slot.Gained)
		}
	}
	if len(moved) != 2 || moved[0] != 2 || moved[1] != 3 || r.WorkUSD != nil {
		t.Fatalf("moved %v, work %v", moved, r.WorkUSD)
	}
}

// An answer from a cache repeats a balance another Worker has since seen
// corrected. It is a check, and it changes nothing.
func TestUsageRecentCachedAnswerDoesNotUndoACorrection(t *testing.T) {
	s := openTest(t)
	workers, _, end := usageFixture(t, s, 0)
	report := func(w ops.WorkerInfo, ago time.Duration, used float64) {
		saveInsightReport(t, s, w, end.Add(-ago), nil, ops.UsageAccount{ID: ops.UsageID("cached"), Provider: "Anthropic", AuthMode: "subscription", Plan: "max", Source: "claude-usage",
			Windows: []ops.UsageWindow{insightReportWindow("general", 168*time.Hour, end.Add(90*time.Hour), used)}})
	}
	report(workers[0], 62*time.Minute, 31)
	report(workers[1], 56*time.Minute, 21)
	report(workers[0], 51*time.Minute, 31)
	r := readRecent(t, s, workers, end)
	at := func(ago time.Duration) ops.UsageRecentSlot {
		return r.Windows[0].Slots[(end.Add(-ago).UnixMilli()-r.From)/r.SlotMS]
	}
	if got := at(56 * time.Minute); *got.Used != 21 || !got.Checked || got.Gained != 0 {
		t.Fatalf("correction: %+v", got)
	}
	if got := at(51 * time.Minute); *got.Used != 21 || !got.Checked || got.Gained != 0 {
		t.Fatalf("cached answer: %+v", got)
	}
}

// The first report of another conversation in the same session can carry the
// price of the past it was resumed with.
func TestUsageWorkOfAnotherConversationStartsAgain(t *testing.T) {
	s := openTest(t)
	workers, _, end := usageFixture(t, s, 0)
	started := end.Add(-time.Hour).UnixMilli()
	account := ops.UsageAccount{ID: ops.UsageID("talk"), Provider: "Anthropic", AuthMode: "subscription", Plan: "max", Source: "claude-usage",
		Windows: []ops.UsageWindow{insightReportWindow("general", 168*time.Hour, end.Add(90*time.Hour), 5)}}
	for i, step := range []struct {
		conversation string
		usd          float64
	}{{"first", 1}, {"first", 1.5}, {"resumed", 300}, {"resumed", 302}} {
		saveInsightReport(t, s, workers[0], end.Add(time.Duration(i-10)*time.Minute), []ops.UsageSession{{ID: ops.UsageID("session"), Name: "work", Source: "test", Harness: "claude",
			Provider: "Anthropic", AuthMode: "subscription", AccountID: account.ID, NativeID: ops.UsageID(step.conversation), StartedAt: &started,
			UsageCounters: ops.UsageCounters{EstimatedCostUSD: &step.usd}}}, account)
	}
	var sum float64
	for _, usd := range readRecent(t, s, workers, end).WorkUSD {
		sum += usd
	}
	if sum != 2.5 {
		t.Fatalf("work %g, want 0.5 and 2", sum)
	}
	// Whoever lists accounts for another purpose gets no history, which
	// would leave fewer accounts on a page.
	out, err := s.ReadUsage(t.Context(), workers, "alice", ops.UsageListArgs{Section: "accounts", SubscriptionOnly: true}, end)
	if err != nil || len(out.Accounts) != 1 || out.Accounts[0].Recent != nil {
		t.Fatalf("unasked history: %+v, %v", out.Accounts, err)
	}
}
