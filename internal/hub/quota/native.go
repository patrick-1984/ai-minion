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

// FirstAnswered is when the provider first returned the last amount. A later
// check with the same amount can have read a cached answer. The first one can
// have been replaced in its checkpoint by a repeat: it is no older than that.
func (n NativeWindow) FirstAnswered() int64 {
	i := len(n.Points) - 1
	for ; i >= 0; i-- {
		p := n.Points[i]
		if p.NativeRepeat != nil && !*p.NativeRepeat {
			return p.At
		}
		if i == 0 || n.Points[i-1].Used != p.Used {
			return p.At - p.At%spacing
		}
	}
	return 0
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
		// The provider's own date, when the reply carries one. Without it
		// the time of the check stands in, and a repeat may be a cached one.
		at, dated := checkedAt, w.MeasuredAt > 0
		if dated {
			at = w.MeasuredAt
		}
		if w.Period != "rolling" || at > checkedAt || !w.InMeasuredCycle(at, checkedAt) {
			continue
		}
		point := Point{At: at, Used: *w.UsedPercent, NativeRepeat: new(false)}
		series := NativeWindow{
			AccountID: raw.ID, Plan: raw.Plan, Scope: w.Scope, Unit: w.Unit, Period: w.Period,
			Duration: *w.DurationMS, Reset: *w.ResetsAt, Points: []Point{point},
		}
		for _, n := range previous {
			if len(n.Points) == 0 || !n.matches(raw, w) {
				continue
			}
			last := n.Points[len(n.Points)-1]
			switch {
			case last.At >= checkedAt:
				continue windows
			case dated && last.At >= at:
				// The same or an earlier answer again adds no point.
				series.Points = n.Points
			case last.Used > point.Used:
				// A corrected balance begins a new history.
			default:
				point.NativeRepeat = new(!dated && last.Used == point.Used)
				series.Points = checkpoints(n.Points, last, point)
			}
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
	return MatchNativeWithReset(a, w, native, now).Check
}

// NativeMatch keeps the reset candidate private until ResolveResetForecast
// selects the evidence for the entire window insight.
type NativeMatch struct {
	Check         *ops.UsageNativeCheck
	resetForecast *ops.UsageResetForecast
}

// MatchNativeWithReset derives both projections from the same authorized reply.
func MatchNativeWithReset(a ops.UsageAccount, w ops.UsageWindow, native []NativeWindow, now int64) NativeMatch {
	measured := w.MeasurementTime(a.ObservedAt)
	if a.AuthMode != "subscription" || a.CustomEndpoint || a.EndpointOrigin != "" || a.Provider != "Anthropic" ||
		!a.ClaudeQuotaSource() || w.MeasuredAt < 0 || w.MeasuredAt > a.ObservedAt || !w.InMeasuredCycle(measured, now) {
		return NativeMatch{}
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
		return NativeMatch{
			Check: &ops.UsageNativeCheck{CheckedAt: last.At, Pace: estimated.Pace,
				ExpectedUsedPercent: estimated.ExpectedUsedPercent, BudgetDeltaPoints: estimated.BudgetDeltaPoints,
				PaceDeltaPercent: estimated.PaceDeltaPercent, Forecasts: estimated.Forecasts, Lookbacks: estimated.Lookbacks},
			resetForecast: nativeResetEstimate(w, measured, last, series.Points),
		}
	}
	return NativeMatch{}
}

func nativeResetEstimate(w ops.UsageWindow, measured int64, last Point, points []Point) *ops.UsageResetForecast {
	forecast := resetEstimate(w, last, points, "if_unchanged")
	if forecast == nil || forecast.CoveredMS == 0 || last.At != measured || nativeMayBeCached(last) {
		return forecast
	}
	// An equal check and measurement can anchor a change in returned
	// amounts. An earlier endpoint that repeated its predecessor still
	// depends on the freshness of that provider balance.
	for _, p := range points {
		if p.At == forecast.From {
			if p.Used < last.Used && !nativeMayBeCached(p) {
				forecast.Evidence = "native_reported"
			}
			break
		}
	}
	return forecast
}

func nativeMayBeCached(p Point) bool {
	// Legacy checkpoints could have replaced the first reply in the same
	// slot, making an older repeat impossible to distinguish.
	return p.NativeRepeat == nil || *p.NativeRepeat
}
