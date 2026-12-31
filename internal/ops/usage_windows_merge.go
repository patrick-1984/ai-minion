package ops

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// usageWindowKey identifies one quota window of an account across readings.
type usageWindowKey struct {
	scope, period, unit string
	duration            int64
}

// SameUsageWindow reports that both are the same allowance, in any cycle.
func SameUsageWindow(a, b UsageWindow) bool { return windowKey(a) == windowKey(b) }

func windowKey(w UsageWindow) usageWindowKey {
	k := usageWindowKey{scope: w.Scope, period: w.Period, unit: w.Unit}
	if w.DurationMS != nil {
		k.duration = *w.DurationMS
	}
	return k
}

// windowRank is the position of one reading of a window among all others. It
// depends on that reading and the clock alone, so the winner of any number of
// readings is the same in whatever order and in however many steps they are
// combined.
type windowRank struct {
	known   bool  // it has a used percentage
	current bool  // its allowance cycle still runs
	at      int64 // the time it speaks for, zero when that is unknown
	account bool
	reset   int64
	used    float64
	seen    int64
	basis   string
	ends    int64
}

const windowDisplaySpan = 15 * time.Minute

func rankWindow(w UsageWindow, now int64) windowRank {
	r := windowRank{account: w.Basis == UsageBasisAccount, seen: w.MeasuredAt, reset: resetSlot(w), basis: w.Basis}
	if w.UsedPercent != nil {
		r.known, r.used = true, *w.UsedPercent
	}
	switch {
	case w.ResetsAt != nil:
		r.current, r.ends = *w.ResetsAt > now, *w.ResetsAt
	case r.account:
		// The provider names no reset while no cycle runs.
		r.current = w.DurationMS == nil || w.MeasuredAt+*w.DurationMS > now
	}
	switch {
	case !r.current && w.ResetsAt != nil:
		// It says that nothing was used at the reset.
		r.at = *w.ResetsAt
	case !r.current || r.account:
		r.at = w.MeasuredAt
	case w.Basis == UsageBasisSession:
		// The provider's own answer is preferred for as long as it counts
		// as fresh. Sessions answer in any order while usage grows, so
		// within one span the higher of their values counts.
		span := windowDisplaySpan.Milliseconds()
		r.at = (w.MeasuredAt - UsageMeterMaxAge.Milliseconds()) / span * span
	}
	if r.current && w.MeasuredAt > now {
		// A date still to come says nothing about the age until then.
		r.at = 0
	}
	return r
}

const resetSlotMS = int64(10 * time.Minute / time.Millisecond)

// resetSlot rounds a reset time: replies of one cycle can differ by a second.
// It orders readings. Whether two are of one cycle is SameUsageCycle: a second
// can also lie on both sides of a rounding boundary.
func resetSlot(w UsageWindow) int64 {
	if w.ResetsAt == nil {
		return 0
	}
	return (*w.ResetsAt + resetSlotMS/2) / resetSlotMS
}

func (a windowRank) compare(b windowRank) int {
	flag := func(a, b bool) int {
		switch {
		case a == b:
			return 0
		case a:
			return 1
		}
		return -1
	}
	return cmp.Or(flag(a.known, b.known), flag(a.current, b.current), cmp.Compare(a.at, b.at), flag(a.account, b.account),
		cmp.Compare(a.reset, b.reset), cmp.Compare(a.used, b.used), cmp.Compare(a.seen, b.seen),
		cmp.Compare(a.basis, b.basis), cmp.Compare(a.ends, b.ends))
}

// newerWindow reports whether reading b of a window says more about its
// current state than reading a. The later measurement wins, also with a lower
// value: a provider corrects a balance or resets an allowance early.
func newerWindow(a, b UsageWindow, now int64) bool {
	return rankWindow(b, now).compare(rankWindow(a, now)) > 0
}

// MergeUsageWindows combines readings of one subscription account's quota
// windows (several sessions, several Workers, or a stored and a new reading)
// per window, by the time each was measured (UsageWindow.Basis). The
// provider's own answer outranks what a session displays until that is
// clearly later. Of readings whose age is not known the later reset wins,
// then the higher used percentage: an idle session that re-sends an old
// reading cannot hide a newer one. A window missing from one reading is kept
// from another. A window whose reset has passed reads as reset (0% since the
// reset, reset time unchanged); one that has been over for longer than its
// own duration says nothing any more and is dropped. The result has at most
// 32 windows and a stable order. Callers pass dated windows
// (UsageAccount.DatedWindows).
func MergeUsageWindows(now time.Time, readings ...[]UsageWindow) []UsageWindow {
	return mergeUsageWindows(now, true, readings)
}

// LatestUsageWindows is MergeUsageWindows for a reader that judges expiry
// itself: a window whose reset has passed keeps its reported values.
func LatestUsageWindows(now time.Time, readings ...[]UsageWindow) []UsageWindow {
	return mergeUsageWindows(now, false, readings)
}

func mergeUsageWindows(now time.Time, expire bool, readings [][]UsageWindow) []UsageWindow {
	nowMS := now.UnixMilli()
	best := map[usageWindowKey]UsageWindow{}
	var order []usageWindowKey
	for _, windows := range readings {
		for _, w := range windows {
			k := windowKey(w)
			old, ok := best[k]
			if !ok {
				order = append(order, k)
				best[k] = w
				continue
			}
			if newerWindow(old, w, nowMS) {
				best[k] = w
			}
		}
	}
	out := make([]UsageWindow, 0, len(order))
	for _, k := range order {
		w := best[k]
		if expire && w.ResetsAt != nil && *w.ResetsAt <= nowMS {
			if w.DurationMS != nil && *w.DurationMS > 0 && *w.ResetsAt+*w.DurationMS <= nowMS {
				continue
			}
			zero := 0.0
			w.UsedPercent, w.Used, w.Remaining = &zero, nil, nil
		}
		out = append(out, w)
	}
	slices.SortStableFunc(out, func(a, b UsageWindow) int {
		ka, kb := windowKey(a), windowKey(b)
		if c := strings.Compare(ka.scope, kb.scope); c != 0 {
			return c
		}
		if c := strings.Compare(ka.period, kb.period); c != 0 {
			return c
		}
		if ka.duration != kb.duration {
			if ka.duration < kb.duration {
				return -1
			}
			return 1
		}
		return strings.Compare(ka.unit, kb.unit)
	})
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

// MergeableUsageAccounts reports whether two readings describe the same
// subscription quota for the same Claude account and plan. A native
// account read and a status-line measurement can describe the same limits.
func MergeableUsageAccounts(a, b UsageAccount) bool {
	return a.ID == b.ID && a.AuthMode == "subscription" && b.AuthMode == "subscription" &&
		a.ClaudeQuotaSource() && b.ClaudeQuotaSource() && a.Plan == b.Plan
}

// ClaudeQuotaSource identifies measurements, independent of login discovery.
func (a UsageAccount) ClaudeQuotaSource() bool {
	return a.Source == "claude-statusline" || a.Provider == "Anthropic" && a.Source == "claude-usage"
}

// MeasurementTime dates one window of a merged account. Older reports
// without per-window observations fall back to their account timestamp.
func (w UsageWindow) MeasurementTime(accountTime int64) int64 {
	if w.MeasuredAt > 0 && w.MeasuredAt <= accountTime {
		return w.MeasuredAt
	}
	return accountTime
}

// ArrivedBy returns the account as it is known at the time it arrived: a
// Worker whose clock is ahead dates a reading later than that, although it was
// measured by then. Without this limit every reading of a busy session on such
// a Worker would count as one of the future. A window dated after its own
// report stays as it is: that date is wrong on any clock.
func (a UsageAccount) ArrivedBy(now time.Time) UsageAccount {
	at := now.UnixMilli()
	if a.ObservedAt <= at {
		return a
	}
	a.Windows = slices.Clone(a.Windows)
	for i := range a.Windows {
		if w := &a.Windows[i]; w.MeasuredAt <= a.ObservedAt {
			w.MeasuredAt = min(w.MeasuredAt, at)
		}
	}
	a.ObservedAt = at
	return a
}

// DatedWindows returns the account's windows, each with its own measurement
// time, ready to be merged with another reading.
func (a UsageAccount) DatedWindows() []UsageWindow { return DateUsageWindows(a.Windows, a.ObservedAt) }

// DateUsageWindows returns a copy in which a window without a time of its own
// carries the time of its account.
func DateUsageWindows(windows []UsageWindow, accountTime int64) []UsageWindow {
	out := slices.Clone(windows)
	for i := range out {
		out[i].MeasuredAt = out[i].MeasurementTime(accountTime)
	}
	return out
}

// UndatedUsageWindows returns a copy that says nothing about its age.
func UndatedUsageWindows(windows []UsageWindow) []UsageWindow {
	out := slices.Clone(windows)
	for i := range out {
		out[i].MeasuredAt, out[i].Basis = 0, ""
	}
	return out
}

// SameUsageValue reports whether two readings say the same about one window.
func SameUsageValue(a, b UsageWindow) bool {
	return SameUsageCycle(a, b) && a.UsedPercent != nil && b.UsedPercent != nil && *a.UsedPercent == *b.UsedPercent
}

// SameUsageCycle reports whether two readings are of the same cycle of one
// window.
func SameUsageCycle(a, b UsageWindow) bool {
	if windowKey(a) != windowKey(b) {
		return false
	}
	if a.ResetsAt == nil || b.ResetsAt == nil {
		return a.ResetsAt == nil && b.ResetsAt == nil
	}
	return max(*a.ResetsAt, *b.ResetsAt)-min(*a.ResetsAt, *b.ResetsAt) < resetSlotMS
}

// DateClaudeWindows dates every window of a new reading and records what the
// date rests on. A Worker that knows when a window was measured says so per
// window. Without that date a repeated value keeps the age it had: the reply
// may come from a cache. A successful check is tracked independently by the
// Hub's account lease.
func DateClaudeWindows(a *UsageAccount, prior *UsageAccount, boundSource bool) {
	if !a.ClaudeQuotaSource() || a.AuthMode != "subscription" {
		return
	}
	account := a.Source == "claude-usage"
	// Legacy status lines can put the time of a redraw on a cached value.
	// Only a process-bound exporter can establish a repeat measurement.
	cached := account || !boundSource
	previous := map[usageWindowKey]UsageWindow{}
	if MergeableUsageAccounts(*prior, *a) {
		prior.Windows = prior.DatedWindows()
		for _, w := range prior.Windows {
			previous[windowKey(w)] = w
		}
	}
	a.Windows = slices.Clone(a.Windows)
	var newest int64
	for i := range a.Windows {
		w := &a.Windows[i]
		dated := w.MeasuredAt > 0 && w.MeasuredAt <= a.ObservedAt &&
			(account || boundSource && w.Basis == UsageBasisSession)
		if !dated {
			w.MeasuredAt = a.ObservedAt
			if old, ok := previous[windowKey(*w)]; ok && cached && repeatsWindow(old, *w, account) {
				w.MeasuredAt = min(old.MeasuredAt, w.MeasuredAt)
			}
		}
		switch {
		case account:
			w.Basis = UsageBasisAccount
		case dated:
			w.Basis = UsageBasisSession
		default:
			w.Basis = ""
		}
		newest = max(newest, w.MeasuredAt)
	}
	if account && newest > 0 {
		a.ObservedAt = newest
	}
}

// repeatsWindow reports whether an undated reading adds nothing to the stored
// one. The provider's own answer does with any other value, what a session
// displays only with more use or a later reset.
func repeatsWindow(old, w UsageWindow, account bool) bool {
	if old.UsedPercent == nil || w.UsedPercent == nil {
		return w.UsedPercent == nil
	}
	same := SameUsageCycle(old, w)
	if account {
		return same && *old.UsedPercent == *w.UsedPercent
	}
	if same {
		return *w.UsedPercent <= *old.UsedPercent
	}
	return resetSlot(w) < resetSlot(old)
}
