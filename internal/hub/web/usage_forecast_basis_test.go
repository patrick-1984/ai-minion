package web

import (
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// Each fallback basis names itself, so a reader can tell six hours from
// another interval and from the average since the allowance started.
func TestUsageResetForecastNamesItsBasis(t *testing.T) {
	to := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		basis          string
		covered        time.Duration
		partial        bool
		want, unwanted string
	}{
		{"six_hours", 6 * time.Hour, false, "6h covered", "Short history"},
		{"nearest_interval", 2 * time.Hour, true, "Short history · 2h covered", "Longer interval"},
		{"nearest_interval", 9 * time.Hour, true, "Longer interval · no reading near six hours back · 9h covered", "Short history"},
		{"cycle_average", 100 * time.Hour, true, "Average since this allowance started", "Change of"},
	} {
		t.Run(tc.basis+"/"+tc.covered.String(), func(t *testing.T) {
			v := describeUsageResetForecast(&ops.UsageResetForecast{Status: "estimated", Evidence: "measured", LookbackHours: 6,
				Basis: tc.basis, From: to.Add(-tc.covered).UnixMilli(), To: to.UnixMilli(), CoveredMS: tc.covered.Milliseconds(),
				Partial: tc.partial, UsedPoints: new(12.0), UsedPercent: new(49.0), DemandPercent: new(49.0), Risk: "green"})
			if v.Value != "49%" || v.Basis != tc.basis || v.Partial != tc.partial || !strings.Contains(v.Interval, tc.want) ||
				strings.Contains(v.Interval, tc.unwanted) || !strings.Contains(v.Description, tc.want) {
				t.Fatalf("view = %+v, want %q without %q", v, tc.want, tc.unwanted)
			}
		})
	}
}
