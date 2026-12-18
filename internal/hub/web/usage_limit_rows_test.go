package web

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestUsageQuotaRowsKeepScopeAndValuesTogether(t *testing.T) {
	now := time.Date(2026, 11, 21, 14, 30, 0, 0, time.UTC)
	at := now.UnixMilli()
	week := (7 * 24 * time.Hour).Milliseconds()
	longModel := "Example model name with a long provider version suffix"
	window := func(scope string, used float64, reset *int64) ops.UsageWindow {
		return ops.UsageWindow{Scope: scope, Period: "rolling", DurationMS: &week, UsedPercent: new(used), ResetsAt: reset}
	}
	id := ops.UsageID("account", "distinct limits")
	row := ops.UsageAccountRow{WorkerID: "build", UsageAccount: ops.UsageAccount{
		ID: id, Provider: "Anthropic", AuthMode: "subscription", NativeLabel: "synthetic@example.test", Source: "claude-usage", ObservedAt: at,
		Windows: []ops.UsageWindow{
			window("general", 7, new(now.Add(48*time.Hour).UnixMilli())),
			window("model Fable", 2, new(now.Add(12*time.Hour).UnixMilli())),
			window("model "+longModel, 0, nil),
			window("seven_day_opus", 100, nil),
			window("seven_day_sonnet", 40, new(now.Add(-time.Hour).UnixMilli())),
		},
	}}
	row.Windows[1].MeasuredAt = now.Add(-time.Hour).UnixMilli()
	rows := []ops.UsageAccountRow{row}
	overview := ops.SummarizeUsage(rows, now)
	f := usagePageFixtures().reply(ops.OpUsageList, ops.UsageListResult{AsOf: at, Accounts: rows, Overview: &overview})
	connect(t, f)
	srv := adminServer(t)

	for _, tc := range []struct{ view, rowKey string }{{"overview", "subscription-" + id}, {"accounts", "account-" + id}} {
		t.Run(tc.view, func(t *testing.T) {
			res := get(t, srv, "/usage?view="+tc.view, "X-Test-Session", userHeader)
			if res.Code != http.StatusOK {
				t.Fatalf("usage request = %d", res.Code)
			}
			doc := parse(t, res.Body.String())
			accounts := find(doc, func(n *html.Node) bool { return n.Data == "tr" && attr(n, "data-key") == tc.rowKey })
			if len(accounts) != 1 {
				t.Fatalf("got %d account rows, want 1", len(accounts))
			}
			account := accounts[0]
			limits := find(account, func(n *html.Node) bool { return n.Data == "li" && attr(n, "class") == "usage-limit" })
			if len(limits) != 3 {
				t.Fatalf("got %d labeled limit rows, want 3 compact previews", len(limits))
			}
			for i, want := range []struct {
				label, used, meter, remaining, reset, pace string
			}{
				{"All models · Weekly", "7.0%", "7.00", "93.0%", "Resets 23 Nov 15:30 CET", "Within pace"},
				{"Fable · Weekly", "2.0%", "2.00", "98.0%", "Resets 22 Nov 03:30 CET", "Read 1h ago"},
				{longModel + " · Weekly", "0.0%", "0.00", "100.0%", "Reset unknown", "Unknown pace"},
			} {
				mustHave(t, text(limits[i]), want.label, want.used+" used")
				meters := find(limits[i], func(n *html.Node) bool { return n.Data == "meter" })
				if len(meters) != 1 || attr(meters[0], "min") != "0" || attr(meters[0], "max") != "100" || attr(meters[0], "value") != want.meter {
					t.Fatalf("%s meter does not share the row or use its exact value and scale", want.label)
				}
				if tc.view == "overview" {
					mustHave(t, text(limits[i]), want.remaining+" remaining", want.reset, want.pace)
				}
			}
			details := find(account, func(n *html.Node) bool { return n.Data == "article" && hasAttr(n, "popover") })
			if len(details) != 1 {
				t.Fatalf("got %d account details panels, want 1", len(details))
			}
			mustHave(t, text(account), "+1 more")
			mustHave(t, text(details[0]), "All models · Weekly limit", "Fable · Weekly limit", "Opus models · Weekly limit", "Limit reached", "Sonnet models · Weekly limit")
			if tc.view == "overview" {
				groups := find(doc, func(n *html.Node) bool { return n.Data == "table" && attr(n, "id") == "usage-limit-summary" })
				if len(groups) != 1 {
					t.Fatalf("got %d quota summaries, want 1", len(groups))
				}
				labels := text(groups[0])
				mustHave(t, labels, "All models · Weekly limit", "Fable · Weekly limit", "7.0%", "Opus models · Weekly limit", "100.0%")
				if strings.Contains(labels, "Model Fable") || strings.Contains(labels, "9.0%") {
					t.Fatalf("summary exposed a producer label or combined allowances: %s", labels)
				}
			}
		})
	}
}

func TestUsageWeeklyMarkersFollowEachAllowance(t *testing.T) {
	// The general and Fable resets fall on different weekdays. Fable crosses the
	// Warsaw autumn clock change. Use elapsed instants and the Hub read time.
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	at := now.UnixMilli()
	week := (7 * 24 * time.Hour).Milliseconds()
	fiveHours := (5 * time.Hour).Milliseconds()
	window := func(scope string, used float64, untilReset time.Duration) ops.UsageWindow {
		return ops.UsageWindow{
			Scope: scope, Period: "rolling", DurationMS: &week,
			UsedPercent: new(used), ResetsAt: new(now.Add(untilReset).UnixMilli()),
		}
	}
	account := func(name string, windows ...ops.UsageWindow) ops.UsageAccountRow {
		return ops.UsageAccountRow{WorkerID: "build", UsageAccount: ops.UsageAccount{
			ID: ops.UsageID("account", name), Provider: "Anthropic", AuthMode: "subscription",
			NativeLabel: name, Source: "claude-usage", ObservedAt: at, Windows: windows,
		}}
	}

	general := window("general", 83, 126*time.Hour)
	fable := window("model Fable", 0, 42*time.Hour)
	fable.MeasuredAt = now.Add(-time.Hour).UnixMilli()
	opus := window("seven_day_opus", 100, 84*time.Hour)
	opus.Period = "fixed"
	start := window("model Example start", 3, 168*time.Hour)
	missingReset := window("model Example unknown", 9, 0)
	missingReset.ResetsAt = nil
	beforeStart := window("model Example future", 8, 168*time.Hour+time.Millisecond)
	expired := window("model Example expired", 36, 0)
	pastReset := window("model Example past", 17, -time.Millisecond)
	short := window("five_hour", 51, 2*time.Hour)
	short.DurationMS = &fiveHours
	missingDuration := window("seven_day_oauth_apps", 24, 84*time.Hour)
	missingDuration.DurationMS = nil
	total := window("model Example total", 21, 84*time.Hour)
	total.Period = "total"
	rows := []ops.UsageAccountRow{
		account("Independent allowances", general, fable, opus),
		account("Start and unknown timing", start, missingReset, beforeStart),
		account("Other windows", expired, short, missingDuration),
		account("Other periods", pastReset, total),
	}
	overview := ops.SummarizeUsage(rows, now)
	result := ops.UsageListResult{Accounts: rows, Overview: &overview}
	f := usagePageFixtures().on(ops.OpUsageList, func(map[string]any) (any, error) { return result, nil })
	connect(t, f)
	srv := adminServer(t)
	isMarker := func(n *html.Node) bool { return n.Data == "svg" && attr(n, "class") == "usage-week-marker" }

	type allowance struct {
		account int
		label   string
		meter   string
		tick    *float64
	}
	checks := []allowance{
		{0, "All models · Weekly", "83.00", new(25.0)},
		{0, "Fable · Weekly", "0.00", new(75.0)},
		{0, "Opus models · Weekly", "100.00", new(50.0)},
		{1, "Example start · Weekly", "3.00", new(0.0)},
		{1, "Example unknown · Weekly", "9.00", nil},
		{1, "Example future · Weekly", "8.00", nil},
		{2, "All models · 5-hour", "51.00", nil},
		{2, "OAuth apps · Weekly", "24.00", nil},
		{2, "Example expired · Weekly", "", nil},
		{3, "Example past · Weekly", "", nil},
		{3, "Example total · Weekly", "21.00", nil},
	}

	for _, view := range []struct{ query, key string }{{"overview", "subscription-"}, {"accounts", "account-"}} {
		t.Run(view.query, func(t *testing.T) {
			load := func(t *testing.T, at time.Time, headers ...string) *html.Node {
				t.Helper()
				result.AsOf = at.UnixMilli()
				headers = append(headers, "X-Test-Session", userHeader)
				res := get(t, srv, "/usage?view="+view.query, headers...)
				if res.Code != http.StatusOK {
					t.Fatalf("usage request = %d", res.Code)
				}
				return parse(t, res.Body.String())
			}
			verify := func(t *testing.T, doc *html.Node, check allowance) {
				t.Helper()
				accountRows := find(doc, func(n *html.Node) bool {
					return n.Data == "tr" && attr(n, "data-key") == view.key+rows[check.account].ID
				})
				if len(accountRows) != 1 {
					t.Fatalf("account rows = %d, want 1", len(accountRows))
				}
				labels := find(accountRows[0], func(n *html.Node) bool {
					return attr(n, "class") == "usage-limit-label" && text(n) == check.label
				})
				if check.meter == "" {
					if len(labels) != 0 || len(find(accountRows[0], isMarker)) != 0 {
						t.Fatal("ended allowance appeared in the comparison rows or had a marker")
					}
					mustHave(t, text(accountRows[0]), check.label+" limit", "Allowance reset")
					return
				}
				if len(labels) != 1 {
					t.Fatalf("allowance labels = %d, want 1", len(labels))
				}
				limit := labels[0].Parent
				meters := find(limit, func(n *html.Node) bool { return n.Data == "meter" })
				if len(meters) != 1 || attr(meters[0], "value") != check.meter {
					t.Fatalf("allowance lost its original meter value %s", check.meter)
				}
				markers := find(limit, isMarker)
				if check.tick == nil {
					if len(markers) != 0 {
						t.Fatal("unexpected weekly marker")
					}
					return
				}
				if len(markers) != 1 || markers[0].Parent != meters[0].Parent || attr(meters[0].Parent, "class") != "usage-meter" {
					t.Fatalf("expected one weekly marker beside the allowance meter, got %d", len(markers))
				}
				lines := find(markers[0], func(n *html.Node) bool { return n.Data == "line" })
				if len(lines) != 1 || attr(markers[0], "aria-hidden") != "true" {
					t.Fatal("expected a decorative line in the weekly marker")
				}
				for _, key := range []string{"x1", "x2"} {
					value := attr(lines[0], key)
					number, ok := strings.CutSuffix(value, "%")
					position, err := strconv.ParseFloat(number, 64)
					if !ok || err != nil || !(math.Abs(position-*check.tick) < 0.001) {
						t.Errorf("weekly marker %s = %q, want %g%%", key, value, *check.tick)
					}
				}
			}
			doc := load(t, now)
			for _, check := range checks {
				t.Run(check.label, func(t *testing.T) { verify(t, doc, check) })
			}
			t.Run("refresh advances time but preserves consumed quota", func(t *testing.T) {
				later := load(t, now.Add(21*time.Hour), "HX-Request", "true")
				verify(t, later, allowance{0, "All models · Weekly", "83.00", new(37.5)})
			})
		})
	}
}
