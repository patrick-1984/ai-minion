// Package quota calculates Hub-only projections from authorized provider
// measurements. The Worker protocol carries neither projections nor trends.
package quota

import (
	"math"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

const (
	hourMS     = int64(time.Hour / time.Millisecond)
	weekMS     = 7 * 24 * hourMS
	decayHours = 6.0
)

// PlanDisplay describes a known provider-reported subscription tier for readback.
func PlanDisplay(a ops.UsageAccount) (label, detail string) {
	if a.AuthMode != "subscription" || a.CustomEndpoint || a.EndpointOrigin != "" {
		return "", ""
	}
	plan := strings.ToLower(strings.TrimSpace(a.Plan))
	switch ops.UsageProvider(a.Provider) {
	case "OpenAI":
		const codexTier = "Codex subscription tier."
		switch plan {
		case "pro":
			return "Pro 200", codexTier
		case "prolite":
			return "Pro 100", codexTier
		case "promax":
			return "Pro 500", codexTier
		}
	case "Anthropic":
		switch plan {
		case "pro", "claude pro":
			return "Pro", ""
		case "max", "claude max":
			return "Max", "Published Max includes 5× the weekly Pro usage. Confirm the tier for legacy Max reports."
		case "max_5x":
			return "Max 5×", "5× the Pro weekly usage."
		case "ultra", "claude ultra", "max_20x":
			return "Ultra 10×", "10× the Pro weekly usage. Formerly Max 20×."
		}
	default:
		return "", ""
	}
	const reportedTier = "Provider-reported plan tier."
	switch plan {
	case "pro_5x":
		return "Pro 5×", reportedTier
	case "pro_10x":
		return "Pro 10×", reportedTier
	case "pro_20x":
		return "Pro 20×", reportedTier
	}
	return "", ""
}

// Trend is a compact, private per-cycle statistic kept with a Worker
// observation. WeightedRate is in percentage points per hour. Weight
// measures how much recent evidence we have, saturating at one. Both start
// at zero, so a first reading uses just the pace since the last reset.
type Trend struct {
	// Reporter is who measured the points (reporter). Absent in trends of
	// older Hubs: there it is the source of the account.
	Reporter     string  `json:"reporter,omitempty"`
	Points       []Point `json:"points,omitempty"`
	WeightedRate float64 `json:"rate"`
	Weight       float64 `json:"weight"`
}

// SameReading identifies a window after merging multiple authorized sources.
// Never apply one Worker's trend to a different or newer reading.
func SameReading(a, b ops.UsageWindow, aTime, bTime int64) bool {
	return sameCycle(a, b) && a.MeasurementTime(aTime) == b.MeasurementTime(bTime) &&
		a.UsedPercent != nil && b.UsedPercent != nil && *a.UsedPercent == *b.UsedPercent
}

func sameCycle(a, b ops.UsageWindow) bool {
	return a.Scope == b.Scope && a.Unit == b.Unit && a.Period == b.Period &&
		a.DurationMS != nil && b.DurationMS != nil && *a.DurationMS == *b.DurationMS &&
		a.ResetsAt != nil && b.ResetsAt != nil && *a.ResetsAt == *b.ResetsAt
}

// reporter names the source of a window. The provider's own answers are one
// source, whichever session reported to the same row in between.
func reporter(a ops.UsageAccount, w ops.UsageWindow) string {
	if w.Basis == ops.UsageBasisAccount {
		return w.Basis
	}
	return a.Source + "/" + a.SourceSessionID
}

// Record binds each trend to actual measurements from one source. A partial
// report may carry another source’s windows after merging. Such a window keeps
// its value and its history, but never seeds the history of this source.
func Record(prior ops.UsageAccount, trends []Trend, incoming, merged ops.UsageAccount, now int64) []Trend {
	if merged.AuthMode != "subscription" || len(merged.Windows) == 0 {
		return nil
	}
	sameAccount := prior.ID != "" && prior.ID == merged.ID && prior.Plan == merged.Plan && prior.Provider == merged.Provider &&
		prior.AuthMode == merged.AuthMode
	var out []Trend
	for i, w := range merged.Windows {
		at := w.MeasurementTime(merged.ObservedAt)
		if w.MeasuredAt > merged.ObservedAt || !w.InMeasuredCycle(at, now) {
			continue
		}
		measured := false
		for _, raw := range incoming.Windows {
			if SameReading(w, raw, merged.ObservedAt, incoming.ObservedAt) {
				measured = true
				break
			}
		}
		var tr Trend
		if sameAccount {
			for j, old := range prior.Windows {
				if j >= len(trends) || len(trends[j].Points) == 0 || !sameCycle(w, old) {
					continue
				}
				if w.Basis != old.Basis {
					continue
				}
				prev := trends[j]
				if prev.Reporter == "" {
					prev.Reporter = reporter(prior, old)
				}
				last := prev.Points[len(prev.Points)-1]
				if old.UsedPercent == nil || *old.UsedPercent != last.Used || old.MeasurementTime(prior.ObservedAt) != last.At {
					continue
				}
				switch {
				case last.At == at && last.Used == *w.UsedPercent:
					tr = prev
				case measured && last.At < at && last.Used <= *w.UsedPercent && prev.Reporter == reporter(merged, w):
					tr = prev.advance(at, *w.UsedPercent)
				}
				break
			}
		}
		if len(tr.Points) == 0 {
			if !measured {
				continue
			}
			tr = Trend{Reporter: reporter(merged, w), Points: []Point{{At: at, Used: *w.UsedPercent}}}
		}
		if out == nil {
			out = make([]Trend, len(merged.Windows))
		}
		out[i] = tr
	}
	return out
}

func (tr Trend) advance(at int64, used float64) Trend {
	last := tr.Points[len(tr.Points)-1]
	hours := float64(at-last.At) / float64(hourMS)
	// Integrate over time, not sample count. Repeated reports with
	// the same measurement time cannot amplify a burst.
	alpha := -math.Expm1(-hours / decayHours)
	rate := (used - last.Used) / hours
	tr.WeightedRate += alpha * (rate - tr.WeightedRate)
	tr.Weight += alpha * (1 - tr.Weight)
	tr.Points = checkpoints(tr.Points, last, Point{At: at, Used: used})
	return tr
}

// Insight uses the same Hub instant for the countdown, week marker and
// forecast horizons. Consumption is anchored to the actual measurement,
// which may precede that instant. A reset always ends the projection.
func Insight(w ops.UsageWindow, observed, now int64, tr Trend) ops.UsageWindowInsight {
	out := position(w, observed, now)
	at := out.MeasuredAt
	var rate, adjustment float64
	status := "unknown"
	switch out.Pace {
	case "stale", "early":
		status = out.Pace
	case "exhausted":
		if out.ElapsedPercent != nil {
			out.Basis, status = "exhausted", "estimated"
		}
	case "too_fast", "too_slow", "on_target":
		since := at - (*w.ResetsAt - *w.DurationMS)
		rate = *w.UsedPercent * float64(hourMS) / float64(since)
		status, out.Basis = "estimated", "cycle_average"
		if tr.Weight > 0 && tr.Weight <= 1 && tr.WeightedRate >= 0 && !math.IsInf(tr.WeightedRate, 0) {
			out.Basis = "recent_trend"
			adjustment = tr.WeightedRate - tr.Weight*rate
		}
	}
	out.Lookbacks = observedPace(w, out, tr.Points)
	for _, hours := range [...]int{6, 12, 24} {
		f := ops.UsageForecast{Hours: hours, Status: status}
		switch {
		case out.ElapsedPercent != nil && int64(hours)*hourMS >= *out.ResetInMS:
			f.Status = "reset"
		case status == "estimated":
			h := float64(hours) + float64(now-at)/float64(hourMS)
			// Recent activity decays back to the cycle average. Integrating
			// that rate gives monotone forecasts even for an idle source.
			estimate := *w.UsedPercent + rate*h - adjustment*decayHours*math.Expm1(-h/decayHours)
			target := *out.ElapsedPercent + 100*float64(int64(hours)*hourMS)/float64(*w.DurationMS)
			f.UsedPercent = new(round(min(100, max(*w.UsedPercent, estimate))))
			f.Risk = "green"
			if *f.UsedPercent >= 100 {
				f.Risk = "red"
			} else if *f.UsedPercent > target*1.05 {
				f.Risk = "amber"
			}
		}
		out.Forecasts = append(out.Forecasts, f)
	}
	return out
}

// ResolveResetForecast selects one projection from the measured history and
// the exact native reply already matched to the window by the store.
func ResolveResetForecast(w ops.UsageWindow, observed, now int64, tr Trend, native NativeMatch) *ops.UsageResetForecast {
	out := &ops.UsageResetForecast{Status: "unknown", LookbackHours: resetLookbackHours}
	if now > 0 && w.ResetsAt != nil && *w.ResetsAt > 0 && *w.ResetsAt <= now && w.Period != "total" {
		out.Status = "reset"
		return out
	}
	at := w.MeasurementTime(observed)
	if w.MeasuredAt < 0 || w.MeasuredAt > observed || !w.InMeasuredCycle(at, now) {
		return out
	}
	var measured *ops.UsageResetForecast
	checked := native.resetForecast
	out.Status = "insufficient_history"
	if now-at <= ops.UsageMeterMaxAge.Milliseconds() {
		end := Point{At: at, Used: *w.UsedPercent}
		points := tr.Points
		if len(points) > 0 && points[len(points)-1] != end {
			points = nil
		}
		measured = resetEstimate(w, end, points, "measured")
	} else if native.Check == nil {
		out.Status = "stale"
	}
	switch {
	case measured == nil && checked == nil:
		return out
	case measured == nil:
		return checked
	case checked == nil:
		return measured
	}
	// A closer basis wins. Direct measurements win ties, except that between
	// two other intervals the one nearer to six hours provides the input.
	m, c := resetBasisRank(measured), resetBasisRank(checked)
	if c > m || c == m && c == resetBasisRankInterval && resetSpanCloser(checked.CoveredMS, measured.CoveredMS) {
		return checked
	}
	return measured
}

func round(n float64) float64 { return math.Round(n*100) / 100 }
