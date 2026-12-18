package quota

import "github.com/patrick-1984/ai-minion/internal/ops"

// NativeWindow contains only the quota identity and a bounded series of
// balances actually returned by the native reader. Worker and lease identity
// are fenced by the store. A source change cannot transfer coverage.
type NativeWindow struct {
	AccountID string  `json:"account_id"`
	Plan      string  `json:"plan"`
	Scope     string  `json:"scope"`
	Unit      string  `json:"unit,omitempty"`
	Period    string  `json:"period"`
	Duration  int64   `json:"duration"`
	Reset     int64   `json:"reset"`
	Points    []Point `json:"points"`
}

func (n NativeWindow) matches(a ops.UsageAccount, w ops.UsageWindow) bool {
	return n.AccountID != "" && n.AccountID == a.ID && n.Plan == a.Plan &&
		n.Scope == w.Scope && n.Unit == w.Unit && n.Period == w.Period &&
		w.DurationMS != nil && n.Duration == *w.DurationMS && w.ResetsAt != nil && n.Reset == *w.ResetsAt
}

// RecordNative replaces the set. Omitted allowances lose check evidence.
// Call only with a successful, authorized, unmerged account lease response.
func RecordNative(previous []NativeWindow, raw ops.UsageAccount, checkedAt int64) []NativeWindow {
	if raw.ID == "" || raw.Provider != "Anthropic" || raw.Source != "claude-usage" || raw.AuthMode != "subscription" ||
		raw.CustomEndpoint || raw.EndpointOrigin != "" || raw.SourceSessionID != "" ||
		raw.TimeSource != "worker_measured" || raw.ObservedAt != checkedAt || checkedAt <= 0 {
		return nil
	}
	out := make([]NativeWindow, 0, len(raw.Windows))
windows:
	for _, w := range raw.Windows {
		if w.Period != "rolling" || !w.InMeasuredCycle(checkedAt, checkedAt) ||
			w.MeasuredAt != 0 && w.MeasuredAt != checkedAt {
			continue
		}
		point := Point{At: checkedAt, Used: *w.UsedPercent}
		series := NativeWindow{
			AccountID: raw.ID, Plan: raw.Plan, Scope: w.Scope, Unit: w.Unit, Period: w.Period,
			Duration: *w.DurationMS, Reset: *w.ResetsAt, Points: []Point{point},
		}
		for _, n := range previous {
			if len(n.Points) == 0 || !n.matches(raw, w) {
				continue
			}
			last := n.Points[len(n.Points)-1]
			if last.At >= checkedAt || last.Used > point.Used {
				continue windows
			}
			series.Points = checkpoints(n.Points, last.At, last.Used, point.At, point.Used)
			break
		}
		out = append(out, series)
	}
	return out
}

// MatchNative keeps conditional estimates separate from the actual reading.
// A repeated CLI response may be cached, so it cannot advance the measurement
// clock or produce a zero-consumption measurement. Never mix in a session's trend.
func MatchNative(a ops.UsageAccount, w ops.UsageWindow, native []NativeWindow, now int64) *ops.UsageNativeCheck {
	measured := w.MeasurementTime(a.ObservedAt)
	if a.AuthMode != "subscription" || a.CustomEndpoint || a.EndpointOrigin != "" || a.Provider != "Anthropic" ||
		!a.ClaudeQuotaSource() || w.MeasuredAt < 0 || w.MeasuredAt > a.ObservedAt || !w.InMeasuredCycle(measured, now) {
		return nil
	}
	for _, series := range native {
		if !series.matches(a, w) || len(series.Points) == 0 {
			continue
		}
		last := series.Points[len(series.Points)-1]
		if last.At < measured || last.At > now || now-last.At > ops.UsageMeterMaxAge.Milliseconds() ||
			last.Used != *w.UsedPercent {
			continue
		}
		// Work on a value copy only. The original observation and its
		// monitor, averages and measured lookbacks remain unchanged.
		w.MeasuredAt = last.At
		estimated := Insight(w, last.At, now, Trend{Points: series.Points})
		for i := range estimated.Forecasts {
			f := &estimated.Forecasts[i]
			if f.Status == "estimated" {
				f.Status = "if_unchanged"
			}
		}
		for i := range estimated.Lookbacks {
			look := &estimated.Lookbacks[i]
			if obs := look.Observation; obs != nil {
				if obs.UsedPoints == 0 {
					look.Status, look.Observation, look.ComparedAt = "unchanged", nil, obs.From
				} else {
					look.Status = "reported"
				}
			}
		}
		return &ops.UsageNativeCheck{CheckedAt: last.At, Pace: estimated.Pace,
			ExpectedUsedPercent: estimated.ExpectedUsedPercent, BudgetDeltaPoints: estimated.BudgetDeltaPoints,
			PaceDeltaPercent: estimated.PaceDeltaPercent, Forecasts: estimated.Forecasts, Lookbacks: estimated.Lookbacks}
	}
	return nil
}
