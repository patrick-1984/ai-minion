package quota

import (
	"math"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// A checkpoint is a genuine provider reading. The store keeps the last
// observation in each ten-minute slot for at most 24 hours plus one slot.
// This limits each allowance to 146 checkpoints even under rapid updates.
const spacing = hourMS / 6

const resetLookbackHours = 6

type Point struct {
	At           int64   `json:"t"`
	Used         float64 `json:"p"`
	NativeRepeat *bool   `json:"repeated,omitempty"` // absent on measurements and legacy native checkpoints
}

func checkpoints(points []Point, previous, current Point) []Point {
	first := current.At - 24*hourMS - spacing
	out := make([]Point, 0, len(points)+2)
	add := func(p Point) {
		if p.At < first {
			return
		}
		if n := len(out); n > 0 && out[n-1].At/spacing == p.At/spacing {
			out[n-1] = p
		} else {
			out = append(out, p)
		}
	}
	for _, p := range points {
		if p.At < previous.At {
			add(p)
		}
	}
	add(previous)
	add(current)
	return out
}

func compare(used, expected float64) (float64, string) {
	delta := round(100 * (used/expected - 1))
	switch {
	case delta > 5:
		return delta, "too_fast"
	case delta < -5:
		return delta, "too_slow"
	default:
		return delta, "on_target"
	}
}

func position(w ops.UsageWindow, observed, now int64) ops.UsageWindowInsight {
	at := w.MeasurementTime(observed)
	out := ops.UsageWindowInsight{MeasuredAt: at, Pace: "unknown", Reading: "unknown"}
	if now <= 0 {
		return out
	}
	if w.ResetsAt != nil && *w.ResetsAt > 0 && w.Period != "total" {
		if *w.ResetsAt <= now {
			out.Reading, out.Pace = "reset", "stale"
			return out
		}
		out.ResetInMS = new(*w.ResetsAt - now)
	}
	if out.ResetInMS != nil && w.DurationMS != nil && *w.DurationMS >= *out.ResetInMS && *w.DurationMS < *w.ResetsAt &&
		(w.Period == "fixed" || w.Period == "rolling") {
		out.ElapsedPercent = new(100 * float64(*w.DurationMS-*out.ResetInMS) / float64(*w.DurationMS))
		if *w.DurationMS == weekMS {
			out.WeekPositionPercent = out.ElapsedPercent
		}
	}
	if at <= 0 || at > now || w.MeasuredAt > observed || w.UsedPercent == nil || *w.UsedPercent < 0 || *w.UsedPercent > 100 || math.IsNaN(*w.UsedPercent) {
		return out
	}
	out.Reading = "current"
	if now-at > ops.UsageMeterMaxAge.Milliseconds() {
		out.Reading, out.Pace = "older", "stale"
	} else if *w.UsedPercent >= 100 {
		out.Pace = "exhausted"
	}
	if !w.InMeasuredCycle(at, now) {
		return out
	}
	since := at - (*w.ResetsAt - *w.DurationMS)
	expected := 100 * float64(since) / float64(*w.DurationMS)
	out.ExpectedUsedPercent = new(round(expected))
	out.BudgetDeltaPoints = new(round(*w.UsedPercent - expected))
	// At very small denominators one rounded provider tick would dominate.
	if since < max(1, min(hourMS, *w.DurationMS/20)) {
		if out.Pace == "unknown" {
			out.Pace = "early"
		}
		return out
	}
	delta, pace := compare(*w.UsedPercent, expected)
	out.PaceDeltaPercent = &delta
	if out.Pace == "unknown" {
		out.Pace = pace
	}
	return out
}

func observedPace(w ops.UsageWindow, in ops.UsageWindowInsight, points []Point) []ops.UsageLookback {
	lookbacks := make([]ops.UsageLookback, 0, 4)
	for _, hours := range [...]int{1, 6, 12, 24} {
		h := ops.UsageLookback{Hours: hours, Status: "unknown"}
		if in.ExpectedUsedPercent != nil {
			target := in.MeasuredAt - int64(hours)*hourMS
			start := *w.ResetsAt - *w.DurationMS
			h.Status = "insufficient_history"
			if target < start {
				h.Status = "reset_boundary"
			} else if p, ok := near(points, target); ok && p.At >= start && p.At < in.MeasuredAt && p.Used >= 0 && p.Used <= *w.UsedPercent {
				covered := in.MeasuredAt - p.At
				spent := *w.UsedPercent - p.Used
				budget := 100 * float64(covered) / float64(*w.DurationMS)
				delta, pace := compare(spent, budget)
				h.Status = "measured"
				h.Observation = &ops.UsagePaceComparison{
					From: p.At, To: in.MeasuredAt, CoveredMS: covered, UsedPoints: round(spent), ExpectedPoints: round(budget),
					BudgetDeltaPoints: round(spent - budget), PaceDeltaPercent: delta, Pace: pace,
				}
			}
		}
		lookbacks = append(lookbacks, h)
	}
	return lookbacks
}

// Use actual measurement endpoints. Do not interpolate through a gap.
func near(points []Point, target int64) (Point, bool) {
	best := Point{}
	distance := spacing + 1
	for _, p := range points {
		d := max(p.At, target) - min(p.At, target)
		if d < distance {
			best, distance = p, d
		}
	}
	return best, distance <= spacing
}

// resetEstimate uses the actual endpoint dates and preserves demand above the
// cap. The caller has already checked the endpoint's identity and freshness.
// Without a comparable pair of readings it falls back to the average since
// the cycle started, which needs only the current balance.
func resetEstimate(w ops.UsageWindow, end Point, points []Point, evidence string) *ops.UsageResetForecast {
	status := "estimated"
	if end.Used == 100 {
		status = "exhausted"
	}
	first, basis := resetForecastStart(w, end, points)
	if first.At == 0 {
		if status == "exhausted" {
			return &ops.UsageResetForecast{Status: status, LookbackHours: resetLookbackHours,
				Evidence: evidence, UsedPercent: new(100.0), Risk: "red"}
		}
		// The cycle start is a known zero balance, not a reading. The same
		// minimum as the pace comparison keeps one early tick from dominating.
		start := *w.ResetsAt - *w.DurationMS
		if end.At-start < max(1, min(hourMS, *w.DurationMS/20)) || !(end.Used >= 0) {
			return nil
		}
		first, basis = Point{At: start}, ResetBasisCycleAverage
	}
	covered := end.At - first.At
	spent := end.Used - first.Used
	estimate := end.Used + spent*float64(*w.ResetsAt-end.At)/float64(covered)
	demand := round(estimate)
	risk := "green"
	if demand >= 100 {
		risk = "red"
	}
	return &ops.UsageResetForecast{Status: status, Evidence: evidence, LookbackHours: resetLookbackHours, Basis: basis,
		From: first.At, To: end.At, CoveredMS: covered, Partial: basis != ResetBasisSixHours, UsedPoints: new(round(spent)),
		UsedPercent: new(min(100, demand)), DemandPercent: &demand, Risk: risk}
}

// The basis of a reset forecast, from most to least comparable.
const (
	ResetBasisSixHours      = "six_hours"        // a checkpoint within ten minutes of six hours back
	ResetBasisNearest       = "nearest_interval" // the retained interval closest to six hours, shorter or longer
	ResetBasisCycleAverage  = "cycle_average"    // the current balance over the time since the cycle started
	resetLookbackMS         = int64(resetLookbackHours) * hourMS
	resetBasisRankInterval  = 2
	resetBasisRankSixHours  = 3
	resetBasisRankAverage   = 1
	resetBasisRankNoHistory = 0
)

// resetSpanCloser reports whether interval a is nearer to six hours than b as
// a ratio, so three and twelve hours are equally distant. Whole milliseconds
// keep an equal ratio exactly equal.
func resetSpanCloser(a, b int64) bool {
	return max(a, resetLookbackMS)*min(b, resetLookbackMS) < max(b, resetLookbackMS)*min(a, resetLookbackMS)
}

// resetForecastStart picks the genuine earlier reading for the rate. A
// checkpoint within ten minutes of six hours back gives full coverage, the
// closest one first. Otherwise the reading whose interval is nearest to six
// hours as a ratio is used: retained checkpoints reach back 24 hours, so a
// gap in reporting can still use a longer interval. On an equal ratio the
// longer interval wins since it averages over more usage.
func resetForecastStart(w ops.UsageWindow, end Point, points []Point) (Point, string) {
	start := *w.ResetsAt - *w.DurationMS
	minimum := max(1, min(hourMS, *w.DurationMS/20))
	target := end.At - resetLookbackMS
	var full, other Point
	distance := spacing + 1
	for _, p := range points {
		if p.At < start || p.At > end.At-minimum || !(p.Used >= 0 && p.Used <= end.Used) {
			continue
		}
		if d := max(p.At, target) - min(p.At, target); d < distance {
			full, distance = p, d
		}
		if span := end.At - p.At; other.At == 0 || resetSpanCloser(span, end.At-other.At) ||
			!resetSpanCloser(end.At-other.At, span) && p.At < other.At {
			other = p
		}
	}
	switch {
	case full.At != 0:
		return full, ResetBasisSixHours
	case other.At != 0:
		return other, ResetBasisNearest
	default:
		return other, ""
	}
}

func resetBasisRank(f *ops.UsageResetForecast) int {
	switch {
	case f.CoveredMS == 0:
		return resetBasisRankNoHistory
	case f.Basis == ResetBasisCycleAverage:
		return resetBasisRankAverage
	case f.Partial:
		return resetBasisRankInterval
	default:
		return resetBasisRankSixHours
	}
}

// Summary operates on the full authorized, deduplicated account projection
// before pagination. A model limit and general quota never count as two plans.
func Summary(rows []ops.UsageAccountRow, now int64) *ops.UsageBudgetSummary {
	var counts ops.UsageBudgetSummary
	for _, a := range rows {
		if a.AuthMode != "subscription" {
			continue
		}
		const (
			waiting = iota
			older
			rechecked
			behind
			target
			ahead
			exhausted
		)
		severity := waiting
		for i, w := range a.Windows {
			switch position(w, a.ObservedAt, now).Pace {
			case "stale":
				if i < len(a.WindowInsights) && a.WindowInsights[i].NativeCheck != nil {
					severity = max(severity, rechecked)
				} else if w.ResetsAt == nil || *w.ResetsAt > now {
					severity = max(severity, older)
				}
			case "too_slow":
				severity = max(severity, behind)
			case "on_target":
				severity = max(severity, target)
			case "too_fast":
				severity = max(severity, ahead)
			case "exhausted":
				severity = exhausted
			}
		}
		switch severity {
		case exhausted:
			counts.Exhausted++
		case ahead:
			counts.Ahead++
		case target:
			counts.OnTarget++
		case behind:
			counts.Behind++
		case rechecked:
			counts.Rechecked++
		case older:
			counts.Older++
		default:
			counts.Waiting++
		}
	}
	return &counts
}
