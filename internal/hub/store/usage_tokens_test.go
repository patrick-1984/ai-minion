package store

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func expectOverviewTokens(t *testing.T, s *Store, visible []ops.WorkerInfo, owner string, args ops.UsageListArgs, now time.Time, want ops.UsageTokenSummary) {
	t.Helper()
	args.Section = "overview"
	got, err := s.ReadUsage(t.Context(), visible, owner, args, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Overview == nil {
		t.Fatal("overview is missing")
	}
	if !reflect.DeepEqual(got.Overview.Tokens, &want) {
		actual, _ := json.Marshal(got.Overview.Tokens)
		expected, _ := json.Marshal(want)
		t.Fatalf("tokens = %s, want %s", actual, expected)
	}
}

func TestUsageOverviewTokensFollowLiveSessionScope(t *testing.T) {
	s := openTest(t)
	workers, report, now := usageFixture(t, s, 0)
	account := report.Accounts[0].ID
	session := func(name string, counters ops.UsageCounters) ops.UsageSession {
		return ops.UsageSession{ID: ops.UsageID("token-session", name), Name: name, AuthMode: "subscription",
			AccountID: account, Provider: report.Accounts[0].Provider, Source: "fixture", ObservedAt: now.UnixMilli(), UsageCounters: counters}
	}
	save := func(worker ops.WorkerInfo, at time.Time, sessions ...ops.UsageSession) {
		t.Helper()
		sample := report
		sample.ObservedAt, sample.Sessions = at.UnixMilli(), sessions
		if err := s.SaveUsage(t.Context(), worker.ID, worker.OwnerID, sample, at); err != nil {
			t.Fatal(err)
		}
	}
	work := session("working", ops.UsageCounters{InputTokens: new(int64(10)), OutputTokens: new(int64(4))})
	partial := session("partial", ops.UsageCounters{OutputTokens: new(int64(7)), CacheReadTokens: new(int64(3000))})
	retired := session("retired", ops.UsageCounters{InputTokens: new(int64(500)), OutputTokens: new(int64(750))})
	save(workers[0], now, work, partial, retired)
	later := now.Add(2 * time.Hour)
	work.InputTokens, work.OutputTokens, work.ObservedAt = new(int64(20)), new(int64(5)), later.UnixMilli()
	unknown := session("reasoning only", ops.UsageCounters{ReasoningTokens: new(int64(2000)), CacheWriteTokens: new(int64(1000))})
	unknown.ObservedAt = later.Add(time.Second).UnixMilli()
	stopped := session("stopped", ops.UsageCounters{InputTokens: new(int64(500)), OutputTokens: new(int64(750))})
	stopped.ObservedAt, stopped.StoppedAt = later.UnixMilli(), new(later.UnixMilli())
	save(workers[0], later.Add(2*time.Second), work, partial, unknown, stopped)
	peer := work // Same native session ID on another Worker is a distinct session.
	peerAt := later.Add(3 * time.Second)
	peer.InputTokens, peer.OutputTokens, peer.ObservedAt = new(int64(100)), new(int64(200)), peerAt.UnixMilli()
	save(workers[1], peerAt, peer)

	bucket := func(kind string, ids ...string) string {
		t.Helper()
		b, err := s.SetUsageBucket(t.Context(), "alice", workers, ops.UsageBucketSetArgs{Action: "save", Kind: kind, Label: "Fixture " + kind})
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.SetUsageBucket(t.Context(), "alice", workers, ops.UsageBucketSetArgs{Action: "assign", Kind: kind, BucketID: b.ID, Members: ids})
		if err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	providerBucket := bucket("provider", account)
	sessionBucket := bucket("session", ops.UsageID("hub-session", workers[0].ID, partial.ID), ops.UsageID("hub-session", workers[1].ID, peer.ID))
	firstWorker := ops.UsageTokenSummary{Sessions: 3, InputSessions: 1, OutputSessions: 2, InputTokens: new(int64(20)), OutputTokens: new(int64(12)),
		ObservedAt: later.UnixMilli(), OldestObservedAt: now.UnixMilli()}
	for _, test := range []struct {
		name    string
		visible []ops.WorkerInfo
		owner   string
		args    ops.UsageListArgs
		want    ops.UsageTokenSummary
	}{
		{"all authorized sessions, no page truncation", workers, "alice", ops.UsageListArgs{Limit: 1},
			ops.UsageTokenSummary{Sessions: 4, InputSessions: 2, OutputSessions: 3, InputTokens: new(int64(120)), OutputTokens: new(int64(212)),
				ObservedAt: peerAt.UnixMilli(), OldestObservedAt: now.UnixMilli()}},
		{"second Worker unauthorized", workers[:1], "alice", ops.UsageListArgs{}, firstWorker},
		{"provider bucket and Worker filter", workers, "alice", ops.UsageListArgs{WorkerID: workers[0].ID, BucketID: providerBucket}, firstWorker},
		{"session bucket and Worker filter", workers, "alice", ops.UsageListArgs{WorkerID: workers[0].ID, BucketID: sessionBucket},
			ops.UsageTokenSummary{Sessions: 1, OutputSessions: 1, OutputTokens: new(int64(7)), ObservedAt: now.UnixMilli(), OldestObservedAt: now.UnixMilli()}},
		{"private bucket from another owner", workers, "bob", ops.UsageListArgs{BucketID: sessionBucket}, ops.UsageTokenSummary{}},
		{"reassigned Worker", []ops.WorkerInfo{workers[0], {ID: workers[1].ID, OwnerID: "previous owner"}}, "alice", ops.UsageListArgs{}, firstWorker},
	} {
		t.Run(test.name, func(t *testing.T) {
			expectOverviewTokens(t, s, test.visible, test.owner, test.args, peerAt, test.want)
		})
	}
}

func TestUsageOverviewTokensKeepZeroMissingAndOverflowDistinct(t *testing.T) {
	s := openTest(t)
	workers, report, now := usageFixture(t, s, 0)
	read := func(want ops.UsageTokenSummary) {
		t.Helper()
		expectOverviewTokens(t, s, workers, "alice", ops.UsageListArgs{}, now, want)
	}
	session := func(name string, counters ops.UsageCounters) ops.UsageSession {
		return ops.UsageSession{ID: ops.UsageID("extreme-token-session", name), Name: name, AuthMode: "unknown", Source: "fixture",
			ObservedAt: now.UnixMilli(), UsageCounters: counters}
	}
	save := func(sessions ...ops.UsageSession) {
		t.Helper()
		now = now.Add(time.Second)
		report.ObservedAt, report.Sessions = now.UnixMilli(), sessions
		if err := s.SaveUsage(t.Context(), workers[0].ID, workers[0].OwnerID, report, now); err != nil {
			t.Fatal(err)
		}
	}
	read(ops.UsageTokenSummary{})
	missing := session("missing", ops.UsageCounters{CacheReadTokens: new(int64(3000)), ReasoningTokens: new(int64(3000))})
	save(missing)
	read(ops.UsageTokenSummary{Sessions: 1})
	zero := session("zero", ops.UsageCounters{InputTokens: new(int64(0))})
	save(missing, zero)
	read(ops.UsageTokenSummary{Sessions: 2, InputSessions: 1, InputTokens: new(int64(0)), ObservedAt: zero.ObservedAt, OldestObservedAt: zero.ObservedAt})
	large := session("large", ops.UsageCounters{InputTokens: new(int64(math.MaxInt64)), OutputTokens: new(int64(math.MaxInt64 - 1))})
	increment := session("increment", ops.UsageCounters{InputTokens: new(int64(1)), OutputTokens: new(int64(1))})
	save(large, increment)
	read(ops.UsageTokenSummary{Sessions: 2, InputSessions: 2, OutputSessions: 2, InputOverflow: true, OutputTokens: new(int64(math.MaxInt64)),
		ObservedAt: large.ObservedAt, OldestObservedAt: large.ObservedAt})
	last := session("another increment", ops.UsageCounters{OutputTokens: new(int64(1))})
	save(large, increment, last)
	read(ops.UsageTokenSummary{Sessions: 3, InputSessions: 2, OutputSessions: 3, InputOverflow: true, OutputOverflow: true,
		ObservedAt: last.ObservedAt, OldestObservedAt: large.ObservedAt})
}
