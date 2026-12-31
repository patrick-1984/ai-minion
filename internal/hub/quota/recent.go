package quota

import (
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// RecentSlot and RecentSpan are what the usage page draws: the last three hours
// in steps of five minutes.
const (
	RecentSlot = hourMS / 12
	RecentSpan = 3 * hourMS
)

// RecentWindow is the balance of one allowance at the newest check in each
// slot. Unlike a Trend it goes on across resets and corrections, and a check
// that found the same amount adds a point.
type RecentWindow struct {
	Window ops.UsageWindow `json:"w"` // what identifies the allowance
	Points []RecentPoint   `json:"n"`
}

// RecentPoint is one check. An answer that repeats a balance keeps the date of
// its measurement: it may come from a cache and proves nothing newer.
type RecentPoint struct {
	At       int64   `json:"t"`
	Measured int64   `json:"m,omitempty"` // when that was before At
	Used     float64 `json:"p"`
	Reset    int64   `json:"r,omitempty"`
	Session  bool    `json:"s,omitempty"` // displayed by a session, not the provider's own answer
}

// window is the reading p stands for.
func (r RecentWindow) window(p RecentPoint) ops.UsageWindow {
	w := r.Window
	w.MeasuredAt, w.UsedPercent, w.Basis = p.At, &p.Used, ops.UsageBasisAccount
	if p.Measured > 0 {
		w.MeasuredAt = p.Measured
	}
	if p.Session {
		w.Basis = ops.UsageBasisSession
	}
	if p.Reset > 0 {
		w.ResetsAt = &p.Reset
	}
	return w
}

// RecordRecent adds the balances a Worker's account has after a report. incoming
// is that report and merged what is stored of it.
func RecordRecent(prior []RecentWindow, incoming, merged ops.UsageAccount, now int64) []RecentWindow {
	if merged.AuthMode != "subscription" {
		return nil
	}
	first := now - RecentSpan - RecentSlot
	var out []RecentWindow
	for _, r := range prior {
		// One older point tells the balance the span begins with.
		for len(r.Points) > 1 && r.Points[1].At <= first {
			r.Points = r.Points[1:]
		}
		if n := len(r.Points); n > 0 && r.Points[n-1].At > now-24*hourMS {
			out = append(out, r)
		}
	}
	for _, w := range merged.Windows {
		if w.UsedPercent == nil || *w.UsedPercent < 0 || *w.UsedPercent > 100 {
			continue
		}
		measured := min(w.MeasurementTime(merged.ObservedAt), now)
		at := measured
		if incoming.SourceSessionID == "" {
			for _, answer := range incoming.Windows {
				// The provider was asked again and said the same.
				if ops.SameUsageCycle(w, answer) && answer.UsedPercent != nil && *answer.UsedPercent == *w.UsedPercent {
					at = max(at, min(incoming.ObservedAt, now))
				}
			}
		}
		p := RecentPoint{At: at, Used: *w.UsedPercent, Session: merged.ClaudeQuotaSource() && w.Basis != ops.UsageBasisAccount}
		if w.ResetsAt != nil {
			p.Reset = *w.ResetsAt
		}
		i := 0
		for i < len(out) && !ops.SameUsageWindow(out[i].Window, w) {
			i++
		}
		if i == len(out) {
			out = append(out, RecentWindow{Window: ops.UsageWindow{Scope: w.Scope, Unit: w.Unit, Period: w.Period, DurationMS: w.DurationMS}})
		}
		points := out[i].Points
		if n := len(points); n > 0 {
			last := points[n-1]
			if last.At >= p.At {
				if last.Used == p.Used && last.Reset == p.Reset {
					continue
				}
				// Measured before the last check, and known only since then.
				p.At = last.At + 1
			}
			if last.At/RecentSlot == p.At/RecentSlot {
				points = points[: n-1 : n-1]
			}
		}
		if measured < p.At {
			p.Measured = measured
		}
		out[i].Points = append(points, p)
	}
	return out
}

// Recent draws the stored balances of every visible Worker together: at the end
// of each slot the page would have shown this value for each window of current.
func Recent(current []ops.UsageWindow, workers [][]RecentWindow, now int64) *ops.UsageRecent {
	until := (now/RecentSlot + 1) * RecentSlot
	out := &ops.UsageRecent{From: until - RecentSpan, Until: until, SlotMS: RecentSlot}
	for _, w := range current {
		var series []RecentWindow
		for _, windows := range workers {
			for _, r := range windows {
				if ops.SameUsageWindow(r.Window, w) {
					series = append(series, r)
				}
			}
		}
		row := ops.UsageRecentWindow{Scope: w.Scope, Unit: w.Unit, Period: w.Period, DurationMS: w.DurationMS}
		before := balanceAt(series, out.From-1)
		for start := out.From; start < until; start += RecentSlot {
			end := min(start+RecentSlot-1, now)
			at := balanceAt(series, end)
			slot := ops.UsageRecentSlot{Used: at.used}
			for _, r := range series {
				for _, p := range r.Points {
					slot.Checked = slot.Checked || p.At >= start && p.At <= end
				}
			}
			if at.used != nil {
				if before.used != nil {
					// Answers of one cycle can differ by a second.
					slot.Reset = at.reset > before.reset+RecentSlot && (*at.used < *before.used || before.reset > 0 && before.reset <= end)
					if slot.Gained = max(0, *at.used-*before.used); slot.Reset {
						slot.Gained = *at.used
					}
				}
				before = at
			}
			row.Slots = append(row.Slots, slot)
		}
		out.Windows = append(out.Windows, row)
	}
	return out
}

type balance struct {
	used  *float64
	reset int64
}

// balanceAt is the last balance known at that time. Nothing is known between a
// reset and the first reading after it.
func balanceAt(series []RecentWindow, at int64) balance {
	var readings [][]ops.UsageWindow
	for _, r := range series {
		for i := len(r.Points) - 1; i >= 0; i-- {
			if r.Points[i].At <= at {
				readings = append(readings, []ops.UsageWindow{r.window(r.Points[i])})
				break
			}
		}
	}
	best := ops.LatestUsageWindows(time.UnixMilli(at), readings...)
	if len(best) == 0 {
		return balance{}
	}
	if best[0].ResetsAt == nil {
		return balance{used: best[0].UsedPercent}
	}
	if *best[0].ResetsAt <= at {
		return balance{}
	}
	return balance{used: best[0].UsedPercent, reset: *best[0].ResetsAt}
}
