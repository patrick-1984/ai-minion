package updates

import (
	"context"
	"errors"
	"fmt"
	"strings"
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

// Without its original release a carried APK is never sent: the reason
// names the build and the carrying release.
func TestAndroidCatalogCarriedOnly(t *testing.T) {
	h := &fakeAndroidHost{}
	h.add("v0.35.0", "v0.35.0", false, "3.0")
	h.add("v0.35.2", "v0.35.1", false, "3.0")
	c := h.catalog(onMinor())
	c.Refresh(context.Background(), false)
	got := c.Target("v0.35.0")
	if got.Tag != "" || !strings.Contains(got.Reason, "only inside v0.35.2") || !strings.Contains(got.Reason, "v0.35.1") {
		t.Fatalf("carried only = %+v", got)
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
