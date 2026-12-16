package server

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubstore"
)

// The Hub start moves last_seen_at over the time the Hub did not run before
// any Worker can connect, and worker_auto_remove_offline_days is live and
// takes only a whole number of days (epic E9).
func TestAutoRemoveModuleShiftsAtTheStartAndChecksTheSetting(t *testing.T) {
	ctx := context.Background()
	t.Setenv("MINION_ADMIN_USERNAME", "root")
	t.Setenv("MINION_ADMIN_PASSWORD", "autoremove-integration-pw-1")
	dir := hubstore.Dir(t)
	pre, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	key, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	down := time.Now().Add(-30 * 24 * time.Hour).UnixMilli() // killed 30 days ago, connected
	w := store.WorkerRow{ID: store.NewID(), Pub: key.Public(), Name: "pi", OwnerID: "u1", Kind: store.WorkerKindPrivate, CreatedAt: down}
	if err := pre.InsertWorker(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	if err := pre.StampAlive(ctx, []string{w.ID}, nil, down); err != nil {
		t.Fatal(err)
	}
	_ = pre.Close()

	r := NewRegistry()
	for _, err := range []error{
		registerCore(r),
		registerStore(r),
		r.Register(settingsModuleName, settingsModuleOrder, initSettingsModule,
			DeclaresService[*SettingsService](), DeclaresService[config.PanelSource]()),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	registerAuditModule(r)
	registerAuthz(r)
	registerAuth(r)
	registerHubIDModule(r)
	registerWorkersModule(r)
	registerAPI(r, ops.Default)
	registerAPIKeyModule(r)
	registerWorkersRemoveModule(r)
	var (
		st       *store.Store
		settings *SettingsService
	)
	if err := r.Register("grab", workersRemoveModuleOrder+1, func(_ context.Context, env *Env) error {
		var err error
		if st, err = Require[*store.Store](env); err != nil {
			return err
		}
		settings, err = Require[*SettingsService](env)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	before := time.Now().UnixMilli()
	hub := startHub(t, &Config{DataDir: dir}, r)
	after := time.Now().UnixMilli()

	var seen int64
	if err := st.DB().QueryRowContext(ctx, `SELECT last_seen_at FROM workers WHERE id = ?`, w.ID).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	if seen < before || seen > after {
		t.Errorf("last_seen_at after the start = %d, want the start (%d to %d)", seen, before, after)
	}
	var alive string
	if err := st.DB().QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, store.LastAliveAtKey).Scan(&alive); err != nil {
		t.Fatal(err)
	}
	if n, err := strconv.ParseInt(alive, 10, 64); err != nil || n < before || n > after {
		t.Errorf("last_alive_at after the start = %q, %v", alive, err)
	}

	if !IsLiveSetting(config.KeyWorkerAutoRemoveOfflineDays) {
		t.Error("the setting is not live")
	}
	for _, v := range []string{"7d", "-1", "1.5"} {
		if _, err := settings.Set(ctx, admin, setArgs(config.KeyWorkerAutoRemoveOfflineDays, v)); !errors.Is(err, ops.ErrInvalidArgument) {
			t.Errorf("%q: err = %v, want invalid_argument", v, err)
		}
	}
	res, err := settings.Set(ctx, admin, setArgs(config.KeyWorkerAutoRemoveOfflineDays, "30"))
	if err != nil || len(res.Warnings) != 0 {
		t.Fatalf("set 30 = %+v, %v", res, err)
	}

	// A clean stop records that the Hub ran until then, so that the next
	// start does not take that time for time the Hub did not run.
	time.Sleep(20 * time.Millisecond)
	stopping := time.Now().UnixMilli()
	hub.stop(t)
	post, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = post.Close() }()
	if err := post.DB().QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, store.LastAliveAtKey).Scan(&alive); err != nil {
		t.Fatal(err)
	}
	if n, err := strconv.ParseInt(alive, 10, 64); err != nil || n < stopping {
		t.Errorf("last_alive_at after a clean stop = %q, %v; want at least %d", alive, err, stopping)
	}
	var clean string
	if err := post.DB().QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, store.CleanStopAtKey).Scan(&clean); err != nil || clean != alive {
		t.Errorf("clean_stop_at after a clean stop = %q, %v; want last_alive_at %q", clean, err, alive)
	}
}

// blockedHandler is a log sink that stalls until release is closed.
type blockedHandler struct{ release chan struct{} }

func (h blockedHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h blockedHandler) Handle(context.Context, slog.Record) error {
	<-h.release
	return nil
}
func (h blockedHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h blockedHandler) WithGroup(string) slog.Handler      { return h }

// e9 followups-2 #13: a failed final stamp at the Hub stop is logged best
// effort; a stalled log sink does not hold up the stop.
func TestFinalStampFailureDoesNotWaitForAStalledLogSink(t *testing.T) {
	h := blockedHandler{release: make(chan struct{})}
	defer close(h.release)
	done := make(chan struct{})
	go func() {
		defer close(done)
		finalStamp(context.Background(), func(context.Context) error { return errors.New("database is locked") }, slog.New(h))
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stop waited for the stalled log sink")
	}
}
