package server

import (
	"context"
	"errors"
	"fmt"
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

// attemptStore is the android_update_attempt table in memory, with the
// generation check of the real store; it survives a "restart" (a new
// appAutoUpdater on the same store).
type attemptStore struct {
	rows    map[string]store.AndroidUpdateAttempt
	failPut bool
}

func (s *attemptStore) list(context.Context) (map[string]store.AndroidUpdateAttempt, error) {
	out := map[string]store.AndroidUpdateAttempt{}
	for k, v := range s.rows {
		out[k] = v
	}
	return out, nil
}

func (s *attemptStore) put(_ context.Context, a store.AndroidUpdateAttempt) (store.AndroidUpdateAttempt, error) {
	if s.failPut {
		return a, errors.New("disk full")
	}
	if s.rows[a.WorkerID].Generation != a.Generation {
		return a, store.ErrAttemptChanged
	}
	a.Generation++
	s.rows[a.WorkerID] = a
	return a, nil
}

// appFixture drives the automatic updater with a fake Worker that answers
// worker_update and worker_update_status.
type appFixture struct {
	now     time.Time
	online  []workers.Online
	pols    map[string]autoPolicy
	polsFn  func() map[string]autoPolicy
	cat     *updates.AndroidCatalog
	db      *attemptStore
	calls   []workers.CallRequest
	events  []audit.Event
	status  ops.WorkerUpdateStatus
	sendErr error
	onSend  func()
	result  ops.WorkerUpdateResult
	ids     int
}

// updater is a fresh automatic updater on the same store: every call is a
// Hub restart.
func (f *appFixture) updater() *appAutoUpdater {
	return &appAutoUpdater{
		policies: func(context.Context) (map[string]autoPolicy, error) {
			if f.polsFn != nil {
				return f.polsFn(), nil
			}
			return f.pols, nil
		},
		online:   func() []workers.Online { return f.online },
		resolve:  f.cat.TargetFor,
		attempts: f.db.list,
		put:      f.db.put,
		newID:    func() string { f.ids++; return fmt.Sprintf("req-%d", f.ids) },
		log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		now:      func() time.Time { return f.now },
		audit:    func(_ context.Context, ev audit.Event) { f.events = append(f.events, ev) },
		call: func(_ context.Context, req workers.CallRequest) (any, error) {
			f.calls = append(f.calls, req)
			if req.Op == ops.OpWorkerUpdateStatus {
				return f.status, nil
			}
			if f.onSend != nil {
				f.onSend()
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
			a := c.Args.(ops.WorkerUpdateArgs)
			s := c.WorkerID + "=" + a.Version
			if a.Build != "" {
				s += "/" + a.Build
			}
			out = append(out, s)
		}
	}
	return out
}

func (f *appFixture) att() store.AndroidUpdateAttempt { return f.db.rows["tablet"] }

func androidOnline(id, build string, connected time.Time, features ...string) workers.Online {
	return workers.Online{WorkerID: id, Features: features, ConnectedAt: connected,
		Facts: transport.WorkerFacts{OS: "android", Build: build}}
}

func newAppFixture(h *releaseHost) *appFixture {
	now := time.Unix(1_800_000_000, 0)
	h.settings = map[string]string{config.KeyUpdateCheck: "on", config.KeyUpdateChannel: config.UpdateChannelMinor}
	f := &appFixture{now: now, db: &attemptStore{rows: map[string]store.AndroidUpdateAttempt{}}, cat: h.catalog("v0.35.0"),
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

func oneRelease() *releaseHost {
	h := &releaseHost{}
	h.add("v0.35.1", "v0.35.1", "3.0")
	return h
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
	if got := f.att(); got.State != store.AndroidAttemptSent || got.Build != "v0.35.1" || got.Tries != 1 || got.RequestID != "req-1" {
		t.Fatalf("attempt = %+v", got)
	}
	f.status = ops.WorkerUpdateStatus{State: ops.UpdateStateWaitingIdle, To: "v0.35.1"}
	f.calls = nil
	f.now = f.now.Add(30 * time.Hour)
	f.updater().tick(ctx)
	if got := f.sends(); len(got) != 0 {
		t.Fatalf("resent while waiting: %v", got)
	}
	f.online[0].Facts.Build = "v0.35.1"
	f.updater().tick(ctx)
	if f.att().State != store.AndroidAttemptSent {
		t.Fatalf("success without a reconnect: %+v", f.att())
	}
	f.online[0].ConnectedAt = f.now
	f.events = nil
	f.updater().tick(ctx)
	f.updater().tick(ctx)
	if f.att().State != store.AndroidAttemptSucceeded || len(f.events) != 1 || f.events[0].Detail != "auto=true state=installed to=v0.35.1" {
		t.Fatalf("after reconnect: %+v %+v", f.att(), f.events)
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

// D1: a carried-only APK goes to a Worker that announces
// self.update.component.v1, with the component build as Build; a legacy
// Worker gets nothing.
func TestAppAutoUpdaterCarriedOnlyByCapability(t *testing.T) {
	h := &releaseHost{}
	h.add("v0.35.2", "v0.35.1", "3.0")
	f := newAppFixture(h)
	f.pols["capable"] = autoPolicy{Actor: "admin-1"}
	f.online = append(f.online, androidOnline("capable", "v0.35.0", f.now.Add(-time.Hour), proto.FeatureSelfUpdate, proto.FeatureSelfUpdateComponent))
	f.updater().tick(context.Background())
	if got := f.sends(); len(got) != 1 || got[0] != "capable=v0.35.2/v0.35.1" {
		t.Fatalf("sends = %v", got)
	}
	if got := f.db.rows["capable"]; got.Build != "v0.35.1" || got.Tag != "v0.35.2" {
		t.Fatalf("attempt = %+v", got)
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

// A typed passing failure before delivery (the Hub's rate limit) is retried
// after 1 h, 6 h and 24 h, across Hub restarts; an offline Worker defers a
// due retry without using it; after the third retry the attempt is
// exhausted; a new target starts anew.
func TestAppAutoUpdaterRetriesTypedTransientFailures(t *testing.T) {
	h := oneRelease()
	f := newAppFixture(h)
	ctx := context.Background()
	f.sendErr = proto.NewError(proto.CodeRateLimited, "too many requests")
	f.updater().tick(ctx) // send 1, not delivered
	a := f.att()
	if a.State != store.AndroidAttemptRetry || a.Tries != 1 || !a.NextAt.Equal(f.now.Add(time.Hour)) {
		t.Fatalf("after the first failure: %+v", a)
	}
	for i, wait := range []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour} {
		if got := f.att().NextAt; !got.Equal(f.now.Add(wait)) {
			t.Fatalf("retry %d due %v, want %v", i+1, got, f.now.Add(wait))
		}
		f.now = f.now.Add(wait - time.Minute)
		n := len(f.sends())
		f.updater().tick(ctx)
		if len(f.sends()) != n {
			t.Fatalf("retry %d sent early", i+1)
		}
		f.now = f.now.Add(time.Minute)
		// Gone offline at the last moment: the send is deferred, the retry
		// is not used up.
		f.sendErr = proto.NewError(proto.CodeWorkerOffline, "this Worker is not connected")
		f.updater().tick(ctx)
		if got := f.att(); got.Tries != i+1 || got.State != store.AndroidAttemptRetry {
			t.Fatalf("offline used a retry: %+v", got)
		}
		f.sendErr = proto.NewError(proto.CodeRateLimited, "too many requests")
		f.updater().tick(ctx)
		if len(f.sends()) != n+2 || f.att().Tries != i+2 {
			t.Fatalf("retry %d: sends %v attempt %+v", i+1, f.sends(), f.att())
		}
	}
	if a := f.att(); a.State != store.AndroidAttemptExhausted || a.Tries != 4 {
		t.Fatalf("after three retries: %+v", a)
	}
	n := len(f.sends())
	f.now = f.now.Add(48 * time.Hour)
	f.updater().tick(ctx)
	if len(f.sends()) != n {
		t.Fatal("an exhausted attempt was sent again")
	}
	f.sendErr = nil
	h.add("v0.35.2", "v0.35.2", "3.0")
	f.cat.Refresh(ctx, false)
	f.updater().tick(ctx)
	if got := f.sends(); got[len(got)-1] != "tablet=v0.35.2" || f.att().Tries != 1 {
		t.Fatalf("new target: %v %+v", got, f.att())
	}
}

// Every outcome that is not a typed passing failure is shown and waits for
// an explicit Update: a Worker's download error (even an HTTP 503 of
// checksums.txt), a decline, a bad signature, an unsupported or invalid
// send; a rollback, a removed administrator are blocked. Prompts and
// active installs are followed. None of them is ever sent twice.
func TestAppAutoUpdaterNeverRetriesUnclassified(t *testing.T) {
	ctx := context.Background()
	failed := func(msg string) ops.WorkerUpdateStatus {
		return ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.35.1", Error: msg}
	}
	for name, tc := range map[string]struct {
		before, after ops.WorkerUpdateStatus
		sendErr       error
		want          string
	}{
		"download 503":     {after: failed("downloading checksums.txt: HTTP 503 from the release host"), want: store.AndroidAttemptAttention},
		"network":          {after: failed("downloading: network is unreachable"), want: store.AndroidAttemptAttention},
		"declined":         {after: failed("the app did not install the update (declined)"), want: store.AndroidAttemptAttention},
		"bad signature":    {after: failed("checksums.txt: signature verification failed"), want: store.AndroidAttemptAttention},
		"rolled back":      {after: ops.WorkerUpdateStatus{State: ops.UpdateStateRolledBack, From: "v0.35.1", Error: "did not start"}, want: store.AndroidAttemptBlocked},
		"prompt":           {after: ops.WorkerUpdateStatus{State: ops.UpdateStateNeedsConfirmation, To: "v0.35.1"}, want: store.AndroidAttemptSent},
		"active explicit":  {before: ops.WorkerUpdateStatus{State: ops.UpdateStateInstalling, To: "v0.35.1"}, after: ops.WorkerUpdateStatus{State: ops.UpdateStateInstalling, To: "v0.35.1"}, want: store.AndroidAttemptSent},
		"admin removed":    {sendErr: proto.NewError(proto.CodeForbidden, "not an administrator"), want: store.AndroidAttemptBlocked},
		"unsupported op":   {sendErr: proto.NewError(proto.CodeUnsupportedOp, "unknown op"), want: store.AndroidAttemptAttention},
		"invalid argument": {sendErr: proto.NewError(proto.CodeInvalidArgument, "version"), want: store.AndroidAttemptAttention},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAppFixture(oneRelease())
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
			if (tc.before.State != "" && sent != 0) || sent > 1 || f.att().State != tc.want {
				t.Fatalf("sends %v, attempt %+v", f.sends(), f.att())
			}
		})
	}
}

// A send whose delivery is unknown is reconciled with the Worker's job:
// a later decline is shown, not followed by a retry; a Worker that restarted
// during the prompt and reports idle is shown, never resent.
func TestAppAutoUpdaterReconcilesUnknownDelivery(t *testing.T) {
	ctx := context.Background()
	f := newAppFixture(oneRelease())
	f.sendErr = &workers.OutcomeUnknownError{Err: proto.NewError(proto.CodeConnectionLost, "the connection was lost")}
	f.updater().tick(ctx)
	if f.att().State != store.AndroidAttemptUnknown {
		t.Fatalf("attempt = %+v", f.att())
	}
	f.sendErr = nil
	f.status = ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.35.1", Error: "the app did not install the update (declined)"}
	for range 4 {
		f.now = f.now.Add(25 * time.Hour)
		f.updater().tick(ctx)
	}
	if got := f.sends(); len(got) != 1 || f.att().State != store.AndroidAttemptAttention {
		t.Fatalf("after a decline: %v %+v", got, f.att())
	}

	g := newAppFixture(oneRelease())
	g.updater().tick(ctx)
	g.status = ops.WorkerUpdateStatus{State: ops.UpdateStateNeedsConfirmation, To: "v0.35.1"}
	g.updater().tick(ctx)
	g.status = ops.WorkerUpdateStatus{State: ops.UpdateStateIdle} // the Worker restarted
	for range 4 {
		g.now = g.now.Add(25 * time.Hour)
		g.updater().tick(ctx)
	}
	if got := g.sends(); len(got) != 1 || g.att().State != store.AndroidAttemptAttention {
		t.Fatalf("after a restart during the prompt: %v %+v", got, g.att())
	}
}

// The send is reserved in the store before the Worker is called: a failed
// write sends nothing; a crash after the call (the row stays reserved) is
// reconciled, never resent; a write that lost to an explicit Update is
// dropped.
func TestAppAutoUpdaterReservesBeforeSending(t *testing.T) {
	ctx := context.Background()
	f := newAppFixture(oneRelease())
	f.db.failPut = true
	f.updater().tick(ctx)
	if got := f.sends(); len(got) != 0 {
		t.Fatalf("sent without a reservation: %v", got)
	}
	f.db.failPut = false
	// The Hub crashes right after the call: the result write fails.
	f.onSend = func() { f.db.failPut = true }
	f.updater().tick(ctx)
	f.onSend, f.db.failPut = nil, false
	if got := f.att(); got.State != store.AndroidAttemptReserved || got.Tries != 1 {
		t.Fatalf("reservation = %+v", got)
	}
	f.status = ops.WorkerUpdateStatus{State: ops.UpdateStateDownloading, To: "v0.35.1"}
	f.updater().tick(ctx)
	if got := f.sends(); len(got) != 1 || f.att().State != store.AndroidAttemptSent {
		t.Fatalf("after the restart: %v %+v", got, f.att())
	}

	// An explicit Update removes the row while the send runs: the late
	// write does not bring the old attempt back.
	g := newAppFixture(oneRelease())
	g.onSend = func() { delete(g.db.rows, "tablet") }
	g.updater().tick(ctx)
	if _, ok := g.db.rows["tablet"]; ok {
		t.Fatalf("a stale write replaced the explicit attempt: %+v", g.db.rows["tablet"])
	}
}

// The policy, the actor and the target are checked again right before the
// send: a Worker switched to Manual while the tick ran is not updated.
func TestAppAutoUpdaterRechecksPolicyBeforeDispatch(t *testing.T) {
	f := newAppFixture(oneRelease())
	calls := 0
	f.polsFn = func() map[string]autoPolicy {
		calls++
		if calls == 1 {
			return map[string]autoPolicy{"tablet": {Actor: "admin-1"}}
		}
		return map[string]autoPolicy{}
	}
	f.updater().tick(context.Background())
	if got := f.sends(); len(got) != 0 || calls < 2 {
		t.Fatalf("sent after the policy changed: %v (policy reads %d)", got, calls)
	}
	// A new actor is used at once.
	f.polsFn = func() map[string]autoPolicy { return map[string]autoPolicy{"tablet": {Actor: "admin-2"}} }
	f.updater().tick(context.Background())
	sends := 0
	for _, c := range f.calls {
		if c.Op == ops.OpWorkerUpdate {
			sends++
			if c.Principal.UserID != "admin-2" {
				t.Fatalf("send with %q", c.Principal.UserID)
			}
		}
	}
	if sends != 1 {
		t.Fatalf("sends = %d", sends)
	}
}

// C4: the Worker's typed reason decides. download_unavailable (the release
// could not be fetched for a passing reason) is retried after 1 h, also when
// the Worker answered the send with an early refusal; incompatible blocks;
// declined_on_device and an unknown abort wait for an explicit Update; a
// result of another job is not taken for this attempt.
func TestAppAutoUpdaterTypedReasonCodes(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		code  string
		early bool
		want  string
	}{
		"download unavailable":       {code: ops.UpdateReasonDownloadUnavailable, want: store.AndroidAttemptRetry},
		"download unavailable early": {code: ops.UpdateReasonDownloadUnavailable, early: true, want: store.AndroidAttemptRetry},
		"incompatible":               {code: "incompatible", want: store.AndroidAttemptBlocked},
		"declined":                   {code: "declined_on_device", want: store.AndroidAttemptAttention},
		"aborted unknown":            {code: "aborted_unknown", want: store.AndroidAttemptAttention},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAppFixture(oneRelease())
			failed := ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.35.1", Error: "x", ReasonCode: tc.code}
			if tc.early {
				f.result = ops.WorkerUpdateResult{Reason: "downloading checksums.txt: HTTP 503 from the release host"}
				f.onSend = func() { f.status = failed }
			}
			f.updater().tick(ctx)
			f.status = failed
			f.updater().tick(ctx)
			got := f.att()
			if got.State != tc.want {
				t.Fatalf("attempt = %+v", got)
			}
			if tc.want == store.AndroidAttemptRetry && !got.NextAt.Equal(f.now.Add(time.Hour)) {
				t.Fatalf("next = %v", got.NextAt)
			}
		})
	}

	// The job of this attempt is known: another job's failure is not ours.
	f := newAppFixture(oneRelease())
	f.updater().tick(ctx)
	f.status = ops.WorkerUpdateStatus{State: ops.UpdateStateInstalling, To: "v0.35.1", Attempt: &ops.AndroidUpdateAttempt{ID: "job-1"}}
	f.updater().tick(ctx)
	if f.att().JobID != "job-1" {
		t.Fatalf("job id = %+v", f.att())
	}
	f.status = ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.35.1", ReasonCode: "incompatible", Attempt: &ops.AndroidUpdateAttempt{ID: "job-0"}}
	f.updater().tick(ctx)
	if got := f.att(); got.State == store.AndroidAttemptBlocked {
		t.Fatalf("another job's outcome was taken: %+v", got)
	}
}

// Gate B #8/#9: a Worker-reported download_unavailable is acted on once.
// At each retry deadline (1 h, 6 h, 24 h, across Hub restarts) the update is
// really sent again, with the attempt id, until the attempt is exhausted.
func TestAppAutoUpdaterTypedRetryDispatchesAtEachDeadline(t *testing.T) {
	ctx := context.Background()
	f := newAppFixture(oneRelease())
	sends := 0
	f.onSend = func() {
		sends++
		at := ops.Timestamp(f.now)
		// The Worker accepts, then reports the passing failure of this job.
		f.status = ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.35.1", At: &at,
			ReasonCode: ops.UpdateReasonDownloadUnavailable, AttemptID: f.att().RequestID}
	}
	f.updater().tick(ctx) // send 1
	for i, wait := range []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour} {
		f.updater().tick(ctx) // the failure is seen: retry scheduled
		a := f.att()
		if a.State != store.AndroidAttemptRetry || !a.NextAt.Equal(f.now.Add(wait)) {
			t.Fatalf("after send %d: %+v", i+1, a)
		}
		// Before the deadline the same result is not acted on again.
		f.now = f.now.Add(wait - time.Minute)
		f.updater().tick(ctx)
		if got := f.att(); got.State != store.AndroidAttemptRetry || !got.NextAt.Equal(a.NextAt) || sends != i+1 {
			t.Fatalf("rescheduled before the deadline: %+v (sends %d)", got, sends)
		}
		f.now = f.now.Add(time.Minute)
		f.updater().tick(ctx) // deadline: dispatched again
		if sends != i+2 {
			t.Fatalf("retry %d was not sent (sends %d, attempt %+v)", i+1, sends, f.att())
		}
	}
	f.updater().tick(ctx)
	if a := f.att(); a.State != store.AndroidAttemptExhausted || a.Tries != 4 {
		t.Fatalf("after the third retry: %+v", a)
	}
	for _, c := range f.calls {
		if c.Op == ops.OpWorkerUpdate && c.Args.(ops.WorkerUpdateArgs).AttemptID == "" {
			t.Fatalf("a send without the attempt id: %+v", c.Args)
		}
	}
}

// Gate B #9: a failure the Worker reports for another attempt id is never
// taken for this attempt.
func TestAppAutoUpdaterAttemptIDAttribution(t *testing.T) {
	ctx := context.Background()
	f := newAppFixture(oneRelease())
	f.result = ops.WorkerUpdateResult{Accepted: true, AttemptID: "req-1"}
	f.updater().tick(ctx)
	if got := f.att(); got.JobID != "req-1" || got.RequestID != "req-1" {
		t.Fatalf("attempt = %+v", got)
	}
	f.status = ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.35.1", ReasonCode: "incompatible", AttemptID: "an-older-job"}
	f.updater().tick(ctx)
	if got := f.att(); got.State == store.AndroidAttemptBlocked {
		t.Fatalf("an older job's failure was taken: %+v", got)
	}
}

// Gate B #23: a legacy Ask wait on the device is an update in progress:
// nothing else is sent meanwhile.
func TestAppAutoUpdaterWaitingApprovalIsActive(t *testing.T) {
	ctx := context.Background()
	f := newAppFixture(oneRelease())
	f.status = ops.WorkerUpdateStatus{State: ops.UpdateStateWaitingApproval, To: "v0.35.1"}
	for range 3 {
		f.now = f.now.Add(30 * time.Hour)
		f.updater().tick(ctx)
	}
	if got := f.sends(); len(got) != 0 || f.att().State != store.AndroidAttemptSent {
		t.Fatalf("sends %v, attempt %+v", got, f.att())
	}
}

// Gate B #12: discovery switched off before the catalog's poll stops the
// automatic dispatch at once.
func TestAppAutoUpdaterStopsWhenDiscoveryTurnsOff(t *testing.T) {
	h := oneRelease()
	f := newAppFixture(h)
	h.settings[config.KeyUpdateCheck] = "off" // no Refresh: the poll has not run
	f.updater().tick(context.Background())
	if got := f.sends(); len(got) != 0 {
		t.Fatalf("sent with discovery off: %v", got)
	}
}

// Re-check new 3: an explicit Update clears the scheduler's row; Android
// declines it before the next tick. The first automatic tick adopts the
// Worker's job for this target and shows the decline: no re-send.
func TestAppAutoUpdaterAdoptsTheExplicitJob(t *testing.T) {
	ctx := context.Background()
	f := newAppFixture(oneRelease())
	at := ops.Timestamp(f.now)
	f.status = ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.35.1", At: &at, ReasonCode: "declined_on_device",
		Error: "the app did not install the update (declined)", AttemptID: "explicit-job-1"}
	for range 3 {
		f.updater().tick(ctx)
		f.now = f.now.Add(30 * time.Hour)
	}
	if got := f.sends(); len(got) != 0 {
		t.Fatalf("the declined explicit update was re-sent: %v", got)
	}
	if a := f.att(); a.State != store.AndroidAttemptAttention || a.JobID != "explicit-job-1" {
		t.Fatalf("attempt = %+v", a)
	}
	// While it ran, the explicit job is followed, not duplicated.
	g := newAppFixture(oneRelease())
	g.status = ops.WorkerUpdateStatus{State: ops.UpdateStateWaitingIdle, To: "v0.35.1", AttemptID: "explicit-job-2"}
	g.updater().tick(ctx)
	g.status = ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: "v0.35.1", ReasonCode: "declined_on_device", AttemptID: "explicit-job-2"}
	for range 3 {
		g.now = g.now.Add(30 * time.Hour)
		g.updater().tick(ctx)
	}
	if got := g.sends(); len(got) != 0 || g.att().State != store.AndroidAttemptAttention {
		t.Fatalf("sends %v, attempt %+v", got, g.att())
	}
}

// Item 3: a release that carries the build the Worker runs is a no-op. The
// immediate up-to-date answer and a later up_to_date status of the attempt's
// job both end the attempt as done (succeeded), audited as a success, never
// attention, and nothing is sent again.
func TestAppAutoUpdaterUpToDateIsDone(t *testing.T) {
	ctx := context.Background()
	const detail = "up to date: v0.35.0 (release v0.35.1 carries this build)"

	f := newAppFixture(oneRelease())
	f.result = ops.WorkerUpdateResult{UpToDate: true, Reason: detail, AttemptID: "req-1"}
	f.updater().tick(ctx)
	for range 4 {
		f.now = f.now.Add(25 * time.Hour)
		f.updater().tick(ctx)
	}
	if got := f.sends(); len(got) != 1 || f.att().State != store.AndroidAttemptSucceeded || f.att().Reason != detail {
		t.Fatalf("immediate: sends %v, attempt %+v", got, f.att())
	}
	if n := len(f.events); n == 0 || f.events[n-1].Outcome != "success" || !strings.Contains(f.events[n-1].Detail, "state=up_to_date") {
		t.Fatalf("immediate audit = %+v", f.events)
	}

	// Late: the Worker answered accepted, its staging then found the build
	// it runs; the status of the same job says up_to_date.
	g := newAppFixture(oneRelease())
	g.updater().tick(ctx)
	if g.att().State != store.AndroidAttemptSent {
		t.Fatalf("sent: %+v", g.att())
	}
	at := ops.Timestamp(g.now.Add(time.Minute))
	g.status = ops.WorkerUpdateStatus{State: ops.UpdateStateUpToDate, To: "v0.35.1", AttemptID: g.att().RequestID,
		Detail: detail, At: &at}
	for range 4 {
		g.now = g.now.Add(25 * time.Hour)
		g.updater().tick(ctx)
	}
	if got := g.sends(); len(got) != 1 || g.att().State != store.AndroidAttemptSucceeded {
		t.Fatalf("late: sends %v, attempt %+v", got, g.att())
	}
	for _, ev := range g.events {
		if ev.Outcome != "success" {
			t.Fatalf("late audit = %+v", g.events)
		}
	}

	// Another job's up_to_date is not this attempt's outcome.
	h := newAppFixture(oneRelease())
	h.updater().tick(ctx)
	h.status = ops.WorkerUpdateStatus{State: ops.UpdateStateUpToDate, To: "v0.35.1", AttemptID: "other-job-1", Detail: detail, At: &at}
	h.updater().tick(ctx)
	if h.att().State == store.AndroidAttemptSucceeded {
		t.Fatalf("another job's result was taken: %+v", h.att())
	}
}
