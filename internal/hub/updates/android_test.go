package updates

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// fakeAndroidHost is a release list with the verified metadata of each tag.
type fakeAndroidHost struct {
	rels     []version.Release
	meta     map[string]version.AndroidMeta
	bad      map[string]error
	listErr  error
	lists    int
	verifies map[string]int
}

func (h *fakeAndroidHost) add(tag, build string, draft bool, protoMin string) {
	v, apkOnly, err := version.ParseReleaseTag(tag)
	if err != nil {
		panic(err)
	}
	b, _ := version.ParseVersion(build)
	h.rels = append(h.rels, version.Release{Tag: tag, Draft: draft, Assets: []version.Asset{{Name: version.APKAssetName(v)}}})
	code, _ := version.APKVersionCode(b)
	lo, _ := version.ParseProtoVersion(protoMin)
	hi, _ := version.ParseProtoVersion("3.0")
	if lo.Compare(hi) > 0 {
		hi = lo
	}
	if h.meta == nil {
		h.meta = map[string]version.AndroidMeta{}
	}
	h.meta[tag] = version.AndroidMeta{Tag: tag, Build: b, VersionCode: code, Carried: b.Compare(v) != 0, APKOnly: apkOnly,
		Asset: version.APKAssetName(v), SHA256: "sha-" + build, Range: version.ProtoRange{Min: lo, Max: hi}}
}

func (h *fakeAndroidHost) catalog(settings map[string]string) *AndroidCatalog {
	h.verifies = map[string]int{}
	return &AndroidCatalog{
		List: func(context.Context) ([]version.Release, error) {
			h.lists++
			return h.rels, h.listErr
		},
		Verify: func(_ context.Context, _ []version.Release, tag string) (version.AndroidMeta, error) {
			h.verifies[tag]++
			if err := h.bad[tag]; err != nil {
				return version.AndroidMeta{}, err
			}
			return h.meta[tag], nil
		},
		Setting:  func(k string) (string, error) { return settings[k], nil },
		Current:  "v0.35.0",
		Embedded: func() string { return "v0.35.0" },
		HubRange: version.ProtoRange{Min: version.ProtoVersion{Major: 3}, Max: version.ProtoVersion{Major: 3}},
	}
}

func onMinor() map[string]string {
	return map[string]string{config.KeyUpdateCheck: "on", config.KeyUpdateChannel: config.UpdateChannelMinor}
}

// An older Hub (v0.35.0, image with Android v0.35.0) learns a newer Android
// build: a published full release, a carried tag (sent as its original
// release), an APK-only tag; drafts, pre-releases, malformed metadata and an
// incompatible newer build are never chosen, and a newer build that is only
// incompatible says why.
func TestAndroidCatalogResolves(t *testing.T) {
	h := &fakeAndroidHost{bad: map[string]error{"v0.35.5": errors.New("release manifest: invalid")}}
	h.add("v0.35.0", "v0.35.0", false, "3.0")
	h.add("v0.35.1", "v0.35.1", false, "3.0")
	h.add("v0.35.2", "v0.35.1", false, "3.0") // carried
	h.add("android-v0.35.3", "v0.35.3", false, "3.0")
	h.add("v0.35.4", "v0.35.4", true, "3.0")  // draft
	h.add("v0.35.5", "v0.35.5", false, "3.0") // malformed
	h.add("v0.36.0", "v0.36.0", false, "3.0") // other minor
	h.rels = append(h.rels, version.Release{Tag: "v0.35.9-rc.1", Prerelease: true,
		Assets: []version.Asset{{Name: "minion-android-0.35.9-rc.1.apk"}}})
	c := h.catalog(onMinor())
	if !c.Refresh(context.Background(), false) {
		t.Fatal("no listing")
	}
	got := c.Target("v0.35.0")
	if !got.Verified || got.Tag != "android-v0.35.3" || got.Build != "v0.35.3" {
		t.Fatalf("target = %+v", got)
	}
	// The carried release is listed under its original tag only.
	var tags []string
	for _, cand := range c.Candidates() {
		tags = append(tags, cand.Tag+"="+cand.Build)
	}
	if strings.Join(tags, ",") != "android-v0.35.3=v0.35.3,v0.35.1=v0.35.1,v0.35.0=v0.35.0" {
		t.Fatalf("candidates = %v", tags)
	}
	if h.verifies["v0.35.4"] != 0 || h.verifies["v0.35.9-rc.1"] != 0 {
		t.Fatalf("verified a draft or pre-release: %v", h.verifies)
	}
	if got := c.Target("v0.35.3"); got.Tag != "" || !strings.Contains(got.Reason, "up to date") {
		t.Fatalf("current = %+v", got)
	}
	if got := c.Target(""); got.Tag != "android-v0.35.3" {
		t.Fatalf("fresh install = %+v", got)
	}
	// A second refresh verifies nothing again.
	c.Refresh(context.Background(), false)
	for tag, n := range h.verifies {
		if n > 1 {
			t.Fatalf("%s verified %d times", tag, n)
		}
	}

	// A newer build that needs another protocol is reported, not sent.
	h.add("v0.35.6", "v0.35.6", false, "4.0")
	c.Refresh(context.Background(), false)
	if got := c.Target("v0.35.3"); got.Tag != "" || !strings.Contains(got.Reason, "update the Hub first") {
		t.Fatalf("incompatible = %+v", got)
	}
	if got := c.Target("v0.35.1"); got.Tag != "android-v0.35.3" {
		t.Fatalf("below the incompatible build = %+v", got)
	}
}

// Without its original release a carried APK goes only to a Worker that
// announces self.update.component.v1, or to a fresh ADB install; a legacy
// Worker gets the reason, naming the build and the carrying release.
func TestAndroidCatalogCarriedOnly(t *testing.T) {
	h := &fakeAndroidHost{}
	h.add("v0.35.0", "v0.35.0", false, "3.0")
	h.add("v0.35.2", "v0.35.1", false, "3.0")
	c := h.catalog(onMinor())
	c.Refresh(context.Background(), false)
	got := c.Target("v0.35.0")
	if got.Tag != "" || !strings.Contains(got.Reason, "only inside v0.35.2") || !strings.Contains(got.Reason, "v0.35.1") {
		t.Fatalf("legacy Worker = %+v", got)
	}
	got = c.TargetFor("v0.35.0", true)
	if got.Tag != "v0.35.2" || got.Build != "v0.35.1" || !got.Carried || !got.Verified {
		t.Fatalf("capable Worker = %+v", got)
	}
	if got := c.Target(""); got.Tag != "v0.35.2" || !got.Carried {
		t.Fatalf("fresh install = %+v", got)
	}
	// The capable Worker on the carried build is up to date.
	if got := c.TargetFor("v0.35.1", true); got.Tag != "" {
		t.Fatalf("capable on the build = %+v", got)
	}
	// Once the original is published it is preferred for everyone.
	h.add("v0.35.1", "v0.35.1", false, "3.0")
	c.Refresh(context.Background(), false)
	if got := c.TargetFor("v0.35.0", true); got.Tag != "v0.35.1" || got.Carried {
		t.Fatalf("original = %+v", got)
	}
}

// A passing metadata failure (HTTP 503, 429, network) is tried again at the
// next refresh; a lasting one expires after failedTTL; a changed asset is
// verified again.
func TestAndroidCatalogVerificationCache(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	h := &fakeAndroidHost{bad: map[string]error{
		"v0.35.1": fmt.Errorf("base: %w", &version.HTTPError{What: "downloading checksums.txt", Status: 503}),
		"v0.35.2": errors.New("release manifest: invalid"),
	}}
	h.add("v0.35.1", "v0.35.1", false, "3.0")
	h.add("v0.35.2", "v0.35.2", false, "3.0")
	c := h.catalog(onMinor())
	c.Now = func() time.Time { return now }
	c.Refresh(context.Background(), false)
	if got := c.Target("v0.35.0"); got.Verified {
		t.Fatalf("target = %+v", got)
	}
	delete(h.bad, "v0.35.1")
	c.Refresh(context.Background(), false)
	if got := c.Target("v0.35.0"); got.Tag != "v0.35.1" {
		t.Fatalf("after the 503 passed: %+v", got)
	}
	delete(h.bad, "v0.35.2")
	c.Refresh(context.Background(), false)
	if h.verifies["v0.35.2"] != 1 {
		t.Fatalf("a lasting failure was verified again at once: %d", h.verifies["v0.35.2"])
	}
	now = now.Add(failedTTL)
	c.Refresh(context.Background(), false)
	if got := c.Target("v0.35.0"); got.Tag != "v0.35.2" {
		t.Fatalf("after expiry: %+v", got)
	}
	// A re-uploaded asset (new URL) verifies the release again.
	n := h.verifies["v0.35.1"]
	h.rels[0].Assets[0].URL = "https://example.invalid/new"
	c.Refresh(context.Background(), false)
	if h.verifies["v0.35.1"] != n+1 {
		t.Fatalf("a changed asset was not verified again: %d", h.verifies["v0.35.1"])
	}
}

// Discovery off contacts nothing; the image's own build stays available for
// an explicit Update (unverified). A transient source error keeps the last
// answer and is reported; a channel change refreshes at once.
func TestAndroidCatalogPolicyAndErrors(t *testing.T) {
	h := &fakeAndroidHost{}
	h.add("v0.35.1", "v0.35.1", false, "3.0")
	h.add("v0.36.0", "v0.36.0", false, "3.0")
	settings := map[string]string{config.KeyUpdateCheck: "off", config.KeyUpdateChannel: config.UpdateChannelMinor}
	c := h.catalog(settings)
	c.Embedded = func() string { return "v0.35.1" }
	if c.Refresh(context.Background(), false) || h.lists != 0 {
		t.Fatal("discovery off listed releases")
	}
	got := c.Target("v0.35.0")
	if got.Verified || got.Tag != "v0.35.1" || !strings.Contains(got.Reason, "discovery is off") {
		t.Fatalf("off = %+v", got)
	}
	if st := c.Status(); !st.Off || st.Reason == "" {
		t.Fatalf("status = %+v", st)
	}

	settings[config.KeyUpdateCheck] = "on"
	if !c.settingsChanged() {
		t.Fatal("turning the check on is a change")
	}
	c.Refresh(context.Background(), true)
	if got := c.Target("v0.35.0"); !got.Verified || got.Tag != "v0.35.1" {
		t.Fatalf("on = %+v", got)
	}
	ok := c.Status().LastSuccess

	h.listErr = fmt.Errorf("%w: connection reset", version.ErrNetwork)
	c.lastAt = time.Time{}
	c.Refresh(context.Background(), true)
	st := c.Status()
	if !strings.Contains(st.Reason, "connection reset") || !st.LastSuccess.Equal(ok) {
		t.Fatalf("after a source error: %+v", st)
	}
	if got := c.Target("v0.35.0"); !got.Verified || got.Tag != "v0.35.1" {
		t.Fatalf("the last answer was lost: %+v", got)
	}

	// Cooldown: a second immediate refresh does not list again.
	h.listErr = nil
	c.lastAt = time.Time{}
	n := h.lists
	c.Refresh(context.Background(), true)
	c.Refresh(context.Background(), true)
	if h.lists != n+1 {
		t.Fatalf("lists = %d, want %d", h.lists, n+1)
	}

	// Channel change: the old answer is not used, the next poll refreshes.
	settings[config.KeyUpdateChannel] = config.UpdateChannelMajor
	if got := c.Target("v0.35.1"); got.Verified {
		t.Fatalf("an answer of the old channel was used: %+v", got)
	}
	if !c.settingsChanged() {
		t.Fatal("channel change not seen")
	}
	c.lastAt = time.Time{}
	c.Refresh(context.Background(), true)
	if got := c.Target("v0.35.1"); got.Tag != "v0.36.0" || c.Status().Channel != config.UpdateChannelMajor {
		t.Fatalf("major = %+v", got)
	}
}

// The first Worker set to Automatic moves a daily schedule to hourly at
// once.
func TestAndroidCatalogAutoDemandReschedules(t *testing.T) {
	h := &fakeAndroidHost{}
	h.add("v0.35.1", "v0.35.1", false, "3.0")
	c := h.catalog(onMinor())
	c.FirstDelay, c.Every, c.Idle, c.Poll, c.MinRefresh = time.Millisecond, time.Hour, 24*time.Hour, 5*time.Millisecond, time.Nanosecond
	var want atomic.Bool
	c.Wanted = want.Load
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx) }()
	defer func() { cancel(); <-done }()
	waitFor := func(what string, ok func(AndroidStatus) bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !ok(c.Status()) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: %+v", what, c.Status())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitFor("daily schedule", func(st AndroidStatus) bool {
		return !st.LastSuccess.IsZero() && st.NextAttempt.Sub(st.LastSuccess) > 23*time.Hour
	})
	first := h.lists
	want.Store(true)
	waitFor("hourly schedule", func(st AndroidStatus) bool {
		d := time.Until(st.NextAttempt)
		return d > 59*time.Minute && d < 61*time.Minute
	})
	if h.lists <= first {
		t.Fatal("no refresh when Automatic became wanted")
	}
}

// Run refreshes at start, hourly while an Android Worker is Automatic and
// records the next attempt.
func TestAndroidCatalogRunSchedule(t *testing.T) {
	h := &fakeAndroidHost{}
	h.add("v0.35.1", "v0.35.1", false, "3.0")
	c := h.catalog(onMinor())
	c.FirstDelay, c.Every, c.Idle, c.Poll = time.Millisecond, time.Hour, 24*time.Hour, time.Hour
	c.Wanted = func() bool { return true }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for c.Status().LastSuccess.IsZero() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	cancel()
	<-done
	st := c.Status()
	if st.LastSuccess.IsZero() || st.NextAttempt.Sub(st.LastSuccess) < 59*time.Minute || st.NextAttempt.Sub(st.LastSuccess) > 61*time.Minute {
		t.Fatalf("status = %+v", st)
	}
}

// Gate B #22: a release whose signed metadata could not be fetched for a
// passing reason makes the answer incomplete: an older Worker is "not
// confirmed up to date", the status says why, and the last successful check
// is not advanced until the check is complete.
func TestAndroidCatalogIncompleteIsNotUpToDate(t *testing.T) {
	h := &fakeAndroidHost{bad: map[string]error{
		"v0.35.2": fmt.Errorf("base: %w", &version.HTTPError{What: "downloading checksums.txt", Status: 503}),
	}}
	h.add("v0.35.1", "v0.35.1", false, "3.0")
	h.add("v0.35.2", "v0.35.2", false, "3.0")
	c := h.catalog(onMinor())
	c.Refresh(context.Background(), false)
	got := c.Target("v0.35.1")
	if got.Tag != "" || strings.HasPrefix(got.Reason, "up to date") || !strings.Contains(got.Reason, "not confirmed up to date") {
		t.Fatalf("target = %+v", got)
	}
	st := c.Status()
	if !st.Incomplete || !strings.Contains(st.Reason, "v0.35.2") || !st.LastSuccess.IsZero() {
		t.Fatalf("status = %+v", st)
	}
	// An older Worker still gets the verified build.
	if got := c.Target("v0.35.0"); got.Tag != "v0.35.1" {
		t.Fatalf("older = %+v", got)
	}
	delete(h.bad, "v0.35.2")
	c.Refresh(context.Background(), false)
	if st := c.Status(); st.Incomplete || st.Reason != "" || st.LastSuccess.IsZero() {
		t.Fatalf("complete status = %+v", st)
	}
}

// Gate B #12: update_check turned off counts at once, before the poll
// clears the catalog: no verified target, only the image's own build.
func TestAndroidCatalogDiscoveryOffIsLive(t *testing.T) {
	h := &fakeAndroidHost{}
	h.add("v0.35.1", "v0.35.1", false, "3.0")
	settings := onMinor()
	c := h.catalog(settings)
	c.Refresh(context.Background(), false)
	settings[config.KeyUpdateCheck] = "off"
	if got := c.Target("v0.35.0"); got.Verified || !strings.Contains(got.Reason, "discovery is off") {
		t.Fatalf("target = %+v", got)
	}
}

// Re-check residual 22: a verification that times out keeps the last
// answer but marks it incomplete: an older Worker is not reported up to
// date.
func TestAndroidCatalogTimeoutIsIncomplete(t *testing.T) {
	h := &fakeAndroidHost{}
	h.add("v0.35.1", "v0.35.1", false, "3.0")
	c := h.catalog(onMinor())
	c.Refresh(context.Background(), false)
	if got := c.Target("v0.35.1"); !strings.HasPrefix(got.Reason, "up to date") {
		t.Fatalf("complete = %+v", got)
	}
	h.add("v0.35.2", "v0.35.2", false, "3.0")
	verify := c.Verify
	c.Verify = func(ctx context.Context, rels []version.Release, tag string) (version.AndroidMeta, error) {
		if tag == "v0.35.2" {
			<-ctx.Done()
			return version.AndroidMeta{}, ctx.Err()
		}
		return verify(ctx, rels, tag)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	c.Refresh(ctx, false)
	got := c.Target("v0.35.1")
	if strings.HasPrefix(got.Reason, "up to date") || !strings.Contains(got.Reason, "not confirmed up to date") || !c.Status().Incomplete {
		t.Fatalf("after a timeout: %+v %+v", got, c.Status())
	}
}
