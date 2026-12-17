package web

import (
	"net/http"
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
				{"Fable · Weekly", "2.0%", "2.00", "98.0%", "Resets 22 Nov 03:30 CET", "Stale window"},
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
