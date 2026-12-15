package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/updates"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// releaseHost is a fake release list with the verified APK metadata of
// each tag, behind a real updates.AndroidCatalog.
type releaseHost struct {
	rels     []version.Release
	meta     map[string]version.AndroidMeta
	bad      map[string]bool
	settings map[string]string
}

func (h *releaseHost) add(tag, build, protoMin string) {
	v, apkOnly, err := version.ParseReleaseTag(tag)
	if err != nil {
		panic(err)
	}
	b, _ := version.ParseVersion(build)
	code, _ := version.APKVersionCode(b)
	lo, _ := version.ParseProtoVersion(protoMin)
	if h.meta == nil {
		h.meta = map[string]version.AndroidMeta{}
	}
	h.rels = append(h.rels, version.Release{Tag: tag, Assets: []version.Asset{{Name: version.APKAssetName(v)}}})
	h.meta[tag] = version.AndroidMeta{Tag: tag, Build: b, VersionCode: code, Carried: b.Compare(v) != 0, APKOnly: apkOnly,
		SHA256: "sha-" + build, Range: version.ProtoRange{Min: lo, Max: lo}}
}

func (h *releaseHost) catalog(hub string) *updates.AndroidCatalog {
	return &updates.AndroidCatalog{
		List: func(context.Context) ([]version.Release, error) { return h.rels, nil },
		Verify: func(_ context.Context, _ []version.Release, tag string) (version.AndroidMeta, error) {
			if h.bad[tag] {
				return version.AndroidMeta{}, errors.New("release manifest: malformed")
			}
			return h.meta[tag], nil
		},
		Setting:  func(k string) (string, error) { return h.settings[k], nil },
		Current:  hub,
		Embedded: func() string { return hub },
		HubRange: updates.HubProtoRange(),
	}
}

// attemptStore is the android_update_attempt table in memory; it survives
// a "restart" (a new appAutoUpdater on the same store).
type attemptStore map[string]store.AndroidUpdateAttempt

func (s attemptStore) list(context.Context) (map[string]store.AndroidUpdateAttempt, error) {
	out := map[string]store.AndroidUpdateAttempt{}
	for k, v := range s {
		out[k] = v
	}
	return out, nil
}

func (s attemptStore) put(_ context.Context, a store.AndroidUpdateAttempt) error {
	s[a.WorkerID] = a
	return nil
}

// appFixture drives the automatic updater with a fake Worker that answers
// worker_update and worker_update_status.
type appFixture struct {
	now     time.Time
	online  []workers.Online
	pols    map[string]autoPolicy
	cat     *updates.AndroidCatalog
	db      attemptStore
	calls   []workers.CallRequest
	events  []audit.Event
	status  ops.WorkerUpdateStatus
	sendErr error
	result  ops.WorkerUpdateResult
}

// updater is a fresh automatic updater on the same store: every call is a
// Hub restart.
func (f *appFixture) updater() *appAutoUpdater {
	return &appAutoUpdater{
		policies: func(context.Context) (map[string]autoPolicy, error) { return f.pols, nil },
		online:   func() []workers.Online { return f.online },
		resolve:  f.cat.Target,
		attempts: f.db.list,
		put:      f.db.put,
		log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		now:      func() time.Time { return f.now },
		audit:    func(_ context.Context, ev audit.Event) { f.events = append(f.events, ev) },
		call: func(_ context.Context, req workers.CallRequest) (any, error) {
			f.calls = append(f.calls, req)
			if req.Op == ops.OpWorkerUpdateStatus {
				return f.status, nil
			}
			if f.sendErr != nil {
				return nil, f.sendErr
			}
			return f.result, nil
		},
	}
}

func (f *appFixture) sends() []string {
	var out []string
	for _, c := range f.calls {
		if c.Op == ops.OpWorkerUpdate {
			out = append(out, c.WorkerID+"="+c.Args.(ops.WorkerUpdateArgs).Version)
		}
	}
	return out
}

func androidOnline(id, build string, connected time.Time, features ...string) workers.Online {
	return workers.Online{WorkerID: id, Features: features, ConnectedAt: connected,
		Facts: transport.WorkerFacts{OS: "android", Build: build}}
}

func newAppFixture(h *releaseHost) *appFixture {
	now := time.Unix(1_800_000_000, 0)
	h.settings = map[string]string{config.KeyUpdateCheck: "on", config.KeyUpdateChannel: config.UpdateChannelMinor}
	f := &appFixture{now: now, db: attemptStore{}, cat: h.catalog("v0.35.0"),
		pols:   map[string]autoPolicy{"tablet": {Actor: "admin-1"}, "linux": {Actor: "admin-1"}},
		result: ops.WorkerUpdateResult{Accepted: true},
		status: ops.WorkerUpdateStatus{State: ops.UpdateStateIdle},
	}
	f.online = []workers.Online{
		androidOnline("tablet", "v0.35.0", now.Add(-time.Hour), proto.FeatureSelfUpdate),
		androidOnline("manual", "v0.35.0", now.Add(-time.Hour), proto.FeatureSelfUpdate),
		{WorkerID: "linux", Features: []string{proto.FeatureSelfUpdate}, Facts: transport.WorkerFacts{OS: "linux", Build: "v0.34.0"}},
	}
	f.cat.Refresh(context.Background(), false)
	return f
}

// An older Hub (Hub and Worker v0.35.0, image without a newer APK) sends a
// published Android v0.35.1 once, with the rights of the administrator who
// chose auto, only to the Android Worker set to auto: never to the Linux
// Worker or the manual one. Success is recorded only after the Worker
// reconnects running v0.35.1.
func TestAppAutoUpdaterOlderHubSendsTheNewerAndroidBuild(t *testing.T) {
	h := &releaseHost{}
	h.add("v0.35.0", "v0.35.0", "3.0")
	h.add("v0.35.1", "v0.35.1", "3.0")
	f := newAppFixture(h)
	ctx := context.Background()
	f.updater().tick(ctx)
	if got := f.sends(); len(got) != 1 || got[0] != "tablet=v0.35.1" {
		t.Fatalf("sends = %v", got)
	}
	// The same target as the pages and the Update button.
	if got := f.cat.Target("v0.35.0"); got.Tag != "v0.35.1" {
		t.Fatalf("catalog target = %+v", got)
	}
	for _, c := range f.calls {
		if c.Principal.UserID != "admin-1" || c.WorkerID != "tablet" {
			t.Fatalf("call = %+v", c)
		}
	}
	if len(f.events) != 1 || f.events[0].Detail != "auto=true state=started to=v0.35.1" {
		t.Fatalf("events = %+v", f.events)
	}
	if got := f.db["tablet"]; got.State != store.AndroidAttemptSent || got.Build != "v0.35.1" || got.Tries != 1 {
		t.Fatalf("attempt = %+v", got)
	}
	// Waiting for an idle device: followed, not sent again, also after a
	// restart of the Hub.
	f.status = ops.WorkerUpdateStatus{State: ops.UpdateStateWaitingIdle, To: "v0.35.1"}
	f.calls = nil
	f.now = f.now.Add(3 * time.Hour)
	f.updater().tick(ctx)
	if got := f.sends(); len(got) != 0 {
		t.Fatalf("resent while waiting: %v", got)
	}
	// The Worker reports v0.35.1 on its old connection: not yet a success.
	f.online[0].Facts.Build = "v0.35.1"
	f.updater().tick(ctx)
	if f.db["tablet"].State != store.AndroidAttemptSent {
		t.Fatalf("success without a reconnect: %+v", f.db["tablet"])
	}
	// It reconnects running v0.35.1: success, recorded once.
	f.online[0].ConnectedAt = f.now
	f.events = nil
	f.updater().tick(ctx)
	f.updater().tick(ctx)
	if f.db["tablet"].State != store.AndroidAttemptSucceeded || len(f.events) != 1 || f.events[0].Detail != "auto=true state=installed to=v0.35.1" {
		t.Fatalf("after reconnect: %+v %+v", f.db["tablet"], f.events)
	}
}

// A later carrying release (v0.35.2 holding the v0.35.1 APK) is not sent to
// a Worker on v0.35.1; an APK-only v0.35.3 is, by its exact tag; a newer
// incompatible build and malformed metadata are never sent.
func TestAppAutoUpdaterCarriedAPKOnlyIncompatibleMalformed(t *testing.T) {
	h := &releaseHost{bad: map[string]bool{"v0.35.5": true}}
	h.add("v0.35.1", "v0.35.1", "3.0")
	h.add("v0.35.2", "v0.35.1", "3.0")
	f := newAppFixture(h)
	f.online[0].Facts.Build = "v0.35.1"
	ctx := context.Background()
	f.updater().tick(ctx)
	if got := f.sends(); len(got) != 0 {
		t.Fatalf("carried bytes sent again: %v", got)
	}
	h.add("android-v0.35.3", "v0.35.3", "3.0")
	h.add("v0.35.5", "v0.35.5", "3.0")
	h.add("v0.35.6", "v0.35.6", "99.0")
	f.cat.Refresh(ctx, false)
	f.updater().tick(ctx)
	if got := f.sends(); len(got) != 1 || got[0] != "tablet=android-v0.35.3" {
		t.Fatalf("sends = %v", got)
	}
	if got := f.cat.Target("v0.35.3"); got.Tag != "" || !strings.Contains(got.Reason, "update the Hub first") {
		t.Fatalf("incompatible = %+v", got)
	}
}

// Discovery off sends nothing automatically but keeps an explicit exact
// update; a changed channel resolves in the new channel at the next tick.
func TestAppAutoUpdaterDiscoveryOffAndChannel(t *testing.T) {
	h := &releaseHost{}
	h.add("v0.35.1", "v0.35.1", "3.0")
	h.add("v0.36.0", "v0.36.0", "3.0")
	f := newAppFixture(h)
	ctx := context.Background()
	h.settings[config.KeyUpdateCheck] = "off"
	f.cat.Refresh(ctx, false)
	f.cat.Embedded = func() string { return "v0.35.1" }
	f.updater().tick(ctx)
	if got := f.sends(); len(got) != 0 {
		t.Fatalf("discovery off sent %v", got)
	}
	if got := f.cat.Target("v0.35.0"); got.Verified || got.Tag != "v0.35.1" {
		t.Fatalf("discovery off must keep an explicit exact update: %+v", got)
	}
	h.settings[config.KeyUpdateCheck] = "on"
	h.settings[config.KeyUpdateChannel] = config.UpdateChannelMajor
	f.cat.Refresh(ctx, false)
	f.updater().tick(ctx)
	if got := f.sends(); len(got) != 1 || got[0] != "tablet=v0.36.0" {
		t.Fatalf("major channel sends = %v", got)
	}
}

// A transient failure is retried by the Hub after 1 h, 6 h and 24 h, across
// Hub restarts; offline time defers a due retry; after the third retry the
// attempt is exhausted and nothing more is sent; a new target starts anew.
func TestAppAutoUpdaterRetriesTransientFailures(t *testing.T) {
	h := &releaseHost{}
	h.add("v0.35.1", "v0.35.1", "3.0")
	f := newAppFixture(h)
	ctx := context.Background()
	fail := func() {
		f.status = ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.35.1", Error: "downloading: network is unreachable"}
	}
	f.updater().tick(ctx) // send 1
	fail()
	f.updater().tick(ctx) // failure seen
	a := f.db["tablet"]
	if a.State != store.AndroidAttemptRetry || !a.NextAt.Equal(f.now.Add(time.Hour)) {
		t.Fatalf("after the first failure: %+v", a)
	}
	for i, wait := range []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour} {
		if got := f.db["tablet"].NextAt; !got.Equal(f.now.Add(wait)) {
			t.Fatalf("retry %d due %v, want %v", i+1, got, f.now.Add(wait))
		}
		f.now = f.now.Add(wait - time.Minute)
		n := len(f.sends())
		f.updater().tick(ctx)
		if len(f.sends()) != n {
			t.Fatalf("retry %d sent early", i+1)
		}
		f.now = f.now.Add(time.Minute)
		// Offline when due: nothing is sent; back online: sent.
		saved := f.online
		f.online = nil
		f.updater().tick(ctx)
		f.online = saved
		if len(f.sends()) != n {
			t.Fatalf("retry %d sent to an offline Worker", i+1)
		}
		f.status = ops.WorkerUpdateStatus{State: ops.UpdateStateIdle}
		f.updater().tick(ctx)
		if len(f.sends()) != n+1 {
			t.Fatalf("retry %d not sent: %v", i+1, f.sends())
		}
		fail()
		f.updater().tick(ctx)
	}
	if a := f.db["tablet"]; a.State != store.AndroidAttemptExhausted || a.Tries != 4 {
		t.Fatalf("after three retries: %+v", a)
	}
	n := len(f.sends())
	f.now = f.now.Add(48 * time.Hour)
	f.updater().tick(ctx)
	if len(f.sends()) != n {
		t.Fatal("an exhausted attempt was sent again")
	}
	h.add("v0.35.2", "v0.35.2", "3.0")
	f.cat.Refresh(ctx, false)
	f.status = ops.WorkerUpdateStatus{State: ops.UpdateStateIdle}
	f.updater().tick(ctx)
	if got := f.sends(); got[len(got)-1] != "tablet=v0.35.2" || f.db["tablet"].Tries != 1 {
		t.Fatalf("new target: %v %+v", got, f.db["tablet"])
	}
}

// A decline, a bad signature, a rollback, a prompt on the device, an active
// install and a removed administrator never start a duplicate.
func TestAppAutoUpdaterNeverDuplicates(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		before, after ops.WorkerUpdateStatus
		sendErr       error
		want          string
	}{
		"declined": {after: ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.35.1", Error: "the app did not install the update (declined)"},
			want: store.AndroidAttemptBlocked},
		"bad signature": {after: ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.35.1", Error: "checksums.txt: signature verification failed"},
			want: store.AndroidAttemptBlocked},
		"rolled back": {after: ops.WorkerUpdateStatus{State: ops.UpdateStateRolledBack, From: "v0.35.1", Error: "did not start"},
			want: store.AndroidAttemptBlocked},
		"prompt": {after: ops.WorkerUpdateStatus{State: ops.UpdateStateNeedsConfirmation, To: "v0.35.1"}, want: store.AndroidAttemptSent},
		"active explicit update": {before: ops.WorkerUpdateStatus{State: ops.UpdateStateInstalling, To: "v0.35.1"},
			after: ops.WorkerUpdateStatus{State: ops.UpdateStateInstalling, To: "v0.35.1"}, want: store.AndroidAttemptSent},
		"admin removed": {sendErr: proto.NewError(proto.CodeForbidden, "not an administrator"), want: store.AndroidAttemptBlocked},
	} {
		t.Run(name, func(t *testing.T) {
			h := &releaseHost{}
			h.add("v0.35.1", "v0.35.1", "3.0")
			f := newAppFixture(h)
			if tc.before.State != "" {
				f.status = tc.before
			}
			f.sendErr = tc.sendErr
			f.updater().tick(ctx)
			if tc.after.State != "" {
				f.status = tc.after
			}
			for range 5 {
				f.now = f.now.Add(30 * time.Hour)
				f.updater().tick(ctx)
			}
			sent := len(f.sends())
			if (tc.before.State != "" && sent != 0) || sent > 1 || f.db["tablet"].State != tc.want {
				t.Fatalf("sends %v, attempt %+v", f.sends(), f.db["tablet"])
			}
		})
	}
}
