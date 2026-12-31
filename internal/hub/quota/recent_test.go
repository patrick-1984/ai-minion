package quota

import (
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// balances reads the slots of the only window as one text: the balance, then
// "=" for checked and unchanged, "+" for used, "!" for a new cycle, "?" for
// not checked. "." has no known balance.
func balances(t *testing.T, r *ops.UsageRecent) string {
	t.Helper()
	if len(r.Windows) != 1 || len(r.Windows[0].Slots) != 36 || (r.Until-r.From)/r.SlotMS != 36 {
		t.Fatalf("unexpected span: %+v", r)
	}
	out := ""
	for _, s := range r.Windows[0].Slots {
		switch {
		case s.Used == nil:
			out += "."
			continue
		case s.Reset:
			out += "!"
		case s.Gained > 0:
			out += "+"
		case s.Checked:
			out += "="
		default:
			out += "?"
		}
	}
	return out
}

func recentWeekly(used float64, reset int64) ops.UsageWindow {
	w := weekly(used, 84)
	w.ResetsAt = &reset
	return w
}

func TestRecentShowsMovedUnchangedAndUnread(t *testing.T) {
	reset := instant + 40*hourMS
	from := (instant/RecentSlot+1)*RecentSlot - RecentSpan
	var stored []RecentWindow
	var account ops.UsageAccount
	report := func(slot int, used float64, reset int64) {
		at := from + int64(slot)*RecentSlot + 1000
		incoming := nativeAccount(at, used)
		incoming.Windows = []ops.UsageWindow{recentWeekly(used, reset)}
		merged := incoming
		if len(account.Windows) > 0 && *account.Windows[0].UsedPercent == used {
			// A repeated answer keeps the date of the first one.
			merged.Windows = account.DatedWindows()
		}
		account = merged
		stored = RecordRecent(stored, incoming, merged, at)
	}
	report(-20, 20, reset)
	for slot := range 6 {
		report(slot, 20, reset)
	}
	report(6, 21, reset)
	report(7, 21, reset)
	report(20, 24, reset)
	report(21, 2, reset+168*hourMS)
	report(22, 2, reset+168*hourMS+1000)
	got := Recent(account.Windows, [][]RecentWindow{stored}, instant)
	if want := "======+=????????????+!=?????????????"; balances(t, got) != want {
		t.Fatalf("slots\n%s, want\n%s", balances(t, got), want)
	}
	slots := got.Windows[0].Slots
	if slots[6].Gained != 1 || slots[20].Gained != 3 || slots[21].Gained != 2 || *slots[35].Used != 2 {
		t.Fatalf("wrong amounts: %+v", slots)
	}
	if n := len(stored[0].Points); n != 12 {
		t.Fatalf("kept %d points, want one from before the span and one for each of 11 slots", n)
	}
	// Another Worker read the same account in between.
	other := []RecentWindow{{Window: stored[0].Window, Points: []RecentPoint{{At: from + 12*RecentSlot, Used: 23, Reset: reset, Session: true}}}}
	if s := balances(t, Recent(account.Windows, [][]RecentWindow{stored, other}, instant)); s != "======+=????+???????+!=?????????????" {
		t.Fatalf("two Workers: %s", s)
	}
}

func TestRecentKnowsNothingBetweenAResetAndTheNextReading(t *testing.T) {
	from := (instant/RecentSlot+1)*RecentSlot - RecentSpan
	reset := from + 10*RecentSlot
	series := []RecentWindow{{Window: weekly(0, 1), Points: []RecentPoint{
		{At: from - hourMS, Used: 60, Reset: reset}, {At: from + 14*RecentSlot, Used: 61, Reset: reset + 5*hourMS},
	}}}
	series[0].Window.ResetsAt, series[0].Window.UsedPercent = nil, nil
	got := Recent([]ops.UsageWindow{weekly(61, 84)}, [][]RecentWindow{series}, instant)
	if s := balances(t, got); s != "??????????....!?????????????????????" {
		t.Fatalf("slots %s", s)
	}
	if s := got.Windows[0].Slots[14]; s.Gained != 61 {
		t.Fatalf("a new cycle counts from zero, got %+v", s)
	}
}

func TestRecentCorrectionIsNoUse(t *testing.T) {
	from := (instant/RecentSlot+1)*RecentSlot - RecentSpan
	reset := instant + hourMS
	series := []RecentWindow{{Window: weekly(0, 84), Points: []RecentPoint{
		{At: from + 1, Used: 40, Reset: reset}, {At: from + 2*RecentSlot, Used: 30, Reset: reset},
	}}}
	got := Recent([]ops.UsageWindow{weekly(30, 84)}, [][]RecentWindow{series}, instant)
	if s := balances(t, got)[:4]; s != "=?=?" {
		t.Fatalf("slots %s", s)
	}
}
