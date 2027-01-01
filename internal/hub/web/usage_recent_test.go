package web

import (
	"html"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func recentAccount(alias string, end time.Time, draw func(slot int) ops.UsageRecentSlot, work func(slot int) float64) ops.UsageAccountRow {
	const slot, n = int64(5 * 60 * 1000), 36
	until := (end.UnixMilli()/slot + 1) * slot
	week, five := (7 * 24 * time.Hour).Milliseconds(), (5 * time.Hour).Milliseconds()
	r := &ops.UsageRecent{From: until - n*slot, Until: until, SlotMS: slot, Windows: []ops.UsageRecentWindow{
		{Scope: "five_hour", Period: "rolling", DurationMS: &five}, {Scope: "weekly", Period: "rolling", DurationMS: &week},
	}}
	for i := range n {
		s := draw(i)
		r.Windows[0].Slots = append(r.Windows[0].Slots, s)
		flat := ops.UsageRecentSlot{Used: new(21.0), Checked: s.Checked}
		if i >= 34 {
			flat.Used = new(22.0)
		}
		if i == 34 {
			flat.Gained = 1
		}
		r.Windows[1].Slots = append(r.Windows[1].Slots, flat)
		if work != nil {
			r.WorkUSD = append(r.WorkUSD, work(i))
		}
	}
	return ops.UsageAccountRow{WorkerID: onbWorkerID, Alias: alias, PlanLabel: "Team", Recent: r, UsageAccount: ops.UsageAccount{
		ID: ops.UsageID("recent", alias), Provider: "Anthropic", AuthMode: "subscription", Source: "claude-usage", ObservedAt: end.UnixMilli(),
		Windows: []ops.UsageWindow{{Scope: "weekly", Period: "rolling", DurationMS: &week, UsedPercent: new(22.0), ResetsAt: new(until + week/2)}},
	}}
}

func TestUsageShowsTheLastThreeHours(t *testing.T) {
	end := time.Date(2026, 12, 31, 18, 51, 0, 0, time.UTC)
	used := 60.0
	busy := recentAccount("Busy", end, func(i int) ops.UsageRecentSlot {
		s := ops.UsageRecentSlot{Checked: i < 8 || i > 12}
		if s.Checked && i%3 == 0 {
			s.Gained = 4
			used += 4
		}
		if i == 24 {
			used, s.Gained, s.Reset = 3, 3, true
		}
		s.Used = new(used)
		return s
	}, func(i int) float64 { return float64(i%7) * 0.8 })
	idle := recentAccount("Idle", end, func(int) ops.UsageRecentSlot { return ops.UsageRecentSlot{Used: new(12.0), Checked: true} }, nil)
	unread := recentAccount("Unread", end, func(int) ops.UsageRecentSlot { return ops.UsageRecentSlot{} }, nil)
	without := recentAccount("Older Hub", end, func(int) ops.UsageRecentSlot { return ops.UsageRecentSlot{} }, nil)
	without.Recent = nil
	f := usagePageFixtures().on(ops.OpUsageList, func(args map[string]any) (any, error) {
		out := ops.UsageListResult{AsOf: end.UnixMilli()}
		if args["section"] == "accounts" {
			if args["recent"] != true {
				t.Error("the overview did not ask for the recent hours")
			}
			out.Accounts = []ops.UsageAccountRow{busy, idle, unread, without}
		}
		return out, nil
	})
	connect(t, f)
	res := onbGet(t, onbAdmin(t), "/usage")
	if res.Code != http.StatusOK {
		t.Fatalf("page = %d", res.Code)
	}
	if path := os.Getenv("MINION_TEST_USAGE_RECENT_HTML"); path != "" {
		if err := os.WriteFile(path, res.Body.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	body := html.UnescapeString(mainOf(t, res.Body.String()))
	if n := strings.Count(body, "data-usage-recent aria"); n != 3 {
		t.Fatalf("%d cards, want 3", n)
	}
	if table, charts := strings.Index(body, "Subscription accounts"), strings.Index(body, "Last 3 hours"); table < 0 || charts < table {
		t.Errorf("the summary table does not come before the charts: %d, %d", table, charts)
	}
	mustHave(t, body, "Last 3 hours", "All models · Weekly limit", "All models · 5-hour limit", "Claude Code work · API price",
		"+1 point in 15 min", "No change in 15 min · none in 3 h", "No reading in 3 h",
		"16:55–17:00 · ", "3% used, new cycle", ", not checked", "<span>16:55</span>", "<span>now</span>")
}

func TestUsageRecentLineKeepsOnePointVisible(t *testing.T) {
	end := time.Date(2026, 12, 31, 18, 51, 0, 0, time.UTC)
	a := recentAccount("One", end, func(i int) ops.UsageRecentSlot {
		return ops.UsageRecentSlot{Used: new(12.0), Checked: i < 20}
	}, nil)
	view := describeUsageRecent(a)
	weekly := view.Lanes[1]
	if weekly.High != "23%" || weekly.Low != "19%" || !weekly.Moved || weekly.Now != "22% used" {
		t.Fatalf("lane %+v", weekly)
	}
	// 21% to 22% is a quarter of the height.
	if !strings.Contains(weekly.Held, "V22.0V12.0") {
		t.Fatalf("no visible step in %q", weekly.Held)
	}
	still := view.Lanes[0]
	if still.Moved || still.Change != "Not checked since 18:35 · none in 3 h" {
		t.Fatalf("lane %+v", still)
	}
	if still.Slots[19].State != "same" || still.Slots[20].State != "" || strings.Contains(still.Slots[20].Text, "no change") {
		t.Fatal("measured and not measured look the same")
	}
	// After a reset nothing is known until the next reading.
	a.Recent.Windows[0].Slots[35].Used = nil
	if now := describeUsageRecent(a).Lanes[0].Now; now != "Unknown" {
		t.Fatalf("an expired balance is shown as %q", now)
	}
}
