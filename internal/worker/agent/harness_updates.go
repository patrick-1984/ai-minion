package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// Scheduled harness updates: the Worker keeps the Claude Code and Codex
// installations of its own user current with the vendors' own updaters. The
// updaters install beside running processes, so no session state holds an
// installation back; a running session uses the new version when it is
// started again (a managed monitor is restarted by its maintenance).
const (
	// harnessUpdateInterval is the time between two scheduled checks.
	harnessUpdateInterval = 6 * time.Hour
	// harnessUpdateJitter spreads the checks of many Workers: each planned
	// check moves by a random amount within plus or minus this value.
	harnessUpdateJitter = 30 * time.Minute
	// harnessUpdateFirstCheck is the shortest time from the Worker's start
	// to its first check, so a restart loop cannot run the updaters often.
	harnessUpdateFirstCheck = 5 * time.Minute
	// harnessUpdateTimeout bounds one vendor updater run (download and
	// install). A run that takes longer is stopped and reported.
	harnessUpdateTimeout = 10 * time.Minute
	// harnessUpdatePoll is how often a switched-off Worker looks at its
	// switches again; it runs nothing while off.
	harnessUpdatePoll = time.Minute
	// harnessUpdateMonitorGap is the shortest time between two updater runs
	// of one installation that a monitor's maintenance asks for.
	harnessUpdateMonitorGap = time.Hour
)

// harnessInstallation is one installation the Worker identified for a
// harness. The launcher is an absolute path the Worker resolved itself,
// never a command taken from a session.
type harnessInstallation struct {
	Name, Kind string
	// Key identifies the installation (its package directory).
	Key      string
	Launcher string
	Dir      string
	Env      []string
	// Missing: no installation was found. Skip: an installation that the
	// Worker may not update, with the reason (ops.HarnessUpdateDetail*).
	Missing bool
	Skip    string
	// Verify checks the installed version with the existing verification
	// of the layout (signature or published checksum).
	Verify func(ctx context.Context, version string) bool
}

// harnessUpdaterRun is the result of one updater run. Only the exit status
// and the length of the output are kept, never the output.
type harnessUpdaterRun struct {
	Exit        int
	OutputBytes int64
	TimedOut    bool
	Started     bool
	// Canceled: the Worker stopped the run (shutdown), not the updater.
	Canceled bool
}

type harnessUpdateStore interface {
	HarnessUpdateRecord(context.Context, string) (string, bool, error)
	SetHarnessUpdateRecord(context.Context, string, string) error
}

// harnessUpdater runs the scheduled checks. One updater runs at a time.
type harnessUpdater struct {
	store harnessUpdateStore
	log   *slog.Logger
	// local reads the local switch (worker config harness_updates).
	local func() bool
	// find identifies the installations of the Worker's own user, in the
	// order of the harness table.
	find func(context.Context) []harnessInstallation
	// update runs a vendor updater; version reads the launcher's version.
	update  func(context.Context, harnessInstallation) harnessUpdaterRun
	version func(context.Context, harnessInstallation) string
	now     func() time.Time
	jitter  func(time.Duration) time.Duration
	// after waits for a duration (tests use a simulated clock).
	after func(time.Duration) <-chan time.Time

	sem  chan struct{}
	wake chan struct{}
	next atomic.Int64 // unix milliseconds of the planned check, 0 when off

	mu      sync.Mutex
	lastRun map[string]time.Time // installation key -> last monitor-requested run
	running map[string]bool      // installation key -> a requested run in progress
	// base bounds requested runs: the Worker's lifetime once Run started.
	base atomic.Pointer[context.Context]
}

func newHarnessUpdater(st harnessUpdateStore, log *slog.Logger, local func() bool) *harnessUpdater {
	return &harnessUpdater{
		store: st, log: log, local: local,
		find: findHarnessInstallations, update: runHarnessUpdater, version: harnessLauncherVersion,
		now: time.Now, after: time.After, jitter: func(d time.Duration) time.Duration { return time.Duration(rand.Int64N(int64(2*d+1))) - d },
		sem: make(chan struct{}, 1), wake: make(chan struct{}, 1), lastRun: map[string]time.Time{}, running: map[string]bool{},
	}
}

type harnessUpdateHub struct {
	Enabled bool `json:"enabled"`
}

type harnessUpdateSchedule struct {
	Last int64 `json:"last"` // unix milliseconds of the last scheduled check
}

func (u *harnessUpdater) hubEnabled(ctx context.Context) bool {
	body, found, err := u.store.HarnessUpdateRecord(ctx, "hub")
	if err != nil || !found {
		return true
	}
	var h harnessUpdateHub
	if json.Unmarshal([]byte(body), &h) != nil {
		return true
	}
	return h.Enabled
}

func (u *harnessUpdater) enabled(ctx context.Context) bool {
	return u.local() && u.hubEnabled(ctx)
}

// SetHub records the Hub's switch. Turning it on plans a check soon.
func (u *harnessUpdater) SetHub(ctx context.Context, enabled bool) error {
	before := u.hubEnabled(ctx)
	body, _ := json.Marshal(harnessUpdateHub{Enabled: enabled})
	if err := u.store.SetHarnessUpdateRecord(ctx, "hub", string(body)); err != nil {
		return err
	}
	if before != enabled {
		u.log.Info("harness updates: the Hub switch changed", "enabled", enabled)
		select {
		case u.wake <- struct{}{}:
		default:
		}
	}
	return nil
}

func (u *harnessUpdater) lastCheck(ctx context.Context) time.Time {
	body, found, err := u.store.HarnessUpdateRecord(ctx, "schedule")
	var s harnessUpdateSchedule
	if err != nil || !found || json.Unmarshal([]byte(body), &s) != nil || s.Last <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(s.Last)
}

// plan returns the time of the next check after last (zero: never checked).
func (u *harnessUpdater) plan(last time.Time) time.Time {
	now := u.now()
	earliest := now.Add(harnessUpdateFirstCheck)
	if last.IsZero() {
		return earliest.Add(u.jitter(harnessUpdateJitter) + harnessUpdateJitter)
	}
	next := last.Add(harnessUpdateInterval + u.jitter(harnessUpdateJitter))
	if next.Before(earliest) {
		return earliest
	}
	return next
}

// Run checks the installations on the schedule until ctx ends. While a
// switch is off it runs nothing and looks at the switches every
// harnessUpdatePoll; turned on again, it plans from the last check.
func (u *harnessUpdater) Run(ctx context.Context) {
	u.base.Store(&ctx)
	next := u.plan(u.lastCheck(ctx))
	wasOn := true
	for ctx.Err() == nil {
		on := u.enabled(ctx)
		if on && !wasOn {
			next = u.plan(u.lastCheck(ctx))
		}
		wasOn = on
		wait := harnessUpdatePoll
		if on {
			u.next.Store(next.UnixMilli())
			wait = min(next.Sub(u.now()), harnessUpdatePoll)
		} else {
			u.next.Store(0)
		}
		select {
		case <-ctx.Done():
			return
		case <-u.wake:
			next = u.plan(u.lastCheck(ctx))
			continue
		case <-u.after(max(wait, 0)):
		}
		if !u.enabled(ctx) || u.now().Before(next) {
			continue
		}
		if !u.CheckAll(ctx) {
			// An interrupted sweep is not a completed check.
			continue
		}
		body, _ := json.Marshal(harnessUpdateSchedule{Last: u.now().UnixMilli()})
		if err := u.store.SetHarnessUpdateRecord(context.WithoutCancel(ctx), "schedule", string(body)); err != nil {
			u.log.Warn("harness updates: could not record the check")
		}
		next = u.plan(u.now())
	}
}

// CheckAll runs one scheduled check of every installation. It reports
// whether the sweep completed; a canceled sweep records nothing more.
func (u *harnessUpdater) CheckAll(ctx context.Context) bool {
	for _, inst := range u.find(ctx) {
		if ctx.Err() != nil {
			return false
		}
		state, ran := u.check(ctx, inst, u.enabled)
		if ctx.Err() != nil {
			return false
		}
		if !ran && state.Outcome == "" {
			continue
		}
		u.record(ctx, state)
	}
	return ctx.Err() == nil
}

func (u *harnessUpdater) record(ctx context.Context, state ops.HarnessUpdateState) {
	if body, found, err := u.store.HarnessUpdateRecord(ctx, state.Name); err == nil && found && state.UpdatedAt == nil {
		// Keep the time and origin of the last installed update.
		var old ops.HarnessUpdateState
		if json.Unmarshal([]byte(body), &old) == nil && old.UpdatedAt != nil {
			state.UpdatedAt = old.UpdatedAt
			if state.Previous == "" && old.Installed == state.Installed {
				state.Previous = old.Previous
			}
		}
	}
	body, err := json.Marshal(state)
	if err == nil {
		err = u.store.SetHarnessUpdateRecord(context.WithoutCancel(ctx), state.Name, string(body))
	}
	if err != nil {
		u.log.Warn("harness updates: could not record a check", "harness", state.Name)
	}
}

// check runs the vendor updater of one installation and judges the result.
// allowed is asked again right before the updater starts, after waiting for
// the running updater and the version probe. It returns false when no
// updater ran.
func (u *harnessUpdater) check(ctx context.Context, inst harnessInstallation, allowed func(context.Context) bool) (ops.HarnessUpdateState, bool) {
	at := u.now().UnixMilli()
	state := ops.HarnessUpdateState{Name: inst.Name, Install: inst.Kind, CheckedAt: &at}
	switch {
	case inst.Missing:
		state.Install, state.Outcome = "", ops.HarnessUpdateNotInstalled
		return state, false
	case inst.Skip != "":
		state.Outcome, state.Detail = ops.HarnessUpdateSkipped, inst.Skip
		u.log.Info("harness update skipped", "harness", inst.Name, "install", inst.Kind, "reason", inst.Skip)
		return state, false
	}
	select {
	case u.sem <- struct{}{}:
	case <-ctx.Done():
		return ops.HarnessUpdateState{}, false
	}
	defer func() { <-u.sem }()
	return u.run(ctx, inst, allowed, state)
}

// run is check once this updater is the only one (sem is held).
func (u *harnessUpdater) run(ctx context.Context, inst harnessInstallation, allowed func(context.Context) bool, state ops.HarnessUpdateState) (ops.HarnessUpdateState, bool) {
	at := *state.CheckedAt
	before := u.version(ctx, inst)
	if ctx.Err() != nil || allowed != nil && !allowed(ctx) {
		return ops.HarnessUpdateState{}, false
	}
	run := u.update(ctx, inst)
	after := u.version(ctx, inst)
	state.Installed = after
	switch {
	case run.Canceled:
		state.Outcome = ops.HarnessUpdateCanceled
	case !run.Started:
		state.Outcome = ops.HarnessUpdateNotStarted
	case run.TimedOut:
		state.Outcome = ops.HarnessUpdateTimeout
	case run.Exit != 0:
		state.Outcome, state.ExitCode = ops.HarnessUpdateFailed, min(max(run.Exit, 1), 255)
	case after == "":
		state.Outcome = ops.HarnessUpdateUnverified
	case after == before:
		state.Outcome = ops.HarnessUpdateCurrent
	case before == "" || harnessVersionNewer(after, before):
		state.Previous = before
		if inst.Verify != nil && inst.Verify(ctx, after) {
			state.Outcome, state.UpdatedAt = ops.HarnessUpdateUpdated, &at
		} else {
			state.Outcome = ops.HarnessUpdateUnverified
		}
	default:
		state.Previous, state.Outcome = before, ops.HarnessUpdateUnverified
	}
	if state.Installed != "" && !validHarnessUpdateVersion(state.Installed) {
		state.Installed = ""
	}
	if state.Previous != "" && !validHarnessUpdateVersion(state.Previous) {
		state.Previous = ""
	}
	u.log.Info("harness update", "harness", inst.Name, "install", inst.Kind, "outcome", state.Outcome,
		"exit", run.Exit, "timed_out", run.TimedOut, "output_bytes", run.OutputBytes, "from", before, "to", after)
	return state, true
}

// harnessVersionNewer reports whether a is a newer stable version than b.
func harnessVersionNewer(a, b string) bool {
	va, errA := version.ParseVersion(a)
	vb, errB := version.ParseVersion(b)
	return errA == nil && errB == nil && va.Compare(vb) > 0
}

func validHarnessUpdateVersion(v string) bool {
	return (ops.HarnessUpdatesResult{Harnesses: []ops.HarnessUpdateState{{Name: "codex", Installed: v, Outcome: ops.HarnessUpdateCurrent}}}).Validate() == nil
}

// Request asks for a run of the vendor updater of one installation for a
// monitor's maintenance, whatever the state of its sessions. The run happens
// in the background with its own bound (harnessUpdateTimeout), never inside
// the caller's deadline; the caller looks at the installation on a later
// pass. The local switch and allowed are asked again at dispatch.
//
// A request never waits behind another updater: the Worker does not learn
// that the owner withdrew the monitor after the caller answered, so a run
// that started later could be one nobody wants any more. The caller asks
// again on a later pass, which only a current selection gets. A second
// request for the same installation within harnessUpdateMonitorGap of its
// last run starts nothing either.
//
// record says whether the result is the Worker-wide record of the harness.
// It reports whether an updater runs now, this one or another.
func (u *harnessUpdater) Request(inst harnessInstallation, record bool, allowed func(context.Context) bool) bool {
	if !u.local() || inst.Missing || inst.Skip != "" || inst.Key == "" {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.running[inst.Key] {
		return true
	}
	if last, seen := u.lastRun[inst.Key]; seen && u.now().Sub(last) < harnessUpdateMonitorGap {
		return false
	}
	select {
	case u.sem <- struct{}{}:
	default:
		return true
	}
	at := u.now()
	u.lastRun[inst.Key], u.running[inst.Key] = at, true
	ctx := context.Background()
	if base := u.base.Load(); base != nil {
		ctx = *base
	}
	go func() {
		checked := at.UnixMilli()
		state, ran := u.run(ctx, inst, func(ctx context.Context) bool { return u.local() && (allowed == nil || allowed(ctx)) },
			ops.HarnessUpdateState{Name: inst.Name, Install: inst.Kind, CheckedAt: &checked})
		<-u.sem
		if ran && record && u.store != nil {
			u.record(ctx, state)
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		delete(u.running, inst.Key)
		if !ran {
			// Nothing ran: the next request does not wait for the gap.
			delete(u.lastRun, inst.Key)
		}
	}()
	return true
}

// Status is the record of the checks as harness_updates returns it.
func (u *harnessUpdater) Status(ctx context.Context) ops.HarnessUpdatesResult {
	r := ops.HarnessUpdatesResult{LocalEnabled: u.local(), HubEnabled: u.hubEnabled(ctx), IntervalSecs: int64(harnessUpdateInterval / time.Second),
		Harnesses: []ops.HarnessUpdateState{}}
	r.Enabled = r.LocalEnabled && r.HubEnabled
	if next := u.next.Load(); r.Enabled && next > 0 {
		r.NextCheckAt = &next
	}
	for _, name := range ops.HarnessUpdateNames {
		body, found, err := u.store.HarnessUpdateRecord(ctx, name)
		if err != nil || !found {
			continue
		}
		var s ops.HarnessUpdateState
		if json.Unmarshal([]byte(body), &s) != nil || s.Name != name {
			continue
		}
		candidate := r
		candidate.Harnesses = append(slices.Clone(r.Harnesses), s)
		if candidate.Validate() == nil {
			r.Harnesses = candidate.Harnesses
		}
	}
	return r
}
