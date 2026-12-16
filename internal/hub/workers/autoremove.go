package workers

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Automatic removal of Workers that stay offline (epic E9, P13).
//
// The Hub knows when it last saw each Worker connected (workers.last_seen_at):
// the connect endpoint writes it when a connection is registered and when it
// ends, and the job of this file writes it every hour for every connected
// Worker, together with the Hub value last_alive_at. At every start, before a
// Worker can connect, the Hub moves last_seen_at forward by the time since
// last_alive_at (store.Store.ShiftLastSeen), so that the time during which the
// Hub did not run is not offline time: a Worker that was connected when the
// Hub stopped, with or without notice, starts at about zero. A stop without
// a successful final stamp (a killed Hub) leaves the stop time uncertain: a
// last_seen_at write may have failed just before it, so that start restarts
// every offline interval.
//
// With worker_auto_remove_offline_days set, the job then removes every Worker
// that is not connected and whose last_seen_at is older than that, through
// the removal of a Worker by hand (tombstone, withdrawal list, audit record
// with the actor "system"); the Worker gets the signed revoke when it comes
// back. A removal is final, so the job errs to the late side: the removal
// transaction checks both conditions again.

// AutoRemoveInterval is the time from the start of the job to its first run,
// and between two runs.
const AutoRemoveInterval = time.Hour

// AutoRemoveActor is the actor of the audit record of an automatic removal.
const AutoRemoveActor = store.AuditActorSystem

const msPerDay = int64(24 * time.Hour / time.Millisecond)

// AutoRemoveStore is the persistence port of the job; *store.Store
// implements it.
type AutoRemoveStore interface {
	StampAlive(ctx context.Context, connected []string, gone map[string]int64, at int64) error
	StampStop(ctx context.Context, connected []string, gone map[string]int64, at int64) error
	WorkersSeenBefore(ctx context.Context, cutoff int64) ([]string, error)
	WorkerSeenBeforeTx(ctx context.Context, tx *sql.Tx, workerID string, cutoff int64) (bool, error)
}

var _ AutoRemoveStore = (*store.Store)(nil)

// AutoRemoveConfig configures an [AutoRemover]. Every field but Interval, Now
// and Logger is required.
type AutoRemoveConfig struct {
	Store    AutoRemoveStore
	Registry *Registry
	// Remover removes a Worker as a removal by hand does. It runs while the
	// registry holds back every connection of that Worker, so it must not
	// deliver a live revoke (no Live): the Worker is offline.
	Remover *Remover
	// Days returns worker_auto_remove_offline_days; it is read at every run,
	// and again inside each removal transaction, so it must read the stored
	// value then (not a copy). 0 is off; an error is off too and is logged.
	Days func() (int, error)
	// Interval defaults to AutoRemoveInterval.
	Interval time.Duration
	// Now defaults to time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

// AutoRemover is the job of the automatic removal.
type AutoRemover struct {
	cfg AutoRemoveConfig
	log *slog.Logger
}

// NewAutoRemover validates cfg and returns the job.
func NewAutoRemover(cfg AutoRemoveConfig) (*AutoRemover, error) {
	switch {
	case cfg.Store == nil:
		return nil, errors.New("workers: the automatic removal needs a store")
	case cfg.Registry == nil:
		return nil, errors.New("workers: the automatic removal needs the registry")
	case cfg.Remover == nil:
		return nil, errors.New("workers: the automatic removal needs the remover")
	case cfg.Days == nil:
		return nil, errors.New("workers: the automatic removal needs its setting")
	}
	if cfg.Interval <= 0 {
		cfg.Interval = AutoRemoveInterval
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &AutoRemover{cfg: cfg, log: log}, nil
}

// Run runs the job one Interval after it is called and then every Interval,
// also while the setting is off, until ctx ends.
func (a *AutoRemover) Run(ctx context.Context) {
	t := time.NewTicker(a.cfg.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := a.RunOnce(ctx); err != nil && ctx.Err() == nil {
				a.log.Warn("automatic removal of offline Workers: the run failed", "error", err.Error())
			}
		}
	}
}

// Stamp writes the present time into last_seen_at of every connected Worker
// and into last_alive_at, and the end of every connection that ended in this
// process into last_seen_at. The Hub calls it at a clean stop, so that the time
// it ran is not taken for time it did not run at the next start; it also
// records the stop as clean (store.Store.StampStop). After a stop without it
// the next start restarts every offline interval (store.Store.ShiftLastSeen).
func (a *AutoRemover) Stamp(ctx context.Context) error {
	return a.stampWith(ctx, store.UnixMS(a.cfg.Now()), a.cfg.Store.StampStop)
}

func (a *AutoRemover) stamp(ctx context.Context, now int64) error {
	return a.stampWith(ctx, now, a.cfg.Store.StampAlive)
}

func (a *AutoRemover) stampWith(ctx context.Context, now int64, write func(context.Context, []string, map[string]int64, int64) error) error {
	online := a.cfg.Registry.List()
	connected := make([]string, len(online))
	for i, o := range online {
		connected[i] = o.WorkerID
	}
	// The ends are written again at every stamp: one whose own write failed
	// becomes durable before last_alive_at moves past it.
	gone := map[string]int64{}
	for id, at := range a.cfg.Registry.goneTimes() {
		gone[id] = store.UnixMS(at)
	}
	return write(ctx, connected, gone, now)
}

// RunOnce is one run of the job. It writes the present time into last_seen_at
// of every connected Worker and into last_alive_at. With the setting on, it
// then removes every Worker that is not connected and was last seen more than
// the set number of days ago, and returns their ids.
func (a *AutoRemover) RunOnce(ctx context.Context) ([]string, error) {
	now := store.UnixMS(a.cfg.Now())
	if err := a.stamp(ctx, now); err != nil {
		return nil, err
	}
	days, err := a.cfg.Days()
	if err != nil {
		a.log.Warn("automatic removal of offline Workers is off: the setting is not valid", "error", err.Error())
		return nil, nil
	}
	if days <= 0 || int64(days) > now/msPerDay {
		return nil, nil
	}
	cutoff := now - int64(days)*msPerDay
	ids, err := a.cfg.Store.WorkersSeenBefore(ctx, cutoff)
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		// A setting changed meanwhile ends the run; the next run uses it.
		if d, err := a.cfg.Days(); err != nil || d != days {
			return removed, nil
		}
		// No connection of the Worker can register while it is removed, and
		// the transaction, which holds the write lock, checks again: the stop
		// of the job, the setting and last_seen_at. A stop or a setting change
		// that came while the job waited for the locks keeps the Worker; a
		// removal that has passed these checks is not cut short by the stop.
		online, err := a.cfg.Registry.WhileOffline(id, func() error {
			_, err := a.cfg.Remover.remove(context.WithoutCancel(ctx), RemoveActor{ID: AutoRemoveActor}, id,
				func(txCtx context.Context, tx *sql.Tx) (bool, error) {
					if d, err := a.cfg.Days(); err != nil || d != days {
						return true, nil
					}
					// A connection that ended in this process counts even
					// when its last_seen_at could not be written.
					if at, ok := a.cfg.Registry.goneAt(id); ok && store.UnixMS(at) >= cutoff {
						return true, nil
					}
					seenBefore, err := a.cfg.Store.WorkerSeenBeforeTx(txCtx, tx, id, cutoff)
					if err != nil {
						return false, err
					}
					// The stop is checked after the reads above, which can
					// wait: a stop during them keeps the Worker.
					if ctx.Err() != nil {
						return true, nil
					}
					return !seenBefore, nil
				})
			return err
		})
		switch {
		case online, errors.Is(err, errKept), proto.CodeOf(err) == proto.CodeNotFound:
			// Connected, seen again or removed meanwhile: nothing to do.
		case err != nil:
			a.log.Warn("automatic removal of an offline Worker failed", "worker_id", id, "error", err.Error())
		default:
			removed = append(removed, id)
			a.log.Info("worker removed automatically: offline longer than the setting", "worker_id", id, "days", days)
		}
	}
	return removed, nil
}
