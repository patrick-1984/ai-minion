package updates

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/version"
)

type fakeSource struct {
	rels  []version.Release
	err   error
	calls atomic.Int32
}

func (f *fakeSource) Releases(ctx context.Context) ([]version.Release, error) {
	f.calls.Add(1)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return f.rels, f.err
}
func (f *fakeSource) Open(context.Context, version.Asset) (io.ReadCloser, error) {
	return nil, errors.New("not used")
}

func rels(tags ...string) []version.Release {
	out := make([]version.Release, 0, len(tags))
	for _, t := range tags {
		out = append(out, version.Release{Tag: t, Prerelease: len(t) > 7})
	}
	return out
}

func newChecker(src version.Source, current string, settings map[string]string) *Checker {
	return &Checker{Source: src, Current: current, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Setting: func(k string) (string, error) {
			if v, ok := settings[k]; ok {
				return v, nil
			}
			switch k {
			case config.KeyUpdateCheck:
				return "on", nil
			case config.KeyUpdateChannel:
				return config.UpdateChannelMinor, nil
			}
			return "", nil
		}}
}

func TestChannelsPickTheNewestReleaseInsideTheChannel(t *testing.T) {
	src := &fakeSource{rels: rels("v0.8.2", "v0.9.0", "v0.9.3", "v1.0.0", "v1.1.0-rc.1")}
	for _, tc := range []struct {
		channel, want string
		newer         bool
	}{
		{config.UpdateChannelMinor, "v0.9.3", true},
		{config.UpdateChannelMajor, "v0.9.3", true},
		{config.UpdateChannelLatest, "v1.0.0", true},
	} {
		c := newChecker(src, "v0.9.0", map[string]string{config.KeyUpdateChannel: tc.channel})
		c.CheckOnce(context.Background())
		if r := c.Latest(); r.Latest != tc.want || r.Newer != tc.newer || r.URL != ReleasesURL+tc.want {
			t.Errorf("%s: %+v", tc.channel, r)
		}
	}
}

func TestSameOrOlderIsNotNewerAndDevNeverIs(t *testing.T) {
	src := &fakeSource{rels: rels("v0.9.0")}
	c := newChecker(src, "v0.9.0", map[string]string{config.KeyUpdateChannel: "minor"})
	c.CheckOnce(context.Background())
	if c.Latest().Newer {
		t.Fatal("same version is newer")
	}
	c = newChecker(src, "dev", nil)
	c.CheckOnce(context.Background())
	if r := c.Latest(); r.Newer || r.Latest != "v0.9.0" {
		t.Fatalf("dev: %+v", r)
	}
}

type carriedHubSource struct{ fakeSource }

func (s *carriedHubSource) Open(_ context.Context, a version.Asset) (io.ReadCloser, error) {
	raw := a.Name
	if a.Name == version.ManifestAsset {
		raw = `{"schema":1,"version":"v0.35.1","protocol_range":{"min":"1.0","max":"1.1"},"artifacts":[],"components":{"hub":"v0.35.0","worker":"v0.35.0","android":"v0.35.1"}}`
	}
	return io.NopCloser(strings.NewReader(raw)), nil
}

func TestCheckCarriedHub(t *testing.T) {
	rel := version.Release{Tag: "v0.35.1", Assets: []version.Asset{{Name: version.ManifestAsset}}}
	src := &carriedHubSource{fakeSource: fakeSource{rels: []version.Release{rel}}}
	c := newChecker(src, "v0.35.0", nil)
	c.VerifiedManifest = func(ctx context.Context, r version.Release) (version.Manifest, error) {
		data, err := src.Open(ctx, r.Assets[0])
		if err != nil {
			return version.Manifest{}, err
		}
		defer func() { _ = data.Close() }()
		raw, err := io.ReadAll(data)
		if err != nil {
			return version.Manifest{}, err
		}
		return version.ParseManifest(raw, r.Tag)
	}
	c.CheckOnce(context.Background())
	if got := c.Latest(); got.Latest != "v0.35.1" || got.Newer {
		t.Fatalf("the checker offered a new Hub for the same build: %+v", got)
	}
	if got, ok := c.WorkerTarget("android"); !ok || got != "v0.35.1" {
		t.Fatalf("Android target = %s, want v0.35.1", got)
	}
}

func TestCheckWorkerOnlyRelease(t *testing.T) {
	const current, next = "v0.35.0", "v0.35.1"
	for _, tc := range []struct {
		name, bakedWorker string
		newer             bool
		carrying          string
	}{
		{"native Hub", "", true, current},
		{"image Hub", current, false, next},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker, android := workerRelease, androidRelease
			t.Cleanup(func() { workerRelease, androidRelease = worker, android })
			workerRelease, androidRelease = tc.bakedWorker, ""
			c := newChecker(&fakeSource{rels: rels(current, next)}, current, nil)
			c.VerifiedManifest = func(_ context.Context, r version.Release) (version.Manifest, error) {
				return version.Manifest{Version: r.Tag, Components: map[string]string{
					"hub-image": current, version.WorkerComponent(runtime.GOOS): r.Tag,
				}}, nil
			}
			c.CheckOnce(t.Context())
			got := c.Latest()
			if got.Latest != next || got.Newer != tc.newer {
				t.Errorf("release = %s, newer = %v; want %s, %v", got.Latest, got.Newer, next, tc.newer)
			}
			if got.components == nil || got.components.Version != tc.carrying {
				t.Errorf("carrying manifest = %+v; want %s", got.components, tc.carrying)
			}
		})
	}
}

func TestCheckKeepsVerifiedTargetsWhenVerificationFails(t *testing.T) {
	const current, selected, carrying = "v0.35.0", "v0.35.1", "v0.36.0"
	src := &fakeSource{rels: rels(current, selected, carrying)}
	c := newChecker(src, current, nil)
	var log bytes.Buffer
	c.Log = slog.New(slog.NewTextHandler(&log, nil))
	var unavailable map[string]bool
	c.VerifiedManifest = func(_ context.Context, r version.Release) (version.Manifest, error) {
		if unavailable[r.Tag] {
			return version.Manifest{}, errors.New("manifest verification temporarily unavailable")
		}
		return version.Manifest{Version: r.Tag, Components: map[string]string{
			"hub-image": current, "worker": current, "android-apk": r.Tag,
		}}, nil
	}
	c.CheckOnce(t.Context())
	if got, ok := c.WorkerTarget("android"); !ok || got != carrying {
		t.Fatalf("initial Android target = %s, %v; want %s", got, ok, carrying)
	}
	for _, tc := range []struct {
		name        string
		releases    []version.Release
		unavailable map[string]bool
		wantTarget  string
		wantNewer   bool
	}{
		{"selected and carrying manifests fail", src.rels, map[string]bool{selected: true, carrying: true, current: true}, carrying, false},
		{"an older carrying manifest verifies", src.rels, map[string]bool{carrying: true}, carrying, false},
		// The same release was verified earlier: keep that answer.
		{"carrying release becomes a draft", []version.Release{{Tag: selected}, {Tag: carrying, Draft: true}}, map[string]bool{selected: true}, current, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src.rels, unavailable = tc.releases, tc.unavailable
			log.Reset()
			c.CheckOnce(t.Context())
			if got := c.Latest(); got.Newer != tc.wantNewer {
				t.Errorf("newer = %v, want %v: %+v", got.Newer, tc.wantNewer, got)
			}
			if got, ok := c.WorkerTarget("android"); !ok || got != tc.wantTarget {
				t.Errorf("Android target = %s, %v; want %s", got, ok, tc.wantTarget)
			}
			if got := log.String(); strings.Count(got, "level=WARN") != 1 || !strings.Contains(got, "manifest verification temporarily unavailable") {
				t.Errorf("want one manifest verification warning, got %q", got)
			}
		})
	}
}

func TestWorkerTargetsUseNewestVerifiedReleaseCarryingThisHub(t *testing.T) {
	const current = "v0.35.0"
	worker, android := workerRelease, androidRelease
	t.Cleanup(func() { workerRelease, androidRelease = worker, android })
	workerRelease, androidRelease = current, current
	src := &fakeSource{rels: []version.Release{
		{Tag: "v0.35.1"}, {Tag: "v0.36.2"}, {Tag: "v0.36.0"}, {Tag: "v0.36.1"},
		{Tag: "v0.37.0", Draft: true}, {Tag: "v0.37.1", Prerelease: true},
	}}
	settings := map[string]string{}
	c := newChecker(src, current, settings)
	var verified []string
	c.VerifiedManifest = func(_ context.Context, r version.Release) (version.Manifest, error) {
		verified = append(verified, r.Tag)
		switch r.Tag {
		case "v0.35.1":
			return version.Manifest{Version: r.Tag, Components: map[string]string{"hub": current, "android": r.Tag}}, nil
		case "v0.36.2":
			return version.Manifest{Version: r.Tag, Components: map[string]string{"hub-image": current, "android-apk": r.Tag}}, errors.New("bad signature")
		case "v0.36.1":
			return version.Manifest{Version: r.Tag}, nil // a different Hub
		case "v0.36.0":
			return version.Manifest{Version: r.Tag, Components: map[string]string{
				"hub-image": current, "worker": current, "worker-linux": "v0.35.2",
				"worker-macos": "v0.35.3", "worker-windows": "v0.35.4", "android-apk": r.Tag,
			}}, nil
		default:
			t.Fatalf("unexpected verification of %s", r.Tag)
			return version.Manifest{}, nil
		}
	}
	c.CheckOnce(context.Background())
	for os, want := range map[string]string{
		"linux": "v0.35.2", "darwin": "v0.35.3", "windows": "v0.35.4",
		"android": "v0.36.0", "": current,
	} {
		if got, ok := c.WorkerTarget(os); !ok || got != want {
			t.Errorf("target for %q = %s, %v; want %s", os, got, ok, want)
		}
	}
	if got := strings.Join(verified, ","); got != "v0.35.1,v0.36.2,v0.36.1,v0.36.0" {
		t.Errorf("verified %s", got)
	}
	settings[config.KeyUpdateCheck] = "off"
	c.CheckOnce(context.Background())
	if got, ok := c.WorkerTarget("android"); !ok || got != current {
		t.Errorf("disabled check target: %s, %v", got, ok)
	}
}

// A failed check keeps the last good answer; off contacts nothing.
func TestFailureKeepsTheLastAnswerAndOffMakesNoCall(t *testing.T) {
	src := &fakeSource{rels: rels("v0.9.1")}
	c := newChecker(src, "v0.9.0", map[string]string{config.KeyUpdateChannel: "minor"})
	c.CheckOnce(context.Background())
	src.err = errors.New("offline")
	c.CheckOnce(context.Background())
	if r := c.Latest(); r.Latest != "v0.9.1" || !r.Newer || r.Err == "" {
		t.Fatalf("%+v", r)
	}
	off := newChecker(src, "v0.9.0", map[string]string{config.KeyUpdateCheck: "off"})
	before := src.calls.Load()
	off.CheckOnce(context.Background())
	if src.calls.Load() != before {
		t.Fatal("update_check=off called GitHub")
	}
}

// A failed settings lookup skips the check (never turns it on), and a cached
// notice of another channel is dropped when the new channel's check fails.
func TestSettingErrorsSkipAndChannelChangeDropsTheNotice(t *testing.T) {
	src := &fakeSource{rels: rels("v0.9.0", "v1.0.0")}
	c := newChecker(src, "v0.9.0", map[string]string{config.KeyUpdateChannel: config.UpdateChannelLatest})
	c.CheckOnce(context.Background())
	if r := c.Latest(); r.Latest != "v1.0.0" || !r.Newer {
		t.Fatalf("%+v", r)
	}
	c.Setting = func(string) (string, error) { return "", errors.New("db locked") }
	before := src.calls.Load()
	c.CheckOnce(context.Background())
	if src.calls.Load() != before {
		t.Fatal("a failed settings lookup called GitHub")
	}
	c.Setting = func(k string) (string, error) {
		if k == config.KeyUpdateChannel {
			return config.UpdateChannelMinor, nil
		}
		return "on", nil
	}
	src.err = errors.New("offline")
	c.CheckOnce(context.Background())
	if r := c.Latest(); r.Newer || r.Latest != "" {
		t.Fatalf("the latest-channel notice survived the switch to minor: %+v", r)
	}
}

// "Check now" asks GitHub, but never twice within MinRefresh, also not after
// a channel change (the poll picks that up once the cooldown ends) and not
// from concurrent presses.
func TestRefreshIsRateLimited(t *testing.T) {
	src := &fakeSource{rels: rels("v0.11.0", "v0.13.0")}
	settings := map[string]string{config.KeyUpdateChannel: config.UpdateChannelMinor}
	c := newChecker(src, "v0.11.0", settings)
	c.MinRefresh = time.Hour
	var wg sync.WaitGroup
	var asked atomic.Int32
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if c.Refresh(context.Background()) {
				asked.Add(1)
			}
		}()
	}
	wg.Wait()
	if asked.Load() != 1 || src.calls.Load() != 1 {
		t.Fatalf("concurrent refreshes: asked = %d, calls = %d", asked.Load(), src.calls.Load())
	}
	settings[config.KeyUpdateChannel] = config.UpdateChannelLatest
	if c.Refresh(context.Background()) || src.calls.Load() != 1 {
		t.Fatalf("refresh within MinRefresh after a channel change called GitHub: calls = %d", src.calls.Load())
	}
	settings[config.KeyUpdateCheck] = "off"
	c.MinRefresh = time.Nanosecond
	if c.Refresh(context.Background()) {
		t.Fatal("refresh with update_check off reported a call to GitHub")
	}
}

// A refresh whose caller went away still stores a real answer, not
// "context canceled".
func TestRefreshOutlivesItsCaller(t *testing.T) {
	src := &fakeSource{rels: rels("v0.11.0", "v0.13.0")}
	c := newChecker(src, "v0.11.0", map[string]string{config.KeyUpdateChannel: config.UpdateChannelLatest})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Refresh(ctx)
	if r := c.Latest(); r.Err != "" || r.Latest != "v0.13.0" {
		t.Fatalf("latest = %+v", r)
	}
}

// Run checks at once when update_channel changes, not only at the next
// daily check.
func TestRunChecksAgainWhenTheChannelChanges(t *testing.T) {
	src := &fakeSource{rels: rels("v0.11.0", "v0.13.0")}
	var mu sync.Mutex
	channel := config.UpdateChannelMinor
	c := newChecker(src, "v0.11.0", nil)
	c.Setting = func(k string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if k == config.KeyUpdateChannel {
			return channel, nil
		}
		return "on", nil
	}
	c.Interval, c.FirstDelay, c.Poll, c.MinRefresh = time.Hour, time.Millisecond, 5*time.Millisecond, time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	waitFor(t, func() bool { return c.Latest().Channel == config.UpdateChannelMinor })
	if c.Latest().Newer {
		t.Fatal("minor channel offered v0.13.0")
	}
	mu.Lock()
	channel = config.UpdateChannelLatest
	mu.Unlock()
	waitFor(t, func() bool { r := c.Latest(); return r.Channel == config.UpdateChannelLatest && r.Latest == "v0.13.0" })
	if n := src.calls.Load(); n != 2 {
		t.Fatalf("calls = %d, want 2 (start, channel change)", n)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// A Hub that starts with update_check off checks as soon as it is turned on,
// not only at the next daily check.
func TestRunChecksWhenTheCheckIsTurnedOn(t *testing.T) {
	src := &fakeSource{rels: rels("v0.11.0", "v0.13.0")}
	var mu sync.Mutex
	check := "off"
	c := newChecker(src, "v0.11.0", nil)
	c.Setting = func(k string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if k == config.KeyUpdateCheck {
			return check, nil
		}
		return config.UpdateChannelLatest, nil
	}
	c.Interval, c.FirstDelay, c.Poll, c.MinRefresh = time.Hour, time.Millisecond, 5*time.Millisecond, time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	time.Sleep(30 * time.Millisecond)
	if src.calls.Load() != 0 {
		t.Fatal("checked while off")
	}
	mu.Lock()
	check = "on"
	mu.Unlock()
	waitFor(t, func() bool { return c.Latest().Latest == "v0.13.0" })
}

// A background check stops with the Hub instead of waiting for GitHub, and
// keeps the last answer.
func TestBackgroundCheckStopsOnShutdown(t *testing.T) {
	blocked := make(chan struct{})
	src := &blockingSource{started: blocked}
	c := newChecker(src, "v0.11.0", nil)
	ctx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	go func() { c.CheckOnce(ctx); close(doneCh) }()
	<-blocked
	cancel()
	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("CheckOnce kept running after cancel")
	}
	if r := c.Latest(); r.Err != "" {
		t.Fatalf("a shutdown was stored as an error: %+v", r)
	}
}

type blockingSource struct{ started chan struct{} }

func (b *blockingSource) Releases(ctx context.Context) ([]version.Release, error) {
	close(b.started)
	<-ctx.Done()
	return nil, ctx.Err()
}
func (b *blockingSource) Open(context.Context, version.Asset) (io.ReadCloser, error) {
	return nil, errors.New("not used")
}

// A Check now that is still waiting for GitHub ends when the Hub stops, and
// the loop waiting on the same lock can exit.
func TestRefreshEndsWithTheHub(t *testing.T) {
	blocked := make(chan struct{})
	c := newChecker(&blockingSource{started: blocked}, "v0.11.0", nil)
	life, stop := context.WithCancel(context.Background())
	c.Life = life
	done := make(chan struct{})
	go func() { c.Refresh(context.Background()); close(done) }()
	<-blocked
	stop()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Refresh kept running after the Hub stopped")
	}
}

// Check now never makes a request wait for GitHub: StartRefresh returns at
// once, Checking is true while the check runs, and a Hub stop ends it.
func TestStartRefreshReturnsAtOnce(t *testing.T) {
	blocked := make(chan struct{})
	c := newChecker(&blockingSource{started: blocked}, "v0.11.0", nil)
	life, stop := context.WithCancel(context.Background())
	c.Life = life
	start := time.Now()
	if !c.StartRefresh() {
		t.Fatal("StartRefresh did not start a check")
	}
	if time.Since(start) > time.Second {
		t.Fatal("StartRefresh waited for GitHub")
	}
	<-blocked
	if !c.Checking() || !c.StartRefresh() {
		t.Fatal("a running check is not reported")
	}
	stop()
	waitFor(t, func() bool { return !c.Checking() })
	if r := c.Latest(); r.Err != "" {
		t.Fatalf("a Hub stop was stored as an error: %+v", r)
	}
}

type gatedSource struct {
	fakeSource
	started, release chan struct{}
}

func (b *gatedSource) Releases(ctx context.Context) ([]version.Release, error) {
	close(b.started)
	<-b.release
	return b.fakeSource.Releases(ctx)
}

// A scheduled check (not only Check now) shows as Checking with a start
// time, and a Check now during it reports "already running".
func TestEveryFetchSetsCheckingAndItsStartTime(t *testing.T) {
	src := &gatedSource{fakeSource: fakeSource{rels: rels("v0.11.0", "v0.13.0")}, started: make(chan struct{}), release: make(chan struct{})}
	c := newChecker(src, "v0.11.0", nil)
	if c.Checking() || !c.CheckingSince().IsZero() {
		t.Fatal("idle checker reports a check")
	}
	done := make(chan struct{})
	go func() { c.CheckOnce(context.Background()); close(done) }()
	<-src.started
	if !c.Checking() || c.CheckingSince().IsZero() || time.Since(c.CheckingSince()) > time.Minute {
		t.Fatalf("Checking = %v, since = %v", c.Checking(), c.CheckingSince())
	}
	if !c.StartRefresh() {
		t.Fatal("StartRefresh during a running fetch must report it as running")
	}
	close(src.release)
	<-done
	deadline := time.Now().Add(2 * time.Second)
	for c.Checking() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if c.Checking() || !c.CheckingSince().IsZero() {
		t.Fatal("the flag stays set after the fetch")
	}
}

func TestCheckerPublishedKnowsOnlyFromAFreshList(t *testing.T) {
	c := &Checker{}
	if _, known := c.Published("v1.0.0"); known {
		t.Fatal("known before any list")
	}
	c.tags, c.listedAt = map[string]bool{"v1.0.0": true}, time.Now()
	if p, known := c.Published("v1.0.0"); !p || !known {
		t.Errorf("listed tag = %v, %v", p, known)
	}
	if p, known := c.Published("v1.1.0"); p || !known {
		t.Errorf("unlisted tag = %v, %v; want unpublished and known", p, known)
	}
	c.listedAt = time.Now().Add(-72 * time.Hour)
	if _, known := c.Published("v1.1.0"); known {
		t.Error("a stale list must say nothing")
	}
}

// A release checked while its tag was still a draft stops blocking updates
// once it is published: the refusing path lists the releases again.
func TestCheckerPublishedFreshRechecksAnUnpublishedAnswer(t *testing.T) {
	src := &fakeSource{rels: []version.Release{{Tag: "v1.0.0"}, {Tag: "v1.1.0", Draft: true}}}
	c := newChecker(src, "v1.0.0", nil)
	c.CheckOnce(context.Background())
	if p, known := c.PublishedFresh(context.Background(), "v1.1.0"); p || !known {
		t.Fatalf("draft = %v, %v", p, known)
	}
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("a recent answer was listed again (%d calls)", n)
	}
	src.rels = []version.Release{{Tag: "v1.0.0"}, {Tag: "v1.1.0"}}
	// Within the minute the cached absence stands.
	c.mu.Lock()
	c.listedAt = time.Now().Add(-2 * time.Minute)
	c.mu.Unlock()
	c.runMu.Lock()
	c.lastAt = time.Now().Add(-2 * time.Minute)
	c.runMu.Unlock()
	if p, known := c.PublishedFresh(context.Background(), "v1.1.0"); !p || !known {
		t.Fatalf("after publication = %v, %v", p, known)
	}
	// Another refusal right after must not ask GitHub again.
	src.rels = []version.Release{{Tag: "v1.0.0"}}
	calls := src.calls.Load()
	c.PublishedFresh(context.Background(), "v9.9.9")
	if src.calls.Load() != calls {
		t.Error("asked GitHub twice within a minute")
	}
	// A failed re-check cannot keep an old absence authoritative.
	src.err = errors.New("offline")
	c.mu.Lock()
	c.listedAt = time.Now().Add(-2 * time.Minute)
	c.mu.Unlock()
	c.runMu.Lock()
	c.lastAt = time.Now().Add(-2 * time.Minute)
	c.runMu.Unlock()
	if _, known := c.PublishedFresh(context.Background(), "v9.9.9"); known {
		t.Error("an unconfirmed absence still blocks")
	}
}

// Without any verified metadata (a firewall that allows only the release
// list) a newer release is still announced by its tag.
func TestCheckAnnouncesUnverifiedReleaseByTag(t *testing.T) {
	c := newChecker(&fakeSource{rels: rels("v0.35.0", "v0.35.1")}, "v0.35.0", nil)
	c.VerifiedManifest = func(context.Context, version.Release) (version.Manifest, error) {
		return version.Manifest{}, errors.New("blocked")
	}
	c.CheckOnce(t.Context())
	if got := c.Latest(); got.Latest != "v0.35.1" || !got.Newer {
		t.Errorf("got %+v; want v0.35.1 announced as newer", got)
	}
}
