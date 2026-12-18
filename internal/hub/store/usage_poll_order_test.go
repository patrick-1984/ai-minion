package store

import (
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// Start with two eligible readers and a completed automatic query. Use the
// actual deadline, including jitter, for every subsequent claim.
type usageReaderPair struct {
	s              *Store
	primary, other ops.WorkerInfo
	account        ops.UsageAccount
	first          time.Time
}

func newUsageReaderPair(t *testing.T) usageReaderPair {
	t.Helper()
	s := openTest(t)
	workers, report, at := usageFixture(t, s, 0)
	a := report.Accounts[0]
	a.Provider, a.Plan, a.Source = "OpenAI", "pro", "codex-account"
	for _, w := range workers {
		saveInsightReport(t, s, w, at, nil, a)
	}
	p := usageReaderPair{s, workers[0], workers[1], a, at}
	p.record(t, p.claim(t, p.primary, at, a.ID), at, 40)
	return p
}

func (p usageReaderPair) due(t *testing.T) time.Time {
	t.Helper()
	var due int64
	if err := p.s.db.QueryRowContext(t.Context(), "SELECT next_due FROM usage_collectors WHERE account_id=?", p.account.ID).Scan(&due); err != nil {
		t.Fatal(err)
	}
	return time.UnixMilli(due)
}

func (p usageReaderPair) claim(t *testing.T, w ops.WorkerInfo, at time.Time, want string) UsageLease {
	t.Helper()
	l, err := p.s.ClaimUsagePoll(t.Context(), w.ID, w.OwnerID, at)
	if err != nil || l.AccountID != want || (l.ID == "") != (want == "") {
		t.Fatalf("unexpected claim for %s at +%v: got %q, want %q (%v)", w.ID, at.Sub(p.first), l.AccountID, want, err)
	}
	return l
}

func (p usageReaderPair) record(t *testing.T, l UsageLease, at time.Time, used float64) {
	t.Helper()
	a := p.account
	a.Source, a.ObservedAt, a.TimeSource = "codex-app-server", at.UnixMilli(), "worker_measured"
	a.Windows = []ops.UsageWindow{insightReportWindow("codex.secondary", 7*24*time.Hour, p.first.Add(72*time.Hour), used)}
	if err := p.s.CompleteUsagePoll(t.Context(), l, &a, "ready", 0, at); err != nil {
		t.Fatal(err)
	}
}

func TestUsageAutomaticReaderKeepsHistory(t *testing.T) {
	p := newUsageReaderPair(t)
	at := p.first
	// The second sample replaces the initial one in its ten-minute slot.
	var prior int64
	for n := 1; n <= 11; n++ {
		due := p.due(t)
		if due.Sub(at) < 5*time.Minute {
			t.Fatal("poll too early")
		}
		p.claim(t, p.other, due, "")
		at = due.Add(4 * time.Second)
		if n == 1 {
			prior = at.UnixMilli()
		}
		l := p.claim(t, p.primary, at, p.account.ID)
		p.claim(t, p.other, at, "")
		p.record(t, l, at, 40+float64(n))
	}
	_, _, insight := readInsightWindow(t, p.s, p.primary, at, p.account.ID, 7*24*time.Hour)
	look := insight.Lookbacks[0]
	if look.Status != "measured" || look.Observation == nil || look.Observation.From != prior ||
		look.Observation.To != at.UnixMilli() || look.Observation.UsedPoints != 10 {
		t.Fatalf("lost the same reader's one-hour history: %+v", look)
	}
}

func TestUsageAutomaticReaderCanFailOver(t *testing.T) {
	p := newUsageReaderPair(t)
	due := p.due(t)
	second := p.account
	second.ID = ops.UsageID("second-reader-account")
	saveInsightReport(t, p.s, p.other, due, nil, p.account, second)
	// Make both due, with the original first in the request queue.
	if _, err := p.s.db.ExecContext(t.Context(), "UPDATE usage_collectors SET requested=1 WHERE account_id=?", p.account.ID); err != nil {
		t.Fatal(err)
	}
	independent := p.claim(t, p.other, due, second.ID)
	if err := p.s.CompleteUsagePoll(t.Context(), independent, nil, "rate_limited", time.Hour, due); err != nil {
		t.Fatal(err)
	}
	p.claim(t, p.other, due.Add(15*time.Second-time.Millisecond), "")
	at := due.Add(15 * time.Second)
	l := p.claim(t, p.other, at, p.account.ID)
	p.claim(t, p.primary, at, "")
	p.record(t, l, at, 42)
	// The next successful reader gets the same bounded opportunity.
	p.claim(t, p.primary, p.due(t), "")
	p.claim(t, p.other, p.due(t), p.account.ID)
}

func TestUsageAutomaticReaderRespectsSelection(t *testing.T) {
	p := newUsageReaderPair(t)
	all := []ops.WorkerInfo{p.primary, p.other}
	choose := func(worker string, keep bool) {
		t.Helper()
		if _, err := p.s.SetUsageCollector(t.Context(), all, ops.UsageCollectorSetArgs{
			AccountID: p.account.ID, WorkerID: worker, KeepSource: keep, Start: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Refresh enters the waiting state, even when the owner kept automatic
	// selection. It cannot consume the next lease early.
	choose("", true)
	due := p.due(t)
	p.claim(t, p.other, due.Add(-time.Millisecond), "")
	l := p.claim(t, p.other, due, p.account.ID)
	if err := p.s.CompleteUsagePoll(t.Context(), l, nil, "rate_limited", time.Hour, due); err != nil {
		t.Fatal(err)
	}
	after := p.due(t)
	if after.Sub(due) < time.Hour {
		t.Fatal("provider cooldown lost")
	}
	p.claim(t, p.primary, after.Add(-time.Millisecond), "")
	retry := p.claim(t, p.primary, after, p.account.ID)
	p.record(t, retry, after, 42)
	choose(p.other.ID, false)
	at := p.due(t).Add(time.Minute)
	p.claim(t, p.primary, at, "")
	p.claim(t, p.other, at, p.account.ID)
}
