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

func TestUsageAllowanceRowDrawsTheLastThreeHours(t *testing.T) {
	end := time.Date(2026, 12, 31, 18, 51, 0, 0, time.UTC)
	a := recentAccount("Row", end, func(int) ops.UsageRecentSlot { return ops.UsageRecentSlot{Used: new(12.0)} }, func(i int) float64 { return map[int]float64{2: 1.5}[i] })
	without := recentAccount("Without", end, func(int) ops.UsageRecentSlot { return ops.UsageRecentSlot{} }, nil)
	without.Recent = nil
	for i := range a.Recent.Windows[1].Slots {
		a.Recent.Windows[1].Slots[i].Checked = i != 5 && (i < 20 || i > 23)
	}
	a.Recent.Windows[1].Slots[10].Gained = 3

	view := describeUsageRecent(a)
	row := view.spark(a.Windows[0])
	// Flat, not checked in slot 5, a peak of three points at 10 and one point at 34.
	for _, want := range []string{"M0 18L5 18.0", "L50 18M60 18L65 18.0", "L200 18M240 18L245 18.0", "L105 2.0L115 18.0", "L345 9.5L355 18.0L360 18"} {
		if !strings.Contains(row.Known, want) {
			t.Errorf("no %q in %q", want, row.Known)
		}
	}
	// Four slots in a row are one stroke, or their dashes close to a line.
	if row.Held != "M50 18H60M200 18H240" || row.Width != 360 {
		t.Errorf("not checked = %q, width %d", row.Held, row.Width)
	}
	if !strings.HasPrefix(row.Work, "M0 18L5 18.0L15 18.0L25 2.0L35 18.0") || !strings.HasSuffix(row.Work, "L360 18Z") {
		t.Errorf("work = %q", row.Work)
	}
	if row.Text != "+1 point in 15 min · +4 points in 3 h · Claude Code work (grey) $1.50 in 3 h" {
		t.Errorf("text = %q", row.Text)
	}
	// One point stays visible beside a jump of thirty.
	jump := usageRecentPeaks([]ops.UsageRecentSlot{{Checked: true, Gained: 30}, {Checked: true, Gained: 1}}, "")
	if jump.Known != "M0 18L5 2.0L15 12.8L20 18" {
		t.Errorf("one point beside thirty: %q", jump.Known)
	}
	week := (7 * 24 * time.Hour).Milliseconds()
	for _, none := range []*usageSpark{view.spark(ops.UsageWindow{Scope: "model Fable", Period: "rolling", DurationMS: &week}), describeUsageRecent(without).spark(without.Windows[0])} {
		if none == nil || none.Width != 0 {
			t.Errorf("an allowance without these hours draws %+v", none)
		}
	}

	for _, page := range []struct {
		path                 string
		heads, charts, empty int
	}{{"/usage", 1, 1, 1}, {"/usage?view=accounts", 0, 0, 0}} {
		f := usagePageFixtures().on(ops.OpUsageList, func(args map[string]any) (any, error) {
			out := ops.UsageListResult{AsOf: end.UnixMilli()}
			if args["section"] == "accounts" {
				out.Accounts = []ops.UsageAccountRow{a, without}
			}
			return out, nil
		})
		connect(t, f)
		res := onbGet(t, onbAdmin(t), page.path)
		body := html.UnescapeString(mainOf(t, res.Body.String()))
		heads, charts := strings.Count(body, "usage-spark-title"), strings.Count(body, `<svg viewBox="0 0 360 20"`)
		if empty := strings.Count(body, `class="usage-spark"`) - charts; heads != page.heads || charts != page.charts || empty != page.empty {
			t.Errorf("%s: %d headings, %d charts, %d rows without one", page.path, heads, charts, empty)
		}
		if page.heads == 0 {
			continue
		}
		reset, chart, pace := strings.Index(body, `class="usage-limit-reset"`), strings.Index(body, `class="usage-spark"`), strings.Index(body, `class="usage-rate"`)
		if reset < 0 || chart < reset || pace < chart {
			t.Errorf("the chart is not between Reset and Pace: %d, %d, %d", reset, chart, pace)
		}
	}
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
