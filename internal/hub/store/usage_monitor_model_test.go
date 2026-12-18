package store

import (
	"testing"
	"time"
)

// A successful no-turn check and a delivered isolated turn can both justify
// a normal read. They are never themselves evidence of a quota measurement.
func TestMonitorRechecksOnlyAnEligibleNativeCollector(t *testing.T) {
	for _, tc := range []struct {
		name, status, collector, lease, source string
		failures                               int
		queued, held                           bool
	}{
		{"no inference", "native", "ready", "", "", 0, true, false},
		{"permitted turn", "awaiting", "ready", "", "", 0, true, true},
		{"unknown outcome", "uncertain", "ready", "", "", 0, false, true},
		{"unsupported model", "model_unavailable", "ready", "", "", 0, false, false},
		{"cooldown", "native", "rate_limited", "", "", 1, false, false},
		{"lease", "native", "querying", "another", "", 0, false, false},
		{"pinned passive", "native", "passive", "", "other", 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			now := time.Now().Truncate(time.Millisecond)
			f := seedMonitor(t, s, "observer", 1, now)
			markMonitor(t, s, f, now)
			job := claimMonitor(t, s, now)
			if ok, err := s.ReserveUsagePrompt(ctx, job, now); err != nil || !ok {
				t.Fatalf("reserve %t %v", ok, err)
			}
			before := getMonitor(t, s, f)
			id := job.AccountID
			if _, err := s.db.ExecContext(ctx, "UPDATE usage_accounts SET can_poll=1 WHERE account_id=?", id); err != nil {
				t.Fatal(err)
			}
			later := now.Add(time.Hour).UnixMilli()
			probe := now.Add(-time.Minute).UnixMilli()
			if _, err := s.db.ExecContext(ctx, `UPDATE usage_collectors SET requested=0,status=?,lease_id=?,preferred_session=?,failures=?,last_probe=?,next_due=? WHERE account_id=?`,
				tc.collector, tc.lease, tc.source, tc.failures, probe, later, id); err != nil {
				t.Fatal(err)
			}
			if err := s.FinishUsageMonitor(ctx, job, tc.status, now); err != nil {
				t.Fatal(err)
			}
			var requested, held bool
			var next int64
			if err := s.db.QueryRowContext(ctx, `SELECT c.requested,c.next_due,p.held FROM usage_collectors c JOIN usage_monitor_prompts p ON p.account_id=c.account_id WHERE p.account_id=?`, id).Scan(&requested, &next, &held); err != nil {
				t.Fatal(err)
			}
			if held != tc.held || requested != tc.queued || requested && next != probe+300000 || !requested && next != later {
				t.Fatalf("request %v next %d hold %v", requested, next, held)
			}
			after := getMonitor(t, s, f)
			if after.Status != tc.status || after.LastEvidence != before.LastEvidence {
				t.Fatalf("unproven quota or changed result: %v", after.Status)
			}
		})
	}
}
