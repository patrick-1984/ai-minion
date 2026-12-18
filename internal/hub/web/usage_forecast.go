package web

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

type usageForecastView struct {
	Hours                    int
	Value, Risk, Description string
}

type usageResetForecastView struct {
	Status, Evidence, Risk      string
	Basis                       string
	Value, Qualifier, Result    string
	Note, Interval, Description string
	Partial                     bool
}

func describeUsageResetForecast(f *ops.UsageResetForecast) usageResetForecastView {
	v := usageResetForecastView{Status: "unknown", Value: "—", Result: "Forecast unavailable", Note: "Needs a known balance and reset time."}
	if f != nil {
		switch f.Status {
		case "insufficient_history":
			v.Status, v.Note = f.Status, "Waiting for more comparable readings from this allowance."
		case "stale":
			v.Status, v.Note = f.Status, "Waiting for a recent reading."
		case "reset":
			v.Status, v.Note = f.Status, "This allowance has already reset."
		case "exhausted", "estimated":
			if f.UsedPercent != nil {
				v = formatUsageResetEstimate(f)
			}
		}
	}
	v.Description = strings.TrimSpace("At reset · " + v.Result + ". " + strings.TrimSpace(v.Note+" "+v.Interval))
	return v
}

func formatUsageResetEstimate(f *ops.UsageResetForecast) usageResetForecastView {
	percent := func(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) + "%" }
	v := usageResetForecastView{Status: f.Status, Evidence: f.Evidence, Risk: f.Risk, Value: percent(*f.UsedPercent), Partial: f.Partial, Basis: f.Basis}
	used := v.Value
	v.Result = used + " used"
	exhausted := f.Status == "exhausted"
	if f.DemandPercent != nil && *f.DemandPercent > *f.UsedPercent {
		v.Qualifier = "demand"
		v.Value = percent(*f.DemandPercent)
		v.Result = v.Value + " projected demand · usage capped at " + used
		if exhausted {
			v.Result = v.Value + " projected demand · " + used + " already used"
			if f.Evidence == "if_unchanged" {
				v.Result = v.Value + " projected demand · " + used + " reported used"
			}
		}
		if *f.DemandPercent > 999 {
			v.Value = ">999%"
		}
	} else if f.Risk == "red" {
		v.Qualifier = "full"
	}
	var evidence string
	switch f.Evidence {
	case "if_unchanged":
		evidence = "If unchanged. Assumes the reported balances were current when checked. A repeated balance may be cached."
	case "native_reported":
		evidence = "Based on balances reported by the provider."
	case "measured":
		evidence = "Based on measured usage."
	}
	if exhausted && v.Qualifier == "full" {
		v.Note = "Already at the allowance limit."
		if f.Evidence == "if_unchanged" {
			v.Note = "The reported balance is at the allowance limit."
		}
	}
	v.Note = strings.TrimSpace(v.Note + " " + evidence)
	if f.From > 0 && f.To > f.From && f.CoveredMS > 0 {
		span := strings.TrimPrefix(usageCountdown(&f.CoveredMS), "in ")
		v.Interval = fmt.Sprintf("%s covered · %s to %s", span, usagePage{}.ShortTime(f.From), usagePage{}.ShortTime(f.To))
		switch {
		case f.Basis == "cycle_average":
			// The start is the provider's cycle boundary, not a reading.
			v.Interval = fmt.Sprintf("Average since this allowance started · no comparable earlier reading yet · %s covered · %s to %s",
				span, usagePage{}.ShortTime(f.From), usagePage{}.ShortTime(f.To))
		case f.Partial && f.CoveredMS > int64(f.LookbackHours)*time.Hour.Milliseconds():
			v.Interval = "Longer interval · no reading near six hours back · " + v.Interval
		case f.Partial:
			v.Interval = "Short history · " + v.Interval
		}
		if f.UsedPoints != nil && f.Basis != "cycle_average" {
			change := strconv.FormatFloat(*f.UsedPoints, 'f', -1, 64)
			switch {
			case f.Evidence == "if_unchanged" && *f.UsedPoints == 0:
				v.Interval += " · Reported balances matched"
			case f.Evidence == "if_unchanged" || f.Evidence == "native_reported":
				v.Interval += " · Reported change of " + change + " percentage points"
			default:
				v.Interval += " · Change of " + change + " percentage points"
			}
		}
	}
	return v
}

// A relative interval uses elapsed hours, including on Warsaw clock-change days.
func usageCountdown(ms *int64) string {
	if ms == nil || *ms <= 0 {
		return ""
	}
	minutes := *ms / time.Minute.Milliseconds()
	if minutes < 1 {
		return "in <1m"
	}
	if minutes < 60 {
		return fmt.Sprintf("in %dm", minutes)
	}
	hours := minutes / 60
	if hours >= 24 {
		if hours%24 == 0 {
			return fmt.Sprintf("in %dd", hours/24)
		}
		return fmt.Sprintf("in %dd %dh", hours/24, hours%24)
	}
	if minutes%60 == 0 {
		return fmt.Sprintf("in %dh", hours)
	}
	return fmt.Sprintf("in %dh %dm", hours, minutes%60)
}

func (v *usageWindowView) describeInsight(in ops.UsageWindowInsight) {
	if in.WeekPositionPercent != nil && v.Bar != "" {
		v.WeekPosition = fmt.Sprintf("%.3f%%", *in.WeekPositionPercent)
		v.WeekText = fmt.Sprintf("%.1f%% of this subscription week elapsed", *in.WeekPositionPercent)
	}
	v.ResetIn = usageCountdown(in.ResetInMS)
	v.Rate = v.Pace
	switch in.Pace {
	case "too_fast", "too_slow":
		if d := in.PaceDeltaPercent; d != nil {
			size := math.Abs(*d)
			text := fmt.Sprintf("%.0f", size)
			if size > 5 && size < 5.5 {
				text = fmt.Sprintf("%.1f", size)
			}
			v.Rate = text + "% " + strings.ReplaceAll(in.Pace, "_", " ")
		}
	case "on_target":
		v.Rate = "On target"
	case "early":
		v.Rate = "Just started"
	}
	v.RateState = in.Pace
	if in.ExpectedUsedPercent != nil && in.BudgetDeltaPoints != nil {
		// Display the Hub's comparison at its own evidence time. The
		// live week marker can have advanced since that measurement.
		if v.Bar != "" {
			v.ExampleUsed = strings.TrimRight(strings.TrimRight(v.Bar, "0"), ".") + "%"
			v.ExampleBudget = strconv.FormatFloat(*in.ExpectedUsedPercent, 'f', -1, 64) + "%"
			if d := in.PaceDeltaPercent; d != nil {
				sign := ""
				if *d > 0 {
					sign = "+"
				} else if *d < 0 {
					sign = "−"
				}
				v.ExampleRate = sign + strconv.FormatFloat(math.Abs(*d), 'f', -1, 64) + "%"
			}
		}
		v.Expected = fmt.Sprintf("%.1f%%", *in.ExpectedUsedPercent)
		v.BudgetText = budgetText(*in.BudgetDeltaPoints)
		if in.Reading == "older" {
			v.BudgetText += " then"
		}
	}
	for _, h := range in.Lookbacks {
		// After a quiet spell, the first changed measurement may have no
		// prior measured endpoint. Use a labelled pair of native replies
		// for that interval only. Preserve every measured comparison.
		if h.Status == "insufficient_history" && in.Reading == "current" && in.NativeCheck != nil {
			for _, other := range in.NativeCheck.Lookbacks {
				if h.Hours == other.Hours && (other.Status == "reported" || other.Status == "unchanged") {
					h = other
					break
				}
			}
		}
		x := usageLookbackView{Hours: h.Hours, Value: "—", Info: "No comparable reading yet"}
		if h.Status == "unchanged" {
			v.HasHistory = true
			x.Value = "Same"
			x.Info = "The two checks returned the same amount. Actual consumption during that interval is unknown."
			if h.ComparedAt > 0 && in.NativeCheck != nil {
				x.Info += " " + usagePage{}.ShortTime(h.ComparedAt) + " – " + usagePage{}.ShortTime(in.NativeCheck.CheckedAt)
			}
		}
		if h.Status == "reset_boundary" {
			x.Info = "Earlier than this allowance"
		}
		if obs := h.Observation; obs != nil {
			v.HasHistory = true
			x.Pace = obs.Pace
			x.Text = budgetText(obs.BudgetDeltaPoints)
			x.Value = fmt.Sprintf("%+.2f", obs.BudgetDeltaPoints)
			if obs.BudgetDeltaPoints == 0 {
				x.Value = "0.00"
			}
			x.Spent = fmt.Sprintf("%.2f", obs.UsedPoints)
			x.Expected = fmt.Sprintf("%.2f", obs.ExpectedPoints)
			x.Rate = fmt.Sprintf("%+.1f%%", obs.PaceDeltaPercent)
			x.Interval = usagePage{}.ShortTime(obs.From) + " – " + usagePage{}.ShortTime(obs.To)
			x.Info = fmt.Sprintf("Last %dh · %s · %s points used vs %s budgeted · %s · %s rate", h.Hours, x.Interval, x.Spent, x.Expected, x.Text, x.Rate)
			if h.Status == "reported" {
				x.Info = "Reported by native checks · " + x.Info
				x.Interval = "Native checks · " + x.Interval
			}
		}
		v.Lookbacks = append(v.Lookbacks, x)
	}
	switch in.Basis {
	case "native_repeat":
		v.ForecastBasis = "If unchanged · average through the latest check"
	case "recent_trend":
		v.ForecastBasis = "Recent activity blended with the average since reset"
	case "cycle_average":
		v.ForecastBasis = "Average usage since reset"
	case "exhausted":
		v.ForecastBasis = "No quota left until reset"
	}
	for _, f := range in.Forecasts {
		item := usageForecastView{Hours: f.Hours, Risk: f.Risk, Value: "—", Description: "Insufficient data"}
		switch f.Status {
		case "reset":
			item.Value, item.Description = "Reset", "This allowance resets before or at this horizon"
		case "stale":
			item.Description = "Waiting for a recent reading"
		case "early":
			item.Description = "Too early in this allowance"
		case "estimated", "if_unchanged":
			if f.UsedPercent != nil {
				item.Value = fmt.Sprintf("%.1f%%", *f.UsedPercent)
				state := "Within budget"
				switch f.Risk {
				case "red":
					state = "Limit reached"
				case "amber":
					state = "Above budget"
				}
				item.Description = fmt.Sprintf("%s used · %s · %s", item.Value, state, v.ForecastBasis)
			}
		}
		v.Forecasts = append(v.Forecasts, item)
	}
}

type usageLookbackView struct {
	Hours                                                    int
	Value, Info, Pace, Text, Spent, Expected, Rate, Interval string
}

func usageReadingAge(ms int64) string {
	if ms <= 0 {
		return "Awaiting a reading"
	}
	age := strings.TrimPrefix(usageCountdown(&ms), "in ")
	return "Read " + age + " ago"
}

func budgetText(points float64) string {
	if points == 0 {
		return "Even with budget"
	}
	amount := strconv.FormatFloat(math.Abs(points), 'f', -1, 64)
	direction := " ahead"
	if points < 0 {
		direction = " behind"
	}
	return amount + " pts" + direction
}

func (p usagePage) TokenCount(n *int64, overflow bool) string {
	if overflow {
		return "Total too large"
	}
	if n == nil {
		return "Unreported"
	}
	digits := strconv.FormatInt(*n, 10)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "\u202f" + digits[i:]
	}
	return digits
}
