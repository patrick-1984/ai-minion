package web

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// The drawing is stretched to the width of its card, so it holds no text and
// one slot is always usageRecentStep units wide.
const (
	usageRecentStep   = 10
	usageRecentHeight = 44 // of the line or the bars
	usageRecentStrip  = 58 // with the row that marks every slot
)

// usageRecentView is what an account used in the last hours: a lane for each
// allowance and one for the work of its sessions. Every lane has a scale of its
// own, and all of them share the hours.
type usageRecentView struct {
	Lanes []usageRecentLane
	Hours []string
	Rows  []usageRecentRow // the same as a table, the newest first
	Width int
}

type usageRecentLane struct {
	Title, Now, Change string
	Moved              bool // within the last 15 minutes
	High, Low          string
	Known, Held        string // line: measured, and carried on without a reading
	Slots              []usageRecentMark
	Height             int
	Work               bool
	window             ops.UsageWindow
	peaks              usageSpark
}

// usageSpark is the last hours of one allowance within its row of the accounts
// table: what each slot used, so use is a peak and a flat line is no use. Dots
// stand for slots without a reading. Work, behind the line of an allowance for
// all models, is the price of the reported Claude Code work on its own scale: a
// provider reports whole percentages, so the line can rest while work goes on.
// Width is 0 when nothing is kept.
type usageSpark struct {
	Width             int
	Known, Held, Work string
	Text              string
}

// usageRecentMark is one slot: its bar, and what it says when pointed at.
type usageRecentMark struct {
	X, Y, Height, Hit int
	State             string // moved, same, reset, or empty when not measured
	Text              string
}

type usageRecentRow struct {
	Time  string
	Cells []string
}

func usagePoints(v float64) string { return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64) }

func usageRecentPoints(v float64) string {
	if v == 1 {
		return "+1 point"
	}
	return "+" + usagePoints(v) + " points"
}

func usageRecentDollars(v float64) string {
	if v > 0 && v < 0.01 {
		return "under $0.01"
	}
	return fmt.Sprintf("$%.2f", v)
}

func describeUsageRecent(a ops.UsageAccountRow) *usageRecentView {
	r := a.Recent
	if r == nil || r.SlotMS <= 0 || r.Until <= r.From {
		return nil
	}
	n := int((r.Until - r.From) / r.SlotMS)
	quarter := max(1, int((15*time.Minute).Milliseconds()/r.SlotMS))
	clock := func(slot int) string {
		return time.UnixMilli(r.From + int64(slot)*r.SlotMS).In(usageZone).Format("15:04")
	}
	view := &usageRecentView{Width: n * usageRecentStep}
	for hour := r.From; hour < r.Until; hour += time.Hour.Milliseconds() {
		view.Hours = append(view.Hours, clock(int((hour-r.From)/r.SlotMS)))
	}
	view.Rows = make([]usageRecentRow, n)
	for i := range view.Rows {
		view.Rows[n-1-i].Time = clock(i) + "–" + clock(i+1)
	}
	for _, w := range r.Windows {
		if len(w.Slots) == n {
			lane, cells := usageRecentAllowance(w, quarter, clock)
			lane.window = ops.UsageWindow{Scope: w.Scope, Unit: w.Unit, Period: w.Period, DurationMS: w.DurationMS}
			lane.Title = usageWindowTitle(a.Provider, lane.window)
			lane.peaks = usageRecentPeaks(w.Slots, lane.Change)
			view.add(lane, cells)
		}
	}
	if len(r.WorkUSD) == n {
		work, cells := usageRecentWork(r.WorkUSD, quarter, clock)
		if area := usageRecentWorkArea(r.WorkUSD); area != "" {
			for i := range view.Lanes {
				if lane := &view.Lanes[i]; strings.HasPrefix(lane.Title, "All models") {
					lane.peaks.Work = area
					lane.peaks.Text += " · Claude Code work (grey) " + work.Now
				}
			}
		}
		view.add(work, cells)
	}
	if len(view.Lanes) == 0 {
		return nil
	}
	return view
}

// Grid is where each half hour begins, except at the edge.
func (v *usageRecentView) Grid() []int {
	var out []int
	half := v.Width / (2 * len(v.Hours))
	for x := half; x < v.Width; x += half {
		out = append(out, x)
	}
	return out
}

func (p usagePage) HasRecent() bool {
	return slices.ContainsFunc(p.Accounts, func(a usageAccountCard) bool { return a.Recent != nil })
}

// spark is the drawing for one allowance; never nil, so that every row of the
// table keeps its columns.
func (v *usageRecentView) spark(w ops.UsageWindow) *usageSpark {
	if v != nil {
		for i := range v.Lanes {
			if lane := &v.Lanes[i]; lane.peaks.Width > 0 && ops.SameUsageWindow(lane.window, w) {
				return &lane.peaks
			}
		}
	}
	return &usageSpark{}
}

// The peaks reach from usageSparkTop to usageSparkBase, of 20.
const usageSparkTop, usageSparkBase = 2, 18

// usageSparkY is the height of a share of the highest peak. Anything above
// nothing stands well off the base, also beside a peak many times as high.
func usageSparkY(share float64) string {
	if share > 0 {
		share = 0.3 + 0.7*share
	}
	return strconv.FormatFloat(usageSparkBase-(usageSparkBase-usageSparkTop)*share, 'f', 1, 64)
}

// usageRecentWorkArea is the outline of the work of all slots, "" without any.
func usageRecentWorkArea(work []float64) string {
	high := slices.Max(work)
	if high <= 0 {
		return ""
	}
	var area strings.Builder
	fmt.Fprintf(&area, "M0 %d", usageSparkBase)
	for i, usd := range work {
		fmt.Fprintf(&area, "L%d %s", i*usageRecentStep+usageRecentStep/2, usageSparkY(usd/high))
	}
	fmt.Fprintf(&area, "L%d %dZ", len(work)*usageRecentStep, usageSparkBase)
	return area.String()
}

func usageRecentPeaks(slots []ops.UsageRecentSlot, text string) usageSpark {
	const base = usageSparkBase
	// A single point, the smallest step a provider reports, is no full peak.
	high := 1.5
	for _, s := range slots {
		high = max(high, s.Gained)
	}
	var known, held strings.Builder
	for i, s := range slots {
		x := i * usageRecentStep
		if !s.Checked {
			// One stroke for the whole run: its dashes would start anew in
			// every slot and, as narrow as it is, close to a solid line.
			if i == 0 || slots[i-1].Checked {
				fmt.Fprintf(&held, "M%d %d", x, base)
			}
			if i == len(slots)-1 || slots[i+1].Checked {
				fmt.Fprintf(&held, "H%d", x+usageRecentStep)
			}
			continue
		}
		if i == 0 || !slots[i-1].Checked {
			fmt.Fprintf(&known, "M%d %d", x, base)
		}
		fmt.Fprintf(&known, "L%d %s", x+usageRecentStep/2, usageSparkY(s.Gained/high))
		if i == len(slots)-1 || !slots[i+1].Checked {
			fmt.Fprintf(&known, "L%d %d", x+usageRecentStep, base)
		}
	}
	return usageSpark{Width: len(slots) * usageRecentStep, Known: known.String(), Held: held.String(), Text: text}
}

func (v *usageRecentView) add(lane usageRecentLane, cells []string) {
	v.Lanes = append(v.Lanes, lane)
	for i, cell := range cells {
		row := &v.Rows[len(cells)-1-i]
		row.Cells = append(row.Cells, cell)
	}
}

func usageRecentAllowance(w ops.UsageRecentWindow, quarter int, clock func(int) string) (usageRecentLane, []string) {
	n := len(w.Slots)
	lane := usageRecentLane{Height: usageRecentStrip, Now: "Unknown"}
	low, high := math.Inf(1), math.Inf(-1)
	first, checked := -1, -1
	var total, latest float64
	for i, s := range w.Slots {
		if s.Used != nil {
			low, high = min(low, *s.Used), max(high, *s.Used)
			if i == n-1 {
				lane.Now = usagePoints(*s.Used) + "% used"
			}
			if first < 0 {
				first = i
			}
		}
		if s.Checked {
			checked = i
		}
		total += s.Gained
		if i >= n-quarter {
			latest += s.Gained
		}
	}
	// One whole point, the smallest step a provider reports, stays visible.
	const span = 4
	if high-low < span {
		low = max(0, min(100-span, math.Floor((low+high-span)/2)))
		high = low + span
	}
	if first >= 0 {
		lane.High, lane.Low = usagePoints(high)+"%", usagePoints(low)+"%"
	}
	y := func(used float64) string {
		const margin = 2
		return strconv.FormatFloat(margin+(usageRecentHeight-2*margin)*(high-used)/(high-low), 'f', 1, 64)
	}
	var known, held strings.Builder
	cells := make([]string, n)
	var before *float64
	for i, s := range w.Slots {
		mark := usageRecentMark{X: i * usageRecentStep, Hit: usageRecentStrip}
		cell := "No reading"
		if s.Used != nil {
			path := &held
			if s.Checked {
				path = &known
			}
			fmt.Fprintf(path, "M%d %s", i*usageRecentStep, y(*s.Used))
			if before != nil && !s.Reset && *before != *s.Used {
				fmt.Fprintf(path, "V%sV%s", y(*before), y(*s.Used))
			}
			fmt.Fprintf(path, "H%d", (i+1)*usageRecentStep)
			cell = usagePoints(*s.Used) + "% used"
			switch {
			case s.Reset:
				mark.State, cell = "reset", cell+", new cycle"
			case s.Gained > 0:
				mark.State, cell = "moved", cell+", "+usageRecentPoints(s.Gained)
			case s.Checked:
				mark.State, cell = "same", cell+", no change"
			default:
				cell += ", not checked"
			}
		}
		before = s.Used
		mark.Y, mark.Height = usageRecentStrip-10, 10
		if mark.State == "same" {
			mark.Y, mark.Height = usageRecentStrip-3, 3
		}
		mark.Text = clock(i) + "–" + clock(i+1) + " · " + cell
		cells[i] = cell
		lane.Slots = append(lane.Slots, mark)
	}
	lane.Known, lane.Held = known.String(), held.String()

	var recent string
	switch {
	case checked < 0:
		lane.Change = "No reading in 3 h"
		return lane, cells
	case latest > 0:
		lane.Moved, recent = true, usageRecentPoints(latest)+" in 15 min"
	case checked < n-quarter:
		recent = "Not checked since " + clock(checked+1)
	default:
		recent = "No change in 15 min"
	}
	since := "in 3 h"
	if first > 0 {
		since = "since " + clock(first)
	}
	if total > 0 {
		lane.Change = recent + " · " + usageRecentPoints(total) + " " + since
	} else {
		lane.Change = recent + " · none " + since
	}
	return lane, cells
}

// usageRecentWork draws the estimated price of each slot. It shows work within
// minutes, long before the next whole point of a weekly allowance.
func usageRecentWork(work []float64, quarter int, clock func(int) string) (usageRecentLane, []string) {
	n := len(work)
	lane := usageRecentLane{Title: "Claude Code work · API price", Height: usageRecentHeight, Work: true}
	var high, total, latest float64
	for i, usd := range work {
		high, total = max(high, usd), total+usd
		if i >= n-quarter {
			latest += usd
		}
	}
	lane.High, lane.Low = usageRecentDollars(high), "$0"
	lane.Now = usageRecentDollars(total) + " in 3 h"
	lane.Moved, lane.Change = latest > 0, "Nothing in 15 min"
	if lane.Moved {
		lane.Change = "+" + usageRecentDollars(latest) + " in 15 min"
	}
	cells := make([]string, n)
	for i, usd := range work {
		mark := usageRecentMark{X: i * usageRecentStep, Y: usageRecentHeight - 1, Height: 1, Hit: usageRecentHeight, State: "same"}
		cells[i] = "None"
		if usd > 0 {
			mark.State, cells[i] = "moved", usageRecentDollars(usd)
			mark.Height = max(3, int(math.Round(usd/high*(usageRecentHeight-2))))
			mark.Y = usageRecentHeight - mark.Height
		}
		mark.Text = clock(i) + "–" + clock(i+1) + " · " + cells[i]
		lane.Slots = append(lane.Slots, mark)
	}
	return lane, cells
}
