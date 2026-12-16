package workers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

const day = 24 * time.Hour

// autoRig is a test Hub (real store, connect endpoint and registry) with the
// automatic removal on the removal without a live revoke, as the Hub wires
// it, and a clock and a setting the test sets.
type autoRig struct {
	*testHub
	days int
	now  time.Time
	job  *AutoRemover
}

func newAutoRig(t *testing.T, st AutoRemoveStore) *autoRig {
	t.Helper()
	h := newTestHub(t, nil)
	rm, err := NewRemover(RemoveConfig{Store: h.st, Auditor: h.audit})
	if err != nil {
		t.Fatal(err)
	}
	r := &autoRig{testHub: h, now: time.Now()}
	if st == nil {
		st = h.st
	}
	r.job, err = NewAutoRemover(AutoRemoveConfig{
		Store: st, Registry: h.svc.Registry(), Remover: rm,
		Days: func() (int, error) { return r.days, nil },
		Now:  func() time.Time { return r.now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// worker enrols a Worker for a new key.
func (r *autoRig) worker(name string) (*identity.Key, store.WorkerRow) {
	r.t.Helper()
	key := newKey(r.t)
	return key, r.enrol(key, "owner-1", name)
}

// connect connects the Worker and waits until its registration wrote
// last_seen_at.
func (r *autoRig) connect(key *identity.Key, w store.WorkerRow) {
	r.t.Helper()
	r.setSeen(w.ID, time.UnixMilli(1))
	r.admitted(key)
	eventually(r.t, "the registration to write last_seen_at", func() bool {
		return r.seen(w.ID) > 1 && r.svc.Registry().IsOnline(w.ID)
	})
}

func (r *autoRig) setSeen(id string, at time.Time) {
	r.t.Helper()
	if err := r.st.SetWorkerLastSeen(context.Background(), id, at.UnixMilli()); err != nil {
		r.t.Fatal(err)
	}
}

func (r *autoRig) seen(id string) int64 {
	r.t.Helper()
	var at int64
	if err := r.st.DB().QueryRow(`SELECT COALESCE(last_seen_at, created_at) FROM workers WHERE id = ?`, id).Scan(&at); err != nil {
		r.t.Fatal(err)
	}
	return at
}

func (r *autoRig) aliveAt() int64 {
	r.t.Helper()
	return lastAliveAt(r.t, r.st)
}

func lastAliveAt(t *testing.T, st *store.Store) int64 {
	t.Helper()
	var v string
	if err := st.DB().QueryRow(`SELECT value FROM settings WHERE key = ?`, store.LastAliveAtKey).Scan(&v); err != nil {
		t.Fatal(err)
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (r *autoRig) run() []string {
	r.t.Helper()
	removed, err := r.job.RunOnce(context.Background())
	if err != nil {
		r.t.Fatal(err)
	}
	return removed
}

func (r *autoRig) exists(id string) bool {
	r.t.Helper()
	_, err := r.st.WorkerByID(context.Background(), id)
	if err != nil && !errors.Is(err, store.ErrWorkerNotFound) {
		r.t.Fatal(err)
	}
	return err == nil
}

func (r *autoRig) removeAudits() []audit.Entry {
	r.t.Helper()
	page, err := r.audit.List(context.Background(), audit.Filter{Action: AuditActionWorkerRemove})
	if err != nil {
		r.t.Fatal(err)
	}
	return page.Events
}

// The setting is 0 (off) unless it is set, and with it off nobody is removed,
// however long ago a Worker was last seen.
func TestAutoRemoveIsOffByDefault(t *testing.T) {
	st, ok := config.Default.Lookup(config.KeyWorkerAutoRemoveOfflineDays)
	if !ok || st.Scope != config.ScopeHub || st.Default != "0" {
		t.Fatalf("setting = %+v, %v", st, ok)
	}
	if sec, _ := config.SectionOf(config.KeyWorkerAutoRemoveOfflineDays); sec != config.SectionWorkers {
		t.Errorf("section = %q", sec)
	}
	res := &config.Resolver{Role: config.ScopeHub, LookupEnv: func(string) (string, bool) { return "", false }}
	r := newAutoRig(t, nil)
	r.job.cfg.Days = func() (int, error) {
		v, err := res.Resolve(config.KeyWorkerAutoRemoveOfflineDays)
		if err != nil {
			return 0, err
		}
		return config.ParseWorkerAutoRemoveOfflineDays(v.Value)
	}
	_, w := r.worker("old")
	r.setSeen(w.ID, r.now.Add(-1000*day))
	if got := r.run(); len(got) != 0 || !r.exists(w.ID) {
		t.Fatalf("removed %v with the default setting", got)
	}
}

// The setting takes a whole number of days from 0.
func TestAutoRemoveSettingIsAWholeNumberOfDays(t *testing.T) {
	for v, want := range map[string]int{"0": 0, "1": 1, " 30 ": 30, "3650": 3650} {
		if n, err := config.ParseWorkerAutoRemoveOfflineDays(v); err != nil || n != want {
			t.Errorf("%q = %d, %v", v, n, err)
		}
	}
	for _, v := range []string{"", "-1", "7d", "1.5", "seven"} {
		if _, err := config.ParseWorkerAutoRemoveOfflineDays(v); err == nil || !strings.Contains(err.Error(), config.KeyWorkerAutoRemoveOfflineDays) {
			t.Errorf("%q: err = %v", v, err)
		}
	}
}

// The job stamps the connected Workers and last_alive_at also while the
// setting is off; an offline Worker keeps its time.
func TestAutoRemoveStampsWhileTheSettingIsOff(t *testing.T) {
	r := newAutoRig(t, nil)
	key, on := r.worker("on")
	_, off := r.worker("off")
	r.connect(key, on)
	offSeen := r.now.Add(-3 * day)
	r.setSeen(off.ID, offSeen)

	r.now = r.now.Add(time.Hour)
	if got := r.run(); len(got) != 0 {
		t.Fatalf("removed %v with the setting off", got)
	}
	if got := r.seen(on.ID); got != r.now.UnixMilli() {
		t.Errorf("connected Worker last seen %d, want %d", got, r.now.UnixMilli())
	}
	if got := r.seen(off.ID); got != offSeen.UnixMilli() {
		t.Errorf("offline Worker last seen %d, want %d", got, offSeen.UnixMilli())
	}
	if got := r.aliveAt(); got != r.now.UnixMilli() {
		t.Errorf("last_alive_at = %d, want %d", got, r.now.UnixMilli())
	}
}

// A Worker offline longer than the setting is removed like a Worker removed
// by hand (tombstone, audit with the actor system) and gets the signed revoke
// when it comes back; a Worker inside the time and a connected Worker stay.
func TestAutoRemoveRemovesAWorkerOfflineLongerThanTheSetting(t *testing.T) {
	r := newAutoRig(t, nil)
	r.days = 7
	oldKey, old := r.worker("old")
	_, recent := r.worker("recent")
	onKey, on := r.worker("on")
	r.setSeen(old.ID, r.now.Add(-8*day))
	r.setSeen(recent.ID, r.now.Add(-6*day))
	r.connect(onKey, on)
	r.setSeen(on.ID, r.now.Add(-30*day))

	got := r.run()
	if len(got) != 1 || got[0] != old.ID {
		t.Fatalf("removed %v, want only %s", got, old.ID)
	}
	if r.exists(old.ID) || !r.exists(recent.ID) || !r.exists(on.ID) || !r.svc.Registry().IsOnline(on.ID) {
		t.Fatalf("after the run: old %v, recent %v, connected %v", r.exists(old.ID), r.exists(recent.ID), r.exists(on.ID))
	}
	if ts, err := r.st.TombstoneByPub(context.Background(), old.Pub); err != nil || ts.RemovedBy != AutoRemoveActor {
		t.Fatalf("tombstone = %+v, %v", ts, err)
	}
	ev := r.removeAudits()
	if len(ev) != 1 || ev[0].Actor != "system" || ev[0].Target != old.ID || ev[0].Outcome != AuditOutcomeOK {
		t.Fatalf("audit = %+v", ev)
	}

	conn, err := r.dial(r.workerConfig(oldKey, "sessions_list"))
	if err != nil {
		t.Fatal(err)
	}
	if got := frameType(t, readControl(t, conn)); got != proto.TypeRevoke {
		t.Fatalf("the returning Worker got %q, want the signed revoke", got)
	}
	expectClosed(t, conn)

	// A second run finds nobody else.
	if got := r.run(); len(got) != 0 {
		t.Errorf("second run removed %v", got)
	}
}

// seenAgainStore runs hook after it listed the candidates, before their
// removal transactions.
type seenAgainStore struct {
	*store.Store
	hook func(ids []string)
}

func (s seenAgainStore) WorkersSeenBefore(ctx context.Context, cutoff int64) ([]string, error) {
	ids, err := s.Store.WorkersSeenBefore(ctx, cutoff)
	if err == nil {
		s.hook(ids)
	}
	return ids, err
}

// The removal checks both conditions again: a Worker seen again after the
// candidates were listed, and one that connected meanwhile, are not removed,
// and nothing is audited for them.
func TestAutoRemoveChecksAgainBeforeItRemoves(t *testing.T) {
	sas := seenAgainStore{}
	r := newAutoRig(t, &sas)
	sas.Store = r.st
	r.days = 1
	_, back := r.worker("back")
	_, conn := r.worker("conn")
	r.setSeen(back.ID, r.now.Add(-2*day))
	r.setSeen(conn.ID, r.now.Add(-2*day))
	sess := newFakeSession()
	t.Cleanup(func() { _ = sess.Close() })
	sas.hook = func(ids []string) {
		if len(ids) != 2 {
			t.Errorf("candidates = %v", ids)
		}
		r.setSeen(back.ID, r.now)
		r.svc.Registry().Add(Online{WorkerID: conn.ID, Name: "conn", OwnerID: "owner-1", Kind: store.WorkerKindPrivate}, sess)
	}
	if got := r.run(); len(got) != 0 {
		t.Fatalf("removed %v", got)
	}
	if !r.exists(back.ID) || !r.exists(conn.ID) {
		t.Fatal("a Worker that was seen again was removed")
	}
	if ev := r.removeAudits(); len(ev) != 0 {
		t.Errorf("audit = %+v", ev)
	}
}

// A Hub that stopped cleanly and was down longer than the setting: at the
// next start the time it did not run is not counted (store.Store.ShiftLastSeen),
// so the first job after the restart removes nobody. A Worker that was offline
// before the Hub went down is removed only once the Hub has run for the rest
// of its time.
func TestAutoRemoveAfterTheHubWasDown(t *testing.T) {
	r := newAutoRig(t, nil)
	r.days = 7
	ctx := context.Background()
	start := time.Now().Truncate(time.Millisecond)
	stopped := start.Add(-30 * day) // the clean stop
	_, conn := r.worker("connected")
	_, ended := r.worker("ended")
	_, before := r.worker("before")
	r.setSeen(ended.ID, stopped.Add(-30*time.Minute)) // connection ended before the stop
	r.setSeen(before.ID, stopped.Add(-5*day))         // offline 5 days before the Hub went down
	if err := r.st.StampStop(ctx, []string{conn.ID}, nil, stopped.UnixMilli()); err != nil {
		t.Fatal(err)
	}

	if err := r.st.ShiftLastSeen(ctx, start.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		id   string
		want time.Time
	}{
		{"connected", conn.ID, start}, {"ended", ended.ID, start.Add(-30 * time.Minute)}, {"before", before.ID, start.Add(-5 * day)},
	} {
		if got := r.seen(c.id); got != c.want.UnixMilli() {
			t.Errorf("%s: last seen %v after the start, want %v", c.name, time.UnixMilli(got), c.want)
		}
	}
	if got := r.aliveAt(); got != start.UnixMilli() {
		t.Errorf("last_alive_at = %d, want the start %d", got, start.UnixMilli())
	}

	r.now = start.Add(AutoRemoveInterval) // the first job after the restart
	if got := r.run(); len(got) != 0 {
		t.Fatalf("the first job after the restart removed %v", got)
	}
	r.now = start.Add(2*day + AutoRemoveInterval) // the rest of the 7 days
	if got := r.run(); len(got) != 1 || got[0] != before.ID {
		t.Fatalf("removed %v, want only the Worker that was offline before the Hub went down", got)
	}
	if !r.exists(conn.ID) || !r.exists(ended.ID) {
		t.Error("a Worker that was connected shortly before the Hub stopped was removed")
	}
}

// A2-9: a Hub killed after a failed last_seen_at write of a Worker that
// connected after its last job does not know that the Worker was connected.
// The stop was not clean (no final stamp), so the stop time is uncertain: the
// start restarts every offline interval, and no Worker is removed before the
// Hub itself has run the whole interval. A second start, after a clean stop,
// keeps that.
func TestAutoRemoveDefersAfterAStopWithoutAFinalStamp(t *testing.T) {
	r := newAutoRig(t, nil)
	r.days = 7
	ctx := context.Background()
	lastJob := time.Now().Truncate(time.Millisecond).Add(-40 * day)
	_, failed := r.worker("failed")
	_, before := r.worker("before")
	// "failed" was offline 20 days, connected after the last job and its
	// write failed; "before" really was offline before the Hub went down.
	r.setSeen(failed.ID, lastJob.Add(-20*day))
	r.setSeen(before.ID, lastJob.Add(-5*day))
	if err := r.st.StampStop(ctx, nil, nil, lastJob.Add(-2*day).UnixMilli()); err != nil {
		t.Fatal(err) // an earlier clean stop
	}
	if err := r.st.StampAlive(ctx, nil, nil, lastJob.UnixMilli()); err != nil {
		t.Fatal(err) // the last job; the Hub was killed after it
	}
	start := lastJob.Add(10 * day)
	if err := r.st.ShiftLastSeen(ctx, start.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{failed.ID, before.ID} {
		if got := r.seen(id); got != start.UnixMilli() {
			t.Errorf("last seen %v after a start without a clean stop, want the start %v", time.UnixMilli(got), start)
		}
	}

	r.now = start.Add(AutoRemoveInterval) // the first job after the recorded failure
	if got := r.run(); len(got) != 0 {
		t.Fatalf("the first job after a stop without a final stamp removed %v", got)
	}
	r.now = start.Add(5 * day)
	if got := r.run(); len(got) != 0 {
		t.Fatalf("removed %v before the Hub ran the whole interval", got)
	}
	// A clean stop and start in between keep the restarted interval.
	if err := r.job.Stamp(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.st.ShiftLastSeen(ctx, start.Add(6*day).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	r.now = start.Add(6*day + AutoRemoveInterval)
	if got := r.run(); len(got) != 0 {
		t.Fatalf("removed %v after a clean restart, before the Hub ran the whole interval", got)
	}
	r.now = start.Add(8*day + AutoRemoveInterval)
	if got := r.run(); len(got) != 2 {
		t.Fatalf("removed %v once the Hub ran the whole interval, want both", got)
	}
}

// A connection writes last_seen_at when it is registered and when it ends.
func TestAutoRemoveLastSeenIsWrittenWhenAConnectionStartsAndEnds(t *testing.T) {
	r := newAutoRig(t, nil)
	key, w := r.worker("pi")
	r.setSeen(w.ID, time.UnixMilli(1))
	sess := r.admitted(key)
	eventually(t, "the registration to write last_seen_at", func() bool { return r.seen(w.ID) > 1 })
	r.setSeen(w.ID, time.UnixMilli(1))
	_ = sess.Close()
	eventually(t, "the end of the connection to write last_seen_at", func() bool { return r.seen(w.ID) > 1 })
}

// The job runs every interval until its context ends.
func TestAutoRemoveRunsEveryInterval(t *testing.T) {
	r := newAutoRig(t, nil)
	r.job.cfg.Interval = 10 * time.Millisecond
	r.job.cfg.Now = func() time.Time { return time.UnixMilli(42) }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.job.Run(ctx) }()
	eventually(t, "a run of the job", func() bool { return r.aliveAt() == 42 })
	cancel()
	<-done
}

// Migration 0050: the Workers that exist start
// with the time of the migration, and so does last_alive_at, which is no
// panel setting.
func TestAutoRemoveMigrationStartsWithTheTimeOfTheMigration(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	migDir := filepath.Join("..", "store", "migrations")
	ents, err := os.ReadDir(migDir)
	if err != nil {
		t.Fatal(err)
	}
	below := fstest.MapFS{}
	found := false
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), "_worker_last_seen.sql") {
			found = true
			break
		}
		b, err := os.ReadFile(filepath.Join(migDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		below["migrations/"+e.Name()] = &fstest.MapFile{Data: b}
	}
	if !found {
		t.Fatal("no migration *_worker_last_seen.sql")
	}
	old, err := store.Open(dir, store.WithMigrations(below, "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	key := newKey(t)
	if _, err := old.DB().Exec(`INSERT INTO workers (id, worker_pub, name, owner_id, kind, created_at) VALUES ('w1', ?, 'pi', 'u1', 'private', 1000)`, key.Public()); err != nil {
		t.Fatal(err)
	}
	_ = old.Close()

	before := time.Now().Truncate(time.Second).UnixMilli()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	after := time.Now().UnixMilli()
	var seen int64
	if err := st.DB().QueryRow(`SELECT last_seen_at FROM workers WHERE id = 'w1'`).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	if seen < before || seen > after {
		t.Errorf("last_seen_at = %d, want the time of the migration (%d to %d)", seen, before, after)
	}
	if alive := lastAliveAt(t, st); alive < before || alive > after {
		t.Errorf("last_alive_at = %d, want the time of the migration (%d to %d)", alive, before, after)
	}
	recs, err := st.ListSettings(ctx)
	if err != nil || len(recs) != 0 {
		t.Errorf("panel settings = %+v, %v; last_alive_at is no setting", recs, err)
	}
	// A Worker enrolled now counts from its enrolment until it is seen.
	w := store.WorkerRow{ID: store.NewID(), Pub: newKey(t).Public(), Name: "new", OwnerID: "u1", Kind: store.WorkerKindPrivate, CreatedAt: 12345}
	if err := st.InsertWorker(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	for cutoff, want := range map[int64][]string{12345: nil, 12346: {w.ID}} {
		if got, err := st.WorkersSeenBefore(ctx, cutoff); err != nil || !slices.Equal(got, want) {
			t.Errorf("seen before %d = %v, %v; want %v", cutoff, got, err, want)
		}
	}
}

// A setting change or a stop that comes while the job waits for the locks of
// a removal keeps the Worker: the removal transaction checks both again.
func TestAutoRemoveChecksTheSettingAndTheStopInsideTheRemoval(t *testing.T) {
	for _, tc := range []string{"setting off", "setting raised", "stop", "stop during the check"} {
		r := newAutoRig(t, nil)
		_, w := r.worker("off")
		r.setSeen(w.ID, r.now.Add(-3*day))
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		r.job.cfg.Days = func() (int, error) {
			calls++
			switch {
			case calls < 2:
				return 1, nil
			case tc == "stop":
				cancel()
				return 1, nil
			case calls == 2:
				return 1, nil
			case tc == "stop during the check":
				// The read inside the removal transaction ends with the stop.
				cancel()
				return 1, nil
			case tc == "setting off":
				return 0, nil
			}
			return 5, nil
		}
		removed, _ := r.job.RunOnce(ctx)
		cancel()
		if len(removed) != 0 || !r.exists(w.ID) {
			t.Fatalf("%s: removed %v", tc, removed)
		}
		if ev := r.removeAudits(); len(ev) != 0 {
			t.Errorf("%s: audit = %+v", tc, ev)
		}
		if calls < 2 || (tc != "stop" && calls < 3) {
			t.Fatalf("%s: the setting was read %d times", tc, calls)
		}
	}
}

// A registration that the activation fence refuses does not count as seen.
func TestAutoRemoveLastSeenOnlyForARegisteredConnection(t *testing.T) {
	r := newAutoRig(t, nil)
	key, w := r.worker("pi")
	r.setSeen(w.ID, time.UnixMilli(1))
	r.svc.handler.beforeRegister = func() { r.id.Activate(r.hub.Next(t, r.hub.Cert.Serial+1)) }
	_, sess := connectWelcomed(t, r.testHub, key)
	select {
	case <-sess.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the refused connection stayed open")
	}
	if got := r.seen(w.ID); got != 1 {
		t.Fatalf("a refused registration wrote last_seen_at = %d", got)
	}
}

// A connection that ended while last_seen_at could not be written still
// counts: the removal honours the end the registry saw.
func TestAutoRemoveHonoursADisconnectWhoseStampFailed(t *testing.T) {
	r := newAutoRig(t, nil)
	r.days = 1
	key, w := r.worker("pi")
	sess := r.admitted(key)
	eventually(t, "online", func() bool { return r.svc.Registry().IsOnline(w.ID) })
	r.setSeen(w.ID, r.now.Add(-3*day))
	if _, err := r.st.DB().Exec(`CREATE TRIGGER no_seen BEFORE UPDATE OF last_seen_at ON workers BEGIN SELECT RAISE(ABORT, 'read-only'); END`); err != nil {
		t.Fatal(err)
	}
	_ = sess.Close()
	eventually(t, "offline", func() bool { return !r.svc.Registry().IsOnline(w.ID) })
	eventually(t, "the failed disconnect stamp", func() bool {
		return strings.Contains(r.logs.String(), "cannot record when the Worker was last seen")
	})
	if _, err := r.st.DB().Exec(`DROP TRIGGER no_seen`); err != nil {
		t.Fatal(err)
	}
	if got := r.run(); len(got) != 0 || !r.exists(w.ID) {
		t.Fatalf("removed %v right after its connection ended", got)
	}
}

// The end of a connection whose last_seen_at could not be written (nor its
// start) is written by the next stamp, before last_alive_at moves past it: a
// Hub that restarts afterwards (and has lost the registry's end) still knows
// when the Worker was last seen.
func TestAutoRemoveStampWritesAnEndWhoseWriteFailed(t *testing.T) {
	r := newAutoRig(t, nil)
	key, w := r.worker("pi")
	r.setSeen(w.ID, r.now.Add(-3*day))
	if _, err := r.st.DB().Exec(`CREATE TRIGGER no_seen BEFORE UPDATE OF last_seen_at ON workers BEGIN SELECT RAISE(ABORT, 'read-only'); END`); err != nil {
		t.Fatal(err)
	}
	sess := r.admitted(key)
	eventually(t, "online", func() bool { return r.svc.Registry().IsOnline(w.ID) })
	ended := time.Now().UnixMilli()
	_ = sess.Close()
	eventually(t, "offline", func() bool { return !r.svc.Registry().IsOnline(w.ID) })
	if _, err := r.st.DB().Exec(`DROP TRIGGER no_seen`); err != nil {
		t.Fatal(err)
	}
	if got := r.seen(w.ID); got >= ended {
		t.Fatalf("the failed writes changed last_seen_at to %d", got)
	}
	r.run()
	if got := r.seen(w.ID); got < ended {
		t.Fatalf("last_seen_at after the stamp = %d, want at least the end %d", got, ended)
	}
}

// A registration whose last_seen_at could not be written writes it again
// while the connection lasts, so that a Hub that stops without notice before
// its next stamp still knows the Worker was seen.
func TestAutoRemoveRetriesAFailedAdmissionStampWhileConnected(t *testing.T) {
	old := lastSeenRetry.Load()
	lastSeenRetry.Store(int64(20 * time.Millisecond))
	t.Cleanup(func() { lastSeenRetry.Store(old) })
	r := newAutoRig(t, nil)
	key, w := r.worker("pi")
	r.setSeen(w.ID, r.now.Add(-3*day))
	if _, err := r.st.DB().Exec(`CREATE TRIGGER no_seen BEFORE UPDATE OF last_seen_at ON workers BEGIN SELECT RAISE(ABORT, 'read-only'); END`); err != nil {
		t.Fatal(err)
	}
	r.admitted(key)
	eventually(t, "online", func() bool { return r.svc.Registry().IsOnline(w.ID) })
	connected := time.Now().UnixMilli()
	if _, err := r.st.DB().Exec(`DROP TRIGGER no_seen`); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the retried stamp", func() bool { return r.seen(w.ID) >= connected })
	if !r.svc.Registry().IsOnline(w.ID) {
		t.Fatal("the Worker went offline")
	}
}
